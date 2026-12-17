// Package ws is the WebSocket transport: it turns the JSON messages of
// clients into commands for their table, and writes the table's answers
// back.
package ws

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/gobyte-software/pareakit/internal/app"
	"github.com/gobyte-software/pareakit/internal/domain"
	"github.com/gobyte-software/pareakit/internal/infra/ratelimit"
)

// Rooms is what the transport needs from the application: the table for a
// code a player typed, or nil.
type Rooms interface {
	Find(typed string) *app.Room
}

// Config says how connections are served. Every field is required, except
// OriginPatterns.
type Config struct {
	MaxMessageBytes   int64         // a client that sends more is disconnected
	MessagesPerSecond int           // messages over the limit are refused
	SendQueueSize     int           // messages that may wait for one client
	WriteTimeout      time.Duration // for one write, or the answer to a ping
	PingInterval      time.Duration

	// MaxConnsPerClient is how many connections one client may have open.
	MaxConnsPerClient int
	// WrongCodesPerMinute is how many times a minute one client may ask
	// for a table that does not exist, before it is refused without a
	// look. It keeps join codes from being found by trying them all.
	WrongCodesPerMinute int
	// ClientKey says which client a request comes from.
	ClientKey func(*http.Request) string
	// Now is the clock for WrongCodesPerMinute.
	Now func() time.Time

	// OriginPatterns lists the hosts, besides the server's own, whose pages
	// may connect.
	OriginPatterns []string
	Logger         *slog.Logger
}

// Handler is the http.Handler that serves WebSocket clients.
type Handler struct {
	rooms  Rooms
	cfg    Config
	logger *slog.Logger

	wrongCodes *ratelimit.Clients

	mu        sync.Mutex
	conns     map[*Conn]struct{}
	perClient map[string]int // open connections by client
	closed    bool
}

// NewHandler returns a handler that connects clients to the tables in rooms.
func NewHandler(rooms Rooms, cfg Config) *Handler {
	return &Handler{
		rooms:      rooms,
		cfg:        cfg,
		logger:     cfg.Logger,
		wrongCodes: ratelimit.NewClients(cfg.WrongCodesPerMinute, cfg.Now),
		conns:      make(map[*Conn]struct{}),
		perClient:  make(map[string]int),
	}
}

// clientMsg is any message a client sends. T says which; the other fields
// are used by some types only.
type clientMsg struct {
	T     string          `json:"t"`
	Code  string          `json:"code"`  // join, host
	Name  string          `json:"name"`  // join
	Token string          `json:"token"` // resume
	Type  string          `json:"type"`  // action
	Data  json.RawMessage `json:"data"`  // action
}

// Conn is a WebSocket client. One goroutine reads from it and one writes;
// tables reach the writer through the queue. It is a domain.Conn.
type Conn struct {
	ws        *websocket.Conn
	logger    *slog.Logger
	timeout   time.Duration // for one write, or for the answer to a ping
	closing   chan struct{} // closed when the connection should finish and close
	closeOnce sync.Once
	cancel    context.CancelFunc // drops the connection at once
	client    string             // who is connected, for the limits per client

	mu      sync.Mutex
	queue   []queued      // messages waiting to be written, oldest first
	limit   int           // the most messages the queue holds
	dropped bool          // the client fell too far behind
	wake    chan struct{} // tells the writer the queue is not empty

	// room is where this client last asked to sit. Only the reading
	// goroutine uses it.
	room *app.Room
}

// queued is one encoded message. A view is marked, because a newer view
// makes it worthless.
type queued struct {
	data []byte
	view bool
}

// Send queues msg for the client. It never blocks.
//
// When the queue is full, the oldest view in it is thrown away if a newer
// one follows: a view is the whole of what the client may see, so the newer
// one replaces it, and a phone on a bad network gets fewer updates instead
// of none. A client that is behind even so is dropped.
func (c *Conn) Send(msg any) {
	data, err := json.Marshal(msg)
	if err != nil {
		c.logger.Error("pareakit: message cannot be encoded as JSON", "err", err)
		return
	}
	_, isView := msg.(domain.ViewMsg)

	c.mu.Lock()
	if c.dropped {
		c.mu.Unlock()
		return
	}
	if len(c.queue) >= c.limit && !c.skipOldView(isView) {
		c.dropped = true
		c.mu.Unlock()
		c.logger.Warn("pareakit: dropping a client that is too slow")
		c.cancel()
		return
	}
	c.queue = append(c.queue, queued{data, isView})
	c.mu.Unlock()

	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// skipOldView removes the oldest view from the queue, provided a newer view
// is queued behind it or is about to be. It reports whether it made room.
func (c *Conn) skipOldView(newerComing bool) bool {
	oldest, views := -1, 0
	for i, q := range c.queue {
		if q.view {
			if oldest < 0 {
				oldest = i
			}
			views++
		}
	}
	if oldest < 0 || (views < 2 && !newerComing) {
		return false
	}
	c.queue = slices.Delete(c.queue, oldest, oldest+1)
	return true
}

// next takes the oldest message off the queue.
func (c *Conn) next() ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.queue) == 0 {
		return nil, false
	}
	data := c.queue[0].data
	c.queue = c.queue[1:]
	return data, true
}

// Close ends the connection once the queued messages are written.
func (c *Conn) Close() {
	c.closeOnce.Do(func() { close(c.closing) })
}

