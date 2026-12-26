import test from "node:test";
import assert from "node:assert/strict";
import { StubElement, all, byTag, installDom, textOf, withClass } from "./dom-stub.js";

// E16 through the real app.js and api.js: only the browser is stubbed, so the stream's
// error event travels the same path it does in a page.
installDom();
const nodes = new Map();
const byId = (id) => {
  if (!nodes.has(id)) nodes.set(id, new StubElement("div"));
  return nodes.get(id);
};
const streams = [];
const listeners = {};
// plans[path] is a queue of statuses answered before the stubbed reply; 200 means the reply.
// An entry may be an object {status, statusText, code, message} for an error with its own body.
const plans = {};
const asked = [];
class FakeEventSource {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSED = 2;
  readyState = FakeEventSource.OPEN;
  constructor(url) {
    this.url = url;
    streams.push(this);
  }
  addEventListener(name, fn) {
    (this.handlers ||= {})[name] = fn;
  }
  // emit delivers a named server event, as the browser does
  emit(name, data) {
    this.handlers[name]({ data: JSON.stringify(data) });
  }
  close() {
    this.readyState = FakeEventSource.CLOSED;
  }
}
const session = { id: "s1", title: "Seeded", client: "c", models: ["m"], first_at: "2026-01-01T00:00:00Z", last_at: "2026-01-01T00:01:00Z", exchange_count: 2, model_calls: 2, main_errors: 0, active: true, usage: {}, tool_states: {} };
// viewOf is the server's session view (spec 016) of the two calls above, one turn each.
const step = (n, id) => ({ n, exchange_id: id, at: "2026-01-01T00:00:0" + n + "Z", dur_ms: 1000, did: "wrote the answer", tools: [] });
const turn = (n, id, prompt) => ({ n, hash: `h${n}`, prompt, reminders: [], at: step(n, id).at, clock_ms: 1000, counts: { calls: 1 }, steps: [step(n, id)], hook_tools: [], loose: [] });
const viewOf = (title, active) => ({
  version: "v1",
  overview: { title, status: active ? { glyph: "●", word: "active" } : { glyph: "■", word: "ended" }, client: "c", key: "k", models: ["m"],
    time: {}, files: {}, commands: {}, sites: {}, context: {}, needs_look: [], tokens: {} },
  side_calls: [], between: [], turns: [turn(1, "a", "one"), turn(2, "b", "two")],
  files: { changed: [], read: [], searches: [], coverage: "" }, commands: { items: [], coverage: "" }, sites: { items: [], coverage: "" },
  context: { main: [], subs: [], coverage: "" },
});
// callOf is the server's call details (spec 017 T014) of call b, the second of two.
const callOf = (id) => ({
  n: 2, exchange_id: id, turn: 2,
  facts: { model: "m", dur_ms: 1000, start: "2026-01-01T00:00:02Z", stop: { word: "end turn" }, thread: { kind: "main", label: "main" }, ctx: 10 },
  context: { size: 10, delta: null, input: 10, cache_write: 0, cache_read: 0, output: 1 },
  saw: { first: false, carried: 0, new: 0, messages: [] }, thinking: false, response: { text: "", stop_reason: "" }, tools: [],
  health: { status: "200 OK", ok: true, items: [] },
  raw: { headers: `#/exchanges/${id}`, page: `#/exchanges/${id}` },
  nav: { index: 2, total: 2, prev: "a", next: "" },
});
const replies = {
  "/api/sessions/s1/view": viewOf("Seeded", true),
  "/api/sessions/s1/calls/b": callOf("b"),
};
Object.assign(document, {
  getElementById: byId,
  documentElement: Object.assign(new StubElement("html"), { scrollHeight: 0 }),
  createDocumentFragment: () => new StubElement("fragment"),
  createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
});
Object.assign(globalThis, {
  EventSource: FakeEventSource,
  window: { localStorage: null, addEventListener: (name, fn) => (listeners[name] ||= []).push(fn), scrollTo() {}, scrollY: 0, innerHeight: 0 },
  location: { hash: "#/sessions/s1/call/b", replace() {} },
  history: { back() {} },
  fetch: async (url) => {
    const path = String(url).split("?")[0];
    asked.push(String(url));
    const planned = plans[path]?.shift() ?? 200;
    const reply = typeof planned === "number" ? { status: planned } : planned;
    const status = reply.status;
    if (status !== 200) return { ok: false, status, statusText: reply.statusText ?? "Gateway Timeout", json: async () => ({ error: { code: reply.code, message: reply.message ?? "store timed out" } }) };
    const body = typeof replies[path] === "function" ? replies[path](String(url)) : replies[path];
    return { ok: Boolean(body), status: body ? 200 : 404, statusText: "not stubbed", json: async () => body };
  },
});

