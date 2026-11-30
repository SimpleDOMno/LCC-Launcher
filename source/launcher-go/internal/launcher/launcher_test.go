package launcher

import (
	"archive/zip"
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
	"errors"
	"fmt"
	"io"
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

func testServer(t *testing.T, files map[string][]byte, version string, options ...bool) (*httptest.Server, string, []byte, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	manifest := Manifest{Version: version, Channel: "friends", Launcher: LauncherMeta{MinVersion: "1.0.0"}}
	for path, data := range files {
		if len(options) > 1 && options[1] && strings.HasPrefix(path, "plugins/") {
			continue
		}
		h := sha256.Sum256(data)
		manifest.Files = append(manifest.Files, FileEntry{Path: path, Size: int64(len(data)), SHA256: fmt.Sprintf("%x", h)})
	}
	if len(options) > 0 && options[0] && len(manifest.Files) > 0 {
		manifest.Files[0].SHA256 = strings.Repeat("0", 64)
	}
	if len(options) > 1 && options[1] {
		pkg := files["plugins/quick.hhplugin"]
		h := sha256.Sum256(pkg)
		manifest.Plugins = []PluginEntry{{ID: "quick", Version: "1.0.0", File: "plugins/quick.hhplugin", Size: int64(len(pkg)), SHA256: fmt.Sprintf("%x", h), SignatureFile: "plugins/quick.hhplugin.sig"}}
	}
	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(body)
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/friends/manifest.json" {
			_, _ = w.Write(body)
			return
		}
		if r.URL.Path == "/friends/manifest.json.sig" {
			_, _ = w.Write(sig)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/friends/"+version+"/")
		data, ok := files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		start := 0
		if value := r.Header.Get("Range"); strings.HasPrefix(value, "bytes=") {
			_, _ = fmt.Sscanf(value, "bytes=%d-", &start)
		}
		if start > len(data) {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if start > 0 {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(data)-1, len(data)))
			w.WriteHeader(http.StatusPartialContent)
		}
		_, _ = w.Write(data[start:])
	}))
	return server, string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub})), body, sig
}

func TestUpdateFreshAndUpToDate(t *testing.T) {
	server, public, _, _ := testServer(t, map[string][]byte{"HexAndHaggle.exe": []byte("game-v1")}, "1.2.0")
	defer server.Close()
	root := t.TempDir()
	client := Client{BaseURL: server.URL, InstallRoot: root, PublicKeyPEM: []byte(public), HTTP: server.Client(), Version: "1.0.0"}
	if err := client.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	game := filepath.Join(root, "game", "HexAndHaggle.exe")
	got, err := os.ReadFile(game)
	if err != nil || string(got) != "game-v1" {
		t.Fatalf("fresh install: %q, %v", got, err)
	}
	if err := client.Update(context.Background()); err != nil {
		t.Fatalf("up-to-date: %v", err)
	}
}

