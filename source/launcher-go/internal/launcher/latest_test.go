package launcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Owner rule (2026-11-12): always the latest version. CheckLatest tells PLAY whether the install is the server's build.
func TestCheckLatestNeedsUpdateThenUpToDate(t *testing.T) {
	server, public, _, _ := testServer(t, map[string][]byte{"HexAndHaggle.exe": []byte("game")}, "1.0.1")
	defer server.Close()
	client := Client{BaseURL: server.URL, InstallRoot: t.TempDir(), PublicKeyPEM: []byte(public), HTTP: server.Client()}
	up, target, err := client.CheckLatest(context.Background())
	if err != nil || up || target != "1.0.1" {
		t.Fatalf("fresh install: up=%v target=%q err=%v", up, target, err)
	}
	if err := client.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if up, _, err = client.CheckLatest(context.Background()); err != nil || !up {
		t.Fatalf("after update: up=%v err=%v", up, err)
	}
}

func TestCheckLatestSeesNewerServerBuild(t *testing.T) {
	older, publicOld, _, _ := testServer(t, map[string][]byte{"HexAndHaggle.exe": []byte("game")}, "1.0.0")
	root := t.TempDir()
	client := Client{BaseURL: older.URL, InstallRoot: root, PublicKeyPEM: []byte(publicOld), HTTP: older.Client()}
	if err := client.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	older.Close()
	newer, publicNew, _, _ := testServer(t, map[string][]byte{"HexAndHaggle.exe": []byte("game2")}, "1.0.1")
	defer newer.Close()
	client = Client{BaseURL: newer.URL, InstallRoot: root, PublicKeyPEM: []byte(publicNew), HTTP: newer.Client()}
	up, target, err := client.CheckLatest(context.Background())
	if err != nil || up || target != "1.0.1" {
		t.Fatalf("newer build not detected: up=%v target=%q err=%v", up, target, err)
	}
	if err := client.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v, _ := InstalledVersion(root); v != "1.0.1" {
		t.Fatalf("installed %q", v)
	}
}

func TestCheckLatestUnreachableServerIsAnError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := server.URL
	server.Close()
	client := Client{BaseURL: url, InstallRoot: t.TempDir()}
	up, _, err := client.CheckLatest(context.Background())
	if err == nil || up || !strings.Contains(err.Error(), "check for updates") {
		t.Fatalf("up=%v err=%v", up, err)
	}
}

func TestPlatformsUseSeparateManifestsAndFolders(t *testing.T) {
	w, l := PlatformFor("windows"), PlatformFor("linux")
	if w.ManifestPath != "/friends/manifest.json" || l.ManifestPath != "/friends/manifest-linux.json" {
		t.Fatal(w.ManifestPath, l.ManifestPath)
	}
	if w.FilesPrefix != "" || l.FilesPrefix != "linux/" || l.GameExe != "HexAndHaggle.x86_64" || w.GameExe != "HexAndHaggle.exe" {
		t.Fatalf("%+v %+v", w, l)
	}
	if VersionMismatch("0.1.97", "0.1.98") != "Your friend is on 0.1.98, you are on 0.1.97 – update first" || VersionMismatch("1", "1") != "" || VersionMismatch("", "1") != "" {
		t.Fatal("version mismatch text")
	}
	if PlatformTag("linux") != "Linux" || PlatformTag("windows") != "Win" || PlatformTag("") != "" {
		t.Fatal("tags")
	}
}

// A Linux client downloads from linux/<version>/ and reads manifest-linux.json, makes the game executable.
func TestLinuxClientUsesLinuxManifestFilesAndChmod(t *testing.T) {
	var paths []string
	server, public, _, _ := testServer(t, map[string][]byte{"HexAndHaggle.x86_64": []byte("#!/bin/sh\n")}, "1.0.2")
	defer server.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		r.URL.Path = strings.Replace(strings.Replace(r.URL.Path, "manifest-linux", "manifest", 1), "/friends/linux/", "/friends/", 1)
		resp, err := http.Get(server.URL + r.URL.Path)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		buf := make([]byte, 1<<16)
		for {
			n, e := resp.Body.Read(buf)
			_, _ = w.Write(buf[:n])
			if e != nil {
				return
			}
		}
	}))
	defer proxy.Close()
	root := t.TempDir()
	client := Client{BaseURL: proxy.URL, InstallRoot: root, PublicKeyPEM: []byte(public), HTTP: proxy.Client(), Platform: PlatformFor("linux")}
	if err := client.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(paths, " ")
	if !strings.Contains(joined, "/friends/manifest-linux.json ") || !strings.Contains(joined, "/friends/linux/1.0.2/HexAndHaggle.x86_64") {
		t.Fatalf("requests: %s", joined)
	}
	assertExecutable(t, root+"/game/HexAndHaggle.x86_64")
}
