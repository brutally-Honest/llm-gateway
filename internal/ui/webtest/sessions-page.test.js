import test from "node:test";
import assert from "node:assert/strict";
import { createSessionsPage, moveSelection, pageCount, rowCells, todayCells, untiedParts, unassignedRow } from "../web/sessions-page.js";
import { StubElement, all, byTag, installDom, textOf, withClass } from "./dom-stub.js";
import { upsertSession } from "../web/entries.js";
import { exact, tokens, when } from "../web/fmt.js";
import { handleKey, keyBar } from "../web/keys.js";

// dataCells are a row's data cells: the select and Export cells (spec 060) hold controls, not facts.
const dataCells = (tr) => byTag(tr, "td").filter((c) => c.className !== "sel");
// a cell's hover is on the link that fills it
const hover = (cell) => withClass(cell, "cover")[0].title;
const counter = (v) => ({ value: v, unreported: 0 });
const session = (o = {}) => ({
  id: "s1", session_key: "k-123", first_at: "2026-01-01T00:00:00Z", last_at: "2026-01-01T00:05:00Z", title: "Fix it",
  has_calls: true, has_hooks: true, model_calls: 3, errors: 5, main_errors: 2, active: false, hooks_only: false, models: ["m1", "m2"],
  tool_states: { ok: 4, failed: 1, "not-run": 0, unmatched: 1, pending: 2, "no-hooks": 0 },
  usage: { input: counter(10), output: counter(null), cache_write: counter(0), cache_read: counter(7) },
  effects: { changed: 2, read: 0, sites: 1 },
  list: { prompts: 2, main_calls: 3, side_calls: 1, commands: 4, clock_ms: 125000, folder: "~/work/proj", folder_full: "/home/u/work/proj", needs_look: 0, look_kinds: [] },
  ...o,
});

// spec 017 AC1, 073 AC2: two short lines of what it did, every count with its word; a count no
// call reported is "—".
test("rowShowsLabelledCounts", () => {
  const c = rowCells(session());
  assert.equal(c.title, "Fix it");
  assert.equal(c.key, "k-123", "the key is kept for the hover, never shown as the title");
  assert.equal(c.folder, "~/work/proj");
  assert.equal(c.folderFull, "/home/u/work/proj");
  assert.equal(c.model, "m1 and 1 more");
  assert.equal(c.models, "m1, m2", "the hover lists them all");
  assert.equal(c.work, "2 prompts");
  assert.equal(c.changes, "2 files · 4 commands · 1 site");
  assert.equal(c.workTitle, "3 model calls\n8 tool calls, 1 failed\n1 side call");
  assert.equal(c.time, "2m 05s");
  assert.equal(c.usage, "10 in · — out");
  assert.match(c.usageTitle, /^Tokens in: 10\nTokens out: not reported\nCache write: 0\nCache read: 7/);
  assert.equal(rowCells(session({ active: true })).active, true);
  const none = rowCells(session({ usage: {}, title: "" }));
  assert.equal(none.usage, "— in · — out");
  assert.equal(none.title, "no prompt captured");
  const one = rowCells(session({ list: { prompts: 1, user_commands: 1, subagents: 2, main_calls: 1, side_calls: 0, commands: 1, clock_ms: 900 }, effects: { changed: 1, read: 0, sites: 0 } }));
  assert.equal(one.work, "1 prompt · 1 ! command · 2 subagents");
  assert.equal(one.workTitle, "1 model call\n8 tool calls, 1 failed", "no side calls, no side count");
  assert.equal(one.changes, "1 file · 1 command", "027 C7b: the zero site is left out");
});

// 073 AC3: a row says what needs a look in a column of its own, "Active" where its time would
// be, and "No model calls" for a session only the hooks reported; an ordinary one says nothing.
test("theRowSaysActiveNeedsALookAndNoModelCalls", () => {
  const p = livePage([session({ id: "a" }), session({ id: "b", active: true }), session({ id: "c", hooks_only: true, has_calls: false })]);
  const cells = (id) => dataCells(p.row(id));
  assert.equal(cells("a").length, 6, "title, needs a look, what it did, cost, time, last active");
  assert.equal(textOf(cells("a")[1]).trim(), "", "nothing to say");
  assert.equal(withClass(cells("a")[5], "chip").length, 0);
  const active = withClass(cells("b")[5], "chip")[0];
  assert.equal(active.className, "chip ok");
  assert.equal(textOf(active).replace(/\s+/g, " ").trim(), "● Active");
  assert.match(active.title, /Last active .*\nStarted /);
  assert.equal(p.cell("c", 1), "No model calls");
  assert.equal(p.cell("c", 3), "—", "no cost and no tokens");
  // a live update that ends the session puts its time back
  p.page.update({ items: [session({ id: "b" })] });
  assert.equal(byTag(cells("b")[5], "time").length, 1);
});

// spec 027 C7b item 10: zero-valued parts are left out; a line with none says so.
test("zeroPartsOfWorkAndChangesAreLeftOut", () => {
  const empty = session({ tool_states: {}, list: { prompts: 0, main_calls: 0, side_calls: 0, commands: 0, clock_ms: 0 }, effects: { changed: 0, read: 0, sites: 0 }, main_errors: 0 });
  const e = rowCells(empty);
  assert.equal(e.work, "—");
  assert.equal(e.changes, "no changes");
  assert.equal(e.workTitle, "");
  const some = rowCells(session({ tool_states: {}, list: { prompts: 1, main_calls: 0, side_calls: 2, commands: 0, clock_ms: 0 }, effects: { changed: 0, read: 0, sites: 3 } }));
  assert.equal(some.work, "1 prompt");
  assert.equal(some.workTitle, "2 side calls");
  assert.equal(some.changes, "3 sites");
  const p = livePage([empty]);
  assert.equal(p.cell("s1", 2), "— no changes");
});

// spec 027 C7b item 11: a hooks-only row's cost cell is a single dash, with no tokens.
test("hooksOnlyCostCellIsASingleDash", () => {
  const p = livePage([session({ hooks_only: true, has_calls: false, usage: {}, models: [] })]);
  assert.equal(p.cell("s1", 3), "—");
  assert.equal(hover(dataCells(p.row("s1"))[3]), "");
  // a live update to a row with calls shows the counts again
  p.page.update({ items: [session()] });
  assert.equal(p.cell("s1", 3), "— 10 in · — out");
});

