package app

import (
	"log/slog"
	"sync"
	"time"

	"github.com/gobyte-software/pareakit/internal/domain"
)

// defaultSweepEvery is how often idle rooms are looked for.
const defaultSweepEvery = time.Minute

// Config says how a Service and its rooms behave. All of it is optional.
type Config struct {
	// Table says how every table behaves. Its After field is not used.
	Table domain.Config

	// IdleTimeout is how long a room may go without a command before it
	// closes. Zero means DefaultIdleTimeout.
	IdleTimeout time.Duration
	// MaxTables limits the rooms open at once. Zero means DefaultMaxTables.
	MaxTables int
	// CodeLength is the number of characters in a join code. Zero means
	// domain.DefaultCodeLength.
	CodeLength int

	// Logger receives the service's log. Nil means slog.Default.
	Logger *slog.Logger

	// OnSweep is called every time idle rooms are looked for, for other
	// housekeeping that wants the same rhythm.
	OnSweep func()

	// The rest is for tests.

	Now        func() time.Time       // nil means time.Now
	SweepEvery time.Duration          // zero means every minute
	NewCode    func() (string, error) // nil means a domain.RandomCode of CodeLength
	// AfterFunc is the timer for tables; nil means time.AfterFunc.
	AfterFunc func(d time.Duration, f func()) (stop func() bool)
}

// Service is the use cases of the library: open a table, find the table
// with a code, and close the tables nobody uses. It is safe for concurrent
// use.
type Service struct {
	cfg    Config
	logger *slog.Logger
	reg    *Registry

	stop     chan struct{}
	stopOnce sync.Once
	sweeper  sync.WaitGroup
}

// NewService returns a running service. Call Close when it is no longer
// needed.
func NewService(cfg Config) *Service {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Table.Logger == nil {
		cfg.Table.Logger = cfg.Logger
	}
	if cfg.SweepEvery <= 0 {
		cfg.SweepEvery = defaultSweepEvery
	}
	s := &Service{
		cfg:    cfg,
		logger: cfg.Logger,
		reg:    NewRegistry(cfg.IdleTimeout, cfg.MaxTables, cfg.CodeLength),
		stop:   make(chan struct{}),
	}
	if cfg.Now != nil {
		s.reg.now = cfg.Now
	}
	if cfg.NewCode != nil {
		s.reg.newCode = cfg.NewCode
	}
	s.reg.newRoom = func(code string) *Room {
		var r *Room
		r = NewRoom(code, RoomConfig{
			Table:      cfg.Table,
			AfterFunc:  cfg.AfterFunc,
			OnActivity: func() { s.reg.Touch(code) },
			OnClose: func() {
				s.reg.Remove(r)
				s.logger.Info("pareakit: table closed", "table", code)
			},
		})
		return r
	}
	s.sweeper.Go(s.sweepLoop)
	return s
}

// sweepLoop closes idle rooms until the service is closed.
func (s *Service) sweepLoop() {
	ticker := time.NewTicker(s.cfg.SweepEvery)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			if s.cfg.OnSweep != nil {
				s.cfg.OnSweep()
			}
			for _, r := range s.reg.Sweep() {
				s.logger.Info("pareakit: closing idle table", "table", r.Code())
				r.Close()
			}
		}
	}
}

// Open opens a table under a code no open table uses. The error is
// ErrTooManyTables, ErrServerClosed, ErrNoFreeCode or whatever the source of
// random codes returned.
func (s *Service) Open() (*Room, error) {
	r, err := s.reg.Create()
	if err != nil {
		return nil, err
	}
	s.logger.Info("pareakit: table opened", "table", r.Code())
	return r, nil
}

// Find returns the open table with the code a player typed, or nil. The
// code may be in lower case and have spaces around it.
func (s *Service) Find(typed string) *Room {
	code, ok := domain.NormalizeCode(typed, s.reg.CodeLength())
	if !ok {
		return nil
	}
	return s.reg.Get(code)
}

// Len returns the number of open tables.
func (s *Service) Len() int { return s.reg.Len() }

// Close closes every table and stops the service from opening more. Clients
// at a table are told that it closed. Close returns when every table has
// ended.
func (s *Service) Close() {
	s.stopOnce.Do(func() {
		close(s.stop)
		s.sweeper.Wait()

		rooms := s.reg.Shutdown()
		for _, r := range rooms {
			r.Close()
		}
		for _, r := range rooms {
			<-r.Done()
		}
	})
}
