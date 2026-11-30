package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hexhagglelauncher/internal/fakesocial"
)

// T-1305: the launcher's server-world flow (request -> poll while starting -> join spec; 404 = no worlds; full).

const worldSpec = `{"type":"server","session":"WRLD22","endpoints":["192.0.2.10:24680"]}`

func worldClient(t *testing.T, f *fakesocial.Server) *SocialClient {
	t.Helper()
	srv := httptest.NewServer(f.Handler())
	t.Cleanup(srv.Close)
	return &SocialClient{BaseURL: srv.URL, FriendKey: "k", TesterID: "HH-AAAA"}
}

func TestWorldFlowWaitsWhileStartingThenReturnsTheSpec(t *testing.T) {
	f := fakesocial.New()
	f.WorldStarting, f.WorldSpec = 2, worldSpec
	var seen []string
	spec, err := WorldFlow{Client: worldClient(t, f), Interval: 5 * time.Millisecond, OnState: func(r WorldReply) { seen = append(seen, r.Status) }}.Run(context.Background(), 4, false)
	if err != nil {
		t.Fatal(err)
	}
	if string(spec) != worldSpec {
		t.Fatalf("spec %s", spec)
	}
	if strings.Join(seen, ",") != "starting,starting,ready" {
		t.Fatalf("states %v", seen)
	}
	f.With(func() {
		if f.WorldRequests != 1 {
			t.Errorf("one request then polls, got %d requests", f.WorldRequests)
		}
		if !strings.Contains(f.Posted[0], `"players":4`) || !strings.Contains(f.Posted[0], `"tester_id":"HH-AAAA"`) {
			t.Errorf("body %s", f.Posted[0])
		}
	})
}

func TestWorldFlowNoWorldServerFullAndTimeout(t *testing.T) {
	off := fakesocial.New()
	off.WorldOff = true
	if _, err := (WorldFlow{Client: worldClient(t, off)}).Run(context.Background(), 2, false); !errors.Is(err, ErrNoWorldServer) {
		t.Fatalf("404 must be ErrNoWorldServer, got %v", err)
	}
	full := fakesocial.New()
	full.WorldFull = true
	_, err := WorldFlow{Client: worldClient(t, full)}.Run(context.Background(), 2, false)
	if !errors.Is(err, ErrServerFull) {
		t.Fatalf("full: %v", err)
	}
	if WorldTextFor("en").Message(err) != "The server is full. Try again in a few minutes." {
		t.Fatal(WorldTextFor("en").Message(err))
	}
	slow := fakesocial.New()
	slow.WorldStarting = 1000
	if _, err := (WorldFlow{Client: worldClient(t, slow), Interval: 5 * time.Millisecond, Timeout: 40 * time.Millisecond}).Run(context.Background(), 4, false); !errors.Is(err, ErrWorldStart) {
		t.Fatalf("timeout: %v", err)
	}
	bad := fakesocial.New()
	bad.WorldSpec = `{"type":"server","session":"WRLD22"}` // ready without endpoints: nothing to join
	if _, err := (WorldFlow{Client: worldClient(t, bad)}).Run(context.Background(), 4, false); !errors.Is(err, ErrWorldStart) {
		t.Fatalf("no endpoints: %v", err)
	}
}

func TestWorldTextsCoverEveryLauncherLanguage(t *testing.T) {
	for _, lang := range []string{"en", "de", "fr", "es", "pt-BR", "ja", "ko", "zh-CN", "ru"} {
		w := WorldTextFor(lang)
		if w.Starting == "" || w.Full == "" || w.WorldFull == "" || w.Failed == "" {
			t.Errorf("%s incomplete", lang)
		}
	}
	if WorldTextFor("xx") != WorldTextFor("en") {
		t.Error("unknown language falls back to English")
	}
}

func TestCoopServerAndWorldURLConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.cfg")
	c := DefaultConfig()
	if !c.CoopOnServer() || c.WorldBaseURL() != DefaultBaseURL {
		t.Fatalf("defaults: on=%v url=%q", c.CoopOnServer(), c.WorldBaseURL())
	}
	c.CoopHost, c.WorldURL = CoopHostPC, "https://worlds.example.test"
	if err := SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	back, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if back.CoopOnServer() || back.WorldBaseURL() != "https://worlds.example.test" {
		t.Fatalf("round trip: on=%v url=%q", back.CoopOnServer(), back.WorldBaseURL())
	}
}

