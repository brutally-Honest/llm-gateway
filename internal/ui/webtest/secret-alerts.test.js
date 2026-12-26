import test from "node:test";
import assert from "node:assert/strict";
import { createSessionPage } from "../web/session-page.js";
import { createSessionsPage } from "../web/sessions-page.js";
import { StubElement, all, byTag, installDom, textOf, withClass } from "./dom-stub.js";

// Secret alerts (spec 063 AC1, AC11): the page shows the server's item and words as they
// are; which files and values are secret is decided by the server alone.

installDom();

const item = {
  kind: "secret_touched", tone: "warn", glyph: "!", title: "Read .env", sub: "turn 3", go: "Open",
  target: { kind: "tool", id: "t1", turn: 3 },
};

const view = {
  version: "v1",
  overview: { title: "T", status: { glyph: "■", word: "ended" }, client: "c", key: "k", models: ["m1"], time: {}, files: {}, commands: {}, sites: {}, context: {}, needs_look: [item], tokens: {} },
  side_calls: [], between: [],
  turns: [{ n: 3, hash: "h3", prompt: "p", clock_ms: 0, model_ms: 0, tool_ms: 0, wait_ms: 0, counts: {}, steps: [
    { n: 1, exchange_id: "e1", dur_ms: 0, did: "", tools: [{ id: "t1", name: "Read", kind: "file", state: { glyph: "✓", word: "ok" }, chip: "ok", summary: ".env", turn: 3, effects: [] }] },
  ] }], files: { changed: [], read: [], searches: [] },
  commands: { items: [] }, sites: { items: [] }, context: { main: [], subs: [] },
};

test("secretItemIsShownAndOpensItsTool", async () => {
  const asked = [];
  const page = createSessionPage({
    callHref: (id) => `#/sessions/s1/call/${id}`,
    loadTool: async (id) => {
      asked.push(id);
      return { id, name: "Read", input: "{}", result: "", hooks: [] };
    },
  });
  globalThis.document.getElementById = (id) => all(page.el).find((e) => e.id === id) || null;
  page.setView(view);

  const li = byTag(withClass(page.el, "look-list")[0], "li");
  assert.equal(li.length, 1);
  assert.equal(li[0].className, "warn");
  assert.equal(withClass(li[0], "lt")[0].textContent, "Read .env");
  assert.equal(withClass(li[0], "s")[0].textContent, "turn 3");
  assert.equal(byTag(li[0], "button")[0].textContent, "Open");

  byTag(li[0], "button")[0].fire("click");
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(page.dialogOpen(), true);
  assert.deepEqual(asked, ["t1"]);
});

test("sessionRowSaysASecretWasTouched", () => {
  installDom();
  Object.assign(document, {
    createDocumentFragment: () => new StubElement("fragment"),
    createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
  });
  const list = { prompts: 1, main_calls: 1, side_calls: 0, commands: 0, clock_ms: 1000, needs_look: 1, look_kinds: [{ kind: "secret_touched", count: 1, words: "1 secret touched" }] };
  const page = createSessionsPage({ onMore() {} });
  page.update({ items: [{ id: "s1", session_key: "k", first_at: "2026-01-01T00:00:00Z", last_at: "2026-01-01T00:05:00Z", title: "T", has_calls: true, models: [], tool_states: {}, usage: {}, effects: {}, list }] });
  const chips = withClass(page.el, "chip");
  assert.deepEqual(chips.map((c) => [textOf(c).replace(/\s+/g, " ").trim(), c.title]), [["! 1 secret", "1 secret touched"]]);
});
