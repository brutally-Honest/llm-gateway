import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { installDom } from "./dom-stub.js";

// 073 AC8, AC9: one module writes every time, token count, duration, count and size, one module
// writes money, and one file holds the words.
installDom();
const F = await import("../web/fmt.js");
const T = await import("../web/terms.js");
const web = new URL("../web/", import.meta.url);
const files = readdirSync(web).filter((n) => n.endsWith(".js"));
const source = (f) => readFileSync(new URL(f, web), "utf8").replace(/^\s*\/\/.*$/gm, "");

const now = new Date(2026, 11, 26, 9, 30, 0);
const at = (...d) => new Date(...d).toISOString();

test("aTimeSaysTheHourTodayTheDayThisYearAndTheYearBeforeThat", () => {
  assert.equal(F.when(at(2026, 11, 26, 4, 39, 12), now), "04:39");
  assert.equal(F.when(at(2026, 11, 26, 0, 0, 0), now), "00:00", "24-hour, from the first minute of the day");
  assert.equal(F.when(at(2026, 11, 25, 18, 20), now), "25 Dec 18:20");
  assert.equal(F.when(at(2026, 0, 3, 7, 5), now), "3 Jan 07:05");
  assert.equal(F.when(at(2025, 11, 25, 18, 20), now), "25 Dec 2025");
  assert.equal(F.exact(at(2026, 11, 26, 4, 39, 12)), "26 Dec 2026, 04:39:12", "seconds only here");
  for (const v of ["", null, undefined, "nonsense"]) {
    assert.equal(F.when(v, now), "—");
    assert.equal(F.exact(v), "");
  }
  const t = F.timeNode(at(2026, 11, 25, 18, 20, 7), "x", now);
  assert.deepEqual([t.tagName, t.className, t.textContent, t.title], ["time", "x", "25 Dec 18:20", "25 Dec 2026, 18:20:07"]);
});

test("aSpanSaysItsDayOnce", () => {
  const s = (a, b) => F.span(at(...a), at(...b), now);
  assert.equal(s([2026, 11, 26, 4, 38], [2026, 11, 26, 5, 2]), "04:38 to 05:02");
  assert.equal(s([2026, 11, 26, 4, 38, 1], [2026, 11, 26, 4, 38, 50]), "04:38");
  assert.equal(s([2026, 11, 25, 4, 38], [2026, 11, 25, 5, 2]), "25 Dec 04:38 to 05:02");
  assert.equal(s([2026, 11, 25, 23, 50], [2026, 11, 26, 0, 10]), "25 Dec 23:50 to 00:10");
  assert.equal(s([2026, 11, 24, 23, 50], [2026, 11, 25, 0, 10]), "24 Dec 23:50 to 25 Dec 00:10");
  assert.equal(s([2025, 11, 25, 4, 38], [2025, 11, 25, 5, 2]), "25 Dec 2025");
  assert.equal(s([2025, 11, 31, 23, 0], [2026, 0, 1, 1, 0]), "31 Dec 2025 to 1 Jan 01:00");
  assert.equal(F.span("", at(2026, 11, 26, 5, 2), now), "05:02", "a start nobody knows");
});

test("tokensDurationsCountsAndSizesHaveOneFormAndAnUnknownIsNeverAZero", () => {
  assert.deepEqual([0, 999, 1000, 7308, 9949, 9950, 94487, 999499, 999500, 15074885, 2100000000].map(F.tokens), ["0", "999", "1.0k", "7.3k", "9.9k", "10k", "94k", "999k", "1.0M", "15.1M", "2.1B"]);
  assert.deepEqual([400, 9940, 9960, 25000, 59600, 250000, 3780000].map(F.dur), ["0.4s", "9.9s", "10s", "25s", "1m 00s", "4m 10s", "1h 03m"]);
  assert.equal(F.num(7308), "7,308");
  assert.equal(F.plural(1200, "call"), "1,200 calls");
  assert.deepEqual([0, 1023, 1536, 1.2 * 1024 ** 3, 5 * 1024 ** 4].map(F.bytes), ["0 B", "1023 B", "1.5 KB", "1.2 GB", "5.0 TB"]);
  for (const f of [F.tokens, F.dur, F.num, F.bytes, F.signed]) assert.deepEqual([f(null), f(undefined)], ["—", "—"], f.name);
  assert.equal(F.bytes(-1), "—");
});