func TestPartialUpdateDownloadsOnlyChangedPayload(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		t.Fatal(err)
	}
	pubDER, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	pub := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	files := map[string][]byte{"game.exe": []byte("same"), "data.bin": []byte("old")}
	version := "1.0.0"
	hits := map[string]int{}
	manifestBytes := func() ([]byte, []byte) {
		m := Manifest{Version: version, Channel: "friends", Launcher: LauncherMeta{MinVersion: "1.0.0"}}
		for p, b := range files {
			h := sha256.Sum256(b)
			m.Files = append(m.Files, FileEntry{Path: p, Size: int64(len(b)), SHA256: fmt.Sprintf("%x", h)})
		}
		sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Path < m.Files[j].Path })
		body, _ := json.Marshal(m)
		d := sha256.Sum256(body)
		sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, d[:])
		return body, sig
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/friends/manifest.json" {
			body, _ := manifestBytes()
			_, _ = w.Write(body)
			return
		}
		if r.URL.Path == "/friends/manifest.json.sig" {
			_, sig := manifestBytes()
			_, _ = w.Write(sig)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/friends/"+version+"/")
		hits[name]++
		_, _ = w.Write(files[name])
	}))
	defer server.Close()
	root := t.TempDir()
	client := Client{BaseURL: server.URL, InstallRoot: root, PublicKeyPEM: pub, HTTP: server.Client(), Version: "1.0.0"}
	if err := client.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(root, "game", "obsolete.dat"), []byte("remove"), 0644)
	_ = os.MkdirAll(filepath.Join(root, "game", "notes", "screenshots", "run7"), 0755)
	_ = os.WriteFile(filepath.Join(root, "game", "notes", "screenshots", "run7", "keep.csv"), []byte("note"), 0644)
	hits = map[string]int{}
	version = "2.0.0"
	files["data.bin"] = []byte("new")
	if err := client.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if hits["data.bin"] != 1 || hits["game.exe"] != 0 {
		t.Fatalf("partial update downloaded unchanged payload: %v", hits)
	}
	got, err := os.ReadFile(filepath.Join(root, "game", "data.bin"))
	if err != nil || string(got) != "new" {
		t.Fatalf("updated payload %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "game", "obsolete.dat")); !os.IsNotExist(err) {
		t.Fatalf("obsolete payload remained after update: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "game", "notes", "screenshots", "run7", "keep.csv")); err != nil {
		t.Fatalf("player notes were removed by update: %v", err)
	}
}

func TestUpdateRejectsBadManifestSignature(t *testing.T) {
	server, public, _, _ := testServer(t, map[string][]byte{"HexAndHaggle.exe": []byte("game")}, "1.0.0")
	defer server.Close()
	client := Client{BaseURL: server.URL, InstallRoot: t.TempDir(), PublicKeyPEM: []byte(public), HTTP: server.Client(), Version: "1.0.0", SignatureURLOverride: server.URL + "/bad.sig"}
	if err := client.Update(context.Background()); err == nil || !strings.Contains(strings.ToLower(err.Error()), "signature") {
		t.Fatalf("expected signature error, got %v", err)
	}
}

func TestUpdateRejectsBadPayloadHashAndPreservesInstall(t *testing.T) {
	server, public, _, _ := testServer(t, map[string][]byte{"HexAndHaggle.exe": []byte("different")}, "2.0.0", true)
	defer server.Close()
	root := t.TempDir()
	game := filepath.Join(root, "game")
	if err := os.MkdirAll(game, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(game, "HexAndHaggle.exe"), []byte("known-good"), 0644); err != nil {
		t.Fatal(err)
	}
	client := Client{BaseURL: server.URL, InstallRoot: root, PublicKeyPEM: []byte(public), HTTP: server.Client(), Version: "1.0.0"}
	if err := client.Update(context.Background()); err == nil || !strings.Contains(strings.ToLower(err.Error()), "sha-256") {
		t.Fatalf("expected hash error, got %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(game, "HexAndHaggle.exe"))
	if string(got) != "known-good" {
		t.Fatalf("old install replaced: %q", got)
	}
}

func TestUpdateMinVersionAndOfflineStart(t *testing.T) {
	server, public, _, _ := testServer(t, map[string][]byte{"HexAndHaggle.exe": []byte("game")}, "1.0.0")
	defer server.Close()
	root := t.TempDir()
	client := Client{BaseURL: server.URL, InstallRoot: root, PublicKeyPEM: []byte(public), HTTP: server.Client(), Version: "1.0.0", LauncherVersion: "0.9.0"}
	if err := client.Update(context.Background()); err == nil || !strings.Contains(strings.ToLower(err.Error()), "newer launcher") {
		t.Fatalf("minimum version not enforced: %v", err)
	}
	if err := client.VerifyInstalled(); err == nil {
		t.Fatal("fresh install unexpectedly considered offline-ready")
	}
	if err := os.MkdirAll(filepath.Join(root, "game"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "game", "HexAndHaggle.exe"), []byte("offline"), 0644); err != nil {
		t.Fatal(err)
	}
	installedHash := sha256.Sum256([]byte("offline"))
	versionJSON, _ := json.Marshal(installedRecord{Version: "1.0.0", Files: map[string]string{"HexAndHaggle.exe": fmt.Sprintf("%x", installedHash)}})
	if err := os.WriteFile(filepath.Join(root, "game", "version.json"), versionJSON, 0600); err != nil {
		t.Fatal(err)
	}
	if err := client.VerifyInstalled(); err != nil {
		t.Fatalf("offline install: %v", err)
	}
}

func TestPluginSignatureIsVerifiedBeforeInstall(t *testing.T) {
	root := t.TempDir()
	game := filepath.Join(root, "game")
	_ = os.MkdirAll(game, 0755)
	_ = os.WriteFile(filepath.Join(game, "HexAndHaggle.exe"), []byte("trusted"), 0644)
	files := map[string][]byte{"HexAndHaggle.exe": []byte("new-game"), "plugins/quick.hhplugin": []byte("plugin package"), "plugins/quick.hhplugin.sig": bytes.Repeat([]byte{0xA5}, 384)}
	server, public, _, _ := testServer(t, files, "2.0.0", false, true)
	defer server.Close()
	client := Client{BaseURL: server.URL, InstallRoot: root, PublicKeyPEM: []byte(public), HTTP: server.Client(), Version: "1.0.0"}
	err := client.Update(context.Background())
	if err == nil || !strings.Contains(err.Error(), "RSA-3072/SHA-256 signature did not verify") {
		t.Fatalf("invalid plugin signature accepted: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(game, "HexAndHaggle.exe"))
	if string(got) != "trusted" {
		t.Fatalf("rejected plugin update replaced old install: %q", got)
	}
}

func TestPathTraversalAndDuplicateManifestPathsRejected(t *testing.T) {
	for _, path := range []string{"../outside", "C:/outside", "plugins/../game", "NUL.txt", "trailing."} {
		m := Manifest{Version: "1.0.0", Channel: "friends", Files: []FileEntry{{Path: path, Size: 1, SHA256: strings.Repeat("a", 64)}}}
		if _, err := manifestEntries(m); err == nil {
			t.Errorf("unsafe path accepted: %q", path)
		}
	}
	m := Manifest{Version: "1.0.0", Channel: "friends", Files: []FileEntry{{Path: "game/a", Size: 1, SHA256: strings.Repeat("a", 64)}, {Path: "GAME/A", Size: 1, SHA256: strings.Repeat("a", 64)}}}
	if _, err := manifestEntries(m); err == nil {
		t.Fatal("case-insensitive duplicate paths accepted")
	}
	m = Manifest{Version: "1.0.0", Channel: "friends", Files: []FileEntry{{Path: "version.json", Size: 1, SHA256: strings.Repeat("a", 64)}}}
	if _, err := manifestEntries(m); err == nil {
		t.Fatal("manifest overwrote reserved version metadata")
	}
}

func TestInterruptedUpdateRestoresVerifiedBackup(t *testing.T) {
	root := t.TempDir()
	backup := filepath.Join(root, ".game-previous")
	_ = os.MkdirAll(backup, 0755)
	_ = os.WriteFile(filepath.Join(backup, "HexAndHaggle.exe"), []byte("previous"), 0644)
	h := sha256.Sum256([]byte("previous"))
	record, _ := json.Marshal(installedRecord{Version: "1.0.0", Files: map[string]string{"HexAndHaggle.exe": fmt.Sprintf("%x", h)}})
	_ = os.WriteFile(filepath.Join(backup, "version.json"), record, 0600)
	if err := recoverInstall(root); err != nil {
		t.Fatal(err)
	}
	client := Client{InstallRoot: root}
	if err := client.VerifyInstalled(); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateResumesPartialDownload(t *testing.T) {
	content := bytes.Repeat([]byte("resume-me-"), 1024)
	server, public, _, _ := testServer(t, map[string][]byte{"HexAndHaggle.exe": content}, "1.0.0")
	defer server.Close()
	root := t.TempDir()
	cache := filepath.Join(root, ".downloads", "1.0.0", "HexAndHaggle.exe.part")
	if err := os.MkdirAll(filepath.Dir(cache), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache, content[:100], 0644); err != nil {
		t.Fatal(err)
	}
	client := Client{BaseURL: server.URL, InstallRoot: root, PublicKeyPEM: []byte(public), HTTP: server.Client(), Version: "1.0.0"}
	if err := client.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "game", "HexAndHaggle.exe"))
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("resumed bytes mismatch: %v", err)
	}
}

func TestThrottledDownloadHasNoOverallTimeoutAndReportsSpeed(t *testing.T) {
	payload := bytes.Repeat([]byte("slow-download-"), 32768)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
		for offset := 0; offset < len(payload); offset += 8192 {
			end := min(offset+8192, len(payload))
			if _, err := w.Write(payload[offset:end]); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			time.Sleep(30 * time.Millisecond)
		}
	}))
	defer server.Close()

	var statuses []string
	var progress []DownloadProgress
	client := &Client{BaseURL: server.URL, Status: func(message string) { statuses = append(statuses, message) }, Progress: func(value DownloadProgress) { progress = append(progress, value) }}
	client.defaults()
	if client.HTTP.Timeout != 0 {
		t.Fatalf("production downloader has a whole-request timeout: %s", client.HTTP.Timeout)
	}
	entry := FileEntry{Path: "HexAndHaggle.exe", Size: int64(len(payload)), SHA256: fmt.Sprintf("%x", sha256.Sum256(payload))}
	part := filepath.Join(t.TempDir(), "HexAndHaggle.exe.part")
	if err := client.download(context.Background(), "1.0.0", entry, part); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(part); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("throttled payload mismatch: %v", err)
	}
	if !containsStatus(statuses, "MB /") || !containsStatus(statuses, "MB/s") {
		t.Fatalf("download progress did not include amount and speed: %v", statuses)
	}
	if len(progress) < 2 {
		t.Fatalf("structured progress was not reported while downloading: %v", progress)
	}
	for _, update := range progress {
		if update.File != "HexAndHaggle.exe" || update.Total != int64(len(payload)) || update.Downloaded <= 0 || update.BytesPerSecond <= 0 {
			t.Fatalf("invalid progress update: %+v", update)
		}
	}
}

