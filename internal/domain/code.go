// Package domain is the model of a table: its join code, its seats, the
// rules for sitting down, starting, leaving and coming back, and what each
// client is told. It knows nothing of goroutines, WebSockets or HTTP.
//
// Nothing here is safe for concurrent use. Whoever owns a Table calls it
// from one goroutine at a time; package app does that.
package domain

import (
	"crypto/rand"
	"io"
	"strings"
)

const (
	// CodeAlphabet is the characters of a join code: 19 letters and 5
	// digits. It has no vowels, so codes never spell words, and nothing
	// that looks like something else on a screen across the room: no L,
	// 0 or 1 (I and O), and no 2, 5 or 8 (Z, S and B).
	CodeAlphabet = "BCDFGHJKMNPQRSTVWXZ34679"

	// CodeLength is the number of characters in a join code, which gives
	// 24^4 = 331,776 possible codes.
	CodeLength = 4

	// CodeSpace is the number of distinct codes.
	CodeSpace = 24 * 24 * 24 * 24
)

// NewCode reads random bytes from r and returns a join code. Every code is
// equally likely: bytes that would bias the choice are discarded.
func NewCode(r io.Reader) (string, error) {
	// The largest multiple of len(CodeAlphabet) that fits in a byte.
	const limit = 256 - 256%len(CodeAlphabet)

	code := make([]byte, 0, CodeLength)
	buf := make([]byte, CodeLength)
	for len(code) < CodeLength {
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		for _, b := range buf {
			if int(b) >= limit {
				continue
			}
			code = append(code, CodeAlphabet[int(b)%len(CodeAlphabet)])
			if len(code) == CodeLength {
				break
			}
		}
	}
	return string(code), nil
}

// RandomCode returns a join code from crypto/rand.
func RandomCode() (string, error) {
	return NewCode(rand.Reader)
}

// NormalizeCode turns what a player typed into a join code. It trims spaces
// and upper-cases, and reports false if the result cannot be a code.
func NormalizeCode(s string) (string, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) != CodeLength {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(CodeAlphabet, s[i]) < 0 {
			return "", false
		}
	}
	return s, true
}
