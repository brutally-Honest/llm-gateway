import { button, bytes, dur, el, markText, plural, reconcile, when } from "./fmt.js";
import { totalCost } from "./cost.js";
import { foldItem, foldToggle, reveal, stepNode, textBlock, toolList } from "./story.js";
import { agentName, termHelp } from "./terms.js";

// The agents of a session (spec 070): the Main agent | Subagents switch and the subagents'
// groups with their runs. Every figure comes from the server's view. A bar's place and
// length go to the stylesheet as numbers (--at, --len, --all), which does the rest.

// agentTree is the subagents with each one's own subagents right after it, in the view's order
// otherwise, as the export lists them (AgentTree in internal/export). starter is the agent that
// started it, or null for the main agent and for one that is not in the view.
export function agentTree(agents) {
  const byId = new Map(agents.map((a) => [a.id, a]));
  const starterOf = (a) => (a.parent && a.parent !== a.id && byId.get(a.parent)) || null;
  const out = [];
  const placed = new Set();
  const place = (a, starter) => {
    if (placed.has(a.id)) return;
    placed.add(a.id);
    out.push({ agent: a, starter });
    for (const c of agents) if (starterOf(c) === a) place(c, a);
  };
  for (const a of agents) if (!starterOf(a)) place(a, null);
  // two that name each other have no start: they still show
  for (const a of agents) place(a, starterOf(a));
  return out;
}

// startedBy is the words for a subagent that another one started.
export const startedBy = (starter) => `Started by ${agentName(starter.name)}`;

// GUESSED is the plain explanation of the "guessed" mark.
export const GUESSED = "These calls did not name their agent: the gateway took them for a subagent from what they sent.";

// agentSwitch is the switch above the turns list; pick("main" | "agents") is the user's
// choice. set(n, mode) shows it for n subagents and hides it for none.
export function agentSwitch(pick) {
  const box = el("div", "seg-group sm agent-switch");
  box.setAttribute("role", "group");
  box.setAttribute("aria-label", "Whose work to show");
  const main = button("seg", "Main agent", () => pick("main"));
  const agents = button("seg", "Subagents", () => pick("agents"));
  box.append(main, agents);
  box.hidden = true;
  return {
    el: box,
    set(n, mode) {
      box.hidden = !n;
      const text = `Subagents ${n}`;
      if (agents.textContent !== text) agents.textContent = text;
      main.setAttribute("aria-pressed", String(mode === "main"));
      agents.setAttribute("aria-pressed", String(mode === "agents"));
    },
  };
}

// keep returns the node cached under key while its signature holds, else a new one.
function keep(cache, key, sig, make) {
  let r = cache.get(key);
  if (!r || r.sig !== sig) {
    r = { sig, node: make() };
    cache.set(key, r);
  }
  return r.node;
}

const setText = (node, text) => {
  if (node.textContent !== text) node.textContent = text;
};

// controls lists the buttons and links under n, each with a name that survives a redraw:
// what it opens, or its text when nothing else names it (a step's text changes as its tools
// finish).
function controls(n, out = []) {
  const tag = String(n.tagName || "").toLowerCase();
  if (tag === "button" || tag === "a") {
    const a = (k) => (n.getAttribute ? n.getAttribute(k) : n.attrs && n.attrs[k]) || "";
    const id = [a("aria-controls"), n.href || "", (n.dataset && n.dataset.k) || ""].join("|");
    out.push({ n, key: `${tag}|${id === "||" ? n.textContent : id}` });
  }
  for (const c of n.children || []) controls(c, out);
  return out;
}

const within = (node, root) => {
  for (let n = node; n; n = n.parentNode) if (n === root) return true;
  return false;
};

// keepFocus runs redraw and, when it moved or replaced the control that had the focus,
// hands the focus back to it or to its twin, without scrolling the reader's page. Only the
// group that holds the focus is looked through.
function keepFocus(root, redraw) {
  const held = globalThis.document.activeElement;
  if (!held || !within(held, root)) {
    redraw();
    return;
  }
  let box = held;
  while (box !== root && box.parentNode !== root) box = box.parentNode;
  const before = controls(box);
  const at = before.findIndex((c) => c.n === held);
  redraw();
  if (within(held, root)) {
    if (globalThis.document.activeElement !== held) held.focus({ preventScroll: true });
    return;
  }
  if (at < 0) return;
  const key = before[at].key;
  const nth = before.slice(0, at).filter((c) => c.key === key).length;
  const twin = controls(box).filter((c) => c.key === key)[nth];
  if (twin) twin.n.focus({ preventScroll: true });
}

