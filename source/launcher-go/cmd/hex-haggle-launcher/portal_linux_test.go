//go:build linux

package main

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestPortalRequestPath(t *testing.T) {
	if got := portalRequestPath(":1.234", "hh42"); got != "/org/freedesktop/portal/desktop/request/1_234/hh42" {
		t.Fatalf("path %s", got)
	}
}

func TestPortalOpenFileArgs(t *testing.T) {
	parent, title, o := portalOpenFileArgs("Choose", "/home/u/Games", "tok1")
	if parent != "" || title != "Choose" {
		t.Fatalf("parent=%q title=%q", parent, title)
	}
	if o["directory"].Value() != true || o["handle_token"].Value() != "tok1" || o["modal"].Value() != true {
		t.Fatalf("options %v", o)
	}
	cf, ok := o["current_folder"].Value().([]byte)
	if !ok || string(cf) != "/home/u/Games\x00" {
		t.Fatalf("current_folder %q", cf)
	}
	if o["current_folder"].Signature().String() != "ay" || o["directory"].Signature().String() != "b" {
		t.Fatal("signatures")
	}
	if _, _, o2 := portalOpenFileArgs("t", "", "x"); len(o2) != 3 {
		t.Fatal("no current_folder without a start folder")
	}
}

func TestPortalFolderFromResults(t *testing.T) {
	res := map[string]dbus.Variant{"uris": dbus.MakeVariant([]string{"file:///home/u/My%20Games"})}
	if d, ok := portalFolderFromResults(0, res); !ok || d != "/home/u/My Games" {
		t.Fatalf("got %q %v", d, ok)
	}
	if _, ok := portalFolderFromResults(1, res); ok {
		t.Fatal("cancelled must not pick")
	}
	if _, ok := portalFolderFromResults(0, map[string]dbus.Variant{}); ok {
		t.Fatal("no uris")
	}
	if _, ok := portalFolderFromResults(0, map[string]dbus.Variant{"uris": dbus.MakeVariant([]string{"http://x/y"})}); ok {
		t.Fatal("non-file uri")
	}
}

func TestPortalNoSessionBus(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/bus")
	if _, _, err := portalPickFolder("t", ""); err == nil {
		t.Fatal("expected an error without a session bus")
	}
}
