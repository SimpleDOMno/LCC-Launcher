package launcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Installer logic shared by Windows and Linux (T-1054). Layout of an install folder:
//   <dir>/HexHaggleLauncher[.exe]   the launcher itself
//   <dir>/game/                      the game (version.json lists every file we put there)
//   <dir>/install.json               the marker: its presence means "this launcher is installed here"
// Settings (launcher.cfg, tester id, logs, pending uploads) stay in the user's config/data folder and are not part of <dir>.
// Nothing here ever wipes a whole folder the user chose: only files we installed (the lists below) are removed.

const MarkerName = "install.json"

// InstallMarker is install.json.
type InstallMarker struct {
	Schema          int      `json:"schema"`
	Dir             string   `json:"dir"`
	LauncherVersion string   `json:"launcher_version"`
	Launcher        string   `json:"launcher"`            // launcher file name inside Dir
	Files           []string `json:"files"`               // files we installed outside game/ (slash paths relative to Dir)
	OwnedDirs       []string `json:"owned_dirs"`          // folders we created for our own data, removed as a whole
	Shortcuts       []string `json:"shortcuts,omitempty"` // absolute paths of shortcuts / menu entries we created
}

// NewMarker returns the marker of a fresh install of the given launcher file.
func NewMarker(dir, launcherName, launcherVersion string) InstallMarker {
	return InstallMarker{Schema: 1, Dir: dir, LauncherVersion: launcherVersion, Launcher: launcherName,
		Files: []string{launcherName, MarkerName}, OwnedDirs: []string{".downloads", ".game-previous", "game/notes"}}
}

func ReadMarker(dir string) (InstallMarker, bool) {
	data, err := os.ReadFile(filepath.Join(dir, MarkerName))
	if err != nil {
		return InstallMarker{}, false
	}
	var m InstallMarker
	if json.Unmarshal(data, &m) != nil || m.Launcher == "" {
		return InstallMarker{}, false
	}
	return m, true
}

func WriteMarker(dir string, m InstallMarker) error {
	m.Dir = dir
	data, _ := json.MarshalIndent(m, "", "  ")
	path := filepath.Join(dir, MarkerName)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, append(data, '\n'), 0644); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// ---- path rules ----

// PathRules are the inputs of CheckInstallDir (injectable so the rules can be tested on every platform).
type PathRules struct {
	GOOS      string // "windows" | "linux"
	Downloads string // the user's Downloads folder, "" when unknown
	Home      string // the user's home folder
}

// CheckInstallDir returns an error when dir must not be used and a warning (possibly "") when it can be used with care.
func CheckInstallDir(dir string, r PathRules) (warning string, err error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", errors.New("choose a folder")
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("the folder must be a full path")
	}
	clean := filepath.Clean(dir)
	same := func(a, b string) bool {
		if a == "" || b == "" {
			return false
		}
		a, b = filepath.Clean(a), filepath.Clean(b)
		if r.GOOS == "windows" {
			return strings.EqualFold(a, b)
		}
		return a == b
	}
	if filepath.Dir(clean) == clean {
		return "", errors.New("choose a folder, not the top of a drive")
	}
	if same(clean, r.Downloads) {
		return "", errors.New("the Downloads folder itself can't be used, choose or create a folder inside it or elsewhere")
	}
	if same(clean, r.Home) {
		return "", errors.New("choose a folder inside your home folder, not the home folder itself")
	}
	if r.GOOS == "windows" {
		low := strings.ToLower(filepath.ToSlash(clean))
		if strings.Contains(low, "/program files/") || strings.HasSuffix(low, "/program files") || strings.Contains(low, "/program files (x86)/") {
			warning = "Program Files needs administrator rights and the launcher can't update itself there. A folder in your user profile is better."
		}
	}
	if info, statErr := os.Stat(clean); statErr == nil {
		if !info.IsDir() {
			return "", errors.New("that path is a file, not a folder")
		}
	}
	if werr := checkWritable(clean); werr != nil {
		return "", fmt.Errorf("can't write to that folder: %v", werr)
	}
	if entries, rerr := os.ReadDir(clean); rerr == nil && len(entries) > 0 {
		if _, ok := ReadMarker(clean); !ok {
			if warning != "" {
				warning += " "
			}
			warning += "The folder already contains other files; they are left alone."
		}
	}
	return warning, nil
}

