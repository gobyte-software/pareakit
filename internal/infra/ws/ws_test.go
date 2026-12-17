package ws

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/gobyte-software/pareakit/internal/domain"
)

// What happens over a real WebSocket is tested from package pareakit. These
// are the things those tests cannot reach.

func newConn(limit int, dropped *bool) *Conn {
	return &Conn{
		logger:  slog.New(slog.DiscardHandler),
		timeout: time.Second,
		limit:   limit,
		wake:    make(chan struct{}, 1),
		closing: make(chan struct{}),
		cancel:  func() { *dropped = true },
	}
}

func view(seq uint64) domain.ViewMsg {
	return domain.ViewMsg{T: "view", Seq: seq, State: "playing", View: []byte("null")}
}

// queue describes what waits to be written: "v3" for view 3, otherwise the
// refusal's code.
func queue(c *Conn) string {
	var s []string
	for {
		data, ok := c.next()
		if !ok {
			return strings.Join(s, " ")
		}
		text := string(data)
		switch {
		case strings.Contains(text, `"t":"view"`):
			s = append(s, "v"+text[strings.Index(text, `"seq":`)+6:strings.Index(text, `,"state"`)])
		case strings.Contains(text, `"t":"joined"`):
			s = append(s, "joined")
		default:
			s = append(s, text[strings.Index(text, `"code":"`)+8:strings.Index(text, `","message"`)])
		}
	}
}

func TestSlowClientIsDropped(t *testing.T) {
	dropped := false
	c := newConn(2, &dropped)
	c.Send(domain.BadMessage)
	c.Send(make(chan int)) // cannot be encoded: logged, not queued
	c.Send(domain.BadMessage)
	if dropped {
		t.Fatal("dropped while the queue had room")
	}
	c.Send(domain.BadMessage)
	if !dropped {
		t.Fatal("a client with a full queue was not dropped")
	}
	// Nothing more is queued for a dropped client.
	c.Send(view(1))
	if got := queue(c); got != "bad_message bad_message" {
		t.Fatalf("queue = %q", got)
	}
	c.Close()
	c.Close() // twice is harmless
}

// A client that is behind gets the newest view, not every view.
func TestOldViewsAreSkipped(t *testing.T) {
	dropped := false
	c := newConn(3, &dropped)
	c.Send(domain.JoinedMsg{T: "joined", PlayerID: "p1"})
	c.Send(view(1))
	c.Send(view(2))

	// Full. A newer view pushes the oldest one out; the rest keep their
	// order.
	c.Send(view(3))
	c.Send(view(4))
	if dropped {
		t.Fatal("dropped although old views could be skipped")
	}

	// Another message may push a view out too, while a newer view is
	// queued.
	c.Send(domain.NotAllowed)
	if dropped {
		t.Fatal("dropped although an old view could be skipped")
	}

	// The last view is never thrown away: without it the client would not
	// know the state of the game.
	c.Send(domain.RateLimited)
	if !dropped {
		t.Fatal("a client with a full queue and one view was not dropped")
	}
	if got := queue(c); got != "joined v4 not_allowed" {
		t.Fatalf("queue = %q, want joined v4 not_allowed", got)
	}
}

func TestQueueWithoutViewsIsNotSkipped(t *testing.T) {
	dropped := false
	c := newConn(1, &dropped)
	c.Send(domain.NotAllowed)
	c.Send(view(1))
	if !dropped {
		t.Fatal("a view pushed out a message that is not a view")
	}
}
