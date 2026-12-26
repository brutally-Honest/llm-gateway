import test from "node:test";
import assert from "node:assert/strict";
import { StubElement, byTag, installDom, textOf, withClass } from "./dom-stub.js";
import { groupHost, groupLabel, hiddenCount, hiddenNote, visibleGroups } from "../web/unassigned-groups.js";
import { createUnassignedPage } from "../web/effects-list.js";

const g = (host, port, count, extra = {}) => ({ host, port, count, up: 1, down: 2, last: "2026-01-01T00:00:00Z", harness: false, ...extra });
const data = (groups) => ({ connections: groups.reduce((n, x) => n + x.count, 0), harness: groups.filter((x) => x.harness).reduce((n, x) => n + x.count, 0), files: 0, groups });
const dom = () => {
  installDom();
  Object.assign(document, {
    createDocumentFragment: () => new StubElement("fragment"),
    createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
  });
};
const flat = (e) => textOf(e).replace(/\s+/g, " ").trim();

// spec 060: which groups show, what is hidden, and how a group reads.
test("harnessGroupsAreHiddenUnlessAskedFor", () => {
  const d = data([g("a.example", 443, 2), g("b.example", 80, 1), g("h.example", 443, 5, { harness: true, client: "client-a", last: "2026-01-01T00:00:09Z" })]);
  assert.deepEqual(visibleGroups(d, false).map((x) => x.host), ["a.example", "b.example"], "served order kept");
  // shown, harness groups are ordered with the rest: newest first, then most connections (D10a)
  assert.deepEqual(visibleGroups(d, true).map((x) => x.host), ["h.example", "a.example", "b.example"]);
  const old = data([g("a.example", 443, 2, { last: "2026-01-01T00:00:05Z" }), g("h.example", 443, 9, { harness: true, last: "2026-01-01T00:00:01Z" })]);
  assert.deepEqual(visibleGroups(old, true).map((x) => x.host), ["a.example", "h.example"], "recency before count");
  assert.equal(d.groups[2].host, "h.example", "the served list is not reordered in place");
  assert.equal(hiddenCount(d, false), 5);
  assert.equal(hiddenCount(d, true), 0);
  assert.equal(groupHost(g("a.example", 8443, 1)), "a.example:8443");
  assert.equal(groupHost(g("", 0, 1)), "—");
  assert.equal(groupLabel(g("h", 1, 1, { harness: true, client: "client-a" })), "⚙ Client A's own traffic");
  assert.equal(groupLabel(g("h", 1, 1)), "");
});

