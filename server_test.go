package pareakit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/gobyte-software/pareakit/internal/domain"
	"github.com/gobyte-software/pareakit/internal/testutil"
)

var quiet = slog.New(slog.DiscardHandler)

// testServer is a Server behind a real HTTP server.
type testServer struct {
	*Server
	t    *testing.T
	http *httptest.Server
}

func startServer(t *testing.T, cfg Config, opts serverOptions) *testServer {
	t.Helper()
	if cfg.NewGame == nil {
		cfg.NewGame = func() Game { return &counter{target: 3} }
	}
	if cfg.Logger == nil {
		cfg.Logger = quiet
	}
	srv := newServer(cfg, opts)
	mux := http.NewServeMux()
	mux.Handle("/ws", srv)
	mux.Handle("/tables", srv.CreateHandler())
	ts := &testServer{Server: srv, t: t, http: httptest.NewServer(mux)}
	t.Cleanup(func() {
		srv.Close()
		ts.http.Close()
	})
	return ts
}

// open creates a table over HTTP and returns its code.
func (ts *testServer) open() string {
	ts.t.Helper()
	resp, err := http.Post(ts.http.URL+"/tables", "", nil)
	if err != nil {
		ts.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		ts.t.Fatalf("POST /tables = %s, want 201", resp.Status)
	}
	var body struct{ Code string }
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		ts.t.Fatal(err)
	}
	if _, ok := domain.NormalizeCode(body.Code, ts.cfg.CodeLength); !ok {
		ts.t.Fatalf("code = %q, not a join code", body.Code)
	}
	return body.Code
}

// client is a WebSocket client, as a phone or the host screen would be.
type client struct {
	t     *testing.T
	ws    *websocket.Conn
	token string // from the last joined message
}

func (ts *testServer) dial() *client {
	ts.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, ts.http.URL+"/ws", nil)
	if err != nil {
		ts.t.Fatal(err)
	}
	ts.t.Cleanup(func() { ws.CloseNow() })
	return &client{t: ts.t, ws: ws}
}

// send writes a message given as JSON text.
func (c *client) send(msg string) {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.ws.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
		c.t.Fatalf("write: %v", err)
	}
}

var tokenField = regexp.MustCompile(`,"token":"([^"]*)"`)

// read returns the next message. Tokens are random, so a joined message
// comes back without its token, which is kept in c.token.
func (c *client) read() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, data, err := c.ws.Read(ctx)
	msg := string(data)
	if m := tokenField.FindStringSubmatch(msg); m != nil {
		c.token = m[1]
		msg = tokenField.ReplaceAllString(msg, "")
	}
	return msg, err
}

// want checks that the next messages are exactly these.
func (c *client) want(msgs ...string) {
	c.t.Helper()
	for _, want := range msgs {
		got, err := c.read()
		if err != nil {
			c.t.Fatalf("read: %v, want %s", err, want)
		}
		if got != want {
			c.t.Fatalf("received\n  %s\nwant\n  %s", got, want)
		}
	}
}

// wantClosed checks that the server closes the connection with this status.
func (c *client) wantClosed(status websocket.StatusCode) {
	c.t.Helper()
	msg, err := c.read()
	if err == nil {
		c.t.Fatalf("received %s, want the connection closed", msg)
	}
	if got := websocket.CloseStatus(err); got != status {
		c.t.Fatalf("close status = %v (%v), want %v", got, err, status)
	}
}

func lobby(seq int, code, players string, canStart bool) string {
	return fmt.Sprintf(`{"t":"view","seq":%d,"state":"lobby","view":{"code":"%s","players":[%s],"minPlayers":2,"maxPlayers":16,"canStart":%t}}`,
		seq, code, players, canStart)
}

func playing(seq int, view string) string {
	return fmt.Sprintf(`{"t":"view","seq":%d,"state":"playing","view":%s}`, seq, view)
}

