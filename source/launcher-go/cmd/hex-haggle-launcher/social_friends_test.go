package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hexhagglelauncher/internal/fakesocial"
	"hexhagglelauncher/internal/launcher"
)

func friendsUI(t *testing.T) (*fakesocial.Server, *socialUI) {
	f := fakesocial.New()
	ts := httptest.NewServer(f.Handler())
	t.Cleanup(ts.Close)
	s := newSocialUI(&launcherWindow{})
	s.client = &launcher.SocialClient{BaseURL: ts.URL, FriendKey: "k", TesterID: "HH-ME01"}
	return f, s
}

// An incoming friend request shows as a dialog from the invites poll and Accept answers it.
func TestFriendRequestDialogFromInvitesPoll(t *testing.T) {
	f, s := friendsUI(t)
	f.FreshReqs = []map[string]any{{"id": "r1", "from": "T-5", "nickname": "Zed"}}
	f.Incoming = []map[string]any{{"id": "r1", "from": "T-5", "nickname": "Zed"}}
	s.pollInvites()
	s.pollInvites() // handed out once: no duplicate dialog
	if len(s.friendReqs) != 1 || s.friendReqs[0].FromName() != "Zed" {
		t.Fatalf("%+v", s.friendReqs)
	}
	s.answerFriendDialog(true)
	if len(s.friendReqs) != 0 {
		t.Fatal("dialog must close")
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.RLock()
		ok := s.friends.IsFriend("T-5")
		s.mu.RUnlock()
		if ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("accepted friend never showed up in the friend list")
}

// The wheel scrolls the open list, clamps, and the last row becomes reachable.
func TestWheelScrollsInviteListAndClamps(t *testing.T) {
	_, s := friendsUI(t)
	for i := 0; i < 10; i++ {
		s.players = append(s.players, launcher.Player{TesterID: "T-" + string(rune('A'+i)), Nickname: "P" + string(rune('A'+i)), Status: "idle"})
	}
	s.view = viewPlayers
	s.w.config.TesterID = "HH-ME01"
	width, height := 880, 560
	p := panelBox(width, height, s.panelTop())
	view := invView(p)
	content := launcher.ListHeight(s.inviteItems())
	if content <= view.H() {
		t.Fatal("test needs more rows than fit")
	}
	s.onWheel(width, height, 120) // up at the top stays at 0
	if s.invScroll.Offset != 0 {
		t.Fatal(s.invScroll.Offset)
	}
	for i := 0; i < 60; i++ {
		s.onWheel(width, height, -120)
	}
	max := content - view.H()
	if s.invScroll.Offset != max {
		t.Fatalf("offset %d, want clamp %d", s.invScroll.Offset, max)
	}
	last := launcher.ListItem{}
	items := s.inviteItems()
	last = items[len(items)-1]
	if bottom := view.T + last.Top + last.Height - s.invScroll.Offset; bottom > view.B {
		t.Fatalf("last row still below the fold: %d > %d", bottom, view.B)
	}
}

// A click on the Add friend icon of a stranger row sends a friend request.
func TestAddFriendIconClickSendsRequest(t *testing.T) {
	f, s := friendsUI(t)
	s.players = []launcher.Player{{TesterID: "T-9", Nickname: "Stranger", Status: "idle"}}
	s.view = viewPlayers
	width, height := 880, 560
	p := panelBox(width, height, s.panelTop())
	view := invView(p)
	items := s.inviteItems()
	if len(items) != 2 { // header + one row
		t.Fatalf("%+v", items)
	}
	rr := launcher.LayoutRow(view.L, rowRight(view), view.T+items[1].Top, items[1])
	if !s.clickPlayers(p, rr.Add.L+3, rr.Add.T+3) {
		t.Fatal("click not consumed")
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var got string
		f.With(func() { got = strings.Join(f.RequestedTo, ",") })
		if got == "T-9" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("friend request never reached the server")
}
