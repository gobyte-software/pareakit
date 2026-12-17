package domain

import (
	"encoding/json"
	"errors"
)

// Game is the port a table plays through. A table makes one Game when play
// starts and calls it only while it handles a command or a timer, so a Game
// is never called twice at once.
type Game interface {
	// Start is called when play begins. If it returns an error the table
	// stays in the lobby and the error goes to whoever pressed start.
	Start(t *Table) error
	// Action is called when a player makes a move. An error goes to that
	// player only.
	Action(t *Table, p *Player, a Action) error
	// Timer is called when a timer the game set with Table.SetTimer runs
	// out.
	Timer(t *Table, name string)
	// PlayerView returns what p may see. The table encodes it as JSON
	// before it calls the game again.
	PlayerView(p *Player) any
	// HostView returns what the shared screen shows.
	HostView() any
}

// Action is a move a player makes. Type says which move; Data is whatever
// the game's client sent with it.
type Action struct {
	Type string
	Data json.RawMessage
}

// nopGame is the game of a table opened without one. Nothing happens in it.
type nopGame struct{}

func (nopGame) Start(*Table) error                   { return nil }
func (nopGame) Action(*Table, *Player, Action) error { return errors.New("this table has no game") }
func (nopGame) Timer(*Table, string)                 {}
func (nopGame) PlayerView(*Player) any               { return nil }
func (nopGame) HostView() any                        { return nil }
