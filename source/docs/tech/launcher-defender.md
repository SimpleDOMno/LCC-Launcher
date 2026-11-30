# Windows launcher and Microsoft Defender (T-1067, launcher 1.4.1)

## What happened
- Live launcher 1.4.0 (`HexHaggleLauncher.exe`, SHA-256 `a8fec9aa41bf806cb5e6177940ed9e86fcf55cbfe2ed9f7bc7f04e5fc9549418`) is
  quarantined as `Trojan:Win32/Bearfoos.B!ml` (ThreatID 2147731849); 1.3.0 as `Bearfoos.A!ml` (2147731250). Defender removed it on
  download, after the self-update and right after install, and also deleted our `HKCU\...\Uninstall\HexHaggle` key with it.
- Event 1116/1117 says `Detection Type: FastPath`: a signature the Defender cloud pushes for one exact file after its model scored it.
  A fresh build of the same 1.4.0 source (new hash) scanned clean with `MpCmdRun -Scan -ScanType 3`, and also ran clean for 60 s with a
  Mark of the Web. So the detection follows the published file and how it behaved on players' PCs, not one static signature.
- The launcher is unsigned (no code-signing certificate yet), which makes every new build "unknown" to the reputation system.

## What the 1.4.0 exe did that malware does (all removed in 1.4.1)
| 1.4.0 | 1.4.1 |
|---|---|
| Hidden `powershell.exe -NoProfile -WindowStyle Hidden -EncodedCommand` with `WScript.Shell` for the Desktop / Start menu shortcuts | IShellLinkW + IPersistFile through COM (`shortcut_windows.go`) |
| Elevated (`runas`) hidden PowerShell `New-NetFirewallRule` for an inbound allow rule, plus a hidden PowerShell status query at every start | No firewall code (see below) |
| Uninstall: copy itself to `%TEMP%`, re-run the copy with `--finish-uninstall`, `cmd.exe /c ping -n 4 127.0.0.1 >nul & del /f /q <self>`, `MoveFileEx(DELAY_UNTIL_REBOOT)` | Uninstall in process; the running exe is the one file left, the message names it and Explorer opens the folder with it selected |
| Game started with `HideWindow` + `CREATE_NO_WINDOW` | Plain start (the game is a GUI app) |
| Relaunch with `DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP` | Plain start |
| `golang.org/x/sys/windows` (its API table puts `WriteProcessMemory`, `ReadProcessMemory`, `VirtualProtectEx` ... names into every exe) | `internal/winapi`: the few calls we need through the standard `syscall` package |
| No VERSIONINFO, no application manifest | VERSIONINFO (Hex & Haggle / Hex & Haggle Launcher / 1.4.1), manifest asInvoker, Windows 10/11, per-monitor-v2 DPI, longPathAware, icon: one `rsrc_windows_amd64.syso` |

Kept on purpose: `-s -w` stripping and the 10 MiB limit (scans showed no difference that needs a change), reading the clipboard only
on Ctrl+V in the folder field, the salted hash of `MachineGuid` for registration, `TerminateProcess` of the game / another launcher running
from the install folder during an uninstall, and the self-update swap (running exe -> `.old`, verified new file -> exe). The self-update
now hashes the written file again before the swap, so a file an antivirus removed or emptied is never swapped in.

## Firewall decision
- Online play goes through the Steam relay (outbound only) and, later, our game servers (clients connect out, `dedicated-server.md` §8).
- The game listens with ENet on UDP 24680 at every PLAY (`main_menu.gd` `_on_play`), which only LAN friends without Steam need.
- Windows shows its own "allow access" prompt the first time the game listens; private networks are preselected and Cancel still
  allows solo and Steam play. That is what every multiplayer game does, so the launcher no longer elevates anything.
- Follow-up idea for the game (not in this task): listen only when the player hosts for LAN, so solo PLAY never triggers the prompt.

## Guards
- `Build-Launcher.ps1` regenerates the resource with go-winres v0.3.3, checks its version against `LauncherVersion`, and refuses an exe
  that contains `powershell`, `EncodedCommand`, `WScript.Shell`, `cmd.exe`, `netsh.exe`, `WriteProcessMemory`, `ReadProcessMemory` or
  `VirtualProtectEx` (ASCII or UTF-16).
- `defender_windows_test.go` fails when a Windows source file uses a shell, script host, `MoveFileEx`, hidden windows, Run keys or
  `golang.org/x/sys/windows`; it also proves the COM shortcuts and the keep-only-the-running-exe uninstall. `winres_test.go` checks the
  resource versions and asInvoker.

## Verification (2026-11-12, this PC, real-time + cloud protection on, signatures 1.463.266.0)
- Live 1.4.0: quarantined on write, `MpCmdRun` -> `Trojan:Win32/Bearfoos.B!ml`.
- 1.4.1 release-key build: `MpCmdRun` -> no threats. Full flow in a sandbox (fake server, test-key builds, `LOCALAPPDATA`/`APPDATA`/
  Desktop in a local screenshots folder): self-update 1.4.0 -> 1.4.1, installer, install, PLAY (fake game), move to another folder,
  uninstall. `Get-MpThreatDetection`: 7 entries before, the same 7 after (newest still the 1.4.0 scan). Shots a local screenshots folder.
- A cloud verdict can still come later (the model sees new files over hours and days). A code-signing certificate is the real fix;
  until then, submit every release exe to https://www.microsoft.com/en-us/wdsi/filesubmission as "Software developer" / "Incorrectly detected".
