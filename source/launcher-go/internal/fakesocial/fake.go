// Package fakesocial is an in-memory stand-in for the /friends/* social API (docs/tech/launcher-social.md), used by tests and screenshots.
package fakesocial

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
)

type Server struct {
	mu             sync.Mutex
	Players        []map[string]any
	Invites        map[string][]map[string]any // by recipient
	Chat           []map[string]any
	Seq            int64
	ChatLogged     bool
	Nicknames      map[string]string
	QueuePos       int // >0: request answers queued with this position, each queue poll decrements
	Claimed        int
	Cancelled      int
	Posted         []string // "path body" log of POSTs
	SessionSpec    string
	Sessions       []map[string]any
	WaitPos        int // >0: waiting at this position, each GET /friends/queue decrements; 0 -> assigned
	WaitJoined     int
	WaitLeft       int
	Closed         []map[string]any // closed-game notices handed out once by GET /friends/invites
	JoinFull       bool             // session/join answers 409
	Joined         []string
	Left           int
	HostedSpecs    []string         // bodies' join specs of POST /friends/session/host (JSON text)
	HostedBots     []float64        // T-1324: the "bots" of each POST /friends/session/host
	Friends        []map[string]any // GET /friends/friends -> friends
	Incoming       []map[string]any // pending incoming friend requests
	FreshReqs      []map[string]any // friend requests handed out once by GET /friends/invites (friend_requests)
	Muted, Blocked []map[string]any
	FriendsOnly    bool              // my own setting, echoed by GET /friends/friends
	RefuseInvite   map[string]string // invite target tester id -> error text answered with 403 (e.g. "friends only")
	RequestedTo    []string
	Reports        []string // bodies of POST /friends/chat/report
	HostedAssign   string   // non-empty (a join spec JSON): the wait queue assigns this hosted session (session_id HOST01)
	// T-1305 server worlds: WorldOff answers 404 (no worlds on this server); WorldFull answers "full"; WorldStarting polls
	// answer "starting" before "ready" with WorldSpec; WorldRequests counts POST /friends/world/request.
	WorldOff      bool
	WorldFull     bool
	WorldStarting int
	WorldSpec     string
	WorldRequests int
}

func New() *Server {
	return &Server{Invites: map[string][]map[string]any{}, Nicknames: map[string]string{}, ChatLogged: true, SessionSpec: `{"type":"server","session":"ABC123"}`}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/friends/", s.serve)
	return mux
}

