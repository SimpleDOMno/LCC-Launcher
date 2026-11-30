package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"hexhagglelauncher/internal/launcher"
)

// T-1054: installer, "Install location" panel and uninstall. Shared by Windows (GDI) and Linux (Gio); the platform parts
// (folder picker, shortcuts, registry / desktop entry, free space) live in install_windows.go / install_linux.go.

const viewInstall = "install"

// cliOptions are the command line switches of the launcher.
type cliOptions struct {
	uninstall       bool
	quiet           bool
	purge           bool   // --purge: with --finish-uninstall, also delete settings and saves
	finishUninstall string // internal: run from a temp copy to remove this install folder
	afterMove       string // internal: the old install folder to clean up after a move
	installedFrom   string // internal: the downloaded file the installer was started from
	portable        bool   // run without installing (no installer screen)
}

func parseArgs(args []string) cliOptions {
	var o cliOptions
	for i := 0; i < len(args); i++ {
		next := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch strings.ToLower(args[i]) {
		case "--uninstall":
			o.uninstall = true
		case "--quiet", "/quiet", "-q":
			o.quiet = true
		case "--purge":
			o.purge = true
		case "--finish-uninstall":
			o.finishUninstall = next()
		case "--after-move":
			o.afterMove = next()
		case "--installed-from":
			o.installedFrom = next()
		case "--portable":
			o.portable = true
		}
	}
	return o
}

var cli = parseArgs(os.Args[1:])

// Screens of the install UI.
const (
	scrNone      = ""
	scrInstaller = "installer" // full window, first run
	scrInfo      = "info"      // the Install location panel
	scrChange    = "change"
	scrConfirm   = "confirm" // uninstall confirmation
	scrWork      = "work"    // moving / installing / uninstalling: progress only
)

type installUI struct {
	w  *launcherWindow
	mu sync.Mutex

	screen string
	full   bool // the screen replaces the whole window (installer, uninstall from Settings)

	path       string
	browsing   bool // T-1157: a folder dialog is open; further Browse clicks are ignored
	focus      bool
	err, warn  string
	desktop    bool
	menu       bool
	migrate    bool
	legacyGame string
	legacySize int64
	needed     int64
	free       int64
	freeFor    string

	curSize    int64
	msg        string
	done, tot  int64
	purge      bool
	downloaded string // the downloaded launcher file we may offer to delete
	deleteMsg  string
}

func newInstallUI(w *launcherWindow) *installUI {
	return &installUI{w: w, desktop: true, menu: true}
}

func (u *installUI) fullScreen() bool { u.mu.Lock(); defer u.mu.Unlock(); return u.full }

func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	case n > 0:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return "0 MB"
}

// uiLang is the launcher language (T-1056); the installer strings are translated through launcher.Tr.
var uiLang = sync.OnceValue(uiLanguage)

func tr(en string) string { return launcher.Tr(uiLang(), en) }

func pathRules() launcher.PathRules {
	return launcher.PathRules{GOOS: runtime.GOOS, Downloads: downloadsDir(), Home: homeDir()}
}

func launcherFileName() string {
	if runtime.GOOS == "windows" {
		return "HexHaggleLauncher.exe"
	}
	return "HexHaggleLauncher"
}

// ---- state changes ----

func (u *installUI) startInstaller(legacyRoot string) {
	u.mu.Lock()
	u.screen, u.full = scrInstaller, true
	u.path = defaultInstallDir()
	if g := launcher.LegacyGameDir(legacyRoot); g != "" {
		u.legacyGame, u.legacySize = g, launcher.DirSize(g)
		u.migrate = true
	}
	u.mu.Unlock()
	u.refreshInfo()
	go func() {
		c := u.w.client
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, n, err := c.ManifestSize(ctx); err == nil {
			u.mu.Lock()
			u.needed = n
			u.mu.Unlock()
			u.w.invalidateAll()
		}
	}()
}

func (u *installUI) startUninstallConfirm() {
	u.mu.Lock()
	u.screen, u.full = scrConfirm, true
	u.mu.Unlock()
}

