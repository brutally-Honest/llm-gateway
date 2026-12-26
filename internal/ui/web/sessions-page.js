import { timeElement } from "./entries.js";
import { FILTERS } from "./filters.js";
import { bytes, dur, plural } from "./fmt.js";
import { LABEL, explain, totalCost } from "./cost.js";
import { termHelp } from "./terms.js";
import { groupBytes, groupHost, groupLabel, hiddenNote, visibleGroups } from "./unassigned-groups.js";
import { createExportDialog, EXPORT_MAX } from "./export-dialog.js";
import { RANGES, RANGE_BUTTONS, RANGE_WORDS } from "./range.js";
import { createToolsCard } from "./tools-card.js";
import { createCostsCard } from "./costs-card.js";

export const NO_TITLE = "no prompt captured";
// PENDING_TITLE is the title link's text while a row's facts are built: the placeholder bar
// is drawn over it, so it is what a screen reader reads (spec 043 AC6).
export const PENDING_TITLE = "Details loading";
const DASH = "—";

// ---- shared small builders (also used by the ungrouped and exchange views) ----

export function loadMore(data, onMore) {
  if (!data.next_after) return null;
  const b = document.createElement("button");
  b.textContent = "Load more";
  b.addEventListener("click", () => onMore());
  return b;
}

// tableWithHead builds a table whose header cells carry the same class as their
// column's values, so right-aligned numbers sit under right-aligned headers.
export function tableWithHead(columns) {
  const table = document.createElement("table");
  const thead = document.createElement("thead");
  const head = document.createElement("tr");
  for (const [label, cls, title] of columns) {
    const th = document.createElement("th");
    th.scope = "col";
    if (cls) th.className = cls;
    if (title) th.title = title;
    th.textContent = label;
    // a column with no visible header (the status icons) is still named for screen readers
    if (!label && title) th.setAttribute("aria-label", title);
    head.append(th);
  }
  thead.append(head);
  const body = document.createElement("tbody");
  table.append(thead, body);
  return { table, body };
}

export function note(cls, text) {
  const p = document.createElement("p");
  p.className = cls;
  p.textContent = text;
  return p;
}

// pageHead is a page's top, as the sessions list has it (016's theme): its title and its
// labelled counts beside it. stats is a list of [count, word] pairs; null counts are left out.
export function pageHead(title, stats = []) {
  const head = document.createElement("div");
  head.className = "sp-head";
  const h = document.createElement("h1");
  h.textContent = title;
  const line = document.createElement("p");
  line.className = "stats";
  for (const [count, word] of stats) {
    if (count === null || count === undefined) continue;
    const st = document.createElement("span");
    st.className = "stat";
    const b = document.createElement("b");
    b.textContent = String(count);
    st.append(b, ` ${word}`);
    line.append(st);
  }
  head.append(h, line);
  return head;
}

// card is a bordered list card, as the sessions list's table sits in.
export function card(...nodes) {
  const box = document.createElement("div");
  box.className = "sp-list";
  box.append(...nodes);
  return box;
}

// pageBox is a page in the sessions list's column.
export function pageBox(cls) {
  const box = document.createElement("section");
  box.className = `page ${cls}`.trim();
  return box;
}

// ---- pure row model ----

// counter shows a summed counter: "—" when no call reported it, never 0 (AC1).
export function counter(c) {
  return c && typeof c.value === "number" ? String(c.value) : DASH;
}

// statusOf names a session's status with a glyph, so colour is never the only signal; the
// glyphs are the session page's (016).
// An ordinary ended session is "ended" and the list shows no glyph for it (027 C7b); only an
// active, failed or hooks-only one does.
export function statusOf(s) {
  if (s.active) return { key: "active", glyph: "●", text: "active" };
  if (s.hooks_only) return { key: "hooks-only", glyph: "◇", text: "hooks only" };
  // a pending row cannot say failed or ended yet: a quiet placeholder, not the empty "ended" cell (spec 043 D3)
  if (s.pending) return { key: "pending", glyph: "○", text: PENDING_TITLE.toLowerCase() };
  if (toolCounts(s.tool_states).failed > 0 || (s.main_errors || 0) > 0) return { key: "failed", glyph: "✗", text: "failed" };
  return { key: "ended", glyph: "", text: "ended" };
}

// lookText lists what needs a look and of what kinds, in the server's words (spec 017 AC2),
// without a count prefix (027 C7b); "" when nothing does.
export function lookText(l) {
  const n = (l || {}).needs_look || 0;
  if (!n) return "";
  return ((l || {}).look_kinds || []).map((k) => k.words).join(", ");
}

// toolCounts is a session's tool calls (captured or hook-seen, every state) and the failed
// ones, from the server's per-state counts.
function toolCounts(states) {
  let total = 0;
  for (const v of Object.values(states || {})) if (typeof v === "number") total += v;
  return { total, failed: (states || {}).failed || 0 };
}

// rowCells is everything a list row shows, as plain words (spec 017 AC1). A hooks-only
// session has no model calls to count (E5).
export function rowCells(s) {
  const u = s.usage || {};
  const l = s.list || {};
  const models = s.models || [];
  const tools = toolCounts(s.tool_states);
  const e = s.effects || {};
  // a pending row has no has_hooks: hooks only is decided from hooks_only alone (spec 043 D15)
  const pending = Boolean(s.pending);
  const hooksOnly = Boolean(s.hooks_only) || (!pending && !s.has_calls && Boolean(s.has_hooks));
  // zero-valued parts are left out (027 C7b); a cell with nothing left shows "—"
  const nonZero = (n, one, many) => (n ? plural(n, one, many) : "");
  const mainCalls = l.main_calls ?? s.model_calls ?? 0;
  const calls = [nonZero(mainCalls, "call"), l.side_calls ? `${l.side_calls} side` : ""].filter(Boolean).join(" · ");
  const prompts = nonZero(l.prompts ?? 0, "prompt");
  const toolText = nonZero(tools.total, "tool call");
  // "!" commands and subagents (spec 070), each counted apart from the prompts and calls
  const commands = nonZero(l.user_commands ?? 0, "! command");
  const subagents = nonZero(l.subagents ?? 0, "subagent");
  const changes = [nonZero(e.changed ?? 0, "file changed", "files changed"), nonZero(l.commands ?? 0, "command"), nonZero(e.sites ?? 0, "site")].filter(Boolean).join(" · ");
  const work = [prompts, commands, hooksOnly ? "no model calls captured" : calls, toolText, subagents].filter(Boolean).join(" · ");
  // the account comes with the row's facts, so a pending row has none (spec 064); a name or a
  // folder alone would not say that it is the account
  const acct = (!pending && l.account) || {};
  return {
    account: acct.label ? `account ${acct.label}` : "",
    orgs: (acct.orgs || []).join(", "),
    hooksOnly,
    pending,
    work: work || (tools.failed ? "" : DASH),
    id: s.id,
    start: s.first_at,
    last: s.last_at || s.first_at,
    title: pending ? PENDING_TITLE : s.title || NO_TITLE,
    key: s.session_key || "",
    folder: l.folder || "",
    folderFull: l.folder_full || l.folder || "",
    model: models.length ? models[0] + (models.length > 1 ? ` +${models.length - 1}` : "") : "",
    status: statusOf(s),
    prompts,
    commands,
    subagents,
    calls: hooksOnly ? "no model calls captured" : calls,
    tools: toolText,
    failed: tools.failed,
    changes: changes || DASH,
    time: dur(l.clock_ms ?? null),
    input: hooksOnly ? DASH : counter(u.input),
    output: hooksOnly ? DASH : counter(u.output),
    cacheWrite: hooksOnly ? DASH : counter(u.cache_write),
    cacheRead: hooksOnly ? DASH : counter(u.cache_read),
    cost: hooksOnly ? { text: DASH, title: "" } : totalCost(u.cost),
    look: lookText(l),
  };
}

