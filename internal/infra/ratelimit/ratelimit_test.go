package ratelimit

import (
	"testing"
	"time"

	"github.com/gobyte-software/pareakit/internal/testutil"
)

func TestLimiter(t *testing.T) {
	now := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	l := New(4, 4, now)
	for i := range 4 {
		if !l.Allow(now) {
			t.Fatalf("message %d of the burst refused", i+1)
		}
	}
	if l.Allow(now) {
		t.Fatal("a fifth message in the same instant allowed")
	}
	if got := l.Wait(); got != 250*time.Millisecond {
		t.Fatalf("Wait = %v, want 250ms", got)
	}
	// A quarter of a second buys one message.
	now = now.Add(250 * time.Millisecond)
	if !l.Allow(now) || l.Allow(now) {
		t.Fatal("want exactly one message after 250ms")
	}
	// The bucket never holds more than its burst.
	now = now.Add(time.Hour)
	if l.Allow(now); l.Wait() != 0 {
		t.Fatalf("Wait = %v with tokens left, want 0", l.Wait())
	}
	for i := range 3 {
		if !l.Allow(now) {
			t.Fatalf("message %d after a long pause refused", i+2)
		}
	}
	if l.Allow(now) {
		t.Fatal("the bucket grew past its burst")
	}
	// A clock that steps back does no harm.
	if l.Allow(now.Add(-time.Minute)) {
		t.Fatal("a message was allowed when the clock went back")
	}
}

func TestClients(t *testing.T) {
	clock := testutil.NewClock()
	c := NewClients(3, clock.Now)
	for i := range 3 {
		if ok, _ := c.Allow("anna"); !ok {
			t.Fatalf("request %d refused", i+1)
		}
	}
	// Three a minute is one every 20 seconds.
	if ok, wait := c.Allow("anna"); ok || wait != 20*time.Second {
		t.Fatalf("fourth request: allowed %v, wait %v, want refused for 20s", ok, wait)
	}
	if !c.Exhausted("anna") || c.Exhausted("bob") || c.Exhausted("nobody") {
		t.Fatal("Exhausted is wrong about who has used up their allowance")
	}
	// Every client has its own budget.
	if ok, _ := c.Allow("bob"); !ok {
		t.Fatal("another client was refused")
	}
	clock.Advance(20 * time.Second)
	if c.Exhausted("anna") {
		t.Fatal("still exhausted after waiting as told")
	}
	if ok, _ := c.Allow("anna"); !ok {
		t.Fatal("refused after waiting as told")
	}
}

func TestClientsPrune(t *testing.T) {
	clock := testutil.NewClock()
	c := NewClients(2, clock.Now)
	c.Allow("anna")
	clock.Advance(30 * time.Second)
	c.Allow("bob")
	c.Prune()
	if c.Len() != 1 {
		t.Fatalf("%d clients remembered, want only bob", c.Len())
	}
	if _, ok := c.clients["bob"]; !ok {
		t.Fatal("bob was forgotten while still under the limit")
	}
	clock.Advance(30 * time.Second)
	c.Prune()
	if c.Len() != 0 {
		t.Fatalf("%d clients remembered, want none", c.Len())
	}
}
