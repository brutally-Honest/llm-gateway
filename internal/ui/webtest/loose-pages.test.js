import test from "node:test";
import assert from "node:assert/strict";
import { byTag, installDom, textOf, withClass } from "./dom-stub.js";

// 073 AC11, AC13, AC18: the pages for what is not tied to a session, one call's own page and an
// address that names no page: a pager under a main list, "Show all N" under one inside a page,
// and one way to say that something is loading, failed or not there, always with a next step.
installDom();
const { createUngroupedPage } = await import("../web/ungrouped-list.js");
const { createUnassignedPage, hostNode } = await import("../web/effects-list.js");
const { createExchangePage, createUnknownPage } = await import("../web/exchange-detail.js");

const flat = (e) => textOf(e).replace(/\s+/g, " ").trim();
const call = (id) => ({ id, client: "client-a", models: ["m"], first_at: "2026-01-01T00:00:00Z", errors: 0, title: `call ${id}`, usage: {} });
const error = (status, message) => Object.assign(new Error(message), { status });
const nextStep = (el) => {
  const state = withClass(el, "state")[0];
  return [flat(byTag(state, "b")[0]), flat(withClass(state, "btn")[0]), withClass(state, "btn")[0]];
};

test("theCallListPagesBothWaysAndHidesThePagerWhenOnePageIsAll", () => {
  const asked = [];
  const pg = createUngroupedPage({ go: (d) => asked.push(d), retry() {} });
  pg.render({ page: 1, items: [call("a")], more: false });
  assert.equal(withClass(pg.el, "pager")[0].hidden, true);
  pg.render({ page: 1, items: [call("a")], more: true });
  const [prev, next] = byTag(withClass(pg.el, "pager")[0], "button");
  assert.deepEqual([prev.disabled, next.disabled], [true, false]);
  next.fire("click");
  pg.render({ page: 2, items: [call("b"), call("c")], more: false });
  assert.deepEqual([prev.disabled, next.disabled], [false, true]);
  prev.fire("click");
  assert.deepEqual(asked, [1, -1]);
  assert.equal(flat(withClass(pg.el, "pg-label")[0]), "Page 2");
  assert.equal(flat(withClass(pg.el, "pg-count")[0]), "2 calls on this page");
});

test("theCallListSaysThatItLoadsFailedOrIsEmpty", () => {
  let again = 0;
  const pg = createUngroupedPage({ go() {}, retry: () => again++ });
  pg.render({ loading: true });
  assert.match(flat(pg.el), /Loading the calls…/);
  assert.doesNotMatch(flat(pg.el), /Every model call is tied/, "nothing is said to be empty before it is known");
  pg.render({ err: error(500, "store boom") });
  const [title, text, b] = nextStep(pg.el);
  assert.deepEqual([title, text], ["✗ Could not load the calls", "Try again"]);
  b.fire("click");
  assert.equal(again, 1);
  pg.render({ items: [] });
  assert.deepEqual(nextStep(pg.el).slice(0, 2), ["Every model call is tied to a session", "All sessions"]);
});

test("manyHostsComeAPageAtATime", () => {
  const pg = createUnassignedPage({ getJSON: async () => ({ effects: [] }), retry() {} });
  const groups = Array.from({ length: 120 }, (_, i) => ({ host: `h${i}.example`, port: 443, count: 1, up: 0, down: 0, last: "2026-01-01T00:00:00Z", harness: false }));
  pg.render({ groups: { connections: 120, harness: 0, groups } });
  const rows = () => withClass(pg.el, "group-row").length;
  assert.equal(rows(), 50);
  assert.equal(flat(withClass(pg.el, "pg-label")[0]), "Page 1 of 3");
  const next = byTag(withClass(pg.el, "pager")[0], "button")[1];
  next.fire("click");
  next.fire("click");
  assert.equal(rows(), 20);
  assert.equal(next.disabled, true);
});