// spec 017 E5: a hooks-only row says it has no model calls, and shows no token counts.
test("hooksOnlyRowSaysNoModelCalls", () => {
  const h = rowCells(session({ hooks_only: true, has_calls: false, active: false, usage: {}, models: [] }));
  assert.equal(h.hooksOnly, true);
  assert.match(h.workTitle, /The gateway saw no request to the model\.\n8 tool calls, 1 failed/);
  assert.deepEqual([h.cost, h.usage, h.usageTitle, h.model], ["—", "", "", ""]);
  assert.equal(rowCells(session({ hooks_only: true, has_calls: false, active: true, usage: {}, models: [] })).active, true, "an active one is still active");
});

// spec 017 AC2, 073 AC3: failures in red with their count, the rest in amber as "N to check",
// each chip's hover saying what it counts.
test("rowSaysWhatNeedsALook", () => {
  const kinds = [{ kind: "failed_tool", count: 2, words: "2 failed tool calls" }, { kind: "outside_change", count: 3, words: "x" }];
  const p = livePage([session({ list: { ...session().list, needs_look: 5, look_kinds: kinds } })]);
  const chips = withClass(dataCells(p.row("s1"))[1], "chip");
  assert.deepEqual(chips.map((c) => [c.className, textOf(c).replace(/\s+/g, " ").trim()]), [["chip bad", "✗ 2 failed"], ["chip warn", "! 3 to check"]]);
  assert.deepEqual(chips.map((c) => c.title), ["2 tool calls failed", "3 files changed with no tool running"]);
  const kept = chips[0];
  p.page.update({ items: [session({ title: "again", list: { ...session().list, needs_look: 5, look_kinds: structuredClone(kinds) } })] });
  assert.equal(withClass(dataCells(p.row("s1"))[1], "chip")[0], kept, "the same kinds are not drawn again");
});

test("titleUpdatesWhenSessionEventArrives", () => {
  let rows = upsertSession([], session({ title: "" }));
  assert.equal(rowCells(rows[0]).title, "no prompt captured");
  rows = upsertSession(rows, session({ title: "Fix the parser" }));
  assert.equal(rows.length, 1);
  assert.equal(rowCells(rows[0]).title, "Fix the parser");
});

test("whatIsNotTiedToASessionIsOnePartEach", () => {
  assert.deepEqual(untiedParts({ items: [] }, 0), []);
  assert.deepEqual(untiedParts({ items: [{}], next_after: null }, 0), [{ href: "#/ungrouped", text: "1 model call" }]);
  assert.deepEqual(untiedParts({ items: [{}, {}], next_after: "tok" }, 0).map((p) => p.text), ["2+ model calls"]);
  assert.deepEqual(untiedParts(undefined, 1), [{ href: "#/effects/unassigned", text: "1 connection", after: "" }]);
  assert.deepEqual(untiedParts({ items: [] }, 10, 7)[0].after, " (7 of them the agent's own traffic)");
});

// spec 017 AC3, E1, 073 AC5: the server's totals, 0 for each when nothing ran; a total that is
// not known is "—", never 0.
test("totalsThatAreNotKnownNeverReadZero", () => {
  const t = todayCells(null);
  assert.deepEqual([t.sessions, t.calls, t.changed, t.input, t.output], ["—", "—", "—", "—", "—"]);
  const z = todayCells({ sessions: 0, calls: 0, changed: 0 });
  assert.deepEqual([z.sessions, z.calls, z.changed], ["0", "0", "0"]);
  const kb = keyBar({ name: "sessions" }, null);
  assert.equal(kb.level, "SESSIONS");
  assert.equal(kb.position, "");
  assert.ok(kb.shortcuts.length > 0);
});

const facts = (p) => withClass(withClass(p.page.el, "strip")[0], "fact");
const said = (node) => textOf(node).replace(/\s+/g, " ").trim();

// spec 017 AC3, 073 AC21: the strip holds the server's totals, the cost first; the sites total
// of a whole range is not in it.
test("todayLineShowsServerTotals", () => {
  const full = todayCells({ sessions: 2, calls: 5, changed: 7, sites: 3, input: counter(9), output: counter(0), cache_read: counter(1) });
  assert.deepEqual([full.sessions, full.calls, full.changed, full.sites, full.input, full.output], ["2", "5", "7", undefined, "9", "0"]);
  const p = livePage([session()]);
  p.page.update({ today: { sessions: 2, calls: 5, changed: 7, sites: 1, input: counter(3707), output: counter(null) } });
  assert.deepEqual(facts(p).slice(0, 6).map(said), ["— API-equivalent cost", "2 sessions", "5 model calls", "7 files changed", "3.7k tokens in", "— tokens out"]);
  assert.match(facts(p)[4].title, /Tokens in: 3,707/);
  assert.match(facts(p)[5].title, /Tokens out: not reported/);
  assert.match(facts(p)[2].title, /side calls included/);
  assert.ok(facts(p)[0].className.includes("first"));
  // spec 020 AC6, AC8: the day's API-equivalent cost, partial when calls were left out
  p.page.update({ today: { sessions: 2, calls: 5, changed: 7, sites: 1, input: counter(3707), output: counter(null),
    cost: { usd: "1.5", source: "Test", priced: 4, no_price: 1, no_price_models: ["m9"], no_usage: 0, errored: 0, estimated: 0, at_least: 0, partial: true } } });
  assert.equal(said(facts(p)[0]), "≥ $1.50 API-equivalent cost");
  assert.match(facts(p)[0].title, /1 call left out: no price for m9/);
});

// spec 029: the server filters, so the page shows every row it is given. A kind button asks
// the app (onKind) and is marked pressed once the app hands the kind back; typing is reported
// as text, never applied to the rows here. (Replaces the 017 AC4 browser-side filter tests.)
test("kindButtonsAskTheAppAndShowEveryRowGiven", () => {
  const rows = [session({ id: "a", title: "alpha" }), session({ id: "b", title: "beta" })];
  const p = livePage(rows, { onKind: (k) => asked.push(k) });
  const asked = [];
  const shown = () => byTag(p.page.el, "tr").filter((r) => r.dataset && r.dataset.id).map((r) => r.dataset.id);
  const kind = (label) => byTag(p.page.el, "button").find((b) => b.textContent === label);
  assert.deepEqual(byTag(withClass(p.page.el, "seg-group").find((g) => g.attrs["aria-label"] === "Show"), "button").map((b) => b.textContent), ["All", "Needs a look", "Active", "No model calls"]);
  assert.equal(kind("All").attrs["aria-pressed"], "true");
  kind("Needs a look").fire("click");
  kind("No model calls").fire("click");
  assert.deepEqual(asked, ["look", "hooks"]);
  assert.deepEqual(shown(), ["a", "b"], "a click filters nothing by itself");
  assert.equal(kind("All").attrs["aria-pressed"], "true", "the kind is the URL's, not the click's");
  p.page.update({ kind: "look", items: [rows[0]] });
  assert.equal(kind("Needs a look").attrs["aria-pressed"], "true");
  assert.equal(kind("All").attrs["aria-pressed"], "false");
  assert.deepEqual(shown(), ["a"]);
  const input = byTag(p.page.el, "input")[0];
  input.value = "zzz";
  input.fire("input");
  assert.deepEqual(shown(), ["a"], "typing does not narrow the rows");
  p.page.cancelSearch();
});

