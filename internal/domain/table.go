package domain

import (
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// DefaultMaxNameLength is the default longest player name, in characters.
const DefaultMaxNameLength = 24

// DefaultReconnectGrace is the default time a seat in the lobby is held for
// a player who lost their connection.
const DefaultReconnectGrace = 60 * time.Second

// State is where a table is in its life.
type State int

const (
	// Lobby: players are sitting down and the game has not started.
	Lobby State = iota
	// Playing: the game is running and no new players may join.
	Playing
	// Ended: the game is over and the table is closed.
	Ended
)

func (s State) String() string {
	switch s {
	case Lobby:
		return "lobby"
	case Playing:
		return "playing"
	case Ended:
		return "ended"
	}
	return "State(" + strconv.Itoa(int(s)) + ")"
}

// Config is what a table needs from whoever opens it. Only After is
// required.
type Config struct {
	MinPlayers    int // players needed to start; at least 1
	MaxPlayers    int // seats; 0 means no limit
	MaxNameLength int // longest name, in characters; 0 means the default

	// ReconnectGrace is how long a seat in the lobby is held for a player
	// who lost their connection; 0 means the default.
	ReconnectGrace time.Duration

	// After runs f after d and returns what stops it, like time.AfterFunc.
	// It must not run f while the table is handling something else: the
	// table's owner runs f the same way it runs the table's commands.
	After func(d time.Duration, f func()) (stop func() bool)

	// NewGame makes the game when play starts. Nil means a table where
	// nothing happens.
	NewGame func() Game

	// Logger receives what goes wrong at the table. Nil means slog.Default.
	Logger *slog.Logger
}

// Table is one room: a join code, seats and a game, moving through its life
// from Lobby to Playing to Ended.
//
// A table has two kinds of methods. Commands (Join, Resume, AttachHost,
// Start, Act, Leave, Quit, Close) come from clients; each answers on the
// client's connection and then sends every client its view if anything
// changed. The rest (Players, SetTimer, End and so on) is what a game uses
// while the table is calling it.
type Table struct {
	code string
	cfg  Config

	state   State
	players []*Player // in the order they sat down
	byConn  map[Conn]*Player
	host    Conn // the shared screen, or nil
	nextID  int
	game    Game   // nil until play starts
	seq     uint64 // number of the last view sent
	dirty   bool   // something changed, so views must go out

	timers   map[string]*gameTimer // the game's running timers, by name
	timerSeq uint64                // id of the last timer set
}

// gameTimer is a timer the game set. The id tells it apart from an earlier
// timer of the same name that had already run out when it was replaced.
type gameTimer struct {
	id   uint64
	stop func() bool
}

// NewTable opens a table in the lobby. It panics if cfg.After is nil.
func NewTable(code string, cfg Config) *Table {
	if cfg.After == nil {
		panic("domain: Config.After is required")
	}
	if cfg.MinPlayers < 1 {
		cfg.MinPlayers = 1
	}
	if cfg.MaxNameLength <= 0 {
		cfg.MaxNameLength = DefaultMaxNameLength
	}
	if cfg.ReconnectGrace <= 0 {
		cfg.ReconnectGrace = DefaultReconnectGrace
	}
	if cfg.NewGame == nil {
		cfg.NewGame = func() Game { return nopGame{} }
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Table{
		code:   code,
		cfg:    cfg,
		byConn: make(map[Conn]*Player),
		timers: make(map[string]*gameTimer),
	}
}

// What a game uses.

// Code returns the join code players type to sit at the table.
func (t *Table) Code() string { return t.code }

// State returns where the table is in its life.
func (t *Table) State() State { return t.state }

// Players returns the players in the order they sat down, including those
// who are disconnected.
func (t *Table) Players() []*Player { return slices.Clone(t.players) }

// End finishes the game: every client receives the result and is
// disconnected, and the table closes.
func (t *Table) End(result any) {
	t.shutdown(newEnded(result))
}

// SetTimer makes the table call the game's Timer method with this name
// after d. Setting a timer that is already running starts it again with the
// new duration. Timers stop when the game ends.
func (t *Table) SetTimer(name string, d time.Duration) {
	if t.state != Playing {
		return
	}
	t.CancelTimer(name)
	t.timerSeq++
	id := t.timerSeq
	t.timers[name] = &gameTimer{
		id: id,
		stop: t.cfg.After(d, func() {
			t.fireTimer(name, id)
			t.flush()
		}),
	}
}

// CancelTimer stops the timer with this name, if it is running, so the
// game's Timer method is not called for it.
func (t *Table) CancelTimer(name string) {
	if tm, ok := t.timers[name]; ok {
		tm.stop()
		delete(t.timers, name)
	}
}

// fireTimer tells the game that the timer ran out, unless the game has
// cancelled or replaced it in the meantime.
func (t *Table) fireTimer(name string, id uint64) {
	tm, ok := t.timers[name]
	if !ok || tm.id != id {
		return
	}
	delete(t.timers, name)
	t.game.Timer(t, name)
	t.dirty = true
}

// stopTimers cancels every timer the game set.
func (t *Table) stopTimers() {
	for _, tm := range t.timers {
		tm.stop()
	}
	clear(t.timers)
}

// Commands.

// Join seats a new player on connection c.
func (t *Table) Join(c Conn, name string) {
	defer t.flush()
	switch {
	case t.state == Ended:
		c.Send(TableClosed)
		return
	case t.known(c):
		c.Send(AlreadyJoined)
		return
	case t.state != Lobby:
		c.Send(AlreadyStarted)
		return
	case t.cfg.MaxPlayers > 0 && len(t.players) >= t.cfg.MaxPlayers:
		c.Send(TableFull)
		return
	}
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > t.cfg.MaxNameLength || !utf8.ValidString(name) || strings.ContainsFunc(name, notForNames) {
		c.Send(BadName(t.cfg.MaxNameLength))
		return
	}
	for _, p := range t.players {
		if strings.EqualFold(p.name, name) {
			c.Send(NameTaken)
			return
		}
	}

	t.nextID++
	p := &Player{
		id:    "p" + strconv.Itoa(t.nextID),
		name:  name,
		token: newToken(t.code),
		conn:  c,
	}
	t.players = append(t.players, p)
	t.byConn[c] = p
	c.Send(newJoined(p.id, p.token))
	t.dirty = true
}

// notForNames reports whether r has no place in a name. A name is made of
// letters and digits of any script, the marks that go with them, spaces,
// emoji, and hyphen, underscore and full stop.
//
// Everything else is refused, and that is on purpose a short list of what
// is allowed, not a list of what is dangerous. It leaves out the characters
// that mean something to HTML, JavaScript, SQL, a shell or a file path,
// such as < > & " ' ` \ / ; = ( ) and %, so a name that ends up in a page
// or a query a game wrote carelessly cannot change what that page or query
// does. It also leaves out control characters, the invisible ones, and the
// ones that reorder the text around them, which could make one name look
// like another on screen.
func notForNames(r rune) bool {
	switch {
	case unicode.IsLetter(r), unicode.IsMark(r), unicode.IsDigit(r):
		return false
	case r == ' ', r == '-', r == '_', r == '.':
		return false
	case unicode.Is(unicode.So, r), r >= 0x1F3FB && r <= 0x1F3FF:
		// Emoji are "other symbols"; the second range is their skin tones.
		return false
	}
	return true
}

// Resume gives the seat that token belongs to to connection c.
func (t *Table) Resume(c Conn, token string) {
	defer t.flush()
	switch {
	case t.state == Ended:
		c.Send(TableClosed)
		return
	case t.known(c):
		c.Send(AlreadyJoined)
		return
	}
	var p *Player
	for _, q := range t.players {
		if subtle.ConstantTimeCompare([]byte(q.token), []byte(token)) == 1 {
			p = q
		}
	}
	if p == nil {
		c.Send(BadToken)
		return
	}
	// The old connection may look alive to the server although the phone
	// has moved on, to another network for example. The newcomer holds the
	// token, so it wins.
	if p.conn != nil {
		delete(t.byConn, p.conn)
		p.conn.Close()
	}
	if p.stopGrace != nil {
		p.stopGrace()
		p.stopGrace = nil
	}
	p.conn = c
	t.byConn[c] = p
	c.Send(newJoined(p.id, p.token))
	t.dirty = true
}

// AttachHost makes c the shared screen.
func (t *Table) AttachHost(c Conn) {
	defer t.flush()
	switch {
	case t.state == Ended:
		c.Send(TableClosed)
	case t.known(c):
		c.Send(AlreadyJoined)
	case t.host != nil:
		c.Send(HostTaken)
	default:
		t.host = c
		t.dirty = true
	}
}

// Start begins the game, if c is allowed to.
func (t *Table) Start(c Conn) {
	defer t.flush()
	switch {
	case t.state == Ended:
		c.Send(TableClosed)
		return
	case t.state != Lobby:
		c.Send(AlreadyStarted)
		return
	case !t.mayStart(c):
		c.Send(NotAllowed)
		return
	case len(t.players) < t.cfg.MinPlayers:
		c.Send(NotEnoughPlayers)
		return
	}
	t.game = t.cfg.NewGame()
	t.state = Playing
	if err := t.game.Start(t); err != nil {
		if t.state == Ended {
			return
		}
		t.stopTimers()
		t.game = nil
		t.state = Lobby
		c.Send(NewRefusal("start_failed", err.Error()))
		return
	}
	t.dirty = true
}

// Act passes a move from the player on connection c to the game.
func (t *Table) Act(c Conn, a Action) {
	defer t.flush()
	if t.state == Ended {
		c.Send(TableClosed)
		return
	}
	p, ok := t.byConn[c]
	if !ok {
		c.Send(NotPlayer)
		return
	}
	if t.state != Playing {
		c.Send(NotPlaying)
		return
	}
	err := t.game.Action(t, p, a)
	if t.state == Ended {
		return
	}
	if err != nil {
		c.Send(NewRefusal("bad_action", err.Error()))
	}
	// Views go out even after an error, in case the game changed something
	// before it refused.
	t.dirty = true
}

// Leave tells the table that connection c was lost. The player's seat is
// held for them to come back.
func (t *Table) Leave(c Conn) {
	defer t.flush()
	t.leave(c, true)
}

// Quit tells the table that the client on connection c chose to go
// elsewhere. In the lobby its seat is given up at once.
func (t *Table) Quit(c Conn) {
	defer t.flush()
	t.leave(c, false)
}

// Close shuts the table down, for example when it has been idle too long.
// Every client is told that the table closed and is disconnected.
func (t *Table) Close() {
	t.shutdown(TableClosed)
}

func (t *Table) leave(c Conn, hold bool) {
	if c == t.host {
		t.host = nil
		t.dirty = true
		return
	}
	p, ok := t.byConn[c]
	if !ok {
		return
	}
	t.dirty = true
	delete(t.byConn, c)
	p.conn = nil
	p.drops++
	// Once the game runs the seat is kept to the end, because the game
	// counts on it. In the lobby it is held for the grace period, in case
	// the phone only locked, and then given up.
	if t.state != Lobby {
		return
	}
	if !hold {
		t.giveUpSeat(p, p.drops)
		return
	}
	drop := p.drops
	p.stopGrace = t.cfg.After(t.cfg.ReconnectGrace, func() {
		t.giveUpSeat(p, drop)
		t.flush()
	})
}

// giveUpSeat removes p from the lobby when the grace period that started
// with the given drop runs out, unless p came back or the game began.
func (t *Table) giveUpSeat(p *Player, drop int) {
	if p.conn != nil || p.drops != drop || t.state != Lobby {
		return
	}
	p.stopGrace = nil
	t.players = slices.DeleteFunc(t.players, func(q *Player) bool { return q == p })
	t.dirty = true
}

// mayStart reports whether c holds the start button: the host screen if
// there is one, otherwise the connected player who has been seated longest.
func (t *Table) mayStart(c Conn) bool {
	if t.host != nil {
		return c == t.host
	}
	for _, p := range t.players {
		if p.conn != nil {
			return p.conn == c
		}
	}
	return false
}

// known reports whether c is already the host or a player.
func (t *Table) known(c Conn) bool {
	_, ok := t.byConn[c]
	return ok || c == t.host
}

// flush sends every connected client its view, if anything changed since
// the last time.
func (t *Table) flush() {
	if !t.dirty || t.state == Ended {
		return
	}
	t.dirty = false
	t.broadcast()
}

// broadcast sends every connected client its own view. In the lobby the view
// is the table's; once play starts it is whatever the game returns for that
// client, and nothing else.
func (t *Table) broadcast() {
	t.seq++
	for _, p := range t.players {
		if p.conn == nil {
			continue
		}
		if t.state == Lobby {
			t.sendView(p.conn, t.lobbyView(p.conn))
		} else {
			t.sendView(p.conn, t.game.PlayerView(p))
		}
	}
	if t.host != nil {
		if t.state == Lobby {
			t.sendView(t.host, t.lobbyView(t.host))
		} else {
			t.sendView(t.host, t.game.HostView())
		}
	}
}

// sendView encodes v now, before the game is called again, so the game is
// free to change its state while the transport writes the message.
func (t *Table) sendView(c Conn, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		t.cfg.Logger.Error("pareakit: view cannot be encoded as JSON", "table", t.code, "err", err)
		return
	}
	c.Send(ViewMsg{T: "view", Seq: t.seq, State: t.state.String(), View: data})
}

// lobbyView returns what c sees while the table waits for the game to start.
func (t *Table) lobbyView(c Conn) LobbyView {
	v := LobbyView{
		Code:       t.code,
		Players:    make([]LobbyPlayer, len(t.players)),
		MinPlayers: t.cfg.MinPlayers,
		MaxPlayers: t.cfg.MaxPlayers,
		CanStart:   t.mayStart(c) && len(t.players) >= t.cfg.MinPlayers,
	}
	for i, p := range t.players {
		v.Players[i] = LobbyPlayer{ID: p.id, Name: p.name, Connected: p.conn != nil}
	}
	return v
}

// shutdown ends the table: every client receives last and is disconnected.
func (t *Table) shutdown(last any) {
	if t.state == Ended {
		return
	}
	t.state = Ended
	for _, p := range t.players {
		if p.conn != nil {
			p.conn.Send(last)
			p.conn.Close()
			p.conn = nil
		}
		if p.stopGrace != nil {
			p.stopGrace()
			p.stopGrace = nil
		}
	}
	if t.host != nil {
		t.host.Send(last)
		t.host.Close()
		t.host = nil
	}
	clear(t.byConn)
	t.stopTimers()
}
