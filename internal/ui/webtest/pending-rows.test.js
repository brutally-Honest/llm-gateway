import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createSessionsPage, rowCells } from "../web/sessions-page.js";
import { StubElement, byTag, installDom, textOf, withClass } from "./dom-stub.js";

// spec 043 AC6, D3, D15: a pending row (the server's cheap fields only) renders at once with a
// quiet placeholder in every heavy cell; the facts fill in without moving anything.
const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8");
// dataCells are a row's data cells: the select and Export cells (spec 060) hold controls, not facts.
const dataCells = (tr) => byTag(tr, "td").filter((c) => c.className !== "sel");
const v = (n) => ({ exchanges: n, max_row: n, parsed: n, hooks: n, max_hook: n });
const counter = (x) => ({ value: x, unreported: 0 });
const pending = (o = {}) => ({
  id: "s1", session_key: "k-123", client: "c", first_at: "2026-01-01T00:00:00Z", last_at: "2026-01-01T00:05:00Z", exchange_count: 3,
  active: false, hooks_only: false, has_calls: true, effects: { changed: 2, read: 0, sites: 1 },
  list: { folder: "~/work/proj", folder_full: "/home/u/work/proj" }, row_version: v(5), pending: true, ...o,
});
const full = (o = {}) => ({
  ...pending(), pending: undefined, title: "Fix it", has_hooks: true, model_calls: 3, main_errors: 0, models: ["m1"], tool_states: { ok: 4 },
  usage: { input: counter(10), output: counter(20), cache_write: counter(0), cache_read: counter(7) },
  list: { prompts: 2, main_calls: 3, side_calls: 1, commands: 4, clock_ms: 125000, folder: "~/work/proj", folder_full: "/home/u/work/proj", needs_look: 1, look_kinds: [{ kind: "failed_call", count: 1, words: "1 failed model call" }] },
  version: v(5), ...o,
});
function mount(items, extra = {}, handlers = {}) {
  installDom();
  Object.assign(document, {
    createDocumentFragment: () => new StubElement("fragment"),
    createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
  });
  const page = createSessionsPage(handlers);
  page.update({ items, ...extra });
  const row = (id) => byTag(page.el, "tr").find((r) => r.dataset && r.dataset.id === id);
  return { page, row, cells: (id) => dataCells(row(id)) };
}

test("aPendingRowShowsItsCheapCellsAndAPlaceholderInEveryHeavyCell", () => {
  const p = mount([pending()]);
  const tr = p.row("s1");
  const td = p.cells("s1");
  assert.equal(tr.className, "pending");
  assert.equal(tr.attrs["aria-busy"], "true");
  // real: last activity, folder in the place line, the session key on hover
  assert.match(textOf(td[5]), /\d/);
  assert.equal(withClass(tr, "swhere")[0].textContent, "~/work/proj", "the folder");
  assert.equal(withClass(tr, "smodel")[0].textContent, "", "and no model yet");
  assert.equal(withClass(tr, "splace")[0].title, "~/work/proj\n/home/u/work/proj");
  const link = byTag(tr, "a")[0];
  assert.equal(link.title, "session key k-123");
  assert.equal(link.textContent, "Details loading", "what a screen reader reads under the title bar");
  // placeholders: every heavy cell holds no text of its own (the stylesheet draws its bar)
  for (const i of [1, 2, 3, 4]) assert.equal(textOf(td[i]).trim(), "", `cell ${i} is empty`);
  assert.equal(withClass(tr, "chip").length, 0, "no needs-a-look chip");
});

test("aPendingRowIsActiveOrHooksOnlyFromItsCheapFieldsAlone", () => {
  const a = mount([pending({ active: true }), pending({ id: "s2", hooks_only: true, has_calls: false })]);
  assert.match(textOf(a.cells("s1")[5]), /Active/);
  assert.equal(rowCells(pending({ has_calls: false })).hooksOnly, false, "no has_hooks on a pending row: not guessed");
  assert.equal(rowCells(pending({ hooks_only: true })).hooksOnly, true);
});

test("factsArrivingFillTheCellsAndWriteOnlyWhatChanged", () => {
  const p = mount([pending({ active: true })]);
  const tr = p.row("s1");
  const td = p.cells("s1");
  const active = withClass(td[5], "chip")[0];
  // count the writes to the cell that must not change
  let writes = 0;
  const last = withClass(td[5], "cover")[0];
  const re = last.replaceChildren.bind(last);
  last.replaceChildren = (...a) => {
    writes++;
    return re(...a);
  };
  const where = withClass(tr, "swhere")[0];
  let whereWrites = 0;
  let t = where.textContent;
  Object.defineProperty(where, "textContent", { get: () => t, set: (x) => { whereWrites++; t = x; } });
  p.page.update({ items: [full({ active: true })] });
  assert.equal(writes, 0, "the last-active cell is not rewritten");
  assert.equal(withClass(td[5], "chip")[0], active);
  assert.equal(whereWrites, 0, "the folder is not written again");
  assert.equal(withClass(tr, "smodel")[0].textContent, " · m1");
  assert.equal(tr.className, "");
  assert.equal(tr.attrs["aria-busy"], undefined);
  assert.equal(byTag(tr, "a")[0].textContent, "Fix it");
  assert.match(textOf(td[2]), /2 prompts/);
  assert.match(textOf(td[2]), /2 files/);
  assert.equal(textOf(td[4]).trim(), "2m 05s");
  assert.match(textOf(td[3]), /10 in/);
  assert.match(textOf(td[1]), /1 failed/);
});

