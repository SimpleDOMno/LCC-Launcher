package launcher

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// T-1342 (owner 2026-11-29): one progress bar for the whole update with total size, speed and time left.

// t1342Server serves a signed manifest of files (mutable between runs) and lets a test change how a file is served.
type t1342Server struct {
	t       *testing.T
	mu      sync.Mutex
	key     *rsa.PrivateKey
	pub     []byte
	version string
	files   map[string][]byte
	hits    map[string]int
	// serve may answer a payload request itself (return true); attempt counts from 1 per file and run.
	serve  func(w http.ResponseWriter, r *http.Request, name string, data []byte, attempt int) bool
	server *httptest.Server
}

func newT1342Server(t *testing.T, version string, files map[string][]byte) *t1342Server {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	s := &t1342Server{t: t, key: key, pub: pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), version: version, files: files, hits: map[string]int{}}
	s.server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.server.Close)
	return s
}

func (s *t1342Server) manifest() ([]byte, []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := Manifest{Version: s.version, Channel: "friends", Launcher: LauncherMeta{MinVersion: "1.0.0"}}
	for p, b := range s.files {
		h := sha256.Sum256(b)
		m.Files = append(m.Files, FileEntry{Path: p, Size: int64(len(b)), SHA256: hex.EncodeToString(h[:])})
	}
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Path < m.Files[j].Path })
	body, _ := json.Marshal(m)
	d := sha256.Sum256(body)
	sig, _ := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, d[:])
	return body, sig
}

func (s *t1342Server) handle(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/friends/manifest.json":
		body, _ := s.manifest()
		_, _ = w.Write(body)
		return
	case "/friends/manifest.json.sig":
		_, sig := s.manifest()
		_, _ = w.Write(sig)
		return
	}
	s.mu.Lock()
	name := strings.TrimPrefix(r.URL.Path, "/friends/"+s.version+"/")
	data, ok := s.files[name]
	s.hits[name]++
	attempt := s.hits[name]
	serve := s.serve
	s.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	if serve != nil && serve(w, r, name, data, attempt) {
		return
	}
	serveRange(w, r, data, 0)
}

// serveRange answers a payload request (with Range support), writing chunk bytes at a time with pause between chunks.
func serveRange(w http.ResponseWriter, r *http.Request, data []byte, pause time.Duration) {
	start := 0
	if v := r.Header.Get("Range"); strings.HasPrefix(v, "bytes=") {
		_, _ = fmt.Sscanf(v, "bytes=%d-", &start)
	}
	w.Header().Set("Content-Length", fmt.Sprint(len(data)-start))
	if start > 0 {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(data)-1, len(data)))
		w.WriteHeader(http.StatusPartialContent)
	}
	const chunk = 16 * 1024
	for off := start; off < len(data); off += chunk {
		end := min(off+chunk, len(data))
		if _, err := w.Write(data[off:end]); err != nil {
			return
		}
		w.(http.Flusher).Flush()
		if pause > 0 {
			time.Sleep(pause)
		}
	}
}

// dropHalf sends the response header for the full body, half the bytes, then cuts the connection.
func dropHalf(w http.ResponseWriter, data []byte) {
	w.Header().Set("Content-Length", fmt.Sprint(len(data)))
	_, _ = w.Write(data[:len(data)/2])
	w.(http.Flusher).Flush()
	panic(http.ErrAbortHandler)
}

func (s *t1342Server) client(root string, record *progressLog) *Client {
	return &Client{BaseURL: s.server.URL, InstallRoot: root, PublicKeyPEM: s.pub, HTTP: s.server.Client(), Version: "1.0.0",
		Progress: record.add, SwapRetryDelay: time.Millisecond}
}

type progressLog struct {
	mu   sync.Mutex
	list []DownloadProgress
}

func (l *progressLog) add(p DownloadProgress) {
	l.mu.Lock()
	l.list = append(l.list, p)
	l.mu.Unlock()
}

func (l *progressLog) reset() []DownloadProgress {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.list
	l.list = nil
	return out
}

func payload(seed string, n int) []byte {
	return bytes.Repeat([]byte(seed), n/len(seed)+1)[:n]
}

