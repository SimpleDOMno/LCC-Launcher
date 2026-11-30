package main

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hexhagglelauncher/internal/launcher"
)

// recCanvas records the texts and badges a paint drew.
type recCanvas struct {
	texts  []string
	badges map[string]bool // key -> drawn
}

func (c *recCanvas) fillRect(rect, uintptr)                      {}
func (c *recCanvas) roundRect(rect, uintptr, int32)              {}
func (c *recCanvas) roundRectEdge(rect, uintptr, uintptr, int32) {}
func (c *recCanvas) text(_ string, v string, _ rect, _ uintptr, _ int32, _ uintptr, _ uintptr) {
	c.texts = append(c.texts, v)
}
func (c *recCanvas) clipBegin(launcher.Rect) {}
func (c *recCanvas) clipEnd()                {}
func (c *recCanvas) setOrigin(int)           {}
func (c *recCanvas) banner(int, int)         {}
func (c *recCanvas) logo(int, int, int)      {}
func (c *recCanvas) badge(key string, _ *image.NRGBA, _, _, _ int) {
	if c.badges == nil {
		c.badges = map[string]bool{}
	}
	c.badges[key] = true
}
func (c *recCanvas) has(sub string) bool {
	for _, t := range c.texts {
		if strings.Contains(t, sub) {
			return true
		}
	}
	return false
}

func testWindow(t *testing.T, tutorialJSON, badgesJSON string) *launcherWindow {
	t.Helper()
	dir := t.TempDir()
	if tutorialJSON != "" {
		_ = os.WriteFile(launcher.TutorialPath(dir), []byte(tutorialJSON), 0o644)
	}
	if badgesJSON != "" {
		_ = os.WriteFile(launcher.AchievementsPath(dir), []byte(badgesJSON), 0o644)
	}
	w := &launcherWindow{state: stateReady, ready: true, userDir: dir, text: launcher.TextForLanguage("en"),
		uploader: &launcher.RunUploader{}}
	w.soc = newSocialUI(w)
	w.inst = newInstallUI(w)
	w.loadProgress()
	return w
}

func TestPlayIsGatedUntilTheTutorialIsDone(t *testing.T) {
	w := testWindow(t, `{"chapters":{"basics":"a","care":"b","curses":"c"}}`, "")
	if g := w.gate(); !g.Locked || g.Done != 3 {
		t.Fatalf("%+v", g)
	}
	for _, args := range [][]string{nil, {"--host"}, {"--join", "{}"}} {
		if w.play(args...) {
			t.Errorf("play%v must be refused", args)
		}
		if !strings.Contains(w.soc.line, "Finish the tutorial first (3/4 chapters done)") {
			t.Errorf("line: %q", w.soc.line)
		}
		w.soc.line = ""
	}
	w.config.TutorialOverride = true
	if w.gate().Locked {
		t.Error("tutorial_override=1")
	}
	w2 := testWindow(t, `{"chapters":{"basics":"a","care":"b","curses":"c","town":"d"}}`, "")
	if w2.gate().Locked {
		t.Error("4/4 unlocks")
	}
}

func TestSocialLaunchPathsAreBlockedAndOpenTheTutorial(t *testing.T) {
	w := testWindow(t, "", "")
	s := w.soc
	s.onInviteClick("HH-BBBB") // Host / Invite
	if s.view != viewTutorial || !strings.Contains(s.line, "(0/4 chapters done)") {
		t.Fatalf("invite: view=%q line=%q", s.view, s.line)
	}
	s.view, s.line = viewNone, ""
	s.joinSession(launcher.SessionInfo{Session: "s1"})
	if s.view != viewTutorial {
		t.Errorf("join: %q", s.view)
	}
	s.view = viewNone
	s.startSession("join", nil)
	if s.view != viewTutorial {
		t.Errorf("session: %q", s.view)
	}
	// accepting a friend's invite while locked declines it
	s.view = viewNone
	s.client = &launcher.SocialClient{BaseURL: "http://127.0.0.1:1", FriendKey: "k", TesterID: "HH-AAAA"}
	s.invites = []launcher.Invite{{ID: "i1", From: "HH-BBBB", Join: []byte(`{"lan":"x"}`)}}
	s.answerInvite(true)
	if len(s.invites) != 0 || !strings.Contains(s.line, "Finish the tutorial first") {
		t.Errorf("invite accept: %q", s.line)
	}
}

