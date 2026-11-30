package main

import (
	"testing"

	"hexhagglelauncher/internal/launcher"
)

// Regression (E2E-MP): after the game exits the Invite buttons must be usable again and a new invite must start hosting again.
func TestGameExitedClearsInvitedLabels(t *testing.T) {
	s := newSocialUI(&launcherWindow{})
	s.invited["HH-TSTB"] = s.text.Invited
	if action, _ := s.flow.Request("HH-TSTB"); action != launcher.InviteStartHost {
		t.Fatalf("first request = %v, want InviteStartHost", action)
	}
	s.gameExited()
	if len(s.invited) != 0 {
		t.Fatalf("invited labels survived the game exit: %v", s.invited)
	}
	if action, _ := s.flow.Request("HH-TSTB"); action != launcher.InviteStartHost {
		t.Fatalf("request after exit = %v, want InviteStartHost", action)
	}
}
