package main

import (
	"os"
	"path/filepath"
	"strings"
)

// Linux desktop integration helpers; they are portable so they can be tested everywhere.

// appID is the Wayland app id and X11 WM_CLASS of the launcher window; it matches hexhaggle.desktop so the icon shows.
const appID = "hexhaggle"

func desktopQuote(s string) string {
	return "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "$", "\\$", "`", "\\`").Replace(s) + "\""
}

// desktopEntry returns the text of ~/.local/share/applications/hexhaggle.desktop for a launcher at exe. It carries the
// "Uninstall Hex & Haggle" action that KDE and GNOME show in the menu's right-click list (the native Linux uninstall).
func desktopEntry(exe, icon string) string {
	var b strings.Builder
	b.WriteString("[Desktop Entry]\nType=Application\nVersion=1.0\nName=Hex & Haggle\nGenericName=Hex & Haggle Launcher\n")
	b.WriteString("Comment=Open Hex & Haggle with your friends\n")
	b.WriteString("Exec=" + desktopQuote(exe) + "\n")
	b.WriteString("Path=" + filepath.Dir(exe) + "\n")
	if icon != "" {
		b.WriteString("Icon=" + icon + "\n")
	}
	b.WriteString("Terminal=false\nCategories=Game;\nStartupWMClass=" + appID + "\nActions=uninstall;\n")
	b.WriteString("\n[Desktop Action uninstall]\nName=Uninstall Hex & Haggle\nExec=" + desktopQuote(exe) + " --uninstall\n")
	if icon != "" {
		b.WriteString("Icon=" + icon + "\n")
	}
	return b.String()
}

// isOurDesktopFile tells whether a .desktop file was written by this launcher (current or the T-1052 name).
func isOurDesktopFile(text string) bool {
	return strings.Contains(text, "StartupWMClass="+appID) || strings.Contains(text, "StartupWMClass=hexhaggle-launcher")
}

// writeDesktopEntry creates the entry (and the icon) and repairs the Exec path after the launcher moved. It never touches an
// entry the user replaced with something that is not ours. dataHome is $XDG_DATA_HOME. It returns the files that are ours.
func writeDesktopEntry(dataHome, exe string, iconPNG []byte) ([]string, error) {
	apps := filepath.Join(dataHome, "applications")
	icons := filepath.Join(dataHome, "icons", "hicolor", "256x256", "apps")
	if err := os.MkdirAll(apps, 0755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(icons, 0755); err != nil {
		return nil, err
	}
	icon := filepath.Join(icons, appID+".png")
	if _, err := os.Stat(icon); err != nil && len(iconPNG) > 0 {
		if err := os.WriteFile(icon, iconPNG, 0644); err != nil {
			return nil, err
		}
	}
	path := filepath.Join(apps, appID+".desktop")
	want := desktopEntry(exe, icon)
	if old, err := os.ReadFile(path); err == nil {
		if string(old) == want {
			return []string{path, icon}, nil
		}
		if !isOurDesktopFile(string(old)) {
			return nil, nil // the user's own file: leave it alone
		}
	}
	return []string{path, icon}, os.WriteFile(path, []byte(want), 0755)
}

// removeOldDesktopEntry deletes the entry the T-1052 launcher wrote (hexhaggle-launcher.desktop and its icon) when it is ours.
func removeOldDesktopEntry(dataHome string) {
	path := filepath.Join(dataHome, "applications", "hexhaggle-launcher.desktop")
	if b, err := os.ReadFile(path); err == nil && isOurDesktopFile(string(b)) {
		_ = os.Remove(path)
		_ = os.Remove(filepath.Join(dataHome, "icons", "hicolor", "256x256", "apps", "hexhaggle-launcher.png"))
	}
}

// languageFromLocale maps LC_ALL / LC_MESSAGES / LANG style values to a launcher language. CJK languages fall back to English on
// Linux because the bundled fonts have no CJK glyphs.
func languageFromLocale(value string) string {
	v := strings.ToLower(value)
	switch {
	case strings.HasPrefix(v, "de"):
		return "de"
	case strings.HasPrefix(v, "fr"):
		return "fr"
	case strings.HasPrefix(v, "es"):
		return "es"
	case strings.HasPrefix(v, "pt"):
		return "pt-BR"
	case strings.HasPrefix(v, "ru"):
		return "ru"
	case strings.HasPrefix(v, "ja"):
		return "ja" // CJK glyphs come from the bundled subset font (font_linux.go)
	case strings.HasPrefix(v, "ko"):
		return "ko"
	case strings.HasPrefix(v, "zh"):
		return "zh-CN"
	}
	return "en"
}
