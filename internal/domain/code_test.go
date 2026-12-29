package domain

import (
	"bytes"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
)

func TestCodeSpace(t *testing.T) {
	tests := []struct{ length, want int }{
		{0, 1},
		{1, 24},
		{4, 331776},
		{6, 191102976},
		{100, math.MaxInt}, // more than an int holds
	}
	for _, tt := range tests {
		if got := CodeSpace(tt.length); got != tt.want {
			t.Errorf("CodeSpace(%d) = %d, want %d", tt.length, got, tt.want)
		}
	}
}

func TestClampCodeLength(t *testing.T) {
	tests := []struct{ in, want int }{
		{-1, DefaultCodeLength},
		{0, DefaultCodeLength},
		{1, MinCodeLength},
		{MinCodeLength, MinCodeLength},
		{6, 6},
		{MaxCodeLength, MaxCodeLength},
		{MaxCodeLength + 1, MaxCodeLength},
	}
	for _, tt := range tests {
		if got := ClampCodeLength(tt.in); got != tt.want {
			t.Errorf("ClampCodeLength(%d) = %d, want %d", tt.in, got, tt.want)
		}
	}
}

func TestRandomCodeShape(t *testing.T) {
	for _, length := range []int{MinCodeLength, 6, MaxCodeLength} {
		for range 300 {
			code, err := RandomCode(length)
			if err != nil {
				t.Fatal(err)
			}
			if len(code) != length {
				t.Fatalf("code %q has length %d, want %d", code, len(code), length)
			}
			for _, c := range code {
				if !strings.ContainsRune(CodeAlphabet, c) {
					t.Fatalf("code %q contains %q, not in the alphabet", code, c)
				}
			}
		}
	}
}

func TestNewCodeMapsBytesToAlphabet(t *testing.T) {
	code, err := NewCode(bytes.NewReader([]byte{0, 1, 18, 19}), 4)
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
	code, err := NewCode(bytes.NewReader([]byte{240, 255, 0, 250, 1, 2, 3, 9}), 4)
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
		code, err := NewCode(r, 4)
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
	if _, err := NewCode(bytes.NewReader([]byte{1, 2}), 4); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("err = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestNormalizeCode(t *testing.T) {
	tests := []struct {
		in     string
		length int
		want   string
		ok     bool
	}{
		{"bcdfgh", 6, "BCDFGH", true},
		{"BCDF", 6, "", false},
		{"BCDFGH", 4, "", false},
		{"BCDF", 4, "BCDF", true},
		{"bcdf", 4, "BCDF", true},
		{"  bCdF\n", 4, "BCDF", true},
		{"", 4, "", false},
		{"BCD", 4, "", false},
		{"BCDFG", 4, "", false},
		{"BCDA", 4, "", false}, // vowel
		{"BCDL", 4, "", false}, // L is left out
		{"BC1F", 4, "", false}, // 1 looks like I
		{"BC0F", 4, "", false},
		{"BC5F", 4, "", false}, // 5 looks like S
		{"b3c9", 4, "B3C9", true},
		{"4679", 4, "4679", true},
		{"BΓDF", 4, "", false},
	}
	for _, tt := range tests {
		got, ok := NormalizeCode(tt.in, tt.length)
		if got != tt.want || ok != tt.ok {
			t.Errorf("NormalizeCode(%q, %d) = %q, %v, want %q, %v", tt.in, tt.length, got, ok, tt.want, tt.ok)
		}
	}
}
