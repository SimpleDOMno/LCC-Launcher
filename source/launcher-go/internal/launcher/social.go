package launcher

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Social API client for docs/tech/launcher-social.md (T-993). Every call has a timeout and is meant to run off the UI thread.

const (
	ChatMaxChars     = 300
	NicknameMinChars = 3
	NicknameMaxChars = 20
)

type SocialClient struct {
	BaseURL   string
	FriendKey string
	TesterID  string
	HTTP      *http.Client
}

type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("server answered %d", e.Status)
}

type Player struct {
	TesterID    string `json:"tester_id"`
	Nickname    string `json:"nickname"`
	Status      string `json:"status"`
	GameVersion string `json:"game_version"`
	Platform    string `json:"platform"` // "windows" | "linux" | "" (older client); a label only, never a filter
}

// DisplayName is the nickname, or the tester id when none was chosen yet.
func (p Player) DisplayName() string {
	if p.Nickname != "" {
		return p.Nickname
	}
	return p.TesterID
}

type Invite struct {
	ID           string          `json:"id"`
	From         string          `json:"from"`
	FromNickname string          `json:"from_nickname"`
	Nickname     string          `json:"nickname"`
	Join         json.RawMessage `json:"join"`
	GameVersion  string          `json:"game_version"`
	Platform     string          `json:"platform"`
}

func (i Invite) FromName() string {
	switch {
	case i.FromNickname != "":
		return i.FromNickname
	case i.Nickname != "":
		return i.Nickname
	}
	return i.From
}

type ChatMessage struct {
	Seq      int64  `json:"seq"`
	TesterID string `json:"tester_id"`
	Nickname string `json:"nickname"`
	Text     string `json:"text"`
}

func (m ChatMessage) Name() string {
	if m.Nickname != "" {
		return m.Nickname
	}
	return m.TesterID
}

type ChatBatch struct {
	Messages   []ChatMessage `json:"messages"`
	ChatLogged bool          `json:"chat_logged"`
	Seq        int64         `json:"seq"`
}

type PresenceInfo struct {
	Nickname        string
	Status          string // idle | in_game | hosting
	GameVersion     string
	LauncherVersion string
	Session         *GameSession
}

type GameSession struct {
	Mode string          `json:"mode"`
	Join json.RawMessage `json:"join"`
}

func (c *SocialClient) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (c *SocialClient) do(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	u := strings.TrimRight(c.BaseURL, "/") + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return err
	}
	req.Header.Set("X-Friend-Key", c.FriendKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &e)
		msg := e.Error
		if msg == "" {
			msg = e.Message
		}
		return &APIError{Status: resp.StatusCode, Message: msg}
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

func (c *SocialClient) Presence(ctx context.Context, p PresenceInfo) error {
	body := map[string]any{"tester_id": c.TesterID, "nickname": p.Nickname, "status": p.Status,
		"game_version": p.GameVersion, "launcher_version": p.LauncherVersion, "platform": CurrentPlatform().Name}
	if p.Session != nil {
		body["session"] = p.Session
	}
	return c.do(ctx, "POST", "/friends/presence", nil, body, nil)
}

// Players returns online testers; the server answers a bare array or {"players":[...]}.
func (c *SocialClient) Players(ctx context.Context) ([]Player, error) {
	var raw json.RawMessage
	if err := c.do(ctx, "GET", "/friends/presence", url.Values{"tester_id": {c.TesterID}}, nil, &raw); err != nil {
		return nil, err
	}
	var list []Player
	if err := decodeList(raw, "players", &list); err != nil {
		return nil, err
	}
	return list, nil
}

func decodeList(raw json.RawMessage, key string, out any) error {
	if key == "players" { // the server wraps the online list as {"testers":[...]}
		var probe map[string]json.RawMessage
		if json.Unmarshal(bytes.TrimSpace(raw), &probe) == nil {
			if inner, ok := probe["testers"]; ok {
				return json.Unmarshal(inner, out)
			}
		}
	}
	trim := bytes.TrimSpace(raw)
	if len(trim) == 0 || string(trim) == "null" {
		return nil
	}
	if trim[0] == '[' {
		return json.Unmarshal(trim, out)
	}
	var wrapper map[string]json.RawMessage
	if err := json.Unmarshal(trim, &wrapper); err != nil {
		return err
	}
	if inner, ok := wrapper[key]; ok {
		return json.Unmarshal(inner, out)
	}
	return nil
}

