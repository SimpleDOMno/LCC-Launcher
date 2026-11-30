package launcher

// T-1063: layout and hit-testing of the Tutorial panel and of the friend badge dialog (the windows only draw these rectangles).

// TutorialRow is one chapter row of the Tutorial panel.
type TutorialRow struct {
	Row, Tick, Title, Status, Button Rect
}

// TutorialRects is the laid-out Tutorial panel inside panel p (the panel box in panel coordinates).
type TutorialRects struct {
	Rows    []TutorialRow
	Bar     Rect
	BarText Rect
	Why     Rect
	Note    Rect // "Tutorial finished" line under the bar
}

// LayoutTutorial lays the panel out: chapter rows on the left, the progress bar below them, the explanation on the right.
func LayoutTutorial(p Rect, chapters int) TutorialRects {
	var t TutorialRects
	left := p.L + 24
	listR := p.R - 262
	top := p.T + 50
	const rowH, gap = 38, 4
	for i := 0; i < chapters; i++ {
		row := Rect{left, top + i*(rowH+gap), listR, top + i*(rowH+gap) + rowH}
		t.Rows = append(t.Rows, TutorialRow{
			Row:    row,
			Tick:   Rect{row.L + 8, row.T + 8, row.L + 30, row.T + 30},
			Title:  Rect{row.L + 42, row.T, row.L + 190, row.B},
			Status: Rect{row.L + 194, row.T, row.R - 142, row.B},
			Button: Rect{row.R - 134, row.T + 3, row.R - 6, row.B - 3},
		})
	}
	below := top + chapters*(rowH+gap) + 6
	t.Bar = Rect{left, below, listR, below + 16}
	t.BarText = Rect{left, below + 20, left + 190, below + 46}
	t.Note = Rect{left + 196, below + 20, listR, below + 46}
	t.Why = Rect{p.R - 238, top, p.R - 20, p.B - 12}
	return t
}

// HitTutorialButton returns the chapter index whose button is at (x, y), or -1 (rows without a button are never hit).
func (t TutorialRects) HitTutorialButton(chapters []Chapter, p TutorialProgress, x, y int) int {
	for i, r := range t.Rows {
		if i < len(chapters) && !chapters[i].Soon && r.Button.Contains(x, y) {
			return i
		}
	}
	return -1
}

// ButtonLabel is the English key of a chapter button ("" = no button): the next chapter reads "Continue" once the player has
// started, every other unfinished chapter "Start chapter", a finished chapter "Repeat".
func ButtonLabel(c Chapter, p TutorialProgress) string {
	switch {
	case c.Soon:
		return ""
	case p.IsDone(c.ID):
		return "Repeat"
	case p.NextChapter() == c.ID && p.Done() > 0:
		return "Continue"
	}
	return "Start chapter"
}

// ---- friend badge dialog ----

// FriendBadgeRects is the dialog opened from a name menu: a box with the badge grid, centred in the window area.
type FriendBadgeRects struct {
	Box, Title, Info Rect
	Close            Rect
	Grid             BadgeGrid
}

// LayoutFriendBadges centres the dialog in width x height (panel coordinates).
func LayoutFriendBadges(width, height, n int) FriendBadgeRects {
	const boxW = 560
	cols := (boxW - 48 + BadgeGap) / (BadgeSize + BadgeGap)
	rows := (n + cols - 1) / cols
	boxH := 150 + rows*(BadgeSize+BadgeGap)
	left, top := (width-boxW)/2, (height-boxH)/2+60
	var r FriendBadgeRects
	r.Box = Rect{left, top, left + boxW, top + boxH}
	r.Title = Rect{left + 24, top + 10, left + boxW - 70, top + 44}
	r.Close = Rect{left + boxW - 52, top + 10, left + boxW - 12, top + 46}
	r.Info = Rect{left + 24, top + 50, left + boxW - 24, top + 80}
	r.Grid = LayoutBadgeGrid(left+24, top+96, boxW-48, n)
	return r
}
