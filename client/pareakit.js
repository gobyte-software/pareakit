// pareakit.js: the browser client for a pareakit server.
//
//   import { createTable, host, join, savedSeat } from "/pareakit.js";
//
//   const seat = join({
//     code: "BCDF",
//     name: "Anna",
//     onView:  (view, state) => render(view, state), // state: "lobby" or "playing"
//     onError: (code, message) => show(message),
//     onEnded: (result) => showResult(result),
//   });
//   seat.start();                 // the host screen, or the first player
//   seat.action("vote", "p2");    // a move in the game
//
// The client keeps the seat's token in localStorage and uses it to sit in
// the same seat again when the connection drops, or when the page reloads
// (see savedSeat).

const STORAGE_KEY = "pareakit.seat";
const MAX_RETRY_DELAY = 5000;

function storage() {
  try {
    return globalThis.localStorage || null;
  } catch {
    return null; // blocked, in a private window for example
  }
}

// savedSeat returns the seat this browser last sat in, as { code, token },
// or null. Pass it to join to sit there again after a reload.
export function savedSeat() {
  try {
    const seat = JSON.parse(storage()?.getItem(STORAGE_KEY) || "null");
    return seat && seat.code && seat.token ? seat : null;
  } catch {
    return null;
  }
}

// forgetSeat drops the saved seat.
export function forgetSeat() {
  try {
    storage()?.removeItem(STORAGE_KEY);
  } catch {}
}

function saveSeat(seat) {
  try {
    storage()?.setItem(STORAGE_KEY, JSON.stringify(seat));
  } catch {}
}

// defaultURL is the server's WebSocket on the host that served the page.
function defaultURL() {
  const scheme = location.protocol === "https:" ? "wss://" : "ws://";
  return scheme + location.host + "/ws";
}

// createTable opens a table and returns its join code.
export async function createTable(url = "/tables") {
  const res = await fetch(url, { method: "POST" });
  if (!res.ok) {
    throw new Error("cannot open a table: " + res.status + " " + (await res.text()).trim());
  }
  return (await res.json()).code;
}

// join sits a player at a table and returns the connection.
//
// Options:
//   code, name   the table and the player's name
//   token        instead of code and name: a saved seat's token
//   url          the server's WebSocket; default "/ws" on this host
//   onJoined(playerId)       the player is seated, also after a reconnect
//   onView(view, state)      a new view; state is "lobby" or "playing"
//   onError(code, message)   the server refused something
//   onEnded(result)          the game is over
//   onStatus(status)         "connecting", "connected", "reconnecting" or "closed"
export function join(options) {
  return new Connection({ ...options, role: "player" });
}

// host connects the shared screen to a table. It takes the same options as
// join, without name and token.
export function host(options) {
  return new Connection({ ...options, role: "host" });
}

class Connection {
  constructor(options) {
    this.options = options;
    this.url = options.url || defaultURL();
    this.token = options.token || null;
    this.playerId = null;
    this.seq = 0; // the newest view shown
    this.retries = 0;
    this.seated = false; // on this connection
    this.closed = false; // for good
    this.open();
  }

  open() {
    this.seated = false;
    this.status(this.retries === 0 ? "connecting" : "reconnecting");
    const ws = (this.ws = new WebSocket(this.url));
    ws.onopen = () => {
      const { role, code, name } = this.options;
      if (role === "host") {
        this.send({ t: "host", code });
      } else if (this.token) {
        this.send({ t: "resume", token: this.token });
      } else {
        this.send({ t: "join", code, name });
      }
    };
    ws.onmessage = (event) => {
      if (ws === this.ws) this.handle(JSON.parse(event.data));
    };
    ws.onclose = () => {
      if (ws !== this.ws || this.closed) return;
      const delay = Math.min(MAX_RETRY_DELAY, 250 * 2 ** this.retries);
      this.retries++;
      this.status("reconnecting");
      this.timer = setTimeout(() => this.open(), delay);
    };
  }

  handle(msg) {
    switch (msg.t) {
      case "joined":
        this.playerId = msg.playerId;
        this.token = msg.token;
        saveSeat({ code: msg.token.split(".")[0], token: msg.token });
        this.sit();
        this.options.onJoined?.(msg.playerId);
        break;

      case "view":
        if (msg.seq <= this.seq) return; // older than what is on screen
        this.seq = msg.seq;
        this.sit(); // the host screen gets no "joined"
        this.options.onView?.(msg.view, msg.state);
        break;

      case "error":
        // A refusal before being seated means this connection has no
        // place at the table, and trying again would get the same answer.
        if (!this.seated || msg.code === "table_closed") {
          if (this.options.role === "player") forgetSeat();
          this.close();
        }
        this.options.onError?.(msg.code, msg.message);
        break;

      case "ended":
        if (this.options.role === "player") forgetSeat();
        this.closed = true;
        this.status("closed");
        this.options.onEnded?.(msg.result);
        break;
    }
  }

  sit() {
    if (this.seated) return;
    this.seated = true;
    this.retries = 0;
    this.status("connected");
  }

  status(status) {
    if (status === this.lastStatus) return;
    this.lastStatus = status;
    this.options.onStatus?.(status);
  }

  send(msg) {
    if (this.ws.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify(msg));
  }

  // start begins the game. Only the host screen may, or the first player
  // if the table has no host screen.
  start() {
    this.send({ t: "start" });
  }

  // action makes a move. What type and data mean is up to the game.
  action(type, data) {
    this.send({ t: "action", type, data });
  }

  // close leaves for good, without reconnecting.
  close() {
    if (this.closed) return;
    this.closed = true;
    clearTimeout(this.timer);
    this.ws.close();
    this.status("closed");
  }
}
