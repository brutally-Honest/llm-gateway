import test from "node:test";
import assert from "node:assert/strict";
import { StubElement, all, byTag, installDom, textOf, withClass } from "./dom-stub.js";

// 073 AC6: the shared parts. Each is built once, in parts.js, and every page uses it.
installDom();
const P = await import("../web/parts.js");
const click = (node) => node.fire("click", { preventDefault() {} });

test("aChipSaysItsStatusInWordsAndHidesItsGlyphFromReaders", () => {
  const c = P.chip("bad", "2 failed", { glyph: "✗", title: "2 tool calls failed" });
  assert.equal(c.className, "chip bad");
  assert.equal(c.title, "2 tool calls failed");
  assert.deepEqual(c.children.map((n) => [n.textContent, n.attrs["aria-hidden"]]), [["✗", "true"], ["2 failed", undefined]]);
  assert.equal(P.chip("", "No model calls").children.length, 1, "no glyph, no empty node");
});

test("aSwitchShowsItsChoiceAndRunsOnlyForANewOne", () => {
  const picked = [];
  const s = P.segment({ label: "Show", options: [{ value: "a", text: "All" }, { value: "b", text: "Active" }], value: "a", onPick: (v) => picked.push(v) });
  assert.equal(s.el.attrs.role, "group");
  assert.equal(s.el.attrs["aria-label"], "Show");
  click(s.option("a"));
  assert.deepEqual(picked, [], "the choice it has already");
  click(s.option("b"));
  assert.deepEqual(picked, ["b"]);
  assert.deepEqual(["a", "b"].map((v) => s.option(v).attrs["aria-pressed"]), ["false", "true"]);
  s.setText("b", "Active 3");
  assert.equal(s.option("b").textContent, "Active 3");
  assert.equal(s.value(), "b");
});

test("aDropdownKeepsItsOptionsUntilTheyChange", () => {
  const picked = [];
  const d = P.dropdown({ label: "Account", onPick: (v) => picked.push(v) });
  d.set([{ value: "", text: "All accounts" }, { value: "x", text: "work" }], "x");
  const first = d.select.children[0];
  d.set([{ value: "", text: "All accounts" }, { value: "x", text: "work" }], "x");
  assert.equal(d.select.children[0], first, "an open list is not redrawn by a live update");
  assert.equal(d.select.value, "x");
  d.select.value = "";
  d.select.fire("change");
  assert.deepEqual(picked, [""]);
});

test("aSearchRunsOnceTypingSettlesAndAtOnceOnItsOwnClear", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const ran = [];
  const s = P.searchBox({ label: "Search sessions", onSearch: (v) => ran.push(v) });
  assert.equal(s.el.placeholder, "Search sessions");
  assert.equal(s.el.attrs["aria-label"], "Search sessions");
  s.el.value = "a"; s.el.fire("input");
  s.el.value = "ab"; s.el.fire("input");
  assert.deepEqual(ran, []);
  t.mock.timers.tick(P.SEARCH_MS);
  assert.deepEqual(ran, ["ab"]);
  s.el.fire("keydown", { key: "Escape" });
  assert.deepEqual(ran, ["ab", ""], "Esc empties it at once");
  s.el.fire("keydown", { key: "Escape" });
  assert.equal(ran.length, 2, "an empty box leaves the key alone");
  s.el.value = "c"; s.el.fire("input"); s.cancel();
  t.mock.timers.tick(P.SEARCH_MS);
  assert.equal(ran.length, 2, "cancel drops a search still settling");
});

test("aTableNamesItselfAndEveryColumn", () => {
  const t = P.table({ label: "Files", two: true, columns: [{ text: "Export", sr: true }, { text: "File" }, { text: "Lines", cls: "r" }] });
  assert.equal(t.el.attrs["aria-label"], "Files");
  assert.equal(t.el.className, "t two");
  const ths = byTag(t.el, "th");
  assert.ok(ths.every((h) => h.scope === "col"));
  assert.equal(withClass(ths[0], "sr-only")[0].textContent, "Export", "a heading only read out still has its words");
  assert.equal(ths[2].className, "r");
});