// compact renders a counter shown in the list as 3.7k, 94.5k or 15.1M; "—" stays "—".
// The exact value is kept for the cell's label.
export function compact(text) {
  const n = Number(text);
  if (text === DASH || text === "" || Number.isNaN(n)) return text;
  if (n < 1000) return String(n);
  if (n < 1e6) return `${(n / 1e3).toFixed(n < 1e4 ? 1 : 0)}k`;
  if (n < 1e9) return `${(n / 1e6).toFixed(1)}M`;
  return `${(n / 1e9).toFixed(1)}B`;
}

// startText is a session's start as "8:47 PM" (today), "Yesterday 7:08 PM" or
// "Nov 11, 7:12 PM" in the browser's time zone.
export function startText(iso, now = new Date()) {
  const d = new Date(iso || "");
  if (Number.isNaN(d.getTime())) return DASH;
  const time = d.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
  const day = (x) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const days = Math.round((day(now) - day(d)) / 86400000);
  if (days === 0) return time;
  if (days === 1) return `Yesterday ${time}`;
  const date = d.toLocaleDateString(undefined, { month: "short", day: "numeric", ...(d.getFullYear() !== now.getFullYear() ? { year: "numeric" } : {}) });
  return `${date}, ${time}`;
}

// unassignedRow is one unassigned connection as the list's section shows it (spec 017
// AC2): its label, the client (the harness label names one), host, bytes each way and time.
export function unassignedRow(e) {
  const a = e.attribution || null;
  const port = e.port && e.port !== 443 ? `:${e.port}` : "";
  return {
    id: e.id,
    label: a ? a.label : "unassigned",
    client: (a && a.client) || e.client || DASH,
    host: `${e.host || DASH}${port}`,
    bytes: `↑ ${bytes(e.bytes_up ?? null)} · ↓ ${bytes(e.bytes_down ?? null)}`,
    at: e.at,
  };
}

// todayCells is the totals line from /api/today, since local midnight (spec 017 AC3); 0
// for every count when nothing ran (E1).
export function todayCells(t) {
  const x = t || {};
  return {
    sessions: x.sessions ?? 0,
    calls: x.calls ?? 0,
    changed: x.changed ?? 0,
    sites: x.sites ?? 0,
    input: counter(x.input),
    output: counter(x.output),
    cost: totalCost(x.cost),
  };
}

// uncapturedText is the line under the tiles for runs that missed the gateway in the range
// (spec 051 AC21), whose place is always kept (spec 066 AC10), or "" when there is nothing to say: no answer, a count the gateway does
// not know (an install from before 051, E14), or zero runs.
export function uncapturedText(u) {
  if (!u || !u.known || !(u.count > 0)) return "";
  return `${u.count} ${u.count === 1 ? "run" : "runs"} not captured: the gateway was down`;
}

// sparkCounts is the server's per-hour counts (per-day for a range over two days, spec 051)
// and peak for one tile ("sessions" or "calls"), or null when there is nothing to draw: no
// buckets, or a peak of 0.
export function sparkCounts(t, name) {
  const h = (t && (t.daily || t.hourly)) || {};
  const counts = h[name];
  const peak = h[`peak_${name}`];
  if (!Array.isArray(counts) || counts.length === 0 || !(peak > 0)) return null;
  return { counts, peak };
}

// sparkline is a row of thin bars, one per hour (one per day for a range over two days). Heights are set by CSS from --v and
// --peak, both the server's numbers; nothing is computed here. Null when empty.
export function sparkline(spec) {
  if (!spec) return null;
  const el = document.createElement("span");
  el.className = "spark";
  el.setAttribute("aria-hidden", "true");
  el.style.setProperty("--peak", String(spec.peak));
  for (const n of spec.counts) {
    const bar = document.createElement("i");
    bar.style.setProperty("--v", String(n));
    el.append(bar);
  }
  return el;
}

// emptyHealthLine is the live line of the empty page (spec 051 AC2, AC4): what /api/health said,
// and whether calls were seen that belong to no session. health is the parsed answer, null while
// it is being read, or false when it could not be read. It never throws.
export function emptyHealthLine(health, ungroupedCount = 0, tz) {
  const seen = ungroupedCount > 0 ? " · calls were seen, but none belongs to a session yet" : "";
  if (health === null || health === undefined) return "Checking the gateway…";
  if (health === false || typeof health !== "object") return `The health check could not be read.${seen}`;
  let up = "Gateway up";
  const at = new Date(health.since);
  if (typeof health.since === "string" && !Number.isNaN(at.getTime())) {
    up += ` since ${at.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false, timeZone: tz })}`;
  }
  const lost = Number.isFinite(health.lost) ? health.lost : 0;
  const cap = health.status === "degraded" ? `capture degraded: ${lost} lost since start` : "capture ok";
  return `${up} · ${cap}${seen}`;
}

// ungroupedText is the link text under the table; "" when none exist. A first page that
// has more behind it reads "N+".
export function ungroupedText(items, next) {
  const n = items.length;
  if (n === 0) return "";
  return `${n}${next ? "+" : ""} ungrouped ${n === 1 && !next ? "exchange" : "exchanges"}`;
}

// moveSelection returns the new selected index; none selected starts at the first row.
export function moveSelection(index, delta, total) {
  if (total <= 0) return -1;
  if (index < 0) return 0;
  return Math.max(0, Math.min(total - 1, index + delta));
}

// ---- the page ----

const FILTER_LABELS = { all: "All", look: "Needs a look", active: "Active", hooks: "Hooks only" };

// PAGE_SIZE is the rows of one page; the server's default and maximum limit.
export const PAGE_SIZE = 50;

// CARDS_EVERY_MS is the least time between two live reads of the range's cards (spec 070).
export const CARDS_EVERY_MS = 30000;

// timesHidden counts how often the tab was hidden. A tab seen again reads its rows and totals
// at once, so its cards are read with their first new totals, not CARDS_EVERY_MS later.
let timesHidden = 0;
let watched = null; // the document listened to
function watchHidden() {
  if (watched === document || typeof document.addEventListener !== "function") return;
  watched = document;
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) timesHidden++;
  });
}

// pageCount is the pages an unfiltered list of total sessions has; an empty list has one.
export function pageCount(total) {
  return Math.max(1, Math.ceil((total || 0) / PAGE_SIZE));
}

