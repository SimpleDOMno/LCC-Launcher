package main

import (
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
	"runtime"
	"strings"
	"testing"
	"time"

	"hexhagglelauncher/internal/launcher"
)

// signedServer serves a signed manifest for the current platform and the single game file at the given version.
func signedServer(t *testing.T, version string, game []byte) (*httptest.Server, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	public := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	plat := launcher.CurrentPlatform()
	sum := sha256.Sum256(game)
	manifest, _ := json.Marshal(launcher.Manifest{Version: version, Channel: "friends", Launcher: launcher.LauncherMeta{MinVersion: "1.0.0"},
		Files: []launcher.FileEntry{{Path: plat.GameExe, Size: int64(len(game)), SHA256: fmt.Sprintf("%x", sum)}}})
	digest := sha256.Sum256(manifest)
	sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case plat.ManifestPath:
			_, _ = w.Write(manifest)
		case plat.ManifestPath + ".sig":
			_, _ = w.Write(sig)
		case "/friends/" + plat.FilesPrefix + version + "/" + plat.GameExe:
			_, _ = w.Write(game)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, public
}

func isolatedWindow(t *testing.T, base string, public []byte) *launcherWindow {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("APPDATA", tmp) // GameStatusPath lives here: never touch a real profile
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "xdg"))
	root := filepath.Join(tmp, "install")
	w := &launcherWindow{config: launcher.Config{TutorialOverride: true}, userDir: tmp, state: stateReady, ready: true, installRoot: root, runRoot: filepath.Join(root, "game", "notes", "screenshots"),
		text:     launcher.TextForLanguage("en"),
		uploader: &launcher.RunUploader{RunRoot: filepath.Join(tmp, "runs"), PendingRoot: filepath.Join(tmp, "pending"), StatePath: filepath.Join(tmp, "up.json")}}
	w.soc = newSocialUI(w)
	w.client = &launcher.Client{BaseURL: base, InstallRoot: root, PublicKeyPEM: public, LauncherVersion: LauncherVersion, Platform: launcher.CurrentPlatform(),
		HTTP: &http.Client{Timeout: 3 * time.Second}}
	t.Cleanup(func() {
		w.mu.Lock()
		w.closed = true
		if w.retry != nil {
			w.retry.Stop()
		}
		w.mu.Unlock()
	})
	return w
}

func closedURL() string {
	s := httptest.NewServer(http.NotFoundHandler())
	u := s.URL
	s.Close()
	return u
}

// Owner rule: a failed update never starts an older build; PLAY stays disabled and the launcher retries by itself.
func TestUpdateFailureKeepsPlayDisabledAndRetries(t *testing.T) {
	w := isolatedWindow(t, closedURL(), nil)
	w.ready = false
	w.prepareInstall("exe")
	w.mu.RLock()
	ready, state, status, retry := w.ready, w.state, w.status, w.retry
	w.mu.RUnlock()
	if ready || state != stateError || !strings.Contains(status, "Could not update") || !strings.Contains(status, "30 s") || retry == nil {
		t.Fatalf("ready=%v state=%q status=%q retry=%v", ready, state, status, retry)
	}
	if w.play() {
		t.Fatal("PLAY must not start while the update failed")
	}
}

// Server unreachable at PLAY time: nothing starts, even though a game is installed.
func TestPlayRefusesWhenServerUnreachable(t *testing.T) {
	w := isolatedWindow(t, closedURL(), nil)
	game := w.gamePath()
	marker := filepath.Join(filepath.Dir(game), "started")
	if err := os.MkdirAll(filepath.Dir(game), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(game, []byte("#!/bin/sh\ntouch started\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if w.play() {
		t.Fatal("play returned true without a reachable update server")
	}
	time.Sleep(300 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the game was started")
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.ready || w.playing || w.state != stateError {
		t.Fatalf("ready=%v playing=%v state=%q", w.ready, w.playing, w.state)
	}
}

// A newer manifest at PLAY time: the update runs first and only then is the game started (Linux runs a fake game script).
func TestPlayUpdatesBeforeLaunchWhenNewerManifest(t *testing.T) {
	script := []byte("#!/bin/sh\ntouch \"$(dirname \"$0\")/started\"\n")
	srv, public := signedServer(t, "1.0.1", script)
	w := isolatedWindow(t, srv.URL, public)
	game := w.gamePath()
	if err := os.MkdirAll(filepath.Dir(game), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(game, []byte("old build"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := sha256.Sum256([]byte("old build"))
	rec, _ := json.Marshal(map[string]any{"version": "1.0.0", "files": map[string]string{launcher.CurrentPlatform().GameExe: fmt.Sprintf("%x", old)}})
	if err := os.WriteFile(filepath.Join(filepath.Dir(game), "version.json"), rec, 0o600); err != nil {
		t.Fatal(err)
	}
	started := w.play()
	if v, _ := launcher.InstalledVersion(w.installRoot); v != "1.0.1" {
		t.Fatalf("the update did not run before the launch: installed %q", v)
	}
	if runtime.GOOS == "windows" {
		return // the fake game is a shell script: Windows cannot run it, the order of events is what matters there
	}
	if !started {
		t.Fatal("game did not start after the update")
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(filepath.Dir(game), "started")); err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the fake game never ran")
}
