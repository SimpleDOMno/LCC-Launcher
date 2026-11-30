//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"hexhagglelauncher/internal/launcher"
	"hexhagglelauncher/internal/winapi"
)

// Windows side of the installer (T-1054): default folders, the native folder picker, shortcuts, the HKCU Uninstall entry and the
// uninstall. T-1067: no PowerShell, no cmd.exe, no temp-copy re-run and no golang.org/x/sys/windows (Defender flagged 1.4.0).

func defaultInstallDir() string {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		local, _ = os.UserConfigDir()
	}
	return filepath.Join(local, "Programs", "HexHaggle")
}

func downloadsDir() string {
	if p, err := winapi.KnownFolderPath(winapi.FolderDownloads); err == nil {
		return p
	}
	return filepath.Join(homeDir(), "Downloads")
}

func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

func freeSpace(path string) int64 {
	p := filepath.Clean(path)
	for p != "" {
		if _, err := os.Stat(p); err == nil {
			break
		}
		parent := filepath.Dir(p)
		if parent == p {
			break
		}
		p = parent
	}
	avail, err := winapi.FreeBytesAvailable(p)
	if err != nil {
		return 0
	}
	return int64(avail)
}

// ---- native folder picker: IFileOpenDialog with FOS_PICKFOLDERS ----

type guid = winapi.GUID

var (
	clsidFileOpenDialog = winapi.MakeGUID(0xDC1C5A9C, 0xE88A, 0x4dde, [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7})
	iidFileOpenDialog   = winapi.MakeGUID(0xd57c7288, 0xd4ad, 0x4768, [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}) // T-1157: was mistyped (E_NOINTERFACE, Browse did nothing)
	iidShellItem        = winapi.MakeGUID(0x43826d1e, 0xe718, 0x42ee, [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}) // T-1157: was 0x7d (SetFolder never got the start folder)
	ole32               = syscall.NewLazyDLL("ole32.dll")
	shell32             = syscall.NewLazyDLL("shell32.dll")
	procCoInit          = ole32.NewProc("CoInitializeEx")
	procCoCreate        = ole32.NewProc("CoCreateInstance")
	procCoTaskFree      = ole32.NewProc("CoTaskMemFree")
	procSHItemFromPath  = shell32.NewProc("SHCreateItemFromParsingName")
)

func comCall(obj unsafe.Pointer, index int, args ...uintptr) uintptr {
	vtable := *(*unsafe.Pointer)(obj)
	fn := *(*uintptr)(unsafe.Add(vtable, index*int(unsafe.Sizeof(uintptr(0)))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(obj)}, args...)...)
	return r
}

// pickFolderErr is set when the dialog could not be created (not when the player cancels it); browse() shows it.
var pickFolderErr error

// pickFolder shows the Windows folder picker and returns the chosen folder.
func pickFolder(initial string) (string, bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procCoInit.Call(0, 2) // apartment threaded; S_FALSE (already initialised) is fine
	var dialog unsafe.Pointer
	if hr, _, _ := procCoCreate.Call(uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, 1, uintptr(unsafe.Pointer(&iidFileOpenDialog)), uintptr(unsafe.Pointer(&dialog))); hr != 0 || dialog == nil {
		pickFolderErr = fmt.Errorf("folder picker unavailable (CoCreateInstance 0x%08X)", uint32(hr))
		return "", false
	}
	pickFolderErr = nil
	defer comCall(dialog, 2) // Release
	var opts uint32
	comCall(dialog, 10, uintptr(unsafe.Pointer(&opts))) // GetOptions
	comCall(dialog, 9, uintptr(opts|0x20|0x40))         // SetOptions: FOS_PICKFOLDERS | FOS_FORCEFILESYSTEM
	title, _ := syscall.UTF16PtrFromString("Choose the folder for Hex & Haggle")
	comCall(dialog, 17, uintptr(unsafe.Pointer(title))) // SetTitle
	for p := filepath.Clean(initial); p != "" && initial != ""; p = filepath.Dir(p) {
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			pp, _ := syscall.UTF16PtrFromString(p)
			var item unsafe.Pointer
			if hr, _, _ := procSHItemFromPath.Call(uintptr(unsafe.Pointer(pp)), 0, uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item))); hr == 0 && item != nil {
				comCall(dialog, 12, uintptr(item)) // SetFolder
				comCall(item, 2)
			}
			break
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	if comCall(dialog, 3, 0) != 0 { // Show; cancelled or failed
		return "", false
	}
	var item unsafe.Pointer
	if comCall(dialog, 20, uintptr(unsafe.Pointer(&item))) != 0 || item == nil { // GetResult
		return "", false
	}
	defer comCall(item, 2)
	var name *uint16
	if comCall(item, 5, 0x80058000, uintptr(unsafe.Pointer(&name))) != 0 || name == nil { // GetDisplayName(SIGDN_FILESYSPATH)
		return "", false
	}
	defer procCoTaskFree.Call(uintptr(unsafe.Pointer(name)))
	return winapi.UTF16PtrToString(name), true
}

