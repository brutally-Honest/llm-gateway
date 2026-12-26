import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { StubElement, all, byTag, installDom, textOf, withClass } from "./dom-stub.js";

// Spec 029 through the real app.js, api.js and pages: only the browser is stubbed. The
// server's filtering is the server's (Go tests); here the page must send kind, q and after,
// keep them in the URL, drop old answers, say what an empty page means, merge live events
// and show a skeleton while each part loads.
installDom();
const nodes = new Map();
const byId = (id) => {
  if (!nodes.has(id)) nodes.set(id, new StubElement("div"));
  return nodes.get(id);
};
// the stub has no selectors; app.js asks for "input" and the page for the selected row
StubElement.prototype.querySelector = function (sel) {
  if (sel === "input") return byTag(this, "input")[0] || null;
  if (sel === "tr.selected") return withClass(this, "selected")[0] || null;
  return null;
};
const streams = [];
const listeners = {};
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
  emit(name, data) {
    this.handlers[name]({ data: JSON.stringify(data) });
  }
  close() {
    this.readyState = FakeEventSource.CLOSED;
  }
}

// the sessions endpoint: every request is recorded; serve(params) answers it (a promise
// holds the answer back), or null for 404
const sessionReqs = [];
let serve = () => ({ items: [], next_after: null, total: 0, scanned: 0 });
const other = { "/api/today": { sessions: 0, calls: 0, changed: 0 }, "/api/time": { sessions: 0, turns: 0, clock_ms: 0, model_ms: 0, tools_ms: 0, waiting_ms: 0 }, "/api/ungrouped": { items: [], next_after: null } };
const replies = {};
const todayReqs = []; // every /api/today request
const todayAt = []; // the virtual time of each, ms since the test's start
let todayInFlight = 0; // /api/today requests asked and not yet answered
let todayMaxInFlight = 0;
let todayServe = null; // (n) => body for the n-th /api/today request (1-based), awaited; else the stub
let virtualMs = 0;
const holds = {}; // path -> promise to wait for before answering
let hash = "#/";
const entries = []; // every hash assigned or replaced, to tell a new entry from a replacement
const location = {
  get hash() {
    return hash;
  },
  set hash(v) {
    entries.push(["push", v]);
    hash = v;
    for (const fn of listeners.hashchange) fn();
  },
  replace() {},
};
const history = {
  state: null,
  back() {},
  replaceState(_s, _t, url) {
    entries.push(["replace", url]);
    hash = url; // no hashchange: replaceState does not fire one
  },
};
const docListeners = {}; // document.addEventListener, for visibilitychange (spec 043)
Object.assign(document, {
  hidden: false,
  addEventListener: (name, fn) => (docListeners[name] ||= []).push(fn),
  getElementById: byId,
  documentElement: Object.assign(new StubElement("html"), { scrollHeight: 0 }),
  createDocumentFragment: () => new StubElement("fragment"),
  createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
});
Object.assign(globalThis, {
  EventSource: FakeEventSource,
  window: { localStorage: null, addEventListener: (name, fn) => (listeners[name] ||= []).push(fn), scrollTo() {}, scrollY: 0, innerHeight: 0 },
  location,
  history,
  fetch: async (url) => {
    const [path, qs] = String(url).split("?");
    if (path === "/api/sessions") {
      const params = new URLSearchParams(qs || "");
      sessionReqs.push(params);
      const body = await serve(params);
      // { __network: true } fails the request the way a stopped gateway does
      if (body && body.__network) throw new TypeError("Failed to fetch");
      // { __status, message } answers with that status and an error message (a 504, say)
      if (body && body.__status) return { ok: false, status: body.__status, statusText: "nope", json: async () => ({ error: { message: body.message } }) };
      return { ok: body !== null, status: body ? 200 : 500, statusText: "boom", json: async () => (body || { error: { message: "store boom" } }) };
    }
    if (path === "/api/today") {
      todayReqs.push(String(url));
      todayAt.push(virtualMs);
      todayMaxInFlight = Math.max(todayMaxInFlight, ++todayInFlight);
      try {
        if (todayServe) {
          const served = await todayServe(todayReqs.length);
          return { ok: true, status: 200, statusText: "", json: async () => served };
        }
        if (holds[path]) await holds[path];
      } finally {
        todayInFlight--;
      }
    } else if (holds[path]) await holds[path];
    const body = replies[path] === undefined ? other[path] : replies[path];
    if (body && body.__status) return { ok: false, status: body.__status, statusText: "nope", json: async () => ({ error: { code: body.code, message: body.message } }) };
    return { ok: Boolean(body), status: body ? 200 : 404, statusText: "not stubbed", json: async () => body };
  },
});

const settle = async () => {
  for (let i = 0; i < 6; i++) await new Promise((r) => setImmediate(r));
};
const sess = (id, title, last_at, o = {}) => ({ id, title, client: "c", models: ["m"], first_at: "2026-01-01T00:00:00Z", last_at, exchange_count: 1, model_calls: 1, main_errors: 0, active: false, usage: {}, tool_states: {}, ...o });
const stamp = (n) => `2026-01-01T00:${String(n).padStart(2, "0")}:00Z`;
const page = () => withClass(byId("app"), "sessions-page")[0];
const ids = () => byTag(byId("app"), "tr").filter((r) => r.dataset && r.dataset.id).map((r) => r.dataset.id);
const text = () => textOf(byId("app"));
const firstRunShown = () => !withClass(byId("app"), "sl-first")[0].hidden;
const input = () => byTag(page(), "input")[0];
const group = (name) => withClass(page(), "seg-group").find((g) => g.attrs["aria-label"] === name);
const kindBtn = (label) => byTag(group("Show"), "button").find((b) => b.textContent === label);
const pagerEl = () => withClass(byId("app"), "pager")[0];
const PREV = "‹ Previous";
const NEXT = "Next ›";
const pagerBtn = (label) => byTag(pagerEl(), "button").find((b) => b.textContent === label);
const pagerLabel = () => textOf(withClass(pagerEl(), "pg-label")[0]);
const box = () => withClass(page(), "sp-list")[0];
const rows = (from, n) => Array.from({ length: n }, (_, i) => sess(`r${from + i}`, `row ${from + i}`, `2026-01-01T01:00:00.${String(999 - from - i).padStart(3, "0")}Z`));
const skeletons = () => withClass(byId("app"), "skel");
const lastReq = () => sessionReqs.at(-1);
const key = (k) => listeners.keydown.at(-1)({ key: k, preventDefault() {} });
const reqObj = (p) => Object.fromEntries(p.entries());
const deferred = () => {
  let resolve;
  const promise = new Promise((r) => (resolve = r));
  return { promise, resolve };
};

// start boots the app once, at #/ ; later tests move around with go().
let booted = false;
async function boot(t) {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  // app.js keeps its timers' handles between tests; a handle left pending would clear an
  // unrelated timer of the next test's clock, so each test runs its clock out first
  t.after(() => t.mock.timers.tick(60000));
  if (!booted) {
    booted = true;
    await import("../web/app.js");
  }
}
// go navigates as the browser does (a hash change), leaving the list first so each test
// starts a fresh list.
async function go(h) {
  hash = h;
  for (const fn of listeners.hashchange) fn();
  await settle();
}
async function fresh(t, h = "#/", answer) {
  await boot(t);
  await go("#/ungrouped");
  serve = answer || (() => ({ items: [], next_after: null, total: 0, scanned: 0 }));
  sessionReqs.length = 0;
  entries.length = 0;
  await go(h);
}

test("firstLoadAsksForPageOneAndShowsASkeletonUntilItArrives", async (t) => {
  // the app's own first load at #/, answered only when the gate opens
  const gate = deferred();
  serve = async () => {
    await gate.promise;
    return { items: [sess("a", "alpha", stamp(2)), sess("b", "beta", stamp(1))], next_after: "t1", total: 90, scanned: 2 };
  };
  await boot(t);
  assert.deepEqual(reqObj(lastReq()), {}, "no kind, q, after or limit on the first page of an unfiltered list");
  assert.match(text(), /Loading sessions…/);
  assert.ok(skeletons().length > 0, "the skeleton shows");
  assert.ok(skeletons().every((s) => s.attrs["aria-hidden"] === "true"));
  assert.ok(all(page()).some((e) => e.attrs.role === "status" && /Loading sessions…/.test(textOf(e))), "the status line stays for screen readers");
  gate.resolve();
  await settle();
  assert.deepEqual(ids(), ["a", "b"]);
  assert.equal(skeletons().length, 0, "replaced by the rows");
  assert.doesNotMatch(text(), /Loading sessions…/);
});

test("firstLoadErrorReplacesTheSkeleton", async (t) => {
  await fresh(t, "#/", () => null);
  assert.match(text(), /store boom/);
  assert.equal(skeletons().length, 0);
  assert.doesNotMatch(text(), /Loading sessions…/);
});

test("kindClickIsAHistoryEntryAndSendsKindToTheServer", async (t) => {
  await fresh(t, "#/", () => ({ items: [sess("a", "alpha", stamp(2))], next_after: null, total: 5, scanned: 5 }));
  const root = page();
  const streamsBefore = streams.length;
  const gate = deferred();
  serve = async (p) => {
    await gate.promise;
    return { items: [sess("act", "active one", stamp(3), { active: true })], next_after: null, total: 5, scanned: 5 };
  };
  kindBtn("Active").fire("click");
  await settle();
  assert.deepEqual(entries, [["push", "#/?kind=active"]], "a new history entry");
  assert.deepEqual(reqObj(lastReq()), { kind: "active" }, "kind is sent, q is not when empty");
  assert.equal(kindBtn("Active").attrs["aria-pressed"], "true", "the picked button changes at once");
  assert.equal(skeletons().length, 0, "no grey row");
  assert.deepEqual(ids(), ["a"], "the old rows stay until the answer is here");
  gate.resolve();
  await settle();
  assert.deepEqual(ids(), ["act"]);
  assert.equal(skeletons().length, 0);
  assert.equal(kindBtn("Active").attrs["aria-pressed"], "true");
  assert.equal(kindBtn("All").attrs["aria-pressed"], "false");
  assert.equal(page(), root, "the page is not rebuilt");
  assert.equal(streams.length, streamsBefore, "the stream is not restarted");
});

test("typingSettlesThenReplacesTheEntryAndReloads", async (t) => {
  await fresh(t, "#/?kind=look", () => ({ items: [sess("a", "alpha", stamp(2))], next_after: null, total: 3, scanned: 3 }));
  assert.equal(kindBtn("Needs a look").attrs["aria-pressed"], "true", "the picker follows the URL");
  sessionReqs.length = 0;
  const box = input();
  box.focus();
  for (const v of ["f", "fo", "foo bar"]) {
    box.value = v;
    box.fire("input");
    t.mock.timers.tick(100);
  }
  await settle();
  assert.equal(sessionReqs.length, 0, "nothing is sent while typing");
  assert.deepEqual(entries, []);
  t.mock.timers.tick(300);
  await settle();
  assert.deepEqual(entries, [["replace", "#/?kind=look&q=foo%20bar"]], "one replacement, no new entry");
  assert.equal(sessionReqs.length, 1, "one request once typing settles");
  assert.deepEqual(reqObj(lastReq()), { kind: "look", q: "foo bar" });
  assert.equal(input(), box, "the box is the same one");
  assert.equal(document.activeElement, box, "and it keeps its focus");
  assert.equal(box.value, "foo bar");
});

test("escClearsTheSearchAndTheUrl", async (t) => {
  await fresh(t, "#/?q=zed");
  assert.equal(input().value, "zed");
  sessionReqs.length = 0;
  input().fire("keydown", { key: "Escape" });
  await settle();
  assert.equal(input().value, "");
  assert.deepEqual(entries, [["replace", "#/"]]);
  assert.deepEqual(reqObj(lastReq()), {});
});

test("backRestoresKindAndSearchAndLoadsPageOne", async (t) => {
  const answer = (p) => ({ items: [sess("x", `for ${p.get("kind") || "all"} ${p.get("q") || ""}`, stamp(1))], next_after: null, total: 4, scanned: 4 });
  await fresh(t, "#/", answer);
  kindBtn("No model calls").fire("click");
  await settle();
  input().value = "needle";
  input().fire("input");
  t.mock.timers.tick(300);
  await settle();
  assert.equal(hash, "#/?kind=hooks&q=needle");
  const root = page();
  const box = input();
  sessionReqs.length = 0;
  // Back: the entry before the replaced one, #/?kind=hooks
  await go("#/?kind=hooks");
  assert.deepEqual(reqObj(lastReq()), { kind: "hooks" });
  assert.equal(box.value, "", "the box follows the URL");
  assert.equal(kindBtn("No model calls").attrs["aria-pressed"], "true");
  // Back again: #/
  await go("#/");
  assert.deepEqual(reqObj(lastReq()), {});
  assert.equal(kindBtn("All").attrs["aria-pressed"], "true");
  // Forward, and a link with a search and an unknown kind
  await go("#/?kind=bogus&q=a%26b");
  assert.deepEqual(reqObj(lastReq()), { q: "a&b" }, "an unknown kind reads as all");
  assert.equal(box.value, "a&b");
  assert.equal(page(), root, "the page is kept across all of it");
  // a hashchange to the same state loads nothing again
  const n = sessionReqs.length;
  await go("#/?q=a%26b");
  assert.equal(sessionReqs.length, n);
});

test("anOlderQueryAnswerIsDropped", async (t) => {
  await fresh(t);
  sessionReqs.length = 0;
  const first = deferred();
  const second = deferred();
  serve = async (p) => {
    const q = p.get("q");
    if (q === "a") {
      await first.promise;
      return { items: [sess("old", "answer for a", stamp(1))], next_after: null, total: 2, scanned: 2 };
    }
    await second.promise;
    return { items: [sess("new", "answer for ab", stamp(2))], next_after: null, total: 2, scanned: 2 };
  };
  input().value = "a";
  input().fire("input");
  t.mock.timers.tick(300);
  await settle();
  input().value = "ab";
  input().fire("input");
  t.mock.timers.tick(300);
  await settle();
  assert.deepEqual(sessionReqs.map((p) => p.get("q")), ["a", "ab"]);
  second.resolve();
  await settle();
  assert.deepEqual(ids(), ["new"]);
  first.resolve(); // the older query answers last
  await settle();
  assert.deepEqual(ids(), ["new"], "the older answer does not replace it");
  // the same for a page of an older query: Next answered after the query changed is dropped
  const more = deferred();
  serve = async () => ({ items: [sess("n1", "n1", stamp(3))], next_after: "tok", total: 9, scanned: 1 });
  await go("#/?q=zz");
  serve = async (p) => {
    if (p.get("after")) {
      await more.promise;
      return { items: [sess("late", "late", stamp(1))], next_after: null, total: 9, scanned: 1 };
    }
    return { items: [sess("fresh", "fresh", stamp(2))], next_after: null, total: 9, scanned: 1 };
  };
  pagerBtn(NEXT).fire("click");
  await settle();
  await go("#/?q=other");
  more.resolve();
  await settle();
  assert.ok(!ids().includes("late"), "a page of another query is dropped");
  assert.deepEqual(ids(), ["fresh"]);
});

