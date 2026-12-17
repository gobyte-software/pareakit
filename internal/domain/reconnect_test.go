package domain

import (
	"strings"
	"testing"
	"time"

	"github.com/gobyte-software/pareakit/internal/testutil"
)

// sit joins a player and returns the connection and the seat's token.
func sit(t *testing.T, tbl *Table, name string) (*fakeConn, string) {
	t.Helper()
	c := &fakeConn{}
	tbl.Join(c, name)
	return c, tokenOf(t, tbl, c)
}

// tokenOf returns the token in the joined message c received, and drops
// everything else c received so far.
func tokenOf(t *testing.T, tbl *Table, c *fakeConn) string {
	t.Helper()
	settle(t, tbl)
	for _, m := range c.Take() {
		if j, ok := m.(JoinedMsg); ok {
			return j.Token
		}
	}
	t.Fatal("no joined message")
	return ""
}

func clockTable(t *testing.T, cfg Config) (*Table, *testutil.Clock) {
	t.Helper()
	clock := testutil.NewClock()
	cfg.After = clock.AfterFunc
	return counterTable(t, &counter{}, cfg), clock
}

// seats describes the table: "p1:A p2:B(away)".
func seats(t *testing.T, tbl *Table) string {
	t.Helper()
	var s []string
	on(t, tbl, func() {
		for _, p := range tbl.Players() {
			d := p.ID() + ":" + p.Name()
			if !p.Connected() {
				d += "(away)"
			}
			s = append(s, d)
		}
	})
	return strings.Join(s, " ")
}

func wantSeats(t *testing.T, tbl *Table, want string) {
	t.Helper()
	if got := seats(t, tbl); got != want {
		t.Fatalf("seats = %q, want %q", got, want)
	}
}

func TestTokens(t *testing.T) {
	tbl := openTable(t, Config{})
	_, a := sit(t, tbl, "A")
	_, b := sit(t, tbl, "B")
	for _, token := range []string{a, b} {
		// The table's code, a dot, and 128 bits in base64url.
		code, random, ok := strings.Cut(token, ".")
		if !ok || code != "BCDF" || len(random) != 22 || strings.ContainsAny(random, "+/=") {
			t.Fatalf("token = %q", token)
		}
	}
	if a == b {
		t.Fatal("two seats share a token")
	}
}

func TestResumeInLobby(t *testing.T) {
	tbl, clock := clockTable(t, Config{})
	a, token := sit(t, tbl, "A")
	b, _ := sit(t, tbl, "B")
	views(t, tbl, b)

	tbl.Leave(a)
	wantSeats(t, tbl, "p1:A(away) p2:B")
	if got := oneView(t, tbl, b); !strings.Contains(got, `{"id":"p1","name":"A","connected":false}`) {
		t.Fatalf("view = %s, want A shown as away", got)
	}

	// Back on a new connection, 59 seconds later: same seat, same token.
	clock.Advance(59 * time.Second)
	a2 := &fakeConn{}
	tbl.Resume(a2, token)
	settle(t, tbl)
	msgs := a2.Take()
	if len(msgs) != 2 || msgs[0] != any(newJoined("p1", token)) {
		t.Fatalf("received %v, want joined p1 with the same token, then a view", msgs)
	}
	if v, ok := msgs[1].(ViewMsg); !ok || !strings.Contains(string(v.View), `{"id":"p1","name":"A","connected":true}`) {
		t.Fatalf("second message = %v, want the lobby view", msgs[1])
	}
	if got := oneView(t, tbl, b); !strings.Contains(got, `{"id":"p1","name":"A","connected":true}`) {
		t.Fatalf("view = %s, want A shown as back", got)
	}
	if n := clock.Pending(); n != 0 {
		t.Fatalf("%d grace timers still running", n)
	}

	// The seat is safe from now on, and the old connection gets nothing.
	clock.Advance(time.Hour)
	wantSeats(t, tbl, "p1:A p2:B")
	expect(t, tbl, a)

	// The new connection is the player.
	tbl.Start(a2)
	tbl.Act(a2, inc(1))
	expect(t, tbl, a2)
}