// the first run is in the page at all times, seen only when it is on
const firstRunShown = (el) => !withClass(el, "sl-first")[0].hidden;

// spec 029 C: an empty store, no match and a short page with more behind it say different things.
test("emptyStatesSayWhatIsTrue", () => {
  const text = (p) => textOf(p.page.el);
  const p = livePage([]);
  p.page.update({ loaded: true, items: [], total: 0, next_after: null });
  assert.ok(firstRunShown(p.page.el));
  // a filter or search on, nothing left to test: no match
  p.page.update({ kind: "active", q: "", total: 7, scanned: 7, next_after: null });
  assert.equal(text(p).split("No sessions match").length - 1, 1, "said once");
  assert.match(text(p), /No sessions match the filter "Active"\./);
  assert.equal(firstRunShown(p.page.el), false);
  p.page.update({ kind: "all", q: "zzz" });
  assert.match(text(p), /No sessions match the search "zzz"\./);
  assert.doesNotMatch(text(p), /filtering .* loaded/, "the old note is gone");
  // nothing yet but more rows to test: a muted line with the count scanned, › to go on
  p.page.update({ next_after: "tok", scanned: 500, total: 900 });
  assert.match(text(p), /No matches in the newest 500 sessions yet/);
  assert.doesNotMatch(text(p), /No sessions match/);
  assert.equal(withClass(p.page.el, "state").some((e) => /No matches in the newest/.test(textOf(e))), true, "the shared state part says it");
  const next = byTag(p.page.el, "button").find((b) => b.textContent === "Next ›");
  assert.ok(next, "Next continues the walk");
  assert.equal(next.disabled, false);
  assert.equal(byTag(p.page.el, "button").some((b) => b.textContent === "Load more"), false, "no Load more");
});

// the pager (spec 029 amendment): Previous, a "Page N of M" label ("Page N" filtered), Next.
test("pageCountIsAtLeastOne", () => {
  assert.equal(pageCount(0), 1);
  assert.equal(pageCount(50), 1);
  assert.equal(pageCount(51), 2);
  assert.equal(pageCount(560), 12);
});

const pagerOf = (p) => withClass(p.page.el, "pager")[0];
const pagerButtons = (p) => byTag(pagerOf(p), "button");
const pagerLabel = (p) => withClass(pagerOf(p), "pg-label")[0];
const pagerBtnOf = (p, label) => pagerButtons(p).find((b) => b.textContent === label);

test("unfilteredPagerIsPreviousLabelNextAndEndsDisabled", () => {
  const picked = [];
  const p = livePage([session()], { onPage: (n) => picked.push(n) });
  const nav = pagerOf(p);
  assert.equal(nav.tagName, "nav");
  assert.equal(nav.attrs["aria-label"], "Pages");
  p.page.update({ loaded: true, kind: "all", q: "", total: 440, page: 5 });
  assert.equal(nav.hidden, false);
  assert.equal(pagerLabel(p).textContent, "Page 5 of 9");
  assert.equal(pagerLabel(p).attrs.role, "status");
  assert.equal(pagerLabel(p).tagName, "span", "the label is not a button");
  assert.deepEqual(pagerButtons(p).map((b) => b.textContent), ["‹ Previous", "Next ›"], "two buttons, no numbers");
  assert.deepEqual(nav.children.map((c) => c.tagName), ["button", "span", "button", "span"]);
  assert.equal(nav.children[3].textContent, "440 sessions");
  pagerBtnOf(p, "‹ Previous").fire("click");
  pagerBtnOf(p, "Next ›").fire("click");
  assert.deepEqual(picked, [4, 6]);
  // the ends: Previous disabled on 1, Next on the last
  p.page.update({ page: 1 });
  assert.equal(pagerBtnOf(p, "‹ Previous").disabled, true);
  assert.equal(pagerBtnOf(p, "Next ›").disabled, false);
  p.page.update({ page: 9 });
  assert.equal(pagerLabel(p).textContent, "Page 9 of 9");
  assert.equal(pagerBtnOf(p, "‹ Previous").disabled, false);
  assert.equal(pagerBtnOf(p, "Next ›").disabled, true);
  // one page: the pager stays with nowhere to go; nothing at all: no pager
  p.page.update({ total: 50, page: 1 });
  assert.equal(nav.hidden, false);
  assert.deepEqual(pagerButtons(p).map((b) => b.disabled), [true, true]);
  p.page.update({ total: 0, items: [] });
  assert.equal(nav.hidden, true);
  assert.ok(firstRunShown(p.page.el));
});

test("filteredPagerSaysPageNAndNextFollowsNextAfter", () => {
  const p = livePage([session()]);
  p.page.update({ loaded: true, kind: "active", q: "", total: 900, page: 1, next_after: "t1" });
  assert.equal(pagerLabel(p).textContent, "Page 1");
  assert.equal(pagerBtnOf(p, "‹ Previous").disabled, true);
  assert.equal(pagerBtnOf(p, "Next ›").disabled, false);
  p.page.update({ page: 3, next_after: "t3" });
  assert.equal(pagerLabel(p).textContent, "Page 3");
  assert.equal(pagerBtnOf(p, "‹ Previous").disabled, false);
  p.page.update({ next_after: null });
  assert.equal(pagerBtnOf(p, "Next ›").disabled, true, "Next goes with the end");
  assert.equal(pagerLabel(p).textContent, "Page 3", "the last page still shows its pager");
  // a filter that gave one page and nothing more: nowhere to go
  p.page.update({ page: 1, next_after: null });
  assert.deepEqual(pagerButtons(p).map((b) => b.disabled), [true, true]);
});

test("pagerHasTwoButtonsInEveryState", () => {
  const p = livePage([session()]);
  const states = [
    { loaded: true, kind: "all", q: "", total: 440, page: 1 },
    { page: 9 },
    { loaded: false, items: [], page: 4 },
    { loaded: true, kind: "active", next_after: "t", page: 2 },
    { next_after: null },
    { error: "boom" },
  ];
  for (const s of states) {
    p.page.update(s);
    assert.equal(pagerButtons(p).length, 2, JSON.stringify(s));
  }
});

