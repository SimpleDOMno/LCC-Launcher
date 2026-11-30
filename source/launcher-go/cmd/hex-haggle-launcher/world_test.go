package main

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"hexhagglelauncher/internal/fakesocial"
	"hexhagglelauncher/internal/launcher"
)

// T-1305: Play with Co-op chosen asks the server for a world and starts the game with --join <world spec>; a server
// without worlds keeps the old Co-op (--coop, listen server on this PC); Solo never asks.

type playRecorder struct {
	mu   sync.Mutex
	runs [][]string
}

func (r *playRecorder) install(t *testing.T) {
	old, oldInterval := worldPlay, worldFlowInterval
	worldPlay = func(_ *launcherWindow, args ...string) bool {
		r.mu.Lock()
		r.runs = append(r.runs, args)
		r.mu.Unlock()
		return true
	}
	worldFlowInterval = 5 * time.Millisecond
	t.Cleanup(func() { worldPlay, worldFlowInterval = old, oldInterval })
}

func (r *playRecorder) wait(t *testing.T) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		if len(r.runs) > 0 {
			got := r.runs[0]
			r.mu.Unlock()
			return got
		}
		r.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the game was not started")
	return nil
}

func worldWindow(t *testing.T, f *fakesocial.Server) *launcherWindow {
	w := isolatedWindow(t, closedURL(), nil)
	srv := httptest.NewServer(f.Handler())
	t.Cleanup(srv.Close)
	w.config.BaseURL = srv.URL
	w.config.PlayMode = launcher.PlayModeCoop
	w.soc.client = &launcher.SocialClient{BaseURL: srv.URL, FriendKey: "k", TesterID: "HH-AAAA"}
	return w
}

func TestCoopPlayStartsAServerWorldAndJoinsIt(t *testing.T) {
	var rec playRecorder
	rec.install(t)
	f := fakesocial.New()
	f.WorldStarting = 2
	f.WorldSpec = `{"type":"server","session":"WRLD22","endpoints":["192.0.2.10:24680"]}`
	w := worldWindow(t, f)
	w.config.CoopPlayers = 2 // an old cfg's 2-player choice: T-1337 (owner 2026-11-29, "keep only 4 players version") asks for 4
	if !w.playSelected() {
		t.Fatal("Play must take the co-op start on")
	}
	args := rec.wait(t)
	if len(args) != 2 || args[0] != "--join" || args[1] != f.WorldSpec {
		t.Fatalf("game args %q", args)
	}
	f.With(func() {
		if f.WorldRequests != 1 || !strings.Contains(f.Posted[0], `"players":4`) {
			t.Errorf("requests %d posted %v", f.WorldRequests, f.Posted)
		}
	})
	if action, join := w.soc.flow.Request("HH-BBBB"); action != launcher.InviteSendNow || string(join) != f.WorldSpec {
		t.Errorf("invite while in the world: %v %s", action, join)
	}
	w.soc.mu.RLock()
	in := w.soc.inSession
	w.soc.mu.RUnlock()
	if !in {
		t.Error("the launcher must remember the world slot (leave on exit)")
	}
}

func TestCoopFallsBackToTheListenServerWithoutWorlds(t *testing.T) {
	var rec playRecorder
	rec.install(t)
	f := fakesocial.New()
	f.WorldOff = true
	w := worldWindow(t, f)
	w.playSelected()
	if got := fmt.Sprint(rec.wait(t)); got != "[--coop --players=4 --coop-host=pc]" {
		t.Fatalf("fallback args %s", got)
	}
}

func TestCoopServerFullShowsTheMessageAndStartsNothing(t *testing.T) {
	var rec playRecorder
	rec.install(t)
	f := fakesocial.New()
	f.WorldFull = true
	w := worldWindow(t, f)
	w.playSelected()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		w.soc.mu.RLock()
		line, busy := w.soc.line, w.soc.worldStarting
		w.soc.mu.RUnlock()
		if !busy && strings.Contains(line, "The server is full") {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(w.soc.line, "The server is full") {
		t.Fatalf("line %q", w.soc.line)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.runs) != 0 {
		t.Fatalf("no game may start: %v", rec.runs)
	}
}

func TestCoopServerOffAndSoloNeverAskTheServer(t *testing.T) {
	f := fakesocial.New()
	w := worldWindow(t, f)
	w.config.CoopHost = launcher.CoopHostPC
	if w.soc.serverWorldOn() {
		t.Fatal("coop_host=pc keeps the PC host")
	}
	w.config.CoopHost = ""
	if !w.soc.serverWorldOn() {
		t.Fatal("default on")
	}
	w.soc.client = nil
	if w.soc.serverWorldOn() {
		t.Fatal("no friend key: no server world")
	}
}

// coop_host=pc: Play with Co-op starts the old PC-host co-op and never asks the server (owner 2026-11-25: kept, off by default).
func TestCoopHostPCPlaysThePCHostWithoutAskingTheServer(t *testing.T) {
	f := fakesocial.New()
	f.WorldSpec = `{"type":"server","session":"WRLD22","endpoints":["192.0.2.10:24680"]}`
	w := worldWindow(t, f)
	w.config.CoopHost = launcher.CoopHostPC
	if w.soc.serverWorldOn() {
		t.Fatal("pc must not use the server")
	}
	if got := fmt.Sprint(launcher.PlayModeArgsFor(w.playMode(), w.coopPlayers())); got != "[--coop --players=4]" {
		t.Fatalf("pc args %s", got)
	}
	f.With(func() {
		if f.WorldRequests != 0 {
			t.Errorf("pc asked the server %d times", f.WorldRequests)
		}
	})
}
