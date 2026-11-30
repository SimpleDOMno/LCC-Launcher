# GEMINI.md: guide for Gemini agents working on LCC Launcher

You are a Gemini model working on LCC Launcher, a game launcher and updater written in Go with a Python reference server. This
file is your complete instruction. It is long on purpose: it describes every important function so you do not have to guess.
Read these files in this order before any change: this file, INVENTORY.md, STRIP-PLAN.md. Then open only the files your task names.

## 0. How you work here (read twice)

1. Work in small steps. One change, then build and test, then the next change. Never edit more than one file between two test runs.
2. Before you use a function, a type, a file name or a config key, check that it exists: `grep -rn "FunctionName" source-copy/launcher-go`.
   Never invent names. If the name is not in this guide and not found by grep, stop and ask.
3. Before you edit a file, read the part you change (the whole function, not only the line). Keep the existing style: tabs, short
   comments that explain WHY.
4. Say first which files you will touch and why. After the change, show the commands you ran and their real output. Never write
   "tests pass" without the output.
5. Do not delete working code. Do not rename protocol fields, files or arguments without changing both sides and the docs.
6. Do not touch anything outside this folder. Do not create repositories, do not push, do not publish.
7. Never write a real key, token, password or private server address in any file. Use names like `<friend key>`.
8. If a task needs a decision of the owner (section G), stop and list the question. Do not choose.
9. If two attempts at the same fix fail, stop and report the exact error output. A stronger model takes over.
10. Your code is reviewed hunk by hunk by a stronger model before it is merged. Make the diff small and easy to read.
11. Plain text only in documents: no emoji, no double hyphen as a dash. Owner text files: UTF-8 with BOM and CRLF.

## 1. What this project is

LCC Launcher is a game launcher and updater with friends, invites, sessions and server worlds. It started as the launcher of the
game Hex & Haggle (Go, launcher 1.7.5) and is being turned into a stand-alone product that any game can use. A player gets one
small program that installs the game, keeps it up to date from a signed manifest, starts it, shows who is online, and passes
invites and join information to the game.

State today: source-copy/ holds an untouched copy of the Hex & Haggle launcher, its Python server and its docs. The strip plan
(STRIP-PLAN.md) describes how it becomes the stand-alone layout. Nothing is refactored yet. This guide describes the code as it
is now and tells you where each part will live ("Target: module"). Read INVENTORY.md (what exists, which values are product
specific, which contracts exist) and STRIP-PLAN.md (the order of work) before you change anything.

Where things are:

| Path | What |
|---|---|
| source-copy/launcher-go | the Go project (module `hexhagglelauncher`, Go 1.27, gioui v0.10.3, godbus v5.2.2) |
| source-copy/launcher-go/internal/launcher | all library code, one package |
| source-copy/launcher-go/cmd/hex-haggle-launcher | the program: window, screens, installer (package main) |
| source-copy/launcher-go/cmd/fakegame, fake-social, proof-server, proof-update, world-proof | the test harness |
| source-copy/tools/server | the Python server (update host helper, social API, worlds, relay) |
| source-copy/docs/tech | the old protocol and platform notes |

Windows window: raw Win32 and GDI. Linux window: gioui. Both draw through canvas.go. (The task brief said gioui everywhere; the code
says otherwise.)

## 2. Commands

Go is not installed on every PC (not on the GTX 1080 PC where this was written; the HP main PC has Go 1.27.3 in
C:\AgentWorkspace\go-toolchain-1.27.3). Run these inside `source-copy/launcher-go`:

```
go build ./...
go vet ./...
go test ./...
GOOS=windows go vet ./...          (cross check, Linux or Windows host)
GOOS=linux go vet ./...
go build -tags testkey ./cmd/hex-haggle-launcher     (launcher that trusts the throwaway test key)
go run ./cmd/proof-server genkey  -dir D
go run ./cmd/proof-server publish -dir D -platform windows -version 0.1.98 -game-dir G
go run ./cmd/proof-server serve   -dir D -addr 127.0.0.1:8790 -social http://127.0.0.1:8799
go run ./cmd/fake-social 127.0.0.1:8799
go run ./cmd/proof-update -url http://127.0.0.1:8790 -root R -pub D/test-public.pem
```

The Linux build of the window needs the system libraries that gioui needs (X11 or Wayland development packages); see the gioui
documentation. The Windows build needs no C compiler. Tests for Windows only files run only on Windows. Never run the real
launcher against the real server from a test.

Server (Python 3, standard library only), from source-copy/tools/server:
`FRIENDS_UPLOAD_PORT=8766 FRIEND_KEYS_PATH=./friend-keys.json FRIENDS_UPLOAD_ROOT=./uploads python run_upload_server.py`.
Create a test key file by hand with throwaway values; never reuse a real key.

## 3. Recommended models (Claude, Gemini, GPT)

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

## A. Wiring the launcher into a game

The launcher and the game meet in exactly four places (INVENTORY.md section 4): the command line, one status file, the files in
the game's user folder, and the signed update manifest with the game files. A game is "wired" when all four work.

### A1. Godot, step by step

Use the fake game first (cmd/fakegame) as the reference of what the launcher expects, then replace it by the real game.

1. Pick the names. Decide the game folder layout inside the install root: `<install root>/game/<GameExe>` plus the `.pck`, libraries
   and data. The manifest lists paths relative to `game/`. Windows exe name and Linux binary name go to product.game_exe_windows
   and product.game_exe_linux (today HexAndHaggle.exe and HexAndHaggle.x86_64).