func errorJSON(e domain.Refusal) string {
	data, _ := json.Marshal(e)
	return string(data)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

const (
	anna = `{"id":"p1","name":"Anna","connected":true}`
	bob  = `{"id":"p2","name":"Bob","connected":true}`
)

func TestNewServerNeedsGame(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewServer without NewGame did not panic")
		}
	}()
	NewServer(Config{})
}

func TestConfigDefaults(t *testing.T) {
	got := Config{}.withDefaults()
	if got.ClientKey == nil || got.Logger != slog.Default() {
		t.Fatal("ClientKey or Logger has no default")
	}
	got.ClientKey, got.Logger = nil, nil
	want := Config{
		MinPlayers:          1,
		MaxPlayers:          16,
		MaxNameLength:       24,
		CodeLength:          4,
		ReconnectGrace:      60 * time.Second,
		IdleTimeout:         30 * time.Minute,
		MaxTables:           10000,
		TablesPerMinute:     10,
		WrongCodesPerMinute: 10,
		MaxConnsPerClient:   64,
		MaxMessageBytes:     4096,
		MessagesPerSecond:   20,
		SendQueueSize:       64,
		WriteTimeout:        10 * time.Second,
		PingInterval:        25 * time.Second,
	}
	if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
		t.Fatalf("defaults =\n  %+v\nwant\n  %+v", got, want)
	}

	// What is set is kept.
	set := Config{MinPlayers: 3, MaxPlayers: 10, IdleTimeout: time.Hour, PingInterval: time.Second}.withDefaults()
	if set.MinPlayers != 3 || set.MaxPlayers != 10 || set.IdleTimeout != time.Hour || set.PingInterval != time.Second {
		t.Fatalf("set values were replaced: %+v", set)
	}
}

func TestStateString(t *testing.T) {
	for s, want := range map[State]string{Lobby: "lobby", Playing: "playing", Ended: "ended"} {
		if got := s.String(); got != want {
			t.Errorf("State(%d).String() = %q, want %q", int(s), got, want)
		}
	}
}

// A whole game over real WebSockets: a host screen and two phones.
func TestGameOverWebSocket(t *testing.T) {
	ts := startServer(t, Config{MinPlayers: 2}, serverOptions{})
	code := ts.open()

	host := ts.dial()
	host.send(`{"t":"host","code":"` + code + `"}`)
	host.want(lobby(1, code, "", false))

	// What the player types need not be tidy.
	a := ts.dial()
	a.send(`{"t":"join","code":" ` + strings.ToLower(code) + ` ","name":"Anna"}`)
	a.want(`{"t":"joined","playerId":"p1"}`, lobby(2, code, anna, false))
	host.want(lobby(2, code, anna, false))

	b := ts.dial()
	b.send(`{"t":"join","code":"` + code + `","name":"Bob"}`)
	b.want(`{"t":"joined","playerId":"p2"}`, lobby(3, code, anna+","+bob, false))
	a.want(lobby(3, code, anna+","+bob, false))
	host.want(lobby(3, code, anna+","+bob, true))

	a.send(`{"t":"start"}`)
	a.want(errorJSON(domain.NotAllowed))

	host.send(`{"t":"start"}`)
	a.want(playing(4, `{"mine":0,"total":0}`))
	b.want(playing(4, `{"mine":0,"total":0}`))
	host.want(playing(4, `{"counts":{"p1":0,"p2":0},"total":0}`))

	a.send(`{"t":"action","type":"inc","data":2}`)
	a.want(playing(5, `{"mine":2,"total":2}`))
	b.want(playing(5, `{"mine":0,"total":2}`))
	host.want(playing(5, `{"counts":{"p1":2,"p2":0},"total":2}`))

	b.send(`{"t":"action","type":"dance"}`)
	b.want(`{"t":"error","code":"bad_action","message":"unknown action \"dance\""}`, playing(6, `{"mine":0,"total":2}`))
	a.want(playing(6, `{"mine":2,"total":2}`))
	host.want(playing(6, `{"counts":{"p1":2,"p2":0},"total":2}`))

	b.send(`{"t":"action","type":"inc"}`)
	for _, c := range []*client{a, b, host} {
		c.want(`{"t":"ended","result":"Bob wins"}`)
		c.wantClosed(websocket.StatusNormalClosure)
	}
	eventually(t, "the table is gone", func() bool { return ts.tables.Len() == 0 })
}