// spec 029 amendment: an older page's answer never replaces a newer page's.
test("aStalePageAnswerIsDropped", async (t) => {
  const answers = { 1: rows(0, 50), 2: rows(50, 50), 3: rows(100, 50) };
  await fresh(t, "#/", () => ({ items: answers[1], next_after: "x", total: 560, scanned: 50 }));
  const slow = deferred();
  serve = async (p) => {
    const k = Number(p.get("offset") || 0) / 50 + 1;
    if (k === 2) await slow.promise;
    return { items: answers[k], next_after: "x", total: 560, scanned: 50 };
  };
  pagerBtn(NEXT).fire("click");
  await settle();
  pagerBtn(NEXT).fire("click");
  await settle();
  assert.equal(ids()[0], "r100", "page 3 is shown");
  slow.resolve(); // page 2 answers last
  await settle();
  assert.equal(ids()[0], "r100", "the older page's answer is dropped");
  assert.equal(pagerLabel(), "Page 3 of 12");
});

// ---- numbered pages (spec 029 amendment, AC8) ----

test("unfilteredNextAndPreviousSendOffsetsAndTheLabelFollows", async (t) => {
  const answer = (p) => ({ items: rows(Number(p.get("offset") || 0), 50), next_after: "x", total: 440, scanned: 50 });
  await fresh(t, "#/", answer);
  assert.equal(pagerEl().tagName, "nav");
  assert.equal(pagerEl().attrs["aria-label"], "Pages");
  assert.equal(pagerLabel(), "Page 1 of 9");
  assert.deepEqual(byTag(pagerEl(), "button").map((b) => b.textContent), [PREV, NEXT]);
  assert.equal(pagerBtn(PREV).disabled, true, "no Previous on page 1");
  assert.deepEqual(reqObj(sessionReqs[0]), {}, "page 1 sends no offset");
  pagerBtn(NEXT).fire("click");
  await settle();
  assert.deepEqual(entries.at(-1), ["push", "#/?page=2"], "a page click is a history entry");
  assert.deepEqual(reqObj(lastReq()), { offset: "50" }, "offset = (2 - 1) * 50, no after");
  assert.equal(pagerLabel(), "Page 2 of 9");
  assert.equal(ids()[0], "r50");
  pagerBtn(PREV).fire("click");
  await settle();
  assert.deepEqual(reqObj(lastReq()), {}, "back on page 1: no offset");
  assert.equal(hash, "#/", "page 1 leaves the page out of the URL");
  assert.equal(pagerLabel(), "Page 1 of 9");
  assert.equal(ids()[0], "r0");
});

// spec 042 AC2, E2-E4: a page that fails keeps the pager, and the box offers Retry
const timeout504 = { __status: 504, message: "the store did not answer in time" };
const failingPageTwo = (p) => (p.get("offset") === "50" && failPageTwo ? timeout504 : { items: rows(Number(p.get("offset") || 0), 50), next_after: "x", total: 100, scanned: 50 });
let failPageTwo = true;
const retryBtn = () => byTag(box(), "button").find((b) => b.textContent === "Try again");
async function toFailedPageTwo(t) {
  failPageTwo = true;
  await fresh(t, "#/", failingPageTwo);
  pagerBtn(NEXT).fire("click");
  await settle();
}

test("anErrorOnPageTwoKeepsThePagerAndShowsRetryInTheBox", async (t) => {
  await toFailedPageTwo(t);
  assert.match(textOf(box()), /the store did not answer in time/, "the error is inside the box");
  assert.ok(retryBtn(), "Retry is inside the box");
  assert.equal(pagerEl().hidden, false);
  assert.equal(pagerLabel(), "Page 2 of 2");
  assert.equal(pagerBtn(PREV).disabled, false);
  assert.equal(hash, "#/?page=2", "the URL still names page 2");
});

// spec 046: a page whose request fails at the network level says the gateway is not answering, with Retry
test("aNetworkFailOnPageTwoSaysTheGatewayIsNotAnsweringAndShowsRetry", async (t) => {
  const networkPageTwo = (p) => (p.get("offset") === "50" && failPageTwo ? { __network: true } : { items: rows(Number(p.get("offset") || 0), 50), next_after: "x", total: 100, scanned: 50 });
  failPageTwo = true;
  await fresh(t, "#/", networkPageTwo);
  pagerBtn(NEXT).fire("click");
  await settle();
  assert.match(textOf(box()).replace(/\s+/g, " "), /The gateway did not answer\. Is it running\? gateway doctor tells you\./, "the unreachable text is inside the box");
  assert.doesNotMatch(textOf(box()), /Failed to fetch/, "the browser's text is not shown");
  assert.ok(retryBtn(), "Retry is inside the box");
  failPageTwo = false;
  retryBtn().fire("click");
  await settle();
  assert.equal(ids()[0], "r50", "Retry loads page 2");
});

// spec 042 F1: a live event must not turn a page error into a skeleton with no Retry
test("aLiveEventDuringAPageErrorKeepsTheErrorAndRetry", async (t) => {
  await toFailedPageTwo(t);
  sessionReqs.length = 0;
  streams.at(-1).emit("session", sess("n", "brand new", "2026-01-01T02:00:00Z"));
  t.mock.timers.tick(6000);
  await settle();
  assert.match(textOf(box()), /the store did not answer in time/, "the error stays in the box");
  assert.ok(retryBtn(), "Retry stays in the box");
  assert.doesNotMatch(textOf(box()), /Loading sessions…/, "no skeleton");
  assert.equal(sessionReqs.length, 0, "no request was sent for the event");
  failPageTwo = false;
  retryBtn().fire("click");
  await settle();
  assert.equal(ids()[0], "r50", "Retry loads page 2");
  assert.equal(retryBtn(), undefined);
});

// spec 042 AC2: a session event during a load may be newer than the load's answer, so the
// page is read again once the load is done
test("anEventDuringAFilteredPageOneLoadIsRefetchedAfterIt", async (t) => {
  const rowA = sess("a", "alpha", stamp(5), { active: true });
  const rowB = sess("b", "beta", stamp(4), { active: true });
  const rowC = sess("c", "gamma new", stamp(9), { active: true });
  await fresh(t, "#/", () => ({ items: [], next_after: null, total: 0, scanned: 0 }));
  const gate = deferred();
  serve = async () => {
    await gate.promise;
    return { items: [rowA, rowB], next_after: "t1", total: 9, scanned: 9 };
  };
  await go("#/?kind=active");
  sessionReqs.length = 0;
  streams.at(-1).emit("session", rowC);
  t.mock.timers.tick(100);
  await settle();
  gate.resolve(); // the answer is a snapshot from before the event
  await settle();
  assert.deepEqual(ids(), ["a", "b"]);
  serve = () => ({ items: [rowC, rowA, rowB], next_after: "t1", total: 10, scanned: 9 });
  t.mock.timers.tick(600);
  await settle();
  assert.equal(sessionReqs.length, 1, "one refetch after the load");
  assert.deepEqual(reqObj(lastReq()), { kind: "active" }, "page 1 again");
  assert.deepEqual(ids(), ["c", "a", "b"]);
});

test("anEventDuringAnUnfilteredLoadRefreshesTheTotal", async (t) => {
  await fresh(t, "#/?kind=active", () => ({ items: [], next_after: null, total: 0, scanned: 0 }));
  const gate = deferred();
  serve = async () => {
    await gate.promise;
    return { items: rows(0, 50), next_after: "x", total: 100, scanned: 50 };
  };
  await go("#/");
  sessionReqs.length = 0;
  streams.at(-1).emit("session", sess("n", "brand new", "2026-01-01T02:00:00Z"));
  t.mock.timers.tick(100);
  await settle();
  gate.resolve();
  await settle();
  assert.equal(pagerLabel(), "Page 1 of 2");
  serve = () => ({ items: rows(0, 1), next_after: "x", total: 120, scanned: 1 });
  t.mock.timers.tick(600);
  await settle();
  assert.equal(sessionReqs.length, 1, "one request for the total");
  assert.deepEqual(reqObj(lastReq()), { limit: "1" });
  assert.equal(pagerLabel(), "Page 1 of 3");
});

test("anEventDuringAFilteredLaterPageLoadDoesNotRefetch", async (t) => {
  const rowA = sess("a", "alpha", stamp(5), { active: true });
  await fresh(t, "#/?kind=active", () => ({ items: [rowA], next_after: "t1", total: 9, scanned: 9 }));
  const gate = deferred();
  serve = async () => {
    await gate.promise;
    return { items: [sess("old", "older page", stamp(1), { active: true })], next_after: null, total: 9, scanned: 9 };
  };
  pagerBtn(NEXT).fire("click");
  await settle();
  streams.at(-1).emit("session", sess("z", "unseen", stamp(10), { active: true }));
  gate.resolve();
  await settle();
  assert.deepEqual(ids(), ["old"]);
  sessionReqs.length = 0;
  t.mock.timers.tick(10000);
  await settle();
  assert.equal(sessionReqs.length, 0, "page 1 is not read again from a later page");
});

// a reload that fails must not be cleared by a head refetch that was already on its way
test("aKeepReloadThatFailsIsNotClearedByAPendingHeadRefetch", async (t) => {
  await fresh(t, "#/", () => ({ items: rows(0, 50), next_after: "x", total: 100, scanned: 50 }));
  const reload = deferred();
  const head = deferred();
  serve = async (p) => {
    if (p.get("limit") === "1") {
      await head.promise;
      return { items: rows(0, 1), next_after: "x", total: 101, scanned: 1 };
    }
    await reload.promise;
    return timeout504;
  };
  await go("#/ungrouped");
  await go("#/"); // back on the same page: the rows stay while it is read again
  streams.at(-1).emit("session", sess("n", "brand new", "2026-01-01T02:00:00Z"));
  t.mock.timers.tick(600);
  await settle();
  reload.resolve();
  await settle();
  assert.ok(retryBtn(), "the reload failed");
  head.resolve();
  await settle();
  assert.match(textOf(box()), /the store did not answer in time/, "the error stays");
  assert.ok(retryBtn(), "Retry stays");
});

test("retryReRequestsTheSamePage", async (t) => {
  await toFailedPageTwo(t);
  failPageTwo = false;
  sessionReqs.length = 0;
  retryBtn().fire("click");
  await settle();
  assert.equal(sessionReqs.length, 1, "exactly one new request");
  assert.deepEqual(reqObj(lastReq()), { offset: "50" });
  assert.equal(ids()[0], "r50");
  assert.equal(retryBtn(), undefined);
  assert.doesNotMatch(textOf(box()), /did not answer/);
  assert.equal(hash, "#/?page=2");
});

test("previousAfterAPageErrorGoesBackToPageOne", async (t) => {
  await toFailedPageTwo(t);
  // the user must be able to see and use Previous on the failed page (spec 042 AC2)
  assert.equal(pagerEl().hidden, false, "the pager stays on a failed page");
  assert.equal(pagerBtn(PREV).disabled, false, "Previous is enabled on a failed page 2");
  sessionReqs.length = 0;
  pagerBtn(PREV).fire("click");
  await settle();
  assert.equal(hash, "#/", "page 1 leaves the page out of the URL");
  assert.deepEqual(reqObj(lastReq()), {}, "no offset");
  assert.equal(ids()[0], "r0");
  assert.equal(pagerLabel(), "Page 1 of 2");
});

test("nextIsDisabledOnTheLastPage", async (t) => {
  const answer = (p) => ({ items: rows(Number(p.get("offset") || 0), 50), next_after: "x", total: 440, scanned: 50 });
  await fresh(t, "#/?page=9", answer);
  assert.equal(pagerLabel(), "Page 9 of 9");
  assert.deepEqual(reqObj(lastReq()), { offset: "400" });
  assert.equal(pagerBtn(NEXT).disabled, true);
  assert.equal(pagerBtn(PREV).disabled, false);
  pagerBtn(PREV).fire("click");
  await settle();
  assert.deepEqual(reqObj(lastReq()), { offset: "350" });
  assert.equal(pagerLabel(), "Page 8 of 9");
  assert.equal(pagerBtn(NEXT).disabled, false);
});

test("theRowsAndThePagerStayWhileAPageLoads", async (t) => {
  await fresh(t, "#/", (p) => ({ items: rows(Number(p.get("offset") || 0), 50), next_after: "x", total: 300, scanned: 50 }));
  const gate = deferred();
  serve = async (p) => {
    await gate.promise;
    return { items: rows(Number(p.get("offset") || 0), 50), next_after: "x", total: 300, scanned: 50 };
  };
  const before = screen();
  pagerBtn(NEXT).fire("click");
  await settle();
  assert.deepEqual(screen(), before, "the rows, the pager and the count change together, with the answer");
  assert.equal(box().attrs["aria-busy"], "true");
  assert.equal(skeletons().length, 0);
  // clicks during the wait count from the page asked for, within the pages there are
  pagerBtn(NEXT).fire("click");
  assert.equal(hash, "#/?page=3");
  for (let i = 0; i < 3; i++) pagerBtn(PREV).fire("click");
  assert.equal(hash, "#/", "never before the first page");
  for (let i = 0; i < 8; i++) pagerBtn(NEXT).fire("click");
  assert.equal(hash, "#/?page=6", "never past the last one");
  gate.resolve();
  await settle();
  assert.equal(pagerLabel(), "Page 6 of 6");
  assert.equal(ids().length, 50);
  assert.equal(box().attrs["aria-busy"], "false");
});