func TestGraceRunsOut(t *testing.T) {
	tbl, clock := clockTable(t, Config{})
	a, token := sit(t, tbl, "A")
	b, _ := sit(t, tbl, "B")
	tbl.Leave(a)
	views(t, tbl, b)

	clock.Advance(DefaultReconnectGrace - time.Second)
	wantSeats(t, tbl, "p1:A(away) p2:B")
	clock.Advance(time.Second)
	wantSeats(t, tbl, "p2:B")
	if got := oneView(t, tbl, b); !strings.Contains(got, `"players":[{"id":"p2","name":"B","connected":true}]`) {
		t.Fatalf("view = %s, want only B", got)
	}

	// The token died with the seat, and the name is free.
	late := &fakeConn{}
	tbl.Resume(late, token)
	expect(t, tbl, late, BadToken)
	tbl.Join(late, "A")
	expect(t, tbl, late, newJoined("p3", ""))
}

func TestGraceIsConfigurable(t *testing.T) {
	tbl, clock := clockTable(t, Config{ReconnectGrace: 5 * time.Second})
	a, _ := sit(t, tbl, "A")
	tbl.Leave(a)
	settle(t, tbl)
	clock.Advance(4 * time.Second)
	wantSeats(t, tbl, "p1:A(away)")
	clock.Advance(time.Second)
	wantSeats(t, tbl, "")
}

// Each lost connection gets its own full grace period.
func TestGraceStartsAgainAfterEachDrop(t *testing.T) {
	tbl, clock := clockTable(t, Config{})
	a, token := sit(t, tbl, "A")

	tbl.Leave(a)
	settle(t, tbl)
	clock.Advance(30 * time.Second)
	a2 := &fakeConn{}
	tbl.Resume(a2, token)
	settle(t, tbl)
	clock.Advance(10 * time.Second)
	tbl.Leave(a2)
	settle(t, tbl)

	// 60 seconds after the first drop, but only 20 after the second.
	clock.Advance(20 * time.Second)
	wantSeats(t, tbl, "p1:A(away)")
	clock.Advance(40 * time.Second)
	wantSeats(t, tbl, "")
}

// A grace period that ran out just as the player came back must not take
// the seat away.
func TestStaleGraceIsIgnored(t *testing.T) {
	tbl, _ := clockTable(t, Config{})
	a, token := sit(t, tbl, "A")
	tbl.Leave(a)
	a2 := &fakeConn{}
	tbl.Resume(a2, token)
	tbl.Leave(a2)
	on(t, tbl, func() {
		p := tbl.Players()[0]
		tbl.giveUpSeat(p, p.drops-1)
	})
	wantSeats(t, tbl, "p1:A(away)")
}

func TestResumeWhilePlaying(t *testing.T) {
	tbl, clock := clockTable(t, Config{})
	a, _ := sit(t, tbl, "A")
	b, token := sit(t, tbl, "B")
	tbl.Start(a)
	tbl.Act(b, inc(2))
	tbl.Leave(b)
	settle(t, tbl)
	if n := clock.Pending(); n != 0 {
		t.Fatalf("%d grace timers running during the game", n)
	}

	// The game goes on, and the seat waits as long as it takes.
	tbl.Act(a, inc(1))
	clock.Advance(time.Hour)
	wantSeats(t, tbl, "p1:A p2:B(away)")

	b2 := &fakeConn{}
	tbl.Resume(b2, token)
	settle(t, tbl)
	msgs := b2.Take()
	if len(msgs) != 2 || msgs[0] != any(newJoined("p2", token)) {
		t.Fatalf("received %v, want joined p2 then a view", msgs)
	}
	// The view is the game as it is now, with what B did before.
	if v, ok := msgs[1].(ViewMsg); !ok || v.State != "playing" || string(v.View) != `{"mine":2,"total":3}` {
		t.Fatalf("second message = %v", msgs[1])
	}
	wantSeats(t, tbl, "p1:A p2:B")

	tbl.Act(b2, inc(1))
	if got := oneView(t, tbl, b2); !strings.HasSuffix(got, `{"mine":3,"total":4}`) {
		t.Fatalf("view = %s", got)
	}
}

