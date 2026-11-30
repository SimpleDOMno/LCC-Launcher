package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeWorkerThreadsNeverExceedsTheCPU(t *testing.T) {
	cases := map[int]int{1: 2, 2: 2, 3: 2, 4: 3, 6: 4, 8: 6, 12: 8, 16: 8, 32: 8}
	for cpu, want := range cases {
		got := safeWorkerThreads(cpu)
		if got != want {
			t.Errorf("safeWorkerThreads(%d) = %d, want %d", cpu, got, want)
		}
		if cpu >= 3 && got >= cpu {
			t.Errorf("safeWorkerThreads(%d) = %d leaves no thread for the game's main/render work", cpu, got)
		}
	}
}

func TestWriteThreadOverrideWritesGodotOverride(t *testing.T) {
	dir := t.TempDir()
	if err := writeThreadOverride(dir, 4); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "override.cfg"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if !strings.Contains(text, "[threading]") || !strings.Contains(text, "worker_pool/max_threads=3\n") {
		t.Fatalf("override.cfg = %q", text)
	}
	// a second start on another PC rewrites it, no temp file is left behind
	if err := writeThreadOverride(dir, 16); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(filepath.Join(dir, "override.cfg"))
	if !strings.Contains(string(b), "worker_pool/max_threads=8\n") {
		t.Fatalf("rewrite = %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "override.cfg.tmp")); !os.IsNotExist(err) {
		t.Fatal("temp file left behind")
	}
}

func TestWriteThreadOverrideFailsQuietlyOnAMissingFolder(t *testing.T) {
	if err := writeThreadOverride(filepath.Join(t.TempDir(), "missing"), 4); err == nil {
		t.Fatal("expected an error for a missing game folder")
	}
}
