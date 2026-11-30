//go:build windows

package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"hexhagglelauncher/internal/launcher"
)

// The Win32 window and its message loop must stay on the thread that created them; without this the
// launcher froze when a button started background work (owner 2026-11-09, AppHangB1).
func init() { runtime.LockOSThread() }

const (
	wmDestroy     = 0x0002
	wmPaint       = 0x000F
	wmClose       = 0x0010
	wmEraseBkgnd  = 0x0014
	wmSize        = 0x0005
	wmLButtonUp   = 0x0202
	wmAppStatus   = 0x8001
	wmAppAll      = 0x8002
	wmChar        = 0x0102
	wmMouseMove   = 0x0200
	wmMouseWheel  = 0x020A
	wsOverlapped  = 0x00000000
	wsCaption     = 0x00C00000
	wsSysMenu     = 0x00080000
	wsMinimizeBox = 0x00020000
	wsVisible     = 0x10000000
	wsExAppWindow = 0x00040000
	transparent   = 1
	iconBig       = 1
	iconSmall     = 0
	showNormal    = 5
	fontQuality   = 5
	wmSetIcon     = 0x0080
)

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	gdi32                = syscall.NewLazyDLL("gdi32.dll")
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procRegister         = user32.NewProc("RegisterClassExW")
	procCreate           = user32.NewProc("CreateWindowExW")
	procShow             = user32.NewProc("ShowWindow")
	procUpdate           = user32.NewProc("UpdateWindow")
	procGetMsg           = user32.NewProc("GetMessageW")
	procTransMsg         = user32.NewProc("TranslateMessage")
	procDispatch         = user32.NewProc("DispatchMessageW")
	procDefProc          = user32.NewProc("DefWindowProcW")
	procPostQuit         = user32.NewProc("PostQuitMessage")
	procPostMsg          = user32.NewProc("PostMessageW")
	procBegin            = user32.NewProc("BeginPaint")
	procEnd              = user32.NewProc("EndPaint")
	procGetRect          = user32.NewProc("GetClientRect")
	procInvalidate       = user32.NewProc("InvalidateRect")
	procBitBlt           = gdi32.NewProc("BitBlt")
	procCreateCompatBmp  = gdi32.NewProc("CreateCompatibleBitmap")
	procFillRect         = user32.NewProc("FillRect")
	procCreateBrush      = gdi32.NewProc("CreateSolidBrush")
	procDeleteObject     = gdi32.NewProc("DeleteObject")
	procRoundRect        = gdi32.NewProc("RoundRect")
	procSetViewportOrg   = gdi32.NewProc("SetViewportOrgEx")
	procSetBkMode        = gdi32.NewProc("SetBkMode")
	procSetTextColor     = gdi32.NewProc("SetTextColor")
	procCreateFont       = gdi32.NewProc("CreateFontW")
	procSelectObject     = gdi32.NewProc("SelectObject")
	procDrawText         = user32.NewProc("DrawTextW")
	procCreatePen        = gdi32.NewProc("CreatePen")
	procCreateDIBSection = gdi32.NewProc("CreateDIBSection")
	procCreateCompatDC   = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC         = gdi32.NewProc("DeleteDC")
	procAlphaBlend       = syscall.NewLazyDLL("msimg32.dll").NewProc("AlphaBlend")
	procStretchBlt       = gdi32.NewProc("StretchBlt")
	procGetStockObject   = gdi32.NewProc("GetStockObject")
	procSetStretchMode   = gdi32.NewProc("SetStretchBltMode")
	procSetProcessDPI    = user32.NewProc("SetProcessDPIAware")
	procAdjustRectEx     = user32.NewProc("AdjustWindowRectEx")
	procGetModule        = kernel32.NewProc("GetModuleHandleW")
	procLoadImage        = user32.NewProc("LoadImageW")
	procLoadCursor       = user32.NewProc("LoadCursorW")
	procMessageBox       = user32.NewProc("MessageBoxW")
	procGetUILanguage    = kernel32.NewProc("GetUserDefaultUILanguage")
	procFlashWindow      = user32.NewProc("FlashWindow")
	procMessageBeep      = user32.NewProc("MessageBeep")
	procSaveDC           = gdi32.NewProc("SaveDC")
	procRestoreDC        = gdi32.NewProc("RestoreDC")
	procIntersectClip    = gdi32.NewProc("IntersectClipRect")
	wndProcCallback      = syscall.NewCallback(windowProc)
	activeWindow         *launcherWindow
)

