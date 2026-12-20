import test from "node:test";
import assert from "node:assert/strict";
import { StubElement, all, byTag, installDom, textOf, withClass } from "./dom-stub.js";

// spec 060: export from the sessions list: row checkboxes, select-all
// on the page, the selection bar and the several-sessions dialog.

installDom();
Object.assign(document, {
  createDocumentFragment: () => new StubElement("fragment"),
  createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
});
const { createSessionsPage } = await import("../web/sessions-page.js");
const { EXPORT_MAX, createExportDialog, exportManyURL, exportURL } = await import("../web/export-dialog.js");

const hostile = '<img src=x onerror=alert(1)>"&';
const s = (id, o = {}) => ({
  id, session_key: `key-${id}`, first_at: "2026-01-01T00:00:00Z", last_at: "2026-01-01T00:05:00Z", title: `title ${id}`,
  has_calls: true, model_calls: 1, active: false, hooks_only: false, models: ["m"], tool_states: {}, list: {}, ...o,
});
const many = (n, from = 0) => Array.from({ length: n }, (_, i) => s(`s${from + i}`));
function mount(items, handlers = {}) {
  const page = createSessionsPage({ ...handlers });
  page.update({ items, loaded: true, total: items.length });
  const row = (id) => byTag(page.el, "tr").find((r) => r.dataset && r.dataset.id === id);
  const pick = (id) => withClass(row(id), "rowpick")[0];
  const toggle = (id) => {
    const b = pick(id);
    b.checked = !b.checked;
    b.fire("change");
  };
  const bar = () => withClass(page.el, "sel-bar")[0];
  const head = () => byTag(byTag(page.el, "thead")[0], "input")[0];
  const sel = () => withClass(page.el, "btn").find((b) => b.textContent === "Export selected…");
  return { page, row, pick, toggle, bar, head, sel };
}

test("exportManyURL: one id is the single URL, several are the combined one in order", () => {
  assert.equal(exportManyURL(["a"]), exportURL("a"));
  assert.equal(exportManyURL(["b", "a", "b"], { format: "json", diffs: true }), "/api/sessions/export?id=b&id=a&format=json&diffs=1");
  assert.equal(exportManyURL([]), "");
});

test("exportManyURL encodes hostile ids and refuses more than the cap", () => {
  const u = exportManyURL([hostile, "x&id=evil"]);
  assert.ok(!u.includes("<") && !u.includes('"') && !u.includes(" "));
  assert.equal(u.split(/[?&]id=/).length - 1, 2, "exactly two id parameters");
  assert.equal(EXPORT_MAX, 20);
  const ids = Array.from({ length: 20 }, (_, i) => `i${i}`);
  assert.doesNotThrow(() => exportManyURL(ids));
  assert.throws(() => exportManyURL([...ids, "i20"]), RangeError);
});

test("the dialog says how many sessions and links the combined file", () => {
  const d = createExportDialog();
  d.open(null, ["a", "b", "c"]);
  assert.match(textOf(d.el), /Export 3 sessions/);
  assert.equal(d.download.href, "/api/sessions/export?id=a&id=b&id=c&format=markdown&diffs=0");
  d.close();
  d.open(null, ["a"]);
  assert.match(textOf(d.el), /Export this session/);
  assert.equal(d.download.href, "/api/sessions/a/export?format=markdown&diffs=0");
  d.close();
  const over = Array.from({ length: 21 }, (_, i) => `i${i}`);
  d.open(null, over);
  assert.equal(d.download.attrs["aria-disabled"], "true");
  assert.ok(!d.download.href, "no link past the cap");
});

const isOff = (e) => e.className.split(" ").includes("off");

test("the selection bar keeps its place but is invisible at 0, its buttons disabled", () => {
  const p = mount(many(3));
  const clear = () => withClass(p.bar(), "btn").find((b) => b.textContent === "Clear");
  const msg = () => withClass(p.bar(), "sel-msg")[0];
  assert.ok(!p.bar().hidden, "never the hidden attribute: its space stays reserved");
  assert.ok(isOff(p.bar()), "invisible (visibility: hidden) with nothing selected");
  assert.equal(p.sel().disabled, true);
  assert.equal(clear().disabled, true);
  assert.ok(!msg().className.split(" ").includes("on"), "the message keeps its place, unseen");
  p.toggle("s0");
  p.toggle("s2");
  assert.ok(!isOff(p.bar()), "shown once a row is ticked");
  assert.match(textOf(p.bar()), /2 selected/);
  assert.equal(p.sel().disabled, false);
  assert.equal(clear().disabled, false);
  assert.equal(p.head().indeterminate, true);
  clear().focus();
  clear().fire("click");
  assert.ok(!p.bar().hidden);
  assert.ok(isOff(p.bar()), "invisible again after Clear");
  assert.equal(clear().disabled, true);
  assert.equal(document.activeElement, p.head(), "Clear hid itself, so the focus moved to select-all");
  assert.equal(p.pick("s0").checked, false);
});

