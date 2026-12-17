package httpapi

import (
	"net/http"
	"testing"
	"time"
)

// The handler itself is tested from package pareakit, over a real server.

func TestRemoteHost(t *testing.T) {
	for addr, want := range map[string]string{
		"203.0.113.7:51234":  "203.0.113.7",
		"[2001:db8::1]:8080": "2001:db8::1",
		"no-port":            "no-port",
	} {
		if got := RemoteHost(&http.Request{RemoteAddr: addr}); got != want {
			t.Errorf("RemoteHost(%q) = %q, want %q", addr, got, want)
		}
	}
}

func TestRetryAfter(t *testing.T) {
	for d, want := range map[time.Duration]int{
		0:                       1,
		time.Millisecond:        1,
		time.Second:             1,
		1001 * time.Millisecond: 2,
		20 * time.Second:        20,
	} {
		if got := retryAfter(d); got != want {
			t.Errorf("retryAfter(%v) = %d, want %d", d, got, want)
		}
	}
}
