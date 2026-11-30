# Native Linux friends launcher (T-1052)

The Linux launcher has the same features as the Windows launcher 1.3.0: signed auto-update of the game, self-update,
the social panels (Sessions, Invite, Profile, Wait queue, Chat, Friends), slot chips, status, progress bar and PLAY.
Windows and Linux players share one server: same `/friends/*` endpoints, same tester IDs, same presence, sessions, invites,
chat and friends, and they join each other's games (same `--host` / `--join <json>`, same Steam lobby path). The platform is
only a label ("Win" / "Linux" tag in the player and session rows), never a filter.

## Rules that apply to both launchers (owner 2026-11-12)

* **Always the latest version.** There is no "start the older build" fallback. When an update fails the launcher shows
  `Could not update to <version>: <reason>`, PLAY stays disabled ("Almost ready..."), and it retries by itself every 30 s
  (the *Check again* button retries at once).
* **PLAY / Host / Join re-checks the manifest first** (10 s timeout). A newer build is installed before the game starts.
  If the server cannot be reached the game is not started.
* **Same game version to play together.** Joining or accepting an invite from a friend on another game version is refused:
  "Your friend is on 0.1.98, you are on 0.1.97 - update first". The platform never matters.

## How it works

| | Windows | Linux |
|---|---|---|
| Window | Win32 / GDI (`window_windows.go`) | Gio (gioui.org v0.10.3, `window_linux.go`), X11 and Wayland, bundled Go fonts |
| Shared code | `cmd/hex-haggle-launcher/app.go` (update, PLAY, status), `canvas.go` (whole window layout and painting), `social*.go` (all panels), `internal/launcher` (config, update, social client, layout) | same |
| Manifest | `/friends/manifest.json` + `.sig` | `/friends/manifest-linux.json` + `.sig` (same signing key and scheme) |
| Game files | `/friends/<version>/...` | `/friends/linux/<version>/...` |
| Game binary | `HexAndHaggle.exe` | `HexAndHaggle.x86_64` (made executable after install), `libsteam_api.so` etc. in the same folder |
| Launcher self-update | `HexHaggleLauncher.exe` | `launcher/HexHaggleLauncher-linux-x86_64` (relative to `/friends/`) |
| Config | `%LOCALAPPDATA%\HexHaggleFriends\launcher.cfg` | `$XDG_CONFIG_HOME` or `~/.config/HexHaggleFriends/launcher.cfg` |
| Game folder, logs, pending uploads | `%LOCALAPPDATA%\HexHaggleFriends\install\game` | `$XDG_DATA_HOME` or `~/.local/share/HexHaggleFriends/game` |
| Game status file | `%APPDATA%\Godot\app_userdata\Hex & Haggle\launcher_status.json` | `~/.local/share/godot/app_userdata/Hex & Haggle/launcher_status.json` |
| Machine id for registration | registry MachineGuid | `/etc/machine-id`, fallback `/var/lib/dbus/machine-id` (hashed with a salt, never sent raw) |
| Firewall step | private-network rule | none |
| Desktop entry | `.lnk` on the desktop | `~/.local/share/applications/hexhaggle-launcher.desktop` + icon, written on first run (a user's own file is never overwritten, a moved launcher repairs `Exec=`) |
| Game launch | `HexAndHaggle.exe --friends-run [--host / --join <json>]` | the same arguments, working directory = game folder, `LD_LIBRARY_PATH` = game folder (+ existing value) |
| Self-update swap | running exe renamed to `.old`, new one in place, re-exec | the same (Linux allows renaming a running binary) |

Languages: English, German, French, Spanish, Portuguese, Russian, Japanese, Korean and Chinese follow `LC_ALL` / `LC_MESSAGES` /
`LANG`. The Go fonts have no CJK glyphs, so launcher 1.4.0 bundles a 96 KB subset of Noto Sans CJK SC (SIL OFL 1.1,
`cmd/hex-haggle-launcher/fonts/`, only the characters of the launcher strings listed in `cjk-chars.txt`; re-make it with
`pyftsubset` when CJK strings change) as a fallback face (`font_linux.go`); the Linux binary stays about 14 MiB (limit 24).
Nicknames or chat lines with CJK characters outside the subset still show as boxes. Chinese is always Simplified, also for zh_TW.
All installer / install location / uninstall / update-error / version-guard strings are translated in
`internal/launcher/install_strings.go` (machine translation, marked NEEDS REVIEW) through `launcher.Tr`.

Folder picker (installer "Browse..."): xdg-desktop-portal FileChooser over D-Bus (`portal_linux.go`, godbus v5.2.2) first,
then zenity, then kdialog, else the user types the path (a hint tells them). Cancelling the portal dialog does not open another one.

Server change (tools/server/run_upload_server.py): presence and host-session accept an optional `platform`
("windows" / "linux", anything else or missing = ""); `GET /friends/presence`, the sessions list and delivered invites
carry `platform` and `game_version`. Older clients without the field keep working. Tests: `tests/tools/test_run_upload_server.py`.

## Build (on a Linux host, Gio needs cgo)

update-server already has Go in `~/.local/go` and the dev packages (gcc pkg-config libwayland-dev libx11-dev libx11-xcb-dev
libxkbcommon-x11-dev libgles2-mesa-dev libegl1-mesa-dev libffi-dev libxcursor-dev libvulkan-dev, plus xvfb xdotool imagemagick
for the screenshot proofs).

```bash
# from a checkout of the release commit on update-server 
tools/release/Build-LauncherLinux.sh 1.4.0          # go test, go vet, CGO build, size check (< 24 MiB; 14 MiB today)
# -> launcher-go/dist/HexHaggleLauncher-linux-x86_64 (+ sha256 printed)
```

`LauncherVersion` is injected with `-X main.LauncherVersion=...`; it must be the same value as `-LauncherVersion` below.
Proof builds use `TAGS=testkey` (embeds a throwaway public key `internal/launcher/public_test.pem`, git-ignored, made by
`cmd/proof-server genkey`); release builds never contain it.

## Release steps for Jarvis (do not run these from the worker)

1. Build the Linux launcher on update-server as above (version = the next launcher version, e.g. 1.4.0).
2. Linux game build: export to `artifacts/builds/linux/` (HexAndHaggle.x86_64, .pck, libgodotsteam..., libsteam_api.so).
3. On update-server create the signed Linux manifest and copy the version folder (same key as Windows):
   ```powershell
   pwsh tools/release/New-UpdateManifest.ps1 -Platform linux -BuildDir <linux build dir> -Plugins <plugins dir> `
        -Version 0.1.99 -OutDir ~/share/friends -LauncherExe <HexHaggleLauncher-linux-x86_64> -LauncherVersion 1.4.0
   ```
   This writes `~/share/friends/manifest-linux.json`, `manifest-linux.json.sig` and `~/share/friends/linux/0.1.99/...`
   (plugins included, they are platform independent). It does not touch the Windows `manifest.json` or `0.1.99/`.
4. Upload the launcher binary itself to `~/share/friends/launcher/HexHaggleLauncher-linux-x86_64` (the manifest's
   `launcher.path`) and set the executable bit. First download for new players: the website link below.
5. Every release must publish BOTH manifests for the same version (Windows and Linux clients must stay on one game version,
   otherwise players on the other platform are told to update first). Publish-FriendsBuild.ps1 does not know the Linux
   manifest yet: run step 3 right after the Windows publish, and keep the "newest 3 numeric versions" retention for
   `linux/<version>` by hand.
6. Website (T-1053): `tools/release/Deploy-Site.sh <game version>` deploys `tools/server/site/` (Windows and Linux launcher buttons; the Linux
   button links to `friends/launcher/HexHaggleLauncher-linux-x86_64`). The Linux tar.gz is still uploaded but has no button.
   an internal release script does steps 1 to 6 for launcher 1.4.0 and verifies the public URLs.
7. Server: deploy the updated `tools/server/run_upload_server.py` (platform label). It is backwards compatible, the order
   does not matter.

## Proofs (2026-11-12)

* Tests: `go test ./...` passes on Windows and on update-server (Linux); Python 69 server tests; `Test-UpdateManifest.ps1`.
* Xvfb screenshots of every panel, the download and PLAY states: a local screenshots folder.
* Cross-platform: one real `run_upload_server.py`, the Windows launcher (this PC) and the Linux launcher (update-server, Xvfb)
  saw each other's presence and sessions, Linux -> Windows and Windows -> Linux invites arrived and were accepted
  (`--host` / `--join` with the same JSON), chat went both ways: a local screenshots folder.
* Laptop (Bazzite, KDE Wayland): the binary ran natively in the logged-in session, updated and showed PLAY:
  a local screenshots folder.

The proof tools (`cmd/proof-server`, `cmd/fakegame`, `cmd/fake-social`) are test-only: they use a throwaway signing key,
never the real key and never the live server.