test("an empty list keeps the bar invisible with its buttons disabled", () => {
  const p = mount([]);
  assert.ok(isOff(p.bar()));
  assert.equal(p.sel().disabled, true);
});

test("the header box selects and clears every row on the page", () => {
  const p = mount(many(4));
  p.head().checked = true;
  p.head().fire("change");
  assert.deepEqual(p.page.selected().sort(), ["s0", "s1", "s2", "s3"]);
  assert.equal(p.head().checked, true);
  assert.equal(p.head().indeterminate, false);
  assert.ok(many(4).every((x) => p.pick(x.id).checked));
  p.head().fire("change");
  assert.deepEqual(p.page.selected(), []);
  assert.ok(isOff(p.bar()), "unticking every row hides the bar");
});

test("the selection survives a page change and a live update", () => {
  const p = mount(many(3));
  p.toggle("s1");
  p.page.update({ items: [s("s1", { title: "renamed" }), ...many(2, 10)] });
  assert.equal(p.pick("s1").checked, true, "the row refilled in place keeps its tick");
  p.page.update({ items: many(2, 20) });
  assert.match(textOf(p.bar()), /1 selected/, "an id no longer listed still counts");
  p.page.update({ items: many(3) });
  assert.equal(p.pick("s1").checked, true, "it is ticked again when the row returns");
});

test("more than 20 selected disables the export and says why", () => {
  const p = mount(many(21));
  p.head().checked = true;
  p.head().fire("change");
  assert.match(textOf(p.bar()), /21 selected/);
  const msg = withClass(p.bar(), "sel-msg")[0];
  assert.equal(textOf(msg), "Select at most 20 to export");
  assert.ok(msg.className.split(" ").includes("on"), "the message is shown past the cap");
  assert.equal(p.sel().disabled, true);
  p.sel().fire("click");
  assert.equal(p.page.dialogOpen(), false);
  p.toggle("s20");
  assert.equal(p.sel().disabled, false);
  assert.ok(!msg.className.split(" ").includes("on"), "back at 20 the message is unseen again");
  assert.equal(textOf(msg), "Select at most 20 to export", "its text, and so its width, stays");
});

test("Export selected opens the dialog with the ids in list order", () => {
  const p = mount(many(4));
  p.toggle("s3");
  p.toggle("s1");
  p.sel().fire("click");
  assert.equal(p.page.dialogOpen(), true);
  assert.deepEqual(p.page.exporter.sessions(), ["s1", "s3"]);
  assert.match(p.page.exporter.download.href, /^\/api\/sessions\/export\?id=s1&id=s3&/);
});

test("rows have no Export button; one ticked row exports the single-session file", () => {
  const p = mount(many(3));
  const tr = p.row("s1");
  assert.equal(withClass(p.page.el, "rowexport").length, 0, "no per-row Export button");
  assert.ok(byTag(tr, "td").every((c) => c.className !== "act"), "no Export column");
  assert.ok(byTag(byTag(p.page.el, "thead")[0], "th").every((c) => c.className !== "act"), "no Export header");
  assert.ok(byTag(tr, "a").every((a) => !all(a).includes(p.pick("s1"))), "the checkbox is not inside the row link");
  p.toggle("s1");
  p.sel().fire("click");
  assert.equal(p.page.dialogOpen(), true);
  assert.deepEqual(p.page.exporter.sessions(), ["s1"]);
  assert.equal(p.page.exporter.download.href, "/api/sessions/s1/export?format=markdown&diffs=0");
  assert.match(textOf(p.page.exporter.el), /Export this session/);
});

test("hostile titles are plain text in the control names", () => {
  const p = mount([s("h1", { title: hostile }), s("h2", { title: "", session_key: hostile })]);
  assert.equal(p.pick("h1").attrs["aria-label"], `Select session ${hostile}`);
  assert.equal(p.pick("h2").attrs["aria-label"], `Select session ${hostile}`, "no title: the key names it");
  assert.ok(all(p.page.el).every((e) => e.tagName !== "img"), "no element came from the text");
});
