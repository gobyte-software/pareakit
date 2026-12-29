package pareakit

import (
	"net/http"
	"sync"
	"time"

	"github.com/gobyte-software/pareakit/internal/app"
	"github.com/gobyte-software/pareakit/internal/domain"
	"github.com/gobyte-software/pareakit/internal/infra/httpapi"
	"github.com/gobyte-software/pareakit/internal/infra/ratelimit"
	"github.com/gobyte-software/pareakit/internal/infra/ws"
)

// Server holds the tables and connects clients to them. It is an
// http.Handler that serves the WebSocket for both players and host screens;
// CreateHandler returns the handler that opens new tables.
//
// A Server keeps everything in memory, in one process. Its methods are safe
// for concurrent use.
type Server struct {
	cfg       Config
	tables    *app.Service
	sockets   *ws.Handler
	creates   *ratelimit.Clients
	closeOnce sync.Once
}

// serverOptions are the knobs tests turn. Zero values select the defaults.
type serverOptions struct {
	now        func() time.Time
	sweepEvery time.Duration
	afterFunc  func(d time.Duration, f func()) (stop func() bool)
	newCode    func() (string, error)
}

// NewServer returns a Server. It panics if cfg.NewGame is nil. Call Close
// when the server is no longer needed.
func NewServer(cfg Config) *Server {
	return newServer(cfg, serverOptions{})
}

func newServer(cfg Config, opts serverOptions) *Server {
	if cfg.NewGame == nil {
		panic("pareakit: Config.NewGame is required")
	}
	cfg = cfg.withDefaults()
	if opts.now == nil {
		opts.now = time.Now
	}

	s := &Server{
		cfg:     cfg,
		creates: ratelimit.NewClients(cfg.TablesPerMinute, opts.now),
	}
	s.tables = app.NewService(app.Config{
		Table: domain.Config{
			MinPlayers:     cfg.MinPlayers,
			MaxPlayers:     cfg.MaxPlayers,
			MaxNameLength:  cfg.MaxNameLength,
			ReconnectGrace: cfg.ReconnectGrace,
			NewGame:        func() domain.Game { return &gameAdapter{game: cfg.NewGame()} },
			Logger:         cfg.Logger,
		},
		IdleTimeout: cfg.IdleTimeout,
		MaxTables:   cfg.MaxTables,
		CodeLength:  cfg.CodeLength,
		Logger:      cfg.Logger,
		// Clients the limiters have not heard from for a while are
		// forgotten in the same sweep that closes idle tables.
		OnSweep: func() {
			s.creates.Prune()
			s.sockets.Prune()
		},
		Now:        opts.now,
		SweepEvery: opts.sweepEvery,
		NewCode:    opts.newCode,
		AfterFunc:  opts.afterFunc,
	})
	s.sockets = ws.NewHandler(s.tables, ws.Config{
		MaxMessageBytes:     cfg.MaxMessageBytes,
		MessagesPerSecond:   cfg.MessagesPerSecond,
		SendQueueSize:       cfg.SendQueueSize,
		WriteTimeout:        cfg.WriteTimeout,
		PingInterval:        cfg.PingInterval,
		MaxConnsPerClient:   cfg.MaxConnsPerClient,
		WrongCodesPerMinute: cfg.WrongCodesPerMinute,
		ClientKey:           cfg.ClientKey,
		Now:                 opts.now,
		OriginPatterns:      cfg.OriginPatterns,
		Logger:              cfg.Logger,
	})
	return s
}

// ServeHTTP upgrades the request to a WebSocket and serves the client, a
// player or a host screen, until it disconnects. Requests from other
// origins are refused with status 403 unless Config.OriginPatterns allows
// them.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.sockets.ServeHTTP(w, r)
}

// CreateHandler returns the handler that opens a table. It answers a POST
// with status 201 and the join code as JSON: {"code":"BCDF"}.
//
// One client may open Config.TablesPerMinute tables a minute; after that the
// answer is status 429 with a Retry-After header. When Config.MaxTables are
// open the answer is 503. The handler does not check who is asking, so put
// your own checks in front of it if not everyone may open a table.
func (s *Server) CreateHandler() http.Handler {
	return httpapi.CreateHandler(s.tables, s.creates, s.cfg.ClientKey, s.cfg.Logger)
}

// Close closes every table and every connection, and stops the server from
// opening more. Clients at a table are told that it closed. It always
// returns nil.
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		s.tables.Close()
		// Whoever is left was not at a table.
		s.sockets.Close()
	})
	return nil
}