test("aPageClickScrollsTheBoxToItsTop", async (t) => {
  await fresh(t, "#/", (p) => ({ items: rows(Number(p.get("offset") || 0), 50), next_after: "x", total: 300, scanned: 50 }));
  box().scrollTop = 500;
  pagerBtn(NEXT).fire("click");
  await settle();
  assert.equal(box().scrollTop, 0);
});

test("filteredPagesSendAfterTokensPreviousUsesTheStoredStartAndNextEndsWithTheLastPage", async (t) => {
  const chain = { "": ["t1", 0], t1: ["t2", 1], t2: [null, 2] };
  const answer = (p) => {
    const [next, i] = chain[p.get("after") || ""];
    return { items: [sess(`f${i}`, `f${i}`, stamp(30 - i))], next_after: next, total: 900, scanned: 40 };
  };
  await fresh(t, "#/?kind=active&q=p", answer);
  assert.deepEqual(reqObj(lastReq()), { kind: "active", q: "p" }, "page 1 has no after");
  assert.equal(pagerLabel(), "Page 1");
  pagerBtn(NEXT).fire("click");
  await settle();
  assert.equal(hash, "#/?kind=active&q=p&page=2");
  assert.deepEqual(reqObj(lastReq()), { kind: "active", q: "p", after: "t1" });
  assert.equal(pagerLabel(), "Page 2");
  assert.deepEqual(ids(), ["f1"]);
  pagerBtn(NEXT).fire("click");
  await settle();
  assert.deepEqual(reqObj(lastReq()), { kind: "active", q: "p", after: "t2" });
  assert.equal(pagerLabel(), "Page 3");
  assert.equal(pagerBtn(NEXT).disabled, true, "no next_after: Next goes");
  // Previous is one request, from the stored start of the page before
  const n = sessionReqs.length;
  pagerBtn(PREV).fire("click");
  await settle();
  assert.equal(sessionReqs.length, n + 1);
  assert.deepEqual(reqObj(lastReq()), { kind: "active", q: "p", after: "t1" });
  assert.equal(pagerLabel(), "Page 2");
  assert.deepEqual(ids(), ["f1"]);
  pagerBtn(PREV).fire("click");
  await settle();
  assert.equal(sessionReqs.length, n + 2);
  assert.deepEqual(reqObj(lastReq()), { kind: "active", q: "p" });
  assert.equal(pagerLabel(), "Page 1");
  assert.equal(pagerBtn(PREV).disabled, true);
});

test("pageIsInTheUrlAndReloadOfAnUnfilteredPageThreeSendsOffset100", async (t) => {
  const answer = (p) => ({ items: rows(Number(p.get("offset") || 0), 50), next_after: "x", total: 560, scanned: 50 });
  await fresh(t, "#/?page=3", answer);
  assert.equal(sessionReqs.length, 1, "one request");
  assert.deepEqual(reqObj(lastReq()), { offset: "100" });
  assert.equal(ids()[0], "r100");
  assert.equal(pagerLabel(), "Page 3 of 12");
  assert.deepEqual(entries, [], "no entry is added for what the URL already says");
  // not a positive integer reads as page 1
  await go("#/?page=abc");
  assert.deepEqual(reqObj(lastReq()), {});
  assert.equal(pagerLabel(), "Page 1 of 12");
});

test("reloadOfPageThreeOfNineShowsItsLabelAndOffset100", async (t) => {
  const answer = (p) => ({ items: rows(Number(p.get("offset") || 0), 50), next_after: "x", total: 440, scanned: 50 });
  await fresh(t, "#/?page=3", answer);
  assert.equal(pagerLabel(), "Page 3 of 9");
  assert.deepEqual(reqObj(lastReq()), { offset: "100" });
});

test("aPageBeyondTheLastIsCorrectedToTheLastPageAndTheUrl", async (t) => {
  const answer = (p) => {
    const off = Number(p.get("offset") || 0);
    return { items: off >= 150 ? [] : rows(off, 50), next_after: off + 50 < 150 ? "x" : null, total: 150, scanned: 50 };
  };
  await fresh(t, "#/?page=99", answer);
  assert.deepEqual(sessionReqs.map((p) => p.get("offset")), ["4900", "100"], "asked, then the last page");
  assert.deepEqual(entries, [["replace", "#/?page=3"]], "the URL is corrected without a history entry");
  assert.equal(hash, "#/?page=3");
  assert.equal(ids()[0], "r100");
  assert.equal(pagerLabel(), "Page 3 of 3");
  // an empty store: one page, no pager, the URL goes back to page 1
  serve = () => ({ items: [], next_after: null, total: 0, scanned: 0 });
  sessionReqs.length = 0;
  entries.length = 0;
  await go("#/?page=4");
  assert.ok(firstRunShown());
  assert.equal(pagerEl().hidden, true);
  assert.deepEqual(entries.at(-1), ["replace", "#/"]);
});

test("aFilteredPageInTheUrlWalksPagesOneToN", async (t) => {
  const chain = { "": ["t1", 0], t1: ["t2", 1], t2: ["t3", 2], t3: [null, 3] };
  const answer = (p) => {
    const [next, i] = chain[p.get("after") || ""];
    return { items: [sess(`w${i}`, `w${i}`, stamp(30 - i))], next_after: next, total: 900, scanned: 10 };
  };
  const gate = deferred();
  await fresh(t, "#/", () => ({ items: [], next_after: null, total: 0, scanned: 0 }));
  serve = async (p) => {
    if (p.get("after") === "t1") await gate.promise;
    return answer(p);
  };
  sessionReqs.length = 0;
  entries.length = 0;
  await go("#/?kind=active&page=3");
  assert.deepEqual(sessionReqs.map((p) => p.get("after")), [null, "t1"], "in order, the second held back");
  assert.equal(skeletons().length, 0, "what was on screen stays during the walk");
  assert.deepEqual(ids(), []);
  gate.resolve();
  await settle();
  assert.deepEqual(sessionReqs.map((p) => p.get("after")), [null, "t1", "t2"], "three requests for page 3");
  assert.deepEqual(ids(), ["w2"]);
  assert.equal(pagerLabel(), "Page 3");
  assert.deepEqual(entries, [], "the URL already says page 3");
  // the pages run out first: the last page reached is shown and the URL says so
  await go("#/?kind=active&page=9");
  assert.deepEqual(sessionReqs.slice(-4).map((p) => p.get("after")), [null, "t1", "t2", "t3"]);
  assert.deepEqual(ids(), ["w3"]);
  assert.deepEqual(entries.at(-1), ["replace", "#/?kind=active&page=4"]);
  assert.equal(pagerLabel(), "Page 4");
  assert.equal(pagerBtn(NEXT).disabled, true);
});

test("aKindOrSearchChangeGoesBackToPageOne", async (t) => {
  const answer = (p) => ({ items: rows(Number(p.get("offset") || 0), 50), next_after: "x", total: 560, scanned: 50 });
  await fresh(t, "#/?page=4", answer);
  assert.equal(pagerLabel(), "Page 4 of 12");
  sessionReqs.length = 0;
  kindBtn("Active").fire("click");
  await settle();
  assert.equal(hash, "#/?kind=active", "no page in the URL");
  assert.deepEqual(reqObj(lastReq()), { kind: "active" }, "no after, no offset");
  assert.equal(pagerLabel(), "Page 1");
  // a search typed on a later page
  serve = (p) => ({ items: [sess(`s${p.get("after") || 0}`, "s", stamp(3))], next_after: p.get("after") ? null : "t1", total: 9, scanned: 5 });
  await go("#/?kind=active&page=2");
  assert.equal(pagerLabel(), "Page 2");
  input().value = "needle";
  input().fire("input");
  t.mock.timers.tick(300);
  await settle();
  assert.equal(hash, "#/?kind=active&q=needle");
  assert.deepEqual(reqObj(lastReq()), { kind: "active", q: "needle" });
  assert.equal(pagerLabel(), "Page 1");
});

test("emptyStatesFollowTheServersAnswer", async (t) => {
  await fresh(t, "#/", () => ({ items: [], next_after: null, total: 0, scanned: 0 }));
  assert.ok(firstRunShown());
  // a filter that nothing matches, every row tested
  serve = () => ({ items: [], next_after: null, total: 12, scanned: 12 });
  await go("#/?kind=look");
  assert.match(text(), /No sessions match the filter "Needs a look"\./);
  assert.equal(firstRunShown(), false);
  // a short page with more to test: say so, keep Next to go on, sum what was scanned
  serve = (p) => (p.get("after") ? { items: [], next_after: "t2", total: 2000, scanned: 500 } : { items: [], next_after: "t1", total: 2000, scanned: 500 });
  await go("#/?q=rare");
  assert.match(text(), /No matches in the newest 500 sessions yet/);
  assert.ok(pagerBtn(NEXT), "Next is there to continue");
  pagerBtn(NEXT).fire("click");
  await settle();
  assert.match(text(), /No matches in the newest 1,000 sessions yet/, "summed across pages");
  serve = () => ({ items: [sess("hit", "rare hit", stamp(1))], next_after: null, total: 2000, scanned: 40 });
  pagerBtn(NEXT).fire("click");
  await settle();
  assert.deepEqual(ids(), ["hit"]);
  assert.doesNotMatch(text(), /No matches in the newest/);
});

test("keysWorkOverTheRowsShown", async (t) => {
  await fresh(t, "#/?kind=active", () => ({ items: [sess("a", "a", stamp(2)), sess("b", "b", stamp(1))], next_after: null, total: 9, scanned: 9 }));
  document.activeElement = null;
  key("ArrowDown");
  key("ArrowDown");
  key("Enter");
  assert.equal(hash, "#/sessions/b");
  await go("#/?kind=active");
  key("/");
  assert.equal(document.activeElement, input(), "/ focuses the search box");
});

// spec 066 AC15: the Back button shows the page Chrome kept. A cleanup may have deleted
// sessions meanwhile, which no stream says afterwards, so the rows are read again.
test("aListShownAgainByBackKeepsItsRowsUntilTheNewOnesArrive", async (t) => {
  let items = [sess("a", "alpha", stamp(5)), sess("b", "beta", stamp(4))];
  let hold = null;
  await fresh(t, "#/", async () => {
    const answer = { items, next_after: null, total: items.length, scanned: items.length };
    if (hold) await hold;
    return answer;
  });
  assert.deepEqual(ids(), ["a", "b"]);
  const stream = streams.at(-1);
  for (const fn of listeners.pagehide) fn({ persisted: true });
  assert.equal(stream.readyState, FakeEventSource.CLOSED, "the page that is left gives its connection back");
  const made = streams.length;
  sessionReqs.length = 0;
  for (const fn of listeners.pageshow) fn({ persisted: false });
  await settle();
  assert.deepEqual([streams.length, sessionReqs.length], [made, 0], "an ordinary load is not a return");

  items = [sess("c", "gamma", stamp(6)), sess("b", "beta", stamp(4))];
  let release;
  hold = new Promise((r) => (release = r));
  for (const fn of listeners.pageshow) fn({ persisted: true });
  await settle();
  assert.equal(streams.length, made + 1);
  assert.equal(streams.at(-1).url, "/api/stream");
  assert.equal(sessionReqs.length, 1);
  assert.deepEqual(ids(), ["a", "b"], "the old rows stay while the server is asked");
  release();
  await settle();
  await settle();
  assert.deepEqual(ids(), ["c", "b"], "the deleted session is gone, the new one is there");
});

test("liveEventInAFilteredListUpdatesInPlaceAndRefetchesPageOneForANewSession", async (t) => {
  const rowA = sess("a", "alpha", stamp(5), { active: true });
  const rowB = sess("b", "beta", stamp(4), { active: true });
  await fresh(t, "#/?kind=active", () => ({ items: [rowA, rowB], next_after: "t1", total: 9, scanned: 9 }));
  const stream = streams.at(-1);
  sessionReqs.length = 0;
  // a session the list holds: in place, no request
  stream.emit("session", { ...rowA, title: "alpha renamed", last_at: stamp(6) });
  t.mock.timers.tick(1000);
  await settle();
  assert.deepEqual(ids(), ["a", "b"]);
  assert.match(text(), /alpha renamed/);
  assert.equal(sessionReqs.length, 0, "the server is not asked for a session already held");
  // a session the list does not hold: after the burst settles, page 1 is read again
  serve = () => ({ items: [sess("c", "gamma new", stamp(9), { active: true }), { ...rowA, title: "alpha renamed", last_at: stamp(6) }, rowB], next_after: "other", total: 10, scanned: 3 });
  stream.emit("session", sess("c", "gamma new", stamp(9), { active: true }));
  stream.emit("session", sess("c", "gamma new", stamp(9), { active: true }));
  t.mock.timers.tick(400);
  await settle();
  assert.equal(sessionReqs.length, 0, "debounced");
  t.mock.timers.tick(200);
  await settle();
  assert.equal(sessionReqs.length, 1, "one refetch for the burst");
  assert.deepEqual(reqObj(lastReq()), { kind: "active" }, "page 1 for the current kind and q");
  assert.deepEqual(ids(), ["c", "a", "b"]);
  t.mock.timers.tick(5000); // end the cooldown
  // later pages: in place only, and no refetch for a session they do not hold
  serve = () => ({ items: [sess("old", "older page", stamp(1), { active: true })], next_after: null, total: 10, scanned: 5 });
  pagerBtn(NEXT).fire("click");
  await settle();
  assert.deepEqual(reqObj(lastReq()), { kind: "active", after: "other" });
  assert.deepEqual(ids(), ["old"]);
  sessionReqs.length = 0;
  stream.emit("session", sess("old", "older renamed", stamp(2), { active: true }));
  stream.emit("session", sess("z", "unseen", stamp(10), { active: true }));
  t.mock.timers.tick(10000);
  await settle();
  assert.deepEqual(ids(), ["old"], "no insert");
  assert.match(text(), /older renamed/, "updated in place");
  assert.equal(sessionReqs.length, 0, "no page-1 refetch while on a later page");
});

