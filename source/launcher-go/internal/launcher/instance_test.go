package launcher

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// T-1333: the one-instance check finds the game by its executable name, never counts the asking process itself.
func TestT1333OtherGameRunning(t *testing.T) {
	procs := []ProcessInfo{{1, "explorer.exe"}, {7, "HexHaggleLauncher.exe"}, {42, "hexandhaggle.EXE"}}
	if !OtherGameRunning(procs, "HexAndHaggle.exe", 7) {
		t.Error("a game process with other letter case is a running game")
	}
	if OtherGameRunning(procs, "HexAndHaggle.exe", 42) {
		t.Error("the process itself is not another game")
	}
	if OtherGameRunning(procs[:2], "HexAndHaggle.exe", 7) {
		t.Error("no game process")
	}
	if !OtherGameRunning([]ProcessInfo{{9, "/opt/hh/game/HexAndHaggle.x86_64"}}, "HexAndHaggle.x86_64", 1) {
		t.Error("a full path counts by its file name")
	}
}

func TestT1333GameRunningUsesTheProcessList(t *testing.T) {
	game := CurrentPlatform().GameExe
	restore := SetProcessListerForTest(func() ([]ProcessInfo, error) { return []ProcessInfo{{os.Getpid() + 1, game}}, nil })
	if !GameRunning() {
		t.Error("game process in the list")
	}
	restore()
	restore = SetProcessListerForTest(func() ([]ProcessInfo, error) { return nil, errors.New("denied") })
	defer restore()
	if GameRunning() {
		t.Error("an unreadable process list must not block playing")
	}
}

// The real process list of this PC contains this test process under its own executable name.
func TestT1333RealProcessListSeesThisProcess(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("no process list on this platform")
	}
	procs, err := platformProcesses()
	if err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	for _, p := range procs {
		if p.PID == os.Getpid() {
			if !strings.EqualFold(p.Name, filepath.Base(exe)) {
				t.Errorf("own process listed as %q, want %q", p.Name, filepath.Base(exe))
			}
			if !OtherGameRunning(procs, filepath.Base(exe), os.Getpid()+100000) {
				t.Error("this process should count as a running copy for another pid")
			}
			return
		}
	}
	t.Errorf("own pid %d not in %d processes", os.Getpid(), len(procs))
}