// holds says whether the row with this element id is in the subagent's runs or hook calls.
function holds(a, id) {
  const effect = (e) => `eff-${e.id}` === id;
  const tool = (l) => `tool-${l.id}` === id || (l.effects || []).some(effect);
  const step = (s) => `several-${s.exchange_id}` === id || (s.several || []).some(effect) || (s.tools || []).some(tool);
  return (a.runs || []).some((r) => (r.steps || []).some(step)) || (a.hook_tools || []).some(tool);
}

const kindWord = (kind) => (kind === "message" ? "a message to it" : "its task");

// leftOut says how much of a long text the page does not show, or nothing.
function leftOut(n) {
  return n ? [el("p", "muted small", `The last ${bytes(n)} are not shown here. The stored request is complete: open the call’s details to read it.`)] : [];
}

// createRun builds one run of a subagent; update() keeps every part that did not change.
function createRun(ctx) {
  const node = el("section", "run");
  const head = el("h3");
  const cache = new Map();
  const steps = el("ol", "steps");
  const update = (r) => {
    setText(head, [`Run ${r.n}: ${kindWord(r.kind)}`, r.turn ? `turn ${r.turn}` : "", when(r.from), dur(r.run_ms), plural(r.calls, "call")].filter(Boolean).join(" · "));
    const want = [head];
    if (r.prompt) want.push(keep(cache, "prompt", r.prompt, () => textBlock("prompt", r.kind === "message" ? "Message" : "Prompt", r.prompt, leftOut(r.prompt_omitted_bytes), null, { shared: true })));
    const list = (r.steps || []).map((s) => keep(cache, `step:${s.exchange_id}`, JSON.stringify(s), () => stepNode(s, ctx)));
    reconcile(steps, list);
    if (list.length) want.push(steps);
    if (r.answer) want.push(keep(cache, "answer", r.answer, () => textBlock("answer", "Answer", r.answer, leftOut(r.answer_omitted_bytes), null, { shared: true })));
    reconcile(node, want);
  };
  return { node, update };
}

