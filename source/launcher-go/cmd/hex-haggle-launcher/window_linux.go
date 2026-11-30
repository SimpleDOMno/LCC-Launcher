//go:build linux

package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"sync"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	gl "gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"hexhagglelauncher/internal/launcher"
)

// The Linux launcher window: Gio (gioui.org) draws the same canvas calls as the Windows GDI window. All coordinates are
// logical pixels (the same numbers as on Windows); the whole scene is scaled by the display scale.

// clientWidth / clientHeight (canvas.go): the client area, the same on Windows (T-1168) and Linux.

func init() { app.ID = appID } // Wayland app id / X11 WM_CLASS: matches hexhaggle.desktop, so the icon shows

func (w *launcherWindow) run(exe string) error {
	errc := make(chan error, 1)
	go func() { errc <- w.loop(exe) }()
	go app.Main()
	return <-errc
}

func (w *launcherWindow) loop(exe string) error {
	win := new(app.Window)
	win.Option(app.Title("Hex & Haggle Launcher"), app.Size(unit.Dp(clientWidth), unit.Dp(clientHeight)),
		app.MinSize(unit.Dp(clientWidth), unit.Dp(clientHeight)), app.MaxSize(unit.Dp(clientWidth), unit.Dp(clientHeight)))
	w.mu.Lock()
	w.postStatus = win.Invalidate
	w.postAll = win.Invalidate
	w.mu.Unlock()
	go w.startup(exe)

	shaper := text.NewShaper(text.WithCollection(fontCollection()))
	var ops op.Ops
	tag := new(int)
	var pressed bool
	focused := false
	for {
		switch e := win.Event().(type) {
		case app.X11ViewEvent:
			setX11WindowIcon(e.Window)
		case app.DestroyEvent:
			w.soc.shutdown() // stops presence, polling and leaves the server queue
			w.mu.Lock()
			w.closed = true
			w.mu.Unlock()
			return e.Err
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			scale := gtx.Metric.PxPerDp
			if scale <= 0 {
				scale = 1
			}
			lw, lh := int(float32(e.Size.X)/scale), int(float32(e.Size.Y)/scale)
			root := op.Affine(f32.Affine2D{}.Scale(f32.Pt(0, 0), f32.Pt(scale, scale))).Push(gtx.Ops)
			area := clip.Rect(image.Rect(0, 0, lw, lh)).Push(gtx.Ops)
			event.Op(gtx.Ops, tag)
			key.InputHintOp{Tag: tag, Hint: key.HintText}.Add(gtx.Ops)
			area.Pop()
			if !focused {
				gtx.Execute(key.FocusCmd{Tag: tag})
				focused = true
			}
			for {
				ev, ok := gtx.Event(
					pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Scroll,
						ScrollY: pointer.ScrollRange{Min: -10000, Max: 10000}},
					key.FocusFilter{Target: tag},
					key.Filter{Name: key.NameDeleteBackward}, key.Filter{Name: key.NameReturn}, key.Filter{Name: key.NameEnter},
					key.Filter{Name: key.NameEscape}, key.Filter{Name: key.NameTab},
				)
				if !ok {
					break
				}
				switch ev := ev.(type) {
				case pointer.Event:
					x, y := int(ev.Position.X), int(ev.Position.Y)
					switch ev.Kind {
					case pointer.Move, pointer.Drag:
						w.soc.onMove(x-railW, y)
					case pointer.Press:
						pressed = ev.Buttons.Contain(pointer.ButtonPrimary)
					case pointer.Release:
						if pressed {
							pressed = false
							hitButtons(w, lw, lh, x, y)
						}
					case pointer.Scroll:
						w.soc.onWheel(lw-railW, lh, int(-ev.Scroll.Y*120/launcher.WheelStep))
					}
				case key.EditEvent:
					for _, r := range ev.Text {
						w.soc.onChar(r)
					}
				case key.Event:
					if ev.State != key.Press {
						break
					}
					switch ev.Name {
					case key.NameDeleteBackward:
						w.soc.onChar(8)
					case key.NameReturn, key.NameEnter:
						w.soc.onChar(13)
					case key.NameEscape:
						w.soc.onChar(27)
					case key.NameTab:
						w.soc.onChar(9)
					}
				}
			}
			cv := &gioCanvas{ops: gtx.Ops, shaper: shaper}
			w.paint(cv, lw, lh)
			root.Pop()
			e.Frame(gtx.Ops)
		}
	}
}

// ---- Gio canvas ----

type gioCanvas struct {
	ops    *op.Ops
	shaper *text.Shaper
	ox     int
	clips  []clip.Stack
}

func nrgba(c uintptr) color.NRGBA {
	return color.NRGBA{R: uint8(c), G: uint8(c >> 8), B: uint8(c >> 16), A: 255}
}

func (g *gioCanvas) irect(r rect) image.Rectangle {
	return image.Rect(int(r.Left)+g.ox, int(r.Top), int(r.Right)+g.ox, int(r.Bottom))
}

func (g *gioCanvas) fillRect(r rect, color uintptr) {
	paint.FillShape(g.ops, nrgba(color), clip.Rect(g.irect(r)).Op())
}

func (g *gioCanvas) roundRect(r rect, color uintptr, radius int32) {
	paint.FillShape(g.ops, nrgba(color), clip.UniformRRect(g.irect(r), int(radius)/2).Op(g.ops))
}

func (g *gioCanvas) roundRectEdge(r rect, color, edge uintptr, radius int32) {
	rr := clip.UniformRRect(g.irect(r), int(radius)/2)
	paint.FillShape(g.ops, nrgba(color), rr.Op(g.ops))
	// The GDI pen is 2 px wide and centred on the outline; draw it just inside the rectangle.
	in := g.irect(r)
	in = image.Rect(in.Min.X+1, in.Min.Y+1, in.Max.X-1, in.Max.Y-1)
	inner := clip.UniformRRect(in, max(int(radius)/2-1, 0))
	paint.FillShape(g.ops, nrgba(edge), clip.Stroke{Path: inner.Path(g.ops), Width: 2}.Op())
}

