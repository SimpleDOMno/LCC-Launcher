//go:build linux

package main

import (
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"hexhagglelauncher/internal/launcher"
)

func platformDirs() (configDir, dataDir, installDir string, err error) {
	configDir, dataDir, installDir = launcher.LinuxDirs()
	return configDir, dataDir, installDir, nil
}

func uiLanguage() string {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(name); v != "" && v != "C" && v != "POSIX" {
			return languageFromLocale(v)
		}
	}
	return "en"
}

// gameEnv is the game's environment: the game folder joins LD_LIBRARY_PATH so libsteam_api.so and the GodotSteam library load.
func gameEnv(base []string, gameDir string) []string {
	out := make([]string, 0, len(base)+1)
	found := false
	for _, kv := range base {
		if len(kv) > 16 && kv[:16] == "LD_LIBRARY_PATH=" {
			kv = "LD_LIBRARY_PATH=" + gameDir + ":" + kv[16:]
			found = true
		}
		out = append(out, kv)
	}
	if !found {
		out = append(out, "LD_LIBRARY_PATH="+gameDir)
	}
	return out
}

func prepareGameCommand(game string, args []string) *exec.Cmd {
	_ = os.Chmod(game, 0755)
	dir := filepath.Dir(game)
	cmd := exec.Command(game, args...)
	cmd.Dir = dir
	cmd.Env = gameEnv(os.Environ(), dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

//go:embed logo.png
var logoPNGData []byte

// afterInstall writes the desktop entry on first run. There is no firewall step on Linux. A failure never blocks playing.
func afterInstall(w *launcherWindow, exe string, announce bool) {
	if w.installed { // the installer made the entries; only repair the Exec path after a move
		if m, ok := launcher.ReadMarker(w.installRoot); ok {
			updateShortcuts(m.Shortcuts, exe)
		}
		return
	}
	removeOldDesktopEntry(launcher.XDGDataHome())
	_, _ = writeDesktopEntry(launcher.XDGDataHome(), exe, logoPNGData)
}

func (w *launcherWindow) notifyReady() { w.invalidateAll() }

func openRunFolder(path string) {
	if err := os.MkdirAll(path, 0700); err != nil {
		return
	}
	_ = exec.Command("xdg-open", path).Start()
}
