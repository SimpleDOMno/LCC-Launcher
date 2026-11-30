package main

import (
	"fmt"
	"image"
	"strings"

	"hexhagglelauncher/internal/launcher"
)

// The launcher window is drawn through a small canvas so the Windows GDI window and the Linux Gio window share all layout,
// colours and texts. Coordinates are pixels; colours are COLORREF values (0x00BBGGRR) on every platform.

type rect struct{ Left, Top, Right, Bottom int32 }

type buttonRect struct{ left, top, right, bottom int }
type buttonLayout struct{ play, retry, folder, solo, coop buttonRect }

// Text flags (the same values as the Win32 DrawText flags).
const (
	dtLeft        = 0x00000000
	dtCenter      = 0x00000001
	dtRight       = 0x00000002
	dtVCenter     = 0x00000004
	dtSingleLine  = 0x00000020
	dtWordBreak   = 0x00000010
	dtEndEllipsis = 0x00008000
	dtNoPrefix    = 0x00000800
	fontNormal    = 400
	fontSemibold  = 600
	fontBold      = 700
)

const (
	windowWidth  = 960
	windowHeight = 640 // fallback outer size; the window is created from clientWidth x clientHeight
	// T-1168: the client area every layout is drawn in (Windows sizes the window from it, Linux uses it directly); 40 px
	// taller than before so the Solo / Co-op chips (T-1119) sit under the download line and the tutorial gate text.
	clientWidth      = 944
	clientHeight     = 601
	bannerHeight     = 190
	stateFirstRun    = "first_run"
	stateUpdating    = "updating"
	stateDownloading = "downloading"
	stateReady       = "ready"
	stateOffline     = "offline"
	stateError       = "error"
	statePlaying     = "playing"
)

// Dark cozy palette from the brand kit (docs/art/refs/brand/README.md); COLORREF is 0x00BBGGRR.
const (
	colBackground = 0x00282E1F // #1f2e28
	colBanner     = 0x00131B2B // dark brown banner
	colBannerLine = 0x001E2B45 // #452b1e brown rule
	colPanel      = 0x00313A24 // #243a31 sidebar panel (green, like the area under the banner)
	colPanelEdge  = 0x004C5A3F // #3f5a4c panel border
	colGold       = 0x006FCEFD // #fdce6f
	colAmber      = 0x00459DD1 // #d19d45
	colCream      = 0x00C9E8F8 // #f8e8c9
	colMuted      = 0x009FA89A
	colTrack      = 0x00172019
	colTeal       = 0x00A3B32B
	colGreen      = 0x008AD04C
	colPlay       = 0x00A0C93F
	colPlayOff    = 0x00454C47
	colButton     = 0x002D3326
	colButtonEdge = 0x00525A4A
	colDarkText   = 0x001A2010
	colChipJoin   = 0x0057B04A // #4ab057 green fill of a "Join free slot" chip
	colHoverBtn   = 0x00606B4F
	colError      = 0x006E6EF0
	colDanger     = 0x003C3C96 // #963c3c muted red fill of the Uninstall button
	colDangerEdge = 0x005A5AB4 // #b45a5a
)

// canvas is what the shared painting code draws on.
type canvas interface {
	fillRect(r rect, color uintptr)
	roundRect(r rect, color uintptr, radius int32)
	roundRectEdge(r rect, color, edge uintptr, radius int32)
	text(face, value string, r rect, color uintptr, size int32, weight uintptr, flags uintptr)
	clipBegin(r launcher.Rect)
	clipEnd()
	// setOrigin shifts all following coordinates right by x pixels (0 = window origin).
	setOrigin(x int)
	banner(width, height int)
	logo(x, y, size int)
	// badge draws a badge icon scaled to size x size; key identifies img (colour or grey) for caching.
	badge(key string, img *image.NRGBA, x, y, size int)
}

func fill(cv canvas, r rect, color uintptr)                    { cv.fillRect(r, color) }
func fillRound(cv canvas, r rect, color uintptr, radius int32) { cv.roundRect(r, color, radius) }
func fillRoundEdge(cv canvas, r rect, color, edge uintptr, radius int32) {
	cv.roundRectEdge(r, color, edge, radius)
}
func drawText(cv canvas, value string, r rect, color uintptr, size int32, weight uintptr, flags uintptr) {
	cv.text("", value, r, color, size, weight, flags)
}