const settle = () => new Promise((r) => setImmediate(r));
// the live state is a dot and its word, both on screen (073 AC20); its tone is the dot's class
const liveDot = () => all(byId("shell-head")).find((e) => e.className.startsWith("live-dot"));
const liveText = () => withClass(byId("shell-head"), "live-word")[0].textContent;
const liveTone = () => liveDot().className;

test("droppedSessionStreamKeepsCallDialogAndHistoryAndShowsDisconnected", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  await import("../web/app.js");
  await settle();
  await settle();
  const page = byId("app");
  const dialog = withClass(page, "call-details")[0];
  const held = () => {
    assert.equal(dialog.open, true, "the call dialog stays open");
    assert.match(textOf(dialog), /Call #2/);
    assert.equal(withClass(page, "toc-item").length, 2, "the turns stay");
    assert.equal(withClass(page, "call-link").length, 2, "each turn's step keeps its call link");
  };
  const first = streams.at(-1);
  assert.equal(first.url, "/api/sessions/s1/stream?view=1");
  first.onopen();
  assert.equal(liveText(), "Live");
  assert.equal(liveTone(), "live-dot live-ok", "green while live");
  assert.ok(!withClass(byId("shell-head"), "live")[0].hidden);
  held();

  // the browser is retrying by itself
  first.readyState = FakeEventSource.CONNECTING;
  first.onerror();
  assert.equal(liveText(), "Reconnecting");
  assert.equal(liveTone(), "live-dot live-warn", "red while reconnecting");
  held();

  // the browser gave up: the page reopens the stream, and the view still holds meanwhile
  first.readyState = FakeEventSource.CLOSED;
  first.onerror();
  assert.equal(liveText(), "Reconnecting");
  held();
  const made = streams.length;
  t.mock.timers.tick(1000);
  assert.equal(streams.length, made + 1);
  streams.at(-1).onopen();
  assert.equal(liveText(), "Live");
  held();
});

// open s2 through the page's own hashchange handler, with the retry delay stubbed out.
async function openSession(sid, plan) {
  const delays = [];
  globalThis.__retryDelay = async (ms) => void delays.push(ms);
  const path = `/api/sessions/${sid}/view`;
  replies[path] = viewOf("Seeded", false);
  Object.assign(plans, plan(path));
  asked.length = 0;
  location.hash = `#/sessions/${sid}`;
  for (const fn of listeners.hashchange) fn();
  await settle();
  await settle();
  return { delays, path, text: () => textOf(byId("app")) };
}

test("retriesSessionLoadOnceAfter504", async () => {
  const r = await openSession("r1", (p) => ({ [p]: [504] }));
  assert.deepEqual(r.delays, [1000]);
  assert.equal(asked.filter((u) => u === r.path).length, 2, "the view is asked twice");
  assert.equal(withClass(byId("app"), "toc-item").length, 2, "the session shows");
  assert.doesNotMatch(r.text(), /building session|timed out/);
});

test("showsBuildingSessionWhileWaitingToRetry", async () => {
  let release;
  const held = new Promise((res) => (release = res));
  globalThis.__retryDelay = () => held;
  replies["/api/sessions/r4/view"] = viewOf("Seeded", false);
  plans["/api/sessions/r4/view"] = [504];
  location.hash = "#/sessions/r4";
  for (const fn of listeners.hashchange) fn();
  await settle();
  assert.match(textOf(byId("app")), /building session…/);
  release();
  await settle();
  await settle();
  assert.doesNotMatch(textOf(byId("app")), /building session/);
});

