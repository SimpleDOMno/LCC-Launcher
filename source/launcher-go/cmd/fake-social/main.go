// fake-social serves the fake social API on localhost for launcher screenshots: fake-social [addr] [queue]
package main

import (
	"log"
	"net/http"
	"os"

	"hexhagglelauncher/internal/fakesocial"
)

func main() {
	addr := "127.0.0.1:8799"
	if len(os.Args) > 1 {
		addr = os.Args[1]
	}
	s := fakesocial.New()
	s.Players = []map[string]any{
		{"tester_id": "T-0042", "nickname": "Marta", "status": "idle", "game_version": "0.1.96"},
		{"tester_id": "T-0057", "nickname": "Old Pete", "status": "hosting", "game_version": "0.1.96"},
		{"tester_id": "T-0063", "nickname": "Quill", "status": "in_game", "game_version": "0.1.96"},
		{"tester_id": "T-0071", "nickname": "Brenna", "status": "hosting", "game_version": "0.1.96"},
		{"tester_id": "T-0081", "nickname": "Zed", "status": "hosting", "game_version": "0.1.96"},
		{"tester_id": "T-0073", "nickname": "Ines", "status": "in_game", "game_version": "0.1.96"},
		{"tester_id": "T-0072", "nickname": "Tomas", "status": "in_game", "game_version": "0.1.96"},
		{"tester_id": "T-0074", "nickname": "Ola", "status": "idle", "game_version": "0.1.96"},
		{"tester_id": "T-0090", "nickname": "Kira", "status": "idle", "game_version": "0.1.96"},
		{"tester_id": "T-0095", "nickname": "Pavel", "status": "idle", "game_version": "0.1.96"},
	}
	fr := func(id, nick string, online bool, status string) map[string]any {
		return map[string]any{"tester_id": id, "nickname": nick, "online": online, "status": status}
	}
	s.Friends = []map[string]any{fr("T-0057", "Old Pete", true, "hosting"), fr("T-0042", "Marta", true, "idle"), fr("T-0090", "Kira", true, "idle"),
		fr("T-0111", "Dana", false, "offline"), fr("T-0112", "Leo", false, "offline")}
	s.Incoming = []map[string]any{{"id": "r1", "from": "T-0073", "nickname": "Ines"}, {"id": "r2", "from": "T-0095", "nickname": "Pavel"}}
	s.Muted = []map[string]any{{"tester_id": "T-0072", "nickname": "Tomas"}}
	s.Blocked = []map[string]any{{"tester_id": "T-0200", "nickname": "Spammer"}}
	s.RefuseInvite = map[string]string{"T-0074": "friends only"}
	s.Seq = 12
	s.Chat = nil
	lines := []string{"Anyone up for the pawn shop run?", "Hosting now, join me.", "The cursed clock sold for 900!", "Which version are you on?", "0.1.96 here",
		"Bring the lantern, the cellar is dark.", "I will take the till tonight.", "Does the haggle timer reset on a counter-offer?", "Yes, it does.", "My game froze at the door once.", "Same, restart helped.", "Ready when you are."}
	who := [][2]string{{"T-0042", "Marta"}, {"T-0057", "Old Pete"}, {"T-0063", "Quill"}, {"T-0042", "Marta"}, {"T-0057", "Old Pete"}, {"T-0063", "Quill"}, {"T-0042", "Marta"}, {"T-0090", "Kira"}, {"T-0057", "Old Pete"}, {"T-0090", "Kira"}, {"T-0063", "Quill"}, {"T-0042", "Marta"}}
	for i, l := range lines {
		s.Chat = append(s.Chat, map[string]any{"seq": i + 1, "tester_id": who[i][0], "nickname": who[i][1], "text": l})
	}
	slot := func(state, id, nick string) map[string]any {
		return map[string]any{"state": state, "tester_id": id, "nickname": nick}
	}
	slotR := func(state, id, nick string, secs int) map[string]any {
		return map[string]any{"state": state, "tester_id": id, "nickname": nick, "reserved_seconds": secs}
	}
	s.Sessions = []map[string]any{
		{"session": "ABC123", "host_tester_id": "T-0057", "host_nickname": "Old Pete", "slots": []any{
			slot("taken", "T-0057", "Old Pete"), slot("taken", "T-0063", "Quill"), slotR("reserved", "HH-ME01", "You", 272), slot("free", "", "")}},
		{"session": "DEF456", "host_tester_id": "T-0071", "host_nickname": "Brenna", "slots": []any{
			slot("taken", "T-0071", "Brenna"), slot("taken", "T-0072", "Tomas"), slot("taken", "T-0073", "Ines"), slot("taken", "T-0074", "Ola")}},
		{"session": "GHI789", "host_tester_id": "T-0081", "host_nickname": "Zed", "slots": []any{
			slot("taken", "T-0081", "Zed"), slot("free", "", ""), slot("free", "", ""), slotR("reserved", "T-0090", "Kira", 95)}},
		{"session": "JKL012", "host_tester_id": "T-0120", "host_nickname": "Mina", "slots": []any{
			slot("taken", "T-0120", "Mina"), slot("taken", "T-0121", "Joss"), slot("free", "", ""), slot("free", "", "")}},
		{"session": "MNO345", "host_tester_id": "T-0130", "host_nickname": "Rufus", "slots": []any{
			slot("taken", "T-0130", "Rufus"), slotR("reserved", "T-0131", "Ada", 40), slotR("reserved", "T-0132", "Bo", 200), slot("free", "", "")}},
		{"session": "PQR678", "host_tester_id": "T-0140", "host_nickname": "Sol", "slots": []any{
			slot("taken", "T-0140", "Sol"), slot("taken", "T-0141", "Nia"), slot("taken", "T-0142", "Fox"), slot("taken", "T-0143", "Eli")}},
	}
	if len(os.Args) > 2 && os.Args[2] == "req" {
		s.FreshReqs = []map[string]any{{"id": "r1", "from": "T-0073", "nickname": "Ines"}}
	}
	if len(os.Args) > 2 && os.Args[2] == "wait" {
		s.WaitPos = 1000000
	}
	if len(os.Args) > 2 && os.Args[2] == "queue" {
		s.QueuePos = 1000000 // stays queued for the queue screenshot
	}
	log.Fatal(http.ListenAndServe(addr, s.Handler()))
}