// A seat that was being held when the game began is kept like any other.
func TestGameStartsDuringGrace(t *testing.T) {
	tbl, clock := clockTable(t, Config{MinPlayers: 2})
	a, _ := sit(t, tbl, "A")
	b, token := sit(t, tbl, "B")
	tbl.Leave(b)
	tbl.Start(a)
	settle(t, tbl)
	clock.Advance(DefaultReconnectGrace)
	wantSeats(t, tbl, "p1:A p2:B(away)")

	b2 := &fakeConn{}
	tbl.Resume(b2, token)
	wantSeats(t, tbl, "p1:A p2:B")
}

// The phone moved to another network: the server still thinks the old
// connection is alive when the new one arrives.
func TestResumeReplacesLiveConnection(t *testing.T) {
	tbl, clock := clockTable(t, Config{})
	old, token := sit(t, tbl, "A")

	fresh := &fakeConn{}
	tbl.Resume(fresh, token)
	expect(t, tbl, fresh, newJoined("p1", ""))
	if !old.IsClosed() {
		t.Fatal("the old connection was left open")
	}
	if fresh.IsClosed() {
		t.Fatal("the new connection was closed")
	}

	// When the old connection finally reports that it is gone, nothing
	// happens to the seat.
	tbl.Leave(old)
	wantSeats(t, tbl, "p1:A")
	if n := clock.Pending(); n != 0 {
		t.Fatalf("%d grace timers running", n)
	}
	tbl.Start(old)
	expect(t, tbl, old, NotAllowed)
	tbl.Start(fresh)
	expect(t, tbl, fresh)
}

func TestResumeRejections(t *testing.T) {
	tbl := openTable(t, Config{})
	a, token := sit(t, tbl, "A")
	b, _ := sit(t, tbl, "B")
	host := &fakeConn{}
	tbl.AttachHost(host)

	for _, bad := range []string{"", "BCDF.", "BCDF.AAAAAAAAAAAAAAAAAAAAAA", token + "x", token[:len(token)-1], "GHJK" + token[4:]} {
		c := &fakeConn{}
		tbl.Resume(c, bad)
		expect(t, tbl, c, BadToken)
	}

	// A connection that already has a place cannot take another.
	tbl.Resume(b, token)
	expect(t, tbl, b, AlreadyJoined)
	tbl.Resume(host, token)
	expect(t, tbl, host, AlreadyJoined)
	tbl.Resume(a, token)
	expect(t, tbl, a, AlreadyJoined)
	wantSeats(t, tbl, "p1:A p2:B")
}

func TestStartButtonWhileFirstPlayerIsAway(t *testing.T) {
	tbl, _ := clockTable(t, Config{})
	a, token := sit(t, tbl, "A")
	b, _ := sit(t, tbl, "B")

	// B holds the button while A is away, and gives it back.
	tbl.Leave(a)
	views(t, tbl, b)
	a2 := &fakeConn{}
	tbl.Resume(a2, token)
	if got := oneView(t, tbl, b); !strings.HasSuffix(got, `"canStart":false}`) {
		t.Fatalf("view = %s, want the button back with A", got)
	}
	tbl.Start(b)
	expect(t, tbl, b, NotAllowed)

	tbl.Leave(a2)
	if got := oneView(t, tbl, b); !strings.HasSuffix(got, `"canStart":true}`) {
		t.Fatalf("view = %s, want the button with B", got)
	}
	tbl.Start(b)
	expect(t, tbl, b)
	wantSeats(t, tbl, "p1:A(away) p2:B")
}

func TestClosingStopsGraceTimers(t *testing.T) {
	tbl, clock := clockTable(t, Config{})
	a, _ := sit(t, tbl, "A")
	tbl.Leave(a)
	settle(t, tbl)
	if n := clock.Pending(); n != 1 {
		t.Fatalf("%d grace timers running, want 1", n)
	}
	tbl.Close()
	waitDone(t, tbl)
	if n := clock.Pending(); n != 0 {
		t.Fatalf("%d grace timers left after the table closed", n)
	}
}
