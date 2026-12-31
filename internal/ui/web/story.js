import { button, bytes, dur, el, markText, plural, reconcile, timeNode } from "./fmt.js";
import { renderMarkdown } from "./markdown.js";
import { copyButton } from "./tool-card.js";
import { agentName, chipTitle, subagentNamed, termHelp, worded } from "./terms.js";
import { chip as statusChip } from "./parts.js";
import { totalCost } from "./cost.js";
import { userCommandNode } from "./user-command.js";

// The story's turn cards (spec 016 AC4–AC8, 017 AC13–AC18). Every fact comes from the
// server's view: these functions only lay it out. ctx: { open(target, opener),
// callHref(exchangeId), noteOpener(node), isOpen(key), setOpen(key, open), openAgent(id),
// severalModels() }. A turn reads Prompt, Steps, Answer; a count in Steps opens its panel (the
// steps, the files, the sites…), one at a time; isOpen and setOpen keep what was opened across
// live redraws.

const run = (ctx, target, opener) => {
  if (ctx && ctx.open) ctx.open(target, opener);
};

// callLink is a model call's "#n": it opens the call details dialog (spec 017 AC5).
function callLink(ctx, exchangeId, text, cls) {
  const a = el("a", cls, text);
  a.href = ctx && ctx.callHref ? ctx.callHref(exchangeId) : "#";
  if (ctx && ctx.noteOpener) a.addEventListener("click", () => ctx.noteOpener(a));
  return a;
}

// effectTarget is what an effect's path control opens: a connection's site, a search's
// tool call, else the file.
function effectTarget(e) {
  if (e.kind === "net") return { kind: "site", id: e.host };
  if (e.kind === "search" && e.tool) return { kind: "tool", id: e.tool };
  return { kind: "file", id: e.full_path || e.path };
}

// effectStat is an effect's size: lines for a change whose lines are known, its size
// otherwise; bytes each way for a connection; the read range for a read.
function effectStat(e) {
  const box = el("span", "muted small");
  if (e.kind === "net") {
    box.textContent = `↑ ${bytes(e.up ?? 0)} ↓ ${bytes(e.down ?? 0)}`;
  } else if (e.kind === "change" && e.added >= 0) {
    box.append(el("span", "a", `+${e.added}`), " ", el("span", "d", `−${e.removed}`));
  } else if (e.kind === "change" && e.size !== undefined && e.size !== null) {
    box.textContent = `${bytes(e.size)}${e.no_copy ? ", no copy" : ""}`;
  } else if (e.detail) {
    box.textContent = e.detail;
  }
  return box;
}

// labelBadge is an effect's attribution as glyph and word; its reason on hover.
export function labelBadge(e) {
  const b = el("span", `lbl lbl-${e.label || "none"}`);
  if (e.mark) {
    const g = el("span", "", e.mark.glyph);
    g.setAttribute("aria-hidden", "true");
    b.append(g, ` ${e.label === "harness" ? "the agent's own traffic" : e.mark.word}`);
  } else {
    b.textContent = "— no label";
  }
  if (e.why) b.title = e.why;
  return b;
}

// effectNode is one effect line (AC6): label, what and path, size, Diff or View.
export function effectNode(e, ctx) {
  const li = el("li");
  li.id = `eff-${e.id}`;
  const target = effectTarget(e);
  const what = el("span");
  const w = e.what || { glyph: "", word: "" };
  const path = button("linkish", undefined, () => run(ctx, target, path));
  const code = el("code", "", e.kind === "net" ? `${e.host}:${e.port}` : e.path);
  if (e.kind !== "net" && e.full_path) code.title = e.full_path;
  path.append(code);
  what.append(`${markText(w)} `, path);
  if (e.during) what.append(" ", el("span", "during", `during ${e.during}`));
  li.append(labelBadge(e), what, effectStat(e));
  if (e.kind === "change" && (e.has_diff || e.has_copy)) {
    const view = button("btn sm", e.has_diff ? "Diff" : "View", () => run(ctx, target, view));
    li.append(view);
  } else {
    li.append(el("span"));
  }
  return li;
}

function effectList(list, ctx) {
  const ul = el("ul", "effs");
  for (const e of list) ul.append(effectNode(e, ctx));
  return ul;
}

// agentLink is a subagent's name as a control that opens its group in the Agents view.
function agentLink(ctx, id, text) {
  const b = button("linkish agent-link", text, () => ctx && ctx.openAgent && ctx.openAgent(id));
  b.dataset.k = `agent:${id}`;
  return b;
}

// spawnedFacts is what an Agent call says about the subagent it started (spec 070): its
// name, model, calls, running time and cost, in one line whose hover explains the cost.
function spawnedFacts(ctx, s) {
  const cost = totalCost(s.cost);
  const facts = [s.model, plural(s.calls, "call"), dur(s.run_ms), cost.text === "—" ? "cost unknown" : cost.text].filter((x) => x && x !== "—");
  const line = el("span", "muted small spawned", facts.join(" · "));
  line.title = cost.title;
  return [agentLink(ctx, s.id, s.name), line];
}