// a session the server does not have: the story says so, the rail stops loading, and the
// page offers a way back to the list
// spec 066 E18: a cleanup deleted the session while its tab was hidden, so the page heard nothing
test("aSessionDeletedWhileItsTabWasHiddenSaysNotFound", async () => {
  replies["/api/sessions/old/view"] = viewOf("Old one", true);
  plans["/api/sessions/old"] = [{ status: 500, statusText: "Internal Server Error", code: "store_error" }];
  location.hash = "#/sessions/old";
  for (const fn of listeners.hashchange) fn();
  await settle();
  await settle();
  const failed = { error: { code: "store_error", message: "the store could not be read" } };
  streams.at(-1).emit("snapshot_error", failed);
  await settle();
  await settle();
  assert.match(textOf(byId("app")), /Live snapshot failed: the store could not be read/);
  assert.match(textOf(byId("app")), /Old one/, "a store that cannot be read is not a deleted session: the page stays");
  delete replies["/api/sessions/old/view"];
  streams.at(-1).emit("snapshot_error", failed);
  for (let i = 0; i < 4; i++) await settle();
  assert.match(textOf(byId("app")), /This session is not here/);
  assert.doesNotMatch(textOf(withClass(byId("app"), "sp-failed")[0]), /Old one/);
  assert.equal(withClass(byId("app"), "sp-body")[0].hidden, true, "the old session is out of sight");
});

test("aMissingSessionSaysNotFoundWithALinkBackAndNoSpinner", async () => {
  const path = "/api/sessions/gone/view";
  plans[path] = [{ status: 404, statusText: "Not Found", code: "not_found", message: "no such session" }];
  asked.length = 0;
  location.hash = "#/sessions/gone";
  for (const fn of listeners.hashchange) fn();
  await settle();
  await settle();
  const app = byId("app");
  assert.match(textOf(app), /This session is not here/);
  assert.match(textOf(app), /A cleanup may have deleted it, or the address is wrong\./);
  const link = all(app).find((e) => e.tagName === "a" && textOf(e).trim() === "All sessions");
  assert.ok(link, "a link back to the list");
  assert.equal(link.href, "#/");
  assert.equal(withClass(app, "loading").length, 0, "no skeleton remains");
  assert.doesNotMatch(textOf(app), /Loading turns|Loading the session|building session/);
  assert.equal(asked.filter((u) => u === path).length, 1, "a 404 is not retried");
});

// 073 AC20: the top bar's word is true on every page, so a session that is over, gone or could
// not be read holds a stream too, and only one.
test("aSessionThatIsNotRunningStillSaysWhetherTheGatewayIsThere", async () => {
  const open = () => streams.filter((s) => s.readyState !== FakeEventSource.CLOSED);
  const show = async (hash) => {
    location.hash = hash;
    for (const fn of listeners.hashchange) fn();
    for (let i = 0; i < 4; i++) await settle();
  };
  replies["/api/sessions/over/view"] = viewOf("Over", false);
  plans["/api/sessions/nowhere/view"] = [{ status: 404, statusText: "Not Found", code: "not_found", message: "no such session" }];
  plans["/api/sessions/unread/view"] = [{ status: 500, statusText: "Internal Server Error", message: "store broke" }];
  for (const id of ["over", "nowhere", "unread"]) {
    await show(`#/sessions/${id}`);
    assert.equal(open().length, 1, `${id}: one stream`);
    assert.match(open()[0].url, /\/api\/stream$/, `${id}: the stream of a page with nothing to update`);
  }
  // "Try again" reads the session again and does not leave a second stream behind
  replies["/api/sessions/unread/view"] = viewOf("Read now", true);
  all(byId("app")).find((e) => e.tagName === "button" && textOf(e) === "Try again").fire("click");
  for (let i = 0; i < 4; i++) await settle();
  assert.match(textOf(byId("app")), /Read now/);
  assert.equal(open().length, 1);
  assert.match(open()[0].url, /\/api\/sessions\/unread\/stream/);
});

// "Ended" is five quiet minutes, so an open page can see its session go on: it then updates live.
// While the session is still being read there is a stream too, so "Live" is never only a word.
test("aSessionThatGoesOnIsFollowedAgain", async () => {
  const open = () => streams.filter((s) => s.readyState !== FakeEventSource.CLOSED);
  const show = async (n) => {
    for (const fn of listeners.hashchange) fn();
    for (let i = 0; i < n; i++) await settle();
  };
  replies["/api/sessions/pause/view"] = viewOf("Paused", false);
  location.hash = "#/sessions/pause";
  await show(0);
  assert.deepEqual(open().map((s) => s.url), ["/api/stream"], "while it loads");
  for (let i = 0; i < 4; i++) await settle();
  open()[0].emit("session", { id: "other", active: true });
  open()[0].emit("session", { id: "pause", active: false });
  assert.deepEqual(open().map((s) => s.url), ["/api/stream"], "another session, or this one still over");
  open()[0].emit("session", { id: "pause", active: true });
  assert.deepEqual(open().map((s) => s.url), ["/api/sessions/pause/stream?view=1"]);
  open()[0].emit("view", viewOf("Going on", true));
  assert.match(textOf(byId("app")), /Going on/);
});