type paintStruct struct {
	DC        uintptr
	Erase     int32
	Paint     rect
	Restore   int32
	IncUpdate int32
	Reserved  [32]byte
}

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSmall  uintptr
}

type message struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	PointX  int32
	PointY  int32
	Private uint32
}

// ---- platform hooks used by app.go ----

func platformDirs() (configDir, dataDir, installDir string, err error) {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		local, _ = os.UserConfigDir()
	}
	appRoot := filepath.Join(local, "HexHaggleFriends")
	return appRoot, appRoot, filepath.Join(appRoot, "install"), nil
}

// prepareGameCommand starts the game as a normal visible program (T-1067: no hidden-window flags; the game is a GUI app).
func prepareGameCommand(game string, args []string) *exec.Cmd {
	return exec.Command(game, args...)
}

// afterInstall runs once the game is ready (or the installed one is kept): the Desktop shortcut for a launcher that is not
// installed. T-1067: no firewall step any more. Online play goes through the Steam relay and the coming game servers, which need
// no inbound rule; when the game listens for LAN friends, Windows asks the player itself (docs/tech/launcher-installer.md).
func afterInstall(w *launcherWindow, exe string, announce bool) {
	if !w.installed { // an installed launcher has the shortcuts the user chose in the installer
		_ = createDesktopShortcut(exe) // a shortcut problem never blocks playing
	}
}

func (w *launcherWindow) notifyReady() {
	procMessageBeep.Call(0x40)
	w.mu.RLock()
	hwnd := w.native
	w.mu.RUnlock()
	procFlashWindow.Call(hwnd, 1)
}

func openRunFolder(path string) {
	if err := os.MkdirAll(path, 0700); err != nil {
		return
	}
	// No HideWindow here: Explorer must show its window (owner 2026-11-09: "Open notes does nothing").
	_ = exec.Command("explorer.exe", path).Start()
}

func (w *launcherWindow) run(exe string) error {
	if err := createWindow(w, exe); err != nil {
		return err
	}
	go w.startup(exe)
	var msg message
	for {
		result, _, callErr := procGetMsg.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(result) <= 0 {
			if callErr != syscall.Errno(0) && int32(result) < 0 {
				return callErr
			}
			break
		}
		procTransMsg.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatch.Call(uintptr(unsafe.Pointer(&msg)))
	}
	w.soc.shutdown() // stops presence, polling and leaves the server queue
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
	activeWindow = nil
	return nil
}

func createWindow(w *launcherWindow, exe string) error {
	procSetProcessDPI.Call()
	instance, _, _ := procGetModule.Call(0)
	className, _ := syscall.UTF16PtrFromString("HexHaggleFriendsLauncher")
	title, _ := syscall.UTF16PtrFromString("Hex & Haggle Launcher")
	cursor, _, _ := procLoadCursor.Call(0, 32512)
	classIcon, _, _ := procLoadImage.Call(instance, 1, 1, 48, 48, 0x00008000)
	classSmallIcon, _, _ := procLoadImage.Call(instance, 1, 1, 16, 16, 0x00008000)
	class := wndClassEx{Size: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: wndProcCallback,
		Instance: instance, Icon: classIcon, IconSmall: classSmallIcon, Cursor: cursor,
		ClassName: className}
	if atom, _, callErr := procRegister.Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		return fmt.Errorf("register launcher window: %w", callErr)
	}
	activeWindow = w
	windowStyle := uintptr(wsOverlapped | wsCaption | wsSysMenu | wsMinimizeBox | wsVisible)
	outerW, outerH := outerSizeForClient(windowStyle, wsExAppWindow)
	hwnd, _, callErr := procCreate.Call(wsExAppWindow, uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)), windowStyle, 0x80000000, 0x80000000, uintptr(outerW), uintptr(outerH), 0, 0, instance, 0)
	if hwnd == 0 {
		return fmt.Errorf("create launcher window: %w", callErr)
	}
	w.mu.Lock()
	w.native = hwnd
	w.postStatus = func() { procPostMsg.Call(hwnd, wmAppStatus, 0, 0) }
	w.postAll = func() { procPostMsg.Call(hwnd, wmAppAll, 0, 0) }
	w.mu.Unlock()
	if classIcon != 0 {
		user32.NewProc("SendMessageW").Call(hwnd, wmSetIcon, iconBig, classIcon)
		user32.NewProc("SendMessageW").Call(hwnd, wmSetIcon, iconSmall, classSmallIcon)
	}
	dark := uint32(1)
	// Dark title bar to match the cozy palette (Windows 10 1809+; silently ignored where unsupported).
	syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute").Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
	procShow.Call(hwnd, showNormal)
	procUpdate.Call(hwnd)
	return nil
}

func windowProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	w := activeWindow
	switch msg {
	case wmPaint:
		paintWindow(hwnd, w)
		return 0
	case wmEraseBkgnd:
		return 1
	case wmSize:
		procInvalidate.Call(hwnd, 0, 0)
		return 0
	case wmAppStatus:
		// Only the area below the banner changes during status/progress updates; never erase.
		r := getClientRect(hwnd)
		r.Top = bannerHeight
		procInvalidate.Call(hwnd, uintptr(unsafe.Pointer(&r)), 0)
		return 0
	case wmAppAll:
		procInvalidate.Call(hwnd, 0, 0)
		return 0
	case wmChar:
		if w != nil && wParam < 0xD800 {
			w.soc.onChar(rune(wParam))
		}
		return 0
	case wmMouseMove:
		if w != nil {
			x, y := int(int16(lParam&0xffff)), int(int16((lParam>>16)&0xffff))
			w.soc.onMove(x-railW, y)
		}
		return 0
	case wmMouseWheel:
		if w != nil {
			bounds := getClientRect(hwnd)
			delta := int(int16((wParam >> 16) & 0xffff))
			w.soc.onWheel(int(bounds.Right)-railW, int(bounds.Bottom), delta)
		}
		return 0
	case wmLButtonUp:
		if w != nil {
			clientRect := getClientRect(hwnd)
			x, y := int(int16(lParam&0xffff)), int(int16((lParam>>16)&0xffff))
			hitButtons(w, int(clientRect.Right), int(clientRect.Bottom), x, y)
		}
		return 0
	case wmClose:
		user32.NewProc("DestroyWindow").Call(hwnd)
		return 0
	case wmDestroy:
		procPostQuit.Call(0)
		return 0
	}
	result, _, _ := procDefProc.Call(hwnd, uintptr(msg), wParam, lParam)
	return result
}

func getClientRect(hwnd uintptr) rect {
	var bounds rect
	procGetRect.Call(hwnd, uintptr(unsafe.Pointer(&bounds)))
	return bounds
}

func paintWindow(hwnd uintptr, w *launcherWindow) {
	var ps paintStruct
	winDC, _, _ := procBegin.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	bounds := getClientRect(hwnd)
	width, height := int(bounds.Right), int(bounds.Bottom)
	// Double buffer: draw everything off-screen, then one BitBlt (no intermediate states visible).
	hdc, _, _ := procCreateCompatDC.Call(winDC)
	bmp, _, _ := procCreateCompatBmp.Call(winDC, uintptr(width), uintptr(height))
	oldBmp, _, _ := procSelectObject.Call(hdc, bmp)
	w.paint(gdiCanvas{hdc}, width, height)
	procBitBlt.Call(winDC, uintptr(ps.Paint.Left), uintptr(ps.Paint.Top),
		uintptr(ps.Paint.Right-ps.Paint.Left), uintptr(ps.Paint.Bottom-ps.Paint.Top), hdc,
		uintptr(ps.Paint.Left), uintptr(ps.Paint.Top), 0x00CC0020)
	procSelectObject.Call(hdc, oldBmp)
	procDeleteObject.Call(bmp)
	procDeleteDC.Call(hdc)
	procEnd.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
}

