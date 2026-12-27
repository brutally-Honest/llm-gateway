import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { all, installDom, textOf, withClass } from "./dom-stub.js";

// Spec 070 on the session page: the Main agent | Subagents switch, the subagents' groups, `!`
// commands and the Tools tab. The view is samples/view-additions.json: made-up data.

installDom();
const { createSessionPage, mergeView } = await import("../web/session-page.js");
const { agentTree } = await import("../web/agents-view.js");

const samples = new URL("../../../specs/070-agents-files-tools/samples/", import.meta.url);
const sample = (name) => JSON.parse(readFileSync(new URL(name, samples), "utf8"));

function view() {
  const add = sample("view-additions.json");
  return {
    version: "v1",
    overview: { title: "Routes", status: { glyph: "■", word: "ended" }, client: "c", key: "k", models: ["m1"], time: { clock_ms: 600000, model_ms: 1, tool_ms: 1, wait_ms: 0, between_ms: 0 }, context: { last: 1 }, needs_look: [], tokens: {}, ...add.overview },
    side_calls: [],
    agents: add.agents,
    turns: add.turns,
    between: [],
    files: { coverage: "", changed: [], read: [], searches: [] },
    commands: { coverage: "", items: [], empty: "No command ran.", ...add.commands },
    sites: { coverage: "", items: [] },
    context: { coverage: "", now: 1, first: 1, growth: 0, peak: 1, main: [], subs: [] },
  };
}
const plain = () => {
  const v = view();
  delete v.agents;
  delete v.overview.split;
  return v;
};

function mount(v = view(), extra = {}) {
  const page = createSessionPage({ callHref: (id) => `#/sessions/s1/call/${id}`, ...extra });
  globalThis.document.getElementById = (id) => all(page.el).find((e) => e.id === id) || null;
  // out of the document, so the sample's running turn starts no one-second clock
  page.el.isConnected = false;
  page.setView(v);
  return page;
}
const byId = (page, id) => all(page.el).find((e) => e.id === id);
const headSwitch = (page) => withClass(withClass(page.el, "colhead")[0], "agent-switch")[0];
const fact = (page, cls) => withClass(withClass(page.el, "strip").at(-1), cls)[0];
const said = (node) => textOf(node).replace(/\s+/g, " ").trim();
const press = (box, i) => box.children[i].fire("click");
const story = (page) => withClass(page.el, "story")[0];
const rail = (page) => withClass(page.el, "toc-item");
const settle = () => new Promise((r) => setTimeout(r, 0));

test("aSessionWithNoSubagentsHasNoSwitch", () => {
  const page = mount(plain());
  assert.equal(headSwitch(page).hidden, true);
  assert.equal(withClass(page.el, "colhead")[0].className, "colhead", "the head keeps its title");
  assert.equal(withClass(page.el, "agents").length, 0);
  assert.equal(fact(page, "subagents"), undefined, "no subagents, no fact");
});

test("theCountReadsTruePromptsAndCommands", () => {
  const page = mount();
  assert.equal(said(fact(page, "prompts")), "3 prompts · 2 ! commands");
  assert.equal(withClass(withClass(page.el, "colhead")[0], "sub")[0].textContent, "newest first");
});

test("theSwitchChangesTheListAndTheStory", () => {
  const page = mount();
  const sw = headSwitch(page);
  assert.equal(sw.hidden, false);
  assert.equal(sw.children[1].textContent, "Subagents 3");
  assert.equal(rail(page).length, 5);
  press(sw, 1);
  assert.equal(story(page).className, "story on-agents");
  assert.equal(sw.children[1].attrs["aria-pressed"], "true");
  assert.deepEqual(rail(page).map((b) => withClass(b, "p")[0].textContent), ["Map the API routes", "Check the docs", "Run the slow tests"]);
  assert.deepEqual(rail(page).map((b) => withClass(b, "by").map((n) => n.textContent)), [[], ["Started by Map the API routes"], []], "a quiet second line says who started it");
  assert.deepEqual(rail(page).map((b) => b.className), ["toc-item", "toc-item two", "toc-item"], "with the height of two lines");
  assert.deepEqual(rail(page).map((b) => b.styleProps["--depth"]), [undefined, undefined, undefined], "nothing is indented");
  press(sw, 0);
  assert.equal(story(page).className, "story");
  assert.equal(rail(page).length, 5);
});

