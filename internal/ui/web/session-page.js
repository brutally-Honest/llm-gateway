import { button, dur, el, num, plural, reconcile, skeleton, span, when } from "./fmt.js";
import { LABEL_LONG, totalCost } from "./cost.js";
import { createDialog } from "./dialog.js";
import { createExportDialog } from "./export-dialog.js";
import { shownTitle, termHelp } from "./terms.js";
import { crumbs } from "./parts.js";
import { breadcrumb } from "./route.js";
import { createSideCard } from "./side-card.js";
import { DEEPEST, agentSwitch, createAgentsBox } from "./agents-view.js";
import { createToolsTab } from "./tools-tab.js";
import { betweenNode, reveal, setTextMode, textMode, turnClock, turnNode, turnTitle, updateTurn } from "./story.js";

// The session page (spec 016, laid out as chapters in spec 027 C4): one page that scrolls,
// the turns as contents on the left (they stay in view), then the overview and the tabs
// Story · Files · Commands · Sites · Context, the story being the turns as chapters; one
// details dialog. It renders the server's view (GET /api/sessions/{id}/view and the
// stream's view events) and computes nothing: every count, time, label and place comes
// from the view.

// turnId and betweenId are the element ids the turn list and "Show in turn" scroll to.
export const turnId = (n) => `turn-${n}`;
export const betweenId = (after) => `between-${after}`;

// promptSentWith is the typed prompt a waiting ! command reached the agent with, or null:
// the rows of one message share their time.
function promptSentWith(t, turns) {
  if (!t.command || !t.command.waited) return null;
  const next = (turns || []).find((x) => x.n > t.n && !x.kind);
  return next && next.at === t.at ? next : null;
}

// mergeView applies a live view event to the view held: its turns replace those with the
// same number, the turns it does not carry are kept, and only the turns its order names
// stay (AC12). Everything else in the event replaces what was held.
export function mergeView(held, ev) {
  if (!held || ev.full) return { ...ev, turns: ev.turns };
  const byN = new Map((held.turns || []).map((t) => [t.n, t]));
  for (const t of ev.turns || []) byN.set(t.n, t);
  const turns = (ev.order || []).map((n) => byN.get(n)).filter(Boolean);
  const out = { ...held, ...ev, turns };
  // agents merge as turns do (spec 070); an event without an order has none
  if (ev.agents_order) {
    const byId = new Map((held.agents || []).map((a) => [a.id, a]));
    for (const a of ev.agents || []) byId.set(a.id, a);
    out.agents = ev.agents_order.map((id) => byId.get(id)).filter(Boolean);
  } else {
    delete out.agents;
    delete out.agents_order;
  }
  return out;
}

// waitingOverview holds the overview's place until the session's data arrives (spec 066): the
// overview's own card and parts, with made-up text that gives each part the lines a usual
// session needs at this width. The text is painted over and hidden from a screen reader; the
// one readable line is the status. The parts are new nodes, never filled in later: a longer
// title would push the parts below it, and a node that is replaced moves nothing.
function waitingOverview(withExport) {
  const part = (tag, cls, ...kids) => {
    const n = el(tag, cls);
    n.append(...kids);
    return n;
  };
  const bar = (tag, cls, text) => {
    const n = el(tag, `${cls} skel`.trim(), text);
    n.setAttribute("aria-hidden", "true");
    return n;
  };
  const tile = (label, value, sub) => part("div", "kpi", bar("span", "l", label), bar("span", "v", value), bar("span", "s", sub));
  const label = el("span");
  label.setAttribute("role", "status");
  const facts = ["10:00–10:05", "Folder ~/project-name", "Account personal · ~/.account-folder", "Org 2b551a", "Client client-name"];
  const box = part(
    "section",
    "card hero wait",
    part("h1", "", label),
    part("div", "meta", ...facts.map((f) => bar("span", "fact", f))),
    ...(withExport ? [part("div", "export-bar", part("span", "btn sm", bar("span", "", "Export")))] : []),
    part("div", "kpis", tile("Time", "1m 40s", "model 12s · tools 0.3s · waiting 18s · between turns 1m 40s"), tile("Context", "48,213", "tokens in the last call")),
    part(
      "div",
      "attn",
      bar("h2", "", "Needs a look"),
      part("ul", "", part("li", "none", part("div", "row", bar("span", "ic", "·"), part("span", "", bar("span", "t", "One thing to look at"), bar("span", "s", "what it is, and where"))))),
    ),
    part("div", "foot", bar("span", "cost", `${LABEL_LONG} cost: unknown`)),
  );
  box.setAttribute("aria-label", "Session overview");
  return { box, label };
}

