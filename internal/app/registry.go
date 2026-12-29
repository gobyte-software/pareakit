package app

import (
	"errors"
	"sync"
	"time"

	"github.com/gobyte-software/pareakit/internal/domain"
)

const (
	// DefaultIdleTimeout is how long a table may sit unused before it closes.
	DefaultIdleTimeout = 30 * time.Minute

	// DefaultMaxTables is the default limit on tables open at once. It keeps
	// the code space sparse, so a guessed code rarely finds a table and a new
	// code rarely collides.
	DefaultMaxTables = 10000

	// codeAttempts is how many codes create tries before giving up.
	codeAttempts = 32
)

var (
	// ErrTooManyTables is returned when the server already holds its maximum
	// number of tables.
	ErrTooManyTables = errors.New("pareakit: too many tables")

	// ErrServerClosed is returned when a table is asked for after the
	// server closed.
	ErrServerClosed = errors.New("pareakit: server closed")

	// ErrNoFreeCode is returned when no unused join code was found.
	ErrNoFreeCode = errors.New("pareakit: no free join code")
)

// Registry holds the open rooms by join code. It is safe for concurrent use.
type Registry struct {
	idleTimeout time.Duration
	maxTables   int
	codeLength  int
	now         func() time.Time
	newCode     func() (string, error)
	// newRoom opens the room for a fresh code. It runs with the registry
	// locked, so it must not call back into the registry.
	newRoom func(code string) *Room

	mu     sync.Mutex
	tables map[string]*entry
	closed bool
}

type entry struct {
	room       *Room
	lastActive time.Time
}

// NewRegistry returns an empty registry. Zero or negative arguments select
// the defaults, and codeLength is kept within the lengths a join code may
// have.
func NewRegistry(idleTimeout time.Duration, maxTables, codeLength int) *Registry {
	if idleTimeout <= 0 {
		idleTimeout = DefaultIdleTimeout
	}
	if maxTables <= 0 {
		maxTables = DefaultMaxTables
	}
	// Every code could be taken beyond this, and create would never succeed.
	codeLength = domain.ClampCodeLength(codeLength)
	if space := domain.CodeSpace(codeLength); maxTables > space {
		maxTables = space
	}
	return &Registry{
		idleTimeout: idleTimeout,
		maxTables:   maxTables,
		codeLength:  codeLength,
		now:         time.Now,
		newCode:     func() (string, error) { return domain.RandomCode(codeLength) },
		newRoom:     func(code string) *Room { return NewRoom(code, RoomConfig{}) },
		tables:      make(map[string]*entry),
	}
}

// Create opens a table under a code no open table uses.
func (r *Registry) Create() (*Room, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return nil, ErrServerClosed
	}
	if len(r.tables) >= r.maxTables {
		return nil, ErrTooManyTables
	}
	for range codeAttempts {
		code, err := r.newCode()
		if err != nil {
			return nil, err
		}
		if _, taken := r.tables[code]; taken {
			continue
		}
		t := r.newRoom(code)
		r.tables[code] = &entry{room: t, lastActive: r.now()}
		return t, nil
	}
	return nil, ErrNoFreeCode
}

// CodeLength returns the number of characters in the registry's join codes.
func (r *Registry) CodeLength() int { return r.codeLength }

// Get returns the open table with the given code, or nil.
func (r *Registry) Get(code string) *Room {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.tables[code]; ok {
		return e.room
	}
	return nil
}

// Touch records activity at a table, which restarts its idle timeout.
func (r *Registry) Touch(code string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.tables[code]; ok {
		e.lastActive = r.now()
	}
}

// Remove forgets a table and frees its code. It reports whether t was open.
// A table that reused the same code later is left alone.
func (r *Registry) Remove(t *Room) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.tables[t.Code()]; ok && e.room == t {
		delete(r.tables, t.Code())
		return true
	}
	return false
}

// Sweep removes the tables that have been idle for the idle timeout or
// longer and returns them, so the caller can shut them down.
func (r *Registry) Sweep() []*Room {
	r.mu.Lock()
	defer r.mu.Unlock()

	var idle []*Room
	now := r.now()
	for code, e := range r.tables {
		if now.Sub(e.lastActive) >= r.idleTimeout {
			idle = append(idle, e.room)
			delete(r.tables, code)
		}
	}
	return idle
}

// Shutdown stops the Registry from opening tables and returns the ones that
// are open, so the caller can shut them down. They stay in the Registry
// until they close.
func (r *Registry) Shutdown() []*Room {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	open := make([]*Room, 0, len(r.tables))
	for _, e := range r.tables {
		open = append(open, e.room)
	}
	return open
}

// Len returns the number of open tables.
func (r *Registry) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.tables)
}
