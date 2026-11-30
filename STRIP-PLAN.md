# LCC Launcher: strip plan

Goal (owner order 2026-11-30): turn the Hex & Haggle launcher (launcher-go, 1.7.5) into a stand-alone, AI-customisable project
called "LCC Launcher" that keeps all its functionality. Every place with custom data must be clear. Core, UI, network, social, game
bridge and platform code are separated. Read INVENTORY.md first: it lists what exists today. This plan only designs the strip.
Nothing in source-copy/ was changed.

Effort numbers below are planning estimates, not measured. Unit: "session" = one worker run of about 2 to 4 hours including its
tests; the owner or Jarvis review comes on top (about 30 min per step).

## 1. Principles

1. One behaviour change per step. A step moves or renames code and must leave every test green. Behaviour changes come after the
   layout is clean.
2. No game name in code. Every value from INVENTORY section 3 comes from one config file (section 3 below) or from a bridge.
3. The test harness stays alive after every step (fakegame, fake-social, proof-server, proof-update, world-proof).
4. Dependency direction is one way: core <- update, network <- social <- app <- ui. platform and gamebridge depend only on core.
   Nothing depends on ui. A package that breaks the rule fails a small `go list` check (step 3).
5. Features that belong to one game (tutorial, badges, XP, bots, plugins, checklist) become optional modules switched on in the
   config. A product that does not use them compiles and runs without them.

## 2. Target layout

```
LCC-Launcher/
  cmd/
    lcc-launcher/            main: parses CLI, loads config, builds the app, starts the UI
    lcc-testkit/             fakegame, fakesocial, proofserver, proofupdate, worldproof (one folder each)
  internal/
    core/                    config, paths, install marker and rules, instance guard, disk space, logging, versions, ini
    update/                  manifest, signature, download, verify, stage and swap, plugins, launcher self-update, progress model
    network/                 http client, API error type, auth header, register and machine id, run notes upload, world flow
    social/                  presence loop, players, friends, invites, chat, sessions, queue, player rows
    progress/                OPTIONAL game feature: tutorial chapters, gate, badges, XP, server mirror
    gamebridge/              interface Bridge + godot/ (first), unity/ and unreal/ (stubs and notes)
    app/                     orchestration that today lives in app.go: startup, ensureLatest, play, after-game steps
    ui/                      canvas, layout, theme and branding, texts and languages, screens (install, play, social, profile)
    platform/                windows/ (win32, GDI window, shortcuts, registry, defender notes), linux/ (gioui window, portal, desktop entry, font)
  config/
    lcc.config.json          the ONE product config (shipped, embedded)
    lcc.config.schema.json   JSON schema, used by the loader and by agents
  server/                    Python reference server (update host, social API, worlds, relay), driven by the same config values
  docs/                      integration guides, protocol docs (copied from docs/tech)
  CLAUDE.md GEMINI.md GPT.md AGENTS.md INVENTORY.md STRIP-PLAN.md
```

Module name: `lcclauncher` (placeholder, see open question Q3). Go 1.27, gioui v0.10.3, godbus v5.2.2 stay.

### 2.1 What each module owns

| Module | Owns | Must not know |
|---|---|---|
| core | Config struct and loader, user settings file, directories per OS, install.json, path rules, MoveTree, instance guard, disk space, logger, version compare, ini helpers | HTTP, UI, game name |
| update | Manifest, FileEntry, Client, signature check, download with resume, verify, stage, swap, recovery, plugin check, self-update, DownloadProgress and its text | UI, social, game files other than what the manifest lists |
| network | Client with base URL and key header, APIError, Register, RunUploader, WorldFlow, world texts | UI, friends, which game |
| social | PresenceLoop, Players, Friends, Invites, Chat, Sessions, QueueRunner, InviteFlow, list building | UI drawing, game args |
| progress | Tutorial, Gate, Badges, XP, SyncProgress | everything else (optional) |
| gamebridge | Bridge interface and Godot implementation: executable names, args, status file, user dir, override files, environment, progress file names, notes root | UI, network |
| app | the flows: startup, update then play, after game steps (read progress, leave session, upload notes) | drawing |
| ui | drawing, layout, hit testing, texts, theme, screens | business rules (asks app) |
| platform | everything that differs per OS: window, dirs, shortcuts, uninstall entry, process list, machine id, folder picker | product rules |

### 2.2 The Bridge interface (draft)

