import test from "node:test";
import assert from "node:assert/strict";
import { all, byTag, installDom, textOf, withClass } from "./dom-stub.js";

installDom();
const { createFilesPage, TYPING_MS, BY_BATCH, BY_TRIES } = await import("../web/files-page.js");
const { allHistoryLink } = await import("../web/all-history.js");
const { parseRoute } = await import("../web/route.js");

const settle = async () => {
  for (let i = 0; i < 20; i++) await Promise.resolve();
};

const row = (path, over = {}) => ({
  path, name: path.split("/").pop(), folder: "~/app", changes: 2, sessions: 1,
  last_at: "2026-12-20T10:08:00Z", last_change: "modified", ...over,
});
const change = (id, over = {}) => ({
  effect_id: id, at: "2026-12-20T10:08:00Z", change: "modified", size: 812, has_diff: true, has_copy: true, session_id: "s-one", ...over,
});

// server answers each path from answers, and remembers what was asked.
function server(answers) {
  const asked = [];
  return {
    asked,
    getJSON(path, params = {}) {
      asked.push({ path, params });
      const a = answers[path];
      const v = typeof a === "function" ? a(params) : a;
      return v instanceof Error ? Promise.reject(v) : Promise.resolve(v);
    },
  };
}

const route = (over = {}) => ({ name: "files", path: "", q: "", range: "30d", ...over });
const rangeButton = (page, text) => byTag(page.el, "button").find((b) => b.textContent === text);

test("theListShowsFilesAndTheirLinks", async () => {
  const s = server({ files: { items: [row("/home/me/app/a b.go")], total: 1, next_after: null } });
  const page = createFilesPage(route(), s);
  const box = withClass(page.el, "files-box")[0];
  assert.match(textOf(box), /Loading files/);
  await settle();
  assert.match(textOf(box), /a b\.go.*~\/app.*2 changes.*seen in 1 session.*modified/s);
  assert.equal(withClass(page.el, "files-box")[0], box, "the same box holds the rows");
  const link = withClass(page.el, "files-row")[0];
  assert.equal(parseRoute(link.href).path, "/home/me/app/a b.go");
  assert.equal(s.asked[0].path, "files");
  assert.ok(s.asked[0].params.since);
  assert.equal(s.asked[0].params.q, undefined);
  assert.match(textOf(page.el), /1 file changed in the last 30 days/);
});

test("theRangeAndTheSearchAskAgain", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const s = server({ files: (p) => ({ items: p.q ? [] : [row("/w/a")], total: p.q ? 0 : 1, next_after: null }) });
  const page = createFilesPage(route(), s);
  await settle();
  rangeButton(page, "7 days").fire("click");
  await settle();
  assert.equal(s.asked.length, 2);
  assert.notEqual(s.asked[1].params.since, s.asked[0].params.since);
  assert.equal(rangeButton(page, "7 days").attrs["aria-pressed"], "true");
  assert.equal(rangeButton(page, "30 days").attrs["aria-pressed"], "false");

  const input = byTag(page.el, "input")[0];
  for (const text of ["1", "10", "100%"]) {
    input.value = text;
    input.fire("input");
    t.mock.timers.tick(TYPING_MS - 1);
  }
  assert.equal(s.asked.length, 2, "nothing is asked while typing");
  t.mock.timers.tick(1);
  await settle();
  assert.equal(s.asked.length, 3);
  assert.equal(s.asked[2].params.q, "100%");
  assert.match(textOf(page.el), /No changed file has “100%” in its path/);
  input.fire("keydown", { key: "Escape" });
  await settle();
  assert.equal(input.value, "");
  assert.equal(s.asked[3].params.q, undefined);
});

test("aLateAnswerIsDroppedAndAFailureCanBeRetried", async () => {
  const waits = [];
  const page = createFilesPage(route(), { getJSON: () => new Promise((ok, no) => waits.push({ ok, no })) });
  rangeButton(page, "Today").fire("click");
  waits[1].ok({ items: [row("/w/new")], total: 1, next_after: null });
  await settle();
  waits[0].ok({ items: [row("/w/old")], total: 1, next_after: null });
  await settle();
  assert.match(textOf(page.el), /new/);
  assert.doesNotMatch(textOf(page.el), /\bold\b/);
  rangeButton(page, "7 days").fire("click");
  waits[2].no(new Error("The gateway is not answering."));
  await settle();
  assert.match(textOf(page.el), /not answering/);
  rangeButton(page, "Retry").fire("click");
  assert.equal(waits.length, 4);
});

