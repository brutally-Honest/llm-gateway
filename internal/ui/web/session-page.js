import { button, dur, el, exact, num, plural, reconcile, skeleton, span, tokens } from "./fmt.js";
import { LABEL_LONG, totalCost } from "./cost.js";
import { createDialog } from "./dialog.js";
import { createExportDialog } from "./export-dialog.js";
import { TERMS, agentName, clientName, shownTitle, termHelp, worded } from "./terms.js";
import { chip, failedBox, focusable, lookChips, segment, stateBox, strip, titleRow } from "./parts.js";
import { breadcrumb } from "./route.js";
import { createSideCard } from "./side-card.js";
import { agentSwitch, agentTree, createAgentsBox, startedBy } from "./agents-view.js";
import { createToolsTab } from "./tools-tab.js";
import { betweenNode, failedCount, reveal, setTextMode, textMode, turnClock, turnNode, turnTitle, updateTurn } from "./story.js";

// The session page (spec 016, laid out as chapters in 027 C4, redrawn in 073): the title with
// Export, one quiet line, a strip of the session's numbers whose "Needs a look" opens its list
// in place, then the turn list beside the tabs Story · Files · Commands · Sites · Tools ·
// Context, the story being the turns as cards; one details dialog. It renders the server's view
// (GET /api/sessions/{id}/view and the stream's view events) and computes nothing: every count,
// time, label and place comes from the view.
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

// lookGo is the one action of a "Needs a look" row: what opens in the dialog says "Open",
// what is a place in the story says where it goes.
const OPENS = new Set(["tool", "file", "site", "call"]);
const lookGo = (t = {}) => (OPENS.has(t.kind) ? "Open" : t.turn ? `Go to turn ${t.turn}` : "Show");

// splitLine is the main agent's or the subagents' share in words.
const splitLine = (name, t = {}) => {
  const cost = totalCost((t.tokens || {}).cost);
  return `${name}: ${dur(t.run_ms)} · ${plural(t.calls, "model call")} · ${cost.text === "—" ? "cost unknown" : cost.text}`;
};

// waiting holds the page's place until the view arrives (spec 066): grey shapes of the size of
// the quiet line, the strip, the turn list and one card. They are nodes of their own, never
// filled in later, so nothing that was on screen moves.
function waiting() {
  const box = el("div", "sp-wait");
  const bar = (cls) => {
    const b = el("div", `skel ${cls}`);
    b.setAttribute("aria-hidden", "true");
    return b;
  };
  const line = el("p", "qline");
  line.append(bar("w-line"));
  const nums = strip("Session totals");
  nums.set(["cost", "look", "time", "prompts", "context"].map((key) => ({ key, loading: true, value: "", label: "", cls: key === "cost" ? "first" : key })));
  const cols = el("div", "cols");
  const toc = el("div", "toc");
  const turns = skeleton("Loading turns…", 8, "rows");
  toc.append(bar("w-head"), turns);
  const main = el("div", "storycol");
  main.append(bar("w-head"), bar("w-card"));
  cols.append(toc, main);
  box.append(line, nums.el, cols);
  return box;
}