test("aServerErrorShowsItsMessageAndNoTurnsSkeleton", async () => {
  const path = "/api/sessions/broken/view";
  plans[path] = [{ status: 500, statusText: "Internal Server Error", message: "store broke" }];
  asked.length = 0;
  location.hash = "#/sessions/broken";
  for (const fn of listeners.hashchange) fn();
  await settle();
  await settle();
  const app = byId("app");
  assert.match(textOf(app), /store broke/);
  assert.equal(withClass(app, "loading").length, 0, "no skeleton remains");
  assert.doesNotMatch(textOf(app), /Loading turns/);
  assert.match(textOf(app), /Could not load this session/);
  assert.ok(all(app).some((e) => e.tagName === "button" && textOf(e) === "Try again"), "it can be read again");
  assert.equal(withClass(app, "sp-body")[0].hidden, true, "no tabs and no turn list beside it");
  assert.equal(asked.filter((u) => u === path).length, 1, "a 500 is not retried");
});

test("secondFailureShowsTheError", async () => {
  const r = await openSession("r2", (p) => ({ [p]: [504, 504] }));
  assert.deepEqual(r.delays, [1000]);
  assert.equal(asked.filter((u) => u === r.path).length, 2, "one retry only");
  assert.match(r.text(), /store timed out/);
  assert.doesNotMatch(r.text(), /building session/);
});

// A call's details get the same single retry on 504 as the session's view: the server
// answers 504 while a build runs past its store timeout, and a second later the cached
// build serves it (013 manual check, F9).
async function openCall(sid, plan) {
  const delays = [];
  globalThis.__retryDelay = async (ms) => void delays.push(ms);
  const path = `/api/sessions/${sid}`;
  replies[`${path}/view`] = viewOf("Seeded", false);
  replies[`${path}/calls/b`] = callOf("b");
  plans[`${path}/calls/b`] = plan;
  asked.length = 0;
  location.hash = `#/sessions/${sid}/call/b`;
  for (const fn of listeners.hashchange) fn();
  for (let i = 0; i < 8; i++) await settle();
  const dialog = withClass(byId("app"), "call-details")[0];
  return { delays, text: () => textOf(dialog), detailAsks: () => asked.filter((u) => u.startsWith(`${path}/calls/b`)).length };
}

