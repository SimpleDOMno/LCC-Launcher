# LCC Launcher: inventory of the source copy

Source: launcher-go/ of the game repo, the Hex & Haggle game repository, launcher 1.7.5, Go 1.27.
Copy: source-copy/ (git, first commit 0a265d8, content untouched). Written 2026-11-30 by a Jarvis worker for task T-1369.

Facts here were read from the copied code. Where something is a guess it says so. Secret values are never written down: keys are
named only.

## 0. Corrections to the brief (what the code really is)

- The Windows window is NOT gioui. It is raw Win32 plus GDI (window_windows.go, canvas.go, internal/winapi). Only the Linux
  window uses gioui (window_linux.go, font_linux.go). Both draw through one small canvas interface (canvas.go) so layout, colours
  and texts are shared. A stand-alone UI module has to keep that split or replace both with one toolkit.
- Almost all logic sits in ONE Go package, internal/launcher (about 35 files, no sub packages), and the screens sit in package main
  (cmd/hex-haggle-launcher, about 30 files). The Go module is still named `hexhagglelauncher`.
- The game talks to the launcher only through the command line, one status file and the user folder files listed in section 4.
  There is no pipe, socket or environment variable between them (the launcher sets only LD_LIBRARY_PATH on Linux).
- No Go toolchain is installed on this PC (GTX 1080 tower), so nothing was compiled here. The HP main PC has Go 1.27.3 at
  C:\AgentWorkspace\go-toolchain-1.27.3 (rulebook section 3). Compile check is the first step of the execution plan.
- The old Godot launcher folder (launcher/ in the game repo) is legacy. Not copied, not ported.

## 1. What was copied (source-copy/, 166 files)

| Folder | Content |
|---|---|
| launcher-go/ | the whole Go project: cmd/, internal/, assets/, go.mod, go.sum, launcher.cfg.example, .gitignore |
| tools/server/ | run_upload_server.py (update manifest host, uploads, social API), world_manager.py (server worlds), relay_hub.py (relay), account_store.py, checklist_store.py, new_checklist.py, badges.json, hh-server.sh, New-FriendKey.ps1, three .example files |
| docs/tech/ | launcher-installer.md, launcher-linux.md, launcher-defender.md, launcher-progress.md, launcher-social.md, launcher-social-contract-1.3.0.md |

Not copied on purpose: tools/server/site (friends website), tools/server/checklists, release scripts (New-UpdateManifest.ps1 and
release-*.sh live outside tools/server; the manifest format is documented in section 5 instead). The signing script is a gap: see
open question Q6 in STRIP-PLAN.md.

## 2. Packages and files with their job

### 2.1 cmd/ (programs)

