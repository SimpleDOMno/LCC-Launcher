package main

import (
	"testing"
	"time"

	"hexhagglelauncher/internal/launcher"
)

// T-1342: the window shows the whole update: one bar, "x of y  -  speed  -  time left", the file name only as small side text.
func TestT1342WindowShowsTheWholeUpdateLine(t *testing.T) {
	old := uiLang
	uiLang = func() string { return "en" }
	defer func() { uiLang = old }()
	w := testWindow(t, "", "")
	w.ready, w.state = false, stateUpdating
	const mb = 1 << 20
	w.reportProgress(launcher.DownloadProgress{File: "Characters", Downloaded: 2 * mb, Total: 450 * mb, BytesPerSecond: 3 * mb, Remaining: -1})
	cv := &recCanvas{}
	w.paint(cv, clientWidth, clientHeight)
	if !cv.has("2.0 MB of 450 MB  -  calculating...") || !cv.has("Characters") {
		t.Fatalf("warmup paint: %q", cv.texts)
	}
	if w.status != w.text.Downloading {
		t.Fatalf("status %q, want the general %q (the file name is side text only)", w.status, w.text.Downloading)
	}
	w.reportProgress(launcher.DownloadProgress{File: "World", Downloaded: 123 * mb, Total: 450 * mb, BytesPerSecond: 4.2 * mb, Remaining: 70 * time.Second})
	cv = &recCanvas{}
	w.paint(cv, clientWidth, clientHeight)
	if !cv.has("123 MB of 450 MB  -  4.2 MB/s  -  about 1 min left") || !cv.has("World") {
		t.Fatalf("download paint: %q", cv.texts)
	}
	w.reportProgress(launcher.DownloadProgress{File: "World", Downloaded: 450 * mb, Total: 450 * mb})
	cv = &recCanvas{}
	w.paint(cv, clientWidth, clientHeight)
	if !cv.has("450 MB of 450 MB") || !cv.has("100%") || cv.has("left") {
		t.Fatalf("finished paint: %q", cv.texts)
	}
}
