package launcher

import (
	"context"
	"strings"
	"testing"
)

func tt() SocialText { return SocialTextForLanguage("en") }

func sess(host string, states ...string) SessionInfo {
	si := SessionInfo{Session: "S-" + host, HostTesterID: host}
	for i, st := range states {
		sl := SessionSlot{State: st}
		if st != "free" {
			sl.TesterID = "X" + string(rune('0'+i))
		}
		si.Slots = append(si.Slots, sl)
	}
	if len(si.Slots) > 0 {
		si.Slots[0].TesterID = host
	}
	return si
}

func TestFriendRequestAcceptFlow(t *testing.T) {
	f, c := newFake(t)
	ctx := context.Background()
	if _, err := c.RequestFriend(ctx, "T-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RequestFriend(ctx, "Marta"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(f.RequestedTo, ",") != "T-2,nick:Marta" {
		t.Fatal(f.RequestedTo)
	}
	f.Incoming = []map[string]any{{"id": "r1", "from": "T-5", "nickname": "Zed"}}
	d, err := c.Friends(ctx)
	if err != nil || len(d.Incoming) != 1 || d.Incoming[0].FromName() != "Zed" {
		t.Fatalf("%v %+v", err, d)
	}
	if err := c.AnswerFriend(ctx, "r1", true); err != nil {
		t.Fatal(err)
	}
	d, _ = c.Friends(ctx)
	if !d.IsFriend("T-5") || len(d.Incoming) != 0 {
		t.Fatalf("%+v", d)
	}
	if err := c.RemoveFriend(ctx, "T-5"); err != nil {
		t.Fatal(err)
	}
	if d, _ = c.Friends(ctx); d.IsFriend("T-5") {
		t.Fatal("still friends")
	}
}

func TestAddFriendFromChatPopup(t *testing.T) {
	f, c := newFake(t)
	menu := NameMenu(tt(), FriendData{}, "T-7", true, true)
	var labels []string
	for _, m := range menu {
		labels = append(labels, m.Label)
	}
	if strings.Join(labels, "|") != "Add friend|Invite to play|Mute|Block|Report message" {
		t.Fatal(labels)
	}
	if menu[0].Action != MenuAddFriend {
		t.Fatal("first item must add the friend")
	}
	if _, err := c.RequestFriend(context.Background(), "T-7"); err != nil {
		t.Fatal(err)
	}
	if f.RequestedTo[0] != "T-7" {
		t.Fatal(f.RequestedTo)
	}
	fr := FriendData{Friends: []Friend{{TesterID: "T-7"}}, Muted: []Person{{TesterID: "T-8"}}, Blocked: []Person{{TesterID: "T-9"}}}
	if m := NameMenu(tt(), fr, "T-7", true, false); m[0].Action != MenuRemoveFriend || len(m) != 4 {
		t.Fatalf("%+v", m)
	}
	if m := NameMenu(tt(), fr, "T-8", true, true); m[2].Action != MenuUnmute {
		t.Fatalf("%+v", m)
	}
	if m := NameMenu(tt(), fr, "T-9", false, true); m[len(m)-1].Action != MenuUnblock {
		t.Fatalf("%+v", m)
	}
}

func TestInviteListFriendsFirstOfflineGreyed(t *testing.T) {
	players := []Player{{TesterID: "T-2", Nickname: "Other", Status: "idle"}, {TesterID: "T-3", Nickname: "Fran", Status: "hosting"},
		{TesterID: "T-4", Nickname: "Blocked", Status: "idle"}, {TesterID: "T-1", Nickname: "Me", Status: "idle"}}
	fr := FriendData{
		Friends: []Friend{{TesterID: "T-9", Nickname: "Away"}, {TesterID: "T-3", Nickname: "Fran", Online: true}},
		Blocked: []Person{{TesterID: "T-4"}},
	}
	items := BuildInviteItems("T-1", players, fr, nil, tt())
	var names []string
	for _, it := range items {
		if it.Kind == ItemHeader {
			names = append(names, "["+it.Header+"]")
		} else {
			names = append(names, it.Player.DisplayName())
		}
	}
	if got := strings.Join(names, ","); got != "[Friends],Fran,Away,[Other testers online],Other" {
		t.Fatal(got)
	}
	away := items[2]
	if away.Online || away.Player.Status != "offline" || !away.Friend {
		t.Fatalf("offline friend must be listed greyed: %+v", away)
	}
	for i := 1; i < len(items); i++ {
		if items[i].Top != items[i-1].Top+items[i-1].Height {
			t.Fatal("items must stack", i)
		}
	}
	if ListHeight(items) != items[len(items)-1].Top+RowH {
		t.Fatal(ListHeight(items))
	}
	if only := BuildInviteItems("T-1", players, FriendData{}, nil, tt()); only[0].Header != "Other testers online" {
		t.Fatal("no friends: no Friends header")
	}
}

