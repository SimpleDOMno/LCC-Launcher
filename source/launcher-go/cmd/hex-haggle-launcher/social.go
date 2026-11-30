package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"hexhagglelauncher/internal/launcher"
)

// Social UI (T-993): profile, players, chat, invite dialog and server-queue strip. Everything is drawn inside the
// existing double-buffered WM_PAINT; network work runs on goroutines and only requests a throttled repaint.

const (
	viewNone      = ""
	viewProfile   = "profile"
	viewPlayers   = "invite" // the Invite panel (online testers)
	viewSessions  = "sessions"
	viewQueue     = "queue"
	railW         = 72
	viewChat      = "chat"
	iconSize      = 44
	iconGap       = 10
	rowHeight     = 46
	panelSideGap  = 40
	queueStripTop = 200
)

type socialUI struct {
	w  *launcherWindow
	mu sync.RWMutex

	text     launcher.SocialText
	client   *launcher.SocialClient
	presence *launcher.PresenceLoop
	stopPoll chan struct{}
	kick     chan struct{}

	view          string
	nickInput     string
	nickMsg       string
	nickErr       bool
	chatInput     string
	chat          launcher.ChatLog
	players       []launcher.Player
	notice        string // closed-game notice, kept for 40 s (the presence heartbeat clears line)
	noticeEnd     time.Time
	invited       map[string]string // tester id -> button text while a request is in flight or done
	invites       []launcher.Invite
	seenInv       map[string]bool
	line          string // status line shown at the bottom (errors)
	queue         launcher.QueueRunner
	queuePos      int
	queueOn       bool
	flow          launcher.InviteFlow
	started       bool
	sessions      []launcher.SessionInfo
	sessionsAt    time.Time
	inSession     bool
	hostedSpec    string // join spec registered with session/host for the running listen server
	hostedBots    int    // T-1324: the bot count registered with it
	queueWait     bool
	worldStarting bool // T-1305: a server-world request is running (world.go)

	// friends (T-1015)
	friends                                      launcher.FriendData
	friendReqs                                   []launcher.FriendRequest // incoming friend requests shown as a dialog, oldest first
	seenReq                                      map[string]bool
	invScroll, sesScroll, chatScroll, profScroll launcher.Scroller
	hx, hy                                       int // mouse position in panel coordinates (hover highlight)
	menuOpen                                     bool
	menuItems                                    []launcher.MenuItem
	menuID, menuName                             string
	menuSeq                                      int64
	menuAt                                       [2]int
	reportOn                                     bool
	reportSeq                                    int64
	reportInput                                  string
	profFocus                                    int // 0 nickname field, 1 add-friend field
	addInput                                     string
	friendMsg                                    string
	friendErr                                    bool
	fb                                           friendBadges // a friend's badge dialog (T-1063)
}

func newSocialUI(w *launcherWindow) *socialUI {
	return &socialUI{w: w, text: launcher.SocialTextForLanguage("en"), invited: map[string]string{}, seenInv: map[string]bool{},
		kick: make(chan struct{}, 1), nickInput: w.config.Nickname,
		seenReq: map[string]bool{}, chatScroll: launcher.Scroller{Follow: true}, hx: -1, hy: -1}
}

