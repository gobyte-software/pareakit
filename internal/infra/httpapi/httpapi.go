// Package httpapi is the HTTP side of the server that is not a WebSocket:
// the request that opens a table.
package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/gobyte-software/pareakit/internal/app"
)

// Opener is what the handler needs from the application: a new table.
type Opener interface {
	Open() (*app.Room, error)
}

// Limiter says whether a client may open another table now, and if not, how
// long it should wait.
type Limiter interface {
	Allow(client string) (bool, time.Duration)
}

// CreateHandler returns the handler that opens a table. It answers a POST
// with status 201 and the join code as JSON: {"code":"BCDF"}. A client over
// the limit gets 429 with a Retry-After header; when no table is free the
// answer is 503. clientKey says which client a request comes from.
func CreateHandler(tables Opener, limit Limiter, clientKey func(*http.Request) string, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "use POST to open a table", http.StatusMethodNotAllowed)
			return
		}
		if ok, wait := limit.Allow(clientKey(r)); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter(wait)))
			http.Error(w, "too many tables, try again later", http.StatusTooManyRequests)
			return
		}
		room, err := tables.Open()
		if err != nil {
			if errors.Is(err, app.ErrTooManyTables) || errors.Is(err, app.ErrServerClosed) {
				http.Error(w, "no table is free right now", http.StatusServiceUnavailable)
				return
			}
			logger.Error("pareakit: cannot open a table", "err", err)
			http.Error(w, "cannot open a table", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(struct {
			Code string `json:"code"`
		}{room.Code()})
	})
}

// RemoteHost returns the address a request came from, without the port.
func RemoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// retryAfter formats a wait for the Retry-After header: whole seconds,
// rounded up, at least 1.
func retryAfter(d time.Duration) int {
	return max(1, int(math.Ceil(d.Seconds())))
}
