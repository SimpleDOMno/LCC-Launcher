//go:build !windows

package launcher

import (
	"os"
	"testing"
)

func assertExecutable(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil || info.Mode()&0100 == 0 {
		t.Fatalf("%s must be executable: %v %v", path, info, err)
	}
}
