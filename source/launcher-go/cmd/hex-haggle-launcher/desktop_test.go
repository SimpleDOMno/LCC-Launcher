package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopEntryContent(t *testing.T) {
	got := desktopEntry("/home/u/Games/HexHaggleLauncher-linux-x86_64", "/icons/x.png")
	for _, want := range []string{"[Desktop Entry]", "Type=Application", "Name=Hex & Haggle", `Exec="/home/u/Games/HexHaggleLauncher-linux-x86_64"`, "Icon=/icons/x.png", "Categories=Game;", "Terminal=false", "StartupWMClass=hexhaggle", "Actions=uninstall;", "[Desktop Action uninstall]", "Name=Uninstall Hex & Haggle", `Exec="/home/u/Games/HexHaggleLauncher-linux-x86_64" --uninstall`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if !strings.Contains(desktopEntry(`/a b/"c"$d`, ""), `Exec="/a b/\"c\"\$d"`) {
		t.Error("Exec must quote spaces, quotes and $")
	}
}

func TestWriteDesktopEntryFirstRunRepairAndForeignFile(t *testing.T) {
	data := t.TempDir()
	if _, err := writeDesktopEntry(data, "/opt/hh/launcher", []byte("PNG")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(data, "applications", "hexhaggle.desktop")
	first, _ := os.ReadFile(path)
	if !strings.Contains(string(first), `Exec="/opt/hh/launcher"`) {
		t.Fatalf("%s", first)
	}
	if icon, err := os.ReadFile(filepath.Join(data, "icons", "hicolor", "256x256", "apps", "hexhaggle.png")); err != nil || string(icon) != "PNG" {
		t.Fatalf("icon: %v", err)
	}
	if _, err := writeDesktopEntry(data, "/new/place/launcher", []byte("PNG")); err != nil { // the launcher moved: repair the path
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(path); !strings.Contains(string(again), `Exec="/new/place/launcher"`) {
		t.Fatalf("not repaired: %s", again)
	}
	if err := os.WriteFile(path, []byte("[Desktop Entry]\nName=mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := writeDesktopEntry(data, "/x", nil); err != nil {
		t.Fatal(err)
	}
	if kept, _ := os.ReadFile(path); !strings.Contains(string(kept), "Name=mine") {
		t.Fatal("a user's own entry was overwritten")
	}
}

func TestLanguageFromLocale(t *testing.T) {
	cases := map[string]string{"de_DE.UTF-8": "de", "fr_CA": "fr", "pt_BR.UTF-8": "pt-BR", "ru_RU": "ru", "es_MX": "es", "ja_JP.UTF-8": "ja", "ko_KR.UTF-8": "ko", "zh_CN.UTF-8": "zh-CN", "zh_TW": "zh-CN", "en_US.UTF-8": "en", "": "en"}
	for in, want := range cases {
		if got := languageFromLocale(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestRemoveOldDesktopEntryOnlyWhenOurs(t *testing.T) {
	data := t.TempDir()
	apps := filepath.Join(data, "applications")
	os.MkdirAll(apps, 0o755)
	old := filepath.Join(apps, "hexhaggle-launcher.desktop")
	os.WriteFile(old, []byte("[Desktop Entry]\nStartupWMClass=hexhaggle-launcher\n"), 0o644)
	removeOldDesktopEntry(data)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("our old entry should be removed")
	}
	os.WriteFile(old, []byte("[Desktop Entry]\nName=someone else\n"), 0o644)
	removeOldDesktopEntry(data)
	if _, err := os.Stat(old); err != nil {
		t.Error("a foreign entry must stay")
	}
}
