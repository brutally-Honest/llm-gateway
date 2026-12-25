import test from "node:test";
import assert from "node:assert/strict";
import { getBody, getJSON, openStream, pauseStreams, resumeStreams, STREAM_EVENTS, UNREACHABLE } from "../web/api.js";

test("the stream listens for hooks, entries, exchange, session, effects, view, snapshot_error and pruned", () => {
  assert.deepEqual([...STREAM_EVENTS].sort(), ["effects", "entries", "exchange", "hooks", "pruned", "session", "snapshot_error", "view"]);
});

// withFetch puts fake in place of fetch for the call fn makes, and restores the real one after.
async function withFetch(fake, fn) {
  const orig = globalThis.fetch;
  globalThis.fetch = fake;
  try {
    await fn();
  } finally {
    globalThis.fetch = orig;
  }
}

const unreachableErr = (err) => {
  assert.equal(err.message, "The gateway is not answering.");
  assert.equal(err.message, UNREACHABLE);
  assert.equal(err.code, "unreachable");
  return true;
};

test("getJSON turns a network failure into the unreachable error and keeps the cause", async () => {
  const cause = new TypeError("Failed to fetch");
  await withFetch(async () => { throw cause; }, async () => {
    await assert.rejects(getJSON("health"), (err) => unreachableErr(err) && err.cause === cause);
  });
});

test("getJSON turns an OK reply that is not complete JSON into the unreachable error", async () => {
  const cause = new SyntaxError("Failed to execute 'json' on 'Response': Unexpected end of JSON input");
  const res = { ok: true, status: 200, statusText: "OK", json: async () => { throw cause; } };
  await withFetch(async () => res, async () => {
    await assert.rejects(getJSON("sessions"), (err) => unreachableErr(err) && err.cause === cause);
  });
});

test("getJSON keeps the API's error message on a non-OK reply", async () => {
  const res = { ok: false, status: 404, statusText: "Not Found", json: async () => ({ error: { message: "session not found" } }) };
  await withFetch(async () => res, async () => {
    await assert.rejects(getJSON("sessions/x"), { message: "session not found", status: 404 });
  });
});

test("getJSON on a non-OK reply with no JSON and no status text is the unreachable error, with its status", async () => {
  const res = { ok: false, status: 502, statusText: "", json: async () => { throw new SyntaxError("x"); } };
  await withFetch(async () => res, async () => {
    await assert.rejects(getJSON("sessions"), (err) => unreachableErr(err) && err.status === 502);
  });
});

test("getJSON resolves to the parsed JSON on an OK reply", async () => {
  const res = { ok: true, status: 200, statusText: "OK", json: async () => ({ items: [1, 2] }) };
  await withFetch(async () => res, async () => {
    assert.deepEqual(await getJSON("sessions"), { items: [1, 2] });
  });
});

test("getBody turns a network failure into the unreachable error", async () => {
  await withFetch(async () => { throw new TypeError("Failed to fetch"); }, async () => {
    await assert.rejects(getBody("ex1", "request"), unreachableErr);
  });
});

test("getBody turns an OK reply whose text cannot be read into the unreachable error", async () => {
  const res = { ok: true, status: 200, statusText: "OK", headers: { get: () => null }, text: async () => { throw new TypeError("body cut off"); } };
  await withFetch(async () => res, async () => {
    await assert.rejects(getBody("ex1", "request"), unreachableErr);
  });
});

// spec 066 AC14, AC15: a page that is left gives its connection back; shown again, it opens a
// new one, once, and says so to the page
test("aPausedStreamHoldsNothingAndOpensAgainOnce", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  const made = [];
  const before = globalThis.EventSource;
  globalThis.EventSource = class {
    static CLOSED = 2;
    readyState = 1;
    on = {};
    constructor(url) {
      this.url = url;
      made.push(this);
    }
    addEventListener(name, fn) {
      this.on[name] = fn;
    }
    close() {
      this.readyState = 2;
    }
  };
  t.after(() => (globalThis.EventSource = before));
  const openNow = () => made.filter((s) => s.readyState !== 2).length;
  let returns = 0;
  const seen = [];
  const close = openStream((name) => seen.push(name), () => {}, "stream", () => returns++);
  resumeStreams();
  assert.deepEqual([made.length, returns], [1, 0], "a page that was never left opens nothing more");

  pauseStreams();
  assert.equal(openNow(), 0);
  made[0].on.session({ data: "{}" });
  assert.deepEqual(seen, [], "a closed stream's last event is not heard");
  resumeStreams();
  resumeStreams();
  assert.deepEqual([made.length, openNow(), returns], [2, 1, 1]);

  // left while it waits to open again: the wait ends too
  made[1].readyState = 2;
  made[1].onerror();
  pauseStreams();
  t.mock.timers.tick(60000);
  assert.equal(made.length, 2, "nothing opens while the page is away");
  resumeStreams();
  assert.equal(made.length, 3);

  // the server asked for 30 s of rest after a failed snapshot: coming back does not cut it short
  made[2].on.snapshot_error({ data: "{}" });
  pauseStreams();
  t.mock.timers.tick(10000);
  resumeStreams();
  assert.equal(openNow(), 0);
  t.mock.timers.tick(20000);
  assert.equal(openNow(), 1);

  close();
  assert.equal(openNow(), 0);
  pauseStreams();
  resumeStreams();
  assert.equal(openNow(), 0, "a stream that was closed for good stays closed");

  // a stream asked for while nobody sees the page waits until somebody does
  pauseStreams();
  const n = made.length;
  const closeLate = openStream(() => {}, () => {});
  assert.equal(made.length, n);
  resumeStreams();
  assert.deepEqual([made.length, openNow()], [n + 1, 1]);
  closeLate();
});
