package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

// counter is the example game: every player has a private count and sees it
// next to the table's total. The shared screen sees every count. The first
// player to push the total to the target wins.
type counter struct {
	target     int    // 0 means the game never ends
	startErr   error  // returned by Start
	endInStart bool   // Start ends the game at once
	brokenView string // id of a player whose view cannot be encoded

	seats map[string]*counterSeat
	total int
}

type counterSeat struct {
	Mine  int `json:"mine"`
	Total int `json:"total"`
}

type counterHostView struct {
	Counts map[string]int `json:"counts"`
	Total  int            `json:"total"`
}

func (g *counter) Start(t *Table) error {
	if g.startErr != nil {
		return g.startErr
	}
	if t.State() != Playing {
		return fmt.Errorf("state is %v during Start", t.State())
	}
	g.seats = make(map[string]*counterSeat)
	for _, p := range t.Players() {
		g.seats[p.ID()] = &counterSeat{}
	}
	if g.endInStart {
		t.End("over before it began")
	}
	return nil
}

func (g *counter) Action(t *Table, p *Player, a Action) error {
	if a.Type != "inc" {
		return fmt.Errorf("unknown action %q", a.Type)
	}
	by := 1
	if len(a.Data) > 0 {
		if err := json.Unmarshal(a.Data, &by); err != nil {
			return errors.New("data must be a number")
		}
	}
	g.seats[p.ID()].Mine += by
	g.total += by
	for _, s := range g.seats {
		s.Total = g.total
	}
	if g.target > 0 && g.total >= g.target {
		t.End(p.Name() + " wins")
	}
	return nil
}

func (g *counter) Timer(*Table, string) {}

// PlayerView returns a pointer into the game's own state, as a real game
// may: the table must encode it before the game changes it again.
func (g *counter) PlayerView(p *Player) any {
	if p.ID() == g.brokenView {
		return make(chan int)
	}
	return g.seats[p.ID()]
}

func (g *counter) HostView() any {
	v := counterHostView{Counts: make(map[string]int), Total: g.total}
	for id, s := range g.seats {
		v.Counts[id] = s.Mine
	}
	return v
}

// counterTable opens a table that plays the given game.
func counterTable(t *testing.T, g *counter, cfg Config) *Table {
	t.Helper()
	cfg.NewGame = func() Game {
		fresh := *g
		return &fresh
	}
	return openTable(t, cfg)
}

// views returns the views c received since the last check and drops every
// other message.
func views(t *testing.T, tbl *Table, c *fakeConn) []ViewMsg {
	t.Helper()
	settle(t, tbl)
	var vs []ViewMsg
	for _, m := range c.Take() {
		if v, ok := m.(ViewMsg); ok {
			vs = append(vs, v)
		}
	}
	return vs
}

// oneView checks that c received a single view and returns it as text:
// "seq state json".
func oneView(t *testing.T, tbl *Table, c *fakeConn) string {
	t.Helper()
	vs := views(t, tbl, c)
	if len(vs) != 1 {
		t.Fatalf("received %d views, want 1: %v", len(vs), vs)
	}
	if vs[0].T != "view" {
		t.Fatalf("t = %q, want view", vs[0].T)
	}
	return fmt.Sprintf("%d %s %s", vs[0].Seq, vs[0].State, vs[0].View)
}

func wantView(t *testing.T, tbl *Table, c *fakeConn, want string) {
	t.Helper()
	if got := oneView(t, tbl, c); got != want {
		t.Fatalf("view =\n  %s\nwant\n  %s", got, want)
	}
}

func inc(by int) Action {
	return Action{Type: "inc", Data: json.RawMessage(fmt.Sprint(by))}
}

