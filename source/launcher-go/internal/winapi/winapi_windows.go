//go:build windows

package winapi

import (
	"errors"
	"syscall"
	"unsafe"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	procGetDiskFreeSpaceExW        = kernel32.NewProc("GetDiskFreeSpaceExW")
	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	procSHGetKnownFolderPath       = shell32.NewProc("SHGetKnownFolderPath")
	procCoTaskMemFree              = ole32.NewProc("CoTaskMemFree")
	procRegCreateKeyExW            = advapi32.NewProc("RegCreateKeyExW")
	procRegSetValueExW             = advapi32.NewProc("RegSetValueExW")
	procRegDeleteKeyW              = advapi32.NewProc("RegDeleteKeyW")
)

// GUID is a Windows GUID (known folders, COM classes and interfaces).
type GUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// MakeGUID builds a GUID from its four parts, as written in the Windows SDK headers.
func MakeGUID(d1 uint32, d2, d3 uint16, d4 [8]byte) GUID { return GUID{d1, d2, d3, d4} }

var (
	FolderDownloads = GUID{0x374DE290, 0x123F, 0x4565, [8]byte{0x91, 0x64, 0x39, 0xC4, 0x92, 0x5E, 0x46, 0x7B}}
	FolderDesktop   = GUID{0xB4BFCC3A, 0xDB2C, 0x424C, [8]byte{0xB0, 0x29, 0x7F, 0xE9, 0x9A, 0x87, 0xC6, 0x41}}
)

// UTF16PtrToString reads a NUL-terminated UTF-16 string.
func UTF16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	n := 0
	for ptr := unsafe.Pointer(p); *(*uint16)(ptr) != 0; n++ {
		ptr = unsafe.Add(ptr, 2)
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}

// KnownFolderPath returns the path of a known folder (Desktop, Downloads) for the current user.
func KnownFolderPath(id GUID) (string, error) {
	var p *uint16
	hr, _, _ := procSHGetKnownFolderPath.Call(uintptr(unsafe.Pointer(&id)), 0, 0, uintptr(unsafe.Pointer(&p)))
	if p != nil {
		defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	}
	if hr != 0 || p == nil {
		return "", syscall.Errno(hr)
	}
	return UTF16PtrToString(p), nil
}

// FreeBytesAvailable is the space the current user may still write on the volume that holds path.
func FreeBytesAvailable(path string) (uint64, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var avail, total, free uint64
	if ok, _, callErr := procGetDiskFreeSpaceExW.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&avail)),
		uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&free))); ok == 0 {
		return 0, callErr
	}
	return avail, nil
}

// ProcessImagePath is the full path of the exe a process runs (the handle needs PROCESS_QUERY_LIMITED_INFORMATION).
func ProcessImagePath(h syscall.Handle) (string, error) {
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if ok, _, callErr := procQueryFullProcessImageNameW.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); ok == 0 {
		return "", callErr
	}
	return syscall.UTF16ToString(buf[:n]), nil
}

// ---- registry (HKCU only is what the launcher needs) ----

// ErrNotExist is returned when a registry key or value is missing.
var ErrNotExist = syscall.ERROR_FILE_NOT_FOUND

const (
	KeyQueryValue = syscall.KEY_QUERY_VALUE
	KeySetValue   = syscall.KEY_SET_VALUE
	regSZ         = syscall.REG_SZ
	regDWORD      = syscall.REG_DWORD
)

// Key is an open registry key.
type Key syscall.Handle

// CreateKey opens HKCU\path, creating it when missing.
func CreateKey(path string, access uint32) (Key, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var h syscall.Handle
	var disposition uint32
	if rc, _, _ := procRegCreateKeyExW.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(p)), 0, 0, 0,
		uintptr(access), 0, uintptr(unsafe.Pointer(&h)), uintptr(unsafe.Pointer(&disposition))); rc != 0 {
		return 0, syscall.Errno(rc)
	}
	return Key(h), nil
}

// OpenKey opens an existing HKCU\path.
func OpenKey(path string, access uint32) (Key, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var h syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, p, 0, access, &h); err != nil {
		return 0, err
	}
	return Key(h), nil
}

// DeleteKey removes HKCU\path (a key without subkeys).
func DeleteKey(path string) error {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	if rc, _, _ := procRegDeleteKeyW.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(p))); rc != 0 {
		return syscall.Errno(rc)
	}
	return nil
}

func (k Key) Close() error { return syscall.RegCloseKey(syscall.Handle(k)) }

func (k Key) setValue(name string, kind uint32, data unsafe.Pointer, size uint32) error {
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	if rc, _, _ := procRegSetValueExW.Call(uintptr(k), uintptr(unsafe.Pointer(n)), 0, uintptr(kind), uintptr(data), uintptr(size)); rc != 0 {
		return syscall.Errno(rc)
	}
	return nil
}

// SetString writes a REG_SZ value.
func (k Key) SetString(name, value string) error {
	v, err := syscall.UTF16FromString(value)
	if err != nil {
		return err
	}
	return k.setValue(name, regSZ, unsafe.Pointer(&v[0]), uint32(len(v)*2))
}

// SetDWord writes a REG_DWORD value.
func (k Key) SetDWord(name string, value uint32) error {
	return k.setValue(name, regDWORD, unsafe.Pointer(&value), 4)
}

// Value reads a REG_SZ / REG_EXPAND_SZ value as text and a REG_DWORD value as its number; ok is false when it is missing.
func (k Key) Value(name string) (text string, number uint32, isNumber bool, err error) {
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return "", 0, false, err
	}
	var kind, size uint32
	if err := syscall.RegQueryValueEx(syscall.Handle(k), n, nil, &kind, nil, &size); err != nil {
		return "", 0, false, err
	}
	buf := make([]byte, size+2)
	if err := syscall.RegQueryValueEx(syscall.Handle(k), n, nil, &kind, &buf[0], &size); err != nil {
		return "", 0, false, err
	}
	switch kind {
	case regSZ, syscall.REG_EXPAND_SZ:
		u := unsafe.Slice((*uint16)(unsafe.Pointer(&buf[0])), size/2)
		return syscall.UTF16ToString(u), 0, false, nil
	case regDWORD:
		if size < 4 {
			return "", 0, false, errors.New("short REG_DWORD value")
		}
		return "", *(*uint32)(unsafe.Pointer(&buf[0])), true, nil
	}
	return "", 0, false, errors.New("unsupported registry value type")
}
