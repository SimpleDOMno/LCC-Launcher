// proof-server is a TEST tool for launcher proofs (T-1052): it makes a throwaway RSA test key, publishes a fake game + signed
// manifest for one platform, and serves them while reverse-proxying all other /friends/* calls to a social backend (the real
// tools/server/run_upload_server.py run locally, or cmd/fake-social). It never uses the real signing key or the live server.
//
//	proof-server genkey  -dir D
//	proof-server publish -dir D -platform linux|windows -version 0.1.98 -game-dir G [-launcher FILE -launcher-version 1.4.0]
//	proof-server serve   -dir D -addr 0.0.0.0:8790 -social http://127.0.0.1:8766
package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: proof-server genkey|publish|serve ...")
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	dir := fs.String("dir", "", "state folder")
	platform := fs.String("platform", "linux", "linux|windows")
	version := fs.String("version", "0.1.98", "game version")
	gameDir := fs.String("game-dir", "", "folder with the fake game files")
	launcherFile := fs.String("launcher", "", "launcher binary for self-update")
	launcherVersion := fs.String("launcher-version", "", "launcher version of that binary")
	addr := fs.String("addr", "127.0.0.1:8790", "listen address")
	social := fs.String("social", "", "backend for everything that is not a static file")
	slow := fs.Int("slow", 0, "serve *.pck files at about this many KB per second (visible progress bar)")
	_ = fs.Parse(os.Args[2:])
	if *dir == "" {
		log.Fatal("-dir is required")
	}
	switch os.Args[1] {
	case "genkey":
		genKey(*dir)
	case "publish":
		publish(*dir, *platform, *version, *gameDir, *launcherFile, *launcherVersion)
	case "serve":
		serve(*dir, *addr, *social, *slow)
	default:
		log.Fatal("unknown command")
	}
}

func genKey(dir string) {
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	check(err)
	check(os.MkdirAll(dir, 0o700))
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	check(os.WriteFile(filepath.Join(dir, "test-private.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600))
	pub, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	check(os.WriteFile(filepath.Join(dir, "test-public.pem"), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}), 0o644))
	fmt.Println("wrote test-private.pem and test-public.pem (TEST key) in", dir)
}

type entry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func publish(dir, platform, version, gameDir, launcherFile, launcherVersion string) {
	raw, err := os.ReadFile(filepath.Join(dir, "test-private.pem"))
	check(err)
	block, _ := pem.Decode(raw)
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	check(err)
	key := parsed.(*rsa.PrivateKey)
	www := filepath.Join(dir, "www", "friends")
	versionDir := filepath.Join(www, version)
	manifestName, launcherRel := "manifest.json", "HexHaggleLauncher.exe"
	if platform == "linux" {
		versionDir = filepath.Join(www, "linux", version)
		manifestName, launcherRel = "manifest-linux.json", "launcher/HexHaggleLauncher-linux-x86_64"
	}
	var files []entry
	check(filepath.WalkDir(gameDir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(gameDir, p)
		rel = filepath.ToSlash(rel)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		dest := filepath.Join(versionDir, filepath.FromSlash(rel))
		check(os.MkdirAll(filepath.Dir(dest), 0o755))
		check(os.WriteFile(dest, data, 0o644))
		sum := sha256.Sum256(data)
		files = append(files, entry{rel, int64(len(data)), hex.EncodeToString(sum[:])})
		return nil
	}))
	launcherMeta := map[string]any{"min_version": "1.0.0"}
	if launcherFile != "" {
		data, err := os.ReadFile(launcherFile)
		check(err)
		sum := sha256.Sum256(data)
		check(os.MkdirAll(filepath.Dir(filepath.Join(www, filepath.FromSlash(launcherRel))), 0o755))
		check(os.WriteFile(filepath.Join(www, filepath.FromSlash(launcherRel)), data, 0o755))
		launcherMeta = map[string]any{"min_version": "1.0.0", "version": launcherVersion, "path": launcherRel, "size": len(data), "sha256": hex.EncodeToString(sum[:])}
	}
	body, _ := json.MarshalIndent(map[string]any{"version": version, "channel": "friends", "files": files, "plugins": []any{}, "launcher": launcherMeta}, "", "  ")
	digest := sha256.Sum256(body)
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	check(err)
	check(os.WriteFile(filepath.Join(www, manifestName), body, 0o644))
	check(os.WriteFile(filepath.Join(www, manifestName+".sig"), sig, 0o644))
	fmt.Printf("published %s %s: %d files, %s\n", platform, version, len(files), manifestName)
}

func serve(dir, addr, social string, slow int) {
	static := http.FileServer(http.Dir(filepath.Join(dir, "www")))
	var proxy http.Handler
	if social != "" {
		u, err := url.Parse(social)
		check(err)
		proxy = httputil.NewSingleHostReverseProxy(u)
	}
	log.Printf("proof-server on %s (static %s, social %s)", addr, filepath.Join(dir, "www"), social)
	check(http.ListenAndServe(addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := filepath.Join(dir, "www", filepath.FromSlash(strings.TrimPrefix(r.URL.Path, "/")))
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			log.Printf("static %s", r.URL.Path)
			if slow > 0 && strings.HasSuffix(p, ".pck") {
				data, _ := os.ReadFile(p)
				w.Header().Set("Content-Length", fmt.Sprint(len(data)))
				chunk := slow * 1024 / 10
				for off := 0; off < len(data); off += chunk {
					end := min(off+chunk, len(data))
					_, _ = w.Write(data[off:end])
					if f, ok := w.(http.Flusher); ok {
						f.Flush()
					}
					time.Sleep(100 * time.Millisecond)
				}
				return
			}
			static.ServeHTTP(w, r)
			return
		}
		if proxy != nil {
			proxy.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	})))
}

func check(err error) {
	if err != nil && err != io.EOF {
		log.Fatal(err)
	}
}
