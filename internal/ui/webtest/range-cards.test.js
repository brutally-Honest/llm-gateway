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
  assert.equal(line(card), "", "every model has a price");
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
  assert.deepEqual(asked.map((a) => a.path), ["costs", "tools"], "cost first");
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
  assert.equal(row({ user_commands: 1, subagents: 2 }).work, "2 prompts · 1 ! command · 2 subagents");
  assert.equal(row({ user_commands: 3, subagents: 1 }).work, "2 prompts · 3 ! commands · 1 subagent");
  assert.equal(row({}).work, "2 prompts");
  assert.equal(row({}).workTitle, "3 model calls\n4 tool calls");
});

test("theCardsHaveOneHeight", () => {
  const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8");
  assert.match(css, /\n\.sp-card-body \{[^}]*min-height: 244px/, "a header, five rows and Show all");
  assert.match(css, /\.sp-costs > \.sp-card-body \{[^}]*height: 244px; overflow: auto/);
  assert.match(css, /\.sp-card-head \{[^}]*height: 24px/);
  assert.match(css, /\.sp-card-note \{[^}]*height: 20px/);
  assert.match(css, /\n\.t \{[^}]*table-layout: fixed/, "columns have set widths");
  for (const w of ["w-calls", "w-failed", "w-time", "w-cost"]) assert.match(css, new RegExp(`th\\.${w} \\{ width: [\\d.]+rem`));
  // nothing above the tables changes height
  assert.match(css, /\n\.sl-foot \{[^}]*height: var\(--ctl\)/);
  assert.match(css, /\.sl-foot > \.pager\[hidden\] \{[^}]*display: flex !important; visibility: hidden/);
});

// 073: the tools show five, then "Show all N tools"; a later read keeps them all shown.
test("theToolTableShowsFiveAndTheRestOnAClick", async () => {
  installDom();
  const { asked, getJSON } = reads();
  const card = createToolsCard(getJSON);
  const items = (n) => Array.from({ length: n }, (_, i) => stat({ name: `t${i}` }));
  card.load("today");
  asked[0].resolve(tools({ items: items(7) }));
  await tick();
  const rows = () => byTag(byTag(body(card), "tbody")[0], "tr").length;
  assert.equal(rows(), 5);
  const more = byTag(body(card), "button")[0];
  assert.equal(more.textContent, "Show all 7 tools");
  more.fire("click");
  assert.equal(rows(), 7);
  card.load("7d");
  asked[1].resolve(tools({ items: items(8) }));
  await tick();
  assert.equal(rows(), 8, "still all of them");
  assert.equal(byTag(body(card), "button").length, 0);
});

// 074: a range the gateway is still reading is asked for again; the box keeps what it shows.
test("aCardAsksAgainWhileTheGatewayIsStillReading", async (t) => {
  installDom();
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const { asked, getJSON } = reads();
  const card = createCostsCard(getJSON);
  const still = () => Object.assign(new Error("still reading"), { status: 504, code: "still_reading" });
  card.load("30d");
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
  card.load("7d");
  asked[2].reject(still());
  await tick();
  assert.match(textOf(body(card)), /model-a/, "the numbers stay");
  assert.match(words(card), /last 30 days/);
  card.load("today");
  assert.equal(asked.length, 4);
  t.mock.timers.tick(5000);
  assert.equal(asked.length, 4, "the range left behind is not asked for");
  // a real failure is an error
  asked[3].reject(Object.assign(new Error("the store did not answer in time"), { status: 504, code: "timeout" }));
  await tick();
  assert.match(textOf(body(card)), /did not answer in time|took too long/);
});
