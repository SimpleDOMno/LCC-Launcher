//go:build windows

package launcher

import (
	"path/filepath"
	"strconv"
	"strings"

	"hexhagglelauncher/internal/winapi"
)

// RealUninstallPath is where Settings > Apps and Programs and Features look (per user, no admin).
const RealUninstallPath = `Software\Microsoft\Windows\CurrentVersion\Uninstall`

// WriteUninstallEntry writes the entry under HKCU\<parentPath>\HexHaggle. Tests pass a HexHaggleTest path, never the real one.
// The key name comes from the entry's InstallLocation (UninstallKeyForDir), so every install folder has its own entry. The old
// single "HexHaggle" key is dropped when it belongs to this same folder (upgrade) and left alone when it belongs to another.
func WriteUninstallEntry(parentPath string, e UninstallEntry) error {
	dir := e.Strings["InstallLocation"]
	dropLegacyFor(parentPath, dir)
	k, err := winapi.CreateKey(parentPath+`\`+UninstallKeyForDir(dir), winapi.KeySetValue|winapi.KeyQueryValue)
	if err != nil {
		return err
	}
	defer k.Close()
	for name, v := range e.Strings {
		if err := k.SetString(name, v); err != nil {
			return err
		}
	}
	for name, v := range e.DWords {
		if err := k.SetDWord(name, v); err != nil {
			return err
		}
	}
	return nil
}

// keyFor returns the subkey that holds dir's entry: its own key, else the legacy shared key when that one is dir's.
func keyFor(parentPath, dir string) (string, bool) {
	if _, ok := readValue(parentPath, UninstallKeyForDir(dir), "DisplayName"); ok {
		return UninstallKeyForDir(dir), true
	}
	if loc, ok := readValue(parentPath, UninstallKeyName, "InstallLocation"); ok && sameDir(loc, dir) {
		return UninstallKeyName, true
	}
	return "", false
}

func sameDir(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func dropLegacyFor(parentPath, dir string) {
	if loc, ok := readValue(parentPath, UninstallKeyName, "InstallLocation"); ok && sameDir(loc, dir) {
		_ = winapi.DeleteKey(parentPath + `\` + UninstallKeyName)
	}
}

// UpdateEstimatedSize refreshes EstimatedSize (KB) and the version of dir's entry after a game update; a missing key is ignored.
func UpdateEstimatedSize(parentPath, dir string, sizeBytes int64, gameVersion string) {
	key, ok := keyFor(parentPath, dir)
	if !ok {
		return
	}
	k, err := winapi.OpenKey(parentPath+`\`+key, winapi.KeySetValue)
	if err != nil {
		return
	}
	defer k.Close()
	kb := sizeBytes / 1024
	if kb > 0xFFFFFFFF {
		kb = 0xFFFFFFFF
	}
	_ = k.SetDWord("EstimatedSize", uint32(kb))
	if gameVersion != "" {
		_ = k.SetString("DisplayVersion", gameVersion)
	}
}

// DeleteUninstallEntry removes dir's entry only (and succeeds when it is already gone); other installs keep theirs.
func DeleteUninstallEntry(parentPath, dir string) error {
	key, ok := keyFor(parentPath, dir)
	if !ok {
		return nil
	}
	err := winapi.DeleteKey(parentPath + `\` + key)
	if err == winapi.ErrNotExist {
		return nil
	}
	return err
}

// ReadUninstallValue reads a value of dir's entry.
func ReadUninstallValue(parentPath, dir, name string) (string, bool) {
	key, ok := keyFor(parentPath, dir)
	if !ok {
		return "", false
	}
	return readValue(parentPath, key, name)
}

func readValue(parentPath, key, name string) (string, bool) {
	k, err := winapi.OpenKey(parentPath+`\`+key, winapi.KeyQueryValue)
	if err != nil {
		return "", false
	}
	defer k.Close()
	text, number, isNumber, err := k.Value(name)
	if err != nil {
		return "", false
	}
	if isNumber {
		return strconv.FormatUint(uint64(number), 10), true
	}
	return text, true
}