func uiLanguage() string {
	id, _, _ := procGetUILanguage.Call()
	switch uint16(id) {
	case 0x0407, 0x0807, 0x0c07, 0x1007, 0x1407:
		return "de"
	case 0x040c, 0x080c, 0x0c0c, 0x100c, 0x140c, 0x180c:
		return "fr"
	case 0x040a, 0x080a, 0x0c0a, 0x100a, 0x140a, 0x180a, 0x1c0a, 0x200a, 0x240a:
		return "es"
	case 0x0416, 0x0816:
		return "pt-BR"
	case 0x0411:
		return "ja"
	case 0x0412:
		return "ko"
	case 0x0804:
		return "zh-CN"
	case 0x0419, 0x0422, 0x0423:
		return "ru"
	default:
		return "en"
	}
}

// ---- GDI canvas ----

type gdiCanvas struct{ hdc uintptr }

func (g gdiCanvas) fillRect(r rect, color uintptr) {
	brush, _, _ := procCreateBrush.Call(color)
	procFillRect.Call(g.hdc, uintptr(unsafe.Pointer(&r)), brush)
	procDeleteObject.Call(brush)
}

func (g gdiCanvas) roundRect(r rect, color uintptr, radius int32) {
	brush, _, _ := procCreateBrush.Call(color)
	old, _, _ := procSelectObject.Call(g.hdc, brush)
	nullPen, _, _ := procGetStockObject.Call(8) // NULL_PEN
	oldPen, _, _ := procSelectObject.Call(g.hdc, nullPen)
	defer procSelectObject.Call(g.hdc, oldPen)
	procRoundRect.Call(g.hdc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom), uintptr(radius), uintptr(radius))
	procSelectObject.Call(g.hdc, old)
	procDeleteObject.Call(brush)
}

func (g gdiCanvas) roundRectEdge(r rect, color, edge uintptr, radius int32) {
	brush, _, _ := procCreateBrush.Call(color)
	pen, _, _ := procCreatePen.Call(0, 2, edge)
	oldB, _, _ := procSelectObject.Call(g.hdc, brush)
	oldP, _, _ := procSelectObject.Call(g.hdc, pen)
	procRoundRect.Call(g.hdc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom), uintptr(radius), uintptr(radius))
	procSelectObject.Call(g.hdc, oldP)
	procSelectObject.Call(g.hdc, oldB)
	procDeleteObject.Call(pen)
	procDeleteObject.Call(brush)
}

func (g gdiCanvas) text(face, value string, r rect, color uintptr, size int32, weight uintptr, flags uintptr) {
	if face == "" {
		face = "Segoe UI"
	}
	text, err := syscall.UTF16FromString(value)
	if err != nil {
		return
	}
	fontName, _ := syscall.UTF16PtrFromString(face)
	font, _, _ := procCreateFont.Call(uintptr(-size), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, fontQuality, 0, uintptr(unsafe.Pointer(fontName)))
	oldFont, _, _ := procSelectObject.Call(g.hdc, font)
	procSetBkMode.Call(g.hdc, transparent)
	procSetTextColor.Call(g.hdc, color)
	procDrawText.Call(g.hdc, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)-1), uintptr(unsafe.Pointer(&r)), flags|dtNoPrefix)
	procSelectObject.Call(g.hdc, oldFont)
	procDeleteObject.Call(font)
}

func (g gdiCanvas) clipBegin(r launcher.Rect) {
	procSaveDC.Call(g.hdc)
	procIntersectClip.Call(g.hdc, uintptr(r.L), uintptr(r.T), uintptr(r.R), uintptr(r.B))
}

func (g gdiCanvas) clipEnd() { procRestoreDC.Call(g.hdc, ^uintptr(0)) }

func (g gdiCanvas) setOrigin(x int) { procSetViewportOrg.Call(g.hdc, uintptr(x), 0, 0) }

