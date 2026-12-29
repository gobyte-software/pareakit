package pareakit

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/gobyte-software/pareakit/internal/app"
	"github.com/gobyte-software/pareakit/internal/domain"
	"github.com/gobyte-software/pareakit/internal/infra/httpapi"
)

// The defaults for the fields of Config.
const (
	// DefaultMaxPlayers is the default number of seats at a table.
	DefaultMaxPlayers = 16

	// DefaultMaxNameLength is the default longest player name, in
	// characters.
	DefaultMaxNameLength = domain.DefaultMaxNameLength

	// DefaultCodeLength is the default number of characters in a join
	// code.
	DefaultCodeLength = domain.DefaultCodeLength

	// MinCodeLength and MaxCodeLength are the shortest and the longest join
	// code a Server gives out.
	MinCodeLength = domain.MinCodeLength
	MaxCodeLength = domain.MaxCodeLength

	// DefaultReconnectGrace is the default time a seat in the lobby is held
	// for a player who lost their connection.
	DefaultReconnectGrace = domain.DefaultReconnectGrace

	// DefaultIdleTimeout is how long a table may sit unused before it
	// closes.
	DefaultIdleTimeout = app.DefaultIdleTimeout

	// DefaultMaxTables is the default limit on tables open at once. It keeps
	// the code space sparse, so a guessed code rarely finds a table.
	DefaultMaxTables = app.DefaultMaxTables

	// DefaultTablesPerMinute is the default limit on how many tables one
	// client may open in a minute.
	DefaultTablesPerMinute = 10

	// DefaultWrongCodesPerMinute is the default limit on how many times a
	// minute one client may ask for a table that does not exist.
	DefaultWrongCodesPerMinute = 10

	// DefaultMaxConnsPerClient is the default limit on connections one
	// client may have open. A whole party behind one home router is one
	// client, so it is well above the seats at a table.
	DefaultMaxConnsPerClient = 64

	// DefaultMaxMessageBytes is the default size limit for one message from
	// a client.
	DefaultMaxMessageBytes = 4096

	// DefaultMessagesPerSecond is the default limit on how fast one client
	// may send messages.
	DefaultMessagesPerSecond = 20

	// DefaultSendQueueSize is the default number of messages that may wait
	// to be written to one client.
	DefaultSendQueueSize = 64

	// DefaultWriteTimeout is the default time one write to a client, or the
	// answer to a ping, may take.
	DefaultWriteTimeout = 10 * time.Second

	// DefaultPingInterval is the default time between pings to a client.
	DefaultPingInterval = 25 * time.Second
)