func clipboardText() string {
	user32.NewProc("OpenClipboard").Call(0)
	defer user32.NewProc("CloseClipboard").Call()
	h, _, _ := user32.NewProc("GetClipboardData").Call(13) // CF_UNICODETEXT
	if h == 0 {
		return ""
	}
	locked, _, _ := kernel32.NewProc("GlobalLock").Call(h)
	p := *(*unsafe.Pointer)(unsafe.Pointer(&locked)) // the lock result is a pointer into global memory
	if p == nil {
		return ""
	}
	defer kernel32.NewProc("GlobalUnlock").Call(h)
	return winapi.UTF16PtrToString((*uint16)(p))
}

// ---- shortcuts ----

func desktopFolder() string {
	if d := os.Getenv("HH_DESKTOP_DIR"); d != "" { // test hook: keep proof runs off the real desktop
		return d
	}
	if p, err := winapi.KnownFolderPath(winapi.FolderDesktop); err == nil {
		return p
	}
	return filepath.Join(homeDir(), "Desktop")
}

func startMenuFolder() string {
	roaming := os.Getenv("APPDATA")
	if roaming == "" {
		roaming = filepath.Join(homeDir(), "AppData", "Roaming")
	}
	return filepath.Join(roaming, "Microsoft", "Windows", "Start Menu", "Programs")
}

// createShortcuts makes the chosen shortcuts and returns their paths (stored in install.json so the uninstall removes them).
func createShortcuts(exe, dir string, desktop, menu bool) []string {
	var made []string
	if desktop {
		lnk := filepath.Join(desktopFolder(), "Hex & Haggle.lnk")
		if writeLnk(lnk, exe) == nil {
			made = append(made, lnk)
		}
	}
	if menu {
		lnk := filepath.Join(startMenuFolder(), "Hex & Haggle.lnk")
		if writeLnk(lnk, exe) == nil {
			made = append(made, lnk)
		}
	}
	return made
}

func updateShortcuts(paths []string, exe string) {
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil && strings.HasSuffix(strings.ToLower(p), ".lnk") {
			_ = writeLnk(p, exe)
		}
	}
}

// ---- native uninstall entry (Settings > Apps, Programs and Features) ----

// uninstallParent is the registry parent key; tests point it at a HexHaggleTest key, never the real Uninstall key.
var uninstallParent = launcher.RealUninstallPath

func registerNative(dir, launcherName string) error {
	version, _ := launcher.InstalledVersion(dir)
	return launcher.WriteUninstallEntry(uninstallParent, launcher.BuildUninstallEntry(dir, launcherName, version, launcher.DirSize(dir)))
}

func refreshNativeSize(dir string) {
	version, _ := launcher.InstalledVersion(dir)
	launcher.UpdateEstimatedSize(uninstallParent, dir, launcher.DirSize(dir), version)
}

func unregisterNative(dir string) { _ = launcher.DeleteUninstallEntry(uninstallParent, dir) }
func removeNativeExtras() {}
func startProcess(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	return cmd.Start() // a plain start: the launcher is a GUI app and keeps running after this process exits (T-1067)
}

