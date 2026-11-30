package launcher

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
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
	"sync/atomic"
	"testing"
	"time"
)

// modServer is a fake friends server whose release (version, files, network protocol) can be swapped between updates.
type modServer struct {
	t        *testing.T
	srv      *httptest.Server
	pub      []byte
	mu       sync.Mutex
	version  string
	files    map[string][]byte
	meta     map[string]FileEntry // extra manifest fields per path (pack, optional)
	protocol int
	hits     map[string]int
	bytes    map[string]int64
	handler  func(w http.ResponseWriter, r *http.Request, name string, data []byte) bool
}

func newModServer(t *testing.T) *modServer {
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	m := &modServer{t: t, pub: pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), meta: map[string]FileEntry{}, hits: map[string]int{}, bytes: map[string]int64{}}
	manifest := func() ([]byte, []byte) {
		m.mu.Lock()
		defer m.mu.Unlock()
		mf := Manifest{Version: m.version, Channel: "friends", Launcher: LauncherMeta{MinVersion: "1.0.0"}}
		if m.protocol > 0 {
			mf.Network = &NetworkMeta{Protocol: m.protocol, Version: m.version}
		}
		for p, b := range m.files {
			h := sha256.Sum256(b)
			e := m.meta[p]
			e.Path, e.Size, e.SHA256 = p, int64(len(b)), fmt.Sprintf("%x", h)
			mf.Files = append(mf.Files, e)
		}
		sort.Slice(mf.Files, func(i, j int) bool { return mf.Files[i].Path < mf.Files[j].Path })
		body, _ := json.Marshal(mf)
		d := sha256.Sum256(body)
		sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, d[:])
		return body, sig
	}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/friends/manifest.json":
			b, _ := manifest()
			_, _ = w.Write(b)
			return
		case "/friends/manifest.json.sig":
			_, s := manifest()
			_, _ = w.Write(s)
			return
		}
		m.mu.Lock()
		name := strings.TrimPrefix(r.URL.Path, "/friends/"+m.version+"/")
		data, ok := m.files[name]
		m.hits[name]++
		h := m.handler
		m.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		if h != nil && h(w, r, name, data) {
			return
		}
		start := 0
		if v := r.Header.Get("Range"); strings.HasPrefix(v, "bytes=") {
			_, _ = fmt.Sscanf(v, "bytes=%d-", &start)
		}
		if start > 0 {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(data)-1, len(data)))
			w.WriteHeader(http.StatusPartialContent)
		}
		n, _ := w.Write(data[start:])
		m.mu.Lock()
		m.bytes[name] += int64(n)
		m.mu.Unlock()
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *modServer) release(version string, protocol int, files map[string][]byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.version, m.protocol, m.files = version, protocol, files
	m.hits, m.bytes = map[string]int{}, map[string]int64{}
}

func (m *modServer) client(root string) *Client {
	return &Client{BaseURL: m.srv.URL, InstallRoot: root, PublicKeyPEM: m.pub, HTTP: m.srv.Client(), Version: "1.0.0"}
}

func blob(seed byte, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = seed + byte(i%7)
	}
	return b
}

func TestNetworkOnlyFixDownloadsOnlyNetworkPatch(t *testing.T) {
	m := newModServer(t)
	m.meta["hh-net.exe"] = FileEntry{Pack: "network", Optional: true}
	m.meta["packs/network.pck"] = FileEntry{Pack: "network"}
	m.meta["packs/characters.pck"] = FileEntry{Pack: "characters"}
	base := map[string][]byte{"HexAndHaggle.exe": blob(1, 4000), "HexAndHaggle.pck": blob(2, 300), "packs/network.pck": blob(3, 900),
		"packs/characters.pck": blob(4, 5000), "packs.json": []byte("{\"v\":1}"), "hh-net.exe": blob(5, 2000)}
	m.release("1.0.1", 2, base)
	root := t.TempDir()
	c := m.client(root)
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m.hits["hh-net.exe"] != 0 {
		t.Fatal("solo player downloaded the optional hh-net.exe")
	}
	if _, err := os.Stat(filepath.Join(root, "game", "hh-net.exe")); err == nil {
		t.Fatal("hh-net.exe installed without being requested")
	}
	// network-only fix: new core pck (project version) + packs.json + a network patch; everything else unchanged.
	fix := map[string][]byte{}
	for k, v := range base {
		fix[k] = v
	}
	fix["HexAndHaggle.pck"] = blob(9, 300)
	fix["packs.json"] = []byte("{\"v\":2}")
	fix["packs/network.patch.pck"] = blob(8, 120)
	m.meta["packs/network.patch.pck"] = FileEntry{Pack: "network"}
	m.release("1.0.2", 2, fix)
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m.hits["packs/characters.pck"] != 0 || m.hits["packs/network.pck"] != 0 || m.hits["HexAndHaggle.exe"] != 0 || m.hits["hh-net.exe"] != 0 {
		t.Fatalf("network-only fix touched unrelated files: %v", m.hits)
	}
	var total int64
	for _, n := range m.bytes {
		total += n
	}
	if total != 300+120+int64(len("{\"v\":2}")) {
		t.Fatalf("downloaded %d bytes (%v)", total, m.bytes)
	}
}