// start creates the API client and starts presence and polling; safe to call again (does nothing once running).
func (s *socialUI) start() {
	w := s.w
	s.mu.Lock()
	if s.started || w.config.FriendKey == "" || w.config.TesterID == "" {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.client = &launcher.SocialClient{BaseURL: w.config.BaseURL, FriendKey: w.config.FriendKey, TesterID: w.config.TesterID}
	s.queue = launcher.QueueRunner{Client: s.client, Interval: 5 * time.Second,
		OnState: func(st launcher.QueueState) {
			s.mu.Lock()
			s.queueOn, s.queuePos = st.Active, st.Position
			s.mu.Unlock()
			w.invalidateAll()
		},
		Launch:  s.sessionReady,
		OnError: func(err error) { s.setLine("Server queue: " + err.Error()) },
	}
	s.stopPoll = make(chan struct{})
	s.presence = &launcher.PresenceLoop{Interval: 20 * time.Second, Send: s.sendPresence,
		OnResult: func(err error) {
			if err != nil {
				s.setLine("Presence: " + err.Error())
			}
		}}
	s.mu.Unlock()
	s.presence.Start()
	go s.pollLoop()
}

func (s *socialUI) shutdown() {
	s.mu.Lock()
	started, stop := s.started, s.stopPoll
	s.mu.Unlock()
	if !started {
		return
	}
	close(stop)
	s.presence.Stop()
	s.queue.Cancel()
}

func (s *socialUI) setLine(v string) {
	s.mu.Lock()
	changed := s.line != v
	s.line = v
	s.mu.Unlock()
	if changed {
		s.w.invalidate()
	}
}

func (s *socialUI) sendPresence(ctx context.Context) error {
	w := s.w
	w.mu.RLock()
	playing, root := w.playing, w.installRoot
	w.mu.RUnlock()
	status := "idle"
	info := launcher.PresenceInfo{LauncherVersion: LauncherVersion}
	if playing {
		status = "in_game"
		if st, err := launcher.ReadGameStatus(launcher.GameStatusPath()); err == nil {
			if st.Status == "hosting" {
				status = "hosting"
			}
			if len(st.Join) > 0 && string(st.Join) != "null" {
				info.Session = &launcher.GameSession{Mode: st.Status, Join: st.Join}
			}
		}
	}
	info.Status = status
	if v, ok := launcher.InstalledVersion(root); ok {
		info.GameVersion = v
	}
	s.mu.RLock()
	info.Nickname = s.w.config.Nickname
	client := s.client
	s.mu.RUnlock()
	err := client.Presence(ctx, info)
	if err == nil {
		s.setLine("")
	}
	return err
}

func (s *socialUI) pollLoop() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var n int
	var busy [6]int32
	var bmu sync.Mutex
	once := func(i int, f func()) {
		bmu.Lock()
		if busy[i] != 0 {
			bmu.Unlock()
			return
		}
		busy[i] = 1
		bmu.Unlock()
		go func() {
			f()
			bmu.Lock()
			busy[i] = 0
			bmu.Unlock()
		}()
	}
	for {
		select {
		case <-s.stopPoll:
			return
		case <-s.kick:
			n = 0
		case <-tick.C:
			n++
		}
		s.mu.RLock()
		view := s.view
		s.mu.RUnlock()
		if n%5 == 0 {
			once(0, s.pollInvites)
		}
		if view == viewPlayers && n%10 == 0 {
			once(1, s.pollPlayers)
		}
		if view == viewChat && n%3 == 0 {
			once(2, s.pollChat)
		}
		if (view == viewPlayers || view == viewChat || view == viewProfile) && n%5 == 0 {
			once(5, s.pollFriends)
		}
		if n%2 == 0 {
			once(3, s.pollGameStatus)
		}
		if view == viewSessions || view == viewPlayers {
			s.w.invalidate() // reservation countdowns tick every second
		}
		if (view == viewSessions || view == viewQueue || view == viewPlayers) && n%5 == 0 {
			once(4, s.pollSessions)
		}
	}
}

func (s *socialUI) call() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 12*time.Second)
}

func (s *socialUI) pollInvites() {
	ctx, cancel := s.call()
	defer cancel()
	list, closed, reqs, err := s.client.InvitesFull(ctx)
	if err != nil {
		s.setLine("Invites: " + err.Error())
		return
	}
	for _, n := range closed {
		name := n.Nickname
		if name == "" {
			name = n.HostTesterID
		}
		s.mu.Lock()
		s.notice, s.noticeEnd = name+" closed their game", time.Now().Add(40*time.Second)
		s.mu.Unlock()
		s.w.invalidateAll()
	}
	if len(closed) > 0 {
		// A host closed: refresh the Sessions/Invite panels now so nobody keeps showing "hosting".
		s.pollSessions()
		s.pollPlayers()
	}
	s.mu.Lock()
	for _, inv := range list {
		if !s.seenInv[inv.ID] {
			s.seenInv[inv.ID] = true
			s.invites = append(s.invites, inv)
		}
	}
	for _, rq := range reqs {
		if !s.seenReq[rq.ID] {
			s.seenReq[rq.ID] = true
			s.friendReqs = append(s.friendReqs, rq)
		}
	}
	s.mu.Unlock()
	if len(reqs) > 0 {
		s.pollFriends()
	}
	if len(list) > 0 || len(reqs) > 0 {
		s.w.invalidateAll()
	}
}

func (s *socialUI) pollPlayers() {
	ctx, cancel := s.call()
	defer cancel()
	list, err := s.client.Players(ctx)
	if err != nil {
		s.setLine("Players: " + err.Error())
		return
	}
	var others []launcher.Player
	for _, pl := range list {
		if pl.TesterID != s.client.TesterID {
			others = append(others, pl)
		}
	}
	s.mu.Lock()
	s.players = others
	s.mu.Unlock()
	s.w.invalidate()
}

func (s *socialUI) pollSessions() {
	ctx, cancel := s.call()
	defer cancel()
	list, err := s.client.Sessions(ctx)
	if err != nil {
		s.setLine("Sessions: " + err.Error())
		return
	}
	s.mu.Lock()
	s.sessions, s.sessionsAt = list, time.Now()
	s.mu.Unlock()
	s.w.invalidate()
}

// startWait puts me in the queue for the next free player slot in any session.
func (s *socialUI) startWait() {
	if s.blockedByTutorial() {
		return
	}
	if s.client == nil {
		s.setLine(s.text.NeedKey)
		return
	}
	s.mu.Lock()
	s.queueWait = true
	s.mu.Unlock()
	if !s.queue.StartWait() {
		return
	}
	s.w.invalidateAll()
}

func (s *socialUI) pollChat() {
	ctx, cancel := s.call()
	defer cancel()
	_, _, since := s.chat.Snapshot()
	batch, err := s.client.Chat(ctx, since)
	if err != nil {
		s.setLine("Chat: " + err.Error())
		return
	}
	if s.chat.Merge(batch) {
		s.w.invalidate()
	}
}

