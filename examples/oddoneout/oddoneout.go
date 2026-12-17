// Package oddoneout is the example game for pareakit: everyone at the table
// is shown the same secret word, except one player, the odd one out. The
// players talk about the word without saying it, then vote for whoever they
// think is bluffing. The table wins if the odd one out gets the most votes.
//
// It shows the three things pareakit is for: a view per player that hides
// what the others see, phases that end on a timer or when everyone is done,
// and a shared screen that must not give the secret away.
package oddoneout

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"time"

	"github.com/gobyte-software/pareakit"
)

// The phases of a game, as they appear in a view.
const (
	PhaseDiscuss = "discuss"
	PhaseVote    = "vote"
)

// Options says how a game is played. Only Words is required.
type Options struct {
	// Words is the list the secret word is picked from.
	Words []string

	// DiscussTime is how long the players may talk before the vote. The
	// vote starts sooner if every connected player says they are ready.
	// The default is 2 minutes.
	DiscussTime time.Duration

	// VoteTime is how long the vote lasts. It ends sooner if every
	// connected player has voted. The default is 30 seconds.
	VoteTime time.Duration
}

// New returns a game that picks its secret word from words.
func New(words []string) pareakit.Game {
	return NewWithOptions(Options{Words: words})
}

// NewWithOptions returns a game played as opts says.
func NewWithOptions(opts Options) pareakit.Game {
	if opts.DiscussTime <= 0 {
		opts.DiscussTime = 2 * time.Minute
	}
	if opts.VoteTime <= 0 {
		opts.VoteTime = 30 * time.Second
	}
	return &game{opts: opts}
}

type game struct {
	opts Options

	players  []*pareakit.Player // everyone seated when the game started
	word     string
	oddOne   *pareakit.Player
	phase    string
	deadline time.Time         // when the phase ends
	ready    map[string]bool   // player id → ready to vote
	votes    map[string]string // voter's id → id of the player they suspect
}

func (g *game) Start(t *pareakit.Table) error {
	if len(g.opts.Words) == 0 {
		return errors.New("the game has no words to pick from")
	}
	g.players = t.Players()
	if len(g.players) < 3 {
		return errors.New("odd one out needs at least 3 players")
	}
	g.word = g.opts.Words[rand.IntN(len(g.opts.Words))]
	g.oddOne = g.players[rand.IntN(len(g.players))]
	g.ready = make(map[string]bool)
	g.votes = make(map[string]string)
	g.begin(t, PhaseDiscuss, g.opts.DiscussTime)
	return nil
}

// begin enters a phase that lasts at most d.
func (g *game) begin(t *pareakit.Table, phase string, d time.Duration) {
	g.phase = phase
	g.deadline = time.Now().Add(d)
	t.SetTimer(phase, d)
}

func (g *game) Action(t *pareakit.Table, p *pareakit.Player, a pareakit.Action) error {
	switch a.Type {
	case "ready":
		if g.phase != PhaseDiscuss {
			return errors.New("the vote has already started")
		}
		g.ready[p.ID()] = true
		if g.everyone(func(id string) bool { return g.ready[id] }) {
			t.CancelTimer(PhaseDiscuss)
			g.begin(t, PhaseVote, g.opts.VoteTime)
		}
		return nil

	case "vote":
		if g.phase != PhaseVote {
			return errors.New("the vote has not started yet")
		}
		var suspect string
		if err := json.Unmarshal(a.Data, &suspect); err != nil {
			return errors.New("vote with the id of a player")
		}
		switch {
		case g.votes[p.ID()] != "":
			return errors.New("you have already voted")
		case suspect == p.ID():
			return errors.New("you cannot vote for yourself")
		case g.player(suspect) == nil:
			return errors.New("there is no such player")
		}
		g.votes[p.ID()] = suspect
		if g.everyone(func(id string) bool { return g.votes[id] != "" }) {
			t.CancelTimer(PhaseVote)
			g.finish(t)
		}
		return nil
	}
	return fmt.Errorf("unknown action %q", a.Type)
}