func TestIdleReadTimeoutRetriesFromPartOffset(t *testing.T) {
	payload := bytes.Repeat([]byte("idle-resume-"), 4096)
	var mu sync.Mutex
	requests := 0
	resumedAt := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		requestNumber := requests
		mu.Unlock()
		start := 0
		if value := r.Header.Get("Range"); value != "" {
			if _, err := fmt.Sscanf(value, "bytes=%d-", &start); err != nil {
				t.Errorf("invalid Range header %q: %v", value, err)
			}
		}
		if requestNumber > 1 {
			mu.Lock()
			resumedAt = start
			mu.Unlock()
		}
		remaining := payload[start:]
		w.Header().Set("Content-Length", fmt.Sprint(len(remaining)))
		if start > 0 {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
			w.WriteHeader(http.StatusPartialContent)
		}
		if requestNumber == 1 {
			_, _ = w.Write(remaining[:1024])
			w.(http.Flusher).Flush()
			time.Sleep(150 * time.Millisecond)
			return
		}
		_, _ = w.Write(remaining)
	}))
	defer server.Close()

	entry := FileEntry{Path: "HexAndHaggle.exe", Size: int64(len(payload)), SHA256: fmt.Sprintf("%x", sha256.Sum256(payload))}
	part := filepath.Join(t.TempDir(), "HexAndHaggle.exe.part")
	client := &Client{BaseURL: server.URL, IdleReadTimeout: 40 * time.Millisecond}
	client.defaults()
	if err := client.download(context.Background(), "1.0.0", entry, part); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if requests != 2 || resumedAt == 0 {
		t.Fatalf("idle timeout did not retry from the saved byte offset: requests=%d resumedAt=%d", requests, resumedAt)
	}
	if got, err := os.ReadFile(part); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("idle-timeout resumed payload mismatch: %v", err)
	}
}

