import test from "node:test";
import assert from "node:assert/strict";
import { byTag, installDom, textOf, withClass } from "./dom-stub.js";
import { durShort } from "../web/fmt.js";
import { createTogether } from "../web/range-read.js";
import { createTimeChart, share, timeWords } from "../web/time-chart.js";

// 074 item 4: where the time inside turns went. The server's sums, one bar in three parts.
const tick = () => new Promise((resolve) => setImmediate(resolve));
const MIN = 60000;
const times = (o = {}) => ({ since: "2026-01-01T00:00:00Z", sessions: 3, turns: 40, clock_ms: 112 * MIN, model_ms: 49 * MIN, tools_ms: 24 * MIN, waiting_ms: 39 * MIN, ...o });
const none = times({ sessions: 0, turns: 0, clock_ms: 0, model_ms: 0, tools_ms: 0, waiting_ms: 0 });

function mount() {
  installDom();
  const asked = [];
  const getJSON = (path, params) => new Promise((resolve, reject) => asked.push({ path, params, resolve, reject }));
  const chart = createTimeChart({ getJSON });
  const line = (cls) => textOf(withClass(chart.el, cls)[0]).replace(/\s+/g, " ").trim();
  const bar = () => withClass(chart.el, "tc-bar")[0].children;
  const state = () => chart.el.className.replace("fact end hide-m time-chart", "").trim();
  return { chart, asked, line, bar, state };
}

test("theBarHasThreePartsWithTheirTimesAndSharesInWords", async () => {
  const { chart, asked, line, bar, state } = mount();
  assert.equal(state(), "wait", "its place is there before anything is read");
  chart.load({ range: "today", account: "" });
  assert.deepEqual([asked[0].path, Object.keys(asked[0].params)], ["time", ["since"]], "all accounts ask without one");
  asked[0].resolve(times());
  await tick();
  assert.equal(line("tc-head"), "Where the time went 1h 52m in turns");
  assert.equal(line("tc-parts"), "Model 49m Tools 24m Waiting 39m");
  assert.deepEqual(bar().map((p) => [p.className, p.styleProps["flex-grow"]]), [["tc-model", String(49 * MIN)], ["tc-tools", String(24 * MIN)], ["tc-waiting", String(39 * MIN)]]);
  assert.deepEqual(bar().map((p) => p.title), [
    "Model: 49m 00s, 44% of the time in turns\nA model call was running.",
    "Tools: 24m 00s, 21% of the time in turns\nA tool was running and no model call was.",
    "Waiting: 39m 00s, 35% of the time in turns\nThe rest of the turn: approvals, hooks and your coding agent's own work.",
  ]);
  assert.match(withClass(chart.el, "tc-head")[0].title, /^1h 52m in 40 turns that started since local midnight, in 3 sessions\. Sessions that ran side by side each count\./);
  assert.deepEqual([chart.el.attrs.role, chart.el.attrs["aria-label"]], ["img", "Where the time went. 1h 52m in turns: Model 49m, Tools 24m, Waiting 39m"]);
  assert.equal(state(), "");
});

test("aPartOfNothingHasNoBarAndAnEmptyRangeSaysSo", async () => {
  const { chart, asked, line, bar, state } = mount();
  chart.load({ range: "7d", account: "work" });
  assert.equal(asked[0].params.account, "work");
  asked[0].resolve(times({ tools_ms: 0, waiting_ms: 63 * MIN }));
  await tick();
  assert.deepEqual(bar().map((p) => p.className), ["tc-model", "tc-waiting"]);
  assert.match(line("tc-parts"), /Tools 0\.0s/, "its value is still said");
  chart.load({ range: "today", account: "work" });
  asked[1].resolve(none);
  await tick();
  assert.equal(line("tc-head"), "Where the time went no turns");
  assert.equal(line("tc-parts"), "");
  assert.deepEqual([bar().length, state()], [0, "none"]);
  assert.equal(chart.el.attrs["aria-label"], "Where the time went. no turns");
  // turns that only the hooks reported have no time
  assert.deepEqual(timeWords(times({ clock_ms: 0, model_ms: 0, tools_ms: 0, waiting_ms: 0 }), "today").parts, []);
});

