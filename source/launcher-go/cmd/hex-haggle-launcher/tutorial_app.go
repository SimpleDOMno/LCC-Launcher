package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"hexhagglelauncher/internal/launcher"
)

// T-1063: the Tutorial panel, the PLAY gate, progress sync and the badge views (docs/tech/launcher-progress.md).

const viewTutorial = "tutorial"

// userDir is the game's user:// folder (the sandbox of a proof run sets APPDATA / XDG_DATA_HOME).
func (w *launcherWindow) gameUserDir() string {
	if w.userDir != "" {
		return w.userDir
	}
	return launcher.GameUserDir()
}

// loadProgress reads the game's two files into the window (no network).
func (w *launcherWindow) loadProgress() {
	t, b := launcher.LoadLocalProgress(w.gameUserDir())
	w.mu.Lock()
	w.tut, w.badges = t, b
	w.xp = launcher.LoadLocalXP(w.gameUserDir())
	w.mu.Unlock()
	w.invalidateAll()
}

// syncProgress uploads the game's progress, merges the server copy back (files only while the game is not running) and
// reloads the window state. Offline or an old server: the local files stay as they are.
func (w *launcherWindow) syncProgress() {
	w.mu.RLock()
	playing := w.playing
	w.mu.RUnlock()
	var client *launcher.SocialClient
	w.soc.mu.RLock()
	client = w.soc.client
	w.soc.mu.RUnlock()
	if client == nil {
		w.loadProgress()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t, b, err := launcher.SyncProgress(ctx, client, w.gameUserDir(), !playing)
	cancel()
	w.mu.Lock()
	w.tut, w.badges = t, b
	w.xp = launcher.LoadLocalXP(w.gameUserDir())
	w.mu.Unlock()
	if err != nil {
		w.soc.setLine("Progress: " + err.Error())
	}
	w.invalidateAll()
}

// gate is the PLAY lock right now.
func (w *launcherWindow) gate() launcher.Gate {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return launcher.TutorialGate(w.tut, w.config.TutorialOverride)
}

// gateShown is true while the main screen shows the gate message and the Open tutorial button (ready, nothing else going on).
func (w *launcherWindow) gateShown() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.ready && w.state == stateReady && launcher.TutorialGate(w.tut, w.config.TutorialOverride).Locked
}

func gateMessage(g launcher.Gate) string {
	return fmt.Sprintf(tr("Finish the tutorial first (%d/%d chapters done)"), g.Done, g.Total)
}

// blockedByTutorial is the check every launch path makes first: when the tutorial is not finished it shows the message,
// opens the Tutorial panel and returns true.
func (s *socialUI) blockedByTutorial() bool {
	g := s.w.gate()
	if !g.Locked {
		return false
	}
	s.setLine(gateMessage(g))
	s.openTutorial()
	return true
}

// openTutorial shows the Tutorial panel (never toggles it closed).
func (s *socialUI) openTutorial() {
	s.mu.RLock()
	open := s.view == viewTutorial
	s.mu.RUnlock()
	if !open {
		s.setView(viewTutorial)
	}
	go s.w.loadProgress()
}

// startChapter launches the game into a tutorial chapter ("--friends-run --tutorial <chapter>").
func (w *launcherWindow) startChapter(id string) {
	if !w.play(launcher.TutorialArgs(id)...) {
		w.soc.setLine(w.soc.text.CloseGame)
	}
}

// ---- Tutorial panel ----

func tutPanel(p buttonRect) launcher.Rect {
	return launcher.Rect{L: p.left, T: p.top, R: p.right, B: p.bottom}
}

