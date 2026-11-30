package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"hexhagglelauncher/internal/launcher"
)

// T-1119: the Solo / Co-op chips sit above Play, inside the window, clear of the Play button and the tutorial gate line.
func TestModeChipsSitAbovePlayAndClearOfTheGate(t *testing.T) {
	// T-1168: paint with the REAL client area, not the outer window size: with the outer height the chips looked clear
	// but sat on the "x MB of y MB" / gate line in the real window.
	width, height := clientWidth-railW, clientHeight
	b := layout(width, height)
	const amountBottom = 396 // the "All set" / "x MB of y MB" line and the speed text (canvas.go paint)
	for name, chip := range map[string]buttonRect{"solo": b.solo, "coop": b.coop} {
		if chip.top <= amountBottom {
			t.Errorf("%s chip %v overlaps the download amount line (bottom %d)", name, chip, amountBottom)
		}
	}
	if b.play.bottom > height-64 {
		t.Errorf("Play %v runs into the tester line at %d", b.play, height-64)
	}
	msg, open := gateRects(width)
	for name, chip := range map[string]buttonRect{"solo": b.solo, "coop": b.coop} {
		if chip.left < b.play.left || chip.right > b.play.right {
			t.Errorf("%s chip %v is not over the Play button %v", name, chip, b.play)
		}
		if chip.bottom >= b.play.top {
			t.Errorf("%s chip %v overlaps Play %v", name, chip, b.play)
		}
		if chip.top <= msg.bottom || chip.top <= open.bottom {
			t.Errorf("%s chip %v overlaps the gate line %v / %v", name, chip, msg, open)
		}
	}
	if b.solo.right >= b.coop.left {
		t.Errorf("chips overlap: %v %v", b.solo, b.coop)
	}
	// a short client area (an old fixed-size window on a scaled display) still keeps the chips off the line
	if short := layout(width, 561); short.solo.top <= amountBottom {
		t.Errorf("short window: solo chip %v overlaps the amount line", short.solo)
	}
}

func TestClickingAChipChoosesAndRemembersTheMode(t *testing.T) {
	w := isolatedWindow(t, closedURL(), nil)
	w.configPath = filepath.Join(t.TempDir(), "launcher.cfg")
	if w.playMode() != launcher.PlayModeSolo {
		t.Fatalf("default mode %q", w.playMode())
	}
	b := layout(windowWidth-railW, windowHeight)
	if !w.modeClick(b, (b.coop.left+b.coop.right)/2, (b.coop.top+b.coop.bottom)/2) {
		t.Fatal("click on the co-op chip not handled")
	}
	if w.playMode() != launcher.PlayModeCoop {
		t.Fatalf("mode %q after the co-op click", w.playMode())
	}
	saved, err := launcher.LoadConfig(w.configPath)
	if err != nil || saved.PlayMode != launcher.PlayModeCoop {
		t.Fatalf("launcher.cfg play_mode %q (%v)", saved.PlayMode, err)
	}
	w.modeClick(b, b.solo.left+2, b.solo.top+2)
	if w.playMode() != launcher.PlayModeSolo {
		t.Fatalf("mode %q after the solo click", w.playMode())
	}
	if w.modeClick(b, b.play.left+5, b.play.top+5) {
		t.Fatal("a Play click must not be taken as a chip click")
	}
}

