package app

import (
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gobyte-software/pareakit/internal/domain"
	"github.com/gobyte-software/pareakit/internal/testutil"
)

var quiet = slog.New(slog.DiscardHandler)

func startService(t *testing.T, cfg Config) *Service {
	t.Helper()
	if cfg.Logger == nil {
		cfg.Logger = quiet
	}
	s := NewService(cfg)
	t.Cleanup(s.Close)
	return s
}

func TestServiceOpenAndFind(t *testing.T) {
	s := startService(t, Config{})
	r, err := s.Open()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := domain.NormalizeCode(r.Code(), domain.DefaultCodeLength); !ok {
		t.Fatalf("code = %q, not a join code", r.Code())
	}
	// What a player types need not be tidy.
	for _, typed := range []string{r.Code(), strings.ToLower(r.Code()), "  " + r.Code() + "\n"} {
		if s.Find(typed) != r {
			t.Errorf("Find(%q) did not find the table", typed)
		}
	}
	other := "BBBB"
	if other == r.Code() {
		other = "CCCC"
	}
	for _, typed := range []string{"", "AEIO", "BCDFG", other} {
		if s.Find(typed) != nil {
			t.Errorf("Find(%q) found a table", typed)
		}
	}
	if s.Len() != 1 {
		t.Fatalf("Len = %d, want 1", s.Len())
	}
}

func TestServiceDefaultLogger(t *testing.T) {
	s := NewService(Config{})
	defer s.Close()
	if s.logger != slog.Default() || s.cfg.Table.Logger != slog.Default() {
		t.Fatal("the default logger was not applied")
	}
}

func TestServiceLimitsAndErrors(t *testing.T) {
	s := startService(t, Config{MaxTables: 1, NewCode: func() (string, error) { return "BCDF", nil }})
	if _, err := s.Open(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(); !errors.Is(err, ErrTooManyTables) {
		t.Fatalf("err = %v, want ErrTooManyTables", err)
	}
}

// A table that ends on its own frees its code.
func TestServiceForgetsEndedTables(t *testing.T) {
	s := startService(t, Config{})
	r, err := s.Open()
	if err != nil {
		t.Fatal(err)
	}
	r.Do(func(tbl *domain.Table) { tbl.End(nil) })
	waitDone(t, r)
	if s.Len() != 0 || s.Find(r.Code()) != nil {
		t.Fatal("an ended table is still open")
	}
}

func TestServiceSweepsIdleTables(t *testing.T) {
	clock := testutil.NewClock()
	var sweeps atomic.Int32
	s := startService(t, Config{
		Now:        clock.Now,
		SweepEvery: time.Millisecond,
		OnSweep:    func() { sweeps.Add(1) },
	})
	busy, err := s.Open()
	if err != nil {
		t.Fatal(err)
	}
	quietRoom, err := s.Open()
	if err != nil {
		t.Fatal(err)
	}
	watcher := &fakeConn{}
	quietRoom.AttachHost(watcher)
	settle(t, quietRoom)

	// Activity keeps a table open.
	clock.Advance(DefaultIdleTimeout - time.Minute)
	c := &fakeConn{}
	busy.Join(c, "Anna")
	settle(t, busy)
	clock.Advance(time.Minute)

	waitDone(t, quietRoom)
	eventually(t, "the idle table is forgotten", func() bool { return s.Len() == 1 })
	if s.Find(busy.Code()) != busy {
		t.Fatal("the busy table was swept")
	}
	// Its clients were told.
	msgs := watcher.Take()
	if last := msgs[len(msgs)-1]; last != any(domain.TableClosed) || !watcher.IsClosed() {
		t.Fatalf("last message to the idle table = %v, closed = %v", last, watcher.IsClosed())
	}
	if sweeps.Load() == 0 {
		t.Fatal("OnSweep was not called")
	}
}

func TestServiceClose(t *testing.T) {
	s := startService(t, Config{})
	r, err := s.Open()
	if err != nil {
		t.Fatal(err)
	}
	c := &fakeConn{}
	r.Join(c, "Anna")
	settle(t, r)

	s.Close()
	s.Close() // twice is harmless
	select {
	case <-r.Done():
	default:
		t.Fatal("Close returned before the table ended")
	}
	if s.Len() != 0 {
		t.Fatalf("%d tables still open", s.Len())
	}
	if !c.IsClosed() {
		t.Fatal("a client was left connected")
	}
	if _, err := s.Open(); !errors.Is(err, ErrServerClosed) {
		t.Fatalf("Open after Close: err = %v, want ErrServerClosed", err)
	}
}