// readsNode is a step's reports and messages from subagents, each a line that opens its agent.
function readsNode(reads, ctx) {
  const box = el("div", "reads");
  for (const r of reads) {
    const line = el("p", `read read-${r.kind}`);
    // a background command has no agent to open
    line.append(r.agent ? agentLink(ctx, r.agent, r.text) : el("span", "", r.text));
    box.append(line);
  }
  return box;
}

// toolNode is one tool call as a line (AC5): state, name, agent, summary, lines, run
// time; a failed call's first error line; its effects; the sub-agent it spawned.
export function toolNode(l, ctx) {
  const li = el("li");
  const ok = l.chip === "ok";
  const line = el("div", `tl${l.chip === "failed" ? " failed" : ""}`);
  line.id = `tool-${l.id}`;
  const si = el("span", `si ${l.chip || ""}`.trim(), markText(l.state, ok));
  si.title = chipTitle(l);
  line.append(si);
  const name = button("linkish nm", l.name, () => run(ctx, { kind: "tool", id: l.id }, name));
  line.append(name);
  if (l.agent) line.append(el("span", "agent", agentName(l.agent)));
  // an Agent call whose subagent is known is one line about it; its own steps are in Agents
  if (l.spawned) line.append(...spawnedFacts(ctx, l.spawned));
  else if (l.summary) line.append(el("code", "", l.summary));
  if (l.added > 0 || l.removed > 0) {
    const ls = el("span", "ls");
    ls.append(el("span", "a", `+${l.added}`), " ", el("span", "d", `−${l.removed}`));
    line.append(ls);
  }
  // the call's own time is only the launch: the subagent's is in its facts
  if (!l.spawned && l.dur_ms !== undefined && l.dur_ms !== null) line.append(el("span", "tm", `${l.approx ? "≈" : ""}${dur(l.dur_ms)}`));
  li.append(line);
  if (l.first_error) li.append(el("div", "why", l.first_error));
  if ((l.effects || []).length) li.append(effectList(l.effects, ctx));
  if (l.sub) {
    const box = el("div", "subagent");
    box.setAttribute("role", "group");
    box.setAttribute("aria-label", subagentNamed(l.sub.label, "Subagent"));
    const parts = [subagentNamed(l.sub.label, "Subagent")];
    if (l.dur_ms !== undefined && l.dur_ms !== null) parts.push(dur(l.dur_ms));
    parts.push(plural(l.sub.calls, "model call"));
    box.append(el("div", "say", parts.join(" · ")));
    const ol = el("ol", "steps");
    for (const s of l.sub.steps || []) ol.append(stepNode(s, ctx));
    box.append(ol);
    li.append(box);
  }
  return li;
}

// folds maps a folded body to the function that opens it, so reveal can open the folds
// around any node it is asked to show.
const folds = new WeakMap();

// foldToggle is a stepper item's header button and its body: the button folds and
// unfolds the body. key names the fold for ctx.isOpen and ctx.setOpen; the body starts
// open only when the user opened it before.
export function foldToggle(ctx, key, id, onOpen) {
  const body = el("div", "fold-body");
  body.id = id;
  const set = (open, remember = true) => {
    body.hidden = !open;
    toggle.setAttribute("aria-expanded", String(open));
    if (remember && ctx && ctx.setOpen) ctx.setOpen(key, open);
    if (open && onOpen) onOpen();
  };
  const toggle = button("fold", undefined, () => set(body.hidden));
  toggle.setAttribute("aria-controls", id);
  folds.set(body, () => set(true));
  set(Boolean(ctx && ctx.isOpen && ctx.isOpen(key)), false);
  return { toggle, body };
}

// reveal opens every fold around node, so a row the page scrolls to is visible.
export function reveal(node) {
  for (let n = node; n; n = n.parentNode) {
    const open = folds.get(n);
    if (open && n.hidden) open();
  }
}

// peek is a folded step's tools in one line: state glyph, name and summary of each.
function peek(tools) {
  return tools.map((l) => [l.state && l.state.glyph, l.name, l.summary].filter(Boolean).join(" ")).join(" · ");
}

export function toolList(list, ctx) {
  const ul = el("ul", "tools");
  for (const l of list) ul.append(toolNode(l, ctx));
  return ul;
}

const capital = (s) => (s ? s[0].toUpperCase() + s.slice(1) : "");

