package launcher

// Portable layout and hit-testing for the social panels (T-1015): scrolling, slot chips as buttons, the name popup.
// The Windows UI only draws these rectangles.

type Rect struct{ L, T, R, B int }

func (r Rect) Contains(x, y int) bool { return x >= r.L && x <= r.R && y >= r.T && y <= r.B }
func (r Rect) W() int                 { return r.R - r.L }
func (r Rect) H() int                 { return r.B - r.T }
func (r Rect) Empty() bool            { return r == Rect{} }

// ---- scrolling ----

const (
	WheelStep    = 46 // pixels per wheel notch (120 units)
	ScrollbarW   = 6
	ScrollbarGap = 6
)

// Scroller keeps a vertical scroll offset in pixels. Follow keeps the view at the end (chat).
type Scroller struct {
	Offset int
	Follow bool
}

func (s *Scroller) Max(content, view int) int {
	if content <= view {
		return 0
	}
	return content - view
}

// Clamp keeps the offset inside [0, Max] and applies Follow.
func (s *Scroller) Clamp(content, view int) {
	max := s.Max(content, view)
	if s.Follow || s.Offset > max {
		s.Offset = max
	}
	if s.Offset < 0 {
		s.Offset = 0
	}
}

// Wheel scrolls by Windows wheel delta units (positive = wheel up = content moves down = smaller offset).
func (s *Scroller) Wheel(delta, content, view int) {
	s.Clamp(content, view)
	s.Offset -= delta * WheelStep / 120
	s.Follow = false
	max := s.Max(content, view)
	if s.Offset < 0 {
		s.Offset = 0
	}
	if s.Offset >= max {
		s.Offset = max
		s.Follow = true
	}
}

// Track is the slim scrollbar track inside a list viewport.
func Track(view Rect) Rect { return Rect{view.R - ScrollbarW - 2, view.T, view.R - 2, view.B} }

// Thumb returns the thumb rectangle, or false when everything fits.
func (s *Scroller) Thumb(view Rect, content int) (Rect, bool) {
	vh := view.H()
	if content <= vh || vh <= 0 {
		return Rect{}, false
	}
	t := Track(view)
	th := vh * vh / content
	if th < 24 {
		th = 24
	}
	max := content - vh
	top := t.T + (vh-th)*s.Offset/max
	return Rect{t.L, top, t.R, top + th}, true
}

// JumpTo moves the offset so the thumb centres on y (click on the track).
func (s *Scroller) JumpTo(view Rect, y, content int) {
	vh := view.H()
	if content <= vh {
		return
	}
	th := vh * vh / content
	if th < 24 {
		th = 24
	}
	frac := float64(y-view.T-th/2) / float64(vh-th)
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	s.Follow = false
	s.Offset = int(frac * float64(content-vh))
	s.Clamp(content, vh)
}

// ---- slot chips ----

type ChipAction int

const (
	ChipNone  ChipAction = iota // taken, or reserved for somebody else: not clickable
	ChipJoin                    // free slot: "Join free slot"
	ChipYours                   // reserved for me: "Your slot - join"
)

// ChipActionFor maps chip k of a session to its click action.
func ChipActionFor(si SessionInfo, k int, me string) ChipAction {
	if k >= len(si.Slots) {
		return ChipJoin
	}
	switch sl := si.Slots[k]; {
	case sl.State == "free": // T-1324: a BOT slot is free too: the joining player takes it and the bot leaves
		return ChipJoin
	case sl.State == "reserved" && sl.TesterID == me:
		return ChipYours
	}
	return ChipNone
}

// ChipRects lays 4 chips over [left,right] at top.
func ChipRects(left, right, top int) [4]Rect {
	const gap = 8
	cw := (right - left - 3*gap) / 4
	var out [4]Rect
	for k := range out {
		x := left + k*(cw+gap)
		out[k] = Rect{x, top, x + cw, top + ChipH}
	}
	return out
}

type HitKind int

const (
	HitNone HitKind = iota
	HitName
	HitChip
	HitLink   // "Full - wait for my turn"
	HitAction // Invite button of an idle row
	HitAdd    // Add friend icon button
)

type Hit struct {
	Kind HitKind
	Chip int
}

// RowRects are the clickable parts of one Invite row; the zero Rect means absent.
type RowRects struct {
	Name, Tag, Summary, Status, Link, Action, Add Rect
	Chips                                          [4]Rect
	HasChips                         bool
}

