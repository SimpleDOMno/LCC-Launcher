package launcher

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const maxRunArchive = 200 << 20

var runNamePattern = regexp.MustCompile(`^run[0-9]{1,8}$`)

type RunUploader struct {
	RunRoot, PendingRoot, StatePath, BaseURL, FriendKey string
	HTTP                                                *http.Client
	Status                                              func(string)
	// LogPath (launcher.log) is added to each run zip when the file exists.
	LogPath string
}

func (u *RunUploader) UploadRuns(ctx context.Context, names []string) error {
	if u.HTTP == nil {
		u.HTTP = http.DefaultClient
	}
	if err := os.MkdirAll(u.PendingRoot, 0700); err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		if !runNamePattern.MatchString(name) {
			continue
		}
		if u.uploaded(name) {
			continue
		}
		folder := filepath.Join(u.RunRoot, name)
		if !HasNotes(folder) {
			continue
		}
		archive := filepath.Join(u.PendingRoot, name+".zip")
		if _, err := os.Stat(archive); os.IsNotExist(err) {
			f, err := os.Create(archive)
			if err != nil {
				return err
			}
			zipErr := ZipRunWithLog(folder, u.LogPath, f)
			closeErr := f.Close()
			if zipErr != nil {
				_ = os.Remove(archive)
				return zipErr
			}
			if closeErr != nil {
				_ = os.Remove(archive)
				return closeErr
			}
		}
		if info, err := os.Stat(archive); err != nil {
			return err
		} else if info.Size() > maxRunArchive {
			return errors.New("run notes exceed the 200 MB upload limit")
		}
	}
	err := u.RetryPending(ctx)
	if err != nil && u.Status != nil {
		u.Status("Upload failed; notes are saved for retry on next start.")
	}
	return err
}
func (u *RunUploader) RetryPending(ctx context.Context) error {
	entries, err := os.ReadDir(u.PendingRoot)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".zip") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".zip")
		if !runNamePattern.MatchString(name) || u.uploaded(name) {
			continue
		}
		if err := u.send(ctx, name, filepath.Join(u.PendingRoot, entry.Name())); err != nil {
			return err
		}
		if err := u.markUploaded(name); err != nil {
			return err
		}
		_ = os.Remove(filepath.Join(u.PendingRoot, entry.Name()))
	}
	return nil
}
func (u *RunUploader) send(ctx context.Context, name, path string) error {
	if u.BaseURL == "" || u.FriendKey == "" {
		return errors.New("upload URL or friend key is missing")
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() > maxRunArchive {
		return errors.New("run notes exceed the 200 MB upload limit")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(u.BaseURL, "/"), f)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/zip")
	req.ContentLength = info.Size()
	req.Header.Set("X-Friend-Key", u.FriendKey)
	req.Header.Set("X-Run-Name", name)
	resp, err := u.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("upload returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}
func HasNotes(root string) bool {
	found := false
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ".png") {
			found = true
			return filepath.SkipAll
		}
		if strings.EqualFold(d.Name(), "screenshots.csv") {
			data, e := os.ReadFile(path)
			if e == nil && hasCSVRows(data) {
				found = true
				return filepath.SkipAll
			}
		}
		return nil
	})
	return found
}
func hasCSVRows(data []byte) bool {
	lines := bytes.Split(data, []byte{'\n'})
	for _, line := range lines[1:] {
		if strings.TrimSpace(string(line)) != "" {
			return true
		}
	}
	return false
}
func ZipRun(root string, out io.Writer) error { return ZipRunWithLog(root, "", out) }

// ZipRunWithLog zips the run notes and, if logPath exists, its last 256 KB as launcher.log.
func ZipRunWithLog(root, logPath string, out io.Writer) error {
	w := zip.NewWriter(out)
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink in notes: %s", path)
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		header, e := zip.FileInfoHeader(info)
		if e != nil {
			return e
		}
		header.Name = filepath.ToSlash(rel)
		header.Method = zip.Deflate
		dst, e := w.CreateHeader(header)
		if e != nil {
			return e
		}
		src, e := os.Open(path)
		if e != nil {
			return e
		}
		written, copyErr := io.Copy(dst, io.LimitReader(src, maxRunArchive+1))
		closeErr := src.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if written > maxRunArchive {
			return errors.New("a file in the run notes exceeds the upload limit")
		}
		return nil
	})
	if err == nil && logPath != "" {
		if data, rerr := os.ReadFile(logPath); rerr == nil {
			if len(data) > 256<<10 {
				data = data[len(data)-256<<10:]
			}
			if dst, cerr := w.Create("launcher.log"); cerr == nil {
				_, err = dst.Write(data)
			}
		}
	}
	closeErr := w.Close()
	if err != nil {
		return err
	}
	return closeErr
}
func (u *RunUploader) uploaded(name string) bool {
	state, err := os.ReadFile(u.StatePath)
	if err != nil {
		return false
	}
	var set map[string]bool
	if json.Unmarshal(state, &set) != nil {
		return false
	}
	return set[name]
}
func (u *RunUploader) markUploaded(name string) error {
	state := map[string]bool{}
	if data, err := os.ReadFile(u.StatePath); err == nil {
		_ = json.Unmarshal(data, &state)
	}
	state[name] = true
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(u.StatePath), 0700); err != nil {
		return err
	}
	temp := u.StatePath + ".tmp"
	if err := os.WriteFile(temp, data, 0600); err != nil {
		return err
	}
	return os.Rename(temp, u.StatePath)
}
func (u *RunUploader) HasPending() bool {
	entries, err := os.ReadDir(u.PendingRoot)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".zip") {
			return true
		}
	}
	return false
}