test("liveEventOnUnfilteredPageOneInsertsAtTheTopTrimsTo50AndTotalMovesThePageCount", async (t) => {
  await fresh(t, "#/", () => ({ items: rows(0, 50), next_after: "x", total: 100, scanned: 50 }));
  assert.equal(pagerLabel(), "Page 1 of 2");
  sessionReqs.length = 0;
  streams.at(-1).emit("session", sess("n", "brand new", "2026-01-01T02:00:00Z"));
  assert.equal(ids().length, 50, "trimmed to the page size");
  assert.equal(ids()[0], "n", "at the top");
  assert.ok(!ids().includes("r49"), "the last row leaves the page");
  serve = () => ({ items: [sess("n", "brand new", "2026-01-01T02:00:00Z"), ...rows(0, 49)], next_after: "x", total: 101, scanned: 50 });
  t.mock.timers.tick(500);
  await settle();
  assert.equal(sessionReqs.length, 1, "one request for the total");
  assert.deepEqual(reqObj(lastReq()), { limit: "1" }, "one row, for the total only");
  assert.equal(pagerLabel(), "Page 1 of 3", "101 sessions are three pages");
  assert.equal(ids().length, 50);
  // a session the page holds is an in-place update, with no request
  t.mock.timers.tick(5000);
  sessionReqs.length = 0;
  streams.at(-1).emit("session", sess("r3", "renamed", "2026-01-01T01:00:00.996Z"));
  t.mock.timers.tick(10000);
  await settle();
  assert.equal(sessionReqs.length, 0);
  assert.match(text(), /renamed/);
});

test("liveEventOnUnfilteredPageTwoUpdatesInPlaceWithNoInsertsAndTotalMovesThePageCount", async (t) => {
  await fresh(t, "#/?page=2", () => ({ items: rows(50, 50), next_after: "x", total: 560, scanned: 50 }));
  assert.equal(pagerLabel(), "Page 2 of 12");
  const before = ids();
  sessionReqs.length = 0;
  streams.at(-1).emit("session", sess("n", "brand new", "2026-01-01T02:00:00Z"));
  streams.at(-1).emit("session", sess("r50", "r50 renamed", "2026-01-01T01:00:00.949Z"));
  assert.deepEqual(ids(), before, "nothing inserted, nothing moved");
  assert.match(text(), /r50 renamed/, "a row on screen updates in place");
  serve = () => ({ items: rows(50, 50), next_after: "x", total: 700, scanned: 50 });
  t.mock.timers.tick(500);
  await settle();
  assert.deepEqual(reqObj(lastReq()), { offset: "50", limit: "1" }, "one row is read, for the total only");
  assert.deepEqual(ids(), before, "the rows do not shift under the reader");
  assert.equal(pagerLabel(), "Page 2 of 14", "the page count follows the total (700 is 14 pages)");
  t.mock.timers.tick(5000);
});

// a filtered dataset served by after-token = id of last row
function makeServer(data) {
  return (p) => {
    const after = p.get("after");
    const i = after ? data.findIndex((x) => x.id === after) + 1 : 0;
    const items = data.slice(i, i + 50);
    const more = i + 50 < data.length;
    return { items, next_after: more ? items.at(-1).id : null, total: data.length, scanned: items.length };
  };
}

test("aHeldRowWithNewActivityKeepsItsPlaceOnPageTwo", async (t) => {
  await fresh(t, "#/?page=2", () => ({ items: rows(50, 50), next_after: "x", total: 560, scanned: 50 }));
  const before = ids();
  const mid = before.indexOf("r80");
  streams.at(-1).emit("session", sess("r80", "r80 busy", "2026-01-01T02:00:00Z"));
  assert.equal(ids().indexOf("r80"), mid, "the row did not move");
  assert.deepEqual(ids(), before);
  assert.match(text(), /r80 busy/, "but it updated in place");
  t.mock.timers.tick(6000);
});

test("aHeldRowWithNewActivityKeepsItsPlaceOnAFilteredPageToo", async (t) => {
  const data = rows(0, 150).map((r) => ({ ...r, active: true }));
  await fresh(t, "#/?kind=active", makeServer(data));
  pagerBtn(NEXT).fire("click");
  await settle();
  const f = ids();
  streams.at(-1).emit("session", { ...data[70], title: "busy", last_at: "2026-01-01T02:00:00Z" });
  assert.deepEqual(ids(), f, "a filtered page does not re-sort either");
  t.mock.timers.tick(6000);
});

test("aFilteredPageOneRefetchDropsTheStaleStartsSoNextSkipsNoRow", async (t) => {
  let data = rows(0, 150).map((r) => ({ ...r, active: true }));
  await fresh(t, "#/?kind=active", (p) => makeServer(data)(p));
  pagerBtn(NEXT).fire("click");
  await settle();
  pagerBtn(NEXT).fire("click");
  await settle();
  pagerBtn(PREV).fire("click");
  await settle();
  pagerBtn(PREV).fire("click");
  await settle();
  const n = sess("N", "new", "2026-01-01T02:00:00Z", { active: true });
  data = [n, ...data];
  streams.at(-1).emit("session", n);
  t.mock.timers.tick(600);
  await settle();
  const p1 = ids();
  pagerBtn(NEXT).fire("click");
  await settle();
  const p2 = ids();
  pagerBtn(NEXT).fire("click");
  await settle();
  const p3 = ids();
  pagerBtn(PREV).fire("click");
  await settle();
  assert.deepEqual(ids(), p2, "Previous returns to the same page 2");
  // 151 matches: pages of 50 are N..r48, r49..r98, r99..r148 (r149 is page 4)
  assert.deepEqual([p1[0], p1.at(-1)], ["N", "r48"]);
  assert.deepEqual([p2[0], p2.at(-1)], ["r49", "r98"], "page 2 follows page 1 with no gap");
  assert.deepEqual([p3[0], p3.at(-1)], ["r99", "r148"], "page 3 follows page 2 with no gap");
  t.mock.timers.tick(6000);
});

const twoPages = (p) => ({ items: rows(Number(p.get("offset") || 0), 50), next_after: Number(p.get("offset") || 0) < 50 ? "x" : null, total: 100, scanned: 50 });

test("focusMovesToPreviousWhenNextBecomesDisabledOnTheLastPage", async (t) => {
  await fresh(t, "#/", twoPages);
  pagerBtn(NEXT).focus();
  pagerBtn(NEXT).fire("click");
  await settle();
  assert.equal(pagerLabel(), "Page 2 of 2");
  assert.equal(pagerBtn(NEXT).disabled, true);
  assert.equal(document.activeElement, pagerBtn(PREV), "focus moved to the other arrow");
});

test("focusStaysOnTheButtonClickedWhileItStaysEnabled", async (t) => {
  await fresh(t, "#/?page=2", () => ({ items: rows(50, 50), next_after: "x", total: 300, scanned: 50 }));
  pagerBtn(NEXT).focus();
  pagerBtn(NEXT).fire("click");
  await settle();
  assert.equal(document.activeElement, pagerBtn(NEXT));
  pagerBtn(PREV).focus();
  pagerBtn(PREV).fire("click");
  await settle();
  assert.equal(document.activeElement, pagerBtn(PREV));
  assert.equal(pagerLabel(), "Page 2 of 6");
});

test("focusMovesToNextWhenPreviousBecomesDisabledOnPageOne", async (t) => {
  await fresh(t, "#/?page=2", twoPages);
  pagerBtn(PREV).focus();
  pagerBtn(PREV).fire("click");
  await settle();
  assert.equal(pagerBtn(PREV).disabled, true);
  assert.equal(document.activeElement, pagerBtn(NEXT));
});

test("aPageChangeDoesNotReadTheUnassignedSectionAgainWhenItsCountIsUnchanged", async (t) => {
  const reads = [];
  replies["/api/effects/unassigned/groups"] = { connections: 3, harness: 0, files: 0, groups: [] };
  const base = (p) => ({ ...twoPages(p), unassigned_connections: 3 });
  await fresh(t, "#/", base);
  const count = () => reads.length;
  const orig = globalThis.fetch;
  globalThis.fetch = async (url, ...a) => {
    if (String(url).startsWith("/api/effects/unassigned")) reads.push(String(url));
    return orig(url, ...a);
  };
  try {
    pagerBtn(NEXT).fire("click");
    await settle();
    assert.equal(count(), 0, "page 2 with the same count: no unassigned request");
    pagerBtn(PREV).fire("click");
    await settle();
    assert.equal(count(), 1, "page 1 reads it");
    serve = (p) => ({ ...twoPages(p), unassigned_connections: 4 });
    pagerBtn(NEXT).fire("click");
    await settle();
    assert.equal(count(), 2, "a changed count reads it on any page");
  } finally {
    globalThis.fetch = orig;
    delete replies["/api/effects/unassigned/groups"];
  }
});

test("aPageAnswerArrivingAfterLeavingTheListIsDropped", async (t) => {
  await fresh(t, "#/", (p) => ({ items: rows(Number(p.get("offset") || 0), 50), next_after: "x", total: 300, scanned: 50 }));
  const slow = deferred();
  serve = async (p) => {
    if (p.get("offset") === "50") await slow.promise;
    return { items: rows(Number(p.get("offset") || 0), 50), next_after: "x", total: 300, scanned: 50 };
  };
  pagerBtn(NEXT).fire("click");
  await settle();
  await go("#/ungrouped");
  await go("#/");
  assert.equal(pagerLabel(), "Page 1 of 6", "back on page 1");
  slow.resolve();
  await settle();
  assert.equal(ids()[0], "r0", "page 2's late answer does not replace page 1");
  assert.equal(pagerLabel(), "Page 1 of 6");
});

// the label has a fixed width, so Previous and Next never move between pages or modes
test("thePagerLabelHasAFixedMinWidthAndTabularNumbers", () => {
  const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8");
  const mine = css.match(/\n\.sl-foot > \.pager \.pg-label\s*\{[^}]*min-width: ([\d.]+)ch/);
  assert.ok(mine, "a rule for the list's pager label");
  assert.ok(Number(mine[1]) >= "Page 999 of 999".length, "wide enough for Page 999 of 999");
  const shared = css.match(/\n\.pager \.pg-label\s*\{([^}]*)\}/)[1];
  assert.match(shared, /font-variant-numeric: tabular-nums/);
  assert.match(shared, /text-align: center/);
  assert.doesNotMatch(css.match(/\n\.pager\s*\{([^}]*)\}/)[1], /flex-wrap: wrap/, "the row does not wrap");
});

// the box's height is set by the stylesheet and does not depend on what it holds
test("theListBoxHasAFixedHeightThatDoesNotDependOnItsContent", () => {
  const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8");
  const m = css.match(/(^|\n)\.sl-screen > \.sp-list\s*\{([^}]*)\}/);
  assert.ok(m, "a rule for the sessions list box");
  const d = Object.fromEntries(m[2].split(";").filter((x) => x.includes(":")).map((x) => [x.slice(0, x.indexOf(":")).trim(), x.slice(x.indexOf(":") + 1).trim()]));
  // changed by 074: the title, the numbers, the filters, the list and its pager fill the window, and
  // the list takes what the others leave, however they wrap. No measured number is left.
  assert.match(css, /\n\.sl-screen \{ display: flex; flex-direction: column; gap: var\(--s3\); min-height: calc\(100vh - var\(--head-h\) - var\(--s4\) - var\(--s3\)\); \}/);
  assert.equal(d.flex, "1 0 calc(34px + 6 * var(--row-two))", "its header and six rows at least, then all that is left");
  assert.doesNotMatch(css, /--around/);
  // in two columns the page is the grid, as high as the window, and the rows do not count for it
  assert.match(css, /\n\.sl-screen > \.sp-list \{ grid-area: 4 \/ 1; contain: size; \}/);
  assert.match(css, /grid-template-rows: auto auto var\(--ctl\) minmax\(calc\(34px \+ 6 \* var\(--row-two\)\), 1fr\) var\(--ctl\);[^}]*min-height: calc\(100vh - var\(--head-h\) - var\(--s4\) - var\(--s5\)\)/);
  assert.equal(d.overflow, "auto", "the table scrolls inside the box");
  assert.equal(d["max-height"], undefined);
  assert.match(css, /\n\.sl-foot \{[^}]*display: flex/, "the pager has its own row below the box");
  assert.doesNotMatch(m[2], /(?<!min-)height:\s*auto/);
});

test("aFilteredListRefetchesPageOneAtMostEveryFiveSecondsKeepingTheLastEvent", async (t) => {
  const rowA = sess("a", "alpha", stamp(5), { active: true });
  await fresh(t, "#/?kind=active", () => ({ items: [rowA], next_after: "t1", total: 9, scanned: 9 }));
  const stream = streams.at(-1);
  sessionReqs.length = 0;
  stream.emit("session", sess("c", "gamma", stamp(9), { active: true }));
  t.mock.timers.tick(500);
  await settle();
  assert.equal(sessionReqs.length, 1, "the first event refetches after it settles");
  stream.emit("session", sess("d", "delta", stamp(10), { active: true }));
  stream.emit("session", sess("e", "eps", stamp(11), { active: true }));
  t.mock.timers.tick(4000);
  await settle();
  assert.equal(sessionReqs.length, 1, "no second refetch inside the five seconds");
  t.mock.timers.tick(1000);
  await settle();
  assert.equal(sessionReqs.length, 2, "the trailing refetch keeps the last events");
  t.mock.timers.tick(10000);
  await settle();
  assert.equal(sessionReqs.length, 2, "nothing more without a new event");
});

test("aFilteredListIgnoresAnEventOlderThanTheOldestRowOfPageOne", async (t) => {
  await fresh(t, "#/?kind=active", () => ({ items: [sess("a", "alpha", stamp(5), { active: true }), sess("b", "beta", stamp(4), { active: true })], next_after: "t1", total: 9, scanned: 9 }));
  const stream = streams.at(-1);
  sessionReqs.length = 0;
  stream.emit("session", sess("old", "too old", stamp(1), { active: true }));
  t.mock.timers.tick(10000);
  await settle();
  assert.equal(sessionReqs.length, 0, "it could not land on page 1");
  stream.emit("session", sess("new", "new one", stamp(9), { active: true }));
  t.mock.timers.tick(500);
  await settle();
  assert.equal(sessionReqs.length, 1, "a newer one still refetches");
  t.mock.timers.tick(5000); // let the cooldown end so no timer is left pending for the next test
});

test("typingALongSearchSendsAndShowsAQueryCappedAt200Bytes", async (t) => {
  await fresh(t, "#/");
  sessionReqs.length = 0;
  const box = input();
  box.value = "é".repeat(150); // 300 bytes
  box.fire("input");
  t.mock.timers.tick(300);
  await settle();
  const q = lastReq().get("q");
  assert.equal(new TextEncoder().encode(q).length, 200);
  assert.equal(q, "é".repeat(100));
  assert.equal(box.value, q, "the box shows the capped text");
  assert.deepEqual(entries.at(-1), ["replace", `#/?q=${encodeURIComponent(q)}`]);
});

