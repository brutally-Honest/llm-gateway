// The app's sessions on the pages (076): the switch, the address and the row. All of it is made up.
import test from "node:test";
import assert from "node:assert/strict";
import { StubElement, byTag, installDom, textOf, withClass } from "./dom-stub.js";
import { createSessionsPage, rowCells } from "../web/sessions-page.js";
import { buildRoute, parseRoute } from "../web/route.js";
import { ofQuery } from "../web/range-read.js";

const session = (o = {}) => ({
  id: "s1", session_key: "k", first_at: "2026-01-01T00:00:00Z", last_at: "2026-01-01T00:05:00Z", title: "Fix it",
  has_calls: true, has_hooks: true, hooks_only: false, models: ["m1"], tool_states: {}, usage: {}, effects: {},
  list: { prompts: 1, folder: "~/work/billing", account: { label: "unknown" }, look_kinds: [] },
  ...o,
});

function sessionsPage(state, handlers = {}) {
  installDom();
  Object.assign(document, {
    createDocumentFragment: () => new StubElement("fragment"),
    createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
  });
  const page = createSessionsPage(handlers);
  page.update({ items: [], ...state });
  const group = () => withClass(page.el, "sl-source")[0];
  const pick = (label) => byTag(group(), "button").find((b) => b.textContent === label);
  const line = (id) => textOf(withClass(byTag(page.el, "tr").find((r) => r.dataset && r.dataset.id === id), "splace")[0]);
  return { page, group, pick, line };
}

test("theSourceSwitchKeepsItsPlaceAndShowsOnlyWithAnAppSession", () => {
  const asked = [];
  const p = sessionsPage({}, { onSource: (v) => asked.push(v) });
  assert.equal(p.group().attrs["aria-label"], "Sessions from");
  assert.deepEqual(byTag(p.group(), "button").map((b) => b.textContent), ["All", "Terminal", "App"]);
  assert.ok(p.group().classList.contains("off"), "no app session: unseen, in its place");
  p.page.update({ hasApp: true });
  assert.ok(!p.group().classList.contains("off"));
  assert.equal(p.pick("All").attrs["aria-pressed"], "true");
  p.pick("App").fire("click");
  assert.deepEqual(asked, ["app"]);
  assert.equal(p.page.source(), "app");
  p.page.update({ hasApp: false, source: "terminal" });
  assert.ok(!p.group().classList.contains("off"), "a picked side is shown, so it can be left");
  assert.equal(p.pick("Terminal").attrs["aria-pressed"], "true");
});

test("theAddressKeepsTheSource", () => {
  assert.equal(parseRoute("#/?source=app&account=work").source, "app");
  assert.equal(parseRoute("#/?source=desktop").source, undefined);
  assert.equal(parseRoute("#/").source, undefined);
  assert.equal(buildRoute({ name: "sessions", account: "work", source: "terminal", page: 2 }), "#/?account=work&source=terminal&page=2");
  assert.equal(buildRoute({ name: "sessions", source: "" }), "#/");
  assert.notEqual(ofQuery("today", "", "app"), ofQuery("today", "", ""));
});

test("anAppRowStartsItsSecondLineWithAppUnlessAppIsPicked", () => {
  const rows = [session({ id: "a", source: "app" }), session({ id: "t" })];
  const p = sessionsPage({ items: rows, hasApp: true });
  assert.equal(p.line("a").replace(/\s+/g, " ").trim(), "App · ~/work/billing · m1");
  assert.equal(p.line("t").replace(/\s+/g, " ").trim(), "~/work/billing · m1");
  p.page.update({ source: "app", items: [rows[0]] });
  assert.equal(p.line("a").replace(/\s+/g, " ").trim(), "~/work/billing · m1");
});

test("anAppSessionThatWasNotReadIsNotSaidToHaveNoModelCalls", () => {
  const unread = session({ source: "app", hooks_only: true, has_calls: false, calls_unread: true });
  assert.equal(rowCells(unread).noCalls, false);
  assert.equal(rowCells(unread).cost, "—");
  assert.equal(rowCells({ ...unread, calls_unread: false }).noCalls, true);
});
