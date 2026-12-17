package pareakit

import (
	"encoding/json"
	"time"

	"github.com/gobyte-software/pareakit/internal/domain"
)

// Game is what every game implements. A table makes one Game when play
// starts and calls all its methods from the table's own goroutine, never at
// the same time, so a Game needs no locks.
//
// A Game never sends anything itself. After every action and every timer the
// table asks it for each player's view and sends that, so a player only ever
// receives what PlayerView returns for them.
type Game interface {
	// Start is called when the host, or the first player if there is no
	// host screen, starts the game. If it returns an error the table stays
	// in the lobby and the error goes to whoever pressed start.
	Start(t *Table) error

	// Action is called when a player makes a move. An error goes to that
	// player only.
	Action(t *Table, p *Player, a Action) error

	// Timer is called when a timer the game set with Table.SetTimer runs
	// out. Every client gets a fresh view afterwards.
	Timer(t *Table, name string)

	// PlayerView returns what p may see. It is encoded as JSON before the
	// next call to the game, so it may point into the game's own state.
	PlayerView(p *Player) any

	// HostView returns what the shared screen shows. It is encoded like a
	// player's view.
	HostView() any
}

// Action is a move a player makes. Type says which move; Data is whatever
// the game's client sent with it, as JSON.
type Action struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// State is where a table is in its life.
type State int

const (
	// Lobby: players are sitting down and the game has not started.
	Lobby State = State(domain.Lobby)
	// Playing: the game is running and no new players may join.
	Playing State = State(domain.Playing)
	// Ended: the game is over and the table is closed.
	Ended State = State(domain.Ended)
)

// String returns "lobby", "playing" or "ended".
func (s State) String() string { return domain.State(s).String() }

// Player is one seat at a table. A player keeps the same Player for the
// whole game, so a game may compare and store the pointers.
//
// Call its methods only from the methods of a Game.
type Player struct {
	p *domain.Player
}

// ID returns the player's id, unique at the table, such as "p1".
func (p *Player) ID() string { return p.p.ID() }

// Name returns the name the player joined with.
func (p *Player) Name() string { return p.p.Name() }

// Connected reports whether the player has a live connection. A player who
// lost it keeps the seat and may come back.
func (p *Player) Connected() bool { return p.p.Connected() }

// Table is one room, as a game sees it: a join code, the players, and the
// means to set timers and to end the game.
//
// Call its methods only from the methods of a Game, which is where the
// table's goroutine is.
type Table struct {
	t       *domain.Table
	players map[*domain.Player]*Player
}

// Code returns the join code players type to sit at the table.
func (t *Table) Code() string { return t.t.Code() }

// State returns where the table is in its life. A game sees Playing, or
// Ended once it has called End.
func (t *Table) State() State { return State(t.t.State()) }

// Players returns the players in the order they sat down, including those
// who are disconnected. The slice is the caller's to keep.
func (t *Table) Players() []*Player {
	seats := t.t.Players()
	players := make([]*Player, len(seats))
	for i, p := range seats {
		players[i] = t.player(p)
	}
	return players
}

// SetTimer makes the table call the game's Timer method with this name
// after d. A game uses it to end a phase: set a timer when the phase begins
// and move on when it runs out. Setting a timer that is already running
// starts it again with the new duration. Timers stop when the game ends.
func (t *Table) SetTimer(name string, d time.Duration) { t.t.SetTimer(name, d) }

// CancelTimer stops the timer with this name, if it is running, so the
// game's Timer method is not called for it. A game uses it when a phase
// ends early, for example because everyone has answered.
func (t *Table) CancelTimer(name string) { t.t.CancelTimer(name) }

// End finishes the game: every client receives the result, encoded as JSON,
// and is disconnected, and the table closes. The game is not called again.
func (t *Table) End(result any) { t.t.End(result) }

// player returns the Player for a seat, always the same one.
func (t *Table) player(p *domain.Player) *Player {
	if q, ok := t.players[p]; ok {
		return q
	}
	q := &Player{p: p}
	t.players[p] = q
	return q
}

// gameAdapter lets the model play a Game. The model has its own types for a
// table and a player; the adapter hands the game the public ones.
type gameAdapter struct {
	game  Game
	table *Table
}

func (a *gameAdapter) Start(t *domain.Table) error {
	a.table = &Table{t: t, players: make(map[*domain.Player]*Player)}
	return a.game.Start(a.table)
}

func (a *gameAdapter) Action(_ *domain.Table, p *domain.Player, act domain.Action) error {
	return a.game.Action(a.table, a.table.player(p), Action(act))
}

func (a *gameAdapter) Timer(_ *domain.Table, name string) {
	a.game.Timer(a.table, name)
}

func (a *gameAdapter) PlayerView(p *domain.Player) any {
	return a.game.PlayerView(a.table.player(p))
}

func (a *gameAdapter) HostView() any {
	return a.game.HostView()
}
