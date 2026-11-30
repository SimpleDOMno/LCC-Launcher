// proof-update is a TEST tool (T-1295): it runs the launcher's real update code (internal/launcher.Client, the same code the 1.7.0
// launcher runs) against a proof server signed with a throwaway test key, into a fresh or existing install folder, and prints how many
// bytes came over HTTP per file. It never talks to the live server and never uses the release key.
//
//	proof-update -url http://127.0.0.1:8790 -root D:\proof\install -pub D:\proof\state\test-public.pem [-platform windows|linux] [-free BYTES]
//	             [-rate BYTES_PER_SECOND] [-progress FILE.csv]
//
// T-1342: -rate caps the download speed (a slow line on a local server) and -progress writes every whole-update progress report
// (the numbers the launcher window shows under its one bar) to a CSV file and checks the bar never went back.
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"hexhagglelauncher/internal/launcher"
)

type countingTransport struct {
	mu    sync.Mutex
	bytes map[string]int64
	rt    http.RoundTripper
	// rate > 0 caps all bodies together at this many bytes per second.
	rate     int64
	start    time.Time
	received int64
}

type countingBody struct {
	rc   interface{ Read([]byte) (int, error) }
	cl   interface{ Close() error }
	path string
	t    *countingTransport
}

func (b *countingBody) Read(p []byte) (int, error) {
	if b.t.rate > 0 && len(p) > 32*1024 {
		p = p[:32*1024] // small reads so the cap is smooth
	}
	n, err := b.rc.Read(p)
	b.t.mu.Lock()
	b.t.bytes[b.path] += int64(n)
	var wait time.Duration
	if b.t.rate > 0 {
		if b.t.start.IsZero() {
			b.t.start = time.Now()
		}
		b.t.received += int64(n)
		wait = time.Until(b.t.start.Add(time.Duration(float64(b.t.received) / float64(b.t.rate) * float64(time.Second))))
	}
	b.t.mu.Unlock()
	if wait > 0 {
		time.Sleep(wait)
	}
	return n, err
}
func (b *countingBody) Close() error { return b.cl.Close() }

func (t *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.rt.RoundTrip(r)
	if err != nil {
		return resp, err
	}
	resp.Body = &countingBody{rc: resp.Body, cl: resp.Body, path: r.URL.Path, t: t}
	return resp, nil
}

func main() {
	url := flag.String("url", "http://127.0.0.1:8790", "proof server")
	root := flag.String("root", "", "install root (the folder that holds game/)")
	pub := flag.String("pub", "", "test public key PEM")
	platform := flag.String("platform", "windows", "windows|linux")
	free := flag.Int64("free", 0, "pretend this many bytes are free (0 = real probe)")
	rate := flag.Int64("rate", 0, "cap the download speed at this many bytes per second (0 = no cap)")
	progressPath := flag.String("progress", "", "write every progress report to this CSV file")
	flag.Parse()
	if *root == "" || *pub == "" {
		fmt.Fprintln(os.Stderr, "-root and -pub are required")
		os.Exit(2)
	}
	pem, err := os.ReadFile(*pub)
	if err != nil {
		panic(err)
	}
	ct := &countingTransport{bytes: map[string]int64{}, rt: http.DefaultTransport, rate: *rate}
	c := &launcher.Client{BaseURL: *url, InstallRoot: *root, PublicKeyPEM: pem, HTTP: &http.Client{Transport: ct}, Version: "1.0.0", LauncherVersion: "1.7.0",
		Platform: launcher.PlatformFor(*platform), Status: func(string) {}}
	var reports []launcher.DownloadProgress
	var csv *os.File
	if *progressPath != "" {
		if csv, err = os.Create(*progressPath); err != nil {
			panic(err)
		}
		defer csv.Close()
		fmt.Fprintln(csv, "elapsed_ms,downloaded,total,bytes_per_second,remaining_s,file,line")
	}
	runStart := time.Now()
	c.Progress = func(p launcher.DownloadProgress) {
		reports = append(reports, p) // the client serialises reports
		if csv != nil {              // one row per report as it happens, so a run that is cut off still leaves its rows
			remaining := -1.0
			if p.Remaining >= 0 {
				remaining = p.Remaining.Seconds()
			}
			fmt.Fprintf(csv, "%d,%d,%d,%.0f,%.1f,%q,%q\n", time.Since(runStart).Milliseconds(), p.Downloaded, p.Total, p.BytesPerSecond, remaining, p.File, launcher.UpdateProgressLine("en", p))
			_ = csv.Sync()
		}
	}
	if *free > 0 {
		f := *free
		c.FreeBytes = func(string) (int64, error) { return f, nil }
	}
	err = c.Update(context.Background())
	var total, files int64
	var names []string
	for p, n := range ct.bytes {
		names = append(names, p)
		total += n
		files++
	}
	sort.Strings(names)
	for _, p := range names {
		if strings.Contains(p, "manifest") {
			continue
		}
		fmt.Printf("  %12d  %s\n", ct.bytes[p], p)
	}
	if *progressPath != "" {
		checkProgress(*progressPath, reports)
	}
	v, _ := launcher.InstalledVersion(*root)
	fmt.Printf("TOTAL downloaded bytes (incl. manifests): %d (%.1f MB) in %d requests' paths; installed version now %q; error: %v\n", total, float64(total)/1048576, files, v, err)
	if err != nil {
		os.Exit(1)
	}
}

// checkProgress prints whether the bar stayed one monotonic whole-update bar.
func checkProgress(path string, reports []launcher.DownloadProgress) {
	if len(reports) == 0 {
		fmt.Println("PROGRESS: no reports (nothing to download)")
		return
	}
	monotonic, sameTotal := true, true
	var last int64 = -1
	for _, p := range reports {
		if p.Downloaded < last {
			monotonic = false
		}
		if p.Total != reports[0].Total {
			sameTotal = false
		}
		last = p.Downloaded
	}
	end := reports[len(reports)-1]
	fmt.Printf("PROGRESS: %d reports, total %d bytes in every report: %v, never went back: %v, first %d, last %d of %d (%s)\n",
		len(reports), reports[0].Total, sameTotal, monotonic, reports[0].Downloaded, end.Downloaded, end.Total, path)
}