test("noOtherModuleFormatsATimeOrANumber", () => {
  const own = /toLocale\w*\(|\bIntl\.|\.getHours\(|\.getMinutes\(|\.toFixed\(/;
  assert.ok(files.length > 30, "every module is read");
  // side-card.js writes a bar's height, which is no text
  for (const f of files.filter((n) => !["fmt.js", "cost.js"].includes(n))) assert.doesNotMatch(source(f).replace(/`scaleY\(.*\)`/g, ""), own, f);
  assert.match(source("fmt.js"), own, "the check sees what it looks for");
});

test("noPageUsesAWordTheDesignReplaced", () => {
  // the words of design.md section 3. Names in code, addresses and API fields keep the old ones;
  // text on screen is a string with a space or a capital in it
  const old = /\b(hooks only|hooks-only|ungrouped|unassigned|harness|exchanges?|sub-agents?|preview or raw)\b/i;
  const seen = [];
  for (const f of files) {
    for (const m of source(f).matchAll(/"([^"\n]*)"|`([^`]*)`/g)) {
      const text = (m[1] ?? m[2]).replace(/\$\{[^}]*\}/g, "");
      if (/^\.?[#/]|^[a-z][\w./?=-]*$|^[a-z-]+( [a-z-]+)*$/.test(text) && !/hooks only/.test(text)) continue; // an address, a name or class names
      if (old.test(text)) seen.push(`${f}: ${text}`);
    }
  }
  assert.deepEqual(seen, []);
});

test("theServersOwnWordsForASessionAndAClientBecomeThePages", () => {
  assert.equal(T.shownTitle("Hooks only · ~/notes"), "No model calls · ~/notes");
  assert.equal(T.shownTitle("Hooks only"), "No model calls");
  assert.equal(T.shownTitle("Hooks only · my-agent", "my-agent"), "No model calls · My Agent", "a client by its name");
  assert.equal(T.shownTitle("Ask my-agent", "my-agent"), "Ask my-agent");
  assert.equal(T.shownTitle("Hooks only fire once"), "Hooks only fire once", "a prompt keeps its words");
  assert.equal(T.shownTitle(null), "");
  assert.deepEqual(["some-client", "unknown", ""].map(T.clientName), ["Some Client", "Unknown", ""]);
});

test("everyNeedsALookKindOfTheServerHasItsWords", () => {
  const go = readFileSync(new URL("../../timeline/view.go", import.meta.url), "utf8");
  const kinds = [...go.matchAll(/^\tLook\w+\s*= "([a-z_]+)"/gm)].map((m) => m[1]);
  assert.ok(kinds.length >= 8, kinds.join());
  assert.deepEqual(Object.keys(T.LOOK).sort(), kinds.sort());
  for (const [k, w] of Object.entries(T.LOOK)) assert.ok(w.one && w.many && ["bad", "secret", "warn"].includes(w.chip), k);
});

test("theHelpPageNamesOnlyTermsThatExistAndLeavesNoneOfItsWordsOut", () => {
  const keys = T.HELP.flatMap((s) => s.terms || []);
  assert.equal(new Set(keys).size, keys.length);
  for (const k of keys) assert.ok(T.TERMS[k], k);
  assert.deepEqual(T.HELP.map((s) => s.title), ["How it works", "Words", "Marks and colors", "Cost and tokens", "Where the time went", "What is not here", "Keyboard", "Commands"]);
});

// the server's fixed phrases are said in the page's words; the same letters in a name, a path or an
// error message are the user's and stay as they are
test("onlyTheServersOwnPhrasesAreReworded", async () => {
  const { worded } = await import("../web/terms.js");
  for (const [from, to] of [
    ["sub-agent", "subagent"], ["sub-agent a1b2", "subagent a1b2"], ["Turn 2 · sub-agent", "Turn 2 · subagent"], ["first call of the sub-agent: its instructions and task", "first call of the subagent: its instructions and task"],
    ["Turn 4 has no model calls captured", "Turn 4 has no model calls"], ["Turn 4 has no model calls captured. Turn 6 has no model calls captured.", "Turn 4 has no model calls. Turn 6 has no model calls."],
    ["1 file changed · 2 effects not pinned to one call", "1 file changed · 2 effects not tied to one call"], ["2 files can't be pinned to one tool call", "2 files can't be tied to one tool call"],
    ["No main-thread model calls were captured.", "The main agent has no model calls."], ["No main-thread model calls were captured. Turn 1 has no model calls captured.", "The main agent has no model calls. Turn 1 has no model calls."],
    ["Bash make ran with no captured call asking for it", "Bash make ran, but no recorded model call asked for it"],
    ["Only side calls were captured: no prompt, so no turns.", "Only side calls were recorded: no prompt, so no turns."], ["Nothing was captured for this session yet.", "Nothing was recorded for this session yet."],
  ]) assert.equal(worded(from), to);
  for (const own of ["Edit failed on docs/sub-agent.md", "sub-agent-reviewer", "Main thread", "the test says: no model calls captured here"]) assert.equal(worded(own), own);
});

// A name the client gave is never reworded, not even one that starts with the server's own word.
test("aSubagentsOwnNameStaysAsItIs", async () => {
  const { agentName, ownTraffic, subagentNamed } = await import("../web/terms.js");
  assert.equal(agentName("Sub-agent docs cleanup"), "Sub-agent docs cleanup");
  assert.equal(agentName("sub-agent"), "subagent", "the server's word for one without a name");
  assert.equal(subagentNamed("sub-agent docs"), "subagent sub-agent docs");
  assert.equal(subagentNamed("sub-agent", "Subagent"), "Subagent");
  assert.equal(subagentNamed("Subagent 3f2a"), "subagent 3f2a", "the word is said once");
  assert.equal(ownTraffic("⚙ harness · some-client"), "⚙ Some Client's own traffic");
  assert.equal(ownTraffic("⚙ harness"), "⚙ the agent's own traffic");
  assert.equal(ownTraffic("○ outside any tool call"), "○ outside any tool call");
});

// Many subagents: the Context tab shows the first ten parts, then the rest on a click.
test("aLongListOfSubagentsPartsShowsTenAndThenAll", async () => {
  const { all, byTag, textOf } = await import("./dom-stub.js");
  const { createSideCard } = await import("../web/side-card.js");
  const card = createSideCard({});
  const subs = Array.from({ length: 12 }, (_, i) => ({ label: `Sub-agent job ${i + 1}`, rows: [{ n: i, exchange_id: `e${i}`, turn: 1, ctx: 10, delta: null }] }));
  const view = { files: { changed: [], read: [], searches: [] }, commands: { items: [] }, sites: { items: [] }, context: { coverage: "c", now: 1, first: 1, growth: 0, peak: 1, main: [], subs } };
  card.update(view);
  card.select("context");
  const heads = () => byTag(card.el, "h3").map((h) => textOf(h)).filter((t) => /its own context/.test(t));
  assert.equal(heads().length, 10);
  assert.equal(heads()[0], "Subagent job 1 · its own context");
  all(card.el).find((e) => textOf(e) === "Show all 12 subagents" && e.tagName === "button").fire("click");
  assert.equal(heads().length, 12);
  card.update({ ...view, context: { ...view.context, now: 2 } });
  assert.equal(heads().length, 12, "a live update does not fold them again");
});

// The server's sentences are read from its source, so one that still has a replaced word and no
// other wording here fails (073 AC9). What the page shows in its own words, or not at all, is
// listed.
test("everySentenceOfTheServerWithAReplacedWordIsReworded", async () => {
  const { worded } = await import("../web/terms.js");
  const dir = new URL("../../timeline/", import.meta.url);
  const old = /\b(sub-agents?|main-thread|main thread|thread|harness|captured|pinned|ungrouped|unassigned|exchanges?|hooks only)\b/i;
  const shownOtherwise = [
    "harness", // an effect's mark: labelBadge says "the agent's own traffic"
    "Hooks only", // the start of a title: shownTitle
    "group of effects not pinned to one tool call", "groups of effects not pinned to one tool call", // the kinds' words: lookChips has its own
  ];
  const left = [];
  let seen = 0;
  for (const f of readdirSync(dir).filter((n) => /^view.*\.go$/.test(n) && !n.endsWith("_test.go"))) {
    for (const line of readFileSync(new URL(f, dir), "utf8").split("\n")) {
      if (/^\s*\/\/|Errorf|json:"|Kind = "|= "[a-z_]+" +\/\//.test(line)) continue;
      for (const [, text] of line.matchAll(/"((?:[^"\\]|\\.)*)"/g)) {
        if (!old.test(text) || /^[#/]/.test(text) || /^[a-z]+_[a-z_]+$/.test(text) || shownOtherwise.includes(text)) continue;
        seen++;
        // a part the server puts after a number or a name is reworded in that place
        const whole = [text, `Turn 1${text}`, `2 effects${text}`, `2 files${text}`, `Bash${text}`];
        if (whole.every((t) => old.test(worded(t)))) left.push(`${f}: ${text}`);
      }
    }
  }
  assert.ok(seen > 8, `the server's sentences are found (${seen})`);
  assert.deepEqual(left, []);
});

// Every token count on screen is short, with the whole number on hover (073 AC8): the Context
// tab's rows and head, and one call's own counts.
test("theContextTabWritesTokensShortWithTheWholeNumberOnHover", async () => {
  const { all, textOf } = await import("./dom-stub.js");
  const { createSideCard } = await import("../web/side-card.js");
  const card = createSideCard({});
  card.update({
    files: { changed: [], read: [], searches: [] }, commands: { items: [] }, sites: { items: [] },
    context: { coverage: "c", now: 7308, first: 4200, growth: 3108, peak: 7308, subs: [], main: [{ n: 1, exchange_id: "a", turn: 1, ctx: 4200, delta: null }, { n: 2, exchange_id: "b", turn: 1, ctx: 7308, delta: 3108 }] },
  });
  card.select("context");
  const words = textOf(card.el);
  for (const short of [/7\.3k/, /\+3\.1k/, /4\.2k/]) assert.match(words, short);
  assert.doesNotMatch(words, /7,308|3,108|4,200/);
  const hovers = all(card.el).map((e) => e.title || "").join("\n");
  for (const whole of ["7,308 tokens", "+3,108 tokens", "4,200 tokens"]) assert.ok(hovers.includes(whole), whole);
});