// checkWholeRun asserts one run's reports: the same Total everywhere, Downloaded never down and never above Total, last = Total.
func checkWholeRun(t *testing.T, reports []DownloadProgress, wantTotal int64) {
	t.Helper()
	if len(reports) == 0 {
		t.Fatal("no progress reported")
	}
	var last int64 = -1
	for i, p := range reports {
		if p.Total != wantTotal {
			t.Fatalf("report %d: Total %d, want the whole run %d (%+v)", i, p.Total, wantTotal, p)
		}
		if p.Downloaded < last {
			t.Fatalf("report %d: bar went back from %d to %d", i, last, p.Downloaded)
		}
		if p.Downloaded > p.Total {
			t.Fatalf("report %d: Downloaded %d above Total %d", i, p.Downloaded, p.Total)
		}
		last = p.Downloaded
	}
	if end := reports[len(reports)-1]; end.Downloaded != wantTotal || end.Remaining != 0 {
		t.Fatalf("last report %+v, want %d of %d and nothing left", end, wantTotal, wantTotal)
	}
}

func TestT1342TotalIsTheSumOfOnlyTheChangedFiles(t *testing.T) {
	files := map[string][]byte{}
	sizes := []int{40_000, 90_000, 150_000, 61_000, 120_000, 77_000}
	var all int64
	for i, n := range sizes {
		files[fmt.Sprintf("packs/p%d.pck", i)] = payload(fmt.Sprintf("v1-%d-", i), n)
		all += int64(n)
	}
	files["HexAndHaggle.exe"] = payload("exe-v1-", 30_000)
	all += 30_000
	s := newT1342Server(t, "1.0.0", files)
	root := t.TempDir()
	log := &progressLog{}
	c := s.client(root, log)
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	checkWholeRun(t, log.reset(), all) // fresh install: every file
	// Release 2: two packs change, one is new, the rest stays.
	s.mu.Lock()
	s.version = "1.1.0"
	s.files["packs/p1.pck"] = payload("v2-1-", 95_000)
	s.files["packs/p4.pck"] = payload("v2-4-", 118_000)
	s.files["packs/new.pck"] = payload("v2-new-", 33_000)
	s.hits = map[string]int{}
	s.mu.Unlock()
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	checkWholeRun(t, log.reset(), 95_000+118_000+33_000)
	if len(s.hits) != 3 {
		t.Fatalf("downloaded %v, want only the 3 changed files", s.hits)
	}
}

func TestT1342BarIsMonotonicAcrossFileBoundaries(t *testing.T) {
	for _, parallel := range []int{1, 3} {
		t.Run(fmt.Sprintf("parallel%d", parallel), func(t *testing.T) {
			files := map[string][]byte{}
			var total int64
			for i := 0; i < 5; i++ {
				files[fmt.Sprintf("packs/p%d.pck", i)] = payload(fmt.Sprintf("m%d-", i), 160*1024)
				total += 160 * 1024
			}
			s := newT1342Server(t, "1.0.0", files)
			s.serve = func(w http.ResponseWriter, r *http.Request, _ string, data []byte, _ int) bool {
				serveRange(w, r, data, 25*time.Millisecond) // about 250 ms per file: several reports per file
				return true
			}
			log := &progressLog{}
			c := s.client(t.TempDir(), log)
			c.MaxParallel = parallel
			if err := c.Update(context.Background()); err != nil {
				t.Fatal(err)
			}
			reports := log.reset()
			checkWholeRun(t, reports, total)
			// The old bar restarted per file (Total = one file). Now reports past the first file's size exist.
			past, names := false, map[string]bool{}
			for _, p := range reports {
				past = past || p.Downloaded > 160*1024
				names[p.File] = true
			}
			if !past || len(reports) < 6 || len(names) < 2 {
				t.Fatalf("expected many whole-run reports across files: %d reports, files %v", len(reports), names)
			}
		})
	}
}

