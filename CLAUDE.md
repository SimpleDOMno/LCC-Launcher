# CLAUDE.md: guide for Claude agents working on LCC Launcher

LCC Launcher is a game launcher, installer and updater (Go, Windows and Linux) with friends, invites, sessions and server worlds,
plus a Python reference server. It is the Hex & Haggle launcher (1.7.5) being turned into a stand-alone product. Today
`source-copy/` is the untouched original. Read INVENTORY.md (what exists, product specific values, contracts) and STRIP-PLAN.md
(target layout, one config file, steps) first. GEMINI.md and GPT.md hold the long function by function reference; use it when you
need exact signatures. This file is the short version.

## 1. Layout and commands

- Go project: `source-copy/launcher-go` (module `hexhagglelauncher`, Go 1.27, gioui, godbus). Library code: `internal/launcher`
  (one package). Program and screens: `cmd/hex-haggle-launcher`. The Windows window is Win32 plus GDI, the Linux window is gioui,
  both draw through `canvas.go`. Server: `source-copy/tools/server` (Python 3, standard library).
- Test harness (keep it working): `cmd/fakegame`, `cmd/fake-social`, `cmd/proof-server`, `cmd/proof-update`, `cmd/world-proof`,
  `internal/fakesocial`, build tag `testkey`.
- Check after every change: `go build ./... && go vet ./... && go test ./...` in `source-copy/launcher-go`; cross check with
  `GOOS=windows go vet ./...` and `GOOS=linux go vet ./...`. Go is not installed on the GTX 1080 PC; the HP PC has it.

## 2. The four contracts with a game

1. Command line. Always first `--friends-run`, then `--solo` or `--coop [--players=N]`, `--host`, `--join <json>`,
   `--tutorial [chapter]`, and last `--coop-host=server|pc`.
