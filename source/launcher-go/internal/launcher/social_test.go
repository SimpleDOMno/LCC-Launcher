package launcher

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hexhagglelauncher/internal/fakesocial"
)

func newFake(t *testing.T) (*fakesocial.Server, *SocialClient) {
	f := fakesocial.New()
	ts := httptest.NewServer(f.Handler())
	t.Cleanup(ts.Close)
	return f, &SocialClient{BaseURL: ts.URL, FriendKey: "k", TesterID: "T-1"}
}

func TestSocialPlayersAndPresence(t *testing.T) {
	f, c := newFake(t)
	f.Players = []map[string]any{{"tester_id": "T-2", "nickname": "Ann", "status": "hosting"}}
	if err := c.Presence(context.Background(), PresenceInfo{Nickname: "Me", Status: "idle"}); err != nil {
		t.Fatal(err)
	}
	ps, err := c.Players(context.Background())
	if err != nil || len(ps) != 1 || ps[0].DisplayName() != "Ann" || ps[0].Status != "hosting" {
		t.Fatalf("%v %+v", err, ps)
	}
	if !strings.Contains(f.Posted[0], `"nickname":"Me"`) {
		t.Fatal(f.Posted)
	}
}

func TestNicknameValidationDisplay(t *testing.T) {
	f, c := newFake(t)
	if _, err := ValidateNickname("ab"); err == nil {
		t.Fatal("short accepted")
	}
	if _, err := ValidateNickname("bad!name"); err == nil {
		t.Fatal("bad char accepted")
	}
	if n, err := ValidateNickname("  Good Name_1 "); err != nil || n != "Good Name_1" {
		t.Fatal(n, err)
	}
	f.Nicknames["T-9"] = "Taken"
	err := c.SetProfile(context.Background(), "taken")
	if got := NicknameErrorText(err); got != "That nickname is already taken" {
		t.Fatal(got)
	}
	if err := c.SetProfile(context.Background(), "Fresh"); err != nil {
		t.Fatal(err)
	}
}

func TestNicknameSavedInConfig(t *testing.T) {
	p := t.TempDir() + "/launcher.cfg"
	if err := SaveConfig(p, Config{TesterID: "T-1", Nickname: "Zed Q"}); err != nil {
		t.Fatal(err)
	}
	c, _ := LoadConfig(p)
	if c.Nickname != "Zed Q" || c.TesterID != "T-1" {
		t.Fatalf("%+v", c)
	}
}

func TestPresenceLoopStartStop(t *testing.T) {
	var n int32
	l := &PresenceLoop{Interval: 10 * time.Millisecond, Send: func(ctx context.Context) error { atomic.AddInt32(&n, 1); return nil }}
	l.Start()
	time.Sleep(80 * time.Millisecond)
	l.Stop()
	l.Stop() // idempotent
	got := atomic.LoadInt32(&n)
	if got < 3 {
		t.Fatalf("only %d beats", got)
	}
	time.Sleep(50 * time.Millisecond)
	if atomic.LoadInt32(&n) != got {
		t.Fatal("loop kept running after Stop")
	}
}

func TestPresenceLoopStopCancelsInFlight(t *testing.T) {
	started := make(chan struct{})
	l := &PresenceLoop{Interval: time.Hour, Send: func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}}
	l.Start()
	<-started
	done := make(chan struct{})
	go func() { l.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop blocked on an in-flight request")
	}
}

func TestInviteFlow(t *testing.T) {
	var f InviteFlow
	if a, _ := f.Request("T-2"); a != InviteStartHost {
		t.Fatal("first click must start the host", a)
	}
	if a, _ := f.Request("T-3"); a != InviteWaiting {
		t.Fatal("second click waits", a)
	}
	if to, _ := f.OnGameStatus(GameStatus{Status: "idle"}); to != "" {
		t.Fatal("no spec yet")
	}
	spec := json.RawMessage(`{"type":"host","steam_id":"1"}`)
	to, got := f.OnGameStatus(GameStatus{Status: "hosting", Join: spec})
	if to != "T-3" || string(got) != string(spec) {
		t.Fatal(to, string(got))
	}
	if a, j := f.Request("T-4"); a != InviteSendNow || string(j) != string(spec) {
		t.Fatal("with spec invites go out at once")
	}
	f.GameExited()
	if a, _ := f.Request("T-5"); a != InviteStartHost {
		t.Fatal("after exit host starts again")
	}
}

