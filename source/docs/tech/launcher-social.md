# Launcher social: presence, nickname, invites, tester chat (owner 2026-11-12)

Owner: "we use tester ID for invite of our friends to join a session ... show active launchers and invite them ... profile icon
where player can pick a nickname ... chat icon in the launcher so testers can find out who is who and chat ... we will save this
transcript on server ... (we keep chat transcripts only in testing version, we remove saving chat logs in production version)."

## Server (update-server, existing friends receiver ~/updates/run_upload_server.py on 127.0.0.1:8766, Funnel routes /friends/*)
All requests authenticate with the tester's friend key (header `X-Friend-Key`, same keys file ~/updates/friend-keys.json) and
carry `tester_id`. JSON over HTTPS via the Funnel (https://updates.example.com).
- `POST /friends/presence` {tester_id, nickname, status: idle|in_game|hosting, game_version, launcher_version, session?: {mode, join}}
  -> heartbeat every 20 s; a tester is "online" if seen within 60 s.
- `GET /friends/presence` -> [{tester_id, nickname, status, game_version, last_seen}] (online only).
- `POST /friends/profile` {tester_id, nickname} -> nickname rules: 3-20 chars, letters/digits/space/_-., trimmed, unique
  case-insensitive (409 if taken), basic blocklist; stored in ~/updates/profiles.json.
- `POST /friends/invite` {from, to, join} -> queued for `to` (expires after 5 min); `GET /friends/invites?tester_id=` -> pending
  invites (removed when fetched or answered); `POST /friends/invite/answer` {id, accept}.
  `join` = how to connect: today `{"type":"host","steam_id":"<id>","lobby_id":"<id>","lan":"ip:24680"}` for a listen-server host (T-996, D-44: ids are JSON strings for 64-bit safety; `lobby_id` is the Steam lobby the guest joins over the Steam relay, present only when the host has Steam running; `lan` is only reachable on the same network and only answers when the host has no Steam lobby; the game also accepts raw numbers); after D-45
  `{"type":"server","session":"<code>"}`.
- `POST /friends/chat` {tester_id, text <= 300 chars} (rate limit 1 msg/s, 20/min); `GET /friends/chat?since=<seq>` -> last
  messages (keep 200 in memory/ring file).
- Transcripts: only when the server runs with `HH_CHANNEL=testing` (default for the friends test): append JSONL
  {ts, tester_id, nickname, text} to ~/updates/chat-logs/YYYY-MM-DD.jsonl. With `HH_CHANNEL=production` nothing is written to disk
  (in-memory only) and GET returns `"logged": false`.
- Response field `"chat_logged": true|false` so the launcher can show the notice.

## Launcher (Go, launcher-go)
- Profile icon (top right): nickname dialog (validation messages from the server), saved in launcher.cfg `nickname=`.
- Players icon/panel: online testers (nickname, tester id, status) refreshed every 10 s; "Invite" next to each (only when the local
  game is hosting or the player is in a session; otherwise "Invite" starts hosting first).
- Incoming invite: toast/dialog "<nickname> invites you" Accept/Decline; Accept launches the game with `--join <json or code>`.
- Chat icon: chat panel (poll every 3 s), input box, nickname shown per line; banner "Chat is saved on the test server to improve
  the game (testing builds only)" when chat_logged = true.
- Presence heartbeat while the launcher runs; status from the game (the game writes a small status file the launcher reads, or the
  launcher marks in_game while the game process runs).
- Must keep T-905/T-953/T-976 behaviour; no flicker (double buffered); strings localisable.

## Game
- Accepts `--join <spec>` on the command line and joins the given host/session directly (listen server via Steam id/LAN address
  today; D-45 server session later). Writes `user://launcher_status.json` {status, session join spec} for the launcher.

## Server capacity and queue (owner 2026-11-12)
The dedicated game server is capped (owner 2026-11-12: 4 games / 16 players): `max_sessions` in `~/updates/server-config.json` (default 4 concurrent
4-player sessions, re-read on every call). Active sessions are tracked in memory; until D-45 they are registered through these routes.
- `POST /friends/session/request` {tester_id, kind: "new"|"join", join?} -> `{status:"started", session:{type:"server",session:<code>}}`
  or `{status:"queued", position}`. kind "join" needs `join.session` of an active session (404 otherwise) and uses no slot.
- `GET /friends/session/queue?tester_id=` -> `{status: "none"|"queued"|"ready", position?, session?, claim_seconds?}`. The launcher polls
  every 5 s; a queued tester with no request/poll for 15 s drops out.
- When a slot frees, the first queued tester becomes `ready` and the slot is reserved for 60 s; `POST /friends/session/claim`
  {tester_id} -> `{status:"started", session}`. Unclaimed after 60 s: reservation released, next in line.
- `POST /friends/session/end` {session}: called by the game server when a session closes; frees the slot (any valid friend key).
New requests never jump ahead of queued testers.
Owner 2026-11-12: max 4 games / 16 players on update-server; capacity estimate ~11-12 games, the rest is reserved for our test runs. Raise `max_sessions` in the config only with the owner's OK.

## Session slots, reservations and the player wait queue (T-995, owner 2026-11-12)
Owner: a hosted game shows as reserved while invited players have not joined; if 2 of 3 invited join and 1 slot is free, the first
player in the wait list gets it (invited or not), but a slot stays reserved for an invitee until they join, decline or the invite expires.
Model: every game-server session (created via `POST /friends/session/request kind=new`, or after a queue claim) has 4 player slots
`{state: taken|reserved|free, tester_id, nickname, reserved_until}`; the host is in slot 1. Join spec stays `{"type":"server","session":"<code>"}`
(launcher contract 1.3.0: `--join <json>`).
Rules:
- `POST /friends/invite` {from, to, join} by a player who is in a session reserves the first free slot for `to` (409 if the session is full or
  `to` already has a slot) and replaces `join` by the session spec. Response adds `session` and `slot`. Without a session it behaves as before.
- Reserved until: the invitee joins (`POST /friends/session/join` or `POST /friends/invite/answer` accept=true -> `taken`), declines
  (accept=false) or the invite expires (default 300 s, `invite_ttl_seconds` in server-config.json, re-read on every call). A pending invite is
  never given to the wait queue.
- A freed slot (decline, expiry, leave, assigned player timed out) goes to the first `waiting` tester: status `assigned`, slot `reserved` for
  60 s; if they do not join, they are removed and the slot moves to the next in line. A new join into a free slot is only possible when nobody waits.
- Taking a slot removes the tester from the wait queue. The host leaving passes host to the first taken player; no taken player left -> session ends.
- Wait-queue members who miss polls for 15 s drop (assigned members have their 60 s instead). `max_sessions` and the game-capacity queue are unchanged.
Endpoints (friend key, `tester_id` must match the key; limits as other session routes):
- `GET /friends/sessions?tester_id=` -> `{"sessions":[{session, host_tester_id, host_nickname, slots:[{state, tester_id?, nickname?, reserved_seconds?}], free_slots}], "max_sessions":n}` (active sessions only).
- `POST /friends/session/join` {tester_id, session} -> `{ok, session:<view>}`; 404 unknown session, 409 no free slot. Only a free slot or your own reservation.
  The game server may report on behalf of a player with optional `"player":"<tester_id>"` (any valid key, like session/end).
- `POST /friends/session/leave` {tester_id, player?} -> `{ok}` (404 when not in a session); frees the slot and feeds the queue.
- `POST /friends/queue/join` {tester_id} -> `{status:"waiting",position}` or `{status:"assigned",session:<spec>,claim_seconds}` (409 when already in a session).
- `GET /friends/queue?tester_id=` -> `{status:"none"|"waiting"|"assigned", position?, session?, claim_seconds?}`; poll every 5 s (this keeps the spot).
- `POST /friends/queue/leave` {tester_id} -> `{ok, left}` (releases an assigned slot).
- `POST /friends/session/cancel` {tester_id} -> `{ok, cancelled}`: leaves the game-capacity queue (`/friends/session/queue`, the launcher 1.3.0 Cancel
  button) and gives back a reserved, unclaimed game slot. Not the same as `queue/leave` (player wait queue).

## Hosted sessions (listen server on a player's PC, T-999)
Owner rules (2026-11-12) apply to games hosted on a player's own PC exactly like dedicated sessions: 4 slots taken / reserved / free, a freed slot
goes to the first player in the wait queue (invited or not).
- `POST /friends/session/host` {tester_id, join} registers a session of `kind:"hosted"` owned by the tester (host in slot 1, `join` = the game's
  join spec from `launcher_status.json`). Calling it again refreshes the spec; a host that was a guest elsewhere leaves that slot and the wait queue.
  It does NOT count against `max_sessions` (dedicated/cloud servers only). 400 when `join` is not a non-empty object.
- `GET /friends/sessions` lists every active session with `kind: "server"|"hosted"`; hosted entries carry `join` (the host spec).
- Invites by a host with a hosted session reserve a slot like server sessions (`session`, `slot` in the response); the invite's `join` is the host spec.
  Wait-queue assignment returns `{status:"assigned", session:<host spec>, session_id:<code>, kind}`; the launcher takes the slot with `session/join` by
  `session_id`, then starts `--join <host spec>`.
- Closing: the host calling `POST /friends/session/leave` (or `/session/end` with the session code; only the host, 403 otherwise) closes the whole session
  (no hand-over: the listen server dies with its host). Guests with a slot or reservation get a notice in `GET /friends/invites` -> `closed: [{session, host_tester_id, nickname}]`;
  their pending invites vanish. A hosted session also closes when the host's presence is older than 60 s (launcher heartbeat is every 20 s).
- Launcher: when `launcher_status.json` says `hosting` with a join spec, the launcher calls `session/host` once (before the invite goes out); it re-registers
  after the game exits and restarts. On game exit it calls `session/leave` (closes the session for the host, frees the slot for a guest). Sessions panel
  Join on a hosted row = `session/join`, then `--join <host spec>`. Accepting a host invite also remembers the slot so the exit leaves it.


## Friends (T-1015, owner 2026-11-12: "how do we befriend a user?")
Befriend from the chat (click a nickname -> Add friend), from the Invite panel (small Add friend icon next to a stranger) or by tester ID in the Profile panel.
Server state: `friends.json` next to `profiles.json` (atomic writes). Same `X-Friend-Key` auth, rate limits and 8 KB body cap as the other routes.
- `POST /friends/friend/request` {tester_id, to | to_nickname} -> `{ok, friends:false, id}`; when the other side already asked, both become friends (`friends:true`). Duplicate = same id. Requests expire after 14 days. 404 unknown, 403 when blocked either way, 409 already friends.
- `GET /friends/friends?tester_id=` -> `{friends:[{tester_id,nickname,online,status}], incoming:[{id,from,nickname}], outgoing, muted:[{tester_id,nickname}], blocked, settings:{friends_only}}`.
- `POST /friends/friend/answer` {tester_id, id, accept}; `POST /friends/friend/remove` {tester_id, other}.
- `GET /friends/invites` additionally returns `friend_requests:[{id,from,nickname}]` once per request (the launcher shows a dialog Accept/Decline).
- `POST /friends/mute|unmute` {tester_id, other}: hides their chat for the caller only (filter on `GET /friends/chat`). `POST /friends/block|unblock`: block also mutes, removes the friendship and open requests/invites, refuses their invites and friend requests, and hides both testers from each other's online list.
- `POST /friends/settings` {tester_id, friends_only}: when true, only friends may invite me, reserve a slot for me or join my hosted session (`session/join`); others get 403 `"friends only"` (launcher text: "This player only accepts friends - send a friend request first.").
- `POST /friends/chat/report` {tester_id, seq, reason <= 200}: testing channel appends `{ts, reporter, seq, reported, text, reason}` to `chat-logs/reports.jsonl`; production only logs reporter/reported/seq/reason (no text).
Launcher: Invite panel lists Friends (online first, offline greyed with no actions) then "Other testers online". Session rows have no top-right button: each free chip is a green "Join free slot" button (session/join then --join, 409 -> wait queue offer), a slot reserved for me is the amber "Your slot - join" chip, reserved-for-others and taken chips are inert, a full session shows the link "Full - wait for my turn" at the end of the summary line (queue/join). Idle rows keep Invite. Invite, Sessions, Chat and Profile lists scroll (mouse wheel, slim scrollbar, click on the track jumps). Layout and hit-testing: `internal/launcher/layout.go`, `friends.go`.
Shots: docs/tech/shots/t1015-*.png.