function td(tr, text, cls) {
  const c = document.createElement("td");
  if (cls) c.className = cls;
  if (text !== null) c.textContent = text;
  tr.append(c);
  return c;
}

function span(cls, text) {
  const e = document.createElement("span");
  if (cls) e.className = cls;
  if (text !== undefined) e.textContent = text;
  return e;
}

// rowNode builds a session's row once; fillRow writes its values. A live update refills the
// same row, so the title link it holds, and the focus on it, stay in the page (F1).
function rowNode(id) {
  const tr = document.createElement("tr");
  tr.dataset.id = id;
  const parts = { tr, cells: [], a: document.createElement("a"), place: span("splace"), look: span("slook"), key: {} };
  parts.a.href = `#/sessions/${encodeURIComponent(id)}`;
  parts.a.className = "stitle";
  // the select box sits in its own cell, never inside the title link, so clicking it
  // cannot open the session (spec 060)
  parts.selCell = td(tr, null, "sel");
  parts.pick = document.createElement("input");
  parts.pick.type = "checkbox";
  parts.pick.className = "rowpick";
  parts.selCell.append(parts.pick);
  for (const cls of COLUMNS.map((c) => c[1])) parts.cells.push(td(tr, null, cls));
  parts.cells[2].append(parts.a, parts.place, parts.look);
  // each count an unbreakable part, " · " between them as text, so the cell wraps only at
  // the dots, as Work and Changes do (setSegments); the cost is a line of its own
  parts.tokens = [span("tok seg"), span("tok seg"), span("tok seg"), span("tok seg")];
  parts.seps = [span("", " · "), span("", " · "), span("", " · ")];
  parts.cost = span("cost");
  // the bar under the figures: input, output, cache write and cache read side by side, each as
  // wide as its own count; the numbers are already in text, so the bar is hidden from screen readers
  parts.bar = span("tokbar");
  parts.bar.setAttribute("aria-hidden", "true");
  parts.barSegs = ["in", "out", "cw", "cache"].map((k) => span(`tokseg tokseg-${k}`));
  parts.bar.append(...parts.barSegs);
  parts.cells[6].append(parts.tokens[0], parts.seps[0], parts.tokens[1], parts.seps[1], parts.tokens[2], parts.seps[2], parts.tokens[3], parts.cost, parts.bar);
  // Work: prompts, calls and tool calls as segments, then the failed tools standing out
  parts.work = span("");
  parts.failedSep = span("");
  parts.failed = span("bad seg");
  parts.cells[3].append(parts.work, parts.failedSep, parts.failed);
  return parts;
}

// setAttr writes an attribute only when it changed.
function setAttr(e, name, value) {
  if (e.attrs && e.attrs[name] === value) return;
  e.setAttribute(name, value);
}

// setText writes text only when it changed, so an unchanged cell is not touched.
function setText(e, text) {
  if (e.textContent !== text) e.textContent = text;
}

// setSegments writes "a · b · c" with each part in a span that does not break, so a cell
// that wraps does so at the dots (research D49); like setText it leaves an unchanged cell.
function setSegments(e, text) {
  if (e.textContent === text) return;
  const nodes = [];
  (text ? text.split(" · ") : []).forEach((part, i) => {
    if (i) nodes.push(" · ");
    const sp = document.createElement("span");
    sp.className = "seg";
    sp.textContent = part;
    nodes.push(sp);
  });
  e.replaceChildren(...nodes);
}

// setTitle writes the hover text only when it changed; "" shows none.
function setTitle(e, text) {
  if (e.title !== (text || "")) e.title = text || "";
}

// setToken writes "3.7k in": the compact counter, its label, and the exact value on hover.
function setToken(e, text, label) {
  setText(e, `${compact(text)} ${label}`);
  setTitle(e, text === DASH ? `${label}: not reported` : `${label}: ${text}`);
}

// setTokenBar hands each of the server's raw counts to its segment's flex-grow, so the
// browser sizes the segments; a count that is missing or zero gets no segment, and a row
// with none (a hooks-only session) shows no bar.
export function setTokenBar(parts, counts) {
  let any = false;
  parts.barSegs.forEach((seg, i) => {
    const n = counts[i];
    const has = typeof n === "number" && Number.isFinite(n) && n > 0;
    // each write only on a change: an attribute write dirties layout (spec 042 AC3)
    if (seg.hidden !== !has) seg.hidden = !has;
    const grow = has ? String(n) : "";
    if (seg.style.flexGrow !== grow) seg.style.flexGrow = grow;
    any = any || has;
  });
  if (parts.bar.hidden !== !any) parts.bar.hidden = !any;
}

// setHidden writes the hidden flag only when it changed (spec 042 AC3).
function setHidden(e, hidden) {
  if (e.hidden !== hidden) e.hidden = hidden;
}

// emptyHeavy clears every heavy cell of a pending row (spec 043 AC6): the stylesheet draws a
// placeholder bar of fixed size in each (tr.pending), so the cells hold no text. Each write is
// on a change only, so a row that stays pending is not touched again.
function emptyHeavy(parts) {
  const { cells } = parts;
  setSegments(parts.work, "");
  setText(parts.failedSep, "");
  setText(parts.failed, "");
  setSegments(cells[4], "");
  setText(cells[5], "");
  for (const t of parts.tokens) {
    setText(t, "");
    setTitle(t, "");
    setHidden(t, true);
  }
  for (const e of [...parts.seps, parts.cost]) setHidden(e, true);
  setText(parts.cost, "");
  setTitle(parts.cost, "");
  setTokenBar(parts, []);
}

