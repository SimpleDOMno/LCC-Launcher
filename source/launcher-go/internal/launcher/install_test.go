package launcher

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckInstallDirRules(t *testing.T) {
	root := t.TempDir()
	downloads := filepath.Join(root, "Downloads")
	home := filepath.Join(root, "home")
	os.MkdirAll(downloads, 0755)
	os.MkdirAll(home, 0755)
	r := PathRules{GOOS: CurrentPlatform().Name, Downloads: downloads, Home: home}
	if _, err := CheckInstallDir(downloads, r); err == nil || !strings.Contains(err.Error(), "Downloads") {
		t.Errorf("Downloads itself must be refused: %v", err)
	}
	if _, err := CheckInstallDir(home, r); err == nil {
		t.Error("home itself must be refused")
	}
	if _, err := CheckInstallDir("relative/dir", r); err == nil {
		t.Error("relative path must be refused")
	}
	if _, err := CheckInstallDir("", r); err == nil {
		t.Error("empty must be refused")
	}
	if w, err := CheckInstallDir(filepath.Join(downloads, "HexHaggle"), r); err != nil || w != "" {
		t.Errorf("a folder inside Downloads is fine: %q %v", w, err)
	}
	fresh := filepath.Join(root, "a", "b", "HexHaggle")
	if _, err := CheckInstallDir(fresh, r); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "a")); !os.IsNotExist(err) {
		t.Error("the writability check left folders behind")
	}
	write(t, filepath.Join(root, "file"), "x")
	if _, err := CheckInstallDir(filepath.Join(root, "file"), r); err == nil {
		t.Error("a file path must be refused")
	}
	if _, err := CheckInstallDir(filepath.Join(root, "file", "sub"), r); err == nil || !strings.Contains(err.Error(), "write") {
		t.Errorf("not writable must be refused: %v", err)
	}
	other := filepath.Join(root, "other")
	write(t, filepath.Join(other, "mine.txt"), "x")
	if w, err := CheckInstallDir(other, r); err != nil || !strings.Contains(w, "other files") {
		t.Errorf("foreign files warning: %q %v", w, err)
	}
}

func TestCheckInstallDirProgramFilesWarning(t *testing.T) {
	root := t.TempDir()
	pf := filepath.Join(root, "Program Files", "HexHaggle")
	w, err := CheckInstallDir(pf, PathRules{GOOS: "windows", Home: filepath.Join(root, "h")})
	if err != nil || !strings.Contains(w, "Program Files") {
		t.Errorf("want a Program Files warning, got %q %v", w, err)
	}
}

func TestMarkerRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if _, ok := ReadMarker(dir); ok {
		t.Fatal("no marker yet")
	}
	m := NewMarker(dir, "HexHaggleLauncher.exe", "1.4.0")
	m.Shortcuts = []string{"/x/Hex & Haggle.lnk"}
	if err := WriteMarker(dir, m); err != nil {
		t.Fatal(err)
	}
	got, ok := ReadMarker(dir)
	if !ok || got.Launcher != "HexHaggleLauncher.exe" || got.LauncherVersion != "1.4.0" || got.Dir != dir || len(got.Shortcuts) != 1 {
		t.Fatalf("%+v", got)
	}
	write(t, filepath.Join(dir, MarkerName), "{broken")
	if _, ok := ReadMarker(dir); ok {
		t.Error("a broken marker is no marker")
	}
}

func makeGame(t *testing.T, root string) {
	t.Helper()
	write(t, filepath.Join(root, "game", "HexAndHaggle.exe"), strings.Repeat("exe", 5000))
	write(t, filepath.Join(root, "game", "data", "a.pck"), strings.Repeat("pck", 7000))
	write(t, filepath.Join(root, "game", "plugins", "p.hhplugin"), "plugin")
	write(t, filepath.Join(root, "game", "plugins", "p.hhplugin.sig"), "sig")
	write(t, filepath.Join(root, "game", "notes", "screenshots", "run1", "x.png"), "png")
	rec := `{"version":"0.1.99","files":{"HexAndHaggle.exe":"x","data/a.pck":"y"},"plugins":[{"id":"p","version":"1.0.0","file":"plugins/p.hhplugin","signature_file":"plugins/p.hhplugin.sig"}]}`
	write(t, filepath.Join(root, "game", "version.json"), rec)
}

