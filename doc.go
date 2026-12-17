// Package pareakit is the party game kit for Go. Parea is Greek for a group
// of friends hanging out.
//
// It provides rooms with join codes, server-side game state and a separate
// view for every player, for games played on one shared screen with phones as
// controllers, or on phones alone.
//
// # Writing a game
//
// A game implements [Game]. The server makes one for every table, when play
// starts, and calls it from that table's own goroutine, so a game needs no
// locks:
//
//	type Game interface {
//		Start(t *Table) error
//		Action(t *Table, p *Player, a Action) error
//		Timer(t *Table, name string)
//		PlayerView(p *Player) any
//		HostView() any
//	}
//
// A game never sends anything itself. After every action and every timer the
// table asks the game for each player's view and sends exactly that, so a
// player only ever receives what PlayerView returns for them.
//
// # Serving it
//
// A [Server] is an http.Handler for the WebSocket that both players and host
// screens connect to. [Server.CreateHandler] returns the handler that opens
// a table and answers with its join code:
//
//	srv := pareakit.NewServer(pareakit.Config{
//		MinPlayers: 3,
//		NewGame:    func() pareakit.Game { return mygame.New() },
//	})
//	defer srv.Close()
//	http.Handle("GET /ws", srv)
//	http.Handle("POST /tables", srv.CreateHandler())
//
// Everything in [Config] except NewGame has a default.
//
// # How the code is laid out
//
// This package is the whole public API. The work is done in internal
// packages, one for each layer:
//
//   - internal/domain is the model: a table, its seats and its rules.
//   - internal/app runs tables: a goroutine each, found by join code.
//   - internal/infra holds the WebSocket transport, the HTTP handler that
//     opens tables, and rate limiting.
package pareakit
