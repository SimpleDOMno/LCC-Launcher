package launcher

import (
	"strconv"
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const DefaultBaseURL = "https://updates.example.com"

type Config struct {
	BaseURL    string
	UploadURL  string
	FriendKey  string
	TesterID   string
	Nickname   string
	InstallDir string
	// TutorialOverride (launcher.cfg tutorial_override=1) skips the tutorial gate for QA. No UI exposes it (T-1063).
	TutorialOverride bool
	// PlayMode (launcher.cfg play_mode=solo|coop) is the last Play choice (T-1119); empty = solo.
	PlayMode string
	// CoopPlayers (launcher.cfg coop_players=2|4, T-1220) is the size of the online co-op world; 0 = 4.
	CoopPlayers int
	// CoopHost (launcher.cfg coop_host=server|pc, T-1305 owner 2026-11-25): the co-op host switch. "server" (default) = the
	// world runs on the configured server; "pc" = the old co-op hosted on this PC (kept, off by default). Passed to the game as
	// --coop-host on every start.
	CoopHost string
	// WorldURL (launcher.cfg world_url, T-1305): the session manager's base URL; "" = BaseURL.
	WorldURL string
}

func DefaultConfig() Config {
	return Config{BaseURL: DefaultBaseURL, UploadURL: DefaultBaseURL + "/friends/upload"}
}

func LoadConfig(path string) (Config, error) {
	c := DefaultConfig()
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	defer f.Close()
	section := ""
	scanner := bufio.NewScanner(f)
	line := 0
	for scanner.Scan() {
		line++
		s := strings.TrimSpace(scanner.Text())
		if s == "" || strings.HasPrefix(s, ";") || strings.HasPrefix(s, "#") {
			continue
		}
		if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
			section = strings.ToLower(strings.TrimSpace(s[1 : len(s)-1]))
			continue
		}
		if section != "friends" {
			continue
		}
		parts := strings.SplitN(s, "=", 2)
		if len(parts) != 2 {
			return c, fmt.Errorf("invalid launcher.cfg line %d", line)
		}
		key := strings.ToLower(strings.TrimSpace(parts[0]))
		value := iniUnescape(strings.Trim(strings.TrimSpace(parts[1]), "\"'"))
		switch key {
		case "base_url":
			c.BaseURL = value
		case "upload_url":
			c.UploadURL = value
		case "friend_key":
			c.FriendKey = value
		case "tester_id":
			c.TesterID = value
		case "nickname":
			c.Nickname = value
		case "play_mode":
			c.PlayMode = NormalizePlayMode(value)
		case "coop_players":
			c.CoopPlayers = NormalizeCoopPlayers(atoiSafe(value))
		case "coop_host":
			c.CoopHost = NormalizeCoopHost(value)
		case "coop_server": // early T-1305 name: off = pc
			if strings.EqualFold(value, "off") && c.CoopHost == "" {
				c.CoopHost = CoopHostPC
			}
		case "world_url":
			c.WorldURL = value
		case "tutorial_override":
			c.TutorialOverride = value == "1" || strings.EqualFold(value, "true")
		case "install_dir":
			c.InstallDir = value
			if value != "" {
				c.InstallDir = filepath.Clean(value) // older launchers wrote doubled backslashes
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return c, err
	}
	if c.BaseURL == "" {
		c.BaseURL = DefaultBaseURL
	}
	if c.UploadURL == "" {
		c.UploadURL = strings.TrimRight(c.BaseURL, "/") + "/friends/upload"
	}
	return c, nil
}

func SaveConfig(path string, c Config) error {
	if c.BaseURL == "" {
		c.BaseURL = DefaultBaseURL
	}
	if c.UploadURL == "" {
		c.UploadURL = strings.TrimRight(c.BaseURL, "/") + "/friends/upload"
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	text := fmt.Sprintf("[friends]\nbase_url=\"%s\"\nupload_url=\"%s\"\nfriend_key=\"%s\"\ntester_id=\"%s\"\nnickname=\"%s\"\ninstall_dir=\"%s\"\n", iniEscape(c.BaseURL), iniEscape(c.UploadURL), iniEscape(c.FriendKey), iniEscape(c.TesterID), iniEscape(c.Nickname), iniEscape(c.InstallDir))
	if c.TutorialOverride {
		text += "tutorial_override=1\n"
	}
	if c.PlayMode != "" {
		text += "play_mode=" + NormalizePlayMode(c.PlayMode) + "\n"
	}
	if c.CoopPlayers != 0 {
		text += fmt.Sprintf("coop_players=%d\n", NormalizeCoopPlayers(c.CoopPlayers))
	}
	if c.CoopHost != "" {
		text += "coop_host=" + NormalizeCoopHost(c.CoopHost) + "\n"
	}
	if c.WorldURL != "" {
		text += fmt.Sprintf("world_url=\"%s\"\n", iniEscape(c.WorldURL))
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, []byte(text), 0600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}
func iniEscape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\\", "\\\\"), "\"", "\\\"")
}

// iniUnescape reverses iniEscape (SaveConfig doubles backslashes and escapes quotes, so Windows paths round-trip).
func iniUnescape(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	return strings.NewReplacer("\\\\", "\\", "\\\"", "\"").Replace(s)
}

func atoiSafe(v string) int {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0
	}
	return n
}
