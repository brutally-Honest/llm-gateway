import test from "node:test";
import assert from "node:assert/strict";
import { all, byTag, installDom, textOf, withClass } from "./dom-stub.js";

// The export dialog (spec 060): options, download URL, warning order, keyboard and focus.

installDom();
const { DEFAULT_OPTIONS, WARNING, exportURL, normalizeOptions, createExportDialog } = await import("../web/export-dialog.js");

const hostile = '../x?format=json&diffs=1#"<script>/ \n';

test("default options are Markdown without diffs", () => {
  assert.deepEqual({ ...DEFAULT_OPTIONS }, { format: "markdown", diffs: false });
  assert.equal(exportURL("abc"), "/api/sessions/abc/export?format=markdown&diffs=0");
});

test("the URL follows each option", () => {
  assert.equal(exportURL("abc", { format: "json", diffs: false }), "/api/sessions/abc/export?format=json&diffs=0");
  assert.equal(exportURL("abc", { format: "markdown", diffs: true }), "/api/sessions/abc/export?format=markdown&diffs=1");
  assert.equal(exportURL("abc", { format: "json", diffs: true }), "/api/sessions/abc/export?format=json&diffs=1");
});

test("an unknown option falls back and a hostile id stays one path segment", () => {
  assert.deepEqual(normalizeOptions({ format: "pdf", diffs: "yes" }), { format: "markdown", diffs: false });
  const u = exportURL(hostile, { format: "json", diffs: true });
  assert.match(u, /^\/api\/sessions\/[A-Za-z0-9%._~-]+\/export\?format=json&diffs=1$/);
  assert.ok(!u.includes("#") && !u.includes(" ") && !u.includes('"') && !u.includes("<"));
  assert.equal(decodeURIComponent(u.split("/")[3]), hostile);
});

test("the warning comes before the download link, and the link is a download", () => {
  const d = createExportDialog({ sessionId: "abc" });
  const order = all(d.el);
  const warn = order.find((e) => e.textContent === WARNING);
  assert.ok(warn, "warning text present");
  assert.match(WARNING, /prompts, replies and tool output as sent, secrets included/);
  const link = byTag(d.el, "a")[0];
  assert.ok(order.indexOf(warn) < order.indexOf(link));
  assert.equal(link.attrs.download, "");
  assert.equal(link.href, "/api/sessions/abc/export?format=markdown&diffs=0");
});

test("choosing a format or diffs updates the link; reopening resets it", () => {
  const d = createExportDialog({ sessionId: "abc" });
  const radios = byTag(d.el, "input").filter((i) => i.type === "radio");
  const box = byTag(d.el, "input").find((i) => i.type === "checkbox");
  assert.equal(radios.length, 2);
  assert.equal(radios[0].checked, true);
  assert.equal(box.checked, false);
  radios[1].checked = true;
  radios[1].fire("change");
  box.checked = true;
  box.fire("change");
  assert.equal(d.download.href, "/api/sessions/abc/export?format=json&diffs=1");
  assert.deepEqual(d.options(), { format: "json", diffs: true });
  d.open(null);
  assert.equal(d.download.href, "/api/sessions/abc/export?format=markdown&diffs=0");
  assert.equal(box.checked, false);
  assert.equal(radios[0].checked, true);
});

test("opening focuses into the dialog; closing returns focus to the opener", () => {
  const d = createExportDialog({ sessionId: "abc" });
  const opener = globalThis.document.createElement("button");
  d.open(opener);
  assert.equal(d.isOpen(), true);
  assert.equal(d.el.open, true);
  assert.ok(all(d.el).includes(globalThis.document.activeElement), "focus inside the dialog");
  // Escape makes the browser close the dialog and fire "close"
  d.el.open = false;
  d.el.fire("close");
  assert.equal(d.isOpen(), false);
  assert.equal(globalThis.document.activeElement, opener);
  // Cancel closes too
  d.open(opener);
  const cancel = withClass(d.el, "btn").find((b) => b.textContent === "Cancel");
  cancel.fire("click");
  assert.equal(d.isOpen(), false);
  assert.equal(globalThis.document.activeElement, opener);
});

test("it names itself and its buttons, and holds no markup from data", () => {
  const d = createExportDialog({ sessionId: hostile });
  assert.equal(d.el.attrs["aria-labelledby"], "export-title");
  assert.match(textOf(d.el), /Export this session/);
  assert.match(textOf(d.el), /Include full file diffs/);
  assert.equal(byTag(d.el, "button").find((b) => b.attrs["aria-label"] === "Close") !== undefined, true);
  assert.ok(!textOf(d.el).includes("script"), "the id never reaches the text");
});

// spec 061 round 5, item 2: a click outside closes it, as Cancel and Escape do
test("a click outside closes it and returns focus to the opener", () => {
  const d = createExportDialog({ sessionId: "abc" });
  const opener = globalThis.document.createElement("button");
  d.open(opener);
  const scrim = withClass(d.el, "call-scrim")[0];
  assert.ok(scrim, "the dialog has a scrim to take the click outside");
  assert.equal(scrim.attrs.tabindex, "-1", "the scrim is not a Tab stop");
  scrim.fire("click");
  assert.equal(d.isOpen(), false);
  assert.equal(globalThis.document.activeElement, opener);
});
