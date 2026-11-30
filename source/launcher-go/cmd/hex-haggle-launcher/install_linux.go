//go:build linux

package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"hexhagglelauncher/internal/launcher"
)

// Linux side of the installer (T-1054): default folders, folder picker (zenity, kdialog, else a text field), the .desktop
// entries with the Uninstall action, and the in-process uninstall (Linux can delete a running binary).

func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

func defaultInstallDir() string { return filepath.Join(homeDir(), "Games", "HexHaggle") }

// downloadsDir follows ~/.config/user-dirs.dirs (XDG_DOWNLOAD_DIR), default ~/Downloads.
func downloadsDir() string {
	home := homeDir()
	if f, err := os.Open(filepath.Join(launcher.XDGConfigHome(), "user-dirs.dirs")); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if strings.HasPrefix(line, "XDG_DOWNLOAD_DIR=") {
				v := strings.Trim(strings.TrimPrefix(line, "XDG_DOWNLOAD_DIR="), "\"")
				v = strings.ReplaceAll(v, "$HOME", home)
				if filepath.IsAbs(v) {
					return v
				}
			}
		}
	}
	return filepath.Join(home, "Downloads")
}

func freeSpace(path string) int64 {
	p := filepath.Clean(path)
	for p != "" {
		if _, err := os.Stat(p); err == nil {
			break
		}
		parent := filepath.Dir(p)
		if parent == p {
			break
		}
		p = parent
	}
	var st syscall.Statfs_t
	if syscall.Statfs(p, &st) != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

func haveCmd(name string) bool { _, err := exec.LookPath(name); return err == nil }

// pickerAvailable reports whether a graphical folder picker exists; otherwise the user types the path.
func pickerAvailable() bool { return portalAvailable() || haveCmd("zenity") || haveCmd("kdialog") }

func pickFolder(initial string) (string, bool) {
	start := initial
	for start != "" {
		if info, err := os.Stat(start); err == nil && info.IsDir() {
			break
		}
		if parent := filepath.Dir(start); parent != start {
			start = parent
		} else {
			start = ""
		}
	}
	if start == "" {
		start = homeDir()
	}
	if portalAvailable() {
		dir, ok, err := portalPickFolder("Choose the folder for Hex & Haggle", start)
		if err == nil {
			return dir, ok // chosen or cancelled by the user
		}
		// the portal failed: fall through to zenity / kdialog
	}
	var out []byte
	var err error
	switch {
	case haveCmd("zenity"):
		out, err = exec.Command("zenity", "--file-selection", "--directory", "--title=Choose the folder for Hex & Haggle", "--filename="+start+"/").Output()
	case haveCmd("kdialog"):
		out, err = exec.Command("kdialog", "--getexistingdirectory", start, "--title", "Choose the folder for Hex & Haggle").Output()
	default:
		return "", false
	}
	if err != nil {
		return "", false
	}
	dir := strings.TrimSpace(string(out))
	return dir, dir != ""
}

func clipboardText() string {
	for _, c := range [][]string{{"wl-paste", "-n"}, {"xclip", "-selection", "clipboard", "-o"}, {"xsel", "-b", "-o"}} {
		if haveCmd(c[0]) {
			if out, err := exec.Command(c[0], c[1:]...).Output(); err == nil {
				return string(out)
			}
		}
	}
	return ""
}

func desktopFolder() string {
	if d := os.Getenv("HH_DESKTOP_DIR"); d != "" {
		return d
	}
	if out, err := exec.Command("xdg-user-dir", "DESKTOP").Output(); err == nil {
		if d := strings.TrimSpace(string(out)); filepath.IsAbs(d) {
			return d
		}
	}
	return filepath.Join(homeDir(), "Desktop")
}

func refreshDesktopDatabase() {
	if haveCmd("update-desktop-database") {
		_ = exec.Command("update-desktop-database", filepath.Join(launcher.XDGDataHome(), "applications")).Run()
	}
	if haveCmd("gtk-update-icon-cache") {
		_ = exec.Command("gtk-update-icon-cache", "-q", "-t", filepath.Join(launcher.XDGDataHome(), "icons", "hicolor")).Run()
	}
}

// createShortcuts writes the applications-menu entry (with the Uninstall action), the icon and, when asked, a desktop copy.
func createShortcuts(exe, dir string, desktop, menu bool) []string {
	data := launcher.XDGDataHome()
	var made []string
	removeOldDesktopEntry(data)
	files, err := writeDesktopEntry(data, exe, logoPNGData)
	if err == nil && menu {
		made = append(made, files...)
	} else if len(files) == 2 {
		made = append(made, files[1]) // the icon is still used by the desktop copy
	}
	if desktop {
		icon := filepath.Join(data, "icons", "hicolor", "256x256", "apps", appID+".png")
		d := desktopFolder()
		if os.MkdirAll(d, 0755) == nil {
			path := filepath.Join(d, appID+".desktop")
			if os.WriteFile(path, []byte(desktopEntry(exe, icon)), 0755) == nil {
				made = append(made, path)
			}
		}
	}
	refreshDesktopDatabase()
	return made
}

// updateShortcuts rewrites our .desktop files for a launcher at exe (after a move or a launcher update).
func updateShortcuts(paths []string, exe string) {
	icon := ""
	for _, p := range paths {
		if strings.HasSuffix(p, ".png") {
			icon = p
		}
	}
	for _, p := range paths {
		if !strings.HasSuffix(p, ".desktop") {
			continue
		}
		if old, err := os.ReadFile(p); err == nil && isOurDesktopFile(string(old)) {
			if want := desktopEntry(exe, icon); string(old) != want {
				_ = os.WriteFile(p, []byte(want), 0755)
			}
		}
	}
}

func registerNative(dir, launcherName string) error { refreshDesktopDatabase(); return nil }
func refreshNativeSize(dir string)                  {}
func unregisterNative(string)                           { refreshDesktopDatabase() }

// removeNativeExtras deletes entries a previous layout may have left (they are ours by their WM class).
func removeNativeExtras() {
	data := launcher.XDGDataHome()
	removeOldDesktopEntry(data)
	path := filepath.Join(data, "applications", appID+".desktop")
	if b, err := os.ReadFile(path); err == nil && isOurDesktopFile(string(b)) {
		_ = os.Remove(path)
		_ = os.Remove(filepath.Join(data, "icons", "hicolor", "256x256", "apps", appID+".png"))
	}
}

func startProcess(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

// startUninstall removes the install in this process (Linux can delete the binary that is running) and exits.
func startUninstall(dir string, purge, quiet bool) {
	runFinishUninstall(dir, purge, quiet)
	os.Exit(0)
}

func runFinishUninstall(dir string, purge, quiet bool) {
	left, err := finishUninstall(dir, purge)
	msg := "Hex & Haggle was removed."
	if purge {
		msg += " Settings and saved games were deleted too."
	}
	if left > 0 {
		msg += fmt.Sprintf(" %d other file(s) in %s were not ours and were left there.", left, dir)
	}
	if err != nil {
		msg = "Hex & Haggle could not be removed completely: " + err.Error()
	}
	fmt.Println(msg)
	if !quiet && haveCmd("notify-send") {
		_ = exec.Command("notify-send", "Hex & Haggle", msg).Run()
	}
}

// headlessUninstall asks on the terminal when there is no display at all; it returns true when it handled the request.
func headlessUninstall(dir string) bool {
	if os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "" {
		return false
	}
	in := bufio.NewReader(os.Stdin)
	ask := func(q string) bool {
		fmt.Print(q + " [y/N] ")
		line, _ := in.ReadString('\n')
		return strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "y")
	}
	if !ask("Remove Hex & Haggle from " + dir + "?") {
		return true
	}
	runFinishUninstall(dir, ask("Also delete settings and saved games?"), true)
	return true
}

// stopInstallProcesses ends the launcher and the game when they run from the install folder (this process excepted).
func stopInstallProcesses(dir string) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	prefix := filepath.Clean(dir) + "/"
	for _, e := range entries {
		pid := 0
		if _, err := fmt.Sscanf(e.Name(), "%d", &pid); err != nil || pid <= 0 || pid == os.Getpid() {
			continue
		}
		if exe, err := os.Readlink(filepath.Join("/proc", e.Name(), "exe")); err == nil && strings.HasPrefix(exe, prefix) {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
	}
}

// pickFolderErr: the Windows picker reports a dialog that cannot open; here a failed picker falls back to the text field.
var pickFolderErr error
