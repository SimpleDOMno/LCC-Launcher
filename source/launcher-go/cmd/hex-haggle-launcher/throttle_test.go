package main

import (
	"sort"
	"testing"
	"time"
)

// fakeClock is a deterministic clock with timers.
type fakeClock struct {
	now    time.Time
	timers []fakeTimer
}
type fakeTimer struct {
	at time.Time
	f  func()
}

func (c *fakeClock) Now() time.Time { return c.now }
func (c *fakeClock) AfterFunc(d time.Duration, f func()) {
	c.timers = append(c.timers, fakeTimer{c.now.Add(d), f})
}

// Advance moves time forward, firing due timers in order.
func (c *fakeClock) Advance(d time.Duration) {
	end := c.now.Add(d)
	for {
		sort.SliceStable(c.timers, func(i, j int) bool { return c.timers[i].at.Before(c.timers[j].at) })
		if len(c.timers) == 0 || c.timers[0].at.After(end) {
			break
		}
		tm := c.timers[0]
		c.timers = c.timers[1:]
		c.now = tm.at
		tm.f()
	}
	c.now = end
}

func TestRepaintThrottleLimitsAndKeepsTrailing(t *testing.T) {
	clk := &fakeClock{now: time.Unix(1000, 0)}
	th := &repaintThrottle{Interval: 50 * time.Millisecond, Clock: clk}
	var times []time.Time
	post := func() { times = append(times, clk.Now()) }
	// A request every millisecond for 500 ms: exactly one post per 50 ms.
	for i := 0; i < 500; i++ {
		th.Request(post)
		clk.Advance(time.Millisecond)
	}
	clk.Advance(100 * time.Millisecond)
	if len(times) < 10 || len(times) > 11 {
		t.Fatalf("posts = %d, want 10 or 11 in 0.5s", len(times))
	}
	for i := 1; i < len(times); i++ {
		if gap := times[i].Sub(times[i-1]); gap < 50*time.Millisecond {
			t.Fatalf("posts %d and %d only %v apart", i-1, i, gap)
		}
	}
	// Two quick requests after a pause: one immediate post, one trailing.
	before := len(times)
	th.Request(post)
	th.Request(post)
	th.Request(post)
	if len(times) != before+1 {
		t.Fatalf("immediate posts = %d, want 1", len(times)-before)
	}
	clk.Advance(60 * time.Millisecond)
	if len(times) != before+2 {
		t.Fatal("trailing request lost or duplicated")
	}
}

func TestRepaintThrottleLateTimerDoesNotDouble(t *testing.T) {
	clk := &fakeClock{now: time.Unix(1000, 0)}
	th := &repaintThrottle{Interval: 50 * time.Millisecond, Clock: clk}
	n := 0
	post := func() { n++ }
	th.Request(post) // immediate
	clk.Advance(10 * time.Millisecond)
	th.Request(post) // trailing scheduled for +40ms
	// Time jumps past the interval before the timer is serviced.
	clk.now = clk.now.Add(45 * time.Millisecond)
	th.Request(post) // must not post on top of the pending trailing one
	if n != 1 {
		t.Fatalf("posts = %d, want 1 before the timer fires", n)
	}
	clk.Advance(time.Millisecond)
	if n != 2 {
		t.Fatalf("posts = %d, want 2 after the timer fires", n)
	}
}