func TestRebaseRemovesObsoletePatchAndKeepsStableFiles(t *testing.T) {
	m := newModServer(t)
	v1 := map[string][]byte{"HexAndHaggle.exe": blob(1, 100), "packs/world.pck": blob(2, 800), "packs/world.patch.pck": blob(3, 50), "packs/audio.pck": blob(4, 900)}
	m.release("1.0.1", 0, v1)
	root := t.TempDir()
	c := m.client(root)
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "game", "packs", "world.patch.pck")); err != nil {
		t.Fatal(err)
	}
	v2 := map[string][]byte{"HexAndHaggle.exe": v1["HexAndHaggle.exe"], "packs/world.pck": blob(7, 820), "packs/audio.pck": v1["packs/audio.pck"]}
	m.release("1.1.0", 0, v2)
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "game", "packs", "world.patch.pck")); !os.IsNotExist(err) {
		t.Fatalf("stale patch survived the rebase: %v", err)
	}
	if m.hits["packs/audio.pck"] != 0 || m.hits["HexAndHaggle.exe"] != 0 || m.hits["packs/world.pck"] != 1 {
		t.Fatalf("rebase downloaded the wrong files: %v", m.hits)
	}
}

func TestParallelDownloadsRespectLimitAndShowPackLabels(t *testing.T) {
	m := newModServer(t)
	files := map[string][]byte{}
	for i := 0; i < 8; i++ {
		p := fmt.Sprintf("packs/p%d.pck", i)
		files[p] = blob(byte(i), 3000)
		m.meta[p] = FileEntry{Pack: fmt.Sprintf("p%d", i)}
	}
	var cur, peak int32
	m.handler = func(w http.ResponseWriter, r *http.Request, name string, data []byte) bool {
		n := atomic.AddInt32(&cur, 1)
		for {
			p := atomic.LoadInt32(&peak)
			if n <= p || atomic.CompareAndSwapInt32(&peak, p, n) {
				break
			}
		}
		time.Sleep(80 * time.Millisecond)
		atomic.AddInt32(&cur, -1)
		return false
	}
	m.release("1.0.1", 0, files)
	c := m.client(t.TempDir())
	var labels sync.Map
	c.Status = func(s string) {
		if strings.HasPrefix(s, "Downloading P") {
			labels.Store(s, true)
		}
	}
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if peak > 3 || peak < 2 {
		t.Fatalf("peak concurrent downloads %d, want 2..3", peak)
	}
	if _, ok := labels.Load("Downloading P3"); !ok {
		t.Fatal("no per-pack progress text")
	}
	c2 := m.client(t.TempDir())
	c2.MaxParallel = 1
	atomic.StoreInt32(&peak, 0)
	if err := c2.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if peak != 1 {
		t.Fatalf("MaxParallel=1 ran %d at once", peak)
	}
}

func TestPackResumesWithRangeAfterConnectionCut(t *testing.T) {
	m := newModServer(t)
	data := blob(6, 20000)
	m.release("1.0.1", 0, map[string][]byte{"packs/characters.pck": data})
	var cut int32
	var ranges []string
	var rmu sync.Mutex
	m.handler = func(w http.ResponseWriter, r *http.Request, name string, d []byte) bool {
		if rg := r.Header.Get("Range"); rg != "" {
			rmu.Lock()
			ranges = append(ranges, rg)
			rmu.Unlock()
			return false
		}
		if atomic.AddInt32(&cut, 1) == 1 {
			w.Header().Set("Content-Length", fmt.Sprint(len(d)))
			_, _ = w.Write(d[:7000])
			w.(http.Flusher).Flush()
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, _ := hj.Hijack()
				conn.Close()
			}
			return true
		}
		return false
	}
	root := t.TempDir()
	if err := m.client(root).Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	rmu.Lock()
	defer rmu.Unlock()
	if len(ranges) == 0 || !strings.HasPrefix(ranges[0], "bytes=7000-") {
		t.Fatalf("expected a Range resume from 7000, got %v", ranges)
	}
	got, _ := os.ReadFile(filepath.Join(root, "game", "packs", "characters.pck"))
	if string(got) != string(data) {
		t.Fatal("resumed pack is not byte-identical")
	}
}

func TestSessionNeedingNewerProtocolUpdatesNetworkModuleFirst(t *testing.T) {
	m := newModServer(t)
	m.meta["hh-net.exe"] = FileEntry{Pack: "network", Optional: true}
	v1 := map[string][]byte{"HexAndHaggle.exe": blob(2, 1000), "HexAndHaggle.pck": blob(1, 400), "packs/network.pck": blob(3, 600), "hh-net.exe": blob(4, 700)}
	m.release("1.0.1", 2, v1)
	root := t.TempDir()
	c := m.client(root)
	if err := c.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := InstalledNetworkProtocol(root); got != 2 {
		t.Fatalf("installed protocol %d", got)
	}
	// Server requires protocol 3 but the newest release still carries 2: refuse before joining.
	if err := c.PrepareOnline(context.Background(), 3); err == nil || !strings.Contains(err.Error(), "protocol 3") {
		t.Fatalf("want protocol refusal, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "game", "hh-net.exe")); err != nil {
		t.Fatalf("hh-net.exe must be fetched when going online: %v", err)
	}
	// Release 1.0.2 carries protocol 3 as a network patch only.
	v2 := map[string][]byte{}
	for k, v := range v1 {
		v2[k] = v
	}
	v2["packs/network.patch.pck"] = blob(9, 90)
	v2["HexAndHaggle.pck"] = blob(8, 400)
	m.meta["packs/network.patch.pck"] = FileEntry{Pack: "network"}
	m.release("1.0.2", 3, v2)
	if err := c.PrepareOnline(context.Background(), 3); err != nil {
		t.Fatal(err)
	}
	if got := InstalledNetworkProtocol(root); got != 3 {
		t.Fatalf("installed protocol after update %d", got)
	}
	if m.hits["packs/network.pck"] != 0 || m.hits["HexAndHaggle.exe"] != 0 || m.hits["hh-net.exe"] != 0 {
		t.Fatalf("network update re-downloaded unrelated modules: %v", m.hits)
	}
	if m.hits["packs/network.patch.pck"] != 1 {
		t.Fatalf("network patch not fetched: %v", m.hits)
	}
}