// LayoutRow places the parts of an Invite row whose top edge is at top (list coordinates already scrolled). right is the
// inner right edge (left of the scrollbar).
func LayoutRow(left, right, top int, it ListItem) RowRects {
	var r RowRects
	// T-1070: name (ellipsis only here), then the platform tag chip, then the tester id / summary, then the status, and the
	// buttons on the right. The status used to start at left+492 and the Invite button cut "online" to "onli".
	r.Name = Rect{left + 48, top, left + 204, top + RowH}
	r.Tag = tagRect(left+210, top, RowH)
	r.Summary = Rect{left + 264, top, left + 486, top + RowH}
	addW := 0
	if !it.Friend && it.Online {
		r.Add = Rect{right - 44, top + 5, right - 8, top + RowH - 5}
		addW = 52
	}
	if it.Row.Session == nil {
		r.Summary.R = left + 340 // the tester id; the status gets the rest up to the Invite button
		r.Status = Rect{left + 346, top, right - 8 - addW, top + RowH}
		if it.Online {
			r.Action = Rect{right - 190 - addW, top + 5, right - 8 - addW, top + RowH - 5}
			r.Status.R = r.Action.L - 8
		}
		return r
	}
	if it.Row.Full() {
		r.Link = Rect{left + 492, top, right - 8 - addW, top + RowH}
	}
	r.Chips = ChipRects(left+24, right-24, top+RowH-6)
	r.HasChips = true
	return r
}

// HitRow reports what a click at (x,y) hits in a laid-out Invite row.
func HitRow(r RowRects, it ListItem, me string, x, y int) Hit {
	if r.HasChips {
		for k, c := range r.Chips {
			if c.Contains(x, y) && ChipActionFor(*it.Row.Session, k, me) != ChipNone {
				return Hit{HitChip, k}
			}
		}
	}
	switch {
	case !r.Link.Empty() && r.Link.Contains(x, y):
		return Hit{Kind: HitLink}
	case !r.Add.Empty() && r.Add.Contains(x, y):
		return Hit{Kind: HitAdd}
	case !r.Action.Empty() && r.Action.Contains(x, y):
		return Hit{Kind: HitAction}
	case r.Name.Contains(x, y):
		return Hit{Kind: HitName}
	}
	return Hit{}
}

// SessionRowH is the height of a row of the Sessions panel.
const SessionRowH = 80

// SessionRects are the parts of one Sessions panel row.
type SessionRects struct {
	Name, Tag, Summary, Link Rect
	Chips               [4]Rect
}

func LayoutSession(left, right, top int, si SessionInfo, me string) SessionRects {
	r := SessionRects{
		Name:    Rect{left + 24, top, left + 250, top + 40},
		Tag:     tagRect(left+256, top, 40),
		Summary: Rect{left + 306, top, left + 496, top + 40},
		Chips:   ChipRects(left+24, right-24, top+42),
	}
	if RowFor(Player{TesterID: si.HostTesterID}, []SessionInfo{si}, me).Full() {
		r.Link = Rect{left + 502, top, right - 8, top + 40}
	}
	return r
}

func HitSession(r SessionRects, si SessionInfo, me string, x, y int) Hit {
	for k, c := range r.Chips {
		if c.Contains(x, y) && ChipActionFor(si, k, me) != ChipNone {
			return Hit{HitChip, k}
		}
	}
	if !r.Link.Empty() && r.Link.Contains(x, y) {
		return Hit{Kind: HitLink}
	}
	return Hit{}
}

// ---- name popup ----

const (
	MenuW     = 200
	MenuItemH = 34
)

// MenuRects places n popup items next to (ax, ay), kept inside bounds.
func MenuRects(ax, ay, n int, bounds Rect) []Rect {
	x, y := ax, ay
	if x+MenuW > bounds.R-4 {
		x = bounds.R - 4 - MenuW
	}
	if y+n*MenuItemH > bounds.B-4 {
		y = bounds.B - 4 - n*MenuItemH
	}
	if x < bounds.L {
		x = bounds.L
	}
	if y < bounds.T {
		y = bounds.T
	}
	out := make([]Rect, n)
	for i := range out {
		out[i] = Rect{x, y + i*MenuItemH, x + MenuW, y + (i+1)*MenuItemH}
	}
	return out
}

// ---- Profile panel (scrolled) ----

// ProfileRects is the laid-out Profile panel in list coordinates shifted by -scroll; Content is the unscrolled height.
type ProfileRects struct {
	Content                        int
	NickLabel, NickInput, NickSave Rect
	NickMsg, IDLine                Rect
	BadgeHeader                    Rect
	Badges                         BadgeGrid
	AddLabel, AddInput, AddSend    Rect
	ReqHeader                      Rect
	ReqRows                        []ReqRect
	Checkbox                       Rect
	MutedHeader, BlockedHeader     Rect
	MutedRows, BlockedRows         []PersonRect
	NoRequests, NoMuted, NoBlocked Rect
}

