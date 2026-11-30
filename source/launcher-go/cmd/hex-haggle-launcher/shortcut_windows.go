//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"hexhagglelauncher/internal/winapi"
)

// Shortcuts through the Shell's own COM objects, IShellLinkW + IPersistFile (T-1067). Launchers 1.2-1.4.0 ran a hidden
// powershell.exe -EncodedCommand with WScript.Shell for this, which is what malware does; Defender flagged 1.4.0.

var (
	clsidShellLink  = winapi.MakeGUID(0x00021401, 0x0000, 0x0000, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46})
	iidShellLinkW   = winapi.MakeGUID(0x000214F9, 0x0000, 0x0000, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46})
	iidPersistFile  = winapi.MakeGUID(0x0000010B, 0x0000, 0x0000, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46})
	procCoUninit    = ole32.NewProc("CoUninitialize")
	shortcutComment = "Open Hex & Haggle with your friends"
)

// vtable slots (IUnknown 0-2 first in both).
const (
	slQueryInterface      = 0
	slRelease             = 2
	slGetPath             = 3
	slSetDescription      = 7
	slSetWorkingDirectory = 9
	slSetIconLocation     = 17
	slSetPath             = 20
	pfLoad                = 5
	pfSave                = 6
)

// shellLink is one IShellLinkW with its IPersistFile, on a COM apartment owned by the calling (locked) thread.
type shellLink struct {
	link, file unsafe.Pointer
	uninit     bool
}

func newShellLink() (*shellLink, error) {
	runtime.LockOSThread()
	s := &shellLink{}
	hr, _, _ := procCoInit.Call(0, 2) // COINIT_APARTMENTTHREADED
	switch hr {
	case 0, 1: // S_OK, S_FALSE: this call must be balanced by CoUninitialize
		s.uninit = true
	case 0x80010106: // RPC_E_CHANGED_MODE: COM already runs on this thread in another mode, which works too
	default:
		runtime.UnlockOSThread()
		return nil, fmt.Errorf("start COM: 0x%08x", uint32(hr))
	}
	if hr, _, _ := procCoCreate.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, 1, uintptr(unsafe.Pointer(&iidShellLinkW)), uintptr(unsafe.Pointer(&s.link))); hr != 0 || s.link == nil {
		s.close()
		return nil, fmt.Errorf("create ShellLink: 0x%08x", uint32(hr))
	}
	if hr := comCall(s.link, slQueryInterface, uintptr(unsafe.Pointer(&iidPersistFile)), uintptr(unsafe.Pointer(&s.file))); hr != 0 || s.file == nil {
		s.close()
		return nil, fmt.Errorf("ShellLink IPersistFile: 0x%08x", uint32(hr))
	}
	return s, nil
}

func (s *shellLink) close() {
	if s.file != nil {
		comCall(s.file, slRelease)
	}
	if s.link != nil {
		comCall(s.link, slRelease)
	}
	if s.uninit {
		procCoUninit.Call()
	}
	runtime.UnlockOSThread()
}

func (s *shellLink) setString(slot int, value string) error {
	p, err := syscall.UTF16PtrFromString(value)
	if err != nil {
		return err
	}
	if hr := comCall(s.link, slot, uintptr(unsafe.Pointer(p))); hr != 0 {
		return fmt.Errorf("IShellLinkW slot %d: 0x%08x", slot, uint32(hr))
	}
	return nil
}

// load reads an existing .lnk; target returns its raw target path.
func (s *shellLink) load(lnk string) error {
	p, err := syscall.UTF16PtrFromString(lnk)
	if err != nil {
		return err
	}
	if hr := comCall(s.file, pfLoad, uintptr(unsafe.Pointer(p)), 0); hr != 0 { // STGM_READ
		return fmt.Errorf("load shortcut: 0x%08x", uint32(hr))
	}
	return nil
}

func (s *shellLink) target() string {
	buf := make([]uint16, 1024)
	if comCall(s.link, slGetPath, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 4) != 0 { // SLGP_RAWPATH
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// writeLnk creates or replaces the shortcut lnk that opens exe (working folder = the exe's folder, icon = the exe's icon).
func writeLnk(lnk, exe string) error {
	if err := os.MkdirAll(filepath.Dir(lnk), 0755); err != nil {
		return err
	}
	s, err := newShellLink()
	if err != nil {
		return err
	}
	defer s.close()
	return s.save(lnk, exe)
}

func (s *shellLink) save(lnk, exe string) error {
	for _, step := range []struct {
		slot  int
		value string
	}{{slSetPath, exe}, {slSetWorkingDirectory, filepath.Dir(exe)}, {slSetDescription, shortcutComment}} {
		if err := s.setString(step.slot, step.value); err != nil {
			return err
		}
	}
	icon, err := syscall.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	if hr := comCall(s.link, slSetIconLocation, uintptr(unsafe.Pointer(icon)), 0); hr != 0 {
		return fmt.Errorf("set shortcut icon: 0x%08x", uint32(hr))
	}
	p, err := syscall.UTF16PtrFromString(lnk)
	if err != nil {
		return err
	}
	if hr := comCall(s.file, pfSave, uintptr(unsafe.Pointer(p)), 1); hr != 0 { // fRemember = TRUE
		return fmt.Errorf("save shortcut: 0x%08x", uint32(hr))
	}
	return nil
}

// errForeignShortcut means a Desktop shortcut with our name points somewhere else; it is left alone.
var errForeignShortcut = errors.New("a different Hex & Haggle shortcut is already on the Desktop")

// createDesktopShortcut makes "Hex & Haggle.lnk" on the Desktop for a launcher that is not installed (the installer makes the
// shortcuts the user chose). An existing shortcut is updated when it opens a HexHaggleLauncher.exe and left alone otherwise.
func createDesktopShortcut(exe string) error {
	lnk := filepath.Join(desktopFolder(), "Hex & Haggle.lnk")
	s, err := newShellLink()
	if err != nil {
		return err
	}
	defer s.close()
	if _, statErr := os.Stat(lnk); statErr == nil {
		if err := s.load(lnk); err != nil {
			return err
		}
		if t := s.target(); !strings.EqualFold(t, exe) && !strings.EqualFold(filepath.Base(t), "HexHaggleLauncher.exe") {
			return errForeignShortcut
		}
	}
	return s.save(lnk, exe)
}
