package launcher

import (
	"fmt"
	"hash/fnv"
	"path/filepath"
	"strings"
)

// Native uninstall entries (T-1054). The values are built here (portable, testable); registry_windows.go writes them.

// UninstallKeyName is the subkey under HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall.
const UninstallKeyName = "HexHaggle"

// UninstallKeyForDir is the per-install subkey (c16: a second install in another folder used to overwrite the single
// "HexHaggle" entry, so the first install lost its uninstall). Stable for a folder, case and slash style ignored.
func UninstallKeyForDir(dir string) string {
	norm := strings.ToLower(filepath.Clean(dir))
	h := fnv.New32a()
	_, _ = h.Write([]byte(norm))
	return fmt.Sprintf("%s_%08x", UninstallKeyName, h.Sum32())
}

// UninstallEntry holds the values of the Windows "Installed apps" entry.
type UninstallEntry struct {
	Strings map[string]string
	DWords  map[string]uint32
}

func BuildUninstallEntry(dir, launcherName, gameVersion string, sizeBytes int64) UninstallEntry {
	exe := filepath.Join(dir, launcherName)
	kb := sizeBytes / 1024
	if kb > 0xFFFFFFFF {
		kb = 0xFFFFFFFF
	}
	return UninstallEntry{
		Strings: map[string]string{
			"DisplayName":          "Hex & Haggle",
			"DisplayIcon":          exe + ",0",
			"DisplayVersion":       gameVersion,
			"Publisher":            "Hex & Haggle",
			"InstallLocation":      dir,
			"UninstallString":      fmt.Sprintf("\"%s\" --uninstall", exe),
			"QuietUninstallString": fmt.Sprintf("\"%s\" --uninstall --quiet", exe),
		},
		DWords: map[string]uint32{"EstimatedSize": uint32(kb), "NoModify": 1, "NoRepair": 1},
	}
}

// UserDataFolders are the settings and saves that an uninstall keeps unless the user ticks the box.
func UserDataFolders(goos, home string, env func(string) string) []string {
	if goos == "windows" {
		local, roaming := env("LOCALAPPDATA"), env("APPDATA")
		var out []string
		if local != "" {
			out = append(out, filepath.Join(local, "HexHaggleFriends"))
		}
		if roaming != "" {
			out = append(out, filepath.Join(roaming, "Godot", "app_userdata", "Hex & Haggle"))
		}
		return out
	}
	cfg, data := env("XDG_CONFIG_HOME"), env("XDG_DATA_HOME")
	if cfg == "" || !filepath.IsAbs(cfg) {
		cfg = filepath.Join(home, ".config")
	}
	if data == "" || !filepath.IsAbs(data) {
		data = filepath.Join(home, ".local", "share")
	}
	return []string{filepath.Join(cfg, "HexHaggleFriends"), filepath.Join(data, "HexHaggleFriends"), filepath.Join(data, "godot", "app_userdata", "Hex & Haggle")}
}
