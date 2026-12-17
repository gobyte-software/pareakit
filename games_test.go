package pareakit

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// The games the tests play. They are written against the public API, as a
// user's game would be.

// counter is a small game: every player has a private count and sees it
// next to the table's total. The shared screen sees every count. The first
// player to push the total to the target wins.
type counter struct {
	target     int    // 0 means the game never ends
	startErr   error  // returned by Start
	endInStart bool   // Start ends the game at once
	brokenView string // id of a player whose view cannot be encoded

	seats map[string]*counterSeat
	total int
}

type counterSeat struct {
	Mine  int `json:"mine"`
	Total int `json:"total"`
}

type counterHostView struct {
	Counts map[string]int `json:"counts"`
	Total  int            `json:"total"`
}

func (g *counter) Start(t *Table) error {
	if g.startErr != nil {
		return g.startErr
	}
	if t.State() != Playing {
		return fmt.Errorf("state is %v during Start", t.State())
	}
	g.seats = make(map[string]*counterSeat)
	for _, p := range t.Players() {
		g.seats[p.ID()] = &counterSeat{}
	}
	if g.endInStart {
		t.End("over before it began")
	}
	return nil
}

func (g *counter) Action(t *Table, p *Player, a Action) error {
	if a.Type != "inc" {
		return fmt.Errorf("unknown action %q", a.Type)
	}
	by := 1
	if len(a.Data) > 0 {
		if err := json.Unmarshal(a.Data, &by); err != nil {
			return errors.New("data must be a number")
		}
	}
	g.seats[p.ID()].Mine += by
	g.total += by
	for _, s := range g.seats {
		s.Total = g.total
	}
	if g.target > 0 && g.total >= g.target {
		t.End(p.Name() + " wins")
	}
	return nil
}

func (g *counter) Timer(*Table, string) {}

// PlayerView returns a pointer into the game's own state, as a real game
// may: the table must encode it before the game changes it again.
func (g *counter) PlayerView(p *Player) any {
	if p.ID() == g.brokenView {
		return make(chan int)
	}
	return g.seats[p.ID()]
}

func (g *counter) HostView() any {
	v := counterHostView{Counts: make(map[string]int), Total: g.total}
	for id, s := range g.seats {
		v.Counts[id] = s.Mine
	}
	return v
}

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