func TestCreateHandler(t *testing.T) {
	ts := startServer(t, Config{MaxTables: 2}, serverOptions{})

	resp, err := http.Get(ts.http.URL + "/tables")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") != "POST" {
		t.Fatalf("GET /tables = %s, Allow %q", resp.Status, resp.Header.Get("Allow"))
	}

	resp, err = http.Post(ts.http.URL+"/tables", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("POST /tables = %s, Content-Type %q", resp.Status, resp.Header.Get("Content-Type"))
	}
	if !strings.HasPrefix(string(body), `{"code":"`) {
		t.Fatalf("body = %s", body)
	}

	ts.open()
	resp, err = http.Post(ts.http.URL+"/tables", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("POST /tables over the limit = %s, want 503", resp.Status)
	}
}

func TestCreateHandlerInternalError(t *testing.T) {
	ts := startServer(t, Config{}, serverOptions{newCode: func() (string, error) { return "BCDF", nil }})
	ts.open()
	resp, err := http.Post(ts.http.URL+"/tables", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("POST /tables with no free code = %s, want 500", resp.Status)
	}
}

func TestMessagesTheServerRefuses(t *testing.T) {
	ts := startServer(t, Config{}, serverOptions{})
	code := ts.open()
	c := ts.dial()

	tests := []struct {
		msg  string
		want domain.Refusal
	}{
		{`{"t":"start"}`, domain.NotJoined},
		{`{"t":"action","type":"inc"}`, domain.NotJoined},
		{`not json`, domain.BadMessage},
		{`{"t":"dance"}`, domain.BadMessage},
		{`{}`, domain.BadMessage},
		{`{"t":"join","code":"AEIO","name":"A"}`, domain.NoTable},
		{`{"t":"join","code":"","name":"A"}`, domain.NoTable},
		{`{"t":"host","code":"BCDFG"}`, domain.NoTable},
		{`{"t":"join","code":"` + code + `","name":""}`, domain.BadName(DefaultMaxNameLength)},
	}
	for _, tt := range tests {
		c.send(tt.msg)
		c.want(errorJSON(tt.want))
	}

	// A code that no table has. The only table open has another one.
	other := "BBBB"
	if other == code {
		other = "CCCC"
	}
	c.send(`{"t":"join","code":"` + other + `","name":"A"}`)
	c.want(errorJSON(domain.NoTable))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.ws.Write(ctx, websocket.MessageBinary, []byte(`{"t":"start"}`)); err != nil {
		t.Fatal(err)
	}
	c.want(errorJSON(domain.BadMessage))

	// After all that the connection still works.
	c.send(`{"t":"join","code":"` + code + `","name":"A"}`)
	c.want(`{"t":"joined","playerId":"p1"}`)
}

func TestMessageTooBig(t *testing.T) {
	ts := startServer(t, Config{MaxMessageBytes: 64}, serverOptions{})
	c := ts.dial()
	c.send(`{"t":"join","code":"BCDF","name":"` + strings.Repeat("x", 100) + `"}`)
	c.wantClosed(websocket.StatusMessageTooBig)
}