// stepNode is one model call (AC7): #n, what it did and for how long, how many tools it
// ran at once; an errored call's status in red; thinking behind a control.
export function stepNode(s, ctx) {
  const li = el("li", `step${s.errored || (s.tools || []).some((l) => l.chip === "failed") ? " bad" : ""}`);
  const say = el("div", "say");
  say.append(callLink(ctx, s.exchange_id, `#${s.n}`, "linkish cn call-link"));
  const tools = s.tools || [];
  const n = tools.length;
  const then = n === 0 ? "" : n === 1 ? ", then ran:" : `, then ran ${n} at once:`;
  const what = el("span");
  if (s.errored) {
    what.append(el("span", "err-word", `✗ ${s.status || "failed"}`), ` after ${dur(s.dur_ms)}${then}`);
  } else {
    what.textContent = `${capital(s.did)} for ${dur(s.dur_ms)}${then}`;
  }
  const several = s.several || [];
  if (!n && !several.length) {
    say.append(what);
    if (s.thinking) say.append(callLink(ctx, s.exchange_id, "Read the thinking", "linkish"));
    li.append(say);
    if ((s.reads || []).length) li.append(readsNode(s.reads, ctx));
    return li;
  }
  const { toggle, body } = foldToggle(ctx, `step:${s.exchange_id}`, `steps-${s.exchange_id}`);
  toggle.append(el("span", "chev", "▸"), what);
  if (n) toggle.append(el("span", `peek${tools.some((l) => l.chip === "failed") ? " bad" : ""}`, peek(tools)));
  say.append(toggle);
  if (s.thinking) say.append(callLink(ctx, s.exchange_id, "Read the thinking", "linkish"));
  if (n) body.append(toolList(tools, ctx));
  if (several.length) {
    const g = el("p", "grp", `◌ Not tied to one tool call: ${(s.several_names || []).join(" and ")} ran together`);
    g.id = `several-${s.exchange_id}`;
    body.append(g, effectList(several, ctx));
  }
  li.append(say);
  if ((s.reads || []).length) li.append(readsNode(s.reads, ctx));
  li.append(body);
  return li;
}

// foldItem is a stepper item that is not a model call: the hooks' tool calls of a turn,
// or the effects no tool call caused. Its line says what it holds; its body is folded.
export function foldItem(ctx, key, title, content, cls = "", help = "") {
  const li = el("li", `step ${cls}`.trim());
  const say = el("div", "say");
  const { toggle, body } = foldToggle(ctx, key, `fold-${key.replace(/[^\w-]/g, "-")}`);
  const label = el("span", "", title);
  if (help) label.title = help;
  toggle.append(el("span", "chev", "▸"), label);
  say.append(toggle);
  body.append(...content);
  li.append(say, body);
  return li;
}

// remindersNode is the "+N reminders" toggle under the prompt (AC4).
function remindersNode(list) {
  const box = el("div", "reminders");
  const body = el("div", "reminder-list");
  body.hidden = true;
  for (const r of list) body.append(el("pre", "", r));
  const label = `+${plural(list.length, "reminder")}`;
  const t = button("linkish small", label, () => {
    body.hidden = !body.hidden;
    t.setAttribute("aria-expanded", String(!body.hidden));
    t.textContent = body.hidden ? label : `Hide ${plural(list.length, "reminder")}`;
  });
  t.setAttribute("aria-expanded", "false");
  box.append(t, body);
  return box;
}

// The Preview / Raw choice for prompts and answers (017 AC13): Preview by default, the
// last choice kept in this browser. Storage can be missing or blocked; then it is not kept.
const MODE_KEY = "gw.textMode";
function savedMode() {
  try {
    return globalThis.localStorage && globalThis.localStorage.getItem(MODE_KEY) === "raw" ? "raw" : "preview";
  } catch {
    return "preview";
  }
}
function saveMode(m) {
  try {
    if (globalThis.localStorage) globalThis.localStorage.setItem(MODE_KEY, m);
  } catch {
    // not kept
  }
}

// textBlock is a turn's prompt or final answer (AC13, AC18): its label, the Preview / Raw
// switch and the whole text. Only the shown mode is built.
// onMode, if given, runs after a switch between Preview and Raw (their heights differ).
// shared holds the story's text blocks that follow one Preview / Raw switch for the whole
// story (spec 027 C4); a block no longer on the page is dropped when the mode changes.
const shared = new Set();

// textMode is the Preview / Raw choice in use; setTextMode changes it for every shared block
// and keeps it in this browser.
export const textMode = () => savedMode();
export function setTextMode(m) {
  saveMode(m);
  for (const s of [...shared]) {
    if (s.box.isConnected === false) shared.delete(s);
    else s.apply(m);
  }
}

