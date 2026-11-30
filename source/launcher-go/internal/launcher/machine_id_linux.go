//go:build linux

package launcher

import "os"

func readLinuxMachineID() (string, error) {
	return linuxMachineIDFrom("/etc/machine-id", "/var/lib/dbus/machine-id")
}

func linuxMachineIDFrom(paths ...string) (string, error) {
	for _, p := range paths {
		if data, err := os.ReadFile(p); err == nil {
			if id := trimID(string(data)); id != "" {
				return id, nil
			}
		}
	}
	return "", ErrMachineIDNotImplemented
}