test("loadMoreAddsTheNextPage", async () => {
  const s = server({ files: (p) => (p.after ? { items: [row("/w/b")], total: 2, next_after: null } : { items: [row("/w/a")], total: 2, next_after: "c1" }) });
  const page = createFilesPage(route(), s);
  await settle();
  const first = withClass(page.el, "files-row")[0];
  rangeButton(page, "Load more").fire("click");
  await settle();
  assert.equal(s.asked[1].params.after, "c1");
  assert.equal(withClass(page.el, "files-row").length, 2);
  assert.equal(withClass(page.el, "files-row")[0], first, "the rows shown stay");
  assert.equal(rangeButton(page, "Load more").hidden, true);
});

test("theRowsComeFirstAndWhoMadeThemFillsIn", async () => {
  let tell;
  const s = server({
    "files/history": { path: "/w/a b.go", folder: "/w", name: "a b.go", items: [change(31), change(12, { change: "created", has_diff: false })], next_after: null },
    "files/by": () => new Promise((ok) => (tell = ok)),
    "effects/30/diff": { diff: "@@ -1 +1 @@\n-a\n+b\n", truncated: false },
    "effects/12/content": { content: "hello", utf8: true },
  });
  const page = createFilesPage(route({ path: "/w/a b.go" }), s);
  await settle();
  const places = withClass(page.el, "files-who");
  assert.equal(places.length, 2);
  assert.match(textOf(places[0]), /Looking up who made it/);
  assert.deepEqual(s.asked[1], { path: "files/by", params: { path: "/w/a b.go", ids: "31,12" } });
  tell({
    items: [{ effect_id: 31, credit_id: 30, label: "named", session: { id: "s-two", title: "Map the API" }, turn: 4,
      agent: { id: "a1", name: "Map the routes" }, tool: { id: "t6", name: "Edit" }, added: 12, removed: 3, lines: true, has_diff: true }],
  });
  await settle();
  assert.equal(withClass(page.el, "files-who")[0], places[0], "the same place is filled");
  assert.match(textOf(places[0]), /\+12 −3 · Edit · Map the routes · turn 4 ·.*Map the API/);
  assert.equal(parseRoute(byTag(places[0], "a")[0].href).id, "s-two", "the credited session is linked");
  assert.match(textOf(places[1]), /not recorded/);

  const toggles = withClass(page.el, "files-toggle");
  assert.equal(toggles[0].attrs["aria-expanded"], "false");
  toggles[0].fire("click");
  await settle();
  assert.equal(toggles[0].attrs["aria-expanded"], "true");
  assert.equal(withClass(page.el, "diff").length, 1);
  toggles[0].fire("click");
  toggles[0].fire("click");
  await settle();
  assert.equal(s.asked.filter((a) => a.path === "effects/30/diff").length, 1, "the diff is the credited session's, read once");
  toggles[1].fire("click");
  await settle();
  assert.match(textOf(page.el), /No earlier copy.*hello/s);
});

test("anOpenDiffFollowsWhoMadeTheChange", async () => {
  let tell;
  const slow = [];
  const s = server({
    "files/history": { folder: "/w", items: [change(5)], next_after: null },
    "files/by": () => new Promise((ok) => (tell = ok)),
    "effects/5/diff": () => new Promise((ok) => slow.push(ok)),
    "effects/6/diff": { diff: "@@ -1 +1 @@\n-old\n+theirs\n", truncated: false },
  });
  const page = createFilesPage(route({ path: "/w/f" }), s);
  await settle();
  withClass(page.el, "files-toggle")[0].fire("click"); // opened before it is known who made it
  await settle();
  tell({ items: [{ effect_id: 5, credit_id: 6, label: "named", session: { id: "s", title: "T" }, added: 1, removed: 1, lines: true, has_diff: true }] });
  await settle();
  assert.match(textOf(withClass(page.el, "files-body")[0]), /theirs/);
  slow[0]({ diff: "@@ -1 +1 @@\n-old\n+late\n", truncated: false });
  await settle();
  assert.match(textOf(withClass(page.el, "files-body")[0]), /theirs/, "the late answer is dropped");
});