func TestLobbyViews(t *testing.T) {
	tbl := counterTable(t, &counter{}, Config{MinPlayers: 2, MaxPlayers: 8})

	a := &fakeConn{}
	tbl.Join(a, "Anna")
	settle(t, tbl)
	msgs := a.Take()
	if j, ok := msgs[0].(JoinedMsg); len(msgs) != 2 || !ok || j.PlayerID != "p1" {
		t.Fatalf("first messages = %v, want joined then a view", msgs)
	}
	v := msgs[1].(ViewMsg)
	if got, want := string(v.View), `{"code":"BCDF","players":[{"id":"p1","name":"Anna","connected":true}],"minPlayers":2,"maxPlayers":8,"canStart":false}`; got != want || v.Seq != 1 || v.State != "lobby" {
		t.Fatalf("view = %d %s %s", v.Seq, v.State, got)
	}

	// Everyone hears about a new player; only the first one may start.
	const two = `"players":[{"id":"p1","name":"Anna","connected":true},{"id":"p2","name":"Bob","connected":true}],"minPlayers":2,"maxPlayers":8,`
	b := &fakeConn{}
	tbl.Join(b, "Bob")
	wantView(t, tbl, a, `2 lobby {"code":"BCDF",`+two+`"canStart":true}`)
	wantView(t, tbl, b, `2 lobby {"code":"BCDF",`+two+`"canStart":false}`)

	// A host screen takes the start button.
	host := &fakeConn{}
	tbl.AttachHost(host)
	wantView(t, tbl, a, `3 lobby {"code":"BCDF",`+two+`"canStart":false}`)
	wantView(t, tbl, b, `3 lobby {"code":"BCDF",`+two+`"canStart":false}`)
	wantView(t, tbl, host, `3 lobby {"code":"BCDF",`+two+`"canStart":true}`)

	// Nothing changed, so nobody gets a view.
	c := &fakeConn{}
	tbl.Join(c, "bob")
	tbl.Start(a)
	tbl.Act(a, inc(1))
	for _, conn := range []*fakeConn{a, b, host, c} {
		if vs := views(t, tbl, conn); len(vs) != 0 {
			t.Fatalf("a refused request sent views: %v", vs)
		}
	}

	// Leaving is a change, for the host screen and for a player.
	tbl.Leave(host)
	wantView(t, tbl, a, `4 lobby {"code":"BCDF",`+two+`"canStart":true}`)
	wantView(t, tbl, b, `4 lobby {"code":"BCDF",`+two+`"canStart":false}`)
	// A player who drops keeps the seat for now, and the others see it. The
	// start button moves to the first player who is still there.
	tbl.Leave(a)
	wantView(t, tbl, b, `5 lobby {"code":"BCDF","players":[{"id":"p1","name":"Anna","connected":false},{"id":"p2","name":"Bob","connected":true}],"minPlayers":2,"maxPlayers":8,"canStart":true}`)
	if vs := views(t, tbl, a); len(vs) != 0 {
		t.Fatalf("a player who left received views: %v", vs)
	}
}

func TestGameViews(t *testing.T) {
	tbl := counterTable(t, &counter{}, Config{})
	conns := seat(t, tbl, 2)
	a, b := conns[0], conns[1]
	host := &fakeConn{}
	tbl.AttachHost(host)
	for _, c := range []*fakeConn{a, b, host} {
		views(t, tbl, c)
	}

	tbl.Start(host)
	wantView(t, tbl, a, `4 playing {"mine":0,"total":0}`)
	wantView(t, tbl, b, `4 playing {"mine":0,"total":0}`)
	wantView(t, tbl, host, `4 playing {"counts":{"p1":0,"p2":0},"total":0}`)

	// Each player gets their own view and nothing of anyone else's.
	tbl.Act(a, inc(3))
	wantView(t, tbl, a, `5 playing {"mine":3,"total":3}`)
	wantView(t, tbl, b, `5 playing {"mine":0,"total":3}`)
	wantView(t, tbl, host, `5 playing {"counts":{"p1":3,"p2":0},"total":3}`)

	// Two moves in a row: each view shows the game as it was at that
	// moment, although the game hands out a pointer to its own state.
	tbl.Act(b, inc(1))
	tbl.Act(b, inc(1))
	vs := views(t, tbl, b)
	if len(vs) != 2 {
		t.Fatalf("received %d views, want 2", len(vs))
	}
	if got := fmt.Sprintf("%d %s | %d %s", vs[0].Seq, vs[0].View, vs[1].Seq, vs[1].View); got != `6 {"mine":1,"total":4} | 7 {"mine":2,"total":5}` {
		t.Fatalf("views = %s", got)
	}
	expect(t, tbl, a)
	expect(t, tbl, b)
}

func TestActionErrors(t *testing.T) {
	tbl := counterTable(t, &counter{}, Config{})
	conns := seat(t, tbl, 2)
	a, b := conns[0], conns[1]
	host := &fakeConn{}
	tbl.AttachHost(host)

	tbl.Act(a, inc(1))
	expect(t, tbl, a, NotPlaying)

	tbl.Start(host)
	tbl.Act(host, inc(1))
	expect(t, tbl, host, NotPlayer)
	stranger := &fakeConn{}
	tbl.Act(stranger, inc(1))
	expect(t, tbl, stranger, NotPlayer)

	// The game's error goes to the player who made the move, and to no one
	// else.
	tbl.Act(a, Action{Type: "dance"})
	tbl.Act(a, Action{Type: "inc", Data: json.RawMessage(`"lots"`)})
	expect(t, tbl, a,
		NewRefusal("bad_action", `unknown action "dance"`),
		NewRefusal("bad_action", "data must be a number"))
	expect(t, tbl, b)
	expect(t, tbl, host)

	// A move without data is fine.
	views(t, tbl, a)
	tbl.Act(a, Action{Type: "inc"})
	if got := oneView(t, tbl, a); !strings.HasSuffix(got, `{"mine":1,"total":1}`) {
		t.Fatalf("view = %s", got)
	}
}

