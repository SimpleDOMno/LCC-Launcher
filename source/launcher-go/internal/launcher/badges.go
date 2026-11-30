package launcher

import (
	"bytes"
	"embed"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"sync"
)

// T-1063: the badge catalog and icons shipped inside the launcher. badges/badges.json is an exact copy of
// tools/server/badges.json (the server's allowlist; a test keeps them equal); the PNGs are the game's badge icons at 72 px.

//go:embed badges/badges.json badges/*.png
var badgeFS embed.FS

// BadgeInfo is one badge of the catalog.
type BadgeInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"` // English key for Tr
	Description string `json:"description"`
	Icon        string `json:"icon"`
}

var (
	catalogOnce sync.Once
	catalog     []BadgeInfo
)

// BadgeCatalog lists every badge in the game's order.
func BadgeCatalog() []BadgeInfo {
	catalogOnce.Do(func() {
		data, err := badgeFS.ReadFile("badges/badges.json")
		if err != nil {
			return
		}
		var f struct {
			Badges []BadgeInfo `json:"badges"`
		}
		if json.Unmarshal(data, &f) == nil {
			catalog = f.Badges
		}
	})
	return catalog
}

// BadgeByID finds a catalog entry.
func BadgeByID(id string) (BadgeInfo, bool) {
	for _, b := range BadgeCatalog() {
		if b.ID == id {
			return b, true
		}
	}
	return BadgeInfo{}, false
}

var (
	imgMu    sync.Mutex
	imgCache = map[string]*image.NRGBA{}
)

// BadgeImage returns the badge icon: in colour, or (locked) a dim grey version. Missing icons give nil.
func BadgeImage(id string, locked bool) *image.NRGBA {
	key := id
	if locked {
		key += ":grey"
	}
	imgMu.Lock()
	defer imgMu.Unlock()
	if img, ok := imgCache[key]; ok {
		return img
	}
	info, ok := BadgeByID(id)
	if !ok {
		return nil
	}
	data, err := badgeFS.ReadFile("badges/" + info.Icon)
	if err != nil {
		return nil
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	b := src.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			c := color.NRGBAModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			if locked {
				// T-1073: lift the dark parts too (a plain greyscale was near invisible on the dark GDI panel): mid-grey floor, light top.
				l := (uint32(c.R)*30 + uint32(c.G)*59 + uint32(c.B)*11) / 100
				g := uint8(min(255, 96+l*60/100))
				c = color.NRGBA{R: g, G: g, B: g, A: c.A}
			}
			out.SetNRGBA(x, y, c)
		}
	}
	imgCache[key] = out
	return out
}

// ---- the badge grid ----

const (
	BadgeSize = 44
	BadgeGap  = 10
)

// BadgeGrid is the laid-out grid: one rect per catalog badge (in order) and the total height.
type BadgeGrid struct {
	Cells  []Rect
	Height int
}

// LayoutBadgeGrid places n badges in rows inside a strip of the given width starting at (left, top).
func LayoutBadgeGrid(left, top, width, n int) BadgeGrid {
	cols := (width + BadgeGap) / (BadgeSize + BadgeGap)
	if cols < 1 {
		cols = 1
	}
	g := BadgeGrid{Cells: make([]Rect, n)}
	for i := 0; i < n; i++ {
		col, row := i%cols, i/cols
		x := left + col*(BadgeSize+BadgeGap)
		y := top + row*(BadgeSize+BadgeGap)
		g.Cells[i] = Rect{x, y, x + BadgeSize, y + BadgeSize}
	}
	if n > 0 {
		rows := (n + cols - 1) / cols
		g.Height = rows*(BadgeSize+BadgeGap) - BadgeGap
	}
	return g
}

// HitBadge returns the catalog index under (x, y), or -1.
func HitBadge(cells []Rect, x, y int) int {
	for i, r := range cells {
		if r.Contains(x, y) {
			return i
		}
	}
	return -1
}
