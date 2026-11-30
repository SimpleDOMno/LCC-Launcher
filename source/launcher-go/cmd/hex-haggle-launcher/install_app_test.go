package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"hexhagglelauncher/internal/launcher"
)

func TestParseArgs(t *testing.T) {
	o := parseArgs([]string{"--uninstall", "--quiet"})
	if !o.uninstall || !o.quiet || o.purge {
		t.Errorf("%+v", o)
	}
	o = parseArgs([]string{"--finish-uninstall", "/x/y", "--purge", "--installed-from", "/dl/f", "--after-move", "/old", "--portable"})
	if o.finishUninstall != "/x/y" || !o.purge || o.installedFrom != "/dl/f" || o.afterMove != "/old" || !o.portable {
		t.Errorf("%+v", o)
	}
	if o := parseArgs(nil); o != (cliOptions{}) {
		t.Errorf("%+v", o)
	}
}

// sandbox points every user folder at a temp dir so tests never touch the real profile.
func sandbox(t *testing.T) (root string) {
	root = t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("USERPROFILE", filepath.Join(root, "home"))
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "local"))
	t.Setenv("APPDATA", filepath.Join(root, "roaming"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdgconfig"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "xdgdata"))
	t.Setenv("HH_DESKTOP_DIR", filepath.Join(root, "desktop"))
	return root
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func fakeGame(t *testing.T, root string) {
	writeFile(t, filepath.Join(root, "game", "HexAndHaggle.exe"), strings.Repeat("g", 4096))
	writeFile(t, filepath.Join(root, "game", "data.pck"), strings.Repeat("d", 4096))
	writeFile(t, filepath.Join(root, "game", "version.json"), `{"version":"0.1.99","files":{"HexAndHaggle.exe":"x","data.pck":"y"}}`)
}

func newTestWindow(t *testing.T, root string) *launcherWindow {
	appRoot := filepath.Join(root, "settings")
	os.MkdirAll(appRoot, 0755)
	w := &launcherWindow{appRoot: appRoot, configPath: filepath.Join(appRoot, "launcher.cfg"), config: launcher.DefaultConfig(), installRoot: filepath.Join(root, "legacy")}
	w.config.TesterID, w.config.FriendKey, w.config.Nickname = "T-1", "key", "Zed"
	w.inst = newInstallUI(w)
	return w
}

func TestInstallMigratesLegacyGameAndKeepsSettings(t *testing.T) {
	root := sandbox(t)
	legacy := filepath.Join(root, "legacy")
	fakeGame(t, legacy)
	w := newTestWindow(t, root)
	dir := filepath.Join(root, "Games", "HexHaggle")
	target, err := w.installFiles(mustExecutable(), dir, true, true, true, launcher.LegacyGameDir(legacy), nil)
	if err != nil {
		t.Fatal(err)
	}
	if target != filepath.Join(dir, launcherFileName()) {
		t.Errorf("target %s", target)
	}
	m, ok := launcher.ReadMarker(dir)
	if !ok || m.Launcher != launcherFileName() || len(m.Shortcuts) == 0 {
		t.Fatalf("marker %+v %v", m, ok)
	}
	for _, f := range []string{launcherFileName(), "game/HexAndHaggle.exe", "game/version.json", "install.json"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	if _, err := os.Stat(filepath.Join(legacy, "game")); !os.IsNotExist(err) {
		t.Error("the old game folder should have been moved away, not copied")
	}
	cfg, err := launcher.LoadConfig(w.configPath)
	if err != nil || cfg.InstallDir != dir || cfg.TesterID != "T-1" || cfg.FriendKey != "key" || cfg.Nickname != "Zed" {
		t.Errorf("settings must keep the tester id, nickname and key: %+v %v", cfg, err)
	}
	for _, s := range m.Shortcuts {
		if _, err := os.Stat(s); err != nil {
			t.Errorf("shortcut %s not created: %v", s, err)
		}
	}
	unregisterNative(dir)
}

func TestInstallIntoFolderWithOtherFilesAndUninstallKeepsThem(t *testing.T) {
	root := sandbox(t)
	w := newTestWindow(t, root)
	dir := filepath.Join(root, "Games")
	writeFile(t, filepath.Join(dir, "other-game", "save.dat"), "precious")
	writeFile(t, filepath.Join(dir, "readme.txt"), "mine")
	if _, err := w.installFiles(mustExecutable(), dir, false, false, false, "", nil); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "game", "HexAndHaggle.exe"), "x")
	writeFile(t, filepath.Join(dir, "game", "version.json"), `{"version":"0.1.99","files":{"HexAndHaggle.exe":"x"}}`)
	left, err := finishUninstall(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if left != 2 {
		t.Errorf("left %d, want the 2 foreign files", left)
	}
	for _, f := range []string{"other-game/save.dat", "readme.txt"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err != nil {
			t.Errorf("%s was removed", f)
		}
	}
	for _, f := range []string{launcherFileName(), "install.json", "game"} {
		if _, err := os.Stat(filepath.Join(dir, f)); !os.IsNotExist(err) {
			t.Errorf("%s should be gone", f)
		}
	}
}

func TestMoveFilesKeepsGameAndMovesLauncher(t *testing.T) {
	root := sandbox(t)
	w := newTestWindow(t, root)
	oldDir := filepath.Join(root, "Games", "HexHaggle")
	fakeGame(t, oldDir)
	if _, err := w.installFiles(mustExecutable(), oldDir, true, false, false, "", nil); err != nil {
		t.Fatal(err)
	}
	w.installRoot = oldDir
	newDir := filepath.Join(root, "Games2", "HexHaggle")
	var last int64
	newExe, err := w.moveFiles(oldDir, newDir, func(d, total int64) { last = d })
	if err != nil {
		t.Fatal(err)
	}
	_ = last
	m, ok := launcher.ReadMarker(newDir)
	if !ok || m.Dir != newDir {
		t.Fatalf("new marker %+v", m)
	}
	if _, err := os.Stat(newExe); err != nil {
		t.Error("launcher not copied")
	}
	if _, err := os.Stat(filepath.Join(newDir, "game", "data.pck")); err != nil {
		t.Error("game not moved")
	}
	if _, err := os.Stat(filepath.Join(oldDir, "game")); !os.IsNotExist(err) {
		t.Error("old game folder should be gone")
	}
	if _, err := os.Stat(w.journalPath()); !os.IsNotExist(err) {
		t.Error("the journal should be removed after the move")
	}
	cfg, _ := launcher.LoadConfig(w.configPath)
	if cfg.InstallDir != newDir {
		t.Errorf("config install_dir %q", cfg.InstallDir)
	}
	// the relaunched launcher removes what is left of the old install
	cleanupOldInstall(oldDir)
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Errorf("the old install folder should be cleaned up: %v", dirNames(oldDir))
	}
	if _, err := finishUninstall(newDir, false); err != nil {
		t.Fatal(err)
	}
}

func dirNames(dir string) []string {
	var out []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func TestUninstallKeepsSettingsAndSavesUnlessTicked(t *testing.T) {
	root := sandbox(t)
	w := newTestWindow(t, root)
	home, _ := os.UserHomeDir()
	folders := launcher.UserDataFolders(runtime.GOOS, home, os.Getenv)
	makeSettings := func() {
		for _, f := range folders {
			writeFile(t, filepath.Join(f, "keep.txt"), "settings or save")
		}
	}
	dir := filepath.Join(root, "Games", "HexHaggle")
	for _, purge := range []bool{false, true} {
		makeSettings()
		if _, err := w.installFiles(mustExecutable(), dir, false, false, false, "", nil); err != nil {
			t.Fatal(err)
		}
		if _, err := finishUninstall(dir, purge); err != nil {
			t.Fatal(err)
		}
		for _, f := range folders {
			_, err := os.Stat(filepath.Join(f, "keep.txt"))
			if purge && !os.IsNotExist(err) {
				t.Errorf("purge must delete %s", f)
			}
			if !purge && err != nil {
				t.Errorf("settings/saves %s must be kept: %v", f, err)
			}
		}
	}
}

func TestResumeMoveOnlyWhenOldFolderStillHoldsTheMarker(t *testing.T) {
	root := sandbox(t)
	w := newTestWindow(t, root)
	writeFile(t, w.journalPath(), `{"from":"`+filepath.ToSlash(filepath.Join(root, "gone"))+`","to":"x"}`)
	if w.resumeMove() {
		t.Error("a journal for a folder without a marker is stale")
	}
	if _, err := os.Stat(w.journalPath()); !os.IsNotExist(err) {
		t.Error("the stale journal should be deleted")
	}
}

func TestHumanSize(t *testing.T) {
	if humanSize(1536*1024*1024) != "1.5 GB" || humanSize(300*1024*1024) != "300 MB" || humanSize(0) != "0 MB" {
		t.Errorf("%s %s %s", humanSize(1536*1024*1024), humanSize(300*1024*1024), humanSize(0))
	}
}

// T-1073: the "Delete the downloaded file?" question waits until the game install has finished.
func TestDeleteQuestionWaitsForReady(t *testing.T) {
	w := newTestWindow(t, t.TempDir())
	w.inst.downloaded = "/tmp/HexHaggleLauncher.exe"
	if got := w.inst.pendingDelete(); got != "" {
		t.Fatalf("question shown while still installing: %q", got)
	}
	if w.inst.overlayClick(1000, 700, 500, 400) {
		t.Fatal("overlay swallowed a click before the install finished")
	}
	w.mu.Lock()
	w.ready = true
	w.mu.Unlock()
	if got := w.inst.pendingDelete(); got == "" {
		t.Fatal("question not shown once ready")
	}
}