func (c *SocialClient) SetProfile(ctx context.Context, nickname string) error {
	return c.do(ctx, "POST", "/friends/profile", nil, map[string]any{"tester_id": c.TesterID, "nickname": nickname}, nil)
}

func (c *SocialClient) SendInvite(ctx context.Context, to string, join json.RawMessage) error {
	return c.do(ctx, "POST", "/friends/invite", nil, map[string]any{"from": c.TesterID, "to": to, "join": join}, nil)
}

// ClosedNotice tells a guest that the hosted game they had a slot or reservation in was closed (GET /friends/invites -> closed).
type ClosedNotice struct {
	Session      string `json:"session"`
	HostTesterID string `json:"host_tester_id"`
	Nickname     string `json:"nickname"`
}

func (c *SocialClient) Invites(ctx context.Context) ([]Invite, error) {
	list, _, err := c.InvitesAndClosed(ctx)
	return list, err
}

// InvitesAndClosed returns the pending invites and the closed-session notices; the server hands each notice out once,
// so a caller that polls must not drop them.
func (c *SocialClient) InvitesAndClosed(ctx context.Context) ([]Invite, []ClosedNotice, error) {
	var raw json.RawMessage
	if err := c.do(ctx, "GET", "/friends/invites", url.Values{"tester_id": {c.TesterID}}, nil, &raw); err != nil {
		return nil, nil, err
	}
	var list []Invite
	if err := decodeList(raw, "invites", &list); err != nil {
		return nil, nil, err
	}
	var closed []ClosedNotice
	if err := decodeList(raw, "closed", &closed); err != nil {
		return list, nil, err
	}
	return list, closed, nil
}

func (c *SocialClient) AnswerInvite(ctx context.Context, id string, accept bool) error {
	return c.do(ctx, "POST", "/friends/invite/answer", nil, map[string]any{"tester_id": c.TesterID, "id": id, "accept": accept}, nil)
}

func (c *SocialClient) SendChat(ctx context.Context, text string) error {
	return c.do(ctx, "POST", "/friends/chat", nil, map[string]any{"tester_id": c.TesterID, "text": text}, nil)
}

func (c *SocialClient) Chat(ctx context.Context, since int64) (ChatBatch, error) {
	var raw json.RawMessage
	var batch ChatBatch
	if err := c.do(ctx, "GET", "/friends/chat", url.Values{"since": {fmt.Sprint(since)}, "tester_id": {c.TesterID}}, nil, &raw); err != nil {
		return batch, err
	}
	trim := bytes.TrimSpace(raw)
	if len(trim) > 0 && trim[0] == '[' {
		return batch, json.Unmarshal(trim, &batch.Messages)
	}
	if len(trim) > 0 {
		err := json.Unmarshal(trim, &batch)
		return batch, err
	}
	return batch, nil
}

// ValidateNickname mirrors the server rules (3-20 chars; letters, digits, space, _ - .) so most mistakes are caught before sending.
func ValidateNickname(s string) (string, error) {
	n := strings.TrimSpace(s)
	count := len([]rune(n))
	if count < NicknameMinChars || count > NicknameMaxChars {
		return n, fmt.Errorf("Nickname must be %d-%d characters", NicknameMinChars, NicknameMaxChars)
	}
	for _, r := range n {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || r == '_' || r == '-' || r == '.') {
			return n, errors.New("Nickname may use letters, digits, space, _ - . only")
		}
	}
	return n, nil
}

// NicknameErrorText turns a profile error into the line shown under the edit box.
func NicknameErrorText(err error) string {
	var api *APIError
	if errors.As(err, &api) {
		if api.Message != "" {
			return api.Message
		}
		if api.Status == 409 {
			return "That nickname is already taken"
		}
	}
	return "Could not save: " + err.Error()
}

// PresenceLoop sends a heartbeat now and then every Interval until Stop.
type PresenceLoop struct {
	Interval time.Duration
	Send     func(ctx context.Context) error
	OnResult func(err error)
	stop     chan struct{}
	done     chan struct{}
	once     sync.Once
}