func TestMuteHidesChatLines(t *testing.T) {
	f, c := newFake(t)
	ctx := context.Background()
	f.Seq = 3
	f.Chat = nil
	for i, who := range []string{"T-2", "T-3", "T-2"} {
		f.Chat = append(f.Chat, map[string]any{"seq": i + 1, "tester_id": who, "nickname": who, "text": "hi"})
	}
	if err := c.SetRelation(ctx, "mute", "T-2"); err != nil {
		t.Fatal(err)
	}
	b, err := c.Chat(ctx, 0)
	if err != nil || len(b.Messages) != 1 || b.Messages[0].TesterID != "T-3" {
		t.Fatalf("%v %+v", err, b)
	}
	var log ChatLog
	log.Merge(ChatBatch{Messages: []ChatMessage{{Seq: 1, TesterID: "T-2"}, {Seq: 2, TesterID: "T-3"}}})
	log.Remove("T-2")
	if m, _, _ := log.Snapshot(); len(m) != 1 || m[0].TesterID != "T-3" {
		t.Fatal(m)
	}
	if err := c.SetRelation(ctx, "unmute", "T-2"); err != nil {
		t.Fatal(err)
	}
	if b, _ = c.Chat(ctx, 0); len(b.Messages) != 3 {
		t.Fatal(len(b.Messages))
	}
}

func TestBlockHidesPlayerAndRefusesInvites(t *testing.T) {
	f, c := newFake(t)
	ctx := context.Background()
	f.Players = []map[string]any{{"tester_id": "T-2", "nickname": "Ann", "status": "idle"}}
	if err := c.SetRelation(ctx, "block", "T-2"); err != nil {
		t.Fatal(err)
	}
	d, _ := c.Friends(ctx)
	if !d.IsBlocked("T-2") || !d.IsMuted("T-2") == d.IsBlocked("T-2") && false {
		t.Fatal(d)
	}
	ps, _ := c.Players(ctx)
	items := BuildInviteItems("T-1", ps, d, nil, tt())
	if len(items) != 0 {
		t.Fatalf("blocked player must be hidden: %+v", items)
	}
	f.RefuseInvite = map[string]string{"T-2": "that tester does not accept this"}
	if err := c.SendInvite(ctx, "T-2", []byte(`{}`)); err == nil {
		t.Fatal("blocked invite must be refused")
	}
	if err := c.SetRelation(ctx, "unblock", "T-2"); err != nil {
		t.Fatal(err)
	}
	if d, _ = c.Friends(ctx); d.IsBlocked("T-2") {
		t.Fatal("still blocked")
	}
}

func TestFriendsOnlyRefusalMessageAndSetting(t *testing.T) {
	f, c := newFake(t)
	ctx := context.Background()
	f.RefuseInvite = map[string]string{"T-2": "friends only"}
	err := c.SendInvite(ctx, "T-2", []byte(`{}`))
	if err == nil || FriendlyError(tt(), err) != tt().FriendsOnlyRefused {
		t.Fatalf("%v", err)
	}
	if FriendlyError(tt(), &APIError{Status: 500, Message: "boom"}) != "boom" {
		t.Fatal("other errors pass through")
	}
	if err := c.SetFriendsOnly(ctx, true); err != nil {
		t.Fatal(err)
	}
	if d, _ := c.Friends(ctx); !d.Settings.FriendsOnly {
		t.Fatal("setting not saved")
	}
}

func TestReportCall(t *testing.T) {
	f, c := newFake(t)
	if err := c.ReportChat(context.Background(), 12, "  spam  "); err != nil {
		t.Fatal(err)
	}
	if len(f.Reports) != 1 || !strings.Contains(f.Reports[0], `"seq":12`) || !strings.Contains(f.Reports[0], `"reason":"spam"`) {
		t.Fatal(f.Reports)
	}
}