test("aCellSaysWhatIsUnknownAndShowsCutTextOnHover", () => {
  assert.equal(P.cell(null).textContent, "—");
  assert.equal(P.cell(undefined).textContent, "—");
  assert.equal(P.cell(0).textContent, "0", "a known 0 is a 0");
  assert.equal(P.cell("a long name").title, "a long name");
  assert.equal(P.cell("x", "", "the whole of it").title, "the whole of it");
});

test("aPathKeepsItsNameAndCutsItsFolder", () => {
  const n = P.pathNode("~/projects/app/src/main.go", "/home/a/projects/app/src/main.go");
  // the slash stands on its own, so a cut folder ends in "…/" and never runs into the name
  assert.deepEqual(n.children.map((c) => [c.className, c.textContent]), [["dir", "~/projects/app/src"], ["sep", "/"], ["name", "main.go"]]);
  assert.equal(n.title, "/home/a/projects/app/src/main.go");
  assert.deepEqual(P.pathNode("main.go").children.map((c) => c.className), ["name"]);
  // a folder no longer than its "…" is never cut
  for (const p of ["~/main.go", "a/main.go", "/main.go"]) assert.equal(P.pathNode(p).children[0].className, "dir whole", p);
  assert.equal(P.pathNode("docs/old/").children.map((c) => c.textContent).join(""), "docs/old/", "a folder keeps its own slash");
});

test("aPagerSaysWhereItIsAndStopsAtItsEnds", () => {
  const went = [];
  const p = P.pager({ go: (d) => went.push(d) });
  p.set({ page: 1, pages: 2, count: "60 sessions" });
  assert.equal(textOf(p.el).replace(/\s+/g, " ").trim(), "‹ Previous Page 1 of 2 Next › 60 sessions");
  assert.deepEqual([p.prev.disabled, p.next.disabled], [true, false]);
  click(p.next);
  assert.deepEqual(went, [1]);
  p.set({ page: 2, pages: 2, count: "60 sessions" });
  assert.deepEqual([p.prev.disabled, p.next.disabled], [false, true]);
  p.set({ page: 3, more: true });
  assert.match(textOf(p.el), /Page 3 /);
  assert.equal(p.next.disabled, false, "the total is not known, more is");
  p.set({ page: 3, more: true, busy: true });
  assert.equal(p.next.attrs["aria-disabled"], "true");
  assert.equal(p.next.disabled, false, "a page on its way keeps the button and its focus");
});

// A button that goes off cannot keep the focus: the other one takes it, else what the page names.
test("aPagersFocusMovesOnWhenItsButtonGoesOff", () => {
  const list = new StubElement("div");
  const p = P.pager({ go() {}, rest: () => list });
  p.set({ page: 1, pages: 2 });
  p.next.focus();
  p.set({ page: 2, pages: 2 });
  assert.equal(document.activeElement, p.prev);
  p.set({ page: 1, pages: 1 });
  assert.equal(document.activeElement, list);
  p.set({ page: 1, pages: 3 });
  assert.equal(document.activeElement, list, "a focus elsewhere is left alone");
});

test("aLongListShowsItsFirstRowsAndTheRestOnAClick", () => {
  const nodes = Array.from({ length: 12 }, () => { const a = document.createElement("a"); a.href = "#/"; return a; });
  let drawn = null;
  let opened = false;
  const open = { has: () => opened, add: () => { opened = true; } };
  const b = P.showAll(nodes, (n) => { drawn = n; }, { what: "files", open });
  assert.equal(drawn.length, P.FIRST_ROWS);
  assert.equal(b.textContent, "Show all 12 files");
  click(b);
  assert.equal(drawn.length, 12);
  assert.equal(document.activeElement, nodes[P.FIRST_ROWS], "the focus goes to the first row that was hidden");
  assert.equal(P.showAll(nodes, (n) => { drawn = n; }, { open }), null, "a live update keeps it open");
  assert.equal(drawn.length, 12);
  assert.equal(P.showAll(nodes.slice(0, 10), () => {}), null, "nothing to show more of");
});

