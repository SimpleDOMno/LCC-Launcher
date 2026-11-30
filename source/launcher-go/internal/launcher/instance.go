package launcher

import (
	"os"
	"path/filepath"
	"strings"
)

// T-1333 (owner 2026-11-29): only one game instance per PC, solo or online. A second instance on the same PC risks the
// GTX-style freeze (two games share a 4-thread CPU). The launcher refuses every start (Play, Invite, Join, an accepted invite,
// the wait queue, the tutorial) while any game process runs, also one this launcher did not start (another launcher window,
// the exe started by hand, a shader-cache retry). The game has the same check in its own code (core/startup/
// single_instance_guard.gd, off until the release candidate) so it stays when the launcher goes.

// OneInstanceFaultCode is the fault code shown by the launcher and the game when a second instance is refused.
const OneInstanceFaultCode = "E-101"

// ProcessInfo is one running process: its id and its executable file name (no folder).
type ProcessInfo struct {
	PID  int
	Name string
}

// listProcesses lists the running processes of this PC (platform files; tests replace it).
var listProcesses = platformProcesses

// OtherGameRunning reports whether a process other than self runs the game executable gameExe (file name, case-insensitive,
// as Windows file names are).
func OtherGameRunning(procs []ProcessInfo, gameExe string, self int) bool {
	want := strings.ToLower(filepath.Base(gameExe))
	for _, p := range procs {
		if p.PID != self && strings.ToLower(filepath.Base(p.Name)) == want {
			return true
		}
	}
	return false
}

// GameRunning reports whether the game (this platform's GameExe) already runs on this PC. When the process list cannot be
// read it answers false: the launcher's own playing flag still blocks a second start of the game it started itself.
func GameRunning() bool {
	procs, err := listProcesses()
	if err != nil {
		return false
	}
	return OtherGameRunning(procs, CurrentPlatform().GameExe, os.Getpid())
}

// SetProcessListerForTest replaces the process list (tests only); it returns a function that restores the real one.
func SetProcessListerForTest(f func() ([]ProcessInfo, error)) func() {
	old := listProcesses
	listProcesses = f
	return func() { listProcesses = old }
}