func TestRateLimit(t *testing.T) {
	ts := startServer(t, Config{MessagesPerSecond: 5}, serverOptions{})
	c := ts.dial()

	const sent = 50
	for range sent {
		c.send(`{"t":"start"}`)
	}
	handled, limited := 0, 0
	for range sent {
		msg, err := c.read()
		if err != nil {
			t.Fatal(err)
		}
		switch msg {
		case errorJSON(domain.NotJoined):
			handled++
		case errorJSON(domain.RateLimited):
			limited++
		default:
			t.Fatalf("received %s", msg)
		}
	}
	// The first five pass at once; the rest only as the bucket refills.
	if handled < 5 || limited == 0 {
		t.Fatalf("%d handled, %d limited", handled, limited)
	}
}

func TestOriginCheck(t *testing.T) {
	ts := startServer(t, Config{OriginPatterns: []string{"games.example"}}, serverOptions{})

	dial := func(origin string) (*websocket.Conn, *http.Response, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return websocket.Dial(ctx, ts.http.URL+"/ws", &websocket.DialOptions{
			HTTPHeader: http.Header{"Origin": {origin}},
		})
	}

	ws, resp, err := dial("https://evil.example")
	if err == nil {
		ws.CloseNow()
		t.Fatal("a page from another origin opened a WebSocket")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("response = %v, want 403", resp)
	}

	for _, origin := range []string{"https://games.example", ts.http.URL} {
		ws, _, err := dial(origin)
		if err != nil {
			t.Fatalf("origin %s refused: %v", origin, err)
		}
		ws.CloseNow()
	}
}

func TestDisconnectIsSeenByOthers(t *testing.T) {
	ts := startServer(t, Config{MinPlayers: 2}, serverOptions{})
	code := ts.open()
	a, b := ts.dial(), ts.dial()
	a.send(`{"t":"join","code":"` + code + `","name":"Anna"}`)
	a.want(`{"t":"joined","playerId":"p1"}`, lobby(1, code, anna, false))
	b.send(`{"t":"join","code":"` + code + `","name":"Bob"}`)
	b.want(`{"t":"joined","playerId":"p2"}`, lobby(2, code, anna+","+bob, false))

	a.ws.Close(websocket.StatusNormalClosure, "")
	b.want(lobby(3, code, `{"id":"p1","name":"Anna","connected":false},`+bob, true))
	eventually(t, "the connection is forgotten", func() bool { return ts.sockets.Open() == 1 })
}

func TestClientIsAtOneTableOnly(t *testing.T) {
	ts := startServer(t, Config{MinPlayers: 2}, serverOptions{})
	first, second := ts.open(), ts.open()

	watcher := ts.dial()
	watcher.send(`{"t":"host","code":"` + first + `"}`)
	watcher.want(lobby(1, first, "", false))

	a := ts.dial()
	a.send(`{"t":"join","code":"` + first + `","name":"Anna"}`)
	a.want(`{"t":"joined","playerId":"p1"}`, lobby(2, first, anna, false))
	watcher.want(lobby(2, first, anna, false))

	// Joining again at the same table changes nothing.
	a.send(`{"t":"join","code":"` + first + `","name":"Anna"}`)
	a.want(errorJSON(domain.AlreadyJoined))

	// Sitting down elsewhere gives up the first seat.
	a.send(`{"t":"join","code":"` + second + `","name":"Anna"}`)
	a.want(`{"t":"joined","playerId":"p1"}`, lobby(1, second, anna, false))
	watcher.want(lobby(3, first, "", false))
}

func TestIdleTableIsSwept(t *testing.T) {
	clock := testutil.NewClock()
	ts := startServer(t, Config{}, serverOptions{now: clock.Now, sweepEvery: time.Millisecond})
	code := ts.open()
	c := ts.dial()
	c.send(`{"t":"join","code":"` + code + `","name":"Anna"}`)
	c.want(`{"t":"joined","playerId":"p1"}`)
	if _, err := c.read(); err != nil { // the lobby view
		t.Fatal(err)
	}

	clock.Advance(DefaultIdleTimeout)
	c.want(errorJSON(domain.TableClosed))
	c.wantClosed(websocket.StatusNormalClosure)
	eventually(t, "the table is gone", func() bool { return ts.tables.Len() == 0 })
}