func TestDroppedDownloadRetriesFiveTimesAndResumesAfterRestart(t *testing.T) {
	payload := bytes.Repeat([]byte("resume-across-restart-"), 8192)
	var requests int
	var ranges []int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		start := 0
		if value := r.Header.Get("Range"); value != "" {
			if _, err := fmt.Sscanf(value, "bytes=%d-", &start); err != nil {
				t.Errorf("invalid Range header %q: %v", value, err)
			}
		}
		ranges = append(ranges, start)
		remaining := payload[start:]
		w.Header().Set("Content-Length", fmt.Sprint(len(remaining)))
		if start > 0 {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
			w.WriteHeader(http.StatusPartialContent)
		}
		if requests <= maxDownloadRetries+1 {
			_, _ = w.Write(remaining[:min(4096, len(remaining))])
			w.(http.Flusher).Flush()
			return // Content-Length intentionally exceeds the body; the client sees a dropped response.
		}
		_, _ = w.Write(remaining)
	}))
	defer server.Close()

	hash := fmt.Sprintf("%x", sha256.Sum256(payload))
	entry := FileEntry{Path: "HexAndHaggle.exe", Size: int64(len(payload)), SHA256: hash}
	part := filepath.Join(t.TempDir(), "downloads", "1.0.0", "HexAndHaggle.exe.part")
	if err := os.MkdirAll(filepath.Dir(part), 0700); err != nil {
		t.Fatal(err)
	}
	firstRun := &Client{BaseURL: server.URL}
	firstRun.defaults()
	if err := firstRun.download(context.Background(), "1.0.0", entry, part); err == nil {
		t.Fatal("five dropped responses unexpectedly completed")
	}
	if requests != maxDownloadRetries+1 {
		t.Fatalf("first run made %d attempts, want initial attempt plus %d retries", requests, maxDownloadRetries)
	}
	info, err := os.Stat(part)
	if err != nil || info.Size() == 0 || info.Size() >= entry.Size {
		t.Fatalf("partial file not retained for next run: info=%v err=%v", info, err)
	}

	secondRun := &Client{BaseURL: server.URL}
	secondRun.defaults()
	if err := secondRun.download(context.Background(), "1.0.0", entry, part); err != nil {
		t.Fatalf("restart did not resume partial payload: %v", err)
	}
	if requests != maxDownloadRetries+2 || ranges[len(ranges)-1] != int(info.Size()) {
		t.Fatalf("restart requests=%d ranges=%v; expected final range at %d", requests, ranges, info.Size())
	}
	if got, err := os.ReadFile(part); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("resumed payload mismatch: %v", err)
	}
}

