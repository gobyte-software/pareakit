package domain

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestCodeSpace(t *testing.T) {
	want := 1
	for range CodeLength {
		want *= len(CodeAlphabet)
	}
	if CodeSpace != want {
		t.Fatalf("CodeSpace = %d, want %d", CodeSpace, want)
	}
	if CodeSpace != 331776 {
		t.Fatalf("CodeSpace = %d, want 331776", CodeSpace)
	}
}

func TestRandomCodeShape(t *testing.T) {
	for range 1000 {
		code, err := RandomCode()
		if err != nil {
			t.Fatal(err)
		}
		if len(code) != CodeLength {
			t.Fatalf("code %q has length %d, want %d", code, len(code), CodeLength)
		}
		for _, c := range code {
			if !strings.ContainsRune(CodeAlphabet, c) {
				t.Fatalf("code %q contains %q, not in the alphabet", code, c)
			}
		}
	}
}

func TestNewCodeMapsBytesToAlphabet(t *testing.T) {
	code, err := NewCode(bytes.NewReader([]byte{0, 1, 18, 19}))
	if err != nil {
		t.Fatal(err)
	}
	if want := "BCZ3"; code != want {
		t.Fatalf("code = %q, want %q", code, want)
	}
}

// Bytes from 240 up would make the first characters of the alphabet more
// likely, so they must be skipped, not wrapped around.
func TestNewCodeDiscardsBiasedBytes(t *testing.T) {
	code, err := NewCode(bytes.NewReader([]byte{240, 255, 0, 250, 1, 2, 3, 9}))
	if err != nil {
		t.Fatal(err)
	}
	if want := "BCDF"; code != want {
		t.Fatalf("code = %q, want %q", code, want)
	}
}

func TestNewCodeUsesEveryLetter(t *testing.T) {
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	r := bytes.NewReader(all)
	counts := make(map[rune]int)
	for {
		code, err := NewCode(r)
		if err != nil {
			break
		}
		for _, c := range code {
			counts[c]++
		}
	}
	// 240 usable bytes make 60 whole codes, 240 characters: every one of
	// the 24 exactly 10 times.
	for _, c := range CodeAlphabet {
		if n := counts[c]; n != 10 {
			t.Errorf("character %q appeared %d times, want 10", c, n)
		}
	}
}

func TestNewCodeReaderError(t *testing.T) {
	if _, err := NewCode(bytes.NewReader([]byte{1, 2})); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("err = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestNormalizeCode(t *testing.T) {
	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{"BCDF", "BCDF", true},
		{"bcdf", "BCDF", true},
		{"  bCdF\n", "BCDF", true},
		{"", "", false},
		{"BCD", "", false},
		{"BCDFG", "", false},
		{"BCDA", "", false}, // vowel
		{"BCDL", "", false}, // L is left out
		{"BC1F", "", false}, // 1 looks like I
		{"BC0F", "", false},
		{"BC5F", "", false}, // 5 looks like S
		{"b3c9", "B3C9", true},
		{"4679", "4679", true},
		{"BΓDF", "", false},
	}
	for _, tt := range tests {
		got, ok := NormalizeCode(tt.in)
		if got != tt.want || ok != tt.ok {
			t.Errorf("NormalizeCode(%q) = %q, %v, want %q, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}