func (s *socialUI) pollGameStatus() {
	s.w.mu.RLock()
	playing := s.w.playing
	s.w.mu.RUnlock()
	if !playing {
		return
	}
	st, err := launcher.ReadGameStatus(launcher.GameStatusPath())
	if err != nil {
		return
	}
	s.registerHosted(st)
	to, join := s.flow.OnGameStatus(st)
	if to != "" {
		s.sendInviteNow(to, join)
	}
}

// registerHosted tells the friends server about my listen server once the game reports "hosting" with a join spec, so the
// following invites reserve slots (registered before the invite is sent).
func (s *socialUI) registerHosted(st launcher.GameStatus) {
	if s.client == nil || st.Status != "hosting" || len(st.Join) == 0 || string(st.Join) == "null" {
		return
	}
	spec := string(st.Join)
	s.mu.Lock()
	same := s.hostedSpec == spec && s.hostedBots == st.Bots // T-1324: a hire or a dismissal refreshes the BOT slots
	s.mu.Unlock()
	if same {
		return
	}
	ctx, cancel := s.call()
	defer cancel()
	if err := s.client.HostSessionWithBots(ctx, st.Join, st.Bots); err != nil {
		s.setLine("Host session: " + err.Error())
		return
	}
	s.mu.Lock()
	s.hostedSpec = spec
	s.hostedBots = st.Bots
	s.inSession = true
	s.mu.Unlock()
	s.pollSessions()
}

func (s *socialUI) sendInviteNow(to string, join json.RawMessage) {
	ctx, cancel := s.call()
	defer cancel()
	err := s.client.SendInvite(ctx, to, join)
	s.mu.Lock()
	if err != nil {
		delete(s.invited, to)
	} else {
		s.invited[to] = s.text.Invited
	}
	s.mu.Unlock()
	if err != nil {
		s.setLine("Invite: " + launcher.FriendlyError(s.text, err))
	}
	s.w.invalidate()
}

// gameExited resets the invite state when the local game ends: the host spec is stale and every friend can be invited again.
// Without this the Invite buttons stayed "Invited" (disabled) until the launcher was restarted (E2E-MP).
func (s *socialUI) gameExited() {
	s.flow.GameExited()
	s.mu.Lock()
	s.hostedSpec = ""
	s.hostedBots = 0
	s.invited = map[string]string{}
	s.mu.Unlock()
	s.w.invalidate()
}

// presenceNow sends one heartbeat immediately (the game just exited: status idle must not wait for the 20 s tick).
func (s *socialUI) presenceNow() {
	if s.client == nil {
		return
	}
	ctx, cancel := s.call()
	defer cancel()
	_ = s.sendPresence(ctx)
}

// inviteWorldPlayers is the size of the online world the Invite button starts when no game runs (owner 2026-11-29: 4 slots,
// the invited player joins it directly; while that world runs, nobody on either PC can start another game, T-1333).
const inviteWorldPlayers = 4

// invitePlay starts the game for the Invite button (tests record the arguments instead).
var invitePlay = func(w *launcherWindow, args ...string) bool { return w.play(args...) }

// gameOnThisPC: the game this launcher started is still running, or another game process runs on this PC (T-1333).
func (s *socialUI) gameOnThisPC() bool {
	s.w.mu.RLock()
	playing := s.w.playing
	s.w.mu.RUnlock()
	return playing || gameRunning()
}

// onInviteClick is the Invite button of one player row.
func (s *socialUI) onInviteClick(id string) {
	if s.blockedByTutorial() {
		return
	}
	action, join := s.flow.Request(id)
	switch action {
	case launcher.InviteSendNow:
		s.mu.Lock()
		s.invited[id] = s.text.Starting
		s.mu.Unlock()
		go s.sendInviteNow(id, join)
	case launcher.InviteStartHost:
		s.mu.Lock()
		s.invited[id] = s.text.Starting
		s.mu.Unlock()
		if !invitePlay(s.w, launcher.HostArgsFor(inviteWorldPlayers)...) {
			s.flow.GameExited()
			s.mu.Lock()
			delete(s.invited, id)
			s.mu.Unlock()
			s.setLine(s.text.CloseGame)
		}
	case launcher.InviteWaiting:
		s.mu.Lock()
		s.invited[id] = s.text.Starting
		s.mu.Unlock()
	}
	s.w.invalidate()
}

func (s *socialUI) answerInvite(accept bool) {
	s.mu.Lock()
	if len(s.invites) == 0 {
		s.mu.Unlock()
		return
	}
	inv := s.invites[0]
	s.invites = s.invites[1:]
	s.mu.Unlock()
	if accept && s.w.gate().Locked {
		accept = false // joining a friend needs the finished tutorial: decline and say why
		s.setLine(gateMessage(s.w.gate()))
	}
	if accept && s.versionBlocked(inv.GameVersion) {
		accept = false // never join a friend on another game version: decline and say why
	}
	if accept && s.gameOnThisPC() {
		accept = false // T-1333: one game per PC; joining would start a second instance (decline: the server frees the slot)
		s.setLine(s.text.CloseGame)
	}
	s.w.invalidateAll()
	go func() {
		ctx, cancel := s.call()
		err := s.client.AnswerInvite(ctx, inv.ID, accept)
		cancel()
		if err != nil {
			s.setLine("Invite answer: " + err.Error())
		}
	}()
	if !accept {
		return
	}
	if strings.Contains(string(inv.Join), `"server"`) {
		s.startSession("join", inv.Join)
		return
	}
	// A host invite: the server already took my reserved slot on Accept; leave it again when the game exits.
	s.mu.Lock()
	s.inSession = true
	s.mu.Unlock()
	go func() {
		if !s.w.play(launcher.JoinArgs(inv.Join)...) {
			s.setLine(s.text.CloseGame)
		}
	}()
}

