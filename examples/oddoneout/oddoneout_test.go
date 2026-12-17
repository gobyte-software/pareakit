package oddoneout_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/gobyte-software/pareakit"
	"github.com/gobyte-software/pareakit/examples/oddoneout"
)

// message is anything the server sends.
type message struct {
	T        string           `json:"t"`
	PlayerID string           `json:"playerId"`
	State    string           `json:"state"`
	View     json.RawMessage  `json:"view"`
	Code     string           `json:"code"`
	Message  string           `json:"message"`
	Result   oddoneout.Result `json:"result"`
}

// client is a phone, or the host screen.
type client struct {
	t    *testing.T
	ws   *websocket.Conn
	name string
	id   string
}

func (c *client) send(format string, args ...any) {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.ws.Write(ctx, websocket.MessageText, fmt.Appendf(nil, format, args...)); err != nil {
		c.t.Fatalf("%s: write: %v", c.name, err)
	}
}

// next returns the next message of type t and skips the others.
func (c *client) next(t string) message {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		_, data, err := c.ws.Read(ctx)
		if err != nil {
			c.t.Fatalf("%s: waiting for %q: %v", c.name, t, err)
		}
		var m message
		if err := json.Unmarshal(data, &m); err != nil {
			c.t.Fatalf("%s: %v in %s", c.name, err, data)
		}
		if m.T == t {
			return m
		}
	}
}

// view returns the next view of the game in the given phase.
func (c *client) view(phase string) (oddoneout.View, string) {
	c.t.Helper()
	for {
		m := c.next("view")
		if m.State != "playing" {
			continue
		}
		var v oddoneout.View
		if err := json.Unmarshal(m.View, &v); err != nil {
			c.t.Fatalf("%s: %v in %s", c.name, err, m.View)
		}
		if v.Phase == phase {
			return v, string(m.View)
		}
	}
}

// wantError checks that the next error is a refused move with this message.
func (c *client) wantError(code, message string) {
	c.t.Helper()
	m := c.next("error")
	if m.Code != code || m.Message != message {
		c.t.Fatalf("%s: error = %s %q, want %s %q", c.name, m.Code, m.Message, code, message)
	}
}

// table is one table of a running server.
type table struct {
	t    *testing.T
	url  string
	code string
}

func openTable(t *testing.T, minPlayers int, opts oddoneout.Options) *table {
	t.Helper()
	srv := pareakit.NewServer(pareakit.Config{
		MinPlayers: minPlayers,
		NewGame:    func() pareakit.Game { return oddoneout.NewWithOptions(opts) },
		Logger:     slog.New(slog.DiscardHandler),
	})
	mux := http.NewServeMux()
	mux.Handle("/ws", srv)
	mux.Handle("POST /tables", srv.CreateHandler())
	ts := httptest.NewServer(mux)
	t.Cleanup(func() {
		srv.Close()
		ts.Close()
	})

	resp, err := http.Post(ts.URL+"/tables", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct{ Code string }
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return &table{t: t, url: ts.URL + "/ws", code: body.Code}
}

func (tb *table) dial(name string) *client {
	tb.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, tb.url, nil)
	if err != nil {
		tb.t.Fatal(err)
	}
	tb.t.Cleanup(func() { ws.CloseNow() })
	return &client{t: tb.t, ws: ws, name: name}
}

// seat joins players with these names.
func (tb *table) seat(names ...string) []*client {
	tb.t.Helper()
	var players []*client
	for _, name := range names {
		c := tb.dial(name)
		c.send(`{"t":"join","code":"%s","name":"%s"}`, tb.code, name)
		c.id = c.next("joined").PlayerID
		players = append(players, c)
	}
	return players
}

func (tb *table) host() *client {
	tb.t.Helper()
	c := tb.dial("host")
	c.send(`{"t":"host","code":"%s"}`, tb.code)
	c.next("view")
	return c
}

// deal starts the game and returns the odd one out and the others, having read
// everyone's first view of the game.
func deal(t *testing.T, starter *client, players []*client, words []string) (out *client, rest []*client) {
	t.Helper()
	starter.send(`{"t":"start"}`)
	for _, p := range players {
		v, raw := p.view(oddoneout.PhaseDiscuss)
		if v.You != p.id {
			t.Fatalf("%s: view is for %q, want %q", p.name, v.You, p.id)
		}
		if len(v.Players) != len(players) || v.SecondsLeft <= 0 {
			t.Fatalf("%s: view = %s", p.name, raw)
		}
		if v.OddOne {
			if out != nil {
				t.Fatalf("%s and %s are both the odd one out", out.name, p.name)
			}
			out = p
			// The whole point: the odd one's phone never receives the word.
			for _, w := range words {
				if strings.Contains(raw, w) {
					t.Fatalf("the odd one's view contains the word: %s", raw)
				}
			}
			continue
		}
		if v.Word != words[0] {
			t.Fatalf("%s: word = %q, want %q", p.name, v.Word, words[0])
		}
		rest = append(rest, p)
	}
	if out == nil {
		t.Fatal("nobody is the odd one out")
	}
	return out, rest
}