// createSessionPage builds the page once; setView(view) and applyEvent(event) redraw it.
// ctx: { sessionId, callHref(exchangeId), loadTool(id), loadDiff(id), loadContent(id),
// noteOpener(node), openCall(exchangeId, opener), loadTools() } — callHref links a model call to the call
// details dialog (spec 017 AC5).
export function createSessionPage(ctx = {}) {
  const root = el("div", "cols");
  const toc = el("nav", "toc");
  toc.setAttribute("aria-label", "Turns");
  const tocHead = el("div", "colhead");
  const tocSub = el("span", "sub");
  const tocTitle = el("h2", "", "Turns");
  // Main agent | Agents (spec 070): in the head, which keeps its height with and without it
  const headSwitch = agentSwitch((m) => pickSide(m));
  const barSwitch = agentSwitch((m) => pickSide(m));
  tocHead.append(tocTitle, headSwitch.el, tocSub);
  const tocScroll = el("div", "scroll");
  const tocList = el("ol");
  tocScroll.append(tocList);
  toc.append(tocHead, tocScroll);
  // the main column: the overview, then the tabs, the story first; the page scrolls
  const storyCard = el("div", "storycol");
  const heroSlot = el("div", "hero-slot");
  const story = el("div", "story");
  story.setAttribute("role", "region");
  story.setAttribute("aria-label", "Story");
  story.tabIndex = -1;
  const status = el("div", "page-status");
  root.append(toc, storyCard);

  let view = null;
  let current = 0; // index of the current entry in the turn list
  let pinned = false; // a selected entry stays current until the user scrolls by hand
  const turnEls = new Map(); // turn number -> { hash, node }
  const btwEls = new Map(); // after -> { sig, node }
  const opened = new Set(); // the story's folds the user opened, kept across redraws
  let entries = []; // the turn list's entries: { id, button }
  let mode = "main"; // which side the list and the story show: "main" or "agents"
  let agentsBox = null; // built the first time it is needed

  const page = {
    el: root,
    get view() {
      return view;
    },
  };

  // place scrolls the story to an element id and highlights the row; a turn or between
  // block also becomes the current entry.
  function place(id, { flash = true } = {}) {
    const find = () => (globalThis.document.getElementById ? globalThis.document.getElementById(id) : null);
    let target = find();
    // a row in a subagent's run is built when its group is first opened
    if (!target && hasAgents()) {
      buildAgents();
      agentsBox.show(id);
      target = find();
    }
    if (!target) return false;
    for (let n = target; n; n = n.parentNode) {
      if (n === story) {
        // turn to the side that holds the row
        let inAgents = false;
        for (let m = target; m && m !== story; m = m.parentNode) if (agentsBox && m === agentsBox.el) inAgents = true;
        setMode(inAgents ? "agents" : "main");
        break;
      }
    }
    // a place in the story is shown on the Story tab
    if (side && side.selected() !== "story") {
      for (let n = target; n; n = n.parentNode) {
        if (n === story) {
          side.select("story");
          break;
        }
      }
    }
    const section = typeof target.closest === "function" ? target.closest(".turn, .btwentry, .agent-group") : null;
    if (section) setCurrentById(section.id, true);
    reveal(target);
    if (typeof target.scrollIntoView === "function") target.scrollIntoView({ block: target === section ? "start" : "center" });
    if (flash && target.classList) {
      const mark = target === section ? target.querySelector(".th, h2") || target : target;
      mark.classList.remove("flash");
      void mark.offsetWidth;
      mark.classList.add("flash");
    }
    return true;
  }

  const dialog = createDialog({
    getView: () => view,
    loadTool: ctx.loadTool,
    loadDiff: ctx.loadDiff,
    loadContent: ctx.loadContent,
    callHref: ctx.callHref,
    place,
  });
  const tools = createToolsTab({ load: ctx.loadTools });
  // the story is the first tab, with no count: the turn list says how many prompts (027 C4)
  const side = createSideCard({
    open: (key, opener) => dialog.open(key, opener),
    callHref: ctx.callHref,
    noteOpener: ctx.noteOpener,
    loadDiff: ctx.loadDiff,
    loadContent: ctx.loadContent,
    showTurn: (n) => showTurn(n),
    tools,
    lead: { id: "story", label: "Story", count: () => null, el: story },
  });
  // one Preview / Raw switch for every prompt and answer in the story (027 C4)
  const storyBar = el("div", "story-bar");
  const modes = el("div", "mode");
  modes.setAttribute("role", "group");
  modes.setAttribute("aria-label", "Prompts and answers: formatted or raw");
  const markMode = () => {
    for (const b of modes.children) b.setAttribute("aria-pressed", String(b.dataset.mode === textMode()));
  };
  for (const [m, word] of [["preview", "Formatted"], ["raw", "Raw"]]) {
    const b = button("seg", word, () => {
      setTextMode(m);
      markMode();
    });
    b.dataset.mode = m;
    modes.append(b);
  }
  markMode();
  // the second switch is for a window too narrow for the turns list
  storyBar.append(barSwitch.el, el("span", "muted-note", "Prompts and answers as"), modes);
  storyCard.append(heroSlot, side.el);
  root.append(dialog.el);
  // Export (spec 060): a button in the overview opens the export dialog; without a session
  // id there is nothing to export and no button.
  const exporter = ctx.sessionId ? createExportDialog({ sessionId: ctx.sessionId }) : null;
  if (exporter) root.append(exporter.el);

  // open handles a target from the overview, the story or a list: a tool, file or site
  // opens the dialog; a call opens the call details dialog; a turn, between block or several group
  // is shown in the story (AC2, AC11).
  function open(target, opener) {
    switch (target.kind) {
      case "tool":
      case "file":
      case "site":
        dialog.open(`${target.kind}:${target.id}`, opener);
        return;
      case "call":
        if (ctx.openCall) ctx.openCall(target.id, opener);
        return;
      case "turn":
        place(turnId(target.turn));
        return;
      case "between":
        place(betweenId(target.turn));
        return;
      case "several":
        place(`several-${target.id}`);
        return;
      default:
    }
  }
  const storyCtx = {
    open,
    callHref: ctx.callHref,
    noteOpener: ctx.noteOpener,
    isOpen: (key) => opened.has(key),
    setOpen: (key, open) => (open ? opened.add(key) : opened.delete(key)),
    openAgent: (id) => openAgent(id),
    showTurn: (n) => showTurn(n),
  };

  const hasAgents = () => Boolean(view && (view.agents || []).length);
  function buildAgents() {
    if (!agentsBox) agentsBox = createAgentsBox(storyCtx);
    agentsBox.update(view);
    agentsBox.el.hidden = mode !== "agents";
    if (agentsBox.el.parentNode !== story) story.append(agentsBox.el);
  }
  function showMode() {
    story.className = mode === "agents" ? "story on-agents" : "story";
    if (agentsBox) agentsBox.el.hidden = mode !== "agents";
    const on = hasAgents();
    const n = ((view && view.overview && view.overview.split) || {}).agents ?? ((view && view.agents) || []).length;
    for (const s of [headSwitch, barSwitch]) s.set(on ? n : 0, mode);
    tocHead.className = on ? "colhead has-agents" : "colhead";
    storyBar.className = on ? "story-bar has-agents" : "story-bar";
    const what = mode === "agents" ? "Agents" : "Turns";
    toc.setAttribute("aria-label", what);
    if (tocTitle.textContent !== what) tocTitle.textContent = what;
  }
  function setMode(next) {
    const want = next === "agents" && hasAgents() ? "agents" : "main";
    if (want === mode) return;
    mode = want;
    if (mode === "agents") buildAgents();
    current = 0;
    pinned = false;
    showMode();
    drawTurnList();
  }
  // pickSide is the switch: it shows the story, on the side picked
  function pickSide(next) {
    if (side.selected() !== "story") side.select("story");
    setMode(next);
  }
  function openAgent(id) {
    if (!hasAgents()) return;
    side.select("story");
    setMode("agents");
    agentsBox.open(id);
    place(`agent-${id}`);
    // the control that was pressed is on the hidden side
    agentsBox.focus(id);
  }
  function showTurn(n) {
    if (!place(turnId(n))) return;
    const k = turnEls.get(n);
    const h = k && turnTitle(k.node);
    if (h) h.focus({ preventScroll: true });
  }

  function setCurrentById(id, pin) {
    const i = entries.findIndex((e) => e.id === id);
    if (i < 0) return;
    current = i;
    if (pin) pinned = true;
    entries.forEach((e, j) => e.button.setAttribute("aria-current", String(j === current)));
  }

  function select(i) {
    if (!entries.length) return;
    current = Math.max(0, Math.min(entries.length - 1, i));
    place(entries[current].id, { flash: false });
    setCurrentById(entries[current].id, true);
  }

  // onScroll marks the entry in view: the last section whose top has passed 30% of the
  // story's height. A selected entry stays marked until the user scrolls by hand, so the
  // last turns can be selected even when they cannot reach the top (AC3).
  function onScroll() {
    if (pinned || !entries.length || typeof story.getBoundingClientRect !== "function") return;
    const own = story.scrollHeight > story.clientHeight + 1;
    const box = own ? story.getBoundingClientRect() : { top: 0, height: globalThis.innerHeight || 0 };
    let id = entries[0].id;
    for (const e of entries) {
      const node = globalThis.document.getElementById(e.id);
      if (node && node.getBoundingClientRect().top <= box.top + box.height * 0.3) id = e.id;
    }
    setCurrentById(id, false);
  }
  story.addEventListener("scroll", onScroll, { passive: true });
  if (typeof globalThis.addEventListener === "function") {
    globalThis.addEventListener("scroll", onScroll, { passive: true });
    for (const ev of ["wheel", "touchmove", "keydown"]) {
      globalThis.addEventListener(ev, (e) => {
        if (ev !== "keydown" || ["ArrowUp", "ArrowDown", "PageUp", "PageDown", "Home", "End", " "].includes(e.key)) pinned = false;
      }, { passive: true });
    }
  }

  // railClocks holds the turn list's time node of each running turn, by turn number
  const railClocks = new Map();

  function drawTurnList() {
    const held = entries.find((e) => e.button === globalThis.document.activeElement);
    railClocks.clear();
    const items = [];
    const next = [];
    const entry = (id, cls, also) => {
      const b = button(cls, undefined, () => {
        select(next.findIndex((x) => x.id === id));
        if (also) also();
      });
      next.push({ id, button: b });
      const li = el("li");
      li.append(b);
      items.push(li);
      return b;
    };
    // an edit between turns is in the story and in Needs a look, not in the turn list (027 C4);
    // the newest turn comes first, as in the story (027 C8)
    for (const t of mode === "agents" ? [] : [...(view.turns || [])].reverse()) {
      const command = t.kind === "command";
      const b = entry(turnId(t.n), command ? "toc-item command" : "toc-item");
      const meta = el("span", "m");
      if (t.background) meta.append(el("span", "", "background task"));
      const unknown = command && !(t.steps || []).length;
      const sentWith = promptSentWith(t, view.turns);
      const turnTime = el("span", "", t.hooks_only ? "no model calls" : sentWith ? "before this prompt" : unknown ? "not reported" : dur(t.clock_ms ?? 0));
      if (sentWith) turnTime.title = `It reached the agent together with turn ${sentWith.n}`;
      if (t.hooks_only) turnTime.title = termHelp("turn-no-calls");
      else if (t.running) railClocks.set(t.n, turnTime);
      meta.append(turnTime);
      const c = t.counts || {};
      if (c.changed) meta.append(el("span", "", `${plural(c.changed, "file")} changed`));
      // marks, not words, so a row's prompt keeps the same room as its neighbours'; the words
      // are the mark's name and tooltip (027 C7a)
      const mark = (cls, glyph, word) => {
        const m = el("span", cls, glyph);
        m.title = word;
        m.setAttribute("aria-label", word);
        meta.append(m);
      };
      if (c.failed) mark("bad", "✗", `${c.failed} failed`);
      if (t.end) mark(t.end.word === "ended by error" ? "bad" : "", t.end.glyph, t.end.word);
      const prompt = el("span", "p clamp", t.title || t.prompt || "(no prompt text)");
      prompt.title = prompt.textContent; // the line is cut where the list is narrow (spec 068)
      if (command) {
        // a ! row's own mark, before the command itself
        const sign = el("span", "cmd-sign", "!");
        sign.setAttribute("aria-label", "Your ! command");
        prompt.textContent = "";
        prompt.append(sign, ` ${String(t.title || "").replace(/^! ?/, "")}`);
      }
      b.append(el("span", "n", t.n ? String(t.n) : "·"), prompt, meta);
    }
    for (const a of mode === "agents" ? view.agents || [] : []) {
      const b = entry(`agent-${a.id}`, "toc-item agent-item", () => agentsBox.open(a.id));
      b.style.setProperty("--depth", String(Math.min(a.depth || 0, DEEPEST)));
      const state = a.state || { glyph: "·", word: "" };
      const sign = el("span", "n", state.glyph);
      sign.title = state.word;
      sign.setAttribute("aria-label", state.word);
      const name = el("span", "p clamp", a.name);
      name.title = a.depth ? `${a.name} (nested ${a.depth} deep)` : a.name;
      const meta = el("span", "m");
      meta.append(el("span", "", dur((a.totals || {}).run_ms)));
      b.append(sign, name, meta);
    }
    entries = next;
    tocList.replaceChildren(...items);
    const count = countText();
    tocSub.textContent = count;
    tocSub.title = count; // cut where the switch leaves it little room
    if (current >= entries.length) current = Math.max(0, entries.length - 1);
    entries.forEach((e, j) => e.button.setAttribute("aria-current", String(j === current)));
    // the list is drawn anew: the entry that held the focus gets it back
    const again = held && entries.find((e) => e.id === held.id);
    if (again && typeof again.button.focus === "function") again.button.focus({ preventScroll: true });
  }

  // countText is what the list's head counts: the prompts the user typed and their !
  // commands (spec 070), or the subagents.
  function countText() {
    if (mode === "agents") return plural((view.agents || []).length, "subagent");
    const o = view.overview || {};
    if (o.prompts !== undefined || o.user_commands) {
      const commands = o.user_commands ? ` · ${plural(o.user_commands, "! command")}` : "";
      return `${plural(o.prompts || 0, "prompt")}${commands}`;
    }
    // a background task's turn is no prompt the user typed (018)
    return plural((view.turns || []).filter((t) => t.n > 0 && !t.background).length, "prompt");
  }

  // createHero builds the summary card once; update() changes only the text and attributes
  // that differ and keeps every node (spec 051): a live update must not remove and re-create
  // the card, its tiles or its list, which flickers and shifts the page.
  const setText = (node, text) => {
    if (node.textContent !== text) node.textContent = text;
  };
  function createHero() {
    const box = el("section", "card hero");
    box.setAttribute("aria-label", "Session overview");
    const pill = el("span", "status-pill active");
    const h1 = el("h1");
    const trail = crumbs(breadcrumb({ name: "session" }));
    const meta = el("div", "meta");
    const facts = new Map(); // key -> the item of one fact, kept across updates
    // fact is one item of plain text, not a control: a quiet label, the value, and a quiet note after it (spec 064 AC12)
    const fact = (key, label, value, title = "", note = "") => {
      let f = facts.get(key);
      if (!f) {
        f = { c: el("span", "fact"), v: el("span"), n: el("span", "l") };
        if (label) f.c.append(el("span", "l", `${label} `));
        f.c.append(f.v, f.n);
        facts.set(key, f);
      }
      setText(f.v, value);
      setText(f.n, note && ` · ${note}`);
      if (f.c.title !== title) f.c.title = title;
      return f.c;
    };

    const kpis = el("div", "kpis");
    const kpi = (label, tab) => {
      const k = tab ? button("kpi", undefined, () => side.select(tab, true)) : el("div", "kpi");
      const v = el("span", "v");
      const s = el("span", "s");
      k.append(el("span", "l", label), v, s);
      kpis.append(k);
      return { v, s };
    };
    const timeK = kpi("Time");
    // Files, Commands and Sites are tabs below with their counts and lines (027 C4)
    const ctxK = kpi("Context", "context");
    ctxK.s.textContent = "tokens in the last call";

    // main and subagents apart (spec 070); the other tiles keep the session's totals. It is
    // built only for a session with subagents, and its lines are one each, so it is never
    // taller than its neighbours
    let splitTile = null;
    // the line holds the time and the cost, which fit a narrow tile; its hover has the calls and
    // what the cost leaves out
    const splitLine = (name, t = {}) => {
      const cost = totalCost((t.tokens || {}).cost);
      const text = `${name} ${dur(t.run_ms)} · ${cost.text === "—" ? "cost unknown" : cost.text}`;
      return { text, title: [`${text} · ${plural(t.calls, "call")}`, cost.title].filter(Boolean).join("\n") };
    };
    function updateSplit(split) {
      const base = [...kpis.children].filter((c) => !splitTile || c !== splitTile.k);
      if (split && !splitTile) {
        const k = button("kpi split", undefined, () => pickSide("agents"));
        splitTile = { k, v: el("span", "v"), main: el("span", "one"), sub: el("span", "one") };
        // both lines are one part, as in the Time tile, so no extra gap makes this one taller
        const lines = el("span", "s");
        lines.append(splitTile.main, splitTile.sub);
        k.append(el("span", "l", "Agents"), splitTile.v, lines);
      }
      if (split) {
        setText(splitTile.v, plural(split.agents, "subagent"));
        for (const [node, name, t] of [[splitTile.main, "main", split.main || {}], [splitTile.sub, "agents", split.subagents || {}]]) {
          const line = splitLine(name, t);
          setText(node, line.text);
          node.title = line.title;
        }
      }
      reconcile(kpis, split ? [...base, splitTile.k] : base);
      kpis.className = split ? "kpis has-split" : "kpis";
    }

    const attn = el("div", "attn");
    const attnUl = el("ul");
    const more = el("p", "muted-note");
    attn.append(el("h2", "", "Needs a look"), attnUl, more);
    const lookRecs = new Map(); // item key -> { li, b, ic, t, s, go, it }
    // while the session is active an empty list holds one row's place (051 #31, D33): the
    // placeholder has an item's parts, so it is as tall as the item that replaces it
    const noneLi = el("li", "none");
    {
      const row = el("div", "row");
      const ic = el("span", "ic", "·");
      ic.setAttribute("aria-hidden", "true");
      const text = el("span");
      text.append(el("span", "t", "Nothing so far"), el("span", "s", "items show here when a turn ends"));
      row.append(ic, text);
      noneLi.append(row);
    }
    // shownLook is the list shown: while a turn runs it stays as it was, so the box never moves
    // the story during a live turn; it changes once no turn runs (051 #31, D33)
    let shownLook = null;

    let exportBar = null;
    if (exporter) {
      exportBar = el("div", "export-bar");
      const b = button("btn sm", "Export", () => exporter.open(b));
      b.setAttribute("aria-haspopup", "dialog");
      exportBar.append(b);
    }
    const foot = el("div", "foot");
    const costLine = el("span", "cost");
    const sideBox = el("details", "side");
    const sideSum = el("summary");
    const sideUl = el("ul");
    sideBox.append(sideSum, sideUl, el("p", "muted small", "The client's own calls: never a turn, never counted as an error."));
    const sideRecs = new Map(); // exchange id -> { li, a, tail }
    const note = el("p", "page-note");

    function updateLook(items, active) {
      const next = new Map();
      const seen = new Map();
      for (const it of items) {
        // the target names an item; a repeated target gets a counter
        let key = JSON.stringify(it.target || {});
        const n = seen.get(key) || 0;
        seen.set(key, n + 1);
        if (n) key += `#${n}`;
        let r = lookRecs.get(key);
        if (!r) {
          r = { li: el("li"), ic: el("span", "ic"), t: el("span", "t"), s: el("span", "s"), go: el("span", "go"), it };
          r.b = button("", undefined, () => open(r.it.target, r.b));
          r.ic.setAttribute("aria-hidden", "true");
          const text = el("span");
          text.append(r.t, r.s);
          r.b.append(r.ic, text, r.go);
          r.li.append(r.b);
        }
        r.it = it;
        if (r.li.className !== (it.tone || "")) r.li.className = it.tone || "";
        setText(r.ic, it.glyph ?? "");
        setText(r.t, it.title ?? "");
        setText(r.s, it.sub ?? "");
        setText(r.go, `${it.go} →`);
        next.set(key, r);
      }
      lookRecs.clear();
      for (const [k, r] of next) lookRecs.set(k, r);
      reconcile(attnUl, next.size || !active ? [...next.values()].map((r) => r.li) : [noneLi]);
    }

    function updateSide(calls) {
      const next = new Map();
      for (const s of calls) {
        const key = String(s.exchange_id ?? s.n);
        let r = sideRecs.get(key);
        if (!r) {
          const a = el("a", "linkish");
          r = { li: el("li"), a, tail: el("span", "muted") };
          if (ctx.noteOpener) a.addEventListener("click", () => ctx.noteOpener(a));
          r.li.append(r.a, r.tail);
        }
        setText(r.a, `#${s.n} ${s.name}`);
        const href = ctx.callHref ? ctx.callHref(s.exchange_id) : "#";
        if (r.a.href !== href) r.a.href = href;
        setText(r.tail, ` ${when(s.at)} · ${dur(s.dur_ms ?? 0)} · ${s.status}${s.agent ? ` · ${s.agent}` : ""}`);
        next.set(key, r);
      }
      sideRecs.clear();
      for (const [k, r] of next) sideRecs.set(k, r);
      setText(sideSum, plural(calls.length, "side call"));
      reconcile(sideUl, [...next.values()].map((r) => r.li));
    }

    function update() {
      const o = view.overview || {};
      const st = o.status || { glyph: "", word: "" };
      const active = st.word === "active";
      setText(pill, `${st.glyph} ${st.word}`);
      setText(h1, shownTitle(o.title));

      const chips = [];
      if (o.from) chips.push(fact("time", "", span(o.from, o.to)));
      if (o.folder) chips.push(fact("folder", "Folder", o.folder, o.folder_full || o.folder));
      // the account (spec 064): a named folder stays visible beside its name (AC2)
      const acct = o.account;
      if (acct && acct.label) {
        chips.push(fact("account", "Account", acct.label, acct.folder_full || acct.folder || "", acct.name ? acct.folder : ""));
        // the server's label is "org 2b551a": its first word is the chip's label
        for (const org of acct.orgs || []) chips.push(fact(`org ${org}`, "Org", org.replace(/^org /, "")));
      }
      // each turn carries its model chip; the summary names models only when there were several
      if ((o.models || []).length > 1) chips.push(fact("models", "Models", o.models.join(", ")));
      chips.push(fact("client", "Client", o.client || "", `session ${o.key || ""}`));
      reconcile(meta, chips);

      const time = o.time || {};
      setText(timeK.v, dur(time.clock_ms ?? 0));
      setText(timeK.s, `model ${dur(time.model_ms ?? 0)} · tools ${dur(time.tool_ms ?? 0)} · waiting ${dur(time.wait_ms ?? 0)} · between turns ${dur(time.between_ms ?? 0)}`);
      setText(ctxK.v, num((o.context || {}).last));
      updateSplit(o.split);

      const running = (view.turns || []).some((t) => t.running);
      if (!shownLook || !running) shownLook = { items: o.needs_look || [], more: o.more_look || 0 };
      const items = shownLook.items;
      updateLook(items, active);
      // while the session runs, the "and N more" line keeps its place even when empty, so it
      // appearing does not push the story down (spec 051); an ended session has no such line
      if (shownLook.more) {
        more.className = "muted-note";
        setText(more, `and ${shownLook.more} more`);
      } else {
        more.className = "muted-note hold";
        setText(more, " ");
      }
      reconcile(attn, active || shownLook.more ? [attn.children[0], attnUl, more] : [attn.children[0], attnUl]);

      // the token counts are in the Context tab (027 C4); the cost and side calls stay here
      const cost = totalCost((o.tokens || {}).cost);
      const footKids = [];
      // no cost to state ("—") means no line
      if (cost.text !== "—") {
        setText(costLine, `${LABEL_LONG} cost: ${cost.text}`);
        costLine.title = `${cost.title}\nSide calls included.`;
        footKids.push(costLine);
      }
      const sideCalls = view.side_calls || [];
      if (sideCalls.length) {
        updateSide(sideCalls);
        footKids.push(sideBox);
      }
      reconcile(foot, footKids);
      if (o.empty) setText(note, o.empty);

      // the badge is for a session still running; an ended one says nothing
      const want = [];
      if (active) want.push(pill);
      want.push(trail, h1, meta);
      if (exportBar) want.push(exportBar);
      want.push(kpis);
      if (items.length || active) want.push(attn);
      if (footKids.length) want.push(foot);
      if (o.empty) want.push(note);
      reconcile(box, want);
    }
    return { box, update, timeV: timeK.v };
  }

  // drawStory updates the story by key: a turn whose hash is unchanged keeps its element,
  // a changed turn's element is patched in place (header, unchanged prompt, answer and
  // chips kept), so a live update never rebuilds the timeline (AC12) or flickers (051).
  let hero = null;
  function drawStory() {
    const next = new Map();
    const nextBtw = new Map();
    const between = new Map();
    for (const b of view.between || []) between.set(b.after, b);
    // the story runs newest first (027 C8): it is built oldest first, as the server sends it,
    // so each between-turns entry sits between the right two turns, then read backwards
    const seq = [];
    if (!hero) {
      hero = createHero();
      heroSlot.replaceChildren(hero.box);
    }
    hero.update();
    const btw = (after) => {
      const b = between.get(after);
      if (!b) return;
      const sig = JSON.stringify(b);
      let k = btwEls.get(after);
      if (!k || k.sig !== sig) k = { sig, node: betweenNode(b, storyCtx) };
      nextBtw.set(after, k);
      seq.push(k.node);
    };
    btw(0);
    for (const t of view.turns || []) {
      let k = turnEls.get(t.n);
      if (!k) k = { hash: t.hash, node: turnNode(t, storyCtx) };
      else if (k.hash !== t.hash) {
        updateTurn(k.node, t, storyCtx);
        k = { hash: t.hash, node: k.node };
      }
      next.set(t.n, k);
      seq.push(k.node);
      if (t.n > 0) btw(t.n);
    }
    if (!hasAgents()) mode = "main";
    else if (mode === "agents") buildAgents();
    if (agentsBox && mode !== "agents") agentsBox.update(view);
    const want = [storyBar, status, ...seq.reverse(), ...(agentsBox && hasAgents() ? [agentsBox.el] : [])];
    showMode();
    turnEls.clear();
    for (const [n, k] of next) turnEls.set(n, k);
    btwEls.clear();
    for (const [n, k] of nextBtw) btwEls.set(n, k);
    reconcile(story, want);
  }

  // the page scrolls: the newest turn is at the top (027 C8), so a live session follows it
  // when the window was at the top
  const pageEl = () => globalThis.document && globalThis.document.scrollingElement;
  const atTop = () => {
    const p = pageEl();
    return Boolean(p) && typeof p.scrollTop === "number" && p.scrollTop <= 8;
  };

  // The clocks advance only when new data is stored, so a long final answer froze them
  // (051 #31, D34). While a turn runs, its clock, its turn-list line and the session's Time
  // tick here, once a second, from the last value the server sent: base + time since that
  // value arrived, in this browser's clock, so the server's clock never has to agree. A
  // ticking value never goes back until the turn ends; then the server's numbers show.
  const ticking = new Map(); // "turn:N" or "session" -> { base, at, shown }
  let tickTimer = null;
  const tickValue = (key, serverMs, now) => {
    let r = ticking.get(key);
    if (!r || r.base !== serverMs) {
      r = { base: serverMs, at: now, shown: Math.max(serverMs, r ? r.shown : 0) };
      ticking.set(key, r);
    }
    r.shown = Math.max(r.shown, r.base + (now - r.at));
    return r.shown;
  };
  function tickClocks() {
    if (tickTimer) clearTimeout(tickTimer);
    tickTimer = null;
    const running = (view && view.turns ? view.turns : []).filter((t) => t.running);
    // a page that left the document stops ticking
    if (!running.length || page.el.isConnected === false) {
      ticking.clear();
      return;
    }
    const now = Date.now();
    const keep = new Set(["session"]);
    for (const t of running) {
      const key = `turn:${t.n}`;
      keep.add(key);
      if (t.hooks_only) continue;
      const text = dur(tickValue(key, t.clock_ms ?? 0, now));
      const k = turnEls.get(t.n);
      const node = k && turnClock(k.node);
      if (node && node.textContent !== text) node.textContent = text;
      const rail = railClocks.get(t.n);
      if (rail && rail.textContent !== text) rail.textContent = text;
    }
    for (const key of [...ticking.keys()]) if (!keep.has(key)) ticking.delete(key);
    const st = ((view.overview || {}).time || {}).clock_ms ?? 0;
    const text = dur(tickValue("session", st, now));
    if (hero && hero.timeV.textContent !== text) hero.timeV.textContent = text;
    tickTimer = setTimeout(tickClocks, 1000);
  }

  page.setView = (next) => {
    const follow = view !== null && atTop();
    view = next;
    release();
    if (!hasAgents()) mode = "main";
    drawTurnList();
    drawStory();
    tickClocks();
    side.update(view);
    dialog.update(view);
    if (follow) pageEl().scrollTop = 0;
    onScroll();
  };
  page.applyEvent = (ev) => page.setView(mergeView(view, ev));
  // Until the view arrives the overview's place is held and the tabs are not drawn: how tall
  // the overview will be is not known yet, and drawn now it would push them down (spec 066).
  let waiting = null;
  const hold = (text) => {
    if (!waiting) {
      waiting = waitingOverview(Boolean(exporter));
      heroSlot.replaceChildren(waiting.box);
      side.el.hidden = true;
    }
    setText(waiting.label, text || "Loading the session…");
  };
  const release = () => {
    if (!waiting) return;
    waiting = null;
    heroSlot.replaceChildren();
    side.el.hidden = false;
  };
  // railNote replaces the rail's loading item with a note when no view is coming
  const railNote = (text) => {
    tocList.replaceChildren(el("li", "muted", text));
    tocSub.textContent = "";
  };
  page.setStatus = (text, kind = "note") => {
    status.replaceChildren();
    // a note while the page waits ("building session…") takes the loading line's place
    if (!view && kind !== "error") {
      hold(text);
      return;
    }
    if (text) status.append(el("p", `page-note${kind === "error" ? " error" : ""}`, text));
    if (!view) {
      release();
      railNote("Turns not loaded.");
      reconcile(story, [status]);
    }
  };
  // setMissing says the session does not exist: a note with a way back, and no waiting card
  // or rail skeleton left on the page
  page.setMissing = () => {
    status.replaceChildren();
    const note = el("p", "page-note error", "Session not found. ");
    const back = el("a", "", "Back to the sessions list");
    back.href = "#/";
    note.append(back);
    status.append(note);
    if (!view) {
      release();
      railNote("No turns.");
      reconcile(story, [status]);
    }
  };
  page.moveTurn = (delta) => select(current + delta);
  page.dialogOpen = () => dialog.isOpen() || (exporter ? exporter.isOpen() : false);
  page.exporter = exporter;
  page.turnHeading = () => {
    const e = entries[current];
    const node = e && globalThis.document.getElementById ? globalThis.document.getElementById(e.id) : null;
    return node && typeof node.querySelector === "function" ? node.querySelector("h2") : null;
  };
  page.open = open;
  page.place = place;
  page.side = side;
  page.dialog = dialog;
  page.entries = () => entries;
  page.current = () => current;
  const turnsWait = el("li");
  turnsWait.append(skeleton("Loading turns…", 6, "rows"));
  tocList.replaceChildren(turnsWait);
  page.setStatus("");
  return page;
}