// startSession requests a dedicated-server slot; when the server is full the queue strip appears and the game starts by itself.
func (s *socialUI) startSession(kind string, join json.RawMessage) {
	if s.blockedByTutorial() {
		return
	}
	if s.client == nil {
		s.setLine(s.text.NeedKey)
		return
	}
	s.mu.Lock()
	s.queueWait = false
	s.mu.Unlock()
	if !s.queue.Start(kind, join) {
		return
	}
	s.w.invalidateAll()
}

// versionBlocked refuses to join a friend whose game version differs from mine (same version on every platform is
// required; the platform itself never matters) and tells the player what to do. Unknown versions are allowed.
func (s *socialUI) versionBlocked(theirs string) bool {
	s.w.mu.RLock()
	root := s.w.installRoot
	s.w.mu.RUnlock()
	mine, _ := launcher.InstalledVersion(root)
	if msg := launcher.VersionMismatchTr(uiLang(), mine, theirs); msg != "" {
		s.setLine(msg)
		return true
	}
	return false
}

// joinSession takes a slot (POST /friends/session/join) and starts the game with --join; 409 offers the wait queue.
func (s *socialUI) joinSession(si launcher.SessionInfo) {
	if s.blockedByTutorial() {
		return
	}
	if s.versionBlocked(si.GameVersion) {
		return
	}
	s.guardedJoin(si.Session, func() bool { return s.w.play(launcher.JoinArgs(si.JoinSpec())...) })
}

// guardedJoin is the only way the launcher relaunches the game with a hosted/server join spec (Join, re-Join, reconnect):
// it first takes the slot with POST /friends/session/join. On 409 (slot given to another player, E2E 6d) the game is not
// started and the Queue panel opens. It reports whether the game was launched.
func (s *socialUI) guardedJoin(session string, launch func() bool) bool {
	if s.client == nil {
		s.setLine(s.text.NeedKey)
		return false
	}
	ctx, cancel := s.call()
	err := s.client.JoinSession(ctx, session)
	cancel()
	if launcher.IsConflict(err) {
		s.setLine(s.text.SlotTaken)
		s.setView(viewQueue)
		return false
	}
	if err != nil {
		s.setLine("Join: " + launcher.FriendlyError(s.text, err))
		return false
	}
	s.mu.Lock()
	s.inSession = true
	s.mu.Unlock()
	if !launch() {
		s.setLine(s.text.CloseGame)
		s.leaveSession()
		return false
	}
	return true
}

// leaveSession frees my slot on the server (the game server also reports it; 404 is fine).
func (s *socialUI) leaveSession() {
	s.mu.Lock()
	was := s.inSession
	s.inSession = false
	s.mu.Unlock()
	if !was || s.client == nil {
		return
	}
	ctx, cancel := s.call()
	defer cancel()
	_ = s.client.LeaveSession(ctx)
}

func (s *socialUI) sessionReady(spec json.RawMessage) {
	s.mu.Lock()
	s.inSession = true
	s.mu.Unlock()
	s.w.notifyReady()
	if !s.w.play(launcher.JoinArgs(spec)...) {
		s.setLine(s.text.CloseGame)
	}
}

func (s *socialUI) saveNickname() {
	s.mu.Lock()
	nick, err := launcher.ValidateNickname(s.nickInput)
	if err != nil {
		s.nickMsg, s.nickErr = err.Error(), true
		s.mu.Unlock()
		s.w.invalidate()
		return
	}
	client := s.client
	if client == nil {
		s.nickMsg, s.nickErr = s.text.NeedKey, true
		s.mu.Unlock()
		s.w.invalidate()
		return
	}
	s.nickMsg, s.nickErr = s.text.Saving, false
	s.mu.Unlock()
	s.w.invalidate()
	go func() {
		ctx, cancel := s.call()
		err := client.SetProfile(ctx, nick)
		cancel()
		s.mu.Lock()
		if err != nil {
			s.nickMsg, s.nickErr = launcher.NicknameErrorText(err), true
		} else {
			s.nickMsg, s.nickErr = s.text.Saved, false
			s.nickInput = nick
			s.w.config.Nickname = nick
			_ = launcher.SaveConfig(s.w.configPath, s.w.config)
		}
		s.mu.Unlock()
		s.w.invalidate()
	}()
}