type ReqRect struct{ Row, Name, Accept, Decline Rect }
type PersonRect struct{ Row, Name, Button Rect }

// LayoutProfile lays the Profile panel out inside view (the list viewport) with the given scroll offset.
func LayoutProfile(view Rect, scroll, nReq, nMuted, nBlocked int) ProfileRects {
	var p ProfileRects
	left, right := view.L+24, view.R-24-ScrollbarW
	y := 0
	at := func(h int) Rect {
		r := Rect{left, view.T + y - scroll, right, view.T + y + h - scroll}
		y += h
		return r
	}
	p.BadgeHeader = at(30) // T-1063: the badges come first, they are what a profile shows
	p.Badges = LayoutBadgeGrid(left, view.T+y-scroll, right-left, len(BadgeCatalog()))
	y += p.Badges.Height + 14
	p.NickLabel = at(34)
	y += 2
	in := at(44)
	p.NickInput = Rect{in.L, in.T, in.L + 380, in.B}
	p.NickSave = Rect{p.NickInput.R + 14, in.T, p.NickInput.R + 134, in.B}
	p.NickMsg = at(36)
	p.IDLine = at(28)
	y += 10
	p.AddLabel = at(30)
	in = at(44)
	p.AddInput = Rect{in.L, in.T, in.L + 380, in.B}
	p.AddSend = Rect{p.AddInput.R + 14, in.T, p.AddInput.R + 134, in.B}
	y += 14
	p.ReqHeader = at(30)
	if nReq == 0 {
		p.NoRequests = at(30)
	}
	for i := 0; i < nReq; i++ {
		row := at(40)
		p.ReqRows = append(p.ReqRows, ReqRect{Row: row,
			Name:    Rect{row.L, row.T, row.R - 250, row.B},
			Accept:  Rect{row.R - 240, row.T + 3, row.R - 124, row.B - 3},
			Decline: Rect{row.R - 116, row.T + 3, row.R, row.B - 3}})
	}
	y += 8
	p.Checkbox = at(40)
	y += 8
	p.MutedHeader = at(30)
	if nMuted == 0 {
		p.NoMuted = at(30)
	}
	for i := 0; i < nMuted; i++ {
		row := at(36)
		p.MutedRows = append(p.MutedRows, PersonRect{Row: row, Name: Rect{row.L, row.T, row.R - 150, row.B}, Button: Rect{row.R - 140, row.T + 2, row.R, row.B - 2}})
	}
	y += 8
	p.BlockedHeader = at(30)
	if nBlocked == 0 {
		p.NoBlocked = at(30)
	}
	for i := 0; i < nBlocked; i++ {
		row := at(36)
		p.BlockedRows = append(p.BlockedRows, PersonRect{Row: row, Name: Rect{row.L, row.T, row.R - 150, row.B}, Button: Rect{row.R - 140, row.T + 2, row.R, row.B - 2}})
	}
	y += 12
	p.Content = y
	return p
}

// ChipStyle is how a slot chip is drawn.
type ChipStyle int

const (
	StyleTaken    ChipStyle = iota // neutral chip with the player's nickname
	StyleFree                      // green button "Join free slot"
	StyleYours                     // amber button "Your slot - join", only for the invitee
	StyleReserved                  // neutral chip, muted grey text "Slot reserved" (reserved for somebody else)
	StyleBot                       // T-1324: red button "BOT" (a hired bot; joinable, the bot leaves for the joining player)
)

// ChipLook returns the style and label of chip k for the viewer me. Reserved-for-others shows no nickname and no countdown.
func ChipLook(t SocialText, si SessionInfo, k int, me string) (ChipStyle, string) {
	if k >= len(si.Slots) {
		return StyleFree, t.JoinFreeSlot
	}
	sl := si.Slots[k]
	switch {
	case sl.State == "free" && sl.IsBot():
		return StyleBot, t.BotSlot
	case sl.State == "free":
		return StyleFree, t.JoinFreeSlot
	case sl.State == "reserved" && sl.TesterID == me:
		return StyleYours, t.YourSlotJoin
	case sl.State == "reserved":
		return StyleReserved, t.SlotReserved
	}
	name := sl.Nickname
	if name == "" {
		name = sl.TesterID
	}
	return StyleTaken, name
}

// PlatformTagW is the width of the Win / Linux chip.
const PlatformTagW = 48

// tagRect is the platform chip of a row of height h whose top is at top, with its left edge at x.
func tagRect(x, top, h int) Rect {
	return Rect{x, top + h/2 - 9, x + PlatformTagW, top + h/2 + 9}
}
