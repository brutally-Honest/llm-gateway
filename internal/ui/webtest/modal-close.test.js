import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { StubElement, all, byTag, installDom, textOf, withClass } from "./dom-stub.js";

// spec 066 AC7: every dialog of every page closes on its ×, on Esc and on a click outside it, and on
// nothing else done inside it. Each one is opened the way a person opens it, then played with
// the events a browser sends: a press goes to the element under the pointer, and the click to
// the nearest element that holds both ends of the press.

installDom();
const doc = globalThis.document;
Object.assign(doc, {
  createDocumentFragment: () => new StubElement("fragment"),
  createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
  getElementById: () => null,
});
// a dialog as the browser has it: opening, closing with its "close" event, and a box on screen
const BOX = { left: 100, top: 100, right: 500, bottom: 400 };
const create = doc.createElement;
doc.createElement = (tag) => {
  const e = create(tag);
  if (tag !== "dialog") return e;
  e.showModal = () => { e.open = e.modal = true; };
  e.show = () => { e.open = true; };
  e.close = () => {
    if (!e.open) return;
    e.open = e.modal = false;
    e.fire("close", {});
  };
  e.getBoundingClientRect = () => BOX;
  return e;
};

const { createCallDialog } = await import("../web/call-dialog.js");
const { createSessionPage } = await import("../web/session-page.js");
const { createSessionsPage } = await import("../web/sessions-page.js");
const { createStorage } = await import("../web/cleanup.js");
const { mountShell } = await import("../web/shell.js");
const { handleKey } = await import("../web/keys.js");

const IN = { clientX: 200, clientY: 200 };
const OUT = { clientX: 20, clientY: 700 };
const settle = async () => { for (let i = 0; i < 20; i++) await new Promise((r) => setTimeout(r, 0)); };
const byText = (root, text) => byTag(root, "button").find((b) => b.textContent === text);

const pathOf = (node) => (node ? [node, ...pathOf(node.parentNode)] : []);
// send delivers an event to target and then to everything around it; it says whether a
// listener refused the browser's own action
function send(type, target, at) {
  let refused = false;
  const e = { target, ...at, preventDefault: () => { refused = true; } };
  for (const n of pathOf(target)) n.fire(type, e);
  return refused;
}
// drag presses at one place and lets go at another; click is both ends in one place
function drag(from, fromAt, to, toAt) {
  send("pointerdown", from, fromAt);
  const around = new Set(pathOf(from));
  const common = pathOf(to).find((n) => around.has(n));
  if (common) send("click", common, toAt);
}
const click = (node, at) => drag(node, at, node, at);
// escape is the key pressed with the focus on node: refused, nothing more happens; else the
// browser asks an open modal dialog to close, and closes it unless told not to
function escape(dlg, node) {
  if (send("keydown", node, { key: "Escape" })) return;
  if (dlg.modal && !send("cancel", dlg, {})) dlg.close();
}

// ---- how each dialog is opened ----

const effect = { id: 1, kind: "change", change: "modified", at: "2026-11-10T10:00:06Z", what: { glyph: "~", word: "modified" }, path: "a.js", full_path: "/w/a.js", added: 1, removed: 0, label: "named", mark: { glyph: "●", word: "named" }, tool: "t1", by: "#1 Bash", where: "turn 1", turn: 1 };
const site = { ...effect, id: 2, kind: "net", host: "example.com", port: 443, up: 1, down: 2, what: { glyph: "⇄", word: "connected" } };
const view = {
  version: "v1",
  overview: { title: "T", status: { glyph: "■", word: "ended" }, client: "c", key: "k", models: ["m"], time: {}, files: {}, commands: {}, sites: {}, context: {}, needs_look: [], tokens: {} },
  side_calls: [], between: [],
  turns: [{ n: 1, hash: "h1", prompt: "p", reminders: [], at: effect.at, clock_ms: 1, counts: { calls: 1, tools: 1 }, hook_tools: [], loose: [],
    steps: [{ n: 1, exchange_id: "e1", at: effect.at, dur_ms: 1, did: "wrote", tools: [{ id: "t1", name: "Bash", kind: "command", state: { glyph: "✓", word: "ok" }, chip: "ok", summary: "npm test", dur_ms: 1, call_n: 1, turn: 1, effects: [effect] }] }] }],
  files: { coverage: "", changed: [{ path: "a.js", full_path: "/w/a.js", added: 1, removed: 0, lines: true, last: effect, changes: [effect], reads: [] }], read: [], searches: [] },
  commands: { coverage: "", items: [] }, sites: { coverage: "", items: [{ host: "example.com", port: 443, connections: 1, who: "Bash", conns: [site] }] },
  context: { main: [], subs: [], coverage: "" },
};
const tool = { id: "t1", name: "Bash", exchange_id: "e1", input: "{}", result: "ok", state: "asked", outcome: "ok", chip: "ok", hooks: [] };