test("theStripShowsABarWhileANumberLoadsAndNeverAZero", () => {
  const s = P.strip("Today");
  s.set([{ key: "calls", label: "model calls", loading: true }]);
  assert.equal(withClass(s.el, "skel").length, 1);
  assert.doesNotMatch(textOf(s.el), /0/);
  const node = s.fact("calls");
  s.set([{ key: "calls", label: "model calls", value: 7 }]);
  assert.equal(s.fact("calls"), node, "the same node, so nothing moves");
  assert.equal(byTag(node, "b")[0].textContent, "7");
  s.set([{ key: "calls", label: "model calls", value: null }]);
  assert.equal(byTag(node, "b")[0].textContent, "—", "an unknown number is not a 0");
});

test("aFactThatOpensSomethingIsAButtonThatSaysSo", () => {
  let n = 0;
  const s = P.strip("This session");
  s.set([{ key: "look", label: "Needs a look", value: "2", onClick: () => { n++; }, expanded: false, controls: "x" }, { key: "cost", label: "cost", value: "$1" }]);
  const b = s.fact("look");
  assert.equal(b.tagName, "button");
  assert.deepEqual([b.attrs["aria-expanded"], b.attrs["aria-controls"]], ["false", "x"]);
  click(b);
  assert.equal(n, 1);
  assert.equal(s.fact("cost").tagName, "div");
  s.set([{ key: "cost", label: "cost", value: "$1" }]);
  assert.equal(s.fact("look"), undefined, "a fact that is gone is not kept");
});

test("emptyLoadingAndFailedAreOnePart", () => {
  const empty = P.stateBox({ title: "No sessions", text: "Try another range.", action: { text: "Show 30 days", onClick() {} } });
  assert.equal(empty.attrs.role, "status");
  const loading = P.loadingBox("Loading sessions");
  assert.equal(withClass(loading, "skel").length, 3);
  assert.ok(withClass(loading, "skel").every((b) => b.attrs["aria-hidden"] === "true"));
  let again = 0;
  const failed = P.failedBox("sessions", new Error("x"), () => { again++; });
  assert.equal(failed.attrs.role, "alert");
  assert.match(textOf(failed), /✗ Could not load sessions/);
  assert.match(textOf(failed), /The gateway did not answer/);
  click(byTag(failed, "button")[0]);
  assert.equal(again, 1);
  const said = Object.assign(new Error("the store is busy"), { status: 503 });
  assert.match(textOf(P.failedBox("sessions", said)), /the store is busy\./, "an answer's own words");
  for (const box of [empty, loading, failed]) assert.ok(box.className.split(" ").includes("state"));
});

test("everyDialogIsOneFrameWithItsTitleAndWaysOut", () => {
  let closed = 0;
  const main = document.createElement("button");
  const f = P.dialogFrame({ id: "t1", title: "Export 2 sessions", narrow: true, close: () => { closed++; }, foot: [main] });
  assert.equal(f.el.tagName, "dialog");
  assert.equal(f.el.attrs["aria-labelledby"], "t1");
  assert.equal(f.title.id, "t1");
  assert.equal(f.title.textContent, "Export 2 sessions");
  assert.equal(f.sub.hidden, true);
  f.setSub("shop-api");
  assert.equal(f.sub.hidden, false);
  click(f.x);
  assert.equal(closed, 1);
  assert.equal(f.head.children.at(-1), f.x, "✕ is the last thing in the title row");
  assert.equal(f.foot.children[0], main);
  assert.equal(P.dialogFrame({ id: "t2", close() {} }).foot, null, "no footer without buttons");
  assert.ok(all(f.el).includes(f.body));
});

