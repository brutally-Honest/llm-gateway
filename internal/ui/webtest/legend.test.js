import test from "node:test";
import assert from "node:assert/strict";
import { StubElement, all, installDom, textOf, withClass } from "./dom-stub.js";

// spec 051 AC5, AC6: one map of plain-word help for on-screen jargon, used for the hover
// titles and for the header's Legend dialog.

installDom();
const { TERMS, termHelp } = await import("../web/terms.js");
const { toolNode } = await import("../web/story.js");
const { chipTitle } = await import("../web/terms.js");
const { createSessionsPage } = await import("../web/sessions-page.js");
const { createSessionPage } = await import("../web/session-page.js");
const { mountShell } = await import("../web/shell.js");

const KEYS = Object.keys(TERMS);

test("oneMapHoldsEveryTermWithAOneLineExplanation", () => {
  // the words of design.md section 3 are all explained
  for (const k of ["session", "prompt", "turn", "model-call", "tool-call", "step", "side-call", "subagent", "context", "active", "failed", "check", "no-model-calls", "unmatched", "no-hooks", "api-cost", "at-least", "approx"]) assert.ok(TERMS[k], k);
  for (const k of KEYS) {
    assert.ok(TERMS[k].label && TERMS[k].text, k);
    assert.ok(!TERMS[k].text.includes("\n"), `${k} is one line`);
    assert.equal(termHelp(k), TERMS[k].text);
  }
  assert.equal(termHelp("nope"), "");
});

// the real story renders a tool call's state mark with toolNode; the mark must carry the help
test("realToolMarksForUnmatchedAndNoHooksHoverWithTheMapsWords", () => {
  const ctx = { openCall() {}, callHref: () => "#", foldOpen: () => false, foldToggle() {} };
  for (const chip of ["unmatched", "no-hooks"]) {
    const node = toolNode({ id: "x", name: "Bash", kind: "command", chip, state: { glyph: "?", word: chip }, summary: "ls", added: 0, removed: 0 }, ctx);
    const si = withClass(node, "si")[0];
    assert.ok(si, "the state mark is drawn");
    assert.ok(si.title.includes(termHelp(chip)), chip);
    assert.ok(si.title.startsWith(`${chip}: `), "the state word leads");
  }
  const ok = toolNode({ id: "y", name: "Bash", kind: "command", chip: "ok", state: { glyph: "✓", word: "ok" }, summary: "ls", added: 0, removed: 0 }, ctx);
  assert.ok(!withClass(ok, "si")[0].title, "a chip with no help keeps no title");
  assert.equal(chipTitle({ chip: "failed", state: { word: "failed" } }), "");
});

const sessionRow = (o) => ({ id: "h1", first_at: "2026-01-01T00:00:00Z", last_at: "2026-01-01T00:05:00Z", title: "t", has_calls: false, has_hooks: true, hooks_only: true, tool_states: {}, usage: {}, effects: {}, list: {}, ...o });

test("sessionsPageLabelsCarryTheirHelp", () => {
  Object.assign(document, {
    createDocumentFragment: () => new StubElement("fragment"),
    createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
  });
  const page = createSessionsPage({});
  page.update({ items: [sessionRow()], total: 1, unassigned: 2, unassignedItems: [] });
  const icon = withClass(page.el, "sicon")[0];
  assert.equal(icon.title, termHelp("no-model-calls"));
  const filter = all(page.el).find((e) => e.tagName === "button" && e.textContent === "No model calls");
  assert.equal(filter.title, termHelp("no-model-calls"));
  const h = all(page.el).find((e) => e.tagName === "h2" && /^Connections not tied to a session/.test(e.textContent));
  assert.equal(h.title, termHelp("not-tied"));
});

test("sessionPageTurnLabelAndHooksFoldCarryTheirHelp", () => {
  const page = createSessionPage({ callHref: () => "#", loadTool: async () => ({}), loadDiff: async () => ({}), loadContent: async () => ({}), openCall() {} });
  globalThis.document.getElementById = (id) => all(page.el).find((e) => e.id === id) || null;
  const counts = { calls: 0, tools: 1, changed: 0, read: 0, searched: 0, sites: 0, failed: 0 };
  const hk = { id: "h1", name: "Bash", kind: "command", state: { glyph: "?", word: "unmatched" }, chip: "unmatched", summary: "ls", added: 0, removed: 0, call_n: 0, turn: 1 };
  page.setView({
    version: "v1",
    overview: { title: "T", status: { glyph: "■", word: "ended" }, models: [], time: {}, files: {}, commands: {}, sites: {}, context: {}, needs_look: [], tokens: {} },
    side_calls: [],
    turns: [
      { n: 1, hash: "a", prompt: "p", at: "2026-11-10T10:00:00Z", clock_ms: 5, counts: { ...counts, calls: 1 }, steps: [], hook_tools: [hk] },
      { n: 2, hash: "b", prompt: "", at: "2026-11-10T10:01:00Z", clock_ms: 0, hooks_only: true, counts, hook_tools: [hk] },
    ],
  });
  const label = all(page.el).find((e) => e.textContent === "no model calls");
  assert.equal(label.title, termHelp("turn-no-calls"), "the rail's turn label");
  const fold = all(page.el).find((e) => /^Reported only by the hooks/.test(e.textContent || "") && e.children.length === 0);
  assert.ok(fold, "the fold is drawn");
  assert.equal(fold.title, termHelp("tools-only-hooks"));
});

function shellWith() {
  const head = new StubElement("header");
  const root = new StubElement("html");
  const m = {};
  const storage = { getItem: (k) => m[k] ?? null, setItem: (k, v) => { m[k] = v; } };
  const shell = mountShell({ head, bar: new StubElement("footer"), storage, root, theme: "dark", look: "lean" });
  const open = all(head).find((e) => e.className === "help-open");
  const dlg = all(head).find((e) => e.tagName === "dialog" && /legend/.test(e.className));
  dlg.showModal = () => { dlg.open = true; };
  dlg.close = () => { dlg.open = false; };
  return { shell, open, dlg };
}

test("legendDialogListsEveryTermAndClosesWithItsButton", () => {
  const { open, dlg } = shellWith();
  assert.ok(open && dlg, "a Help button and its dialog");
  // round 4, item 3: a "?" icon named Help by its label and its tooltip
  assert.equal(open.textContent, "?");
  assert.equal(open.attrs["aria-label"], "Help");
  assert.equal(open.title, "Help");
  assert.equal(open.attrs["aria-haspopup"], "dialog");
  open.fire("click");
  assert.equal(dlg.open, true);
  const text = textOf(dlg).replace(/\s+/g, " ");
  for (const k of KEYS) {
    assert.ok(text.includes(TERMS[k].label), `${k} label`);
    assert.ok(text.includes(TERMS[k].text), `${k} explanation`);
  }
  all(dlg).find((e) => e.tagName === "button" && e.textContent === "Close").fire("click");
  assert.equal(dlg.open, false);
});

test("legendIsTheSameOnEveryPage", () => {
  const a = shellWith();
  const b = shellWith();
  assert.equal(textOf(a.dlg), textOf(b.dlg), "same dialog, same wording, whatever page mounts the shell");
});
