import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createSessionsPage, rowCells } from "../web/sessions-page.js";
import { createToolsCard, noHooksText, toolRows } from "../web/tools-card.js";
import { costRows, createCostsCard, noPriceText } from "../web/costs-card.js";
import { byTag, installDom, textOf, withClass } from "./dom-stub.js";

// spec 070: the tool and cost cards of the Sessions page. All data here is made up.
const tick = () => new Promise((r) => setImmediate(r));
const stat = (o = {}) => ({ name: "Bash", kind: "command", calls: 2, failed: 0, timed: 2, approx: 0, median_ms: 81500, longest_ms: 160000, total_ms: 163000, ...o });
const tools = (o = {}) => ({ since: "2026-01-01T00:00:00Z", sessions: 4, sessions_without_hooks: 1, items: [stat()], ...o });
const cell = (usd, calls, o = {}) => ({ calls, cost: { usd, priced: calls, no_price: 0, no_price_models: [], no_usage: 0, ...o } });
const costs = (o = {}) => ({
  items: [{ model: "model-a", main: cell("0.22", 6), subagents: cell("0", 0), total: cell("0.22", 6) }],
  total: { main: cell("0.22", 6), subagents: cell("0", 0), total: cell("0.22", 6) },
  ...o,
});

// reads is a getJSON whose answers the test gives by hand.
function reads() {
  const asked = [];
  const getJSON = (path, params) => new Promise((resolve, reject) => asked.push({ path, params, resolve, reject }));
  return { asked, getJSON };
}
const body = (card) => withClass(card.el, "sp-card-body")[0];
const words = (card) => withClass(card.el, "sp-card-range")[0].textContent;
const line = (card) => withClass(card.el, "sp-card-note")[0].textContent;

test("toolRowsShowTimesAndMarkTheApproximateOnes", () => {
  const [bash, agent, grep] = toolRows([
    stat({ failed: 1 }),
    stat({ name: "Agent", timed: 0, median_ms: null, longest_ms: null, total_ms: null }),
    stat({ name: "Grep", timed: 1, approx: 1, median_ms: 1200, longest_ms: 1200, total_ms: 1200 }),
  ]).map((r) => r.map((c) => c[0]));
  assert.deepEqual(bash, ["Bash", "2", "1", "1m 22s", "2m 40s", "2m 43s"]);
  assert.deepEqual(agent.slice(3), ["—", "—", "—"], "no time for the agent tool");
  assert.deepEqual(grep.slice(3), ["≈ 1.2s", "≈ 1.2s", "≈ 1.2s"]);
  assert.equal(noHooksText(tools()), "1 of 4 sessions had no hooks, so its tool calls are not counted.");
  assert.equal(noHooksText(tools({ sessions_without_hooks: 0 })), "");
});

test("costRowsSplitEachModelAndTotalThem", () => {
  assert.deepEqual(costRows(costs()).map((r) => r.map((c) => c[0])), [
    ["model-a", "6", "$0.22", "$0.00", "$0.22"],
    ["All models", "6", "$0.22", "$0.00", "$0.22"],
  ]);
  assert.equal(noPriceText(costs()), "");
  const none = cell("0", 1, { priced: 0, no_price: 1, no_price_models: ["model-x"] });
  assert.equal(noPriceText(costs({ total: { main: none, subagents: none, total: none } })), "No price for model-x: not in the amounts.");
  assert.equal(costRows(costs({ total: { main: none, subagents: none, total: none } }))[1][4][0], "—", "an unknown cost is not $0.00");
});

test("aCardKeepsItsNumbersAndWordsUntilTheNewRangeAnswers", async () => {
  installDom();
  const { asked, getJSON } = reads();
  const card = createToolsCard(getJSON);
  assert.match(textOf(body(card)), /Loading/);
  card.load("today");
  assert.equal(asked[0].path, "tools");
  assert.ok(asked[0].params.since);
  assert.equal(card.el.attrs["aria-busy"], "true");
  asked[0].resolve(tools());
  await tick();
  assert.equal(words(card), "today");
  assert.match(textOf(body(card)), /Bash/);
  assert.match(line(card), /1 of 4 sessions had no hooks/);
  assert.equal(card.el.attrs["aria-busy"], "false");

  const table = body(card).children[0];
  card.load("today"); // a live update with the same numbers leaves the table alone
  asked[1].resolve(tools());
  await tick();
  assert.equal(body(card).children[0], table);

  card.load("7d");
  card.load("30d"); // another range is read at once, not after the old read
  assert.equal(asked.length, 4);
  assert.equal(words(card), "today", "the old numbers keep the old words");
  asked[3].resolve(tools({ sessions_without_hooks: 0, items: [] }));
  await tick();
  assert.equal(words(card), "last 30 days");
  assert.match(textOf(body(card)), /No tool calls/);
  assert.equal(line(card), "");
  asked[2].resolve(tools({ items: [stat({ name: "Stale" })] })); // the dropped read lands late
  await tick();
  assert.doesNotMatch(textOf(body(card)), /Stale/);
  assert.equal(words(card), "last 30 days");

  card.load("30d");
  card.load("30d");
  card.load("30d"); // calls for the range being read end in one more read
  assert.equal(asked.length, 5);
  asked[4].resolve(tools());
  await tick();
  assert.equal(asked.length, 6);
  assert.equal(card.el.attrs["aria-busy"], "true");
  asked[5].resolve(tools());
  await tick();
  assert.equal(asked.length, 6);
  assert.equal(card.el.attrs["aria-busy"], "false");
});