// spec 042 AC2, E4: a failed page keeps the pager; Retry sits in the box
const retryOf = (p) => byTag(withClass(p.page.el, "sp-list")[0], "button").find((b) => b.textContent === "Try again");

test("aPageErrorKeepsThePagerAndRetryCallsOnRetry", () => {
  let retried = 0;
  const p = livePage([session()], { onRetry: () => retried++ });
  p.page.update({ loaded: true, kind: "all", q: "", total: 100, page: 2, error: "boom", errorStatus: 500 });
  assert.equal(pagerOf(p).hidden, false);
  assert.equal(pagerBtnOf(p, "‹ Previous").disabled, false);
  assert.equal(pagerBtnOf(p, "Next ›").disabled, true, "page 2 of 2");
  assert.match(textOf(withClass(p.page.el, "sp-list")[0]), /boom/);
  assert.ok(retryOf(p), "Retry is in the box");
  retryOf(p).fire("click");
  assert.equal(retried, 1);
});

// spec 042 F3: a failed cold load of a deep link has no total, so no "of M"
test("aFailedDeepLinkWithNoTotalSaysPageNNotPageNOfOne", () => {
  const p = livePage([session()]);
  p.page.update({ loaded: false, total: 0, page: 3, kind: "all", q: "", error: "boom" });
  assert.equal(pagerLabel(p).textContent, "Page 3");
  assert.equal(pagerBtnOf(p, "‹ Previous").disabled, false);
  // spec 030 AC12: an unfiltered error with no total turns Next on (loadPage corrects a page past the end)
  assert.equal(pagerBtnOf(p, "Next ›").disabled, false);
});

test("aFilteredPageErrorDisablesNext", () => {
  const p = livePage([session()]);
  p.page.update({ loaded: true, kind: "active", q: "", next_after: "t", page: 2, error: "boom" });
  assert.equal(pagerOf(p).hidden, false);
  assert.equal(pagerBtnOf(p, "‹ Previous").disabled, false);
  assert.equal(pagerBtnOf(p, "Next ›").disabled, true, "where page 3 starts is unknown");
});

// spec 030 AC12: a failed first load of page 1 (total unknown) keeps the pager, so Retry is
// never a dead end; unfiltered Next is on, since the app corrects a page past the end
test("aFirstPageErrorWithNoTotalKeepsThePagerAndNextOn", () => {
  const p = livePage([session()]);
  p.page.update({ loaded: false, kind: "all", q: "", total: 0, page: 1, error: "the store did not answer in time", errorStatus: 504 });
  assert.match(textOf(withClass(p.page.el, "sp-list")[0]), /the store did not answer in time/);
  assert.ok(retryOf(p), "Retry is in the box");
  assert.equal(pagerOf(p).hidden, false, "the pager is shown on a first-page error");
  assert.equal(pagerLabel(p).textContent, "Page 1");
  assert.equal(pagerBtnOf(p, "‹ Previous").disabled, true);
  assert.equal(pagerBtnOf(p, "Next ›").disabled, false);
});

test("aFilteredFirstPageErrorWithNoTotalDisablesBothArrows", () => {
  const p = livePage([session()]);
  p.page.update({ loaded: false, kind: "look", q: "", total: 0, page: 1, error: "boom" });
  assert.equal(pagerOf(p).hidden, false);
  assert.equal(pagerLabel(p).textContent, "Page 1");
  assert.equal(pagerBtnOf(p, "‹ Previous").disabled, true);
  assert.equal(pagerBtnOf(p, "Next ›").disabled, true, "where page 2 starts is unknown");
});

test("aOnePageUnfilteredListHasNowhereToGo", () => {
  const p = livePage([session()]);
  p.page.update({ loaded: true, kind: "all", q: "", total: 30, page: 1, error: "" });
  assert.deepEqual(pagerButtons(p).map((b) => b.disabled), [true, true]);
  assert.equal(withClass(pagerOf(p), "pg-count")[0].textContent, "30 sessions");
});

test("retryFocusMovesToTheListBoxWhenTheSkeletonReplacesIt", () => {
  const p = livePage([session()]);
  p.page.update({ loaded: true, kind: "all", q: "", total: 100, page: 2, error: "boom" });
  retryOf(p).focus();
  p.page.update({ error: "", loaded: false });
  assert.equal(document.activeElement, withClass(p.page.el, "sp-list")[0]);
});

test("focusMovesToTheOtherArrowWhenTheFocusedOneBecomesDisabled", () => {
  const p = livePage([session()]);
  p.page.update({ loaded: true, kind: "all", q: "", total: 100, page: 1 });
  const next = pagerBtnOf(p, "Next ›");
  const prev = pagerBtnOf(p, "‹ Previous");
  next.focus();
  p.page.update({ page: 2 });
  assert.equal(next.disabled, true);
  assert.equal(globalThis.document.activeElement, prev, "Previous takes the focus");
  p.page.update({ page: 1 });
  assert.equal(globalThis.document.activeElement, next, "Previous went disabled: Next takes the focus");
  p.page.update({ total: 150, page: 2 });
  prev.focus();
  p.page.update({ total: 200 });
  assert.equal(globalThis.document.activeElement, prev, "an enabled button keeps its focus");
});

test("pagerStaysWhileAPageLoadsAndTheBoxShowsASkeleton", () => {
  const p = livePage([session()]);
  p.page.update({ loaded: true, kind: "all", q: "", total: 300, page: 1 });
  assert.equal(pagerLabel(p).textContent, "Page 1 of 6");
  p.page.update({ loaded: false, items: [], page: 2 });
  assert.equal(pagerLabel(p).textContent, "Page 2 of 6", "still there, on the page being loaded");
  const box = withClass(p.page.el, "sp-list")[0];
  assert.ok(withClass(box, "skel").length > 0, "the skeleton is inside the box");
  assert.ok(all(box).some((e) => e.attrs.role === "status" && /Loading sessions…/.test(textOf(e))));
  assert.equal(withClass(pagerOf(p), "skel").length, 0);
});

test("aPageChangeScrollsTheBoxToItsTop", () => {
  const p = livePage([session()]);
  const box = withClass(p.page.el, "sp-list")[0];
  p.page.update({ loaded: true, total: 300, page: 1 });
  box.scrollTop = 400;
  p.page.update({ items: [session({ id: "s9" })] });
  assert.equal(box.scrollTop, 400, "a live update leaves the scroll alone");
  p.page.update({ page: 2 });
  assert.equal(box.scrollTop, 0);
});

