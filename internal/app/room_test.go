package app

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gobyte-software/pareakit/internal/domain"
	"github.com/gobyte-software/pareakit/internal/testutil"
)

type fakeConn = testutil.Conn

// do runs f with the table on the room's goroutine and waits for it, so a
// test can look at the table after everything posted before was handled.
func do(t *testing.T, r *Room, f func(tbl *domain.Table)) {
	t.Helper()
	ran := make(chan struct{})
	if !r.Do(func(tbl *domain.Table) { f(tbl); close(ran) }) {
		t.Fatal("the room is closed")
	}
	select {
	case <-ran:
	case <-r.Done():
		t.Fatal("the room closed before the check ran")
	}
}

// settle waits until the room has handled everything posted so far.
func settle(t *testing.T, r *Room) {
	t.Helper()
	select {
	case <-r.Done():
	default:
		do(t, r, func(*domain.Table) {})
	}
}

func waitDone(t *testing.T, r *Room) {
	t.Helper()
	select {
	case <-r.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the room's goroutine did not exit")
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func openRoom(t *testing.T, cfg RoomConfig) *Room {
	t.Helper()
	r := NewRoom("BCDF", cfg)
	t.Cleanup(func() {
		r.Close()
		waitDone(t, r)
	})
	return r
}

// kinds lists what c received since the last call: "joined", "view", or a
// refusal's code.
func kinds(t *testing.T, r *Room, c *fakeConn) []string {
	t.Helper()
	settle(t, r)
	var got []string
	for _, m := range c.Take() {
		switch m := m.(type) {
		case domain.JoinedMsg:
			got = append(got, "joined")
		case domain.ViewMsg:
			got = append(got, "view")
		case domain.EndedMsg:
			got = append(got, "ended")
		case domain.Refusal:
			got = append(got, m.Code)
		default:
			t.Fatalf("unexpected message %v", m)
		}
	}
	return got
}

func want(t *testing.T, r *Room, c *fakeConn, kindsWanted ...string) {
	t.Helper()
	got := kinds(t, r, c)
	if len(got) != len(kindsWanted) {
		t.Fatalf("received %v, want %v", got, kindsWanted)
	}
	for i := range got {
		if got[i] != kindsWanted[i] {
			t.Fatalf("received %v, want %v", got, kindsWanted)
		}
	}
}

func tokenOf(t *testing.T, r *Room, c *fakeConn) string {
	t.Helper()
	settle(t, r)
	for _, m := range c.Take() {
		if j, ok := m.(domain.JoinedMsg); ok {
			return j.Token
		}
	}
	t.Fatal("no joined message")
	return ""
}

// Every command reaches the table, and the answer comes on the connection.
func TestRoomCommands(t *testing.T) {
	r := openRoom(t, RoomConfig{})
	if r.Code() != "BCDF" {
		t.Fatalf("Code = %q", r.Code())
	}

	a := &fakeConn{}
	r.Join(a, "Anna")
	token := tokenOf(t, r, a)

	host := &fakeConn{}
	r.AttachHost(host)
	want(t, r, host, "view")
	want(t, r, a, "view")

	// Lost and found again.
	r.Leave(a)
	want(t, r, host, "view")
	a2 := &fakeConn{}
	r.Resume(a2, token)
	want(t, r, a2, "joined", "view")
	want(t, r, host, "view")

	b := &fakeConn{}
	r.Join(b, "Bob")
	want(t, r, b, "joined", "view")
	r.Quit(b)
	do(t, r, func(tbl *domain.Table) {
		if n := len(tbl.Players()); n != 1 {
			t.Errorf("%d players after Bob quit, want 1", n)
		}
	})

	r.Start(a2)
	want(t, r, a2, "view", "view", "not_allowed")
	r.Start(host)
	want(t, r, a2, "view")
	r.Act(a2, domain.Action{Type: "anything"})
	want(t, r, a2, "bad_action", "view")
	do(t, r, func(tbl *domain.Table) {
		if tbl.State() != domain.Playing {
			t.Errorf("state = %v, want playing", tbl.State())
		}
	})
}

func TestRoomClose(t *testing.T) {
	var closed, activity atomic.Int32
	r := NewRoom("BCDF", RoomConfig{
		OnActivity: func() { activity.Add(1) },
		OnClose:    func() { closed.Add(1) },
	})
	c := &fakeConn{}
	r.Join(c, "Anna")
	r.Start(c)
	settle(t, r)
	if n := activity.Load(); n != 3 { // join, start, and the check itself
		t.Fatalf("OnActivity called %d times, want 3", n)
	}

	r.Close()
	r.Close()
	waitDone(t, r)
	want(t, r, c, "joined", "view", "view", "table_closed")
	if !c.IsClosed() {
		t.Error("the connection was left open")
	}
	if n := closed.Load(); n != 1 {
		t.Fatalf("OnClose called %d times, want 1", n)
	}
	if n := activity.Load(); n != 3 {
		t.Fatal("closing the table counted as activity")
	}

	// A closed room answers, and nothing reaches its goroutine.
	late := &fakeConn{}
	r.Join(late, "Late")
	r.Resume(late, "BCDF.x")
	r.AttachHost(late)
	r.Start(late)
	r.Act(late, domain.Action{})
	want(t, r, late, "table_closed", "table_closed", "table_closed", "table_closed", "table_closed")
	r.Leave(late)
	r.Quit(late)
	if r.Do(func(*domain.Table) { t.Error("ran on a closed room") }) {
		t.Fatal("Do on a closed room = true")
	}
}

// ender is a game that ends as soon as anyone moves.
type ender struct{ timer time.Duration }

func (g ender) Start(t *domain.Table) error {
	if g.timer > 0 {
		t.SetTimer("over", g.timer)
	}
	return nil
}
func (ender) Action(t *domain.Table, p *domain.Player, a domain.Action) error {
	if a.Type == "panic" {
		panic("a bug in the game")
	}
	if a.Type != "end" {
		return errors.New("only end")
	}
	t.End(p.Name() + " ended it")
	return nil
}
func (ender) Timer(t *domain.Table, name string) { t.End("time is up") }
func (ender) PlayerView(*domain.Player) any      { return nil }
func (ender) HostView() any                      { return nil }

func TestRoomEndsWithTheGame(t *testing.T) {
	var closed atomic.Int32
	r := NewRoom("BCDF", RoomConfig{
		Table:   domain.Config{NewGame: func() domain.Game { return ender{} }},
		OnClose: func() { closed.Add(1) },
	})
	c := &fakeConn{}
	r.Join(c, "Anna")
	r.Start(c)
	r.Act(c, domain.Action{Type: "end"})
	waitDone(t, r)
	want(t, r, c, "joined", "view", "view", "ended")
	if n := closed.Load(); n != 1 {
		t.Fatalf("OnClose called %d times, want 1", n)
	}
}

// A command that is still waiting when the table closes gets an answer.
func TestCommandWaitingWhenRoomCloses(t *testing.T) {
	r := NewRoom("BCDF", RoomConfig{})
	release := make(chan struct{})
	r.Do(func(tbl *domain.Table) {
		<-release
		tbl.Close()
	})
	late := &fakeConn{}
	r.Join(late, "Late")
	r.Leave(late)
	close(release)
	waitDone(t, r)
	eventually(t, "the waiting join is answered", func() bool {
		msgs := late.Take()
		return len(msgs) == 1 && msgs[0] == any(domain.TableClosed)
	})
}

// Timers fire on another goroutine; the room brings them home.
func TestTimersRunOnTheRoomGoroutine(t *testing.T) {
	clock := testutil.NewClock()
	r := openRoom(t, RoomConfig{
		Table:     domain.Config{NewGame: func() domain.Game { return ender{timer: 30 * time.Second} }},
		AfterFunc: clock.AfterFunc,
	})
	c := &fakeConn{}
	r.Join(c, "Anna")
	r.Start(c)
	settle(t, r)

	clock.Advance(30 * time.Second)
	waitDone(t, r)
	msgs := c.Take()
	if last := msgs[len(msgs)-1]; last != any(domain.EndedMsg{T: "ended", Result: "time is up"}) {
		t.Fatalf("last message = %v", last)
	}
}

// The real timer, not the fake clock.
func TestRealTimers(t *testing.T) {
	// A seat in the lobby is given up after the grace period.
	r := openRoom(t, RoomConfig{Table: domain.Config{ReconnectGrace: time.Millisecond}})
	c := &fakeConn{}
	r.Join(c, "Anna")
	r.Leave(c)
	eventually(t, "the seat is given up", func() bool {
		n := -1
		do(t, r, func(tbl *domain.Table) { n = len(tbl.Players()) })
		return n == 0
	})

	// A game's timer.
	r = NewRoom("BCDF", RoomConfig{
		Table: domain.Config{NewGame: func() domain.Game { return ender{timer: time.Millisecond} }},
	})
	r.Join(c, "Anna")
	r.Start(c)
	waitDone(t, r)
}

func TestConcurrentJoins(t *testing.T) {
	const seats, clients = 10, 50
	r := openRoom(t, RoomConfig{Table: domain.Config{MaxPlayers: seats}})

	conns := make([]*fakeConn, clients)
	var wg sync.WaitGroup
	for i := range conns {
		conns[i] = &fakeConn{}
		wg.Go(func() {
			r.Join(conns[i], "player "+string(rune('A'+i)))
			if i%5 == 0 {
				r.Start(conns[i])
			}
		})
	}
	wg.Wait()

	joined, refused := 0, 0
	for _, c := range conns {
		for _, k := range kinds(t, r, c) {
			switch k {
			case "joined":
				joined++
			case "table_full", "already_started":
				refused++
			}
		}
	}
	do(t, r, func(tbl *domain.Table) {
		if n := len(tbl.Players()); n != joined {
			t.Errorf("%d seats taken, %d joins confirmed", n, joined)
		}
	})
	if joined < 1 || joined > seats {
		t.Fatalf("%d players joined, want 1 to %d", joined, seats)
	}
	if refused == 0 {
		t.Fatal("no join was refused")
	}
}

// A game with a bug closes its own table and nothing else.
func TestGamePanicClosesOnlyItsTable(t *testing.T) {
	var log bytes.Buffer
	var closed atomic.Int32
	cfg := RoomConfig{
		Table: domain.Config{
			NewGame: func() domain.Game { return ender{} },
			Logger:  slog.New(slog.NewTextHandler(&log, nil)),
		},
		OnClose: func() { closed.Add(1) },
	}
	broken, fine := NewRoom("BCDF", cfg), openRoom(t, cfg)
	a, b := &fakeConn{}, &fakeConn{}
	for r, c := range map[*Room]*fakeConn{broken: a, fine: b} {
		r.Join(c, "Anna")
		r.Start(c)
	}

	broken.Act(a, domain.Action{Type: "panic"})
	waitDone(t, broken)
	want(t, broken, a, "joined", "view", "view", "table_closed")
	if !a.IsClosed() {
		t.Error("the client of the broken table was left connected")
	}
	if closed.Load() != 1 {
		t.Fatalf("OnClose called %d times, want 1", closed.Load())
	}
	if !strings.Contains(log.String(), "the game panicked") || !strings.Contains(log.String(), "table=BCDF") {
		t.Fatalf("log = %q", log.String())
	}

	// The other table plays on.
	fine.Act(b, domain.Action{Type: "anything"})
	want(t, fine, b, "joined", "view", "view", "bad_action", "view")
}
