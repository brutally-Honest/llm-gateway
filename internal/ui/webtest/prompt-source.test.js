import test from "node:test";
import assert from "node:assert/strict";
import { StubElement, all, installDom, textOf } from "./dom-stub.js";

// Spec 056 AC2-AC4: the prompt block says where its text came from and what the page left
// out, in words that are true: the stored request is whole, never "cut when it was stored".

installDom();
Object.assign(document, {
  createDocumentFragment: () => new StubElement("fragment"),
  createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
});
const { createSessionPage } = await import("../web/session-page.js");

const step = (n) => ({ n, exchange_id: `e${n}`, at: "2026-01-01T00:00:01Z", dur_ms: 1000, did: "ran", tools: [] });
const turn = (o = {}) => ({ n: 1, hash: "h1", prompt: "Run this with your Bash tool", title: "", reminders: [], at: "2026-01-01T00:00:00Z", clock_ms: 1000, counts: { calls: 1, tools: 1 }, steps: [step(1)], hook_tools: [], loose: [], models: ["m1"], ...o });
const view = (t) => ({
  version: "v1",
  overview: { title: "T", status: { glyph: "■", word: "ended" }, client: "c", key: "k", folder: "proj", models: ["m1"], time: {}, files: {}, commands: {}, sites: {}, context: { last: 5 }, needs_look: [], tokens: {} },
  side_calls: [], between: [], turns: [t],
  files: { changed: [], read: [], searches: [], coverage: "" }, commands: { items: [], coverage: "" }, sites: { items: [], coverage: "" }, context: { main: [], subs: [], coverage: "" },
});
const page = (t) => {
  const p = createSessionPage({ callHref: (id) => `#/c/${id}`, loadTool: async () => ({}), loadDiff: async () => ({}), loadContent: async () => ({}), openCall() {} });
  globalThis.document.getElementById = (id) => all(p.el).find((e) => e.id === id) || null;
  p.setView(view(t));
  return textOf(p.el);
};

test("aPromptFromTheHookSaysSoAndIsNeverNoPromptText", () => {
  const text = page(turn({ prompt_source: "hook", reminders: ["<system-reminder>ctx</system-reminder>"] }));
  assert.match(text, /Run this with your Bash tool/);
  assert.match(text, /Taken from the client’s prompt hook: the stored request held no typed text\./);
  assert.doesNotMatch(text, /no prompt text/);
  assert.doesNotMatch(text, /cut when it was stored/);
});

test("shortenedRemindersSayHowMuchAndThatTheRequestIsWhole", () => {
  const text = page(turn({ reminders: ["<system-reminder>a</system-reminder>"], reminders_omitted_bytes: 18432 }));
  assert.match(text, /Reminders shortened for this page: 18\.0 KB not shown\. The stored request is complete/);
  assert.doesNotMatch(text, /Taken from the client/, "the stored text is not labelled");
  assert.doesNotMatch(text, /cut when it was stored/);
});

test("anUnreadMessageTailIsNamedAsThePagesNotTheStores", () => {
  const text = page(turn({ message_omitted_bytes: 2048 }));
  assert.match(text, /The last 2\.0 KB of this message are not shown here\. The stored request is complete/);
});

test("aPlainPromptHasNoNotes", () => {
  const text = page(turn());
  assert.doesNotMatch(text, /prompt hook|shortened|not shown here|cut when/);
});
