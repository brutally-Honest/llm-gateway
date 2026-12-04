import test from "node:test";
import assert from "node:assert/strict";
import { all, installDom, textOf, withClass } from "./dom-stub.js";

// Spec 051 (#31) AC17: a live update that changes one value keeps the summary card, its
// tiles, the "Needs a look" list and the running turn's header in the document; only the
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
  const hero = withClass(page.el, "hero")[0];
  const turn = all(page.el).find((e) => e.id === "turn-1");
  const attn = withClass(hero, "attn")[0];
  return {
    hero,
    kpis: withClass(hero, "kpi"),
    attn,
    items: attn ? all(attn).filter((e) => e.tagName === "li") : [],
    turn,
    head: withClass(turn, "th")[0],
    h2: all(turn).find((e) => e.id === "h-1"),
    dur: withClass(turn, "dur")[0],
    prompt: withClass(turn, "prompt")[0],
  };
};

test("liveUpdateKeepsSummaryCardTilesAndNeedsLookNodes", () => {
  const { page, opened } = setup();
  page.setView(view());
  const a = grab(page);
  const side = withClass(a.hero, "side")[0];
  side.open = true; // the user opened the side calls
  assert.match(textOf(a.kpis[0]), /1\.0s/);

  page.applyEvent({ ...view({ clock: 62000, needs: [look("e1", "First thing renamed"), look("e2", "Second thing")], more: 3 }), full: false, order: [1] });
  const b = grab(page);
  assert.equal(b.hero, a.hero, "the summary card is the same node");
  assert.equal(b.kpis[0], a.kpis[0], "the Time tile is the same node");
  assert.equal(b.kpis[1], a.kpis[1], "the Context tile is the same node");
  assert.equal(b.attn, a.attn, "the Needs a look block is the same node");
  assert.equal(b.items[0], a.items[0], "an item that stays is the same node");
  assert.equal(b.items.length, 2);
  for (const n of [a.hero, a.kpis[0], a.kpis[1], a.attn, a.items[0]]) assert.ok(inPage(page, n), "still in the document");
  assert.match(textOf(b.kpis[0]), /1m 02s/, "the Time tile shows the new value");
  assert.match(textOf(b.items[0]), /First thing renamed/);
  assert.match(textOf(b.attn), /and 3 more/);
  assert.equal(withClass(b.hero, "side")[0], side, "side calls keep their node");
  assert.equal(side.open, true, "and stay open");

  // a kept item's button still opens its target
  b.items[0].children[0].fire("click");
  assert.deepEqual(opened, ["e1"]);
  // the Context tile still opens the context tab
  b.kpis[1].fire("click");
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
  const chip = withClass(a.turn, "chip").find((x) => x.dataset.chip === "all");
  chip.fire("click");
  chip.focus();
  page.applyEvent({ ...view({ tools: 2, hash: "h2" }), full: false, order: [1] });
  const b = grab(page);
  const chip2 = withClass(b.turn, "chip").find((x) => x.dataset.chip === "all");
  assert.equal(chip2.attrs["aria-expanded"], "true", "the opened chip stays open");
  assert.equal(globalThis.document.activeElement, chip2, "focus follows the chip");
});

test("endedSessionLeavesNoEmptyReserve", () => {
  const { page } = setup();
  page.setView(view({ status: mark("■", "ended") }));
  assert.equal(withClass(page.el, "hold").length, 0);
});

test("activeSessionReservesTheMoreLine", () => {
  const { page } = setup();
  page.setView(view());
  const a = grab(page);
  const hold = withClass(a.attn, "hold");
  assert.equal(hold.length, 1, "an empty line holds the place of 'and N more'");
  page.applyEvent({ ...view({ more: 2 }), full: false, order: [1] });
  const b = grab(page);
  assert.equal(withClass(b.attn, "hold").length, 0);
  assert.equal(withClass(b.attn, "muted-note")[0], hold[0], "the same line node now says 'and 2 more'");
  assert.match(textOf(b.attn), /and 2 more/);
});

