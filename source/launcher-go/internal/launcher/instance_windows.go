//go:build windows

package launcher

import (
	"syscall"
	"unsafe"
)

// T-1333: the process names come from a Toolhelp snapshot (kernel32, read-only: no handle to any other process is opened).
// Plain syscall on purpose: golang.org/x/sys/windows is banned in the launcher (Defender, T-1067).
var (
	modKernel32         = syscall.NewLazyDLL("kernel32.dll")
	procCreateSnapshot  = modKernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW = modKernel32.NewProc("Process32FirstW")
	procProcess32NextW  = modKernel32.NewProc("Process32NextW")
)

const th32csSnapProcess = 0x00000002

type processEntry32 struct {
	Size            uint32
	Usage           uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	PriClassBase    int32
	Flags           uint32
	ExeFile         [260]uint16
}

func platformProcesses() ([]ProcessInfo, error) {
	h, _, err := procCreateSnapshot.Call(th32csSnapProcess, 0)
	if syscall.Handle(h) == syscall.InvalidHandle {
		return nil, err
	}
	defer syscall.CloseHandle(syscall.Handle(h))
	var e processEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	var out []ProcessInfo
	ok, _, err := procProcess32FirstW.Call(h, uintptr(unsafe.Pointer(&e)))
	if ok == 0 {
		return nil, err
	}
	for ok != 0 {
		out = append(out, ProcessInfo{PID: int(e.ProcessID), Name: syscall.UTF16ToString(e.ExeFile[:])})
		ok, _, _ = procProcess32NextW.Call(h, uintptr(unsafe.Pointer(&e)))
	}
	return out, nil
}
