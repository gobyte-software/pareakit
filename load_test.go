package pareakit

import (
	"strings"
	"sync"
	"testing"
)

// The load from the definition of done: 100 tables of 10 players, every
// one a real WebSocket, all playing at once. Run it with -race.
func TestLoad(t *testing.T) {
	const tables, players, moves = 100, 10, 10
	if testing.Short() {
		t.Skip("skipping the load test in short mode")
	}
	// Every connection is two sockets in this process.
	if need := uint64(tables*players*2 + 200); !raiseOpenFiles(need) {
		t.Skipf("skipping: cannot have %d files open", need)
	}

	ts := startServer(t, Config{
		NewGame:         func() Game { return &counter{target: players * moves} },
		MaxPlayers:      players,
		TablesPerMinute: tables,
		// All of them come from this one machine.
		MaxConnsPerClient: tables * players,
	}, serverOptions{})

	var wg sync.WaitGroup
	for range tables {
		wg.Go(func() {
			code := ts.open()
			seats := make([]*client, players)
			for i := range seats {
				seats[i] = ts.dial()
				seats[i].send(`{"t":"join","code":"` + code + `","name":"player ` + string(rune('A'+i)) + `"}`)
				// One at a time, so the first to dial is the first seated
				// and holds the start button.
				seats[i].until(`"t":"joined"`)
			}
			seats[0].send(`{"t":"start"}`)

			var playing sync.WaitGroup
			for _, c := range seats {
				playing.Go(func() {
					c.until(`"state":"playing"`)
					for range moves {
						c.send(`{"t":"action","type":"inc"}`)
					}
					// The last move, whoever makes it, ends the game for all.
					c.until(`"t":"ended"`)
					// The server then closes the connection; reading is
					// what answers its goodbye.
					if msg, err := c.read(); err == nil {
						c.t.Errorf("received %s after the game ended", msg)
					}
				})
			}
			playing.Wait()
		})
	}
	wg.Wait()

	eventually(t, "every table is gone", func() bool { return ts.tables.Len() == 0 })
	eventually(t, "every connection is gone", func() bool { return ts.sockets.Open() == 0 })
}

// until reads messages until one contains part. It reports a failure
// without stopping the test, so it is safe on any goroutine.
func (c *client) until(part string) {
	for {
		msg, err := c.read()
		if err != nil {
			c.t.Errorf("waiting for %s: %v", part, err)
			return
		}
		if strings.Contains(msg, part) {
			return
		}
	}
}
