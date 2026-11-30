# Launcher 1.5.0: tutorial, PLAY gate and badges (T-1063)

Part of version 0.2.0 (spec: an internal design note; game side T-1062). Windows and Linux share all of it
(`cmd/hex-haggle-launcher/tutorial_app.go`, portable logic in `internal/launcher/tutorial*.go`, `badges.go`, `progress.go`).

## Game files the launcher reads

The game's `user://` folder is `%APPDATA%\Godot\app_userdata\Hex & Haggle` on Windows and
`$XDG_DATA_HOME` or `~/.local/share/godot/app_userdata/Hex & Haggle` on Linux (project `config/name`; no custom user dir is set).

| File | Format |
|---|---|
| `tutorial_progress.json` | `{"chapters": {"basics": "<finished_at>", ...}, "complete": bool}`; ids `basics`, `care`, `curses`, `town` |
| `achievements.json` | `{"<badge id>": "<unlocked_at>"}` (17 badges, ids in `tools/server/badges.json`) |

The launcher never trusts `complete`: the gate counts the four chapters itself.

## Tutorial panel and PLAY gate

* Sidebar item **Tutorial**: chapter list with ticks and dates, progress bar, `Start chapter` / `Continue` / `Repeat` (launches the game with
  `--friends-run --tutorial <chapter>`), and the "why" text. `launcher.ChaptersComingSoon` is empty since T-1070: all four chapters (basics, care, curses, town) are
  real. A chapter listed there would show "Coming in 0.2.0" and have no button.
* Until all four chapters are done, PLAY is disabled and the main screen says `Finish the tutorial first (n/4 chapters done)` with an
  **Open tutorial** button. Host (Invite button), Join (session chips, wait queue, server sessions) and accepting a friend's invite are
  refused with the same text and open the Tutorial panel (an accepted invite is declined). `play()` itself refuses every non-tutorial launch
  as the last line of defence.
* QA override: `tutorial_override=1` in the `[friends]` section of `launcher.cfg` (`%LOCALAPPDATA%\HexHaggleFriends\launcher.cfg` or
  `~/.config/HexHaggleFriends/launcher.cfg`). No UI exposes it; it survives config saves.

## Sync with the friends server

* At launcher start (after registration) and after every game exit: `SyncProgress` reads the two files, `POST /friends/progress`, merges
  the server's answer and writes the files back only when something new arrived and the game is not running. A new PC / reinstall gets
  its chapters and badges back; an unlock is never lost (union, earlier time wins).
* Offline or an old server (404): the local files decide, a short line shows the error.

## Server (`tools/server/run_upload_server.py`)

* `POST /friends/progress` (friend key, body `{"tester_id", "tutorial": {"chapters": {id: time}}, "achievements": {id: time}}`, 8 KiB) merges
  into `progress.json` next to the key file (per tester id, atomic write) and answers with the merged view
  `{"tester_id", "tutorial": {"chapters", "complete", "chapter_ids"}, "achievements", "ignored": [...]}`. `complete` is computed from
  the chapters; a client cannot claim it.
* `GET /friends/progress/<tester_id>` (any valid friend key; 404 unknown tester, 403 when that tester blocked the viewer) returns the same
  view plus `nickname`. Used by the friend badge dialog.
* Validation: ids must match `^[a-z0-9_]{1,40}$` (else 400), at most 64 badges and 8 chapters, times `^[0-9TZ:+. -]{0,32}$`.
  **Ids not in the allowlist are ignored and listed in `ignored`** (so a newer game never breaks an older server). Rate limit 30/min per tester.
* Allowlist: `tools/server/badges.json` (also holds name, description, icon). The server loads it from next to the script, or from
  `HH_BADGES_JSON`; without it the POST answers 503. The launcher embeds an identical copy (`internal/launcher/badges/badges.json`);
  tests keep both equal. Old clients never call these routes and are unaffected.

## Profile and friends

* Profile panel: badge grid first (colour = unlocked, grey = locked), hover shows name, description and the unlock date.
* Name menu (Invite list, chat): **View badges** opens a dialog with the tester's badges and chapters, read from the server.
* Badge PNGs are the game's icons at 72 px, embedded (167 KiB). Strings: `internal/launcher/tutorial_strings.go`, 8 languages,
  NEEDS REVIEW (badge texts reuse the game's own translations.csv rows).

## Size budget

Release build flags as in `Build-Launcher.ps1` / `Build-LauncherLinux.sh`: Windows 8.56 MiB (limit 10), Linux 14.7 MiB (limit 24).

## Proofs

Screenshots a local screenshots folder (Windows) and a local screenshots folder (Xvfb on update-server): real `run_upload_server.py` on a throwaway
port with three testers, `cmd/proof-server` for the signed manifest, `cmd/fakegame` as the game (its log shows
`--friends-run --tutorial basics`), sandbox `APPDATA`/`LOCALAPPDATA`/`HOME`.