func TestT1342TrackerRetryNeverDoubleCountsOrGoesBack(t *testing.T) {
	now := time.Unix(1000, 0)
	clock := func() time.Time { return now }
	jobs := []FileEntry{{Path: "a", Size: 1000}, {Path: "b", Size: 500}}
	tr := newUpdateTracker(jobs, func(e FileEntry) int64 {
		if e.Path == "a" {
			return 300 // a .part from an earlier run
		}
		return 0
	}, nil, clock)
	step := func(want int64) {
		t.Helper()
		now = now.Add(150 * time.Millisecond)
		if got := tr.snapshot().Downloaded; got != want {
			t.Fatalf("Downloaded %d, want %d", got, want)
		}
	}
	step(300) // resumed bytes count from the start
	tr.advance("a", 600, 300)
	step(600)
	tr.advance("a", 100, 100) // retry restarted the file (server ignored Range): the bar holds
	step(600)
	tr.advance("a", 650, 550) // the restarted copy passes the old mark
	step(650)
	tr.advance("a", 5000, 10) // never above the file size
	step(1000)
	tr.finish("a")
	tr.finish("a") // a second finish adds nothing
	step(1000)
	tr.advance("b", 500, 500)
	tr.finish("b")
	step(1500)
	if p := tr.snapshot(); p.Total != 1500 || p.Remaining != 0 {
		t.Fatalf("end %+v", p)
	}
}

func TestT1342DroppedAndResumedDownloadsKeepTheBarMonotonic(t *testing.T) {
	files := map[string][]byte{
		"a.pck":            payload("resume-me-", 300_000),
		"b.pck":            payload("drop-me-", 400_000),
		"c.pck":            payload("no-range-", 250_000),
		"HexAndHaggle.exe": payload("exe-", 50_000),
	}
	s := newT1342Server(t, "1.0.0", files)
	s.serve = func(w http.ResponseWriter, r *http.Request, name string, data []byte, attempt int) bool {
		switch {
		case name == "b.pck" && attempt == 1:
			dropHalf(w, data) // the retry resumes with Range
		case name == "c.pck" && attempt == 1:
			dropHalf(w, data)
		case name == "c.pck":
			_, _ = w.Write(data) // this server ignores Range: the file starts again from 0
		default:
			serveRange(w, r, data, 5*time.Millisecond)
		}
		return true
	}
	root := t.TempDir()
	part := filepath.Join(root, ".downloads", "1.0.0", "a.pck.part")
	_ = os.MkdirAll(filepath.Dir(part), 0o755)
	if err := os.WriteFile(part, files["a.pck"][:120_000], 0o644); err != nil {
		t.Fatal(err)
	}
	log := &progressLog{}
	c := s.client(root, log)
	c.MaxParallel = 1
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	reports := log.reset()
	checkWholeRun(t, reports, 1_000_000)
	if reports[0].Downloaded != 120_000 {
		t.Fatalf("first report %+v: the resumed .part bytes should count at once", reports[0])
	}
	if s.hits["b.pck"] != 2 || s.hits["c.pck"] != 2 {
		t.Fatalf("expected one retry each for b and c: %v", s.hits)
	}
	for name, want := range files {
		if got, _ := os.ReadFile(filepath.Join(root, "game", name)); !bytes.Equal(got, want) {
			t.Fatalf("%s not installed correctly", name)
		}
	}
}

func TestT1342FailedRunKeepsFinishedFilesForTheRetry(t *testing.T) {
	files := map[string][]byte{"a.pck": payload("first-", 200_000), "b.pck": payload("second-", 100_000)}
	s := newT1342Server(t, "1.0.0", files)
	failB := true
	s.serve = func(w http.ResponseWriter, r *http.Request, name string, data []byte, _ int) bool {
		if name == "b.pck" && failB {
			http.Error(w, "gone", http.StatusForbidden) // not retried: the run fails after a.pck finished
			return true
		}
		return false
	}
	root := t.TempDir()
	log := &progressLog{}
	c := s.client(root, log)
	c.MaxParallel = 1
	if err := c.Update(context.Background()); err == nil {
		t.Fatal("first run should fail on b.pck")
	}
	first := log.reset()
	failB = false
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	second := log.reset()
	checkWholeRun(t, second, 300_000)
	if got := second[0].Downloaded; got != 200_000 {
		t.Fatalf("retry run starts at %d, want the finished a.pck (200000) counted at once; first run ended at %d", got, first[len(first)-1].Downloaded)
	}
	if s.hits["a.pck"] != 1 {
		t.Fatalf("a.pck fetched %d times, want once", s.hits["a.pck"])
	}
	if _, err := os.Stat(filepath.Join(root, ".downloads", "1.0.0")); !os.IsNotExist(err) {
		t.Fatalf("download cache left after the successful run: %v", err)
	}
	for name, want := range files {
		if got, _ := os.ReadFile(filepath.Join(root, "game", name)); !bytes.Equal(got, want) {
			t.Fatalf("%s not installed correctly", name)
		}
	}
}