test("manyChangesAreAskedInBatches", async () => {
  const items = Array.from({ length: BY_BATCH + 5 }, (_, i) => change(i + 1));
  const s = server({ "files/history": { folder: "/w", items, next_after: null }, "files/by": { items: [] } });
  createFilesPage(route({ path: "/w/f" }), s);
  for (let i = 0; i < 5; i++) await settle();
  const asked = s.asked.filter((a) => a.path === "files/by").map((a) => a.params.ids.split(",").length);
  assert.deepEqual(asked, [BY_BATCH, 5]);
});

test("aFailedQuestionKeepsTheRowsAndCanBeRetried", async () => {
  let fail = true;
  const s = server({ "files/history": { folder: "/w", items: [change(1)], next_after: null }, "files/by": () => (fail ? new Error("no answer") : { items: [] }) });
  const page = createFilesPage(route({ path: "/w/f" }), s);
  await settle();
  assert.equal(withClass(page.el, "files-change").length, 1);
  assert.match(textOf(page.el), /who made it: not loaded/);
  fail = false;
  rangeButton(page, "Retry").fire("click");
  await settle();
  assert.match(textOf(page.el), /not recorded/);
});

// the server leaves what it could not build in time: the page asks again, a bounded number of times
test("pendingChangesAreAskedAgain", async () => {
  let asks = 0;
  const told = { effect_id: 1, credit_id: 1, label: "outside", session: { id: "s", title: "T" }, added: 0, removed: 0, lines: false };
  const s = server({
    "files/history": { folder: "/w", items: [change(1), change(2)], next_after: null },
    "files/by": () => (++asks === 2 ? { items: [told], pending: [2] } : { items: [], pending: asks === 1 ? [1, 2] : [2] }),
  });
  const page = createFilesPage(route({ path: "/w/f" }), s);
  for (let i = 0; i < 20; i++) await settle();
  const places = withClass(page.el, "files-who");
  assert.match(textOf(places[0]), /outside any tool call/);
  assert.match(textOf(places[1]), /not loaded/);
  assert.equal(asks, 2 + BY_TRIES);
  assert.equal(rangeButton(page, "Retry").hidden, false);
});

test("aPageLeftBehindAsksNothingMore", async () => {
  let page = null;
  const s = server({
    "files/history": { folder: "/w", items: Array.from({ length: BY_BATCH * 3 }, (_, i) => change(i + 1)), next_after: null },
    "files/by": () => {
      page.el.isConnected = false; // the reader goes to another page while the first answer is on its way
      return { items: [], pending: [] };
    },
  });
  page = createFilesPage(route({ path: "/w/f" }), s);
  for (let i = 0; i < 10; i++) await settle();
  assert.equal(s.asked.filter((a) => a.path === "files/by").length, 1);
});

test("aListReadAgainKeepsItsRowsAndPlace", async () => {
  let files = Array.from({ length: 150 }, (_, i) => row(`/w/${i}`));
  let fail = false;
  const s = server({
    files: (p) => {
      if (fail) return new Error("no answer");
      const from = p.after ? Number(p.after) : 0;
      const n = p.limit || 100;
      return { items: files.slice(from, from + n), total: files.length, next_after: from + n < files.length ? String(from + n) : null };
    },
  });
  const page = createFilesPage(route(), s);
  await settle();
  const more = rangeButton(page, "Load more");
  more.fire("click");
  await settle();
  const rows = withClass(page.el, "files-row");
  const box = withClass(page.el, "files-box")[0];
  assert.equal(rows.length, 150);
  rows[120].focus();
  box.scrollTop = 4600;
  await page.refresh();
  assert.deepEqual(withClass(page.el, "files-row"), rows, "the same answer draws nothing again");

  fail = true;
  await page.refresh();
  assert.deepEqual(withClass(page.el, "files-row"), rows, "a failed read wipes nothing");
  fail = false;

  // a cleanup deleted one file, another changed: the one with the focus
  files = files.filter((f) => f.path !== "/w/3").map((f) => (f.path === "/w/120" ? { ...f, changes: 9 } : f));
  await page.refresh();
  const now = withClass(page.el, "files-row");
  assert.equal(now.length, 149, "the rows of Load more are still there");
  assert.equal(now[0], rows[0]);
  assert.notEqual(now[119], rows[120]);
  assert.equal(document.activeElement, now[119], "the focus is on the same file");
  assert.equal(box.scrollTop, 4600);
  assert.match(textOf(page.el), /149 files changed/);

  files = [];
  await page.refresh();
  assert.match(textOf(box), /No file changes/);
});

