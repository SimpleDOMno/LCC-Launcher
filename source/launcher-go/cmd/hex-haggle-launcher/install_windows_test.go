//go:build windows

package main

import (
	"path/filepath"

	"hexhagglelauncher/internal/launcher"
	"strings"
	"testing"
)

func isUnder(p, root string) bool {
	return strings.HasPrefix(strings.ToLower(p), strings.ToLower(root))
}

// Every test in this package writes the native uninstall entry under a TEST key, never the real Uninstall key.
func init() { uninstallParent = `Software\HexHaggleTest\Uninstall` }

func TestShortcutsGoToTheSandbox(t *testing.T) {
	root := sandbox(t)
	made := createShortcuts(mustExecutable(), "", true, true)
	if len(made) != 2 {
		t.Fatalf("want 2 shortcuts, got %v", made)
	}
	for _, p := range made {
		if !isUnder(p, root) {
			t.Errorf("%s is outside the sandbox", p)
		}
	}
}

// c16: a second install in another folder must not take over the first install's uninstall entry.
func TestSecondInstallKeepsFirstUninstallEntry(t *testing.T) {
	root := sandbox(t)
	w := newTestWindow(t, root)
	dirA, dirB := filepath.Join(root, "A", "HexHaggle"), filepath.Join(root, "B", "HexHaggle")
	for _, d := range []string{dirA, dirB} {
		if _, err := w.installFiles(mustExecutable(), d, false, false, false, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { unregisterNative(dirA); unregisterNative(dirB) })
	if got, _ := launcher.ReadUninstallValue(uninstallParent, dirA, "InstallLocation"); got != dirA {
		t.Errorf("first install entry points at %q, want %q", got, dirA)
	}
	if got, _ := launcher.ReadUninstallValue(uninstallParent, dirB, "InstallLocation"); got != dirB {
		t.Errorf("second install entry points at %q, want %q", got, dirB)
	}
	unregisterNative(dirB)
	if _, ok := launcher.ReadUninstallValue(uninstallParent, dirA, "DisplayName"); !ok {
		t.Error("removing the second install deleted the first one's entry")
	}
}