func TestInvitesFullCarriesFriendRequests(t *testing.T) {
	f, c := newFake(t)
	f.FreshReqs = []map[string]any{{"id": "r9", "from": "T-4", "nickname": "Quill"}}
	_, _, reqs, err := c.InvitesFull(context.Background())
	if err != nil || len(reqs) != 1 || reqs[0].FromName() != "Quill" {
		t.Fatalf("%v %+v", err, reqs)
	}
	_, _, reqs, _ = c.InvitesFull(context.Background())
	if len(reqs) != 0 {
		t.Fatal("handed out once")
	}
}

func TestChipActionMapping(t *testing.T) {
	si := sess("H", "taken", "reserved", "free", "taken")
	si.Slots[1].TesterID = "me"
	other := sess("H", "taken", "reserved", "free", "taken")
	cases := []struct {
		si   SessionInfo
		k    int
		want ChipAction
	}{{si, 0, ChipNone}, {si, 1, ChipYours}, {si, 2, ChipJoin}, {si, 3, ChipNone}, {other, 1, ChipNone}, {SessionInfo{}, 3, ChipJoin}}
	for _, c := range cases {
		if got := ChipActionFor(c.si, c.k, "me"); got != c.want {
			t.Errorf("chip %d = %v want %v", c.k, got, c.want)
		}
	}
}

func TestRowLinkFullIdleInviteAndHitTesting(t *testing.T) {
	me := "me"
	free := sess("A", "taken", "free", "taken", "taken")
	full := sess("B", "taken", "taken", "reserved", "taken")
	mine := sess("C", "taken", "reserved", "taken", "taken")
	mine.Slots[1].TesterID = me
	sessions := []SessionInfo{free, full, mine}
	rowOf := func(id string, friend bool) (ListItem, RowRects) {
		it := ListItem{Kind: ItemPlayer, Player: Player{TesterID: id}, Friend: friend, Online: true, Row: RowFor(Player{TesterID: id}, sessions, me)}
		return it, LayoutRow(40, 700, 100, it)
	}
	// free chip -> join; no top-right action button on session rows
	it, r := rowOf("A", true)
	if !r.Action.Empty() || !r.Link.Empty() {
		t.Fatalf("session row must have no action button/link: %+v", r)
	}
	c := r.Chips[1]
	if h := HitRow(r, it, me, (c.L+c.R)/2, (c.T+c.B)/2); h.Kind != HitChip || h.Chip != 1 {
		t.Fatalf("free chip: %+v", h)
	}
	taken := r.Chips[0]
	if h := HitRow(r, it, me, (taken.L+taken.R)/2, (taken.T+taken.B)/2); h.Kind == HitChip {
		t.Fatal("taken chip must not be clickable")
	}
	// full -> wait link at the end of the summary line, reserved-for-others chip inert
	it, r = rowOf("B", true)
	if r.Link.Empty() || r.Link.L < r.Summary.R || r.Link.T != r.Summary.T {
		t.Fatalf("link must follow the summary: %+v", r)
	}
	if h := HitRow(r, it, me, r.Link.L+5, r.Link.T+10); h.Kind != HitLink {
		t.Fatal(h)
	}
	if h := HitRow(r, it, me, (r.Chips[2].L+r.Chips[2].R)/2, r.Chips[2].T+5); h.Kind == HitChip {
		t.Fatal("reserved for somebody else must not be clickable")
	}
	// reserved for me -> clickable chip, no wait link
	it, r = rowOf("C", true)
	if !r.Link.Empty() || it.Row.Full() {
		t.Fatal("reserved for me is not full")
	}
	if h := HitRow(r, it, me, (r.Chips[1].L+r.Chips[1].R)/2, r.Chips[1].T+5); h.Kind != HitChip || h.Chip != 1 {
		t.Fatal(h)
	}
	// idle friend -> Invite button; idle stranger -> Invite plus Add friend
	it, r = rowOf("Z", true)
	if r.Action.Empty() || !r.Add.Empty() || r.HasChips {
		t.Fatalf("%+v", r)
	}
	if h := HitRow(r, it, me, r.Action.L+3, r.Action.T+3); h.Kind != HitAction {
		t.Fatal(h)
	}
	it, r = rowOf("Y", false)
	if r.Add.Empty() || r.Action.R > r.Add.L {
		t.Fatalf("add button beside the action: %+v", r)
	}
	if h := HitRow(r, it, me, r.Add.L+3, r.Add.T+3); h.Kind != HitAdd {
		t.Fatal(h)
	}
	if h := HitRow(r, it, me, r.Name.L+5, r.Name.T+5); h.Kind != HitName {
		t.Fatal(h)
	}
	// offline friend: nothing but the name
	off := ListItem{Kind: ItemPlayer, Player: Player{TesterID: "O"}, Friend: true}
	if r = LayoutRow(40, 700, 100, off); !r.Action.Empty() || !r.Add.Empty() {
		t.Fatal("offline friend has no actions")
	}
}

