// fakegame stands in for HexAndHaggle in launcher proofs: it logs its arguments and environment, writes the same
// user://launcher_status.json the real game writes ({"status":"hosting","join":{...}} for --host, "in_game" for --join) and
// stays alive for a while. Build it as HexAndHaggle.exe / HexAndHaggle.x86_64 for a proof manifest. Test tool only.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

func statusPath() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(os.Getenv("APPDATA"), "Godot", "app_userdata", "Hex & Haggle", "launcher_status.json")
	}
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "godot", "app_userdata", "Hex & Haggle", "launcher_status.json")
}

func main() {
	cwd, _ := os.Getwd()
	line := fmt.Sprintf("%s args=%q cwd=%s LD_LIBRARY_PATH=%s", time.Now().Format("15:04:05"), os.Args[1:], cwd, os.Getenv("LD_LIBRARY_PATH"))
	logPath := filepath.Join(filepath.Dir(statusPath()), "fakegame.log")
	_ = os.MkdirAll(filepath.Dir(statusPath()), 0o755)
	f, _ := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if f != nil {
		fmt.Fprintln(f, line)
		f.Close()
	}
	status := map[string]any{"status": "in_game", "join": nil}
	for i, a := range os.Args {
		if a == "--host" {
			status = map[string]any{"status": "hosting", "join": map[string]any{"type": "host", "lan": "127.0.0.1:24680", "steam_lobby": "fake"}}
		}
		if a == "--join" && i+1 < len(os.Args) {
			status = map[string]any{"status": "in_game", "join": nil}
		}
	}
	data, _ := json.Marshal(status)
	_ = os.WriteFile(statusPath(), data, 0o644)
	time.Sleep(45 * time.Second)
	_ = os.Remove(statusPath())
}