func (s *socialUI) paintTutorial(cv canvas, p buttonRect) {
	w := s.w
	w.mu.RLock()
	prog, ready, playing := w.tut, w.ready, w.playing
	w.mu.RUnlock()
	chapters := launcher.TutorialChapters()
	t := launcher.LayoutTutorial(tutPanel(p), len(chapters))
	for i, c := range chapters {
		r := t.Rows[i]
		fillRoundEdge(cv, grect(r.Row), colTrack, colButtonEdge, 12)
		done := prog.IsDone(c.ID)
		switch {
		case done:
			fillRound(cv, grect(r.Tick), colGreen, 22)
			drawText(cv, "v", grect(r.Tick), colDarkText, 16, fontBold, dtCenter|dtVCenter|dtSingleLine)
		default:
			fillRoundEdge(cv, grect(r.Tick), colTrack, colMuted, 22)
		}
		drawText(cv, fmt.Sprintf("%d. %s", i+1, tr(c.Title)), grect(r.Title), colCream, 16, fontSemibold, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
		status, col := "", uintptr(colMuted)
		switch {
		case c.Soon:
			status, col = tr("Coming in 0.2.0"), colAmber
		case done:
			status, col = fmt.Sprintf(tr("Done %s"), launcher.DateOf(prog.Chapters[c.ID])), colGreen
		}
		drawText(cv, strings.TrimSpace(status), grect(r.Status), col, 14, fontNormal, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
		if label := launcher.ButtonLabel(c, prog); label != "" {
			primary := label != "Repeat" && prog.NextChapter() == c.ID
			enabled := ready && !playing
			drawButton(cv, brect(r.Button), tr(label), primary && enabled, enabled)
		}
	}
	fillRoundEdge(cv, grect(t.Bar), colTrack, colButtonEdge, 16)
	if n := prog.Done(); n > 0 {
		fillRound(cv, rect{int32(t.Bar.L + 2), int32(t.Bar.T + 2), int32(t.Bar.L + 2 + (t.Bar.W()-4)*n/len(launcher.TutorialChapterIDs)), int32(t.Bar.B - 2)}, colGreen, 12)
	}
	drawText(cv, fmt.Sprintf(tr("%d of %d chapters done"), prog.Done(), len(launcher.TutorialChapterIDs)), grect(t.BarText), colCream, 15, fontSemibold, dtLeft|dtVCenter|dtSingleLine)
	if prog.Complete() {
		drawText(cv, tr("Tutorial finished - PLAY is unlocked."), grect(t.Note), colGreen, 15, fontSemibold, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	}
	drawText(cv, tr("The tutorial teaches the shop, haggling and curses step by step, so the real game never catches you off guard. Finish all four chapters once to unlock PLAY, Host and Join. Progress and badges are saved to your tester account."),
		grect(t.Why), colMuted, 14, fontNormal, dtLeft|dtWordBreak)
}

func (s *socialUI) clickTutorial(p buttonRect, x, y int) bool {
	w := s.w
	w.mu.RLock()
	prog, ready, playing := w.tut, w.ready, w.playing
	w.mu.RUnlock()
	chapters := launcher.TutorialChapters()
	t := launcher.LayoutTutorial(tutPanel(p), len(chapters))
	if i := t.HitTutorialButton(chapters, prog, x, y); i >= 0 {
		if ready && !playing {
			go w.startChapter(chapters[i].ID)
		}
		return true
	}
	return false
}

// ---- the PLAY gate on the main screen ----

// gateRects: the message above the PLAY row and the button that opens the Tutorial panel.
func gateRects(width int) (msg, open buttonRect) {
	msg = buttonRect{56, 366, width - 56 - 250, 398}
	open = buttonRect{width - 56 - 230, 364, width - 56, 400}
	return
}

func (w *launcherWindow) paintGate(cv canvas, width int, g launcher.Gate) {
	msg, open := gateRects(width)
	drawText(cv, gateMessage(g), rc(msg), colAmber, 17, fontSemibold, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	drawButton(cv, open, tr("Open tutorial"), true, true)
}

// ---- badges in the Profile panel and a friend's dialog ----

// drawBadgeCell draws one badge (colour when unlocked, grey when locked).
func drawBadgeCell(cv canvas, info launcher.BadgeInfo, unlocked bool, r launcher.Rect) {
	key := info.ID
	if !unlocked {
		key += ":grey"
	}
	cv.badge(key, launcher.BadgeImage(info.ID, !unlocked), r.L, r.T, launcher.BadgeSize)
}

// drawBadgeGrid draws the whole grid and returns the index under the pointer (-1 = none).
func (s *socialUI) drawBadgeGrid(cv canvas, g launcher.BadgeGrid, badges launcher.Badges) int {
	hover := -1
	for i, info := range launcher.BadgeCatalog() {
		if i >= len(g.Cells) {
			break
		}
		_, ok := badges[info.ID]
		drawBadgeCell(cv, info, ok, g.Cells[i])
		if s.hovering(g.Cells[i]) {
			hover = i
		}
	}
	return hover
}

// drawBadgeTip draws the hover tooltip for catalog index i: name, description and the unlock date.
func (s *socialUI) drawBadgeTip(cv canvas, i int, badges launcher.Badges, cell launcher.Rect, bounds launcher.Rect) {
	cat := launcher.BadgeCatalog()
	if i < 0 || i >= len(cat) {
		return
	}
	info := cat[i]
	when, ok := badges[info.ID]
	state := tr("Locked")
	if ok {
		state = strings.TrimSpace(fmt.Sprintf(tr("Unlocked %s"), launcher.DateOf(when)))
	}
	const w, h = 320, 92
	x, y := cell.L+badgeTipDX(cell, w, bounds), cell.B+8
	if y+h > bounds.B {
		y = cell.T - h - 8
	}
	box := launcher.Rect{L: x, T: y, R: x + w, B: y + h}
	fillRoundEdge(cv, grect(launcher.Rect{L: box.L - 2, T: box.T - 2, R: box.R + 2, B: box.B + 2}), colBanner, colGold, 12)
	drawText(cv, tr(info.Name), rect{int32(box.L + 12), int32(box.T + 6), int32(box.R - 12), int32(box.T + 30)}, colGold, 16, fontBold, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	drawText(cv, tr(info.Description), rect{int32(box.L + 12), int32(box.T + 32), int32(box.R - 12), int32(box.T + 70)}, colCream, 13, fontNormal, dtLeft|dtWordBreak)
	drawText(cv, state, rect{int32(box.L + 12), int32(box.B - 24), int32(box.R - 12), int32(box.B - 4)}, colMuted, 13, fontSemibold, dtLeft|dtVCenter|dtSingleLine)
}

// badgeTipDX shifts a tooltip so it stays inside bounds.
func badgeTipDX(cell launcher.Rect, w int, bounds launcher.Rect) int {
	dx := 0
	if cell.L+w > bounds.R-8 {
		dx = bounds.R - 8 - (cell.L + w)
	}
	if cell.L+dx < bounds.L+8 {
		dx = bounds.L + 8 - cell.L
	}
	return dx
}

// ---- friend profile dialog ----

type friendBadges struct {
	on      bool
	id      string
	name    string
	loading bool
	failed  bool
	data    launcher.ServerProgress
}

// openFriendBadges shows another tester's badges (read from the server).
func (s *socialUI) openFriendBadges(id, name string) {
	s.mu.Lock()
	s.fb = friendBadges{on: true, id: id, name: name, loading: true}
	s.mu.Unlock()
	s.w.invalidateAll()
	go func() {
		ctx, cancel := s.call()
		sp, err := s.client.FetchProgress(ctx, id)
		cancel()
		s.mu.Lock()
		if s.fb.on && s.fb.id == id {
			s.fb.loading, s.fb.failed, s.fb.data = false, err != nil, sp
		}
		s.mu.Unlock()
		s.w.invalidateAll()
	}()
}

func (s *socialUI) paintFriendBadges(cv canvas, width, height int) {
	fb := s.fb
	n := len(launcher.BadgeCatalog())
	r := launcher.LayoutFriendBadges(width, height, n)
	fill(cv, rect{0, bannerHeight + 3, int32(width), int32(height)}, colBackground)
	fillRoundEdge(cv, grect(launcher.Rect{L: r.Box.L - 4, T: r.Box.T - 4, R: r.Box.R + 4, B: r.Box.B + 4}), colBannerLine, colBannerLine, 22)
	fillRoundEdge(cv, grect(r.Box), colBanner, colGold, 18)
	drawText(cv, strings.ToUpper(fb.name), grect(r.Title), colGold, 18, fontBold, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	drawButton(cv, brect(r.Close), "X", false, true)
	badges := fb.data.Badges()
	switch {
	case fb.loading:
		drawText(cv, tr("Loading badges..."), grect(r.Info), colMuted, 15, fontNormal, dtLeft|dtVCenter|dtSingleLine)
	case fb.failed:
		drawText(cv, tr("Could not load badges."), grect(r.Info), colError, 15, fontSemibold, dtLeft|dtVCenter|dtSingleLine)
	default:
		prog := fb.data.Progress()
		friendLevel := ""
		if fb.data.XP.Level > 0 {
			friendLevel = fmt.Sprintf(tr("Level %d"), fb.data.XP.Level) + "     "
		}
		drawText(cv, friendLevel+fmt.Sprintf(tr("%d of %d badges"), badges.UnlockedCount(), n)+"     "+fmt.Sprintf(tr("%d of %d chapters done"), prog.Done(), len(launcher.TutorialChapterIDs)),
			grect(r.Info), colCream, 15, fontSemibold, dtLeft|dtVCenter|dtSingleLine)
	}
	hover := s.drawBadgeGrid(cv, r.Grid, badges)
	if hover >= 0 && !fb.loading {
		s.drawBadgeTip(cv, hover, badges, r.Grid.Cells[hover], launcher.Rect{L: r.Box.L, T: bannerHeight, R: r.Box.R, B: height})
	}
}

// clickFriendBadges closes the dialog on X or a click outside it; everything else is swallowed.
func (s *socialUI) clickFriendBadges(width, height, x, y int) {
	r := launcher.LayoutFriendBadges(width, height, len(launcher.BadgeCatalog()))
	if r.Close.Contains(x, y) || !r.Box.Contains(x, y) {
		s.mu.Lock()
		s.fb = friendBadges{}
		s.mu.Unlock()
		s.w.invalidateAll()
	}
}