func TestOddOneIsCaught(t *testing.T) {
	words := []string{"lighthouse"}
	tb := openTable(t, 3, oddoneout.Options{Words: words})
	host := tb.host()
	players := tb.seat("Anna", "Bob", "Chloe", "Dimitris")
	out, rest := deal(t, host, players, words)

	// The shared screen shows the phase and the players, not the word and
	// not who the odd one out is.
	hv, raw := host.view(oddoneout.PhaseDiscuss)
	if strings.Contains(raw, "lighthouse") || strings.Contains(raw, "oddOne") || strings.Contains(raw, "you") {
		t.Fatalf("the host view gives the secret away: %s", raw)
	}
	if len(hv.Players) != 4 {
		t.Fatalf("host view = %s", raw)
	}

	// The vote starts when the last player is ready, not before.
	for _, p := range players[:3] {
		p.send(`{"t":"action","type":"ready"}`)
	}
	var v oddoneout.View
	for range 3 {
		v, _ = players[0].view(oddoneout.PhaseDiscuss)
	}
	done := 0
	for _, s := range v.Players {
		if s.Done {
			done++
		}
	}
	if done != 3 {
		t.Fatalf("%d players shown as ready, want 3", done)
	}
	players[3].send(`{"t":"action","type":"ready"}`)
	for _, p := range players {
		if v, raw := p.view(oddoneout.PhaseVote); v.SecondsLeft <= 0 || v.SecondsLeft > 30 {
			t.Fatalf("%s: vote view = %s", p.name, raw)
		}
	}

	// Everyone suspects the odd one out; the odd one out blames someone else.
	for _, p := range rest {
		p.send(`{"t":"action","type":"vote","data":"%s"}`, out.id)
	}
	// A vote is secret until the end: others only see that it was cast.
	v, raw = rest[0].view(oddoneout.PhaseVote)
	for !allDone(v, rest) {
		v, raw = rest[0].view(oddoneout.PhaseVote)
	}
	if v.VotedFor != out.id {
		t.Fatalf("own vote = %q, want %q", v.VotedFor, out.id)
	}
	if strings.Count(raw, out.id) != 2 { // the odd one's seat, and this player's own vote
		t.Fatalf("a view shows other players' votes: %s", raw)
	}
	out.send(`{"t":"action","type":"vote","data":"%s"}`, rest[0].id)

	for _, c := range append(players, host) {
		res := c.next("ended").Result
		if !res.Caught || res.Word != "lighthouse" || res.OddOne != out.id || len(res.Players) != 4 {
			t.Fatalf("%s: result = %+v", c.name, res)
		}
		for _, p := range res.Players {
			switch p.ID {
			case out.id:
				if p.Votes != 3 || p.VotedFor != rest[0].id {
					t.Fatalf("oddOne in result = %+v", p)
				}
			case rest[0].id:
				if p.Votes != 1 || p.VotedFor != out.id {
					t.Fatalf("accused player in result = %+v", p)
				}
			default:
				if p.Votes != 0 || p.VotedFor != out.id {
					t.Fatalf("player in result = %+v", p)
				}
			}
		}
	}
}

func allDone(v oddoneout.View, players []*client) bool {
	for _, s := range v.Players {
		for _, p := range players {
			if s.ID == p.id && !s.Done {
				return false
			}
		}
	}
	return true
}

// A tie for the most votes is not enough.
func TestOddOneGetsAwayOnATie(t *testing.T) {
	words := []string{"pancake"}
	tb := openTable(t, 3, oddoneout.Options{Words: words})
	players := tb.seat("Anna", "Bob", "Chloe")
	out, rest := deal(t, players[0], players, words)
	for _, p := range players {
		p.send(`{"t":"action","type":"ready"}`)
	}
	players[0].view(oddoneout.PhaseVote) // the vote is open
	rest[0].send(`{"t":"action","type":"vote","data":"%s"}`, out.id)
	rest[1].send(`{"t":"action","type":"vote","data":"%s"}`, rest[0].id)
	out.send(`{"t":"action","type":"vote","data":"%s"}`, rest[0].id)

	res := players[0].next("ended").Result
	if res.Caught || res.OddOne != out.id {
		t.Fatalf("result = %+v, want the odd one out to get away", res)
	}
}