func (s *socialUI) sendChat() {
	s.mu.Lock()
	text := launcher.TrimChat(s.chatInput)
	client := s.client
	if text == "" || client == nil {
		s.mu.Unlock()
		return
	}
	s.chatInput = ""
	s.mu.Unlock()
	s.w.invalidate()
	go func() {
		ctx, cancel := s.call()
		err := client.SendChat(ctx, text)
		cancel()
		if err != nil {
			s.setLine("Chat: " + err.Error())
			return
		}
		s.pollChat()
	}()
}

func (s *socialUI) setView(v string) {
	s.mu.Lock()
	if s.view == v {
		v = viewNone
	}
	s.view = v
	s.mu.Unlock()
	if v == viewInstall {
		s.w.inst.openPanel()
	}
	if v == viewTutorial || v == viewProfile {
		go s.w.loadProgress() // the game may have written new progress since the last look
	}
	select {
	case s.kick <- struct{}{}:
	default:
	}
	s.w.invalidateAll()
}

// ---- input ----

func (s *socialUI) onChar(r rune) {
	if s.w.inst.captureChar(r) {
		return
	}
	s.mu.Lock()
	view := s.view
	typing := s.reportOn || view == viewChat || view == viewProfile
	s.mu.Unlock()
	if !typing && s.w.modeKey(r) {
		return
	}
	s.mu.Lock()
	target := &s.chatInput
	limit := launcher.ChatMaxChars
	switch {
	case s.reportOn:
		target, limit, view = &s.reportInput, 200, "report"
	case view == viewProfile && s.profFocus == 1:
		target, limit = &s.addInput, 24
	case view == viewProfile:
		target, limit = &s.nickInput, launcher.NicknameMaxChars
	case view != viewChat:
		s.mu.Unlock()
		return
	}
	enter := false
	switch {
	case r == 8:
		if rs := []rune(*target); len(rs) > 0 {
			*target = string(rs[:len(rs)-1])
		}
	case r == 13:
		enter = true
	case r == 27:
		if view == "report" {
			s.reportOn = false
			s.mu.Unlock()
			s.w.invalidate()
			return
		}
		s.mu.Unlock()
		s.setView(view)
		return
	case r == 9 && view == viewProfile:
		s.profFocus = 1 - s.profFocus
	case r >= 32 && r != 127 && len([]rune(*target)) < limit:
		*target += string(r)
	}
	focus := s.profFocus
	s.mu.Unlock()
	if enter {
		switch {
		case view == "report":
			s.sendReport()
		case view == viewProfile && focus == 1:
			s.sendFriendInput()
		case view == viewProfile:
			s.saveNickname()
		default:
			s.sendChat()
		}
		return
	}
	s.w.invalidate()
}

// ---- layout ----

type railEntry struct {
	view, label string
}

func (s *socialUI) railEntries() []railEntry {
	return []railEntry{{viewNone, s.text.Home}, {viewTutorial, tr("Tutorial")}, {viewSessions, s.text.Sessions}, {viewPlayers, s.text.Players},
		{viewQueue, "Queue"}, {viewChat, s.text.Chat}, {viewProfile, s.text.Profile}, {viewInstall, "Install"}}
}

func railRect(i int) buttonRect { return buttonRect{6, 10 + i*62, railW - 6, 10 + i*62 + 58} }

// handleRail handles a click in the left rail (raw window coordinates); always consumed.
func (s *socialUI) handleRail(x, y int) bool {
	s.mu.RLock()
	blocked := len(s.invites) > 0 || len(s.friendReqs) > 0 || s.reportOn
	s.mu.RUnlock()
	if blocked {
		return true
	}
	s.mu.Lock()
	s.fb = friendBadges{} // a friend's badge dialog closes when the player picks another view
	s.mu.Unlock()
	for i, e := range s.railEntries() {
		if inside(railRect(i), x, y) {
			if e.view == viewNone {
				s.mu.Lock()
				s.view = viewNone
				s.mu.Unlock()
				s.w.invalidateAll()
			} else {
				s.setView(e.view)
			}
			return true
		}
	}
	return true
}

func waitButtonRect(p buttonRect) buttonRect {
	return buttonRect{p.left + 24, p.top + 150, p.left + 24 + 320, p.top + 150 + 56}
}

func (s *socialUI) panelTop() int {
	if s.queueOn {
		return queueStripTop + 52
	}
	return 206
}

func panelBox(width, height, top int) buttonRect {
	return buttonRect{panelSideGap, top, width - panelSideGap, height - 44}
}

func queueStripRect(width int) buttonRect {
	return buttonRect{panelSideGap, queueStripTop, width - panelSideGap, queueStripTop + 44}
}

func queueCancelRect(width int) buttonRect {
	r := queueStripRect(width)
	return buttonRect{r.right - 130, r.top + 6, r.right - 8, r.bottom - 6}
}

func closeRect(p buttonRect) buttonRect {
	return buttonRect{p.right - 44, p.top + 8, p.right - 8, p.top + 44}
}

func chatInputRect(p buttonRect) buttonRect {
	return buttonRect{p.left + 16, p.bottom - 56, p.right - 16 - 110, p.bottom - 12}
}
func chatSendRect(p buttonRect) buttonRect {
	return buttonRect{p.right - 16 - 96, p.bottom - 56, p.right - 16, p.bottom - 12}
}

