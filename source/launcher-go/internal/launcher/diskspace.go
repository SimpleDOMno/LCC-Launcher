package launcher

import (
	"fmt"
	"os"
	"path/filepath"
)

type freeFn func(path string) (int64, error)

// diskMargin is kept free on top of what an update needs (temp files, the OS, saves written by the game).
const diskMargin = 512 << 20

// checkDiskSpace fails with a player readable message when the volume of root cannot hold need more bytes.
// need is the number of bytes still to download (existing .part bytes already subtracted by the caller) plus,
// when hard links are unavailable, a copy of the installed game.
func checkDiskSpace(free freeFn, root string, need int64) error {
	if need <= 0 {
		return nil
	}
	dir := root
	for {
		if _, err := os.Stat(dir); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
	have, err := free(dir)
	if err != nil {
		return nil // unknown: do not block the update, the download itself reports a full disk
	}
	if have < need+diskMargin {
		return fmt.Errorf("not enough free disk space: the update needs %s plus %s spare, only %s is free on %s; free some space and try again",
			humanBytes(need), humanBytes(diskMargin), humanBytes(have), dir)
	}
	return nil
}

func humanBytes(n int64) string {
	const mb, gb = 1 << 20, 1 << 30
	if n >= gb {
		return fmt.Sprintf("%.1f GB", float64(n)/gb)
	}
	return fmt.Sprintf("%.0f MB", float64(n)/mb)
}
