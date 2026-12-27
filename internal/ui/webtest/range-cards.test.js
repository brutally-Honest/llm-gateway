import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createSessionsPage, rowCells } from "../web/sessions-page.js";
import { createToolsCard, noHooksText, toolRows } from "../web/tools-card.js";
import { createToolsTab } from "../web/tools-tab.js";
import { setClients } from "../web/terms.js";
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

const times = (o = {}) => ({ since: "2026-01-01T00:00:00Z", sessions: 1, turns: 2, clock_ms: 90000, model_ms: 60000, tools_ms: 20000, waiting_ms: 10000, ...o });
const ANSWERS = { time: times, costs, tools };

// reads is a getJSON whose answers the test gives by hand.
function reads() {
  const asked = [];
  const getJSON = (path, params) => new Promise((resolve, reject) => asked.push({ path, params, resolve, reject }));
  return { asked, getJSON };
}
const body = (card) => withClass(card.el, "sp-card-body")[0];
const words = (card) => withClass(card.el, "sp-card-range")[0].textContent;
const note = (card) => withClass(card.el, "sp-card-note")[0];

test("toolRowsShowTimesAndMarkTheApproximateOnes", () => {
  const [bash, agent, grep] = toolRows([
    stat({ failed: 1 }),
    stat({ name: "Agent", timed: 0, median_ms: null, longest_ms: null, total_ms: null }),
    stat({ name: "Grep", timed: 1, approx: 1, median_ms: 1200, longest_ms: 1200, total_ms: 1200 }),
  ]).map((r) => r.map((c) => c[0]));
  assert.deepEqual(bash, ["Bash", "2", "✗ 1", "1m 22s", "2m 40s", "2m 43s"]);
  assert.deepEqual(agent.slice(3), ["—", "—", "—"], "no time for the agent tool");
  assert.deepEqual(grep.slice(3), ["≈1.2s", "≈1.2s", "≈1.2s"]);
  assert.equal(noHooksText(tools()), "1 of 4 sessions had no hooks, so its tool calls are not counted.");
  assert.equal(noHooksText(tools({ sessions_without_hooks: 0 })), "");
});