func (l *PresenceLoop) Start() {
	l.stop, l.done = make(chan struct{}), make(chan struct{})
	interval := l.Interval
	if interval <= 0 {
		interval = 20 * time.Second
	}
	go func() {
		defer close(l.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			ctx, cancel := context.WithCancel(context.Background())
			go func() {
				select {
				case <-l.stop:
					cancel()
				case <-ctx.Done():
				}
			}()
			err := l.Send(ctx)
			cancel()
			if l.OnResult != nil {
				l.OnResult(err)
			}
			select {
			case <-l.stop:
				return
			case <-ticker.C:
			}
		}
	}()
}

// Stop ends the loop and waits for it (an in-flight request is cancelled).
func (l *PresenceLoop) Stop() {
	if l.stop == nil {
		return
	}
	l.once.Do(func() { close(l.stop) })
	<-l.done
}

// InviteFlow decides what an Invite click does. Without a join spec it asks the caller to start the game in host mode first.
type InviteFlow struct {
	mu      sync.Mutex
	join    json.RawMessage // current local join spec, empty until the game reports one
	pending string          // tester id waiting for the host spec
	hosting bool            // we already asked the game to host
	world   json.RawMessage // T-1305: the server world the game joined (invites carry it; the game writes no join spec as a client)
}

// SetWorld remembers the server world the launcher started the game into, so Invite sends it at once (T-1305).
func (f *InviteFlow) SetWorld(spec json.RawMessage) {
	f.mu.Lock()
	f.world = spec
	f.mu.Unlock()
}

type InviteAction int

const (
	InviteNothing InviteAction = iota
	InviteSendNow
	InviteStartHost
	InviteWaiting
)

// Request is called when Invite is clicked for target.
func (f *InviteFlow) Request(target string) (InviteAction, json.RawMessage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.join) > 0 {
		return InviteSendNow, f.join
	}
	if len(f.world) > 0 {
		return InviteSendNow, f.world
	}
	f.pending = target
	if f.hosting {
		return InviteWaiting, nil
	}
	f.hosting = true
	return InviteStartHost, nil
}

// OnGameStatus is called whenever the game status file is read. It returns the target to invite once a spec appears.
func (f *InviteFlow) OnGameStatus(st GameStatus) (string, json.RawMessage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(st.Join) == 0 || string(st.Join) == "null" {
		f.join = nil
		return "", nil
	}
	f.join = st.Join
	if f.pending != "" {
		t := f.pending
		f.pending = ""
		return t, f.join
	}
	return "", nil
}

// GameExited resets the flow (the spec is stale once the game is gone).
func (f *InviteFlow) GameExited() {
	f.mu.Lock()
	f.join, f.pending, f.hosting, f.world = nil, "", false, nil
	f.mu.Unlock()
}

// GameStatus is user://launcher_status.json written by the game: {"status":"idle|in_game|hosting","join":{...}}.
type GameStatus struct {
	Status string          `json:"status"`
	Join   json.RawMessage `json:"join"`
	Bots   int             `json:"bots"` // T-1324: bots hired into the free slots of the world this PC hosts (online)
}

// GameStatusPath is the Godot user:// location of the status file for the project "Hex & Haggle".
func GameStatusPath() string {
	if runtime.GOOS == "linux" {
		return filepath.Join(XDGDataHome(), "godot", "app_userdata", "Hex & Haggle", "launcher_status.json")
	}
	base := os.Getenv("APPDATA")
	if base == "" {
		base, _ = os.UserConfigDir()
	}
	return filepath.Join(base, "Godot", "app_userdata", "Hex & Haggle", "launcher_status.json")
}

func ReadGameStatus(path string) (GameStatus, error) {
	var st GameStatus
	data, err := os.ReadFile(path)
	if err != nil {
		return st, err
	}
	return st, json.Unmarshal(data, &st)
}

// ChatLog keeps the visible messages and the seq to poll with.
type ChatLog struct {
	mu       sync.Mutex
	Messages []ChatMessage
	Since    int64
	Logged   bool
}

const chatKeep = 200

