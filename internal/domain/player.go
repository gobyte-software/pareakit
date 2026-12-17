package domain

import (
	"crypto/rand"
	"encoding/base64"
	"strings"
)

// Player is one seat at a table.
type Player struct {
	id    string
	name  string
	token string // lets the player's client take the seat again
	conn  Conn   // nil while the player is disconnected

	// drops counts the times the connection was lost, so a grace period
	// that runs out can tell whether it is still the latest one.
	drops     int
	stopGrace func() bool // stops the running grace period, if any
}

// ID returns the player's id, unique at the table.
func (p *Player) ID() string { return p.id }

// Name returns the name the player joined with.
func (p *Player) Name() string { return p.name }

// Connected reports whether the player has a live connection.
func (p *Player) Connected() bool { return p.conn != nil }

// newToken returns a reconnect token for a seat at the table with this
// code: the code, so the server finds the table, and 128 random bits.
func newToken(code string) string {
	var b [16]byte
	rand.Read(b[:]) // never fails
	return code + "." + base64.RawURLEncoding.EncodeToString(b[:])
}

// TokenCode returns the join code a reconnect token starts with. The result
// is whatever stands before the first dot, so it may not be a valid code.
func TokenCode(token string) string {
	code, _, _ := strings.Cut(token, ".")
	return code
}
