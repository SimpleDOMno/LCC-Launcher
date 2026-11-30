package main

import (
	"fmt"
	"strings"
	"time"

	"hexhagglelauncher/internal/launcher"
)

// Friends, scrolling lists, slot chips as buttons, name popup and report dialog (T-1015). Layout and hit-testing live in
// internal/launcher (layout.go, friends.go); this file draws them and wires the clicks.

func lrect(b buttonRect) launcher.Rect {
	return launcher.Rect{L: b.left, T: b.top, R: b.right, B: b.bottom}
}
func brect(r launcher.Rect) buttonRect { return buttonRect{r.L, r.T, r.R, r.B} }
func grect(r launcher.Rect) rect       { return rect{int32(r.L), int32(r.T), int32(r.R), int32(r.B)} }

// ---- viewports ----

func invView(p buttonRect) launcher.Rect {
	return launcher.Rect{L: p.left, T: p.top + 56, R: p.right, B: p.bottom - 8}
}

func (s *socialUI) chatView(p buttonRect, logged bool) launcher.Rect {
	top := p.top + 48
	if logged {
		top += 26
	}
	return launcher.Rect{L: p.left, T: top, R: p.right, B: p.bottom - 66}
}

func profView(p buttonRect) launcher.Rect {
	return launcher.Rect{L: p.left, T: p.top + 50, R: p.right, B: p.bottom - 8}
}

func rowRight(view launcher.Rect) int { return view.R - launcher.ScrollbarW - 10 }

// inviteItems lists Friends, then Other testers online. The caller holds s.mu.
func (s *socialUI) inviteItems() []launcher.ListItem {
	return launcher.BuildInviteItems(s.w.config.TesterID, s.players, s.friends, s.sessions, s.text)
}

// contentHeight and viewport of the open list, for wheel and clamping. The caller holds s.mu.
func (s *socialUI) listMetrics(view string, p buttonRect) (sc *launcher.Scroller, content int, vp launcher.Rect) {
	switch view {
	case viewPlayers:
		return &s.invScroll, launcher.ListHeight(s.inviteItems()), invView(p)
	case viewSessions:
		return &s.sesScroll, len(s.sessions) * launcher.SessionRowH, invView(p)
	case viewChat:
		msgs, logged, _ := s.chat.Snapshot()
		return &s.chatScroll, len(msgs) * 26, s.chatView(p, logged)
	case viewProfile:
		vp = profView(p)
		pr := launcher.LayoutProfile(vp, 0, len(s.friends.Incoming), len(s.friends.Muted), len(s.friends.Blocked))
		return &s.profScroll, pr.Content, vp
	}
	return nil, 0, launcher.Rect{}
}

// onWheel scrolls the open list; returns true when a list consumed the wheel.
func (s *socialUI) onWheel(width, height, delta int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.view == viewNone {
		return false
	}
	p := panelBox(width, height, s.panelTop())
	sc, content, vp := s.listMetrics(s.view, p)
	if sc == nil {
		return false
	}
	s.menuOpen = false
	sc.Wheel(delta, content, vp.H())
	s.w.invalidate()
	return true
}

func (s *socialUI) onMove(x, y int) {
	s.mu.Lock()
	changed := s.hx != x || s.hy != y
	s.hx, s.hy = x, y
	open := s.view != viewNone
	s.mu.Unlock()
	if changed && open {
		s.w.invalidate()
	}
}

// ---- drawing helpers ----

func (s *socialUI) drawScrollbar(cv canvas, view launcher.Rect, sc launcher.Scroller, content int) {
	th, ok := sc.Thumb(view, content)
	if !ok {
		return
	}
	fillRound(cv, grect(launcher.Track(view)), colTrack, 6)
	fillRound(cv, grect(th), colButtonEdge, 6)
}

func (s *socialUI) hovering(r launcher.Rect) bool { return r.Contains(s.hx, s.hy) }

func drawHoverButton(cv canvas, r launcher.Rect, label string, hover bool) {
	fill := uintptr(colButton)
	if hover {
		fill = colHoverBtn
	}
	fillRoundEdge(cv, grect(r), fill, colButtonEdge, 12)
	drawText(cv, label, grect(r), colCream, 15, fontSemibold, dtCenter|dtVCenter|dtSingleLine)
}