test("anAgentCallIsOneLineThatOpensItsGroup", () => {
  const page = mount();
  const line = byId(page, "tool-t1");
  const said = textOf(line).replace(/\s+/g, " ");
  const model = view().agents[0].models[0];
  assert.match(said, /Agent .*Map the API routes .* · 3 calls · 2m 30s · \$0\.03/);
  assert.ok(model && said.includes(`${model} · 3 calls`), `the line names the model: ${said}`);
  withClass(line, "agent-link")[0].fire("click");
  assert.equal(story(page).className, "story on-agents");
  assert.equal(byId(page, "agent-body-a1f0c2d3").hidden, false, "its group is open");
  assert.equal(byId(page, "agent-body-a7b1d5e6").hidden, true, "the others stay folded");
});

test("aReportIsAStepLineLinkingItsAgent", () => {
  const page = mount();
  const read = withClass(byId(page, "turn-1"), "read")[0];
  assert.equal(textOf(read).trim(), "Read the report from Map the API routes");
  withClass(read, "agent-link")[0].fire("click");
  assert.equal(byId(page, "agent-body-a1f0c2d3").hidden, false);
});

test("aGroupHasItsRunsBarsAndAWayBack", () => {
  const v = view();
  v.agents[2].guessed = true;
  const page = mount(v);
  press(headSwitch(page), 1);
  const group = byId(page, "agent-a1f0c2d3");
  withClass(group, "fold")[0].fire("click");
  const runs = withClass(group, "run");
  assert.equal(runs.length, 2);
  assert.match(textOf(runs[1]), /Run 2: a message to it · turn 2/);
  assert.match(textOf(runs[0]), /List every route\..*There are 14 routes\./s);
  const bars = withClass(group, "bar-run");
  assert.deepEqual(bars.map((b) => [b.styleProps["--at"], b.styleProps["--len"]]), [["60000", "120000"], ["330000", "30000"]]);
  assert.equal(withClass(page.el, "agents")[0].styleProps["--all"], "600000");
  // one that another subagent started links to that one's card instead of the turn
  const child = byId(page, "agent-a4c9e8b7");
  assert.equal(child.styleProps["--depth"], undefined);
  assert.doesNotMatch(textOf(child), /nested|Started in turn/);
  withClass(child, "linkish").find((b) => b.textContent === "Started by Map the API routes").fire("click");
  assert.equal(globalThis.document.activeElement, withClass(group, "fold")[0], "the focus is on that card");
  withClass(byId(page, "agent-a7b1d5e6"), "fold")[0].fire("click");
  assert.match(textOf(byId(page, "agent-a7b1d5e6")), /guessed .*did not name their agent/s);
  withClass(group, "linkish").find((b) => b.textContent === "Started in turn 1").fire("click");
  assert.equal(story(page).className, "story", "back on the main agent's side");
});

test("aRowInAnAgentsRunIsShownThere", () => {
  const page = mount();
  assert.equal(page.place("tool-t4"), true, "found before the Agents side was ever opened");
  assert.equal(story(page).className, "story on-agents");
  assert.equal(byId(page, "agent-body-a7b1d5e6").hidden, false);
  assert.equal(page.place("turn-2"), true);
  assert.equal(story(page).className, "story");
});