func gioFont(weight uintptr) font.Font {
	f := font.Font{Typeface: "Go"}
	switch {
	case weight >= 700:
		f.Weight = font.Bold
	case weight >= 600:
		f.Weight = font.Medium
	}
	return f
}

func (g *gioCanvas) text(face, value string, r rect, col uintptr, size int32, weight uintptr, flags uintptr) {
	if value == "" {
		return
	}
	box := g.irect(r)
	if box.Dx() <= 0 || box.Dy() <= 0 {
		return
	}
	single := flags&dtSingleLine != 0
	lines := 1
	if !single {
		lines = max(1, box.Dy()/int(float32(size)*1.25))
	}
	label := widget.Label{MaxLines: lines, Truncator: "…"}
	switch {
	case flags&dtCenter != 0:
		label.Alignment = text.Middle
	case flags&dtRight != 0:
		label.Alignment = text.End
	}
	ctx := gl.Context{Ops: g.ops, Constraints: gl.Exact(box.Size()), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	ctx.Constraints.Min = image.Point{}
	mat := op.Record(g.ops)
	paint.ColorOp{Color: nrgba(col)}.Add(g.ops)
	material := mat.Stop()
	rec := op.Record(g.ops)
	dims := label.Layout(ctx, g.shaper, gioFont(weight), unit.Sp(size), value, material)
	call := rec.Stop()
	x, y := box.Min.X, box.Min.Y
	if flags&dtVCenter != 0 && single {
		y += (box.Dy() - dims.Size.Y) / 2
	}
	switch {
	case flags&dtCenter != 0:
		x += (box.Dx() - dims.Size.X) / 2
	case flags&dtRight != 0:
		x += box.Dx() - dims.Size.X
	}
	st := clip.Rect(box).Push(g.ops)
	off := op.Offset(image.Pt(x, y)).Push(g.ops)
	call.Add(g.ops)
	off.Pop()
	st.Pop()
}

func (g *gioCanvas) clipBegin(r launcher.Rect) {
	g.clips = append(g.clips, clip.Rect(image.Rect(r.L+g.ox, r.T, r.R+g.ox, r.B)).Push(g.ops))
}

func (g *gioCanvas) clipEnd() {
	if n := len(g.clips); n > 0 {
		g.clips[n-1].Pop()
		g.clips = g.clips[:n-1]
	}
}

func (g *gioCanvas) setOrigin(x int) { g.ox = x }

//go:embed banner.png
var bannerPNG []byte

//go:embed logo.png
var logoPNG []byte

var (
	imgOnce          sync.Once
	bannerOp, logoOp paint.ImageOp
	bannerSz, logoSz image.Point
)

func loadImages() {
	if img, err := png.Decode(bytes.NewReader(bannerPNG)); err == nil {
		b := img.Bounds()
		dim := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		for py := 0; py < b.Dy(); py++ {
			for px := 0; px < b.Dx(); px++ {
				r, gg, bl, _ := img.At(b.Min.X+px, b.Min.Y+py).RGBA()
				d := uint32(70) // same darkening as the Windows banner
				if px > b.Dx()/4 && px < b.Dx()*3/4 {
					d = 55
				}
				dim.SetNRGBA(px, py, color.NRGBA{R: uint8((r >> 8) * d / 100), G: uint8((gg >> 8) * d / 100), B: uint8((bl >> 8) * d / 100), A: 255})
			}
		}
		bannerOp, bannerSz = paint.NewImageOp(dim), dim.Bounds().Size()
	}
	if img, err := png.Decode(bytes.NewReader(logoPNG)); err == nil {
		logoOp, logoSz = paint.NewImageOp(img), img.Bounds().Size()
	}
}

func (g *gioCanvas) drawImage(img paint.ImageOp, sz image.Point, x, y, w, h int) {
	if sz.X == 0 || sz.Y == 0 {
		return
	}
	cl := clip.Rect(image.Rect(x+g.ox, y, x+g.ox+w, y+h)).Push(g.ops)
	tr := op.Affine(f32.Affine2D{}.Scale(f32.Pt(0, 0), f32.Pt(float32(w)/float32(sz.X), float32(h)/float32(sz.Y))).Offset(f32.Pt(float32(x+g.ox), float32(y)))).Push(g.ops)
	img.Add(g.ops)
	paint.PaintOp{}.Add(g.ops)
	tr.Pop()
	cl.Pop()
}

func (g *gioCanvas) banner(width, height int) {
	imgOnce.Do(loadImages)
	g.drawImage(bannerOp, bannerSz, 0, 0, width, height)
}

var (
	badgeMu  sync.Mutex
	badgeOps = map[string]paint.ImageOp{}
)

func (g *gioCanvas) badge(key string, img *image.NRGBA, x, y, size int) {
	if img == nil {
		return
	}
	badgeMu.Lock()
	op, ok := badgeOps[key]
	if !ok {
		op = paint.NewImageOp(img)
		badgeOps[key] = op
	}
	badgeMu.Unlock()
	g.drawImage(op, img.Bounds().Size(), x, y, size, size)
}

func (g *gioCanvas) logo(x, y, size int) {
	imgOnce.Do(loadImages)
	g.drawImage(logoOp, logoSz, x, y, size, size)
}

func showStartupError(err error) {
	fmt.Fprintln(os.Stderr, "Hex & Haggle couldn't start. Please try again or ask a grown-up for help.")
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
