package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"hexhagglelauncher/internal/fakesocial"
	"hexhagglelauncher/internal/launcher"
)

// T-999: a game that reports "hosting" with a join spec registers a hosted session once; the exit clears it so the next
// hosting registers again; leaveSession tells the server.
func TestHostingRegistersOnceAndExitLeaves(t *testing.T) {
	f := fakesocial.New()
	ts := httptest.NewServer(f.Handler())
	defer ts.Close()
	s := newSocialUI(&launcherWindow{})
	s.client = &launcher.SocialClient{BaseURL: ts.URL, FriendKey: "k", TesterID: "HH-TSTA"}
	st := launcher.GameStatus{Status: "hosting", Join: json.RawMessage(`{"type":"host","lan":"1.2.3.4:5"}`)}
	s.registerHosted(launcher.GameStatus{Status: "idle"})
	s.registerHosted(st)
	s.registerHosted(st)
	f.With(func() {
		if len(f.HostedSpecs) != 1 {
			t.Fatalf("registered %d times", len(f.HostedSpecs))
		}
	})
	s.gameExited()
	s.leaveSession()
	f.With(func() {
		if f.Left != 1 {
			t.Fatalf("leave calls = %d", f.Left)
		}
	})
	s.registerHosted(st)
	f.With(func() {
		if len(f.HostedSpecs) != 2 {
			t.Fatalf("registered %d times after restart", len(f.HostedSpecs))
		}
	})
}