// Config says how a Server and its tables behave. Only NewGame is required:
// every other field has a default, chosen for a party game played by one
// group of friends per table, and is used when the field is zero.
type Config struct {
	// NewGame makes the game for a table. It is called once per table, when
	// play starts.
	NewGame func() Game

	// MinPlayers is how many players a table needs before it can start.
	// The default is 1.
	MinPlayers int

	// MaxPlayers is the number of seats at a table. The default is
	// DefaultMaxPlayers.
	MaxPlayers int

	// MaxNameLength is the longest name a player may join with, in
	// characters. The default is DefaultMaxNameLength.
	MaxNameLength int

	// CodeLength is the number of characters in a join code. A longer code
	// is harder to guess and more to type: each character multiplies the
	// number of codes by 24. A value below MinCodeLength or above
	// MaxCodeLength is replaced by that limit. The default is
	// DefaultCodeLength.
	CodeLength int

	// ReconnectGrace is how long a seat in the lobby is held for a player
	// who lost their connection. Once the game runs, a seat is held until
	// the game ends. The default is DefaultReconnectGrace.
	ReconnectGrace time.Duration

	// IdleTimeout is how long a table may go without any message before it
	// closes. The default is DefaultIdleTimeout.
	IdleTimeout time.Duration

	// MaxTables limits the tables open at once. The default is
	// DefaultMaxTables.
	MaxTables int

	// TablesPerMinute limits how many tables one client may open in a
	// minute through CreateHandler. Requests over the limit are answered
	// with status 429. The default is DefaultTablesPerMinute.
	TablesPerMinute int

	// WrongCodesPerMinute limits how many times a minute one client may
	// ask, with join, host or resume, for a table that does not exist. A
	// client over the limit gets rate_limited for every code, right or
	// wrong, until it has waited. Join codes are short, and this is what
	// keeps them from being found by trying them all. The default is
	// DefaultWrongCodesPerMinute.
	WrongCodesPerMinute int

	// MaxConnsPerClient limits the WebSocket connections one client may
	// have open. One more is refused with status 429. The default is
	// DefaultMaxConnsPerClient.
	MaxConnsPerClient int

	// ClientKey says which client a request comes from, for
	// TablesPerMinute, WrongCodesPerMinute and MaxConnsPerClient. The
	// default is the request's remote address without the port. Behind a
	// reverse proxy every request has the proxy's address, so return the
	// client address from the header your proxy sets.
	ClientKey func(r *http.Request) string

	// MaxMessageBytes limits the size of one message from a client. A
	// client that sends more is disconnected. The default is
	// DefaultMaxMessageBytes.
	MaxMessageBytes int64

	// MessagesPerSecond limits how fast one client may send. Messages over
	// the limit are answered with a rate_limited error and dropped. The
	// default is DefaultMessagesPerSecond.
	MessagesPerSecond int

	// SendQueueSize is how many messages may wait to be written to one
	// client. A client further behind than this is disconnected. The
	// default is DefaultSendQueueSize.
	SendQueueSize int

	// WriteTimeout is how long one write to a client, or the answer to a
	// ping, may take before the client is disconnected. The default is
	// DefaultWriteTimeout.
	WriteTimeout time.Duration

	// PingInterval is the time between pings to a client. Pings notice a
	// phone that vanished without closing its connection. The default is
	// DefaultPingInterval.
	PingInterval time.Duration

	// OriginPatterns lists the hosts, besides the server's own, whose pages
	// may open a WebSocket, for example "games.example.com" or
	// "*.example.com". Requests from any other origin are refused.
	OriginPatterns []string

	// Logger receives the server's log. The default is slog.Default.
	Logger *slog.Logger
}

// withDefaults returns cfg with every zero field set to its default.
func (cfg Config) withDefaults() Config {
	if cfg.MinPlayers <= 0 {
		cfg.MinPlayers = 1
	}
	if cfg.MaxPlayers <= 0 {
		cfg.MaxPlayers = DefaultMaxPlayers
	}
	if cfg.MaxNameLength <= 0 {
		cfg.MaxNameLength = DefaultMaxNameLength
	}
	cfg.CodeLength = domain.ClampCodeLength(cfg.CodeLength)
	if cfg.ReconnectGrace <= 0 {
		cfg.ReconnectGrace = DefaultReconnectGrace
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = DefaultIdleTimeout
	}
	if cfg.MaxTables <= 0 {
		cfg.MaxTables = DefaultMaxTables
	}
	if cfg.TablesPerMinute <= 0 {
		cfg.TablesPerMinute = DefaultTablesPerMinute
	}
	if cfg.WrongCodesPerMinute <= 0 {
		cfg.WrongCodesPerMinute = DefaultWrongCodesPerMinute
	}
	if cfg.MaxConnsPerClient <= 0 {
		cfg.MaxConnsPerClient = DefaultMaxConnsPerClient
	}
	if cfg.ClientKey == nil {
		cfg.ClientKey = httpapi.RemoteHost
	}
	if cfg.MaxMessageBytes <= 0 {
		cfg.MaxMessageBytes = DefaultMaxMessageBytes
	}
	if cfg.MessagesPerSecond <= 0 {
		cfg.MessagesPerSecond = DefaultMessagesPerSecond
	}
	if cfg.SendQueueSize <= 0 {
		cfg.SendQueueSize = DefaultSendQueueSize
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = DefaultWriteTimeout
	}
	if cfg.PingInterval <= 0 {
		cfg.PingInterval = DefaultPingInterval
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return cfg
}