// checkWritable creates the folder when needed (and removes only the folders it just created), then writes and removes a probe file.
func checkWritable(dir string) error {
	var created []string
	for p := dir; ; p = filepath.Dir(p) {
		if _, err := os.Stat(p); err == nil {
			break
		}
		created = append(created, p)
		if filepath.Dir(p) == p {
			break
		}
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	probe, err := os.CreateTemp(dir, ".hh-write-test-*")
	if err == nil {
		name := probe.Name()
		probe.Close()
		_ = os.Remove(name)
	}
	for _, p := range created { // deepest first
		_ = os.Remove(p)
	}
	return err
}

// DirSize is the total size of all regular files under dir (0 when it doesn't exist).
func DirSize(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, e := d.Info(); e == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// ---- move / migrate ----

// MoveProgress reports bytes done of total during a copy-based move.
type MoveProgress func(done, total int64)

// MoveTree moves the folder src to dst. On the same volume (and dst absent) it is a rename. Otherwise every file is copied
// (skipping files already copied and identical by size and SHA-256, so an interrupted move resumes), every copy is verified by
// hash, and only then the source files are removed. Files already in dst that are not part of src are never touched.
// Calling it again after an interruption continues where it stopped.
func MoveTree(src, dst string, progress MoveProgress) error {
	src, dst = filepath.Clean(src), filepath.Clean(dst)
	if src == dst {
		return nil
	}
	if rel, err := filepath.Rel(src, dst); err == nil && !strings.HasPrefix(rel, "..") {
		return errors.New("the new folder can't be inside the old one")
	}
	if _, err := os.Stat(src); os.IsNotExist(err) {
		// Interrupted after the last source file was removed: nothing left to do.
		return nil
	}
	if _, err := os.Stat(dst); os.IsNotExist(err) {
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}
		if os.Rename(src, dst) == nil { // same volume: instant and atomic
			if progress != nil {
				progress(1, 1)
			}
			return nil
		}
	}
	type item struct {
		rel  string
		size int64
		dir  bool
	}
	var items []item
	var total int64
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, _ := filepath.Rel(src, path)
		if rel == "." {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink: %s", rel)
		}
		if d.IsDir() {
			items = append(items, item{rel: rel, dir: true})
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		items = append(items, item{rel: rel, size: info.Size()})
		total += info.Size()
		return nil
	})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}
	var done int64
	report := func(n int64) {
		done += n
		if progress != nil {
			progress(done, total)
		}
	}
	for _, it := range items {
		if it.dir {
			if err := os.MkdirAll(filepath.Join(dst, it.rel), 0755); err != nil {
				return err
			}
			continue
		}
		from, to := filepath.Join(src, it.rel), filepath.Join(dst, it.rel)
		if info, err := os.Stat(to); err == nil && info.Size() == it.size && hashFile(to) == hashFile(from) {
			report(it.size) // copied before the interruption
			continue
		}
		if err := copyFileProgress(from, to, report); err != nil {
			return fmt.Errorf("copy %s: %w", it.rel, err)
		}
		if hashFile(from) != hashFile(to) {
			_ = os.Remove(to)
			return fmt.Errorf("verify %s: the copy doesn't match", it.rel)
		}
	}
	// Everything is verified: now remove exactly the files we copied, then folders that became empty.
	for _, it := range items {
		if !it.dir {
			if err := os.Remove(filepath.Join(src, it.rel)); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("remove old file %s: %w", it.rel, err)
			}
		}
	}
	removeEmptyDirs(src)
	return nil
}

