package main

import (
	"strings"

	"hexhagglelauncher/internal/launcher"
)

// T-1119: the Solo / Co-op chooser above the Play button. The choice is saved in launcher.cfg (play_mode) and Play
// passes it to the game; Solo also starts the installed game when the update server is out of reach.

// playMode is the remembered choice (solo when never chosen).
func (w *launcherWindow) playMode() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return launcher.NormalizePlayMode(w.config.PlayMode)
}

// setPlayMode remembers the choice in launcher.cfg; it returns false when the file could not be written (the choice
// still applies to this session).
func (w *launcherWindow) setPlayMode(mode string) bool {
	mode = launcher.NormalizePlayMode(mode)
	w.mu.Lock()
	w.config.PlayMode = mode
	cfg, path := w.config, w.configPath
	w.mu.Unlock()
	saved := true
	if path != "" {
		saved = launcher.SaveConfig(path, cfg) == nil
	}
	w.invalidate()
	return saved
}

// playSelected is the Play button: the game with the chosen mode.
func (w *launcherWindow) playSelected() bool {
	w.mu.RLock()
	players := w.config.CoopPlayers
	w.mu.RUnlock()
	if w.playMode() == launcher.PlayModeCoop && w.soc != nil && w.soc.serverWorldOn() { // T-1305: Co-op = a world on the server
		return w.soc.startServerWorld(launcher.NormalizeCoopPlayers(players))
	}
	return w.play(launcher.PlayModeArgsFor(w.playMode(), players)...)
}

// modeText is the chooser copy in the launcher's language.
func (w *launcherWindow) modeText() launcher.PlayModeText {
	return launcher.PlayModeTextFor(uiLanguage())
}

// paintModeChooser draws the two mode chips (the chosen one filled) and the hint for the chosen mode.
func (w *launcherWindow) paintModeChooser(cv canvas, buttons buttonLayout) {
	text := w.modeText()
	mode := w.playMode()
	br := func(b buttonRect) rect { return rect{int32(b.left), int32(b.top), int32(b.right), int32(b.bottom)} }
	for _, chip := range []struct {
		r     buttonRect
		label string
		on    bool
	}{{buttons.solo, text.Solo, mode == launcher.PlayModeSolo}, {buttons.coop, text.Coop, mode == launcher.PlayModeCoop}} {
		if chip.on {
			fillRound(cv, br(chip.r), colTeal, 12)
			drawText(cv, chip.label, br(chip.r), colDarkText, 16, fontBold, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
		} else {
			fillRoundEdge(cv, br(chip.r), colButton, colButtonEdge, 12)
			drawText(cv, chip.label, br(chip.r), colCream, 16, fontSemibold, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
		}
	}
	if mode == launcher.PlayModeCoop {
		// T-1220b: the player-count chips (one per offered count) take the hint's place while co-op is chosen
		chosen := w.coopPlayers()
		for i, r := range countChips(buttons, len(launcher.CoopPlayerCounts)) {
			n := launcher.CoopPlayerCounts[i]
			label := launcher.PlayerCountLabel(uiLanguage(), n)
			if n == chosen {
				fillRound(cv, br(r), colTeal, 12)
				drawText(cv, label, br(r), colDarkText, 16, fontBold, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
			} else {
				fillRoundEdge(cv, br(r), colButton, colButtonEdge, 12)
				drawText(cv, label, br(r), colCream, 16, fontSemibold, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
			}
		}
		return
	}
	hint := text.SoloHint
	hintRect := rect{int32(buttons.retry.left), int32(buttons.solo.top), int32(buttons.folder.right), int32(buttons.solo.bottom)}
	drawText(cv, hint, hintRect, colMuted, 15, fontNormal, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
}

// modeClick handles a click on a mode chip; true when the click was on one.
func (w *launcherWindow) modeClick(buttons buttonLayout, x, y int) bool {
	switch {
	case inside(buttons.solo, x, y):
		w.setPlayMode(launcher.PlayModeSolo)
	case inside(buttons.coop, x, y):
		w.setPlayMode(launcher.PlayModeCoop)
	default:
		if w.playMode() == launcher.PlayModeCoop {
			for i, r := range countChips(buttons, len(launcher.CoopPlayerCounts)) {
				if inside(r, x, y) {
					w.setCoopPlayers(launcher.CoopPlayerCounts[i])
					return true
				}
			}
		}
		return false
	}
	return true
}

// countChips lays n player-count chips in the row of the mode chips, right of them (over Check again / Open notes).
func countChips(b buttonLayout, n int) []buttonRect {
	if n <= 0 {
		return nil
	}
	const gap = 8
	span := b.folder.right - b.retry.left
	w := (span - gap*(n-1)) / n
	if w > 130 {
		w = 130
	}
	out := make([]buttonRect, n)
	for i := range out {
		l := b.retry.left + i*(w+gap)
		out[i] = buttonRect{l, b.solo.top, l + w, b.solo.bottom}
	}
	return out
}

// setCoopPlayers remembers the co-op world size in launcher.cfg (coop_players); false when the file could not be written.
func (w *launcherWindow) setCoopPlayers(players int) bool {
	players = launcher.NormalizeCoopPlayers(players)
	w.mu.Lock()
	w.config.CoopPlayers = players
	cfg, path := w.config, w.configPath
	w.mu.Unlock()
	saved := true
	if path != "" {
		saved = launcher.SaveConfig(path, cfg) == nil
	}
	w.invalidate()
	return saved
}

// modeKey is the keyboard for the chips: with co-op chosen, a typed digit that is an offered count picks it. The
// social text fields get their characters first when one is open (see socialUI.onChar).
func (w *launcherWindow) modeKey(r rune) bool {
	if w.playMode() != launcher.PlayModeCoop || r < '0' || r > '9' {
		return false
	}
	n := int(r - '0')
	for _, c := range launcher.CoopPlayerCounts {
		if c == n {
			w.setCoopPlayers(n)
			return true
		}
	}
	return false
}

// offlineStartStatus is the status line when a solo launch starts without the update server.
func (w *launcherWindow) offlineStartStatus() string {
	return strings.TrimSpace(w.modeText().OfflineStart)
}

// coopPlayers is the online co-op world size from launcher.cfg (coop_players=2|4, default 4).
func (w *launcherWindow) coopPlayers() int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return launcher.NormalizeCoopPlayers(w.config.CoopPlayers)
}
