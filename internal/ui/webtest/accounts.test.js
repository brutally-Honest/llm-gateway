// Spec 064: the account filter and the account labels on a list row and the session page.
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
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

// AC6, 073 AC16: the select is named, offers "All accounts" plus the answer's labels, and is
// seen only when there is more than one to pick; unseen, it keeps its place.
test("theAccountSelectIsNamedAndShownOnlyWithMoreThanOneAccount", () => {
  const p = listPage();
  const box = withClass(p.page.el, "sl-account")[0];
  const unseen = () => box.classList.contains("off");
  assert.equal(byTag(box, "select")[0], p.select());
  assert.equal(p.select().attrs["aria-label"], "Account");
  assert.deepEqual(p.options(), [["", "All accounts"]]);
  assert.equal(unseen(), true);
  p.page.update({ items: [row()], accounts: ["work"] });
  assert.equal(unseen(), true, "one account: nothing to pick");
  assert.equal(withClass(p.page.el, "splace")[0].textContent ?? "", "");
  assert.doesNotMatch(textOf(withClass(p.page.el, "splace")[0]), /account/, "and no row names it");
  // sessions of no known account do not make a second one: there is still nothing to tell apart
  p.page.update({ accounts: ["unknown", "work"] });
  assert.equal(unseen(), true, "one account and sessions without one");
  assert.doesNotMatch(textOf(withClass(p.page.el, "splace")[0]), /account/);
  p.page.update({ accounts: ["personal", "work", "unknown"] });
  assert.equal(unseen(), false);
  assert.match(textOf(withClass(p.page.el, "splace")[0]), /^\s*work /, "rows name theirs once there are two");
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

// 072: the list's arrow is the page's own, as macOS draws the native one against the edge. A click
// on it reaches the select, a long name ends before it, and forced colors keep it (a border, not
// a background).
test("theAccountSelectHasItsOwnArrow", () => {
  const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  const rule = (sel) => {
    const [, body] = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map(([, s, b]) => [s.trim(), b]).find(([s]) => s === sel);
    return Object.fromEntries(body.split(";").filter((d) => d.includes(":")).map((d) => [d.slice(0, d.indexOf(":")).trim(), d.slice(d.indexOf(":") + 1).trim()]));
  };
  const select = rule(".pick select"); // every dropdown (073); the account is the one on this page
  assert.equal(select.appearance, "none");
  assert.deepEqual([select.width, select.height], ["11rem", "var(--ctl)"], "one size, so nothing moves");
  const px = (v) => parseFloat(css.match(new RegExp(`${v.replace(/var\((.*)\)/, "$1")}: ([\\d.]+)px`))?.[1] ?? v);
  const [, right, , left] = select.padding.split(" ").map(px);
  assert.equal(left, 12);
  const arrow = rule(".pick::after");
  assert.equal(arrow["pointer-events"], "none");
  assert.match(arrow.border, /^solid var\(--muted\)$/);
  assert.equal(arrow.background, undefined);
  const side = parseFloat(arrow.width);
  const tip = parseFloat(arrow.right) + side / 2 - side / Math.SQRT2; // a turned square is wider than its side
  assert.ok(Math.abs(tip - 12) < 0.1, `the arrow ends ${tip}px from the edge`);
  assert.ok(right > tip + side * Math.SQRT2, "the text ends before the arrow");
  assert.equal(rule(".pick").position, "relative", "the arrow is placed in the label, which ends with the select");
  assert.match(rule(":focus-visible").outline, /2px solid/);
});

// AC5, 074: a row names the account first, by its name alone; the organisation is in the hover only.
test("aRowShowsTheAccountBeforeTheFolder", () => {
  const p = listPage();
  p.page.update({ items: [row()], accounts: ["personal", "work"] });
  const place = withClass(p.page.el, "splace")[0];
  assert.equal(textOf(place).replace(/\s+/g, " ").trim(), "work · ~/shop-api · m1");
  assert.equal(place.title, "work · ~/shop-api · m1\n/home/u/shop-api\norg 3fa2c1", "the whole line, then the full folder and the org");
  assert.doesNotMatch(textOf(p.page.el), /org 3fa2c1/);
  assert.equal(rowCells(row({ list: { account: account({ label: "~/.agent" }) } })).account, "~/.agent");
  assert.equal(rowCells(row({ list: { account: unknown } })).account, "account unknown");
});

// 074: what the row's column cuts is the folder. A very long account name ends after 16 letters,
// with all of it in the hover, and with an account picked the rows do not repeat it.
test("aLongAccountIsCutAndAPickedOneIsNotNamed", () => {
  const p = listPage();
  const place = () => withClass(p.page.el, "splace")[0];
  const said = () => textOf(place()).replace(/\s+/g, " ").trim();
  p.page.update({ items: [row({ list: { folder: "~/shop-api", account: account({ label: "customer-project-northwind-2026" }) } })], accounts: ["customer-project-northwind-2026", "work"] });
  assert.equal(said(), "customer-project… · ~/shop-api · m1");
  assert.match(place().title, /^customer-project-northwind-2026 · ~\/shop-api · m1/);
  p.page.update({ items: [row({ list: { account: unknown } })] });
  assert.equal(said(), "account unknown · m1", "and nothing before it when there is no folder");
  p.page.update({ items: [row()], account: "work" });
  assert.equal(said(), "~/shop-api · m1");
  assert.doesNotMatch(place().title, /work|org/);
  const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8");
  assert.match(css, /\n\.sacct \{ flex: none; \}\n\.srest \{ display: flex; flex-flow: row-reverse wrap; justify-content: flex-end; [^}]*height: 1lh; overflow: hidden;/);
  assert.match(css, /\n\.swhere \{ order: 1; flex: 1 1 2\.5rem; max-width: max-content; \}/, "a folder shows some letters or nothing");
});

// 074: the account stands in the title row, before the range, and says all of a cut name on hover.
test("theAccountStandsInTheTitleRow", () => {
  const p = listPage();
  p.page.update({ items: [row()], accounts: ["personal", "work"], account: "work" });
  const right = withClass(p.page.el, "title-right")[0];
  assert.deepEqual(right.children.map((c) => c.attrs["aria-label"] || c.children[0].attrs["aria-label"]), ["Account", "Totals range"]);
  assert.equal(p.select().title, "work");
  p.page.update({ account: "" });
  assert.equal(p.select().title, "");
});

// 074: what has no session has no account, so with one picked the last line says what it counts.
test("theLastLineSaysAllAccountsWhileOneIsPicked", () => {
  const p = listPage();
  const untied = () => textOf(withClass(p.page.el, "sl-untied")[0]).replace(/\s+/g, " ").trim();
  p.page.update({ items: [row()], accounts: ["personal", "work"], ungrouped: { items: [{}, {}], next_after: null } });
  assert.equal(untied(), "Not tied to a session: 2 model calls");
  p.page.update({ account: "work" });
  assert.equal(untied(), "Not tied to a session, all accounts: 2 model calls");
});

test("aPendingRowShowsNoAccount", () => {
  assert.equal(rowCells(row({ pending: true, list: { folder: "~/shop-api" } })).account, "");
});

const words = (e) => textOf(e).trim().replace(/\s+/g, " ");
const tick = () => new Promise((r) => setTimeout(r, 0));

// The session page's quiet line of facts. known is what the gateway answers for the accounts it
// knows; the account is a fact only when there is more than one (073 AC16).
async function facts(acct, known = ["work", "personal", "unknown"]) {
  installDom();
  globalThis.document.getElementById = () => null;
  const asked = [];
  const page = createSessionPage({ loadAccounts: async () => (asked.push(1), known) });
  const view = (title) => ({ overview: { title, client: "cc", key: "k1", folder: "~/shop-api", folder_full: "/home/u/shop-api", account: acct }, turns: [] });
  page.setView(view("T"));
  await tick();
  return { page, view, asked, meta: () => withClass(page.el, "qline")[0].children };
}

test("theSessionPageNamesTheAccountAndItsFolder", async () => {
  const { meta } = await facts(account({ orgs: ["org 3fa2c1", "org 0b9d11"] }));
  assert.deepEqual(meta().map(words), ["~/shop-api", "Cc", "work"], "the account comes last, so it moves nothing");
  const [folder, client, acct] = meta();
  assert.equal(folder.title, "/home/u/shop-api");
  assert.match(client.title, /session k1\norg 3fa2c1, org 0b9d11/);
  assert.match(acct.title, /\/home\/u\/\.agent-work\norg 3fa2c1, org 0b9d11/);
});

test("theAccountIsSaidOnlyWhenThereAreSeveral", async () => {
  const one = await facts(account(), ["work", "unknown"]);
  assert.deepEqual(one.meta().map(words), ["~/shop-api", "Cc"]);
  const none = await facts(unknown);
  assert.deepEqual(none.meta().map(words), ["~/shop-api", "Cc"]);
  assert.equal(none.asked.length, 0, "an unknown account asks nothing");
  const plain = await facts(account({ label: "~/.agent", name: undefined, folder: "~/.agent", orgs: [] }));
  assert.equal(words(plain.meta()[2]), "~/.agent");
});

// They are facts, not actions: they share no class with the buttons, and nothing in their style
// says "click me". The buttons keep their border and hover.
test("theFactsDoNotLookLikeButtons", async () => {
  const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  const rules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map(([, sel, body]) => ({ sel: sel.trim(), body }));
  const fact = rules.filter((r) => /\.qline\b/.test(r.sel));
  assert.ok(fact.length > 0);
  for (const r of fact) {
    assert.doesNotMatch(r.sel, /:hover|:active|:focus/, r.sel);
    const props = r.body.split(";").map((d) => d.split(":")[0].trim()).filter(Boolean);
    const layout = ["display", "flex-wrap", "align-items", "gap", "min-height", "min-width", "max-width", "overflow", "text-overflow", "white-space"];
    assert.deepEqual(props.filter((p) => ![...layout, "color", "font-size"].includes(p)), [], `${r.sel} sets only how text sits`);
    assert.doesNotMatch(r.body, /(?<!-)color: (?!var\(--)/, `${r.sel} takes its colour from the theme`);
  }
  const btn = rules.filter((r) => r.sel === ".btn").map((r) => r.body).join("");
  assert.match(btn, /border: 1px solid var\(--border\)/);
  assert.ok(rules.some((r) => r.sel === ".btn:hover"));
  const { meta } = await facts(account());
  assert.ok(meta().every((c) => !/^(button|a)$/i.test(c.tagName) && !c.attrs.role));
});

test("aLiveUpdateKeepsTheFactsAndAsksTheAccountsOnce", async () => {
  const { page, view, asked, meta } = await facts(account());
  const before = [...meta()];
  page.setView(view("T2"));
  await tick();
  assert.deepEqual(meta(), before);
  meta().forEach((n, i) => assert.equal(n, before[i]));
  assert.equal(asked.length, 1);
});

// AC11: the chart keeps its place while there is none, so the list below stays where it is.
test("theChartKeepsItsPlaceWhileItLoadsAndWithoutBars", () => {
  const p = listPage();
  const chart = () => withClass(p.page.el, "fact").filter((f) => f.className.includes("end")).length;
  p.page.update({ today: null, todayLoading: true });
  assert.equal(chart(), 1);
  p.page.update({ todayLoading: false, today: { sessions: 0 } });
  assert.equal(chart(), 1);
});