test("arrowsSelectEnterOpens", () => {
  const route = { name: "sessions" };
  const press = (key) => handleKey(route, { key });
  assert.deepEqual(press("ArrowDown"), { type: "select", delta: 1 });
  assert.deepEqual(press("ArrowUp"), { type: "select", delta: -1 });
  assert.deepEqual(press("Enter"), { type: "open" });
  assert.equal(moveSelection(-1, 1, 3), 0);
  assert.equal(moveSelection(0, -1, 3), 0);
  assert.equal(moveSelection(1, 1, 3), 2);
  assert.equal(moveSelection(2, 1, 3), 2);
  assert.equal(moveSelection(0, 1, 0), -1);
  assert.equal(keyBar(route, { index: 2, total: 3 }).position, "session 2/3");
});

// A live update must not rebuild the rows: a focused session link would leave the page and
// focus would drop to <body> (013 manual check step 1, F1). Rows are kept by session id.
function livePage(items, handlers = {}) {
  installDom();
  Object.assign(document, {
    createDocumentFragment: () => new StubElement("fragment"),
    createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
  });
  const page = createSessionsPage({ onMore() {}, ...handlers });
  page.update({ items });
  const link = (id) => byTag(page.el, "a").find((a) => a.href === `#/sessions/${id}`);
  const row = (id) => byTag(page.el, "tr").find((r) => r.dataset && r.dataset.id === id);
  // a cell's text with its parts' spaces collapsed (Work and Changes are segment spans, D49)
  const cell = (id, i) => textOf(dataCells(row(id))[i]).replace(/\s+/g, " ").trim();
  return { page, link, row, cell };
}

test("focusedRowSurvivesALiveUpdate", () => {
  const older = session({ id: "s2", title: "older", last_at: "2026-01-01T00:01:00Z" });
  const p = livePage([session({ list: { ...session().list, main_calls: 2000, side_calls: 0 } }), older]);
  const a = p.link("s1");
  const tr = p.row("s1");
  a.focus();
  p.page.update({ items: [session({ title: "Fix it again", list: { ...session().list, main_calls: 2001, side_calls: 0 } }), older] });
  assert.equal(p.link("s1"), a, "the same link element is kept");
  assert.equal(p.row("s1"), tr, "the same row element is kept");
  assert.equal(document.activeElement, a, "focus stays on the link");
  assert.equal(a.textContent, "Fix it again", "the title updates in place");
  assert.match(hover(dataCells(p.row("s1"))[2]), /^2,001 model calls/, "what it did updates in place");
});

// 027 C6a: every part of a row that takes a click goes to the session; only the title is a
// stop for the keyboard.
test("rowsOpenFromAnywhereInThem", () => {
  const p = livePage([session()]);
  const links = byTag(p.row("s1"), "a");
  assert.ok(links.length > 1);
  assert.ok(links.every((a) => a.href === "#/sessions/s1"));
  assert.deepEqual(links.map((a) => a.tabIndex === -1), [false, ...links.slice(1).map(() => true)]);
});

test("focusedRowKeepsFocusWhenTheOrderChanges", () => {
  const p = livePage([session(), session({ id: "s2", title: "older", last_at: "2026-01-01T00:01:00Z" })]);
  const body = byTag(p.page.el, "tbody")[0];
  // a browser blurs an element taken out of the page, as replaceChildren does to every row
  const replace = body.replaceChildren.bind(body);
  body.replaceChildren = (...nodes) => {
    if (body.children.some((r) => all(r).includes(document.activeElement))) document.activeElement = null;
    replace(...nodes);
  };
  const a = p.link("s2");
  a.focus();
  p.page.update({ items: [session({ id: "s2", title: "older", last_at: "2026-01-01T00:09:00Z" }), session()] });
  assert.deepEqual(body.children.map((r) => r.dataset.id), ["s2", "s1"], "the rows are reordered");
  assert.equal(p.link("s2"), a);
  assert.equal(document.activeElement, a, "focus returns to the moved link");
});

// Esc in the search box restores the whole list (F4). Chrome clears a search box on Esc
// and fires `search`, not `input`; other browsers do not clear it at all.
// Since spec 029 the page only reports the text (the app reloads); it reports once typing
// settles (073: the shared search box), and Esc and a cleared box report at once.
function searchPage(t) {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const reports = [];
  const p = livePage([session()], { onQuery: (text, now) => reports.push([text, now]) });
  const input = byTag(p.page.el, "input")[0];
  input.value = "zz";
  input.fire("input");
  assert.deepEqual(reports, [], "nothing while typing");
  t.mock.timers.tick(300);
  assert.deepEqual(reports, [["zz", true]]);
  return { input, reports, page: p.page };
}

test("escInSessionFilterClearsTheBoxAndReportsAtOnce", (t) => {
  const f = searchPage(t);
  f.input.fire("keydown", { key: "Escape" });
  assert.equal(f.input.value, "", "Esc clears the box");
  assert.deepEqual(f.reports.at(-1), ["", true]);
  f.input.fire("keydown", { key: "Escape" });
  assert.equal(f.reports.length, 2, "Esc in an empty box reports nothing");
});

test("chromeSearchEventReportsAtOnce", (t) => {
  const f = searchPage(t);
  f.input.value = ""; // Chrome clears the box itself, then fires search
  f.input.fire("search");
  assert.deepEqual(f.reports.at(-1), ["", true]);
});

// the URL's text goes into the box without overwriting what is typed when it already matches
test("setQueryFillsTheBoxFromTheUrl", (t) => {
  const f = searchPage(t);
  f.page.setQuery("zz");
  assert.equal(f.input.value, "zz");
  f.page.setQuery("other");
  assert.equal(f.input.value, "other");
  assert.equal(f.page.query(), "other");
});