// The tool that starts a subagent is called what it does, by the client's own word; the data keeps
// the client's name for it.
test("theToolTablesUseTheClientsWordForATool", async (t) => {
  t.after(() => setClients([]));
  installDom();
  const names = (items) => toolRows(items).map((r) => [r[0][0], r[0][2]]);
  assert.deepEqual(names([stat({ name: "Agent" })]), [["Agent", "Agent"]], "with no word from a client the name stays");
  setClients([{ id: "client-b", name: "Client B" }, { id: "client-a", name: "Client A", tool_labels: { Agent: "Subagent" } }]);
  assert.deepEqual(names([stat({ name: "Agent" }), stat()]), [["Subagent", "Subagent"], ["Bash", "Bash"]]);
  const tab = createToolsTab({ load: async () => ({ has_hooks: true, items: [stat({ name: "Agent" })], agents: [] }) });
  tab.setOpen(true);
  await tick();
  await tick();
  assert.equal(byTag(tab.el, "th").at(-1).textContent, "Subagent");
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
  card.load({ range: "today" });
  assert.equal(asked[0].path, "tools");
  assert.ok(asked[0].params.since);
  assert.equal(card.el.attrs["aria-busy"], "true");
  asked[0].resolve(tools());
  await tick();
  assert.equal(words(card), "1 tool, today", "how many there are, as the box may hide some");
  assert.match(textOf(body(card)), /Bash/);
  assert.equal(note(card).textContent, "1 session without hooks");
  assert.equal(note(card).title, "1 of 4 sessions had no hooks, so its tool calls are not counted.");
  assert.equal(card.el.attrs["aria-busy"], "false");

  const table = body(card).children[0];
  card.load({ range: "today" }); // a live update with the same numbers leaves the table alone
  asked[1].resolve(tools());
  await tick();
  assert.equal(body(card).children[0], table);

  card.load({ range: "7d" });
  card.load({ range: "30d" }); // another range is read at once, not after the old read
  assert.equal(asked.length, 4);
  assert.equal(words(card), "1 tool, today", "the old numbers keep the old words");
  asked[3].resolve(tools({ sessions_without_hooks: 0, items: [] }));
  await tick();
  assert.equal(words(card), "last 30 days", "no count of nothing: the box says it");
  assert.match(textOf(body(card)), /No tool calls/);
  assert.deepEqual([note(card).textContent, note(card).title], ["", ""]);
  asked[2].resolve(tools({ items: [stat({ name: "Stale" })] })); // the dropped read lands late
  await tick();
  assert.doesNotMatch(textOf(body(card)), /Stale/);
  assert.equal(words(card), "last 30 days");

  card.load({ range: "30d" });
  card.load({ range: "30d" });
  card.load({ range: "30d" }); // calls for the range being read end in one more read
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
  card.load({ range: "today" });
  const failure = (message) => Object.assign(new Error(message), { status: 500 });
  asked[0].reject(failure("the store could not be read"));
  await tick();
  assert.match(textOf(body(card)), /store could not be read/);
  const retry = byTag(body(card), "button")[0];
  retry.focus();
  retry.fire("click");
  assert.equal(byTag(body(card), "button")[0], retry, "the button stays while it is tried");
  asked[1].reject(failure("still unreadable"));
  await tick();
  assert.match(textOf(body(card)), /still unreadable/);
  assert.equal(byTag(body(card), "button")[0], retry, "and when it fails again");
  assert.equal(document.activeElement, retry);
  retry.fire("click");
  asked[2].resolve(costs());
  await tick();
  assert.equal(document.activeElement, body(card), "the button goes; the focus stays in the card");
  assert.match(textOf(body(card)), /model-a/);
  assert.equal(byTag(body(card), "th")[3].title, "Subagent calls captured without an agent id count as main agent.");
  assert.equal(note(card).textContent, "", "every model has a price");
  card.load({ range: "today" });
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
  const order = (box) => box.children.map((c) => c.className.split(" ")[0]);
  assert.deepEqual(order(page.el).slice(0, 2), ["sl-screen", "sp-cards"], "after the list and its pager, which fill the window");
  assert.deepEqual(order(page.el.children[0]), ["title-row", "sl-totals", "sl-filters", "sp-list", "sl-foot"]);
  page.update({ items: [], loaded: false, range: "today" });
  assert.equal(asked.length, 0, "nothing is read before the rows");
  assert.equal(box.className, "sp-cards", "their places are there from the start");
  assert.match(textOf(box), /Loading cost by model… .*Loading tools…/s);
  const rows = [{ id: "a", title: "alpha", last_at: "2026-01-01T00:00:00Z" }];
  page.update({ loaded: true, items: rows, total: 1 });
  assert.deepEqual(asked.map((a) => a.path), ["time", "costs", "tools"], "the chart, then cost");
  let answered = 0;
  const answer = async () => {
    for (const a of asked.slice(answered)) a.resolve(ANSWERS[a.path]());
    answered = asked.length;
    await tick();
  };
  await answer();
  // the app hands over a new totals object after each session event
  const totals = (range = "today") => ({ today: { sessions: 1, calls: 5, output: { value: 1 }, range } });
  const same = totals();
  page.update(same);
  page.update(same);
  assert.equal(asked.length, 3, "the first totals, and no new ones, read nothing");

  page.update(totals()); // a hook event: the same numbers, but the tool card must follow
  t.mock.timers.tick(5000);
  page.update(totals());
  assert.equal(asked.length, 3, "not before 30 s");
  t.mock.timers.tick(24999);
  assert.equal(asked.length, 3);
  t.mock.timers.tick(1);
  assert.equal(asked.length, 6, "one trailing read");
  await answer();
  t.mock.timers.tick(60000);
  assert.equal(asked.length, 6, "no event, no read");
  page.update(totals());
  assert.equal(asked.length, 9, "an event after a quiet time reads at once");
  await answer();

  page.update(totals()); // a trailing read is now waiting
  page.update({ range: "7d" });
  assert.equal(asked.length, 12, "another range reads at once");
  await answer();
  page.update(totals("7d"));
  t.mock.timers.tick(60000);
  assert.equal(asked.length, 12, "the new range's first totals read nothing, and the old wait is gone");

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
  assert.equal(asked.length, before + 3, "the totals read again on return bring the chart and the cards with them");
});

