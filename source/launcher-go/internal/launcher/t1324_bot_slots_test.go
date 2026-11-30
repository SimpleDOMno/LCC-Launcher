package launcher

import (
	"encoding/json"
	"testing"
)

// T-1324 (owner 2026-11-26): the session list shows a world's slots like `<player> <player> BOT BOT`; BOT slots are red and
// stay joinable (a joining player takes the slot, the bot leaves).
func botWorld() SessionInfo {
	var si SessionInfo
	raw := `{"kind":"world","session":"W1","host_tester_id":"A","slots":[
		{"state":"taken","kind":"player","tester_id":"A","nickname":"Anna"},
		{"state":"taken","kind":"player","tester_id":"B","nickname":"Bob"},
		{"state":"free","kind":"bot","nickname":"BOT"},
		{"state":"free","kind":"bot","nickname":"BOT"}],"bots":2,"max_bots":2}`
	if err := json.Unmarshal([]byte(raw), &si); err != nil {
		panic(err)
	}
	return si
}

func TestT1324SlotRowReadsPlayersThenRedBots(t *testing.T) {
	si := botWorld()
	text := SocialTextForLanguage("en")
	var labels []string
	for k := range si.Slots {
		style, label := ChipLook(text, si, k, "me")
		labels = append(labels, label)
		wantBot := k >= 2
		if (style == StyleBot) != wantBot {
			t.Errorf("chip %d style %v, bot=%v wanted", k, style, wantBot)
		}
	}
	if got := labels; got[0] != "Anna" || got[1] != "Bob" || got[2] != "BOT" || got[3] != "BOT" {
		t.Errorf("row text %q, want [Anna Bob BOT BOT]", got)
	}
	if si.BotSlots() != 2 {
		t.Errorf("bot slots %d", si.BotSlots())
	}
}

func TestT1324BotSlotsAreJoinable(t *testing.T) {
	si := botWorld()
	for k := 2; k < 4; k++ {
		if ChipActionFor(si, k, "me") != ChipJoin {
			t.Errorf("BOT chip %d is not a join button", k)
		}
	}
	row := RowFor(Player{TesterID: "A"}, []SessionInfo{si}, "me")
	if row.Action != RowJoin || row.Full() {
		t.Errorf("a world of 2 players + 2 bots must be joinable: action %v full %v", row.Action, row.Full())
	}
	if row.Summary() != "2/4 - 2 BOT" || row.Bots != 2 || row.Free != 2 {
		t.Errorf("summary %q bots %d free %d", row.Summary(), row.Bots, row.Free)
	}
	if si.FreeSlots() != 2 {
		t.Errorf("FreeSlots %d: bot slots are seats a joiner may take", si.FreeSlots())
	}
}

// A server older than T-1324 sends no kind: plain free slots, no BOT chips.
func TestT1324OldServerListHasNoBots(t *testing.T) {
	si := SessionInfo{Session: "S", HostTesterID: "H", Slots: slots("taken", "free")}
	if style, _ := ChipLook(SocialTextForLanguage("en"), si, 1, "me"); style != StyleFree {
		t.Errorf("old free slot style %v", style)
	}
	if r := RowFor(Player{TesterID: "H"}, []SessionInfo{si}, "me"); r.Bots != 0 || r.Summary() != "1/2 - 1 free" {
		t.Errorf("old list summary %q", r.Summary())
	}
}