```go
type Bridge interface {
    Name() string                                  // "godot", "unity", "unreal", "custom"
    GameExe(goos string) string                    // from config product.game_exe
    UserDir() string                               // where the game keeps user files (Godot app_userdata/<project name>)
    StatusPath() string                            // launcher_status.json equivalent
    ReadStatus(path string) (Status, error)        // {Status idle|in_game|hosting, Join json}
    LaunchArgs(req LaunchRequest) []string         // solo, coop+players, host, join, tutorial, extra from config
    PrepareLaunch(gameDir string, hw Hardware) error // Godot: write override.cfg thread cap
    Env(base []string, gameDir string) []string    // Linux: LD_LIBRARY_PATH
    ProgressFiles() ProgressFiles                  // names of tutorial, achievements, xp files (empty = feature off)
    NotesRoot(gameDir string) string               // folder of run notes to upload
}
```

LaunchRequest carries Mode (solo|coop), Players, Host bool, Join JSON, Tutorial chapter, CoopHost. Godot today produces:
`--friends-run`, then `--solo` or `--coop [--players=N]`, `--host`, `--join <json>`, `--tutorial [chapter]`, `--coop-host=X`.
Every arg name moves into config (bridge.args) so a new game with other flags needs no Go change when it follows the same shape.

## 3. The one config file

Two files, never mixed:

1. Product config (this section): lcc.config.json. Shipped with the launcher, embedded with `go:embed`, optionally overridden by a
   file next to the exe (for tests and for operators). No secrets inside. Changing it changes the product.
2. User settings: stays an INI file in the user config dir (today launcher.cfg, renamed by `paths.settings_file`). Holds only per
   user state: friend key, tester id, nickname, install dir, last play mode, co-op size. The loader keeps reading old
   launcher.cfg files (migration, step 2).

Sketch (names final, values are examples; every key has a default and is checked by the schema):

```json
{
  "schema": 1,
  "product": {
    "name": "Example Game", "short_name": "ExampleGame", "publisher": "Example Studio",
    "launcher_exe": "ExampleLauncher", "game_exe_windows": "ExampleGame.exe", "game_exe_linux": "ExampleGame.x86_64",
    "app_id": "ExampleGame", "launcher_version": "1.0.0", "id_prefix": "EG", "machine_salt": "<random per product>"
  },
  "branding": {
    "window_title": "Example Game Launcher", "title_font": "Georgia", "colors": { "bg": "#1b1612", "text": "#f3e9d2", "accent": "#d9a441" },
    "assets": { "logo": "brand/logo.png", "banner": "brand/banner.png", "icon_ico": "brand/app.ico", "font_cjk": "brand/font.otf" },
    "texts_file": "brand/texts.json", "languages": ["en", "de", "fr", "es", "pt", "no"]
  },
  "paths": {
    "app_dir_name": "ExampleGameFriends", "install_dir_windows": "%LOCALAPPDATA%/Programs/ExampleGame",
    "install_dir_linux": "~/Games/ExampleGame", "settings_file": "launcher.cfg", "log_file": "launcher.log",
    "uninstall_key": "ExampleGame", "shortcut_name": "Example Game"
  },
  "server": {
    "base_url": "https://updates.example.com", "upload_url": "", "world_url": "", "api_prefix": "/friends",
    "auth_header": "X-Friend-Key", "timeout_seconds": 15
  },
  "update": {
    "channel": "stable", "manifest_path": "/friends/manifest.json", "manifest_path_linux": "/friends/manifest-linux.json",
    "files_prefix_linux": "linux/", "launcher_path_windows": "ExampleLauncher.exe", "launcher_path_linux": "launcher/ExampleLauncher-linux-x86_64",
    "public_key": "keys/manifest-public.pem", "max_parallel": 3, "idle_timeout_seconds": 60, "always_latest": true,
    "solo_offline_ok": true
  },
  "bridge": {
    "engine": "godot", "user_dir_name": "Example Game", "status_file": "launcher_status.json",
    "progress_files": { "tutorial": "tutorial_progress.json", "achievements": "achievements.json", "xp": "player_xp.json" },
    "notes_dir": "game/notes/screenshots", "args": { "always": ["--friends-run"], "solo": ["--solo"], "coop": ["--coop"],
      "players": "--players=%d", "host": ["--host"], "join": "--join", "tutorial": "--tutorial", "coop_host": "--coop-host=%s" },
    "thread_cap": { "enabled": true, "file": "override.cfg" }, "one_instance": { "enabled": true, "fault_code": "E-101" }
  },
  "features": { "social": true, "friends": true, "worlds": true, "run_notes_upload": true, "progress": false, "plugins": false,
    "network_helper": false, "two_player_worlds": false },
  "game_data": { "tutorial_chapters": [], "badges_file": "", "coop_player_counts": [4] }
}
```