// Nobody touches their phone: the timers move the game along.
func TestTimersEndThePhases(t *testing.T) {
	words := []string{"volcano"}
	tb := openTable(t, 3, oddoneout.Options{
		Words:       words,
		DiscussTime: 30 * time.Millisecond,
		VoteTime:    30 * time.Millisecond,
	})
	players := tb.seat("Anna", "Bob", "Chloe")
	deal(t, players[0], players, words)
	players[0].view(oddoneout.PhaseVote)
	res := players[0].next("ended").Result
	if res.Caught {
		t.Fatalf("result = %+v, want nobody caught without votes", res)
	}
	for _, p := range res.Players {
		if p.Votes != 0 || p.VotedFor != "" {
			t.Fatalf("result has votes nobody cast: %+v", p)
		}
	}
}

func TestMovesTheGameRefuses(t *testing.T) {
	words := []string{"umbrella"}
	tb := openTable(t, 3, oddoneout.Options{Words: words})
	players := tb.seat("Anna", "Bob", "Chloe")
	deal(t, players[0], players, words)
	a, b := players[0], players[1]

	a.send(`{"t":"action","type":"vote","data":"%s"}`, b.id)
	a.wantError("bad_action", "the vote has not started yet")
	a.send(`{"t":"action","type":"dance"}`)
	a.wantError("bad_action", `unknown action "dance"`)

	for _, p := range players {
		p.send(`{"t":"action","type":"ready"}`)
	}
	a.view(oddoneout.PhaseVote)

	a.send(`{"t":"action","type":"ready"}`)
	a.wantError("bad_action", "the vote has already started")
	a.send(`{"t":"action","type":"vote","data":"%s"}`, a.id)
	a.wantError("bad_action", "you cannot vote for yourself")
	a.send(`{"t":"action","type":"vote","data":"p99"}`)
	a.wantError("bad_action", "there is no such player")
	a.send(`{"t":"action","type":"vote","data":7}`)
	a.wantError("bad_action", "vote with the id of a player")
	a.send(`{"t":"action","type":"vote"}`)
	a.wantError("bad_action", "vote with the id of a player")

	a.send(`{"t":"action","type":"vote","data":"%s"}`, b.id)
	a.send(`{"t":"action","type":"vote","data":"%s"}`, players[2].id)
	a.wantError("bad_action", "you have already voted")
}

func TestStartNeedsThreePlayersAndWords(t *testing.T) {
	tb := openTable(t, 1, oddoneout.Options{Words: []string{"dentist"}})
	players := tb.seat("Anna", "Bob")
	players[0].send(`{"t":"start"}`)
	players[0].wantError("start_failed", "odd one out needs at least 3 players")

	tb = openTable(t, 1, oddoneout.Options{})
	players = tb.seat("Anna", "Bob", "Chloe")
	players[0].send(`{"t":"start"}`)
	players[0].wantError("start_failed", "the game has no words to pick from")
}

// A player whose phone died does not hold the others up.
func TestAwayPlayerDoesNotBlock(t *testing.T) {
	words := []string{"campfire"}
	tb := openTable(t, 3, oddoneout.Options{Words: words})
	players := tb.seat("Anna", "Bob", "Chloe", "Dimitris")
	deal(t, players[0], players, words)

	gone, here := players[3], players[:3]
	gone.ws.CloseNow()
	for {
		v, _ := here[0].view(oddoneout.PhaseDiscuss)
		if !v.Players[3].Connected {
			break
		}
	}

	for _, p := range here {
		p.send(`{"t":"action","type":"ready"}`)
	}
	here[0].view(oddoneout.PhaseVote)
	for i, p := range here {
		p.send(`{"t":"action","type":"vote","data":"%s"}`, here[(i+1)%3].id)
	}
	res := here[0].next("ended").Result
	for _, p := range res.Players {
		if p.ID == gone.id && p.VotedFor != "" {
			t.Fatalf("the player who left has a vote: %+v", p)
		}
	}
}

func TestNew(t *testing.T) {
	words := []string{"picnic"}
	srv := pareakit.NewServer(pareakit.Config{
		NewGame: func() pareakit.Game { return oddoneout.New(words) },
		Logger:  slog.New(slog.DiscardHandler),
	})
	defer srv.Close()
	ts := httptest.NewServer(srv)
	defer ts.Close()
	if oddoneout.New(words) == nil {
		t.Fatal("New returned nil")
	}
}