test("aLiveUpdateKeepsTheSideTheFoldsAndTheFocus", () => {
  const page = mount();
  press(headSwitch(page), 1);
  const toggle = withClass(byId(page, "agent-a1f0c2d3"), "fold")[0];
  toggle.fire("click");
  const other = byId(page, "agent-a7b1d5e6");
  const step = byId(page, "steps-ex-3") || withClass(byId(page, "agent-a1f0c2d3"), "step")[0];
  const link = byId(page, "tool-t9") && withClass(byId(page, "tool-t9"), "agent-link")[0];
  link.focus();
  assert.ok(link, "a link in a step");
  const base = view();
  const changed = { ...base.agents[0], hash: "h9", name: "Map every route" };
  const same = { ...base.agents[2], name: "not redrawn" };
  page.applyEvent({ ...base, full: false, order: [1, 2, 3, 4, 5], turns: [], agents_order: base.agents.map((a) => a.id), agents: [changed, same] });
  assert.equal(story(page).className, "story on-agents");
  assert.match(textOf(byId(page, "agent-a1f0c2d3")), /Map every route/);
  assert.equal(byId(page, "agent-body-a1f0c2d3").hidden, false, "the fold stays open");
  assert.equal(withClass(byId(page, "agent-a1f0c2d3"), "fold")[0], toggle, "the same control");
  assert.ok(step, "a step was there");
  assert.equal(byId(page, "agent-a7b1d5e6"), other);
  assert.doesNotMatch(textOf(other), /not redrawn/, "an unchanged hash is not redrawn");
  assert.equal(globalThis.document.activeElement, link, "a step that did not change keeps the focus");
});

test("theFirstSubagentKeepsTheSideAndTheFacts", () => {
  const page = mount(plain());
  const time = fact(page, "time");
  const context = fact(page, "context");
  page.setView(view());
  assert.equal(story(page).className, "story", "the page stays on the main agent");
  assert.equal(headSwitch(page).hidden, false);
  assert.equal(fact(page, "time"), time, "the facts are the same nodes");
  assert.equal(fact(page, "context"), context);
  const sub = fact(page, "subagents");
  assert.equal(said(sub), "3 subagents · $0.04");
  assert.match(sub.title, /^main agent: 1m 35s · .*\$0\.22\nsubagents: 5m 55s · .*\$0\.04/);
  sub.fire("click");
  assert.equal(story(page).className, "story on-agents", "the fact opens the Subagents view");
});

// a cost below a cent has no "≥", so the hover alone says that some calls have no price
test("aSmallPartialCostSaysWhyInItsHover", () => {
  const cost = { usd: "0.0004", source: "Test", priced: 1, no_price: 2, no_price_models: ["m9"], partial: true };
  const v = view();
  v.overview.split.subagents.tokens = { cost };
  const spawned = v.turns.flatMap((t) => t.steps || []).flatMap((s) => s.tools || []).filter((l) => l.spawned);
  assert.ok(spawned.length, "the sample has an Agent call");
  for (const l of spawned) l.spawned.cost = cost;
  const page = mount(v);
  const sub = fact(page, "subagents");
  assert.match(said(sub), / · < \$0\.01$/);
  assert.match(sub.title, /2 calls left out: no price for m9/);
  const facts = withClass(page.el, "spawned");
  assert.ok(facts.length, "the Story has the Agent call's line");
  for (const node of facts) {
    assert.match(node.textContent, / · < \$0\.01$/);
    assert.match(node.title, /2 calls left out: no price for m9/);
  }
});

test("mergeViewKeepsUnchangedAgents", () => {
  const held = view();
  const next = { ...held.agents[1], hash: "h9" };
  const out = mergeView(held, { full: false, order: [1], turns: [], agents_order: ["a4c9e8b7", "a1f0c2d3"], agents: [next] });
  assert.deepEqual(out.agents, [next, held.agents[0]]);
  assert.equal(mergeView(held, { full: false, order: [], turns: [] }).agents, undefined);
});