// A part of the time must never look like all of it: while the gateway reads the range, the bar is
// grey and the page asks again. A live update of the same range keeps what it says.
test("aRangeStillBeingReadShowsNoNumbers", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const { chart, asked, line, bar, state } = mount();
  const still = () => Object.assign(new Error("still reading"), { status: 504, code: "still_reading" });
  chart.load({ range: "today", account: "" });
  asked[0].resolve(times());
  await tick();
  chart.load({ range: "30d", account: "" });
  assert.match(line("tc-head"), /1h 52m/, "the old numbers stay until there is an answer");
  asked[1].reject(still());
  await tick();
  assert.deepEqual([state(), bar().length, line("tc-head"), line("tc-parts")], ["wait", 0, "Where the time went reading…", ""]);
  t.mock.timers.tick(500);
  assert.equal(asked.length, 3, "asked again by itself");
  asked[2].resolve(times({ model_ms: 50 * MIN, waiting_ms: 38 * MIN }));
  await tick();
  assert.match(line("tc-parts"), /Model 50m/);
  chart.load({ range: "30d", account: "" });
  asked[3].reject(still());
  await tick();
  assert.match(line("tc-parts"), /Model 50m/, "a live update of the same range");
});

test("aFailedReadSaysSoInItsPlaceAndOffersARetry", async () => {
  const { chart, asked, line, state } = mount();
  chart.load({ range: "today", account: "" });
  asked[0].reject(Object.assign(new Error("a session could not be read"), { status: 500 }));
  await tick();
  assert.deepEqual([state(), line("tc-parts")], ["failed", "Could not load the time Try again"]);
  assert.equal(chart.el.attrs.role, "group", "a button is no part of an image");
  assert.equal(byTag(chart.el, "span").find((s) => /Could not/.test(s.textContent)).title, "a session could not be read");
  const retry = byTag(chart.el, "button")[0];
  retry.focus();
  retry.fire("click");
  asked[1].resolve(times());
  await tick();
  assert.equal(chart.el.attrs.role, "img");
  assert.equal(document.activeElement, chart.el, "the button goes; the focus stays in the chart");
  chart.load({ range: "today", account: "" });
  asked[2].reject(new Error("gone"));
  await tick();
  assert.match(line("tc-parts"), /Model 49m/, "a failed refresh keeps what is shown");
});

test("sharesAndShortTimesAreNeverMisleading", () => {
  assert.deepEqual([share(1, 1000), share(999, 1000), share(0, 1000), share(1000, 1000), share(335, 1000)], ["< 1%", "> 99%", "0%", "100%", "34%"]);
  assert.deepEqual([400, 59499, 125000, 599499, 600000, 49 * MIN, 59.6 * MIN, 112 * MIN, 312 * 60 * MIN].map(durShort), ["0.4s", "59s", "2m 05s", "9m 59s", "10m", "49m", "1h 00m", "1h 52m", "312h"]);
  assert.equal(durShort(null), "—");
});

// 074 item 6: the parts of the page change in one go.
test("thePartsOfThePageWaitForEachOther", async () => {
  const together = createTogether();
  const said = [];
  const turn = (part, later) => together.turn(part, later).then(() => said.push(part));
  turn("time");
  await tick();
  assert.deepEqual(said.splice(0), ["time"], "nothing was picked: nobody waits");
  together.start(["time", "costs", "list"]);
  turn("time", true); // still reading
  turn("list");
  await tick();
  assert.deepEqual(said, []);
  turn("costs", true);
  await tick();
  assert.deepEqual(said.splice(0).sort(), ["costs", "list", "time"], "a part that is still being read does not hold up the others");
  turn("time");
  turn("list");
  await tick();
  assert.deepEqual(said.splice(0), ["list"], "those that were still reading wait for each other");
  turn("costs");
  await tick();
  assert.deepEqual(said.splice(0), ["time", "costs"]);
  // a second pick while a part waits with the first one's answer
  together.start(["time", "costs", "list"]);
  turn("list");
  turn("time");
  together.start(["time", "costs"]);
  await tick();
  assert.deepEqual(said.splice(0), ["time"], "only what is read again finds out that its answer is old");
  turn("costs");
  await tick();
  assert.deepEqual(said, []);
  together.drop();
  await tick();
  assert.deepEqual(said.splice(0).sort(), ["costs", "list"], "the page is left");
  turn("costs");
  await tick();
  assert.deepEqual(said, ["costs"]);
});
