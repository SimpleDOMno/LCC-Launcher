//go:build !windows && !linux

package launcher

import "errors"

// T-1333: no process list on other platforms; the launcher's own playing flag still blocks a second start.
func platformProcesses() ([]ProcessInfo, error) { return nil, errors.New("process list not supported") }