// refreshInfo re-checks the typed folder (rules + free space) after the text changed.
func (u *installUI) refreshInfo() {
	u.mu.Lock()
	path := u.path
	u.mu.Unlock()
	var warn, errText string
	if strings.TrimSpace(path) != "" {
		wn, err := launcher.CheckInstallDir(path, pathRules())
		warn = wn
		if err != nil {
			errText = err.Error()
		}
	}
	free := freeSpace(path)
	u.mu.Lock()
	if u.path == path {
		u.warn, u.err, u.free = warn, errText, free
	}
	u.mu.Unlock()
	u.w.invalidateAll()
}

func (u *installUI) openPanel() {
	u.mu.Lock()
	if u.screen != scrWork && !u.full {
		u.screen = scrInfo
		u.err, u.warn = "", ""
	}
	dir := u.w.installRoot
	u.mu.Unlock()
	go func() {
		size := launcher.DirSize(dir)
		u.mu.Lock()
		u.curSize = size
		u.mu.Unlock()
		u.w.invalidateAll()
	}()
}

// captureChar takes typed characters for the path field; false when the field isn't active.
func (u *installUI) captureChar(r rune) bool {
	view := u.w.soc.currentView() // read before taking u.mu (paint holds the social lock, then u.mu)
	u.mu.Lock()
	active := u.screen == scrInstaller || (u.screen == scrChange && view == viewInstall)
	if !active {
		u.mu.Unlock()
		return false
	}
	submit, cancel := false, false
	switch {
	case r == 8:
		if rs := []rune(u.path); len(rs) > 0 {
			u.path = string(rs[:len(rs)-1])
		}
	case r == 13:
		submit = true
	case r == 27:
		cancel = u.screen == scrChange
	case r == 22: // Ctrl+V
		u.path += strings.TrimSpace(strings.SplitN(clipboardText(), "\n", 2)[0])
	case r >= 32 && r != 127:
		u.path += string(r)
	}
	screen := u.screen
	u.mu.Unlock()
	switch {
	case cancel:
		u.mu.Lock()
		u.screen = scrInfo
		u.mu.Unlock()
		u.w.invalidateAll()
	case submit && screen == scrInstaller:
		go u.install()
	case submit:
		go u.move()
	default:
		go u.refreshInfo()
	}
	return true
}

// ---- layout ----

func formRects(p buttonRect) (field, browse, check1, check2, check3, primary, secondary buttonRect) {
	y0 := p.top + 50
	field = buttonRect{p.left + 24, y0 + 22, p.right - 24 - 130, y0 + 62}
	browse = buttonRect{p.right - 24 - 120, y0 + 22, p.right - 24, y0 + 62}
	check1 = buttonRect{p.left + 24, y0 + 114, p.right - 24, y0 + 136}
	check2 = buttonRect{p.left + 24, y0 + 140, p.right - 24, y0 + 162}
	check3 = buttonRect{p.left + 24, y0 + 166, p.right - 24, y0 + 188}
	primary = buttonRect{p.left + 24, p.bottom - 64, p.left + 24 + 260, p.bottom - 16}
	secondary = buttonRect{p.left + 24 + 260 + 16, p.bottom - 64, p.left + 24 + 260 + 16 + 220, p.bottom - 16}
	return
}

func infoButtons(p buttonRect) (change, open, uninstall buttonRect) {
	y := p.top + 184
	change = buttonRect{p.left + 24, y, p.left + 24 + 180, y + 48}
	open = buttonRect{p.left + 24 + 196, y, p.left + 24 + 196 + 180, y + 48}
	uninstall = buttonRect{p.left + 24 + 392, y, p.left + 24 + 392 + 180, y + 48}
	return
}

func fullBox(width, height int) buttonRect {
	return buttonRect{panelSideGap, bannerHeight + 16, width - panelSideGap, height - 16}
}

