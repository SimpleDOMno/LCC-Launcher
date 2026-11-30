// Package winapi holds the few Win32 calls the launcher needs, made through the standard syscall package only.
//
// T-1067: it replaces golang.org/x/sys/windows (and its registry package) in the Windows build. That package registers its whole
// API table at start-up, so every exe that imports it carries names such as WriteProcessMemory, ReadProcessMemory,
// VirtualProtectEx and AdjustTokenPrivileges as strings. The launcher uses none of them, and Defender's machine-learning model
// flagged the unsigned launcher (Trojan:Win32/Bearfoos!ml), so the Windows build now names only the calls it really makes.
package winapi