// Merge adds new messages (older or repeated seq are ignored) and reports whether anything changed.
func (l *ChatLog) Merge(b ChatBatch) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	changed := false
	if b.ChatLogged != l.Logged {
		l.Logged, changed = b.ChatLogged, true
	}
	for _, m := range b.Messages {
		if m.Seq <= l.Since {
			continue
		}
		l.Messages = append(l.Messages, m)
		l.Since = m.Seq
		changed = true
	}
	if b.Seq > l.Since {
		l.Since = b.Seq
	}
	if len(l.Messages) > chatKeep {
		l.Messages = l.Messages[len(l.Messages)-chatKeep:]
	}
	return changed
}

func (l *ChatLog) Snapshot() ([]ChatMessage, bool, int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]ChatMessage(nil), l.Messages...), l.Logged, l.Since
}

// TrimChat limits a message to the server maximum (in characters).
func TrimChat(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > ChatMaxChars {
		r = r[:ChatMaxChars]
	}
	return string(r)
}

// ---- dedicated-server queue (owner addition, T-992 server side) ----

type SessionReply struct {
	Status   string          `json:"status"` // queued | ready | error
	Position int             `json:"position"`
	Session  json.RawMessage `json:"session"`
	// SessionID is the server-side session code (wait queue assignments); needed to take the slot of a hosted session,
	// whose Session is the host's join spec rather than {"type":"server"}.
	SessionID string `json:"session_id"`
}

// RequestSession asks for a dedicated-server slot; kind is "new" or "join" (join = spec of the session to join).
func (c *SocialClient) RequestSession(ctx context.Context, kind string, join json.RawMessage) (SessionReply, error) {
	var r SessionReply
	body := map[string]any{"tester_id": c.TesterID, "kind": kind}
	if len(join) > 0 {
		body["join"] = join
	}
	err := c.do(ctx, "POST", "/friends/session/request", nil, body, &r)
	return r, err
}

func (c *SocialClient) SessionQueue(ctx context.Context) (SessionReply, error) {
	var r SessionReply
	err := c.do(ctx, "GET", "/friends/session/queue", url.Values{"tester_id": {c.TesterID}}, nil, &r)
	return r, err
}

// ClaimSession turns a "ready" slot into the session spec to pass to --join.
func (c *SocialClient) ClaimSession(ctx context.Context) (SessionReply, error) {
	var r SessionReply
	err := c.do(ctx, "POST", "/friends/session/claim", nil, map[string]any{"tester_id": c.TesterID}, &r)
	return r, err
}

func (c *SocialClient) CancelSession(ctx context.Context) error {
	return c.do(ctx, "POST", "/friends/session/cancel", nil, map[string]any{"tester_id": c.TesterID}, nil)
}

// QueueState is what the UI shows for the queue.
type QueueState struct {
	Active   bool
	Position int
}

// QueueRunner drives request -> poll every Interval -> claim -> Launch(spec). Cancel leaves the queue.
type QueueRunner struct {
	Wait     bool // true: the "wait for my turn" queue (/friends/queue/*) instead of the session request
	Client   *SocialClient
	Interval time.Duration
	OnState  func(QueueState)
	Launch   func(spec json.RawMessage) // called once when the slot was claimed
	OnError  func(error)
	mu       sync.Mutex
	cancel   context.CancelFunc
	done     chan struct{}
}

func (q *QueueRunner) Active() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.cancel != nil
}

// Start runs in the background; returns false when a queue run is already active.
func (q *QueueRunner) Start(kind string, join json.RawMessage) bool {
	return q.start(false, kind, join)
}

// StartWait joins the wait queue for the next free player slot in any session.
func (q *QueueRunner) StartWait() bool { return q.start(true, "", nil) }

func (q *QueueRunner) start(wait bool, kind string, join json.RawMessage) bool {
	q.mu.Lock()
	if q.cancel != nil {
		q.mu.Unlock()
		return false
	}
	q.Wait = wait
	ctx, cancel := context.WithCancel(context.Background())
	q.cancel, q.done = cancel, make(chan struct{})
	done := q.done
	q.mu.Unlock()
	go func() {
		defer close(done)
		q.run(ctx, kind, join)
		q.mu.Lock()
		q.cancel = nil
		q.mu.Unlock()
		if q.OnState != nil {
			q.OnState(QueueState{})
		}
	}()
	return true
}