func drawCheck(cv canvas, r buttonRect, label string, on bool) {
	box := rect{int32(r.left), int32(r.top), int32(r.left + 22), int32(r.top + 22)}
	fillRoundEdge(cv, box, colTrack, colButtonEdge, 6)
	if on {
		fillRound(cv, rect{box.Left + 5, box.Top + 5, box.Right - 5, box.Bottom - 5}, colPlay, 4)
	}
	drawText(cv, label, rect{int32(r.left + 34), int32(r.top), int32(r.right), int32(r.bottom)}, colCream, 15, fontNormal, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
}

func drawBar(cv canvas, r rect, done, total int64) {
	fillRoundEdge(cv, r, colTrack, colButtonEdge, 14)
	if total > 0 && done > 0 {
		f := float64(done) / float64(total)
		if f > 1 {
			f = 1
		}
		fillRound(cv, rect{r.Left + 2, r.Top + 2, r.Left + 2 + int32(float64(r.Right-r.Left-4)*f), r.Bottom - 2}, colTeal, 10)
	}
}

// ---- painting ----

func (u *installUI) paintBox(cv canvas, p buttonRect) {
	u.mu.Lock()
	defer u.mu.Unlock()
	label := func(text string, y int, col uintptr, size int32, weight uintptr) {
		drawText(cv, text, rect{int32(p.left + 24), int32(y), int32(p.right - 24), int32(y + 24)}, col, size, weight, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	}
	switch u.screen {
	case scrInstaller, scrChange:
		field, browse, c1, c2, c3, primary, secondary := formRects(p)
		title := tr("INSTALL HEX & HAGGLE")
		if u.screen == scrChange {
			title = tr("MOVE TO A NEW FOLDER")
		}
		if u.full {
			fillRoundEdge(cv, rc(p), colPanel, colPanelEdge, 16)
			drawText(cv, title, rect{int32(p.left + 24), int32(p.top + 8), int32(p.right - 24), int32(p.top + 44)}, colGold, 17, fontBold, dtLeft|dtVCenter|dtSingleLine)
		}
		label(tr("Install folder"), field.top-24, colAmber, 14, fontBold)
		drawInput(cv, field, u.path, tr("Type or paste a folder path"), true)
		drawButton(cv, browse, tr("Browse..."), false, true)
		if u.err != "" {
			label(u.err, field.bottom+4, colError, 14, fontNormal)
		} else if u.warn != "" {
			label(u.warn, field.bottom+4, colAmber, 14, fontNormal)
		}
		need := tr("checking...")
		if u.screen == scrChange {
			need = fmt.Sprintf(tr("%s (the game and launcher move there)"), humanSize(u.curSize))
		} else if u.needed > 0 {
			need = fmt.Sprintf(tr("about %s"), humanSize(u.needed))
			if u.migrate && u.legacyGame != "" {
				need = tr("nothing new to download")
			}
		}
		free := tr("unknown")
		if u.free > 0 {
			free = humanSize(u.free)
		}
		label(fmt.Sprintf(tr("Free space: %s      Needs: %s"), free, need), field.bottom+28, colCream, 14, fontNormal)
		if u.screen == scrInstaller {
			drawCheck(cv, c1, tr("Desktop shortcut"), u.desktop)
			drawCheck(cv, c2, menuLabel(), u.menu)
			if u.legacyGame != "" {
				drawCheck(cv, c3, fmt.Sprintf(tr("Move my existing game (%s) here instead of downloading it again"), humanSize(u.legacySize)), u.migrate)
			}
			drawButton(cv, primary, tr("Install"), true, u.err == "" && strings.TrimSpace(u.path) != "")
			drawButton(cv, secondary, tr("Run from here instead"), false, true)
		} else {
			drawButton(cv, primary, tr("Move here"), true, u.err == "" && strings.TrimSpace(u.path) != "")
			drawButton(cv, secondary, tr("Cancel"), false, true)
		}
	case scrConfirm:
		if u.full {
			fillRoundEdge(cv, rc(p), colPanel, colPanelEdge, 16)
			drawText(cv, tr("UNINSTALL HEX & HAGGLE"), rect{int32(p.left + 24), int32(p.top + 8), int32(p.right - 24), int32(p.top + 44)}, colGold, 17, fontBold, dtLeft|dtVCenter|dtSingleLine)
		}
		extra := confirmExtra()
		if extra > 0 { // Windows, 1.4.1+: the running exe stays and the user deletes it (no self-delete trick)
			label(tr("This removes the game and its shortcuts from:"), p.top+56, colCream, 16, fontNormal)
		} else { // Linux removes the binary too
			label(tr("This removes the game, the launcher and its shortcuts from:"), p.top+56, colCream, 16, fontNormal)
		}
		label(u.w.installRoot, p.top+84, colGold, 16, fontSemibold)
		if extra > 0 {
			label(tr("The launcher file stays; delete it yourself afterwards."), p.top+112, colAmber, 14, fontNormal)
		}
		label(tr("Your settings, tester ID and saved games are kept unless you tick the box."), p.top+116+extra, colMuted, 14, fontNormal)
		drawCheck(cv, buttonRect{p.left + 24, p.top + 150 + extra, p.right - 24, p.top + 172 + extra}, tr("Also delete settings and saved games"), u.purge)
		primary := buttonRect{p.left + 24, p.bottom - 64, p.left + 24 + 260, p.bottom - 16}
		drawDangerButton(cv, primary, tr("Uninstall"))
		drawButton(cv, buttonRect{primary.right + 16, primary.top, primary.right + 16 + 200, primary.bottom}, tr("Cancel"), false, true)
	case scrWork:
		label(u.msg, p.top+70, colCream, 20, fontSemibold)
		drawBar(cv, rect{int32(p.left + 24), int32(p.top + 120), int32(p.right - 24), int32(p.top + 140)}, u.done, u.tot)
		if u.tot > 0 {
			label(fmt.Sprintf(tr("%s of %s"), humanSize(u.done), humanSize(u.tot)), p.top+150, colMuted, 14, fontNormal)
		}
		if u.err != "" {
			label(u.err, p.top+190, colError, 14, fontNormal)
		}
	default: // the Install location panel
		if !u.w.installed {
			label(tr("Hex & Haggle is running from where the launcher file is; it is not installed."), p.top+70, colCream, 16, fontNormal)
			label(tr("Install it to choose a folder, get shortcuts and a normal Uninstall entry."), p.top+100, colMuted, 14, fontNormal)
			drawButton(cv, buttonRect{p.left + 24, p.top + 150, p.left + 24 + 260, p.top + 198}, tr("Install..."), true, true)
			break
		}
		size := tr("calculating...")
		if u.curSize > 0 {
			size = humanSize(u.curSize)
		}
		label(tr("Hex & Haggle is installed in:"), p.top+56, colMuted, 14, fontNormal)
		label(u.w.installRoot, p.top+82, colGold, 18, fontSemibold)
		label(fmt.Sprintf(tr("Size: %s      Free space: %s"), size, humanSize(freeSpace(u.w.installRoot))), p.top+114, colCream, 15, fontNormal)
		if u.err != "" {
			label(u.err, p.top+146, colError, 14, fontNormal)
		}
		change, open, uninstall := infoButtons(p)
		drawButton(cv, change, tr("Change..."), true, true)
		drawButton(cv, open, tr("Open folder"), false, true)
		drawDangerButton(cv, uninstall, tr("Uninstall"))
		label(tr("Change... moves the launcher and the game to another folder. Settings stay where they are."), p.top+250, colMuted, 13, fontNormal)
	}
}

func menuLabel() string {
	if runtime.GOOS == "windows" {
		return tr("Start menu entry")
	}
	return tr("Applications menu entry (also gives the Uninstall action)")
}

// pendingDelete is the downloaded file to ask about, but only once the game install has finished and PLAY or the
// tutorial is ready (T-1073: the question used to appear while "Getting the shop ready..." was still running).
func (u *installUI) pendingDelete() string {
	u.mu.Lock()
	file := u.downloaded
	u.mu.Unlock()
	if file == "" {
		return ""
	}
	u.w.mu.RLock()
	ready := u.w.ready
	u.w.mu.RUnlock()
	if !ready {
		return ""
	}
	return file
}

// paintOverlay draws the "delete the downloaded file?" question on top of the normal window.
func (u *installUI) paintOverlay(cv canvas, width, height int) {
	file := u.pendingDelete()
	if file == "" {
		return
	}
	box, yes, no := deleteDialogRects(width, height)
	fillRoundEdge(cv, rect{int32(box.left - 4), int32(box.top - 4), int32(box.right + 4), int32(box.bottom + 4)}, colBannerLine, colBannerLine, 22)
	fillRoundEdge(cv, rc(box), colBanner, colGold, 18)
	drawText(cv, tr("Delete the downloaded file?"), rect{int32(box.left + 20), int32(box.top + 16), int32(box.right - 20), int32(box.top + 56)}, colCream, 20, fontSemibold, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
	drawText(cv, file, rect{int32(box.left + 20), int32(box.top + 60), int32(box.right - 20), int32(box.top + 92)}, colMuted, 14, fontNormal, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
	drawButton(cv, yes, tr("Delete it"), true, true)
	drawButton(cv, no, tr("Keep it"), false, true)
}

func deleteDialogRects(width, height int) (box, yes, no buttonRect) {
	box = buttonRect{(width - 560) / 2, 230, (width + 560) / 2, 230 + 200}
	yes = buttonRect{box.left + 40, box.bottom - 70, box.left + 40 + 220, box.bottom - 20}
	no = buttonRect{box.right - 40 - 220, box.bottom - 70, box.right - 40, box.bottom - 20}
	return
}

// ---- clicks ----

// overlayClick handles the delete-downloaded-file question; true when it consumed the click.
func (u *installUI) overlayClick(width, height, x, y int) bool {
	file := u.pendingDelete()
	if file == "" {
		return false
	}
	_, yes, no := deleteDialogRects(width, height)
	if inside(yes, x, y) {
		u.mu.Lock()
		u.downloaded = ""
		u.mu.Unlock()
		go func() {
			for i := 0; i < 20; i++ { // the installer process may still be exiting
				if err := os.Remove(file); err == nil || os.IsNotExist(err) {
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
			u.w.invalidateAll()
		}()
	} else if inside(no, x, y) {
		u.mu.Lock()
		u.downloaded = ""
		u.mu.Unlock()
	}
	u.w.invalidateAll()
	return true
}

// click handles a click while a full-window screen is shown (coordinates are window coordinates).
func (u *installUI) click(width, height, x, y int) {
	u.clickBox(fullBox(width, height), x, y)
}

func (u *installUI) clickBox(p buttonRect, x, y int) {
	u.mu.Lock()
	screen := u.screen
	u.mu.Unlock()
	switch screen {
	case scrInstaller, scrChange:
		field, browse, c1, c2, c3, primary, secondary := formRects(p)
		switch {
		case inside(field, x, y):
		case inside(browse, x, y):
			go u.browse()
		case screen == scrInstaller && inside(c1, x, y):
			u.toggle(&u.desktop)
		case screen == scrInstaller && inside(c2, x, y):
			u.toggle(&u.menu)
		case screen == scrInstaller && inside(c3, x, y) && u.legacyGame != "":
			u.toggle(&u.migrate)
		case inside(primary, x, y):
			if screen == scrInstaller {
				go u.install()
			} else {
				go u.move()
			}
		case inside(secondary, x, y):
			if screen == scrInstaller {
				u.runFromHere()
			} else {
				u.mu.Lock()
				u.screen = scrInfo
				u.mu.Unlock()
				u.w.invalidateAll()
			}
		}
	case scrConfirm:
		primary := buttonRect{p.left + 24, p.bottom - 64, p.left + 24 + 260, p.bottom - 16}
		switch {
		case inside(buttonRect{p.left + 24, p.top + 150 + confirmExtra(), p.right - 24, p.top + 172 + confirmExtra()}, x, y):
			u.toggle(&u.purge)
		case inside(primary, x, y):
			go u.uninstall()
		case inside(buttonRect{primary.right + 16, primary.top, primary.right + 16 + 200, primary.bottom}, x, y):
			u.mu.Lock()
			full := u.full
			u.screen = scrInfo
			u.mu.Unlock()
			if full {
				os.Exit(0) // started from Windows Settings / the menu: cancelling closes the launcher
			}
			u.w.invalidateAll()
		}
	case scrWork:
	default:
		if !u.w.installed {
			if inside(buttonRect{p.left + 24, p.top + 150, p.left + 24 + 260, p.top + 198}, x, y) {
				u.w.soc.setView(viewInstall) // close the panel
				u.startInstaller(u.w.installRoot)
			}
			return
		}
		change, open, uninstall := infoButtons(p)
		switch {
		case inside(change, x, y):
			u.mu.Lock()
			u.screen, u.path, u.err, u.warn = scrChange, u.w.installRoot, "", ""
			u.mu.Unlock()
			go u.refreshInfo()
		case inside(open, x, y):
			openRunFolder(u.w.installRoot)
		case inside(uninstall, x, y):
			u.mu.Lock()
			u.screen = scrConfirm
			u.mu.Unlock()
			u.w.invalidateAll()
		}
	}
}

func (u *installUI) toggle(b *bool) {
	u.mu.Lock()
	*b = !*b
	u.mu.Unlock()
	u.w.invalidateAll()
}

func (u *installUI) browse() {
	u.mu.Lock()
	if u.browsing {
		u.mu.Unlock()
		return
	}
	u.browsing = true
	initial := u.path
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.browsing = false
		u.mu.Unlock()
	}()
	if !pickerAvailable() {
		u.mu.Lock()
		u.warn = tr("No folder picker found (install zenity or kdialog); type the path instead.")
		u.mu.Unlock()
		u.w.invalidateAll()
		return
	}
	if dir, ok := pickFolder(initial); ok {
		u.mu.Lock()
		u.path = dir
		u.mu.Unlock()
		u.refreshInfo()
	} else if pickFolderErr != nil {
		u.mu.Lock()
		u.warn = pickFolderErr.Error() + "; " + tr("type the path instead.")
		u.mu.Unlock()
		u.w.invalidateAll()
	}
}

// runFromHere leaves the installer and runs the launcher from where it is (not installed; the legacy layout keeps working).
func (u *installUI) runFromHere() {
	u.mu.Lock()
	u.screen, u.full = scrNone, false
	u.mu.Unlock()
	u.w.beginNormal(mustExecutable())
	u.w.invalidateAll()
}

func (u *installUI) fail(err error) {
	u.mu.Lock()
	u.err = tr(err.Error())
	u.mu.Unlock()
	u.w.invalidateAll()
}

func (u *installUI) progress(msg string) launcher.MoveProgress {
	return func(done, total int64) {
		u.mu.Lock()
		u.msg, u.done, u.tot = msg, done, total
		u.mu.Unlock()
		u.w.invalidate()
	}
}

// ---- actions ----

// install copies this launcher to the chosen folder, moves the old game there (or leaves the download to the installed copy),
// makes the shortcuts and the native uninstall entry, writes the marker last and starts the installed copy.
func (u *installUI) install() {
	u.mu.Lock()
	if u.screen != scrInstaller {
		u.mu.Unlock()
		return
	}
	dir, wantDesktop, wantMenu, migrate, legacy := filepath.Clean(strings.TrimSpace(u.path)), u.desktop, u.menu, u.migrate, u.legacyGame
	u.mu.Unlock()
	if _, err := launcher.CheckInstallDir(dir, pathRules()); err != nil {
		u.fail(err)
		return
	}
	u.mu.Lock()
	u.screen, u.full, u.err = scrWork, true, ""
	u.msg = tr("Installing Hex & Haggle...")
	u.mu.Unlock()
	u.w.invalidateAll()
	back := func(err error) {
		u.mu.Lock()
		u.screen = scrInstaller
		u.mu.Unlock()
		u.fail(err)
	}
	exe := mustExecutable()
	target, err := u.w.installFiles(exe, dir, wantDesktop, wantMenu, migrate, legacy, u.progress(tr("Moving your existing game...")))
	if err != nil {
		back(err)
		return
	}
	args := []string{}
	if !samePath(exe, target) {
		args = append(args, "--installed-from", exe)
	}
	if err := startProcess(target, args...); err != nil {
		back(fmt.Errorf("start the installed launcher: %w", err))
		return
	}
	os.Exit(0)
}

// installFiles does the whole install except starting the installed copy: launcher copy, game migration, settings, shortcuts,
// native uninstall entry, and the marker last (no marker means "not installed", so an interrupted install just runs again).
func (w *launcherWindow) installFiles(exe, dir string, wantDesktop, wantMenu, migrate bool, legacy string, progress launcher.MoveProgress) (string, error) {
	name := launcherFileName()
	target := filepath.Join(dir, name)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	if !samePath(exe, target) {
		if err := copyExecutable(exe, target); err != nil {
			return "", fmt.Errorf("copy the launcher: %w", err)
		}
	}
	if migrate && legacy != "" {
		if err := launcher.MoveTree(legacy, filepath.Join(dir, "game"), progress); err != nil {
			return "", fmt.Errorf("moving the game failed (click Install to continue where it stopped): %w", err)
		}
		_ = os.Remove(filepath.Dir(legacy)) // the old install folder, only if nothing else is in it
	}
	cfg := w.config
	cfg.InstallDir = dir
	if err := launcher.SaveConfig(w.configPath, cfg); err != nil {
		return "", err
	}
	marker := launcher.NewMarker(dir, name, LauncherVersion)
	marker.Shortcuts = createShortcuts(target, dir, wantDesktop, wantMenu)
	if err := registerNative(dir, name); err != nil {
		appendLog(w, "native uninstall entry: "+err.Error())
	}
	if err := launcher.WriteMarker(dir, marker); err != nil {
		return "", err
	}
	return target, nil
}

// move relocates the launcher and the game to the folder typed in the Change screen.
func (u *installUI) move() {
	u.mu.Lock()
	if u.screen != scrChange {
		u.mu.Unlock()
		return
	}
	newDir := filepath.Clean(strings.TrimSpace(u.path))
	u.mu.Unlock()
	w := u.w
	oldDir := w.installRoot
	if samePath(newDir, oldDir) {
		u.fail(errors.New(tr("that is already the install folder")))
		return
	}
	if rel, err := filepath.Rel(oldDir, newDir); err == nil && !strings.HasPrefix(rel, "..") {
		u.fail(errors.New(tr("the new folder can't be inside the old one")))
		return
	}
	if rel, err := filepath.Rel(newDir, oldDir); err == nil && !strings.HasPrefix(rel, "..") {
		u.fail(errors.New(tr("the new folder can't contain the old one")))
		return
	}
	if _, err := launcher.CheckInstallDir(newDir, pathRules()); err != nil {
		u.fail(err)
		return
	}
	w.mu.RLock()
	busy := w.busy || w.playing
	w.mu.RUnlock()
	if busy {
		u.fail(errors.New(tr("wait until the update has finished and the game is closed")))
		return
	}
	u.mu.Lock()
	u.screen, u.err, u.msg = scrWork, "", tr("Moving Hex & Haggle...")
	u.mu.Unlock()
	w.invalidateAll()
	if err := w.moveInstall(oldDir, newDir, u.progress(tr("Moving the game..."))); err != nil {
		u.mu.Lock()
		u.screen = scrChange
		u.mu.Unlock()
		u.fail(fmt.Errorf("%v (choose Move here again to continue where it stopped)", err))
	}
}

// uninstall removes the install, with the user's choice about settings and saves.
func (u *installUI) uninstall() {
	u.mu.Lock()
	purge := u.purge
	u.screen, u.msg, u.err = scrWork, tr("Uninstalling Hex & Haggle..."), ""
	u.mu.Unlock()
	u.w.invalidateAll()
	startUninstall(u.w.installRoot, purge, false)
}

// ---- moving (also used to resume) ----

type moveJournal struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func (w *launcherWindow) journalPath() string { return filepath.Join(w.appRoot, "move-pending.json") }

// moveInstall moves the install and restarts from the new place.
func (w *launcherWindow) moveInstall(oldDir, newDir string, progress launcher.MoveProgress) error {
	newExe, err := w.moveFiles(oldDir, newDir, progress)
	if err != nil {
		return err
	}
	if err := startProcess(newExe, "--after-move", oldDir); err != nil {
		return fmt.Errorf("start the launcher in the new folder: %w", err)
	}
	os.Exit(0)
	return nil
}

// moveFiles moves the game, then copies the launcher, writes the new marker, updates the shortcuts and the uninstall entry. The
// journal lets an interrupted move continue (MoveTree is idempotent); it is removed once the new marker exists. The old
// launcher and marker are removed later by the relaunched launcher (cleanupOldInstall).
func (w *launcherWindow) moveFiles(oldDir, newDir string, progress launcher.MoveProgress) (string, error) {
	data, _ := json.Marshal(moveJournal{From: oldDir, To: newDir})
	if err := os.WriteFile(w.journalPath(), data, 0600); err != nil {
		return "", err
	}
	if err := launcher.MoveTree(filepath.Join(oldDir, "game"), filepath.Join(newDir, "game"), progress); err != nil {
		return "", err
	}
	name := launcherFileName()
	marker, ok := launcher.ReadMarker(oldDir)
	if ok && marker.Launcher != "" {
		name = marker.Launcher
	} else {
		marker = launcher.NewMarker(newDir, name, LauncherVersion)
	}
	newExe := filepath.Join(newDir, name)
	if err := copyExecutable(mustExecutable(), newExe); err != nil {
		return "", fmt.Errorf("copy the launcher: %w", err)
	}
	marker.Dir, marker.LauncherVersion = newDir, LauncherVersion
	updateShortcuts(marker.Shortcuts, newExe)
	w.config.InstallDir = newDir
	if err := launcher.SaveConfig(w.configPath, w.config); err != nil {
		return "", err
	}
	if err := registerNative(newDir, name); err != nil {
		appendLog(w, "native uninstall entry: "+err.Error())
	}
	if !samePath(oldDir, newDir) {
		unregisterNative(oldDir) // the old folder's entry; the new folder has its own
	}
	if err := launcher.WriteMarker(newDir, marker); err != nil {
		return "", err
	}
	_ = os.Remove(w.journalPath())
	return newExe, nil
}

// resumeMove continues a move that was interrupted (the journal is still there and the old folder still holds the marker).
func (w *launcherWindow) resumeMove() bool {
	data, err := os.ReadFile(w.journalPath())
	if err != nil {
		return false
	}
	var j moveJournal
	if json.Unmarshal(data, &j) != nil || j.From == "" || j.To == "" {
		_ = os.Remove(w.journalPath())
		return false
	}
	if _, ok := launcher.ReadMarker(j.From); !ok || !samePath(j.From, w.installRoot) {
		_ = os.Remove(w.journalPath()) // the move finished, or this install is somewhere else
		return false
	}
	u := w.inst
	u.mu.Lock()
	u.screen, u.msg = scrWork, fmt.Sprintf(tr("Continuing the move to %s..."), j.To)
	u.mu.Unlock()
	w.invalidateAll()
	go func() {
		if err := w.moveInstall(j.From, j.To, u.progress(tr("Continuing the move..."))); err != nil {
			u.mu.Lock()
			u.screen = scrInfo
			u.mu.Unlock()
			u.fail(err)
			_ = os.Remove(w.journalPath())
		}
	}()
	return true
}

// cleanupOldInstall runs in the relaunched launcher after a move: it removes what the old install folder still holds of ours
// (the old launcher, the marker, partial downloads) and the folder if it is empty. Other files are left alone.
func cleanupOldInstall(oldDir string) {
	plan := launcher.PlanUninstall(oldDir)
	if _, ok := launcher.ReadMarker(oldDir); !ok {
		return
	}
	for i := 0; i < 30; i++ { // the old launcher may still be exiting
		if _, err := launcher.RunUninstall(plan, nil); err == nil {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func copyExecutable(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0755); err != nil {
		return err
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	tmp := to + ".new"
	if err := os.WriteFile(tmp, data, 0755); err != nil {
		return err
	}
	_ = os.Remove(to)
	return os.Rename(tmp, to)
}

func appendLog(w *launcherWindow, line string) {
	f, err := os.OpenFile(filepath.Join(w.appRoot, "launcher.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s install: %s\n", time.Now().Format("2006-01-02 15:04:05"), line)
}

// ---- finishing an uninstall (shared) ----

// finishUninstall removes the install folder's files (retrying while the old launcher exits), the shortcuts and the native
// entry, and with purge the settings and saves. report is called with the final message.
func finishUninstall(dir string, purge bool) (left int, err error) {
	plan := launcher.PlanUninstall(dir)
	stopInstallProcesses(dir) // the launcher and the game may still be running
	time.Sleep(500 * time.Millisecond)
	for i := 0; i < 40; i++ { // processes may need a moment to let go of their files
		left, err = launcher.RunUninstall(plan, nil)
		if err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	for _, s := range plan.Marker.Shortcuts {
		_ = os.Remove(s)
	}
	removeNativeExtras()
	unregisterNative(dir)
	if purge {
		home, _ := os.UserHomeDir()
		for _, d := range launcher.UserDataFolders(runtime.GOOS, home, os.Getenv) {
			_ = os.RemoveAll(d)
		}
	}
	return left, err
}

// confirmExtra is the extra height of the uninstall confirmation on Windows, which has one more line: since 1.4.1 the running
// exe is kept and the user deletes it. Linux removes the binary, so its text is unchanged.
func confirmExtra() int {
	if runtime.GOOS == "windows" {
		return 20
	}
	return 0
}