test("aRowCountsPromptsCommandsAndSubagents", () => {
  const row = (list) => rowCells({ id: "s", has_calls: true, list: { prompts: 2, main_calls: 3, side_calls: 0, ...list }, tool_states: { ok: 4 } });
  assert.equal(row({ user_commands: 1, subagents: 2 }).work, "2 prompts · 1 ! command · 2 subagents");
  assert.equal(row({ user_commands: 3, subagents: 1 }).work, "2 prompts · 3 ! commands · 1 subagent");
  assert.equal(row({}).work, "2 prompts");
  assert.equal(row({}).workTitle, "3 model calls\n4 tool calls");
});

// 074: the two are boxes of one height, whatever they hold: beside the list in a wide window, one
// over the other, and under its pager in others.
test("theCardsHaveOneHeight", () => {
  const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8");
  assert.match(css, /\n\.sp-card-body \{ height: calc\(34px \+ 4 \* var\(--row\)\); overflow: auto;[^}]*border: 1px solid var\(--border\)/, "a header and four rows, with their border");
  assert.doesNotMatch(css, /\.sp-(costs|tools) > \.sp-card-body( \{|,)[^}]*(?<!-)height/, "neither has a height of its own");
  assert.match(css, /\n\.sp-card-body > \.state \{ height: 100%/, "loading, empty or failed");
  assert.match(css, /\.sp-card-head \{[^}]*height: var\(--ctl\)/, "as high as the filters it stands beside");
  assert.match(css, /\.sp-card-note \{ flex: none/, "what is left out is never cut");
  const half = css.slice(css.indexOf("@media (min-width: 960px) and (max-width: 1279px) {\n.sp-cards"), css.indexOf(".card-t td.bad {"));
  assert.match(half, /\n\.sp-costs \.card-t td\.name \{ white-space: normal; overflow-wrap: anywhere; line-height: 16px; \}/, "nor is a model's name in two half-width tables");
  assert.match(css, /\n\.sp-cards \{ display: grid; grid-template-columns: repeat\(2, minmax\(0, 1fr\)\)/);
  assert.match(css, /@media \(max-width: 959px\) \{\n\.sp-cards \{ grid-template-columns: minmax\(0, 1fr\); \}\n\}/, "one above the other");
  const wide = css.match(/@media \(min-width: 1400px\) \{\n([\s\S]*?)\n\}\n/)[1];
  assert.match(wide, /\.sp-cards \{ grid-area: 3 \/ 2 \/ 5 \/ 3; display: flex; flex-direction: column; gap: var\(--s3\); contain: size; \}/, "from the filters' line to the list's lower edge");
  assert.match(wide, /\n\.sp-card \{ flex: 1 1 0; min-height: 0; \}\n\.sp-card-body \{ flex: 1 1 0; height: auto; min-height: 0; \}/, "half of it each");
  assert.match(css, /\n\.t \{[^}]*table-layout: fixed/, "columns have set widths");
  for (const w of ["w-calls", "w-failed", "w-time", "w-cost", "w-total"]) assert.match(css, new RegExp(`th\\.${w} \\{ width: [\\d.]+rem`));
  // nothing above the tables changes height
  assert.match(css, /\n\.sl-foot \{[^}]*height: var\(--ctl\)/);
  assert.match(css, /\.sl-foot > \.pager\[hidden\] \{[^}]*display: flex !important; visibility: hidden/);
});

// 074: every row is in the box, which scrolls; nothing is behind a click. A live update leaves the
// place in it, another range starts at its first row.
test("theToolTableHoldsEveryRowAndKeepsItsPlace", async () => {
  installDom();
  const { asked, getJSON } = reads();
  const card = createToolsCard(getJSON);
  const items = (n) => Array.from({ length: n }, (_, i) => stat({ name: `t${i}` }));
  card.load({ range: "today" });
  asked[0].resolve(tools({ items: items(7) }));
  await tick();
  const rows = () => byTag(byTag(body(card), "tbody")[0], "tr").length;
  assert.equal(rows(), 7);
  assert.equal(words(card), "7 tools, today");
  assert.equal(byTag(body(card), "button").length, 0);
  body(card).scrollTop = 90;
  card.load({ range: "today" });
  asked[1].resolve(tools({ items: items(8) }));
  await tick();
  assert.equal(rows(), 8);
  assert.equal(body(card).scrollTop, 90);
  card.load({ range: "7d" });
  asked[2].resolve(tools({ items: items(9) }));
  await tick();
  assert.equal(rows(), 9);
  assert.equal(body(card).scrollTop, 0);
});

// 074: what a narrow table's columns leave out is in the row's hover, is read out with its name, and
// stands in the heading's line while the arrow keys are on the row.
test("aRowSaysWhatItsColumnsLeaveOut", async () => {
  installDom();
  const { asked, getJSON } = reads();
  const card = createCostsCard(getJSON);
  card.load({ range: "today" });
  asked[0].resolve(costs());
  await tick();
  const rows = () => byTag(body(card), "tr").slice(1).filter((r) => r.className !== "fill");
  assert.deepEqual(rows().map((r) => r.title), ["model-a\n6 calls · main agent $0.22", "All models\n6 calls · main agent $0.22"]);
  assert.equal(withClass(rows()[0], "more")[0].textContent, "6 calls · main agent $0.22");
  assert.deepEqual(byTag(body(card), "th").filter((h) => /roomy/.test(h.className)).map((h) => h.textContent), ["Calls", "Main agent"]);
  const press = (key) => body(card).fire("keydown", { key, stopPropagation() {}, preventDefault() {} });
  body(card).focus();
  press("ArrowDown");
  assert.equal(document.activeElement, rows()[0]);
  assert.equal(words(card), "6 calls · main agent $0.22");
  press("ArrowDown");
  press("ArrowDown");
  assert.equal(document.activeElement, rows()[1], "the closing row is the last");
  card.load({ range: "today" });
  asked[1].resolve(costs({ total: { main: cell("0.30", 7), subagents: cell("0", 0), total: cell("0.30", 7) } }));
  await tick();
  assert.equal(document.activeElement, rows()[1], "a live update keeps the row");
  assert.equal(words(card), "7 calls · main agent $0.30");
  body(card).fire("focusout", {});
  assert.equal(words(card), "1 model, today, API-equivalent");

  const [bash, agent] = toolRows([stat({ timed: 1, approx: 1 }), stat({ name: "Agent", timed: 0, median_ms: null, longest_ms: null, total_ms: null })]);
  assert.equal(bash[0][3], "typical ≈1m 22s · longest ≈2m 40s");
  assert.equal(agent[0][3], "run time not known");
  assert.deepEqual([bash, agent].map((r) => r.map((c) => /roomy/.test(c[1]))), Array(2).fill([false, false, false, true, true, false]));
  // hidden from the eye alone, and only there: with all its columns the table says it once
  const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8");
  assert.match(css, /\n\.card-t \.more \{ display: none; \}/);
  assert.match(css.match(/@media \(min-width: 1400px\) \{\n([\s\S]*?)\n\}\n/)[1], /\n\.card-t \.roomy \{ display: none; \}[\s\S]*\n\.card-t \.more \{ display: block; position: absolute;/);
});

// 074: "All models" stands at the box's lower edge with one model or many: an empty row over it takes
// what is left, so no model's row is stretched. Rows get their second line when all have room for it.
test("theClosingRowStaysAtTheEndAndTheRowsUseTheRoom", async () => {
  installDom();
  const { asked, getJSON } = reads();
  const card = createCostsCard(getJSON);
  const models = (n) => costs({ items: Array.from({ length: n }, (_, i) => ({ model: `m${i}`, main: cell("1", 1), subagents: cell("0", 0), total: cell("1", 1) })) });
  const two = () => body(card).classes.has("two-line");
  const show = async (n, height) => {
    body(card).clientHeight = height;
    card.load({ range: "today" });
    asked.at(-1).resolve(models(n));
    await tick();
  };
  await show(2, 248);
  const rows = byTag(byTag(body(card), "tbody")[0], "tr");
  assert.deepEqual(rows.map((r) => r.className), ["", "", "fill"]);
  assert.equal(rows[2].attrs["aria-hidden"], "true");
  assert.equal(textOf(rows[2]).trim(), "");
  assert.equal(rows[2].children.length, 1, "one cell: more would add columns that the narrow table has not");
  assert.ok(two(), "2 rows of 56 px between the header and the closing row");
  await show(4, 248);
  assert.ok(!two(), "4 of them do not fit in 180 px");
  await show(3, 32 + 36 + 3 * 56);
  assert.ok(two(), "3 fit exactly");
  await show(5, 32 + 36 + 5 * 56 - 1);
  assert.ok(!two(), "one pixel short");
  const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8");
  assert.match(css, /\n\.sp-costs \.card-t \{ height: 100%; \}\n\.card-t tr\.fill > td \{ height: auto;/);
  for (const px of [/\.t thead th \{[^}]*height: 32px/, /--row: 36px/, /--row-two: 56px/]) assert.match(css, px, "the heights that tools-card.js reckons with");
});

// 074: with the focus in a box the arrow keys go through its rows; the page's own arrow keys, which
// move through the sessions, do not get them.
test("theArrowKeysMoveInTheBoxAndNotInTheList", () => {
  installDom();
  const card = createToolsCard(() => new Promise(() => {}));
  assert.equal(body(card).tabIndex, 0);
  const stopped = (key) => {
    let on = false;
    body(card).fire("keydown", { key, stopPropagation: () => (on = true) });
    return on;
  };
  assert.deepEqual(["ArrowDown", "ArrowUp", "?", "Enter"].map(stopped), [true, true, false, false]);
});

test("theNotesOfTheCostsAreInTheHeadingsLine", async () => {
  installDom();
  const { asked, getJSON } = reads();
  const card = createCostsCard(getJSON);
  card.load({ range: "7d" });
  const none = cell("0", 2, { priced: 0, no_price: 2, no_price_models: ["model-x", "model-y"] });
  asked[0].resolve(costs({ total: { main: none, subagents: none, total: none } }));
  await tick();
  assert.match(words(card), /^1 model, last 7 days, API-equivalent/);
  assert.equal(note(card).textContent, "no price for 2 models");
  assert.equal(note(card).title, "No price for model-x, model-y: not in the amounts.");
});

// 074: the tables stand at the top, so they are not left loading beside an error of the list, nor
// empty beside the first session.
test("theCardsAreReadBesideAFailedListAndWithTheFirstSession", async () => {
  installDom();
  const { asked, getJSON } = reads();
  const failed = createSessionsPage({ getJSON });
  failed.update({ items: [], loaded: false, range: "today" });
  failed.update({ error: "too slow", errorStatus: 504 });
  assert.deepEqual(asked.map((a) => a.path), ["time", "costs", "tools"]);
  asked.length = 0;
  const page = createSessionsPage({ getJSON });
  page.update({ items: [], loaded: true, total: 0, range: "today" });
  assert.equal(page.el.className, "sessions-page first");
  assert.equal(asked.length, 3);
  for (const a of asked) a.resolve(ANSWERS[a.path]({ items: [] }));
  await tick();
  page.update({ items: [{ id: "a", title: "alpha", last_at: "2026-01-01T00:00:00Z" }], total: 1 });
  assert.equal(page.el.className, "sessions-page");
  assert.equal(asked.length, 6, "read again at once");
});

// 074: a range the gateway is still reading is asked for again; the box keeps what it shows.
test("aCardAsksAgainWhileTheGatewayIsStillReading", async (t) => {
  installDom();
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const { asked, getJSON } = reads();
  const card = createCostsCard(getJSON);
  const still = () => Object.assign(new Error("still reading"), { status: 504, code: "still_reading" });
  card.load({ range: "30d" });
  asked[0].reject(still());
  await tick();
  assert.match(textOf(body(card)), /Loading/, "no error");
  assert.equal(card.el.attrs["aria-busy"], "true");
  t.mock.timers.tick(500);
  assert.equal(asked.length, 2, "asked again by itself");
  asked[1].resolve(costs());
  await tick();
  assert.match(textOf(body(card)), /model-a/);
  assert.equal(card.el.attrs["aria-busy"], "false");
  // another range picked while the first is still being read: only that one is asked for
  card.load({ range: "7d" });
  asked[2].reject(still());
  await tick();
  assert.match(textOf(body(card)), /model-a/, "the numbers stay");
  assert.match(words(card), /last 30 days/);
  card.load({ range: "today" });
  assert.equal(asked.length, 4);
  t.mock.timers.tick(5000);
  assert.equal(asked.length, 4, "the range left behind is not asked for");
  // a real failure is an error
  asked[3].reject(Object.assign(new Error("the store did not answer in time"), { status: 504, code: "timeout" }));
  await tick();
  assert.match(textOf(body(card)), /did not answer in time|took too long/);
});
