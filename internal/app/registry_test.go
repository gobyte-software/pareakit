package app

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/gobyte-software/pareakit/internal/domain"
	"github.com/gobyte-software/pareakit/internal/testutil"
)

// codeSequence returns a generator that hands out the given codes in order
// and counts how many it gave.
func codeSequence(codes ...string) (gen func() (string, error), calls *int) {
	calls = new(int)
	return func() (string, error) {
		if *calls >= len(codes) {
			return "", errors.New("codeSequence: out of codes")
		}
		code := codes[*calls]
		*calls++
		return code, nil
	}, calls
}

func TestRegistryCreateAndGet(t *testing.T) {
	r := NewRegistry(0, 0, 0)
	tbl, err := r.Create()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := domain.NormalizeCode(tbl.Code(), domain.DefaultCodeLength); !ok {
		t.Fatalf("table code %q is not a valid code", tbl.Code())
	}
	if got := r.Get(tbl.Code()); got != tbl {
		t.Fatalf("get(%q) = %p, want %p", tbl.Code(), got, tbl)
	}
	if got := r.Get("ZZZZ"); got != nil && tbl.Code() != "ZZZZ" {
		t.Fatalf("get of an unused code = %p, want nil", got)
	}
	if r.Len() != 1 {
		t.Fatalf("len = %d, want 1", r.Len())
	}
}

func TestRegistryDefaults(t *testing.T) {
	r := NewRegistry(0, 0, 0)
	if r.idleTimeout != DefaultIdleTimeout {
		t.Errorf("idleTimeout = %v, want %v", r.idleTimeout, DefaultIdleTimeout)
	}
	if r.maxTables != DefaultMaxTables {
		t.Errorf("maxTables = %d, want %d", r.maxTables, DefaultMaxTables)
	}
	if r := NewRegistry(0, domain.CodeSpace(4)+1, 4); r.maxTables != domain.CodeSpace(4) {
		t.Errorf("maxTables = %d, want it capped at %d", r.maxTables, domain.CodeSpace(4))
	}
}

func TestRegistryCollisionRetries(t *testing.T) {
	r := NewRegistry(0, 0, 0)
	gen, calls := codeSequence("BCDF", "BCDF", "BCDF", "GHJK")
	r.newCode = gen

	first, err := r.Create()
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.Create()
	if err != nil {
		t.Fatal(err)
	}
	if first.Code() != "BCDF" || second.Code() != "GHJK" {
		t.Fatalf("codes = %q, %q, want BCDF, GHJK", first.Code(), second.Code())
	}
	if *calls != 4 {
		t.Fatalf("generator called %d times, want 4", *calls)
	}
	if r.Get("BCDF") != first {
		t.Fatal("the collision replaced the first table")
	}
}

func TestRegistryGivesUpAfterTooManyCollisions(t *testing.T) {
	r := NewRegistry(0, 0, 0)
	calls := 0
	r.newCode = func() (string, error) {
		calls++
		return "BCDF", nil
	}
	if _, err := r.Create(); err != nil {
		t.Fatal(err)
	}
	calls = 0
	if _, err := r.Create(); !errors.Is(err, ErrNoFreeCode) {
		t.Fatalf("err = %v, want ErrNoFreeCode", err)
	}
	if calls != codeAttempts {
		t.Fatalf("generator called %d times, want %d", calls, codeAttempts)
	}
	if r.Len() != 1 {
		t.Fatalf("len = %d, want 1", r.Len())
	}
}

func TestRegistryGeneratorError(t *testing.T) {
	r := NewRegistry(0, 0, 0)
	boom := errors.New("boom")
	r.newCode = func() (string, error) { return "", boom }
	if _, err := r.Create(); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
}

