import test from "node:test";
import assert from "node:assert/strict";
import { all, installDom, textOf, withClass } from "./dom-stub.js";

// Spec 051 (#31) AC17: a live update that changes one value keeps the strip, its
// facts, the "Needs a look" list and the running turn's header in the document; only the
// text that changed changes. Nodes kept means no flicker and no layout shift.

installDom();
const { createSessionPage } = await import("../web/session-page.js");

const mark = (glyph, word) => ({ glyph, word });
const look = (id, title) => ({ tone: "warn", glyph: "!", title, sub: `sub ${id}`, go: "Open", target: { kind: "call", id } });
const tool = (id, n) => ({ id, name: "Bash", kind: "command", state: mark("✓", "ok"), chip: "ok", summary: `cmd ${id}`, added: 0, removed: 0, dur_ms: 1000, call_n: n, turn: 1, effects: [] });
const step = (n, tools) => ({ n, exchange_id: `e${n}`, at: "2026-11-10T10:00:05Z", dur_ms: 1000, did: "ran", tools });

function view({ clock = 1000, tools = 1, needs = [look("e1", "First thing")], more = 0, status = mark("●", "active"), hash = "h1", answer = "", sideCalls = 1, running = false } = {}) {
  const ts = Array.from({ length: tools }, (_, i) => tool(`t${i + 1}`, i + 1));
  return {
    version: "v1",
    overview: { title: "T", title_source: "generated", status, client: "c", key: "k", models: ["m1"], from: "2026-11-10T10:00:00Z", to: "2026-11-10T10:05:00Z", time: { clock_ms: clock, model_ms: 1, tool_ms: 1, wait_ms: 0, between_ms: 0 }, files: { changed: 0, added: 0, removed: 0, read: 0 }, commands: { count: 0, longest: "", longest_ms: 0 }, sites: { count: 0, connections: 0 }, context: { last: 1 }, needs_look: needs, more_look: more, tokens: {} },
    side_calls: Array.from({ length: sideCalls }, (_, i) => ({ n: 90 + i, name: "title", exchange_id: `s${i}`, at: "2026-11-10T10:00:01Z", dur_ms: 5, status: "200" })),
    turns: [{
      n: 1, hash, running, prompt: "prompt 1", answer, at: "2026-11-10T10:00:00Z", clock_ms: clock, model_ms: 500, tool_ms: 500, wait_ms: 0,
      counts: { calls: tools, tools, changed: 0, read: 0, searched: 0, sites: 0, failed: 0 },
      steps: ts.map((x, i) => step(i + 1, [x])),
    }],
    between: [],
    files: { coverage: "", changed: [], read: [], searches: [] },
    commands: { coverage: "", items: [] },
    sites: { coverage: "", items: [] },
    context: { coverage: "", now: 1, first: 1, growth: 0, peak: 1, main: [], subs: [] },
  };
}

function setup() {
  const opened = [];
  const page = createSessionPage({
    callHref: (id) => `#/sessions/s1/call/${id}`,
    loadTool: async () => ({}), loadDiff: async () => ({}), loadContent: async () => ({}),
    openCall: (id) => opened.push(id),
  });
  globalThis.document.getElementById = (id) => all(page.el).find((e) => e.id === id) || null;
  return { page, opened };
}
const inPage = (page, node) => all(page.el).includes(node);
const grab = (page) => {
  const strip = withClass(page.el, "strip").at(-1);
  const turn = all(page.el).find((e) => e.id === "turn-1");
  const list = withClass(page.el, "look-list")[0];
  const fact = (cls) => withClass(strip, cls)[0];
  const [time, context] = [fact("time"), fact("context")];
  return {
    strip,
    time,
    context,
    look: fact("look-fact"),
    list,
    items: all(list).filter((e) => e.tagName === "li"),
    turn,
    head: withClass(turn, "th")[0],
    h2: all(turn).find((e) => e.id === "h-1"),
    dur: withClass(turn, "dur")[0],
    prompt: withClass(turn, "prompt")[0],
  };
};

test("liveUpdateKeepsTheStripAndTheNeedsLookNodes", () => {
  const { page, opened } = setup();
  page.setView(view());
  const a = grab(page);
  assert.equal(a.list.hidden, true, "closed at first");
  a.look.fire("click");
  assert.equal(grab(page).list.hidden, false);
  assert.equal(a.look.attrs["aria-expanded"], "true");
  assert.match(textOf(a.time), /1\.0s/);

  page.applyEvent({ ...view({ clock: 62000, needs: [look("e1", "First thing renamed"), look("e2", "Second thing")], more: 3 }), full: false, order: [1] });
  const b = grab(page);
  for (const k of ["strip", "time", "context", "look", "list"]) assert.equal(b[k], a[k], `the ${k} is the same node`);
  assert.equal(b.list.hidden, false, "the list stays open");
  assert.equal(b.items[0], a.items[0], "an item that stays is the same node");
  assert.equal(b.items.length, 3, "two items and the line for the rest");
  for (const n of [a.strip, a.time, a.context, a.list, a.items[0]]) assert.ok(inPage(page, n), "still in the document");
  assert.match(textOf(b.time), /1m 02s/);
  assert.match(textOf(b.items[0]), /First thing renamed/);
  assert.match(textOf(b.list), /and 3 more/);

  // a kept item's button still opens its target
  all(b.items[0]).find((e) => e.tagName === "button").fire("click");
  assert.deepEqual(opened, ["e1"]);
  b.context.fire("click");
  assert.equal(page.side.selected(), "context");
});