Where today's custom data goes (full list, this is the "custom data" map the owner asked for):

| Today (file or symbol) | New key |
|---|---|
| DefaultBaseURL, launcher.cfg base_url | server.base_url |
| upload_url | server.upload_url |
| world_url | server.world_url |
| "/friends" literal in 40 places | server.api_prefix |
| "X-Friend-Key" literal | server.auth_header |
| Platform.ManifestPath, FilesPrefix, LauncherPath, LauncherURL | update.* |
| public.pem (embedded) | update.public_key (embedded file) |
| GameExe names | product.game_exe_* |
| HexHaggleFriends folder name | paths.app_dir_name |
| install dir defaults | paths.install_dir_* |
| uninstall key, shortcut names, .desktop texts, DisplayName, Publisher | paths.uninstall_key, paths.shortcut_name, product.name, product.publisher |
| machineIDHashSalt, tester id regexp | product.machine_salt, product.id_prefix |
| window title, class, colours, banner, logo, icons, fonts, winres | branding.* (winres.json is generated from product and branding at build) |
| LauncherVersion var | product.launcher_version (build time -ldflags may still override) |
| the game arguments `--friends-run`, `--solo`, `--coop`, `--players=%d`, `--host`, `--join`, `--tutorial`, `--coop-host=` | bridge.args.* |
| GameStatusPath and "Hex & Haggle" user folder | bridge.user_dir_name, bridge.status_file |
| tutorial, achievements, xp file names | bridge.progress_files |
| notes/screenshots path | bridge.notes_dir |
| override.cfg thread cap | bridge.thread_cap |
| OneInstanceFaultCode | bridge.one_instance |
| TutorialChapterIDs, badges.json, CoopPlayerCounts, TwoPlayerWorldsOn | game_data.*, features.* |
| texts in four string files | branding.texts_file plus languages |
| server env vars (FRIENDS_UPLOAD_*, FRIEND_KEYS_PATH, HH_CHANNEL, HH_BADGES_JSON) | server/config.json plus the same env names kept as overrides |

Schema: lcc.config.schema.json is JSON Schema draft 2020-12 with description text on every key, defaults, and `additionalProperties:
false` so a typo fails at start with the key path in the message. The same schema is read by the AI guides.

## 4. File by file: where it goes, what changes, risk

Risk: L = move and rename only, M = needs care or new code, H = easy to break behaviour. "Step" refers to section 5.

### 4.1 internal/launcher