| Program | Job | Test harness? |
|---|---|---|
| cmd/hex-haggle-launcher | the launcher itself (package main, all screens) | no |
| cmd/fakegame | stands in for HexAndHaggle(.exe/.x86_64): logs args and env, writes launcher_status.json, stays alive | yes, keep |
| cmd/fake-social | serves internal/fakesocial on 127.0.0.1:8799 for screenshots | yes, keep |
| cmd/proof-server | makes a throwaway RSA test key, publishes a fake game plus signed manifest, serves them, proxies other /friends/* calls to a social backend (default 127.0.0.1:8790) | yes, keep |
| cmd/proof-update | drives the update client against a proof server (url, root, pub key, platform, free bytes) | yes, keep |
| cmd/world-proof | runs the server world flow against a real session manager, writes the join spec | yes, keep |

### 2.2 cmd/hex-haggle-launcher (package main)

| File | Job |
|---|---|
| main.go | entry: `--finish-uninstall` branch, else runLauncher(), startup errors to a message box |
| app.go | runLauncher (dirs, launcher.cfg load/save, window, update client wiring), startup/beginNormal, ensureLatest (check, update, self-update restart), play (gates, one-instance check, thread override, delete stale status, start game, wait, upload runs, sync progress), registerTester, status texts |
| canvas.go | drawing surface shared by Windows and Linux; colours are COLORREF 0x00BBGGRR |
| window_windows.go | Win32 window, message loop, GDI canvas, platformDirs, prepareGameCommand, error box, LauncherVersion related shortcuts |
| window_linux.go, font_linux.go, x11icon_linux.go | gioui window, CJK font (embedded subset of Noto Sans CJK SC, OFL), X11 icon |
| window_other.go, install_other.go | stubs for other OS (macOS not supported yet) |
| platform_linux.go | prepareGameCommand with LD_LIBRARY_PATH and own process group, desktop entry after install, open run folder via xdg-open, UI language from locale |
| portal_linux.go | xdg-desktop-portal folder picker through D-Bus (godbus) |
| install_app.go | installer screens: choose folder, install, move, uninstall, portable mode; CLI flags |
| install_windows.go, install_linux.go | default install dir, folder picker, shortcuts, uninstall execution |
| shortcut_windows.go | Desktop and Start Menu .lnk files through COM |
| desktop.go | Linux .desktop entry text (with an Uninstall action) |
| play_mode.go | Solo/Co-op chooser and co-op size chooser (UI side), saves to launcher.cfg |
| world.go | UI side of the server world request (progress text, errors) |
| social.go, social_friends.go | social panels: Invite, Sessions, Queue, Chat, Profile, friends, badges grid, name popup |
| tutorial_app.go | tutorial screen, starts a chapter in the game |
| thread_override.go | writes override.cfg (Godot worker pool size) into the game folder before each start |
| throttle.go | repaint throttle with a fake clock for tests |
| winres/, rsrc_windows_amd64.syso | Windows icon, version info (1.7.5.0), manifest |
| fonts/, banner.png, logo.png | UI assets embedded in the exe |
| *_test.go | tests for the above (about 17 files) |

### 2.3 internal/launcher (the library, one package)

| File | Job | Group in the strip plan |
|---|---|---|
| config.go | launcher.cfg reader and writer ([friends] section), DefaultBaseURL, Config struct | core |
| platform.go | Platform (manifest path, game exe, launcher self-update path per OS), XDG dirs, VersionMismatch, PlatformTag | core + platform |
| install.go | install.json marker, install path rules, MoveTree with progress, uninstall plan | core |
| instance*.go | "one game per PC" check by process list (fault code E-101) | core |
| diskspace*.go | free space check with a 512 MB margin | core |
| machine_id_*.go, registration.go | machine id per OS, salted hash, POST /friends/register, tester id pattern | network |
| update.go | signed manifest, delta/pack download, verify, stage, swap, plugins, launcher self-update, optional network helper | update |
| update_progress.go | one progress model for the whole update (total, speed, time left) | update |
| key_release.go, key_testkey.go, public.pem | embeds the manifest verification public key (release or test key by build tag testkey) | update |
| upload.go | zips a finished run folder and uploads it (X-Friend-Key, X-Run-Name); pending retry | network |
| social.go | SocialClient (HTTP with X-Friend-Key), presence loop, invites, chat, session/queue runners, GameStatus file reader | network + social |
| friends.go | friends, requests, mute/block, list building for the Invite panel | social |
| player_rows.go | per player row summary and action | social |
| world.go | server world request/poll/join (WorldFlow), co-op host switch (server or pc) | network |
| play_mode.go | solo/coop args, co-op player counts (2 is switched off by TwoPlayerWorldsOn=false) | game-bridge |
| progress.go, tutorial.go, badges.go, xp.go + badges/ | tutorial chapters, badges, XP, mirrored to the server; the tutorial gate | progress (game specific, optional) |
| layout.go, tutorial_layout.go | pure layout and hit testing | ui |
| ui_text.go, social_strings.go, install_strings.go, tutorial_strings.go | all texts (install_strings has 6+ languages, others English) | ui |
| uninstall_entry.go, uninstall_registry_windows.go | Windows Add/Remove Programs entry (HKCU), user data folders list | platform |
| *_test.go | about 25 test files, plus latest_*_test.go, t1295/t1324/t1342 task tests | tests |

### 2.4 internal/winapi, internal/fakesocial

- internal/winapi: Win32 helpers (user32, gdi32, kernel32 calls) for the Windows window. Windows only.
- internal/fakesocial/fake.go: in memory fake of the social API (players, friends, sessions, queue, chat). Used by fake-social
  and tests. Keep as the social test double.

### 2.5 Server side (tools/server, Python, standard library only)

| File | Job |
|---|---|
| run_upload_server.py | one HTTP server (ThreadingHTTPServer, 2239 lines): friend key auth, rate limits, run uploads, registration, presence, players, friends, invites, chat with logging and reports, sessions and slots, wait queue, progress store, relay and punch routes, world routes. Default 127.0.0.1:8766 |
| world_manager.py | starts and stops game server processes (one per world), ports, STUN, punch, status files |
| relay_hub.py | WebSocket relay for players who cannot connect directly |
| account_store.py | per tester account data for worlds |
| checklist_store.py, new_checklist.py | tester checklist feature (game specific, drop) |
| badges.json | allow list of badge ids and chapter ids (override HH_BADGES_JSON) |
| hh-server.sh, *.service.example, server-config.example.json | run scripts and systemd units; server-config.json holds max_sessions, relay_bytes_per_second and the worlds section |
| New-FriendKey.ps1 | adds a friend key to friend-keys.json on the server over ssh (prints it once) |

The update manifest itself and the files are served as static files by a second small web server on the host (hh-share, outside
this copy); the Funnel routes /friends/* go to the Python server.

## 3. Hex & Haggle specific values (names only)

Values are in the copied code. Secret VALUES are not listed. "Where" gives file and symbol.

### 3.1 Naming and branding

| Value | Where |
|---|---|
| product name "Hex & Haggle", window title "Hex & Haggle Launcher", Windows class "HexHaggleFriendsLauncher" | window_windows.go, window_linux.go, canvas.go (title text 46 px Georgia), many texts |
| launcher file names HexHaggleLauncher.exe, HexHaggleLauncher-linux-x86_64 | platform.go, install_app.go, shortcut_windows.go |
| game file names HexAndHaggle.exe, HexAndHaggle.x86_64 | platform.go |
| app data folder HexHaggleFriends (config and data, Windows LOCALAPPDATA, Linux XDG) | window_windows.go, platform.go, uninstall_entry.go |
| default install dir %LOCALAPPDATA%\Programs\HexHaggle, ~/Games/HexHaggle | install_windows.go, install_linux.go |
| uninstall registry key name HexHaggle, DisplayName and Publisher "Hex & Haggle" | uninstall_entry.go |
| shortcut names "Hex & Haggle.lnk", .desktop name and comment | shortcut_windows.go, install_windows.go, desktop.go |
| machine id hash salt "HexHaggleFriendsRegistration:v1:" | registration.go |
| tester id pattern ^HH-[A-HJ-NP-Z2-9]{4}$ | registration.go |
| Go module name hexhagglelauncher | go.mod and every import |
| icons and art: assets/app-icon.ico, hex-haggle.ico, banner.png, logo.png, winres/icon.ico, badges/*.png (17 badge images) | assets/, cmd/.../, internal/launcher/badges |
| Windows version info (1.7.5.0, product name, company) | winres/winres.json |
| launcher version 1.7.5 (var LauncherVersion, set with -ldflags -X main.LauncherVersion) | app.go |
| UI languages for install texts, English only for social/tutorial texts | install_strings.go, ui_text.go, social_strings.go |

### 3.2 Servers, URLs, ports

| Value | Where |
|---|---|
| DefaultBaseURL (the owner's Tailscale Funnel host name, a private server address: see report "secrets found in the copy") | config.go, launcher.cfg.example, docs/tech/launcher-social.md |
| upload URL = base + /friends/upload | config.go |
| world URL (launcher.cfg world_url, default = base URL) | config.go, world.go |
| social API prefix /friends/ (about 40 routes, section 6) | social.go, friends.go, world.go, progress.go, registration.go |
| manifest paths /friends/manifest.json and /friends/manifest-linux.json (+ .sig) | platform.go |
| launcher self-update paths launcher/HexHaggleLauncher-linux-x86_64 and HexHaggleLauncher.exe, FilesPrefix "linux/" | platform.go |
| server listen 127.0.0.1:8766 (FRIENDS_UPLOAD_HOST, FRIENDS_UPLOAD_PORT), proof server 8790, fake social 8799 | run_upload_server.py, cmd/ |
| a LAN test address in a comment of cmd/world-proof (private address) | cmd/world-proof/main.go |

### 3.3 Keys and signing (names only)

- Manifest verification public key: internal/launcher/public.pem (RSA, public, embedded; safe to keep, must be replaced by the
  new product's key). Test key public_test.pem is generated by proof-server genkey and git-ignored.
- Release signing private key: held on the update host, never in this copy (manifest signing script not copied).
- Friend key: per user secret in launcher.cfg (friend_key), sent as header X-Friend-Key; server side list friend-keys.json
  (FRIEND_KEYS_PATH). Created with New-FriendKey.ps1.
- Plugin signing key for .hhplugin files: only on the update host (the launcher verifies plugin signatures with the same
  embedded public key path; see update.go verifyPlugins).

### 3.4 Game specific features inside the launcher

- Tutorial: chapter ids basics, care, curses, town (TutorialChapterIDs), the tutorial gate that locks Play.
- Badges (17 ids in badges.json and badges/*.png), XP and level, profile panel.
- Co-op sizes 2 and 4 (2 switched off by TwoPlayerWorldsOn=false), co-op host switch server or pc, bot slots in sessions.
- Plugin list in the manifest (tester_shot plugin of the game).
- hh-net.exe optional network helper and the network protocol number in the manifest (NetHelperPath).
- Tester run notes upload (run folders under game/notes/screenshots).

## 4. Data contracts with the game

### 4.1 Command line the launcher gives the game

Always first: `--friends-run`. Then, depending on the action:

| Argument | Set by | Meaning for the game (src/core/net/launcher_link.gd and neighbours) |
|---|---|---|
| `--solo` | PlayModeArgs, Solo button | offline career (also accepted by the game: `--offline`, `--mode=solo`) |
| `--coop` | PlayModeArgs, PlayModeArgsFor | online co-op (also `--mode=coop`) |
| `--players=2` or `--players=4` | PlayModeArgsFor, HostArgsFor | size of the online world |
| `--host` | HostArgs | start as listen-server host and write the join spec to the status file |
| `--join <json>` | JoinArgs | join the spec: {"type":"host","steam_id":..,"lan":".."} or {"type":"server","session":"<code>"}; also `--join=<json>` |
| `--tutorial` and `--tutorial <chapter>` | TutorialArgs | start the tutorial, optionally one chapter |
| `--coop-host=server` or `--coop-host=pc` | CoopHostArg, on EVERY start | where the co-op world runs |
| `--shop-name=<name>` | read by the game (T-1220), not set by this launcher version | names the online shop |
| `--allow-second-instance`, `--server`, `--dedicated` | not set by the launcher | game side guard and server mode |

### 4.2 Files

| File | Direction | Format and fields |
|---|---|---|
| user://launcher_status.json (Windows %APPDATA%\Godot\app_userdata\Hex & Haggle\, Linux $XDG_DATA_HOME/godot/app_userdata/Hex & Haggle/) | game writes, launcher reads every 2 s and deletes before start | {"status":"idle\|in_game\|hosting","join":{...}} atomic rewrite on change. The folder name is the Godot project name config/name |
| override.cfg next to the game exe | launcher writes before each start | Godot project override: [threading] worker_pool/max_threads=N, N from safeWorkerThreads(cpu threads) |
| tutorial_progress.json (game user dir) | both: launcher mirrors with server | chapters map chapter id to finish time |
| achievements.json (game user dir) | both | badge id to unlock time |
| player_xp.json (game user dir) | game writes, launcher reads | level and XP |
| game/version.json (install root) | launcher writes after a successful update | installedRecord: version, files (path to sha256), plugins, network_protocol, stats (size, mtime) |
| game/packs.json | launcher delivers (as a normal manifest file), game reads | modular pack list, format number, packs array (src/core/packs/pack_set.gd) |
| game/notes/screenshots/runN/ (png, screenshots.csv, log) | game writes via tester_shot plugin, launcher zips | uploaded as <date>_runN.zip; HasNotes needs a png or CSV rows |
| install.json (install root) | launcher | marker: schema, dir, launcher_version, launcher name, shortcuts |
| launcher.cfg (config dir) | launcher | [friends] base_url, upload_url, friend_key, tester_id, nickname, install_dir, tutorial_override, play_mode, coop_players, coop_host, world_url |
| launcher.log (data dir) | launcher | update errors and swap fallbacks, last 256 KB go into every run upload |
| pending-uploads/, uploaded-runs.json (data dir) | launcher | retry queue and done list for run uploads |

### 4.3 Environment variables

- Read by the launcher: LOCALAPPDATA, APPDATA, COMPUTERNAME (Windows); XDG_DATA_HOME, XDG_CONFIG_HOME, HOME, DISPLAY,
  WAYLAND_DISPLAY, LANG family (Linux); HH_DESKTOP_DIR (test hook, shortcut folder); HH_HARNESS_ROOT, HH_HARNESS_URL (test harness).
- Set by the launcher for the game: LD_LIBRARY_PATH (Linux only, game folder first, for the Steam and GodotSteam libraries).
- Read by the server: FRIENDS_UPLOAD_HOST, FRIENDS_UPLOAD_PORT, FRIENDS_UPLOAD_ROOT, FRIEND_KEYS_PATH, FRIENDS_REGISTRATION_DAILY_LIMIT,
  HH_CHANNEL (default "testing"), HH_BADGES_JSON.
- No pipes, no sockets, no registry reads between launcher and game. The launcher WRITES one Windows registry key (HKCU
  Uninstall\HexHaggle) for the uninstall entry.

### 4.4 Update manifest and pack format

JSON file, served at base + ManifestPath, signed by a detached signature at the same path + ".sig" (RSA, SHA-256, verified with the
embedded public key before anything is parsed; update.go verifySignature).

```
{ "version": "0.3.49", "channel": "...",
  "files":   [ { "path", "size", "sha256", "pack"?, "label"?, "optional"? } ],
  "plugins": [ { "id", "version", "file", "size", "sha256", "signature_file" } ],
  "launcher":{ "min_version", "download_url", "version", "path", "size", "sha256" },
  "network": { "protocol": N, "version": "..." } }
```

Signature: RSA-3072 key, PKCS#1 v1.5, SHA-256 over the exact manifest bytes (the client refuses any other key size). The
channel field must be the literal "friends" today (manifestEntries in update.go): a hard coded custom value that becomes the config
key update.channel. The name version.json is reserved for install metadata and cannot be a manifest file. Plugins must sit at
plugins/<id>.hhplugin with plugins/<id>.hhplugin.sig next to them.

Rules the client enforces: version is MAJOR.MINOR.PATCH digits, digests are 64 hex, plugin ids are [a-z0-9_]+, paths pass
safeRelativePath (no escape out of the game folder). Files are downloaded in parallel (3), resumable with idle timeout 60 s and 5
retries, verified, staged next to the game folder, swapped in, then written to version.json. Delta patches and pack ids are
carried inside the files list (names per release script, not in this copy). Launcher self-update: when launcher.version is newer
than the running launcher and sha256 is set, the new exe is downloaded to the launcher path and the old one is swapped, the caller
restarts (ErrLauncherUpdated). launcher.min_version: a launcher below it refuses to run and shows download_url.

### 4.5 Notes upload

POST (base: upload_url), headers X-Friend-Key and X-Run-Name (run[0-9]{1,8}), body = zip of the run folder (limit 200 MB per file,
symlinks refused, launcher.log tail added). Server stores ~/demo-notes/friends/<tester>/<date>_runN.zip (FRIENDS_UPLOAD_ROOT).
Failed uploads wait in pending-uploads and retry.

### 4.6 Social, friends and world protocol

Documented in docs/tech/launcher-social.md and launcher-social-contract-1.3.0.md. Summary of routes used by the launcher (all under
/friends/, header X-Friend-Key, JSON, 15 s timeout, answers may be bare arrays or wrapped objects):

- register (machine hash to tester id), presence (POST status, game and launcher version, platform), players (GET), profile
  (nickname), invite, invites, invite/answer, friends, friend/request, friend/answer, friend/remove, mute, unmute, block, unblock,
  settings (friends only), chat (GET since seq, POST), chat/report.
- sessions (GET list with slots free, taken, reserved, bot), session/request, session/queue, session/claim, session/cancel,
  session/host, session/join, session/leave, session/end, queue (GET), queue/join, queue/leave.
- world (GET status), world/request (players, fresh): server worlds; relay/host, relay/join, relay/status, punch/register,
  punch/pending: used by the game, not by the launcher.
- progress (POST, GET progress/<id>), upload, health.

Version rule: a join is refused only on game version or network protocol mismatch, never by platform (Windows and Linux play together).

## 5. Behaviours worth keeping (they cost real bugs)

Always latest (no offline fallback except Solo with a verified install), manifest re-check at Play, one game per PC (E-101), update
stage plus swap with recovery (recoverInstall), resume of partial downloads, disk space check, install path rules (no network
drive, writable), uninstall by copy to temp and delayed delete, Windows Defender notes (docs/tech/launcher-defender.md), Linux
folder picker through the portal, thread cap override for weak CPUs, tutorial gate, presence heartbeat, reservation countdowns.

## 6. Test harness (keep all of it)

fakegame + fake-social + proof-server + proof-update + world-proof + internal/fakesocial + build tag testkey. Together they run a
full install, update, self-update, play, invite and world flow on one PC without the real server, real game or real key.