function sessionPage() {
  const page = createSessionPage({ sessionId: "s1", callHref: (id) => `#${id}`, loadTool: async () => tool, loadDiff: async () => ({ diff: "" }), loadContent: async () => ({ content: "" }), openCall() {} });
  page.setView(view);
  return page;
}
const details = (key) => () => {
  const page = sessionPage();
  const root = page.dialog.el;
  return { dlg: root, open: () => page.dialog.open(key, null) };
};

function shell({ busy = () => false, steps = [], sections = [] } = {}) {
  const head = new StubElement("header");
  const m = mountShell({ head, storage: null, root: new StubElement("html"), theme: "dark", look: "lean", settingsSections: sections, settingsSteps: steps, canCloseSettings: () => !busy() });
  const dlg = (cls) => byTag(head, "dialog").find((d) => d.className === cls);
  const press = (cls) => () => all(head).find((e) => e.className === cls).fire("click", {});
  return { m, dlg, press };
}

// cleanup is Settings with the cleanup's confirm step on screen; the answer to its Delete is held
// back until release()
async function cleanup() {
  let m = null;
  let release = () => {};
  const area = createStorage({
    pollMs: 0, idlePollMs: 0, reload() {}, showStandIn() {},
    showStep: (v, id) => m.showSettingsStep(v, id),
    closeSettings: () => m.closeSettings(),
    getJSON: async (path) => (path === "prune/status" ? { state: "idle" } : { days: 30, cutoff: "1", cutoff_time: "2023-11-14T22:13:20Z", sessions: 3, calls: 12, blob_files: 1, blob_bytes: 1024, inline_bytes: 0, pending: 0, token: "tok", expires_at: "x" }),
    postJSON: () => new Promise((r) => { release = () => r({ state: "idle" }); }),
  });
  const s = shell({ sections: [area.el], steps: [area.step], busy: () => area.busy() });
  m = s.m;
  const open = async () => {
    s.press("settings-open")();
    byText(area.el, "Preview").fire("click", {});
    await settle();
    assert.equal(area.isStepOpen(), true, "the confirm step is on screen");
  };
  return { dlg: s.dlg("settings settings-main"), open, area, release: () => release() };
}

const row = (id) => ({ id, session_key: id, first_at: effect.at, last_at: effect.at, title: id, has_calls: true, model_calls: 1, models: ["m"], tool_states: {}, list: {} });

const DIALOGS = {
  "a tool call's details": details("tool:t1"),
  "a file's details": details("file:/w/a.js"),
  "a site's details": details("site:example.com"),
  "a model call": () => {
    let route = null;
    let calls = null;
    const nav = { push() {}, back() {}, replace: (r) => { route = r.call; calls.sync({ sessionId: "s1", callId: route }); } };
    calls = createCallDialog({ nav, behind: () => null, loadCall: () => new Promise(() => {}) });
    const pageKey = () => handleKey({ name: "session", id: "s1", call: route }, { key: "Escape", inInput: false });
    return {
      dlg: calls.el, name: "Close call",
      open: () => { route = "e1"; calls.sync({ sessionId: "s1", callId: route }); },
      // not a browser modal: the page's keys close it (app.js)
      esc: () => { if (pageKey()?.type === "close") calls.close(); },
    };
  },
  "the export of a session": () => {
    const page = sessionPage();
    return { dlg: page.exporter.el, open: () => byText(page.el, "Export").fire("click", {}) };
  },
  "the export of several sessions": () => {
    const page = createSessionsPage({});
    page.update({ items: [row("a"), row("b")], loaded: true, total: 2 });
    const box = byTag(byTag(page.el, "thead")[0], "input")[0];
    box.fire("change", {});
    return { dlg: page.exporter.el, open: () => byText(page.el, "Export selected").fire("click", {}) };
  },
  Settings: () => {
    const s = shell();
    return { dlg: s.dlg("settings settings-main"), open: s.press("settings-open") };
  },
  "the cleanup's confirm step": cleanup,
  "the Legend": () => {
    const s = shell();
    return { dlg: s.dlg("settings help legend"), open: s.press("help-open") };
  },
  "the shortcuts": () => {
    const s = shell();
    s.m.setKeyBar({ name: "sessions" }, null);
    return { dlg: s.dlg("settings help"), open: () => s.m.openHelp() };
  },
};

