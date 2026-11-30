package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"hexhagglelauncher/internal/launcher"
)

// LauncherVersion is compared with manifest.launcher.version for self-update; bump it for every published launcher.
// Release builds may override it with -ldflags "-X main.LauncherVersion=...".
var LauncherVersion = "1.7.5"

// The application logic shared by the Windows (Win32/GDI) and Linux (Gio) windows. Each platform provides:
//   platformDirs, uiLanguage, prepareGameCommand, afterInstall, openRunFolder, (w).notifyReady, (w).run, showStartupError.

type launcherWindow struct {
	// postStatus / postAll ask the platform window for a repaint (status area / everything); nil until the window exists.
	postStatus  func()
	postAll     func()
	native      uintptr // platform window handle (Windows HWND), 0 when unused
	throttle    repaintThrottle
	mu          sync.RWMutex
	status      string
	state       string
	file        string
	downloaded  int64         // T-1342: bytes of the whole update run (not of one file)
	total       int64         // bytes the whole update run fetches
	speed       float64       // moving average over ~5 s
	remaining   time.Duration // estimated time left; negative = still calculating
	ready       bool
	busy        bool
	playing     bool
	closed      bool
	client      *launcher.Client
	uploader    *launcher.RunUploader
	installRoot string
	runRoot     string
	appRoot     string
	testerID    string
	configPath  string
	config      launcher.Config
	text        launcher.LauncherText
	soc         *socialUI
	retry       *time.Timer // automatic retry after a failed update
	inst        *installUI
	started     bool // beginNormal ran (update and social are running)
	installed   bool // running from an install folder (install.json next to the exe)

	// T-1063: tutorial progress and badges mirrored from the game's user:// files (see tutorial_app.go)
	userDir string // test/proof override of the game's user folder; "" = the real one
	tut     launcher.TutorialProgress
	badges  launcher.Badges
	xp      launcher.PlayerXP // T-1085: the level shown on the profile
}

func runLauncher() error {
	configDir, dataDir, installDir, err := platformDirs()
	if err != nil {
		return err
	}
	for _, dir := range []string{configDir, dataDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return fmt.Errorf("create launcher settings folder: %w", err)
		}
	}
	exe, err := os.Executable()
	launcher.CleanupOldLauncher(exe)
	if err != nil {
		return err
	}
	configPath := filepath.Join(configDir, "launcher.cfg")
	loadPath := configPath
	shippedConfig := filepath.Join(filepath.Dir(exe), "launcher.cfg")
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		if _, shippedErr := os.Stat(shippedConfig); shippedErr == nil {
			loadPath = shippedConfig
		}
	}
	cfg, err := launcher.LoadConfig(loadPath)
	if err != nil {
		return fmt.Errorf("read launcher settings: %w", err)
	}
	if cfg.InstallDir == "" {
		cfg.InstallDir = installDir
	}
	legacyRoot := cfg.InstallDir // where a launcher from before the installer kept the game
	exeDir := filepath.Dir(exe)
	installed := false
	if m, ok := launcher.ReadMarker(exeDir); ok && strings.EqualFold(m.Launcher, filepath.Base(exe)) {
		installed = true
		if cfg.InstallDir != exeDir {
			cfg.InstallDir = exeDir
			loadPath = "" // save the new location below
		}
	}
	if loadPath != configPath {
		if err := launcher.SaveConfig(configPath, cfg); err != nil {
			return fmt.Errorf("save launcher settings: %w", err)
		}
	}
	runRoot := filepath.Join(cfg.InstallDir, "game", "notes", "screenshots")
	uploader := &launcher.RunUploader{
		RunRoot: runRoot, PendingRoot: filepath.Join(dataDir, "pending-uploads"),
		StatePath: filepath.Join(dataDir, "uploaded-runs.json"), BaseURL: cfg.UploadURL,
		FriendKey: cfg.FriendKey, HTTP: &http.Client{Timeout: 2 * time.Minute}, LogPath: filepath.Join(dataDir, "launcher.log"),
	}
	window := &launcherWindow{
		state: stateFirstRun, installRoot: cfg.InstallDir,
		runRoot: runRoot, appRoot: dataDir, testerID: cfg.TesterID, uploader: uploader, configPath: configPath, config: cfg,
		text: launcher.TextForLanguage(uiLanguage()),
	}
	window.status = window.text.FirstRun
	window.installed = installed
	window.inst = newInstallUI(window)
	window.soc = newSocialUI(window)
	window.loadProgress()
	window.client = &launcher.Client{
		BaseURL: cfg.BaseURL, InstallRoot: cfg.InstallDir, Version: "1.0.0", LauncherVersion: LauncherVersion, SelfPath: exe, LogPath: filepath.Join(dataDir, "launcher.log"),
		Status: window.reportStatus, Progress: window.reportProgress, Platform: launcher.CurrentPlatform(),
	}
	switch {
	case cli.uninstall:
		if !installed {
			return errors.New("this launcher is not installed (there is no install.json next to it), so there is nothing to uninstall")
		}
		if cli.quiet {
			startUninstall(exeDir, cli.purge, true)
			return nil
		}
		if headlessUninstall(exeDir) {
			return nil
		}
		window.installRoot = exeDir
		window.inst.startUninstallConfirm()
	case !installed && !cli.portable:
		window.inst.startInstaller(legacyRoot)
	}
	return window.run(exe)
}