test("aCommandRowHasItsOwnMarkAndSaysWhatIsNotReported", () => {
  const page = mount();
  const turn = byId(page, "turn-3");
  const text = textOf(turn).replace(/\s+/g, " ");
  assert.match(text, /! your command/);
  assert.match(text, /! git status --short .*M api\.go/);
  assert.match(text, /Exit code: not reported · Time: not reported · It reached the agent together with what you typed next/);
  assert.equal(withClass(turn, "answer").length, 0, "no answer");
  assert.match(textOf(byId(page, "turn-5")), /Answer .*One file\./s);
  const item = rail(page).find((b) => b.className.includes("command") && textOf(b).includes("git status"));
  assert.equal(withClass(item, "cmd-sign")[0].attrs["aria-label"], "Your ! command");
  assert.match(textOf(item), /before this prompt/);
  const words = (change) => {
    const v = view();
    change(v.turns.find((t) => t.n === 4));
    return textOf(rail(mount(v)).find((b) => textOf(b).includes("git status")));
  };
  for (const change of [
    (t) => (t.at = "2026-12-20T10:09:00Z"), // no prompt came with it
    (t) => (t.kind = "message"), // what came with it is another session's message, which nobody typed here
  ]) {
    assert.match(words(change), /not reported/);
    assert.doesNotMatch(words(change), /before this prompt/);
  }
});

test("aRunSaysHowMuchOfALongTextIsNotShown", () => {
  const v = view();
  v.agents[0].runs[0].prompt_omitted_bytes = 2048;
  const page = mount(v);
  press(headSwitch(page), 1);
  rail(page)[0].fire("click");
  assert.match(textOf(byId(page, `agent-${v.agents[0].id}`)), /The last 2(\.0)? K[iB]*.* are not shown here/);
});

test("aMessageFromAnotherSessionSaysSo", () => {
  const v = view();
  v.turns[1] = { ...v.turns[1], kind: "message" };
  const page = mount(v);
  assert.match(textOf(byId(page, "turn-2")), /another session .*Message from another session/s);
});

test("theCommandsTabListsWhatYouRan", () => {
  const page = mount();
  const panel = byId(page, "tp-commands");
  const text = textOf(panel).replace(/\s+/g, " ");
  assert.match(text, /You ran · 2 .*git status --short .*not reported .*turn 3/);
  const row = all(panel).find((r) => r.tagName === "tr" && textOf(r).includes("git status"));
  assert.match(all(row).map((n) => n.title || "").join("\n"), /M api\.go/, "its output is in the hover");
  page.side.select("commands");
  all(row).find((n) => n.tagName === "button").fire("click");
  assert.equal(page.side.selected(), "story");
});

test("theToolsTabLoadsWhenOpenedAndAfterAChange", async () => {
  let calls = 0;
  const page = mount(view(), { loadTools: async () => (calls++, sample("session-tools.json")) });
  const tabs = withClass(page.el, "tab").map((t) => t.id);
  assert.deepEqual(tabs.slice(-2), ["tab-tools", "tab-context"]);
  await settle();
  assert.equal(calls, 0, "not before the tab is opened");
  page.side.select("tools");
  await settle();
  assert.equal(calls, 1);
  const panel = byId(page, "tp-tools");
  const text = textOf(panel).replace(/\s+/g, " ");
  assert.match(text, /Tool Calls Failed Typical Longest Total/);
  assert.match(text, /Bash 2 0 1m 22s 2m 40s 2m 43s/);
  assert.match(text, /Agent 2 0 — — —/);
  assert.match(text, /Grep 1 0 ≈1\.2s/);
  assert.match(text, /Main agent .*Map the API routes .*Run the slow tests/);
  page.setView(view());
  await settle();
  assert.equal(calls, 1, "the same session is not read again");
  const v = view();
  v.turns[0].hash = "t1b";
  page.side.select("files");
  page.setView(v);
  await settle();
  assert.equal(calls, 1, "a hidden tab does not load");
  page.side.select("tools");
  await settle();
  assert.equal(calls, 2);
});