// createGroup builds one subagent's group: a header that folds the runs, its facts, its
// bars on the session's clock and the runs.
function createGroup(ctx, id) {
  const node = el("section", "agent-group card chapter");
  node.id = `agent-${id}`;
  const head = el("header", "agent-head");
  const h = el("h2");
  // the runs are built when the group is first opened, and kept up to date only while open
  let latest = null;
  const { toggle, body } = foldToggle(ctx, `agent:${id}`, `agent-body-${id}`, () => latest && fill(latest));
  const chev = el("span", "chev", "▸");
  chev.setAttribute("aria-hidden", "true");
  const name = el("span", "agent-name");
  toggle.append(chev, name);
  h.append(toggle);
  const facts = el("p", "agent-facts");
  const totals = el("p", "agent-facts muted");
  const guessed = el("p", "agent-guess muted small", `Guessed. ${GUESSED}`);
  const track = el("div", "track");
  track.setAttribute("role", "img");
  head.append(h, facts, totals, track);
  node.append(head, body);
  const runs = new Map(); // n -> { sig, run }
  const cache = new Map();

  function update(a, starter) {
    latest = a;
    setText(name, agentName(a.name));
    const bits = [];
    const state = a.state || { glyph: "", word: "" };
    bits.push(keep(cache, "state", JSON.stringify(state), () => el("span", { failed: "agent-state bad", running: "agent-state ok" }[state.word] || "agent-state", markText(state))));
    const what = [a.type, (a.models || []).join(", ")].filter(Boolean).join(" · ");
    if (what) bits.push(keep(cache, "what", what, () => el("span", "muted", what)));
    // who started it, or the turn it was started in, each a way there
    const link = (key, sig, text, go) => bits.push(keep(cache, key, sig, () => {
      const b = button("linkish", text, go);
      b.dataset.k = key;
      return b;
    }));
    if (starter) link("starter", `${starter.id}|${starter.name}`, startedBy(starter), () => ctx.openAgent && ctx.openAgent(starter.id));
    else if (a.turn) link("turn", String(a.turn), `Started in turn ${a.turn}`, () => ctx.showTurn && ctx.showTurn(a.turn));
    if (a.guessed) {
      bits.push(keep(cache, "guess", "", () => {
        const m = el("span", "guess-mark", "guessed");
        m.title = GUESSED;
        return m;
      }));
    }
    reconcile(facts, bits);

    const t = a.totals || {};
    const cost = totalCost((t.tokens || {}).cost);
    setText(totals, [plural(t.calls, "call"), plural(t.tool_calls, "tool call"), t.failed ? `${t.failed} failed` : "", `ran ${dur(t.run_ms)}`, `model ${dur(t.model_ms)}`, `tools ${dur(t.tool_ms)}`, cost.text === "—" ? "cost unknown" : cost.text].filter(Boolean).join(" · "));
    totals.title = cost.title || "";

    const list = a.runs || [];
    const timed = list.filter((r) => r.offset_ms !== null && r.offset_ms !== undefined);
    reconcile(track, timed.map((r) => keep(cache, `bar:${r.n}`, `${r.offset_ms}:${r.run_ms}`, () => {
      const bar = el("span", "bar-run");
      bar.style.setProperty("--at", String(r.offset_ms));
      bar.style.setProperty("--len", String(r.run_ms ?? 0));
      bar.title = `Run ${r.n}: ${dur(r.run_ms)}, from ${when(r.from)}`;
      return bar;
    })));
    const times = list.map((r) => `${when(r.from)} for ${dur(r.run_ms)}`).join(", ");
    track.setAttribute("aria-label", `When it ran, on the session’s clock: ${times || "not known"}`);
    if (!body.hidden) fill(a);
  }

  function fill(a) {
    const list = a.runs || [];
    const want = [];
    if (a.guessed) want.push(guessed);
    for (const r of list) {
      let run = runs.get(r.n);
      if (!run) {
        run = createRun(ctx);
        runs.set(r.n, run);
      }
      run.update(r);
      want.push(run.node);
    }
    const hooks = a.hook_tools || [];
    if (hooks.length) {
      want.push(keep(cache, "hooks", JSON.stringify(hooks), () => {
        const ol = el("ol", "steps");
        ol.append(foldItem(ctx, `hooks:agent:${id}`, `Reported only by the hooks: ${plural(hooks.length, "tool call")}`, [toolList(hooks, ctx)], "", termHelp("tools-only-hooks")));
        return ol;
      }));
    }
    if (!want.length) want.push(keep(cache, "none", "", () => el("p", "muted agent-none", "Only side calls, such as progress labels. The Context tab lists them.")));
    reconcile(body, want);
  }
  return { node, body, toggle, update };
}

// createAgentsBox is the story's Agents side. update(view) redraws only the agents whose hash, or
// whose starter's name, changed; open(id) unfolds one agent's group, focus(id) puts the focus on its header
// and show(elementId) unfolds the group that holds that row.
export function createAgentsBox(ctx) {
  const root = el("div", "agents");
  const groups = new Map(); // id -> { sig, group }
  let agents = [];
  let order = "";
  const open = (id) => {
    const r = groups.get(id);
    if (r) reveal(r.group.body);
  };
  return {
    el: root,
    update(view) {
      const all = (((view || {}).overview || {}).time || {}).clock_ms || 1;
      root.style.setProperty("--all", String(all));
      agents = (view || {}).agents || [];
      const tree = agentTree(agents).map(({ agent, starter }) => ({ agent, starter, sig: JSON.stringify([agent.hash, starter && [starter.id, starter.name]]) }));
      const changed = tree.filter(({ agent, sig }) => !groups.has(agent.id) || groups.get(agent.id).sig !== sig);
      const gone = [...groups.keys()].filter((id) => !agents.some((a) => a.id === id));
      for (const id of gone) groups.delete(id);
      const next = JSON.stringify(tree.map(({ agent }) => agent.id));
      if (!changed.length && !gone.length && next === order) return;
      order = next;
      keepFocus(root, () => {
        for (const { agent, starter, sig } of changed) {
          const r = groups.get(agent.id) || { group: createGroup(ctx, agent.id) };
          r.sig = sig;
          r.group.update(agent, starter);
          groups.set(agent.id, r);
        }
        reconcile(root, tree.map(({ agent }) => groups.get(agent.id).group.node));
      });
    },
    open,
    focus(id) {
      const r = groups.get(id);
      if (r) r.group.toggle.focus({ preventScroll: true });
    },
    show(elementId) {
      const a = agents.find((x) => holds(x, elementId));
      if (a) open(a.id);
    },
  };
}