// opts.shared: the block has no switch of its own and follows setTextMode.
export function textBlock(cls, label, text, extra = [], onMode = null, opts = {}) {
  const box = el("section", `tx ${cls}`);
  const head = el("div", "tx-h");
  head.append(el("h3", "who", label));
  const sw = el("div", "mode");
  sw.setAttribute("role", "group");
  sw.setAttribute("aria-label", `${label}: formatted or raw`);
  const body = el("div", "tx-b");
  const built = {};
  let mode = savedMode();
  const show = () => {
    built[mode] ||= mode === "raw" ? el("pre", "raw", text) : renderMarkdown(text);
    body.replaceChildren(built[mode]);
    for (const b of sw.children) b.setAttribute("aria-pressed", String(b.dataset.mode === mode));
  };
  if (opts.shared) {
    shared.add({ box, apply: (m) => { mode = m; show(); } });
    head.append(copyButton(() => text));
    box.append(head, ...extra, body);
    show();
    return box;
  }
  for (const [m, word] of [["preview", "Formatted"], ["raw", "Raw"]]) {
    const b = button("seg", word, () => {
      mode = m;
      saveMode(m);
      show();
      if (onMode) onMode();
    });
    b.dataset.mode = m;
    sw.append(b);
  }
  head.append(sw, copyButton(() => text));
  box.append(head, ...extra, body);
  show();
  return box;
}

// The chips (017 AC14–AC16, amended 2026-11-13): "All" opens the turn's whole stepper in
// order; every other chip opens the same timeline narrowed to its kind, still in order,
// each row keeping the #n of the call it belongs to.

// walkTurn lists a turn's model calls, tool calls and effects in stepper order, each with
// the step that holds it; loose effects (no tool call caused them) come last.
function walkTurn(t) {
  const calls = [];
  const tools = [];
  const effects = [];
  const walkStep = (s) => {
    calls.push(s);
    for (const l of s.tools || []) walkTool(l, s);
    for (const e of s.several || []) effects.push({ e, s, several: true });
  };
  const walkTool = (l, s) => {
    tools.push({ l, s });
    for (const e of l.effects || []) effects.push({ e, l, s });
    for (const sub of (l.sub && l.sub.steps) || []) walkStep(sub);
  };
  (t.steps || []).forEach(walkStep);
  for (const l of t.hook_tools || []) walkTool(l, null);
  for (const e of t.loose || []) effects.push({ e, loose: true });
  calls.sort((a, b) => a.n - b.n);
  const at = (x) => Date.parse(x.e.at) || 0;
  effects.sort((a, b) => at(a) - at(b));
  return { calls, tools, effects };
}

// callTag is the #n of the call a row belongs to, or where it came from without one.
function callTag(ctx, s, fallback) {
  if (s) return callLink(ctx, s.exchange_id, `#${s.n}`, "linkish cn call-link");
  return el("span", "cn muted", fallback);
}

// failedCount is how many of a turn's calls went wrong, as failedPanel lists them: the model
// calls that ended in an error, and the tool calls that failed. The server's own count leaves
// out a model call the provider answered with an error.
export function failedCount(t) {
  const { calls, tools } = walkTurn(t);
  return calls.filter((s) => s.errored).length + tools.filter((x) => x.l.chip === "failed").length;
}

const frows = (items, empty) => {
  const ul = el("ul", "frows");
  ul.append(...items);
  if (!items.length) ul.append(el("li", "muted small", empty));
  return [ul];
};

// callRow is one model call on its own line: #n, sub-agent, what it did and for how long.
function callRow(s, ctx) {
  const li = el("li", `frow${s.errored ? " bad" : ""}`);
  li.append(callTag(ctx, s));
  const what = el("span", "fw");
  if (s.agent) what.append(el("span", "agent", agentName(s.agent)), " ");
  if (s.errored) what.append(el("span", "err-word", `✗ ${s.status || "failed"}`), ` after ${dur(s.dur_ms)}`);
  else what.append(`${capital(s.did)} for ${dur(s.dur_ms)}`);
  const n = (s.tools || []).length;
  if (n) what.append(el("span", "muted", ` · ${plural(n, "tool call")}`));
  li.append(what);
  if (s.thinking) li.append(callLink(ctx, s.exchange_id, "Read the thinking", "linkish small"));
  if ((s.reads || []).length) li.append(readsNode(s.reads, ctx));
  return li;
}

// toolRow is one tool call on its own line: #n, state, name, summary, lines, run time.
function toolRow({ l, s }, ctx) {
  const li = el("li", `frow${l.chip === "failed" ? " bad" : ""}`);
  li.append(callTag(ctx, s, "hooks"));
  const line = el("span", "fw");
  const rowSi = el("span", `si ${l.chip || ""}`.trim(), markText(l.state, l.chip === "ok"));
  rowSi.title = chipTitle(l);
  line.append(rowSi, " ");
  const name = button("linkish nm", l.name, () => run(ctx, { kind: "tool", id: l.id }, name));
  line.append(name);
  if (l.agent) line.append(" ", el("span", "agent", agentName(l.agent)));
  if (l.spawned) {
    const [link, facts] = spawnedFacts(ctx, l.spawned);
    line.append(" ", link, " ", facts);
  } else if (l.summary) line.append(" ", el("code", "", l.summary));
  li.append(line);
  const r = el("span", "r");
  if (l.added > 0 || l.removed > 0) r.append(el("span", "a", `+${l.added}`), " ", el("span", "d", `−${l.removed}`), " ");
  if (!l.spawned && l.dur_ms !== undefined && l.dur_ms !== null) r.append(el("span", "tm", `${l.approx ? "≈" : ""}${dur(l.dur_ms)}`));
  li.append(r);
  if (l.first_error) li.append(el("div", "why", l.first_error));
  return li;
}