func TestLegacyGameDir(t *testing.T) {
	root := t.TempDir()
	if LegacyGameDir(root) != "" {
		t.Error("empty root has no legacy game")
	}
	makeGame(t, root)
	if LegacyGameDir(root) != filepath.Join(root, "game") {
		t.Error("legacy game not found")
	}
}

func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			rel, _ := filepath.Rel(root, p)
			out[filepath.ToSlash(rel)] = hashFile(p)
		}
		return nil
	})
	return out
}

func TestMoveTreeRename(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "old", "game"), filepath.Join(root, "new", "game")
	makeGame(t, filepath.Join(root, "old"))
	want := snapshot(t, src)
	var last int64
	if err := MoveTree(src, dst, func(d, total int64) { last = d }); err != nil {
		t.Fatal(err)
	}
	if last == 0 {
		t.Error("no progress reported")
	}
	if got := snapshot(t, dst); len(got) != len(want) {
		t.Fatalf("moved %d of %d files", len(got), len(want))
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Error("old folder should be gone")
	}
}

func TestMoveTreeCopyVerifyResumeAndForeignFiles(t *testing.T) {
	root := t.TempDir()
	makeGame(t, filepath.Join(root, "old"))
	src, dst := filepath.Join(root, "old", "game"), filepath.Join(root, "new", "game")
	write(t, filepath.Join(dst, "user-file.txt"), "keep me") // dst exists and holds a foreign file: the copy path
	write(t, filepath.Join(src, "extra", "z.bin"), "zzz")
	want := snapshot(t, src)
	// A half-finished earlier move: one file already copied, one truncated, one stale partial file.
	write(t, filepath.Join(dst, "HexAndHaggle.exe"), strings.Repeat("exe", 5000))
	write(t, filepath.Join(dst, "data", "a.pck"), "truncated")
	write(t, filepath.Join(dst, "extra", "z.bin.hhpart"), "stale")
	if err := MoveTree(src, dst, nil); err != nil {
		t.Fatal(err)
	}
	got := snapshot(t, dst)
	for name, h := range want {
		if got[name] != h {
			t.Errorf("%s not identical after move", name)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "user-file.txt")); string(b) != "keep me" {
		t.Error("a foreign file in the destination was touched")
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Error("the old folder should be removed after verification")
	}
	if err := MoveTree(src, dst, nil); err != nil { // running it again after completion is a no-op
		t.Fatal(err)
	}
}

func TestMoveTreeKeepsSourceWhenCopyFails(t *testing.T) {
	root := t.TempDir()
	makeGame(t, filepath.Join(root, "old"))
	src, dst := filepath.Join(root, "old", "game"), filepath.Join(root, "new", "game")
	write(t, filepath.Join(dst, "x"), "x")
	os.MkdirAll(filepath.Join(dst, "HexAndHaggle.exe", "blocker"), 0755) // a folder where a file must go
	if err := MoveTree(src, dst, nil); err == nil {
		t.Fatal("expected a failure")
	}
	if n := len(snapshot(t, src)); n != 6 {
		t.Errorf("the source must stay complete after a failed move, has %d files", n)
	}
}

func TestMoveTreeRefusesInsideItself(t *testing.T) {
	root := t.TempDir()
	makeGame(t, root)
	if err := MoveTree(filepath.Join(root, "game"), filepath.Join(root, "game", "sub"), nil); err == nil {
		t.Error("moving into itself must fail")
	}
}