func TestPaintShowsTheGateAndTheTutorialPanel(t *testing.T) {
	w := testWindow(t, `{"chapters":{"basics":"2026-11-12T22:10:00"}}`, `{"first_sale":"2026-11-12T22:11:00"}`)
	cv := &recCanvas{}
	w.paint(cv, 960, 600)
	if !cv.has("Finish the tutorial first (1/4 chapters done)") || !cv.has("Open tutorial") {
		t.Errorf("main screen lacks the gate: %v", cv.texts)
	}
	w.soc.view = viewTutorial
	cv = &recCanvas{}
	w.paint(cv, 960, 600)
	for _, want := range []string{"1. Shop basics", "2. Care for stock", "3. Curses", "4. Town", "Done 2026-11-12", "Continue", "Repeat", "1 of 4 chapters done"} {
		if !cv.has(want) {
			t.Errorf("tutorial panel lacks %q", want)
		}
	}
	if cv.has("Coming in 0.2.0") {
		t.Error("all four chapters are real: no Coming in 0.2.0")
	}
	w.soc.view = viewProfile
	cv = &recCanvas{}
	w.paint(cv, 960, 600)
	if !cv.badges["first_sale"] || !cv.badges["pawn_king:grey"] || cv.badges["first_sale:grey"] {
		t.Errorf("profile badge grid: %v", cv.badges)
	}
	if !cv.has("1 of 17 badges") {
		t.Errorf("profile lacks the badge count: %v", cv.texts)
	}
}

func TestTutorialLaunchIsAllowedWhileLocked(t *testing.T) {
	w := testWindow(t, "", "")
	w.ready = false // play() stops at "not ready" AFTER the gate check, so a refusal by the gate would have set the line
	if w.play(launcher.TutorialArgs("basics")...) {
		t.Fatal("not ready")
	}
	if w.soc.line != "" {
		t.Errorf("the gate must not block a tutorial launch: %q", w.soc.line)
	}
}

func TestSandboxedUserDir(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("APPDATA", tmp)
	t.Setenv("XDG_DATA_HOME", tmp)
	w := &launcherWindow{}
	if d := w.gameUserDir(); !strings.HasPrefix(d, tmp) || filepath.Base(d) != "Hex & Haggle" {
		t.Errorf("%s", d)
	}
}

func TestFriendBadgeDialogClosesOnRailClickAndOutsideClick(t *testing.T) {
	w := testWindow(t, "", "")
	s := w.soc
	s.fb = friendBadges{on: true, id: "HH-BBBB", name: "Bee"}
	r := launcher.LayoutFriendBadges(888, 553, len(launcher.BadgeCatalog()))
	s.clickFriendBadges(888, 553, (r.Box.L+r.Box.R)/2, r.Box.B-5) // inside the box: stays
	if !s.fb.on {
		t.Fatal("a click inside the dialog must not close it")
	}
	s.clickFriendBadges(888, 553, r.Close.L+3, r.Close.T+3)
	if s.fb.on {
		t.Error("X closes")
	}
	s.fb = friendBadges{on: true}
	s.clickFriendBadges(888, 553, 2, 2)
	if s.fb.on {
		t.Error("a click outside closes")
	}
	s.fb = friendBadges{on: true}
	s.handleRail(36, railRect(0).top+5)
	if s.fb.on {
		t.Error("switching view closes the dialog")
	}
}