// effectRow is one file change, read or connection on its own line: the #n and tool that
// caused it (or that none did), what happened to which path or host, its size.
function effectRow({ e, l, s, loose, several }, ctx) {
  const li = el("li", "frow");
  li.append(callTag(ctx, s, "○"));
  const what = el("span", "fw");
  if (l) {
    const name = button("linkish nm", l.name, () => run(ctx, { kind: "tool", id: l.id }, name));
    what.append(name, " ");
  } else if (several) {
    what.append(el("span", "muted", "◌ several running "));
  } else if (loose) {
    what.append(el("span", "muted", "not caused by a tool call "));
  }
  const w = e.what || { glyph: "", word: "" };
  what.append(`${w.glyph} `);
  const target = effectTarget(e);
  const path = button("linkish", undefined, () => run(ctx, target, path));
  const code = el("code", "", e.kind === "net" ? (e.port && e.port !== 443 ? `${e.host}:${e.port}` : e.host) : e.path);
  if (e.kind !== "net" && e.full_path) code.title = e.full_path;
  path.append(code);
  what.append(path);
  li.append(what, effectStat(e));
  return li;
}

// stepsPanel is the turn's whole stepper (016 AC5–AC7), the "All" chip's panel: every
// model call with its tool calls folded, and the effects no tool call caused.
function stepsPanel(t, ctx) {
  const hookTools = t.hook_tools || [];
  const ol = el("ol", "steps");
  if (t.hooks_only) {
    ol.append(foldItem(ctx, `hooks:${t.n}`, `The hooks saw: ${plural(hookTools.length, "tool call")}`, [toolList(hookTools, ctx)]));
  } else {
    for (const s of t.steps || []) ol.append(stepNode(s, ctx));
    if (hookTools.length) ol.append(foldItem(ctx, `hooks:${t.n}`, `Reported only by the hooks: ${plural(hookTools.length, "tool call")}`, [toolList(hookTools, ctx)], "", termHelp("tools-only-hooks")));
  }
  const loose = t.loose || [];
  if (loose.length) ol.append(foldItem(ctx, `loose:${t.n}`, `○ Not caused by a tool call: ${plural(loose.length, "effect")}`, [effectList(loose, ctx)], "loose"));
  return [ol];
}

// failedPanel lists what went wrong in a turn: the model calls first, then the tool calls.
function failedPanel(t, ctx) {
  const { calls, tools } = walkTurn(t);
  return frows([...calls.filter((s) => s.errored).map((s) => callRow(s, ctx)), ...tools.filter((x) => x.l.chip === "failed").map((x) => toolRow(x, ctx))], "Nothing failed.");
}

// CHIPS are the lists a turn's steps can be narrowed to: what each count says and what its
// panel lists. "all" is the whole stepper.
const CHIPS = [
  { id: "all", text: () => "Show all steps", open: "Hide all steps", panel: stepsPanel },
  { id: "calls", text: (c) => c.calls && plural(c.calls, "model call"), panel: (t, ctx) => frows(walkTurn(t).calls.map((s) => callRow(s, ctx)), "No model calls.") },
  { id: "tools", text: (c) => c.tools && plural(c.tools, "tool call"), panel: (t, ctx) => frows(walkTurn(t).tools.map((x) => toolRow(x, ctx)), "No tool calls.") },
  { id: "changed", text: (c) => c.changed && `${plural(c.changed, "file")} changed`, panel: (t, ctx) => frows(walkTurn(t).effects.filter((x) => x.e.kind === "change").map((x) => effectRow(x, ctx)), "No file changes.") },
  { id: "read", text: (c) => c.read && `${c.read} read`, panel: (t, ctx) => frows(walkTurn(t).effects.filter((x) => x.e.kind === "read").map((x) => effectRow(x, ctx)), "No reads.") },
  { id: "searched", text: (c) => c.searched && plural(c.searched, "search", "searches"), panel: (t, ctx) => frows(walkTurn(t).tools.filter((x) => x.l.kind === "search").map((x) => toolRow(x, ctx)), "No searches.") },
  { id: "sites", text: (c) => c.sites && plural(c.sites, "site"), panel: (t, ctx) => frows(walkTurn(t).effects.filter((x) => x.e.kind === "net").map((x) => effectRow(x, ctx)), "No connections.") },
  { id: "failed", bad: true, text: (c) => c.failed && `✗ ${c.failed} failed`, panel: failedPanel },
];