func TestPingKeepsConnectionOpen(t *testing.T) {
	ts := startServer(t, Config{PingInterval: time.Millisecond}, serverOptions{})
	code := ts.open()
	c := ts.dial()
	c.send(`{"t":"join","code":"` + code + `","name":"Anna"}`)
	c.want(`{"t":"joined","playerId":"p1"}`)

	// Reading is what answers pings. Keep at it across many of them.
	other := ts.dial()
	go func() {
		time.Sleep(50 * time.Millisecond)
		other.send(`{"t":"join","code":"` + code + `","name":"Bob"}`)
	}()
	for {
		msg, err := c.read()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(msg, `"name":"Bob"`) {
			break
		}
	}
}

func TestServerClose(t *testing.T) {
	ts := startServer(t, Config{}, serverOptions{})
	code := ts.open()
	seated := ts.dial()
	seated.send(`{"t":"join","code":"` + code + `","name":"Anna"}`)
	seated.want(`{"t":"joined","playerId":"p1"}`)
	if _, err := seated.read(); err != nil {
		t.Fatal(err)
	}
	standing := ts.dial()
	standing.send(`{"t":"start"}`)
	standing.want(errorJSON(domain.NotJoined))

	if err := ts.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ts.Close(); err != nil {
		t.Fatal(err)
	}
	seated.want(errorJSON(domain.TableClosed))
	seated.wantClosed(websocket.StatusNormalClosure)
	standing.wantClosed(websocket.StatusNormalClosure)
	if ts.tables.Len() != 0 {
		t.Fatalf("%d tables still open", ts.tables.Len())
	}

	resp, err := http.Post(ts.http.URL+"/tables", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("POST /tables after Close = %s, want 503", resp.Status)
	}
	ts.dial().wantClosed(websocket.StatusGoingAway)
}

func TestCreateRateLimit(t *testing.T) {
	clock := testutil.NewClock()
	ts := startServer(t, Config{
		TablesPerMinute: 3,
		ClientKey:       func(r *http.Request) string { return r.Header.Get("X-Client") },
	}, serverOptions{now: clock.Now})

	post := func(client string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, ts.http.URL+"/tables", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Client", client)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}

	for i := range 3 {
		if resp := post("anna"); resp.StatusCode != http.StatusCreated {
			t.Fatalf("table %d: %s, want 201", i+1, resp.Status)
		}
	}
	resp := post("anna")
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("fourth table in a minute: %s, want 429", resp.Status)
	}
	// Three a minute is one every 20 seconds.
	if got := resp.Header.Get("Retry-After"); got != "20" {
		t.Fatalf("Retry-After = %q, want 20", got)
	}
	if ts.tables.Len() != 3 {
		t.Fatalf("%d tables open, want 3", ts.tables.Len())
	}

	// Every client has its own budget.
	if resp := post("bob"); resp.StatusCode != http.StatusCreated {
		t.Fatalf("another client: %s, want 201", resp.Status)
	}

	clock.Advance(19 * time.Second)
	if resp := post("anna"); resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "1" {
		t.Fatalf("after 19s: %s, Retry-After %q", resp.Status, resp.Header.Get("Retry-After"))
	}
	clock.Advance(time.Second)
	if resp := post("anna"); resp.StatusCode != http.StatusCreated {
		t.Fatalf("after 20s: %s, want 201", resp.Status)
	}
	if resp := post("anna"); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("straight after: %s, want 429", resp.Status)
	}
}