func TestUninstallPlanOnlyOurFiles(t *testing.T) {
	dir := t.TempDir()
	makeGame(t, dir)
	write(t, filepath.Join(dir, "HexHaggleLauncher.exe"), "L")
	write(t, filepath.Join(dir, ".downloads", "0.1.99", "a.part"), "p")
	if err := WriteMarker(dir, NewMarker(dir, "HexHaggleLauncher.exe", "1.4.0")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "my-notes.txt"), "mine")
	write(t, filepath.Join(dir, "game", "mod.cfg"), "user mod")
	plan := PlanUninstall(dir)
	names := map[string]bool{}
	for _, f := range plan.Files {
		rel, _ := filepath.Rel(dir, f)
		names[filepath.ToSlash(rel)] = true
	}
	for _, want := range []string{"HexHaggleLauncher.exe", "install.json", "game/version.json", "game/HexAndHaggle.exe", "game/data/a.pck", "game/plugins/p.hhplugin", "game/plugins/p.hhplugin.sig"} {
		if !names[want] {
			t.Errorf("plan lacks %s: %v", want, plan.Files)
		}
	}
	if names["my-notes.txt"] || names["game/mod.cfg"] {
		t.Errorf("plan must not list user files: %v", plan.Files)
	}
	if plan.Version != "0.1.99" {
		t.Errorf("version %q", plan.Version)
	}
	left, err := RunUninstall(plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	if left != 2 {
		t.Errorf("expected 2 user files left, got %d", left)
	}
	for _, kept := range []string{"my-notes.txt", "game/mod.cfg"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(kept))); err != nil {
			t.Errorf("user file %s removed", kept)
		}
	}
	for _, gone := range []string{"HexHaggleLauncher.exe", "install.json", "game/HexAndHaggle.exe", ".downloads", "game/notes", "game/data"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(gone))); !os.IsNotExist(err) {
			t.Errorf("%s should be removed", gone)
		}
	}
}

func TestUninstallRemovesFolderWhenOnlyOursAndSkipsRunningExe(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "HexHaggle")
	makeGame(t, dir)
	write(t, filepath.Join(dir, "HexHaggleLauncher.exe"), "L")
	WriteMarker(dir, NewMarker(dir, "HexHaggleLauncher.exe", "1.4.0"))
	plan := PlanUninstall(dir)
	exe := filepath.Join(dir, "HexHaggleLauncher.exe")
	if _, err := RunUninstall(plan, map[string]bool{exe: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(exe); err != nil {
		t.Error("the skipped (running) exe must stay for the second pass")
	}
	if _, err := RunUninstall(plan, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("an install folder holding only our files is removed")
	}
}

func TestUninstallEntryValues(t *testing.T) {
	e := BuildUninstallEntry(`C:\Games\HexHaggle`, "HexHaggleLauncher.exe", "0.1.99", 1500*1024*1024)
	exe := filepath.Join(`C:\Games\HexHaggle`, "HexHaggleLauncher.exe")
	want := map[string]string{"DisplayName": "Hex & Haggle", "DisplayVersion": "0.1.99", "Publisher": "Hex & Haggle",
		"InstallLocation": `C:\Games\HexHaggle`, "DisplayIcon": exe + ",0",
		"UninstallString": `"` + exe + `" --uninstall`, "QuietUninstallString": `"` + exe + `" --uninstall --quiet`}
	for k, v := range want {
		if e.Strings[k] != v {
			t.Errorf("%s = %q, want %q", k, e.Strings[k], v)
		}
	}
	if e.DWords["EstimatedSize"] != 1500*1024 || e.DWords["NoModify"] != 1 || e.DWords["NoRepair"] != 1 {
		t.Errorf("%v", e.DWords)
	}
}

func TestUserDataFolders(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	win := UserDataFolders("windows", "", env(map[string]string{"LOCALAPPDATA": `C:\L`, "APPDATA": `C:\R`}))
	if len(win) != 2 || !strings.HasSuffix(win[0], "HexHaggleFriends") || !strings.Contains(win[1], "Hex & Haggle") {
		t.Errorf("%v", win)
	}
	lin := UserDataFolders("linux", "/home/u", env(nil))
	if len(lin) != 3 || filepath.ToSlash(lin[0]) != "/home/u/.config/HexHaggleFriends" {
		t.Errorf("%v", lin)
	}
}
