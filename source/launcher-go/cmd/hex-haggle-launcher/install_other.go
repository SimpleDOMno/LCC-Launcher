//go:build !windows && !linux

package main

import "errors"

// Stubs so the package builds and tests on other systems (the launcher itself runs on Windows and Linux only).

func defaultInstallDir() string                           { return "" }
func downloadsDir() string                                { return "" }
func homeDir() string                                     { return "" }
func freeSpace(string) int64                              { return 0 }
func pickFolder(string) (string, bool)                    { return "", false }
func pickerAvailable() bool                               { return false }
func clipboardText() string                               { return "" }
func createShortcuts(string, string, bool, bool) []string { return nil }
func updateShortcuts([]string, string)                    {}
func registerNative(string, string) error                 { return errors.New("unsupported") }
func refreshNativeSize(string)                            {}
func unregisterNative(string)                                 {}
func removeNativeExtras()                                 {}
func startProcess(string, ...string) error                { return errors.New("unsupported") }
func startUninstall(string, bool, bool)                   {}
func runFinishUninstall(string, bool, bool)               {}
func headlessUninstall(string) bool                       { return false }
func stopInstallProcesses(string)                         {}

var pickFolderErr error