func TestConfigurableLimits(t *testing.T) {
	ts := startServer(t, Config{MaxNameLength: 5, MaxPlayers: 1}, serverOptions{})
	code := ts.open()
	c := ts.dial()
	c.send(`{"t":"join","code":"` + code + `","name":"Stefanos"}`)
	c.want(`{"t":"error","code":"bad_name","message":"the name must have 1 to 5 letters, digits, spaces, emoji or - _ ."}`)
	c.send(`{"t":"join","code":"` + code + `","name":"Stef"}`)
	c.want(`{"t":"joined","playerId":"p1"}`)
	other := ts.dial()
	other.send(`{"t":"join","code":"` + code + `","name":"Anna"}`)
	other.want(errorJSON(domain.TableFull))
}

func TestConfigurableCodeLength(t *testing.T) {
	ts := startServer(t, Config{CodeLength: 6}, serverOptions{})
	code := ts.open() // fails unless the code is a join code of 6 characters
	if len(code) != 6 {
		t.Fatalf("code = %q, want 6 characters", code)
	}
	c := ts.dial()
	// A code of the default length cannot be a table here.
	c.send(`{"t":"join","code":"` + code[:4] + `","name":"Anna"}`)
	c.want(errorJSON(domain.NoTable))
	c.send(`{"t":"join","code":"` + strings.ToLower(code) + `","name":"Anna"}`)
	c.want(`{"t":"joined","playerId":"p1"}`)
	// The token starts with the whole code, so the seat is found again.
	if !strings.HasPrefix(c.token, code+".") {
		t.Fatalf("token = %q, want it to start with %q", c.token, code+".")
	}
}

func TestCodeLengthLimits(t *testing.T) {
	for _, tt := range []struct{ in, want int }{
		{0, DefaultCodeLength},
		{2, MinCodeLength},
		{8, 8},
		{99, MaxCodeLength},
	} {
		if got := (Config{CodeLength: tt.in}).withDefaults().CodeLength; got != tt.want {
			t.Errorf("CodeLength %d became %d, want %d", tt.in, got, tt.want)
		}
	}
}

func TestReconnectOverWebSocket(t *testing.T) {
	clock := testutil.NewClock()
	ts := startServer(t, Config{MinPlayers: 2, ReconnectGrace: 10 * time.Second},
		serverOptions{afterFunc: clock.AfterFunc})
	code := ts.open()
	away := `{"id":"p1","name":"Anna","connected":false}`

	a := ts.dial()
	a.send(`{"t":"join","code":"` + code + `","name":"Anna"}`)
	a.want(`{"t":"joined","playerId":"p1"}`, lobby(1, code, anna, false))
	token := a.token
	if !strings.HasPrefix(token, code+".") {
		t.Fatalf("token = %q", token)
	}
	b := ts.dial()
	b.send(`{"t":"join","code":"` + code + `","name":"Bob"}`)
	b.want(`{"t":"joined","playerId":"p2"}`, lobby(2, code, anna+","+bob, false))

	// The phone locks. A new connection takes the seat back.
	a.ws.CloseNow()
	b.want(lobby(3, code, away+","+bob, true))
	a2 := ts.dial()
	a2.send(`{"t":"resume","token":"` + token + `"}`)
	a2.want(`{"t":"joined","playerId":"p1"}`, lobby(4, code, anna+","+bob, true))
	if a2.token != token {
		t.Fatalf("token after resume = %q, want %q", a2.token, token)
	}
	b.want(lobby(4, code, anna+","+bob, false))

	// Tokens the server does not know.
	c := ts.dial()
	for _, bad := range []string{"", "nonsense", "BCDF", code + ".AAAAAAAAAAAAAAAAAAAAAA", "AEIO." + token[5:]} {
		c.send(`{"t":"resume","token":"` + bad + `"}`)
		c.want(errorJSON(domain.BadToken))
	}

	// Gone for longer than the grace period: the seat is given up.
	a2.ws.CloseNow()
	b.want(lobby(5, code, away+","+bob, true))
	clock.Advance(10 * time.Second)
	b.want(lobby(6, code, bob, false))
	c.send(`{"t":"resume","token":"` + token + `"}`)
	c.want(errorJSON(domain.BadToken))

	// A token for a table that has closed.
	ts.Close()
	b.want(errorJSON(domain.TableClosed))
	b.wantClosed(websocket.StatusNormalClosure)
}