func inviteDialogRects(width, height int) (box, accept, decline buttonRect) {
	box = buttonRect{(width - 520) / 2, 250, (width + 520) / 2, 250 + 190}
	accept = buttonRect{box.left + 40, box.bottom - 70, box.left + 240, box.bottom - 20}
	decline = buttonRect{box.right - 240, box.bottom - 70, box.right - 40, box.bottom - 20}
	return
}

// handleClick returns true when the social UI consumed the click.
func (s *socialUI) handleClick(width, height, x, y int) bool {
	s.mu.RLock()
	hasInvite := len(s.invites) > 0
	hasFriendReq := len(s.friendReqs) > 0
	reportOn, menuOpen := s.reportOn, s.menuOpen
	queueOn, view := s.queueOn, s.view
	s.mu.RUnlock()
	if hasInvite || hasFriendReq {
		_, accept, decline := inviteDialogRects(width, height)
		if inside(accept, x, y) || inside(decline, x, y) {
			ok := inside(accept, x, y)
			if hasInvite {
				s.answerInvite(ok)
			} else {
				s.answerFriendDialog(ok)
			}
		}
		return true
	}
	if reportOn {
		s.clickReport(width, height, x, y)
		return true
	}
	if s.fb.on {
		s.clickFriendBadges(width, height, x, y)
		return true
	}
	if menuOpen {
		s.clickMenu(width, height, x, y)
		return true
	}
	if queueOn && inside(queueCancelRect(width), x, y) {
		go func() { s.queue.Cancel(); s.w.invalidateAll() }()
		return true
	}
	if view == viewNone {
		return false
	}
	p := panelBox(width, height, s.panelTop())
	if inside(closeRect(p), x, y) {
		s.setView(view)
		return true
	}
	switch view {
	case viewPlayers:
		if s.clickPlayers(p, x, y) {
			return true
		}
	case viewSessions:
		if s.clickSessions(p, x, y) {
			return true
		}
	case viewQueue:
		if inside(waitButtonRect(p), x, y) {
			if queueOn {
				go func() { s.queue.Cancel(); s.w.invalidateAll() }()
			} else {
				go s.startWait()
			}
		}
	case viewProfile:
		if s.clickProfile(p, x, y) {
			return true
		}
	case viewTutorial:
		if s.clickTutorial(p, x, y) {
			return true
		}
	case viewInstall:
		s.w.inst.clickBox(p, x, y)
		return true
	case viewChat:
		if inside(chatSendRect(p), x, y) {
			s.sendChat()
			return true
		}
		if s.clickChat(p, x, y) {
			return true
		}
	}
	return inside(p, x, y)
}

// ---- painting ----

func circle(cv canvas, cx, cy, r int, color uintptr) {
	fillRound(cv, rect{int32(cx - r), int32(cy - r), int32(cx + r), int32(cy + r)}, color, int32(2*r))
}

// drawRail paints the left menu (reference: docs/art/refs/brand/launcher-redesign-dark-cozy.png); call with the viewport origin at 0.
func (s *socialUI) drawRail(cv canvas, height int, view string) {
	fill(cv, rect{0, 0, railW, int32(height)}, colTrack)
	for i, e := range s.railEntries() {
		r := railRect(i)
		active := e.view == view
		col := uintptr(colMuted)
		if active {
			fillRound(cv, rc(r), colButton, 14)
			fill(cv, rect{0, int32(r.top + 8), 4, int32(r.bottom - 8)}, colTeal)
			col = colGold
		}
		cx, cy := (r.left+r.right)/2, r.top+24
		switch e.view {
		case viewNone: // shop: awning + body
			fillRound(cv, rect{int32(cx - 15), int32(cy - 14), int32(cx + 15), int32(cy - 4)}, col, 6)
			fill(cv, rect{int32(cx - 12), int32(cy - 2), int32(cx + 12), int32(cy + 14)}, col)
			fill(cv, rect{int32(cx - 4), int32(cy + 3), int32(cx + 4), int32(cy + 14)}, colTrack)
		case viewSessions: // sessions: scroll with lines
			fillRound(cv, rect{int32(cx - 12), int32(cy - 14), int32(cx + 12), int32(cy + 14)}, col, 6)
			for l := 0; l < 3; l++ {
				fill(cv, rect{int32(cx - 7), int32(cy - 8 + l*7), int32(cx + 7), int32(cy - 6 + l*7)}, colTrack)
			}
		case viewPlayers: // invite: two figures
			circle(cv, cx-6, cy-6, 5, col)
			fillRound(cv, rect{int32(cx - 14), int32(cy), int32(cx + 2), int32(cy + 13)}, col, 10)
			circle(cv, cx+8, cy-3, 4, col)
			fillRound(cv, rect{int32(cx + 1), int32(cy + 3), int32(cx + 15), int32(cy + 13)}, col, 8)
		case viewQueue: // wait queue: clock
			circle(cv, cx, cy, 14, col)
			circle(cv, cx, cy, 11, colTrack)
			fill(cv, rect{int32(cx - 1), int32(cy - 8), int32(cx + 1), int32(cy + 1)}, col)
			fill(cv, rect{int32(cx), int32(cy), int32(cx + 7), int32(cy + 2)}, col)
		case viewChat: // chat bubble
			fillRound(cv, rect{int32(cx - 14), int32(cy - 12), int32(cx + 14), int32(cy + 8)}, col, 10)
			fill(cv, rect{int32(cx - 8), int32(cy + 6), int32(cx - 2), int32(cy + 14)}, col)
			for d := -1; d <= 1; d++ {
				circle(cv, cx+d*7, cy-2, 2, colTrack)
			}
		case viewInstall: // install location: folder
			fillRound(cv, rect{int32(cx - 15), int32(cy - 11), int32(cx - 2), int32(cy - 3)}, col, 4)
			fillRound(cv, rect{int32(cx - 15), int32(cy - 6), int32(cx + 15), int32(cy + 13)}, col, 6)
		case viewTutorial: // tutorial: open book with a tick
			fillRound(cv, rect{int32(cx - 15), int32(cy - 11), int32(cx - 1), int32(cy + 13)}, col, 6)
			fillRound(cv, rect{int32(cx + 1), int32(cy - 11), int32(cx + 15), int32(cy + 13)}, col, 6)
			fill(cv, rect{int32(cx - 1), int32(cy - 11), int32(cx + 1), int32(cy + 13)}, colTrack)
			for l := 0; l < 3; l++ {
				fill(cv, rect{int32(cx - 11), int32(cy - 6 + l*6), int32(cx - 4), int32(cy - 5 + l*6)}, colTrack)
				fill(cv, rect{int32(cx + 4), int32(cy - 6 + l*6), int32(cx + 11), int32(cy - 5 + l*6)}, colTrack)
			}
		case viewProfile: // profile: head + shoulders
			circle(cv, cx, cy-5, 7, col)
			fillRound(cv, rect{int32(cx - 12), int32(cy + 4), int32(cx + 12), int32(cy + 17)}, col, 12)
		}
		lc := uintptr(colMuted)
		if active {
			lc = colCream
		}
		drawText(cv, e.label, rect{int32(r.left), int32(r.top + 44), int32(r.right), int32(r.bottom)}, lc, 11, fontSemibold, dtCenter|dtVCenter|dtSingleLine)
	}
}

