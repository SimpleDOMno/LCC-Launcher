
## Launcher 1.3.0 contract with the game (T-993; game side is T-994)
- Game command line: `--host` starts a listen-server host straight away (used by Invite when nothing is hosting yet); `--join <json>`
  joins the spec as one argument (`{"type":"host","steam_id":...,"lan":...}` or `{"type":"server","session":"<code>"}`). Both come after `--friends-run`.
- Status file: the game writes `user://launcher_status.json` (Windows: `%APPDATA%\Godot\app_userdata\Hex & Haggle\launcher_status.json`)
  as `{"status":"idle|in_game|hosting","join":{...}}`, rewriting it whenever the status or join spec changes; `join` is absent/null when
  nobody can join yet. The launcher deletes a stale file before it starts the game, reads it every 2 s while the game runs, uses
  `status` for the presence heartbeat and, after `--host`, sends the pending invite as soon as `join` appears.
- Dedicated-server queue (join spec type `server`): `POST /friends/session/request {tester_id, kind:"new"|"join", join?}` ->
  `{status:"queued"|"ready", position}`; `GET /friends/session/queue?tester_id=` every 5 s; on `ready` `POST /friends/session/claim {tester_id}`
  -> `{session:<spec>}` and the launcher starts `--join <spec>`; Cancel calls `POST /friends/session/cancel {tester_id}` (assumed endpoint, please add to T-992).
- Answers may be a bare array or wrapped (`{"players":[]}`, `{"invites":[]}`, `{"messages":[],"chat_logged":bool,"seq":n}`); invites may carry `from_nickname`.

## Layout and sessions (owner redesign, matches T-995 server)
- Left rail (reference docs/art/refs/brand/launcher-redesign-dark-cozy.png): Play, Sessions, Invite, Queue, Chat, Profile; active entry highlighted. The main area keeps update/play content when no panel is open; panels overlay it.
- Sessions: `GET /friends/sessions` (object `{sessions:[...],max_sessions}`) every 5 s while open; slots show taken (nickname) / `reserved for <nick> m:ss` (countdown from `reserved_seconds`) / free; Join -> `POST /friends/session/join {session}` then `--join {"type":"server","session":code}`; 409 -> "choose Wait for my turn" and the Queue panel opens. The launcher calls `POST /friends/session/leave` when the game exits.
- Queue: "Wait for my turn" -> `POST /friends/queue/join`, poll `GET /friends/queue` every 5 s (position), on `assigned` take the slot with `session/join` and start the game; Cancel -> `POST /friends/queue/leave`. The all-4-games-full message is shown when `sessions` has no free slot.
- `session/request` answers `started` (launch at once) or `queued` (strip with position, Cancel -> `/friends/session/cancel`); `GET /friends/presence` is read as `{testers:[...]}` or a bare array.
- Verified against the real T-995 server (tools/server/run_upload_server.py, temp keys file) for the sessions, invite, chat and wait-queue screenshots.