func TestRegistryMaxTables(t *testing.T) {
	r := NewRegistry(0, 2, 0)
	for range 2 {
		if _, err := r.Create(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Create(); !errors.Is(err, ErrTooManyTables) {
		t.Fatalf("err = %v, want ErrTooManyTables", err)
	}
}

func TestRegistryRemoveFreesCode(t *testing.T) {
	r := NewRegistry(0, 1, 0)
	gen, _ := codeSequence("BCDF", "BCDF")
	r.newCode = gen

	first, err := r.Create()
	if err != nil {
		t.Fatal(err)
	}
	if !r.Remove(first) {
		t.Fatal("remove of an open table = false")
	}
	if r.Remove(first) {
		t.Fatal("second remove = true")
	}
	if r.Get("BCDF") != nil {
		t.Fatal("removed table is still found")
	}

	// The code and the slot are free again.
	second, err := r.Create()
	if err != nil {
		t.Fatal(err)
	}
	// Removing the old table must not close the new one with the same code.
	if r.Remove(first) {
		t.Fatal("remove of a stale table = true")
	}
	if r.Get("BCDF") != second {
		t.Fatal("a stale remove closed the table that reused its code")
	}
}

func TestRegistrySweepClosesIdleTables(t *testing.T) {
	clock := testutil.NewClock()
	r := NewRegistry(30*time.Minute, 0, 0)
	r.now = clock.Now

	old, err := r.Create()
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(20 * time.Minute)
	young, err := r.Create()
	if err != nil {
		t.Fatal(err)
	}

	clock.Advance(10*time.Minute - time.Second)
	if idle := r.Sweep(); len(idle) != 0 {
		t.Fatalf("sweep one second early closed %d tables", len(idle))
	}

	clock.Advance(time.Second)
	idle := r.Sweep()
	if len(idle) != 1 || idle[0] != old {
		t.Fatalf("sweep = %v, want only the old table", idle)
	}
	if r.Get(old.Code()) != nil {
		t.Fatal("swept table is still found")
	}
	if r.Get(young.Code()) != young {
		t.Fatal("sweep closed a table that was not idle")
	}
	if idle := r.Sweep(); len(idle) != 0 {
		t.Fatalf("second sweep closed %d tables", len(idle))
	}
}

func TestRegistryTouchRestartsIdleTimeout(t *testing.T) {
	clock := testutil.NewClock()
	r := NewRegistry(30*time.Minute, 0, 0)
	r.now = clock.Now

	tbl, err := r.Create()
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(29 * time.Minute)
	r.Touch(tbl.Code())
	r.Touch("ZZZZ") // an unknown code is ignored

	clock.Advance(29 * time.Minute)
	if idle := r.Sweep(); len(idle) != 0 {
		t.Fatal("sweep closed a table 29 minutes after its last activity")
	}
	clock.Advance(time.Minute)
	if idle := r.Sweep(); len(idle) != 1 {
		t.Fatalf("sweep closed %d tables, want 1", len(idle))
	}
}

func TestRegistrySweepFreesSlotAndCode(t *testing.T) {
	clock := testutil.NewClock()
	r := NewRegistry(time.Minute, 1, 0)
	r.now = clock.Now
	gen, _ := codeSequence("BCDF", "BCDF")
	r.newCode = gen

	if _, err := r.Create(); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Minute)
	r.Sweep()
	if _, err := r.Create(); err != nil {
		t.Fatalf("create after sweep: %v", err)
	}
}

func TestRegistryConcurrentUse(t *testing.T) {
	r := NewRegistry(0, 0, 0)
	const workers, each = 16, 100

	var mu sync.Mutex
	seen := make(map[string]bool)

	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for range each {
				tbl, err := r.Create()
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				dup := seen[tbl.Code()]
				seen[tbl.Code()] = true
				mu.Unlock()
				if dup {
					t.Errorf("code %q given to two open tables", tbl.Code())
				}
				r.Touch(tbl.Code())
				r.Get(tbl.Code())
				r.Sweep()
			}
		})
	}
	wg.Wait()

	if r.Len() != workers*each {
		t.Fatalf("len = %d, want %d", r.Len(), workers*each)
	}
}

func TestRegistryShutdown(t *testing.T) {
	r := NewRegistry(0, 0, 0)
	first, err := r.Create()
	if err != nil {
		t.Fatal(err)
	}
	open := r.Shutdown()
	if len(open) != 1 || open[0] != first {
		t.Fatalf("Shutdown = %v, want the one open room", open)
	}
	if _, err := r.Create(); !errors.Is(err, ErrServerClosed) {
		t.Fatalf("err = %v, want ErrServerClosed", err)
	}
	// The room stays until it closes.
	if r.Get(first.Code()) != first {
		t.Fatal("Shutdown forgot a room that is still open")
	}
}