func TestInviteSendAndPoll(t *testing.T) {
	_, c := newFake(t)
	spec := json.RawMessage(`{"type":"host","steam_id":"1"}`)
	if err := c.SendInvite(context.Background(), "T-1", spec); err != nil {
		t.Fatal(err)
	}
	inv, err := c.Invites(context.Background())
	if err != nil || len(inv) != 1 || inv[0].FromName() != "Sender" || !strings.Contains(string(inv[0].Join), "steam_id") {
		t.Fatalf("%v %+v", err, inv)
	}
	if inv, _ = c.Invites(context.Background()); len(inv) != 0 {
		t.Fatal("invites are removed once fetched")
	}
}

func TestChatSinceSeq(t *testing.T) {
	f, c := newFake(t)
	f.Nicknames["T-1"] = "Me"
	var log ChatLog
	for _, txt := range []string{"a", "b"} {
		if err := c.SendChat(context.Background(), txt); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := c.Chat(context.Background(), log.Since)
	if !log.Merge(b) || len(log.Messages) != 2 || log.Since != 2 || !log.Logged {
		t.Fatalf("%+v", log.Messages)
	}
	b, _ = c.Chat(context.Background(), log.Since)
	if log.Merge(b) || len(log.Messages) != 2 {
		t.Fatal("nothing new expected")
	}
	log.Merge(ChatBatch{Messages: []ChatMessage{{Seq: 2, Text: "dup"}}, ChatLogged: true})
	if len(log.Messages) != 2 {
		t.Fatal("duplicate merged")
	}
	_ = c.SendChat(context.Background(), "c")
	b, _ = c.Chat(context.Background(), log.Since)
	if len(b.Messages) != 1 || b.Messages[0].Text != "c" {
		t.Fatalf("since not honoured: %+v", b)
	}
	log.Merge(b)
	if log.Messages[2].Name() != "Me" || log.Since != 3 {
		t.Fatal(log.Messages)
	}
	f.With(func() { f.ChatLogged = false })
	b, _ = c.Chat(context.Background(), log.Since)
	log.Merge(b)
	if log.Logged {
		t.Fatal("banner flag must follow server")
	}
	if len([]rune(TrimChat(strings.Repeat("e", 400)))) != ChatMaxChars {
		t.Fatal("not trimmed to 300")
	}
}

func TestGameStatusFile(t *testing.T) {
	p := t.TempDir() + "/launcher_status.json"
	if err := os.WriteFile(p, []byte(`{"status":"hosting","join":{"type":"host","steam_id":"7"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	st, err := ReadGameStatus(p)
	if err != nil || st.Status != "hosting" || !strings.Contains(string(st.Join), "steam_id") {
		t.Fatal(err, st)
	}
}

func TestQueueQueuedThenReadyClaimLaunch(t *testing.T) {
	f, c := newFake(t)
	f.QueuePos = 3
	var mu sync.Mutex
	var positions []int
	launched := make(chan string, 1)
	q := &QueueRunner{Client: c, Interval: 5 * time.Millisecond,
		OnState: func(s QueueState) {
			if s.Active {
				mu.Lock()
				positions = append(positions, s.Position)
				mu.Unlock()
			}
		},
		Launch: func(spec json.RawMessage) { launched <- string(spec) }}
	if !q.Start("new", nil) {
		t.Fatal("start")
	}
	if q.Start("new", nil) {
		t.Fatal("second start must be refused")
	}
	select {
	case spec := <-launched:
		if !strings.Contains(spec, "ABC123") {
			t.Fatal(spec)
		}
		args := JoinArgs(json.RawMessage(spec))
		if len(args) != 2 || args[0] != "--join" || args[1] != spec {
			t.Fatal(args)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("never launched")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(positions) < 2 || positions[0] != 3 || positions[1] != 2 {
		t.Fatalf("positions %v", positions)
	}
	f.With(func() {
		if f.Claimed != 1 {
			t.Fatal("claim count", f.Claimed)
		}
	})
}

func TestQueueCancel(t *testing.T) {
	f, c := newFake(t)
	f.QueuePos = 1000
	var launched int32
	q := &QueueRunner{Client: c, Interval: 5 * time.Millisecond, Launch: func(json.RawMessage) { atomic.AddInt32(&launched, 1) }}
	q.Start("join", json.RawMessage(`{"type":"server","session":"X"}`))
	time.Sleep(30 * time.Millisecond)
	q.Cancel()
	if q.Active() {
		t.Fatal("still active")
	}
	f.With(func() {
		if f.Cancelled != 1 || f.Claimed != 0 {
			t.Fatal(f.Cancelled, f.Claimed)
		}
		if !strings.Contains(f.Posted[0], `"kind":"join"`) || !strings.Contains(f.Posted[0], `"session":"X"`) {
			t.Fatal(f.Posted[0])
		}
	})
	if atomic.LoadInt32(&launched) != 0 {
		t.Fatal("launched after cancel")
	}
}

func TestQueueImmediateReady(t *testing.T) {
	_, c := newFake(t)
	launched := make(chan struct{}, 1)
	q := &QueueRunner{Client: c, Interval: time.Millisecond, Launch: func(json.RawMessage) { launched <- struct{}{} }}
	q.Start("new", nil)
	select {
	case <-launched:
	case <-time.After(2 * time.Second):
		t.Fatal("no launch")
	}
}

func TestPlayersWrappedAsTesters(t *testing.T) {
	var list []Player
	if err := decodeList([]byte(`{"testers":[{"tester_id":"HH-1","nickname":"A","status":"idle"}]}`), "players", &list); err != nil || len(list) != 1 || list[0].Nickname != "A" {
		t.Fatal(err, list)
	}
}

func TestJoinSessionAndConflict(t *testing.T) {
	f, c := newFake(t)
	if err := c.JoinSession(context.Background(), "S1"); err != nil {
		t.Fatal(err)
	}
	f.With(func() {
		if len(f.Joined) != 1 || f.Joined[0] != "S1" {
			t.Fatal(f.Joined)
		}
		f.JoinFull = true
	})
	if err := c.JoinSession(context.Background(), "S1"); !IsConflict(err) {
		t.Fatal("409 must be a conflict", err)
	}
	if err := c.LeaveSession(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestSessionsList(t *testing.T) {
	f, c := newFake(t)
	f.Sessions = []map[string]any{{"session": "S1", "host_tester_id": "T-5", "host_nickname": "Hostie", "slots": []any{
		map[string]any{"state": "taken", "nickname": "Hostie"}, map[string]any{"state": "reserved", "nickname": "Marta", "reserved_seconds": 120},
		map[string]any{"state": "free"}, map[string]any{"state": "taken", "nickname": "X"}}}}
	list, err := c.Sessions(context.Background())
	if err != nil || len(list) != 1 || list[0].HostName() != "Hostie" || list[0].FreeSlots() != 1 || list[0].Slots[1].State != "reserved" || list[0].Slots[1].ReservedSeconds != 120 {
		t.Fatalf("%v %+v", err, list)
	}
	if !strings.Contains(string(list[0].JoinSpec()), `"session":"S1"`) {
		t.Fatal(string(list[0].JoinSpec()))
	}
}

func TestWaitQueuePositionsThenAssigned(t *testing.T) {
	f, c := newFake(t)
	f.WaitPos = 3
	var mu sync.Mutex
	var positions []int
	launched := make(chan string, 1)
	q := &QueueRunner{Client: c, Interval: 5 * time.Millisecond,
		OnState: func(s QueueState) {
			if s.Active {
				mu.Lock()
				positions = append(positions, s.Position)
				mu.Unlock()
			}
		},
		Launch: func(spec json.RawMessage) { launched <- string(spec) }}
	if !q.StartWait() {
		t.Fatal("start")
	}
	select {
	case spec := <-launched:
		if !strings.Contains(spec, `"session":"ABC123"`) || !strings.Contains(spec, `"type":"server"`) {
			t.Fatal(spec)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("never assigned")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(positions) < 2 || positions[0] != 3 || positions[1] != 2 {
		t.Fatalf("positions %v", positions)
	}
	f.With(func() {
		if f.WaitJoined != 1 || f.Claimed != 0 || len(f.Joined) != 1 || f.Joined[0] != "ABC123" {
			t.Fatal("assigned slot must be taken with session/join, no claim", f.WaitJoined, f.Claimed, f.Joined)
		}
	})
}

func TestWaitQueueLeave(t *testing.T) {
	f, c := newFake(t)
	f.WaitPos = 1000
	q := &QueueRunner{Client: c, Interval: 5 * time.Millisecond}
	q.StartWait()
	time.Sleep(30 * time.Millisecond)
	q.Cancel()
	f.With(func() {
		if f.WaitLeft != 1 || f.Cancelled != 0 {
			t.Fatal(f.WaitLeft, f.Cancelled)
		}
	})
}

func TestHostSessionRegistersJoinSpec(t *testing.T) {
	f, c := newFake(t)
	if err := c.HostSession(context.Background(), json.RawMessage(`{"type":"host","lan":"1.2.3.4:5"}`)); err != nil {
		t.Fatal(err)
	}
	f.With(func() {
		if len(f.HostedSpecs) != 1 || f.HostedSpecs[0] != `{"lan":"1.2.3.4:5","type":"host"}` {
			t.Fatal(f.HostedSpecs)
		}
	})
}

// T-1324: the PC host's hired bots go with session/host so the list shows its BOT slots; the game's status file carries them.
func TestT1324HostSessionSendsBots(t *testing.T) {
	f, c := newFake(t)
	if err := c.HostSessionWithBots(context.Background(), json.RawMessage(`{"type":"host","lan":"1.2.3.4:5"}`), 2); err != nil {
		t.Fatal(err)
	}
	if err := c.HostSession(context.Background(), json.RawMessage(`{"type":"host","lan":"1.2.3.4:5"}`)); err != nil {
		t.Fatal(err)
	}
	f.With(func() {
		if len(f.HostedBots) != 2 || f.HostedBots[0] != 2 || f.HostedBots[1] != 0 {
			t.Fatal(f.HostedBots)
		}
	})
	var st GameStatus
	if err := json.Unmarshal([]byte(`{"status":"hosting","join":{"type":"host"},"bots":1}`), &st); err != nil || st.Bots != 1 {
		t.Fatal(st, err)
	}
}

func TestHostedSessionListJoinsWithHostSpec(t *testing.T) {
	f, c := newFake(t)
	f.Sessions = []map[string]any{{"kind": "hosted", "session": "H1", "host_nickname": "Hostie",
		"join": map[string]any{"type": "host", "lan": "1.2.3.4:5"}, "slots": []any{map[string]any{"state": "taken"}, map[string]any{"state": "free"}}}}
	list, err := c.Sessions(context.Background())
	if err != nil || len(list) != 1 || list[0].Kind != "hosted" {
		t.Fatalf("%v %+v", err, list)
	}
	if spec := string(list[0].JoinSpec()); !strings.Contains(spec, `"lan":"1.2.3.4:5"`) || strings.Contains(spec, "server") {
		t.Fatal(spec)
	}
}

func TestWaitQueueAssignedToHostedSessionJoinsByCodeAndLaunchesHostSpec(t *testing.T) {
	f, c := newFake(t)
	f.HostedAssign = `{"type":"host","lan":"1.2.3.4:5"}`
	launched := make(chan string, 1)
	q := &QueueRunner{Client: c, Interval: 5 * time.Millisecond, Launch: func(spec json.RawMessage) { launched <- string(spec) }}
	q.StartWait()
	select {
	case spec := <-launched:
		if !strings.Contains(spec, `"lan":"1.2.3.4:5"`) {
			t.Fatal(spec)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("never launched")
	}
	f.With(func() {
		if len(f.Joined) != 1 || f.Joined[0] != "HOST01" {
			t.Fatal("must take the slot with the session code", f.Joined)
		}
	})
}
