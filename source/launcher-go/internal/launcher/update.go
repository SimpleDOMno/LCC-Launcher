package launcher

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type Manifest struct {
	Version  string        `json:"version"`
	Channel  string        `json:"channel"`
	Files    []FileEntry   `json:"files"`
	Plugins  []PluginEntry `json:"plugins"`
	Launcher LauncherMeta  `json:"launcher"`
	// Network is the multiplayer module (T-1017): the game's network protocol and the module version.
	Network *NetworkMeta `json:"network,omitempty"`
}

// NetworkMeta describes the network module carried by a release.
type NetworkMeta struct {
	Protocol int    `json:"protocol"`
	Version  string `json:"version"`
}
type FileEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	// Pack is the module id ("characters", "network", ...) used for progress text; Label overrides its display name.
	Pack  string `json:"pack,omitempty"`
	Label string `json:"label,omitempty"`
	// Optional files (hh-net.exe) are only downloaded on request (EnsureOptional) or when already installed.
	Optional bool `json:"optional,omitempty"`
}

// display is the player-facing name of the entry in progress text: "Characters 120.0 / 300.0 MB".
func (e FileEntry) display() string {
	if e.Label != "" {
		return e.Label
	}
	if e.Pack != "" {
		return strings.ToUpper(e.Pack[:1]) + e.Pack[1:]
	}
	return filepath.Base(e.Path)
}
type PluginEntry struct {
	ID            string `json:"id"`
	Version       string `json:"version"`
	File          string `json:"file"`
	Size          int64  `json:"size"`
	SHA256        string `json:"sha256"`
	SignatureFile string `json:"signature_file"`
}
type LauncherMeta struct {
	MinVersion  string `json:"min_version"`
	DownloadURL string `json:"download_url"`
	// Self-update (owner 2026-11-09): newest launcher build, signed through the manifest.
	Version string `json:"version"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
}

// ErrLauncherUpdated means the launcher replaced its own exe; the caller restarts it.
var ErrLauncherUpdated = errors.New("launcher updated itself; restart it")

type installedRecord struct {
	Version string            `json:"version"`
	Files   map[string]string `json:"files"`
	Plugins []PluginEntry     `json:"plugins,omitempty"`
	// NetworkProtocol is the protocol of the installed network module (0 = unknown / pre-modular install).
	NetworkProtocol int `json:"network_protocol,omitempty"`
	// Stats (T-1295) lets a multi-GB install be re-checked without hashing every pack on each start: a file whose size and
	// modification time still match the record is trusted. A full hash check (VerifyInstalled, repair) ignores it.
	Stats map[string]fileStat `json:"stats,omitempty"`
}

type fileStat struct {
	Size  int64 `json:"size"`
	MTime int64 `json:"mtime"`
}

type Client struct {
	BaseURL, InstallRoot, Version, LauncherVersion string
	// SelfPath is the running launcher exe; empty disables self-update (tests).
	SelfPath string
	// Platform selects manifest, game executable and file locations; the zero value is Windows.
	Platform        Platform
	PublicKeyPEM    []byte
	HTTP            *http.Client
	IdleReadTimeout time.Duration
	Status          func(string)
	Progress        func(DownloadProgress)
	// SignatureURLOverride is only used by a local HTTP test fixture.
	SignatureURLOverride string
	// LogPath, when set, receives every update error and swap fallback (launcher.log).
	LogPath string
	// SwapRetryDelay is the pause between folder-swap retries (default 750 ms).
	SwapRetryDelay time.Duration
	// MaxParallel caps simultaneous file downloads (default 3).
	MaxParallel int
	// WantOptional lists optional manifest paths (e.g. "hh-net.exe") the caller wants downloaded now.
	WantOptional []string
	// FreeBytes overrides the free-space probe (tests); nil uses the OS.
	FreeBytes func(path string) (int64, error)
	mu           sync.Mutex
	step, target string
	// installedNetworkProtocol is filled by update() after a successful run.
	netProtocol int
}

// UpdateError names the step an update failed at and the version it was updating to.
type UpdateError struct {
	Step, Target string
	Err          error
}

func (e *UpdateError) Error() string { return e.Err.Error() }
func (e *UpdateError) Unwrap() error { return e.Err }

func (c *Client) logf(format string, args ...any) {
	if c.LogPath == "" {
		return
	}
	f, err := os.OpenFile(c.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
}

// DownloadProgress (one report for the whole update run) lives in update_progress.go (T-1342).

var versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
var digestPattern = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)
var pluginIDPattern = regexp.MustCompile(`^[a-z0-9_]+$`)

const (
	connectTimeout     = 15 * time.Second
	responseTimeout    = 30 * time.Second
	idleReadTimeout    = 60 * time.Second
	maxDownloadRetries = 5
)

func newHTTPClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: connectTimeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   connectTimeout,
		ResponseHeaderTimeout: responseTimeout,
		ExpectContinueTimeout: time.Second,
		IdleConnTimeout:       90 * time.Second,
	}}
}

func (c *Client) defaults() {
	if c.Platform.Name == "" {
		c.Platform = PlatformFor("windows")
	}
	if c.HTTP == nil {
		c.HTTP = newHTTPClient()
	}
	if c.Version == "" {
		c.Version = "1.0.0"
	}
	if c.LauncherVersion == "" {
		c.LauncherVersion = "1.0.0"
	}
	if len(c.PublicKeyPEM) == 0 {
		c.PublicKeyPEM = embeddedPublicKey
	}
}
func (c *Client) say(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Status != nil {
		c.Status(s)
	}
}

// Update downloads, verifies and activates the newest friends build. Every failure is returned as an
// *UpdateError (step + target version) and written to LogPath.
func (c *Client) Update(ctx context.Context) error {
	c.step, c.target = "start", ""
	err := c.update(ctx)
	if err != nil && !errors.Is(err, ErrLauncherUpdated) {
		c.logf("update to %s failed at step %q: %v", c.target, c.step, err)
		return &UpdateError{Step: c.step, Target: c.target, Err: err}
	}
	if err == nil {
		c.logf("update to %s ok", c.target)
	}
	return err
}

// loadManifest fetches the platform manifest and its signature, verifies the signature and validates the entries.
func (c *Client) loadManifest(ctx context.Context) (Manifest, []FileEntry, error) {
	var manifest Manifest
	body, err := c.get(ctx, strings.TrimRight(c.BaseURL, "/")+c.Platform.ManifestPath, nil)
	if err != nil {
		return manifest, nil, fmt.Errorf("fetch manifest: %w", err)
	}
	sigURL := c.SignatureURLOverride
	if sigURL == "" {
		sigURL = strings.TrimRight(c.BaseURL, "/") + c.Platform.ManifestPath + ".sig"
	}
	sig, err := c.get(ctx, sigURL, nil)
	if err != nil {
		return manifest, nil, fmt.Errorf("fetch manifest signature: %w", err)
	}
	if err := verifySignature(c.PublicKeyPEM, body, sig); err != nil {
		return manifest, nil, fmt.Errorf("manifest signature: %w", err)
	}
	if err := json.Unmarshal(body, &manifest); err != nil {
		return manifest, nil, fmt.Errorf("manifest JSON: %w", err)
	}
	entries, err := manifestEntries(manifest)
	if err != nil {
		return manifest, nil, err
	}
	return manifest, entries, nil
}

// CheckLatest asks the server which build is current (signed manifest only, nothing is downloaded) and reports whether the
// installed game and this launcher are already that build. The launcher always runs the latest version: callers start the
// game only when upToDate is true or after Update succeeded.
func (c *Client) CheckLatest(ctx context.Context) (upToDate bool, target string, err error) {
	c.defaults()
	if c.BaseURL == "" || c.InstallRoot == "" {
		return false, "", errors.New("launcher configuration is missing the update URL or install folder")
	}
	manifest, entries, err := c.loadManifest(ctx)
	if err != nil {
		return false, "", fmt.Errorf("check for updates: %w", err)
	}
	if c.SelfPath != "" && manifest.Launcher.Version != "" && manifest.Launcher.SHA256 != "" && versionNewer(manifest.Launcher.Version, c.LauncherVersion) {
		return false, manifest.Version, nil
	}
	game := filepath.Join(c.InstallRoot, "game")
	current, has := readInstalled(filepath.Join(game, "version.json"))
	if has && current.Version == manifest.Version && verifyInstalled(game, entries, current) && verifyPlugins(game, manifest.Plugins) == nil {
		return true, manifest.Version, nil
	}
	return false, manifest.Version, nil
}

func (c *Client) update(ctx context.Context) error {
	c.defaults()
	if c.BaseURL == "" || c.InstallRoot == "" {
		return errors.New("launcher configuration is missing the update URL or install folder")
	}
	if err := os.MkdirAll(c.InstallRoot, 0700); err != nil {
		return fmt.Errorf("create install folder: %w", err)
	}
	if err := recoverInstall(c.InstallRoot); err != nil {
		return err
	}
	c.step = "fetch manifest"
	c.say("Checking signed friends manifest...")
	manifest, entries, err := c.loadManifest(ctx)
	if err != nil {
		return err
	}
	c.target = manifest.Version
	if c.SelfPath != "" && manifest.Launcher.Version != "" && manifest.Launcher.SHA256 != "" && versionNewer(manifest.Launcher.Version, c.LauncherVersion) {
		if err := c.selfUpdate(ctx, manifest.Launcher); err != nil {
			c.say("Launcher self-update failed: " + err.Error())
		} else {
			return ErrLauncherUpdated
		}
	}
	minimumLauncher := manifest.Launcher.MinVersion
	if minimumLauncher == "" {
		minimumLauncher = "1.0.0"
	}
	if versionNewer(minimumLauncher, c.LauncherVersion) {
		url := manifest.Launcher.DownloadURL
		if url == "" {
			url = strings.TrimRight(c.BaseURL, "/") + c.Platform.LauncherURL
		}
		return fmt.Errorf("a newer launcher is required (minimum %s): %s", minimumLauncher, url)
	}
	current, hasCurrent := readInstalled(filepath.Join(c.InstallRoot, "game", "version.json"))
	if manifest.Network != nil {
		c.netProtocol = manifest.Network.Protocol
	}
	var checkEntries []FileEntry
	for _, e := range entries {
		if e.Optional && !c.optionalWanted(filepath.Join(c.InstallRoot, "game"), e) {
			continue
		}
		checkEntries = append(checkEntries, e)
	}
	if hasCurrent && current.Version == manifest.Version && verifyInstalled(filepath.Join(c.InstallRoot, "game"), checkEntries, current) {
		if err := verifyPlugins(filepath.Join(c.InstallRoot, "game"), manifest.Plugins); err == nil {
			c.say("Friends game is up to date.")
			return nil
		}
	}
	c.cleanStaleDownloads(manifest.Version)
	c.step = "stage current install"
	stage, err := os.MkdirTemp(c.InstallRoot, ".game-stage-")
	if err != nil {
		return fmt.Errorf("create staging folder: %w", err)
	}
	defer os.RemoveAll(stage)
	oldGame := filepath.Join(c.InstallRoot, "game")
	if hasCurrent {
		if err := copyTree(oldGame, stage); err != nil {
			return fmt.Errorf("stage current install: %w", err)
		}
	}
	c.step = "download"
	active := make([]FileEntry, 0, len(entries))
	var jobs []FileEntry
	for _, entry := range entries {
		if entry.Optional && !c.optionalWanted(stage, entry) {
			continue // optional module (hh-net.exe): solo players never download it
		}
		active = append(active, entry)
		if entry.Size < 0 {
			needed := true
			for _, plugin := range manifest.Plugins {
				if plugin.SignatureFile == entry.Path && installedHash(stage, plugin.File) == strings.ToLower(plugin.SHA256) {
					if _, err := os.Stat(filepath.Join(stage, filepath.FromSlash(entry.Path))); err == nil {
						needed = false
					}
					break
				}
			}
			if !needed {
				continue
			}
			if err := c.downloadPluginSignature(ctx, manifest.Version, entry.Path, filepath.Join(stage, filepath.FromSlash(entry.Path))); err != nil {
				return err
			}
			continue
		}
		if (hasCurrent && fastMatch(stage, entry, current)) || installedHash(stage, entry.Path) == strings.ToLower(entry.SHA256) {
			continue
		}
		jobs = append(jobs, entry)
	}
	c.step = "disk space"
	if err := c.checkSpace(manifest.Version, stage, oldGame, jobs); err != nil {
		return err
	}
	c.step = "download"
	if err := c.downloadAll(ctx, manifest.Version, stage, jobs); err != nil {
		return err
	}
	entries = active
	c.step = "verify"
	if err := pruneUnlisted(stage, entries); err != nil {
		return fmt.Errorf("remove obsolete installed payloads: %w", err)
	}
	if !verifyAllFast(stage, entries, current) {
		return errors.New("SHA-256 verification failed; the previous install was kept")
	}
	if err := verifyPlugins(stage, manifest.Plugins); err != nil {
		return err
	}
	for _, name := range c.Platform.ExecFiles {
		if err := os.Chmod(filepath.Join(stage, filepath.FromSlash(name)), 0755); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("make %s executable: %w", name, err)
		}
	}
	record := installedRecord{Version: manifest.Version, Files: map[string]string{}}
	if manifest.Network != nil {
		record.NetworkProtocol = manifest.Network.Protocol
		c.netProtocol = manifest.Network.Protocol
	}
	record.Plugins = append(record.Plugins, manifest.Plugins...)
	record.Stats = map[string]fileStat{}
	for _, entry := range entries {
		record.Files[entry.Path] = strings.ToLower(entry.SHA256)
		if st, ok := statOf(stage, entry.Path); ok && entry.Size >= 0 {
			record.Stats[entry.Path] = st
		}
	}
	data, _ := json.MarshalIndent(record, "", "  ")
	if err := os.WriteFile(filepath.Join(stage, "version.json"), append(data, '\n'), 0600); err != nil {
		return fmt.Errorf("write version record: %w", err)
	}
	c.step = "activate"
	if err := c.swapIn(stage, oldGame, entries); err != nil {
		return err
	}
	_ = os.RemoveAll(filepath.Join(c.InstallRoot, ".downloads", manifest.Version))
	return nil
}

func (c *Client) downloadPluginSignature(ctx context.Context, version, relative, target string) error {
	url := strings.TrimRight(c.BaseURL, "/") + "/friends/" + c.Platform.FilesPrefix + version + "/" + relative
	data, err := c.get(ctx, url, nil)
	if err != nil {
		return fmt.Errorf("download plugin signature %s: %w", relative, err)
	}
	if len(data) != 384 {
		return fmt.Errorf("plugin signature %s is not a 3072-bit RSA signature", relative)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0600)
}

// VerifyInstalled checks the installed game files against the version record (run before every start).
func (c *Client) VerifyInstalled() error {
	c.defaults()
	game := filepath.Join(c.InstallRoot, "game")
	if _, err := os.Stat(filepath.Join(game, c.Platform.GameExe)); err != nil {
		return errors.New("no installed friends game is available offline")
	}
	record, ok := readInstalled(filepath.Join(game, "version.json"))
	if !ok {
		return errors.New("installed game has no valid version record")
	}
	for path, want := range record.Files {
		if !safeRelativePath(path) {
			return fmt.Errorf("offline install integrity check failed for unsafe path %s", path)
		}
		if want == "" {
			continue
		}
		if installedHash(game, path) != strings.ToLower(want) {
			return fmt.Errorf("offline install integrity check failed for %s", path)
		}
	}
	if record.Files[c.Platform.GameExe] == "" {
		return errors.New("installed version record does not cover the game executable")
	}
	if err := verifyPlugins(game, record.Plugins); err != nil {
		return fmt.Errorf("offline plugin verification failed: %w", err)
	}
	return nil
}

func manifestEntries(m Manifest) ([]FileEntry, error) {
	if !versionPattern.MatchString(m.Version) {
		return nil, errors.New("manifest has an invalid version")
	}
	if m.Channel != "friends" {
		return nil, errors.New("manifest channel is not friends")
	}
	seen := map[string]bool{}
	entries := append([]FileEntry(nil), m.Files...)
	if len(entries) == 0 && len(m.Plugins) == 0 {
		return nil, errors.New("manifest contains no game payload")
	}
	for _, p := range m.Plugins {
		if !pluginIDPattern.MatchString(p.ID) || !versionPattern.MatchString(p.Version) || p.File != "plugins/"+p.ID+".hhplugin" || p.SignatureFile != p.File+".sig" || p.Size < 0 || !digestPattern.MatchString(p.SHA256) {
			return nil, fmt.Errorf("manifest plugin %q is malformed", p.ID)
		}
		entries = append(entries, FileEntry{Path: p.File, Size: p.Size, SHA256: p.SHA256})
		// Signature bytes are covered by the signed manifest's plugin metadata but don't have a hash there.
		entries = append(entries, FileEntry{Path: p.SignatureFile, Size: -1})
	}
	for _, e := range entries {
		folded := strings.ToLower(e.Path)
		if !safeRelativePath(e.Path) || seen[folded] {
			return nil, fmt.Errorf("manifest contains unsafe or duplicate path %q", e.Path)
		}
		if strings.EqualFold(e.Path, "version.json") {
			return nil, errors.New("manifest reserves version.json for install metadata")
		}
		for prefix := filepath.ToSlash(filepath.Dir(filepath.FromSlash(e.Path))); prefix != "." && prefix != "/"; prefix = filepath.ToSlash(filepath.Dir(prefix)) {
			if seen[strings.ToLower(prefix)] {
				return nil, fmt.Errorf("manifest path collides with a file: %q", e.Path)
			}
		}
		for prior := range seen {
			if strings.HasPrefix(prior, folded+"/") {
				return nil, fmt.Errorf("manifest path collides with a directory: %q", e.Path)
			}
		}
		seen[folded] = true
		if e.Size < 0 && strings.HasSuffix(e.Path, ".sig") {
			continue
		}
		if e.Size < 0 || !digestPattern.MatchString(e.SHA256) {
			return nil, fmt.Errorf("manifest file %q has invalid size or SHA-256", e.Path)
		}
	}
	if m.Launcher.MinVersion != "" && !versionPattern.MatchString(m.Launcher.MinVersion) {
		return nil, errors.New("manifest minimum launcher version is invalid")
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

func safeRelativePath(name string) bool {
	if name == "" || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") || filepath.IsAbs(name) {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." || strings.TrimRight(part, " .") != part {
			return false
		}
		if strings.ContainsAny(part, "<>\"|?*#%") {
			return false
		}
		base := strings.ToUpper(strings.TrimSuffix(part, "."))
		base = strings.SplitN(base, ".", 2)[0]
		switch base {
		case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
			return false
		}
	}
	return true
}
func verifySignature(pemBytes, data, sig []byte) error {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return errors.New("embedded public key is invalid")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return err
	}
	key, ok := parsed.(*rsa.PublicKey)
	if !ok || key.Size() != 384 {
		return errors.New("manifest key is not RSA-3072")
	}
	h := sha256.Sum256(data)
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, h[:], sig); err != nil {
		return errors.New("RSA-3072/SHA-256 signature did not verify")
	}
	return nil
}
func verifyPlugins(root string, plugins []PluginEntry) error {
	for _, plugin := range plugins {
		if !pluginIDPattern.MatchString(plugin.ID) || !versionPattern.MatchString(plugin.Version) || plugin.File != "plugins/"+plugin.ID+".hhplugin" || plugin.SignatureFile != plugin.File+".sig" || !safeRelativePath(plugin.File) || !safeRelativePath(plugin.SignatureFile) || !digestPattern.MatchString(plugin.SHA256) {
			return fmt.Errorf("plugin %q metadata is invalid", plugin.ID)
		}
		path := filepath.Join(root, filepath.FromSlash(plugin.File))
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("plugin %s package is missing: %w", plugin.ID, err)
		}
		h := sha256.Sum256(data)
		if hex.EncodeToString(h[:]) != strings.ToLower(plugin.SHA256) {
			return fmt.Errorf("plugin %s SHA-256 failed", plugin.ID)
		}
		sig, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(plugin.SignatureFile)))
		if err != nil {
			return fmt.Errorf("plugin %s signature file is missing: %w", plugin.ID, err)
		}
		if err := verifySignature(embeddedPublicKey, data, sig); err != nil {
			return fmt.Errorf("plugin %s signature failed: %w", plugin.ID, err)
		}
	}
	return nil
}
func versionNewer(required, current string) bool {
	a, aok := parseVersion(required)
	b, bok := parseVersion(current)
	if !aok || !bok {
		return false
	}
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}
func parseVersion(s string) ([3]int, bool) {
	var v [3]int
	if !versionPattern.MatchString(s) {
		return v, false
	}
	_, err := fmt.Sscanf(s, "%d.%d.%d", &v[0], &v[1], &v[2])
	return v, err == nil
}

func (c *Client) get(ctx context.Context, url string, headers http.Header) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if headers != nil {
		req.Header = headers
	}
	resp, err := c.doWithIdleTimeout(req, c.readIdleTimeout())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 512<<20))
}
// getTracked is get for a file with a progress bar: every chunk is reported to t as bytes of job.
func (c *Client) getTracked(ctx context.Context, url string, job FileEntry, t *updateTracker) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.doWithIdleTimeout(req, c.readIdleTimeout())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	t.begin(job.Path)
	var out []byte
	body := io.LimitReader(resp.Body, 512<<20)
	buffer := make([]byte, 64*1024)
	for {
		n, readErr := body.Read(buffer)
		if n > 0 {
			out = append(out, buffer[:n]...)
			t.advance(job.Path, int64(len(out)), int64(n))
		}
		if errors.Is(readErr, io.EOF) {
			return out, nil
		}
		if readErr != nil {
			return nil, readErr
		}
	}
}

// download fetches one file as a run of its own (its own progress total); the updater uses downloadTracked with the run's tracker.
func (c *Client) download(ctx context.Context, version string, e FileEntry, part string) error {
	resumed := func(FileEntry) int64 {
		if info, err := os.Stat(part); err == nil && info.Size() <= e.Size {
			return info.Size()
		}
		return 0
	}
	return c.downloadTracked(ctx, version, e, part, newUpdateTracker([]FileEntry{e}, resumed, c.emitProgress, nil))
}

// downloadTracked downloads e into part (resuming with HTTP Range, retrying up to maxDownloadRetries) and reports its bytes to the
// run's tracker t: bytes on disk count once, a restarted file holds its share instead of moving the bar back (T-1342).
func (c *Client) downloadTracked(ctx context.Context, version string, e FileEntry, part string, t *updateTracker) error {
	if e.Size < 0 {
		return errors.New("cannot download a manifest entry without a size")
	}
	url := strings.TrimRight(c.BaseURL, "/") + "/friends/" + c.Platform.FilesPrefix + version + "/" + e.Path
	t.begin(e.Path)
	for attempt := 1; attempt <= maxDownloadRetries+1; attempt++ {
		var offset int64
		if info, err := os.Stat(part); err == nil {
			offset = info.Size()
			if offset > e.Size {
				_ = os.Remove(part)
				offset = 0
			} else if offset == e.Size {
				if hashFile(part) == strings.ToLower(e.SHA256) {
					t.finish(e.Path)
					return nil
				}
				_ = os.Remove(part)
				offset = 0
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		resp, err := c.doWithIdleTimeout(req, c.readIdleTimeout())
		if err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("download %s: %w", e.Path, ctx.Err())
			}
			if attempt <= maxDownloadRetries {
				c.say(fmt.Sprintf("Download interrupted; retrying %s (%d/%d)...", e.Path, attempt, maxDownloadRetries))
			}
			continue
		}
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			status := resp.StatusCode
			resp.Body.Close()
			if status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500 {
				if attempt <= maxDownloadRetries {
					c.say(fmt.Sprintf("Download server busy; retrying %s (%d/%d)...", e.Path, attempt, maxDownloadRetries))
				}
				continue
			}
			return fmt.Errorf("download %s: HTTP %d", e.Path, status)
		}
		appendMode := offset > 0 && resp.StatusCode == http.StatusPartialContent
		if resp.StatusCode == http.StatusPartialContent {
			var start, end, total int64
			if n, scanErr := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &total); scanErr != nil || n != 3 || start != offset || end < start || total != e.Size {
				resp.Body.Close()
				return fmt.Errorf("download %s: invalid Content-Range for resume", e.Path)
			}
		}
		flags := os.O_CREATE | os.O_WRONLY
		if appendMode {
			flags |= os.O_APPEND
		} else {
			flags |= os.O_TRUNC
		}
		f, err := os.OpenFile(part, flags, 0600)
		if err != nil {
			resp.Body.Close()
			return err
		}
		requestOffset := offset
		if !appendMode {
			requestOffset = 0
		}
		transferStart := time.Now()
		var transferred int64
		lastStatus := transferStart
		buffer := make([]byte, 64*1024)
		var transferErr error
		for {
			n, readErr := resp.Body.Read(buffer)
			if n > 0 {
				remaining := e.Size - requestOffset - transferred
				if int64(n) > remaining {
					transferErr = fmt.Errorf("download %s exceeds its manifest size", e.Path)
					break
				}
				written, writeErr := f.Write(buffer[:n])
				transferred += int64(written)
				if writeErr != nil {
					transferErr = writeErr
					break
				}
				if written != n {
					transferErr = io.ErrShortWrite
					break
				}
				t.advance(e.Path, requestOffset+transferred, int64(written))
				if time.Since(lastStatus) >= time.Second {
					elapsed := time.Since(transferStart).Seconds()
					mbps := float64(transferred) / (1024 * 1024) / maxFloat(elapsed, 0.001)
					c.say(fmt.Sprintf("Downloading %s: %.1f MB / %.1f MB (%.2f MB/s)", e.display(), float64(requestOffset+transferred)/(1024*1024), float64(e.Size)/(1024*1024), mbps))
					lastStatus = time.Now()
				}
			}
			if readErr != nil {
				if !errors.Is(readErr, io.EOF) {
					transferErr = readErr
				}
				break
			}
		}
		bodyCloseErr := resp.Body.Close()
		fileCloseErr := f.Close()
		if transferErr != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("download %s: %w", e.Path, ctx.Err())
			}
			if attempt <= maxDownloadRetries {
				c.say(fmt.Sprintf("Download interrupted; retrying %s (%d/%d)...", e.Path, attempt, maxDownloadRetries))
			}
			continue
		}
		if bodyCloseErr != nil {
			return bodyCloseErr
		}
		if fileCloseErr != nil {
			return fileCloseErr
		}
		info, err := os.Stat(part)
		if err != nil {
			return err
		}
		if info.Size() < e.Size {
			if attempt <= maxDownloadRetries {
				c.say(fmt.Sprintf("Download incomplete; retrying %s (%d/%d)...", e.Path, attempt, maxDownloadRetries))
			}
			continue
		}
		if info.Size() != e.Size {
			return fmt.Errorf("download %s has an unexpected size", e.Path)
		}
		file, err := os.Open(part)
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(h, file)
		file.Close()
		if err != nil {
			return err
		}
		if hex.EncodeToString(h.Sum(nil)) != strings.ToLower(e.SHA256) {
			_ = os.Remove(part)
			return fmt.Errorf("SHA-256 verification failed for %s", e.Path)
		}
		t.finish(e.Path)
		elapsed := time.Since(transferStart).Seconds()
		mbps := float64(transferred) / (1024 * 1024) / maxFloat(elapsed, 0.001)
		c.say(fmt.Sprintf("Downloaded %s: %.1f MB / %.1f MB (%.2f MB/s)", e.display(), float64(e.Size)/(1024*1024), float64(e.Size)/(1024*1024), mbps))
		return nil
	}
	return fmt.Errorf("download %s did not complete after %d attempts", e.Path, maxDownloadRetries+1)
}

func maxFloat(value, minimum float64) float64 {
	if value < minimum {
		return minimum
	}
	return value
}

func (c *Client) readIdleTimeout() time.Duration {
	if c.IdleReadTimeout > 0 {
		return c.IdleReadTimeout
	}
	return idleReadTimeout
}

func (c *Client) doWithIdleTimeout(req *http.Request, timeout time.Duration) (*http.Response, error) {
	requestCtx, cancel := context.WithCancel(req.Context())
	response, err := c.HTTP.Do(req.WithContext(requestCtx))
	if err != nil {
		cancel()
		return nil, err
	}
	response.Body = &idleTimeoutBody{ReadCloser: response.Body, cancel: cancel, timeout: timeout}
	return response, nil
}

type idleTimeoutBody struct {
	io.ReadCloser
	cancel  context.CancelFunc
	timeout time.Duration
}

func (b *idleTimeoutBody) Read(data []byte) (int, error) {
	timer := time.AfterFunc(b.timeout, b.cancel)
	n, err := b.ReadCloser.Read(data)
	timer.Stop()
	return n, err
}

func (b *idleTimeoutBody) Close() error {
	b.cancel()
	return b.ReadCloser.Close()
}

func readInstalled(path string) (installedRecord, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return installedRecord{}, false
	}
	var r installedRecord
	if json.Unmarshal(data, &r) != nil || !versionPattern.MatchString(r.Version) {
		return installedRecord{}, false
	}
	return r, true
}
func installedHash(root, path string) string {
	return hashFile(filepath.Join(root, filepath.FromSlash(path)))
}
func hashFile(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}
func verifyAll(root string, entries []FileEntry) bool {
	for _, e := range entries {
		if e.Size < 0 {
			continue
		}
		if installedHash(root, e.Path) != strings.ToLower(e.SHA256) {
			return false
		}
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(e.Path)))
		if err != nil || info.Size() != e.Size {
			return false
		}
	}
	return true
}
// statOf reads the size and mtime of an installed file.
func statOf(root, path string) (fileStat, bool) {
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil || info.IsDir() {
		return fileStat{}, false
	}
	return fileStat{Size: info.Size(), MTime: info.ModTime().UnixNano()}, true
}

// fastMatch is true when the record vouches for the file (same size and mtime, recorded hash equal to the wanted one).
func fastMatch(root string, e FileEntry, r installedRecord) bool {
	st, ok := statOf(root, e.Path)
	rec, has := r.Stats[e.Path]
	return ok && has && rec == st && st.Size == e.Size && r.Files[e.Path] == strings.ToLower(e.SHA256)
}

// verifyAllFast is verifyAll that skips hashing files the record vouches for.
func verifyAllFast(root string, entries []FileEntry, r installedRecord) bool {
	for _, e := range entries {
		if e.Size < 0 || fastMatch(root, e, r) {
			continue
		}
		if installedHash(root, e.Path) != strings.ToLower(e.SHA256) {
			return false
		}
		if st, ok := statOf(root, e.Path); !ok || st.Size != e.Size {
			return false
		}
	}
	return true
}

func verifyInstalled(root string, entries []FileEntry, r installedRecord) bool {
	if !verifyAllFast(root, entries, r) {
		return false
	}
	for _, e := range entries {
		if e.Size >= 0 && r.Files[e.Path] != strings.ToLower(e.SHA256) {
			return false
		}
	}
	return true
}
func copyTree(source, dest string) error {
	return filepath.WalkDir(source, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dest, rel)
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink in installed tree: %s", rel)
		}
		if d.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		// Hard links keep an update from copying a multi-GB install: unchanged packs are shared with the old folder.
		// Files are never written in place (downloads are renamed over the target), so the old install stays intact.
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		if err := os.Link(path, target); err == nil {
			return nil
		}
		return copyFile(path, target)
	})
}
func copyFile(source, dest string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func pruneUnlisted(root string, entries []FileEntry) error {
	allowed := map[string]bool{"version.json": true}
	for _, entry := range entries {
		isPluginSignature := strings.HasSuffix(strings.ToLower(entry.Path), ".hhplugin.sig") && safeRelativePath(entry.Path)
		if entry.Size >= 0 || isPluginSignature {
			allowed[strings.ToLower(filepath.FromSlash(entry.Path))] = true
		}
	}
	var directories []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		normalized := strings.ToLower(filepath.ToSlash(rel))
		if d.IsDir() {
			directories = append(directories, path)
			return nil
		}
		if normalized == "notes" || strings.HasPrefix(normalized, "notes/") {
			return nil
		}
		if !allowed[strings.ToLower(rel)] {
			return os.Remove(path)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Slice(directories, func(i, j int) bool { return len(directories[i]) > len(directories[j]) })
	for _, directory := range directories {
		rel, _ := filepath.Rel(root, directory)
		normalized := strings.ToLower(filepath.ToSlash(rel))
		if normalized == "notes" || strings.HasPrefix(normalized, "notes/") {
			continue
		}
		_ = os.Remove(directory)
	}
	return nil
}

func recoverInstall(root string) error {
	game := filepath.Join(root, "game")
	backup := filepath.Join(root, ".game-previous")
	if _, err := os.Stat(game); os.IsNotExist(err) {
		if _, backupErr := os.Stat(backup); backupErr == nil {
			if err := os.Rename(backup, game); err != nil {
				return fmt.Errorf("restore interrupted update backup: %w", err)
			}
		}
		return nil
	}
	if _, err := os.Stat(backup); err == nil {
		return os.RemoveAll(backup)
	}
	return nil
}

// selfUpdate downloads the newer launcher named in the signed manifest, checks size and SHA-256,
// and swaps it in place: running exe -> .old (Windows allows renaming a running exe), new -> exe.
func (c *Client) selfUpdate(ctx context.Context, meta LauncherMeta) error {
	c.defaults()
	rel := meta.Path
	if rel == "" {
		rel = c.Platform.LauncherPath
	}
	if strings.Contains(rel, "..") || filepath.IsAbs(rel) {
		return fmt.Errorf("bad launcher path %q", rel)
	}
	url := strings.TrimRight(c.BaseURL, "/") + "/friends/" + strings.TrimLeft(filepath.ToSlash(rel), "/")
	c.say("Updating the launcher to " + meta.Version + "...")
	// T-1342: the launcher download has its own bar (the launcher restarts afterwards and the game update is a new run).
	job := FileEntry{Path: rel, Size: meta.Size, Label: "Launcher " + meta.Version}
	t := newUpdateTracker([]FileEntry{job}, nil, c.emitProgress, nil)
	t.tick()
	data, err := c.getTracked(ctx, url, job, t)
	if err != nil {
		return fmt.Errorf("download launcher: %w", err)
	}
	if meta.Size > 0 && int64(len(data)) != meta.Size {
		return fmt.Errorf("launcher size %d, manifest says %d", len(data), meta.Size)
	}
	sum := sha256.Sum256(data)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), meta.SHA256) {
		return errors.New("launcher SHA-256 does not match the signed manifest")
	}
	t.finish(job.Path)
	newPath, oldPath := c.SelfPath+".new", c.SelfPath+".old"
	if err := os.WriteFile(newPath, data, 0755); err != nil {
		return fmt.Errorf("write new launcher: %w", err)
	}
	// T-1067: check the file on disk too before the swap. An antivirus can remove or empty a file right after it is written;
	// swapping then would leave no working launcher.
	if !strings.EqualFold(hashFile(newPath), meta.SHA256) {
		_ = os.Remove(newPath)
		return errors.New("the new launcher could not be saved (it changed or vanished after writing; an antivirus may have removed it)")
	}
	_ = os.Remove(oldPath)
	if err := os.Rename(c.SelfPath, oldPath); err != nil {
		_ = os.Remove(newPath)
		return fmt.Errorf("move running launcher aside: %w", err)
	}
	if err := os.Rename(newPath, c.SelfPath); err != nil {
		_ = os.Rename(oldPath, c.SelfPath)
		return fmt.Errorf("put new launcher in place: %w", err)
	}
	return nil
}

// CleanupOldLauncher removes the previous exe left by a self-update (call at start).
func CleanupOldLauncher(selfPath string) {
	if selfPath != "" {
		_ = os.Remove(selfPath + ".old")
	}
}

// renameRetry retries a rename: Explorer, antivirus scans and a just-exited game briefly hold handles.
func (c *Client) renameRetry(from, to string) error {
	delay := c.SwapRetryDelay
	if delay <= 0 {
		delay = 750 * time.Millisecond
	}
	var err error
	for attempt := 1; attempt <= 6; attempt++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		c.logf("rename %s -> %s failed (attempt %d/6): %v", from, to, attempt, err)
		time.Sleep(delay)
	}
	return err
}

// swapIn makes the staged folder the live game folder: folder rename with retries first, then an
// in-place file swap if a locked handle keeps the folder from being renamed.
func (c *Client) swapIn(stage, game string, entries []FileEntry) error {
	backup := filepath.Join(c.InstallRoot, ".game-previous")
	_ = os.RemoveAll(backup)
	if _, err := os.Stat(game); err != nil {
		return c.renameRetry(stage, game)
	}
	if err := c.renameRetry(game, backup); err != nil {
		c.say("Game folder is busy; swapping files in place...")
		c.logf("folder swap blocked (%v); falling back to in-place swap", err)
		if ierr := inPlaceSwap(stage, game, entries); ierr != nil {
			return fmt.Errorf("preserve current install: %v; in-place swap also failed: %w", err, ierr)
		}
		return nil
	}
	if err := c.renameRetry(stage, game); err != nil {
		_ = os.Rename(backup, game)
		return fmt.Errorf("activate staged install (previous restored): %w", err)
	}
	_ = os.RemoveAll(backup)
	return nil
}

// inPlaceSwap moves each staged file over the live one (old file parked as .hhold, restored on failure),
// leaves notes/ alone, removes unlisted leftovers and writes version.json last.
func inPlaceSwap(stage, game string, entries []FileEntry) error {
	type moved struct{ dest, old string }
	var done []moved
	rollback := func() {
		for i := len(done) - 1; i >= 0; i-- {
			_ = os.Remove(done[i].dest)
			if done[i].old != "" {
				_ = os.Rename(done[i].old, done[i].dest)
			}
		}
	}
	err := filepath.WalkDir(stage, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(stage, path)
		if err != nil || rel == "." {
			return err
		}
		norm := strings.ToLower(filepath.ToSlash(rel))
		if norm == "notes" || strings.HasPrefix(norm, "notes/") || norm == "version.json" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		dest := filepath.Join(game, rel)
		if d.IsDir() {
			return os.MkdirAll(dest, 0700)
		}
		if hashFile(path) != "" && hashFile(path) == hashFile(dest) {
			return nil
		}
		m := moved{dest: dest}
		if _, err := os.Stat(dest); err == nil {
			m.old = dest + ".hhold"
			_ = os.Remove(m.old)
			if err := os.Rename(dest, m.old); err != nil {
				return fmt.Errorf("cannot replace %s: %w", rel, err)
			}
		}
		done = append(done, m)
		if err := os.Rename(path, dest); err != nil {
			if cerr := copyFile(path, dest); cerr != nil {
				return fmt.Errorf("cannot place %s: %w", rel, cerr)
			}
		}
		return nil
	})
	if err == nil {
		err = pruneUnlisted(game, entries)
	}
	if err == nil {
		err = os.Rename(filepath.Join(stage, "version.json"), filepath.Join(game, "version.json"))
		if err != nil {
			data, rerr := os.ReadFile(filepath.Join(stage, "version.json"))
			if rerr == nil {
				err = os.WriteFile(filepath.Join(game, "version.json"), data, 0600)
			}
		}
	}
	if err != nil {
		rollback()
		return err
	}
	for _, m := range done {
		if m.old != "" {
			_ = os.Remove(m.old)
		}
	}
	return nil
}

// InstalledVersion returns the version recorded in the installed game folder.
func InstalledVersion(installRoot string) (string, bool) {
	r, ok := readInstalled(filepath.Join(installRoot, "game", "version.json"))
	return r.Version, ok
}

// ManifestSize returns the version and the total download size of the current signed manifest (used by the installer to show how
// much space is needed). Nothing is downloaded.
func (c *Client) ManifestSize(ctx context.Context) (version string, bytes int64, err error) {
	c.defaults()
	manifest, entries, err := c.loadManifest(ctx)
	if err != nil {
		return "", 0, err
	}
	for _, e := range entries {
		if e.Size > 0 {
			bytes += e.Size
		}
	}
	return manifest.Version, bytes, nil
}

// optionalWanted: an optional entry is fetched when the caller asked for it or an older copy is already installed.
func (c *Client) optionalWanted(stage string, e FileEntry) bool {
	for _, p := range c.WantOptional {
		if p == e.Path {
			return true
		}
	}
	_, err := os.Stat(filepath.Join(stage, filepath.FromSlash(e.Path)))
	return err == nil
}

// downloadAll fetches the jobs with at most MaxParallel (default 3) concurrent downloads. Each file resumes from its
// .part file (HTTP Range) and is verified with SHA-256 before it is staged. The first error cancels the rest.
func (c *Client) downloadAll(ctx context.Context, version, stage string, jobs []FileEntry) error {
	limit := c.MaxParallel
	if limit <= 0 {
		limit = 3
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// T-1342: one tracker for the whole run; total = the bytes of every job (only missing or changed files).
	t := newUpdateTracker(jobs, c.partBytes(version), c.emitProgress, nil)
	t.tick() // the bar shows the whole size at once ("0 MB of 450 MB  -  calculating...")
	stopTick := make(chan struct{})
	tickDone := make(chan struct{})
	go func() {
		defer close(tickDone)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopTick:
				return
			case <-ticker.C:
				t.tick()
			}
		}
	}()
	defer func() {
		close(stopTick)
		<-tickDone
		t.end()
	}()
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	var firstErr error
	var errOnce sync.Once
	for _, entry := range jobs {
		entry := entry
		sem <- struct{}{}
		if ctx.Err() != nil {
			<-sem
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if err := c.downloadOne(ctx, version, stage, entry, t); err != nil {
				errOnce.Do(func() { firstErr = err; cancel() })
			}
		}()
	}
	wg.Wait()
	return firstErr
}

func (c *Client) downloadOne(ctx context.Context, version, stage string, entry FileEntry, t *updateTracker) error {
	c.say("Downloading " + entry.display())
	dest := filepath.Join(stage, filepath.FromSlash(entry.Path))
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	cache := filepath.Join(c.InstallRoot, ".downloads", version, filepath.FromSlash(entry.Path)+".part")
	if err := os.MkdirAll(filepath.Dir(cache), 0700); err != nil {
		return err
	}
	if err := c.downloadTracked(ctx, version, entry, cache, t); err != nil {
		return err
	}
	// dest may be a hard link to the previous install, so it is replaced, never truncated.
	_ = os.Remove(dest)
	// T-1342: hard-link the verified download into the stage and keep the .part until the run is activated (update() removes
	// .downloads/<version> then). A run that fails later (another file, disk, swap) leaves its finished files there, so the automatic
	// retry counts them as done at once instead of fetching them again and moving the bar back. Same volume: no extra space.
	if err := os.Link(cache, dest); err == nil {
		return nil
	}
	// No hard links (FAT/exFAT): rename (no copy of multi-GB packs), copy as the last resort.
	if err := os.Rename(cache, dest); err != nil {
		if cerr := copyFile(cache, dest); cerr != nil {
			return fmt.Errorf("stage %s: %w", entry.Path, cerr)
		}
		_ = os.Remove(cache)
	}
	return nil
}

// PrepareOnline is called before the launcher starts or joins an online session (Invite/Join/Queue/Sessions).
// It updates the game (delta, so a network-only fix touches just the network pack patch), fetches the optional
// hh-net.exe module, and refuses when the session needs a newer network protocol than the newest release carries.
// requiredProtocol 0 means "no particular requirement" (only the optional module is ensured).
func (c *Client) PrepareOnline(ctx context.Context, requiredProtocol int) error {
	have := false
	for _, p := range c.WantOptional {
		if p == NetHelperPath {
			have = true
		}
	}
	if !have {
		c.WantOptional = append(c.WantOptional, NetHelperPath)
	}
	if err := c.Update(ctx); err != nil {
		return err
	}
	if requiredProtocol > 0 && c.netProtocol < requiredProtocol {
		return fmt.Errorf("the session needs network protocol %d but the newest release carries %d; ask the host to update or wait for a new release", requiredProtocol, c.netProtocol)
	}
	return nil
}

// NetHelperPath is the manifest path of the optional Tailscale helper module.
const NetHelperPath = "hh-net.exe"

// InstalledNetworkProtocol reports the protocol of the installed network module.
func InstalledNetworkProtocol(installRoot string) int {
	rec, ok := readInstalled(filepath.Join(installRoot, "game", "version.json"))
	if !ok {
		return 0
	}
	return rec.NetworkProtocol
}

// checkSpace refuses to start a download that cannot fit: bytes still to fetch (already downloaded .part bytes do not count)
// plus, when hard links are not available on this volume, a copy of the installed game.
func (c *Client) checkSpace(version, stage, game string, jobs []FileEntry) error {
	var need int64
	for _, j := range jobs {
		need += j.Size
		part := filepath.Join(c.InstallRoot, ".downloads", version, filepath.FromSlash(j.Path)+".part")
		if info, err := os.Stat(part); err == nil && info.Size() <= j.Size {
			need -= info.Size()
		}
	}
	if !canHardLink(stage) {
		var installed int64
		_ = filepath.WalkDir(game, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if info, ierr := d.Info(); ierr == nil {
					installed += info.Size()
				}
			}
			return nil
		})
		need += installed
	}
	free := c.FreeBytes
	if free == nil {
		free = freeBytes
	}
	return checkDiskSpace(free, c.InstallRoot, need)
}

// canHardLink probes whether the stage folder's volume supports hard links (NTFS and ext4 do; FAT and exFAT do not).
func canHardLink(dir string) bool {
	a := filepath.Join(dir, ".linkprobe-a")
	b := filepath.Join(dir, ".linkprobe-b")
	_ = os.Remove(a)
	_ = os.Remove(b)
	if err := os.WriteFile(a, []byte("x"), 0600); err != nil {
		return false
	}
	defer os.Remove(a)
	defer os.Remove(b)
	return os.Link(a, b) == nil
}

// cleanStaleDownloads removes partial downloads of other versions and staging folders left by earlier crashes.
func (c *Client) cleanStaleDownloads(version string) {
	root := filepath.Join(c.InstallRoot, ".downloads")
	if entries, err := os.ReadDir(root); err == nil {
		for _, e := range entries {
			if e.Name() != version {
				_ = os.RemoveAll(filepath.Join(root, e.Name()))
			}
		}
	}
	if entries, err := os.ReadDir(c.InstallRoot); err == nil {
		for _, e := range entries {
			if e.IsDir() && strings.HasPrefix(e.Name(), ".game-stage-") {
				_ = os.RemoveAll(filepath.Join(c.InstallRoot, e.Name()))
			}
		}
	}
}