// figureNode draws a short turn's work (027 C4b): one column per model call, its "#n" and
// time on top and the tool calls it asked for under it, columns in order left to right.
// The server picks the turn's figure; a long turn has none here and reads in its All panel,
// one line per call. Every box opens what it names.
function figureNode(t, ctx) {
  if (t.figure !== "boxes") return null;
  const ol = el("ol", "flow");
  ol.setAttribute("aria-label", `Turn ${t.n}, call by call`);
  for (const s of t.steps || []) {
    const tools = s.tools || [];
    const bad = s.errored;
    const col = el("li", "fcol");
    const call = callLink(ctx, s.exchange_id, "", `fbox fcall${bad ? " bad" : ""}`);
    call.append(el("b", "", `#${s.n}`), el("span", "", bad ? `✗ ${s.status || "failed"}` : dur(s.dur_ms)));
    call.title = `Call #${s.n}: ${s.errored ? s.status || "failed" : `${s.did} for ${dur(s.dur_ms)}`}`;
    col.append(call);
    if (s.agent) col.append(el("span", "fagent", agentName(s.agent)));
    for (const l of tools) {
      const failed = l.chip === "failed";
      const b = button(`fbox ftool${failed ? " bad" : ""}`, undefined, () => run(ctx, { kind: "tool", id: l.id }, b));
      // the state is its glyph alone; its word leads the box's name and tooltip
      const si = el("span", `si ${l.chip || ""}`.trim(), markText(l.state, true));
      si.setAttribute("aria-hidden", "true");
      // a call that started a subagent is named as one, by the subagent's own name
      const name = l.spawned ? "Subagent" : l.name;
      const about = l.spawned ? l.spawned.name : l.summary;
      b.append(si, el("span", "fn", name));
      if (about) b.append(el(l.spawned ? "span" : "code", "about", about));
      b.setAttribute("aria-label", [l.state && l.state.word, name, about].filter(Boolean).join(" "));
      b.title = [chipTitle(l) || (l.state && l.state.word), l.name, l.summary, l.sub ? `${subagentNamed(l.sub.label)} · ${plural(l.sub.calls, "model call")}` : ""].filter(Boolean).join(" · ");
      col.append(b);
    }
    ol.append(col);
  }
  return ol;
}

// chipsNode is a turn's steps: the counts, each of which opens its list, "Show all steps",
// the small figure of a short turn and the open panel, one at a time; the choice is kept
// across live redraws (AC14–AC16, E10). The "all" panel is built at once, since "Show in turn"
// finds rows in it; the others when first opened.
function chipsNode(t, ctx) {
  const counts = { ...t.counts, failed: failedCount(t) };
  const shown = CHIPS.filter((c) => c.id !== "all" && c.text(counts));
  if (!shown.length && !(t.steps || []).length && !(t.hook_tools || []).length) return null;
  const box = el("div", "turn-chips");
  const top = el("div", "steps-head");
  const bar = el("div", "sum");
  bar.setAttribute("role", "group");
  bar.setAttribute("aria-label", `Turn ${t.n}: what it did`);
  const holder = el("div", "chip-panels");
  const panels = {};
  const chips = [];
  const key = (id) => `chip:${t.n}:${id}`;
  let selected = null;
  const panelOf = (c) => {
    if (!panels[c.id]) {
      const p = el("div", `chip-panel cp-${c.id}`);
      p.id = `cp-${t.n}-${c.id}`;
      p.hidden = true;
      p.append(...c.panel(t, ctx));
      holder.append(p);
      panels[c.id] = p;
    }
    return panels[c.id];
  };
  const select = (id, remember = true) => {
    selected = id;
    if (id) panelOf(CHIPS.find((c) => c.id === id));
    for (const [name, p] of Object.entries(panels)) p.hidden = name !== id;
    for (const b of chips) {
      const on = b.dataset.chip === id;
      b.setAttribute("aria-expanded", String(on));
      if (on) b.classList.add("on");
      else b.classList.remove("on");
      const c = CHIPS.find((x) => x.id === b.dataset.chip);
      if (c.open) b.textContent = on ? c.open : c.text(counts);
    }
    if (remember && ctx && ctx.setOpen) for (const c of CHIPS) ctx.setOpen(key(c.id), c.id === id);
  };
  const make = (c, cls) => {
    const b = button(cls, c.text(counts), () => select(selected === c.id ? null : c.id));
    b.dataset.chip = c.id;
    b.setAttribute("aria-controls", `cp-${t.n}-${c.id}`);
    chips.push(b);
    return b;
  };
  for (const c of shown) bar.append(make(c, `linkish count${c.bad ? " bad" : ""}`));
  const subagents = (t.agents || []).length;
  if (subagents) bar.append(el("span", "count", plural(subagents, "subagent")));
  top.append(el("h3", "", "Steps"), bar, make(CHIPS[0], "linkish steps-all"));
  // a row the page shows (Show in turn) sits in the "all" panel: open it there
  folds.set(panelOf(CHIPS[0]), () => select("all"));
  // the header's "failed" chip opens the same list
  if (ctx.state) ctx.state.showFailed = () => select("failed");
  const figure = figureNode(t, ctx);
  box.append(top);
  if (figure) box.append(figure);
  box.append(holder);
  select(CHIPS.map((c) => c.id).find((id) => chips.some((b) => b.dataset.chip === id) && ctx && ctx.isOpen && ctx.isOpen(key(id))) || null, false);
  return box;
}