function fillRow(parts, s, selected) {
  // the same session object and the same selection: nothing to write (spec 042 AC3)
  if (parts.lastS === s && parts.lastSel === selected) return;
  parts.lastS = s;
  parts.lastSel = selected;
  const c = rowCells(s);
  const { tr, cells, a, place, look, key } = parts;
  // the controls are named by the session's title, else its key, else its id; plain text
  const who = s.title || s.session_key || s.id;
  setAttr(parts.pick, "aria-label", `Select session ${who}`);
  // the selection marks are written only when the row's selected state changed
  if (parts.marked !== selected) {
    parts.marked = selected;
    if (selected) tr.setAttribute("aria-selected", "true");
    else tr.removeAttribute("aria-selected");
  }
  // a pending row's heavy cells are placeholder bars drawn by the stylesheet (spec 043 AC6);
  // aria-busy says so for screen readers, and both go when the facts arrive
  if (parts.pending !== c.pending) {
    parts.pending = c.pending;
    if (c.pending) tr.setAttribute("aria-busy", "true");
    else tr.removeAttribute("aria-busy");
  }
  const cls = [selected ? "selected" : "", c.pending ? "pending" : ""].filter(Boolean).join(" ");
  if (tr.className !== cls) tr.className = cls;
  // the time column shows the last activity (the list's sort key); the start is its hover text
  const stamp = `${c.last}|${c.start}`;
  if (key.time !== stamp) {
    key.time = stamp;
    const t = timeElement(c.last);
    t.textContent = startText(c.last);
    t.title = `Started ${startText(c.start)}`;
    cells[1].replaceChildren(t);
  }
  setText(a, c.title);
  // both lines are cut where the column is narrow, so their hover text starts with all of the
  // line (spec 068); a pending row's title is a placeholder and is not repeated
  setTitle(a, [c.pending ? "" : c.title, c.key ? `session key ${c.key}` : ""].filter(Boolean).join("\n"));
  const where = [c.folder, c.account, c.model].filter(Boolean).join(" · ");
  setText(place, where);
  setTitle(place, [where, c.folderFull === c.folder ? "" : c.folderFull, c.orgs].filter(Boolean).join("\n"));
  setText(look, c.look);
  setTitle(look, c.look);
  if (key.status !== c.status.key) {
    key.status = c.status.key;
    // the glyph alone; the word is its hover and its accessible name (027, research D2)
    const icon = span(`sicon sicon-${c.status.key}`, c.status.glyph);
    icon.setAttribute("role", "img");
    icon.setAttribute("aria-label", c.status.text);
    icon.title = c.status.key === "hooks-only" ? termHelp("hooks-only") : c.status.text;
    // an ordinary ended session shows no glyph (027 C7b); the cell and its column stay
    if (c.status.glyph) cells[0].replaceChildren(icon);
    else cells[0].replaceChildren();
  }
  if (c.pending) {
    emptyHeavy(parts);
    return;
  }
  setSegments(parts.work, c.work);
  setText(parts.failedSep, c.failed && c.work ? " · " : "");
  setText(parts.failed, c.failed ? `${c.failed} failed` : "");
  setSegments(cells[4], c.changes);
  setText(cells[5], c.time);
  setHidden(parts.tokens[0], false); // a pending row hid it
  if (c.hooksOnly) {
    // no model calls, so no counts to show: one dash for the whole cell (027 C7b)
    setText(parts.tokens[0], DASH);
    setTitle(parts.tokens[0], "");
  } else {
    setToken(parts.tokens[0], c.input, "in");
    setToken(parts.tokens[1], c.output, "out");
    setToken(parts.tokens[2], c.cacheWrite, "cache write");
    setToken(parts.tokens[3], c.cacheRead, "cache read");
  }
  for (const e of [parts.tokens[1], parts.tokens[2], parts.tokens[3], ...parts.seps]) setHidden(e, c.hooksOnly);
  // an unknown cost says nothing once its label is gone, so it is left out (027 C7b)
  setHidden(parts.cost, c.hooksOnly || c.cost.text === DASH);
  const u = s.usage || {};
  setTokenBar(parts, c.hooksOnly ? [] : [u.input, u.output, u.cache_write, u.cache_read].map((x) => x && x.value));
  // the Tokens header already says the figure is API-equivalent, so the row does not repeat it
  setText(parts.cost, c.cost.text);
  setTitle(parts.cost, c.cost.title);
}

// COLUMNS are the list's headers and each column's class; every count carries its own label
// in words (spec 017 AC1).
const COLUMNS_BASE = [
  ["", "status", "Status: ● active, ✗ failed, ◇ hooks only; an ordinary ended session shows none"], ["Last active", "time", "The list is sorted by last activity, newest first; hover a time for the session's start"], ["Session", "title"], ["Work", "work"],
  ["Changes", "changes"], ["Time", "dur"], ["Tokens", "tokens", `Second line: ${explain("")}`],
];

// The table has a select column before the data columns (spec 060); it is empty-labelled,
// so its header cell is named by its title. Exporting is done from the selection bar.
const COLUMNS = [...COLUMNS_BASE];
const HEAD_COLUMNS = [["", "sel", "Select sessions"], ...COLUMNS_BASE];

// unassignedShown is how many unassigned groups the list's section lists; the rest are
// on the unassigned connections page.
export const UNASSIGNED_SHOWN = 10;

// unassignedSection lists the unassigned connections grouped by host and port (spec 060):
// host, connections, bytes each way and last seen. The client's own (harness) groups are
// left out unless showHarness; a line always says how many are hidden and a button shows
// them. count is the sessions list's own count, used until the groups arrive. null when
// there are none.
function unassignedSection(count, data, showHarness, onToggle, root) {
  const total = data ? data.connections : count;
  if (!total) return null;
  const box = document.createElement("section");
  box.className = "sp-unassigned";
  const h = document.createElement("h2");
  h.textContent = `Unassigned connections (${total})`;
  h.title = termHelp("unassigned");
  const p = note("muted", "Connections through the gateway's proxy that no session could be linked to.");
  box.append(h, p);
  const visible = visibleGroups(data, showHarness);
  const shown = visible.slice(0, UNASSIGNED_SHOWN);
  if (shown.length) {
    const showLabel = shown.some((g) => g.harness);
    const { table, body } = tableWithHead([
      ["Host", "host"], ...(showLabel ? [["Label", "label"]] : []), ["Connections", "count"], ["Bytes", "bytes"], ["Last seen", "time"],
    ]);
    for (const g of shown) {
      const tr = document.createElement("tr");
      td(tr, groupHost(g), "host");
      if (showLabel) td(tr, groupLabel(g), "label");
      td(tr, String(g.count), "count");
      td(tr, groupBytes(g), "bytes");
      const t = timeElement(g.last);
      t.textContent = startText(g.last);
      td(tr, null, "time").append(t);
      body.append(tr);
    }
    const list = document.createElement("div");
    list.className = "sp-list";
    list.append(table);
    box.append(list);
  }
  const hidden = hiddenNote(data, showHarness, onToggle, root);
  if (hidden) box.append(hidden);
  if (!data || visible.length > shown.length || (data.harness || 0) > 0) {
    const a = document.createElement("a");
    a.className = "quiet";
    a.href = "#/effects/unassigned";
    a.textContent = `All ${total} unassigned connections →`;
    const more = document.createElement("p");
    more.append(a);
    box.append(more);
  }
  return box;
}

// loader is what the list shows until its first page arrives: a line saying so and a few
// placeholder rows the size of real ones.
function loader() {
  const box = document.createElement("div");
  box.className = "sp-loading";
  box.setAttribute("role", "status");
  const p = document.createElement("p");
  p.className = "muted";
  p.textContent = "Loading sessions…";
  box.append(p);
  for (let i = 0; i < 6; i++) {
    const r = document.createElement("div");
    r.className = "skel";
    r.setAttribute("aria-hidden", "true");
    box.append(r);
  }
  return box;
}

