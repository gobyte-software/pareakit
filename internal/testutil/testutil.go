// Package testutil holds what the tests of several packages share: a clock
// that only moves when told to, and a connection that records what it is
// sent.
package testutil

import (
	"slices"
	"sync"
	"time"
)

// Clock is a clock that only moves when a test advances it.
type Clock struct {
	mu     sync.Mutex
	t      time.Time
	timers []*timer
}

type timer struct {
	at   time.Time
	f    func()
	done bool // fired or stopped
}

// NewClock returns a clock set to an evening in December 2026.
func NewClock() *Clock {
	return &Clock{t: time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)}
}

// Now returns the clock's time.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// Advance moves the clock and runs the timers that are due, earliest first,
// on the calling goroutine.
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	var due []*timer
	for _, tm := range c.timers {
		if !tm.done && !tm.at.After(c.t) {
			tm.done = true
			due = append(due, tm)
		}
	}
	c.timers = slices.DeleteFunc(c.timers, func(tm *timer) bool { return tm.done })
	c.mu.Unlock()

	slices.SortStableFunc(due, func(a, b *timer) int { return a.at.Compare(b.at) })
	for _, tm := range due {
		tm.f()
	}
}

// AfterFunc is time.AfterFunc on this clock. It returns the timer's Stop.
func (c *Clock) AfterFunc(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	tm := &timer{at: c.t.Add(d), f: f}
	c.timers = append(c.timers, tm)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		if tm.done {
			return false
		}
		tm.done = true
		return true
	}
}

// Pending returns the number of timers waiting to fire.
func (c *Clock) Pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, tm := range c.timers {
		if !tm.done {
			n++
		}
	}
	return n
}

// Conn is an in-memory connection that records what a table sends.
type Conn struct {
	mu     sync.Mutex
	msgs   []any
	closed bool
}

// Send records msg.
func (c *Conn) Send(msg any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.msgs = append(c.msgs, msg)
}

// Close marks the connection closed.
func (c *Conn) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
}

// IsClosed reports whether Close was called.
func (c *Conn) IsClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// Take returns the messages received since the last call.
func (c *Conn) Take() []any {
	c.mu.Lock()
	defer c.mu.Unlock()
	msgs := c.msgs
	c.msgs = nil
	return msgs
}