func inside(r buttonRect, x, y int) bool {
	return x >= r.left && x <= r.right && y >= r.top && y <= r.bottom
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// chipsMinTop: the first free row under the "x MB of y MB" line (368-396) and the tutorial gate line (364-400).
const chipsMinTop = 404

func layout(width, height int) buttonLayout {
	left := 56
	usable := width - 2*left
	gap := 20
	playW := usable * 38 / 100
	otherW := (usable - playW - 2*gap) / 2
	buttonTop := height - 140
	buttonTop = maxInt(buttonTop, chipsMinTop+52)     // T-1168: never push the chips onto the download / gate line
	chipTop, chipBottom := buttonTop-52, buttonTop-10 // T-1119: Solo / Co-op over the Play button
	chipW := (playW - 8) / 2
	return buttonLayout{
		solo:   buttonRect{left, chipTop, left + chipW, chipBottom},
		coop:   buttonRect{left + playW - chipW, chipTop, left + playW, chipBottom},
		play:   buttonRect{left, buttonTop, left + playW, buttonTop + 64},
		retry:  buttonRect{left + playW + gap, buttonTop, left + playW + gap + otherW, buttonTop + 64},
		folder: buttonRect{left + playW + 2*gap + otherW, buttonTop, left + usable, buttonTop + 64},
	}
}

// hitButtons handles a left click at window coordinates (x,y) in a window of the given size.
func hitButtons(w *launcherWindow, width, height, x, y int) {
	if w.inst.fullScreen() {
		if !w.inst.overlayClick(width, height, x, y) {
			w.inst.click(width, height, x, y)
		}
		return
	}
	if w.inst.overlayClick(width-railW, height, x-railW, y) {
		return
	}
	if x < railW {
		w.soc.handleRail(x, y)
		return
	}
	x -= railW
	width -= railW
	if w.soc.handleClick(width, height, x, y) {
		return
	}
	buttons := layout(width, height)
	if w.gateShown() {
		if _, open := gateRects(width); inside(open, x, y) {
			w.soc.openTutorial()
			return
		}
	}
	if w.modeClick(buttons, x, y) {
		return
	}
	if inside(buttons.play, x, y) {
		if g := w.gate(); g.Locked {
			w.soc.setLine(gateMessage(g))
			w.soc.openTutorial()
			return
		}
		go w.playSelected()
	} else if inside(buttons.retry, x, y) {
		go w.prepareInstall(mustExecutable())
	} else if inside(buttons.folder, x, y) {
		openRunFolder(w.runRoot)
	}
}

// paint draws the whole launcher window (banner, status, progress, buttons, panels, left rail) on cv.
func (w *launcherWindow) paint(cv canvas, fullWidth, height int) {
	fill(cv, rect{0, 0, int32(fullWidth), int32(height)}, colBackground)
	if w.inst.fullScreen() { // installer / uninstall: no rail, no social
		w.paintHeader(cv, fullWidth)
		w.inst.paintBox(cv, fullBox(fullWidth, height))
		return
	}
	width := fullWidth - railW // the left menu owns the first railW pixels; everything else is drawn shifted right
	cv.setOrigin(railW)
	w.paintHeader(cv, width)
	w.mu.RLock()
	state, status := w.state, w.status
	downloaded, total, speed, remaining, file, ready, testerID := w.downloaded, w.total, w.speed, w.remaining, w.file, w.ready, w.testerID
	w.mu.RUnlock()
	left, right := 56, int32(width-56)
	drawText(cv, strings.ToUpper(w.text.Section), rect{int32(left), 214, right, 242}, colAmber, 15, fontBold, dtLeft|dtVCenter|dtSingleLine)
	drawText(cv, status, rect{int32(left), 246, right, 330}, colCream, 24, fontSemibold, dtLeft|dtVCenter|dtEndEllipsis)
	bar := rect{int32(left), 346, right, 362}
	fillRoundEdge(cv, bar, colTrack, colButtonEdge, 16)
	if total > 0 {
		fraction := float64(downloaded) / float64(total)
		if fraction > 1 {
			fraction = 1
		}
		if fraction > 0 {
			fillRound(cv, rect{bar.Left + 2, bar.Top + 2, bar.Left + 2 + int32(float64(bar.Right-bar.Left-4)*fraction), bar.Bottom - 2}, colTeal, 12)
			if fraction >= 1 {
				fillRound(cv, rect{bar.Left + 2, bar.Top + 2, bar.Right - 2, bar.Bottom - 2}, colGreen, 12)
			}
		}
	}
	amount, amountColor := "", uintptr(colMuted)
	gate := w.gate()
	if gate.Locked && ready && state == stateReady {
		amount = "" // the gate message and the Open tutorial button take this line
	} else if total > 0 && (state == stateDownloading || state == stateUpdating) {
		// T-1342: the whole update in one line: "123 MB of 450 MB  -  4.2 MB/s  -  about 1 min left".
		amount = launcher.UpdateProgressLine(uiLang(), launcher.DownloadProgress{Downloaded: downloaded, Total: total, BytesPerSecond: speed, Remaining: remaining})
	} else if ready {
		amount, amountColor = w.text.AllSet, colGreen
	}
	drawText(cv, amount, rect{int32(left), 368, right - 176, 396}, amountColor, 15, fontNormal, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	rightText := ""
	if gate.Locked && ready && state == stateReady {
		rightText = ""
	} else if total > 0 && downloaded >= total && (state == stateDownloading || state == stateUpdating) {
		rightText = "100%"
	} else if file != "" && state == stateDownloading {
		rightText = file // the newest file still downloading: small secondary text, the bar itself is the whole update
	}
	drawText(cv, rightText, rect{right - 168, 368, right, 396}, colMuted, 13, fontNormal, dtRight|dtVCenter|dtSingleLine|dtEndEllipsis)
	buttons := layout(width, height)
	br := func(b buttonRect) rect { return rect{int32(b.left), int32(b.top), int32(b.right), int32(b.bottom)} }
	playColor, playText, playTextColor := uintptr(colPlay), w.text.Play, uintptr(colDarkText)
	if !ready {
		playColor, playText, playTextColor = colPlayOff, w.text.AlmostReady, colMuted
	} else if gate.Locked {
		playColor, playTextColor = colPlayOff, colMuted
	}
	w.paintModeChooser(cv, buttons)
	fillRound(cv, br(buttons.play), playColor, 14)
	drawText(cv, strings.ToUpper(playText), br(buttons.play), playTextColor, 24, fontBold, dtCenter|dtVCenter|dtSingleLine)
	fillRoundEdge(cv, br(buttons.retry), colButton, colButtonEdge, 14)
	drawText(cv, w.text.CheckAgain, br(buttons.retry), colCream, 18, fontSemibold, dtCenter|dtVCenter|dtSingleLine)
	fillRoundEdge(cv, br(buttons.folder), colButton, colButtonEdge, 14)
	drawText(cv, w.text.OpenNotes, br(buttons.folder), colCream, 18, fontSemibold, dtCenter|dtVCenter|dtSingleLine)
	if gate.Locked && ready && state == stateReady {
		w.paintGate(cv, width, gate)
	}
	tester := w.text.TesterPending
	if testerID != "" {
		tester = fmt.Sprintf(w.text.TesterLabel, testerID)
	}
	drawText(cv, tester, rect{int32(left), int32(height - 64), right, int32(height - 24)}, colMuted, 15, fontNormal, dtLeft|dtVCenter|dtSingleLine)
	w.soc.paintContent(cv, width, height)
	w.inst.paintOverlay(cv, width, height)
	cv.setOrigin(0)
	w.soc.drawRail(cv, height, w.soc.currentView())
}

// paintHeader draws the banner with logo, title and tagline over the given width.
func (w *launcherWindow) paintHeader(cv canvas, width int) {
	bannerH := bannerHeight
	fill(cv, rect{0, 0, int32(width), int32(bannerH)}, colBanner)
	cv.banner(width, bannerH)
	fill(cv, rect{0, int32(bannerH), int32(width), int32(bannerH + 3)}, colBannerLine)
	groupLeft := maxInt(40, (width-640)/2)
	cv.logo(groupLeft, 14, 128)
	cv.text("Georgia", "Hex & Haggle", rect{int32(groupLeft + 148), 22, int32(width - 20), 90}, colCream, 46, fontBold, dtLeft|dtVCenter|dtSingleLine)
	drawText(cv, "LAUNCHER", rect{int32(groupLeft + 152), 92, int32(width - 20), 120}, colGold, 15, fontBold, dtLeft|dtVCenter|dtSingleLine)
	drawText(cv, w.text.Tagline, rect{0, 148, int32(width), 184}, colCream, 20, fontSemibold, dtCenter|dtVCenter|dtSingleLine)
}
