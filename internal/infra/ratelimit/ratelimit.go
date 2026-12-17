// Package ratelimit limits how fast a client may do something.
package ratelimit

import (
	"sync"
	"time"
)

// Limiter is a token bucket. It is not safe for concurrent use.
type Limiter struct {
	rate   float64 // tokens added per second
	burst  float64 // the most tokens the bucket holds
	tokens float64
	last   time.Time
}

// New returns a full bucket that holds burst tokens and gains perSecond
// tokens a second.
func New(perSecond, burst float64, now time.Time) *Limiter {
	return &Limiter{rate: perSecond, burst: burst, tokens: burst, last: now}
}

func (l *Limiter) refill(now time.Time) {
	if d := now.Sub(l.last); d > 0 {
		l.tokens = min(l.burst, l.tokens+d.Seconds()*l.rate)
		l.last = now
	}
}

// Allow reports whether something happening now is within the limit.
func (l *Limiter) Allow(now time.Time) bool {
	l.refill(now)
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}

// Wait returns how long until Allow succeeds again.
func (l *Limiter) Wait() time.Duration {
	if l.tokens >= 1 {
		return 0
	}
	return time.Duration((1 - l.tokens) / l.rate * float64(time.Second))
}

// Clients gives every client its own bucket of perMinute tokens. It is safe
// for concurrent use.
type Clients struct {
	perMinute int
	now       func() time.Time

	mu      sync.Mutex
	clients map[string]*Limiter
}

// NewClients returns a limiter that allows each client perMinute a minute,
// on the clock now.
func NewClients(perMinute int, now func() time.Time) *Clients {
	return &Clients{perMinute: perMinute, now: now, clients: make(map[string]*Limiter)}
}

// Allow reports whether the client may go ahead now. If not, it also returns
// how long the client should wait.
func (c *Clients) Allow(client string) (bool, time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	l, ok := c.clients[client]
	if !ok {
		l = New(float64(c.perMinute)/60, float64(c.perMinute), now)
		c.clients[client] = l
	}
	if l.Allow(now) {
		return true, 0
	}
	return false, l.Wait()
}

// Exhausted reports whether the client has used up its allowance for now.
// It does not count as a use.
func (c *Clients) Exhausted(client string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	l, ok := c.clients[client]
	if !ok {
		return false
	}
	l.refill(c.now())
	return l.tokens < 1
}

// Prune forgets the clients whose bucket is full again, which is the same
// as never having seen them.
func (c *Clients) Prune() {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for client, l := range c.clients {
		l.refill(now)
		if l.tokens >= l.burst {
			delete(c.clients, client)
		}
	}
}

// Len returns the number of clients remembered.
func (c *Clients) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.clients)
}
