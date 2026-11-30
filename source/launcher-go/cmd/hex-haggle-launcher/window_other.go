//go:build !windows && !linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"

	"hexhagglelauncher/internal/launcher"
)

// The friends launcher has a Win32 window (window_windows.go) and a Gio window for Linux (window_linux.go). On other
// systems it only explains itself and exits non-zero so `go vet ./...` and `go test ./...` still work.
var errUnsupported = errors.New("the friends launcher runs on Windows and Linux only")

func platformDirs() (string, string, string, error) { return "", "", "", errUnsupported }
func uiLanguage() string                            { return "en" }
func prepareGameCommand(game string, args []string) *exec.Cmd {
	return exec.Command(game, args...)
}
func afterInstall(*launcherWindow, string, bool) {}
func openRunFolder(string)                       {}
func (w *launcherWindow) notifyReady()           {}
func (w *launcherWindow) run(string) error       { return errUnsupported }
func showStartupError(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

var _ = launcher.CurrentPlatform