| Current file | New home | Change | Risk | Step |
|---|---|---|---|---|
| config.go | core/config (product) + core/settings (user ini) | split in two, constants become config keys, keep old launcher.cfg reader | M | 2 |
| platform.go | core/paths + platform/ | Platform struct built from config.update/product; XDG helpers to platform/linux; VersionMismatch to social | M | 2, 3 |
| install.go | core/install | unchanged logic; names from config | L | 3 |
| instance.go, instance_*.go | core/instance + platform process lister | game exe name from config | L | 3 |
| diskspace*.go | core/disk | move | L | 3 |
| machine_id_*.go | platform/machineid | move; salt from config | L | 3 |
| registration.go | network/register | id regexp from config | L | 3 |
| update.go (48 KB) | update/ split into manifest.go, verify.go, download.go, stage.go, selfupdate.go, plugins.go, client.go | pure file split, no logic change, then names from config | H (biggest file, most tests) | 3 |
| update_progress.go | update/progress | move | L | 3 |
| key_release.go, key_testkey.go, public.pem | update/keys | embed path from config, test key tag kept | M | 2 |
| upload.go | network/notes | notes root and header names from config | L | 3 |
| social.go (SocialClient, do) | network/client.go (HTTP part) and social/ (presence, invites, chat, session, queue) | split by concern | M | 3 |
| friends.go, player_rows.go | social/ | move | L | 3 |
| world.go | network/world | host switch args to bridge | M | 3, 4 |
| play_mode.go | gamebridge (args) + app (modes) | args from config | M | 4 |
| progress.go, tutorial.go, badges.go, xp.go, badges/*.png | progress/ | optional module, file names via bridge | M | 3, 4 |
| layout.go, tutorial_layout.go | ui/layout | move | L | 3 |
| ui_text.go, social_strings.go, install_strings.go, tutorial_strings.go | ui/text (+ texts.json loader) | strings that name the game become {{product.name}} placeholders; texts move to a JSON per language | H (about 100 KB of text, 6 languages) | 6 |
| uninstall_entry.go, uninstall_registry_windows.go | platform/windows | names from config | L | 5 |
| all *_test.go | follow their code | package moves, fixture names from config | M | each step |

### 4.2 cmd/hex-haggle-launcher (package main)

| Current file | New home | Change | Risk | Step |
|---|---|---|---|---|
| main.go | cmd/lcc-launcher/main.go | load config, build app | L | 2 |
| app.go | internal/app | startup, ensureLatest, play, registerTester, status texts: the logic; window wiring stays in ui | H (the play flow) | 3, 4 |
| canvas.go | ui/canvas | interface kept as is | L | 6 |
| window_windows.go | platform/windows/window.go | title, class, dirs from config | M | 5 |
| window_linux.go, font_linux.go, x11icon_linux.go | platform/linux | title and icon from config | M | 5 |
| window_other.go, install_other.go | platform/other | stubs, macOS placeholder | L | 5 |
| platform_linux.go, portal_linux.go | platform/linux | gameEnv moves to bridge, rest stays | L | 4, 5 |
| install_app.go, install_windows.go, install_linux.go, shortcut_windows.go, desktop.go | ui/screens/install + platform/* | screens in ui, OS actions in platform, every name from config | H (largest UI file, 30 KB, many flows) | 5, 6 |
| play_mode.go (UI), world.go (UI) | ui/screens/play | call app | L | 6 |
| social.go, social_friends.go | ui/screens/social | call social module | M | 6 |
| tutorial_app.go | ui/screens/tutorial | only when features.progress | M | 6 |
| thread_override.go | gamebridge/godot | content from config.bridge.thread_cap | L | 4 |
| throttle.go | ui/ | move | L | 6 |
| winres/, *.syso, fonts/, banner.png, logo.png | cmd/lcc-launcher/ and config assets | generated from branding at build (script) | M | 6, 9 |

### 4.3 Test tools

| Current | New | Change | Step |
|---|---|---|---|
| cmd/fakegame | cmd/lcc-testkit/fakegame | reads bridge config to find status path and exe name, still logs args and env | 8 |
| cmd/fake-social, internal/fakesocial | cmd/lcc-testkit/fakesocial | route prefix from config | 8 |
| cmd/proof-server, proof-update, world-proof | cmd/lcc-testkit/... | same | 8 |

### 4.4 Server (tools/server to server/)

| Current | Change | Risk | Step |
|---|---|---|---|
| run_upload_server.py | split by concern into modules (auth, uploads, social, sessions, progress, routes); route prefix, channel name, id prefix and allow lists from server/config.json; drop checklist routes | H (2239 lines in one class set) | 7 |
| world_manager.py, relay_hub.py, account_store.py | move; world command line template from config | M | 7 |
| checklist_store.py, new_checklist.py, badges.json | remove or move to a game plug-in folder | L | 7 |
| hh-server.sh, service examples, New-FriendKey.ps1 | rename, parametrise | L | 7 |

Question for the owner (Q5): keep the server in Python (works, standard library only) or rewrite in Go to have one language.
Recommendation: keep Python in this plan, it is the reference implementation and the guides document the protocol, so a Go server
can come later.

## 5. Steps in order, with tests and effort

Test harness for every step: `go build ./...`, `go vet ./...`, `go test ./...` on the HP (Go 1.27.3) or on any PC with Go, plus the
harness scenario of that step. Windows UI cannot run headless: from step 6 on the canvas gets a software image renderer used by
tests (draw to an image, compare to a golden file), so screens are checked without a window and without the owner's desktop.
A real window check stays a manual owner or `/demo on` job at the end (step 9).

| # | Step | What | Done when | Test with | Risk | Effort |
|---|---|---|---|---|---|---|
| 0 | Baseline | install or find Go, build the copy, run all tests, list failures that exist before any change (Linux and Windows) | baseline report with counts | `go test ./...` | L | 0.5 session |
| 1 | Rename | module `hexhagglelauncher` to the new path, program and folder names, no behaviour change; strip "hex-haggle" from cmd folder names | build green, test count equal to baseline | go test, proof-update scenario | L | 0.5 session |
| 2 | Config | write core/config (product) and settings (user), the schema, the embedded default; replace constants one group at a time (server, update, paths, product, branding); old launcher.cfg migrated | a test per group: same value comes out as before when the example config holds the old values; schema rejects typos | unit tests + proof-server install run | M | 2 sessions |
| 3 | Split the library | move files into core, update, network, social, progress as in 4.1, one package per sub step, then split update.go; add the dependency check | every sub step compiles and all moved tests pass unchanged except import paths | go test per package, then full proof run (install, update, play with fakegame) | H | 3 to 4 sessions |
| 4 | Game bridge | create gamebridge with the Bridge interface and godot/, move args, status file, user dir, override.cfg, env, progress file names, notes root; app uses only the interface | fakegame still gets the exact same argument list (golden test) and the status file loop works | golden args test, fakegame host and join scenario, invite flow with fake-social | M | 2 sessions |
| 5 | Platform | move OS code into platform/windows and platform/linux, names from config; installer, shortcuts, uninstall entry, portal | cross build for windows and linux compiles (`GOOS=windows go vet`, `GOOS=linux go vet`); uninstall registry test with the test key path | existing install tests, desktop_test, registry test | M | 2 sessions |
| 6 | UI | move canvas, layout, texts, screens into ui; texts to JSON with placeholders for product name; theme colours and assets from config; feature flags hide panels; image renderer for tests | screens render with the sample brand and with the old Hex & Haggle brand; golden images stable | golden image tests, text key coverage test (every key in every language) | H | 3 sessions |
| 7 | Server | restructure Python server, config file, route prefix, remove game only routes, keep protocol identical | the old Go client and the new one both pass against it; Python unit tests added for auth and sessions | proof-server proxying to the real Python server; world-proof against a local world manager with a fake game server | H | 3 sessions |
| 8 | Test kit | rename and re-point the five test programs, add one script `scripts/e2e` that runs: genkey, publish fake game, serve, install, self-update, play, host, join, invite, notes upload, world request | script exits 0 and prints each stage; runs on Windows and Linux | the script itself | M | 1 session |
| 9 | Packaging and docs | build scripts (windows exe with winres generated, linux binary), manifest signing script (write new, the old one was not copied), release folder layout, update the three guides to the final names, add a sample "my first game" tutorial using fakegame | an outsider (an AI agent following GEMINI.md) can brand and wire the launcher to fakegame without help; owner does one real-window look | follow the guide from a clean folder | M | 2 sessions |
| 10 | Other engines | write gamebridge/unity and gamebridge/unreal as documented stubs with the same golden test pattern; no engine runs needed | docs plus compiling stubs | go test | L | 1 session |

Total: about 20 to 22 sessions of worker time plus review, in order. Steps 3, 6 and 7 are the heavy ones and carry most of the
risk. Steps 5 and 7 can run in parallel after step 4 when two workers are allowed (they touch different folders).

## 6. How to test each step with the harness (detail)

- fakegame proves: the exact arguments (it logs them), the environment, the status file loop (`--host` writes hosting plus join,
  `--join` writes in_game), a game that stays alive (one-instance guard), a game that exits (after-game steps).
- fake-social and internal/fakesocial prove: presence, players, friends, invites, chat, sessions, queue, without a server.
- proof-server proves: signed manifest, wrong signature refused, resume, launcher self-update, min_version refusal, disk space
  check (proof-update `-free`), platform manifests.
- world-proof proves the server world flow against the real Python session manager.
- Python server: add pytest style tests next to it in step 7 (none exist in the copy).
- Golden files: args list per action, config round trip, rendered screens.

## 7. Risks and how the plan handles them

| Risk | Handling |
|---|---|
| The Windows GDI and Linux gioui windows differ in subtle ways | the shared canvas stays; image renderer tests; one real window check per OS at the end |
| update.go is large and subtle (stage, swap, recovery, resume) | split by file only, no logic edits, tests moved with it, proof-update run after every sub step |
| Texts: 4 string files with game names baked in, 6 languages | placeholder keys and a coverage test; machine translation is NOT trusted, translations marked `needs_review` |
| Config grows into a second code base | schema with defaults, small sections, loader tests, the guides tell agents to add keys only with schema and test |
| The manifest signing script and release scripts are outside launcher-go | write new minimal ones in step 9; document the manifest format (INVENTORY 4.4) |
| Secrets sneaking into docs or config | config holds no secrets; friend key and private signing key stay outside the repo; a grep check in the e2e script |
| Licences of fonts and libraries | fonts and libs are believed OFL, MIT, BSD or Unlicense; to be verified in step 0 (open question Q1) |
| Windows Defender and SmartScreen for a new unsigned exe | docs/tech/launcher-defender.md moves into docs; code signing is a purchase and the owner's call |

## 8. Open questions for the owner

See the report reports/jarvis/T-1369.md and the list at the end of CLAUDE.md. Short form: Q1 licence, Q2 name use "LCC Launcher",
Q3 Go module path, Q4 features to keep, Q5 server language, Q6 where the signing scripts live, Q7 Mac, Q8 public or private repo
(no repo is created by this task).