func TestTimersOverWebSocket(t *testing.T) {
	clock := testutil.NewClock()
	ts := startServer(t, Config{NewGame: func() Game { return &quiz{rounds: 1} }},
		serverOptions{afterFunc: clock.AfterFunc})
	code := ts.open()
	c := ts.dial()
	c.send(`{"t":"join","code":"` + code + `","name":"Anna"}`)
	c.want(`{"t":"joined","playerId":"p1"}`)
	if _, err := c.read(); err != nil { // the lobby view
		t.Fatal(err)
	}
	c.send(`{"t":"start"}`)
	c.want(playing(2, `"1 answer"`))

	clock.Advance(30 * time.Second)
	c.want(playing(3, `"1 reveal"`))
	clock.Advance(5 * time.Second)
	c.want(`{"t":"ended","result":"quiz over"}`)
	c.wantClosed(websocket.StatusNormalClosure)
}

// Join codes are short. Trying them one after another must not work.
func TestWrongCodesAreLimited(t *testing.T) {
	clock := testutil.NewClock()
	ts := startServer(t, Config{WrongCodesPerMinute: 3}, serverOptions{now: clock.Now})
	code := ts.open()
	wrong := "BBBB"
	if wrong == code {
		wrong = "CCCC"
	}

	guesser := ts.dial()
	guesser.send(`{"t":"join","code":"` + wrong + `","name":"Eve"}`)
	guesser.want(errorJSON(domain.NoTable))
	guesser.send(`{"t":"host","code":"` + wrong + `"}`)
	guesser.want(errorJSON(domain.NoTable))
	guesser.send(`{"t":"resume","token":"` + wrong + `.AAAAAAAAAAAAAAAAAAAAAA"}`)
	guesser.want(errorJSON(domain.BadToken))

	// Out of guesses: even the right code gets no answer now, on this
	// connection or on a new one from the same client.
	guesser.send(`{"t":"join","code":"` + code + `","name":"Eve"}`)
	guesser.want(errorJSON(domain.RateLimited))
	again := ts.dial()
	again.send(`{"t":"host","code":"` + code + `"}`)
	again.want(errorJSON(domain.RateLimited))

	// Twenty seconds buys one more try.
	clock.Advance(20 * time.Second)
	again.send(`{"t":"join","code":"` + code + `","name":"Anna"}`)
	again.want(`{"t":"joined","playerId":"p1"}`)
}

// Right codes cost nothing: a whole party joins from one address.
func TestRightCodesAreNotLimited(t *testing.T) {
	ts := startServer(t, Config{WrongCodesPerMinute: 1}, serverOptions{})
	code := ts.open()
	for i := range 8 {
		c := ts.dial()
		c.send(`{"t":"join","code":"` + code + `","name":"player ` + string(rune('A'+i)) + `"}`)
		c.want(`{"t":"joined","playerId":"p` + string(rune('1'+i)) + `"}`)
	}
}

func TestConnectionsPerClientAreLimited(t *testing.T) {
	ts := startServer(t, Config{MaxConnsPerClient: 2}, serverOptions{})
	first, second := ts.dial(), ts.dial()
	second.send(`{"t":"start"}`)
	second.want(errorJSON(domain.NotJoined))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, resp, err := websocket.Dial(ctx, ts.http.URL+"/ws", nil)
	if err == nil {
		ws.CloseNow()
		t.Fatal("a third connection was accepted")
	}
	if resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("response = %v, want 429", resp)
	}

	// A connection that closes makes room for another.
	first.ws.Close(websocket.StatusNormalClosure, "")
	eventually(t, "the closed connection is forgotten", func() bool { return ts.sockets.Open() == 1 })
	ts.dial()
}