func containsStatus(statuses []string, fragment string) bool {
	for _, status := range statuses {
		if strings.Contains(status, fragment) {
			return true
		}
	}
	return false
}

func TestCompletedPartFileIsReusedWithoutPayloadRequest(t *testing.T) {
	content := []byte("already-downloaded")
	server, public, _, _ := testServer(t, map[string][]byte{"HexAndHaggle.exe": content}, "1.0.0")
	defer server.Close()
	root := t.TempDir()
	part := filepath.Join(root, ".downloads", "1.0.0", "HexAndHaggle.exe.part")
	_ = os.MkdirAll(filepath.Dir(part), 0755)
	_ = os.WriteFile(part, content, 0644)
	paths := map[string]int{}
	base := server.Client().Transport
	if base == nil {
		base = http.DefaultTransport
	}
	clientHTTP := &http.Client{Transport: countingTransport{base: base, paths: paths}}
	client := Client{BaseURL: server.URL, InstallRoot: root, PublicKeyPEM: []byte(public), HTTP: clientHTTP, Version: "1.0.0"}
	if err := client.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if paths["/friends/1.0.0/HexAndHaggle.exe"] != 0 {
		t.Fatalf("completed partial file was downloaded again: %v", paths)
	}
}

type countingTransport struct {
	base  http.RoundTripper
	paths map[string]int
}