test("liveUpdateKeepsTheRunningTurnsBoxAndHeader", () => {
  const { page } = setup();
  page.setView(view());
  const a = grab(page);
  page.applyEvent({ ...view({ clock: 5000, tools: 2, hash: "h2" }), full: false, order: [1] });
  const b = grab(page);
  assert.equal(b.turn, a.turn, "the turn article is the same node");
  assert.equal(b.head, a.head, "the turn header is the same node");
  assert.equal(b.h2, a.h2, "the heading is the same node");
  assert.equal(b.dur, a.dur, "the duration block is the same node");
  assert.equal(b.prompt, a.prompt, "an unchanged prompt block is the same node");
  for (const n of [a.turn, a.head, a.h2, a.dur, a.prompt]) assert.ok(inPage(page, n), "still in the document");
  assert.match(textOf(b.dur), /5\.0s/, "the header shows the new time");
  assert.match(textOf(b.turn), /cmd t2/, "the new tool call shows");
  assert.equal(b.head.parentNode, b.turn);
});

test("liveUpdateKeepsAnOpenChipAndFocusInTheRunningTurn", () => {
  const { page } = setup();
  page.setView(view());
  const a = grab(page);
  const chip = all(a.turn).find((x) => x.dataset.chip === "all");
  chip.fire("click");
  chip.focus();
  page.applyEvent({ ...view({ tools: 2, hash: "h2" }), full: false, order: [1] });
  const b = grab(page);
  const chip2 = all(b.turn).find((x) => x.dataset.chip === "all");
  assert.equal(chip2.attrs["aria-expanded"], "true", "the opened chip stays open");
  assert.equal(globalThis.document.activeElement, chip2, "focus follows the chip");
});

// The list is closed until asked for, so a first item never pushes the story down: only the
// strip's fact changes, from a quiet line to a button.
test("nothingToLookAtIsAQuietFactWithNoButton", () => {
  const { page } = setup();
  page.setView(view({ needs: [] }));
  const g = grab(page);
  assert.match(textOf(g.look), /nothing to check/);
  assert.notEqual(g.look.tagName, "button");
  assert.equal(g.list.hidden, true);
  page.applyEvent({ ...view({ needs: [look("e1", "First thing")] }), full: false, order: [1] });
  const b = grab(page);
  assert.equal(b.look.tagName, "button");
  assert.equal(b.list.hidden, true, "it does not open by itself");
});

// 051 #31 rework (D33): items that change while a turn runs wait for the turn's end, so
// nothing moves under the reader during a live turn.
test("needsLookChangesWaitForTheRunningTurnToEnd", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const { page } = setup();
  page.setView(view({ needs: [], running: true }));
  page.applyEvent({ ...view({ needs: [look("e1", "Failed thing"), look("e2", "Other")], more: 2, running: true, hash: "h2" }), full: false, order: [1] });
  let g = grab(page);
  assert.match(textOf(g.look), /nothing to check/);
  assert.equal(g.items.length, 0);

  page.applyEvent({ ...view({ needs: [look("e1", "Failed thing"), look("e2", "Other")], more: 2, answer: "Done.", hash: "h3" }), full: false, order: [1] });
  g = grab(page);
  assert.equal(g.items.length, 3, "the turn ended: the items show");
  assert.match(textOf(g.list), /Failed thing/);
  assert.match(textOf(g.list), /and 2 more/);
});

test("aPageOpenedMidTurnShowsTheItemsItWasSent", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const { page } = setup();
  page.setView(view({ needs: [look("e1", "Seen before")], running: true }));
  assert.match(textOf(grab(page).list), /Seen before/);
});

// 051 #31 rework (D34): the clocks only moved when new data was stored, so a long final
// answer froze them. A running turn's clock, its line in the turn list and the session's
// time fact now tick on their own, never backwards, in the same nodes.
test("runningTurnClocksTickWithoutNewData", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"], now: Date.parse("2026-11-10T10:00:38Z") });
  const { page } = setup();
  page.setView(view({ clock: 38000, running: true }));
  const a = grab(page);
  const toc = () => withClass(page.el, "toc-item")[0];
  assert.match(textOf(a.dur), /\b38s/);
  assert.match(textOf(a.time), /\b38s/);

  t.mock.timers.tick(15000);
  let g = grab(page);
  assert.equal(g.dur, a.dur, "the duration block is the same node");
  assert.equal(g.time, a.time, "the time fact is the same node");
  assert.match(textOf(g.dur), /\b53s/, "the turn's clock ticked");
  assert.match(textOf(g.time), /\b53s/, "the session's Time ticked");
  assert.match(textOf(toc()), /\b53s/, "the turn list's line ticked");

  // an update with no newer data does not take the clocks back
  page.applyEvent({ ...view({ clock: 38000, running: true, hash: "h2" }), full: false, order: [1] });
  g = grab(page);
  assert.match(textOf(g.dur), /\b53s/);
  assert.match(textOf(g.time), /\b53s/);
  assert.match(textOf(toc()), /\b53s/);

  // the turn ends: the server's numbers show and stay
  page.applyEvent({ ...view({ clock: 55000, answer: "Done.", hash: "h3" }), full: false, order: [1] });
  t.mock.timers.tick(5000);
  g = grab(page);
  assert.match(textOf(g.dur), /\b55s/);
  assert.match(textOf(g.time), /\b55s/);
});

test("finishedTurnClocksDoNotTick", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"], now: Date.parse("2026-11-10T10:00:38Z") });
  const { page } = setup();
  page.setView(view({ clock: 38000 }));
  t.mock.timers.tick(15000);
  const g = grab(page);
  assert.match(textOf(g.dur), /\b38s/);
  assert.match(textOf(g.time), /\b38s/);
});
