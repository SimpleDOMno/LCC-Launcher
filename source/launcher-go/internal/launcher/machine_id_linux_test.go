//go:build linux

package launcher

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxMachineIDReadsFirstAvailableFile(t *testing.T) {
	dir := t.TempDir()
	missing, second := filepath.Join(dir, "none"), filepath.Join(dir, "dbus-id")
	if err := os.WriteFile(second, []byte("abc123\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := linuxMachineIDFrom(missing, second)
	if err != nil || got != "abc123" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := linuxMachineIDFrom(missing); !errors.Is(err, ErrMachineIDNotImplemented) {
		t.Fatalf("no file: %v", err)
	}
}
