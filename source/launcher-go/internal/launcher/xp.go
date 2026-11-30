package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// T-1085: the player's level. The game writes user://player_xp.json ({"xp": total, "level": 1..99, "tutorial_xp": n}); the launcher
// shows "Level N" on the profile and mirrors {"level", "xp"} to the friends server (POST /friends/progress, field "xp").

// MaxPlayerLevel is the level cap of the game (data/xp_levels.json "max_level").
const MaxPlayerLevel = 99

// PlayerXP is the parsed player_xp.json. The zero value means level 0 = unknown (nothing played yet).
type PlayerXP struct {
	Level int `json:"level"`
	XP    int `json:"xp"`
}

// XPPath is the game's file in its user folder.
func XPPath(dir string) string { return filepath.Join(dir, "player_xp.json") }

// ParsePlayerXP reads the game's file; anything unreadable or out of range is the zero value, never an error.
func ParsePlayerXP(data []byte) PlayerXP {
	var p PlayerXP
	if json.Unmarshal(data, &p) != nil || p.Level < 1 || p.Level > MaxPlayerLevel || p.XP < 0 {
		return PlayerXP{}
	}
	return p
}

// LoadLocalXP reads player_xp.json (a missing file is the zero value).
func LoadLocalXP(dir string) PlayerXP {
	data, _ := os.ReadFile(XPPath(dir))
	return ParsePlayerXP(data)
}

// Max keeps the higher of two (a level is never lowered by a merge).
func (p PlayerXP) Max(o PlayerXP) PlayerXP {
	if o.XP > p.XP || (o.XP == p.XP && o.Level > p.Level) {
		return o
	}
	return p
}