func TestT1342SpeedIsSmoothedOverFiveSeconds(t *testing.T) {
	now := time.Unix(5000, 0)
	tr := newUpdateTracker([]FileEntry{{Path: "big", Size: 1 << 30}}, nil, nil, func() time.Time { return now })
	tr.begin("big")
	var onDisk int64
	run := func(seconds float64, rate int64, check func(p DownloadProgress, elapsed float64)) {
		steps := int(seconds * 10)
		for i := 1; i <= steps; i++ {
			now = now.Add(100 * time.Millisecond)
			n := rate / 10
			if i%2 == 0 { // jittery line: 50 % / 150 % chunks
				n = n / 2
			} else {
				n = n * 3 / 2
			}
			onDisk += n
			tr.advance("big", onDisk, n)
			if check != nil {
				check(tr.snapshot(), float64(i)/10)
			}
		}
	}
	const mb = 1 << 20
	run(10, 2*mb, func(p DownloadProgress, elapsed float64) {
		if elapsed < 1.9 && p.Remaining >= 0 {
			t.Fatalf("time left shown after %.1f s, want calculating first: %+v", elapsed, p)
		}
		if elapsed >= 5 && (p.BytesPerSecond < 1.8*mb || p.BytesPerSecond > 2.2*mb) {
			t.Fatalf("speed %.2f MB/s at %.1f s on a jittery 2 MB/s line, want smoothed near 2", p.BytesPerSecond/mb, elapsed)
		}
		if elapsed >= 2.1 && p.Remaining < 0 {
			t.Fatalf("still calculating after %.1f s: %+v", elapsed, p)
		}
	})
	// The line gets faster: the average moves over about 5 s instead of jumping.
	run(2.5, 6*mb, nil)
	if v := tr.snapshot().BytesPerSecond / mb; v < 3.5 || v > 4.5 {
		t.Fatalf("speed %.2f MB/s halfway into the change from 2 to 6, want about 4", v)
	}
	run(3, 6*mb, nil)
	if v := tr.snapshot().BytesPerSecond / mb; v < 5.7 || v > 6.3 {
		t.Fatalf("speed %.2f MB/s after 5.5 s at 6 MB/s, want about 6", v)
	}
	p := tr.snapshot()
	want := time.Duration(float64(p.Total-p.Downloaded) / p.BytesPerSecond * float64(time.Second))
	if diff := p.Remaining - want; diff < -time.Second || diff > time.Second {
		t.Fatalf("time left %s, want %s", p.Remaining, want)
	}
	// A stalled connection: ticks without bytes bring the speed down to 0 and the time left back to calculating.
	for i := 0; i < 60; i++ {
		now = now.Add(100 * time.Millisecond)
		tr.tick()
	}
	if p := tr.snapshot(); p.BytesPerSecond != 0 || p.Remaining >= 0 {
		t.Fatalf("after a 6 s stall: %+v, want speed 0 and calculating", p)
	}
}