// turnNode is one turn card (016 AC4, 017 AC13–AC18): its header, then Prompt, Steps (the
// counts that open the turn's timeline, whole or narrowed to one kind) and Answer.
export function turnNode(t, ctx) {
  const box = el("article", "turn chapter");
  box.id = `turn-${t.n}`;
  box.setAttribute("aria-labelledby", `h-${t.n}`);
  const st = { head: null, body: el("div", "tb"), slots: new Map(), showFailed: null };
  turnStates.set(box, st);
  st.head = turnHead(t, ctx, st);
  box.append(st.head, st.body);
  reconcile(st.body, bodySlots(st, t, ctx));
  return box;
}

// turnStates holds what a turn's element keeps between live updates: its header, its body
// and the body's parts, each with the signature it was built from.
const turnStates = new WeakMap();

// morph makes `old` look like `fresh` by changing only what differs: text of leaves, class,
// id, title and the children by position. Used for parts that hold no listeners (the turn's
// header), so their nodes survive a live update (spec 051).
function morph(old, fresh) {
  if (old.className !== fresh.className) old.className = fresh.className;
  if ((old.id || "") !== (fresh.id || "")) old.id = fresh.id || "";
  if ((old.title || "") !== (fresh.title || "")) old.title = fresh.title || "";
  const oc = [...old.children];
  const fc = [...fresh.children];
  if (!fc.length || !oc.length) {
    // text on one side: a mark may be plain text now and a glyph with its word before
    if (fc.length) old.replaceChildren(...(fresh.childNodes || fc));
    else if (oc.length || old.textContent !== fresh.textContent) old.textContent = fresh.textContent;
    return;
  }
  fc.forEach((f, i) => {
    const o = oc[i];
    if (!o) old.append(f);
    else if (o.tagName !== f.tagName) {
      old.insertBefore(f, o);
      o.remove();
    } else morph(o, f);
  });
  for (const o of oc.slice(fc.length)) o.remove();
}

// updateTurn patches a turn's element for its new data: the header in place, and each body
// part (prompt, chips, answer) kept when what it shows is unchanged, replaced when not. A
// replaced chips box hands focus to its twin. The article and its header always survive.
export function updateTurn(box, t, ctx) {
  const st = turnStates.get(box);
  if (!st) return;
  morph(st.head, turnHead(t, ctx, st));
  st.refocus = null;
  reconcile(st.body, bodySlots(st, t, ctx));
  if (st.refocus && typeof st.refocus.focus === "function") st.refocus.focus();
}

// turnClock is the node that shows a turn's clock in its header, or null when the header
// shows none (a hooks-only turn); the page ticks it while the turn runs (051 #31).
export function turnClock(box) {
  const st = turnStates.get(box);
  const d = st && [...st.head.children].find((c) => c.className === "dur");
  return (d && [...d.children].find((c) => c.tagName.toLowerCase() === "b")) || null;
}

// turnTitle is the heading in a turn's header.
export function turnTitle(box) {
  const st = turnStates.get(box);
  return (st && st.head.children[0]) || null;
}

// descendants lists every element under n.
const descendants = (n) => Array.from(n.children || []).flatMap((c) => [c, ...descendants(c)]);

