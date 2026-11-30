package launcher

import "fmt"

// RowAction is what the button of one player row in the Invite panel does.
type RowAction int

const (
	RowInvite RowAction = iota // friend idle: invite them to my game
	RowJoin                    // friend hosts / plays in a session with a free slot: take the slot and --join
	RowWait                    // their session is full or only has reserved slots: wait for my turn
	RowAccept                  // a slot is reserved for me in their session
)

// PlayerRow is the state of one player row: the action and, when the player hosts or plays in a session, that session.
type PlayerRow struct {
	Action        RowAction
	Session       *SessionInfo // nil for an idle friend
	Taken         int
	Reserved      int
	Free          int // joinable slots, bot slots included (a joining player takes a bot's slot)
	Bots          int // T-1324: of Free, the slots hired bots fill
	ReservedForMe bool
}

// Full is true for a session without a free chip and without a slot reserved for me: the row offers "wait for my turn".
func (r PlayerRow) Full() bool { return r.Session != nil && r.Free == 0 && !r.ReservedForMe }

// Summary is the line next to the chips, e.g. "2/4 - 1 reserved - 1 free".
func (r PlayerRow) Summary() string {
	if r.Session == nil {
		return ""
	}
	s := fmt.Sprintf("%d/%d", r.Taken, r.Taken+r.Reserved+r.Free)
	if r.Reserved > 0 {
		s += fmt.Sprintf(" - %d reserved", r.Reserved)
	}
	if open := r.Free - r.Bots; open > 0 {
		s += fmt.Sprintf(" - %d free", open)
	}
	if r.Bots > 0 {
		s += fmt.Sprintf(" - %d BOT", r.Bots)
	}
	return s
}

// SessionOf finds the session a player hosts or has a taken slot in.
func SessionOf(testerID string, sessions []SessionInfo) *SessionInfo {
	for i := range sessions {
		if sessions[i].HostTesterID == testerID {
			return &sessions[i]
		}
	}
	for i := range sessions {
		for _, sl := range sessions[i].Slots {
			if sl.State == "taken" && sl.TesterID == testerID {
				return &sessions[i]
			}
		}
	}
	return nil
}

// RowFor maps a presence row onto GET /friends/sessions (by host_tester_id / slot tester_id) for the viewer me.
func RowFor(p Player, sessions []SessionInfo, me string) PlayerRow {
	si := SessionOf(p.TesterID, sessions)
	if si == nil {
		return PlayerRow{Action: RowInvite}
	}
	r := PlayerRow{Session: si}
	reservedForMe := false
	for _, sl := range si.Slots {
		switch sl.State {
		case "taken":
			r.Taken++
		case "reserved":
			r.Reserved++
			if sl.TesterID == me {
				reservedForMe = true
			}
		default:
			r.Free++
			if sl.IsBot() {
				r.Bots++
			}
		}
	}
	r.ReservedForMe = reservedForMe
	switch {
	case reservedForMe:
		r.Action = RowAccept
	case r.Free > 0:
		r.Action = RowJoin
	default:
		r.Action = RowWait
	}
	return r
}