func TestInviteFlowSendsTheServerWorldAndJoinSpecOfAWorldSession(t *testing.T) {
	var f InviteFlow
	f.SetWorld(json.RawMessage(worldSpec))
	f.OnGameStatus(GameStatus{Status: "in_game"}) // a client writes no join spec: the world spec stays
	action, join := f.Request("HH-BBBB")
	if action != InviteSendNow || string(join) != worldSpec {
		t.Fatalf("action %v join %s", action, join)
	}
	f.GameExited()
	if action, _ := f.Request("HH-BBBB"); action != InviteStartHost {
		t.Fatalf("after exit: %v", action)
	}
	si := SessionInfo{Kind: "world", Session: "WRLD22", Join: json.RawMessage(worldSpec)}
	if string(si.JoinSpec()) != worldSpec {
		t.Fatalf("world session spec %s", si.JoinSpec())
	}
	old := SessionInfo{Kind: "server", Session: "ABC123"}
	if string(old.JoinSpec()) != `{"session":"ABC123","type":"server"}` {
		t.Fatalf("server session spec %s", old.JoinSpec())
	}
}

func TestCoopHostSwitchValuesAndLegacyName(t *testing.T) {
	for in, want := range map[string]string{"": "server", "server": "server", "PC": "pc", "pc": "pc", "junk": "server"} {
		if got := NormalizeCoopHost(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
	if CoopHostArg("") != "--coop-host=server" || CoopHostArg("pc") != "--coop-host=pc" {
		t.Fatal(CoopHostArg(""), CoopHostArg("pc"))
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "launcher.cfg")
	for text, want := range map[string]bool{"[friends]\ncoop_host=pc\n": false, "[friends]\ncoop_host=server\n": true, "[friends]\n": true, "[friends]\ncoop_server=off\n": false} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := LoadConfig(path)
		if err != nil || c.CoopOnServer() != want {
			t.Errorf("%q: on server %v (%v)", text, c.CoopOnServer(), err)
		}
	}
}

// T-1311: Co-op falls back to the PC host whenever no world service answers the first request (owner: "if the service is down
// the game falls back to PC host"). Before, only 404 did: the live Funnel answered 501 to POST /friends/world/request (its file
// site, no route yet) and a stopped service answers 502 through the proxy, and both ended Co-op with "could not be started".
func TestWorldRequestFallsBackWhenNoWorldServiceAnswers(t *testing.T) {
	for _, code := range []int{404, 405, 501, 502, 503, 504} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "<html>not here</html>", code)
		}))
		client := &SocialClient{BaseURL: srv.URL, FriendKey: "k", TesterID: "HH-AAAA"}
		_, err := WorldFlow{Client: client}.Run(context.Background(), 2, false)
		srv.Close()
		if !errors.Is(err, ErrNoWorldServer) {
			t.Fatalf("http %d must fall back to the PC host (ErrNoWorldServer), got %v", code, err)
		}
	}
	// nothing listening at all (service and proxy down)
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL
	dead.Close()
	if _, err := (WorldFlow{Client: &SocialClient{BaseURL: url, FriendKey: "k", TesterID: "HH-AAAA"}}).Run(context.Background(), 2, false); !errors.Is(err, ErrNoWorldServer) {
		t.Fatalf("no server must fall back to the PC host, got %v", err)
	}
	// a real server error stays an error (no silent PC host when the world service itself failed)
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"boom"}`, 500)
	}))
	defer broken.Close()
	if _, err := (WorldFlow{Client: &SocialClient{BaseURL: broken.URL, FriendKey: "k", TesterID: "HH-AAAA"}}).Run(context.Background(), 2, false); err == nil || errors.Is(err, ErrNoWorldServer) {
		t.Fatalf("http 500 must stay an error, got %v", err)
	}
	// a cancelled launcher is not a fallback either
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { time.Sleep(50 * time.Millisecond) }))
	defer slow.Close()
	if _, err := (WorldFlow{Client: &SocialClient{BaseURL: slow.URL, FriendKey: "k", TesterID: "HH-AAAA"}}).Run(ctx, 2, false); errors.Is(err, ErrNoWorldServer) {
		t.Fatalf("a cancelled request must not fall back, got %v", err)
	}
}