func write(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func str(v any) string { s, _ := v.(string); return s }

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var body map[string]any
	if r.Method == "POST" {
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := json.Marshal(body)
		s.Posted = append(s.Posted, r.URL.Path+" "+string(raw))
	}
	id := r.URL.Query().Get("tester_id")
	switch r.URL.Path {
	case "/friends/presence":
		if r.Method == "GET" {
			write(w, 200, s.Players)
			return
		}
		write(w, 200, map[string]any{"ok": true})
	case "/friends/profile":
		n := strings.TrimSpace(str(body["nickname"]))
		for t, v := range s.Nicknames {
			if strings.EqualFold(v, n) && t != str(body["tester_id"]) {
				write(w, 409, map[string]any{"error": "That nickname is already taken"})
				return
			}
		}
		if len(n) < 3 || len(n) > 20 {
			write(w, 400, map[string]any{"error": "Nickname must be 3-20 characters"})
			return
		}
		s.Nicknames[str(body["tester_id"])] = n
		write(w, 200, map[string]any{"ok": true, "nickname": n})
	case "/friends/friends":
		fl := func(l []map[string]any) []map[string]any {
			if l == nil {
				return []map[string]any{}
			}
			return l
		}
		write(w, 200, map[string]any{"friends": fl(s.Friends), "incoming": fl(s.Incoming), "outgoing": []any{}, "muted": fl(s.Muted), "blocked": fl(s.Blocked),
			"settings": map[string]any{"friends_only": s.FriendsOnly}})
	case "/friends/friend/request":
		to := str(body["to"])
		if to == "" {
			to = "nick:" + str(body["to_nickname"])
		}
		s.RequestedTo = append(s.RequestedTo, to)
		write(w, 200, map[string]any{"ok": true, "friends": false})
	case "/friends/friend/answer":
		acc, _ := body["accept"].(bool)
		for i, rq := range s.Incoming {
			if rq["id"] == body["id"] {
				if acc {
					s.Friends = append(s.Friends, map[string]any{"tester_id": rq["from"], "nickname": rq["nickname"], "online": false, "status": "offline"})
				}
				s.Incoming = append(s.Incoming[:i], s.Incoming[i+1:]...)
				break
			}
		}
		write(w, 200, map[string]any{"ok": true, "accepted": acc})
	case "/friends/friend/remove":
		kept := s.Friends[:0]
		for _, f := range s.Friends {
			if f["tester_id"] != body["other"] {
				kept = append(kept, f)
			}
		}
		s.Friends = kept
		write(w, 200, map[string]any{"ok": true})
	case "/friends/mute", "/friends/block":
		list := &s.Muted
		if r.URL.Path == "/friends/block" {
			list = &s.Blocked
		}
		nick := body["other"]
		for _, pl := range s.Players {
			if pl["tester_id"] == body["other"] {
				nick = pl["nickname"]
			}
		}
		*list = append(*list, map[string]any{"tester_id": body["other"], "nickname": nick})
		write(w, 200, map[string]any{"ok": true})
	case "/friends/unmute", "/friends/unblock":
		list := &s.Muted
		if r.URL.Path == "/friends/unblock" {
			list = &s.Blocked
		}
		kept := (*list)[:0]
		for _, pr := range *list {
			if pr["tester_id"] != body["other"] {
				kept = append(kept, pr)
			}
		}
		*list = kept
		write(w, 200, map[string]any{"ok": true})
	case "/friends/settings":
		s.FriendsOnly, _ = body["friends_only"].(bool)
		write(w, 200, map[string]any{"ok": true})
	case "/friends/chat/report":
		raw, _ := json.Marshal(body)
		s.Reports = append(s.Reports, string(raw))
		write(w, 200, map[string]any{"ok": true})
	case "/friends/invite":
		to := str(body["to"])
		if msg, ok := s.RefuseInvite[to]; ok {
			write(w, 403, map[string]any{"error": msg})
			return
		}
		s.Invites[to] = append(s.Invites[to], map[string]any{"id": "inv1", "from": body["from"], "from_nickname": "Sender", "join": body["join"]})
		write(w, 200, map[string]any{"ok": true})
	case "/friends/invites":
		list := s.Invites[id]
		delete(s.Invites, id)
		if list == nil {
			list = []map[string]any{}
		}
		if len(s.Closed) > 0 || len(s.FreshReqs) > 0 {
			c, fr := s.Closed, s.FreshReqs
			s.Closed, s.FreshReqs = nil, nil
			write(w, 200, map[string]any{"invites": list, "closed": c, "friend_requests": fr})
			return
		}
		write(w, 200, list)
	case "/friends/invite/answer":
		write(w, 200, map[string]any{"ok": true})
	case "/friends/chat":
		if r.Method == "POST" {
			s.Seq++
			s.Chat = append(s.Chat, map[string]any{"seq": s.Seq, "tester_id": body["tester_id"], "nickname": s.Nicknames[str(body["tester_id"])], "text": body["text"]})
			write(w, 200, map[string]any{"ok": true})
			return
		}
		var since int64
		for _, ch := range r.URL.Query().Get("since") {
			since = since*10 + int64(ch-'0')
		}
		out := []map[string]any{}
		for _, m := range s.Chat {
			var seq int64
			switch v := m["seq"].(type) {
			case int64:
				seq = v
			case int:
				seq = int64(v)
			}
			hidden := false
			for _, set := range [][]map[string]any{s.Muted, s.Blocked} {
				for _, pr := range set {
					if pr["tester_id"] == m["tester_id"] {
						hidden = true
					}
				}
			}
			if seq > since && !hidden {
				out = append(out, m)
			}
		}
		write(w, 200, map[string]any{"messages": out, "chat_logged": s.ChatLogged, "seq": s.Seq})
	case "/friends/session/request":
		if s.QueuePos > 0 {
			write(w, 200, map[string]any{"status": "queued", "position": s.QueuePos})
			return
		}
		write(w, 200, map[string]any{"status": "started", "session": json.RawMessage(s.SessionSpec)})
	case "/friends/session/queue":
		s.QueuePos--
		if s.QueuePos > 0 {
			write(w, 200, map[string]any{"status": "queued", "position": s.QueuePos})
			return
		}
		write(w, 200, map[string]any{"status": "ready"})
	case "/friends/session/claim":
		s.Claimed++
		write(w, 200, map[string]any{"status": "ready", "session": json.RawMessage(s.SessionSpec)})
	case "/friends/session/cancel":
		s.Cancelled++
		write(w, 200, map[string]any{"ok": true})
	case "/friends/sessions":
		list := s.Sessions
		if list == nil {
			list = []map[string]any{}
		}
		write(w, 200, map[string]any{"sessions": list, "max_sessions": 4})
	case "/friends/session/join":
		if s.JoinFull {
			write(w, 409, map[string]any{"error": "no free slot"})
			return
		}
		s.Joined = append(s.Joined, str(body["session"]))
		write(w, 200, map[string]any{"ok": true})
	case "/friends/session/host":
		j, _ := json.Marshal(body["join"])
		s.HostedSpecs = append(s.HostedSpecs, string(j))
		bots, _ := body["bots"].(float64)
		s.HostedBots = append(s.HostedBots, bots)
		write(w, 200, map[string]any{"ok": true})
	case "/friends/session/leave":
		s.Left++
		write(w, 200, map[string]any{"ok": true})
	case "/friends/queue/join":
		s.WaitJoined++
		if s.WaitPos > 0 {
			write(w, 200, map[string]any{"status": "waiting", "position": s.WaitPos})
			return
		}
		if s.HostedAssign != "" {
			write(w, 200, map[string]any{"status": "assigned", "kind": "hosted", "session_id": "HOST01", "session": json.RawMessage(s.HostedAssign)})
			return
		}
		write(w, 200, map[string]any{"status": "assigned", "session": "ABC123"})
	case "/friends/queue":
		s.WaitPos--
		if s.WaitPos > 0 {
			write(w, 200, map[string]any{"status": "waiting", "position": s.WaitPos})
			return
		}
		if s.HostedAssign != "" {
			write(w, 200, map[string]any{"status": "assigned", "kind": "hosted", "session_id": "HOST01", "session": json.RawMessage(s.HostedAssign)})
			return
		}
		write(w, 200, map[string]any{"status": "assigned", "session": "ABC123"})
	case "/friends/queue/leave":
		s.WaitLeft++
		write(w, 200, map[string]any{"ok": true})
	case "/friends/world/request", "/friends/world":
		if s.WorldOff {
			write(w, 404, map[string]any{"error": "this server runs no worlds"})
			return
		}
		if r.URL.Path == "/friends/world/request" {
			s.WorldRequests++
		}
		if s.WorldFull {
			write(w, 200, map[string]any{"status": "full", "max_worlds": 4})
			return
		}
		if s.WorldStarting > 0 {
			s.WorldStarting--
			write(w, 200, map[string]any{"status": "starting", "world": "WRLD22", "retry_seconds": 1})
			return
		}
		write(w, 200, map[string]any{"status": "ready", "world": "WRLD22", "session": json.RawMessage(s.WorldSpec)})
	default:
		write(w, 404, map[string]any{"error": "not found"})
	}
}

// With runs f while holding the server lock (tests change or read fields through it).
func (s *Server) With(f func()) { s.mu.Lock(); defer s.mu.Unlock(); f() }