2. Match the Godot project name. The launcher finds the status file in the Godot user folder, which Godot derives from
   `application/config/name` in project.godot: Windows `%APPDATA%\Godot\app_userdata\<name>\`, Linux
   `$XDG_DATA_HOME/godot/app_userdata/<name>/`. Put the exact name into bridge.user_dir_name. If the game sets a custom user dir
   (`application/config/use_custom_user_dir`) the path is different: the current code does NOT support that, step 4 of the strip
   plan adds it to the Godot bridge. Until then keep the default user folder.
3. Parse the command line in the game. Godot gives `OS.get_cmdline_args()` (and `get_cmdline_user_args()` after `--`). Implement
   the contract of INVENTORY 4.1. A reference implementation is `LauncherLink.parse_args` in the Hex & Haggle repo
   (src/core/net/launcher_link.gd); the rules are: `--friends-run` marks a start from the launcher (the game's tutorial argument parser treats `--friends-run` and
   `--launcher` as "started from the launcher"), `--solo` or `--coop`, `--players=N`, `--host`, `--join <json>` or `--join=<json>`, `--tutorial
   [chapter]`, `--coop-host=server|pc`. Unknown arguments must be ignored, never fatal. A join spec that cannot be parsed must give
   an "invite could not be read" message and not crash.
4. Write the status file. Path `user://launcher_status.json`. Content `{"status":"idle"|"in_game"|"hosting","join":{...}}`. Write it
   atomically (write `launcher_status.json.tmp`, then rename) every time the status or the join spec changes. `join` is absent or
   null while nobody can join. A host game writes `hosting` and the spec as soon as the listen server is up: the launcher polls every
   2 seconds and sends the pending invite when `join` appears. The launcher deletes a stale file before each start, so the game
   must write a fresh one at startup (at least `idle`).
5. Join spec format. The launcher treats it as opaque JSON and passes it unchanged. The examples used in tests are
   `{"type":"host","steam_id":..., "lan":"127.0.0.1:24680"}` and `{"type":"server","session":"<code>"}`. Your game defines its
   own types, the server only stores the JSON.
6. Honour `override.cfg`. Godot reads it from the folder of the executable at start. The launcher writes
   `[threading] worker_pool/max_threads=N` before each start (bridge.thread_cap). If you do not want that, set
   bridge.thread_cap.enabled to false. Do not put other settings in a file the launcher overwrites.
7. Notes (optional). If testers should send run notes: the game writes each run into `game/notes/screenshots/run1`, `run2` ... with
   png files and a `screenshots.csv`. The launcher snapshots the folder names before the start, and after the game exits it uploads
   every new `runN` folder. Set bridge.notes_dir. Turn off with features.run_notes_upload=false.
8. Progress files (optional). tutorial_progress.json, achievements.json and player_xp.json in the user folder are mirrored with the
   server (features.progress). A game without them sets features.progress=false. Formats: INVENTORY 4.2.
9. One instance. The launcher refuses to start the game while a process named GameExe runs (fault code E-101). Your game's own
   guard must either be off or accept the `--allow-second-instance` argument for tests.