// The sessions list formats for reading (spec 017 AC1, 073 AC2): compact token counts in words,
// the exact values and the cache figures on hover, the key only on the title's hover.
test("listFormatsForReading", () => {
  assert.deepEqual(["—", "0", "999", "3707", "94487", "15074885", "2100000000"].map(tokens), ["—", "0", "999", "3.7k", "94k", "15.1M", "2.1B"]);
  const p = livePage([session({ usage: { input: counter(3707), output: counter(null), cache_write: counter(0), cache_read: counter(15074885) } })]);
  const tds = dataCells(p.row("s1"));
  assert.equal(p.cell("s1", 3), "— 3.7k in · — out");
  assert.match(hover(tds[3]), /^Tokens in: 3,707\nTokens out: not reported\nCache write: 0\nCache read: 15,074,885/, "the exact values are kept");
  assert.equal(p.link("s1").title, "Fix it\nsession key k-123", "the whole title, and the key, which shows on hover only");
  const place = withClass(tds[0], "splace")[0];
  assert.equal(place.children.map((c) => c.textContent).join(""), "~/work/proj · m1 and 1 more");
  assert.equal(place.title, "~/work/proj · m1, m2\n/home/u/work/proj", "the whole line with every model, then the full folder");
  assert.equal(p.cell("s1", 2), "2 prompts 2 files · 4 commands · 1 site");
  assert.equal(p.cell("s1", 4), "2m 05s");
  const headRow = byTag(byTag(p.page.el, "thead")[0], "th").map((x) => textOf(x).trim());
  assert.deepEqual(headRow, ["Select sessions", "Session", "Needs a look", "What it did", "Cost", "Time", "Last active"]);
});

// spec 046 U6: the list is sorted by last activity, so its time column shows last_at and the
// start is the hover text; a live update that moves only last_at rewrites the cell.
test("theLastColumnIsLastActiveAndShowsLastActivity", () => {
  const p = livePage([session({ first_at: "2026-01-01T09:00:00Z", last_at: "2026-01-01T11:30:00Z" })]);
  assert.equal(byTag(p.page.el, "th").at(-1).textContent, "Last active");
  const time = () => byTag(dataCells(p.row("s1"))[5], "time")[0];
  assert.equal(time().dateTime, "2026-01-01T11:30:00Z");
  assert.equal(time().textContent, when("2026-01-01T11:30:00Z"));
  assert.equal(time().title, `Last active ${exact("2026-01-01T11:30:00Z")}\nStarted ${exact("2026-01-01T09:00:00Z")}`, "both in full, seconds included");
  p.page.update({ items: [session({ first_at: "2026-01-01T09:00:00Z", last_at: "2026-01-01T12:00:00Z" })] });
  assert.equal(time().dateTime, "2026-01-01T12:00:00Z", "the cell follows last_at");
  assert.equal(time().textContent, when("2026-01-01T12:00:00Z"));
  assert.equal(time().title, `Last active ${exact("2026-01-01T12:00:00Z")}\nStarted ${exact("2026-01-01T09:00:00Z")}`, "the start is unchanged");
});

test("listShowsALoaderUntilItsFirstPage", () => {
  installDom();
  const page = createSessionsPage({ onMore() {} });
  page.update({ loaded: false });
  const text = () => all(page.el).map((e) => e.textContent).join(" ");
  assert.match(text(), /Loading sessions…/);
  assert.equal(firstRunShown(page.el), false, "an empty list is not claimed before it loads");
  page.update({ loaded: true, items: [] });
  assert.ok(firstRunShown(page.el));
  assert.doesNotMatch(text(), /Loading sessions/);
});

// spec 017 E1, 073 AC26: an empty store shows the first run and, with nothing to say of
// calls that have no session, no line for them.
test("emptyStoreShowsTheFirstRun", () => {
  installDom();
  const page = createSessionsPage({ onMore() {} });
  page.update({ loaded: true, items: [], today: { sessions: 0, calls: 0, changed: 0, sites: 0, input: counter(null), output: counter(null) }, unassigned: 0 });
  assert.ok(firstRunShown(page.el));
  assert.match(textOf(withClass(page.el, "strip")[0]).replace(/\s+/g, " "), /0 sessions +0 model calls +0 files changed/);
  assert.equal(textOf(withClass(page.el, "sl-untied")[0]).trim(), "");
});

const line = (p) => withClass(p.page.el, "sl-untied")[0];
const lineText = (p) => all(line(p)).map((e) => e.textContent).join("").trim();

// spec 017 AC2, 060, 073 AC21: what is tied to no session is one line at the end, each part a
// link to its page; unassignedRow still shapes one connection for that page.
test("oneLineSaysWhatIsNotTiedToASession", () => {
  const plain = { id: 7, kind: "net_conn", client: "unknown", host: "example.com", port: 8443, bytes_up: 120, bytes_down: 4096, at: "2026-01-01T00:00:07Z" };
  const harness = { ...plain, id: 8, host: "harness.example", port: 443, attribution: { label: "harness", client: "client-a" } };
  const r = unassignedRow(plain);
  assert.deepEqual([r.label, r.client, r.host, r.bytes], ["not tied to a session", "unknown", "example.com:8443", "↑ 120 B · ↓ 4.0 KB"]);
  const h = unassignedRow(harness);
  assert.deepEqual([h.label, h.client, h.host], ["harness", "client-a", "harness.example"]);

  const p = livePage([session()]);
  p.page.update({ ungrouped: { items: [{}], next_after: null }, unassigned: 1 });
  assert.equal(lineText(p), "Not tied to a session: 1 model call and 1 connection");
  assert.deepEqual(byTag(line(p), "a").map((a) => a.href), ["#/ungrouped", "#/effects/unassigned"]);
  assert.equal(byTag(line(p), "table").length, 0);
  const link = byTag(line(p), "a")[0];
  p.page.update({ items: [session({ title: "again" })] });
  assert.equal(byTag(line(p), "a")[0], link, "a live update leaves the line alone");
  // the agent's own traffic is hidden on the linked page, so the line says how much is its own
  p.page.update({ ungrouped: { items: [] }, unassigned: 10, unassignedGroups: { connections: 10, harness: 7, groups: [] } });
  assert.equal(lineText(p), "Not tied to a session: 10 connections (7 of them the agent's own traffic)");
});

test("noLineWhenEverythingIsTiedToASession", () => {
  const p = livePage([session()]);
  p.page.update({ unassigned: 0, unassignedGroups: null });
  assert.equal(lineText(p), "");
});

// spec 020 AC6, AC8: a row's API-equivalent cost, partial when calls were left out, with what
// was left out on hover.
test("rowShowsApiEquivalentCost", () => {
  const cost = { usd: "12.345", source: "Test", priced: 9, no_price: 0, no_price_models: [], no_usage: 1, errored: 0, estimated: 0, at_least: 0, partial: true };
  const c = rowCells(session({ usage: { ...session().usage, cost } }));
  assert.equal(c.cost, "≥ $12.35");
  assert.match(c.usageTitle, /1 call left out: no usage counts/);
  assert.equal(rowCells(session({ hooks_only: true, has_calls: false })).cost, "—");
  const p = livePage([session({ usage: { ...session().usage, cost: { ...cost, no_usage: 0, partial: false } } })]);
  const cell = dataCells(p.row("s1"))[3];
  assert.equal(withClass(cell, "scost")[0].textContent, "$12.35", "the cost is the first line");
  assert.match(hover(cell), /API-equivalent: .* not what was charged/);
});