func (q *QueueRunner) run(ctx context.Context, kind string, join json.RawMessage) {
	interval := q.Interval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	fail := func(err error) {
		if q.OnError != nil && ctx.Err() == nil {
			q.OnError(err)
		}
	}
	q.mu.Lock()
	wait := q.Wait
	q.mu.Unlock()
	var r SessionReply
	var err error
	if wait {
		r, err = q.Client.JoinWaitQueue(ctx)
	} else {
		r, err = q.Client.RequestSession(ctx, kind, join)
	}
	for {
		if err != nil {
			fail(err)
			return
		}
		switch r.Status {
		case "started": // session/request answered with a ready session at once
			if q.Launch != nil {
				q.Launch(r.Session)
			}
			return
		case "none":
			fail(errors.New("the server removed you from the queue"))
			return
		case "ready":
			if wait {
				// An assigned slot is reserved for 60 s: take it now, then start the game.
				var spec struct {
					Session string `json:"session"`
				}
				_ = json.Unmarshal(r.Session, &spec)
				if r.SessionID != "" {
					spec.Session = r.SessionID
				}
				if spec.Session != "" {
					if jerr := q.Client.JoinSession(ctx, spec.Session); jerr != nil {
						fail(jerr)
						return
					}
				}
				if q.Launch != nil {
					q.Launch(r.Session)
				}
				return
			}
			c, cerr := q.Client.ClaimSession(ctx)
			if cerr != nil {
				fail(cerr)
				return
			}
			spec := c.Session
			if len(spec) == 0 {
				spec = r.Session
			}
			if q.Launch != nil {
				q.Launch(spec)
			}
			return
		case "queued":
			if q.OnState != nil {
				q.OnState(QueueState{Active: true, Position: r.Position})
			}
		default:
			fail(fmt.Errorf("server answered %q", r.Status))
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
		if wait {
			r, err = q.Client.WaitStatus(ctx)
		} else {
			r, err = q.Client.SessionQueue(ctx)
		}
	}
}

// Cancel leaves the queue (tells the server) and waits for the runner to stop.
func (q *QueueRunner) Cancel() {
	q.mu.Lock()
	cancel, done, wait := q.cancel, q.done, q.Wait
	q.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
	ctx, c := context.WithTimeout(context.Background(), 10*time.Second)
	defer c()
	if wait {
		_ = q.Client.LeaveWait(ctx)
		return
	}
	_ = q.Client.CancelSession(ctx)
}

// JoinArgs is the game command line tail for joining a session: --join <json spec>.
func JoinArgs(spec json.RawMessage) []string { return []string{"--join", string(spec)} }

// HostArgs starts the game as a listen-server host; the game then writes launcher_status.json with its join spec.
func HostArgs() []string { return []string{"--host"} }

// HostArgsFor is HostArgs for an online co-op world of 2 or 4 players (T-1220).
func HostArgsFor(players int) []string {
	return []string{"--host", fmt.Sprintf("--players=%d", NormalizeCoopPlayers(players))}
}

// ---- sessions list and wait queue (T-995 server spec) ----

type SessionSlot struct {
	State           string `json:"state"` // taken | reserved | free
	Kind            string `json:"kind"`  // T-1324: player | bot | free ("" from servers older than T-1324); a bot slot's state is "free"
	TesterID        string `json:"tester_id"`
	Nickname        string `json:"nickname"`
	ReservedSeconds int    `json:"reserved_seconds"`
}

type SessionInfo struct {
	Kind         string          `json:"kind"` // "server" (dedicated) | "hosted" (listen server on a player's PC)
	Join         json.RawMessage `json:"join"` // hosted only: the host's join spec
	Session      string          `json:"session"`
	HostTesterID string          `json:"host_tester_id"`
	HostNickname string          `json:"host_nickname"`
	GameVersion  string          `json:"game_version"` // the host's game version, "" when unknown
	Platform     string          `json:"platform"`
	Slots        []SessionSlot   `json:"slots"`
}

func (i SessionInfo) HostName() string {
	if i.HostNickname != "" {
		return i.HostNickname
	}
	return i.HostTesterID
}

// IsBot is true for a slot a hired bot fills (T-1324): shown as a red BOT chip, joinable (a joining player takes it).
func (s SessionSlot) IsBot() bool { return s.Kind == "bot" }

// BotSlots counts the slots hired bots fill (each is also a free slot a player may take).
func (i SessionInfo) BotSlots() int {
	n := 0
	for _, sl := range i.Slots {
		if sl.IsBot() {
			n++
		}
	}
	return n
}

// FreeSlots counts the slots a new player could take.
func (i SessionInfo) FreeSlots() int {
	n := 0
	for _, sl := range i.Slots {
		if sl.State == "free" {
			n++
		}
	}
	return n
}

// JoinSpec is the --join spec for this session.
func (i SessionInfo) JoinSpec() json.RawMessage {
	if (i.Kind == "hosted" || i.Kind == "world") && len(i.Join) > 0 && string(i.Join) != "null" { // T-1305: a server world's spec has its endpoints
		return i.Join
	}
	b, _ := json.Marshal(map[string]string{"type": "server", "session": i.Session})
	return b
}

func (c *SocialClient) Sessions(ctx context.Context) ([]SessionInfo, error) {
	var raw json.RawMessage
	if err := c.do(ctx, "GET", "/friends/sessions", url.Values{"tester_id": {c.TesterID}}, nil, &raw); err != nil {
		return nil, err
	}
	var list []SessionInfo
	if err := decodeList(raw, "sessions", &list); err != nil {
		return nil, err
	}
	return list, nil
}

type waitReply struct {
	Position int             `json:"position"`
	Status   string          `json:"status"` // waiting | assigned
	Session  json.RawMessage `json:"session"`
	// SessionID: code of the assigned session (the Session spec of a hosted session carries no code).
	SessionID string `json:"session_id"`
}

func (w waitReply) reply() SessionReply {
	r := SessionReply{Position: w.Position, Status: "queued", SessionID: w.SessionID}
	if w.Status == "none" {
		r.Status = "none"
	}
	if w.Status == "assigned" {
		r.Status = "ready"
		var code string
		if json.Unmarshal(w.Session, &code) == nil && code != "" {
			r.Session, _ = json.Marshal(map[string]string{"type": "server", "session": code})
		} else {
			r.Session = w.Session
		}
	}
	return r
}

func (c *SocialClient) JoinWaitQueue(ctx context.Context) (SessionReply, error) {
	var w waitReply
	err := c.do(ctx, "POST", "/friends/queue/join", nil, map[string]any{"tester_id": c.TesterID}, &w)
	return w.reply(), err
}

func (c *SocialClient) WaitStatus(ctx context.Context) (SessionReply, error) {
	var w waitReply
	err := c.do(ctx, "GET", "/friends/queue", url.Values{"tester_id": {c.TesterID}}, nil, &w)
	return w.reply(), err
}

func (c *SocialClient) LeaveWait(ctx context.Context) error {
	return c.do(ctx, "POST", "/friends/queue/leave", nil, map[string]any{"tester_id": c.TesterID}, nil)
}

// JoinSession takes a free slot (or my own reservation) in a session; a 409 APIError means no free slot.
func (c *SocialClient) JoinSession(ctx context.Context, session string) error {
	return c.do(ctx, "POST", "/friends/session/join", nil, map[string]any{"tester_id": c.TesterID, "session": session}, nil)
}

// HostSession registers the listen server my game is hosting (join = the game's join spec from its status file), so that
// invites reserve slots in it and it shows in everybody's Sessions list. Calling it again refreshes the spec.
func (c *SocialClient) HostSession(ctx context.Context, join json.RawMessage) error {
	return c.HostSessionWithBots(ctx, join, 0)
}

// HostSessionWithBots registers (or refreshes) my listen server with the bots my game hired into its free slots (T-1324): the
// sessions list shows them as red BOT slots.
func (c *SocialClient) HostSessionWithBots(ctx context.Context, join json.RawMessage, bots int) error {
	if bots < 0 {
		bots = 0
	}
	return c.do(ctx, "POST", "/friends/session/host", nil, map[string]any{"tester_id": c.TesterID, "join": join, "platform": CurrentPlatform().Name, "bots": bots}, nil)
}

// LeaveSession frees my slot (404 when I have none).
func (c *SocialClient) LeaveSession(ctx context.Context) error {
	return c.do(ctx, "POST", "/friends/session/leave", nil, map[string]any{"tester_id": c.TesterID}, nil)
}

// IsConflict reports an HTTP 409 from the server (no free slot, nickname taken, already in a session).
func IsConflict(err error) bool {
	var api *APIError
	return errors.As(err, &api) && api.Status == 409
}
