//go:build !windows

package launcher

import "errors"

func readWindowsMachineID() (string, error) {
	return "", errors.New("Windows MachineGuid is unavailable on this platform")
}
