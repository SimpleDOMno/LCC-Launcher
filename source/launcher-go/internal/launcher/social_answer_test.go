package launcher

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Regression (E2E-MP): the real friends server answers 400 "tester_id is required" to invite/answer unless the body carries
// tester_id (the fake social server never checked), so an accepted invite never took the reserved slot.
func TestAnswerInviteSendsTesterID(t *testing.T) {
	var got map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer ts.Close()
	c := &SocialClient{BaseURL: ts.URL, FriendKey: "k", TesterID: "HH-TSTB"}
	if err := c.AnswerInvite(context.Background(), "inv1", true); err != nil {
		t.Fatal(err)
	}
	if got["tester_id"] != "HH-TSTB" || got["id"] != "inv1" || got["accept"] != true {
		t.Fatalf("body = %v", got)
	}
}

// Regression (E2E-MP2 step 7): the server hands the `closed` notice out once; the launcher used to read and drop it, so a guest
// never learned that the host closed the hosted game.
func TestInvitesAndClosedReturnsClosedNotices(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"invites":[],"answers":[],"closed":[{"session":"ABC","host_tester_id":"HH-TSTA","nickname":"AlphaA"}]}`))
	}))
	defer ts.Close()
	c := &SocialClient{BaseURL: ts.URL, FriendKey: "k", TesterID: "HH-TSTB"}
	_, closed, err := c.InvitesAndClosed(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(closed) != 1 || closed[0].Nickname != "AlphaA" || closed[0].Session != "ABC" {
		t.Fatalf("closed = %+v", closed)
	}
}