// what a cleanup deleted is gone from the list behind a file too
test("theListBehindAFileIsReadAgain", async () => {
  let files = [row("/w/a"), row("/w/b")];
  const held = [];
  let wait = false;
  const s = server({
    files: () => {
      const page = { items: files, total: files.length, next_after: null };
      return wait ? new Promise((ok) => held.push(() => ok(page))) : page;
    },
    "files/history": { folder: "/w", items: [change(1)], next_after: null },
    "files/by": { items: [] },
  });
  const page = createFilesPage(route(), s);
  await settle();
  page.apply(route({ path: "/w/b" }));
  await settle();
  files = [row("/w/b")];
  await page.refresh();
  page.apply(route());
  await settle();
  assert.equal(withClass(page.el, "files-row").length, 1);

  // and when the file is opened before the answer of the list has come
  files = [row("/w/b", { changes: 7 })];
  wait = true;
  page.refresh();
  page.apply(route({ path: "/w/b" }));
  await settle();
  held.forEach((f) => f());
  await settle();
  page.apply(route());
  await settle();
  assert.match(textOf(withClass(page.el, "files-row")[0]), /7 changes/);
});

test("aFileReadAgainKeepsWhatIsOpen", async () => {
  let history = [change(1), change(2)];
  let fail = null;
  const s = server({
    "files/history": () => fail || (history.length ? { folder: "/w", items: history, next_after: null } : Object.assign(new Error("no such file"), { status: 404 })),
    "files/by": { items: [] },
    "effects/1/diff": { diff: "@@ -1 +1 @@\n-a\n+b\n" },
  });
  const page = createFilesPage(route({ path: "/w/f" }), s);
  await settle();
  const first = withClass(page.el, "files-change")[0];
  withClass(first, "files-toggle")[0].fire("click");
  await settle();
  const asked = s.asked.filter((a) => a.path === "files/by").length;
  history = [change(3), change(1)]; // a new change, and a cleanup deleted the last one
  await page.refresh();
  await settle();
  const now = withClass(page.el, "files-change");
  assert.equal(now.length, 2);
  assert.equal(now[1], first, "the open change is the same row");
  assert.equal(withClass(first, "files-body")[0].hidden, false);
  assert.deepEqual(s.asked.filter((a) => a.path === "files/by").slice(asked).map((a) => a.params.ids), ["3"], "only the new change is asked for");

  fail = new Error("no answer");
  await page.refresh();
  assert.equal(withClass(page.el, "files-change").length, 2, "a failed read wipes nothing");
  fail = null;
  history = [];
  withClass(first, "files-toggle")[0].focus();
  await page.refresh();
  assert.match(textOf(page.el), /No stored change of this file/);
  assert.equal(document.activeElement.textContent, "f", "the focus goes to the heading");
});

test("anErrorIsGoneOnceTheServerAnswersAgain", async () => {
  let fail = false;
  const s = server({
    files: () => (fail ? new Error("no answer") : { items: [row("/w/a")], total: 1, next_after: null }),
    "files/history": () => (fail ? new Error("no answer") : { folder: "/w", items: [change(1)], next_after: null }),
    "files/by": { items: [] },
  });
  const page = createFilesPage(route({ path: "/w/a" }), s);
  await settle();
  fail = true;
  page.apply(route());
  await settle();
  page.apply(route({ path: "/w/a" }));
  await settle();
  assert.equal(withClass(page.el, "files-change").length, 0);
  fail = false;
  await page.refresh();
  assert.equal(withClass(page.el, "files-change").length, 1);
  page.apply(route());
  await settle();
  assert.equal(withClass(page.el, "files-row").length, 1);
});