test("aFailedReadOffersARetryAndKeepsTheSameRangesNumbers", async () => {
  installDom();
  const { asked, getJSON } = reads();
  const card = createCostsCard(getJSON);
  card.load("today");
  asked[0].reject(new Error("the store could not be read"));
  await tick();
  assert.match(textOf(body(card)), /store could not be read/);
  const retry = byTag(body(card), "button")[0];
  retry.focus();
  retry.fire("click");
  assert.equal(byTag(body(card), "button")[0], retry, "the button stays while it is tried");
  asked[1].reject(new Error("still unreadable"));
  await tick();
  assert.match(textOf(body(card)), /still unreadable/);
  assert.equal(byTag(body(card), "button")[0], retry, "and when it fails again");
  assert.equal(document.activeElement, retry);
  retry.fire("click");
  asked[2].resolve(costs());
  await tick();
  assert.equal(document.activeElement, body(card), "the button goes; the focus stays in the card");
  assert.match(textOf(body(card)), /model-a/);
  assert.equal(line(card), "Subagent calls captured without an agent id count as main agent.");
  card.load("today");
  asked[3].reject(new Error("gone"));
  await tick();
  assert.match(textOf(body(card)), /model-a/, "a failed refresh keeps what is shown");
});

test("theCardsLoadAfterTheRowsAndFollowTheRange", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  installDom();
  const visibility = [];
  document.addEventListener = (name, fn) => name === "visibilitychange" && visibility.push(fn);
  const hide = (hidden) => {
    document.hidden = hidden;
    for (const fn of visibility) fn();
  };
  const { asked, getJSON } = reads();
  const page = createSessionsPage({ getJSON });
  const box = withClass(page.el, "sp-cards")[0];
  const at = page.el.children.indexOf(box);
  assert.ok(at > page.el.children.indexOf(withClass(page.el, "sp-list")[0]), "under the table");
  page.update({ items: [], loaded: false, range: "today" });
  assert.equal(asked.length, 0, "nothing is read before the rows");
  assert.equal(box.className, "sp-cards off");
  page.update({ loaded: true });
  assert.deepEqual(asked.map((a) => a.path), ["tools", "costs"]);
  assert.equal(box.className, "sp-cards");
  let answered = 0;
  const answer = async () => {
    for (const a of asked.slice(answered)) a.resolve(a.path === "tools" ? tools() : costs());
    answered = asked.length;
    await tick();
  };
  await answer();
  // the app hands over a new totals object after each session event
  const totals = (range = "today") => ({ today: { sessions: 1, calls: 5, output: { value: 1 }, range } });
  const same = totals();
  page.update(same);
  page.update(same);
  assert.equal(asked.length, 2, "the first totals, and no new ones, read nothing");

  page.update(totals()); // a hook event: the same numbers, but the tool card must follow
  t.mock.timers.tick(5000);
  page.update(totals());
  assert.equal(asked.length, 2, "not before 30 s");
  t.mock.timers.tick(24999);
  assert.equal(asked.length, 2);
  t.mock.timers.tick(1);
  assert.equal(asked.length, 4, "one trailing read");
  await answer();
  t.mock.timers.tick(60000);
  assert.equal(asked.length, 4, "no event, no read");
  page.update(totals());
  assert.equal(asked.length, 6, "an event after a quiet time reads at once");
  await answer();

  page.update(totals()); // a trailing read is now waiting
  page.update({ range: "7d" });
  assert.equal(asked.length, 8, "another range reads at once");
  await answer();
  page.update(totals("7d"));
  t.mock.timers.tick(60000);
  assert.equal(asked.length, 8, "the new range's first totals read nothing, and the old wait is gone");

  page.update(totals("7d"));
  await answer();
  page.update(totals("7d")); // a trailing read is waiting
  hide(true);
  const before = asked.length;
  t.mock.timers.tick(30000);
  assert.equal(asked.length, before, "a hidden tab reads nothing");
  await answer();
  hide(false);
  assert.equal(asked.length, before, "being seen alone reads nothing");
  page.update(totals("7d"));
  assert.equal(asked.length, before + 2, "the totals read again on return bring the cards with them");
});

test("aRowCountsPromptsCommandsAndSubagents", () => {
  const row = (list) => rowCells({ id: "s", has_calls: true, list: { prompts: 2, main_calls: 3, side_calls: 0, ...list }, tool_states: { ok: 4 } });
  assert.equal(row({ user_commands: 1, subagents: 2 }).work, "2 prompts · 1 ! command · 3 calls · 4 tool calls · 2 subagents");
  assert.equal(row({ user_commands: 3, subagents: 1 }).work, "2 prompts · 3 ! commands · 3 calls · 4 tool calls · 1 subagent");
  assert.equal(row({}).work, "2 prompts · 3 calls · 4 tool calls");
});

test("theCardsHaveOneHeight", () => {
  const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8");
  assert.match(css, /\.sp-card \{[^}]*height: 300px/);
  assert.match(css, /\.sp-card-note \{[^}]*height: 28px/);
  assert.match(css, /\.sp-card-body \{[^}]*overflow: auto/);
  assert.match(css, /\.sp-card-body table \{[^}]*table-layout: fixed/, "columns have set widths");
  for (const w of ["w-calls", "w-failed", "w-time", "w-cost"]) assert.match(css, new RegExp(`th\\.${w} \\{ width: [\\d.]+rem`));
  // nothing above the cards changes height
  assert.match(css, /\.sessions-page > \.sp-status \{[^}]*height: 26px/);
  assert.match(css, /\.sessions-page > \.sp-pager\[hidden\] \{[^}]*display: flex !important; visibility: hidden/);
});
