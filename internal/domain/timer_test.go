package domain

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/gobyte-software/pareakit/internal/testutil"
)

// quiz is a game of phases: players have 30 seconds to answer, then the
// answer is shown for 5, and the next round begins. It ends after its last
// round.
type quiz struct {
	rounds   int
	startErr error // returned by Start, after it set a timer

	round int
	phase string
	log   []string // every Timer call, in order
}

func (g *quiz) Start(t *Table) error {
	g.round = 1
	g.phase = "answer"
	t.SetTimer("answer", 30*time.Second)
	return g.startErr
}

func (g *quiz) Action(t *Table, p *Player, a Action) error {
	switch a.Type {
	case "everyone-answered": // the phase ends early
		t.CancelTimer("answer")
		g.reveal(t)
	case "more-time":
		t.SetTimer("answer", 30*time.Second)
	case "hint": // a second timer, running next to the first
		t.SetTimer("hint", 10*time.Second)
	case "no-hint":
		t.CancelTimer("hint")
	default:
		return fmt.Errorf("unknown action %q", a.Type)
	}
	return nil
}

func (g *quiz) reveal(t *Table) {
	g.phase = "reveal"
	t.SetTimer("reveal", 5*time.Second)
}

func (g *quiz) Timer(t *Table, name string) {
	g.log = append(g.log, name)
	switch name {
	case "answer":
		g.reveal(t)
	case "reveal":
		if g.round == g.rounds {
			t.End("quiz over")
			return
		}
		g.round++
		g.phase = "answer"
		t.SetTimer("answer", 30*time.Second)
	case "hint":
		g.phase += "+hint"
	}
}

func (g *quiz) PlayerView(*Player) any { return fmt.Sprintf("%d %s", g.round, g.phase) }
func (g *quiz) HostView() any          { return fmt.Sprintf("%d %s", g.round, g.phase) }

// quizTable opens a table that plays g on a fake clock, with one player,
// and starts the game.
func quizTable(t *testing.T, g *quiz) (*Table, *testutil.Clock, *fakeConn) {
	t.Helper()
	clock := testutil.NewClock()
	tbl := NewTable("BCDF", Config{
		NewGame: func() Game { return g },
		After:   clock.AfterFunc,
	})
	t.Cleanup(func() {
		tbl.Close()
		waitDone(t, tbl)
	})
	c := seat(t, tbl, 1)[0]
	tbl.Start(c)
	views(t, tbl, c)
	return tbl, clock, c
}

// wantPhase checks that c received exactly these views since the last
// check.
func wantPhase(t *testing.T, tbl *Table, c *fakeConn, want ...string) {
	t.Helper()
	var got []string
	for _, v := range views(t, tbl, c) {
		got = append(got, string(v.View))
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("views = %v, want %v", got, want)
	}
}

func TestTimersDrivePhases(t *testing.T) {
	g := &quiz{rounds: 2}
	tbl, clock, c := quizTable(t, g)

	clock.Advance(30*time.Second - time.Millisecond)
	wantPhase(t, tbl, c)
	clock.Advance(time.Millisecond)
	wantPhase(t, tbl, c, `"1 reveal"`)
	clock.Advance(5 * time.Second)
	wantPhase(t, tbl, c, `"2 answer"`)
	clock.Advance(30 * time.Second)
	wantPhase(t, tbl, c, `"2 reveal"`)

	// The last timer ends the game.
	clock.Advance(5 * time.Second)
	waitDone(t, tbl)
	expect(t, tbl, c, newEnded("quiz over"))
	if got := fmt.Sprint(g.log); got != "[answer reveal answer reveal]" {
		t.Fatalf("Timer calls = %s", got)
	}
	if n := clock.Pending(); n != 0 {
		t.Fatalf("%d timers left after the game ended", n)
	}
}

func TestCancelTimer(t *testing.T) {
	g := &quiz{rounds: 2}
	tbl, clock, c := quizTable(t, g)

	clock.Advance(10 * time.Second)
	tbl.Act(c, Action{Type: "everyone-answered"})
	wantPhase(t, tbl, c, `"1 reveal"`)

	// The answer timer never fires: 5 seconds later the round is over,
	// and nothing happens when the 30 seconds would have been up.
	clock.Advance(5 * time.Second)
	wantPhase(t, tbl, c, `"2 answer"`)
	clock.Advance(15 * time.Second)
	wantPhase(t, tbl, c)
	if got := fmt.Sprint(g.log); got != "[reveal]" {
		t.Fatalf("Timer calls = %s, want only reveal", got)
	}

	// Cancelling a timer that is not running is harmless.
	tbl.Act(c, Action{Type: "no-hint"})
	expect(t, tbl, c)
}