test("aLongFileListShowsTenAndThenAll", () => {
  const files = Array.from({ length: 12 }, (_, i) => ({ id: i + 1, kind: "file_change", change: "created", path: `/work/f${i}.txt`, size: 1, at: "2026-01-01T00:00:00Z", has_copy: i === 0 }));
  const pg = createUnassignedPage({ getJSON: async () => ({ content: "hello" }), retry() {} });
  const state = { groups: { connections: 0, harness: 0, groups: [] }, files };
  pg.render(state);
  const rows = () => withClass(pg.el, "effect-file_change").length;
  assert.equal(rows(), 10);
  const more = withClass(pg.el, "show-all")[0];
  assert.equal(more.textContent, "Show all 12 files");
  more.fire("click");
  assert.equal(rows(), 12);
  pg.render({ ...state });
  assert.equal(rows(), 12, "a live update does not fold it again");
});

test("anOpenedFileStaysOpenOverALiveUpdate", async () => {
  const files = [{ id: 1, kind: "file_change", change: "created", path: "/work/a.txt", size: 1, at: "2026-01-01T00:00:00Z", has_copy: true }];
  let reads = 0;
  const pg = createUnassignedPage({ getJSON: async () => { reads++; return { content: "hello" }; }, retry() {} });
  const state = { groups: { connections: 0, harness: 0, groups: [] }, files };
  pg.render(state);
  const show = () => byTag(withClass(pg.el, "act").find((c) => c.tagName === "td"), "button")[0];
  assert.equal(show().attrs["aria-expanded"], "false");
  show().fire("click");
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(show().textContent, "Hide");
  pg.render({ ...state, files: [...files] });
  assert.match(textOf(withClass(pg.el, "detail")[0]), /hello/);
  assert.equal(reads, 1, "and it is not read again");
  show().fire("click");
  assert.equal(withClass(pg.el, "detail")[0].hidden, true);
});

test("aHostKeepsItsTextAndBreaksOnlyAfterADotADashOrAColon", () => {
  const n = hostNode("a-long.host.example:8443");
  assert.deepEqual(n.children.filter((c) => c.tagName !== "wbr").map((c) => c.textContent), ["a-", "long.", "host.", "example:", "8443"]);
});

test("aCallThatIsGoneAndOneThatCouldNotBeReadSayWhichAndWhatToDo", () => {
  let again = 0;
  const pg = createExchangePage();
  pg.render({ exchange: null, err: error(404, "no such exchange") });
  assert.deepEqual(nextStep(pg.el).slice(0, 2), ["This call is not here", "All sessions"]);
  assert.equal(nextStep(pg.el)[2].href, "#/");
  pg.render({ exchange: null, err: error(500, "store boom"), retry: () => again++ });
  const [title, , b] = nextStep(pg.el);
  assert.equal(title, "✗ Could not load this call");
  b.fire("click");
  assert.equal(again, 1);
  assert.equal(byTag(pg.el, "h1").length, 1);
});

test("anUnknownAddressSaysSoAndLeadsToTheSessions", () => {
  const { el } = createUnknownPage();
  assert.equal(byTag(el, "h1")[0].textContent, "There is no page at this address");
  assert.equal(nextStep(el)[2].href, "#/");
});

// 073 AC37: no control of these pages takes the keyboard focus with it when it goes.
test("theFocusStaysInThePageWhenItsControlGoes", () => {
  const press = (b) => {
    b.focus();
    b.fire("click");
  };
  const focused = () => flat(document.activeElement);
  // the hosts page draws its pages itself, and its pager stays where it is
  const hosts = createUnassignedPage({ getJSON: async () => ({}), retry() {} });
  const groups = Array.from({ length: 51 }, (_, i) => ({ host: `h${i}.example`, port: 443, count: 1, harness: false }));
  hosts.render({ groups: { connections: 51, groups, harness: 0 } });
  const [prev, next] = byTag(withClass(hosts.el, "pager")[0], "button");
  press(next);
  assert.equal(flat(withClass(hosts.el, "pg-label")[0]), "Page 2 of 2");
  assert.equal(document.activeElement, prev, "Next is off on the last page");
  press(prev);
  assert.equal(document.activeElement, next);

  const calls = createUngroupedPage({ go() {}, retry: () => calls.render({ loading: true }) });
  calls.render({ err: error(500, "store broke") });
  press(nextStep(calls.el)[2]);
  assert.equal(focused(), "Calls not tied to a session", "the page's own heading");

  const one = createExchangePage();
  one.render({ exchange: null, err: error(500, "store broke"), retry: () => one.render({ exchange: null }) });
  press(nextStep(one.el)[2]);
  assert.equal(document.activeElement.tagName, "h1");
});