10. Build the first release. Export the game for Windows and Linux into a folder. Compute size and SHA-256 per file, write the
    manifest (INVENTORY 4.4), sign the exact bytes with the RSA-3072 release key (PKCS#1 v1.5, SHA-256), write the signature as
    `<manifest>.sig`. `proof-server publish` does this for a test key and shows the exact output; copy its logic for the
    production script. Publish: manifest, signature, `<version>/<files>` on the update host.
11. Test with the harness before any real server: `proof-server genkey`, `proof-server publish` with the fake game, `proof-server
    serve`, build the launcher with the `testkey` tag and the proof URL in the config, run the launcher, install, press Play,
    check fakegame logged the expected arguments. Only then switch the config to the real server and the real public key.

### A2. Other engines (outline)

Everything above except steps 2 and 6 is engine independent: the engine reads the command line, writes a status JSON to a known
path, and ships files in a manifest. The Bridge interface (STRIP-PLAN section 2.2) is the single place that changes.

- Unity: arguments arrive in `System.Environment.GetCommandLineArgs()`. Status file path: `Application.persistentDataPath`
  (Windows `%USERPROFILE%\AppData\LocalLow\<company>\<product>\`, Linux `~/.config/unity3d/<company>/<product>/`). The bridge needs
  `UserDir()` for that. No override.cfg: use the thread settings of Unity (`-job-worker-count N` is a Unity argument, so PrepareLaunch
  returns extra args instead of writing a file). Exe name `<product>.exe` with a `_Data` folder: list every file in the manifest.
- Unreal: arguments arrive in `FCommandLine`. Status file in `FPaths::ProjectSavedDir()`. Packaged builds have a large folder
  with `.pak` files: use pack entries (FileEntry.Pack) so progress text names them. The exe is `<Project>/Binaries/Win64/<Project>.exe`:
  put `game_exe_windows` as that relative path (the bridge must then set the working directory).
- Custom engine or native game: implement the four contracts the same way. The status file can also be replaced by a named pipe
  in a later bridge; the Bridge interface hides it from the rest.

## B. Customising

### B1. Branding (product name, logo, colours)

Everything the player sees as a name comes from config `product` and `branding` after step 2 and 6 of the strip plan. Before
those steps, the strings are in four files: internal/launcher/ui_text.go, social_strings.go, install_strings.go (all
languages) and tutorial_strings.go, plus constants in app.go (title text in canvas.go line "Hex & Haggle", 46 pt). Rules:

1. Never search and replace the game name blindly. Names appear inside file paths, registry keys and protocol fields (INVENTORY 3.1)
   where a change breaks existing installs. Change one group at a time and run `go test ./...`.
2. Colours: constants `col*` in the UI files, COLORREF order is blue green red (`0x00BBGGRR`), not RGB.
3. Images: logo.png, banner.png, app icon files, Windows resource (winres.json produces the .syso; re-generate it after an icon or
   version change). Badge images in internal/launcher/badges are game content.
4. Fonts: the Linux build embeds a Noto Sans CJK SC subset for Chinese, Japanese and Korean characters from `fonts/cjk-chars.txt`.
   New characters in texts need that list extended and the subset rebuilt.
5. Languages: install strings carry the full table, the other string files are English only today. A new language is a new column
   in install_strings.go (until the JSON texts of step 6 exist). Mark machine translated text as needs review.

### B2. Config values (what to change for a new product)

Server URLs (server.*), update paths (update.*), install and data folder names (paths.*), executable names (product.*), manifest
public key (update.public_key), identifiers (product.id_prefix, product.machine_salt), feature switches (features.*), game
arguments and files (bridge.*). Full table: STRIP-PLAN.md section 3. Always add a key to lcc.config.schema.json with a default and
a description when you add a key to the loader, and add a test that proves the default equals the old behaviour.

### B3. Screens

Screens are drawn by the shared canvas. To add a panel: (1) add pure layout and hit testing to layout.go style code with a unit
test, (2) add texts for every language, (3) draw it in the UI file for that area (social.go for social panels, install_app.go for
installer screens), (4) call business logic only through the module (update, network, social), never from drawing code, (5) add a
golden image test once step 6 exists. The left rail entries are Play, Sessions, Invite, Queue, Chat, Profile.

## C. Online and network gaming integration options

Pick the lowest level that gives you what you need. Each level builds on the previous one.

1. Update host only. Static file server for the manifest, signature and game files. No account, no social. Set features.social
   and features.worlds to false, keep base_url. The launcher still self-updates, verifies and plays solo.
2. Own update host plus accounts. Add the Python server (`server/`): registration by machine hash gives a tester id and friend key;
   the key authenticates every call (`X-Friend-Key`). Add keys with New-FriendKey.ps1 or the account route. Rate limits and a daily
   registration limit are in the server.
3. Friends and presence. Heartbeat every 20 seconds, players list, friends with requests, mute and block, invites with a join
   spec, chat with reporting. The game only has to write the status file and understand the join spec.
4. Sessions and queue. Players host a listen server on their PC (`--host`), the launcher registers it (`HostSession`) so invites
   reserve slots and the Sessions list shows it with slots (free, taken, reserved with countdown, bot). A wait queue gives the next
   free slot to the first waiting player. Version rule: join is refused only when game version or network protocol differ.
5. Dedicated servers and a world list. The server's world manager starts one game process per world (config `worlds`: command,
   ports, maximum worlds and players), the launcher asks `world/request` and receives a join spec of type server; the game then
   connects to the server itself. Co-op host switch `--coop-host=server|pc` lets the product fall back to a PC host when no world
   service answers (404, 405, 501, 502, 503, 504, network error).
6. Relay and punch through. For players behind home routers without port forwarding (a hard rule of the owner: never ask for router
   changes). The server offers UDP hole punching rendezvous (`/friends/punch/register`, `/friends/punch/pending`) and a WebSocket
   relay (`/friends/relay/host`, `/friends/relay/join`) as the last resort. These are used by the GAME, not the launcher; the launcher
   only makes sure the optional network helper module and the right network protocol are installed (`PrepareOnline`).
7. Steam or another platform later. The join spec can carry a lobby id (`steam_id` in the example). The launcher stays the same.
   Launcher self update must be switched off inside a store package (Flatpak, Steam): set update.self_update=false (planned key,
   today `SelfPath` empty).
8. Own server in another language. Implement the routes in INVENTORY 4.6 and the manifest format. The test kit
   (proof-server, fake-social, world-proof) is the acceptance test: your server must pass the same scenarios.

Security basics for every level: HTTPS in front (a tunnel or a reverse proxy; the Python server listens on 127.0.0.1), keep the
release signing key off the web host and off this repository, hash only what you need from the PC (the machine id is salted and
hashed), never log friend keys.

## D. Updating

### D1. Channels

The manifest names a channel. Today the client accepts only the literal `friends` (manifestEntries): a stable key update.channel
comes in step 2, with one manifest URL per channel (for example /friends/manifest.json for stable and /friends/beta/manifest.json
for beta, chosen by a setting of the user or of the build). Different channels use different version folders on the host.

### D2. What an update run does (so you can reason about failures)

1. Fetch manifest and signature, verify the signature, validate every path.
2. A newer launcher in the manifest wins first: download, check size and SHA-256, rename the running exe to `.old`, put the new
   exe in place, return `ErrLauncherUpdated`; the app starts the new exe and exits. The `.old` file is removed at the next start.
3. Refuse when `launcher.min_version` is above the running launcher (the player must download the launcher by hand from
   `download_url`).
4. Build a stage folder from the installed game (hard links when the volume supports them, else a copy) so unchanged files are not
   downloaded again, download the changed files with up to 3 in parallel, resume `.part` files, retry up to 5 times, stop when
   no bytes arrive for 60 seconds.
5. Check free disk space (needed bytes plus a 512 MB margin) before the download.
6. Verify every file hash, then swap the stage folder in. If the folder cannot be renamed (a handle is open) move file by file and
   park old files as `.hhold`. `version.json` is written last. The old folder is kept as `.game-previous` during the swap; at the start of the next
   update `recoverInstall` puts it back when the game folder is missing, or removes it when the new folder is complete.
7. The launcher shows one progress bar for the whole run (total size, speed, time left).

### D3. Signing and key handling

One RSA-3072 key pair per product. The public key is embedded in the launcher (update.public_key). The private key signs each
manifest on a trusted host only (never on the web server, never in git, never in a chat). Rotating the key means a launcher
release signed with the OLD key that carries the NEW public key, then the first manifest signed with the new key. Plan this
before the first public release; today there is no key rollover code (open question).

### D4. Rollback

There is no downgrade path in the client (always latest, `versionNewer` only goes up). A rollback means publishing the previous
files as a NEW higher version number. Never edit a published version folder. Keep the last known good version folder for one
release. For the launcher itself: publish the old build as a higher launcher version.

### D5. Releasing a launcher update

1. Raise the launcher version (config product.launcher_version or `-ldflags "-X main.LauncherVersion=1.7.6"`), keep it in sync
   with winres.json.
2. Build both platforms, test with the proof server (install, self-update from the previous launcher, play).
3. Copy the launcher files to the update host, then publish a manifest with `launcher.version`, `path`, `size`, `sha256`; sign;
   check the live manifest and the launcher hash from outside; only then tell users.
4. Raise `launcher.min_version` only when the old launcher cannot work any more (it blocks old launchers that cannot self update).

## E. Rules every agent follows in this project

- Never write real keys, tokens, passwords or private server addresses into any file. Name them only.
- Change one thing at a time, run `go build ./... && go vet ./... && go test ./...` after each change and read the failures.
- Do not delete working code. If something must go, leave a commented block `REMOVED(<task>): <why>`.
- Do not change protocol field names, file names or argument names without changing both ends and the docs in the same step.
- Add a test for every new behaviour. Use the fake game and fake social server, never the real ones.
- Text files for the owner: UTF-8 with BOM and CRLF line endings. Human writing style, no double hyphen used as a dash.

## Function reference (current code in source-copy/launcher-go)

How to read an entry: `Name(signature)`, then Inputs, Output, Side effects, Custom data. "Custom data" says where product specific
values enter; after step 2 of STRIP-PLAN.md those come from config/lcc.config.json. "Target" is the module the code moves to. All
functions are in package `launcher` (internal/launcher) unless a file is named. Errors are returned, never panicked, unless noted.
Contexts carry the timeout: callers pass `context.WithTimeout`.

### R1. Configuration and paths (target: core)

- `LoadConfig(path string) (Config, error)` in config.go.
  Inputs: path of launcher.cfg. Output: Config with defaults filled (BaseURL, UploadURL derived from BaseURL when empty). A missing
  file is not an error (defaults returned). Side effects: reads the file, only the `[friends]` section counts, lines starting with
  `;` or `#` are comments, an unparsable line returns an error that names the line number. Custom data: DefaultBaseURL; the key
  names base_url, upload_url, friend_key, tester_id, nickname, play_mode, coop_players, coop_host, coop_server (old name),
  world_url, tutorial_override, install_dir.
- `SaveConfig(path string, c Config) error`. Writes the same keys atomically (temp file then rename, mode 0600), creates the
  folder (0700). Escapes backslashes and quotes (`iniEscape`) so Windows paths round trip. Only writes optional keys when set.
- `DefaultConfig() Config`. BaseURL = DefaultBaseURL, UploadURL = DefaultBaseURL + "/friends/upload".
- `Config.CoopOnServer() bool`, `Config.WorldBaseURL() string` (world_url, else BaseURL). `NormalizeCoopHost(v) string` maps
  anything but "pc" to "server". `CoopHostArg(host) string` gives `--coop-host=<server|pc>` (custom data: the argument name).
- `PlatformFor(goos string) Platform`, `CurrentPlatform() Platform` in platform.go. Output: Name ("windows"|"linux", sent to the
  server), ManifestPath, FilesPrefix, GameExe, LauncherPath, LauncherURL, ExecFiles. This is the main per OS custom data table:
  /friends/manifest.json, /friends/manifest-linux.json, "linux/", HexAndHaggle.exe, HexAndHaggle.x86_64, HexHaggleLauncher.exe,
  launcher/HexHaggleLauncher-linux-x86_64.
- `XDGDataHome()`, `XDGConfigHome()`: Linux base dirs, relative values ignored. `LinuxDirs() (configDir, dataDir, installDir)`:
  config and data under "HexHaggleFriends" (custom data: the folder name).
- `VersionMismatch(mine, theirs) string` and `VersionMismatchTr(lang, mine, theirs)`: empty when equal or one is unknown. The platform
  never matters. `PlatformTag(p) string`: "Win" or "Linux".
- `platformDirs() (configDir, dataDir, installDir string, err error)` in window_windows.go and window_linux.go (package main):
  Windows uses %LOCALAPPDATA%\HexHaggleFriends and \install under it. Custom data: the folder name.
- `NewMarker`, `ReadMarker`, `WriteMarker` (install.go): install.json in the install folder, fields schema, dir,
  launcher_version, launcher (file name), shortcuts. A launcher is "installed" when the marker next to its exe names it.
- `CheckInstallDir(dir string, r PathRules) (warning string, err error)`: returns an error for a folder that must not be used and a warning for one to use with care. PathRules holds GOOS, the Downloads
  folder and the home folder (a game folder inside Downloads or at the home root is warned about). Checks writability by creating and
  removing a probe file. Side effect: may create the folder (and removes only what it created).
- `MoveTree(src, dst string, progress MoveProgress) error`: same volume rename, else copy with SHA-256 verification then delete the
  source; resumable. Never touches files in dst that are not part of src. Used by the installer "move" action.
- `PlanUninstall(dir) UninstallPlan`, `RunUninstall(p, skip map[string]bool) (left int, err error)`: removes only files the
  launcher owns, then empty folders; returns how many foreign files were left. `UserDataFolders(goos, home, env)` lists the user
  data folders the uninstall may offer to purge (custom data: folder names including the game's own user folder).
- `BuildUninstallEntry(dir, launcherName, gameVersion, sizeBytes) UninstallEntry` and `UninstallKeyForDir(dir)`: the Windows
  Add or Remove Programs entry. Custom data: UninstallKeyName "HexHaggle", DisplayName, Publisher.
- `OtherGameRunning(procs, gameExe, self) bool`, `GameRunning() bool`, `SetProcessListerForTest(f)`: one game per PC. Reads the
  OS process list (Windows snapshot, Linux /proc). Custom data: GameExe, OneInstanceFaultCode "E-101".
- `checkDiskSpace(free freeFn, root string, need int64) error` with a 512 MB margin; `humanBytes`.
- `MachineID() (string, error)`, `HashMachineID(id) string` (SHA-256 of salt + id; custom data: machineIDHashSalt).

### R2. Update (target: update)

- `type Client struct` in update.go. Fields: BaseURL, InstallRoot, Version, LauncherVersion, SelfPath (empty disables self
  update), Platform, PublicKeyPEM (default: embedded key), HTTP, IdleReadTimeout (default 60 s), Status func(string), Progress
  func(DownloadProgress), LogPath, SwapRetryDelay, MaxParallel (default 3), WantOptional []string, FreeBytes (test hook).
  Custom data: everything here comes from config; the embedded key comes from key_release.go or key_testkey.go (build tag
  `testkey`).
- `(c *Client) CheckLatest(ctx) (upToDate bool, target string, err error)`. Downloads the manifest and its .sig only. upToDate is
  true when no newer launcher is offered and the installed game version equals the manifest version and all files verify
  (using version.json stats as a shortcut) and plugins verify. No side effects except HTTP GETs.
- `(c *Client) Update(ctx) error`. Full flow, named steps for errors: fetch manifest, stage current install, download, disk
  space, verify, activate. Self update first (newer launcher in manifest: `ErrLauncherUpdated` is returned, caller restarts).
  Refuses when `launcher.min_version` is higher than the running launcher. Downloads only changed files (hard link or copy of the
  installed tree into a stage folder), resumes `.part` files by HTTP Range, verifies SHA-256, swaps the stage folder in
  (`swapIn`, with `inPlaceSwap` fallback when a handle blocks the rename), prunes unlisted files, writes game/version.json
  last. Errors are `*UpdateError{Step, Target, Err}` and are logged to LogPath.
  Side effects: writes in InstallRoot/game and its stage folders, may replace the launcher exe.
  Custom data: ManifestPath, channel literal "friends", plugin path pattern plugins/<id>.hhplugin, reserved name version.json.
- `(c *Client) VerifyInstalled() error`: hash check of every file in version.json against disk, run before every start.
- `(c *Client) ManifestSize(ctx) (version string, bytes int64, err error)`: for the installer: how much space is needed.
- `(c *Client) PrepareOnline(ctx, requiredProtocol int) error`: before any online action: update the game, fetch the optional
  network helper (NetHelperPath "hh-net.exe") and refuse when the session needs a newer network protocol than installed.
  requiredProtocol 0 means no requirement. Custom data: NetHelperPath, the protocol number from manifest `network`.
- `InstalledVersion(installRoot) (string, bool)`, `InstalledNetworkProtocol(installRoot) int`: read game/version.json.
- `CleanupOldLauncher(selfPath string)`: call at start, removes the `.old` exe left by a self update.
- `verifySignature(pem, data, sig) error`: RSA-3072 PKCS#1 v1.5 SHA-256 only. `manifestEntries(m) ([]FileEntry, error)`:
  validates version, channel, plugin shape, unsafe or duplicate paths. `safeRelativePath(name) bool`: no absolute paths, no
  `..`, no reserved Windows names, no special characters. `versionNewer(required, current) bool`: compares MAJOR.MINOR.PATCH.
- `type DownloadProgress` in update_progress.go: total, done, speed, time left and the file in progress; one bar for the whole
  update (T-1342). `UpdateProgressLine(lang, p) string`, `SizeText(n)`, `SpeedText(bps)`, `TimeLeftText(lang, d)`: texts for the
  bar. Custom data: the pack display names (FileEntry.Pack and Label).
- Test only: `FreeBytes`, `SignatureURLOverride`, `SwapRetryDelay`.

### R3. Network (target: network)

- `type SocialClient struct { BaseURL, FriendKey, TesterID string; HTTP *http.Client }` in social.go and its private
  `do(ctx, method, path, query, body, out) error`: every API call goes through it. Adds header `X-Friend-Key`, JSON body, 15 s
  timeout, reads at most 4 MB, any non 2xx status becomes `*APIError{Status, Message}` (message from the JSON field error or
  message). Custom data: the header name, the `/friends` path prefix, the timeout.
- `IsConflict(err) bool`: true for a 409 APIError (no free slot and similar).
- `Register(ctx, baseURL, pcName, machineHash string, client *http.Client) (Registration, error)`: POST /friends/register with the
  salted machine hash and the PC name; the server answers a tester id (pattern ^HH-[A-HJ-NP-Z2-9]{4}$, custom data) and the
  friend key. The launcher then writes both to launcher.cfg. Side effect: none locally (caller saves).
- `type RunUploader struct { RunRoot, PendingRoot, StatePath, BaseURL, FriendKey string; HTTP; LogPath }` in upload.go:
  - `UploadRuns(ctx, names []string) error`: zips each run folder (`ZipRunWithLog`, adds the last 256 KB of launcher.log), POSTs it
    with headers X-Friend-Key and X-Run-Name, marks it uploaded in StatePath; on failure copies the zip to PendingRoot.
  - `RetryPending(ctx) error`, `HasPending() bool`: resend what waits.
  - `HasNotes(root) bool`: true if the folder has a png or a CSV with data rows. Custom data: names screenshots.csv and the
    notes folder under game/notes/screenshots; limit 200 MB per file, symlinks refused.
- `RequestWorld(ctx, players int, fresh bool) (WorldReply, error)`, `JoinWorld(ctx, world string)`, `WorldStatus(ctx)` in
  world.go: POST /friends/world/request, join, GET /friends/world. `WorldFlow.Run(ctx, players, fresh) (json.RawMessage, error)`
  requests, polls while the server starts the world, and returns the join spec of the ready world. Errors: `ErrNoWorldServer`,
  `ErrServerFull`, `ErrWorldFull`, `ErrWorldStart`. `worldRequestError` turns missing service (404, 405, 501, 502, 503, 504,
  network error) into "no world server" so co-op can fall back to a PC host. `WorldText.Message(err)` gives the player text.
- `(c *SocialClient) Presence(ctx, PresenceInfo) error`: POST /friends/presence with status (idle, in_game, hosting), game
  version, launcher version, platform. `Players(ctx) ([]Player, error)`: answer may be a bare array or {"players":[]}.
- `SetProfile(ctx, nickname)`; `ValidateNickname(s) (string, error)` mirrors the server rule (3 to 20 characters: letters,
  digits, space, `_`, `-`, `.`), `NicknameErrorText(err)`.
- Invites: `SendInvite(ctx, to string, join json.RawMessage)`, `Invites(ctx)`, `InvitesAndClosed(ctx) ([]Invite, []ClosedNotice,
  error)` (closed notices are delivered once: callers must keep them), `AnswerInvite(ctx, id, accept)`.
- Chat: `SendChat(ctx, text)`, `Chat(ctx, since int64) (ChatBatch, error)`; `TrimChat(s)` cuts to the server maximum.
- Sessions: `Sessions(ctx) ([]SessionInfo, error)`, `HostSession(ctx, join)`, `HostSessionWithBots(ctx, join, bots)`,
  `JoinSession(ctx, session)`, `LeaveSession(ctx)`, `RequestSession(ctx, kind, join)` (kind "new" or "join"), `SessionQueue(ctx)`,
  `ClaimSession(ctx)`, `CancelSession(ctx)`, `JoinWaitQueue(ctx)`, `WaitStatus(ctx)`, `LeaveWait(ctx)`.
- Progress: `PushProgress`, `PushProgressXP`, `FetchProgress(ctx, testerID)`, `SyncProgress(ctx, c, dir, writeLocal)`.

### R4. Social (target: social)

- `type PresenceLoop struct { Interval; Send func(ctx) error; OnResult func(err) }` with `Start()` and `Stop()`: heartbeat
  every Interval (default 20 s in the UI), `Stop` cancels an in flight request and waits.
- `type InviteFlow` (SetWorld, Request, OnGameStatus, GameExited): the state machine of the Invite button. `Request(target)`
  returns `InviteSendNow` plus the spec when the game already has a join spec (or a server world), `InviteStartHost` when the game
  must first be started with `--host`, `InviteWaiting` otherwise. `OnGameStatus(st)` is fed every status file read and returns
  the target and spec to invite once the spec appears. `GameExited()` clears everything.
- `type QueueRunner struct { Client; Interval; ... Launch }`: `Start(kind, join) bool`, `StartWait() bool`, `Active() bool`,
  `Cancel()`. Loop: request, poll every Interval (5 s) while queued, claim when ready, call Launch(spec) which starts the game
  with `--join <spec>`. Cancel tells the server.
- `ChatLog` (Merge, Snapshot): keeps at most 200 messages and the last seq.
- `type SessionInfo`, `SessionSlot`: slot states free, taken, reserved (with seconds), kind "bot". `FreeSlots()`, `BotSlots()`,
  `JoinSpec()`, `HostName()`.
- `RowFor(p Player, sessions, me) PlayerRow`, `PlayerRow.Summary()`, `Full()`: what the Invite list shows per player.
- `BuildInviteItems(me, players, friendData, sessions, text) []ListItem`: list for the Invite panel: friends first (online ones first, offline kept and greyed), then other online players; blocked players and myself are left out.
- Friends: `Friends(ctx) (FriendData, error)`, `RequestFriend(ctx, idOrNickname) (bool, error)`, `AnswerFriend`, `RemoveFriend`,
  `SetRelation(ctx, action, other)` (mute, unmute, block, unblock), `SetFriendsOnly(ctx, on)`, `ReportChat(ctx, seq, reason)`,
  `InvitesFull(ctx)`; `FriendData.IsFriend/IsMuted/IsBlocked(id)`; `NameMenu(...)`: popup items for a clicked name.
- `FriendlyError(text, err) string`: maps an API error to a UI line.

### R5. Game bridge (current code, target: gamebridge with godot/)

- `PlayModeArgs(mode string) []string` returns `--solo` or `--coop`; `PlayModeArgsFor(mode, players)` adds `--players=N` for coop;
  `NormalizePlayMode`, `NormalizeCoopPlayers(n)` (2 only if `TwoPlayerWorldsOn`, else 4), `CoopPlayerCounts`, `DefaultCoopPlayers`
  (4), `AllowsOfflineStart(args) bool` (true when the args contain `--solo`: solo may start without the update server).
- `JoinArgs(spec) []string` returns `--join`, spec. `HostArgs()` returns `--host`; `HostArgsFor(players)` adds the size.
- `TutorialArgs(chapter) []string` returns `--tutorial [chapter]`; `IsTutorialLaunch(args) bool`.
- `GameStatusPath() string`: Windows %APPDATA%\Godot\app_userdata\<project name>\launcher_status.json, Linux
  $XDG_DATA_HOME/godot/app_userdata/<project name>/launcher_status.json (custom data: the project name "Hex & Haggle").
  `GameUserDir()` is its folder. `ReadGameStatus(path) (GameStatus, error)`: {Status, Join json}.
- `writeThreadOverride(gameDir string, cpuThreads int) error` and `writeThreadOverrideForThisPC(gameDir)` (package main,
  thread_override.go): writes override.cfg `[threading] worker_pool/max_threads=N` next to the game exe. `safeWorkerThreads(n)`
  picks N: CPU threads minus 1 when the CPU has 4 or fewer, minus 2 otherwise, never under 2 and never above 8. A failure never blocks playing.
- `prepareGameCommand(game string, args []string) *exec.Cmd` (platform files, package main): Windows plain `exec.Command`; Linux
  chmod 0755, working dir = game folder, process group, env with LD_LIBRARY_PATH (`gameEnv`).
- `LoadLocalProgress(dir)`, `SaveLocalProgress(dir, t, b)`, `LoadLocalXP(dir)`, `TutorialPath(dir)`, `AchievementsPath(dir)`,
  `XPPath(dir)`: read and mirror the game's tutorial_progress.json, achievements.json, player_xp.json. SaveLocalProgress writes
  only changed files, atomically, and only while the game is not running.

### R6. Progress feature (target: progress, optional, Hex & Haggle specific)

`TutorialChapterIDs` (basics, care, curses, town), `TutorialChapters()`, `TutorialProgress` (Done, Complete, IsDone, NextChapter,
Marshal, Merge), `ParseTutorialProgress`, `Badges` (map id to time; Parse, Marshal, Merge, UnlockedCount), `BadgeCatalog()`,
`BadgeByID`, `BadgeImage(id, locked)`, `PlayerXP` (Max), `TutorialGate(p, override) Gate` (locks Play until every chapter is done;
`launcher.cfg tutorial_override=1` skips it), `Gate.Message(lang)`. A product without a tutorial sets features.progress to false.

### R7. UI (target: ui and platform)

- Layout (layout.go, pure, unit tested): `Rect`, `Scroller` (Clamp, Wheel, Thumb, JumpTo), `ChipActionFor`, `ChipRects`,
  `LayoutRow`, `HitRow`, `LayoutSession`, `HitSession`, `MenuRects`, `LayoutProfile`, `ChipLook(text, session, k, me)`. They take
  numbers and return rectangles; nothing draws.
- Texts: `TextForLanguage(code) LauncherText`, `SocialTextForLanguage(code)`, `SupportedLauncherLanguages()`, `Tr(lang, english string) string` (install
  strings: the English sentence is the key, other languages are looked up in a table), tutorial_strings.go (tutorial texts). Custom data: every sentence that holds the game name.
- Canvas (package main, canvas.go): one drawing interface with text, rectangles, images, clipping; Windows implements it with
  GDI, Linux with gioui. Colours are COLORREF 0x00BBGGRR. Custom data: palette constants, banner.png, logo.png, fonts.
- App flow (package main, app.go): `runLauncher() error` loads config, creates directories, builds the update client and the
  uploader, opens the window. `(w *launcherWindow) ensureLatest(offlineOK bool) bool` runs CheckLatest, Update (30 minute limit),
  restarts after a self update, shows errors with Retry, VerifyInstalled before play. `(w *launcherWindow) play(extra ...string)
  bool` is the one place that starts the game: tutorial gate, one instance check (E-101), ensureLatest, thread override, delete
  the stale status file, snapshot the notes folder, start `--friends-run` + extra + `--coop-host=...`, wait for exit, then leave
  the session, reload and sync progress, send the new run folders, set the status. Returns false when it could not start.
- Installer (install_app.go): CLI flags `--uninstall`, `--quiet`, `/quiet`, `-q`, `--purge`, `--finish-uninstall <exe>`,
  `--after-move <old dir>`, `--installed-from <exe>`, `--portable`. Screens: choose folder, work (install, move, uninstall).
  Uninstall copies itself to the temp folder and deletes the original after exit.

### R8. Platform (target: platform)

Windows: `internal/winapi` (user32, gdi32, kernel32 wrappers), shortcut_windows.go (COM `.lnk`), uninstall_registry_windows.go
(HKCU Uninstall key, tests use a test key path), install_windows.go (folder picker, shortcuts), machine_id_windows.go (registry
MachineGuid), instance_windows.go. Linux: portal_linux.go (xdg-desktop-portal folder picker over D-Bus, fallbacks zenity, kdialog),
desktop.go and install_linux.go (.desktop entry with Uninstall action, icon cache), font_linux.go (embedded Noto Sans CJK SC
subset: license OFL 1.1), x11icon_linux.go, machine_id_linux.go (/etc/machine-id).

### R9. Server (tools/server, Python)

- `run_upload_server.py`: `main()` reads env (FRIENDS_UPLOAD_HOST, FRIENDS_UPLOAD_PORT 8766, FRIENDS_UPLOAD_ROOT, FRIEND_KEYS_PATH,
  FRIENDS_REGISTRATION_DAILY_LIMIT), `create_server(...)` builds `UploadApplication` (keys, upload storage, rate limits) and
  `SocialState` (profiles, friends, chat ring, sessions, queue, presence, relay, punch, worlds), `UploadRequestHandler` routes
  all /friends/* paths. `ProgressStore` keeps tutorial, badge and XP data per tester using badges.json as allow list.
- `world_manager.py`: `WorldManager` starts one game server process per world, picks ports, answers world status, STUN helper
  `stun_binding`, punch rendezvous; config from the `worlds` section of server-config.json (`load_config`).
- `relay_hub.py`: `RelayHub`, WebSocket relay for /friends/relay/host and /friends/relay/join with a byte per second limit.
- Custom data: id prefix HH, channel name (HH_CHANNEL default "testing"), file names friend-keys.json, server-config.json,
  profiles.json, friends.json, chat-ring.json, progress.json, route prefix /friends, game server command line.

## F. Recipes for common jobs (copy the steps, adjust the names)

### F1. Point the launcher at your own server (before step 2 of the strip plan)

1. Edit `DefaultBaseURL` in internal/launcher/config.go (and the two URLs in launcher.cfg.example).
2. Search the tests for the old URL: `grep -rn "<old host>" launcher-go`. Test files use `httptest` servers, so usually nothing else.
3. `go build ./... && go test ./...`.
4. For one machine without a rebuild: write `[friends]` with `base_url="https://your.host"` and `upload_url=...` into launcher.cfg in the
   config folder (Windows `%LOCALAPPDATA%\HexHaggleFriends\`, Linux `~/.config/HexHaggleFriends/`).
5. After step 2 of the strip plan this is the config key server.base_url and nothing in Go changes.

### F2. Add a new game argument

1. Decide the owner of the value (user setting in launcher.cfg, or a button).
2. Add the argument builder next to `PlayModeArgsFor` (current code) or in gamebridge (after step 4), as a pure function that returns
   `[]string`, and a test that checks the exact list.
3. Pass it in `play(extra ...string)` in app.go. Remember `--friends-run` is always first and `--coop-host=` always last.
4. Add the parsing to the game and a game side test. Update INVENTORY.md section 4.1 and the guides.

### F3. Add a field to the join spec

The spec is opaque JSON. Change only the game (writer of the status file and reader of `--join`). If the server must validate it, extend
the server's session code in run_upload_server.py (`HostSession` route) and the fake social server in internal/fakesocial. Add a
fake game scenario that writes the new field.

### F4. Add a social route

1. Add the route to the server (run_upload_server.py `UploadRequestHandler`), with auth and a rate limit class.
2. Add the method to `SocialClient` next to the similar one (use `c.do`), a struct for the answer, and a test with `httptest.Server`.
3. Add the route to internal/fakesocial so the screens and tests keep working.
4. Document the route in docs/tech/launcher-social.md.
5. A new launcher against an old server must survive a 404: treat any error as "feature offline" (see how progress.go does it).

### F5. Add a language

1. Add a column to the table in install_strings.go and fill every row. Keys are the English sentences, so do not edit English text
   without editing the key everywhere.
2. Add the language code to `installTrOrder` and `SupportedLauncherLanguages()` and to the locale mapping in the platform files (`uiLanguage`).
3. Extend fonts/cjk-chars.txt when the language needs characters that the embedded CJK subset lacks, rebuild the subset.
4. Run `go test ./...` (a test checks that every key has every language).
5. Mark machine written text as needs review in the commit message.

### F6. Release a new game version

1. Export the game for both platforms into a clean folder.
2. Generate the manifest (sizes, SHA-256, pack names), put the launcher block with the current launcher version, sign it on the
   trusted host.
3. Upload the files to the version folder first, the manifest last. Compare the remote file count with the local count before
   swapping the manifest.
4. Check from a clean PC: the launcher offers the update, shows one progress bar, installs, and the game starts with the expected
   arguments.
5. Remove the old version folder only after the check.

## G. Open questions (owner decisions, do not guess)

Q1 licence of the stand-alone project (and a check of the font and library licences). Q2 use of the name "LCC Launcher" and of
the company name in the product. Q3 Go module path. Q4 which features stay (tutorial, badges, XP, bots, plugins, checklist, 2
player worlds, network helper). Q5 keep the Python server or rewrite it in Go. Q6 where the manifest signing and release
scripts live (they were not in the copied folder). Q7 Mac support. Q8 public or private repository (none is created by this
task). Until the owner answers, do not decide these in code: leave a clear marker and ask.