func (t countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.paths[req.URL.Path]++
	return t.base.RoundTrip(req)
}

func TestUploadOnlyNotesOnceWithoutConsentPrompt(t *testing.T) {
	root := t.TempDir()
	runs := filepath.Join(root, "game", "notes", "screenshots")
	_ = os.MkdirAll(filepath.Join(runs, "run1"), 0755)
	_ = os.MkdirAll(filepath.Join(runs, "run2"), 0755)
	_ = os.WriteFile(filepath.Join(runs, "run1", "screenshots.csv"), []byte("file,note\na.png,found issue\n"), 0644)
	_ = os.WriteFile(filepath.Join(runs, "run1", "a.png"), []byte("png"), 0644)
	_ = os.MkdirAll(filepath.Join(runs, "run1", "logs"), 0755)
	_ = os.WriteFile(filepath.Join(runs, "run1", "logs", "2026-11-09.log"), []byte("run log"), 0644)
	var uploads int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uploads++
		if r.Header.Get("X-Friend-Key") != "friend-token" || r.Header.Get("X-Run-Name") != "run1" {
			t.Errorf("upload headers missing")
		}
		archive, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			t.Errorf("read uploaded zip: %v", readErr)
		} else if zipped, zipErr := zip.NewReader(bytes.NewReader(archive), int64(len(archive))); zipErr != nil {
			t.Errorf("open uploaded zip: %v", zipErr)
		} else {
			foundLog := false
			for _, file := range zipped.File {
				if file.Name == "logs/2026-11-09.log" {
					foundLog = true
				}
			}
			if !foundLog {
				t.Error("uploaded run zip omitted logs/2026-11-09.log")
			}
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()
	uploader := RunUploader{RunRoot: runs, PendingRoot: filepath.Join(root, "pending"), StatePath: filepath.Join(root, "uploaded.json"), BaseURL: server.URL, FriendKey: "friend-token", HTTP: server.Client()}
	if err := uploader.UploadRuns(context.Background(), []string{"run1", "run2"}); err != nil {
		t.Fatal(err)
	}
	if err := uploader.UploadRuns(context.Background(), []string{"run1", "run2"}); err != nil {
		t.Fatal(err)
	}
	if uploads != 1 {
		t.Fatalf("uploads=%d, want exactly one noted run", uploads)
	}
	if uploader.HasPending() {
		t.Fatal("successful upload left pending archive")
	}
}

func TestZipNotesOnlyRecognizesCSVRowsOrPNGs(t *testing.T) {
	root := t.TempDir()
	empty := filepath.Join(root, "run9")
	_ = os.MkdirAll(empty, 0755)
	_ = os.WriteFile(filepath.Join(empty, "screenshots.csv"), []byte("file,note\n"), 0644)
	if HasNotes(empty) {
		t.Fatal("header-only csv counted as notes")
	}
	_ = os.WriteFile(filepath.Join(empty, "capture.PNG"), []byte("data"), 0644)
	if !HasNotes(empty) {
		t.Fatal("PNG note not detected")
	}
	var out bytes.Buffer
	if err := ZipRun(empty, &out); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil || len(z.File) != 2 {
		t.Fatalf("zip result files=%v error=%v", z, err)
	}
}

