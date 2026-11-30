//go:build windows

package main

import (
	"fmt"
	"runtime"
	"testing"
	"unsafe"
)

func guidString(g guid) string {
	return fmt.Sprintf("{%08X-%04X-%04X-%02X%02X-%02X%02X%02X%02X%02X%02X}", g.Data1, g.Data2, g.Data3,
		g.Data4[0], g.Data4[1], g.Data4[2], g.Data4[3], g.Data4[4], g.Data4[5], g.Data4[6], g.Data4[7])
}

// T-1157: a mistyped IID_IFileOpenDialog made CoCreateInstance fail with E_NOINTERFACE, so Browse... did nothing on Windows.
func TestFolderPickerGUIDsMatchShobjidl(t *testing.T) {
	for _, c := range []struct {
		name string
		got  guid
		want string
	}{
		{"CLSID_FileOpenDialog", clsidFileOpenDialog, "{DC1C5A9C-E88A-4DDE-A5A1-60F82A20AEF7}"},
		{"IID_IFileOpenDialog", iidFileOpenDialog, "{D57C7288-D4AD-4768-BE02-9D969532D960}"},
		{"IID_IShellItem", iidShellItem, "{43826D1E-E718-42EE-BC55-A1E261C37BFE}"},
	} {
		if s := guidString(c.got); s != c.want {
			t.Errorf("%s = %s, want %s", c.name, s, c.want)
		}
	}
}

// The dialog object must be creatable (without showing it), the way pickFolder creates it.
func TestFolderPickerDialogCanBeCreated(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procCoInit.Call(0, 2)
	var dialog unsafe.Pointer
	hr, _, _ := procCoCreate.Call(uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, 1, uintptr(unsafe.Pointer(&iidFileOpenDialog)), uintptr(unsafe.Pointer(&dialog)))
	if hr != 0 || dialog == nil {
		t.Fatalf("CoCreateInstance(FileOpenDialog) hr=0x%08X", uint32(hr))
	}
	var opts uint32
	if r := comCall(dialog, 10, uintptr(unsafe.Pointer(&opts))); r != 0 { // GetOptions through the vtable
		t.Errorf("GetOptions hr=0x%08X", uint32(r))
	}
	comCall(dialog, 2)
}
