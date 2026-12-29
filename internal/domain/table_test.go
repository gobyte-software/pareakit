package domain

import (
	"strconv"
	"strings"
	"testing"

	"github.com/gobyte-software/pareakit/internal/testutil"
)

type fakeConn = testutil.Conn

// on runs f. The table is plain data here, so a test may look at it
// whenever it likes; the name marks the places that do.
func on(t *testing.T, tbl *Table, f func()) {
	t.Helper()
	f()
}

// settle is where a test would wait for the table, if the table did not
// handle every command before returning.
func settle(t *testing.T, tbl *Table) {}

func waitDone(t *testing.T, tbl *Table) {
	t.Helper()
	if tbl.State() != Ended {
		t.Fatalf("state = %v, want ended", tbl.State())
	}
}

// expect checks that c received exactly want since the last check, not
// counting views.
func expect(t *testing.T, tbl *Table, c *fakeConn, want ...any) {
	t.Helper()
	var got []any
	for _, m := range c.Take() {
		switch m := m.(type) {
		case ViewMsg:
		case JoinedMsg:
			// Tokens are random; tests that care read them with tokenOf.
			if m.Token == "" {
				t.Fatalf("joined without a token: %v", m)
			}
			m.Token = ""
			got = append(got, m)
		default:
			got = append(got, m)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("received %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("message %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func names(tbl *Table) string {
	var s []string
	for _, p := range tbl.Players() {
		s = append(s, p.ID()+":"+p.Name())
	}
	return strings.Join(s, " ")
}

// openTable opens a table with the code BCDF. Its timers run on a clock
// nobody advances, unless cfg brings its own.
func openTable(t *testing.T, cfg Config) *Table {
	t.Helper()
	if cfg.After == nil {
		cfg.After = testutil.NewClock().AfterFunc
	}
	return NewTable("BCDF", cfg)
}

// seat joins n players named A, B, C… and returns their connections.
func seat(t *testing.T, tbl *Table, n int) []*fakeConn {
	t.Helper()
	conns := make([]*fakeConn, n)
	for i := range conns {
		conns[i] = &fakeConn{}
		tbl.Join(conns[i], string(rune('A'+i)))
		expect(t, tbl, conns[i], newJoined("p"+string(rune('1'+i)), ""))
	}
	return conns
}

func TestStateString(t *testing.T) {
	for s, want := range map[State]string{Lobby: "lobby", Playing: "playing", Ended: "ended", State(7): "State(7)"} {
		if got := s.String(); got != want {
			t.Errorf("State(%d).String() = %q, want %q", int(s), got, want)
		}
	}
}

func TestJoin(t *testing.T) {
	tbl := openTable(t, Config{})
	if tbl.Code() != "BCDF" {
		t.Fatalf("Code = %q", tbl.Code())
	}
	a, b := &fakeConn{}, &fakeConn{}
	tbl.Join(a, "  Άννα ")
	tbl.Join(b, "Bob")
	expect(t, tbl, a, newJoined("p1", ""))
	expect(t, tbl, b, newJoined("p2", ""))

	on(t, tbl, func() {
		if got := names(tbl); got != "p1:Άννα p2:Bob" {
			t.Errorf("players = %q", got)
		}
		if tbl.State() != Lobby {
			t.Errorf("state = %v, want lobby", tbl.State())
		}
		for _, p := range tbl.Players() {
			if !p.Connected() {
				t.Errorf("%s is not connected", p.Name())
			}
		}
		// The game gets a copy and cannot disturb the seats.
		tbl.Players()[0] = nil
		if tbl.Players()[0] == nil {
			t.Error("Players returned the table's own slice")
		}
	})
}

func TestJoinRejections(t *testing.T) {
	tbl := openTable(t, Config{MaxPlayers: 3})
	a := seat(t, tbl, 1)[0]

	tests := []struct {
		name string
		want Refusal
	}{
		{"", BadName(DefaultMaxNameLength)},
		{"   ", BadName(DefaultMaxNameLength)},
		{strings.Repeat("ω", DefaultMaxNameLength+1), BadName(DefaultMaxNameLength)},
		{"bad\xffname", BadName(DefaultMaxNameLength)},
		{"line\nbreak", BadName(DefaultMaxNameLength)},
		{"nul\x00", BadName(DefaultMaxNameLength)},
		{"\u202eanna", BadName(DefaultMaxNameLength)}, // right-to-left override
		{"\u2066anna\u2069", BadName(DefaultMaxNameLength)},
		{"an\u200dna", BadName(DefaultMaxNameLength)},  // invisible joiner
		{"anna\u00a0b", BadName(DefaultMaxNameLength)}, // a space that is not the space
		// Characters that mean something to HTML, JavaScript, SQL or a shell.
		{"<script>", BadName(DefaultMaxNameLength)},
		{"<img src=x>", BadName(DefaultMaxNameLength)},
		{"a&lt;b", BadName(DefaultMaxNameLength)},
		{`a"onload="x`, BadName(DefaultMaxNameLength)},
		{"x' OR '1'='1", BadName(DefaultMaxNameLength)},
		{"x'; DROP TABLE p", BadName(DefaultMaxNameLength)},
		{"O’Brien", BadName(DefaultMaxNameLength)},
		{"a`b", BadName(DefaultMaxNameLength)},
		{`a\b`, BadName(DefaultMaxNameLength)},
		{"a/b", BadName(DefaultMaxNameLength)},
		{"a;b", BadName(DefaultMaxNameLength)},
		{"a=b", BadName(DefaultMaxNameLength)},
		{"a(b)", BadName(DefaultMaxNameLength)},
		{"${a}", BadName(DefaultMaxNameLength)},
		{"a%27b", BadName(DefaultMaxNameLength)},
		{"a*b", BadName(DefaultMaxNameLength)},
		{"a+b", BadName(DefaultMaxNameLength)},
		{"a^b", BadName(DefaultMaxNameLength)},
		{"a|b", BadName(DefaultMaxNameLength)},
		{"a#b", BadName(DefaultMaxNameLength)},
		{"a@b", BadName(DefaultMaxNameLength)},
		{"a:b", BadName(DefaultMaxNameLength)},
		{"a,b", BadName(DefaultMaxNameLength)},
		{"a!b", BadName(DefaultMaxNameLength)},
		{"a?b", BadName(DefaultMaxNameLength)},
		{"＜script＞", BadName(DefaultMaxNameLength)}, // full-width, which some systems fold to < >
		{"a", NameTaken},
		{" A ", NameTaken},
	}
	for _, tt := range tests {
		c := &fakeConn{}
		tbl.Join(c, tt.name)
		expect(t, tbl, c, tt.want)
	}

	// A name of exactly the maximum length is fine, counted in characters.
	long := &fakeConn{}
	tbl.Join(long, strings.Repeat("ω", DefaultMaxNameLength))
	expect(t, tbl, long, newJoined("p2", ""))

	// Names people have: any script, accents, digits, emoji, and - _ .
	wide := openTable(t, Config{MaxPlayers: 20})
	for i, name := range []string{
		"Anna", "Στέφανος", "José", "Jose\u0301", "Zoë", "李雷", "محمد", "Анна",
		"Anna-Maria", "player_1", "J.R.", "Anna B", "7", "🎲", "Anna 👍🏽", "नमस्ते",
	} {
		c := &fakeConn{}
		wide.Join(c, name)
		expect(t, wide, c, newJoined("p"+strconv.Itoa(i+1), ""))
	}

	// One connection is one seat.
	tbl.Join(a, "Again")
	expect(t, tbl, a, AlreadyJoined)

	c := &fakeConn{}
	tbl.Join(c, "C")
	expect(t, tbl, c, newJoined("p3", ""))

	d := &fakeConn{}
	tbl.Join(d, "D")
	expect(t, tbl, d, TableFull)

	on(t, tbl, func() {
		if n := len(tbl.Players()); n != 3 {
			t.Errorf("%d players, want 3", n)
		}
	})
}

func TestQuitInLobbyGivesUpSeat(t *testing.T) {
	tbl := openTable(t, Config{MaxPlayers: 2})
	conns := seat(t, tbl, 2)

	tbl.Quit(conns[0])
	tbl.Quit(conns[0])     // twice is harmless
	tbl.Leave(&fakeConn{}) // so is a stranger
	on(t, tbl, func() {
		if got := names(tbl); got != "p2:B" {
			t.Errorf("players = %q, want only B", got)
		}
	})

	// The seat and the name are free, and ids are not reused.
	c := &fakeConn{}
	tbl.Join(c, "A")
	expect(t, tbl, c, newJoined("p3", ""))

	// A connection that left may sit down again.
	tbl.Quit(c)
	tbl.Join(c, "A")
	expect(t, tbl, c, newJoined("p4", ""))
}

func TestStartWithoutHost(t *testing.T) {
	tbl := openTable(t, Config{MinPlayers: 3})
	conns := seat(t, tbl, 2)

	tbl.Start(conns[0])
	expect(t, tbl, conns[0], NotEnoughPlayers)

	c := &fakeConn{}
	tbl.Join(c, "C")
	expect(t, tbl, c, newJoined("p3", ""))

	// Only the first player holds the start button.
	tbl.Start(conns[1])
	expect(t, tbl, conns[1], NotAllowed)
	stranger := &fakeConn{}
	tbl.Start(stranger)
	expect(t, tbl, stranger, NotAllowed)
	on(t, tbl, func() {
		if tbl.State() != Lobby {
			t.Errorf("state = %v, want lobby", tbl.State())
		}
	})

	tbl.Start(conns[0])
	expect(t, tbl, conns[0])
	on(t, tbl, func() {
		if tbl.State() != Playing {
			t.Errorf("state = %v, want playing", tbl.State())
		}
	})

	tbl.Start(conns[0])
	expect(t, tbl, conns[0], AlreadyStarted)

	late := &fakeConn{}
	tbl.Join(late, "Late")
	expect(t, tbl, late, AlreadyStarted)
}

func TestStartButtonPassesToNextPlayer(t *testing.T) {
	tbl := openTable(t, Config{MinPlayers: 2})
	conns := seat(t, tbl, 3)

	tbl.Leave(conns[0])
	tbl.Start(conns[2])
	expect(t, tbl, conns[2], NotAllowed)
	tbl.Start(conns[1])
	expect(t, tbl, conns[1])
	on(t, tbl, func() {
		if tbl.State() != Playing {
			t.Errorf("state = %v, want playing", tbl.State())
		}
	})
}

func TestStartWithHost(t *testing.T) {
	tbl := openTable(t, Config{MinPlayers: 2})
	conns := seat(t, tbl, 2)

	host := &fakeConn{}
	tbl.AttachHost(host)
	expect(t, tbl, host)

	second := &fakeConn{}
	tbl.AttachHost(second)
	expect(t, tbl, second, HostTaken)
	tbl.AttachHost(host)
	expect(t, tbl, host, AlreadyJoined)
	tbl.AttachHost(conns[0])
	expect(t, tbl, conns[0], AlreadyJoined)
	tbl.Join(host, "Host")
	expect(t, tbl, host, AlreadyJoined)

	// With a host screen, players cannot start.
	tbl.Start(conns[0])
	expect(t, tbl, conns[0], NotAllowed)

	// Without it, the first player can again; a new screen takes over.
	tbl.Leave(host)
	tbl.AttachHost(second)
	expect(t, tbl, second)
	tbl.Start(conns[0])
	expect(t, tbl, conns[0], NotAllowed)
	tbl.Start(second)
	expect(t, tbl, second)
	on(t, tbl, func() {
		if tbl.State() != Playing {
			t.Errorf("state = %v, want playing", tbl.State())
		}
	})
}

func TestStartAfterHostLeft(t *testing.T) {
	tbl := openTable(t, Config{})
	conns := seat(t, tbl, 1)
	host := &fakeConn{}
	tbl.AttachHost(host)
	tbl.Leave(host)
	tbl.Start(conns[0])
	expect(t, tbl, conns[0])
	on(t, tbl, func() {
		if tbl.State() != Playing {
			t.Errorf("state = %v, want playing", tbl.State())
		}
	})
}

func TestLeaveWhilePlayingKeepsSeat(t *testing.T) {
	tbl := openTable(t, Config{})
	conns := seat(t, tbl, 2)
	tbl.Start(conns[0])
	tbl.Leave(conns[1])

	on(t, tbl, func() {
		if got := names(tbl); got != "p1:A p2:B" {
			t.Fatalf("players = %q, want both seats kept", got)
		}
		ps := tbl.Players()
		if !ps[0].Connected() || ps[1].Connected() {
			t.Errorf("connected = %v, %v, want true, false", ps[0].Connected(), ps[1].Connected())
		}
	})
}

func TestNewTableNeedsAfter(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewTable without After did not panic")
		}
	}()
	NewTable("BCDF", Config{})
}

func TestEnd(t *testing.T) {
	tbl := openTable(t, Config{})
	conns := seat(t, tbl, 3)
	host := &fakeConn{}
	tbl.AttachHost(host)
	tbl.Start(host)
	tbl.Leave(conns[2])

	result := "A wins"
	tbl.End(result)
	tbl.End("ignored")
	tbl.Close()
	waitDone(t, tbl)

	for _, c := range []*fakeConn{conns[0], conns[1], host} {
		expect(t, tbl, c, newEnded(result))
		if !c.IsClosed() {
			t.Error("a connection was left open")
		}
	}
	// The player who had left hears nothing.
	expect(t, tbl, conns[2])
	if conns[2].IsClosed() {
		t.Error("the table closed a connection it no longer held")
	}

	// A closed table refuses everything, and stays closed.
	late := &fakeConn{}
	tbl.Join(late, "Late")
	tbl.Resume(late, "BCDF.x")
	tbl.AttachHost(late)
	tbl.Start(late)
	tbl.Act(late, Action{Type: "inc"})
	expect(t, tbl, late, TableClosed, TableClosed, TableClosed, TableClosed, TableClosed)
	tbl.Leave(late)
	tbl.Quit(late)
	waitDone(t, tbl)
}

func TestClose(t *testing.T) {
	tbl := openTable(t, Config{})
	conns := seat(t, tbl, 1)
	tbl.Close()
	tbl.Close()
	waitDone(t, tbl)
	expect(t, tbl, conns[0], TableClosed)
	if !conns[0].IsClosed() {
		t.Error("the connection was left open")
	}
}