test("theToolsTabSaysWhenThereAreNoHooksOrNoAnswer", async () => {
  let fail = true;
  const page = mount(view(), {
    loadTools: async () => {
      if (fail) throw Object.assign(new Error("boom"), { status: 500 });
      return { ...sample("session-tools.json"), has_hooks: false };
    },
  });
  page.side.select("tools");
  await settle();
  const panel = byId(page, "tp-tools");
  assert.match(textOf(panel), /Could not load the tool figures .*boom/);
  fail = false;
  withClass(panel, "btn")[0].fire("click");
  await settle();
  assert.match(textOf(panel), /Run times need the hooks/);
  assert.equal(withClass(panel, "tools-status")[0].children.length, 0);
});

test("theSwitchKeepsItsPlace", () => {
  const parts = (n) => n.children.map((c) => c.className || c.tagName);
  const without = mount(plain());
  const head = withClass(without.el, "colhead")[0];
  assert.deepEqual(parts(head), ["sr-only", "seg-group sm agent-switch", "sub"], "the switch's place is there with no subagents");
  assert.deepEqual(parts(withClass(mount().el, "colhead")[0]), parts(head));
});

const openGroup = (page, id) => withClass(byId(page, `agent-${id}`), "fold")[0].fire("click");
const event = (v, agents = []) => ({ ...v, full: false, order: v.turns.map((t) => t.n), turns: [], agents_order: v.agents.map((a) => a.id), agents });
const focused = () => globalThis.document.activeElement;

test("aGroupsRunsAreBuiltWhenItFirstOpens", () => {
  const page = mount();
  press(headSwitch(page), 1);
  assert.equal(withClass(page.el, "run").length, 0, "folded groups build nothing");
  openGroup(page, "a1f0c2d3");
  assert.equal(withClass(page.el, "run").length, 2);
});

test("anAgentWithOnlySideCallsSaysSo", () => {
  const v = view();
  const a = v.agents.find((x) => x.id === "a1f0c2d3");
  a.runs = [];
  a.hook_tools = [];
  const page = mount(v);
  press(headSwitch(page), 1);
  openGroup(page, a.id);
  assert.match(textOf(byId(page, `agent-${a.id}`)), /Only side calls/);
});

test("aRedrawnStepKeepsTheFocus", () => {
  const page = mount();
  press(headSwitch(page), 1);
  openGroup(page, "a1f0c2d3");
  const step = () => withClass(withClass(byId(page, "agent-a1f0c2d3"), "step")[0], "fold")[0];
  const held = step();
  held.focus();
  const v = view();
  v.agents[0].hash = "h9";
  v.agents[0].runs[0].steps[0].dur_ms = 21000; // the step is built again
  page.applyEvent(event(v, [v.agents[0]]));
  assert.notEqual(step(), held);
  assert.equal(focused(), step());
  assert.deepEqual(step().focusOptions, { preventScroll: true });
});

// 074: the order of the export (AgentTree), and no subagent is ever left out
test("eachSubagentIsFollowedByTheOnesItStarted", () => {
  const order = (list) => agentTree(list.map(([id, parent]) => ({ id, parent }))).map(({ agent, starter }) => (starter ? `${agent.id}<${starter.id}` : agent.id));
  assert.deepEqual(order([["review"], ["count"], ["hook", "review"], ["deep", "hook"], ["late", "review"]]), ["review", "hook<review", "deep<hook", "late<review", "count"]);
  assert.deepEqual(order([["a", "gone"], ["b", "b"]]), ["a", "b"], "one whose starter is not listed stands with the main agent's");
  assert.deepEqual(order([["a", "b"], ["b", "a"], ["c"]]), ["c", "a<b", "b<a"], "two that name each other still show");
});