func TestSessionsPanelChipHits(t *testing.T) {
	si := sess("A", "taken", "taken", "taken", "taken")
	r := LayoutSession(40, 700, 200, si, "me")
	if r.Link.Empty() {
		t.Fatal("full session shows the wait link")
	}
	if h := HitSession(r, si, "me", r.Link.L+4, r.Link.T+4); h.Kind != HitLink {
		t.Fatal(h)
	}
	open := sess("B", "taken", "free", "free", "taken")
	r = LayoutSession(40, 700, 200, open, "me")
	if !r.Link.Empty() {
		t.Fatal("open session has no link")
	}
	if h := HitSession(r, open, "me", r.Chips[2].L+4, r.Chips[2].T+4); h.Kind != HitChip || h.Chip != 2 {
		t.Fatal(h)
	}
	for _, c := range r.Chips {
		if c.W() < 120 {
			t.Fatalf("chip too narrow for 'Join free slot': %d", c.W())
		}
	}
}

func TestScrollerClampAndReach(t *testing.T) {
	var s Scroller
	view := 300
	s.Clamp(900, view)
	if s.Offset != 0 {
		t.Fatal(s.Offset)
	}
	s.Wheel(-120, 900, view)
	if s.Offset != WheelStep {
		t.Fatal(s.Offset)
	}
	s.Wheel(120*100, 900, view)
	if s.Offset != 0 {
		t.Fatalf("wheel up clamps at top: %d", s.Offset)
	}
	s.Wheel(-120*100, 900, view)
	if s.Offset != 600 {
		t.Fatalf("wheel down clamps at bottom: %d", s.Offset)
	}
	s.Clamp(500, view) // content shrank
	if s.Offset != 200 {
		t.Fatal(s.Offset)
	}
	s.Clamp(100, view)
	if s.Offset != 0 {
		t.Fatal("everything fits")
	}
	// rows below the fold become reachable: 6 rows of 72 in a 200px view
	items := make([]ListItem, 0)
	for i := 0; i < 6; i++ {
		items = append(items, ListItem{Kind: ItemPlayer, Top: i * 72, Height: 72})
	}
	content := ListHeight(items)
	last := items[5]
	if last.Top+last.Height <= 200 {
		t.Fatal("test setup: last row should be below the fold")
	}
	s = Scroller{}
	for i := 0; i < 20 && s.Offset < s.Max(content, 200); i++ {
		s.Wheel(-120, content, 200)
	}
	if last.Top+last.Height-s.Offset > 200 || last.Top-s.Offset < 0 {
		t.Fatalf("last row not visible at offset %d", s.Offset)
	}
}

func TestScrollbarThumbAndJump(t *testing.T) {
	view := Rect{40, 100, 700, 400}
	var s Scroller
	if _, ok := s.Thumb(view, 250); ok {
		t.Fatal("no thumb when content fits")
	}
	th, ok := s.Thumb(view, 900)
	if !ok || th.T != view.T || th.H() < 24 || th.B > view.B {
		t.Fatalf("%+v", th)
	}
	s.Offset = s.Max(900, 300)
	if th, _ = s.Thumb(view, 900); th.B != view.B {
		t.Fatalf("thumb must reach the bottom: %+v", th)
	}
	s.JumpTo(view, view.T+150, 900)
	if s.Offset <= 0 || s.Offset >= 600 {
		t.Fatalf("half way: %d", s.Offset)
	}
	s.JumpTo(view, view.B+500, 900)
	if s.Offset != 600 {
		t.Fatal(s.Offset)
	}
	var f Scroller
	f.Follow = true
	f.Clamp(900, 300)
	if f.Offset != 600 {
		t.Fatal("follow sticks to the end")
	}
	f.Wheel(120, 900, 300)
	if f.Follow {
		t.Fatal("wheel up leaves follow mode")
	}
}

