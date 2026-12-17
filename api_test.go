package pareakit

import (
	"errors"
	"fmt"
	"testing"

	"github.com/coder/websocket"
)

// probe is a game that reports what the public API shows it.
type probe struct {
	seen    []*Player // the players at Start
	problem string
	errorf  func(format string, args ...any)
}

func (g *probe) Start(t *Table) error {
	g.seen = t.Players()
	if t.State() != Playing {
		return fmt.Errorf("state = %v at Start", t.State())
	}
	if len(t.Code()) != 4 {
		return fmt.Errorf("code = %q", t.Code())
	}
	return nil
}

func (g *probe) Action(t *Table, p *Player, a Action) error {
	players := t.Players()
	switch {
	case len(players) != len(g.seen):
		g.problem = "the number of players changed"
	case players[0] != g.seen[0] || players[1] != g.seen[1]:
		g.problem = "Players returned different pointers for the same seats"
	case p != g.seen[0] && p != g.seen[1]:
		g.problem = "Action got a Player that Players never returned"
	}
	// The slice belongs to the caller.
	players[0] = nil
	if t.Players()[0] == nil {
		g.problem = "Players returned the table's own slice"
	}
	if a.Type == "end" {
		t.End(map[string]string{"by": p.Name()})
		if t.State() != Ended {
			g.errorf("state = %v after End, want ended", t.State())
		}
		return errors.New("an error after End goes nowhere")
	}
	return nil
}

func (g *probe) Timer(*Table, string) {}

func (g *probe) PlayerView(p *Player) any {
	if p != g.seen[0] && p != g.seen[1] {
		g.problem = "PlayerView got a Player that Players never returned"
	}
	return map[string]any{"id": p.ID(), "name": p.Name(), "connected": p.Connected(), "problem": g.problem}
}

func (g *probe) HostView() any { return g.problem }

// A game may keep the *Player values it is given and compare them later.
func TestPlayersKeepTheirIdentity(t *testing.T) {
	ts := startServer(t, Config{NewGame: func() Game { return &probe{errorf: t.Errorf} }}, serverOptions{})
	code := ts.open()
	a, b := ts.dial(), ts.dial()
	a.send(`{"t":"join","code":"` + code + `","name":"Anna"}`)
	a.want(`{"t":"joined","playerId":"p1"}`)
	b.send(`{"t":"join","code":"` + code + `","name":"Bob"}`)
	b.want(`{"t":"joined","playerId":"p2"}`)
	for range 2 { // the lobby views
		if _, err := a.read(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.read(); err != nil {
		t.Fatal(err)
	}

	a.send(`{"t":"start"}`)
	a.want(playing(3, `{"connected":true,"id":"p1","name":"Anna","problem":""}`))
	b.want(playing(3, `{"connected":true,"id":"p2","name":"Bob","problem":""}`))

	b.send(`{"t":"action","type":"look"}`)
	a.want(playing(4, `{"connected":true,"id":"p1","name":"Anna","problem":""}`))
	b.want(playing(4, `{"connected":true,"id":"p2","name":"Bob","problem":""}`))

	b.send(`{"t":"action","type":"end"}`)
	for _, c := range []*client{a, b} {
		c.want(`{"t":"ended","result":{"by":"Bob"}}`)
		c.wantClosed(websocket.StatusNormalClosure)
	}
}
