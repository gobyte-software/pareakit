# Changelog

All notable changes to pareakit are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.2.1] - 2026-12-29

No change to the code.

### Fixed

- The changelog listed the changes of v0.2.0 as unreleased, and the README said nothing had been released.

## [0.2.0] - 2026-12-29

### Changed

- **Names are limited to letters, digits, spaces, emoji and `-`, `_`, `.`,** in any script. A name with anything else, such as `<`, `>`, `&`, a quote, a backslash or a semicolon, is refused with `bad_name`. This is a breaking change for names with an apostrophe or other punctuation.
- The message of `bad_name` says which characters a name may have. The error code is the same.

### Added

- **`Config.CodeLength`** sets the number of characters in a join code, from 4 to 12. The default is still 4.

## [0.1.0] - 2026-12-27

### Added

- **Tables with join codes.** A code is 4 letters and digits from `BCDFGHJKMNPQRSTVWXZ34679`, never one that an open table already uses. A table closes after 30 minutes without a message.
- **The `Game` interface.** A game implements `Start`, `Action`, `Timer`, `PlayerView` and `HostView`. The table calls them from one goroutine, so a game needs no locks.
- **A view per player.** After every action and timer the table asks the game for each client's view and sends exactly that. A game never broadcasts, so hidden information cannot leak through a forgotten filter.
- **Host screen and players, or players only.** With a host screen, it starts the game. Without one, the first connected player does.
- **Timers for phases.** `Table.SetTimer` and `Table.CancelTimer`; timers stop when the game ends.
- **Reconnecting to the same seat.** `joined` carries a token and `resume` takes the seat back. A seat in the lobby is held for 60 seconds; once the game runs it is held until the game ends.
- **WebSocket transport** over `github.com/coder/websocket`, the only dependency, with JSON messages and pings.
- **`Server.CreateHandler`**, the HTTP handler that opens a table and answers with its code.
- **Limits, all configurable in `Config`:** message size, messages per second, tables per minute per client, open tables, seats per table, name length, send queue, write timeout and allowed origins.
- **A client on a slow connection skips old views** instead of being disconnected: when its send queue is full, a newer view replaces the oldest one waiting.
- **Join codes cannot be found by trying them all:** a client that asks for tables that do not exist is refused for a while (`WrongCodesPerMinute`), and one client may hold only so many connections (`MaxConnsPerClient`).
- **A game that panics closes only its own table.** The server and the other tables keep running.
- **Names with control characters,** or with characters that reorder the text around them, are refused.
- **Logging** with `log/slog`.
- **`examples/oddoneout`**, a complete game with a host screen and a players' page.
- **`client/pareakit.js`**, a browser client with no dependencies that reconnects on its own, and `client.Handler` to serve it from Go.

### Not in this release

- More than one server process, and tables that survive a restart.
- Diffs instead of whole views.
- Spectators, matchmaking and accounts.
- Metrics.