// writeLoop writes the queue to the client and pings it now and then, so
// a phone that vanished is noticed.
func (c *Conn) writeLoop(ctx context.Context, pingEvery time.Duration) {
	defer c.cancel()
	ping := time.NewTicker(pingEvery)
	defer ping.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
			if !c.flush(ctx) {
				return
			}
		case <-ping.C:
			pingCtx, cancel := context.WithTimeout(ctx, c.timeout)
			err := c.ws.Ping(pingCtx)
			cancel()
			if err != nil {
				return
			}
		case <-c.closing:
			if c.flush(ctx) {
				c.ws.Close(websocket.StatusNormalClosure, "")
			}
			return
		}
	}
}

// flush writes everything in the queue. It reports false if a write failed.
func (c *Conn) flush(ctx context.Context) bool {
	for {
		data, ok := c.next()
		if !ok {
			return true
		}
		if !c.write(ctx, data) {
			return false
		}
	}
}

func (c *Conn) write(ctx context.Context, data []byte) bool {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	return c.ws.Write(ctx, websocket.MessageText, data) == nil
}

// ServeHTTP upgrades the request to a WebSocket and serves the client until
// it disconnects. Requests from other origins are refused unless
// Config.OriginPatterns allows them.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	client := h.cfg.ClientKey(r)
	if !h.admit(client) {
		http.Error(w, "too many connections", http.StatusTooManyRequests)
		return
	}
	defer h.release(client)

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: h.cfg.OriginPatterns,
	})
	if err != nil {
		// Accept has already answered the request.
		h.logger.Debug("pareakit: websocket refused", "remote", r.RemoteAddr, "err", err)
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(h.cfg.MaxMessageBytes)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	c := &Conn{
		ws:      ws,
		logger:  h.logger,
		timeout: h.cfg.WriteTimeout,
		limit:   h.cfg.SendQueueSize,
		wake:    make(chan struct{}, 1),
		closing: make(chan struct{}),
		cancel:  cancel,
		client:  client,
	}
	if !h.track(c) {
		ws.Close(websocket.StatusGoingAway, "the server is closed")
		return
	}
	defer h.untrack(c)
	defer func() {
		if c.room != nil {
			c.room.Leave(c)
		}
	}()

	go c.writeLoop(ctx, h.cfg.PingInterval)
	h.readLoop(ctx, c)
}

// readLoop handles the client's messages until the connection ends.
func (h *Handler) readLoop(ctx context.Context, c *Conn) {
	perSecond := float64(h.cfg.MessagesPerSecond)
	limit := ratelimit.New(perSecond, perSecond, time.Now())
	for {
		typ, data, err := c.ws.Read(ctx)
		if err != nil {
			return
		}
		if !limit.Allow(time.Now()) {
			c.Send(domain.RateLimited)
			continue
		}
		var m clientMsg
		if typ != websocket.MessageText || json.Unmarshal(data, &m) != nil {
			c.Send(domain.BadMessage)
			continue
		}
		h.dispatch(c, m)
	}
}

// dispatch passes one message to the client's table. The table answers on
// the connection.
func (h *Handler) dispatch(c *Conn, m clientMsg) {
	switch m.T {
	case "join":
		if r := h.sitAt(c, m.Code, domain.NoTable); r != nil {
			r.Join(c, m.Name)
		}
	case "resume":
		if r := h.sitAt(c, domain.TokenCode(m.Token), domain.BadToken); r != nil {
			r.Resume(c, m.Token)
		}
	case "host":
		if r := h.sitAt(c, m.Code, domain.NoTable); r != nil {
			r.AttachHost(c)
		}
	case "start":
		if c.room == nil {
			c.Send(domain.NotJoined)
			return
		}
		c.room.Start(c)
	case "action":
		if c.room == nil {
			c.Send(domain.NotJoined)
			return
		}
		c.room.Act(c, domain.Action{Type: m.Type, Data: m.Data})
	default:
		c.Send(domain.BadMessage)
	}
}

// sitAt finds the table with the code the client typed and makes it the
// client's table. A client that was at another table leaves it first, so it
// is never at two. If there is no such table the client is sent notFound.
func (h *Handler) sitAt(c *Conn, typed string, notFound domain.Refusal) *app.Room {
	// A client that keeps asking for tables that do not exist is trying
	// codes. It gets no more answers for a while, right or wrong.
	if h.wrongCodes.Exhausted(c.client) {
		c.Send(domain.RateLimited)
		return nil
	}
	r := h.rooms.Find(typed)
	if r == nil {
		h.wrongCodes.Allow(c.client)
		c.Send(notFound)
		return nil
	}
	if c.room != nil && c.room != r {
		c.room.Quit(c)
	}
	c.room = r
	return r
}

// Close closes every open connection, once what is queued for it has been
// written, and makes the handler refuse new ones.
func (h *Handler) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for c := range h.conns {
		c.Close()
	}
}

// Open returns the number of open connections.
func (h *Handler) Open() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.conns)
}

// Prune forgets the clients who have not asked for a wrong code lately.
func (h *Handler) Prune() { h.wrongCodes.Prune() }

// admit counts a new connection for the client. It reports false if the
// client already has as many as it may.
func (h *Handler) admit(client string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.perClient[client] >= h.cfg.MaxConnsPerClient {
		return false
	}
	h.perClient[client]++
	return true
}

func (h *Handler) release(client string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.perClient[client]--; h.perClient[client] <= 0 {
		delete(h.perClient, client)
	}
}

// track remembers an open connection. It reports false if the handler has
// closed and the connection must not be served.
func (h *Handler) track(c *Conn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	h.conns[c] = struct{}{}
	return true
}

func (h *Handler) untrack(c *Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.conns, c)
}