func TestPartialRangeResponseAndRetryPending(t *testing.T) {
	content := bytes.Repeat([]byte("range-data"), 8192)
	server, public, _, _ := testServer(t, map[string][]byte{"HexAndHaggle.exe": content}, "1.1.0")
	defer server.Close()
	root := t.TempDir()
	part := filepath.Join(root, ".downloads", "1.1.0", "HexAndHaggle.exe.part")
	_ = os.MkdirAll(filepath.Dir(part), 0755)
	_ = os.WriteFile(part, content[:257], 0644)
	client := Client{BaseURL: server.URL, InstallRoot: root, PublicKeyPEM: []byte(public), HTTP: server.Client(), Version: "1.0.0"}
	if err := client.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "game", "HexAndHaggle.exe"))
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("partial update mismatch: %v", err)
	}
	root2 := t.TempDir()
	runRoot := filepath.Join(root2, "runs")
	pending := filepath.Join(root2, "pending")
	state := filepath.Join(root2, "uploaded.json")
	_ = os.MkdirAll(filepath.Join(runRoot, "run4"), 0755)
	_ = os.WriteFile(filepath.Join(runRoot, "run4", "screenshot.png"), []byte("note"), 0644)
	var calls int
	var fail bool = true
	uploadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = io.Copy(io.Discard, r.Body)
		if fail {
			fail = false
			http.Error(w, "temporary", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer uploadServer.Close()
	u := RunUploader{RunRoot: runRoot, PendingRoot: pending, StatePath: state, BaseURL: uploadServer.URL, FriendKey: "token", HTTP: uploadServer.Client()}
	if err := u.UploadRuns(context.Background(), []string{"run4"}); err == nil {
		t.Fatal("temporary upload error was hidden")
	}
	if !u.HasPending() {
		t.Fatal("failed upload did not leave a retry archive")
	}
	if err := u.RetryPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || u.HasPending() || !u.uploaded("run4") {
		t.Fatalf("retry calls=%d pending=%v uploaded=%v", calls, u.HasPending(), u.uploaded("run4"))
	}
}

func TestSelfUpdateSwapsExeAndRejectsBadHash(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(dir, "HexHaggleLauncher.exe")
	if err := os.WriteFile(self, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	newBody := []byte("new launcher bytes")
	sum := sha256.Sum256(newBody)
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { _, _ = rw.Write(newBody) }))
	defer server.Close()
	c := Client{BaseURL: server.URL, HTTP: server.Client(), SelfPath: self}
	bad := LauncherMeta{Version: "9.9.9", SHA256: strings.Repeat("0", 64), Size: int64(len(newBody))}
	if err := c.selfUpdate(context.Background(), bad); err == nil {
		t.Fatal("bad hash accepted")
	}
	if got, _ := os.ReadFile(self); string(got) != "old" {
		t.Fatal("exe changed after a rejected update")
	}
	good := LauncherMeta{Version: "9.9.9", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(newBody))}
	if err := c.selfUpdate(context.Background(), good); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(self); string(got) != string(newBody) {
		t.Fatal("exe not replaced")
	}
	CleanupOldLauncher(self)
	if _, err := os.Stat(self + ".old"); !os.IsNotExist(err) {
		t.Fatal(".old not cleaned up")
	}
}

