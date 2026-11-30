// Command world-proof runs the launcher's Co-op server-world flow (internal/launcher WorldFlow: request -> poll while
// starting -> join spec) against a real session manager and writes the result, for the T-1305 proof on real machines.
// It never prints the friend key: the key is read from a file.
//
//	world-proof -base http://192.0.2.10:8796 -tester T1305A -key-file key.txt -players 2 -out spec.json [-fresh]
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"hexhagglelauncher/internal/launcher"
)

func main() {
	base := flag.String("base", launcher.DefaultBaseURL, "session manager base URL (launcher.cfg world_url / base_url)")
	tester := flag.String("tester", "", "tester id")
	keyFile := flag.String("key-file", "", "file holding the friend key")
	players := flag.Int("players", 4, "2 or 4")
	fresh := flag.Bool("fresh", false, "always a new world")
	out := flag.String("out", "", "write the result JSON here")
	timeout := flag.Duration("timeout", 4*time.Minute, "world start timeout")
	flag.Parse()
	key, err := os.ReadFile(*keyFile)
	if err != nil || *tester == "" {
		fmt.Fprintln(os.Stderr, "need -tester and a readable -key-file")
		os.Exit(2)
	}
	client := &launcher.SocialClient{BaseURL: *base, FriendKey: strings.TrimSpace(string(key)), TesterID: *tester}
	started := time.Now()
	var states []map[string]any
	flow := launcher.WorldFlow{Client: client, Timeout: *timeout, OnState: func(r launcher.WorldReply) {
		states = append(states, map[string]any{"at_s": time.Since(started).Seconds(), "status": r.Status, "world": r.World})
		fmt.Printf("%.1fs %s %s\n", time.Since(started).Seconds(), r.Status, r.World)
	}}
	spec, err := flow.Run(context.Background(), *players, *fresh)
	result := map[string]any{"states": states, "elapsed_s": time.Since(started).Seconds()}
	if err != nil {
		result["error"] = err.Error()
	} else {
		result["spec"] = json.RawMessage(spec)
	}
	data, _ := json.MarshalIndent(result, "", " ")
	if *out != "" {
		_ = os.WriteFile(*out, data, 0o600)
	}
	fmt.Println(string(data))
	if err != nil {
		os.Exit(1)
	}
}