2. Status file `launcher_status.json` in the game's user folder: `{"status":"idle|in_game|hosting","join":{...}}`, atomic write,
   polled every 2 s, deleted by the launcher before each start. Godot path: `%APPDATA%\Godot\app_userdata\<project name>\` or
   `$XDG_DATA_HOME/godot/app_userdata/<project name>/`.
3. Files in the game folder and the user folder: `override.cfg` (thread cap, written by the launcher), `game/version.json` (written
   by the launcher), `game/packs.json` (read by the game), tutorial_progress.json, achievements.json, player_xp.json, run notes in
   `game/notes/screenshots/runN`.
4. Signed manifest: JSON with version, channel (the literal `friends` today), files (path, size, sha256, pack, label, optional),
   plugins, launcher (min_version, version, path, size, sha256), network (protocol, version). RSA-3072, PKCS#1 v1.5, SHA-256,
   detached `.sig`.

Social, friends, sessions, queue, world and notes upload are HTTP and JSON under `/friends/` with the header `X-Friend-Key`
(INVENTORY 4.6).

## 3. Wiring a game (Godot)

Put the names (exe, project name, folders) into the config, parse the arguments in the game, write the status file atomically, keep
the default Godot user folder (a custom user dir is not supported yet), write notes under `game/notes/screenshots`, export both
platforms, build and sign the manifest, then test with the harness first: `proof-server genkey`, `publish` with fakegame, `serve`,
and a launcher built with `-tags testkey`. Only then use the real server and key. Other engines: same four contracts. Unity writes
the status file under `Application.persistentDataPath`, Unreal under `ProjectSavedDir`; the Bridge interface (STRIP-PLAN 2.2) is
the only place that changes. Full steps: GEMINI.md section A.

## 4. Customising

Product values live in one config (`config/lcc.config.json` with its schema) after strip step 2: product, branding, paths, server,
update, bridge, features, game_data. Per user state stays in launcher.cfg (friend key, tester id, nickname, install dir, play mode).
Before step 2 the values are constants (list in INVENTORY section 3). Never search and replace the game name blindly: it sits in
registry keys, folder names and protocol fields. Texts are in four string files (the install strings carry all languages, the rest
is English). Colours are COLORREF `0x00BBGGRR`. A new screen starts with pure layout code and its tests, then texts for all
languages, then drawing; logic is called only through the modules.

## 5. Online options and updating

- Online levels, lowest first: update host only; own server with registration and friend keys; friends, presence, invites, chat;
  hosted sessions with slots and a wait queue; dedicated world servers (world manager, `--coop-host=server`); relay and UDP punch
  through for players behind routers (never ask anyone for router changes); platform lobbies later (the join spec can carry a lobby
  id). An own server in another language implements INVENTORY 4.6 and must pass the test kit.
- Updating: channels by manifest URL (key update.channel after step 2), stage folder with hard links, parallel resumable downloads,
  SHA-256 verify, swap with a `.game-previous` backup and a file by file fallback, `version.json` last. Launcher self update through
  the manifest launcher block (the `.old` exe stays until the next start); `launcher.min_version` blocks too old launchers. Signing:
  one RSA-3072 pair per product, the private key only on a trusted host, never in git or in chat. Rollback: publish the old files as
  a higher version, the client never goes down. Key rotation has no code yet (open question).

## 6. Where the main functions are (names only; details in GEMINI.md and GPT.md)

- core: `LoadConfig`, `SaveConfig`, `PlatformFor`, `CheckInstallDir`, `MoveTree`, `PlanUninstall`, `GameRunning`, `checkDiskSpace`
- update: `Client.CheckLatest`, `Client.Update`, `Client.VerifyInstalled`, `Client.PrepareOnline`, `Client.ManifestSize`,
  `verifySignature`, `manifestEntries`, `swapIn`, `selfUpdate`, `DownloadProgress`
- network: `SocialClient.do`, `Register`, `RunUploader.UploadRuns`, `WorldFlow.Run`, `RequestWorld`
- social: `PresenceLoop`, `InviteFlow`, `QueueRunner`, `SocialClient.Sessions`, `HostSession`, `JoinSession`, friends methods,
  `BuildInviteItems`
- game bridge: `PlayModeArgsFor`, `JoinArgs`, `HostArgsFor`, `TutorialArgs`, `GameStatusPath`, `ReadGameStatus`,
  `writeThreadOverride`, `prepareGameCommand`
- ui: the `layout.go` functions, `TextForLanguage`, `Tr`, `canvas.go`, `launcherWindow.play`, `launcherWindow.ensureLatest`

## 7. Rules

- Never write real keys, tokens, passwords or private server addresses into any file; name them only.
- Local git only: no remote repository, no push, no publishing.
- One change at a time, build and test after each. Do not delete working code (use a `REMOVED(<task>): <why>` block).
- Change both ends of a protocol and the docs in the same step. Tests first for new behaviour, with the fake game and the fake
  social server.
- Owner decisions are listed in STRIP-PLAN section 8 and GEMINI.md section G (licence, name use, features to keep, server language,
  signing script location, Mac, repository visibility). Ask, do not decide.
- Owner text files: UTF-8 with BOM and CRLF, human style, no double hyphen as a dash.

## 8. Recommended models (Claude, Gemini, GPT)

Names marked "verified" appear in the owner's own rule book (2026-11-30). Where a name could not be verified here, the table says
"newest ... tier": use the newest model of that tier your account offers. Check the name against your own account before you rely
on it.

| Brand | Tier | Name status |
|---|---|---|
| Claude | Opus 5.5 (top coding tier), Sonnet 5.5 (routine tier), Fable 5.2 (extra hard consult only, limited quota), newest Haiku tier (mechanical work) | Opus 5.5, Sonnet 5.5, Fable 5.2: verified. Haiku version: not verified |
| Gemini | Gemini 3.8 Flash (fast tier, the owner runs it at MEDIUM thinking), newest Pro tier (deep tier) | 3.8 Flash: verified. Pro: not verified |
| GPT | newest pro/flagship tier, newest mini/fast tier | names not verified, so no version is given |

Effort and reasoning levels: Claude low, medium, high, xhigh, max. Gemini thinking MINIMAL, LOW, MEDIUM, HIGH. GPT reasoning low,
medium, high (and xhigh where the account offers it).

| Kind of job | Claude | Gemini | GPT |
|---|---|---|---|
| Wiring a game (steps in section A, a clear checklist) | Sonnet 5.5, high | Gemini 3.8 Flash, MEDIUM, with the checklist pasted in; review the diff | newest flagship, medium |
| Network, protocol, server routes | Opus 5.5, high | newest Pro tier, HIGH; a second model reviews every hunk | newest flagship, high |
| Update, signing, install, swap, self-update (can brick installs) | Opus 5.5, xhigh; Fable 5.2 only if it fails twice | newest Pro tier, HIGH, plus an Opus 5.5 review before merge | newest flagship, high (xhigh if offered) |
| Big refactor (strip steps 3, 6, 7) | Opus 5.5, high, one package per session | newest Pro tier, HIGH, one file per turn, golden tests first | newest flagship, high, one package per task |
| UI tweaks, colours, layout numbers, screens | Sonnet 5.5, medium | Gemini 3.8 Flash, MEDIUM | newest mini/fast tier, medium |
| Texts, translations, docs | Sonnet 5.5, low or medium (Haiku tier for mechanical edits) | Gemini 3.8 Flash, LOW or MEDIUM | newest mini/fast tier, low |
| Running tests, harness scenarios, inventories, greps | newest Haiku tier or Sonnet 5.5, low | Gemini 3.8 Flash, LOW | newest mini/fast tier, low |

Owner's experience notes: Gemini code is suspect and gets a hunk by hunk review by a stronger model before merge; Gemini is good at
clear step by step jobs and inventories, bad at open ended debugging and design. Do not spend the owner's money: stay inside the
quota of the plan and never press an upgrade button.
