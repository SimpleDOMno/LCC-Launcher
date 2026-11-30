//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hexhagglelauncher/internal/launcher"
)

// T-1067: Defender flagged launcher 1.4.0 (Trojan:Win32/Bearfoos.B!ml). These tests keep the replacements working and the
// malware-like patterns out of the Windows build.

func readLnkTarget(t *testing.T, lnk string) string {
	t.Helper()
	s, err := newShellLink()
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.load(lnk); err != nil {
		t.Fatal(err)
	}
	return s.target()
}

func TestNativeShortcutPointsAtTheLauncher(t *testing.T) {
	root := sandbox(t)
	exe := filepath.Join(root, "Games", "HexHaggle", "HexHaggleLauncher.exe")
	writeFile(t, exe, "exe")
	lnk := filepath.Join(root, "desktop", "Hex & Haggle.lnk")
	if err := writeLnk(lnk, exe); err != nil {
		t.Fatal(err)
	}
	if got := readLnkTarget(t, lnk); !strings.EqualFold(got, exe) {
		t.Errorf("shortcut target %q, want %q", got, exe)
	}
	moved := filepath.Join(root, "Other", "HexHaggleLauncher.exe")
	writeFile(t, moved, "exe")
	updateShortcuts([]string{lnk}, moved)
	if got := readLnkTarget(t, lnk); !strings.EqualFold(got, moved) {
		t.Errorf("after the move the target is %q, want %q", got, moved)
	}
}

func TestDesktopShortcutLeavesAForeignShortcutAlone(t *testing.T) {
	root := sandbox(t)
	other := filepath.Join(root, "elsewhere", "SomethingElse.exe")
	writeFile(t, other, "exe")
	lnk := filepath.Join(root, "desktop", "Hex & Haggle.lnk")
	if err := writeLnk(lnk, other); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(root, "portable", "HexHaggleLauncher.exe")
	writeFile(t, exe, "exe")
	if err := createDesktopShortcut(exe); err != errForeignShortcut {
		t.Fatalf("want errForeignShortcut, got %v", err)
	}
	if got := readLnkTarget(t, lnk); !strings.EqualFold(got, other) {
		t.Errorf("foreign shortcut was changed to %q", got)
	}
	_ = os.Remove(lnk)
	if err := createDesktopShortcut(exe); err != nil {
		t.Fatal(err)
	}
	if got := readLnkTarget(t, lnk); !strings.EqualFold(got, exe) {
		t.Errorf("new Desktop shortcut target %q", got)
	}
}

func TestUninstallKeepsOnlyTheRunningLauncher(t *testing.T) {
	root := sandbox(t)
	w := newTestWindow(t, root)
	dir := filepath.Join(root, "Games", "HexHaggle")
	exe := mustExecutable()
	target, err := w.installFiles(exe, dir, true, true, false, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "game", "HexAndHaggle.exe"), "x")
	writeFile(t, filepath.Join(dir, "game", "version.json"), `{"version":"0.1.99","files":{"HexAndHaggle.exe":"x"}}`)
	writeFile(t, target+".old", "previous launcher")
	left, kept, err := finishUninstallKeeping(dir, false, target)
	if err != nil {
		t.Fatal(err)
	}
	if left != 0 || !strings.EqualFold(kept, target) {
		t.Errorf("left %d kept %q, want 0 and %q", left, kept, target)
	}
	if _, err := os.Stat(target); err != nil {
		t.Errorf("the kept launcher is gone: %v", err)
	}
	for _, f := range []string{"install.json", "game", launcherFileName() + ".old"} {
		if _, err := os.Stat(filepath.Join(dir, f)); !os.IsNotExist(err) {
			t.Errorf("%s should be gone", f)
		}
	}
	for _, lnk := range []string{filepath.Join(root, "desktop", "Hex & Haggle.lnk"), filepath.Join(startMenuFolder(), "Hex & Haggle.lnk")} {
		if _, err := os.Stat(lnk); !os.IsNotExist(err) {
			t.Errorf("shortcut %s should be gone", lnk)
		}
	}
	if _, ok := launcher.ReadUninstallValue(uninstallParent, dir, "DisplayName"); ok {
		t.Error("uninstall entry still there")
	}
}

// TestNoMalwareLikePatternsInWindowsSources fails when a Windows source file starts a shell or script host again, re-adds the
// self-delete trick, or imports golang.org/x/sys/windows (its API table puts process-injection names into the exe).
func TestNoMalwareLikePatternsInWindowsSources(t *testing.T) {
	banned := []string{"powershell", "encodedcommand", "cmd.exe", "wscript", "cscript", "netsh", "movefileex", "rundll32",
		"mshta", "golang.org/x/sys/windows", "hidewindow", "currentversion\\run"}
	files, _ := filepath.Glob("*.go")
	more, _ := filepath.Glob("../../internal/*/*.go")
	for _, f := range append(files, more...) {
		if strings.HasSuffix(f, "_test.go") || strings.HasSuffix(f, "_linux.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		lower := strings.ToLower(string(data))
		for _, b := range banned {
			for _, line := range strings.Split(lower, "\n") {
				if strings.Contains(line, b) && !strings.HasPrefix(strings.TrimSpace(line), "//") {
					t.Errorf("%s uses %q: %s", f, b, strings.TrimSpace(line))
				}
			}
		}
	}
}