// closed while its diff was on the way, then credited to another record: that record's diff shows
test("aLateDiffOfAnotherRecordIsNotShown", async () => {
  const late = [];
  const by = [];
  const told = { effect_id: 5, credit_id: 6, has_diff: true, label: "named", tool: { name: "Edit" }, session: { id: "s", title: "T" }, added: 1, removed: 0, lines: true };
  const s = server({
    "files/history": { folder: "/w", items: [change(5)], next_after: null },
    "files/by": () => new Promise((ok) => by.push(() => ok({ items: [told] }))),
    "effects/5/diff": () => new Promise((ok) => late.push(() => ok({ diff: "@@ -1 +1 @@\n-old\n+wrong record\n" }))),
    "effects/6/diff": { diff: "@@ -1 +1 @@\n-old\n+right record\n" },
  });
  const page = createFilesPage(route({ path: "/w/f" }), s);
  await settle();
  const toggle = withClass(page.el, "files-toggle")[0];
  toggle.fire("click");
  toggle.fire("click");
  by.forEach((f) => f());
  await settle();
  late.forEach((f) => f());
  await settle();
  toggle.fire("click");
  await settle();
  assert.match(textOf(withClass(page.el, "files-body")[0]), /right record/);
});

test("anUnknownFileSaysSo", async () => {
  const err = Object.assign(new Error("no stored change of that path"), { status: 404 });
  const page = createFilesPage(route({ path: "/w/none" }), server({ "files/history": err }));
  await settle();
  assert.match(textOf(page.el), /No stored change of this file/);
});

test("theListIsKeptWhileAFileIsRead", async () => {
  const s = server({ files: { items: [row("/w/a")], total: 1, next_after: null }, "files/history": { folder: "/w", items: [], next_after: null } });
  const page = createFilesPage(route({ q: "a", range: "7d" }), s);
  await settle();
  const [list, file] = withClass(page.el, "files-view");
  const link = withClass(page.el, "files-row")[0];
  page.apply(parseRoute(link.href));
  await settle();
  assert.equal(list.hidden, true);
  assert.equal(file.hidden, false);
  const back = withClass(file, "files-back")[0];
  assert.deepEqual(parseRoute(back.href), route({ q: "a", range: "7d" }));
  page.apply(parseRoute(back.href));
  await settle();
  assert.equal(list.hidden, false);
  assert.equal(all(list).includes(link), true);
  assert.equal(s.asked.filter((a) => a.path === "files").length, 1, "the list is not read again");
});

const settleMore = async () => {
  for (let i = 0; i < 5; i++) await settle();
};

test("aLateHistoryOfAFileLeftBehindIsDropped", async () => {
  const waits = [];
  const asked = [];
  const getJSON = (path, params) => new Promise((ok) => {
    asked.push({ path, params });
    waits.push(ok);
  });
  const page = createFilesPage(route({ path: "/w/a" }), { getJSON });
  page.apply(route({ path: "/w/b" }));
  waits[0]({ folder: "/w", items: [change(1)], next_after: null });
  await settleMore();
  assert.deepEqual(asked.map((a) => a.path), ["files/history", "files/history"], "nothing more is asked for the file left");
  assert.equal(withClass(page.el, "files-change").length, 0);
});

test("rangeAndSearchGoIntoTheAddressWithoutAHistoryEntry", async () => {
  const replaced = [];
  globalThis.history = { state: null, replaceState: (s, t, url) => replaced.push(url) };
  try {
    const page = createFilesPage(route(), server({ files: { items: [], total: 0, next_after: null } }));
    await settle();
    rangeButton(page, "Today").fire("click");
    assert.deepEqual(replaced, ["#/files?range=today"]);
  } finally {
    delete globalThis.history;
  }
});

test("leavingWhileTypingChangesNoAddress", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const moved = [];
  const s = server({ files: { items: [], total: 0, next_after: null } });
  const page = createFilesPage(route(), { ...s, onRoute: (r) => moved.push(r) });
  const input = byTag(page.el, "input")[0];
  input.value = "abc";
  input.fire("input");
  page.el.isConnected = false;
  t.mock.timers.tick(TYPING_MS);
  assert.deepEqual(moved, []);
  assert.equal(s.asked.length, 1);
  // a new route drops the search that was settling and shows its own
  page.el.isConnected = true;
  input.value = "xy";
  input.fire("input");
  page.apply(route());
  assert.equal(input.value, "");
  t.mock.timers.tick(TYPING_MS);
  assert.deepEqual(moved, []);
});

test("theCountIsWordedByWhatWasAsked", async () => {
  const waits = [];
  const page = createFilesPage(route(), { getJSON: () => new Promise((ok) => waits.push(ok)) });
  waits[0]({ items: [row("/w/a")], total: 1, next_after: null });
  await settle();
  const old = withClass(page.el, "files-row")[0];
  rangeButton(page, "7 days").fire("click");
  page.apply(parseRoute(old.href)); // an old row is opened while the 7 days load
  waits[1]({ items: [row("/w/a")], total: 2, next_after: null });
  await settle();
  assert.match(textOf(page.el), /2 files changed in the last 7 days/);
});

