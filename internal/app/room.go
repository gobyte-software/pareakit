// Package app runs tables: it gives each one a goroutine of its own, keeps
// the open ones by join code, and closes those nobody uses. It is the layer
// between the transport, which has many goroutines, and the domain model,
// which wants one.
package app

import (
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/gobyte-software/pareakit/internal/domain"
)

// inboxSize is how many commands may wait for a room's goroutine.
const inboxSize = 64

// RoomConfig is what a room needs from whoever opens it. All of it is
// optional.
type RoomConfig struct {
	// Table says how the room's table behaves. Its After field is set by
	// the room.
	Table domain.Config

	// AfterFunc runs f after d and returns what stops it. Nil means
	// time.AfterFunc. The room makes sure f runs on its goroutine.
	AfterFunc func(d time.Duration, f func()) (stop func() bool)

	// OnActivity is called on the room's goroutine after every command or
	// timer that leaves the table open.
	OnActivity func()
	// OnClose is called once on the room's goroutine when the table ends.
	OnClose func()
}

// Room is a table and the goroutine that owns it. Only that goroutine
// touches the table, so neither the table nor its game needs locks. The
// methods of a Room are safe to call from any goroutine: each hands a
// command to the room's goroutine, and the answer arrives on the
// connection.
type Room struct {
	code   string
	cfg    RoomConfig
	table  *domain.Table
	logger *slog.Logger
	inbox  chan command
	done   chan struct{} // closed when the goroutine exits
}

// command is one thing for the room's goroutine to do. c is the connection
// it came from, or nil if nobody waits for an answer.
type command struct {
	c domain.Conn
	f func()
}

// NewRoom opens a table with this code in the lobby and starts its
// goroutine.
func NewRoom(code string, cfg RoomConfig) *Room {
	if cfg.AfterFunc == nil {
		cfg.AfterFunc = func(d time.Duration, f func()) func() bool {
			return time.AfterFunc(d, f).Stop
		}
	}
	logger := cfg.Table.Logger
	if logger == nil {
		logger = slog.Default()
	}
	r := &Room{
		code:   code,
		cfg:    cfg,
		logger: logger,
		inbox:  make(chan command, inboxSize),
		done:   make(chan struct{}),
	}
	// A timer fires on some other goroutine. It does not touch the table:
	// it queues the work, like any command.
	cfg.Table.After = func(d time.Duration, f func()) func() bool {
		return cfg.AfterFunc(d, func() { r.post(nil, f) })
	}
	r.table = domain.NewTable(code, cfg.Table)
	go r.run()
	return r
}

// Code returns the room's join code.
func (r *Room) Code() string { return r.code }

// Done returns a channel that is closed when the table has ended and the
// room's goroutine is gone.
func (r *Room) Done() <-chan struct{} { return r.done }

// run is the room's goroutine.
func (r *Room) run() {
	defer r.finish()
	for r.table.State() != domain.Ended {
		cmd := <-r.inbox
		if !r.safely(cmd.f) {
			return
		}
		if r.table.State() != domain.Ended && r.cfg.OnActivity != nil {
			r.cfg.OnActivity()
		}
	}
}

// safely runs f. If f panics, which means the game did, the table is closed
// and safely reports false: one broken game must not take down the server
// and every other table with it.
func (r *Room) safely(f func()) (ok bool) {
	defer func() {
		v := recover()
		if v == nil {
			return
		}
		r.logger.Error("pareakit: the game panicked; closing its table",
			"table", r.code, "panic", v, "stack", string(debug.Stack()))
		// The table may be half-way through something. Closing it is all
		// that is left to try.
		defer func() { recover() }()
		r.table.Close()
	}()
	f()
	return true
}

// finish marks the room as gone and tells the connections whose commands
// were still waiting that the table has closed.
func (r *Room) finish() {
	if r.cfg.OnClose != nil {
		r.cfg.OnClose()
	}
	close(r.done)
	for {
		select {
		case cmd := <-r.inbox:
			if cmd.c != nil {
				cmd.c.Send(domain.TableClosed)
			}
		default:
			return
		}
	}
}

// post hands f to the room's goroutine. c is the connection f came from, or
// nil. It reports false if the room has closed, in which case f will not
// run.
func (r *Room) post(c domain.Conn, f func()) bool {
	select {
	case <-r.done:
		return false
	default:
	}
	select {
	case r.inbox <- command{c, f}:
		return true
	case <-r.done:
		return false
	}
}

// from posts a command that came from c, and tells c if the room has
// closed.
func (r *Room) from(c domain.Conn, f func()) {
	if !r.post(c, f) {
		c.Send(domain.TableClosed)
	}
}

// Do runs f with the table on the room's goroutine, without waiting for it.
// It reports false if the room has closed, in which case f will not run.
func (r *Room) Do(f func(t *domain.Table)) bool {
	return r.post(nil, func() { f(r.table) })
}

// Join seats a new player on connection c.
func (r *Room) Join(c domain.Conn, name string) {
	r.from(c, func() { r.table.Join(c, name) })
}

// Resume gives the seat that token belongs to to connection c.
func (r *Room) Resume(c domain.Conn, token string) {
	r.from(c, func() { r.table.Resume(c, token) })
}

// AttachHost makes c the shared screen.
func (r *Room) AttachHost(c domain.Conn) {
	r.from(c, func() { r.table.AttachHost(c) })
}

// Start begins the game, if c is allowed to.
func (r *Room) Start(c domain.Conn) {
	r.from(c, func() { r.table.Start(c) })
}

// Act passes a move from the player on connection c to the game.
func (r *Room) Act(c domain.Conn, a domain.Action) {
	r.from(c, func() { r.table.Act(c, a) })
}

// Leave tells the table that connection c was lost. The player's seat is
// held for them to come back.
func (r *Room) Leave(c domain.Conn) {
	r.post(nil, func() { r.table.Leave(c) })
}

// Quit tells the table that the client on connection c chose to go
// elsewhere. In the lobby its seat is given up at once.
func (r *Room) Quit(c domain.Conn) {
	r.post(nil, func() { r.table.Quit(c) })
}

// Close shuts the table down, for example when it has been idle too long.
func (r *Room) Close() {
	r.post(nil, func() { r.table.Close() })
}
