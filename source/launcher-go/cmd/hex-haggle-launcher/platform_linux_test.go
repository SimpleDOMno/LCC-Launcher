//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hexhagglelauncher/internal/launcher"
)

func TestLinuxDirsFollowXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xc")
	t.Setenv("XDG_DATA_HOME", "/tmp/xd")
	c, d, i, err := platformDirs()
	if err != nil || c != "/tmp/xc/HexHaggleFriends" || d != "/tmp/xd/HexHaggleFriends" || i != d {
		t.Fatalf("%q %q %q %v", c, d, i, err)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "/home/zed")
	c, d, _, _ = platformDirs()
	if c != "/home/zed/.config/HexHaggleFriends" || d != "/home/zed/.local/share/HexHaggleFriends" {
		t.Fatalf("defaults %q %q", c, d)
	}
	if got := launcher.GameStatusPath(); got != "/home/zed/.local/share/godot/app_userdata/Hex & Haggle/launcher_status.json" {
		t.Fatalf("status path %q", got)
	}
}

func TestGameEnvPrependsGameFolderToLibraryPath(t *testing.T) {
	got := gameEnv([]string{"A=1", "LD_LIBRARY_PATH=/usr/lib"}, "/g")
	if !strings.Contains(strings.Join(got, "|"), "LD_LIBRARY_PATH=/g:/usr/lib") {
		t.Fatalf("%v", got)
	}
	if got := gameEnv([]string{"A=1"}, "/g"); got[len(got)-1] != "LD_LIBRARY_PATH=/g" {
		t.Fatalf("%v", got)
	}
}

// The game is started from its own folder with --friends-run plus --host / --join <json> and the library path.
func TestPrepareGameCommandArgvEnvAndCwd(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.txt")
	game := filepath.Join(dir, "HexAndHaggle.x86_64")
	script := "#!/bin/sh\nprintf '%s\n' \"$@\" > " + out + "\necho \"LD=$LD_LIBRARY_PATH\" >> " + out + "\npwd >> " + out + "\n"
	if err := os.WriteFile(game, []byte(script), 0o644); err != nil { // not executable yet: prepareGameCommand fixes the mode
		t.Fatal(err)
	}
	spec := `{"type":"host","lan":"1.2.3.4:5"}`
	cmd := prepareGameCommand(game, append([]string{"--friends-run"}, launcher.JoinArgs([]byte(spec))...))
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(out)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 5 || lines[0] != "--friends-run" || lines[1] != "--join" || lines[2] != spec || !strings.HasPrefix(lines[3], "LD="+dir) || lines[4] != dir {
		t.Fatalf("%q", lines)
	}
}