func (g gdiCanvas) banner(width, height int) { drawBanner(g.hdc, width, height) }

func (g gdiCanvas) logo(x, y, size int) { drawLogo(g.hdc, x, y, size) }

func (g gdiCanvas) badge(key string, img *image.NRGBA, x, y, size int) {
	drawBadge(g.hdc, key, img, x, y, size)
}

var badgeBitmaps = map[string]uintptr{} // cached premultiplied 32-bit DIB sections, by key

// drawBadge alpha-blends a badge icon (colour or grey NRGBA) at x,y scaled to size.
func drawBadge(hdc uintptr, key string, img *image.NRGBA, x, y, size int) {
	if img == nil {
		return
	}
	b := img.Bounds()
	bmp := badgeBitmaps[key]
	if bmp == 0 {
		type bitmapInfo struct {
			Size                   uint32
			Width, Height          int32
			Planes, BitCount       uint16
			Compression, SizeImage uint32
			XPels, YPels           int32
			ClrUsed, ClrImportant  uint32
		}
		header := bitmapInfo{Size: 40, Width: int32(b.Dx()), Height: -int32(b.Dy()), Planes: 1, BitCount: 32}
		var bits unsafe.Pointer
		made, _, _ := procCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
		if made == 0 || bits == nil {
			return
		}
		pixels := unsafe.Slice((*byte)(bits), b.Dx()*b.Dy()*4)
		for py := 0; py < b.Dy(); py++ {
			for px := 0; px < b.Dx(); px++ {
				c := img.NRGBAAt(b.Min.X+px, b.Min.Y+py)
				i := (py*b.Dx() + px) * 4
				a := uint32(c.A)
				pixels[i], pixels[i+1], pixels[i+2], pixels[i+3] = byte(uint32(c.B)*a/255), byte(uint32(c.G)*a/255), byte(uint32(c.R)*a/255), c.A
			}
		}
		badgeBitmaps[key] = made
		bmp = made
	}
	mem, _, _ := procCreateCompatDC.Call(hdc)
	if mem == 0 {
		return
	}
	old, _, _ := procSelectObject.Call(mem, bmp)
	blend := uint32(0x01000000 | 0xFF<<16)
	procAlphaBlend.Call(hdc, uintptr(x), uintptr(y), uintptr(size), uintptr(size), mem, 0, 0, uintptr(b.Dx()), uintptr(b.Dy()), uintptr(blend))
	procSelectObject.Call(mem, old)
	procDeleteDC.Call(mem)
}

//go:embed banner.png
var bannerPNG []byte

var bannerBitmap uintptr // cached 32-bit DIB section of the shelves art (T-918)
var bannerW, bannerH int

// drawBanner stretches the owner's shop-shelves art (cropped; the logo and title are drawn on top) over the header and darkens it
// so the text stays readable.
func drawBanner(hdc uintptr, width, height int) {
	if bannerBitmap == 0 {
		img, err := png.Decode(bytes.NewReader(bannerPNG))
		if err != nil {
			return
		}
		b := img.Bounds()
		bannerW, bannerH = b.Dx(), b.Dy()
		type bitmapInfo struct {
			Size                   uint32
			Width, Height          int32
			Planes, BitCount       uint16
			Compression, SizeImage uint32
			XPels, YPels           int32
			ClrUsed, ClrImportant  uint32
		}
		header := bitmapInfo{Size: 40, Width: int32(bannerW), Height: -int32(bannerH), Planes: 1, BitCount: 32}
		var bits unsafe.Pointer
		bmp, _, _ := procCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
		if bmp == 0 || bits == nil {
			return
		}
		pixels := unsafe.Slice((*byte)(bits), bannerW*bannerH*4)
		for py := 0; py < bannerH; py++ {
			for px := 0; px < bannerW; px++ {
				r, g, bl, _ := img.At(b.Min.X+px, b.Min.Y+py).RGBA()
				dim := uint32(70) // percent; darker overlay in the middle where the logo and title sit
				if px > bannerW/4 && px < bannerW*3/4 {
					dim = 55
				}
				i := (py*bannerW + px) * 4
				pixels[i] = byte((bl >> 8) * dim / 100)
				pixels[i+1] = byte((g >> 8) * dim / 100)
				pixels[i+2] = byte((r >> 8) * dim / 100)
				pixels[i+3] = 0xff
			}
		}
		bannerBitmap = bmp
	}
	mem, _, _ := procCreateCompatDC.Call(hdc)
	if mem == 0 {
		return
	}
	old, _, _ := procSelectObject.Call(mem, bannerBitmap)
	procSetStretchMode.Call(hdc, 4)
	procStretchBlt.Call(hdc, 0, 0, uintptr(width), uintptr(height), mem, 0, 0, uintptr(bannerW), uintptr(bannerH), 0x00CC0020)
	procSelectObject.Call(mem, old)
	procDeleteDC.Call(mem)
}