// installFakeGame writes a game file plus the version record VerifyInstalled checks.
func installFakeGame(t *testing.T, w *launcherWindow, body []byte) string {
	t.Helper()
	game := w.gamePath()
	if err := os.MkdirAll(filepath.Dir(game), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(game, body, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	rec, _ := json.Marshal(map[string]any{"version": "1.0.0", "files": map[string]string{launcher.CurrentPlatform().GameExe: fmt.Sprintf("%x", sum)}})
	if err := os.WriteFile(filepath.Join(filepath.Dir(game), "version.json"), rec, 0o600); err != nil {
		t.Fatal(err)
	}
	return game
}

// Owner: "the game must start offline without needing the network": a solo launch with the update server out of reach
// starts the verified installed build; co-op keeps the play-latest rule.
func TestSoloStartsTheInstalledGameWhenTheServerIsUnreachable(t *testing.T) {
	w := isolatedWindow(t, closedURL(), nil)
	installFakeGame(t, w, []byte("#!/bin/sh\ntouch \"$(dirname \"$0\")/started\"\n"))
	if !w.ensureLatest(launcher.AllowsOfflineStart(launcher.PlayModeArgs("solo"))) {
		t.Fatal("solo must start offline when the install is verified")
	}
	w.mu.RLock()
	state, status := w.state, w.status
	w.mu.RUnlock()
	if state != stateOffline || status != w.offlineStartStatus() {
		t.Fatalf("state %q status %q", state, status)
	}
	if w.ensureLatest(launcher.AllowsOfflineStart(launcher.PlayModeArgs("coop"))) {
		t.Fatal("co-op must not start without the update server")
	}
}

func TestSoloDoesNotStartABrokenInstallOffline(t *testing.T) {
	w := isolatedWindow(t, closedURL(), nil)
	game := installFakeGame(t, w, []byte("good build"))
	if err := os.WriteFile(game, []byte("tampered"), 0o755); err != nil {
		t.Fatal(err)
	}
	if w.ensureLatest(true) {
		t.Fatal("an install that fails verification must not start")
	}
}

// T-1337 (owner 2026-11-29: "I have been told to keep only 4 players version ... Cut the 2 players version (tun of as a swithch
// for now)"): the chip row offers 4 only (before T-1337 a 2 chip was the first chip and the key 2 picked it).
func TestCoopPlayerChipChoosesRemembersAndFeedsTheArgs(t *testing.T) {
	w := isolatedWindow(t, closedURL(), nil)
	w.configPath = filepath.Join(t.TempDir(), "launcher.cfg")
	b := layout(windowWidth-railW, windowHeight)
	chips := countChips(b, len(launcher.CoopPlayerCounts))
	if len(chips) != 1 || launcher.CoopPlayerCounts[0] != 4 {
		t.Fatalf("chips %d counts %v: only the 4 chip is offered", len(chips), launcher.CoopPlayerCounts)
	}
	center := func(r buttonRect) (int, int) { return (r.left + r.right) / 2, (r.top + r.bottom) / 2 }
	x, y := center(chips[0])
	if w.modeClick(b, x, y) {
		t.Fatal("solo must ignore the count chips")
	}
	if w.coopPlayers() != 4 {
		t.Fatalf("default players %d", w.coopPlayers())
	}
	w.setPlayMode(launcher.PlayModeCoop)
	if !w.modeClick(b, x, y) || w.coopPlayers() != 4 {
		t.Fatalf("4-player click: players %d", w.coopPlayers())
	}
	saved, err := launcher.LoadConfig(w.configPath)
	if err != nil || saved.CoopPlayers != 4 {
		t.Fatalf("cfg coop_players %d (%v)", saved.CoopPlayers, err)
	}
	if got := fmt.Sprint(launcher.PlayModeArgsFor(w.playMode(), w.coopPlayers())); got != "[--coop --players=4]" {
		t.Fatalf("args %s", got)
	}
	if got := fmt.Sprint(launcher.HostArgsFor(w.coopPlayers())); got != "[--host --players=4]" {
		t.Fatalf("host args %s", got)
	}
	if w.modeKey('2') {
		t.Fatal("2 is not offered any more (T-1337)")
	}
	if !w.modeKey('4') || w.coopPlayers() != 4 {
		t.Fatal("key 4 must pick 4 players")
	}
	if w.modeKey('3') {
		t.Fatal("3 is not offered")
	}
	// an old launcher.cfg with coop_players=2 (the chip a player chose before T-1337) plays a 4-player world
	w.config.CoopPlayers = 2
	if w.coopPlayers() != 4 {
		t.Fatalf("old coop_players=2 read as %d", w.coopPlayers())
	}
	if got := fmt.Sprint(launcher.PlayModeArgsFor(w.playMode(), w.config.CoopPlayers)); got != "[--coop --players=4]" {
		t.Fatalf("old cfg args %s", got)
	}
	w.setPlayMode(launcher.PlayModeSolo)
	if w.modeKey('4') {
		t.Fatal("solo ignores the keys")
	}
	if got := fmt.Sprint(launcher.PlayModeArgsFor(launcher.PlayModeSolo, 2)); got != "[--solo]" {
		t.Fatalf("solo args %s", got)
	}
	for _, c := range chips {
		if c.left < b.retry.left || c.right > b.folder.right {
			t.Errorf("chip %v outside the row", c)
		}
	}
}
