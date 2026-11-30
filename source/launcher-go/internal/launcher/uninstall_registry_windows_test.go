//go:build windows

package launcher

import (
	"testing"

	"hexhagglelauncher/internal/winapi"
)

// Uses a TEST key, never the real Uninstall key.
const testDir = `C:\Games\HexHaggle`
const testUninstallParent = `Software\HexHaggleTest\Uninstall`

func TestRegistryEntryWriteRefreshDelete(t *testing.T) {
	t.Cleanup(func() { _ = DeleteUninstallEntry(testUninstallParent, testDir) })
	e := BuildUninstallEntry(`C:\Games\HexHaggle`, "HexHaggleLauncher.exe", "0.1.99", 10*1024*1024)
	if err := WriteUninstallEntry(testUninstallParent, e); err != nil {
		t.Fatal(err)
	}
	for k, want := range e.Strings {
		if got, ok := ReadUninstallValue(testUninstallParent, testDir, k); !ok || got != want {
			t.Errorf("%s = %q (%v), want %q", k, got, ok, want)
		}
	}
	if got, _ := ReadUninstallValue(testUninstallParent, testDir, "EstimatedSize"); got != "10240" {
		t.Errorf("EstimatedSize %q", got)
	}
	UpdateEstimatedSize(testUninstallParent, testDir, 20*1024*1024, "0.2.0")
	if got, _ := ReadUninstallValue(testUninstallParent, testDir, "EstimatedSize"); got != "20480" {
		t.Errorf("EstimatedSize after update %q", got)
	}
	if got, _ := ReadUninstallValue(testUninstallParent, testDir, "DisplayVersion"); got != "0.2.0" {
		t.Errorf("DisplayVersion after update %q", got)
	}
	if err := DeleteUninstallEntry(testUninstallParent, testDir); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadUninstallValue(testUninstallParent, testDir, "DisplayName"); ok {
		t.Error("key not deleted")
	}
	if err := DeleteUninstallEntry(testUninstallParent, testDir); err != nil {
		t.Errorf("deleting a missing key must succeed: %v", err)
	}
}

func TestTwoInstallFoldersKeepOwnEntries(t *testing.T) {
	a, b := `C:\Games\HexHaggleA`, `C:\Other\HexHaggleB`
	t.Cleanup(func() { _ = DeleteUninstallEntry(testUninstallParent, a); _ = DeleteUninstallEntry(testUninstallParent, b) })
	if err := WriteUninstallEntry(testUninstallParent, BuildUninstallEntry(a, "L.exe", "1", 1024)); err != nil {
		t.Fatal(err)
	}
	if err := WriteUninstallEntry(testUninstallParent, BuildUninstallEntry(b, "L.exe", "1", 1024)); err != nil {
		t.Fatal(err)
	}
	if got, _ := ReadUninstallValue(testUninstallParent, a, "InstallLocation"); got != a {
		t.Errorf("first install lost its entry: %q", got)
	}
	if got, _ := ReadUninstallValue(testUninstallParent, b, "InstallLocation"); got != b {
		t.Errorf("second install entry wrong: %q", got)
	}
	_ = DeleteUninstallEntry(testUninstallParent, b)
	if got, ok := ReadUninstallValue(testUninstallParent, a, "InstallLocation"); !ok || got != a {
		t.Error("uninstalling the second install removed the first one's entry")
	}
}

func TestLegacySharedKeyOfAnotherFolderSurvives(t *testing.T) {
	a, b := `C:\Games\HexHaggleA`, `C:\Other\HexHaggleB`
	k, err := winapi.CreateKey(testUninstallParent+`\`+UninstallKeyName, winapi.KeySetValue|winapi.KeyQueryValue)
	if err != nil {
		t.Fatal(err)
	}
	_ = k.SetString("InstallLocation", a)
	_ = k.SetString("DisplayName", "Hex & Haggle")
	k.Close()
	t.Cleanup(func() {
		_ = DeleteUninstallEntry(testUninstallParent, a)
		_ = DeleteUninstallEntry(testUninstallParent, b)
	})
	_ = WriteUninstallEntry(testUninstallParent, BuildUninstallEntry(b, "L.exe", "1", 1024))
	if got, _ := ReadUninstallValue(testUninstallParent, a, "InstallLocation"); got != a {
		t.Errorf("legacy entry of the first folder must survive a second install: %q", got)
	}
	_ = WriteUninstallEntry(testUninstallParent, BuildUninstallEntry(a, "L.exe", "1", 1024)) // upgrade of the first folder drops the legacy key
	if _, ok := readValue(testUninstallParent, UninstallKeyName, "DisplayName"); ok {
		t.Error("legacy key should be replaced by the per-folder key")
	}
}