func (g *game) Timer(t *pareakit.Table, name string) {
	switch name {
	case PhaseDiscuss:
		g.begin(t, PhaseVote, g.opts.VoteTime)
	case PhaseVote:
		g.finish(t)
	}
}

// everyone reports whether done holds for every player who is connected.
// A player who is away does not hold the others up; the timer covers them.
func (g *game) everyone(done func(id string) bool) bool {
	for _, p := range g.players {
		if p.Connected() && !done(p.ID()) {
			return false
		}
	}
	return true
}

func (g *game) player(id string) *pareakit.Player {
	for _, p := range g.players {
		if p.ID() == id {
			return p
		}
	}
	return nil
}

// Result is what every client receives when the game ends.
type Result struct {
	Word   string `json:"word"`
	OddOne string `json:"oddOne"` // the odd one's player id
	// Caught says who won: true if the odd one out got more votes than anyone
	// else, false if they got away.
	Caught  bool           `json:"caught"`
	Players []ResultPlayer `json:"players"`
}

// ResultPlayer is one player's part in the result.
type ResultPlayer struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Votes    int    `json:"votes"`              // votes this player received
	VotedFor string `json:"votedFor,omitempty"` // id of the player they suspected
}

// finish counts the votes and ends the game.
func (g *game) finish(t *pareakit.Table) {
	received := make(map[string]int)
	for _, suspect := range g.votes {
		received[suspect]++
	}
	res := Result{Word: g.word, OddOne: g.oddOne.ID(), Caught: received[g.oddOne.ID()] > 0}
	for _, p := range g.players {
		// A tie for the most votes is not enough to catch the odd one out.
		if p != g.oddOne && received[p.ID()] >= received[g.oddOne.ID()] {
			res.Caught = false
		}
		res.Players = append(res.Players, ResultPlayer{
			ID:       p.ID(),
			Name:     p.Name(),
			Votes:    received[p.ID()],
			VotedFor: g.votes[p.ID()],
		})
	}
	t.End(res)
}

// View is what a client is shown during the game. The shared screen gets
// the same view as a player, without the fields that are about one player.
type View struct {
	Phase string `json:"phase"`
	// SecondsLeft is the time left in the phase when the view was made.
	// Clients count down from it themselves.
	SecondsLeft int    `json:"secondsLeft"`
	Players     []Seat `json:"players"`

	// The rest is for one player only.

	You string `json:"you,omitempty"` // this player's id
	// OddOne tells this player that they are the odd one out. Word is then
	// empty: the server never sends the word to the odd one out.
	OddOne   bool   `json:"oddOne,omitempty"`
	Word     string `json:"word,omitempty"`
	VotedFor string `json:"votedFor,omitempty"` // id of the player they voted for
}

// Seat is what everyone may know about a player during the game.
type Seat struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
	// Done says the player is ready to vote, or has voted, depending on the
	// phase. Whom they voted for stays hidden until the end.
	Done bool `json:"done"`
}

// common returns the part of the view that everyone gets.
func (g *game) common() View {
	v := View{
		Phase:       g.phase,
		SecondsLeft: max(0, int(math.Ceil(time.Until(g.deadline).Seconds()))),
	}
	for _, p := range g.players {
		done := g.ready[p.ID()]
		if g.phase == PhaseVote {
			done = g.votes[p.ID()] != ""
		}
		v.Players = append(v.Players, Seat{ID: p.ID(), Name: p.Name(), Connected: p.Connected(), Done: done})
	}
	return v
}

func (g *game) PlayerView(p *pareakit.Player) any {
	v := g.common()
	v.You = p.ID()
	v.VotedFor = g.votes[p.ID()]
	if p == g.oddOne {
		v.OddOne = true
	} else {
		v.Word = g.word
	}
	return v
}

// HostView leaves the word out: the odd one out is looking at the shared
// screen too.
func (g *game) HostView() any {
	return g.common()
}