// spec 027 C6a, 073 AC5: each total is one fact of the strip, a number with its label.
test("eachTotalIsOneFactOfTheStrip", () => {
  const p = livePage([session()]);
  p.page.update({ today: { sessions: 1, calls: 1, changed: 1, sites: 1, input: counter(3707), output: counter(null) } });
  assert.deepEqual(facts(p).map(said), ["— API-equivalent cost", "1 session", "1 model call", "1 file changed", "3.7k tokens in", "— tokens out", "model calls by hour"]);
  for (const f of facts(p)) assert.equal(byTag(f, "b").length, 1, "each fact has one number");
});

// spec 027 C7b item 7, 073: the range switch names the range, with the since-midnight hover.
test("theRangeSwitchNamesTheRangeWithItsHover", () => {
  const p = livePage([session()]);
  assert.equal(textOf(byTag(p.page.el, "h1")[0]).trim(), "Sessions");
  const today = byTag(p.page.el, "button").find((b) => b.textContent === "Today");
  assert.equal(today.attrs["aria-pressed"], "true");
  assert.equal(today.title, "since local midnight");
  assert.equal(withClass(p.page.el, "strip")[0].attrs["aria-label"], "Totals, today");
});


// spec 017 AC1, 073 AC2: the row has no cache figure or token bar; both figures are on the cost
// cell's hover, cache write before cache read.
test("cacheWriteAndReadAreOnTheCostHover", () => {
  const p = livePage([session({ usage: { input: counter(3707), output: counter(999), cache_write: counter(94487), cache_read: counter(15074885) } })]);
  assert.equal(p.cell("s1", 3), "— 3.7k in · 999 out");
  assert.match(hover(dataCells(p.row("s1"))[3]), /Cache write: 94,487\nCache read: 15,074,885/);
  assert.equal(withClass(p.page.el, "tokbar").length, 0);
});

// spec 027 C6b: the sessions and model-calls tiles carry a sparkline of the server's hourly
// counts: one bar per bucket with --v from the count, --peak on the container, hidden from
// assistive tech (the numbers are in text). No other tile gets one.
const hourlyToday = (h) => ({ sessions: 2, calls: 5, changed: 7, sites: 1, input: counter(3), output: counter(1), hourly: h });

test("theOneChartShowsOneBarPerBucketFromServerNumbers", () => {
  const p = livePage([session()]);
  p.page.update({ today: hourlyToday({ start: "2026-01-01T00:00:00Z", calls: [3, 0, 12], sessions: [1, 0, 2], peak_calls: 12, peak_sessions: 2 }) });
  const sparks = withClass(p.page.el, "spark");
  assert.equal(sparks.length, 1, "one chart, of model calls");
  assert.equal(sparks[0].attrs["aria-hidden"], "true");
  assert.equal(sparks[0].styleProps["--peak"], "12");
  assert.deepEqual(byTag(sparks[0], "i").map((b) => b.styleProps["--v"]), ["3", "0", "12"]);
  assert.equal(said(facts(p).at(-1)), "model calls by hour");
  assert.equal(withClass(p.page.el, "sl-chart")[0].title, "Model calls by hour, at most 12");
});

test("theChartIsEmptyWhenPeakIsZeroOrHourlyMissing", () => {
  for (const h of [undefined, { calls: [0, 0], sessions: [0, 0], peak_calls: 0, peak_sessions: 0 }, { calls: [], sessions: [], peak_calls: 0, peak_sessions: 0 }]) {
    const p = livePage([session()]);
    p.page.update({ today: hourlyToday(h) });
    assert.equal(withClass(p.page.el, "spark").length, 0);
    assert.equal(facts(p).length, 7, "its place is kept");
  }
  const p = livePage([session()]);
  p.page.update({ today: hourlyToday({ calls: [0, 4], sessions: [0, 0], peak_calls: 4, peak_sessions: 0 }) });
  assert.equal(withClass(p.page.el, "spark").length, 1);
});

// 073 AC5: an unknown cost is "—", never 0.
test("anUnknownCostReadsADash", () => {
  const p = livePage([session({ usage: { ...session().usage, cost: null } })]);
  assert.equal(withClass(p.page.el, "scost")[0].textContent, "—");
});

// spec 042 AC3: a live update touches only what changed. fiveRows are s1..s5, newest first.
const fiveRows = () => [1, 2, 3, 4, 5].map((n) => session({ id: `s${n}`, title: `row ${n}`, last_at: `2026-01-01T00:0${9 - n}:00Z` }));

// spy counts the calls that would re-insert rows on the table body
function spyBody(p) {
  const body = byTag(p.page.el, "tbody")[0];
  const calls = { insertBefore: 0, replaceChildren: 0, append: 0, prepend: 0 };
  for (const name of Object.keys(calls)) {
    const orig = body[name].bind(body);
    body[name] = (...args) => {
      calls[name]++;
      return orig(...args);
    };
  }
  return { body, calls };
}

test("aLiveUpdateOfOneRowLeavesTheOtherRowsInPlace", () => {
  const rows = fiveRows();
  const p = livePage(rows);
  const before = ["s1", "s2", "s3", "s4", "s5"].map((id) => p.row(id));
  const { body, calls } = spyBody(p);
  // the old code also rewrote every row's attributes on each update
  let writes = 0;
  for (const tr of before) {
    for (const name of ["setAttribute", "removeAttribute"]) {
      const orig = tr[name].bind(tr);
      tr[name] = (...args) => {
        writes++;
        return orig(...args);
      };
    }
  }
  p.page.update({ items: rows.map((s) => (s.id === "s3" ? { ...s, title: "row 3 changed" } : s)) });
  assert.equal(writes, 0, "no row attribute is written again");
  assert.deepEqual(calls, { insertBefore: 0, replaceChildren: 0, append: 0, prepend: 0 }, "no row is re-inserted");
  assert.deepEqual(body.children, before, "the same row nodes, in the same places");
  assert.equal(p.link("s3").textContent, "row 3 changed");
});