test("aRowThatStaysPendingIsNotRewritten", () => {
  const p = mount([pending()]);
  const td = p.cells("s1");
  let writes = 0;
  const watched = [td[1], td[4], ...["swork", "schanges", "scost", "susage"].map((c) => withClass(p.row("s1"), c)[0])];
  for (const e of watched) {
    let t = e.textContent;
    const re = e.replaceChildren.bind(e);
    e.replaceChildren = (...a) => {
      writes++;
      return re(...a);
    };
    Object.defineProperty(e, "textContent", { get: () => t, set: (x) => { writes++; t = x; } });
  }
  p.page.update({ items: [pending({ last_at: "2026-01-01T00:09:00Z", exchange_count: 4 })] });
  assert.equal(writes, 0, "the heavy cells are left alone");
});

// ---- no layout jump (checked by the rules) ----
const ruleBody = (sel) => {
  const at = `\n${sel} {`;
  const i = css.indexOf(at);
  assert.ok(i >= 0, `style.css has a rule for ${sel}`);
  return css.slice(i, css.indexOf("}", i));
};
const PENDING = ".sl-table tr.pending .smodel::after, .sl-table tr.pending td.look::before, .sl-table tr.pending td.did::before, .sl-table tr.pending td.dur::before, .sl-table tr.pending td.cost::before";

test("theSessionsTableIsFixedWithExplicitWidths", () => {
  assert.match(ruleBody(".t"), /table-layout: fixed/);
  for (const c of ["sel", "look", "did", "cost", "dur", "last"]) assert.match(ruleBody(`.sl-table th.${c}`), /width: \d+px/);
  assert.doesNotMatch(css, /\.sl-table th\.title \{[^}]*width/, "Session takes the rest");
});

// spec 046 U4: a pending row is as high as a filled one, since both have the one row height, and
// its bars are less than a line high.
test("placeholdersKeepTheLinesTheFilledCellsHave", () => {
  assert.match(ruleBody(".t.two > tbody > tr > td, .t.two > tbody > tr > th"), /height: var\(--row-two\)/);
  const t = ruleBody(".sl-table tr.pending a.stitle");
  assert.match(t, /color: transparent/);
  assert.doesNotMatch(t, /display: none|height:/, "the link's own height is the real one");
  assert.match(ruleBody(".sl-table tr.pending .splace"), /min-height: 1lh/, "the second line is kept with no folder or model yet");
  assert.match(ruleBody(PENDING), /height: \.8em/);
});

test("placeholderBarsUseThemeTokensOfBothStylesAndBothThemesAndNeverAnimate", () => {
  assert.match(ruleBody(PENDING), /background: var\(--sel\)/); // contrast.test.js: every theme defines it
  const pendingRules = css.split("\n").filter((l) => l.includes("tr.pending")).join("\n");
  assert.doesNotMatch(pendingRules, /animation|transition/, "no animation, so nothing to reduce");
});

// ---- the filtered list's message ----
test("aFilteredListSaysHowManySessionsAreStillBeingChecked", () => {
  const p = mount([full()], { kind: "look", q: "", checking: 3 });
  const status = withClass(p.page.el, "sp-status")[0];
  assert.equal(status.attrs["aria-live"], "polite", "a polite live region");
  const msg = status.children[0];
  assert.equal(msg.textContent, "3 sessions still being checked");
  assert.equal(msg.hidden, false);
  p.page.update({ checking: 1 });
  assert.equal(msg.textContent, "1 session still being checked");
  p.page.update({ checking: 0 });
  assert.equal(msg.hidden, true);
  assert.equal(msg.textContent, "");
  // a search counts as filtering too; an unfiltered list never shows it
  p.page.update({ kind: "all", q: "abc", checking: 2 });
  assert.equal(msg.textContent, "2 sessions still being checked");
  p.page.update({ kind: "all", q: "", checking: 2 });
  assert.equal(msg.hidden, true);
});

test("theStalledNoteOffersRetry", () => {
  let retries = 0;
  const p = mount([pending()], { stalled: true }, { onRetry: () => retries++ });
  const status = withClass(p.page.el, "sp-status")[0];
  const [, note, retry] = status.children;
  assert.equal(retry.textContent, "Try again");
  assert.equal(note.textContent, "Details are not available yet");
  assert.equal(note.hidden, false);
  assert.equal(retry.hidden, false);
  retry.fire("click");
  assert.equal(retries, 1);
  p.page.update({ stalled: false });
  assert.equal(note.hidden, true);
  assert.equal(retry.hidden, true);
});