// ---- skeletons on the session page and the call panel (spec 029 AC4) ----

const step = (n, id) => ({ n, exchange_id: id, at: `2026-01-01T00:00:0${n}Z`, dur_ms: 1000, did: "wrote the answer", tools: [] });
const turn = (n, id, prompt) => ({ n, hash: `h${n}`, prompt, reminders: [], at: step(n, id).at, clock_ms: 1000, counts: { calls: 1 }, steps: [step(n, id)], hook_tools: [], loose: [] });
const view = () => ({
  version: "v1",
  overview: { title: "Seeded", status: { glyph: "■", word: "ended" }, client: "c", key: "k", models: ["m"], time: {}, files: {}, commands: {}, sites: {}, context: {}, needs_look: [], tokens: {} },
  side_calls: [], between: [], turns: [turn(1, "a", "one"), turn(2, "b", "two")],
  files: { changed: [], read: [], searches: [], coverage: "" }, commands: { items: [], coverage: "" }, sites: { items: [], coverage: "" },
  context: { main: [], subs: [], coverage: "" },
});
const call = (id) => ({
  n: 2, exchange_id: id, turn: 2,
  facts: { model: "m", dur_ms: 1000, start: "2026-01-01T00:00:02Z", stop: { word: "end turn" }, thread: { kind: "main", label: "main" }, ctx: 10 },
  context: { size: 10, delta: null, input: 10, cache_write: 0, cache_read: 0, output: 1 },
  saw: { first: false, carried: 0, new: 0, messages: [] }, thinking: false, response: { text: "", stop_reason: "" }, tools: [],
  health: { status: "200 OK", ok: true, items: [] }, raw: { headers: `#/exchanges/${id}`, page: `#/exchanges/${id}` }, nav: { index: 2, total: 2, prev: "a", next: "" },
});
const status = (root) => all(root).filter((e) => e.attrs.role === "status");

test("sessionPageShowsASkeletonUntilItsViewArrivesAndAnErrorReplacesIt", async (t) => {
  await boot(t);
  await go("#/ungrouped");
  const gate = deferred();
  holds["/api/sessions/k1/view"] = gate.promise;
  replies["/api/sessions/k1/view"] = view();
  await go("#/sessions/k1");
  assert.match(text(), /Loading the session…/);
  assert.ok(skeletons().length > 0);
  assert.ok(skeletons().every((s) => s.attrs["aria-hidden"] === "true"));
  assert.ok(status(byId("app")).some((e) => /Loading the session…/.test(textOf(e))), "a status line stays");
  gate.resolve();
  await settle();
  assert.doesNotMatch(text(), /Loading the session…/);
  assert.equal(withClass(byId("app"), "toc-item").length, 2, "replaced by the content");
  assert.equal(skeletons().length, 0);
  // an error replaces it too
  await go("#/ungrouped");
  const gate2 = deferred();
  holds["/api/sessions/k2/view"] = gate2.promise;
  replies["/api/sessions/k2/view"] = { __status: 500, message: "view exploded" };
  await go("#/sessions/k2");
  assert.match(text(), /Loading the session…/);
  gate2.resolve();
  await settle();
  assert.match(text(), /view exploded/);
  assert.doesNotMatch(text(), /Loading the session…/);
});