func drawInput(cv canvas, r buttonRect, value, hint string, focused bool) {
	edge := uintptr(colButtonEdge)
	if focused {
		edge = colAmber
	}
	rr := rect{int32(r.left), int32(r.top), int32(r.right), int32(r.bottom)}
	fillRoundEdge(cv, rr, colTrack, edge, 12)
	tr := rect{rr.Left + 14, rr.Top, rr.Right - 14, rr.Bottom}
	if value == "" {
		drawText(cv, hint, tr, colMuted, 16, fontNormal, dtLeft|dtVCenter|dtSingleLine)
		fill(cv, rect{tr.Left, tr.Top + 10, tr.Left + 2, tr.Bottom - 10}, colGold)
		return
	}
	shown := value + "|"
	drawText(cv, shown, tr, colCream, 18, fontNormal, dtLeft|dtVCenter|dtSingleLine)
}

func drawButton(cv canvas, r buttonRect, label string, primary, enabled bool) {
	rr := rect{int32(r.left), int32(r.top), int32(r.right), int32(r.bottom)}
	switch {
	case !enabled:
		fillRoundEdge(cv, rr, colButton, colButtonEdge, 12)
		drawText(cv, label, rr, colMuted, 15, fontSemibold, dtCenter|dtVCenter|dtSingleLine)
	case primary:
		fillRound(cv, rr, colPlay, 12)
		drawText(cv, label, rr, colDarkText, 16, fontBold, dtCenter|dtVCenter|dtSingleLine)
	default:
		fillRoundEdge(cv, rr, colButton, colButtonEdge, 12)
		drawText(cv, label, rr, colCream, 16, fontSemibold, dtCenter|dtVCenter|dtSingleLine)
	}
}

// drawDangerButton is the muted red button of destructive actions (Uninstall), so it is never the green of PLAY.
func drawDangerButton(cv canvas, r buttonRect, label string) {
	rr := rect{int32(r.left), int32(r.top), int32(r.right), int32(r.bottom)}
	fillRoundEdge(cv, rr, colDanger, colDangerEdge, 12)
	drawText(cv, label, rr, colCream, 16, fontBold, dtCenter|dtVCenter|dtSingleLine)
}

func rc(b buttonRect) rect { return rect{int32(b.left), int32(b.top), int32(b.right), int32(b.bottom)} }

func (s *socialUI) statusColor(st string) (string, uintptr) {
	switch st {
	case "hosting":
		return s.text.Hosting, colGreen
	case "in_game":
		return s.text.InGame, colAmber
	}
	return s.text.Idle, colMuted
}