test("callDetailRetriesOnceAfter504", async () => {
  const r = await openCall("d1", [504]);
  assert.deepEqual(r.delays, [1000]);
  assert.equal(r.detailAsks(), 2, "the details are asked twice");
  assert.doesNotMatch(r.text(), /unavailable/);
  assert.match(r.text(), /Call #2/);
});

test("callDetailSecond504ShowsTheReason", async () => {
  const r = await openCall("d2", [504, 504]);
  assert.deepEqual(r.delays, [1000]);
  assert.equal(r.detailAsks(), 2, "one retry only");
  assert.match(r.text(), /Could not load the call details .*store timed out\./s);
});

// E3: a URL naming a call the session does not have shows the "no such call" note and no
// dialog; the next call URL clears the note and opens its call.
test("noSuchCallNoteClearsOnTheNextCall", async () => {
  const path = "/api/sessions/m1";
  replies[`${path}/view`] = viewOf("Seeded", false);
  replies[`${path}/calls/b`] = callOf("b");
  location.hash = "#/sessions/m1/call/zzz";
  for (const fn of listeners.hashchange) fn();
  for (let i = 0; i < 8; i++) await settle();
  const app = byId("app");
  assert.match(textOf(app), /No such call in this session\./);
  assert.equal(withClass(app, "call-details")[0].open, false, "no dialog");
  location.hash = "#/sessions/m1/call/b";
  for (const fn of listeners.hashchange) fn();
  for (let i = 0; i < 8; i++) await settle();
  assert.doesNotMatch(textOf(app), /No such call/);
  assert.match(textOf(withClass(app, "call-details")[0]), /Call #2/);
});

// AC12: the ungrouped exchanges page sits in the sessions list's column with its title and
// labelled counts, its rows in a card with glyph-and-word statuses and labelled tokens, and
// the breadcrumb back to Sessions.
test("ungroupedPageUsesLabelsAndBreadcrumb", async () => {
  const u = (v) => ({ value: v, unreported: 0 });
  replies["/api/ungrouped"] = {
    items: [
      { id: "x1", client: "unknown", models: ["m1"], first_at: "2026-01-01T00:00:00Z", errors: 0, title: "hello", usage: { input: u(120), output: u(12), cache_read: u(0) } },
      { id: "x2", client: "unknown", models: ["m1"], first_at: "2026-01-01T00:01:00Z", errors: 1, title: "", usage: { input: u(null), output: u(null), cache_read: u(null) } },
    ],
    next_after: null,
  };
  location.hash = "#/ungrouped";
  for (const fn of listeners.hashchange) fn();
  for (let i = 0; i < 6; i++) await settle();
  const app = byId("app");
  const page = withClass(app, "page")[0];
  assert.ok(page, "the page sits in the list's column");
  assert.equal(byTag(page, "h1")[0].textContent, "Calls not tied to a session");
  const rows = withClass(page, "status").filter((c) => c.tagName === "td").map((c) => textOf(c).replace(/\s+/g, " ").trim());
  assert.deepEqual(rows, ["✓ ok", "✗ failed"]);
  const tokens = withClass(page, "tokens").filter((c) => c.tagName === "td").map((c) => textOf(c).trim());
  assert.deepEqual(tokens, ["120 in · 12 out", "— in · — out"], "a count that is not known is never 0");
  assert.deepEqual(withClass(page, "tokens").filter((c) => c.tagName === "td").map((c) => c.title), ["cache write — · cache read 0", "cache write — · cache read —"], "the cache is on the hover");
  const links = withClass(page, "stitle").map((a) => [a.textContent, a.href]);
  assert.deepEqual(links, [["hello", "#/exchanges/x1"], ["no prompt captured", "#/exchanges/x2"]]);
  const crumbs = textOf(withClass(page, "crumbs")[0]).replace(/\s+/g, " ").trim();
  assert.equal(crumbs, "Sessions /", "the page's heading says which page it is; the crumb is the way back");
});

// 073 AC13, D21: when another page of the calls does not load, the rows on screen stay and the
// pager says so; pressing it again asks for the same page.
test("anotherPageOfUngroupedCallsThatFailsKeepsTheRows", async () => {
  const u = { value: 1, unreported: 0 };
  const item = (id, title) => ({ id, client: "unknown", models: ["m1"], first_at: "2026-01-01T00:00:00Z", errors: 0, title, usage: { input: u, output: u, cache_read: u } });
  replies["/api/ungrouped"] = { items: [item("x1", "first page")], next_after: "p2" };
  location.hash = "#/";
  for (const fn of listeners.hashchange) fn();
  location.hash = "#/ungrouped";
  for (const fn of listeners.hashchange) fn();
  for (let i = 0; i < 6; i++) await settle();
  const page = withClass(byId("app"), "ungrouped-page")[0];
  const [, next] = byTag(withClass(page, "pager")[0], "button");
  const words = () => textOf(page).replace(/\s+/g, " ");
  plans["/api/ungrouped"] = [{ status: 500, statusText: "Internal Server Error", message: "store broke" }];
  next.fire("click");
  for (let i = 0; i < 4; i++) await settle();
  assert.match(words(), /first page/, "the rows stay");
  assert.match(words(), /Page 1 .*Could not load page 2: store broke/);
  replies["/api/ungrouped"] = { items: [item("x2", "second page")], next_after: null };
  next.fire("click");
  for (let i = 0; i < 4; i++) await settle();
  assert.match(words(), /second page/);
  assert.doesNotMatch(words(), /Could not load/);
  assert.match(words(), /Page 2/);
});

// AC12, research D43: the full exchange page sits in the sessions list's column, titled with
// its call's number, its status as glyph and word and its facts labelled; the breadcrumb
// names its session and call, or the calls not tied to one for a call no session claims; the call
// dialog's Headers link (#/exchanges/{id}/headers) lands on the request headers.
test("exchangePageUsesLabelsAndBreadcrumb", async () => {
  const base = { method: "POST", path: "/v1/messages", protocol: "test", client: "c", stream: false, parse: "ok", started_at: "2026-01-01T00:00:00Z", ended_at: "2026-01-01T00:00:01Z", ttfb_ms: 120, duration_ms: 1000, request_body_stored: true, response_body_stored: true, request_headers: { "X-Test-Key": ["[REDACTED]"] }, response_headers: {} };
  replies["/api/exchanges/x1"] = { ...base, id: "x1", status: 200, status_word: "200 OK", model: "m1", session_id: "s1", session_title: "Seeded", call_n: 2, usage: { has_usage: true, input: 42, output: 7, cache_write: 0, cache_read: null } };
  replies["/api/exchanges/x2"] = { ...base, id: "x2", status: 500, status_word: "500 Internal Server Error", client: "unknown", usage: null };
  const go = async (hash) => {
    location.hash = hash;
    for (const fn of listeners.hashchange) fn();
    for (let i = 0; i < 6; i++) await settle();
  };
  const crumbs = () => withClass(byId("app"), "crumbs")[0];
  await go("#/exchanges/x1/headers");
  const page = withClass(byId("app"), "exchange-page")[0];
  assert.ok(page && page.className.split(" ").includes("page"), "the sessions list's column");
  assert.equal(textOf(crumbs()).replace(/\s+/g, " ").trim(), "Sessions / Seeded /", "no crumb repeats the Call #2 heading");
  assert.equal(all(crumbs()).find((e) => e.tagName === "a" && e.textContent === "Seeded").href, "#/sessions/s1");
  const flat = (e) => textOf(e).replace(/\s+/g, " ").trim();
  const head = withClass(page, "title-row")[0];
  assert.match(textOf(head), /Call #2/);
  assert.equal(flat(withClass(head, "chip ok")[0] || withClass(head, "ok")[0]), "✓ 200 OK");
  const facts = withClass(page, "fact").map(flat);
  assert.deepEqual(facts, ["42 tokens in", "7 tokens out", "0 cache write", "— cache read", "0.1s to the first byte", "1.0s in all"]);
  assert.ok(!byTag(page, "dt").some((d) => /^Read by/.test(d.textContent)), "a call that was read without trouble says nothing about it");
  const headers = all(page).find((c) => c.id === "headers");
  assert.equal(headers.tagName, "details");
  assert.equal(textOf(all(headers).find((e) => e.tagName === "summary")), "Request headers (1)");
  assert.equal(headers.open, true, "the Headers link opens the folded request headers");
  assert.equal(globalThis.document.activeElement, headers, "the Headers link lands on the request headers");
  assert.match(textOf(page), /\[REDACTED\]/);
  const tops = [];
  window.scrollTo = (x, y) => tops.push([x, y]);
  await go("#/exchanges/x2");
  assert.deepEqual(tops[0], [0, 0], "another page starts at its top");
  assert.equal(textOf(crumbs()).replace(/\s+/g, " ").trim(), "Sessions / Calls not tied to a session /");
  const page2 = withClass(byId("app"), "exchange-page")[0];
  assert.match(textOf(withClass(page2, "title-row")[0]), /Call/);
  assert.equal(flat(withClass(page2, "bad")[0]), "✗ 500 Internal Server Error");
  assert.equal(flat(withClass(page2, "fact")[0]), "— tokens, not a model call");
});

// spec 070: what a cleanup deleted leaves the Files page, wherever the cleanup was run.
test("aCleanupElsewhereIsReadAgainByTheFilesPage", async () => {
  const file = (name) => ({ path: `/w/${name}`, name, folder: "/w", changes: 1, sessions: 1, last_at: "2026-01-01T00:00:00Z", last_change: "modified" });
  replies["/api/files"] = { items: [file("a.go"), file("b.go")], total: 2, next_after: null };
  location.hash = "#/files";
  for (const fn of listeners.hashchange) fn();
  await settle();
  await settle();
  assert.equal(withClass(byId("app"), "files-row").length, 2);
  replies["/api/files"] = { items: [file("b.go")], total: 1, next_after: null };
  streams.at(-1).emit("pruned", {});
  await settle();
  await settle();
  assert.equal(withClass(byId("app"), "files-row").length, 1);
  const last = streams.at(-1);
  location.hash = "#/sessions/s1";
  for (const fn of listeners.hashchange) fn();
  await settle();
  assert.equal(last.readyState, FakeEventSource.CLOSED, "the page left gives its stream back");
});
