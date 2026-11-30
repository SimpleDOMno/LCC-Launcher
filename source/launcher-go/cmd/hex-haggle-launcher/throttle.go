package main

import (
	"sync"
	"time"
)

// throttleClock abstracts time so the throttle can be tested without sleeping.
type throttleClock interface {
	Now() time.Time
	AfterFunc(d time.Duration, f func())
}

type realClock struct{}

func (realClock) Now() time.Time                      { return time.Now() }
func (realClock) AfterFunc(d time.Duration, f func()) { time.AfterFunc(d, f) }

// repaintThrottle limits repaint requests to one post per interval, with a
// trailing request so the last update is never lost.
type repaintThrottle struct {
	mu       sync.Mutex
	last     time.Time
	pending  bool
	Interval time.Duration
	Clock    throttleClock // nil = real time
}

const repaintInterval = 50 * time.Millisecond // ~20 per second

func (t *repaintThrottle) Request(post func()) {
	t.mu.Lock()
	clk := t.Clock
	if clk == nil {
		clk = realClock{}
	}
	interval := t.Interval
	if interval == 0 {
		interval = repaintInterval
	}
	// A trailing post is already scheduled: it covers this request. (Posting
	// now as well, when the timer fires late, doubled the rate.)
	if t.pending {
		t.mu.Unlock()
		return
	}
	now := clk.Now()
	since := now.Sub(t.last)
	if t.last.IsZero() || since >= interval {
		t.last = now
		t.mu.Unlock()
		post()
		return
	}
	t.pending = true
	t.mu.Unlock()
	clk.AfterFunc(interval-since, func() {
		t.mu.Lock()
		t.pending = false
		t.last = clk.Now()
		t.mu.Unlock()
		post()
	})
}
