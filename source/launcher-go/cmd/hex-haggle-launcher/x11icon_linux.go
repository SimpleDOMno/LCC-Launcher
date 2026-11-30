//go:build linux

package main

/*
#cgo LDFLAGS: -lX11
#include <X11/Xlib.h>
#include <X11/Xatom.h>

static void hh_set_icon(unsigned long win, unsigned long *data, int n) {
	Display *d = XOpenDisplay(NULL);
	if (d == NULL) return;
	Atom a = XInternAtom(d, "_NET_WM_ICON", False);
	XChangeProperty(d, (Window)win, a, XA_CARDINAL, 32, PropModeReplace, (unsigned char *)data, n);
	XFlush(d);
	XCloseDisplay(d);
}
*/
import "C"

import (
	"bytes"
	"image"
	"image/png"
	"unsafe"
)

// setX11WindowIcon sets _NET_WM_ICON (64x64 ARGB) so X11 window managers show the icon even without a matching .desktop file.
// It uses its own display connection, so it never races with Gio's.
func setX11WindowIcon(window uintptr) {
	img, err := png.Decode(bytes.NewReader(logoPNGData))
	if err != nil {
		return
	}
	const size = 64
	b := img.Bounds()
	data := make([]C.ulong, 2+size*size)
	data[0], data[1] = size, size
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			sx, sy := b.Min.X+x*b.Dx()/size, b.Min.Y+y*b.Dy()/size
			r, g, bl, a := img.At(sx, sy).RGBA()
			data[2+y*size+x] = C.ulong(a>>8)<<24 | C.ulong(r>>8)<<16 | C.ulong(g>>8)<<8 | C.ulong(bl>>8)
		}
	}
	C.hh_set_icon(C.ulong(window), (*C.ulong)(unsafe.Pointer(&data[0])), C.int(len(data)))
}

var _ image.Image
