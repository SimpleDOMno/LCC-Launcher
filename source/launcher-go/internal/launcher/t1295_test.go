package launcher

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// T-1295: single-pck install (0.3.12 style) -> packs release, with the launcher keeping what did not change.
func TestOldSinglePckManifestThenPacks(t *testing.T) {
	m := newModServer(t)
	old := map[string][]byte{"HexAndHaggle.exe": blob(1, 400), "HexAndHaggle.pck": blob(2, 6000), "steam_api64.dll": blob(3, 90)}
	m.release("0.3.12", 0, old)
	root := t.TempDir()
	c := m.client(root)
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	m.meta["packs/world.pck"] = FileEntry{Pack: "world"}
	m.meta["packs/audio.pck"] = FileEntry{Pack: "audio"}
	packs := map[string][]byte{"HexAndHaggle.exe": old["HexAndHaggle.exe"], "HexAndHaggle.pck": blob(9, 300), "steam_api64.dll": old["steam_api64.dll"],
		"packs/world.pck": blob(4, 3000), "packs/audio.pck": blob(5, 2500), "packs.json": []byte("{}")}
	m.release("0.3.13", 0, packs)
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m.hits["HexAndHaggle.exe"] != 0 || m.hits["steam_api64.dll"] != 0 {
		t.Fatalf("unchanged files re-downloaded: %v", m.hits)
	}
	got, err := os.ReadFile(filepath.Join(root, "game", "packs", "audio.pck"))
	if err != nil || len(got) != 2500 {
		t.Fatalf("pack missing after migration: %v", err)
	}
	if fi, _ := os.Stat(filepath.Join(root, "game", "HexAndHaggle.pck")); fi.Size() != 300 {
		t.Fatalf("core pck not replaced: %d", fi.Size())
	}
}

// The staged copy of an unchanged pack is a hard link of the old file; replacing a CHANGED pack must never write into the old
// (linked) file, so a failed update leaves the previous install byte-identical.
func TestFailedUpdateKeepsOldInstallIntact(t *testing.T) {
	m := newModServer(t)
	m.meta["packs/a.pck"] = FileEntry{Pack: "a"}
	m.meta["packs/b.pck"] = FileEntry{Pack: "b"}
	v1 := map[string][]byte{"HexAndHaggle.exe": blob(1, 100), "packs/a.pck": blob(2, 700), "packs/b.pck": blob(3, 700)}
	m.release("1.0.1", 0, v1)
	root := t.TempDir()
	c := m.client(root)
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	v2 := map[string][]byte{"HexAndHaggle.exe": v1["HexAndHaggle.exe"], "packs/a.pck": blob(8, 700), "packs/b.pck": blob(9, 700)}
	m.release("1.0.2", 0, v2)
	// serve a corrupted b.pck: SHA-256 verification must fail and the old install must stay
	m.handler = func(w http.ResponseWriter, r *http.Request, name string, data []byte) bool {
		if name == "packs/b.pck" {
			bad := append([]byte(nil), data...)
			bad[5] ^= 0xff
			_, _ = w.Write(bad)
			return true
		}
		return false
	}
	if err := c.Update(context.Background()); err == nil {
		t.Fatal("corrupt download was accepted")
	}
	for name, want := range v1 {
		got, err := os.ReadFile(filepath.Join(root, "game", filepath.FromSlash(name)))
		if err != nil || string(got) != string(want) {
			t.Fatalf("old install changed after failed update: %s (%v)", name, err)
		}
	}
	if v, ok := InstalledVersion(root); !ok || v != "1.0.1" {
		t.Fatalf("installed version %q", v)
	}
}

func TestNotEnoughDiskSpaceStopsBeforeDownloading(t *testing.T) {
	m := newModServer(t)
	m.release("1.0.1", 0, map[string][]byte{"HexAndHaggle.exe": blob(1, 5000), "packs/a.pck": blob(2, 9000)})
	root := t.TempDir()
	c := m.client(root)
	c.FreeBytes = func(string) (int64, error) { return 1 << 20, nil } // 1 MiB free < 14 KB + 512 MiB margin
	err := c.Update(context.Background())
	if err == nil || !strings.Contains(err.Error(), "not enough free disk space") {
		t.Fatalf("expected a disk space error, got %v", err)
	}
	if m.hits["packs/a.pck"] != 0 || m.hits["HexAndHaggle.exe"] != 0 {
		t.Fatalf("downloaded despite the space check: %v", m.hits)
	}
	c.FreeBytes = func(string) (int64, error) { return 8 << 30, nil }
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestStaleDownloadsAndStagesAreRemoved(t *testing.T) {
	m := newModServer(t)
	m.release("1.0.1", 0, map[string][]byte{"HexAndHaggle.exe": blob(1, 100)})
	root := t.TempDir()
	stale := filepath.Join(root, ".downloads", "0.9.0", "packs", "old.pck.part")
	_ = os.MkdirAll(filepath.Dir(stale), 0700)
	_ = os.WriteFile(stale, []byte("x"), 0600)
	crashStage := filepath.Join(root, ".game-stage-123")
	_ = os.MkdirAll(crashStage, 0700)
	_ = os.WriteFile(filepath.Join(crashStage, "junk"), []byte("x"), 0600)
	if err := m.client(root).Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale partial download kept")
	}
	if _, err := os.Stat(crashStage); !os.IsNotExist(err) {
		t.Fatal("crashed staging folder kept")
	}
}

func TestSignatureFailureBlocksPackManifest(t *testing.T) {
	m := newModServer(t)
	m.meta["packs/a.pck"] = FileEntry{Pack: "a"}
	m.release("1.0.1", 0, map[string][]byte{"HexAndHaggle.exe": blob(1, 100), "packs/a.pck": blob(2, 500)})
	c := m.client(t.TempDir())
	other := newModServer(t) // different key: its public key cannot verify m's manifest
	c.PublicKeyPEM = other.pub
	if err := c.Update(context.Background()); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("manifest with a wrong signature was accepted: %v", err)
	}
	if m.hits["packs/a.pck"] != 0 {
		t.Fatal("downloaded files from an unsigned manifest")
	}
}

// A second start with an unchanged install must not hash the multi-GB packs again (record + size + mtime), yet a changed
// pack (same size, different content and a new mtime) must still be caught.
func TestFastVerifyTrustsRecordButCatchesChanges(t *testing.T) {
	m := newModServer(t)
	m.meta["packs/a.pck"] = FileEntry{Pack: "a"}
	m.release("1.0.1", 0, map[string][]byte{"HexAndHaggle.exe": blob(1, 100), "packs/a.pck": blob(2, 500)})
	root := t.TempDir()
	c := m.client(root)
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	up, _, err := c.CheckLatest(context.Background())
	if err != nil || !up {
		t.Fatalf("fresh install should be up to date: %v %v", up, err)
	}
	pack := filepath.Join(root, "game", "packs", "a.pck")
	data, _ := os.ReadFile(pack)
	data[3] ^= 0x55
	_ = os.WriteFile(pack, data, 0600) // same size, new mtime
	up, _, _ = c.CheckLatest(context.Background())
	if up {
		t.Fatal("modified pack not detected")
	}
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m.hits["packs/a.pck"] != 2 {
		t.Fatalf("repair should re-download the damaged pack once: %v", m.hits)
	}
}