// createSessionsPage builds the landing page once; update(state) redraws the table, the
// totals and the notes without touching the filter input, so typing keeps its focus.
// state = { items, next_after, error, loaded, switching, kind, q, account, accounts, total, scanned, checking, stalled, page, today,
// ungrouped: { items, next_after }, unassigned, unassignedGroups, showHarness }; page is the page shown (or
// being loaded). Until the
// page has loaded the box shows a loader. The rows are shown as given: the server filtered them.
// handlers = { onPage(n), onKind(kind), onAccount(label), onQuery(text, now), onRetry() }.
export function createSessionsPage(handlers) {
  const el = document.createElement("section");
  el.className = "sessions-page";
  const head = document.createElement("div");
  head.className = "sp-head";
  const h1 = document.createElement("h1");
  // the tiles below are the day's totals; say so once, here, as muted text (027 C7b)
  const when = span("sp-when", "today");
  when.title = "since local midnight";
  h1.append("Sessions", " ", when);
  // the range picker (spec 051): Today, 7 days, 30 days; the app owns the pick, stores it and
  // sends it back in update() as state.range
  const rangePicker = document.createElement("span");
  rangePicker.className = "range-group";
  rangePicker.setAttribute("role", "group");
  rangePicker.setAttribute("aria-label", "Totals range");
  const rangeBtns = new Map();
  for (const r of RANGES) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "seg";
    b.textContent = RANGE_BUTTONS[r];
    b.addEventListener("click", () => handlers.onRange && handlers.onRange(r));
    rangeBtns.set(r, b);
    rangePicker.append(b);
  }
  const title = document.createElement("div");
  title.className = "sp-title";
  title.append(h1, rangePicker);
  const today = document.createElement("p");
  today.className = "today";
  // the line under the tiles for runs that missed the gateway; empty, it keeps its place
  const missed = document.createElement("p");
  missed.className = "uncaptured";
  head.append(title, today, missed);
  const bar = document.createElement("div");
  bar.className = "filter-bar";
  const input = document.createElement("input");
  input.type = "search";
  input.placeholder = "Filter sessions";
  input.setAttribute("aria-label", "Filter sessions");
  const picker = document.createElement("span");
  picker.className = "seg-group";
  picker.setAttribute("role", "group");
  picker.setAttribute("aria-label", "Show");
  const kinds = new Map();
  for (const k of FILTERS) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "seg";
    b.textContent = FILTER_LABELS[k];
    if (k === "hooks") b.title = "Show only sessions known from hook events: no model calls were captured for them.";
    // the URL owns the kind: the app sets the hash, and the new kind comes back in update()
    b.addEventListener("click", () => handlers.onKind && handlers.onKind(k));
    kinds.set(k, b);
    picker.append(b);
  }
  // The account filter (spec 064) is always shown, and the stylesheet fixes its width, so
  // nothing moves when its options arrive.
  const accountBox = document.createElement("label");
  accountBox.className = "sp-account pick";
  const accountSel = document.createElement("select");
  accountSel.addEventListener("change", () => handlers.onAccount && handlers.onAccount(accountSel.value));
  accountBox.append(span("", "Account"), accountSel);
  bar.append(input, picker, accountBox);
  const list = document.createElement("div");
  list.className = "sp-list";
  // the pager sits right under the fixed-height box, so a page change never moves it
  const pager = document.createElement("nav");
  pager.className = "sp-pager";
  pager.setAttribute("aria-label", "Pages");
  pager.hidden = true;
  // built once and only updated, so the pager never changes shape and a button keeps its focus
  const pagerBtn = (label, step) => {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "btn sm";
    b.textContent = label;
    b.addEventListener("click", () => handlers.onPage && handlers.onPage((state.page || 1) + step));
    return b;
  };
  const prevBtn = pagerBtn("‹ Previous", -1);
  const nextBtn = pagerBtn("Next ›", 1);
  const pageLabel = span("pg-label", "");
  pageLabel.setAttribute("aria-live", "polite");
  pager.append(prevBtn, pageLabel, nextBtn);
  const foot = document.createElement("div");
  foot.className = "sp-foot";
  const unassigned = document.createElement("div");
  // The list's status line sits under the pager, below the fixed-height box, so it never moves
  // the rows. It is one polite live region, built once: how many rows a filter is still
  // checking (spec 043 AC6), or that the follow-up gave up, with a Retry (E1).
  const status = document.createElement("div");
  status.className = "sp-status";
  status.setAttribute("aria-live", "polite");
  const checkingMsg = span("muted");
  const stalledMsg = span("muted", "Details are not available yet");
  const stalledRetry = document.createElement("button");
  stalledRetry.type = "button";
  stalledRetry.className = "btn sm";
  stalledRetry.textContent = "Retry";
  stalledRetry.addEventListener("click", () => handlers.onRetry && handlers.onRetry());
  for (const e of [checkingMsg, stalledMsg, stalledRetry]) e.hidden = true;
  status.append(checkingMsg, stalledMsg, stalledRetry);
  // the tool and cost cards of the range (spec 070), under the rows they load after. The
  // status line's height is fixed and a hidden pager keeps its place, so neither moves them;
  // they are not seen until the rows are here
  const cards = [createToolsCard(handlers.getJSON), createCostsCard(handlers.getJSON)];
  const cardBox = document.createElement("div");
  cardBox.className = "sp-cards off";
  cardBox.append(...cards.map((c) => c.el));
  el.append(head, bar, list, pager, status, cardBox, foot, unassigned);

  let kind = "all";
  let lastPage = 1;
  let state = { items: [], next_after: null, error: "", loaded: true, page: 1, today: null, ungrouped: { items: [], next_after: null }, unassigned: 0, unassignedGroups: null, showHarness: false };

  // drawPager updates the pager: Previous, a "Page N of M" label ("Page N" when filtered: only
  // each page's next_after says more follow) and Next. The same three nodes are kept, so the
  // pager never changes shape and a button keeps its focus. A list of one page shows no pager.
  // A button that has just become disabled cannot keep focus: the other arrow takes it, else
  // the list box (a pager with no enabled button leaves nowhere else to go).
  list.tabIndex = -1;
  // narrowed says whether a filter or the search is on
  const narrowed = () => kind !== "all" || (state.q || "") !== "" || (state.account || "") !== "";

  // drawAccounts rebuilds the options only when the answer's labels changed, so an open list
  // is left alone. A picked label the answer does not have (yet) stays as an option.
  let builtAccounts = "";
  function drawAccounts() {
    const value = state.account || "";
    const names = [...(state.accounts || [])];
    if (value && !names.includes(value)) names.push(value);
    const key = JSON.stringify(names);
    if (key !== builtAccounts) {
      builtAccounts = key;
      const options = [["", "All accounts"], ...names.map((n) => [n, n])].map(([v, text]) => {
        const o = document.createElement("option");
        o.value = v;
        o.textContent = text;
        return o;
      });
      accountSel.replaceChildren(...options);
    }
    if (accountSel.value !== value) accountSel.value = value;
  }

  function drawPager() {
    const filtering = narrowed();
    const page = state.page || 1;
    // an unknown total (a failed cold load) reads "Page N", not "Page N of 1" (spec 042)
    const unknownTotal = !filtering && !(state.total > 0);
    const last = filtering ? null : pageCount(state.total);
    // On an error the held next_after belongs to an older page, so a filtered Next stays off:
    // where page n+1 starts is unknown (spec 042 E4). Unfiltered, the last good total still counts.
    // spec 030 AC12: an unfiltered error with an unknown total (a failed first load) turns Next on,
    // since loadPage corrects a page past the last one to the last page, so trying it is safe.
    const more = filtering
      ? Boolean(state.next_after) && !state.error
      : (Boolean(state.error) && unknownTotal) || (!unknownTotal && page < last);
    const single = page <= 1 && !more;
    // an error keeps the pager, so a failed page is never a dead end (spec 042 AC2, spec 030 AC12)
    const show = !single || Boolean(state.error);
    pager.hidden = !show;
    if (!show) return;
    const was = document.activeElement;
    const text = filtering || unknownTotal ? `Page ${page}` : `Page ${page} of ${last}`;
    if (pageLabel.textContent !== text) pageLabel.textContent = text;
    prevBtn.disabled = page <= 1;
    nextBtn.disabled = !more;
    if (was !== prevBtn && was !== nextBtn) return;
    if (!was.disabled) return;
    const other = was === prevBtn ? nextBtn : prevBtn;
    (other.disabled ? list : other).focus({ preventScroll: true });
  }
  let selected = "";
  let shown = [];
  let retryBtn = null; // the Retry button now in the box, if any
  // The server searches: the page only reports the text (the app waits for typing to settle).
  // Esc clears the box and reports at once, in every browser; Chrome clears a search box on
  // Esc by itself and fires `search`, not `input`, so that is handled too (F4).
  const report = (now) => handlers.onQuery && handlers.onQuery(input.value, now);
  input.addEventListener("input", () => report(false));
  input.addEventListener("search", () => report(true));
  input.addEventListener("keydown", (e) => {
    if (e.key !== "Escape" || input.value === "") return;
    input.value = "";
    report(true);
  });
  // The table and one row per session id are kept across redraws (F1): a live update
  // refills the rows in place and moves only rows whose place changed. When a move takes
  // the focused link out of the page for a moment, focus is put back on it.
  const { table, body } = tableWithHead(HEAD_COLUMNS);
  const rows = new Map();
  // Selection for export (spec 060): session ids in memory only. It survives paging,
  // filtering and live updates; an id that is no longer listed stays until Clear.
  const picked = new Set();
  const headPick = document.createElement("input");
  headPick.type = "checkbox";
  headPick.setAttribute("aria-label", "Select all sessions on this page");
  headPick.className = "rowpick";
  table.children[0].children[0].children[0].append(headPick);
  const exporter = createExportDialog();
  el.append(exporter.el);
  const selBar = document.createElement("div");
  selBar.className = "sel-bar";
  selBar.setAttribute("role", "group");
  selBar.setAttribute("aria-label", "Selected sessions");
  // The bar always holds its place, so ticking a row never moves the list: at 0 it is
  // invisible (.sel-bar.off, visibility: hidden, so its buttons can be neither clicked nor
  // tabbed to) and its buttons are also disabled; the count has a reserved width and the
  // "at most" message always holds its text and its place, made visible only past the cap
  // (the stylesheet's .sel-msg.on).
  const selCount = span("sel-count");
  selCount.setAttribute("aria-live", "polite");
  const selMsg = span("sel-msg muted", `Select at most ${EXPORT_MAX} to export`);
  const selExport = document.createElement("button");
  selExport.type = "button";
  selExport.className = "btn sm primary";
  selExport.textContent = "Export selected";
  const selClear = document.createElement("button");
  selClear.type = "button";
  selClear.className = "btn sm";
  selClear.textContent = "Clear";
  selBar.append(selCount, selMsg, selExport, selClear);
  bar.append(selBar);
  // the ids to export: those on this page in list order, then the rest as they were picked
  function exportIds() {
    const onPage = shown.map((s) => s.id).filter((id) => picked.has(id));
    const set = new Set(onPage);
    return [...onPage, ...[...picked].filter((id) => !set.has(id))];
  }
  function drawSelection() {
    for (const [id, p] of rows) if (p.pick.checked !== picked.has(id)) p.pick.checked = picked.has(id);
    const n = picked.size;
    const onPage = shown.filter((s) => picked.has(s.id)).length;
    headPick.checked = shown.length > 0 && onPage === shown.length;
    headPick.indeterminate = onPage > 0 && onPage < shown.length;
    setText(selCount, `${n} selected`);
    const barCls = n === 0 ? "sel-bar off" : "sel-bar";
    if (selBar.className !== barCls) selBar.className = barCls;
    const over = n > EXPORT_MAX;
    const msgCls = over ? "sel-msg muted on" : "sel-msg muted";
    if (selMsg.className !== msgCls) selMsg.className = msgCls;
    const off = n === 0 || over;
    if (selExport.disabled !== off) selExport.disabled = off;
    if (off) selExport.setAttribute("aria-disabled", "true");
    else selExport.removeAttribute("aria-disabled");
    // Clear disables itself at 0; if it held the focus, the focus goes to select-all
    if (n === 0 && document.activeElement === selClear) headPick.focus({ preventScroll: true });
    if (selClear.disabled !== (n === 0)) selClear.disabled = n === 0;
  }
  headPick.addEventListener("change", () => {
    const all = shown.length > 0 && shown.every((s) => picked.has(s.id));
    for (const s of shown) {
      if (all) picked.delete(s.id);
      else picked.add(s.id);
    }
    drawSelection();
  });
  selExport.addEventListener("click", () => {
    if (picked.size === 0 || picked.size > EXPORT_MAX) return;
    exporter.open(selExport, exportIds());
  });
  selClear.addEventListener("click", () => {
    picked.clear();
    drawSelection();
  });
  drawSelection();

  function drawRows() {
    if (list.children.length !== 1 || list.children[0] !== table) list.replaceChildren(table);
    const focused = document.activeElement;
    const want = [];
    const keep = new Set();
    for (const s of shown) {
      let parts = rows.get(s.id);
      if (!parts) {
        parts = rowNode(s.id);
        rows.set(s.id, parts);
        const id = s.id;
        parts.pick.addEventListener("change", () => {
          if (parts.pick.checked) picked.add(id);
          else picked.delete(id);
          drawSelection();
        });
      }
      fillRow(parts, s, s.id === selected);
      want.push(parts.tr);
      keep.add(s.id);
    }
    for (const id of [...rows.keys()]) if (!keep.has(id)) rows.delete(id);
    drawSelection();
    // move only the rows that are out of place, so an unchanged row is never re-inserted and
    // a live update does not force a full table layout (spec 042 AC3)
    let moved = false;
    want.forEach((tr, i) => {
      if (body.children[i] === tr) return;
      body.insertBefore(tr, body.children[i] || null);
      moved = true;
    });
    while (body.children.length > want.length) {
      body.children[body.children.length - 1].remove();
      moved = true;
    }
    if (moved) {
      const back = [...rows.values()].find((p) => p.a === focused);
      if (back && document.activeElement !== focused) focused.focus({ preventScroll: true });
    }
  }

  // What the tiles, the footer, the unassigned section and the error box were last built from:
  // the tiles are rebuilt when their totals changed (compared by value); the footer, the
  // unassigned section and the error box when their input changed (by reference), so a live
  // session event does not replace nodes it does not change (spec 042 AC3).
  const NONE = Symbol("none");
  let builtToday = NONE;
  let builtUngrouped = NONE;
  let builtUnassigned = NONE;
  let builtUnassignedGroups = NONE;
  let builtShowHarness = NONE;
  let builtError = null;
  let errorBox = null;
  // The no-match box names the filter and the search, with a Clear (spec 046 U8). It is built
  // when its text changes and otherwise left in place, so a Clear with focus survives a redraw.
  let builtEmpty = "";
  let emptyBox = null;
  function drawNoMatch() {
    const parts = [];
    if (kind !== "all") parts.push(`the filter "${FILTER_LABELS[kind]}"`);
    if ((state.q || "") !== "") parts.push(`the search "${state.q}"`);
    if ((state.account || "") !== "") parts.push(`the account "${state.account}"`);
    const text = `No sessions match ${parts.join(" and ")}.`;
    if (text !== builtEmpty) {
      builtEmpty = text;
      const box = document.createElement("div");
      box.className = "sp-empty";
      const clear = document.createElement("button");
      clear.type = "button";
      clear.className = "btn sm";
      clear.textContent = "Clear";
      clear.addEventListener("click", () => {
        input.value = "";
        accountSel.value = "";
        if (handlers.onKind) handlers.onKind("all");
        input.focus({ preventScroll: true }); // the redraw removes this button; keep focus in the list
      });
      box.append(note("empty", text), clear);
      emptyBox = box;
    }
    if (list.children.length !== 1 || list.children[0] !== emptyBox) list.replaceChildren(emptyBox);
  }
  // The guided empty page (spec 051 AC2): three steps, a live health line, a doctor pointer.
  // Built once per time the store is empty; the line is rewritten on each draw.
  let guideBox = null;
  let guideLine = null;
  let guideHealth = null;
  function drawGuide() {
    if (!guideBox) {
      const box = document.createElement("div");
      box.className = "sp-guide";
      const h = note("empty", "No sessions captured yet.");
      const steps = document.createElement("ol");
      const install = document.createElement("code");
      install.textContent = "gateway install";
      for (const parts of [["Open a new terminal."], ["Run your LLM client (after ", install, " points it here)."], ["Reload this page."]]) {
        const li = document.createElement("li");
        li.append(...parts);
        steps.append(li);
      }
      guideLine = note("muted sp-guide-line", "");
      guideLine.setAttribute("aria-live", "polite");
      const doctor = document.createElement("p");
      doctor.className = "muted";
      const code = document.createElement("code");
      code.textContent = "gateway doctor";
      doctor.append("Still empty? Run ", code, " in a terminal.");
      box.append(h, steps, guideLine, doctor);
      guideBox = box;
      guideHealth = null;
      if (handlers.readHealth) {
        let p;
        try {
          p = Promise.resolve(handlers.readHealth());
        } catch {
          p = Promise.reject(new Error("health"));
        }
        const mine = box;
        // an answer for a box that is gone (rows arrived, or the list reloaded) is dropped
        const answer = (v) => {
          if (guideBox !== mine) return;
          guideHealth = v && typeof v === "object" ? v : false;
          setText(guideLine, emptyHealthLine(guideHealth, ungroupedCount()));
        };
        p.then(answer, () => answer(false));
      } else {
        guideHealth = false;
      }
    }
    setText(guideLine, emptyHealthLine(guideHealth, ungroupedCount()));
    if (list.children.length !== 1 || list.children[0] !== guideBox) list.replaceChildren(guideBox);
  }
  const ungroupedCount = () => (state.ungrouped && state.ungrouped.items ? state.ungrouped.items.length : 0);
  const pressed = new Map(); // the aria-pressed value last written to each kind button

  const rangePressed = new Map(); // the aria-pressed value last written to each range button
  const RANGE_TITLES = { today: "since local midnight", "7d": "since local midnight 6 days ago", "30d": "since local midnight 29 days ago" };

  function drawToday() {
    const range = RANGES.includes(state.range) ? state.range : "today";
    for (const [r, b] of rangeBtns) {
      const on = String(r === range);
      if (rangePressed.get(r) === on) continue;
      rangePressed.set(r, on);
      b.setAttribute("aria-pressed", on);
    }
    // While a range loads, the button says what was picked and the rest stays as it is: the
    // numbers and the words that name their range (spec 066 AC9), so figures never sit under
    // another range's label (spec 051). They change together when the answer is here. With
    // nothing to keep (a page opened on a stored range) the tiles show "…".
    const busy = Boolean(state.todayLoading);
    today.setAttribute("aria-busy", String(busy));
    const loading = busy && !state.today;
    const of = busy && state.today && RANGES.includes(state.today.range) ? state.today.range : range;
    setText(when, RANGE_WORDS[of]);
    setTitle(when, RANGE_TITLES[of]);
    // compared by value: a refetch returns a new object with equal totals (spec 042)
    const key = loading ? "loading" : JSON.stringify(state.today ?? null);
    if (key === builtToday) return;
    builtToday = key;
    const t = todayCells(loading ? null : state.today);
    today.replaceChildren();
    // a tile that may have bars (spark given, null for none now) keeps their place, so the list
    // below does not move when they arrive (spec 064 AC11)
    const stat = (value, label, exact, spark) => {
      const sp = document.createElement("span");
      sp.className = ["stat", spark !== undefined && "bars", loading && "loading"].filter(Boolean).join(" ");
      if (loading) {
        value = "…";
        exact = undefined;
        spark = null;
      }
      const b = document.createElement("b");
      b.textContent = value;
      if (exact !== undefined && exact !== value) sp.title = exact === DASH ? "not reported" : exact;
      sp.append(b, ` ${label}`);
      // The tile stacks bottom-up (column-reverse), so the first child sits lowest.
      const bars = sparkline(spark);
      if (bars) sp.prepend(bars);
      today.append(sp);
    };
    stat(String(t.sessions), t.sessions === 1 ? "session" : "sessions", undefined, sparkCounts(state.today, "sessions"));
    stat(String(t.calls), t.calls === 1 ? "model call" : "model calls", "side calls included", sparkCounts(state.today, "calls"));
    stat(String(t.changed), t.changed === 1 ? "file changed" : "files changed");
    stat(String(t.sites), t.sites === 1 ? "site" : "sites");
    stat(compact(t.input), "input", t.input);
    stat(compact(t.output), "output", t.output);
    stat(t.cost.text, `${LABEL} cost`, t.cost.title);
    const runs = loading ? "" : uncapturedText(state.today && state.today.uncaptured);
    setText(missed, runs);
    setTitle(missed, runs && "Runs of your LLM client while the gateway was down went straight to the provider, so nothing was recorded. gateway doctor lists them too.");
  }

  // drawStatus writes the status line; each part only when it changed (spec 042 AC3)
  function drawStatus() {
    const filtering = narrowed();
    const shownList = state.loaded && !state.error;
    const n = filtering && shownList ? state.checking || 0 : 0;
    // a requested page the walk has not reached keeps the URL (spec 043 AC6, D13): say so, so the pager's page and the URL's are not a silent mismatch
    const want = n && state.want && state.want !== state.page ? state.want : 0;
    setText(checkingMsg, n ? `${n} ${n === 1 ? "session" : "sessions"} still being checked${want ? ` — page ${want} shows once they are` : ""}` : "");
    setHidden(checkingMsg, !n);
    const stalled = Boolean(state.stalled) && shownList;
    setHidden(stalledMsg, !stalled);
    setHidden(stalledRetry, !stalled);
  }

  let switching = false; // another account was picked and its rows are not here yet

  function redraw() {
    drawAccounts();
    if (Boolean(state.switching) !== switching) {
      switching = Boolean(state.switching);
      list.setAttribute("aria-busy", String(switching));
      if (!switching) list.scrollTop = 0; // other rows start at the top of the box
    }
    if (switching) {
      drawToday();
      return; // the rows, the pager and the notes change together, with the answer (AC11)
    }
    drawStatus();
    for (const [k, b] of kinds) {
      const on = String(k === kind);
      if (pressed.get(k) === on) continue;
      pressed.set(k, on);
      b.setAttribute("aria-pressed", on);
    }
    drawToday();
    // a page change starts at the top of the box
    if ((state.page || 1) !== lastPage) {
      lastPage = state.page || 1;
      list.scrollTop = 0;
    }
    drawPager();
    // a Retry that is replaced (the reload shows the skeleton) cannot keep focus: the box takes it
    const retryHadFocus = Boolean(retryBtn) && document.activeElement === retryBtn;
    if (!state.error && retryHadFocus) list.focus({ preventScroll: true });
    if (state.error) {
      shown = [];
      selected = "";
      // the error and a Retry sit in the box; the pager stays usable (spec 042 AC2). The box
      // is built when the error is new or changed, else left in place (spec 042 AC3).
      if (builtError !== state.error || list.children[0] !== errorBox) {
        const box = document.createElement("div");
        box.className = "sp-error";
        const retry = document.createElement("button");
        retry.type = "button";
        retry.className = "btn sm";
        retry.textContent = "Retry";
        retry.addEventListener("click", () => handlers.onRetry && handlers.onRetry());
        box.append(note("error", state.error), retry);
        list.replaceChildren(box);
        guideBox = null; // the guide reads health again when it is shown again
        // as before, an error shows no ungrouped link; it is built again when the list returns
        foot.replaceChildren();
        builtUngrouped = NONE;
        builtError = state.error;
        errorBox = box;
        retryBtn = retry;
        if (retryHadFocus) retry.focus({ preventScroll: true });
      }
      return;
    }
    builtError = null;
    errorBox = null;
    if (!state.loaded) {
      shown = [];
      selected = "";
      // the loader replaces the list on each call, so the footer clears with it, as before
      list.replaceChildren(loader());
      guideBox = null;
      foot.replaceChildren();
      builtUngrouped = NONE;
      return;
    }
    // the server has filtered and searched: every row held is a row shown
    shown = state.items;
    if (!shown.some((s) => s.id === selected)) selected = "";
    if (shown.length === 0) {
      selected = "";
      if (!(state.total > 0)) drawGuide();
      else if (state.next_after) list.replaceChildren(note("muted", `No matches in the newest ${plural(state.scanned || 0, "session")} yet`));
      else if (narrowed()) drawNoMatch();
      else drawGuide();
      if (list.children[0] !== guideBox) guideBox = null;
    } else {
      guideBox = null;
      drawRows();
    }
    if (state.ungrouped !== builtUngrouped) {
      builtUngrouped = state.ungrouped;
      foot.replaceChildren();
      const ug = ungroupedText(state.ungrouped.items, state.ungrouped.next_after);
      if (ug) {
        const a = document.createElement("a");
        a.className = "quiet";
        a.href = "#/ungrouped";
        a.textContent = `${ug} →`;
        const p = document.createElement("p");
        p.append(a);
        foot.append(p);
      }
    }
    if (state.unassigned !== builtUnassigned || state.unassignedGroups !== builtUnassignedGroups || Boolean(state.showHarness) !== builtShowHarness) {
      builtUnassigned = state.unassigned;
      builtUnassignedGroups = state.unassignedGroups;
      builtShowHarness = Boolean(state.showHarness);
      const ua = unassignedSection(state.unassigned, state.unassignedGroups, builtShowHarness, (on) => handlers.onToggleHarness && handlers.onToggleHarness(on), unassigned);
      if (ua) unassigned.replaceChildren(ua);
      else unassigned.replaceChildren();
    }
  }

  // loadCards reads the cards once the rows are here and at once for another range. Each new
  // totals object is a session event the app has seen, a hook event with no new call too, so
  // the cards are read again, at most once per CARDS_EVERY_MS with one trailing read.
  let cardRange = "";
  let cardTotals = null; // the last totals of cardRange seen
  let cardRead = 0; // when the cards were last read
  let cardTimer = null;
  let cardHidden = 0; // timesHidden at the last read
  watchHidden();
  function readCards() {
    clearTimeout(cardTimer);
    cardTimer = null;
    cardHidden = timesHidden;
    cardRead = Date.now();
    cardBox.className = "sp-cards";
    for (const c of cards) c.load(cardRange);
  }
  function loadCards() {
    if (!state.loaded) return;
    const range = RANGES.includes(state.range) ? state.range : "today";
    const t = state.today && (state.today.range ?? range) === range ? state.today : null;
    if (range !== cardRange) {
      cardRange = range;
      cardTotals = t;
      readCards();
      return;
    }
    if (!t || t === cardTotals) return;
    const first = cardTotals === null; // they cover what the cards have just read
    cardTotals = t;
    if (first) return;
    const wait = cardRead + CARDS_EVERY_MS - Date.now();
    if (wait <= 0 || cardHidden !== timesHidden) {
      readCards();
      return;
    }
    if (cardTimer !== null) return;
    cardTimer = setTimeout(() => {
      cardTimer = null;
      // a hidden tab reads nothing (it is read again when seen), nor does a page left behind
      if (!document.hidden && el.isConnected !== false) readCards();
    }, wait);
  }

  redraw();
  return {
    el,
    update(next) {
      state = { ...state, ...next };
      if (next.kind !== undefined) kind = next.kind;
      redraw();
      drawSelection();
      loadCards();
    },
    // the export dialog is open: the page's shortcuts are off
    dialogOpen: () => exporter.isOpen(),
    exporter,
    selected: () => [...picked],
    // setQuery puts text in the search box (the URL changed: Back, a link); typing is never
    // overwritten, since update() leaves the box alone.
    setQuery(q) {
      if (input.value.trim() !== q) input.value = q;
    },
    query: () => input.value.trim(),
    account: () => accountSel.value,
    // position is the key bar's session n/total, or null when nothing is selected.
    position() {
      const i = shown.findIndex((s) => s.id === selected);
      return i < 0 ? null : { index: i + 1, total: shown.length };
    },
    select(delta) {
      const i = moveSelection(shown.findIndex((s) => s.id === selected), delta, shown.length);
      selected = i < 0 ? "" : shown[i].id;
      redraw();
      const row = el.querySelector("tr.selected");
      if (row && row.scrollIntoView) row.scrollIntoView({ block: "nearest" });
      return this.position();
    },
    selectedId: () => selected,
  };
}
