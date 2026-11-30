package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// T-1158: the game's project.godot fixes the Godot WorkerThreadPool at 8 threads for every PC. On a 4-thread CPU that is 8
// loading threads (plus the main, render and audio threads) on 4 cores: the GTX test PC hard-froze 5 times on 2026-11-22
// during loading, and loads sat 25 s "not responding". Godot reads override.cfg next to the game executable at start-up, so
// the launcher writes one with a pool sized to this machine before every start (an update removes files that are not in
// the manifest, so the file is written again each time). Repro tests on the 4-thread PC: 2 and 3 threads 14/14 clean.

// overrideFileName is the file Godot loads from the executable's folder after project.godot.
const overrideFileName = "override.cfg"

// safeWorkerThreads is the WorkerThreadPool size for a CPU with this many logical threads: one thread fewer on small CPUs
// (<= 4 threads), two fewer on bigger ones (the main and render threads keep a core), never under 2 and never above the
// project's own cap of 8 (T-1160 revisits the cap and an adaptive scheme before release).
func safeWorkerThreads(cpuThreads int) int {
	n := cpuThreads - 2
	if cpuThreads <= 4 {
		n = cpuThreads - 1
	}
	if n < 2 {
		n = 2
	}
	if n > 8 {
		n = 8
	}
	return n
}

// threadOverrideText is the override.cfg content for that pool size.
func threadOverrideText(threads int) string {
	return fmt.Sprintf("; Written by the Hex & Haggle launcher before each start (T-1158): loading threads sized to this PC.\n[threading]\n\nworker_pool/max_threads=%d\n", threads)
}

// writeThreadOverride writes override.cfg into the game folder for this machine. A failure never blocks playing.
func writeThreadOverride(gameDir string, cpuThreads int) error {
	path := filepath.Join(gameDir, overrideFileName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(threadOverrideText(safeWorkerThreads(cpuThreads))), 0644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// writeThreadOverrideForThisPC uses the logical threads this process may run on.
func writeThreadOverrideForThisPC(gameDir string) error {
	return writeThreadOverride(gameDir, runtime.NumCPU())
}