// startup runs when the window exists: the installer / uninstall screens wait for the user, otherwise the normal start.
func (w *launcherWindow) startup(exe string) {
	if w.inst.fullScreen() {
		return
	}
	w.beginNormal(exe)
}

// beginNormal is the normal start: housekeeping after a move or an install, then update and social.
func (w *launcherWindow) beginNormal(exe string) {
	w.mu.Lock()
	again := w.started
	w.started = true
	w.mu.Unlock()
	if again {
		return
	}
	if w.installed {
		if cli.afterMove != "" {
			go cleanupOldInstall(cli.afterMove)
		}
		if cli.installedFrom != "" && !samePath(cli.installedFrom, exe) {
			if _, err := os.Stat(cli.installedFrom); err == nil {
				w.inst.mu.Lock()
				w.inst.downloaded = cli.installedFrom
				w.inst.mu.Unlock()
			}
		}
		if w.resumeMove() {
			return
		}
	}
	go w.prepareInstall(exe)
}

func (w *launcherWindow) prepareInstall(exe string) {
	w.mu.Lock()
	if w.retry != nil {
		w.retry.Stop()
		w.retry = nil
	}
	if w.busy {
		w.mu.Unlock()
		return
	}
	w.busy = true
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.busy = false
		w.mu.Unlock()
		w.invalidate()
	}()
	w.registerTester()
	w.soc.start()
	go w.syncProgress()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	if w.uploader.HasPending() {
		w.setStatus(stateUpdating, w.text.Sending)
		if err := w.uploader.RetryPending(ctx); err != nil {
			w.setStatus(stateUpdating, w.text.SavedRetry)
		}
	}
	cancel()
	ctx, cancel = context.WithTimeout(context.Background(), 30*time.Minute)
	err := w.client.Update(ctx)
	cancel()
	if errors.Is(err, launcher.ErrLauncherUpdated) {
		if cmd := exec.Command(exe); cmd.Start() == nil {
			os.Exit(0)
		}
		err = nil
	}
	if err != nil {
		w.updateFailed(err, exe)
		return
	}
	afterInstall(w, exe, true)
	if w.installed {
		refreshNativeSize(w.installRoot)
	}
	w.mu.Lock()
	w.ready = true
	w.state = stateReady
	w.status = w.text.Ready
	w.downloaded, w.total, w.speed, w.remaining, w.file = 1, 1, 0, 0, ""
	w.mu.Unlock()
	w.invalidateAll() // the delete question (if any) appears now
}

