package launcher

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
)

// Friends API client (T-1015, docs/tech/launcher-social.md "Friends"). Every call runs off the UI thread.

// Friend is one entry of GET /friends/friends -> friends.
type Friend struct {
	TesterID string `json:"tester_id"`
	Nickname string `json:"nickname"`
	Online   bool   `json:"online"`
	Status   string `json:"status"`
}

func (f Friend) DisplayName() string {
	if f.Nickname != "" {
		return f.Nickname
	}
	return f.TesterID
}

// FriendRequest is an incoming friend request (GET /friends/friends -> incoming, or invites -> friend_requests).
type FriendRequest struct {
	ID       string `json:"id"`
	From     string `json:"from"`
	Nickname string `json:"nickname"`
}

func (r FriendRequest) FromName() string {
	if r.Nickname != "" {
		return r.Nickname
	}
	return r.From
}

// Person is a muted or blocked tester.
type Person struct {
	TesterID string `json:"tester_id"`
	Nickname string `json:"nickname"`
}

func (p Person) DisplayName() string {
	if p.Nickname != "" {
		return p.Nickname
	}
	return p.TesterID
}

type FriendSettings struct {
	FriendsOnly bool `json:"friends_only"`
}

// FriendData is the answer of GET /friends/friends.
type FriendData struct {
	Friends  []Friend        `json:"friends"`
	Incoming []FriendRequest `json:"incoming"`
	Muted    []Person        `json:"muted"`
	Blocked  []Person        `json:"blocked"`
	Settings FriendSettings  `json:"settings"`
}

func (d FriendData) IsFriend(id string) bool {
	for _, f := range d.Friends {
		if f.TesterID == id {
			return true
		}
	}
	return false
}

func (d FriendData) IsMuted(id string) bool {
	for _, p := range d.Muted {
		if p.TesterID == id {
			return true
		}
	}
	return false
}

func (d FriendData) IsBlocked(id string) bool {
	for _, p := range d.Blocked {
		if p.TesterID == id {
			return true
		}
	}
	return false
}

func (c *SocialClient) Friends(ctx context.Context) (FriendData, error) {
	var d FriendData
	err := c.do(ctx, "GET", "/friends/friends", url.Values{"tester_id": {c.TesterID}}, nil, &d)
	return d, err
}

// RequestFriend sends a friend request by tester id (or, when the text is not an id, by nickname). The result is true
// when a pending mutual request turned into a friendship at once.
func (c *SocialClient) RequestFriend(ctx context.Context, idOrNickname string) (bool, error) {
	v := strings.TrimSpace(idOrNickname)
	body := map[string]any{"tester_id": c.TesterID}
	up := strings.ToUpper(v)
	if strings.HasPrefix(up, "HH-") || strings.HasPrefix(up, "T-") {
		body["to"] = v
	} else {
		body["to_nickname"] = v
	}
	var out struct {
		Friends bool `json:"friends"`
	}
	err := c.do(ctx, "POST", "/friends/friend/request", nil, body, &out)
	return out.Friends, err
}

func (c *SocialClient) AnswerFriend(ctx context.Context, id string, accept bool) error {
	return c.do(ctx, "POST", "/friends/friend/answer", nil, map[string]any{"tester_id": c.TesterID, "id": id, "accept": accept}, nil)
}

func (c *SocialClient) RemoveFriend(ctx context.Context, other string) error {
	return c.do(ctx, "POST", "/friends/friend/remove", nil, map[string]any{"tester_id": c.TesterID, "other": other}, nil)
}

// SetRelation calls /friends/mute, /unmute, /block or /unblock.
func (c *SocialClient) SetRelation(ctx context.Context, action, other string) error {
	return c.do(ctx, "POST", "/friends/"+action, nil, map[string]any{"tester_id": c.TesterID, "other": other}, nil)
}

func (c *SocialClient) SetFriendsOnly(ctx context.Context, on bool) error {
	return c.do(ctx, "POST", "/friends/settings", nil, map[string]any{"tester_id": c.TesterID, "friends_only": on}, nil)
}

func (c *SocialClient) ReportChat(ctx context.Context, seq int64, reason string) error {
	return c.do(ctx, "POST", "/friends/chat/report", nil, map[string]any{"tester_id": c.TesterID, "seq": seq, "reason": strings.TrimSpace(reason)}, nil)
}

// InvitesFull is the full GET /friends/invites answer including friend requests.
func (c *SocialClient) InvitesFull(ctx context.Context) ([]Invite, []ClosedNotice, []FriendRequest, error) {
	var raw json.RawMessage
	if err := c.do(ctx, "GET", "/friends/invites", url.Values{"tester_id": {c.TesterID}}, nil, &raw); err != nil {
		return nil, nil, nil, err
	}
	var list []Invite
	if err := decodeList(raw, "invites", &list); err != nil {
		return nil, nil, nil, err
	}
	var closed []ClosedNotice
	_ = decodeList(raw, "closed", &closed)
	var reqs []FriendRequest
	_ = decodeList(raw, "friend_requests", &reqs)
	return list, closed, reqs, nil
}

