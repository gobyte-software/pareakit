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
	"math"
	"strings"
)

const (
	// CodeAlphabet is the characters of a join code: 19 letters and 5
	// digits. It has no vowels, so codes never spell words, and nothing
	// that looks like something else on a screen across the room: no L,
	// 0 or 1 (I and O), and no 2, 5 or 8 (Z, S and B).
	CodeAlphabet = "BCDFGHJKMNPQRSTVWXZ34679"

	// DefaultCodeLength is the default number of characters in a join
	// code, which gives 24^4 = 331,776 possible codes.
	DefaultCodeLength = 4

	// MinCodeLength is the shortest join code. Fewer characters leave so
	// few codes that trying them all finds a table.
	MinCodeLength = 4

	// MaxCodeLength is the longest join code. A longer one is no longer
	// something to read off a screen and type on a phone.
	MaxCodeLength = 12
)

// ClampCodeLength returns the code length to use for n: the default when n
// is zero or negative, and otherwise n kept between MinCodeLength and
// MaxCodeLength.
func ClampCodeLength(n int) int {
	switch {
	case n <= 0:
		return DefaultCodeLength
	case n < MinCodeLength:
		return MinCodeLength
	case n > MaxCodeLength:
		return MaxCodeLength
	}
	return n
}

// CodeSpace returns the number of distinct codes of the given length, or
// the largest int if there are more than an int can hold.
func CodeSpace(length int) int {
	space := 1
	for range length {
		if space > math.MaxInt/len(CodeAlphabet) {
			return math.MaxInt
		}
		space *= len(CodeAlphabet)
	}
	return space
}

// NewCode reads random bytes from r and returns a join code of the given
// length. Every code is equally likely: bytes that would bias the choice
// are discarded.
func NewCode(r io.Reader, length int) (string, error) {
	// The largest multiple of len(CodeAlphabet) that fits in a byte.
	const limit = 256 - 256%len(CodeAlphabet)

	code := make([]byte, 0, length)
	buf := make([]byte, length)
	for len(code) < length {
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		for _, b := range buf {
			if int(b) >= limit {
				continue
			}
			code = append(code, CodeAlphabet[int(b)%len(CodeAlphabet)])
			if len(code) == length {
				break
			}
		}
	}
	return string(code), nil
}

// RandomCode returns a join code of the given length from crypto/rand.
func RandomCode(length int) (string, error) {
	return NewCode(rand.Reader, length)
}

// NormalizeCode turns what a player typed into a join code of the given
// length. It trims spaces and upper-cases, and reports false if the result
// cannot be a code.
func NormalizeCode(s string, length int) (string, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) != length {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(CodeAlphabet, s[i]) < 0 {
			return "", false
		}
	}
	return s, true
}