// gtxInstall builds an installed 0.1.86-shaped game folder: notes/ with files, plugins with empty-hash .sig rows.
func gtxInstall(t *testing.T, root string) string {
	t.Helper()
	game := filepath.Join(root, "game")
	for path, data := range map[string]string{
		"HexAndHaggle.exe": "old-exe", "HexAndHaggle.pck": "old-pck", "libgodotsteam.dll": "lib",
		"plugins/quick.hhplugin": "old-plugin", "plugins/quick.hhplugin.sig": "old-sig",
		"notes/screenshots/run1/screenshots.csv": "a,b\n1,2\n", "notes/screenshots/run1/shot.png": "png",
	} {
		full := filepath.Join(game, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	h := func(s string) string { x := sha256.Sum256([]byte(s)); return fmt.Sprintf("%x", x) }
	record := fmt.Sprintf(`{"version":"0.1.86","files":{"HexAndHaggle.exe":%q,"HexAndHaggle.pck":%q,"libgodotsteam.dll":%q,"plugins/quick.hhplugin":%q,"plugins/quick.hhplugin.sig":""}}`,
		h("old-exe"), h("old-pck"), h("lib"), h("old-plugin"))
	if err := os.WriteFile(filepath.Join(game, "version.json"), []byte(record), 0644); err != nil {
		t.Fatal(err)
	}
	return game
}

func gtxFiles() map[string][]byte {
	return map[string][]byte{
		"HexAndHaggle.exe": []byte("new-exe"), "HexAndHaggle.pck": []byte("new-pck"),
		"libgodotsteam.dll": []byte("lib"), "steam_api64.dll": []byte("steam"),
		"plugins/quick.hhplugin": []byte("new-plugin"), "plugins/quick.hhplugin.sig": []byte("sig"),
	}
}

func TestUpdateGTXShapedInstallActivatesNewVersion(t *testing.T) {
	server, public, _, _ := testServer(t, gtxFiles(), "0.1.91")
	defer server.Close()
	root := t.TempDir()
	game := gtxInstall(t, root)
	client := Client{BaseURL: server.URL, InstallRoot: root, PublicKeyPEM: []byte(public), HTTP: server.Client(), Version: "1.0.0"}
	if err := client.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	rec, ok := readInstalled(filepath.Join(game, "version.json"))
	if !ok || rec.Version != "0.1.91" {
		t.Fatalf("version.json = %+v", rec)
	}
	if got, _ := os.ReadFile(filepath.Join(game, "steam_api64.dll")); string(got) != "steam" {
		t.Fatalf("steam_api64.dll missing: %q", got)
	}
	if _, err := os.Stat(filepath.Join(game, "notes", "screenshots", "run1", "shot.png")); err != nil {
		t.Fatalf("notes lost: %v", err)
	}
}

// Regression T-905: a handle open inside game\ (no FILE_SHARE_DELETE, like Defender/Explorer/the uploader)
// makes the directory rename fail on Windows; the update must retry / fall back to an in-place swap.
func TestUpdateSucceedsWhileGameFolderHasOpenHandle(t *testing.T) {
	server, public, _, _ := testServer(t, gtxFiles(), "0.1.91")
	defer server.Close()
	root := t.TempDir()
	game := gtxInstall(t, root)
	held, err := os.Open(filepath.Join(game, "notes", "screenshots", "run1", "shot.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	logPath := filepath.Join(root, "launcher.log")
	client := Client{BaseURL: server.URL, InstallRoot: root, PublicKeyPEM: []byte(public), HTTP: server.Client(), Version: "1.0.0", LogPath: logPath, SwapRetryDelay: time.Millisecond}
	if err := client.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	rec, ok := readInstalled(filepath.Join(game, "version.json"))
	if !ok || rec.Version != "0.1.91" {
		t.Fatalf("version.json = %+v", rec)
	}
	if got, _ := os.ReadFile(filepath.Join(game, "HexAndHaggle.exe")); string(got) != "new-exe" {
		t.Fatalf("exe not swapped: %q", got)
	}
	if err := client.VerifyInstalled(); err != nil {
		t.Fatalf("installed game not verifiable: %v", err)
	}
}

func TestUpdateFailureNamesStepAndIsLogged(t *testing.T) {
	server, public, _, _ := testServer(t, map[string][]byte{"HexAndHaggle.exe": []byte("different")}, "2.0.0", true)
	defer server.Close()
	root := t.TempDir()
	logPath := filepath.Join(root, "launcher.log")
	client := Client{BaseURL: server.URL, InstallRoot: root, PublicKeyPEM: []byte(public), HTTP: server.Client(), LogPath: logPath}
	err := client.Update(context.Background())
	var ue *UpdateError
	if !errors.As(err, &ue) || ue.Step == "" || ue.Target != "2.0.0" {
		t.Fatalf("expected UpdateError with step and target, got %#v", err)
	}
	data, _ := os.ReadFile(logPath)
	if !strings.Contains(string(data), "2.0.0") || !strings.Contains(string(data), ue.Step) {
		t.Fatalf("launcher.log = %q", data)
	}
}

func TestZipRunWithLogIncludesLauncherLog(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "screenshots.csv"), []byte("a,b\n1,2\n"), 0644)
	logPath := filepath.Join(t.TempDir(), "launcher.log")
	_ = os.WriteFile(logPath, []byte("update to 0.1.91 failed"), 0644)
	var out bytes.Buffer
	if err := ZipRunWithLog(dir, logPath, &out); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range zr.File {
		found = found || f.Name == "launcher.log"
	}
	if !found {
		t.Fatal("launcher.log missing from zip")
	}
}
