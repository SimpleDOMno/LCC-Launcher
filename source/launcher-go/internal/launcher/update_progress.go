package launcher

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// T-1342 (owner 2026-11-29): ONE progress bar for the whole update. Before, every file sent its own Downloaded/Total and the bar
// ran 0..100 % again for each file. Now the updater sums the bytes of everything this run fetches (only the files that are
// missing or changed: the same job list it downloads) and reports done/total of the whole run, a smoothed speed and the time left.

// DownloadProgress is one progress report of an update run.
type DownloadProgress struct {
	// File is the display name of the newest file still downloading (small secondary text only).
	File string
	// Downloaded / Total are bytes of the WHOLE run: bytes on disk that count towards the run (resumed .part bytes included) and
	// the sum of all files this run fetches. Downloaded never goes down during a run and never exceeds Total.
	Downloaded, Total int64
	// BytesPerSecond is the moving average over the last speedWindow (bytes received in this run only).
	BytesPerSecond float64
	// Remaining is the estimated time left; negative while still calculating (first warmup seconds or no speed yet).
	Remaining time.Duration
}

const (
	speedWindow   = 5 * time.Second        // moving-average window for the speed
	speedWarmup   = 2 * time.Second        // "calculating..." until the run has been going this long
	progressEvery = 200 * time.Millisecond // at most this many reports per second (plus one at every file end)
	sampleEvery   = 100 * time.Millisecond
)

type speedSample struct {
	at    time.Time
	bytes int64 // received in this run up to at
}

// updateTracker adds up the progress of all files of one run. All methods are safe for concurrent downloads.
type updateTracker struct {
	mu       sync.Mutex
	now      func() time.Time
	emit     func(DownloadProgress)
	total    int64
	size     map[string]int64
	credited map[string]int64 // per file: the most bytes it ever had on disk in this run (never lowered)
	done     int64            // sum of credited
	received int64            // bytes that came over the network in this run (speed source)
	start    time.Time
	samples  []speedSample
	lastEmit time.Time
	active   []string          // paths downloading now, in start order
	names    map[string]string // path -> display name
	lastFile string            // display name of the file that finished last (shown when none is active)
	finished bool
}

// newUpdateTracker starts a run over jobs. resumed returns the bytes already on disk for a job (a .part file from an earlier run);
// they count as done from the start but not as speed.
func newUpdateTracker(jobs []FileEntry, resumed func(FileEntry) int64, emit func(DownloadProgress), now func() time.Time) *updateTracker {
	if now == nil {
		now = time.Now
	}
	t := &updateTracker{now: now, emit: emit, size: map[string]int64{}, credited: map[string]int64{}, names: map[string]string{}}
	for _, j := range jobs {
		if j.Size <= 0 {
			continue
		}
		t.size[j.Path] = j.Size
		t.names[j.Path] = j.display()
		t.total += j.Size
		if resumed != nil {
			if n := resumed(j); n > 0 {
				t.credit(j.Path, n)
			}
		}
	}
	t.start = now()
	t.samples = []speedSample{{at: t.start}}
	return t
}

// credit raises the file's credited bytes to onDisk (capped at the file size); a smaller value (a restarted file) changes nothing,
// so a retried or resumed file neither double-counts nor moves the bar back. Caller holds mu (or is the constructor).
func (t *updateTracker) credit(path string, onDisk int64) {
	size, ok := t.size[path]
	if !ok {
		return
	}
	if onDisk > size {
		onDisk = size
	}
	if onDisk > t.credited[path] {
		t.done += onDisk - t.credited[path]
		t.credited[path] = onDisk
	}
}

// begin marks a file as downloading (its name becomes the secondary text).
func (t *updateTracker) begin(path string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.removeActive(path)
	t.active = append(t.active, path)
}

func (t *updateTracker) removeActive(path string) {
	for i, p := range t.active {
		if p == path {
			t.active = append(t.active[:i], t.active[i+1:]...)
			return
		}
	}
}

// advance records newBytes received for path, which now has onDisk bytes in its .part file.
func (t *updateTracker) advance(path string, onDisk, newBytes int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.credit(path, onDisk)
	t.received += newBytes
	t.report(false)
}

// finish records a verified file (all its bytes count).
func (t *updateTracker) finish(path string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.credit(path, t.size[path])
	t.removeActive(path)
	t.lastFile = t.names[path]
	t.report(true)
}

// tick re-reports without new bytes, so a stalled connection shows its speed falling instead of a frozen number.
func (t *updateTracker) tick() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.finished {
		t.report(true)
	}
}

// end stops ticking after the run.
func (t *updateTracker) end() {
	t.mu.Lock()
	t.finished = true
	t.mu.Unlock()
}