test("anAgentThatMovesVanishesOrChangesParent", () => {
  const page = mount();
  press(headSwitch(page), 1);
  const toggle = withClass(byId(page, "agent-a7b1d5e6"), "fold")[0];
  toggle.focus();
  const v = view();
  v.agents = [v.agents[2], v.agents[0], v.agents[1]];
  page.applyEvent(event(v));
  const ids = () => withClass(page.el, "agent-group").map((g) => g.id);
  assert.deepEqual(ids(), ["agent-a7b1d5e6", "agent-a1f0c2d3", "agent-a4c9e8b7"]);
  assert.equal(focused(), toggle, "a moved group keeps its focus");
  assert.deepEqual(toggle.focusOptions, { preventScroll: true });

  v.agents[2] = { ...v.agents[2], hash: "moved", parent: "a7b1d5e6", depth: 6 };
  page.applyEvent(event(v, [v.agents[2]]));
  const child = byId(page, "agent-a4c9e8b7");
  assert.match(textOf(child), /Started by Run the slow tests/);
  assert.deepEqual(ids(), ["agent-a7b1d5e6", "agent-a4c9e8b7", "agent-a1f0c2d3"], "right after the one that started it");
  // its words follow the other's name, whose change is not in its own hash
  v.agents[0] = { ...v.agents[0], hash: "renamed", name: "Run them all" };
  page.applyEvent(event(v, [v.agents[0]]));
  assert.match(textOf(child), /Started by Run them all/);

  v.agents = v.agents.filter((a) => a.id !== "a1f0c2d3");
  page.applyEvent(event(v));
  assert.deepEqual(ids(), ["agent-a7b1d5e6", "agent-a4c9e8b7"]);
  assert.equal(rail(page).length, 2);
  assert.equal(focused(), toggle);
});

test("theListKeepsTheFocusOnAnEntryItDrawsAgain", () => {
  const page = mount();
  press(headSwitch(page), 1);
  const entry = rail(page)[2];
  entry.focus();
  page.applyEvent(event(view()));
  assert.notEqual(rail(page)[2], entry);
  assert.equal(focused(), rail(page)[2]);
  assert.deepEqual(rail(page)[2].focusOptions, { preventScroll: true });
  assert.equal(all(withClass(page.el, "colhead")[0]).find((n) => n.tagName === "h2").textContent, "Subagents");
});

test("openingAnAgentOrItsTurnMovesTheFocusThere", () => {
  const page = mount();
  withClass(byId(page, "tool-t1"), "agent-link")[0].fire("click");
  assert.equal(focused(), withClass(byId(page, "agent-a1f0c2d3"), "fold")[0]);
  withClass(byId(page, "agent-a1f0c2d3"), "linkish").find((b) => b.textContent === "Started in turn 1").fire("click");
  assert.equal(focused(), byId(page, "h-1"));
});

test("whatIsNotKnownIsSaidSo", () => {
  const v = view();
  v.agents[0].runs = [];
  v.agents[0].totals.tokens.cost = { priced: 0, no_price: 1, no_price_models: ["x"] };
  v.agents[2].runs[0].offset_ms = null;
  v.turns[0].steps[1].reads = [{ kind: "report", agent: "", name: "make", text: "Read the report from make" }];
  v.turns[2].command = { ...v.turns[2].command, omitted_bytes: 2048 };
  v.side_calls = [{ n: 2, exchange_id: "q", name: "title", at: v.turns[0].at, dur_ms: 5, status: "ok", agent: "Check the docs" }];
  const page = mount(v);
  assert.equal(withClass(withClass(byId(page, "turn-1"), "reads")[0], "agent-link").length, 0, "no agent, no link");
  assert.match(textOf(byId(page, "turn-3")), /2\.0 KB of this command are not shown/);
  page.side.select("context");
  assert.match(textOf(byId(page, "tp-context")), /title.*· Check the docs/s, "a side call names its agent");
  press(headSwitch(page), 1);
  const group = byId(page, "agent-a1f0c2d3");
  assert.match(textOf(group), /cost unknown/);
  assert.match(withClass(group, "track")[0].attrs["aria-label"], /: not known$/);
  assert.equal(withClass(byId(page, "agent-a7b1d5e6"), "bar-run").length, 0, "no offset, no bar");
});

test("onlyYourCommandsAreCountedAndSaid", () => {
  const page = mount();
  assert.match(textOf(byId(page, "tab-commands")), /2/);
  assert.match(textOf(byId(page, "tp-commands")), /The agent ran no commands\./);
  assert.doesNotMatch(textOf(byId(page, "tp-commands")), /No command ran/);
});
