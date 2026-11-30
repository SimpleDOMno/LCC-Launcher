package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hexhagglelauncher/internal/launcher"
)

// T-1333 (owner 2026-11-29): only one game instance per PC. Every start path is refused with fault code E-101 while a game
// process runs (also one this launcher did not start), and no second instance is started.

const allChapters = `{"chapters":{"basics":"a","care":"b","curses":"c","town":"d"}}`

func fakeGameRunning(t *testing.T, running bool) {
	t.Helper()
	old := gameRunning
	gameRunning = func() bool { return running }
	t.Cleanup(func() { gameRunning = old })
}

func TestT1333PlayIsRefusedWhileAnotherGameRuns(t *testing.T) {
	w := testWindow(t, allChapters, "")
	fakeGameRunning(t, true)
	for _, args := range [][]string{nil, {"--career", "new"}, {"--host", "--players=4"}, {"--join", "{}"}, launcher.TutorialArgs("basics")} {
		w.soc.line = ""
		if w.play(args...) {
			t.Errorf("play%v started a second game", args)
		}
		if !strings.Contains(w.soc.line, "fault code E-101") || !strings.Contains(w.soc.line, "already running") {
			t.Errorf("play%v line %q", args, w.soc.line)
		}
		if w.playing {
			t.Errorf("play%v left playing=true", args)
		}
	}
}

func TestT1333InviteWhileAGameRunsStartsNoSecondGame(t *testing.T) {
	w := testWindow(t, allChapters, "")
	fakeGameRunning(t, true)
	w.soc.onInviteClick("HH-BBBB")
	if !strings.Contains(w.soc.line, "E-101") {
		t.Errorf("line %q", w.soc.line)
	}
	if _, ok := w.soc.invited["HH-BBBB"]; ok {
		t.Errorf("the row still says starting: %v", w.soc.invited)
	}
	if action, _ := w.soc.flow.Request("HH-BBBB"); action != launcher.InviteStartHost {
		t.Errorf("the invite flow was not reset: %v", action)
	}
}

func TestT1333InviteWithNoGameHostsAFourSlotWorld(t *testing.T) {
	w := testWindow(t, allChapters, "")
	w.config.CoopPlayers = 2 // the Co-op chip says 2: the Invite button still opens 4 slots (owner 2026-11-29)
	var got []string
	old := invitePlay
	invitePlay = func(_ *launcherWindow, args ...string) bool { got = args; return true }
	t.Cleanup(func() { invitePlay = old })
	w.soc.onInviteClick("HH-BBBB")
	if fmt.Sprint(got) != "[--host --players=4]" {
		t.Errorf("invite started %v", got)
	}
}

func TestT1333AcceptingAnInviteWhileInAGameDeclinesIt(t *testing.T) {
	for _, own := range []bool{true, false} { // the game this launcher started / a game process from elsewhere
		w := testWindow(t, allChapters, "")
		fakeGameRunning(t, !own)
		w.playing = own
		answers := make(chan map[string]any, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(body, &m)
			if r.URL.Path == "/friends/invite/answer" {
				answers <- m
			}
			_, _ = rw.Write([]byte(`{}`))
		}))
		t.Cleanup(srv.Close)
		s := w.soc
		s.client = &launcher.SocialClient{BaseURL: srv.URL, FriendKey: "k", TesterID: "HH-AAAA", HTTP: &http.Client{Timeout: 3 * time.Second}}
		s.invites = []launcher.Invite{{ID: "i1", From: "HH-BBBB", Join: []byte(`{"lan":"x"}`)}}
		s.answerInvite(true)
		select {
		case m := <-answers:
			if m["accept"] != false {
				t.Errorf("own=%v: invite answered %v, want a decline", own, m)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("own=%v: no invite answer sent", own)
		}
		if s.inSession {
			t.Errorf("own=%v: joined the session", own)
		}
		if !strings.Contains(s.line, "E-101") {
			t.Errorf("own=%v: line %q", own, s.line)
		}
	}
}

// The other launcher tests start the game on purpose: a game running on the test PC must not refuse their starts.
func init() { gameRunning = func() bool { return false } }
