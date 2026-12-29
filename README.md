# pareakit

pareakit: the party game kit for Go. Parea is Greek for a group of friends hanging out.

It gives a party game what a pub/sub server does not: rooms with a join code, game state on the server, and a different view for every player. It is a library, not a server: it plugs into any `http.Handler`, runs in one process and keeps everything in memory.

> **Status: early.** The latest release is v0.2.1; the [changelog](CHANGELOG.md) says what each one changed. Until v1.0 a minor version, such as v0.3.0, may change the API. It has not been played on real phones yet.

## Install

```sh
go get github.com/gobyte-software/pareakit
```

## Quick start

```go
srv := pareakit.NewServer(pareakit.Config{
    MinPlayers: 3,
    MaxPlayers: 10,
    NewGame:    func() pareakit.Game { return oddoneout.New(words) },
})
defer srv.Close()

http.Handle("GET /ws", srv)                      // WebSocket for the host screen and the players
http.Handle("POST /tables", srv.CreateHandler()) // opens a table, answers {"code":"BCDF"}
```

A game implements one interface. The table calls every method from a single goroutine, so a game needs no locks.

```go
type Game interface {
    Start(t *Table) error                       // the host pressed start
    Action(t *Table, p *Player, a Action) error // a player's move; the error goes to that player only
    Timer(t *Table, name string)                // a timer the game set ran out
    PlayerView(p *Player) any                   // what this player may see
    HostView() any                              // what the shared screen shows
}
```

A game never broadcasts. After every move the table asks the game for each player's view and sends exactly that, so hidden information cannot leak through a forgotten filter.

## Example: Odd One Out

`examples/oddoneout` is a complete game: everyone is shown the same secret word except one player, the odd one out. The players talk about the word without saying it, then vote for whoever they think is bluffing.

```sh
go run ./examples/oddoneout/cmd/oddoneout
```

![The shared screen during a game, next to a phone that shows the secret word and the phone of the odd one out, which does not](docs/images/oddoneout.png)

Open `http://localhost:8080` on the screen everyone can see. It opens a table and shows the code. Each player then opens `/play` on their phone, on the same network, at the address the screen shows. The game needs at least 3 players.

The game is about 250 lines in `examples/oddoneout/oddoneout.go` and uses every part of the library: a view per player that hides the word from the odd one out, a host view that hides it from everyone, and two phases that end on a timer or as soon as everyone is done.

## JavaScript client

`client/pareakit.js` is a small ES module with no dependencies. It speaks the protocol below, keeps the seat's token in `localStorage`, and reconnects to the same seat when the connection drops or the page reloads.

```js
import { createTable, host, join, savedSeat } from "/pareakit.js";

const seat = join({
  code: "BCDF",
  name: "Anna",
  onView:  (view, state) => render(view, state), // state is "lobby" or "playing"
  onError: (code, message) => show(message),
  onEnded: (result) => showResult(result),
});

seat.start();              // the host screen, or the first player
seat.action("vote", "p2"); // a move; what it means is up to the game
```

- `createTable()` opens a table and returns its code.
- `host({ code, ... })` connects the shared screen, with the same callbacks as `join`.
- `savedSeat()` returns the seat this browser last sat in, so a page can call `join({ token })` after a reload.

A Go program serves the file without copying it:

```go
import "github.com/gobyte-software/pareakit/client"

http.Handle("GET /pareakit.js", client.Handler())
```

## Phases and timers

A game moves through its phases with timers. It sets one when a phase begins, and the table calls `Timer` with the same name when it runs out:

```go
func (g *Quiz) Start(t *pareakit.Table) error {
    g.phase = "answer"
    t.SetTimer("answer", 30*time.Second)
    return nil
}

func (g *Quiz) Timer(t *pareakit.Table, name string) {
    if name == "answer" {
        g.phase = "reveal"
        t.SetTimer("reveal", 5*time.Second)
    }
}
```

- `t.SetTimer(name, d)` on a timer that is already running starts it again with the new duration.
- `t.CancelTimer(name)` stops it, for a phase that ends early because everyone has answered.
- `Timer` runs on the table goroutine like every other method of the game, and every client gets a fresh view afterwards.
- All timers stop when the game ends.