test("aSearchCountsMatches", async () => {
  const page = createFilesPage(route({ q: "a" }), server({ files: { items: [row("/w/a")], total: 1, next_after: null } }));
  await settle();
  assert.match(textOf(page.el), /1 file matches/);
});

test("aGuessIsNotShownAsFact", async () => {
  const by = (id, label) => ({ effect_id: id, credit_id: id, label, session: { id: "s", title: "T" }, tool: { id: "t", name: "Edit" }, added: 1, removed: 0, lines: true });
  const page = createFilesPage(route({ path: "/w/f" }), server({
    "files/history": { folder: "/w", items: [change(1), change(2)], next_after: null },
    "files/by": { items: [by(1, "only_one"), by(2, "named")] },
  }));
  await settleMore();
  const places = withClass(page.el, "files-who");
  assert.match(textOf(places[0]), /Edit · main agent · only one running/);
  assert.doesNotMatch(textOf(places[1]), /running|named/);
});

test("aDeletedFileSaysSo", async () => {
  const s = server({ "files/history": { folder: "/w", items: [change(1, { change: "deleted", size: null, has_diff: false, has_copy: false })], next_after: null }, "files/by": { items: [] } });
  const page = createFilesPage(route({ path: "/w/f" }), s);
  await settleMore();
  withClass(page.el, "files-toggle")[0].fire("click");
  assert.match(textOf(page.el), /The file was deleted/);
  assert.equal(s.asked.filter((a) => a.path.startsWith("effects/")).length, 0);
});

test("aTimedOutQuestionIsAskedOnceMore", async () => {
  globalThis.__retryDelay = () => Promise.resolve();
  try {
    let asks = 0;
    const late = Object.assign(new Error("the store did not answer in time"), { status: 504 });
    const s = server({ "files/history": { folder: "/w", items: [change(1)], next_after: null }, "files/by": () => (++asks === 1 ? late : { items: [] }) });
    const page = createFilesPage(route({ path: "/w/f" }), s);
    await settleMore();
    assert.equal(asks, 2);
    assert.match(textOf(page.el), /not recorded/);
  } finally {
    delete globalThis.__retryDelay;
  }
});

test("aFailedLoadMoreStaysSaidWhileWhoFillsIn", async () => {
  let tell;
  const s = server({
    "files/history": (p) => (p.after ? new Error("no answer") : { folder: "/w", items: [change(1)], next_after: "c" }),
    "files/by": () => new Promise((ok) => (tell = ok)),
  });
  const page = createFilesPage(route({ path: "/w/f" }), s);
  await settleMore();
  const [, file] = withClass(page.el, "files-view");
  byTag(file, "button").find((b) => b.textContent === "Load more").fire("click");
  await settleMore();
  tell({ items: [] });
  await settleMore();
  assert.match(textOf(page.el), /Could not load more: no answer/);
});

test("theFocusFollowsWhatIsShown", async () => {
  const s = server({
    files: (p) => (p.after ? { items: [row("/w/b")], total: 2, next_after: null } : { items: [row("/w/a")], total: 2, next_after: "c1" }),
    "files/history": { folder: "/w", items: [], next_after: null },
  });
  const page = createFilesPage(route(), s);
  await settle();
  const more = rangeButton(page, "Load more");
  more.focus();
  more.fire("click");
  assert.equal(more.attrs["aria-disabled"], "true");
  assert.equal(more.disabled, undefined, "a disabled button would drop the focus");
  await settle();
  const [a, b] = withClass(page.el, "files-row");
  assert.equal(document.activeElement, b, "the first new row");
  page.apply(parseRoute(a.href));
  await settle();
  assert.equal(document.activeElement.textContent, "a", "the file's heading");
  page.apply(route());
  assert.equal(document.activeElement, a, "the row that was opened");
});

test("allHistoryLinksToTheFile", () => {
  assert.equal(allHistoryLink(""), null);
  const a = allHistoryLink("/w/a b?#.go");
  assert.equal(a.textContent, "All history");
  assert.equal(parseRoute(a.href).path, "/w/a b?#.go");
});
