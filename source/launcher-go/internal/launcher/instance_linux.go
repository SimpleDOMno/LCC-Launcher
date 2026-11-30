//go:build linux

package launcher

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
)

// T-1333: the process names come from /proc: the executable link when readable (own user's processes), else argv[0].
// /proc/<pid>/comm is cut to 15 characters, too short for HexAndHaggle.x86_64.
func platformProcesses() ([]ProcessInfo, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var out []ProcessInfo
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join("/proc", e.Name())
		name := ""
		if exe, err := os.Readlink(filepath.Join(dir, "exe")); err == nil {
			name = filepath.Base(exe)
		} else if cmd, err := os.ReadFile(filepath.Join(dir, "cmdline")); err == nil && len(cmd) > 0 {
			name = filepath.Base(string(bytes.SplitN(cmd, []byte{0}, 2)[0]))
		}
		if name != "" {
			out = append(out, ProcessInfo{PID: pid, Name: name})
		}
	}
	return out, nil
}
