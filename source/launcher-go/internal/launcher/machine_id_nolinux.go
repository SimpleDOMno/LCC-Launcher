//go:build !linux

package launcher

func readLinuxMachineID() (string, error) { return "", ErrMachineIDNotImplemented }