func copyFileProgress(from, to string, report func(int64)) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0755); err != nil {
		return err
	}
	part := to + ".hhpart"
	out, err := os.Create(part)
	if err != nil {
		return err
	}
	buf := make([]byte, 1<<20)
	for {
		n, rerr := in.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				out.Close()
				return werr
			}
			report(int64(n))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			return rerr
		}
	}
	if err := out.Close(); err != nil {
		return err
	}
	if info, err := os.Stat(from); err == nil {
		_ = os.Chmod(part, info.Mode().Perm())
	}
	return os.Rename(part, to)
}

// removeEmptyDirs removes dir and its sub-folders when (and only when) they are empty.
func removeEmptyDirs(dir string) {
	var dirs []string
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, path)
		}
		return nil
	})
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, d := range dirs {
		_ = os.Remove(d) // fails (and is ignored) when the folder still holds something
	}
}

// LegacyGameDir returns the old game folder of a pre-installer launcher if it holds a game ("" otherwise).
func LegacyGameDir(legacyInstallRoot string) string {
	game := filepath.Join(legacyInstallRoot, "game")
	if _, ok := readInstalled(filepath.Join(game, "version.json")); ok {
		return game
	}
	return ""
}

// ---- uninstall list ----

// UninstallPlan lists what an uninstall of dir removes. Files are absolute paths of files we installed; Owned are our own data
// folders removed as a whole. Any other file the user put into the folder is not in the plan and stays.
type UninstallPlan struct {
	Dir     string
	Files   []string
	Owned   []string
	Marker  InstallMarker
	Version string
}

func PlanUninstall(dir string) UninstallPlan {
	p := UninstallPlan{Dir: dir}
	m, ok := ReadMarker(dir)
	if !ok {
		m = NewMarker(dir, "", "")
		m.Files = []string{MarkerName}
	}
	p.Marker = m
	seen := map[string]bool{}
	add := func(rel string) {
		if rel == "" || !safeRelativePath(rel) {
			return
		}
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if !seen[path] {
			seen[path] = true
			p.Files = append(p.Files, path)
		}
	}
	for _, f := range m.Files {
		add(f)
	}
	game := filepath.Join(dir, "game")
	if rec, ok := readInstalled(filepath.Join(game, "version.json")); ok {
		p.Version = rec.Version
		add("game/version.json")
		for name := range rec.Files {
			add("game/" + name)
		}
		for _, pl := range rec.Plugins {
			add("game/" + pl.File)
			add("game/" + pl.SignatureFile)
		}
	}
	for _, o := range m.OwnedDirs {
		if safeRelativePath(o) {
			p.Owned = append(p.Owned, filepath.Join(dir, filepath.FromSlash(o)))
		}
	}
	sort.Strings(p.Files)
	return p
}

// RunUninstall removes the plan's files and owned folders, then every folder that became empty (the install folder itself last).
// It returns the number of other files that were left because they are not ours. skip names files that must stay for now
// (the running launcher exe, which is removed separately).
func RunUninstall(p UninstallPlan, skip map[string]bool) (left int, err error) {
	var firstErr error
	for _, f := range p.Files {
		if skip[f] {
			continue
		}
		if e := os.Remove(f); e != nil && !os.IsNotExist(e) && firstErr == nil {
			firstErr = e
		}
	}
	for _, o := range p.Owned {
		if e := os.RemoveAll(o); e != nil && firstErr == nil {
			firstErr = e
		}
	}
	removeEmptyDirs(p.Dir)
	_ = filepath.WalkDir(p.Dir, func(path string, d os.DirEntry, e error) error {
		if e == nil && d.Type().IsRegular() && !skip[path] {
			left++
		}
		return nil
	})
	return left, firstErr
}

// FileSHA256 returns the hex SHA-256 of a file ("" on error).
func FileSHA256(path string) string { return hashFile(path) }
