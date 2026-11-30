//go:build windows

package winapi

import (
	"os"
	"testing"
)

func TestKnownFoldersAndFreeSpace(t *testing.T) {
	for name, id := range map[string]GUID{"Desktop": FolderDesktop, "Downloads": FolderDownloads} {
		p, err := KnownFolderPath(id)
		if err != nil || p == "" {
			t.Errorf("%s: %q %v", name, p, err)
		}
	}
	if free, err := FreeBytesAvailable(os.TempDir()); err != nil || free == 0 {
		t.Errorf("free space %d %v", free, err)
	}
}

func TestRegistryRoundTripOnATestKey(t *testing.T) {
	const path = `Software\HexHaggleTest\WinapiTest` // never a real key
	t.Cleanup(func() { _ = DeleteKey(path) })
	k, err := CreateKey(path, KeySetValue|KeyQueryValue)
	if err != nil {
		t.Fatal(err)
	}
	if err := k.SetString("Name", "Hex & Haggle"); err != nil {
		t.Fatal(err)
	}
	if err := k.SetDWord("Size", 4242); err != nil {
		t.Fatal(err)
	}
	k.Close()
	k, err = OpenKey(path, KeyQueryValue)
	if err != nil {
		t.Fatal(err)
	}
	if s, _, isNum, err := k.Value("Name"); err != nil || isNum || s != "Hex & Haggle" {
		t.Errorf("Name = %q %v %v", s, isNum, err)
	}
	if _, n, isNum, err := k.Value("Size"); err != nil || !isNum || n != 4242 {
		t.Errorf("Size = %d %v %v", n, isNum, err)
	}
	if _, _, _, err := k.Value("Missing"); err != ErrNotExist {
		t.Errorf("missing value error %v", err)
	}
	k.Close()
	if err := DeleteKey(path); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenKey(path, KeyQueryValue); err != ErrNotExist {
		t.Errorf("deleted key opens: %v", err)
	}
}
