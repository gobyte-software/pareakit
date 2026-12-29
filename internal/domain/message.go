package domain

import (
	"encoding/json"
	"strconv"
)

// Conn is one client connection as a table sees it. A table calls both
// methods while it handles a command, so neither may block: an
// implementation queues the message and drops a client that cannot keep up.
//
// A table tells connections apart by comparing them, so an implementation
// must be comparable; a pointer is.
type Conn interface {
	// Send queues a message for the client. It is encoded as JSON.
	Send(msg any)
	// Close ends the connection after the queued messages are written.
	Close()
}

// JoinedMsg answers a join or a resume. The client keeps Token and sends it
// in a resume to take the same seat again after losing its connection.
type JoinedMsg struct {
	T        string `json:"t"`
	PlayerID string `json:"playerId"`
	Token    string `json:"token"`
}

func newJoined(playerID, token string) JoinedMsg {
	return JoinedMsg{T: "joined", PlayerID: playerID, Token: token}
}

// ViewMsg carries what one client may see. Seq grows with every round of
// views, so a client can ignore one that arrives late. State is the table's
// state, "lobby" or "playing": in the lobby View is a LobbyView, after that
// it is the game's.
type ViewMsg struct {
	T     string          `json:"t"`
	Seq   uint64          `json:"seq"`
	State string          `json:"state"`
	View  json.RawMessage `json:"view"`
}

// LobbyView is the view the table itself sends before the game starts.
type LobbyView struct {
	Code       string        `json:"code"`
	Players    []LobbyPlayer `json:"players"`
	MinPlayers int           `json:"minPlayers"`
	MaxPlayers int           `json:"maxPlayers"` // 0 means no limit
	// CanStart tells this client that it holds the start button and enough
	// players are seated.
	CanStart bool `json:"canStart"`
}

// LobbyPlayer is one seat in a LobbyView.
type LobbyPlayer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Connected is false while the player's seat is held for them to come
	// back.
	Connected bool `json:"connected"`
}

// EndedMsg tells every client the game is over.
type EndedMsg struct {
	T      string `json:"t"`
	Result any    `json:"result"`
}

func newEnded(result any) EndedMsg {
	return EndedMsg{T: "ended", Result: result}
}

// Refusal tells one client that what it asked for did not happen. On the
// wire it is the message of type "error".
type Refusal struct {
	T       string `json:"t"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// NewRefusal returns a refusal with this code and message.
func NewRefusal(code, message string) Refusal {
	return Refusal{T: "error", Code: code, Message: message}
}

// BadName is the refusal for a name that is empty, longer than longest
// characters, or has characters a name may not have.
func BadName(longest int) Refusal {
	return NewRefusal("bad_name", "the name must have 1 to "+strconv.Itoa(longest)+" letters, digits, spaces, emoji or - _ .")
}

// The refusals a client can receive, besides the ones a game makes.
var (
	TableFull        = NewRefusal("table_full", "the table is full")
	TableClosed      = NewRefusal("table_closed", "the table is closed")
	AlreadyStarted   = NewRefusal("already_started", "the game has already started")
	AlreadyJoined    = NewRefusal("already_joined", "this connection is already at the table")
	NameTaken        = NewRefusal("name_taken", "another player has this name")
	HostTaken        = NewRefusal("host_taken", "the table already has a host screen")
	NotAllowed       = NewRefusal("not_allowed", "only the host or the first player can start the game")
	NotPlayer        = NewRefusal("bad_action", "only a seated player can make a move")
	NotPlaying       = NewRefusal("bad_action", "the game is not running")
	NotEnoughPlayers = NewRefusal("not_enough_players", "not enough players to start")
	BadToken         = NewRefusal("bad_token", "this seat is gone, join again")

	// These are sent by the transport, before a message reaches a table.
	NoTable     = NewRefusal("no_table", "no open table has this code")
	NotJoined   = NewRefusal("not_joined", "join a table first")
	BadMessage  = NewRefusal("bad_message", "the message is not one the server understands")
	RateLimited = NewRefusal("rate_limited", "too many messages, slow down")
)
