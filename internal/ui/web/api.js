// UNREACHABLE is the message the page shows when the gateway did not answer at all: the
// request failed, or the reply was cut off or was not JSON.
export const UNREACHABLE = "The gateway is not answering.";

// unreachable makes the error for a request that got no usable answer; cause is what the browser threw.
function unreachable(cause) {
  const err = new Error(UNREACHABLE, { cause });
  err.code = "unreachable";
  return err;
}

// fetch and EventSource wrappers; every URL is relative to the UI origin.
export async function getJSON(path, params = {}) {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== null) q.set(k, v);
  const qs = q.toString();
  let res;
  try {
    res = await fetch(`/api/${path}${qs ? `?${qs}` : ""}`);
  } catch (cause) {
    throw unreachable(cause);
  }
  if (!res.ok) {
    let msg = res.statusText;
    let code = "";
    try {
      const e = (await res.json()).error;
      msg = e.message || msg;
      code = e.code || "";
    } catch {
      // keep the status text
    }
    const err = msg ? new Error(msg) : unreachable();
    err.status = res.status;
    if (code) err.code = code;
    throw err;
  }
  try {
    return await res.json();
  } catch (cause) {
    throw unreachable(cause);
  }
}

// stillReading says whether err only means that the gateway has not read everything yet, as on
// the first load of a long range of a big store. It reads on, so the way on is to ask again.
export const stillReading = (err) => Boolean(err) && err.code === "still_reading";

// askAgain calls fn after a moment, or in a hidden tab once the tab is seen, and returns what
// calls it off.
export function askAgain(fn, moment = 500) {
  let off = false;
  const go = () => {
    if (off) return;
    if (document.hidden) {
      document.addEventListener("visibilitychange", go, { once: true });
      return;
    }
    off = true;
    fn();
  };
  const timer = setTimeout(go, moment);
  return () => {
    if (off) return; // it has run
    off = true;
    clearTimeout(timer);
  };
}

// postJSON sends body as JSON to /api/<path> and resolves to the parsed answer. It is used for
// one route only, the cleanup (ADR 0028); the browser adds the Origin header the server
// requires. A refusal rejects with an Error that carries .status and .code (the API's code).
export async function postJSON(path, body) {
  let res;
  try {
    res = await fetch(`/api/${path}`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  } catch (cause) {
    throw unreachable(cause);
  }
  if (!res.ok) {
    let msg = res.statusText;
    let code = "";
    try {
      const e = (await res.json()).error;
      msg = e.message || msg;
      code = e.code || "";
    } catch {
      // keep the status text
    }
    const err = msg ? new Error(msg) : unreachable();
    err.status = res.status;
    err.code = code;
    throw err;
  }
  try {
    return await res.json();
  } catch (cause) {
    throw unreachable(cause);
  }
}

// getBody fetches one stored body of an exchange as text. It resolves to { text, truncated }
// and rejects with an Error whose code is the API's error code, such as body_not_stored.
export async function getBody(id, part) {
  let res;
  try {
    res = await fetch(`/api/exchanges/${encodeURIComponent(id)}/body?part=${encodeURIComponent(part)}`);
  } catch (cause) {
    throw unreachable(cause);
  }
  if (!res.ok) {
    let code = "";
    let msg = res.statusText;
    try {
      const body = (await res.json()).error;
      code = body.code || "";
      msg = body.message || msg;
    } catch {
      // keep the status text
    }
    const err = new Error(msg);
    err.code = code;
    throw err;
  }
  let text;
  try {
    text = await res.text();
  } catch (cause) {
    throw unreachable(cause);
  }
  return { text, truncated: res.headers.get("X-Body-Truncated") === "true" };
}

// STREAM_EVENTS are the named events the server sends on /api/.../stream. openStream listens
// for each of them; app.js routes them.
export const STREAM_EVENTS = ["session", "exchange", "hooks", "entries", "effects", "view", "snapshot_error", "pruned"];

// Reopen delays for a stream the browser has given up on (AC50, E12).
const firstDelay = 1000;
const maxDelay = 30000;
// snapshotRetry is the retry the server sets with snapshot_error; the page never reopens sooner.
const snapshotRetry = 30000;

// The streams of this page. A browser allows six connections to one address, over all its tabs,
// and an open stream takes one. A page nobody sees must not keep it, or every other request
// waits for good: a hidden tab, and a page the reader left, which the browser keeps, frozen, for
// its Back button (spec 066 AC14, AC16). app.js says when nobody sees the page (away) and when
// somebody does again. A stream that is asked for meanwhile waits for that too.
const streams = new Set();
let away = false;
export function pauseStreams() {
  away = true;
  for (const s of streams) s.pause();
}
export function resumeStreams() {
  if (!away) return;
  away = false;
  for (const s of streams) s.resume();
}

// openStream opens /api/<path> and calls onEvent(name, data) and onState(state). The
// browser retries a dropped connection itself; when it gives up for good (readyState
// CLOSED, as after a 503 too_many_streams or shutting_down), a new stream is opened with
// backoff, 1 s doubling to 30 s, reset by a successful snapshot. States are connected,
// disconnected and snapshot_error; after snapshot_error no other state is reported until a
// later snapshot succeeds (E22). onReturn is called when the page is seen again after
// pauseStreams: the stream is open again, but what it said meanwhile is lost (a new stream's snapshot
// holds the newest rows, and never says what was deleted). It returns a close function.
export function openStream(onEvent, onState, path = "stream", onReturn = () => {}) {
  let es = null;
  let timer = null;
  let closed = false;
  let delay = firstDelay;
  let holdUntil = 0; // no reopen before this time, set by snapshot_error
  let snapshotFailed = false; // set by snapshot_error, cleared by the next successful snapshot
  // the connection state is not reported while a snapshot error stands (E22)
  const report = (state) => {
    if (!snapshotFailed) onState(state);
  };

  const reopenLater = () => {
    const wait = Math.max(delay, holdUntil - Date.now());
    delay = Math.min(delay * 2, maxDelay);
    timer = setTimeout(connect, wait);
  };

  function connect() {
    timer = null;
    if (closed) return;
    const cur = new EventSource(`/api/${path}`);
    es = cur;
    cur.onopen = () => report("connected");
    cur.onerror = () => {
      if (closed || es !== cur) return;
      report("disconnected");
      if (cur.readyState === EventSource.CLOSED) {
        cur.close();
        reopenLater();
      }
    };
    for (const name of STREAM_EVENTS) {
      cur.addEventListener(name, (e) => {
        if (closed || es !== cur) return;
        if (name === "snapshot_error") {
          holdUntil = Date.now() + snapshotRetry;
          snapshotFailed = true;
          onState("snapshot_error");
        } else {
          delay = firstDelay; // the snapshot arrived
          if (snapshotFailed) {
            snapshotFailed = false;
            onState("connected");
          }
        }
        let data;
        try {
          data = JSON.parse(e.data);
        } catch {
          return; // ignore a malformed event
        }
        onEvent(name, data); // a page that fails on it says so in the console
      });
    }
  }

  const drop = () => {
    if (timer) clearTimeout(timer);
    timer = null;
    if (es) es.close();
    es = null;
  };
  const stream = {
    pause: drop,
    resume() {
      delay = firstDelay;
      const wait = holdUntil - Date.now();
      if (wait > 0) timer = setTimeout(connect, wait);
      else connect();
      onReturn();
    },
  };
  streams.add(stream);
  if (!away) connect();
  return () => {
    closed = true;
    streams.delete(stream);
    drop();
  };
}