func TestSetTimerAgainRestartsIt(t *testing.T) {
	g := &quiz{rounds: 2}
	tbl, clock, c := quizTable(t, g)

	clock.Advance(20 * time.Second)
	tbl.Act(c, Action{Type: "more-time"})
	wantPhase(t, tbl, c, `"1 answer"`)
	if n := clock.Pending(); n != 1 {
		t.Fatalf("%d timers running, want 1", n)
	}

	// Not at the old deadline, but 30 seconds after it was set again.
	clock.Advance(10 * time.Second)
	wantPhase(t, tbl, c)
	clock.Advance(20 * time.Second)
	wantPhase(t, tbl, c, `"1 reveal"`)
	if got := fmt.Sprint(g.log); got != "[answer]" {
		t.Fatalf("Timer calls = %s, want one answer", got)
	}
}

func TestTwoTimersAtOnce(t *testing.T) {
	g := &quiz{rounds: 2}
	tbl, clock, c := quizTable(t, g)
	tbl.Act(c, Action{Type: "hint"})
	wantPhase(t, tbl, c, `"1 answer"`)

	clock.Advance(10 * time.Second)
	wantPhase(t, tbl, c, `"1 answer+hint"`)
	clock.Advance(20 * time.Second)
	wantPhase(t, tbl, c, `"1 reveal"`)

	// Both run out in the same step: earliest first.
	tbl.Act(c, Action{Type: "hint"})
	wantPhase(t, tbl, c, `"1 reveal"`)
	clock.Advance(time.Minute)
	wantPhase(t, tbl, c, `"2 answer"`, `"2 answer+hint"`)
	if got := fmt.Sprint(g.log); got != "[hint answer reveal hint]" {
		t.Fatalf("Timer calls = %s", got)
	}
}

// A timer that ran out just as the game replaced or cancelled it must not
// reach the game.
func TestStaleTimerIsIgnored(t *testing.T) {
	g := &quiz{rounds: 2}
	tbl, _, c := quizTable(t, g)

	var old uint64
	on(t, tbl, func() { old = tbl.timers["answer"].id })
	tbl.Act(c, Action{Type: "more-time"})
	on(t, tbl, func() { tbl.fireTimer("answer", old) })
	tbl.Act(c, Action{Type: "everyone-answered"})
	on(t, tbl, func() { tbl.fireTimer("answer", old+1) })
	wantPhase(t, tbl, c, `"1 answer"`, `"1 reveal"`)
	if len(g.log) != 0 {
		t.Fatalf("Timer calls = %v, want none", g.log)
	}
}

func TestClosingStopsTimers(t *testing.T) {
	g := &quiz{rounds: 2}
	tbl, clock, c := quizTable(t, g)
	tbl.Act(c, Action{Type: "hint"})
	settle(t, tbl)
	if n := clock.Pending(); n != 2 {
		t.Fatalf("%d timers running, want 2", n)
	}
	tbl.Close()
	waitDone(t, tbl)
	if n := clock.Pending(); n != 0 {
		t.Fatalf("%d timers left after the table closed", n)
	}
	clock.Advance(time.Hour)
	if len(g.log) != 0 {
		t.Fatalf("Timer called on a closed table: %v", g.log)
	}
}

func TestFailedStartStopsTimers(t *testing.T) {
	g := &quiz{rounds: 2, startErr: errors.New("no questions")}
	clock := testutil.NewClock()
	tbl := NewTable("BCDF", Config{NewGame: func() Game { return g }, After: clock.AfterFunc})
	t.Cleanup(func() {
		tbl.Close()
		waitDone(t, tbl)
	})
	c := seat(t, tbl, 1)[0]
	tbl.Start(c)
	expect(t, tbl, c, NewRefusal("start_failed", "no questions"))
	if n := clock.Pending(); n != 0 {
		t.Fatalf("%d timers left after Start failed", n)
	}

	// Outside a game there is nothing to time.
	on(t, tbl, func() { tbl.SetTimer("answer", time.Second) })
	if n := clock.Pending(); n != 0 {
		t.Fatalf("SetTimer in the lobby started %d timers", n)
	}
}