// startUninstall removes the install from this process and exits (T-1067: no temp copy, no cmd.exe, no MoveFileEx). Windows
// can't delete the exe of a running process, and FILE_FLAG_DELETE_ON_CLOSE on it is refused too (tested on Windows 11), so when
// this exe lives in the install folder it is the one file left: the user is told and the folder opens with it selected.
func startUninstall(dir string, purge, quiet bool) {
	runFinishUninstall(dir, purge, quiet)
	os.Exit(0)
}

// runFinishUninstall removes the game, the shortcuts, the uninstall entry (and with purge the settings and saves), keeping only
// the running exe. Also reached through the old internal --finish-uninstall switch.
func runFinishUninstall(dir string, purge, quiet bool) {
	self := mustExecutable()
	left, kept, err := finishUninstallKeeping(dir, purge, self)
	msg := "Hex & Haggle was removed."
	if kept != "" {
		msg = fmt.Sprintf("Hex & Haggle is uninstalled. You can delete %s in %s", filepath.Base(kept), filepath.Dir(kept))
	}
	if purge {
		msg += "\n\nSettings and saved games were deleted too."
	}
	if left > 0 {
		msg += fmt.Sprintf("\n\n%d other file(s) in %s were not ours and were left there.", left, dir)
	}
	if err != nil {
		msg = "Hex & Haggle could not be removed completely: " + err.Error()
	}
	if quiet {
		return
	}
	text, _ := syscall.UTF16PtrFromString(msg)
	title, _ := syscall.UTF16PtrFromString("Hex & Haggle")
	procMessageBox.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x40)
	if kept != "" && err == nil {
		_ = exec.Command("explorer.exe", "/select,", kept).Start() // shows the folder with the launcher selected
	}
}

// finishUninstallKeeping is finishUninstall (install_app.go) with one exception: keep, the running exe, is not deleted and its
// folder stays. It returns the kept path ("" when keep was not inside the install).
func finishUninstallKeeping(dir string, purge bool, keep string) (left int, kept string, err error) {
	plan := launcher.PlanUninstall(dir)
	skip := map[string]bool{}
	for _, f := range plan.Files {
		if samePath(f, keep) {
			skip[f] = true
			kept = f
			_ = os.Remove(f + ".old") // left by a self-update when this launcher has not restarted since
		}
	}
	stopInstallProcesses(dir) // the game and another launcher window may still be running
	time.Sleep(500 * time.Millisecond)
	for i := 0; i < 40; i++ { // processes may need a moment to let go of their files
		left, err = launcher.RunUninstall(plan, skip)
		if err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	for _, s := range plan.Marker.Shortcuts {
		_ = os.Remove(s)
	}
	removeNativeExtras()
	unregisterNative(dir)
	if purge {
		home, _ := os.UserHomeDir()
		for _, d := range launcher.UserDataFolders(runtime.GOOS, home, os.Getenv) {
			_ = os.RemoveAll(d)
		}
	}
	return left, kept, err
}

func pickerAvailable() bool         { return true }
func headlessUninstall(string) bool { return false }

// stopInstallProcesses ends the launcher and the game when they run from the install folder (an uninstall can't delete
// files that are in use). It never touches this process.
func stopInstallProcesses(dir string) {
	const processQueryLimited, processTerminate = 0x1000, 0x0001
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer syscall.CloseHandle(snap)
	var pe syscall.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	prefix := strings.ToLower(filepath.Clean(dir)) + `\`
	for err = syscall.Process32First(snap, &pe); err == nil; err = syscall.Process32Next(snap, &pe) {
		if pe.ProcessID == uint32(os.Getpid()) {
			continue
		}
		h, oerr := syscall.OpenProcess(processQueryLimited|processTerminate, false, pe.ProcessID)
		if oerr != nil {
			continue
		}
		if image, ierr := winapi.ProcessImagePath(h); ierr == nil && strings.HasPrefix(strings.ToLower(image), prefix) {
			_ = syscall.TerminateProcess(h, 0)
		}
		syscall.CloseHandle(h)
	}
}