// report emits a snapshot (at most every progressEvery unless force). Caller holds mu, so reports are serialised.
func (t *updateTracker) report(force bool) {
	now := t.now()
	if last := t.samples[len(t.samples)-1]; now.Sub(last.at) >= sampleEvery {
		t.samples = append(t.samples, speedSample{at: now, bytes: t.received})
	}
	// Keep exactly one sample at or before the window start so the average always covers the full window once it exists.
	cut := now.Add(-speedWindow)
	for len(t.samples) > 1 && !t.samples[1].at.After(cut) {
		t.samples = t.samples[1:]
	}
	if t.emit == nil || (!force && now.Sub(t.lastEmit) < progressEvery) {
		return
	}
	t.lastEmit = now
	t.emit(t.snapshotAt(now))
}

func (t *updateTracker) snapshotAt(now time.Time) DownloadProgress {
	p := DownloadProgress{Downloaded: t.done, Total: t.total, Remaining: -1}
	p.File = t.lastFile
	if n := len(t.active); n > 0 {
		p.File = t.names[t.active[n-1]]
	}
	oldest := t.samples[0]
	if dt := now.Sub(oldest.at).Seconds(); dt > 0 {
		p.BytesPerSecond = float64(t.received-oldest.bytes) / dt
	}
	switch {
	case t.done >= t.total:
		p.Remaining = 0
	case now.Sub(t.start) >= speedWarmup && p.BytesPerSecond > 0:
		secs := float64(t.total-t.done) / p.BytesPerSecond
		if secs > float64(math.MaxInt64/int64(time.Second)) {
			secs = float64(math.MaxInt64 / int64(time.Second))
		}
		p.Remaining = time.Duration(secs * float64(time.Second))
	}
	return p
}

// snapshot is the current state (tests and the final report).
func (t *updateTracker) snapshot() DownloadProgress {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.snapshotAt(t.now())
}

// partBytes is the resume probe used by the updater: the size of a usable .part file of the job (0 when absent or too big).
func (c *Client) partBytes(version string) func(FileEntry) int64 {
	return func(e FileEntry) int64 {
		info, err := os.Stat(filepath.Join(c.InstallRoot, ".downloads", version, filepath.FromSlash(e.Path)+".part"))
		if err != nil || info.Size() > e.Size {
			return 0
		}
		return info.Size()
	}
}

// emitProgress forwards a report to the Progress callback (nil-safe).
func (c *Client) emitProgress(p DownloadProgress) {
	if c.Progress != nil {
		c.Progress(p)
	}
}

// ---- player text ----

// SizeText is a byte count for progress text: "850 KB", "4.2 MB", "123 MB", "1.4 GB".
func SizeText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 10<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n > 0:
		return fmt.Sprintf("%.0f KB", math.Max(1, float64(n)/(1<<10)))
	}
	return "0 MB"
}

// SpeedText is "4.2 MB/s" (or "850 KB/s" below 1 MB/s).
func SpeedText(bytesPerSecond float64) string {
	if bytesPerSecond >= 1<<20 {
		return fmt.Sprintf("%.1f MB/s", bytesPerSecond/(1<<20))
	}
	return fmt.Sprintf("%.0f KB/s", bytesPerSecond/(1<<10))
}

// TimeLeftText words the time left: "calculating..." (negative), "less than a minute left", "about N min left",
// "about N h left" / "about N h M min left" (rounded to the nearest minute).
func TimeLeftText(lang string, d time.Duration) string {
	if d < 0 {
		return Tr(lang, "calculating...")
	}
	if d < time.Minute {
		return Tr(lang, "less than a minute left")
	}
	minutes := int64(math.Round(d.Minutes()))
	if minutes < 60 {
		return fmt.Sprintf(Tr(lang, "about %s min left"), strconv.FormatInt(minutes, 10))
	}
	h, m := minutes/60, minutes%60
	if m == 0 {
		return fmt.Sprintf(Tr(lang, "about %s h left"), strconv.FormatInt(h, 10))
	}
	return fmt.Sprintf(Tr(lang, "about %s h %s min left"), strconv.FormatInt(h, 10), strconv.FormatInt(m, 10))
}

// UpdateProgressLine is the one line under the bar: "123 MB of 450 MB  -  4.2 MB/s  -  about 1 min left"
// ("... -  calculating..." for the first seconds, only "450 MB of 450 MB" once everything is there).
func UpdateProgressLine(lang string, p DownloadProgress) string {
	if p.Total <= 0 {
		return ""
	}
	done := p.Downloaded
	if done > p.Total {
		done = p.Total
	}
	line := fmt.Sprintf(Tr(lang, "%s of %s"), SizeText(done), SizeText(p.Total))
	if done >= p.Total {
		return line
	}
	if p.Remaining < 0 || p.BytesPerSecond <= 0 {
		return line + "  -  " + TimeLeftText(lang, -1)
	}
	return line + "  -  " + SpeedText(p.BytesPerSecond) + "  -  " + TimeLeftText(lang, p.Remaining)
}