test("aRowMovedToTheTopIsTheOnlyRowMoved", () => {
  const rows = fiveRows();
  const p = livePage(rows);
  const { body, calls } = spyBody(p);
  const a = p.link("s4");
  a.focus();
  // Chrome blurs a focused node that is moved; the stub does not, so do it here (spec 042 E5)
  const contains = (n, x) => n === x || n.children.some((c) => contains(c, x));
  const moveOrig = body.insertBefore;
  body.insertBefore = (node, ref) => {
    if (contains(node, document.activeElement)) document.activeElement = null;
    return moveOrig(node, ref);
  };
  p.page.update({ items: [rows[3], rows[0], rows[1], rows[2], rows[4]] });
  assert.equal(calls.insertBefore, 1, "exactly one move");
  assert.equal(calls.replaceChildren, 0);
  assert.deepEqual(body.children.map((r) => r.dataset.id), ["s4", "s1", "s2", "s3", "s5"]);
  assert.equal(document.activeElement, a, "the moved row's link keeps its focus (E5)");
});

test("anUnchangedSessionIsNotRefilled", () => {
  const rows = fiveRows();
  const p = livePage(rows);
  const title = p.link("s2");
  title.textContent = "sentinel";
  p.page.update({ items: [...rows] });
  assert.equal(title.textContent, "sentinel", "the same session object is not written again");
  p.page.update({ items: rows.map((s) => (s.id === "s2" ? { ...s } : s)) });
  assert.equal(title.textContent, "row 2", "a changed object is filled again");
});

test("theStripIsNotRedrawnWhenTheTotalsDidNotChange", () => {
  const rows = fiveRows();
  const p = livePage(rows);
  const day = { sessions: 2, calls: 5, changed: 7, sites: 1, input: counter(3707), output: counter(null) };
  p.page.update({ today: day });
  const chart = withClass(p.page.el, "sl-chart")[0];
  const fact = facts(p)[1];
  // a refetch brings a new object with equal totals (spec 042)
  p.page.update({ items: [...rows].reverse(), today: structuredClone(day) });
  assert.equal(withClass(p.page.el, "sl-chart")[0], chart, "same totals, nothing rebuilt");
  p.page.update({ today: { ...day, sessions: 3 } });
  assert.equal(facts(p)[1], fact, "new totals keep the fact's node");
  assert.equal(said(fact), "3 sessions");
});

// 073 AC5: grey bars while the totals load, and after an error the strip says so in its own
// place with a way to try again.
test("theTotalsLoadAsBarsAndSayWhenTheyFailed", () => {
  let retried = 0;
  const p = livePage([session()], { onRetryTotals: () => retried++ });
  p.page.update({ today: null, todayLoading: true });
  assert.equal(withClass(withClass(p.page.el, "strip")[0], "skel").length, 7);
  assert.doesNotMatch(textOf(withClass(p.page.el, "strip")[0]), /0/);
  const box = withClass(p.page.el, "sl-totals-failed")[0];
  assert.equal(box.hidden, true);
  p.page.update({ today: null, todayLoading: false, todayError: "boom" });
  assert.equal(box.hidden, false);
  assert.match(textOf(box), /Could not load the totals/);
  byTag(box, "button")[0].fire("click");
  assert.equal(retried, 1);
  p.page.update({ today: { sessions: 1, calls: 0, changed: 0 }, todayError: "" });
  assert.equal(box.hidden, true);
});

test("theErrorBoxIsKeptAcrossRedrawsWithTheSameError", () => {
  const p = livePage(fiveRows());
  p.page.update({ error: "boom", errorStatus: 500, total: 100, page: 2, loaded: true, kind: "all", q: "" });
  const retry = retryOf(p);
  assert.ok(retry);
  p.page.update({ today: { sessions: 1 } });
  assert.equal(retryOf(p), retry, "same error, same Retry");
  p.page.update({ error: "other" });
  assert.notEqual(retryOf(p), retry, "a new error text builds the box again");
  assert.match(textOf(withClass(p.page.el, "sp-list")[0]), /other/);
});

// spec 046 U8: a filter or search that matches nothing names what it was, with a Clear that
// empties the box and goes back to All in one step. The box is kept across a redraw with the
// same text, so a Clear with focus is not destroyed.
const noMatchOf = (p) => withClass(p.page.el, "sp-empty")[0];
const noMatchText = (p) => byTag(noMatchOf(p), "b")[0].textContent;

test("anEmptyFilterNamesTheFilterAndOffersClear", () => {
  const asked = [];
  const p = livePage([], { onKind: (k) => asked.push(k) });
  p.page.update({ loaded: true, kind: "look", q: "", items: [], total: 12, scanned: 12, next_after: null });
  assert.equal(noMatchText(p), 'No sessions match the filter "Needs a look".');
  const clear = byTag(noMatchOf(p), "button")[0];
  assert.equal(clear.textContent, "Show all sessions");
  assert.equal(clear.type, "button");
  const before = noMatchOf(p);
  clear.focus();
  p.page.update({ today: { sessions: 1 } });
  assert.equal(noMatchOf(p), before, "same text, same box: focus on Clear is kept");
  assert.equal(document.activeElement, clear);
  clear.fire("click");
  assert.deepEqual(asked, ["all"]);
  assert.equal(document.activeElement, byTag(p.page.el, "input")[0], "Clear hands focus to the search box");
});

test("aMatchlessSearchSaysSoAndClearEmptiesTheBox", () => {
  const asked = [];
  const p = livePage([], { onKind: (k) => asked.push(k) });
  const input = byTag(p.page.el, "input")[0];
  input.value = "fix login";
  p.page.update({ loaded: true, kind: "all", q: "fix login", items: [], total: 12, scanned: 12, next_after: null });
  assert.equal(noMatchText(p), 'No sessions match the search "fix login".');
  assert.equal(byTag(noMatchOf(p), "button")[0].textContent, "Clear the search");
  byTag(noMatchOf(p), "button")[0].fire("click");
  assert.equal(input.value, "", "the box is emptied");
  assert.deepEqual(asked, ["all"]);
});

test("aMatchlessFilterAndSearchNamesBoth", () => {
  const p = livePage([]);
  p.page.update({ loaded: true, kind: "look", q: "fix login", items: [], total: 12, scanned: 12, next_after: null });
  assert.equal(noMatchText(p), 'No sessions match the filter "Needs a look" and the search "fix login".');
});

test("anUnfilteredEmptyStoreHasNoClear", () => {
  const p = livePage([]);
  p.page.update({ loaded: true, kind: "all", q: "", items: [], total: 0, next_after: null });
  assert.ok(firstRunShown(p.page.el));
  assert.equal(noMatchOf(p), undefined, "no no-match box");
  assert.equal(withClass(p.page.el, "sp-list")[0].children.some((c) => withClass(c, "sp-empty").length > 0), false, "no no-match box in the list");
  assert.equal(byTag(withClass(p.page.el, "sp-list")[0], "button").some((b) => b.textContent === "Clear the search"), false);
});