// drawAddIcon paints the small "Add friend" icon button: a figure with a plus.
func (s *socialUI) drawAddIcon(cv canvas, r launcher.Rect) {
	fill := uintptr(colButton)
	if s.hovering(r) {
		fill = colHoverBtn
	}
	fillRoundEdge(cv, grect(r), fill, colButtonEdge, 10)
	cx, cy := (r.L+r.R)/2-4, (r.T+r.B)/2
	circle(cv, cx, cy-5, 4, colCream)
	fillRound(cv, rect{int32(cx - 8), int32(cy + 1), int32(cx + 8), int32(cy + 9)}, colCream, 8)
	fill2 := uintptr(colGreen)
	hdcFill(cv, cx+8, cy-9, 10, 3, fill2)
	hdcFill(cv, cx+11, cy-12, 3, 10, fill2)
}

func hdcFill(cv canvas, x, y, w, h int, color uintptr) {
	fillRound(cv, rect{int32(x), int32(y), int32(x + w), int32(y + h)}, color, 2)
}

// drawChips paints the four slot chips of a session. Free chips and my reserved chip are buttons.
func (s *socialUI) drawChips(cv canvas, chips [4]launcher.Rect, si launcher.SessionInfo) {
	me := s.w.config.TesterID
	for k, cell := range chips {
		style, label := launcher.ChipLook(s.text, si, k, me)
		hover := launcher.ChipActionFor(si, k, me) != launcher.ChipNone && s.hovering(cell)
		switch style {
		case launcher.StyleFree:
			c := uintptr(colChipJoin)
			if hover {
				c = colGreen
			}
			fillRound(cv, grect(cell), c, 10)
			drawText(cv, label, grect(cell), colDarkText, 14, fontBold, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
		case launcher.StyleYours:
			c := uintptr(colAmber)
			if hover {
				c = colGold
			}
			fillRound(cv, grect(cell), c, 10)
			drawText(cv, label, grect(cell), colDarkText, 14, fontBold, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
		case launcher.StyleBot: // T-1324: red BOT chip, a button (joining takes the slot, the bot leaves)
			c, edge := uintptr(colDanger), uintptr(colDangerEdge)
			if hover {
				c = colDangerEdge
			}
			fillRoundEdge(cv, grect(cell), c, edge, 10)
			drawText(cv, label, grect(cell), colCream, 14, fontBold, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
		case launcher.StyleReserved:
			fillRoundEdge(cv, grect(cell), colButton, colButtonEdge, 10)
			drawText(cv, label, grect(cell), colMuted, 14, fontNormal, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
		default:
			fillRoundEdge(cv, grect(cell), colButton, colButtonEdge, 10)
			drawText(cv, label, grect(cell), colCream, 14, fontSemibold, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
		}
	}
}

func (s *socialUI) drawLink(cv canvas, r launcher.Rect) {
	col := uintptr(colAmber)
	if s.hovering(r) {
		col = colGold
	}
	w := 7 * len([]rune(s.text.FullWait))
	if w > r.W() {
		w = r.W()
	}
	drawText(cv, s.text.FullWait, grect(r), col, 14, fontSemibold, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	fill(cv, rect{int32(r.L), int32(r.B - 12), int32(r.L + w), int32(r.B - 11)}, col)
}

// drawPlatformTag paints the small "Win" / "Linux" pill in the row's own tag column (right after the name); it is only a label.
func drawPlatformTag(cv canvas, chip launcher.Rect, platform string) {
	tag := launcher.PlatformTag(platform)
	if tag == "" {
		return
	}
	r := grect(chip)
	fillRoundEdge(cv, r, colTrack, colButtonEdge, 10)
	drawText(cv, tag, r, colMuted, 11, fontSemibold, dtCenter|dtVCenter|dtSingleLine)
}

// ---- Invite panel ----

func (s *socialUI) paintPlayers(cv canvas, p buttonRect) {
	items := s.inviteItems()
	if len(items) == 0 {
		drawText(cv, s.text.NoPlayers, rect{int32(p.left + 24), int32(p.top + 60), int32(p.right - 24), int32(p.top + 100)}, colMuted, 17, fontNormal, dtLeft|dtVCenter|dtSingleLine)
		return
	}
	view := invView(p)
	content := launcher.ListHeight(items)
	sc := s.invScroll
	sc.Clamp(content, view.H())
	cv.clipBegin(view)
	for _, it := range items {
		top := view.T + it.Top - sc.Offset
		if top+it.Height < view.T || top > view.B {
			continue
		}
		if it.Kind == launcher.ItemHeader {
			drawText(cv, strings.ToUpper(it.Header), rect{int32(p.left + 24), int32(top), int32(p.right - 24), int32(top + it.Height)}, colGold, 14, fontBold, dtLeft|dtVCenter|dtSingleLine)
			fill(cv, rect{int32(p.left + 16), int32(top + it.Height - 2), int32(rowRight(view)), int32(top + it.Height - 1)}, colPanelEdge)
			continue
		}
		s.paintPlayerRow(cv, view, it, top)
	}
	cv.clipEnd()
	s.drawScrollbar(cv, view, sc, content)
}

func (s *socialUI) paintPlayerRow(cv canvas, view launcher.Rect, it launcher.ListItem, top int) {
	pl := it.Player
	left := view.L
	rr := launcher.LayoutRow(left, rowRight(view), top, it)
	fill(cv, rect{int32(left + 16), int32(top + it.Height - 1), int32(rowRight(view)), int32(top + it.Height)}, colPanelEdge)
	word, col := s.statusColor(pl.Status)
	nameCol := uintptr(colCream)
	if !it.Online {
		word, col, nameCol = s.text.Offline, colMuted, colMuted
	}
	circle(cv, left+30, top+launcher.RowH/2, 6, col)
	nr := rr.Name
	if s.hovering(nr) {
		nameCol = colGold
	}
	drawPlatformTag(cv, rr.Tag, pl.Platform)
	drawText(cv, pl.DisplayName(), grect(nr), nameCol, 18, fontSemibold, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	if it.Row.Session != nil {
		drawText(cv, it.Row.Summary(), grect(rr.Summary), colCream, 14, fontSemibold, dtLeft|dtVCenter|dtSingleLine)
		if !rr.Link.Empty() {
			s.drawLink(cv, rr.Link)
		}
	} else {
		drawText(cv, pl.TesterID, grect(rr.Summary), colMuted, 14, fontNormal, dtLeft|dtVCenter|dtSingleLine)
		drawText(cv, word, grect(rr.Status), col, 15, fontSemibold, dtLeft|dtVCenter|dtSingleLine)
	}
	if !rr.Action.Empty() {
		label, busy := s.invited[pl.TesterID]
		if !busy {
			label = s.text.Invite
		}
		drawButton(cv, brect(rr.Action), label, !busy, !busy)
	}
	if !rr.Add.Empty() {
		s.drawAddIcon(cv, rr.Add)
	}
	if rr.HasChips {
		s.drawChips(cv, rr.Chips, *it.Row.Session)
	}
}

// clickPlayers handles a click in the Invite panel; the caller does not hold s.mu.
func (s *socialUI) clickPlayers(p buttonRect, x, y int) bool {
	view := invView(p)
	s.mu.Lock()
	items := s.inviteItems()
	content := launcher.ListHeight(items)
	sc := &s.invScroll
	sc.Clamp(content, view.H())
	if track := launcher.Track(view); track.Contains(x, y) && content > view.H() {
		sc.JumpTo(view, y, content)
		s.mu.Unlock()
		s.w.invalidate()
		return true
	}
	if !view.Contains(x, y) {
		s.mu.Unlock()
		return false
	}
	me := s.w.config.TesterID
	var hit launcher.Hit
	var target launcher.ListItem
	var rr launcher.RowRects
	for _, it := range items {
		if it.Kind != launcher.ItemPlayer {
			continue
		}
		top := view.T + it.Top - sc.Offset
		if y < top || y > top+it.Height {
			continue
		}
		rr = launcher.LayoutRow(view.L, rowRight(view), top, it)
		hit, target = launcher.HitRow(rr, it, me, x, y), it
		break
	}
	text := s.text
	s.mu.Unlock()
	switch hit.Kind {
	case launcher.HitChip:
		go s.joinSession(*target.Row.Session)
	case launcher.HitLink:
		s.mu.RLock()
		queueOn := s.queueOn
		s.mu.RUnlock()
		if !queueOn {
			go s.startWait()
		}
	case launcher.HitAction:
		s.mu.RLock()
		_, busy := s.invited[target.Player.TesterID]
		s.mu.RUnlock()
		if !busy {
			s.onInviteClick(target.Player.TesterID)
		}
	case launcher.HitAdd:
		go s.addFriend(target.Player.TesterID)
	case launcher.HitName:
		s.openMenu(target.Player.TesterID, target.Player.DisplayName(), 0, false, target.Online, rr.Name.L+20, rr.Name.B)
	default:
		_ = text
		return false
	}
	return true
}

// ---- Sessions panel ----

func (s *socialUI) paintSessions(cv canvas, p buttonRect) {
	if len(s.sessions) == 0 {
		drawText(cv, s.text.NoSessions, rect{int32(p.left + 24), int32(p.top + 60), int32(p.right - 24), int32(p.top + 100)}, colMuted, 17, fontNormal, dtLeft|dtVCenter|dtSingleLine)
		return
	}
	view := invView(p)
	content := len(s.sessions) * launcher.SessionRowH
	sc := s.sesScroll
	sc.Clamp(content, view.H())
	me := s.w.config.TesterID
	cv.clipBegin(view)
	for i, si := range s.sessions {
		top := view.T + i*launcher.SessionRowH - sc.Offset
		if top+launcher.SessionRowH < view.T || top > view.B {
			continue
		}
		rr := launcher.LayoutSession(view.L, rowRight(view)+launcher.ScrollbarW+10-10, top, si, me)
		row := launcher.RowFor(launcher.Player{TesterID: si.HostTesterID}, s.sessions, me)
		drawPlatformTag(cv, rr.Tag, si.Platform)
		drawText(cv, fmt.Sprintf(s.text.HostOf, si.HostName()), grect(rr.Name), colCream, 18, fontSemibold, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
		drawText(cv, row.Summary(), grect(rr.Summary), colCream, 14, fontSemibold, dtLeft|dtVCenter|dtSingleLine)
		if !rr.Link.Empty() {
			s.drawLink(cv, rr.Link)
		}
		s.drawChips(cv, rr.Chips, si)
	}
	cv.clipEnd()
	s.drawScrollbar(cv, view, sc, content)
}

func (s *socialUI) clickSessions(p buttonRect, x, y int) bool {
	view := invView(p)
	s.mu.Lock()
	content := len(s.sessions) * launcher.SessionRowH
	s.sesScroll.Clamp(content, view.H())
	if launcher.Track(view).Contains(x, y) && content > view.H() {
		s.sesScroll.JumpTo(view, y, content)
		s.mu.Unlock()
		s.w.invalidate()
		return true
	}
	if !view.Contains(x, y) {
		s.mu.Unlock()
		return false
	}
	me := s.w.config.TesterID
	var hit launcher.Hit
	var si launcher.SessionInfo
	for i, cand := range s.sessions {
		top := view.T + i*launcher.SessionRowH - s.sesScroll.Offset
		if y < top || y > top+launcher.SessionRowH {
			continue
		}
		hit, si = launcher.HitSession(launcher.LayoutSession(view.L, rowRight(view)+launcher.ScrollbarW, top, cand, me), cand, me, x, y), cand
		break
	}
	queueOn := s.queueOn
	s.mu.Unlock()
	switch hit.Kind {
	case launcher.HitChip:
		go s.joinSession(si)
	case launcher.HitLink:
		if !queueOn {
			go s.startWait()
		}
	default:
		return false
	}
	return true
}

// ---- Chat panel ----

func (s *socialUI) paintChat(cv canvas, p buttonRect) {
	msgs, logged, _ := s.chat.Snapshot()
	view := s.chatView(p, logged)
	if logged {
		drawText(cv, s.text.ChatLoggedBanner, rect{int32(p.left + 16), int32(p.top + 44), int32(p.right - 16), int32(p.top + 70)}, colAmber, 13, fontNormal, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	}
	if len(msgs) == 0 {
		drawText(cv, s.text.NoMessages, rect{int32(p.left + 16), int32(view.T), int32(p.right - 16), int32(view.T + 30)}, colMuted, 16, fontNormal, dtLeft|dtVCenter|dtSingleLine)
	}
	content := len(msgs) * 26
	sc := s.chatScroll
	sc.Clamp(content, view.H())
	cv.clipBegin(view)
	for i, m := range msgs {
		y := view.T + i*26 - sc.Offset
		if y+26 < view.T || y > view.B {
			continue
		}
		nr := launcher.Rect{L: p.left + 16, T: y, R: p.left + 16 + 140, B: y + 26}
		col := uintptr(colGold)
		if s.hovering(nr) && m.TesterID != s.w.config.TesterID {
			col = colCream
		}
		drawText(cv, m.Name()+":", grect(nr), col, 16, fontBold, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
		drawText(cv, m.Text, rect{int32(p.left + 164), int32(y), int32(rowRight(view)), int32(y + 26)}, colCream, 16, fontNormal, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	}
	cv.clipEnd()
	s.drawScrollbar(cv, view, sc, content)
	drawInput(cv, chatInputRect(p), s.chatInput, s.text.ChatHint, !s.reportOn)
	drawButton(cv, chatSendRect(p), s.text.Send, true, true)
}

func (s *socialUI) clickChat(p buttonRect, x, y int) bool {
	msgs, logged, _ := s.chat.Snapshot()
	view := s.chatView(p, logged)
	content := len(msgs) * 26
	s.mu.Lock()
	s.chatScroll.Clamp(content, view.H())
	if launcher.Track(view).Contains(x, y) && content > view.H() {
		s.chatScroll.JumpTo(view, y, content)
		s.chatScroll.Follow = s.chatScroll.Offset >= s.chatScroll.Max(content, view.H())
		s.mu.Unlock()
		s.w.invalidate()
		return true
	}
	off := s.chatScroll.Offset
	s.mu.Unlock()
	if !view.Contains(x, y) {
		return false
	}
	i := (y - view.T + off) / 26
	if i < 0 || i >= len(msgs) || x < p.left+16 || x > p.left+16+140 {
		return false
	}
	m := msgs[i]
	if m.TesterID == s.w.config.TesterID {
		return true
	}
	s.openMenu(m.TesterID, m.Name(), m.Seq, true, true, x, y)
	return true
}

// ---- Profile panel ----

func (s *socialUI) paintProfile(cv canvas, p buttonRect) {
	view := profView(p)
	pr := launcher.LayoutProfile(view, 0, len(s.friends.Incoming), len(s.friends.Muted), len(s.friends.Blocked))
	sc := s.profScroll
	sc.Clamp(pr.Content, view.H())
	pr = launcher.LayoutProfile(view, sc.Offset, len(s.friends.Incoming), len(s.friends.Muted), len(s.friends.Blocked))
	cv.clipBegin(view)
	label := func(r launcher.Rect, text string, col uintptr, size int32, weight uintptr) {
		drawText(cv, text, grect(r), col, size, weight, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	}
	label(pr.NickLabel, s.text.NicknameLabel, colCream, 16, fontSemibold)
	drawInput(cv, brect(pr.NickInput), s.nickInput, "3-20 letters, digits, space _ - .", s.profFocus == 0)
	drawButton(cv, brect(pr.NickSave), s.text.Save, true, true)
	if s.nickMsg != "" {
		color := uintptr(colGreen)
		if s.nickErr {
			color = 0x006E6EF0
		}
		label(pr.NickMsg, s.nickMsg, color, 16, fontSemibold)
	}
	if id := s.w.config.TesterID; id != "" {
		label(pr.IDLine, fmt.Sprintf(s.text.YouAre, id), colMuted, 14, fontNormal)
	}
	levelText := ""
	if s.w.xp.Level > 0 {
		levelText = "   " + strings.ToUpper(fmt.Sprintf(tr("Level %d"), s.w.xp.Level))
	}
	label(pr.BadgeHeader, strings.ToUpper(tr("Badges"))+levelText+"   "+fmt.Sprintf(tr("%d of %d badges"), s.w.badges.UnlockedCount(), len(launcher.BadgeCatalog())), colGold, 14, fontBold)
	hover := s.drawBadgeGrid(cv, pr.Badges, s.w.badges)
	label(pr.AddLabel, s.text.AddByID, colCream, 16, fontSemibold)
	drawInput(cv, brect(pr.AddInput), s.addInput, s.text.AddByIDHint, s.profFocus == 1)
	drawButton(cv, brect(pr.AddSend), s.text.SendRequest, true, true)
	if s.friendMsg != "" {
		col := uintptr(colGreen)
		if s.friendErr {
			col = 0x006E6EF0
		}
		drawText(cv, s.friendMsg, rect{int32(pr.AddSend.R + 14), int32(pr.AddSend.T), int32(rowRight(view)), int32(pr.AddSend.B)}, col, 14, fontSemibold, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	}
	label(pr.ReqHeader, strings.ToUpper(s.text.RequestsHeader), colGold, 14, fontBold)
	if len(s.friends.Incoming) == 0 {
		label(pr.NoRequests, s.text.NoRequests, colMuted, 15, fontNormal)
	}
	for i, rq := range s.friends.Incoming {
		if i >= len(pr.ReqRows) {
			break
		}
		r := pr.ReqRows[i]
		label(r.Name, rq.FromName(), colCream, 17, fontSemibold)
		drawButton(cv, brect(r.Accept), s.text.Accept, true, true)
		drawButton(cv, brect(r.Decline), s.text.Decline, false, true)
	}
	// checkbox
	box := launcher.Rect{L: pr.Checkbox.L, T: pr.Checkbox.T + 8, R: pr.Checkbox.L + 24, B: pr.Checkbox.T + 32}
	fillRoundEdge(cv, grect(box), colTrack, colButtonEdge, 6)
	if s.friends.Settings.FriendsOnly {
		fillRound(cv, rect{int32(box.L + 5), int32(box.T + 5), int32(box.R - 5), int32(box.B - 5)}, colGreen, 4)
	}
	label(launcher.Rect{L: box.R + 12, T: pr.Checkbox.T, R: pr.Checkbox.R, B: pr.Checkbox.B}, s.text.FriendsOnly, colCream, 16, fontSemibold)
	s.paintPeople(cv, pr.MutedHeader, pr.NoMuted, pr.MutedRows, s.text.MutedHeader, s.friends.Muted, s.text.Unmute, view)
	s.paintPeople(cv, pr.BlockedHeader, pr.NoBlocked, pr.BlockedRows, s.text.BlockedHeader, s.friends.Blocked, s.text.Unblock, view)
	cv.clipEnd()
	s.drawScrollbar(cv, view, sc, pr.Content)
	if hover >= 0 && s.hovering(view) {
		s.drawBadgeTip(cv, hover, s.w.badges, pr.Badges.Cells[hover], view)
	}
}

func (s *socialUI) paintPeople(cv canvas, head, none launcher.Rect, rows []launcher.PersonRect, title string, people []launcher.Person, btn string, view launcher.Rect) {
	drawText(cv, strings.ToUpper(title), grect(head), colGold, 14, fontBold, dtLeft|dtVCenter|dtSingleLine)
	if len(people) == 0 {
		drawText(cv, s.text.NoneYet, grect(none), colMuted, 15, fontNormal, dtLeft|dtVCenter|dtSingleLine)
	}
	for i, pe := range people {
		if i >= len(rows) {
			break
		}
		drawText(cv, pe.DisplayName()+"  "+pe.TesterID, grect(rows[i].Name), colCream, 16, fontNormal, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
		drawButton(cv, brect(rows[i].Button), btn, false, true)
	}
}

func (s *socialUI) clickProfile(p buttonRect, x, y int) bool {
	view := profView(p)
	s.mu.Lock()
	n := [3]int{len(s.friends.Incoming), len(s.friends.Muted), len(s.friends.Blocked)}
	pr := launcher.LayoutProfile(view, 0, n[0], n[1], n[2])
	s.profScroll.Clamp(pr.Content, view.H())
	if launcher.Track(view).Contains(x, y) && pr.Content > view.H() {
		s.profScroll.JumpTo(view, y, pr.Content)
		s.mu.Unlock()
		s.w.invalidate()
		return true
	}
	pr = launcher.LayoutProfile(view, s.profScroll.Offset, n[0], n[1], n[2])
	incoming := append([]launcher.FriendRequest(nil), s.friends.Incoming...)
	muted := append([]launcher.Person(nil), s.friends.Muted...)
	blocked := append([]launcher.Person(nil), s.friends.Blocked...)
	only := s.friends.Settings.FriendsOnly
	switch {
	case !view.Contains(x, y):
		s.mu.Unlock()
		return false
	case pr.NickInput.Contains(x, y):
		s.profFocus = 0
	case pr.AddInput.Contains(x, y):
		s.profFocus = 1
	}
	s.mu.Unlock()
	switch {
	case pr.NickSave.Contains(x, y):
		s.saveNickname()
	case pr.AddSend.Contains(x, y):
		s.sendFriendInput()
	case pr.Checkbox.Contains(x, y):
		go s.setFriendsOnly(!only)
	default:
		for i, r := range pr.ReqRows {
			if i >= len(incoming) {
				break
			}
			if r.Accept.Contains(x, y) {
				go s.answerFriend(incoming[i], true)
			} else if r.Decline.Contains(x, y) {
				go s.answerFriend(incoming[i], false)
			}
		}
		for i, r := range pr.MutedRows {
			if i < len(muted) && r.Button.Contains(x, y) {
				go s.relation("unmute", muted[i].TesterID)
			}
		}
		for i, r := range pr.BlockedRows {
			if i < len(blocked) && r.Button.Contains(x, y) {
				go s.relation("unblock", blocked[i].TesterID)
			}
		}
	}
	return true
}

// ---- popup menu and report dialog ----

func (s *socialUI) openMenu(id, name string, seq int64, report, online bool, ax, ay int) {
	s.mu.Lock()
	s.menuItems = append([]launcher.MenuItem{{Action: launcher.MenuViewBadges, Label: tr("View badges")}},
		launcher.NameMenu(s.text, s.friends, id, report, online)...)
	s.menuID, s.menuName, s.menuSeq, s.menuAt = id, name, seq, [2]int{ax, ay}
	s.menuOpen = true
	s.mu.Unlock()
	s.w.invalidate()
}

func (s *socialUI) menuRects(width, height int) []launcher.Rect {
	p := panelBox(width, height, s.panelTop())
	return launcher.MenuRects(s.menuAt[0], s.menuAt[1], len(s.menuItems), lrect(p))
}

func (s *socialUI) paintMenu(cv canvas, width, height int) {
	rects := s.menuRects(width, height)
	if len(rects) == 0 {
		return
	}
	all := launcher.Rect{L: rects[0].L, T: rects[0].T, R: rects[0].R, B: rects[len(rects)-1].B}
	fillRoundEdge(cv, grect(launcher.Rect{L: all.L - 2, T: all.T - 2, R: all.R + 2, B: all.B + 2}), colBanner, colGold, 12)
	for i, it := range s.menuItems {
		if s.hovering(rects[i]) {
			fillRound(cv, grect(launcher.Rect{L: rects[i].L + 4, T: rects[i].T + 2, R: rects[i].R - 4, B: rects[i].B - 2}), colHoverBtn, 8)
		}
		drawText(cv, it.Label, rect{int32(rects[i].L + 16), int32(rects[i].T), int32(rects[i].R - 8), int32(rects[i].B)}, colCream, 15, fontSemibold, dtLeft|dtVCenter|dtSingleLine)
	}
}

// clickMenu consumes every click while the popup is open and runs the chosen action.
func (s *socialUI) clickMenu(width, height, x, y int) {
	s.mu.Lock()
	rects := s.menuRects(width, height)
	items, id, name, seq := s.menuItems, s.menuID, s.menuName, s.menuSeq
	s.menuOpen = false
	s.mu.Unlock()
	s.w.invalidate()
	for i, r := range rects {
		if r.Contains(x, y) && i < len(items) {
			s.runMenuAction(items[i].Action, id, name, seq)
			return
		}
	}
}

func (s *socialUI) runMenuAction(a launcher.MenuAction, id, name string, seq int64) {
	switch a {
	case launcher.MenuViewBadges:
		s.openFriendBadges(id, name)
	case launcher.MenuAddFriend:
		go s.addFriend(id)
	case launcher.MenuRemoveFriend:
		go func() {
			ctx, cancel := s.call()
			err := s.client.RemoveFriend(ctx, id)
			cancel()
			s.afterFriendAction(err, "")
		}()
	case launcher.MenuInvite:
		s.onInviteClick(id)
	case launcher.MenuMute:
		go s.relation("mute", id)
	case launcher.MenuUnmute:
		go s.relation("unmute", id)
	case launcher.MenuBlock:
		go s.relation("block", id)
	case launcher.MenuUnblock:
		go s.relation("unblock", id)
	case launcher.MenuReport:
		s.mu.Lock()
		s.reportOn, s.reportSeq, s.reportInput = true, seq, ""
		s.mu.Unlock()
		s.w.invalidate()
	}
}

func reportRects(width, height int) (box, input, send, cancel launcher.Rect) {
	box = launcher.Rect{L: (width - 560) / 2, T: 250, R: (width + 560) / 2, B: 250 + 200}
	input = launcher.Rect{L: box.L + 24, T: box.T + 76, R: box.R - 24, B: box.T + 120}
	send = launcher.Rect{L: box.R - 24 - 130, T: box.B - 62, R: box.R - 24, B: box.B - 18}
	cancel = launcher.Rect{L: send.L - 14 - 130, T: send.T, R: send.L - 14, B: send.B}
	return
}

func (s *socialUI) paintReport(cv canvas, width, height int) {
	box, input, send, cancel := reportRects(width, height)
	fillRoundEdge(cv, grect(launcher.Rect{L: box.L - 4, T: box.T - 4, R: box.R + 4, B: box.B + 4}), colBannerLine, colBannerLine, 22)
	fillRoundEdge(cv, grect(box), colBanner, colGold, 18)
	drawText(cv, s.text.ReportPrompt, rect{int32(box.L + 24), int32(box.T + 20), int32(box.R - 24), int32(box.T + 64)}, colCream, 17, fontSemibold, dtLeft|dtVCenter|dtEndEllipsis)
	drawInput(cv, brect(input), s.reportInput, "", true)
	drawButton(cv, brect(send), s.text.Send, true, true)
	drawButton(cv, brect(cancel), s.text.Cancel, false, true)
}

func (s *socialUI) clickReport(width, height, x, y int) {
	_, _, send, cancel := reportRects(width, height)
	switch {
	case send.Contains(x, y):
		s.sendReport()
	case cancel.Contains(x, y):
		s.mu.Lock()
		s.reportOn = false
		s.mu.Unlock()
		s.w.invalidate()
	}
}

func (s *socialUI) sendReport() {
	s.mu.Lock()
	reason, seq := strings.TrimSpace(s.reportInput), s.reportSeq
	if reason == "" {
		s.mu.Unlock()
		return
	}
	s.reportOn = false
	s.mu.Unlock()
	s.w.invalidate()
	go func() {
		ctx, cancel := s.call()
		err := s.client.ReportChat(ctx, seq, reason)
		cancel()
		if err != nil {
			s.setLine("Report: " + err.Error())
			return
		}
		s.toast(s.text.ReportSent)
	}()
}

// ---- friend actions ----

func (s *socialUI) toast(msg string) {
	s.mu.Lock()
	s.line = ""
	s.notice, s.noticeEnd = msg, time.Now().Add(8*time.Second)
	s.mu.Unlock()
	s.w.invalidateAll()
}

func (s *socialUI) afterFriendAction(err error, ok string) {
	if err != nil {
		s.setLine(launcher.FriendlyError(s.text, err))
	} else if ok != "" {
		s.toast(ok)
	}
	s.pollFriends()
	s.pollPlayers()
}

func (s *socialUI) pollFriends() {
	if s.client == nil {
		return
	}
	ctx, cancel := s.call()
	d, err := s.client.Friends(ctx)
	cancel()
	if err != nil {
		s.setLine("Friends: " + err.Error())
		return
	}
	s.mu.Lock()
	s.friends = d
	s.mu.Unlock()
	s.w.invalidate()
}

func (s *socialUI) addFriend(idOrNick string) {
	if s.client == nil {
		s.setLine(s.text.NeedKey)
		return
	}
	ctx, cancel := s.call()
	now, err := s.client.RequestFriend(ctx, idOrNick)
	cancel()
	msg := s.text.RequestSent
	if now {
		msg = fmt.Sprintf(s.text.FriendNow, idOrNick)
	}
	s.mu.Lock()
	s.friendMsg, s.friendErr = msg, err != nil
	if err != nil {
		s.friendMsg = launcher.FriendlyError(s.text, err)
	}
	s.mu.Unlock()
	s.afterFriendAction(err, msg)
}

func (s *socialUI) sendFriendInput() {
	s.mu.Lock()
	v := strings.TrimSpace(s.addInput)
	s.addInput = ""
	s.mu.Unlock()
	s.w.invalidate()
	if v != "" {
		go s.addFriend(v)
	}
}

func (s *socialUI) answerFriend(rq launcher.FriendRequest, accept bool) {
	ctx, cancel := s.call()
	err := s.client.AnswerFriend(ctx, rq.ID, accept)
	cancel()
	msg := ""
	if accept {
		msg = fmt.Sprintf(s.text.FriendNow, rq.FromName())
	}
	s.afterFriendAction(err, msg)
}

// answerFriendDialog answers the friend request toast (the first one queued).
func (s *socialUI) answerFriendDialog(accept bool) {
	s.mu.Lock()
	if len(s.friendReqs) == 0 {
		s.mu.Unlock()
		return
	}
	rq := s.friendReqs[0]
	s.friendReqs = s.friendReqs[1:]
	s.mu.Unlock()
	s.w.invalidateAll()
	go s.answerFriend(rq, accept)
}

func (s *socialUI) relation(action, id string) {
	ctx, cancel := s.call()
	err := s.client.SetRelation(ctx, action, id)
	cancel()
	if err == nil && (action == "mute" || action == "block") {
		s.chat.Remove(id)
	}
	if err == nil && (action == "unmute" || action == "unblock") {
		s.mu.Lock()
		s.chat = launcher.ChatLog{} // refetch the lines the server hid
		s.mu.Unlock()
	}
	s.afterFriendAction(err, "")
}

func (s *socialUI) setFriendsOnly(on bool) {
	ctx, cancel := s.call()
	err := s.client.SetFriendsOnly(ctx, on)
	cancel()
	if err == nil {
		s.mu.Lock()
		s.friends.Settings.FriendsOnly = on
		s.mu.Unlock()
		s.w.invalidate()
		return
	}
	s.setLine(err.Error())
}
