import test from "node:test";
import assert from "node:assert/strict";
import { StubElement, all, byTag, installDom, textOf, withClass } from "./dom-stub.js";

// spec 051 AC5, AC6, 073 AC25: one map of plain-word help for on-screen jargon, used for the
// hover titles and for the Help page.

installDom();
const { TERMS, termHelp } = await import("../web/terms.js");
const { toolNode } = await import("../web/story.js");
const { chipTitle } = await import("../web/terms.js");
const { createSessionsPage } = await import("../web/sessions-page.js");
const { createSessionPage } = await import("../web/session-page.js");
const { createHelpPage } = await import("../web/help-page.js");
const { HELP } = await import("../web/terms.js");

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
  const none = withClass(page.el, "chip").find((c) => textOf(c).trim() === "No model calls");
  assert.equal(none.title, termHelp("no-model-calls"));
  const filter = all(page.el).find((e) => e.tagName === "button" && e.textContent === "No model calls");
  assert.equal(filter.title, termHelp("no-model-calls"));
  assert.equal(withClass(page.el, "sl-untied")[0].title, termHelp("not-tied"));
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

const flat = (node) => textOf(node).replace(/\s+/g, " ");

test("theHelpPageHoldsEveryTermAndSection", () => {
  const { el } = createHelpPage();
  const text = flat(el);
  for (const k of KEYS.filter((k) => HELP.some((s) => (s.terms || []).includes(k)))) {
    assert.ok(text.includes(TERMS[k].label), `${k} label`);
    assert.ok(text.includes(TERMS[k].text), `${k} explanation`);
  }
  assert.deepEqual(all(el).filter((e) => e.tagName === "h2").map((h) => h.textContent), HELP.map((s) => s.title));
});

test("theMarksAreTheRealOnesAndKeysAndCommandsAreDrawnAsSuch", () => {
  const { el } = createHelpPage();
  const chips = withClass(el, "chip");
  assert.equal(chips.length, HELP.find((s) => s.id === "marks").terms.length);
  assert.ok(chips.some((c) => c.className === "chip bad" && /failed/.test(textOf(c))));
  assert.deepEqual([...new Set(all(el).filter((e) => e.tagName === "kbd").map((e) => e.textContent))], ["/", "↑", "↓", "Enter", "j", "k", "Esc", "Backspace", "?"]);
  assert.deepEqual(all(el).filter((e) => e.tagName === "code").map((e) => e.textContent), ["gateway doctor", "gateway help"]);
  assert.deepEqual(withClass(el, "copy").map((b) => b.attrs["aria-label"]), ["Copy gateway doctor", "Copy gateway help"]);
});

test("theContentsScrollAndMoveTheFocusWithoutChangingTheAddress", () => {
  const { el } = createHelpPage();
  const links = byTag(withClass(el, "help-toc")[0], "a");
  assert.equal(links.length, HELP.length);
  assert.ok(links.every((a) => a.href === "#/help"));
  let scrolled = 0;
  withClass(el, "help-sec")[2].scrollIntoView = () => scrolled++;
  let stopped = false;
  links[2].fire("click", { preventDefault: () => { stopped = true; } });
  assert.ok(stopped, "the address is not touched");
  assert.equal(scrolled, 1);
  assert.equal(document.activeElement.textContent, HELP[2].title);
  assert.deepEqual(links.map((a) => a.attrs["aria-current"]).filter(Boolean), ["true"]);
  assert.equal(links[2].attrs["aria-current"], "true");
});

// Help says the client's name where it says "your coding agent", also when the name comes after the
// page; the tooltips read the same sentences.
test("helpNamesTheClientTheServerNames", async (t) => {
  const { setClients, termHelp } = await import("../web/terms.js");
  t.after(() => setClients([]));
  const help = createHelpPage();
  const said = () => textOf(help.el).replace(/\s+/g, " ");
  assert.match(said(), /Your coding agent talks to the model/);
  const h2 = byTag(help.el, "h2");
  setClients([{ id: "client-a", name: "Client A", command: "client-a" }]);
  help.draw();
  assert.match(said(), /Client A talks to the model through the gateway/);
  assert.doesNotMatch(said(), /your coding agent/i);
  assert.equal(termHelp("session"), "One conversation with Client A, from its start to its end.");
  assert.equal(byTag(help.el, "h2").length, h2.length);
  assert.ok(byTag(help.el, "h2").every((h, i) => h === h2[i]), "the headings stay, so a focus on one stays");
});
