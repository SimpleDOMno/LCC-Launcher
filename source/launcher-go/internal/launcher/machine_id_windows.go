//go:build windows

package launcher

import (
	"fmt"
	"syscall"
	"unsafe"
)

var (
	advapi32              = syscall.NewLazyDLL("advapi32.dll")
	regGetValueW          = advapi32.NewProc("RegGetValueW")
	constHKEYLocalMachine = uintptr(0x80000002)
	regValueString        = uintptr(0x00000002)
	regSubkeyWow64_64Key  = uintptr(0x00010000)
)

func readWindowsMachineID() (string, error) {
	subkey, err := syscall.UTF16PtrFromString(`SOFTWARE\Microsoft\Cryptography`)
	if err != nil {
		return "", err
	}
	valueName, err := syscall.UTF16PtrFromString("MachineGuid")
	if err != nil {
		return "", err
	}
	buffer := make([]uint16, 256)
	bytes := uint32(len(buffer) * 2)
	status, _, _ := regGetValueW.Call(
		constHKEYLocalMachine,
		uintptr(unsafe.Pointer(subkey)),
		uintptr(unsafe.Pointer(valueName)),
		regValueString|regSubkeyWow64_64Key,
		0,
		uintptr(unsafe.Pointer(&buffer[0])),
		uintptr(unsafe.Pointer(&bytes)),
	)
	if status != 0 {
		return "", fmt.Errorf("could not read Windows MachineGuid (registry status %d): %w", status, syscall.Errno(status))
	}
	value := syscall.UTF16ToString(buffer)
	if value == "" {
		return "", fmt.Errorf("Windows MachineGuid is empty")
	}
	return value, nil
}