// 051 #31 rework (D33): while the session is active the "Needs a look" box keeps one row's
// place, a "Nothing so far" line when it has no item, so its first item does not push the
// story down.
test("activeSessionWithNothingToLookAtKeepsTheBoxPlace", () => {
  const { page } = setup();
  page.setView(view({ needs: [] }));
  const a = grab(page);
  assert.ok(a.attn, "the box shows while the session is active");
  assert.equal(a.items.length, 1, "one placeholder row");
  assert.ok(a.items[0].className.split(" ").includes("none"));
  assert.match(textOf(a.attn), /Nothing so far/);

  page.applyEvent({ ...view({ needs: [look("e1", "First thing")] }), full: false, order: [1] });
  const b = grab(page);
  assert.equal(b.attn, a.attn, "the box is the same node");
  assert.equal(b.items.length, 1, "the item takes the placeholder's row");
  assert.match(textOf(b.attn), /First thing/);
  assert.doesNotMatch(textOf(b.attn), /Nothing so far/);
});

test("endedSessionWithNothingToLookAtHasNoBox", () => {
  const { page } = setup();
  page.setView(view({ needs: [], status: mark("■", "ended") }));
  assert.equal(grab(page).attn, undefined);
});

// 051 #31 rework (D33): items that change while a turn runs wait for the turn's end, so
// the box never moves the story during a live turn.
test("needsLookChangesWaitForTheRunningTurnToEnd", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const { page } = setup();
  page.setView(view({ needs: [], running: true }));
  page.applyEvent({ ...view({ needs: [look("e1", "Failed thing"), look("e2", "Other")], more: 2, running: true, hash: "h2" }), full: false, order: [1] });
  let g = grab(page);
  assert.equal(g.items.length, 1, "still the one placeholder row");
  assert.match(textOf(g.attn), /Nothing so far/);
  assert.doesNotMatch(textOf(g.attn), /Failed thing|and 2 more/);

  page.applyEvent({ ...view({ needs: [look("e1", "Failed thing"), look("e2", "Other")], more: 2, answer: "Done.", hash: "h3" }), full: false, order: [1] });
  g = grab(page);
  assert.equal(g.items.length, 2, "the turn ended: the items show");
  assert.match(textOf(g.attn), /Failed thing/);
  assert.match(textOf(g.attn), /and 2 more/);
});

test("aPageOpenedMidTurnShowsTheItemsItWasSent", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const { page } = setup();
  page.setView(view({ needs: [look("e1", "Seen before")], running: true }));
  assert.match(textOf(grab(page).attn), /Seen before/);
});

// 051 #31 rework (D34): the clocks only moved when new data was stored, so a long final
// answer froze them. A running turn's clock, its line in the turn list and the session's
// Time tile now tick on their own, never backwards, in the same nodes.
test("runningTurnClocksTickWithoutNewData", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"], now: Date.parse("2026-11-10T10:00:38Z") });
  const { page } = setup();
  page.setView(view({ clock: 38000, running: true }));
  const a = grab(page);
  const toc = () => withClass(page.el, "toc-item")[0];
  assert.match(textOf(a.dur), /\b38s/);
  assert.match(textOf(a.kpis[0]), /\b38s/);

  t.mock.timers.tick(15000);
  let g = grab(page);
  assert.equal(g.dur, a.dur, "the duration block is the same node");
  assert.equal(g.kpis[0], a.kpis[0], "the Time tile is the same node");
  assert.match(textOf(g.dur), /\b53s/, "the turn's clock ticked");
  assert.match(textOf(g.kpis[0]), /\b53s/, "the session's Time ticked");
  assert.match(textOf(toc()), /\b53s/, "the turn list's line ticked");

  // an update with no newer data does not take the clocks back
  page.applyEvent({ ...view({ clock: 38000, running: true, hash: "h2" }), full: false, order: [1] });
  g = grab(page);
  assert.match(textOf(g.dur), /\b53s/);
  assert.match(textOf(g.kpis[0]), /\b53s/);
  assert.match(textOf(toc()), /\b53s/);

  // the turn ends: the server's numbers show and stay
  page.applyEvent({ ...view({ clock: 55000, answer: "Done.", hash: "h3" }), full: false, order: [1] });
  t.mock.timers.tick(5000);
  g = grab(page);
  assert.match(textOf(g.dur), /\b55s/);
  assert.match(textOf(g.kpis[0]), /\b55s/);
});

test("finishedTurnClocksDoNotTick", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"], now: Date.parse("2026-11-10T10:00:38Z") });
  const { page } = setup();
  page.setView(view({ clock: 38000 }));
  t.mock.timers.tick(15000);
  const g = grab(page);
  assert.match(textOf(g.dur), /\b38s/);
  assert.match(textOf(g.kpis[0]), /\b38s/);
});