// paintContent draws the queue strip, the open panel, the status line and the invite dialog. It returns true when a
// panel replaced the main content (progress bar and buttons).
func (s *socialUI) paintContent(cv canvas, width, height int) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	panelOpen := s.view != viewNone
	if panelOpen {
		fill(cv, rect{0, bannerHeight + 3, int32(width), int32(height)}, colBackground)
	}
	if s.queueOn {
		r := queueStripRect(width)
		fillRoundEdge(cv, rc(r), colPanel, colAmber, 12)
		stripText := fmt.Sprintf(s.text.QueueFull, s.queuePos)
		if s.queueWait {
			stripText = fmt.Sprintf(s.text.WaitPos, s.queuePos)
		}
		drawText(cv, stripText, rect{int32(r.left + 14), int32(r.top), int32(r.right - 150), int32(r.bottom)}, colCream, 14, fontSemibold, dtLeft|dtVCenter|dtEndEllipsis)
		drawButton(cv, queueCancelRect(width), s.text.QueueCancel, false, true)
	}
	if panelOpen {
		p := panelBox(width, height, s.panelTop())
		fillRoundEdge(cv, rc(p), colPanel, colPanelEdge, 16)
		drawButton(cv, closeRect(p), "X", false, true)
		title := map[string]string{viewProfile: s.text.Profile, viewPlayers: s.text.Online, viewChat: s.text.Chat, viewSessions: s.text.Sessions, viewQueue: s.text.WaitQueue, viewInstall: tr("Install location"), viewTutorial: tr("Tutorial")}[s.view]
		drawText(cv, strings.ToUpper(title), rect{int32(p.left + 24), int32(p.top + 8), int32(p.right - 60), int32(p.top + 44)}, colGold, 17, fontBold, dtLeft|dtVCenter|dtSingleLine)
		switch s.view {
		case viewProfile:
			s.paintProfile(cv, p)
		case viewTutorial:
			s.paintTutorial(cv, p)
		case viewPlayers:
			s.paintPlayers(cv, p)
		case viewChat:
			s.paintChat(cv, p)
		case viewSessions:
			s.paintSessions(cv, p)
		case viewQueue:
			s.paintQueue(cv, p)
		case viewInstall:
			s.w.inst.paintBox(cv, p)
		}
	}
	line, lineColor := s.line, uintptr(0x006E6EF0)
	if line == "" && time.Now().Before(s.noticeEnd) {
		line, lineColor = s.notice, colGreen
	}
	if line != "" {
		drawText(cv, line, rect{56, int32(height - 40), int32(width - 56), int32(height - 12)}, lineColor, 15, fontNormal, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	}
	if s.menuOpen {
		s.paintMenu(cv, width, height)
	}
	if s.reportOn {
		s.paintReport(cv, width, height)
	}
	if s.fb.on {
		s.paintFriendBadges(cv, width, height)
	}
	if len(s.invites) > 0 || len(s.friendReqs) > 0 {
		s.paintInvite(cv, width, height)
	}
	return panelOpen
}

func (s *socialUI) paintInvite(cv canvas, width, height int) {
	box, accept, decline := inviteDialogRects(width, height)
	fillRoundEdge(cv, rect{int32(box.left - 4), int32(box.top - 4), int32(box.right + 4), int32(box.bottom + 4)}, colBannerLine, colBannerLine, 22)
	fillRoundEdge(cv, rc(box), colBanner, colGold, 18)
	title := ""
	if len(s.invites) > 0 {
		title = fmt.Sprintf(s.text.InviteTitle, s.invites[0].FromName())
	} else {
		title = fmt.Sprintf(s.text.FriendRequestTitle, s.friendReqs[0].FromName())
	}
	drawText(cv, title, rect{int32(box.left + 20), int32(box.top + 24), int32(box.right - 20), int32(box.top + 100)}, colCream, 24, fontSemibold, dtCenter|dtVCenter|dtEndEllipsis)
	drawButton(cv, accept, s.text.Accept, true, true)
	drawButton(cv, decline, s.text.Decline, false, true)
}

func (s *socialUI) currentView() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.view
}

// drawSlotChips draws the 4 slot chips of a session at (left, top): taken (nickname), reserved for <nick> m:ss, free.

func (s *socialUI) sessionsFull() bool {
	if len(s.sessions) < 4 {
		return false
	}
	for _, si := range s.sessions {
		if si.FreeSlots() > 0 {
			return false
		}
	}
	return true
}

func (s *socialUI) paintQueue(cv canvas, p buttonRect) {
	drawText(cv, s.text.WaitInfo, rect{int32(p.left + 24), int32(p.top + 56), int32(p.right - 24), int32(p.top + 100)}, colCream, 16, fontNormal, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	if s.sessionsFull() {
		drawText(cv, s.text.ServerFull, rect{int32(p.left + 24), int32(p.top + 104), int32(p.right - 24), int32(p.top + 140)}, colAmber, 16, fontSemibold, dtLeft|dtVCenter|dtSingleLine)
	}
	if s.queueOn && s.queueWait {
		drawText(cv, fmt.Sprintf(s.text.WaitPos, s.queuePos), rect{int32(p.left + 24), int32(p.top + 104), int32(p.right - 24), int32(p.top + 140)}, colGold, 17, fontBold, dtLeft|dtVCenter|dtSingleLine)
		drawButton(cv, waitButtonRect(p), s.text.QueueCancel, false, true)
		return
	}
	drawButton(cv, waitButtonRect(p), s.text.WaitButton, true, !s.queueOn)
}
