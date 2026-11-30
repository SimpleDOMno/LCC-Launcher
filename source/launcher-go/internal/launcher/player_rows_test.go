package launcher

import "testing"

func slots(states ...string) []SessionSlot {
	out := []SessionSlot{}
	for i, s := range states {
		out = append(out, SessionSlot{State: s, TesterID: string(rune('a' + i))})
	}
	return out
}

func TestRowFor(t *testing.T) {
	host := SessionInfo{Session: "S1", HostTesterID: "H", Slots: slots("taken", "taken", "reserved", "free")}
	full := SessionInfo{Session: "S2", HostTesterID: "F", Slots: slots("taken", "taken", "taken", "taken")}
	onlyRes := SessionInfo{Session: "S3", HostTesterID: "R", Slots: slots("taken", "reserved", "reserved", "reserved")}
	mine := SessionInfo{Session: "S4", HostTesterID: "M", Slots: []SessionSlot{{State: "taken", TesterID: "M"}, {State: "reserved", TesterID: "me"}, {State: "free"}, {State: "free"}}}
	all := []SessionInfo{host, full, onlyRes, mine}
	cases := []struct {
		name   string
		p      string
		action RowAction
		sum    string
	}{
		{"idle", "X", RowInvite, ""},
		{"hosting with free", "H", RowJoin, "2/4 - 1 reserved - 1 free"},
		{"in someone else's session", "b", RowJoin, "2/4 - 1 reserved - 1 free"},
		{"full", "F", RowWait, "4/4"},
		{"only reserved", "R", RowWait, "1/4 - 3 reserved"},
		{"reserved for me", "M", RowAccept, "1/4 - 1 reserved - 2 free"},
	}
	for _, c := range cases {
		r := RowFor(Player{TesterID: c.p}, all, "me")
		if r.Action != c.action || r.Summary() != c.sum {
			t.Errorf("%s: action %v summary %q", c.name, r.Action, r.Summary())
		}
	}
}