//go:embed logo.png
var logoPNG []byte

var (
	logoBitmap   uintptr // cached premultiplied 32-bit DIB section
	logoW, logoH int
)

func drawLogo(hdc uintptr, x, y, size int) {
	if logoBitmap == 0 {
		img, err := png.Decode(bytes.NewReader(logoPNG))
		if err != nil {
			return
		}
		b := img.Bounds()
		logoW, logoH = b.Dx(), b.Dy()
		type bitmapInfo struct {
			Size                   uint32
			Width, Height          int32
			Planes, BitCount       uint16
			Compression, SizeImage uint32
			XPels, YPels           int32
			ClrUsed, ClrImportant  uint32
		}
		header := bitmapInfo{Size: 40, Width: int32(logoW), Height: -int32(logoH), Planes: 1, BitCount: 32}
		var bits unsafe.Pointer
		bmp, _, _ := procCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
		if bmp == 0 || bits == nil {
			return
		}
		pixels := unsafe.Slice((*byte)(bits), logoW*logoH*4)
		for py := 0; py < logoH; py++ {
			for px := 0; px < logoW; px++ {
				r, g, bl, a := img.At(b.Min.X+px, b.Min.Y+py).RGBA() // premultiplied, as AlphaBlend wants
				i := (py*logoW + px) * 4
				pixels[i], pixels[i+1], pixels[i+2], pixels[i+3] = byte(bl>>8), byte(g>>8), byte(r>>8), byte(a>>8)
			}
		}
		logoBitmap = bmp
	}
	mem, _, _ := procCreateCompatDC.Call(hdc)
	if mem == 0 {
		return
	}
	old, _, _ := procSelectObject.Call(mem, logoBitmap)
	blend := uint32(0x01000000 | 0xFF<<16) // AC_SRC_OVER, constant alpha 255, AC_SRC_ALPHA
	procAlphaBlend.Call(hdc, uintptr(x), uintptr(y), uintptr(size), uintptr(size), mem, 0, 0, uintptr(logoW), uintptr(logoH), uintptr(blend))
	procSelectObject.Call(mem, old)
	procDeleteDC.Call(mem)
}

func showStartupError(err error) {
	message, _ := syscall.UTF16PtrFromString("Hex & Haggle couldn't start. Please try again or ask a grown-up for help.\n\n" + err.Error())
	title, _ := syscall.UTF16PtrFromString("Hex & Haggle")
	procMessageBox.Call(0, uintptr(unsafe.Pointer(message)), uintptr(unsafe.Pointer(title)), 0x00000010)
}

// outerSizeForClient (T-1168): the outer window size whose CLIENT area is exactly clientWidth x clientHeight, whatever the
// caption height and display scaling (a fixed outer size left a shorter client area on scaled displays, and the Solo /
// Co-op chips then sat on the download line and the tutorial gate text).
func outerSizeForClient(style, exStyle uintptr) (int32, int32) {
	r := rect{0, 0, clientWidth, clientHeight}
	if ok, _, _ := procAdjustRectEx.Call(uintptr(unsafe.Pointer(&r)), style, 0, exStyle); ok == 0 {
		return windowWidth, windowHeight
	}
	return r.Right - r.Left, r.Bottom - r.Top
}
