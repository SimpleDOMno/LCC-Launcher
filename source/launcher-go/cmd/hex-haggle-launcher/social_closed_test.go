package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hexhagglelauncher/internal/fakesocial"
	"hexhagglelauncher/internal/launcher"
)

// Regression (E2E-MP2 step 7): a polled `closed` notice must reach the UI and survive the presence heartbeat that clears the status line.
func TestPollInvitesKeepsClosedNotice(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"invites":[],"closed":[{"session":"ABC","host_tester_id":"HH-TSTA","nickname":"AlphaA"}]}`))
	}))
	defer ts.Close()
	s := newSocialUI(&launcherWindow{})
	s.client = &launcher.SocialClient{BaseURL: ts.URL, FriendKey: "k", TesterID: "HH-TSTB"}
	s.pollInvites()
	s.setLine("")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.notice != "AlphaA closed their game" || !time.Now().Before(s.noticeEnd) {
		t.Fatalf("notice = %q until %v", s.notice, s.noticeEnd)
	}
}

// T-1000: a closed notice refreshes the Sessions and Players lists at once.
func TestClosedNoticeRefreshesPanels(t *testing.T) {
	f := fakesocial.New()
	ts := httptest.NewServer(f.Handler())
	defer ts.Close()
	f.With(func() {
		f.Closed = []map[string]any{{"session": "A", "host_tester_id": "HH-TSTA", "nickname": "AlphaA"}}
	})
	s := newSocialUI(&launcherWindow{})
	s.client = &launcher.SocialClient{BaseURL: ts.URL, FriendKey: "k", TesterID: "HH-TSTB"}
	s.pollInvites()
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.sessionsAt.IsZero() {
		t.Fatal("sessions not refreshed after the closed notice")
	}
}

// T-1000: game exit sends an idle heartbeat immediately.
func TestPresenceNowSendsIdle(t *testing.T) {
	f := fakesocial.New()
	ts := httptest.NewServer(f.Handler())
	defer ts.Close()
	s := newSocialUI(&launcherWindow{})
	s.client = &launcher.SocialClient{BaseURL: ts.URL, FriendKey: "k", TesterID: "HH-TSTA"}
	s.presenceNow()
	f.With(func() {
		if len(f.Posted) != 1 || !strings.Contains(f.Posted[0], `"status":"idle"`) {
			t.Fatalf("posted %v", f.Posted)
		}
	})
}

// T-1000 (E2E 6d): a re-Join whose slot was given away must not launch and must open the Queue panel.
func TestGuardedJoinConflictOpensQueue(t *testing.T) {
	f := fakesocial.New()
	ts := httptest.NewServer(f.Handler())
	defer ts.Close()
	f.With(func() { f.JoinFull = true })
	s := newSocialUI(&launcherWindow{})
	s.client = &launcher.SocialClient{BaseURL: ts.URL, FriendKey: "k", TesterID: "HH-TSTB"}
	launched := false
	if s.guardedJoin("SESS", func() bool { launched = true; return true }) || launched {
		t.Fatal("game launched despite 409")
	}
	s.mu.RLock()
	line, view := s.line, s.view
	s.mu.RUnlock()
	if !strings.Contains(line, "slot was given to another player") || view != viewQueue {
		t.Fatalf("line=%q view=%q", line, view)
	}
	f.With(func() { f.JoinFull = false })
	if !s.guardedJoin("SESS", func() bool { launched = true; return true }) || !launched {
		t.Fatal("free slot did not launch")
	}
}
