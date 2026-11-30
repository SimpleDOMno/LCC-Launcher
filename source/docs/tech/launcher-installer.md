# Launcher installer, install location and native uninstall (T-1054, launcher 1.4.0)

One exe / binary does everything: no separate setup file.

## Layout
```
<dir>/HexHaggleLauncher[.exe]   the launcher (Linux: HexHaggleLauncher)
<dir>/game/                      the game (game/version.json lists every file we installed)
<dir>/install.json               marker: present = "installed here"; lists our files, owned data folders, shortcuts
```
Defaults: Windows `%LOCALAPPDATA%\Programs\HexHaggle`, Linux `~/Games/HexHaggle`. Settings (launcher.cfg with tester id, nickname,
friend key and `install_dir`, logs, pending uploads) stay in `%LOCALAPPDATA%\HexHaggleFriends` / `~/.config/HexHaggleFriends` and are never
part of the install folder.

## First run
A launcher without `install.json` next to it shows "Install Hex & Haggle": folder + Browse..., free space / needed space (signed
manifest), desktop shortcut and Start / applications menu checkboxes, Install, and "Run from here instead" (`--portable` skips the
screen). Refused: the Downloads folder itself, the home folder, a drive root, a folder that is not writable. Program Files is allowed
with a warning (needs admin, self-update would break). A folder that already holds other files gets a notice; those files are never touched.
Install = copy self, migrate or leave the game for the first update, save settings, make shortcuts, native uninstall entry, write
`install.json` last (an interrupted install simply runs again), start the installed copy with `--installed-from <downloaded file>`.
The installed copy asks "Delete the downloaded file?" and deletes it only on the user's click.

Existing installs (game in `%LOCALAPPDATA%\HexHaggleFriends\install\game` or `~/.local/share/HexHaggleFriends/game`): the installer pre-ticks
"Move my existing game here instead of downloading it again". `launcher.MoveTree` renames on the same volume, otherwise copies every file
(skipping files already copied and identical), verifies each copy by SHA-256, and only then removes exactly the files it copied. Tester id,
nickname and friend key are kept (settings are not moved).

## Install location panel (rail item "Install")
Shows the folder, its size and the free space; Change... (text field, Browse..., Move here), Open folder, Uninstall.
Change moves the game (resumable, progress bar), copies the launcher, rewrites the shortcuts, the uninstall entry and `install_dir`, writes
the new marker, restarts from the new place (`--after-move <old>`), and the new instance removes the old launcher, marker and partial downloads
(and the old folder if it is empty). `move-pending.json` in the settings folder lets an interrupted move continue on the next start.
Folder picker: Windows IFileOpenDialog with FOS_PICKFOLDERS; Linux zenity, then kdialog, otherwise the text field (a hint says so).
The xdg-desktop-portal FileChooser step of the spec is not implemented; zenity and kdialog cover the common desktops.

## Native uninstall
* Windows: `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\HexHaggle` (DisplayName, DisplayIcon, DisplayVersion = game version,
  Publisher, InstallLocation, EstimatedSize in KB refreshed after every update, NoModify, NoRepair, UninstallString `--uninstall`,
  QuietUninstallString `--uninstall --quiet`). Shortcuts: desktop (`HH_DESKTOP_DIR` overrides it for tests) and
  `%APPDATA%\Microsoft\Windows\Start Menu\Programs`, written with the Shell's IShellLinkW + IPersistFile (since 1.4.1, no PowerShell).
  The uninstall runs in the launcher itself (since 1.4.1, T-1067): it ends the game and other launcher processes that run from the install
  folder, deletes only the files we installed (from `install.json` and `game/version.json`), the shortcuts and the registry key, and with
  "Also delete settings and saved games" (default no) the user data too. Windows can't delete the exe of a running process (an open with
  `FILE_FLAG_DELETE_ON_CLOSE` is refused, tested on Windows 11), so the running `HexHaggleLauncher.exe` is the one file left: the message says
  "Hex & Haggle is uninstalled. You can delete HexHaggleLauncher.exe in <folder>" and Explorer opens the folder with it selected. Up to 1.4.0
  the exe copied itself to `%TEMP%`, re-ran from there and deleted itself with a hidden `cmd.exe /c ping ... & del` plus MoveFileEx at reboot;
  that pattern is typical for malware and was removed after Defender flagged 1.4.0 (`docs/tech/launcher-defender.md`).
* Linux: `~/.local/share/applications/hexhaggle.desktop` with `[Desktop Action uninstall]` ("Uninstall Hex & Haggle", `Exec="<dir>/HexHaggleLauncher" --uninstall`),
  icon `~/.local/share/icons/hicolor/256x256/apps/hexhaggle.png`, optional `~/Desktop/hexhaggle.desktop`, `update-desktop-database` when present.
  `--uninstall` opens the confirm screen of the launcher (terminal prompt when there is no display); `--uninstall --quiet` runs unattended.
* Only files we installed are removed; other files in the folder (even inside `game/`) stay and the folder stays too.
  Settings and saves (`UserDataFolders`) are deleted only with the tick box or `--purge`.
* Later: a Flatpak so Discover / GNOME Software list the app (Steam releases use Steam's own install and uninstall).

## Window icon on Linux
The Gio app id / WM_CLASS is `hexhaggle` (was `hexhaggle-launcher`), equal to `hexhaggle.desktop`, so Wayland shows the desktop file's icon.
On X11 `_NET_WM_ICON` (64x64) is also set (`x11icon_linux.go`). The old `hexhaggle-launcher.desktop` of launcher 1.3.x is removed when it is ours.

## Tests and proofs
`internal/launcher/install_test.go` (path rules, marker, legacy detection, resumable move, uninstall list, foreign files, user data folders),
`uninstall_registry_windows_test.go` (writes only under `HKCU\Software\HexHaggleTest\Uninstall`), `cmd/hex-haggle-launcher/install_app_test.go`
(install + migrate, install into a folder with other files, move, resume, uninstall keeps or purges settings, shortcuts in the sandbox),
`desktop_test.go` (.desktop content with the Uninstall action). Screenshots of the full Windows and Linux flows: a local screenshots folder.

## T-1056 (launcher 1.4.0 release prep)
* The Uninstall buttons (Install location panel and the confirmation) use a muted red "danger" style (`drawDangerButton`), never the green of PLAY.
* All texts of the installer, the Install location panel, uninstall, the update error and the version guard are translated
  (`internal/launcher/install_strings.go`, `launcher.Tr(lang, english)`; machine translation, NEEDS REVIEW by native speakers).
* Linux "Browse...": xdg-desktop-portal FileChooser first, then zenity, kdialog, else the text field with a hint.
* Proof 2026-11-12: Windows flow with the real 1.3.0 launcher (test key swapped in, sandbox, fake server) in a local screenshots folder,
  Linux flow on update-server (Xvfb) in a local screenshots folder. The 1.4.0 panels are pixel-identical to 1.3.0 except the new Install sidebar button.