for (const [what, make] of Object.entries(DIALOGS)) {
  test(`${what}: closes on its ×, on Esc and on a click outside, and on nothing done inside`, async () => {
    const d = await make();
    const { dlg, name = "Close" } = d;
    const open = async () => {
      await d.open();
      await settle();
      assert.equal(dlg.open, true, "it opens");
    };
    const xs = withClass(dlg, "x").filter((b) => b.textContent === "×");
    assert.equal(xs.length, 1, "one × button");
    assert.equal(xs[0].attrs["aria-label"], name, "the × has a name");
    const scrim = withClass(dlg, "call-scrim")[0];
    const esc = d.esc || (() => escape(dlg, xs[0]));

    await open();
    click(xs[0], IN);
    assert.equal(dlg.open, false, "the × closes it");
    await open();
    esc();
    assert.equal(dlg.open, false, "Esc closes it");
    await open();
    click(scrim, OUT);
    assert.equal(dlg.open, false, "a click outside closes it");

    await open();
    const text = all(dlg).filter((e) => e.textContent && !["button", "a"].includes(e.tagName) && !pathOf(e).some((p) => p.tagName === "button"));
    assert.ok(text.length > 0, "it has text to click on");
    for (const inside of [dlg, ...text]) {
      click(inside, IN);
      drag(inside, IN, scrim, OUT);
      drag(scrim, OUT, inside, IN);
      assert.equal(dlg.open, true, `a click or a drag on "${inside.textContent || inside.tagName}" keeps it open`);
    }
    // blank space the dialog does not cover itself: the press lands on the scrim, inside the box
    click(scrim, IN);
    drag(scrim, IN, scrim, OUT);
    drag(scrim, OUT, scrim, IN);
    assert.equal(dlg.open, true, "blank space inside its box is inside");
    // and none of that leaves it unable to close
    click(scrim, OUT);
    assert.equal(dlg.open, false, "a click outside still closes it after a drag");
  });
}

// a Delete on its way keeps Settings open whatever way out is tried (spec 061)
test("no way out works while the cleanup's request is on its way, and all do after it", async () => {
  const { dlg, open, area, release } = await cleanup();
  await open();
  byText(area.step, "Delete").fire("click", {});
  assert.equal(area.busy(), true);
  const x = withClass(dlg, "x")[0];
  click(x, IN);
  escape(dlg, x);
  escape(dlg, x);
  click(withClass(dlg, "call-scrim")[0], OUT);
  assert.equal(dlg.open, true, "it waits for the answer");
  release();
  await settle();
  if (!dlg.open) await open();
  escape(dlg, x);
  assert.equal(dlg.open, false);
});

// a dialog on top takes the key alone: the call under it stays
test("Esc in a dialog over a call closes only that dialog", () => {
  const app = readFileSync(new URL("../web/app.js", import.meta.url), "utf8");
  const keys = app.slice(app.indexOf('window.addEventListener("keydown"'));
  assert.match(keys, /if \(shell\.modalOpen\(\)\) return;/);
  assert.match(keys, /act\.type === "close"\) \{\s*if \(tpage\.page\.dialogOpen\(\)\) return;/);
  const s = shell();
  s.press("settings-open")();
  const dlg = s.dlg("settings settings-main");
  let seen = null;
  // the page hears the key before the browser closes the dialog, so it still finds it open
  dlg.addEventListener("keydown", () => { seen = s.m.modalOpen(); });
  escape(dlg, dlg);
  assert.equal(seen, true);
  assert.equal(dlg.open, false);
});

// the ways out are written once: a dialog built without them, or with its own, fails here
test("every dialog in the page gets its ways out from modal.js", () => {
  const web = new URL("../web/", import.meta.url);
  let dialogs = 0;
  for (const f of readdirSync(web).filter((n) => n.endsWith(".js"))) {
    const src = readFileSync(new URL(f, web), "utf8");
    const made = [...src.matchAll(/(?:el|createElement)\("dialog"/g)].length;
    const wired = [...src.matchAll(/\bclosable\(/g)].length - (f === "modal.js" ? 1 : 0);
    assert.equal(wired, made, `${f}: ${made} dialogs, ${wired} with ways out`);
    dialogs += made;
    if (f === "modal.js") continue;
    assert.doesNotMatch(src, /call-scrim|"cancel"/, `${f} wires its own way out`);
  }
  assert.equal(dialogs, 6, "the shared frame, details, call, export, Settings, and the two text dialogs from one place");
  assert.doesNotMatch(readFileSync(new URL("index.html", web), "utf8"), /<dialog/);
  // each opens a dialog in the list above
  assert.equal(Object.keys(DIALOGS).length, 10);
  assert.ok(textOf(shell().dlg("settings help legend")).length > 0);
});