func (w *launcherWindow) registerTester() {
	if w.config.FriendKey != "" && w.config.TesterID != "" {
		return
	}
	w.setStatus(stateUpdating, w.text.Checking)
	machineID, err := launcher.MachineID()
	if err != nil {
		w.setStatus(stateOffline, w.text.Offline)
		return
	}
	pcName := os.Getenv("COMPUTERNAME")
	if pcName == "" {
		pcName, _ = os.Hostname()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	registration, err := launcher.Register(ctx, w.config.BaseURL, pcName, launcher.HashMachineID(machineID), &http.Client{Timeout: 20 * time.Second})
	cancel()
	if err != nil {
		w.setStatus(stateOffline, w.text.Offline)
		return
	}
	w.config.FriendKey, w.config.TesterID = registration.FriendKey, registration.TesterID
	if err := launcher.SaveConfig(w.configPath, w.config); err != nil {
		w.config.FriendKey, w.config.TesterID = "", ""
		w.setStatus(stateOffline, w.text.Offline)
		return
	}
	w.mu.Lock()
	w.testerID = registration.TesterID
	w.uploader.FriendKey = registration.FriendKey
	w.mu.Unlock()
	w.invalidate()
}

func (w *launcherWindow) reportStatus(value string) {
	lower := strings.ToLower(value)
	w.mu.Lock()
	switch {
	case strings.Contains(lower, "downloading"):
		w.state = stateDownloading
	case strings.Contains(lower, "checking") || strings.Contains(lower, "manifest") || strings.Contains(lower, "verifying"):
		w.state = stateUpdating
	}
	w.status = w.friendlyStatus(value)
	w.mu.Unlock()
	w.invalidate()
}

// reportProgress shows one report of the whole update run (T-1342): the bar is done/total of everything this run fetches, so it
// fills once from left to right instead of restarting for every file; the file name is only small secondary text.
func (w *launcherWindow) reportProgress(progress launcher.DownloadProgress) {
	w.mu.Lock()
	w.state = stateDownloading
	w.file = progress.File
	w.downloaded = progress.Downloaded
	w.total = progress.Total
	w.speed = progress.BytesPerSecond
	w.remaining = progress.Remaining
	w.status = w.text.Downloading
	w.mu.Unlock()
	w.invalidate()
}

func (w *launcherWindow) setStatus(state, status string) {
	w.mu.Lock()
	w.state, w.status = state, status
	w.mu.Unlock()
	w.invalidate()
}

func (w *launcherWindow) friendlyStatus(value string) string {
	lower := strings.ToLower(value)
	switch {
	case strings.Contains(lower, "download"):
		return w.text.Downloading
	case strings.Contains(lower, "manifest") || strings.Contains(lower, "check"):
		return w.text.Checking
	case strings.Contains(lower, "up to date"):
		return w.text.Ready
	default:
		return value
	}
}

// invalidateAll repaints the whole window (view changes, dialogs).
func (w *launcherWindow) invalidateAll() {
	w.mu.RLock()
	post, closed := w.postAll, w.closed
	w.mu.RUnlock()
	if post != nil && !closed {
		post()
	}
}

// invalidate repaints the area below the banner, throttled.
func (w *launcherWindow) invalidate() {
	w.mu.RLock()
	post, closed := w.postStatus, w.closed
	w.mu.RUnlock()
	if post != nil && !closed {
		w.throttle.Request(post)
	}
}

// retryInterval is how often a failed update is tried again by itself.
const retryInterval = 30 * time.Second

// updateFailed is the only reaction to a failed update or check: the launcher always runs the latest version and never starts an
// older build. It shows the reason, keeps PLAY disabled and retries by itself every 30 s (the Check again button retries at once).
func (w *launcherWindow) updateFailed(err error, exe string) {
	reason := err.Error()
	target := ""
	var ue *launcher.UpdateError
	if errors.As(err, &ue) {
		target, reason = ue.Target, ue.Err.Error()
	}
	msg := fmt.Sprintf(tr("Could not update: %s"), reason)
	if target != "" {
		msg = fmt.Sprintf(tr("Could not update to %s: %s"), target, reason)
	}
	w.mu.Lock()
	w.ready = false
	w.state = stateError
	w.status = msg + tr(" (retrying in 30 s; details: launcher.log)")
	if w.retry != nil {
		w.retry.Stop()
		w.retry = nil
	}
	if !w.closed {
		w.retry = time.AfterFunc(retryInterval, func() { w.prepareInstall(exe) })
	}
	w.mu.Unlock()
	w.invalidate()
}

// ensureLatest runs when PLAY (or Host/Join) is pressed: it asks the server for the current manifest (short timeout) and updates
// first when a newer build exists. Without a reachable server nothing is started.
// offlineOK (a solo launch, T-1119): when the update server cannot be reached, the verified installed build starts
// anyway; every other launch keeps the play-latest rule (friends must run the same version).
func (w *launcherWindow) ensureLatest(offlineOK bool) bool {
	w.setStatus(stateUpdating, w.text.Checking)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	upToDate, _, err := w.client.CheckLatest(ctx)
	cancel()
	exe := mustExecutable()
	if err != nil && offlineOK && w.client.VerifyInstalled() == nil {
		w.setStatus(stateOffline, w.offlineStartStatus())
		return true
	}
	if err != nil {
		w.updateFailed(fmt.Errorf("the update server can't be reached, so the game was not started: %w", err), exe)
		return false
	}
	if !upToDate {
		w.mu.Lock()
		w.ready = false
		w.mu.Unlock()
		ctx, cancel = context.WithTimeout(context.Background(), 30*time.Minute)
		err = w.client.Update(ctx)
		cancel()
		if errors.Is(err, launcher.ErrLauncherUpdated) {
			if cmd := exec.Command(exe); cmd.Start() == nil {
				os.Exit(0)
			}
			err = nil
		}
		if err != nil {
			w.updateFailed(err, exe)
			return false
		}
		w.mu.Lock()
		w.ready = true
		w.mu.Unlock()
		if w.installed {
			refreshNativeSize(w.installRoot)
		}
	}
	if err := w.client.VerifyInstalled(); err != nil {
		w.updateFailed(err, exe)
		return false
	}
	return true
}

// gamePath is the game executable inside the installed game folder.
func (w *launcherWindow) gamePath() string {
	return filepath.Join(w.installRoot, "game", launcher.CurrentPlatform().GameExe)
}

// gameRunning reports a game process already running on this PC (T-1333; tests replace it).
var gameRunning = launcher.GameRunning

// play starts the game; extra are additional arguments (--host, --join <spec>). It returns false when the game could not start now.
func (w *launcherWindow) play(extra ...string) bool {
	if !launcher.IsTutorialLaunch(extra) && w.gate().Locked {
		w.soc.setLine(gateMessage(w.gate())) // the last line of defence: every non-tutorial launch needs the finished tutorial
		return false
	}
	w.mu.Lock()
	if !w.ready || w.playing {
		w.mu.Unlock()
		return false
	}
	w.mu.Unlock()
	if gameRunning() { // T-1333: one game per PC, also one this launcher did not start (owner 2026-11-29: the freeze risk)
		w.soc.setLine(w.soc.text.CloseGame)
		return false
	}
	w.mu.Lock()
	if w.playing { // another click started it while the process list was read
		w.mu.Unlock()
		return false
	}
	w.playing = true
	game := w.gamePath()
	coopHost := w.config.CoopHost // T-1305: the co-op host switch goes to the game on every start
	runRoot, uploader := w.runRoot, w.uploader
	w.mu.Unlock()
	if !w.ensureLatest(launcher.AllowsOfflineStart(extra)) {
		w.mu.Lock()
		w.playing = false
		w.mu.Unlock()
		return false
	}
	if _, err := os.Stat(game); err != nil {
		w.mu.Lock()
		w.playing = false
		w.mu.Unlock()
		w.setStatus(stateError, w.text.Error)
		return false
	}
	_ = writeThreadOverrideForThisPC(filepath.Dir(game)) // T-1158: loading threads sized to this PC (never blocks playing)
	_ = os.Remove(launcher.GameStatusPath()) // the game writes a fresh launcher_status.json; never read a stale one
	before := folderSnapshot(runRoot)
	w.setStatus(statePlaying, w.text.Playing)
	cmd := prepareGameCommand(game, append(append([]string{"--friends-run"}, extra...), launcher.CoopHostArg(coopHost)))
	if err := cmd.Start(); err != nil {
		w.mu.Lock()
		w.playing = false
		w.mu.Unlock()
		w.setStatus(stateError, w.text.Error)
		return false
	}
	go func() {
		_ = cmd.Wait()
		w.soc.gameExited()
		go w.soc.leaveSession()
		w.mu.Lock()
		w.playing = false
		w.mu.Unlock()
		w.loadProgress()
		go w.syncProgress()
		go w.soc.presenceNow()
		time.Sleep(400 * time.Millisecond)
		names := newRunFolders(before, folderSnapshot(runRoot))
		if len(names) > 0 {
			w.setStatus(stateUpdating, w.text.Sending)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			err := uploader.UploadRuns(ctx, names)
			cancel()
			if err != nil {
				w.setStatus(stateOffline, w.text.SavedRetry)
				return
			}
		}
		w.setStatus(stateReady, w.text.Ready)
	}()
	return true
}

func mustExecutable() string {
	path, _ := os.Executable()
	return path
}

func folderSnapshot(root string) map[string]bool {
	out := map[string]bool{}
	entries, err := os.ReadDir(root)
	if err != nil {
		return out
	}
	for _, entry := range entries {
		if entry.IsDir() {
			out[entry.Name()] = true
		}
	}
	return out
}

func newRunFolders(before, after map[string]bool) []string {
	var names []string
	for name := range after {
		if !before[name] {
			names = append(names, name)
		}
	}
	return names
}