func TestMenuStaysInsideBounds(t *testing.T) {
	b := Rect{0, 0, 800, 500}
	rs := MenuRects(790, 490, 5, b)
	for _, r := range rs {
		if r.R > b.R || r.B > b.B || r.L < 0 {
			t.Fatalf("%+v", r)
		}
	}
	if len(rs) != 5 || rs[1].T != rs[0].B {
		t.Fatal(rs)
	}
}

func TestProfileLayoutScrollsAndHitsRequests(t *testing.T) {
	view := Rect{40, 262, 900, 520}
	p := LayoutProfile(view, 0, 2, 1, 1)
	if len(p.ReqRows) != 2 || len(p.MutedRows) != 1 || len(p.BlockedRows) != 1 || p.Content <= view.H() {
		t.Fatalf("content %d", p.Content)
	}
	if p.ReqRows[0].Accept.R >= p.ReqRows[0].Decline.L {
		t.Fatal("accept/decline overlap")
	}
	q := LayoutProfile(view, 100, 2, 1, 1)
	if q.AddInput.T != p.AddInput.T-100 || q.Content != p.Content {
		t.Fatal("scroll shifts rows without changing content height")
	}
	if e := LayoutProfile(view, 0, 0, 0, 0); e.NoRequests.Empty() || e.NoMuted.Empty() || e.NoBlocked.Empty() {
		t.Fatal("empty hints")
	}
}

func TestChipLookReservedForMeVersusOther(t *testing.T) {
	si := sess("H", "taken", "reserved", "reserved", "free")
	si.Slots[1].TesterID, si.Slots[1].Nickname, si.Slots[1].ReservedSeconds = "me", "Me", 120
	si.Slots[2].TesterID, si.Slots[2].Nickname, si.Slots[2].ReservedSeconds = "kira", "Kira", 95
	st, label := ChipLook(tt(), si, 1, "me")
	if st != StyleYours || label != "Your slot - join" {
		t.Fatal(st, label)
	}
	st, label = ChipLook(tt(), si, 2, "me")
	if st != StyleReserved || label != "Slot reserved" || ChipActionFor(si, 2, "me") != ChipNone {
		t.Fatalf("other's reservation must be inert grey text: %v %q", st, label)
	}
	if strings.Contains(label, "Kira") || strings.ContainsAny(label, "0123456789") {
		t.Fatal("no nickname or countdown")
	}
	// an uninvited viewer sees grey text on both reserved chips
	for _, k := range []int{1, 2} {
		if st, label = ChipLook(tt(), si, k, "stranger"); st != StyleReserved || label != "Slot reserved" {
			t.Fatal(k, st, label)
		}
	}
	if st, _ = ChipLook(tt(), si, 3, "me"); st != StyleFree {
		t.Fatal(st)
	}
	if st, label = ChipLook(tt(), si, 0, "me"); st != StyleTaken || label == "" {
		t.Fatal(st, label)
	}
}

// T-1070: name, then the platform chip, then the id and status, then the buttons: nothing overlaps at the launcher's width
// and the status column is wide enough for "online" and its translations.
func TestRowColumnsDoNotOverlap(t *testing.T) {
	for _, right := range []int{814, 880} {
		it := ListItem{Kind: ItemPlayer, Online: true, Height: RowH}
		r := LayoutRow(40, right, 100, it)
		if !(r.Name.R <= r.Tag.L && r.Tag.R <= r.Summary.L && r.Summary.R <= r.Status.L && r.Status.R <= r.Action.L) {
			t.Errorf("right %d: columns overlap: %+v", right, r)
		}
		if r.Tag.W() != PlatformTagW || r.Status.W() < 100 {
			t.Errorf("right %d: tag %d status %d wide", right, r.Tag.W(), r.Status.W())
		}
	}
	s := LayoutSession(40, 700, 200, SessionInfo{}, "me")
	if s.Name.R > s.Tag.L || s.Tag.R > s.Summary.L {
		t.Errorf("session row overlaps: %+v", s)
	}
}