func TestStartError(t *testing.T) {
	games := 0
	g := &counter{startErr: errors.New("need a word list")}
	tbl := openTable(t, Config{NewGame: func() Game {
		games++
		fresh := *g
		return &fresh
	}})
	conns := seat(t, tbl, 2)
	views(t, tbl, conns[0])

	tbl.Start(conns[0])
	expect(t, tbl, conns[0], NewRefusal("start_failed", "need a word list"))
	expect(t, tbl, conns[1])
	on(t, tbl, func() {
		if tbl.State() != Lobby {
			t.Errorf("state = %v, want lobby", tbl.State())
		}
	})

	// The table is still a lobby: people can join and start again, with a
	// new game.
	c := &fakeConn{}
	tbl.Join(c, "C")
	expect(t, tbl, c, newJoined("p3", ""))
	g.startErr = nil
	tbl.Start(conns[0])
	if got := oneView(t, tbl, c); !strings.Contains(got, `playing {"mine":0`) {
		t.Fatalf("view = %s", got)
	}
	if games != 2 {
		t.Fatalf("%d games made, want 2", games)
	}
}

func TestGameEnds(t *testing.T) {
	tbl := counterTable(t, &counter{target: 3}, Config{})
	conns := seat(t, tbl, 2)
	tbl.Start(conns[0])
	tbl.Act(conns[0], inc(2))
	tbl.Act(conns[1], inc(1))
	waitDone(t, tbl)

	for _, c := range conns {
		expect(t, tbl, c, newEnded("B wins"))
		if !c.IsClosed() {
			t.Error("a connection was left open")
		}
	}
}

func TestGameEndsInStart(t *testing.T) {
	tbl := counterTable(t, &counter{endInStart: true}, Config{})
	conns := seat(t, tbl, 1)
	tbl.Start(conns[0])
	waitDone(t, tbl)
	expect(t, tbl, conns[0], newEnded("over before it began"))
}

func TestDisconnectedPlayerGetsNoViews(t *testing.T) {
	tbl := counterTable(t, &counter{}, Config{})
	conns := seat(t, tbl, 2)
	tbl.Start(conns[0])
	tbl.Leave(conns[1])
	views(t, tbl, conns[0])
	views(t, tbl, conns[1])

	tbl.Act(conns[0], inc(1))
	wantView(t, tbl, conns[0], `5 playing {"mine":1,"total":1}`)
	if vs := views(t, tbl, conns[1]); len(vs) != 0 {
		t.Fatalf("a disconnected player received views: %v", vs)
	}
	tbl.Act(conns[1], inc(1))
	expect(t, tbl, conns[1], NotPlayer)
}

func TestViewThatCannotBeEncoded(t *testing.T) {
	var log bytes.Buffer
	tbl := counterTable(t, &counter{brokenView: "p2"}, Config{
		Logger: slog.New(slog.NewTextHandler(&log, nil)),
	})
	conns := seat(t, tbl, 2)
	views(t, tbl, conns[0])
	views(t, tbl, conns[1])

	tbl.Start(conns[0])
	wantView(t, tbl, conns[0], `3 playing {"mine":0,"total":0}`)
	if vs := views(t, tbl, conns[1]); len(vs) != 0 {
		t.Fatalf("received %v, want nothing", vs)
	}
	if !strings.Contains(log.String(), "view cannot be encoded") || !strings.Contains(log.String(), "table=BCDF") {
		t.Fatalf("log = %q", log.String())
	}
}

func TestTableWithoutGame(t *testing.T) {
	tbl := openTable(t, Config{})
	conns := seat(t, tbl, 1)
	host := &fakeConn{}
	tbl.AttachHost(host)
	tbl.Start(host)
	views(t, tbl, conns[0])
	views(t, tbl, host)

	tbl.Act(conns[0], inc(1))
	expect(t, tbl, conns[0], NewRefusal("bad_action", "this table has no game"))
	tbl.Act(conns[0], inc(1))
	wantView(t, tbl, conns[0], `5 playing null`)
	if vs := views(t, tbl, host); len(vs) != 2 || string(vs[1].View) != "null" {
		t.Fatalf("host views = %v, want two null views", vs)
	}
	on(t, tbl, func() { tbl.game.Timer(tbl, "x") })
}