// createSessionPage builds the page once; setView(view) and applyEvent(event) redraw it.
// ctx: { sessionId, callHref(exchangeId), loadTool(id), loadDiff(id), loadContent(id),
// noteOpener(node), openCall(exchangeId, opener), loadTools(), loadAccounts() } — callHref
// links a model call to the call details dialog (spec 017 AC5); loadAccounts resolves to the
// names of the accounts the gateway knows.
export function createSessionPage(ctx = {}) {
  const root = el("div", "page session-page");
  // Export (spec 060): without a session id there is nothing to export and no button
  const exporter = ctx.sessionId ? createExportDialog({ sessionId: ctx.sessionId }) : null;
  let exportBtn = null;
  if (exporter) {
    exportBtn = button("btn", "Export", () => exporter.open(exportBtn));
    exportBtn.setAttribute("aria-haspopup", "dialog");
    exportBtn.hidden = true; // shown with the view, so a long title arriving moves no button
  }
  const title = titleRow({ trail: breadcrumb({ name: "session" }), right: exportBtn });
  const marks = el("span", "title-marks");
  if (exportBtn) title.el.insertBefore(marks, title.el.children[title.el.children.length - 1]);
  else title.el.append(marks);
  const loadingWord = el("span", "loading-word", "Loading the session…");
  loadingWord.setAttribute("role", "status");
  title.h1.replaceChildren(loadingWord);

  const hold = waiting();
  const content = el("div", "sp-body");
  content.hidden = true;
  const quiet = el("p", "qline");
  // where the session's answers come from, and why some are missing (076): an app session's alone
  const from = el("p", "source-note");
  const trouble = el("p", "source-trouble");
  from.hidden = trouble.hidden = true;
  const nums = strip("Session totals");
  const lookList = el("ul", "look-list");
  lookList.id = "look-list";
  lookList.setAttribute("aria-label", "Needs a look");
  lookList.hidden = true;

  const cols = el("div", "cols");
  const toc = el("nav", "toc");
  toc.setAttribute("aria-label", "Turns");
  const tocHead = el("div", "colhead");
  const tocSub = el("span", "sub", "newest first");
  const tocTitle = el("h2", "sr-only", "Turns");
  // Main agent | Subagents (spec 070): in the head, which keeps its height with and without it
  const headSwitch = agentSwitch((m) => pickSide(m));
  const barSwitch = agentSwitch((m) => pickSide(m));
  tocHead.append(tocTitle, headSwitch.el, tocSub);
  const tocScroll = el("div", "scroll");
  const tocList = el("ol");
  tocScroll.append(tocList);
  toc.append(tocHead, tocScroll);
  // the main column: the tabs, the story first; the page scrolls
  const storyCard = el("div", "storycol");
  const story = el("div", "story");
  story.setAttribute("role", "region");
  story.setAttribute("aria-label", "Story");
  story.tabIndex = -1;
  const status = el("div", "page-status");
  cols.append(toc, storyCard);
  content.append(quiet, from, trouble, nums.el, lookList, cols);
  const failSlot = el("div", "sp-failed");
  failSlot.hidden = true;
  root.append(title.el, hold, failSlot, content);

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
    place: (id) => goTo(id),
  });
  const tools = createToolsTab({ load: ctx.loadTools });
  // one Formatted / Raw switch for every prompt and answer in the story (027 C4), at the tab
  // row's end; on the other tabs it is out of sight and keeps its room
  const modes = segment({
    label: "Prompts and answers: formatted or raw",
    options: [{ value: "preview", text: "Formatted" }, { value: "raw", text: "Raw" }],
    value: textMode(),
    onPick: setTextMode,
    small: true,
  });
  for (const m of ["preview", "raw"]) modes.option(m).dataset.mode = m;
  // the story is the first tab, with no count: the turn list says how many turns (027 C4)
  const side = createSideCard({
    open: (key, opener) => dialog.open(key, opener),
    callHref: ctx.callHref,
    noteOpener: ctx.noteOpener,
    showTurn: (n) => showTurn(n),
    place: (id) => goTo(id),
    onSelect: () => showCurrent(),
    tools,
    end: modes.el,
    lead: { id: "story", label: "Story", count: () => null, el: story },
  });
  // the second Main agent | Subagents switch is for a window too narrow for the turn list
  const storyBar = el("div", "story-bar");
  storyBar.append(barSwitch.el);
  storyCard.append(side.el);
  root.append(dialog.el);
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
    severalModels: () => (((view || {}).overview || {}).models || []).length > 1,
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
    const what = mode === "agents" ? "Subagents" : "Turns";
    toc.setAttribute("aria-label", what);
    if (tocTitle.textContent !== what) tocTitle.textContent = what;
    tocSub.hidden = mode === "agents";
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
  // goTo is place for a control that is gone or hidden once the story shows: the row's own
  // control takes the focus, else the turn's heading.
  function goTo(id) {
    if (!place(id)) return;
    const row = globalThis.document.getElementById(id);
    let turn = null;
    for (let n = row; n && !turn; n = n.parentNode) turn = [...turnEls.values()].find((k) => k.node === n) || null;
    const to = focusable(row) || (turn && turnTitle(turn.node));
    if (to) to.focus({ preventScroll: true });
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

  // showCurrent scrolls the turn list, and nothing else, until the current entry is in it: the
  // list has less room on the other tabs than beside the story.
  function showCurrent() {
    const b = (entries[current] || {}).button;
    if (!b || typeof b.getBoundingClientRect !== "function") return;
    const [row, box] = [b.getBoundingClientRect(), tocScroll.getBoundingClientRect()];
    const end = Math.min(box.bottom, globalThis.innerHeight || box.bottom); // a long tab's list can end below the window
    if (row.top < box.top) tocScroll.scrollTop -= box.top - row.top;
    else if (row.bottom > end) tocScroll.scrollTop += row.bottom - end;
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
      const c = t.counts || {};
      // what a row does not show is read out, and in the row's hover
      const more = [];
      if (t.background) more.push("background task");
      if (c.changed) more.push(`${plural(c.changed, "file")} changed`);
      for (const word of more) meta.append(el("span", "sr-only", word));
      // marks, not words, so a row's prompt keeps the same room as its neighbours'; the words
      // are the mark's name and tooltip (027 C7a)
      const mark = (cls, glyph, word) => {
        const m = el("span", cls, glyph);
        m.title = word;
        m.setAttribute("aria-label", word);
        meta.append(m);
      };
      const failed = failedCount(t);
      if (failed) mark("bad", "✗", `${failed} failed`);
      if (t.end) mark(t.end.word === "ended by error" ? "bad" : "ok", t.end.glyph, t.end.word);
      const unknown = command && !(t.steps || []).length;
      const sentWith = promptSentWith(t, view.turns);
      const turnTime = el("span", "tm", t.calls_unread ? "not known yet" : t.hooks_only ? "no model calls" : sentWith ? "before this prompt" : unknown ? "not reported" : dur(t.clock_ms ?? 0));
      if (sentWith) turnTime.title = `It reached the agent together with turn ${sentWith.n}`;
      if (t.calls_unread) turnTime.title = "Its model calls are not read yet.";
      else if (t.hooks_only) turnTime.title = termHelp("turn-no-calls");
      else if (t.running) railClocks.set(t.n, turnTime);
      meta.append(turnTime);
      const prompt = el("span", "p", t.title || t.prompt || "(no prompt text)");
      prompt.title = prompt.textContent; // the line is cut where the list is narrow (spec 068)
      if (command) {
        // a ! row's own mark, before the command itself
        const sign = el("span", "cmd-sign", "!");
        sign.setAttribute("aria-label", "Your ! command");
        prompt.textContent = "";
        prompt.append(sign, ` ${String(t.title || "").replace(/^! ?/, "")}`);
      }
      if (more.length) b.title = more.join(" · ");
      b.append(el("span", "n", t.n ? String(t.n) : "·"), prompt, meta);
    }
    for (const { agent: a, starter } of mode === "agents" ? agentTree(view.agents || []) : []) {
      const b = entry(`agent-${a.id}`, starter ? "toc-item two" : "toc-item", () => agentsBox.open(a.id));
      const state = a.state || { glyph: "·", word: "" };
      const sign = el("span", { failed: "n bad", running: "n ok" }[state.word] || "n", state.glyph);
      sign.title = state.word;
      sign.setAttribute("aria-label", state.word);
      const name = el("span", "p", agentName(a.name));
      name.title = agentName(a.name);
      const meta = el("span", "m");
      meta.append(el("span", "tm", dur((a.totals || {}).run_ms)));
      const words = el("span", "pp");
      words.append(name);
      if (starter) {
        const by = el("span", "p by", startedBy(starter));
        by.title = by.textContent;
        words.append(by);
      }
      b.append(sign, words, meta);
    }
    entries = next;
    tocList.replaceChildren(...items);
    if (current >= entries.length) current = Math.max(0, entries.length - 1);
    entries.forEach((e, j) => e.button.setAttribute("aria-current", String(j === current)));
    // the list is drawn anew: the entry that held the focus gets it back
    const again = held && entries.find((e) => e.id === held.id);
    if (again && typeof again.button.focus === "function") again.button.focus({ preventScroll: true });
  }

  // The title row, the quiet line, the strip and the "Needs a look" list are kept and written
  // into (spec 051): a live update must not remove and re-create them, which flickers, shifts
  // the page and loses the focus.
  const setText = (node, text) => {
    if (node.textContent !== text) node.textContent = text;
  };
  const facts = new Map(); // key -> the item of one fact of the quiet line
  const fact = (key, value, hover = "") => {
    let f = facts.get(key);
    if (!f) {
      f = el("span", `fact f-${key}`);
      facts.set(key, f);
    }
    setText(f, value);
    if (f.title !== hover) f.title = hover;
    return f;
  };

  // The account is shown only when the gateway knows more than one (073 AC16). The view names
  // this session's alone, so the list of them is asked for once, after the first paint; the
  // account is the line's last fact, so arriving late it moves nothing.
  let accounts = null;
  let asked = false;
  function askAccounts() {
    if (asked || !ctx.loadAccounts) return;
    asked = true;
    Promise.resolve().then(ctx.loadAccounts).then((list) => {
      accounts = (list || []).filter((n) => n && n !== "unknown");
      drawQuiet();
    }, () => {
      asked = false; // asked again with the next view
    });
  }
  function drawQuiet() {
    const o = view.overview || {};
    const items = [];
    if (o.from) items.push(fact("time", span(o.from, o.to), [exact(o.from), exact(o.to)].filter(Boolean).join(" to ")));
    if (o.folder) items.push(fact("folder", o.folder, o.folder_full || o.folder));
    const models = o.models || [];
    if (models.length) items.push(fact("models", models.length > 1 ? `${models[0]} and ${num(models.length - 1)} more` : models[0], models.join("\n")));
    const acct = o.account || {};
    const orgs = (acct.orgs || []).join(", ");
    // with the version its session file names, when there is one (076)
    if (o.client) items.push(fact("client", [clientName(o.client), o.client_version].filter(Boolean).join(" "), [`session ${o.key || ""}`, orgs].filter(Boolean).join("\n")));
    if (acct.label && acct.label !== "unknown") {
      askAccounts();
      // the account (spec 064): a named folder stays reachable beside its name (AC2)
      if (accounts && accounts.length > 1) items.push(fact("account", acct.label, [acct.folder_full || acct.folder, orgs].filter(Boolean).join("\n")));
    }
    reconcile(quiet, items);
    for (const [line, text] of [[from, o.source_note || ""], [trouble, o.source_trouble || ""]]) {
      setText(line, text);
      if (line.hidden !== !text) line.hidden = !text;
    }
  }

  const activeMark = chip("ok", "Active", { glyph: "●", title: TERMS.active.text });
  const noCallsMark = chip("", "No model calls", { title: termHelp("no-model-calls") });
  function drawTitle() {
    const o = view.overview || {};
    const name = shownTitle(o.title, o.client) || "Session";
    loadingWord.remove();
    setText(title.h1, name);
    if (title.h1.title !== name) title.h1.title = name;
    const want = [];
    if ((o.status || {}).word === "active") want.push(activeMark);
    if (o.calls === 0 && !o.source && (view.turns || []).length) want.push(noCallsMark);
    reconcile(marks, want);
  }

  // shownLook is the list shown: while a turn runs it stays as it was, so nothing moves under
  // the reader during a live turn; it changes once no turn runs (051 #31, D33)
  let shownLook = null;
  let lookOpen = false;
  let lookMark = null; // { sig, node }: the strip's chips
  const lookRecs = new Map(); // item key -> { li, ic, t, s, go, it }
  const moreLi = el("li", "more muted");
  function drawLook() {
    const next = new Map();
    const seen = new Map();
    for (const it of shownLook.items) {
      // the target names an item; a repeated target gets a counter
      let key = JSON.stringify(it.target || {});
      const n = seen.get(key) || 0;
      seen.set(key, n + 1);
      if (n) key += `#${n}`;
      let r = lookRecs.get(key);
      if (!r) {
        r = { li: el("li"), ic: el("span", "ic"), t: el("b", "lt"), s: el("span", "s"), it };
        r.go = button("linkish go", "", () => open(r.it.target, r.go));
        r.ic.setAttribute("aria-hidden", "true");
        const text = el("span", "tx-l");
        text.append(r.t, " ", r.s);
        r.li.append(r.ic, text, r.go);
      }
      r.it = it;
      if (r.li.className !== (it.tone || "")) r.li.className = it.tone || "";
      setText(r.ic, it.tone === "bad" ? "✗" : "!");
      setText(r.t, worded(it.title ?? ""));
      setText(r.s, worded(it.sub ?? ""));
      r.li.title = `${worded(it.title ?? "")}\n${worded(it.sub ?? "")}`;
      setText(r.go, lookGo(it.target));
      next.set(key, r);
    }
    lookRecs.clear();
    for (const [k, r] of next) lookRecs.set(k, r);
    if (shownLook.more) setText(moreLi, `and ${shownLook.more} more`);
    reconcile(lookList, [...[...next.values()].map((r) => r.li), ...(shownLook.more ? [moreLi] : [])]);
  }
  function toggleLook() {
    lookOpen = !lookOpen;
    drawStrip();
    tickClocks();
  }

  // timeValue holds the session's clock, which ticks while a turn runs
  const timeValue = el("span");
  function drawStrip() {
    const o = view.overview || {};
    const items = [];
    const cost = totalCost((o.tokens || {}).cost);
    const noCalls = o.calls === 0;
    items.push({ key: "cost", cls: "first", value: noCalls ? "—" : cost.text, label: `${LABEL_LONG} cost`, title: noCalls ? (o.source ? "Its model calls are not read, so no cost is known." : "No model calls, so no cost is known.") : `${cost.title}\nSide calls included.` });

    const sig = JSON.stringify(shownLook.kinds);
    if (!lookMark || lookMark.sig !== sig) lookMark = { sig, node: lookChips(shownLook.kinds) };
    const any = shownLook.items.length > 0;
    if (!any) lookOpen = false;
    items.push({
      key: "look", cls: any ? "look-fact" : "look-fact none", value: any ? lookMark.node || num(shownLook.items.length) : "nothing to check",
      label: any ? `Needs a look ${lookOpen ? "▴" : "▾"}` : "Needs a look",
      onClick: any ? toggleLook : null, expanded: any ? lookOpen : undefined, controls: any ? "look-list" : undefined,
    });
    lookList.hidden = !lookOpen;
    drawLook();

    const time = o.time || {};
    timeValue.textContent = dur(time.clock_ms ?? 0);
    items.push({ key: "time", cls: "time", value: timeValue, label: "time", title: `model ${dur(time.model_ms ?? 0)} · tools ${dur(time.tool_ms ?? 0)} · waiting ${dur(time.wait_ms ?? 0)} · between turns ${dur(time.between_ms ?? 0)}` });

    // a background task's turn is no prompt the user typed (018)
    const prompts = o.prompts !== undefined || o.user_commands ? o.prompts || 0 : (view.turns || []).filter((t) => t.n > 0 && !t.background).length;
    const commands = o.user_commands ? ` · ${plural(o.user_commands, "! command")}` : "";
    items.push({ key: "prompts", cls: "prompts", value: num(prompts), label: `${prompts === 1 ? "prompt" : "prompts"}${commands}` });

    if (hasAgents()) {
      const split = o.split || {};
      const n = split.agents ?? view.agents.length;
      const sub = totalCost(((split.subagents || {}).tokens || {}).cost);
      items.push({
        key: "subagents", cls: "subagents", value: num(n), label: `${n === 1 ? "subagent" : "subagents"}${sub.text === "—" ? "" : ` · ${sub.text}`}`,
        title: o.split ? [splitLine("main agent", split.main), splitLine("subagents", split.subagents), sub.title].filter(Boolean).join("\n") : "",
        onClick: () => pickSide("agents"),
      });
    }
    const last = (o.context || {}).last;
    items.push({ key: "context", cls: "context", value: tokens(last), label: "tokens of context, last call", title: last === null || last === undefined ? "" : `${num(last)} tokens`, onClick: () => side.select("context", true) });
    nums.set(items);
  }

  function drawTop() {
    const o = view.overview || {};
    const running = (view.turns || []).some((t) => t.running);
    if (!shownLook || !running) shownLook = { items: o.needs_look || [], more: o.more_look || 0, kinds: o.look_kinds || [] };
    drawTitle();
    drawQuiet();
    drawStrip();
  }

  // drawStory updates the story by key: a turn whose hash is unchanged keeps its element,
  // a changed turn's element is patched in place (header, unchanged prompt, answer and
  // chips kept), so a live update never rebuilds the timeline (AC12) or flickers (051).
  const emptyNote = el("p", "page-note");
  function drawStory() {
    const next = new Map();
    const nextBtw = new Map();
    const between = new Map();
    for (const b of view.between || []) between.set(b.after, b);
    // the story runs newest first (027 C8): it is built oldest first, as the server sends it,
    // so each between-turns entry sits between the right two turns, then read backwards
    const seq = [];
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
    const empty = (view.overview || {}).empty;
    if (empty) emptyNote.textContent = worded(empty);
    const want = [storyBar, status, ...(empty ? [emptyNote] : []), ...seq.reverse(), ...(agentsBox && hasAgents() ? [agentsBox.el] : [])];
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
    if (timeValue.textContent !== text) timeValue.textContent = text;
    tickTimer = setTimeout(tickClocks, 1000);
  }

  // Until the view arrives the grey shapes hold the page. release takes them away; the parts
  // that were hidden are new to the screen, so showing them moves nothing (spec 066).
  let held = true;
  const release = () => {
    if (!held) return;
    held = false;
    hold.remove();
  };
  const showContent = () => {
    release();
    failSlot.hidden = true;
    content.hidden = false;
    if (exportBtn) exportBtn.hidden = false;
  };
  page.setView = (next) => {
    const follow = view !== null && atTop();
    view = next;
    showContent();
    if (!hasAgents()) mode = "main";
    drawTurnList();
    drawStory();
    drawTop();
    tickClocks();
    side.update(view);
    dialog.update(view);
    if (follow) pageEl().scrollTop = 0;
    onScroll();
  };
  page.applyEvent = (ev) => page.setView(mergeView(view, ev));
  // instead shows one state box where the page's content would be: no tabs and no turn list
  const instead = (box, name) => {
    release();
    content.hidden = true;
    if (exportBtn) exportBtn.hidden = true;
    loadingWord.remove();
    title.h1.textContent = name;
    failSlot.replaceChildren(box);
    failSlot.hidden = false;
  };
  // setFailed says the view could not be read; retry, when given, reads it again
  page.setFailed = (err, retry) => {
    if (view) {
      page.setStatus(err.message, "error");
      return;
    }
    instead(failedBox("this session", err, retry && (() => {
      // the grey shapes again, in new nodes
      failSlot.hidden = true;
      title.h1.replaceChildren(loadingWord);
      loadingWord.textContent = "Loading the session…";
      retry();
    })), "Session");
  };
  page.setStatus = (text, kind = "note") => {
    status.replaceChildren();
    if (!view) {
      // a note while the page waits ("building session…") takes the loading line's place
      if (kind === "error") page.setFailed({ message: text, status: 1 });
      else loadingWord.textContent = text || "Loading the session…";
      return;
    }
    if (text) status.append(el("p", `page-note${kind === "error" ? " error" : ""}`, text));
  };
  // setMissing says the session does not exist, with a way back
  page.setMissing = () => {
    const box = stateBox({ title: "This session is not here", text: "A cleanup may have deleted it, or the address is wrong.", action: { text: "All sessions", href: "#/" } });
    view = null;
    instead(box, "Session");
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
  return page;
}
