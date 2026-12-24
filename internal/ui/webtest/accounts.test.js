// Spec 064: the account filter and the account labels on a list row and the session page.
import test from "node:test";
import assert from "node:assert/strict";
import { createSessionsPage, rowCells } from "../web/sessions-page.js";
import { createSessionPage } from "../web/session-page.js";
import { StubElement, byTag, installDom, textOf, withClass } from "./dom-stub.js";

const account = (o = {}) => ({ label: "work", name: "work", folder: "~/.agent-work", folder_full: "/home/u/.agent-work", orgs: ["org 3fa2c1"], ...o });
const unknown = { label: "unknown", orgs: [] };
const row = (o = {}) => ({
  id: "s1", title: "Fix it", first_at: "2026-01-01T00:00:00Z", last_at: "2026-01-01T00:05:00Z", has_calls: true, models: ["m1"],
  usage: {}, tool_states: {}, effects: {}, list: { folder: "~/shop-api", folder_full: "/home/u/shop-api", account: account() }, ...o,
});

function listPage(handlers = {}) {
  installDom();
  Object.assign(document, {
    createDocumentFragment: () => new StubElement("fragment"),
    createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
  });
  const page = createSessionsPage(handlers);
  const select = () => byTag(page.el, "select")[0];
  const options = () => select().children.map((o) => [o.value, o.textContent]);
  return { page, select, options };
}

// AC6: the select is labelled, always there, and offers "All accounts" plus the answer's labels.
test("theAccountSelectIsLabelledAndAlwaysShown", () => {
  const p = listPage();
  const label = withClass(p.page.el, "sp-account")[0];
  assert.equal(label.tagName, "label", "the select sits inside its label");
  assert.match(textOf(label), /Account/);
  assert.equal(byTag(label, "select")[0], p.select());
  assert.deepEqual(p.options(), [["", "All accounts"]]);
  p.page.update({ items: [], accounts: ["personal", "work", "unknown"] });
  assert.deepEqual(p.options().map((o) => o[0]), ["", "personal", "work", "unknown"]);
  assert.equal(p.select().value, "");
});

test("aPickedAccountTheAnswerLacksStaysAnOption", () => {
  const p = listPage();
  p.page.update({ items: [], account: "old", accounts: [] });
  assert.deepEqual(p.options().map((o) => o[0]), ["", "old"]);
  assert.equal(p.select().value, "old");
  p.page.update({ accounts: ["old", "work"] });
  assert.deepEqual(p.options().map((o) => o[0]), ["", "old", "work"], "not listed twice");
  assert.equal(p.page.account(), "old");
});

test("theOptionsAreRebuiltOnlyWhenTheLabelsChange", () => {
  const p = listPage();
  p.page.update({ items: [], accounts: ["work"] });
  const first = p.select().children[1];
  p.page.update({ accounts: ["work"], checking: 1 });
  assert.equal(p.select().children[1], first);
});

test("pickingAnAccountAsksTheApp", () => {
  const asked = [];
  const p = listPage({ onAccount: (a) => asked.push(a) });
  p.page.update({ items: [], accounts: ["work"] });
  p.select().value = "work";
  p.select().fire("change");
  assert.deepEqual(asked, ["work"]);
});

// The empty list names the account, and its Clear clears it with the rest.
test("noMatchNamesTheAccountAndClearResetsIt", () => {
  const kinds = [];
  let held = "unset";
  const p = listPage({ onKind: (k) => { kinds.push(k); held = p.page.account(); } });
  p.page.update({ loaded: true, items: [], total: 4, account: "work", accounts: ["work"] });
  assert.match(textOf(p.page.el), /No sessions match the account "work"\./);
  p.page.update({ kind: "active", q: "x" });
  assert.match(textOf(p.page.el), /the filter "Active" and the search "x" and the account "work"\./);
  byTag(withClass(p.page.el, "sp-empty")[0], "button")[0].fire("click");
  assert.deepEqual(kinds, ["all"]);
  assert.equal(held, "", "the account is empty when the app reads it");
});

// AC5: a row names the account after the folder; the organisation is in the hover only.
test("aRowShowsTheAccountAfterTheFolder", () => {
  const p = listPage();
  p.page.update({ items: [row()] });
  const place = withClass(p.page.el, "splace")[0];
  assert.equal(place.textContent, "~/shop-api · account work · m1");
  assert.equal(place.title, "/home/u/shop-api · org 3fa2c1");
  assert.doesNotMatch(textOf(p.page.el), /org 3fa2c1/);
  assert.equal(rowCells(row({ list: { account: account({ label: "~/.agent" }) } })).account, "account ~/.agent");
  assert.equal(rowCells(row({ list: { account: unknown } })).account, "account unknown");
});

test("aPendingRowShowsNoAccount", () => {
  assert.equal(rowCells(row({ pending: true, list: { folder: "~/shop-api" } })).account, "");
});

const words = (e) => textOf(e).trim().replace(/\s+/g, " ");

// The session page's line of facts.
function facts(acct) {
  installDom();
  globalThis.document.getElementById = () => null;
  const page = createSessionPage({});
  page.setView({ overview: { title: "T", client: "cc", folder: "~/shop-api", account: acct }, turns: [] });
  return { page, meta: () => withClass(page.el, "meta")[0].children };
}

test("theSessionPageNamesTheAccountAndItsFolder", () => {
  const { meta } = facts(account({ orgs: ["org 3fa2c1", "org 0b9d11"] }));
  assert.deepEqual(meta().map(words), ["Folder ~/shop-api", "Account work · ~/.agent-work", "Org 3fa2c1", "Org 0b9d11", "Client cc"]);
  assert.equal(meta()[1].title, "/home/u/.agent-work");
});

test("anUnnamedAccountIsItsFolderAndAnUnknownOneSaysSo", () => {
  const plain = facts(account({ label: "~/.agent", name: undefined, folder: "~/.agent", orgs: [] }));
  assert.equal(words(plain.meta()[1]), "Account ~/.agent");
  assert.equal(words(facts(unknown).meta()[1]), "Account unknown");
});

// AC12: every fact is a chip of the page's own style, and its label is the quiet part.
test("everyFactOfTheHeaderIsAChipWithAQuietLabel", () => {
  const { meta } = facts(account());
  assert.ok(meta().every((c) => c.className === "pill"));
  const [folder, acct] = meta();
  assert.deepEqual(withClass(folder, "l").map((l) => l.textContent), ["Folder ", ""]);
  assert.deepEqual(withClass(acct, "l").map((l) => l.textContent), ["Account ", " · ~/.agent-work"]);
});

test("aLiveUpdateKeepsTheAccountSpans", () => {
  const { page, meta } = facts(account());
  const [, acct, org] = meta();
  page.setView({ overview: { title: "T2", client: "cc", folder: "~/shop-api", account: account() }, turns: [] });
  assert.equal(meta()[1], acct);
  assert.equal(meta()[2], org);
});

// AC11: the tiles that may have bars keep their place, so the list below stays where it is.
test("theTilesWithBarsAreMarkedWhileTheyLoadAndWithoutBars", () => {
  const p = listPage();
  const marked = () => withClass(withClass(p.page.el, "today")[0], "bars").length;
  p.page.update({ todayLoading: true });
  assert.equal(marked(), 2);
  p.page.update({ todayLoading: false, today: { sessions: 0 } });
  assert.equal(marked(), 2);
});
