package launcher

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestHarnessRealInstall runs Update against a COPY of a real install and the live site.
// Set HH_HARNESS_ROOT to the copy and HH_HARNESS_URL to the base URL; skipped otherwise.
func TestHarnessRealInstall(t *testing.T) {
	root, url := os.Getenv("HH_HARNESS_ROOT"), os.Getenv("HH_HARNESS_URL")
	if root == "" || url == "" {
		t.Skip("HH_HARNESS_ROOT/HH_HARNESS_URL not set")
	}
	c := &Client{BaseURL: url, InstallRoot: root, Version: "0.1.86", LauncherVersion: "1.0.0", Status: func(s string) { t.Log(s) }}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := c.Update(ctx); err != nil {
		t.Fatalf("Update: %v", err)
	}
}