test("callPanelShowsASkeletonWhileTheCallLoadsAndTheContentOrErrorReplacesIt", async (t) => {
  await boot(t);
  await go("#/ungrouped");
  replies["/api/sessions/k3/view"] = view();
  const gate = deferred();
  holds["/api/sessions/k3/calls/b"] = gate.promise;
  replies["/api/sessions/k3/calls/b"] = call("b");
  await go("#/sessions/k3/call/b");
  const dialog = () => withClass(byId("app"), "call-details")[0];
  assert.match(textOf(dialog()), /Loading call…/);
  assert.ok(withClass(dialog(), "skel").length > 0);
  assert.ok(withClass(dialog(), "skel").every((s) => s.attrs["aria-hidden"] === "true"));
  assert.ok(status(dialog()).some((e) => /Loading call…/.test(textOf(e))));
  gate.resolve();
  await settle();
  assert.match(textOf(dialog()), /Call #2/);
  assert.doesNotMatch(textOf(dialog()), /Loading call…/);
  assert.equal(withClass(dialog(), "skel").length, 0);
  // an error replaces it too
  await go("#/ungrouped");
  replies["/api/sessions/k4/view"] = view();
  const gate2 = deferred();
  holds["/api/sessions/k4/calls/b"] = gate2.promise;
  replies["/api/sessions/k4/calls/b"] = { __status: 500, message: "call exploded" };
  await go("#/sessions/k4/call/b");
  assert.match(textOf(dialog()), /Loading call…/);
  gate2.resolve();
  await settle();
  assert.match(textOf(dialog()), /call exploded/);
  assert.doesNotMatch(textOf(dialog()), /Loading call…/);
  assert.equal(withClass(dialog(), "skel").length, 0);
});

// Spec 041 S2: session events refetch the totals at most once per 5 s, and the last event of
// a burst is always followed by a fetch.
const SPACING = 5000;
const emitSession = (n) => streams.at(-1).emit("session", sess("c", "gamma", stamp(n % 50), { active: true }));
async function todayStart(t) {
  await fresh(t);
  await settle();
  todayReqs.length = 0;
  todayAt.length = 0;
}

test("aSingleSessionEventFetchesTheTotalsOnce", async (t) => {
  await todayStart(t);
  emitSession(1);
  await settle();
  assert.equal(todayReqs.length, 1);
  t.mock.timers.tick(SPACING * 3);
  await settle();
  assert.equal(todayReqs.length, 1, "nothing more follows a lone event");
});

test("aBurstOfTwentyEventsOneSecondApartFetchesOncePerFiveSecondsAndOnceMoreAfterIt", async (t) => {
  await todayStart(t);
  const tick = async (ms) => {
    virtualMs += ms;
    t.mock.timers.tick(ms);
    await settle();
  };
  virtualMs = 0;
  let lastEventAt = 0;
  for (let i = 0; i < 20; i++) {
    lastEventAt = virtualMs;
    emitSession(i);
    await settle();
    await tick(1000);
  }
  await tick(SPACING * 3);
  assert.ok(todayReqs.length >= 4 && todayReqs.length <= 5, `fetches for a 20 s burst: ${todayAt}`);
  for (let i = 1; i < todayAt.length; i++) assert.ok(todayAt[i] - todayAt[i - 1] >= SPACING, `fetches too close: ${todayAt}`);
  assert.ok(todayAt.at(-1) >= lastEventAt, `the last fetch started after the last event: ${todayAt} vs ${lastEventAt}`);
});

test("anEventWhileAFetchIsInFlightStillLeadsToALaterFetch", async (t) => {
  await todayStart(t);
  const gate = deferred();
  holds["/api/today"] = gate.promise;
  emitSession(1);
  await settle();
  assert.equal(todayReqs.length, 1, "the first fetch is held in flight");
  emitSession(2);
  t.mock.timers.tick(SPACING * 2); // the window ends while it is still in flight
  await settle();
  assert.equal(todayReqs.length, 1, "fetches do not overlap");
  delete holds["/api/today"];
  gate.resolve();
  await settle();
  assert.equal(todayReqs.length, 2, "the event that came during the fetch is fetched once it ends");
  t.mock.timers.tick(SPACING * 3);
  await settle();
  assert.equal(todayReqs.length, 2);
});

test("anEventInsideTheWindowWaitsForTheWindowToEnd", async (t) => {
  await todayStart(t);
  emitSession(1);
  await settle();
  emitSession(2);
  await settle();
  assert.equal(todayReqs.length, 1);
  t.mock.timers.tick(SPACING - 1);
  await settle();
  assert.equal(todayReqs.length, 1, "not before the five seconds are up");
  t.mock.timers.tick(1);
  await settle();
  assert.equal(todayReqs.length, 2);
});

test("thePageLoadFetchAndAnEventNeverOverlapAndTheNewestAnswerWins", async (t) => {
  t.after(() => {
    todayServe = null;
  });
  const first = deferred();
  todayInFlight = 0;
  todayMaxInFlight = 0;
  todayReqs.length = 0;
  // the page-load fetch is held and, when it ends, carries the older totals
  todayServe = (n) => (n === 1 ? first.promise : { sessions: 7 });
  await fresh(t);
  await settle();
  assert.equal(todayReqs.length, 1, "the page load fetches the totals");
  emitSession(1); // the first stream event right after the page load
  await settle();
  t.mock.timers.tick(SPACING * 2);
  await settle();
  assert.equal(todayMaxInFlight, 1, `never two /api/today in flight: ${todayReqs.length} requests`);
  first.resolve({ sessions: 3 });
  await settle();
  t.mock.timers.tick(SPACING * 3);
  await settle();
  assert.equal(todayMaxInFlight, 1, "still never two in flight");
  assert.equal(todayReqs.length, 2, "the event is covered by a fetch that starts after the page load fetch ends");
  assert.match(textOf(withClass(page(), "strip")[0]), /\b7\b/, "the newest answer is shown");
  assert.doesNotMatch(textOf(withClass(page(), "strip")[0]), /\b3\b/);
});

// ---- spec 043 AC5, AC6, D6, D13, D15, E1, E4, E6: the follow-up fetch of the page on screen ----
const rv = (n) => ({ exchanges: n, max_row: n, parsed: n, hooks: n, max_hook: n });
const pend = (id, last_at, o = {}) => ({ id, session_key: `k-${id}`, client: "c", first_at: "2026-01-01T00:00:00Z", last_at, exchange_count: 1, active: false, hooks_only: false, has_calls: true, effects: {}, list: { folder: "~/p", folder_full: "/p" }, row_version: rv(5), pending: true, ...o });
const filled = (id, title, last_at, o = {}) => sess(id, title, last_at, { row_version: rv(5), version: rv(5), list: { folder: "~/p", folder_full: "/p" }, ...o });
const trOf = (id) => byTag(byId("app"), "tr").find((r) => r.dataset && r.dataset.id === id);
const isPending = (id) => trOf(id).className.split(" ").includes("pending");
const pageBody = (items, o = {}) => ({ items, next_after: null, total: items.length, scanned: items.length, checking: 0, ...o });
const statusBox = () => withClass(page(), "sp-status")[0];
const stalledNote = () => statusBox().children.some((e) => e.textContent === "Details are not available yet" && !e.hidden);

test("followUpFillsPendingRowsAndStopsOnceNoneIsLeft", async (t) => {
  let n = 0;
  await fresh(t, "#/", () => (++n === 1 ? pageBody([pend("a", stamp(2)), pend("b", stamp(1))]) : pageBody([filled("a", "alpha", stamp(2)), filled("b", "beta", stamp(1))])));
  assert.deepEqual([isPending("a"), isPending("b")], [true, true], "rows show at once, pending");
  assert.equal(sessionReqs.length, 1);
  const a = trOf("a");
  t.mock.timers.tick(999);
  await settle();
  assert.equal(sessionReqs.length, 1, "not before a second");
  t.mock.timers.tick(1);
  await settle();
  assert.equal(sessionReqs.length, 2, "the page is fetched again after a second, with no stream event (E6)");
  assert.deepEqual(reqObj(lastReq()), {}, "the same page");
  assert.deepEqual([isPending("a"), isPending("b")], [false, false]);
  assert.equal(trOf("a"), a, "the same row node is filled in");
  assert.match(text(), /alpha/);
  t.mock.timers.tick(60000);
  await settle();
  assert.equal(sessionReqs.length, 2, "nothing pending: no more fetches");
});

test("followUpBacksOffWhileAnswersBringNothing", async (t) => {
  await fresh(t, "#/", () => pageBody([pend("a", stamp(2))]));
  const gaps = [];
  let waited = 0;
  let seen = sessionReqs.length;
  for (let i = 0; i < 400 && gaps.length < 5; i++) {
    t.mock.timers.tick(50);
    await settle();
    waited += 50;
    if (sessionReqs.length !== seen) {
      seen = sessionReqs.length;
      gaps.push(waited);
      waited = 0;
    }
  }
  assert.deepEqual(gaps, [1000, 2000, 4000, 4000, 4000], "1 s, then 2 s, then 4 s");
  // leave the list, so no fetch of this test's clock is left running into the next test
  await go("#/ungrouped");
});

test("followUpGivesUpAfterTwoMinutesAndRetryReloads", async (t) => {
  let live = false;
  await fresh(t, "#/", () => (live ? pageBody([filled("a", "alpha", stamp(2))]) : pageBody([pend("a", stamp(2))])));
  assert.equal(stalledNote(), false);
  let spent = 0;
  for (let i = 0; i < 400 && !stalledNote(); i++) {
    t.mock.timers.tick(1000);
    spent += 1000;
    await settle();
  }
  assert.ok(stalledNote(), "the note shows");
  assert.ok(spent >= 120000 && spent <= 130000, `after about two minutes, not ${spent}`);
  assert.equal(statusBox().attrs["aria-live"], "polite");
  const retry = byTag(statusBox(), "button").find((b) => b.textContent === "Try again");
  assert.equal(retry.hidden, false);
  const count = sessionReqs.length;
  t.mock.timers.tick(60000);
  await settle();
  assert.equal(sessionReqs.length, count, "no fetch after it gave up");
  live = true;
  retry.fire("click");
  await settle();
  assert.equal(sessionReqs.length, count + 1, "Retry is a full page load");
  assert.equal(stalledNote(), false);
  assert.equal(isPending("a"), false);
});

test("theStalledNoteGoesWhenAStreamEventFillsTheLastPendingRowAfterTheGiveUp", async (t) => {
  await fresh(t, "#/", () => pageBody([pend("a", stamp(2))]));
  for (let i = 0; i < 400 && !stalledNote(); i++) {
    t.mock.timers.tick(1000);
    await settle();
  }
  assert.ok(stalledNote(), "the note shows after the give-up");
  streams.at(-1).emit("session", filled("a", "alpha", stamp(2)));
  await settle();
  assert.equal(isPending("a"), false, "the event filled the row in");
  assert.equal(stalledNote(), false, "nothing is outstanding: no note");
  const retry = byTag(statusBox(), "button").find((b) => b.textContent === "Try again");
  assert.equal(retry.hidden, true, "and no Retry");
  await go("#/ungrouped");
});

test("followUpEndsOnPageChangeFilterChangeAndLeavingTheList", async (t) => {
  const answers = () => pageBody([filled("a", "alpha", stamp(2))], { total: 120 });
  // a page change
  await fresh(t, "#/?page=2", () => pageBody([pend("a", stamp(2))], { total: 120 }));
  serve = answers;
  await go("#/?page=3");
  const after = sessionReqs.length;
  t.mock.timers.tick(30000);
  await settle();
  assert.equal(sessionReqs.length, after, "the old page's timer is gone");
  // a filter change
  serve = () => pageBody([pend("a", stamp(2))], { total: 120 });
  await go("#/?page=2");
  serve = answers;
  kindBtn("Active").fire("click");
  await settle();
  const n2 = sessionReqs.length;
  t.mock.timers.tick(30000);
  await settle();
  assert.equal(sessionReqs.length, n2, "the filter change ended it");
  // leaving the list
  serve = () => pageBody([pend("a", stamp(2))], { total: 120 });
  await go("#/");
  await go("#/ungrouped");
  const n3 = sessionReqs.length;
  t.mock.timers.tick(30000);
  await settle();
  assert.equal(sessionReqs.length, n3, "the list is left: no fetch");
});

test("followUpPausesWhileTheTabIsHidden", async (t) => {
  await fresh(t, "#/", () => pageBody([pend("a", stamp(2))]));
  const fireVisibility = () => docListeners.visibilitychange.forEach((fn) => fn());
  document.hidden = true;
  fireVisibility();
  t.after(() => {
    document.hidden = false;
  });
  t.mock.timers.tick(30000);
  await settle();
  assert.equal(sessionReqs.length, 1, "no fetch while hidden");
  document.hidden = false;
  fireVisibility();
  t.mock.timers.tick(1000);
  await settle();
  assert.equal(sessionReqs.length, 2, "it resumes when the tab is shown");
  await go("#/ungrouped"); // no fetch of this test's clock is left running into the next test
});

// spec 066 AC16: a hidden tab gives its connection back after three seconds, and reads what it
// missed when it is seen again
const setHidden = (on) => {
  document.hidden = on;
  docListeners.visibilitychange.forEach((fn) => fn());
};
test("aHiddenTabClosesItsStreamAfterThreeSecondsAndReadsAgainWhenSeen", async (t) => {
  let items = [sess("a", "alpha", stamp(5)), sess("b", "beta", stamp(4))];
  await fresh(t, "#/", () => pageBody(items, { total: 2 }));
  t.after(() => (document.hidden = false));
  const first = streams.at(-1);
  const made = streams.length;
  sessionReqs.length = 0;

  // a quick look at another tab, twice: the three seconds start anew each time
  for (let i = 0; i < 2; i++) {
    setHidden(true);
    t.mock.timers.tick(2900);
    setHidden(false);
  }
  await settle();
  assert.equal(first.readyState, FakeEventSource.OPEN);
  assert.deepEqual([streams.length, sessionReqs.length], [made, 0], "nothing is opened or read again");

  setHidden(true);
  t.mock.timers.tick(2999);
  assert.equal(first.readyState, FakeEventSource.OPEN);
  t.mock.timers.tick(1);
  assert.equal(first.readyState, FakeEventSource.CLOSED);
  t.mock.timers.tick(600000);
  await settle();
  assert.deepEqual([streams.length, sessionReqs.length], [made, 0], "a hidden tab asks for nothing");

  items = [sess("c", "gamma", stamp(6)), sess("b", "beta", stamp(4))];
  const held = deferred();
  serve = async () => {
    await held.promise;
    return pageBody(items, { total: 2 });
  };
  const totals = todayReqs.length;
  setHidden(false);
  await settle();
  assert.deepEqual([streams.length, streams.at(-1).url, sessionReqs.length, todayReqs.length], [made + 1, "/api/stream", 1, totals + 1]);
  assert.deepEqual(ids(), ["a", "b"], "the old rows stay until the new ones are here");
  held.resolve();
  await settle();
  assert.deepEqual(ids(), ["c", "b"]);
});

test("aPageOpenedWhileTheTabIsHiddenConnectsWhenItIsSeen", async (t) => {
  await fresh(t, "#/", () => pageBody([sess("a", "alpha", stamp(5))], { total: 1 }));
  t.after(() => (document.hidden = false));
  setHidden(true);
  t.mock.timers.tick(3000);
  await go("#/ungrouped");
  const made = streams.length;
  await go("#/");
  assert.deepEqual(ids(), ["a"], "its rows are read");
  assert.equal(streams.length, made, "and no stream is opened");
  setHidden(false);
  await settle();
  assert.equal(streams.length, made + 1);
});

// the page of unassigned connections is read again in place: what did not change is not drawn again
test("theUnassignedPageIsReadAgainInPlaceWhenTheTabIsSeen", async (t) => {
  await fresh(t);
  const group = (host) => ({ host, port: 443, count: 1, bytes_in: 1, bytes_out: 1, last: stamp(1) });
  replies["/api/effects/unassigned/groups"] = { connections: 1, harness: 0, groups: [group("one.example")] };
  replies["/api/effects/unassigned"] = { effects: [] };
  t.after(() => {
    document.hidden = false;
    delete replies["/api/effects/unassigned/groups"];
    delete replies["/api/effects/unassigned"];
  });
  await go("#/effects/unassigned");
  const row = () => withClass(byId("app"), "group-row")[0];
  const awayAndBack = async () => {
    setHidden(true);
    t.mock.timers.tick(3000);
    assert.equal(streams.at(-1).readyState, FakeEventSource.CLOSED);
    setHidden(false);
    await settle();
    assert.equal(streams.at(-1).readyState, FakeEventSource.OPEN);
  };
  const before = row();
  const hosts = () => withClass(byId("app"), "group-name").map((n) => textOf(n).replace(/\s/g, ""));
  assert.deepEqual(hosts(), ["one.example:443"]);
  await awayAndBack();
  assert.equal(row(), before, "nothing new: the same row, not a new one");
  replies["/api/effects/unassigned/groups"] = { __status: 500, message: "store boom" };
  await awayAndBack();
  assert.equal(row(), before, "a failed read leaves what is there");
  // a file has no live event of its own: the read after the failed one asks for the files too,
  const file = (id, path) => ({ id, kind: "file", path, op: "write", at: stamp(2), detail: {} });
  replies["/api/effects/unassigned/groups"] = { connections: 2, harness: 0, groups: [group("one.example"), group("two.example")] };
  replies["/api/effects/unassigned"] = { effects: [file(7, "/work/new.txt")] };
  streams.at(-1).emit("effects", { unassigned_connections: 2 });
  await settle();
  assert.deepEqual(hosts(), ["one.example:443", "two.example:443"]);
  assert.match(text(), /new\.txt/);
  // and so does every return, when the connections are the same
  replies["/api/effects/unassigned"] = { effects: [file(7, "/work/new.txt"), file(8, "/work/newer.txt")] };
  await awayAndBack();
  assert.match(text(), /newer\.txt/);
  await go("#/ungrouped");
});

test("aLateAnswerFromAnOlderListFetchIsDropped", async (t) => {
  const slow = deferred();
  let n = 0;
  await fresh(t, "#/", async (p) => {
    n++;
    if (n === 1) return pageBody([pend("a", stamp(2))], { total: 1 });
    if (n === 2) {
      await slow.promise; // the follow-up, held
      return pageBody([filled("a", "alpha", stamp(2))], { total: 1 });
    }
    return pageBody([filled("a", "alpha", stamp(2))], { total: 1 });
  });
  t.mock.timers.tick(1000);
  await settle();
  assert.equal(sessionReqs.length, 2, "the follow-up is in flight");
  // an event the page does not hold starts a refetch of the head, which is the newer fetch
  streams.at(-1).emit("session", filled("z", "zed", stamp(9)));
  t.mock.timers.tick(500);
  await settle();
  assert.equal(sessionReqs.length, 3);
  slow.resolve();
  await settle();
  assert.equal(isPending("a"), true, "the older answer is not applied");
  // the newer fetch armed the next follow-up, which fills the row in
  t.mock.timers.tick(1000);
  await settle();
  assert.equal(isPending("a"), false);
});

test("aFollowUpSupersededByAFailingRefetchIsArmedAgain", async (t) => {
  // review P3: the refetch of the head superseded the held follow-up, then failed; the timer must still come back
  const slow = deferred();
  let n = 0;
  // page 2: an event the page does not hold only schedules the refetch (it inserts nothing and arms nothing itself)
  await fresh(t, "#/?page=2", async () => {
    n++;
    if (n === 1) return pageBody([pend("a", stamp(2))], { total: 60 });
    if (n === 2) {
      await slow.promise; // the follow-up, held
      return pageBody([filled("a", "alpha", stamp(2))], { total: 60 });
    }
    if (n === 3) throw new Error("boom"); // the refetch of the head
    return pageBody([filled("a", "alpha", stamp(2))], { total: 60 });
  });
  t.mock.timers.tick(1000);
  await settle();
  assert.equal(sessionReqs.length, 2, "the follow-up is in flight");
  streams.at(-1).emit("session", filled("z", "zed", stamp(9)));
  t.mock.timers.tick(500);
  await settle();
  assert.equal(sessionReqs.length, 3, "the refetch started and failed");
  slow.resolve();
  await settle();
  assert.equal(isPending("a"), true, "the superseded answer is dropped");
  t.mock.timers.tick(4000);
  await settle();
  assert.ok(sessionReqs.length >= 4, "the follow-up timer was armed again");
  assert.equal(isPending("a"), false, "a later fetch fills the row");
  await go("#/ungrouped");
});

test("anEventWithFactsIsNotWipedByALaterPendingRowOfTheSameId", async (t) => {
  await fresh(t, "#/", () => pageBody([filled("a", "alpha", stamp(2))]));
  streams.at(-1).emit("session", pend("a", stamp(3), { row_version: rv(6) }));
  await settle();
  assert.equal(isPending("a"), false, "the facts stay");
  assert.match(text(), /alpha/);
  streams.at(-1).emit("session", filled("a", "stale", stamp(1), { row_version: rv(5), version: rv(4) }));
  await settle();
  assert.match(text(), /alpha/, "older facts are rejected");
});

test("aFullPageLoadReplacesRowsWithoutTheMergeRule", async (t) => {
  // E7: the store went back to an older copy; the new page's rows win, even with older versions
  let n = 0;
  await fresh(t, "#/", () => (++n === 1 ? pageBody([filled("a", "alpha", stamp(2), { row_version: rv(9), version: rv(9) })]) : pageBody([filled("a", "restored", stamp(2), { row_version: rv(3), version: rv(3) })])));
  assert.match(text(), /alpha/);
  kindBtn("Active").fire("click");
  await settle();
  kindBtn("All").fire("click");
  await settle();
  assert.match(text(), /restored/, "a new load shows what the server sent");
  assert.doesNotMatch(text(), /alpha/);
});

test("aFilteredListShowsHowManySessionsAreStillBeingChecked", async (t) => {
  let checking = 3;
  await fresh(t, "#/?kind=look", () => pageBody([filled("a", "alpha", stamp(2))], { checking }));
  assert.match(text(), /3 sessions still being checked/);
  assert.equal(statusBox().attrs["aria-live"], "polite");
  checking = 1;
  t.mock.timers.tick(1000);
  await settle();
  assert.match(text(), /1 session still being checked/);
  assert.doesNotMatch(text(), /1 sessions/);
  checking = 0;
  t.mock.timers.tick(2000);
  await settle();
  assert.doesNotMatch(text(), /still being checked/);
});

test("filteredPageTwoKeepsItsUrlWhileRowsAreBeingCheckedAndFollowUpWalksFromPageOne", async (t) => {
  // the first answer runs out at page 1 while 2 rows are still being checked
  let phase = 1;
  const serveFiltered = (p) => {
    if (phase === 1) return pageBody([filled("a", "alpha", stamp(5))], { checking: 2 });
    if (!p.get("after")) return pageBody([filled("a", "alpha", stamp(5))], { next_after: "t1", checking: 0 });
    return pageBody([filled("b", "beta", stamp(4))], { checking: 0 });
  };
  await fresh(t, "#/?kind=look&page=2", serveFiltered);
  assert.deepEqual(entries.filter((e) => e[0] === "replace"), [], "the URL's page is not corrected while rows are being checked");
  assert.deepEqual(ids(), ["a"], "the last page found so far is shown");
  assert.deepEqual(byTag(pagerEl(), "button").map((b) => b.disabled), [true, true], "a single page has nowhere to go");
  assert.match(text(), /2 sessions still being checked/);
  phase = 2;
  sessionReqs.length = 0;
  t.mock.timers.tick(1000);
  await settle();
  assert.deepEqual(sessionReqs.map(reqObj), [{ kind: "look" }, { kind: "look", after: "t1" }], "the follow-up walks from page 1 to the requested page (E4)");
  assert.deepEqual(ids(), ["b"], "page 2 is shown, no row twice");
  assert.equal(pagerLabel(), "Page 2");
  assert.deepEqual(entries.filter((e) => e[0] === "replace"), []);
});

test("aFilteredPageNotYetReachedKeepsItsUrlAndTheStatusLineNamesIt", async (t) => {
  // review P3: page 3 is requested; the walk ends at page 2 with 4 rows still being checked
  let checking = 4;
  await fresh(t, "#/?kind=look&page=3", (p) => (p.get("after") ? pageBody([filled("b", "beta", stamp(4))], { checking }) : pageBody([filled("a", "alpha", stamp(5))], { next_after: "t1" })));
  assert.deepEqual(entries.filter((e) => e[0] === "replace"), [], "the URL stays at page 3");
  assert.equal(pagerLabel(), "Page 2", "the pager says the page really shown");
  assert.match(text(), /4 sessions still being checked — page 3 shows once they are/);
  checking = 0;
  t.mock.timers.tick(1000);
  await settle();
  assert.doesNotMatch(text(), /still being checked|shows once/);
  assert.deepEqual(entries.at(-1), ["replace", "#/?kind=look&page=2"], "checked: the URL is corrected");
  await go("#/ungrouped");
});

test("theCheckingCountIsTheSameAfterALoadAndAFollowUpWithUnchangedAnswers", async (t) => {
  // review P3: every page answers 4 checking; the count is the sum over pages 1 to the one shown
  const serveFiltered = (p) => {
    const after = p.get("after");
    if (!after) return pageBody([filled("a", "alpha", stamp(9))], { next_after: "t1", checking: 4 });
    if (after === "t1") return pageBody([filled("b", "beta", stamp(8))], { next_after: "t2", checking: 4 });
    return pageBody([filled("c", "gamma", stamp(7))], { next_after: "t3", checking: 4 });
  };
  await fresh(t, "#/?kind=look", serveFiltered);
  await go("#/?kind=look&page=2");
  await go("#/?kind=look&page=3");
  const shown = text().match(/(\d+) sessions? still being checked/);
  assert.ok(shown, "the count is shown");
  t.mock.timers.tick(1000);
  await settle();
  const after = text().match(/(\d+) sessions? still being checked/);
  assert.equal(after[1], shown[1], "a follow-up with unchanged answers keeps the count");
  assert.equal(shown[1], "12", "pages 1 to 3");
  await go("#/ungrouped");
});

test("filteredWalkThatEndsEarlyCorrectsTheUrlOnceNothingIsBeingChecked", async (t) => {
  await fresh(t, "#/?kind=active&page=3", () => pageBody([filled("a", "alpha", stamp(5))]));
  assert.deepEqual(entries.at(-1), ["replace", "#/?kind=active"], "no checking: the URL says which page is really shown");
});

// ---- spec 051 (#22): the range picker asks /api/today for its range ----
const rangeBtn = (label) => byTag(group("Totals range"), "button").find((b) => b.textContent === label);
const todayText = () => textOf(withClass(page(), "strip")[0]).replace(/\s+/g, " ");

// spec 066 AC9: a picked range leaves the numbers, their label and the rows on screen until its
// answer is here; then the tiles, the label and the line change at once.
test("pickingARangeAsksForItsSinceAndDailyBucketsAndKeepsTheOldNumbersUntilItArrives", async (t) => {
  t.after(() => {
    todayServe = null;
  });
  await fresh(t, "#/", () => ({ items: [sess("a", "alpha", stamp(2)), sess("b", "beta", stamp(1))], next_after: null, total: 2, scanned: 2 }));
  todayReqs.length = 0;
  const label = () => withClass(page(), "strip")[0].attrs["aria-label"];
  const before = { text: todayText(), label: label(), rows: ids(), tiles: withClass(page(), "fact") };
  assert.match(before.text, /\d/, "there are numbers to keep");
  assert.deepEqual(before.rows, ["a", "b"]);
  assert.equal(before.label, "Totals, today");
  const gate = deferred();
  todayServe = (n) => (n === 1 ? gate.promise : { sessions: 1, calls: 2 });
  rangeBtn("7 days").fire("click");
  await settle();
  const q = new URLSearchParams(todayReqs.at(-1).split("?")[1]);
  const midnight = new Date();
  midnight.setHours(0, 0, 0, 0);
  midnight.setDate(midnight.getDate() - 6);
  assert.equal(q.get("since"), midnight.toISOString(), "6 days ago, local midnight");
  assert.equal(q.get("bucket"), "day");
  assert.equal(rangeBtn("7 days").attrs["aria-pressed"], "true");
  const today = withClass(page(), "sl-totals")[0];
  assert.equal(today.attrs["aria-busy"], "true", "loading while the range is fetched");
  assert.equal(todayText(), before.text, "the old numbers stay");
  assert.equal(label(), before.label, "under the label of their own range");
  assert.deepEqual(withClass(page(), "fact"), before.tiles, "nothing is rebuilt");
  assert.deepEqual(ids(), before.rows, "the rows stay");
  // the list left and opened again meanwhile still names the range its numbers are for
  await go("#/ungrouped");
  await go("#/");
  assert.equal(label(), before.label);
  assert.equal(todayText(), before.text);
  gate.resolve({ sessions: 1, calls: 2 }); // the answer the picker waits for
  await settle();
  assert.equal(withClass(page(), "sl-totals")[0].attrs["aria-busy"], "false");
  assert.match(todayText(), /1 session 2 model calls/);
  assert.equal(label(), "Totals, last 7 days", "numbers and label change together");
  // Today again: no bucket, today's midnight
  todayServe = null;
  rangeBtn("Today").fire("click");
  await settle();
  const back = new URLSearchParams(todayReqs.at(-1).split("?")[1]);
  assert.equal(back.has("bucket"), false, "Today keeps the hourly series");
  const start = new Date();
  start.setHours(0, 0, 0, 0);
  assert.equal(back.get("since"), start.toISOString());
});

test("anAnswerForARangeNoLongerPickedIsDropped", async (t) => {
  t.after(() => {
    todayServe = null;
  });
  await todayStart(t);
  const slow = deferred();
  todayServe = (n) => (n === 1 ? slow.promise : { sessions: 30, calls: 300 });
  rangeBtn("7 days").fire("click"); // request 1, held
  await settle();
  rangeBtn("30 days").fire("click");
  await settle();
  t.mock.timers.tick(SPACING * 2);
  await settle();
  slow.resolve({ sessions: 7, calls: 70 }); // the 7-day answer arrives late
  await settle();
  t.mock.timers.tick(SPACING * 2);
  await settle();
  assert.match(todayText(), /30 sessions 300 model calls/, "the 30-day numbers are shown");
  assert.doesNotMatch(todayText(), /\b70\b/);
});

// spec 064 AC6: the account is kept in the URL, sent to the server, combined with kind and q,
// and goes back to page 1; Back restores it.
const accountSelect = () => byTag(page(), "select")[0];
const pick = async (label) => {
  accountSelect().value = label;
  accountSelect().fire("change");
  await settle();
};
const accountsAnswer = () => ({ items: [sess("a", "alpha", stamp(2))], next_after: null, total: 5, scanned: 5, accounts: ["personal", "work"] });

test("pickingAnAccountIsAHistoryEntryAndSendsItWithKindAndSearch", async (t) => {
  await fresh(t, "#/?kind=look&q=zed&page=2", accountsAnswer);
  assert.deepEqual(accountSelect().children.map((o) => o.value), ["", "personal", "work"]);
  sessionReqs.length = 0;
  entries.length = 0;
  await pick("work");
  assert.deepEqual(entries, [["push", "#/?kind=look&q=zed&account=work"]], "page 1 again");
  assert.deepEqual(reqObj(lastReq()), { kind: "look", q: "zed", account: "work" });
  assert.equal(accountSelect().value, "work");
  kindBtn("All").fire("click");
  await settle();
  assert.equal(hash, "#/?q=zed&account=work", "a kind click keeps the account");
  input().value = "";
  input().fire("keydown", { key: "Escape" });
  input().fire("search");
  await settle();
  assert.equal(hash, "#/?account=work", "clearing the search keeps it");
  assert.deepEqual(reqObj(lastReq()), { account: "work" }, "no offset with an account");
  await pick("");
  assert.equal(hash, "#/");
  assert.deepEqual(reqObj(lastReq()), {});
});

test("aLinkWithAnAccountAndClearOnAnEmptyList", async (t) => {
  await fresh(t, "#/?account=gone", () => ({ items: [], next_after: null, total: 5, scanned: 5, accounts: ["work"] }));
  assert.deepEqual(reqObj(lastReq()), { account: "gone" });
  assert.equal(accountSelect().value, "gone");
  assert.match(text(), /No sessions match the account "gone"\./);
  byTag(withClass(page(), "sp-empty")[0], "button")[0].fire("click");
  await settle();
  assert.equal(hash, "#/");
  assert.equal(accountSelect().value, "");
});

// spec 064 AC11: a picked account leaves the rows, the pager and the notes on screen as they
// are until its answer is here; then all of it changes at once.
const heldAnswers = () => {
  const gates = {};
  const answers = {
    "": { items: rows(1, 50), next_after: "t1", total: 90, scanned: 50, accounts: ["personal", "work"] },
    work: { items: [sess("w1", "work one", stamp(2))], next_after: null, total: 90, scanned: 90, checking: 3, accounts: ["personal", "work"] },
    personal: { items: [], next_after: null, total: 90, scanned: 90, accounts: ["personal", "work"] },
  };
  const answer = async (p) => {
    const account = p.get("account") || "";
    if (gates[account]) await gates[account].promise;
    return gates[account]?.body || answers[account];
  };
  return { gates, answer };
};
const screen = () => ({ ids: ids(), pager: pagerEl().hidden ? "" : textOf(pagerEl()), text: textOf(box()) });

test("aPickedAccountKeepsTheRowsUntilItsAnswerReplacesThemAtOnce", async (t) => {
  const { gates, answer } = heldAnswers();
  await fresh(t, "#/", answer);
  const before = screen();
  assert.equal(before.ids.length, 50);
  box().scrollTop = 400;
  gates.work = deferred();
  await pick("work");
  assert.equal(hash, "#/?account=work");
  assert.equal(accountSelect().value, "work");
  assert.deepEqual(screen(), before, "rows and pager as they were");
  assert.equal(box().attrs["aria-busy"], "true");
  assert.equal(box().scrollTop, 400);
  assert.doesNotMatch(text(), /Loading sessions…|still being checked/);
  gates.work.resolve();
  await settle();
  assert.deepEqual(ids(), ["w1"]);
  assert.equal(box().attrs["aria-busy"], "false");
  assert.equal(box().scrollTop, 0, "the new rows start at the top");
  assert.match(text(), /3 sessions still being checked/);
  // an account with no sessions, and Back
  gates.personal = deferred();
  await pick("personal");
  assert.deepEqual(ids(), ["w1"]);
  gates.personal.resolve();
  await settle();
  assert.match(text(), /No sessions match the account "personal"\./);
  gates.work = deferred();
  await go("#/?account=work");
  assert.match(text(), /No sessions match the account "personal"\./, "what was shown stays, not a loader");
  assert.equal(accountSelect().value, "work");
  gates.work.resolve();
  await settle();
  assert.deepEqual(ids(), ["w1"]);
});

// 074 item 6: a picked account is a pick for the whole page. The six numbers, the chart, both tables
// and the rows are read for it and change in one go, when the last of them is here.
const PARTS = ["/api/today", "/api/time", "/api/costs", "/api/tools"];
const partCost = (usd) => ({ main: { calls: 1, cost: { usd, priced: 1 } }, subagents: { calls: 0, cost: { usd: "0", priced: 0 } }, total: { calls: 1, cost: { usd, priced: 1 } } });
const partAnswers = (n) => ({
  "/api/today": { sessions: n, calls: 100 + n, changed: 0 },
  "/api/time": { sessions: 1, turns: 1, clock_ms: n * 1000, model_ms: n * 1000, tools_ms: 0, waiting_ms: 0 },
  "/api/costs": { items: [{ model: `model-${n}`, ...partCost(`${n}`) }], total: partCost(`${n}`) },
  "/api/tools": { sessions: 1, sessions_without_hooks: 0, items: [{ name: `Tool${n}`, calls: n, failed: 0, timed: 0 }] },
});
// what each part says: the number that its answer was made with, and the first row's id
const partsOnScreen = () => {
  const number = (cls, re) => (textOf(withClass(page(), cls)[0]).match(re) || [])[1];
  const chart = textOf(withClass(page(), "tc-total")[0]);
  return [textOf(withClass(page(), "fact")[1]).match(/\d+/)?.[0], chart.match(/^(\d+)s in turns/)?.[1] ?? chart, number("sp-costs", /model-(\d+)/), number("sp-tools", /Tool(\d+)/), ids()[0]];
};
async function partsPage(t) {
  t.after(() => {
    for (const p of PARTS) {
      delete replies[p];
      delete holds[p];
    }
  });
  Object.assign(replies, partAnswers(11));
  const { gates, answer } = heldAnswers();
  await fresh(t, "#/", answer);
  assert.deepEqual(partsOnScreen(), ["11", "11", "11", "11", "r1"]);
  const urls = [];
  const real = globalThis.fetch;
  globalThis.fetch = (url) => {
    urls.push(String(url));
    return real(url);
  };
  t.after(() => (globalThis.fetch = real));
  // the accounts that each part was asked for since the last look
  const asked = () => Object.fromEntries(PARTS.map((p) => [p, urls.filter((u) => u.startsWith(`${p}?`)).map((u) => new URLSearchParams(u.split("?")[1]).get("account"))]));
  return { gates, asked, urls };
}

test("aPickedAccountChangesEveryPartOfThePageAtOnce", async (t) => {
  const { gates, asked, urls } = await partsPage(t);
  const gate = Object.fromEntries(PARTS.map((p) => [p, deferred()]));
  for (const p of PARTS) holds[p] = gate[p].promise;
  gates.work = deferred();
  Object.assign(replies, partAnswers(12));
  await pick("work");
  assert.deepEqual(asked(), Object.fromEntries(PARTS.map((p) => [p, ["work"]])), "each is asked once, for it");
  assert.equal(withClass(page(), "sl-totals")[0].attrs["aria-busy"], "true");
  assert.deepEqual(["sp-costs", "sp-tools"].map((c) => withClass(page(), c)[0].dataset.old), ["1", "1"], "old numbers, which fade when it takes long");
  gates.work.resolve();
  for (const p of PARTS.slice(1)) {
    gate[p].resolve();
    await settle();
    assert.deepEqual(partsOnScreen(), ["11", "11", "11", "11", "r1"], `not before all are here (${p})`);
  }
  gate["/api/today"].resolve();
  await settle();
  assert.deepEqual(partsOnScreen(), ["12", "12", "12", "12", "w1"]);
  assert.equal(withClass(page(), "sl-totals")[0].attrs["aria-busy"], "false");
  assert.deepEqual(["sp-costs", "sp-tools"].map((c) => withClass(page(), c)[0].dataset.old), [undefined, undefined]);
  // a search and a filter are the list's alone
  urls.length = 0;
  kindBtn("Active").fire("click");
  await settle();
  assert.deepEqual(asked(), Object.fromEntries(PARTS.map((p) => [p, []])));
  // the range, with the account still picked: every part but the rows
  Object.assign(replies, partAnswers(13));
  holds["/api/tools"] = (gate["/api/tools"] = deferred()).promise;
  byTag(page(), "button").find((b) => b.textContent === "7 days").fire("click");
  await settle();
  assert.deepEqual(partsOnScreen().slice(0, 4), ["12", "12", "12", "12"]);
  gate["/api/tools"].resolve();
  await settle();
  assert.deepEqual(partsOnScreen().slice(0, 4), ["13", "13", "13", "13"]);
  assert.deepEqual(asked(), Object.fromEntries(PARTS.map((p) => [p, ["work"]])));
  byTag(page(), "button").find((b) => b.textContent === "Today").fire("click");
  await settle();
});

// The gateway may still be reading the sessions of a range: the rows do not wait for that, no number
// that is too low is shown, and the parts come together once they are there.
test("anAccountStillBeingReadKeepsTheOldNumbersAndHoldsUpNoRows", async (t) => {
  const { asked } = await partsPage(t);
  for (const p of PARTS) replies[p] = { __status: 504, code: "still_reading", message: "still reading this range" };
  await pick("work");
  assert.deepEqual(partsOnScreen(), ["11", "reading…", "11", "11", "w1"]);
  assert.equal(withClass(page(), "sl-totals")[0].attrs["aria-busy"], "true");
  t.mock.timers.tick(500);
  await settle();
  assert.deepEqual(partsOnScreen(), ["11", "reading…", "11", "11", "w1"]);
  Object.assign(replies, partAnswers(12));
  t.mock.timers.tick(500);
  await settle();
  assert.deepEqual(asked(), Object.fromEntries(PARTS.map((p) => [p, ["work", "work", "work"]])), "asked again until it was there");
  assert.deepEqual(partsOnScreen(), ["12", "12", "12", "12", "w1"]);
});

// Left while a pick is under way: nothing asks again behind another page, and coming back never
// shows the totals of all accounts beside the rows of one.
test("aPickLeftHalfWayAsksNoMoreAndComesBackWithoutTheOldTotals", async (t) => {
  const { gates, asked, urls } = await partsPage(t);
  gates.work = deferred();
  for (const p of PARTS) replies[p] = { __status: 504, code: "still_reading", message: "still reading this range" };
  await pick("work");
  const left = ["time-chart", "sp-costs", "sp-tools"].map((cls) => withClass(page(), cls)[0]);
  await go("#/help");
  for (const part of left) part.isConnected = false; // as a browser says of what is taken out
  urls.length = 0;
  for (let i = 0; i < 6; i++) {
    t.mock.timers.tick(500);
    await settle();
  }
  assert.deepEqual(asked(), Object.fromEntries(PARTS.map((p) => [p, []])), "nothing is asked for from another page");
  gates.work.resolve();
  await go("#/?account=work");
  assert.deepEqual([ids()[0], partsOnScreen()[0]], ["w1", undefined], "no number of the other accounts");
  Object.assign(replies, partAnswers(12));
  t.mock.timers.tick(500);
  await settle();
  assert.deepEqual(partsOnScreen(), ["12", "12", "12", "12", "w1"]);
});

// One part that fails says so in its place; it does not keep the others.
test("aFailedPartDoesNotHoldUpTheOthers", async (t) => {
  await partsPage(t);
  Object.assign(replies, partAnswers(12), { "/api/tools": { __status: 500, code: "store_error", message: "the store could not be read" } });
  await pick("work");
  assert.deepEqual(partsOnScreen().filter((_, i) => i !== 3), ["12", "12", "12", "w1"]);
  assert.match(textOf(withClass(page(), "sp-tools")[0]), /the store could not be read/);
  // back on another page and again here, the totals of another account are not shown
  await go("#/help");
  Object.assign(replies, partAnswers(13));
  const gate = deferred();
  holds["/api/today"] = gate.promise;
  await go("#/");
  assert.equal(withClass(withClass(page(), "fact")[1], "skel").length, 1, "grey bars, not the numbers of the account before");
  gate.resolve();
  await settle();
  assert.equal(partsOnScreen()[0], "13");
});

test("theLastOfTwoQuickPicksWins", async (t) => {
  const { gates, answer } = heldAnswers();
  await fresh(t, "#/?account=work", answer);
  gates[""] = deferred();
  gates.personal = deferred();
  await pick("");
  await pick("personal");
  assert.deepEqual(ids(), ["w1"]);
  gates[""].resolve();
  await settle();
  assert.deepEqual(ids(), ["w1"], "the first pick's late answer is dropped");
  gates.personal.resolve();
  await settle();
  assert.match(text(), /No sessions match the account "personal"\./);
});

test("aFailedPickShowsTheErrorAndRetryReadsThePickedAccount", async (t) => {
  const { gates, answer } = heldAnswers();
  await fresh(t, "#/", answer);
  gates.work = { promise: Promise.resolve(), body: { __status: 504, message: "too slow" } };
  await pick("work");
  assert.deepEqual(ids(), [], "no rows of another account beside the error");
  assert.match(textOf(box()), /too slow/);
  delete gates.work;
  byTag(box(), "button")[0].fire("click");
  await settle();
  assert.deepEqual(ids(), ["w1"]);
});

test("leavingDuringAPickNeverShowsTheOldRowsUnderTheNewAccount", async (t) => {
  const { gates, answer } = heldAnswers();
  await fresh(t, "#/", answer);
  gates.work = deferred();
  await pick("work");
  await go("#/ungrouped");
  await go("#/?account=work");
  assert.deepEqual(ids(), []);
  assert.match(text(), /Loading sessions…/);
  gates.work.resolve();
  await settle();
  assert.deepEqual(ids(), ["w1"]);
});

// 074: a filter, a search, a page and Back keep what is on screen as an account does. gated answers
// kind=<k> and q=<k> once its gate opens.
const gated = () => {
  const gates = {};
  const answer = async (p) => {
    const key = p.get("kind") || p.get("q") || p.get("offset") || "";
    if (gates[key]) await gates[key].promise;
    return gates[key]?.body || { items: key ? [sess(`${key}1`, key, stamp(2))] : rows(1, 50), next_after: null, total: 90, scanned: 90 };
  };
  return { gates, answer };
};

test("aFilterASearchAndBackKeepTheRowsUntilTheAnswer", async (t) => {
  const { gates, answer } = gated();
  await fresh(t, "#/", answer);
  const all = screen();
  gates.look = deferred();
  kindBtn("Needs a look").fire("click");
  await settle();
  assert.deepEqual(screen(), all);
  assert.equal(kindBtn("Needs a look").attrs["aria-pressed"], "true");
  // the pager on screen is the old query's: it turns no page of the new one
  const asked = sessionReqs.length;
  pagerBtn(NEXT).fire("click");
  await settle();
  assert.equal(hash, "#/?kind=look");
  assert.equal(sessionReqs.length, asked);
  gates.look.resolve();
  await settle();
  assert.deepEqual(ids(), ["look1"]);
  const look = screen();
  gates[""] = deferred();
  await go("#/");
  assert.deepEqual(screen(), look, "Back keeps them too");
  assert.equal(kindBtn("All").attrs["aria-pressed"], "true");
  gates[""].resolve();
  await settle();
  assert.equal(ids().length, 50);
  gates.zed = deferred();
  input().value = "zed";
  input().fire("search");
  await settle();
  assert.deepEqual(screen(), all, "a search");
  gates.zed.resolve();
  await settle();
  assert.deepEqual(ids(), ["zed1"]);
  assert.equal(skeletons().length, 0);
});

test("aSecondFilterDuringTheWaitWinsAndAnErrorDropsTheRows", async (t) => {
  const { gates, answer } = gated();
  await fresh(t, "#/", answer);
  gates.look = deferred();
  gates.active = deferred();
  kindBtn("Needs a look").fire("click");
  kindBtn("Active").fire("click");
  await settle();
  assert.equal(kindBtn("Active").attrs["aria-pressed"], "true");
  assert.equal(ids().length, 50);
  gates.look.resolve();
  await settle();
  assert.equal(ids().length, 50, "the first click's late answer is dropped");
  gates.active.resolve();
  await settle();
  assert.deepEqual(ids(), ["active1"]);
  // a failed answer leaves no row and no count of the filter before
  gates.hooks = { promise: Promise.resolve(), body: { __status: 504, message: "too slow" } };
  kindBtn("No model calls").fire("click");
  await settle();
  assert.deepEqual(ids(), []);
  assert.match(textOf(box()), /too slow/);
  assert.equal(pagerBtn(NEXT).disabled, true, "where the next page starts is not known");
  // after an error the grey rows show
  gates.hooks = deferred();
  byTag(box(), "button")[0].fire("click");
  await settle();
  assert.ok(skeletons().length > 0);
  assert.equal(withClass(box(), "late").length, 0, "at once");
  gates.hooks.resolve();
  await settle();
  assert.deepEqual(ids(), ["hooks1"]);
});

test("aLiveSessionDuringTheWaitJoinsNoOldRowsAndIsReadAfterIt", async (t) => {
  const { gates, answer } = gated();
  await fresh(t, "#/?kind=look", answer);
  gates[""] = deferred();
  await go("#/");
  const before = screen();
  streams.at(-1).emit("session", sess("new", "brand new", stamp(50)));
  await settle();
  assert.deepEqual(screen(), before, "not among the rows of the filter before");
  gates[""].resolve();
  await settle();
  assert.equal(ids().length, 50);
  const asked = sessionReqs.length;
  t.mock.timers.tick(500);
  await settle();
  assert.equal(sessionReqs.length, asked + 1, "read again once, as after a first load");
});

// A list come back to with another filter is a new page: it has no rows on screen to keep, and its
// grey rows wait a moment, so a fast answer shows none.
test("comingBackToAnotherFilterShowsNoGreyForAFastAnswer", async (t) => {
  const { gates, answer } = gated();
  await fresh(t, "#/?kind=look", answer);
  await go("#/ungrouped");
  gates[""] = deferred();
  await go("#/");
  assert.deepEqual(ids(), [], "no rows of the other filter");
  assert.equal(withClass(box(), "late").length, 1);
  const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8");
  assert.match(css, /\.sl-loading\.late \{ animation: wait-in 0s \.2s backwards; \}/);
  gates[""].resolve();
  await settle();
  assert.equal(ids().length, 50);
});

// the first paint waits for the list's first answer, or its error, and never for another page
test("theFirstAnswerOrAnotherPageEndsTheHeldFirstPaint", async (t) => {
  const root = document.documentElement;
  const { gates, answer } = heldAnswers();
  await fresh(t, "#/ungrouped", answer);
  root.setAttribute("data-boot", "list");
  gates.work = deferred();
  await go("#/?account=work");
  assert.equal(root.attrs["data-boot"], "list");
  gates.work.resolve();
  await settle();
  assert.equal(root.attrs["data-boot"], undefined);
  root.setAttribute("data-boot", "list");
  await go("#/ungrouped");
  assert.equal(root.attrs["data-boot"], undefined);
  root.setAttribute("data-boot", "list");
  await go("#/?account=work");
  assert.equal(root.attrs["data-boot"], undefined);
  serve = () => null;
  root.setAttribute("data-boot", "list");
  await go("#/?account=personal");
  assert.equal(root.attrs["data-boot"], undefined, "an error is shown too");
});

// 073 AC26: the first run turns into the list when the first session arrives over the stream,
// with no reload.
test("theFirstSessionOverTheStreamTurnsTheFirstRunIntoTheList", async (t) => {
  const none = () => ({ items: [], next_after: null, total: 0, scanned: 0 });
  await fresh(t, "#/", none);
  assert.ok(firstRunShown());
  const page = byId("app").children[0];
  const streamsBefore = streams.length;
  serve = () => ({ items: [sess("a", "alpha", stamp(5))], next_after: null, total: 1, scanned: 1 });
  streams.at(-1).emit("session", sess("a", "alpha", stamp(5)));
  t.mock.timers.tick(5000);
  await settle();
  assert.equal(firstRunShown(), false);
  assert.deepEqual(ids(), ["a"]);
  assert.equal(byId("app").children[0], page, "the same page, not a new one");
  assert.equal(streams.length, streamsBefore, "the stream is not restarted");
});

// 074: on a big store the first totals of a long range take longer than one request may. The
// strip waits as it does for any answer and asks again by itself; only a read that failed is
// an error, and no number is shown before the right ones.
test("totalsStillBeingReadAreAskedForAgainUntilTheyAreThere", async (t) => {
  t.after(() => {
    delete replies["/api/today"];
    document.hidden = false;
  });
  todayServe = null;
  const strip = () => withClass(page(), "sl-totals")[0];
  const press = (label) => byTag(page(), "button").find((b) => textOf(b).trim() === label).fire("click");
  // a range whose read failed has no numbers to keep
  replies["/api/today"] = { __status: 500, code: "store_error", message: "the store could not be read" };
  await fresh(t);
  press("7 days");
  await settle();
  assert.match(textOf(page()), /the store could not be read/, "a failed read is an error");
  replies["/api/today"] = { __status: 504, code: "still_reading", message: "the gateway is still reading these calls" };
  const before = todayReqs.length;
  const asks = () => todayReqs.length - before;
  press("Try again");
  await settle();
  assert.equal(asks(), 1);
  const waiting = () => {
    assert.equal(strip().attrs["aria-busy"], "true");
    assert.doesNotMatch(textOf(strip()), /[0-9]|still reading|Try again/, "grey bars: no number and no error");
  };
  waiting();
  t.mock.timers.tick(500);
  await settle();
  assert.equal(asks(), 2, "asked again");
  waiting();
  // nobody sees the page: it waits until somebody does
  document.hidden = true;
  t.mock.timers.tick(5000);
  await settle();
  assert.equal(asks(), 2, "a hidden tab asks nothing");
  document.hidden = false;
  replies["/api/today"] = { sessions: 7, calls: 41, changed: 3 };
  for (const fn of docListeners.visibilitychange) fn();
  await settle();
  assert.equal(strip().attrs["aria-busy"], "false");
  assert.match(textOf(strip()), /41/);
  // a page that was left asks no more
  replies["/api/today"] = { __status: 504, code: "still_reading", message: "x" };
  await go("#/ungrouped");
  await go("#/");
  assert.match(textOf(strip()), /41/, "numbers that are there stay");
  await go("#/ungrouped");
  const left = todayReqs.length;
  t.mock.timers.tick(5000);
  await settle();
  assert.equal(todayReqs.length, left);
});
