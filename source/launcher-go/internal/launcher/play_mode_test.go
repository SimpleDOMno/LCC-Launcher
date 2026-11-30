package launcher

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// T-1119: Solo (offline) is the default, Co-op is chosen explicitly, and only a solo launch may start offline.
func TestPlayModeDefaultsToSoloAndMapsToGameArgs(t *testing.T) {
	for in, want := range map[string]string{"": "solo", "solo": "solo", "SOLO": "solo", "nonsense": "solo", "coop": "coop", " Coop ": "coop"} {
		if got := NormalizePlayMode(in); got != want {
			t.Errorf("NormalizePlayMode(%q) = %q, want %q", in, got, want)
		}
	}
	if got := PlayModeArgs(""); !reflect.DeepEqual(got, []string{"--solo"}) {
		t.Errorf("default args %v", got)
	}
	if got := PlayModeArgs("coop"); !reflect.DeepEqual(got, []string{"--coop"}) {
		t.Errorf("coop args %v", got)
	}
}

func TestOnlyASoloLaunchMayStartOffline(t *testing.T) {
	if !AllowsOfflineStart(PlayModeArgs("solo")) {
		t.Error("solo must start without the update server")
	}
	for _, args := range [][]string{PlayModeArgs("coop"), HostArgs(), JoinArgs([]byte(`{"type":"host","lan":"1.2.3.4:24680"}`)), nil} {
		if AllowsOfflineStart(args) {
			t.Errorf("%v must keep the play-latest rule", args)
		}
	}
}

func TestPlayModeIsRememberedInLauncherCfg(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.cfg")
	c := DefaultConfig()
	c.PlayMode = "coop"
	if err := SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.PlayMode != "coop" {
		t.Fatalf("play mode %q after reload", loaded.PlayMode)
	}
	c.PlayMode = ""
	if err := SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	loaded, _ = LoadConfig(path)
	if NormalizePlayMode(loaded.PlayMode) != "solo" {
		t.Fatalf("an unset choice must play solo, got %q", loaded.PlayMode)
	}
}

func TestPlayModeChooserHasCopyForEveryLanguage(t *testing.T) {
	for _, language := range SupportedLauncherLanguages() {
		text := PlayModeTextFor(language)
		for name, value := range map[string]string{"solo": text.Solo, "coop": text.Coop, "solo hint": text.SoloHint,
			"coop hint": text.CoopHint, "offline start": text.OfflineStart} {
			if value == "" {
				t.Errorf("%s copy missing in %s", name, language)
			}
		}
	}
	if PlayModeTextFor("xx").Solo != PlayModeTextFor("en").Solo {
		t.Error("unknown language must fall back to English")
	}
}

func TestPlayModeArgsForCoopPlayersT1220(t *testing.T) {
	if got := PlayModeArgsFor("solo", 2); !reflect.DeepEqual(got, []string{"--solo"}) {
		t.Fatalf("solo must stay --solo, got %v", got)
	}
	// T-1337 (owner 2026-11-29: "I have been told to keep only 4 players version ... Cut the 2 players version"): a world asked
	// for 2 is a 4-player world (was --players=2 before T-1337)
	if got := PlayModeArgsFor("coop", 2); !reflect.DeepEqual(got, []string{"--coop", "--players=4"}) {
		t.Fatalf("coop 2: %v", got)
	}
	if got := PlayModeArgsFor("coop", 0); !reflect.DeepEqual(got, []string{"--coop", "--players=4"}) {
		t.Fatalf("coop default: %v", got)
	}
	if got := HostArgsFor(2); !reflect.DeepEqual(got, []string{"--host", "--players=4"}) { // T-1337: 2 is off (owner 2026-11-29)
		t.Fatalf("host 2: %v", got)
	}
	if got := HostArgsFor(3); !reflect.DeepEqual(got, []string{"--host", "--players=4"}) {
		t.Fatalf("host 3: %v", got)
	}
	if AllowsOfflineStart(PlayModeArgsFor("coop", 2)) {
		t.Fatal("co-op must keep the play-latest rule")
	}
}

func TestCoopPlayerCountsDataDrivenDefaultAndLabels(t *testing.T) {
	// T-1337 (owner 2026-11-29, "keep only 4 players version"): 2 is no longer offered, so it normalises to 4 like any other number
	if NormalizeCoopPlayers(0) != 4 || NormalizeCoopPlayers(3) != 4 || NormalizeCoopPlayers(2) != 4 {
		t.Fatal("normalise: default 4, only offered counts kept")
	}
	for _, n := range CoopPlayerCounts {
		if NormalizeCoopPlayers(n) != n {
			t.Fatalf("offered count %d not kept", n)
		}
	}
	for code := range playerCountTexts {
		if PlayerCountLabel(code, 2) == "" {
			t.Fatalf("no label for %s", code)
		}
	}
	if PlayerCountLabel("xx", 4) != "4 players" {
		t.Fatal("unknown language falls back to English")
	}
}

// T-1337 (owner 2026-11-29: "keep only 4 players version ... Cut the 2 players version (tun of as a swithch for now)").
func TestT1337TwoPlayerWorldsAreSwitchedOffButKept(t *testing.T) {
	if TwoPlayerWorldsOn {
		t.Fatal("the 2-player world must be switched off")
	}
	if !reflect.DeepEqual(CoopPlayerCounts, []int{4}) {
		t.Fatalf("offered counts %v, want only 4", CoopPlayerCounts)
	}
	if !reflect.DeepEqual(offeredCoopPlayerCounts(true), []int{2, 4}) {
		t.Fatalf("the switch must bring the 2-player chip back: %v", offeredCoopPlayerCounts(true))
	}
	for _, n := range []int{0, 1, 2, 3, 4, 5} {
		if NormalizeCoopPlayers(n) != 4 {
			t.Errorf("players %d -> %d, want 4", n, NormalizeCoopPlayers(n))
		}
	}
	if got := PlayModeArgsFor("coop", 2); !reflect.DeepEqual(got, []string{"--coop", "--players=4"}) {
		t.Errorf("Play sends %v", got)
	}
	if got := HostArgsFor(2); !reflect.DeepEqual(got, []string{"--host", "--players=4"}) {
		t.Errorf("Invite/host sends %v", got)
	}
	// an old launcher.cfg that still says coop_players=2 is a 4-player world (and is written back as 4)
	path := filepath.Join(t.TempDir(), "launcher.cfg")
	if err := os.WriteFile(path, []byte("[friends]\ncoop_players=2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil || cfg.CoopPlayers != 4 {
		t.Fatalf("old cfg coop_players=2 read as %d (%v)", cfg.CoopPlayers, err)
	}
	if err := SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "coop_players=4") || strings.Contains(string(data), "coop_players=2") {
		t.Errorf("saved cfg: %q", data)
	}
}