// bodySlots is the turn body's parts in order, each reused while its signature holds.
function bodySlots(st, t, ctx) {
  const want = [];
  const slot = (key, sig, make) => {
    const old = st.slots.get(key);
    if (old && old.sig === sig) {
      want.push(old.node);
      return;
    }
    const node = make();
    if (!node) {
      st.slots.delete(key);
      return;
    }
    // the chip the user had focus on stays focused in the replacement
    const ae = globalThis.document.activeElement;
    if (old && ae && ae.dataset && ae.dataset.chip) {
      for (let n = ae; n; n = n.parentNode) {
        if (n !== old.node) continue;
        st.refocus = descendants(node).find((b) => b.dataset && b.dataset.chip === ae.dataset.chip) || null;
        break;
      }
    }
    st.slots.set(key, { sig, node });
    want.push(node);
  };
  if (t.kind === "command") {
    slot("command", JSON.stringify(t.command), () => userCommandNode(t));
  } else if (t.n) {
    const sig = JSON.stringify([t.kind, t.background, t.prompt, t.prompt_source, t.reminders, t.reminders_omitted_bytes, t.message_omitted_bytes]);
    slot("prompt", sig, () => {
      const extra = [];
      // where the text came from and what this page left out; the stored request is always whole (056)
      if (t.prompt_source === "hook") extra.push(el("p", "muted small", "Taken from the client’s prompt hook: the stored request held no typed text."));
      if (t.message_omitted_bytes) extra.push(el("p", "muted small", `The last ${bytes(t.message_omitted_bytes)} of this message are not shown here. The stored request is complete: open the call’s details to read it.`));
      if ((t.reminders || []).length) extra.push(remindersNode(t.reminders));
      if (t.reminders_omitted_bytes) extra.push(el("p", "muted small", `Reminders shortened for this page: ${bytes(t.reminders_omitted_bytes)} not shown. The stored request is complete: open the call’s details to read it.`));
      // a background turn's text is the client's notice of a finished task, not a prompt (018)
      const who = t.background ? "Background task" : t.kind === "message" ? "Message from another session" : "Prompt";
      return textBlock("prompt", who, t.prompt || "(no prompt text)", extra, null, { shared: true });
    });
  }
  // the steps show everything but the header's and the text blocks' own fields
  const { hash, at, clock_ms, model_ms, tool_ms, wait_ms, end, models, background, prompt, prompt_source, reminders, reminders_omitted_bytes, message_omitted_bytes, answer, answer_source, title, ...rest } = t;
  slot("chips", JSON.stringify(rest), () => chipsNode(t, { ...ctx, state: st }));
  // an answer that only the turn's end hook has: its call, with the tokens, is not read yet (076)
  const noTokens = () => (answer_source === "hook" ? [el("p", "muted small", "Tokens not known yet")] : []);
  if (t.answer) slot("answer", JSON.stringify([t.answer, answer_source]), () => textBlock("answer", "Answer", t.answer, noTokens(), null, { shared: true }));
  else st.slots.delete("answer");
  return want;
}

// turnHead is a turn's header: its number, time, what stands out about it and its duration,
// with the split on hover. st is the turn's state: the "failed" chip opens the list in it.
function turnHead(t, ctx, st) {
  const head = el("header", "th");
  const h = el("h2", "", t.n ? `Turn ${t.n}` : "Before the first prompt");
  h.id = `h-${t.n}`;
  h.tabIndex = -1; // "Started in turn N" puts the focus here
  head.append(h, timeNode(t.at, "at"));
  const failed = failedCount(t);
  if (failed) {
    const b = button("chip bad head-failed", `✗ ${failed} failed`, () => st.showFailed && st.showFailed());
    b.title = "Show what failed";
    head.append(b);
  }
  if (t.background) head.append(el("span", "chip bg", "background task"));
  if (t.kind === "command") head.append(el("span", "chip cmd-mark", "! your command"));
  if (t.kind === "message") head.append(el("span", "chip bg", "another session"));
  if (t.end) head.append(el("span", `chip ${t.end.word === "ended by error" ? "bad" : "ok"} end`, markText(t.end)));
  if (t.hooks_only && !t.calls_unread) head.append(statusChip("", "No model calls", { title: termHelp("no-model-calls") }));
  // the models are named here only when they are not the same on every turn
  const models = t.models || [];
  if (models.length && (models.length > 1 || (ctx && ctx.severalModels && ctx.severalModels()))) {
    const mdls = el("span", "mdls");
    for (const m of models) mdls.append(el("span", "mdl", m));
    head.append(mdls);
  }
  const d = el("div", "dur");
  if (t.kind === "command" && !(t.steps || []).length) {
    // a ! command's time is never sent, and no call answered it
    d.append(el("span", "", "time not reported"));
  } else if (t.hooks_only) {
    if (t.background) d.append(el("b", "", "—"), el("span", "", "no model call answered it"));
  } else {
    d.append(el("b", "", dur(t.clock_ms ?? 0)));
    d.title = `model ${dur(t.model_ms ?? 0)} · tools ${dur(t.tool_ms ?? 0)} · waiting ${dur(t.wait_ms ?? 0)}`;
  }
  head.append(d);
  return head;
}

// betweenNode is an edit seen between two turns (AC8).
export function betweenNode(b, ctx) {
  const box = el("section", "btwentry");
  box.id = `between-${b.after}`;
  box.setAttribute("aria-label", worded(b.title) || "Between turns");
  const head = el("div", "bh");
  head.append(el("h2", "", worded(b.title)), timeNode(b.at, "at"));
  box.append(head, el("p", "", worded(b.text)));
  if ((b.effects || []).length) box.append(effectList(b.effects, ctx));
  return box;
}