## Configuration

Only `NewGame` is required. Every other field of `Config` has a default, used when the field is zero, so you set only what your game needs to change.

### Tables

| Field | Default | What it does |
|---|---|---|
| `NewGame` | required | Makes the game for a table, once, when play starts. |
| `MinPlayers` | 1 | Players a table needs before it can start. |
| `MaxPlayers` | 16 | Seats at a table. A join beyond that gets the error `table_full`. |
| `CodeLength` | 4 | Characters in a join code, from 4 to 12. Each one more multiplies the number of codes by 24: 6 characters is 191 million codes. A value outside the range is replaced by the nearest limit. |
| `MaxNameLength` | 24 | Longest player name, in characters. A longer one gets `bad_name`, and so does a name with a character that is not allowed: see [Names](#names). |
| `ReconnectGrace` | 60 seconds | How long a seat in the lobby is held for a player who lost their connection. |
| `IdleTimeout` | 30 minutes | A table with no message for this long closes. |

### Limits

| Field | Default | What happens over the limit |
|---|---|---|
| `MaxTables` | 10,000 | `CreateHandler` answers `503`. |
| `TablesPerMinute` | 10 per client | `CreateHandler` answers `429` with a `Retry-After` header. |
| `WrongCodesPerMinute` | 10 per client | A client that asks for tables that do not exist gets `rate_limited` for every code, right or wrong, until it has waited. This is what keeps join codes from being guessed. |
| `MaxConnsPerClient` | 64 | One more WebSocket from the same client is refused with `429`. |
| `MaxMessageBytes` | 4096 | The client is disconnected. |
| `MessagesPerSecond` | 20 per client | The message is dropped and answered with the error `rate_limited`. |
| `SendQueueSize` | 64 messages | A client this far behind skips old views: the newest one replaces them. If that is not enough, it is disconnected. |
| `WriteTimeout` | 10 seconds | A client that takes longer to accept a write, or to answer a ping, is disconnected. |
| `PingInterval` | 25 seconds | Time between pings, which notice a phone that vanished. |

### Who may connect

| Field | Default | What it does |
|---|---|---|
| `OriginPatterns` | the server's own host | Other hosts whose pages may open the WebSocket, such as `games.example.com` or `*.example.com`. Any other origin gets `403`. |
| `ClientKey` | the remote address, without the port | Says which client a request comes from, for `TablesPerMinute`, `WrongCodesPerMinute` and `MaxConnsPerClient`. |
| `Logger` | `slog.Default()` | Where the server logs. |

Two things to know before you deploy:

- **Behind a reverse proxy, set `ClientKey`.** Every request then arrives from the proxy's address, so the default would count all your players as one client. Return the client address from the header your proxy sets:

  ```go
  ClientKey: func(r *http.Request) string { return r.Header.Get("X-Real-IP") },
  ```

- **`CreateHandler` does not check who is asking.** It limits how fast one client opens tables, not who may open them. If not everyone may, put your own check in front of it.

- **Serve it over HTTPS.** The library speaks plain HTTP and leaves TLS to your server or proxy. Without it, anyone on the same network can read a join code or a seat's token.

- **A game that panics closes its own table.** The panic is logged with its stack, the players at that table get `table_closed`, and every other table plays on.

The defaults are also exported as constants (`pareakit.DefaultMaxPlayers`, `pareakit.DefaultTablesPerMinute` and so on).

## Join codes

A code is 4 characters from `BCDFGHJKMNPQRSTVWXZ34679`, such as `K7TQ`; `Config.CodeLength` makes it longer, up to 12. There are no vowels, so codes never spell a word, and nothing that looks like something else on a screen across the room: no `L`, `0` or `1`, and no `2`, `5` or `8`, which look like `Z`, `S` and `B`. With 4 characters that is 331,776 codes. If you change the length, change what your join page accepts too: the example's code field has `maxlength="4"`. A new table never gets the code of a table that is still open, and players may type the code in lower case.

## Names

A name is 1 to `MaxNameLength` characters: letters and digits of any script, spaces, emoji, and `-`, `_` and `.`. So `Στέφανος`, `José`, `李雷`, `Anna-Maria` and `Anna 👍` are names, and no two players at a table have the same one, ignoring case.

Anything else gets `bad_name`. That leaves out every character that means something to HTML, JavaScript, SQL or a shell, such as `<`, `>`, `&`, `"`, `'`, `` ` ``, `\`, `/`, `;` and `=`, so a name cannot carry markup or break out of a quoted string. It also leaves out control characters, invisible characters and the ones that reorder text. The price is that `O'Brien` has to join as `OBrien`.

This is a second line of defence, not the first. Still put names into a page as text (`textContent`, not `innerHTML`) and into a database with query parameters, as you would any text a stranger typed. Text your game takes in its own actions is not checked by pareakit at all.

## Reconnecting

A phone that locks loses its connection. The answer to `join` carries a token for the seat; the client keeps it, in `localStorage` for example, and sends it in a `resume` on a new connection to sit in the same seat again.

- **In the lobby** the seat is held for `ReconnectGrace`, 60 seconds by default, and then given up. The token stops working and the name is free again.
- **Once the game runs** the seat is held until the game ends, however long the player is away, because the game counts on it. The game sees the player as not connected (`Player.Connected`) and carries on.
- Everyone else is told: the lobby view marks the player as `"connected": false`, and during the game every client gets a fresh view.
- If the old connection still looks alive when the `resume` arrives, as happens when a phone changes network, the new connection takes the seat and the old one is closed.
- While the first player is away, the start button passes to the next player who is connected.

The host screen has no token. It reconnects by sending `host` again.

## Protocol

Every message is a JSON object with a `t` field that says what it is.

| Direction | `t` | Fields | When |
|---|---|---|---|
| client → server | `join` | `code`, `name` | a player sits down |
| client → server | `resume` | `token` | a player takes their seat again on a new connection |
| client → server | `host` | `code` | the shared screen connects |
| client → server | `start` | none | the host, or the first player if there is no host screen, starts the game |
| client → server | `action` | `type`, `data` | a player's move |
| server → client | `joined` | `playerId`, `token` | answer to `join` and to `resume` |
| server → client | `view` | `seq`, `state`, `view` | after every change |
| server → client | `error` | `code`, `message` | the request did not happen |
| server → client | `ended` | `result` | the game is over; the connection then closes |

`seq` grows with every view, so a client can ignore one that arrives late. `state` is `lobby` or `playing`. In the lobby the view comes from the table: the code, the players and whether each is connected, the limits and `canStart`. Once the game starts, the view is whatever the game returns for that client.

Error codes: `no_table`, `bad_token`, `table_full`, `table_closed`, `bad_name`, `name_taken`, `already_joined`, `already_started`, `host_taken`, `not_joined`, `not_allowed`, `not_enough_players`, `start_failed`, `bad_action`, `bad_message`, `rate_limited`.

## How the code is laid out

The package `pareakit` is the whole public API: `Server`, `Config`, `Game`, `Table`, `Player`, `Action` and `State`. The work is done in internal packages, one for each layer, and each layer only knows the ones below it.

| Layer | Package | What it holds |
|---|---|---|
| Public API | `pareakit` | The types above. It wires the layers together and hands a game the public `Table` and `Player`. |
| Infrastructure | `internal/infra/ws` | The WebSocket transport: JSON messages in, the table's answers out, the send queue. |
| | `internal/infra/httpapi` | The HTTP handler that opens a table. |
| | `internal/infra/ratelimit` | Token buckets, for messages and for opening tables. |
| Application | `internal/app` | Runs tables: one goroutine each, the registry of open tables by code, and closing the idle ones. |
| Domain | `internal/domain` | The model: a table, its seats, join codes, and the rules for joining, starting, leaving and coming back. No goroutines, no network. |

The domain is plain, single-threaded code, so its rules are tested without sockets or sleeps. The application layer gives every table a goroutine and passes it one command at a time, which is why a game needs no locks.

## Development

```sh
go vet ./...
go test -race ./...
```

The tests include a load test, 100 tables of 10 players over real WebSockets, which takes a few seconds. `go test -short ./...` skips it.

## License

MIT