func TestT1342TimeLeftWording(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{-1, "calculating..."},
		{0, "less than a minute left"},
		{59 * time.Second, "less than a minute left"},
		{60 * time.Second, "about 1 min left"},
		{89 * time.Second, "about 1 min left"},
		{91 * time.Second, "about 2 min left"},
		{59*time.Minute + 40*time.Second, "about 1 h left"},
		{75 * time.Minute, "about 1 h 15 min left"},
		{2*time.Hour + 20*time.Second, "about 2 h left"},
		{3*time.Hour + 7*time.Minute + 50*time.Second, "about 3 h 8 min left"},
	}
	for _, c := range cases {
		if got := TimeLeftText("en", c.d); got != c.want {
			t.Errorf("TimeLeftText(%s) = %q, want %q", c.d, got, c.want)
		}
	}
	if got := TimeLeftText("de", 75*time.Minute); got != "noch etwa 1 Std. 15 Min." {
		t.Errorf("German: %q", got)
	}
	const mb = 1 << 20
	line := UpdateProgressLine("en", DownloadProgress{Downloaded: 123 * mb, Total: 450 * mb, BytesPerSecond: 4.2 * mb, Remaining: 70 * time.Second})
	if line != "123 MB of 450 MB  -  4.2 MB/s  -  about 1 min left" {
		t.Errorf("line %q", line)
	}
	if line := UpdateProgressLine("en", DownloadProgress{Downloaded: 2 * mb, Total: 450 * mb, BytesPerSecond: 4.2 * mb, Remaining: -1}); line != "2.0 MB of 450 MB  -  calculating..." {
		t.Errorf("warmup line %q", line)
	}
	if line := UpdateProgressLine("en", DownloadProgress{Downloaded: 450 * mb, Total: 450 * mb}); line != "450 MB of 450 MB" {
		t.Errorf("done line %q", line)
	}
	if line := UpdateProgressLine("en", DownloadProgress{Downloaded: 1536 * mb, Total: 4608 * mb, BytesPerSecond: 600 * 1024, Remaining: 90 * time.Minute}); line != "1.5 GB of 4.5 GB  -  600 KB/s  -  about 1 h 30 min left" {
		t.Errorf("GB line %q", line)
	}
	if UpdateProgressLine("en", DownloadProgress{}) != "" {
		t.Error("no total should give no line")
	}
}

func TestT1342TranslationKeysExistInEveryLanguage(t *testing.T) {
	keys := []string{"less than a minute left", "about %s min left", "about %s h left", "about %s h %s min left", "calculating...", "%s of %s"}
	for _, lang := range SupportedLauncherLanguages() {
		for _, k := range keys {
			got := Tr(lang, k)
			if got == "" || (lang != "en" && got == k && k != "%s of %s") {
				t.Errorf("%s: %q has no translation", lang, k)
			}
			if strings.Count(got, "%s") != strings.Count(k, "%s") {
				t.Errorf("%s: %q -> %q changes the placeholders", lang, k, got)
			}
		}
		if line := UpdateProgressLine(lang, DownloadProgress{Downloaded: 1 << 20, Total: 8 << 20, BytesPerSecond: 1 << 20, Remaining: 7 * time.Minute}); strings.Contains(line, "%!") || strings.Contains(line, "%s") {
			t.Errorf("%s: broken line %q", lang, line)
		}
	}
}

func TestT1342SelfUpdateHasItsOwnBar(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(dir, "HexHaggleLauncher.exe")
	_ = os.WriteFile(self, []byte("old"), 0o755)
	body := payload("launcher-1.7.5-", 300_000)
	sum := sha256.Sum256(body)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { serveRange(w, r, body, 10*time.Millisecond) }))
	defer server.Close()
	log := &progressLog{}
	c := Client{BaseURL: server.URL, HTTP: server.Client(), SelfPath: self, Progress: log.add}
	if err := c.selfUpdate(context.Background(), LauncherMeta{Version: "9.9.9", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	reports := log.reset()
	checkWholeRun(t, reports, int64(len(body)))
	if reports[len(reports)-1].File != "Launcher 9.9.9" {
		t.Fatalf("file label %q", reports[len(reports)-1].File)
	}
}

func TestT1342MoveProgressIsAlreadyWholeJob(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "old"), filepath.Join(t.TempDir(), "new")
	sizes := map[string]int{"a.pck": 3 << 20, "b/c.pck": 2 << 20, "d.exe": 500_000}
	var total int64
	for name, n := range sizes {
		p := filepath.Join(src, filepath.FromSlash(name))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, payload(name, n), 0o644)
		total += int64(n)
	}
	// dst exists, so MoveTree copies file by file (the cross-volume path); one file is already there from an interrupted move.
	_ = os.MkdirAll(dst, 0o755)
	_ = os.WriteFile(filepath.Join(dst, "d.exe"), payload("d.exe", 500_000), 0o644)
	var last int64 = -1
	calls := 0
	err := MoveTree(src, dst, func(done, tot int64) {
		calls++
		if tot != total || done < last || done > tot {
			t.Fatalf("move progress %d/%d after %d: want one monotonic bar over %d", done, tot, last, total)
		}
		last = done
	})
	if err != nil {
		t.Fatal(err)
	}
	if last != total || calls < 4 {
		t.Fatalf("move ended at %d of %d after %d reports", last, total, calls)
	}
}