test("hiddenNoteNamesOneClientOrTheClientAndShowsNothingWithoutHarness", () => {
  dom();
  assert.equal(hiddenNote(data([g("a", 1, 1)]), false), null);
  const two = data([g("h1", 443, 1, { harness: true, client: "client-a" }), g("h2", 443, 1, { harness: true, client: "client-b" })]);
  assert.match(flat(hiddenNote(two, false)), /^2 connections from the agent's own traffic hidden Show them$/);
  const one = data([g("h1", 443, 1, { harness: true, client: "client-a" })]);
  assert.match(flat(hiddenNote(one, true)), /^1 connection from Client A's own traffic shown Hide them$/);
});

test("theToggleButtonKeepsTheFocusAfterTheRedraw", () => {
  dom();
  const root = new StubElement("div");
  const d = data([g("h1", 443, 1, { harness: true })]);
  let on = false;
  const draw = () => root.replaceChildren(hiddenNote(d, on, (v) => { on = v; draw(); }, root));
  draw();
  const old = byTag(root, "button")[0];
  let focused = null;
  for (const b of [old]) b.focus = () => (focused = "old");
  old.fire("click");
  const fresh = byTag(root, "button")[0];
  assert.notEqual(fresh, old);
  assert.equal(fresh.textContent, "Hide them");
});

function page(groups, files = [], extra = {}) {
  dom();
  const asked = [];
  const rowsOf = extra.rows || (() => []);
  const getJSON = async (path, params) => {
    asked.push([path, params]);
    if (extra.fail) throw new Error("boom");
    return { effects: rowsOf(params) };
  };
  const pg = createUnassignedPage({ getJSON, retry() {} });
  pg.render({ groups, files, showHarness: false, onToggleHarness() {} });
  return { pg, asked };
}
// a host's name holds a break after each dot and dash, so it is read without its gaps
const names = (pg) => withClass(pg.el, "group-name").map((n) => textOf(n).replace(/\s/g, ""));
const settle = () => new Promise((r) => setTimeout(r, 0));
const conn = (id, host) => ({ id, kind: "net_conn", client: "unknown", at: "2026-01-01T00:00:00Z", host, port: 443, via: "connect", bytes_up: 1, bytes_down: 2, outcome: "ok" });

// spec 060: the page hides harness groups, says how many, and never says "none" when all are hidden.
test("unassignedPageHidesHarnessAndNeverSaysNoneWhenAllAreHidden", () => {
  const { pg } = page(data([g("a.example", 443, 2), g("h.example", 443, 5, { harness: true, client: "client-a" })]));
  assert.deepEqual(names(pg), ["a.example:443"]);
  assert.match(flat(withClass(pg.el, "unassigned-hidden")[0]), /5 connections from Client A's own traffic hidden/);
  assert.equal(withClass(pg.el, "pg-count")[0].textContent, "2 connections to 1 host", "the count is of what is shown");

  const all = page(data([g("h.example", 443, 5, { harness: true, client: "client-a" })]));
  assert.doesNotMatch(textOf(all.pg.el), /Every connection is tied/);
  assert.equal(withClass(all.pg.el, "group-toggle").length, 0);
  assert.equal(byTag(withClass(all.pg.el, "unassigned-hidden")[0], "button")[0].textContent, "Show them");

  const none = page(data([]));
  assert.match(textOf(none.pg.el), /Every connection is tied to a session/);
});

test("unassignedPageStillListsFileEffectsWithNoConnections", () => {
  const files = [{ id: 3, kind: "file_change", change: "modified", path: "notes.md", size: 20, at: "2026-01-01T00:02:00Z" }];
  const { pg } = page(data([]), files);
  assert.doesNotMatch(textOf(pg.el), /Every connection is tied/);
  assert.match(flat(withClass(pg.el, "files-table")[0]), /notes\.md/);
});

// spec 060: a group is a real button with aria-expanded; opening reads its rows, "Show more"
// pages with after, and a read error shows where the rows would be.
test("groupExpandsOnTheButtonReadsItsRowsAndPages", async () => {
  const full = Array.from({ length: 200 }, (_, i) => conn(i + 1, "a.example"));
  const { pg, asked } = page(data([g("a.example", 443, 201)]), [], { rows: (p) => (p.after ? [conn(201, "a.example")] : full) });
  const b = withClass(pg.el, "group-toggle")[0];
  assert.equal(b.tagName, "button");
  assert.equal(b.attrs["aria-expanded"], "false");
  b.fire("click");
  await settle();
  assert.equal(b.attrs["aria-expanded"], "true");
  assert.deepEqual(asked[0], ["effects/unassigned", { host: "a.example", port: 443, limit: 200, after: undefined }]);
  assert.equal(withClass(pg.el, "detail")[0].hidden, false);
  assert.equal(byTag(withClass(pg.el, "detail")[0], "tbody")[0].children.length, 200);
  withClass(pg.el, "group-more")[0].fire("click");
  await settle();
  assert.deepEqual(asked[1], ["effects/unassigned", { host: "a.example", port: 443, limit: 200, after: 200 }]);
  assert.equal(byTag(withClass(pg.el, "detail")[0], "tbody")[0].children.length, 201);
  assert.equal(withClass(pg.el, "group-more").length, 0, "no more to show");
  b.fire("click");
  assert.equal(b.attrs["aria-expanded"], "false");
  assert.equal(withClass(pg.el, "detail")[0].hidden, true);
});

test("aFailedGroupReadShowsTheErrorInTheGroup", async () => {
  const { pg } = page(data([g("a.example", 443, 1)]), [], { fail: true });
  withClass(pg.el, "group-toggle")[0].fire("click");
  await settle();
  assert.match(flat(withClass(pg.el, "detail")[0]), /Not available: boom/);
});

// spec 060: hostile hosts are text in a group's name and in its rows.
test("hostileHostsAreTextOnThePage", async () => {
  const hosts = ["<img src=x onerror=alert(1)>", "</td></tr><tr><td>x", "a\u202eb\u200bc.example", "h".repeat(500)];
  const { pg } = page(data(hosts.map((h) => g(h, 443, 1))), [], { rows: (p) => [conn(1, p.host)] });
  assert.deepEqual(names(pg), hosts.map((h) => `${h}:443`.replace(/\s/g, "")));
  for (const b of withClass(pg.el, "group-toggle")) b.fire("click");
  await settle();
  assert.equal(byTag(pg.el, "img").length, 0);
  assert.equal(byTag(pg.el, "tbody").length, 1 + hosts.length, "one table of groups and one of rows per group; the text made no markup");
  const hostCells = withClass(pg.el, "host").filter((c) => c.tagName === "td" && !c.className.includes("group")).map((c) => textOf(c).replace(/\s/g, ""));
  assert.ok(hostCells.some((c) => c.includes("<imgsrc=xonerror=alert(1)>")));
});

// spec 060: new groups close every opened group (the live reload).
test("newGroupsCloseOpenedGroups", async () => {
  const d1 = data([g("a.example", 443, 1)]);
  const { pg } = page(d1, [], { rows: (p) => [conn(1, p.host)] });
  withClass(pg.el, "group-toggle")[0].fire("click");
  await settle();
  assert.equal(withClass(pg.el, "group-toggle")[0].attrs["aria-expanded"], "true");
  pg.render({ groups: d1, files: [], showHarness: false });
  assert.equal(withClass(pg.el, "group-toggle")[0].attrs["aria-expanded"], "true", "the same data keeps it open");
  pg.render({ groups: data([g("a.example", 443, 2)]), files: [], showHarness: false });
  assert.equal(withClass(pg.el, "group-toggle")[0].attrs["aria-expanded"], "false");
});