test("whatNeedsALookIsThreeChipsAtMostEachSayingWhatItCounts", () => {
  const box = P.lookChips([
    { kind: "secret_touched", count: 1, words: "1 secret file touched" },
    { kind: "failed_tool", count: 2, words: "2 failed tools" },
    { kind: "failed_call", count: 1, words: "1 failed call" },
    { kind: "outside_change", count: 1, words: "x" },
    { kind: "a_new_kind", count: 2, words: "2 new things" },
  ]);
  assert.deepEqual(box.children.map((c) => [c.className, textOf(c).replace(/\s+/g, " ").trim()]), [
    ["chip bad", "✗ 3 failed"],
    ["chip warn", "! 1 secret"],
    ["chip warn", "! 3 to check"],
  ]);
  assert.deepEqual(box.children.map((c) => c.title), ["2 tool calls failed\n1 model call failed", "1 secret touched", "1 file changed with no tool running\n2 new things"]);
  assert.equal(P.lookChips([{ kind: "secret_attempt", count: 2 }]).children[0].children[1].textContent, "2 secrets");
  assert.equal(P.lookChips([]), null);
  assert.equal(P.lookChips(undefined), null);
});

// 073 AC37: a live update draws a list anew; the focus goes to the control that is what the
// focused one was, by its key or its address, and of several the one at the same place.
test("aRedrawHandsTheFocusToTheSameControl", () => {
  const box = new StubElement("div");
  const link = (href) => Object.assign(new StubElement("a"), { href });
  const draw = (...nodes) => () => box.replaceChildren(...nodes);
  const focused = () => document.activeElement;
  draw(link("#/a"), link("#/b"), link("#/b"))();
  box.children[2].focus();
  P.keepFocus(box, draw(link("#/b"), link("#/a"), link("#/b")));
  assert.equal(focused(), box.children[2], "the second link to b");
  P.keepFocus(box, draw(link("#/a"), link("#/b")));
  assert.equal(focused(), box.children[1], "the one that is left");
  assert.deepEqual(focused().focusOptions, { preventScroll: true });

  const rows = (n) => Array.from({ length: n }, () => new StubElement("tr"));
  const more = (n) => P.showAll(rows(n), () => {}, { first: 5, what: "tools", key: "main" });
  draw(more(8))();
  box.children[0].focus();
  P.keepFocus(box, draw(more(9)));
  assert.equal(focused().textContent, "Show all 9 tools", "whatever it counts");

  P.keepFocus(box, draw(link("#/z")), box);
  assert.equal(focused(), box, "the fallback, when the control is gone");
  box.children[0].focus();
  const kept = box.children[0];
  P.keepFocus(box, () => box.append(link("#/new")), box);
  assert.equal(focused(), kept, "a control that stayed keeps it");
  const outside = new StubElement("button");
  outside.focus();
  P.keepFocus(box, draw(link("#/y")), box);
  assert.equal(focused(), outside, "a focus elsewhere is left alone");
});

// "Try again" goes with its box: the focus goes to the heading over it, a page's h1 or a dialog's
// title, unless the page puts it somewhere itself.
test("tryAgainLeavesTheFocusOnTheHeadingOverIt", () => {
  const press = (box) => {
    const b = box.children.find((c) => c.tagName === "button");
    b.focus();
    b.fire("click");
  };
  const page = new StubElement("div");
  const top = P.titleRow({ title: "Files" });
  const place = new StubElement("div");
  page.append(top.el, place);
  const failed = P.failedBox("the files", { status: 500, message: "boom" }, () => place.replaceChildren());
  place.append(failed);
  press(failed);
  assert.equal(document.activeElement, top.h1);
  // an answer that comes later finds the focus already there
  const slow = P.failedBox("the files", null, () => {});
  place.append(slow);
  press(slow);
  assert.equal(document.activeElement, top.h1);
  const row = new StubElement("a");
  const own = P.failedBox("the files", null, () => row.focus());
  place.append(own);
  press(own);
  assert.equal(document.activeElement, row, "the page knows better");
  const frame = P.dialogFrame({ id: "t", title: "Edit", close() {} });
  const inDialog = P.failedBox("the call", null, () => {});
  frame.body.append(inDialog);
  press(inDialog);
  assert.equal(document.activeElement, frame.title);
});
