//go:build linux

package main

import (
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// T-1056: folder picker through xdg-desktop-portal (org.freedesktop.portal.FileChooser.OpenFile with directory=true), the same
// dialog sandboxed and native apps use on GNOME, KDE, Cinnamon and others. It is tried before zenity and kdialog.

const (
	portalName      = "org.freedesktop.portal.Desktop"
	portalPath      = "/org/freedesktop/portal/desktop"
	portalChooser   = "org.freedesktop.portal.FileChooser"
	portalRequest   = "org.freedesktop.portal.Request"
	portalWaitLimit = 15 * time.Minute
)

// portalRequestPath is the object path the portal answers on: /org/freedesktop/portal/desktop/request/<sender>/<token>, where the
// sender is the caller's unique bus name without the leading ':' and with '.' replaced by '_'.
func portalRequestPath(sender, token string) dbus.ObjectPath {
	s := strings.ReplaceAll(strings.TrimPrefix(sender, ":"), ".", "_")
	return dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + s + "/" + token)
}

// portalOpenFileArgs builds the arguments of FileChooser.OpenFile(parent_window, title, options) for a folder chooser.
func portalOpenFileArgs(title, initial, token string) (parent, dialogTitle string, options map[string]dbus.Variant) {
	options = map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(token),
		"directory":    dbus.MakeVariant(true),
		"modal":        dbus.MakeVariant(true),
	}
	if initial != "" {
		// current_folder is a NUL-terminated byte string (type ay).
		options["current_folder"] = dbus.MakeVariant(append([]byte(initial), 0))
	}
	return "", title, options
}

// portalFolderFromResults picks the first file:// uri of the Response "uris" result.
func portalFolderFromResults(code uint32, results map[string]dbus.Variant) (string, bool) {
	if code != 0 {
		return "", false // 1 = cancelled, 2 = ended
	}
	v, ok := results["uris"]
	if !ok {
		return "", false
	}
	uris, ok := v.Value().([]string)
	if !ok || len(uris) == 0 {
		return "", false
	}
	u, err := url.Parse(uris[0])
	if err != nil || u.Scheme != "file" || u.Path == "" {
		return "", false
	}
	return u.Path, true
}

var (
	portalOnce sync.Once
	portalOK   bool
)

// portalAvailable reports whether a session bus is reachable and the portal service is running or can be started.
func portalAvailable() bool {
	portalOnce.Do(func() {
		conn, err := dbus.ConnectSessionBus()
		if err != nil {
			return
		}
		defer conn.Close()
		var has bool
		if conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, portalName).Store(&has) == nil && has {
			portalOK = true
			return
		}
		var names []string
		if conn.BusObject().Call("org.freedesktop.DBus.ListActivatableNames", 0).Store(&names) == nil {
			for _, n := range names {
				if n == portalName {
					portalOK = true
				}
			}
		}
	})
	return portalOK
}

// portalPickFolder shows the portal's folder chooser. ok is false when it was cancelled or the portal failed (err tells which).
func portalPickFolder(title, initial string) (dir string, ok bool, err error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return "", false, err
	}
	defer conn.Close()
	token := fmt.Sprintf("hh%d", time.Now().UnixNano())
	want := portalRequestPath(conn.Names()[0], token)
	if err = conn.AddMatchSignal(dbus.WithMatchObjectPath(want), dbus.WithMatchInterface(portalRequest), dbus.WithMatchMember("Response")); err != nil {
		return "", false, err
	}
	signals := make(chan *dbus.Signal, 8)
	conn.Signal(signals)
	parent, t, opts := portalOpenFileArgs(title, initial, token)
	var handle dbus.ObjectPath
	if err = conn.Object(portalName, portalPath).Call(portalChooser+".OpenFile", 0, parent, t, opts).Store(&handle); err != nil {
		return "", false, err
	}
	if handle != want { // older portals may differ; follow the handle they returned
		want = handle
		_ = conn.AddMatchSignal(dbus.WithMatchObjectPath(want), dbus.WithMatchInterface(portalRequest), dbus.WithMatchMember("Response"))
	}
	timeout := time.After(portalWaitLimit)
	for {
		select {
		case sig := <-signals:
			if sig.Path != want || sig.Name != portalRequest+".Response" || len(sig.Body) < 2 {
				continue
			}
			code, _ := sig.Body[0].(uint32)
			results, _ := sig.Body[1].(map[string]dbus.Variant)
			dir, ok = portalFolderFromResults(code, results)
			return dir, ok, nil
		case <-timeout:
			return "", false, fmt.Errorf("portal folder chooser timed out")
		}
	}
}