// FriendlyError turns a server refusal into the player-facing text.
func FriendlyError(t SocialText, err error) string {
	if e, ok := err.(*APIError); ok && e.Status == 403 && strings.EqualFold(e.Message, "friends only") {
		return t.FriendsOnlyRefused
	}
	return err.Error()
}

// Remove drops every kept message of a tester (after Mute/Block, so lines vanish at once).
func (l *ChatLog) Remove(testerID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.Messages[:0]
	for _, m := range l.Messages {
		if m.TesterID != testerID {
			kept = append(kept, m)
		}
	}
	l.Messages = kept
}

// ---- Invite panel list: Friends first, then Other testers online ----

type ItemKind int

const (
	ItemHeader ItemKind = iota
	ItemPlayer
)

const (
	HeaderH  = 30
	RowH     = 46
	ChipRowH = 26
	ChipH    = 28
)

// ListItem is one entry of the Invite panel: a section header or a player row. Top/Height are in list coordinates (scroll 0).
type ListItem struct {
	Kind        ItemKind
	Header      string
	Player      Player
	Friend      bool
	Online      bool
	Row         PlayerRow
	Top, Height int
}

// BuildInviteItems lists friends first (online first, offline kept and greyed), then the other online testers. Blocked
// testers and myself are left out. The status of an online friend comes from presence when it is there.
func BuildInviteItems(me string, players []Player, fr FriendData, sessions []SessionInfo, t SocialText) []ListItem {
	byID := map[string]Player{}
	for _, p := range players {
		byID[p.TesterID] = p
	}
	var items []ListItem
	add := func(it ListItem) {
		it.Top = 0
		if n := len(items); n > 0 {
			it.Top = items[n-1].Top + items[n-1].Height
		}
		switch {
		case it.Kind == ItemHeader:
			it.Height = HeaderH
		case it.Row.Session != nil:
			it.Height = RowH + ChipRowH
		default:
			it.Height = RowH
		}
		items = append(items, it)
	}
	friends := append([]Friend(nil), fr.Friends...)
	isOn := func(f Friend) bool { _, ok := byID[f.TesterID]; return ok || f.Online }
	sort.SliceStable(friends, func(i, j int) bool { return isOn(friends[i]) && !isOn(friends[j]) })
	if len(friends) > 0 {
		add(ListItem{Kind: ItemHeader, Header: t.FriendsHeader})
	}
	isFriend := map[string]bool{}
	for _, f := range friends {
		isFriend[f.TesterID] = true
		p, online := byID[f.TesterID]
		if !online {
			p = Player{TesterID: f.TesterID, Nickname: f.Nickname, Status: "offline"}
			if f.Online {
				online, p.Status = true, f.Status
			}
		}
		if p.Nickname == "" {
			p.Nickname = f.Nickname
		}
		it := ListItem{Kind: ItemPlayer, Player: p, Friend: true, Online: online}
		if online {
			it.Row = RowFor(p, sessions, me)
		}
		add(it)
	}
	var others []ListItem
	for _, p := range players {
		if p.TesterID == me || isFriend[p.TesterID] || fr.IsBlocked(p.TesterID) {
			continue
		}
		others = append(others, ListItem{Kind: ItemPlayer, Player: p, Online: true, Row: RowFor(p, sessions, me)})
	}
	if len(others) > 0 {
		add(ListItem{Kind: ItemHeader, Header: t.OthersHeader})
		for _, it := range others {
			add(it)
		}
	}
	return items
}

// ListHeight is the total height of the items.
func ListHeight(items []ListItem) int {
	if len(items) == 0 {
		return 0
	}
	last := items[len(items)-1]
	return last.Top + last.Height
}

// ---- name popup menu (chat names, Invite rows) ----

type MenuAction int

const (
	MenuAddFriend MenuAction = iota
	MenuRemoveFriend
	MenuInvite
	MenuMute
	MenuUnmute
	MenuBlock
	MenuUnblock
	MenuReport
	MenuViewBadges // T-1063: open the tester's badge dialog (the label is translated by the window)
)

type MenuItem struct {
	Action MenuAction
	Label  string
}

// NameMenu builds the popup for a tester. report is true for chat lines (a message to report); invite is false for
// offline friends.
func NameMenu(t SocialText, fr FriendData, id string, report, invite bool) []MenuItem {
	var m []MenuItem
	if fr.IsFriend(id) {
		m = append(m, MenuItem{MenuRemoveFriend, t.RemoveFriend})
	} else {
		m = append(m, MenuItem{MenuAddFriend, t.AddFriend})
	}
	if invite {
		m = append(m, MenuItem{MenuInvite, t.Invite})
	}
	blocked := fr.IsBlocked(id)
	switch {
	case blocked:
	case fr.IsMuted(id):
		m = append(m, MenuItem{MenuUnmute, t.Unmute})
	default:
		m = append(m, MenuItem{MenuMute, t.Mute})
	}
	if blocked {
		m = append(m, MenuItem{MenuUnblock, t.Unblock})
	} else {
		m = append(m, MenuItem{MenuBlock, t.Block})
	}
	if report {
		m = append(m, MenuItem{MenuReport, t.Report})
	}
	return m
}
