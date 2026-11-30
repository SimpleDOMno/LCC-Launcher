package main

import (
	"context"
	"errors"
	"time"

	"hexhagglelauncher/internal/launcher"
)

// T-1305 (0.3.16 S1): Co-op = a world on the server. Play (Co-op chosen) asks the session manager for this player's world
// (new, or the existing one restarted from its save), shows "Starting your online world…" while it boots, then starts the
// game as a client with --join <world spec>. A server without worlds (404) falls back to the old Co-op (listen server on
// this PC). Solo and the tutorial are untouched.

// worldFlowTimeout is how long the launcher waits for a world to boot (tests shorten it).
var worldFlowTimeout = 4 * time.Minute

// worldFlowInterval is the poll interval while the world boots (tests shorten it).
var worldFlowInterval = 2 * time.Second

// worldPlay starts the game (tests record the arguments instead).
var worldPlay = func(w *launcherWindow, args ...string) bool { return w.play(args...) }

// serverWorldOn: Co-op goes to the server (launcher.cfg coop_host=server, the default) and the launcher has a friend key.
func (s *socialUI) serverWorldOn() bool {
	s.w.mu.RLock()
	on := s.w.config.CoopOnServer()
	s.w.mu.RUnlock()
	s.mu.RLock()
	defer s.mu.RUnlock()
	return on && s.client != nil
}

// worldClient talks to the session manager (world_url, default base_url) with this player's key.
func (s *socialUI) worldClient() *launcher.SocialClient {
	s.w.mu.RLock()
	base := s.w.config.WorldBaseURL()
	s.w.mu.RUnlock()
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.client == nil {
		return nil
	}
	c := *s.client
	c.BaseURL = base
	return &c
}

// startServerWorld runs the world request in the background; it reports whether the start was taken on (false = busy or
// blocked). The game starts once the world is ready.
func (s *socialUI) startServerWorld(players int) bool {
	if s.blockedByTutorial() {
		return false
	}
	client := s.worldClient()
	if client == nil {
		return false
	}
	s.mu.Lock()
	if s.worldStarting {
		s.mu.Unlock()
		return false
	}
	s.worldStarting = true
	s.mu.Unlock()
	text := launcher.WorldTextFor(uiLanguage())
	s.setLine(text.Starting)
	go func() {
		defer func() {
			s.mu.Lock()
			s.worldStarting = false
			s.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), worldFlowTimeout+30*time.Second)
		defer cancel()
		spec, err := launcher.WorldFlow{Client: client, Timeout: worldFlowTimeout, Interval: worldFlowInterval}.Run(ctx, players, false)
		if errors.Is(err, launcher.ErrNoWorldServer) {
			s.setLine("")
			// the old Co-op hosted on this PC; the explicit --coop-host=pc (the game takes the first one) stops the game from asking again
			worldPlay(s.w, append(launcher.PlayModeArgsFor(launcher.PlayModeCoop, players), launcher.CoopHostArg(launcher.CoopHostPC))...)
			return
		}
		if err != nil {
			s.setLine(text.Message(err))
			return
		}
		s.setLine("")
		s.flow.SetWorld(spec)
		s.mu.Lock()
		s.inSession = true // the world gave me a slot; leaving the game frees it (the world keeps running)
		s.mu.Unlock()
		if !worldPlay(s.w, launcher.JoinArgs(spec)...) {
			s.setLine(s.text.CloseGame)
		}
	}()
	return true
}
