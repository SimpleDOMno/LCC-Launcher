package launcher

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// Platform describes what differs between the Windows and the Linux friends build: the signed manifest, the game
// executable, where the build files live on the server and the launcher binary used for self-update. Everything else
// (friends, presence, sessions, chat, invites) is platform independent and shared by both launchers.
type Platform struct {
	Name         string   // "windows" | "linux": sent to the server as the "platform" field
	ManifestPath string   // URL path of the signed manifest
	FilesPrefix  string   // URL path prefix (under /friends/) of the version folders, "" or "linux/"
	GameExe      string   // game executable inside the game folder
	LauncherPath string   // default launcher.path (relative to /friends/) for self-update
	LauncherURL  string   // where a too-old launcher is told to download the newest one
	ExecFiles    []string // game files that must be executable after install
}

func PlatformFor(goos string) Platform {
	if goos == "linux" {
		return Platform{Name: "linux", ManifestPath: "/friends/manifest-linux.json", FilesPrefix: "linux/", GameExe: "HexAndHaggle.x86_64",
			LauncherPath: "launcher/HexHaggleLauncher-linux-x86_64", LauncherURL: "/friends/launcher/HexHaggleLauncher-linux-x86_64",
			ExecFiles: []string{"HexAndHaggle.x86_64"}}
	}
	return Platform{Name: "windows", ManifestPath: "/friends/manifest.json", GameExe: "HexAndHaggle.exe",
		LauncherPath: "HexHaggleLauncher.exe", LauncherURL: "/friends/launcher/HexHaggleLauncher.exe"}
}

func CurrentPlatform() Platform { return PlatformFor(runtime.GOOS) }

// XDGDataHome and XDGConfigHome follow the XDG base directory spec (relative values are ignored).
func xdg(env, fallback string) string {
	if v := os.Getenv(env); v != "" && filepath.IsAbs(v) {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "."
	}
	return filepath.Join(home, fallback)
}

func XDGDataHome() string   { return xdg("XDG_DATA_HOME", filepath.Join(".local", "share")) }
func XDGConfigHome() string { return xdg("XDG_CONFIG_HOME", ".config") }

// LinuxDirs returns the config folder (launcher.cfg), the data folder (game, logs) and the default install dir.
func LinuxDirs() (configDir, dataDir, installDir string) {
	configDir = filepath.Join(XDGConfigHome(), "HexHaggleFriends")
	dataDir = filepath.Join(XDGDataHome(), "HexHaggleFriends")
	return configDir, dataDir, dataDir
}

// VersionMismatch returns a user message when a friend's game version differs from mine, "" when they match or one is
// unknown. The platform never matters: a Windows and a Linux build of the same version play together.
func VersionMismatch(mine, theirs string) string {
	if mine == "" || theirs == "" || mine == theirs {
		return ""
	}
	return "Your friend is on " + theirs + ", you are on " + mine + " – update first"
}

// PlatformTag is the small label shown next to a player or session ("Win", "Linux"), "" when unknown.
func PlatformTag(p string) string {
	switch p {
	case "windows":
		return "Win"
	case "linux":
		return "Linux"
	}
	return ""
}

// VersionMismatchTr is VersionMismatch in the launcher language (T-1056).
func VersionMismatchTr(lang, mine, theirs string) string {
	if VersionMismatch(mine, theirs) == "" {
		return ""
	}
	return fmt.Sprintf(Tr(lang, "Your friend is on %s, you are on %s – update first"), theirs, mine)
}
