import { FILTERS } from "./filters.js";
import { button, bytes, dur, el, exact, num, plural, reconcile, timeNode, tokens, when } from "./fmt.js";
import { LABEL_LONG, totalCost } from "./cost.js";
import { shownTitle, termHelp } from "./terms.js";
import { chip, crumbs, dropdown, failedBox, lookChips, pager, searchBox, segment, stateBox, strip, table, titleRow } from "./parts.js";
import { breadcrumb } from "./route.js";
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
  const back = crumbs(breadcrumb({ name: "ungrouped" }));
  head.append(back, h, line);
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

// toolCounts is a session's tool calls (captured or hook-seen, every state) and the failed
// ones, from the server's per-state counts.
function toolCounts(states) {
  let total = 0;
  for (const v of Object.values(states || {})) if (typeof v === "number") total += v;
  return { total, failed: (states || {}).failed || 0 };
}

// rowCells is everything a list row shows, as plain words (spec 017 AC1): two short lines of
// what it did, its cost over its tokens, and in the hovers what has no line of its own. A
// session with no model calls has none to count (E5).
export function rowCells(s) {
  const u = s.usage || {};
  const l = s.list || {};
  const models = s.models || [];
  const tools = toolCounts(s.tool_states);
  const e = s.effects || {};
  // a pending row has no has_hooks: hooks only is decided from hooks_only alone (spec 043 D15)
  const pending = Boolean(s.pending);
  const hooksOnly = Boolean(s.hooks_only) || (!pending && !s.has_calls && Boolean(s.has_hooks));
  // zero-valued parts are left out (027 C7b)
  const nonZero = (n, one, many) => (n ? plural(n, one, many) : "");
  const join = (parts) => parts.filter(Boolean).join(" · ");
  const work = join([nonZero(l.prompts ?? 0, "prompt"), nonZero(l.user_commands ?? 0, "! command"), nonZero(l.subagents ?? 0, "subagent")]);
  const changes = join([nonZero(e.changed ?? 0, "file"), nonZero(l.commands ?? 0, "command"), nonZero(e.sites ?? 0, "site")]);
  const toolLine = tools.total ? `${plural(tools.total, "tool call")}${tools.failed ? `, ${num(tools.failed)} failed` : ""}` : "";
  const calls = hooksOnly
    ? [termHelp("no-model-calls"), toolLine]
    : [nonZero(l.main_calls ?? s.model_calls ?? 0, "model call"), toolLine, nonZero(l.side_calls ?? 0, "side call")];
  // the account comes with the row's facts, so a pending row has none (spec 064); a name or a
  // folder alone would not say that it is the account
  const acct = (!pending && l.account) || {};
  const cost = hooksOnly ? { text: DASH, title: "" } : totalCost(u.cost);
  // the exact counts; a count no call reported is "—", never 0 (AC1)
  const exactCount = (c) => (c && typeof c.value === "number" ? num(c.value) : "not reported");
  const usageTitle = hooksOnly
    ? ""
    : [`Tokens in: ${exactCount(u.input)}`, `Tokens out: ${exactCount(u.output)}`, `Cache write: ${exactCount(u.cache_write)}`, `Cache read: ${exactCount(u.cache_read)}`, cost.title]
        .filter(Boolean)
        .join("\n");
  return {
    id: s.id,
    key: s.session_key || "",
    title: pending ? PENDING_TITLE : shownTitle(s.title) || NO_TITLE,
    pending,
    hooksOnly,
    active: Boolean(s.active),
    folder: l.folder || "",
    folderFull: l.folder_full || l.folder || "",
    model: models.length > 1 ? `${models[0]} and ${models.length - 1} more` : models[0] || "",
    models: models.join(", "),
    account: acct.label ? `account ${acct.label}` : "",
    orgs: (acct.orgs || []).join(", "),
    looks: pending ? [] : l.look_kinds || [],
    work: work || DASH,
    changes: changes || "no changes",
    workTitle: calls.filter(Boolean).join("\n"),
    cost: cost.text,
    usage: hooksOnly ? "" : `${tokens(counter(u.input))} in · ${tokens(counter(u.output))} out`,
    usageTitle,
    time: dur(l.clock_ms ?? null),
    start: s.first_at,
    last: s.last_at || s.first_at,
  };
}

// unassignedRow is one unassigned connection as the list's section shows it (spec 017
// AC2): its label, the client (the harness label names one), host, bytes each way and time.
export function unassignedRow(e) {
  const a = e.attribution || null;
  const port = e.port && e.port !== 443 ? `:${e.port}` : "";
  return {
    id: e.id,
    label: a ? a.label : "not tied to a session",
    client: (a && a.client) || e.client || DASH,
    host: `${e.host || DASH}${port}`,
    bytes: `↑ ${bytes(e.bytes_up ?? null)} · ↓ ${bytes(e.bytes_down ?? null)}`,
    at: e.at,
  };
}

// todayCells is the totals of /api/today, since local midnight (spec 017 AC3); 0 for a count
// of nothing (E1), "—" for one that is not known.
export function todayCells(t) {
  const x = t || {};
  const count = (v) => (v === null || v === undefined ? DASH : num(v));
  return {
    sessions: count(x.sessions),
    calls: count(x.calls),
    changed: count(x.changed),
    input: counter(x.input),
    output: counter(x.output),
    cost: totalCost(x.cost),
  };
}

// uncapturedText is the line beside the heading for runs that missed the gateway in the range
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

// recordingState is the first run's recording card (073 AC26): what /api/health said. health is
// the parsed answer, null while it is being read, or false when it could not be read. It never
// throws.
export function recordingState(health) {
  if (health === null || health === undefined) return { tone: "", glyph: "", text: "Checking the gateway…", up: "" };
  if (health === false || typeof health !== "object") return { tone: "bad", glyph: "✗", text: "The health check could not be read", up: "" };
  const since = when(health.since);
  const up = since === DASH ? "Gateway up" : `Gateway up since ${since}`;
  if (health.status !== "degraded") return { tone: "ok", glyph: "✓", text: "Recording", up };
  const lost = Number.isFinite(health.lost) ? health.lost : 0;
  return { tone: "warn", glyph: "!", text: `Capture degraded: ${num(lost)} lost since start`, up };
}

// untiedParts is what is not tied to a session, as the links of the list's last line: the
// model calls (N+ while more pages exist) and the proxy's connections, the agent's own
// traffic among them said apart, as the linked page hides it. [] when there is nothing.
export function untiedParts(ungrouped, connections = 0, own = 0) {
  const u = ungrouped || {};
  const n = (u.items || []).length;
  const parts = [];
  if (n) parts.push({ href: "#/ungrouped", text: `${num(n)}${u.next_after ? "+" : ""} model ${n === 1 && !u.next_after ? "call" : "calls"}` });
  if (connections) {
    const mine = own ? ` (${num(own)} of them the agent's own traffic)` : "";
    parts.push({ href: "#/effects/unassigned", text: plural(connections, "connection"), after: mine });
  }
  return parts;
}

// moveSelection returns the new selected index; none selected starts at the first row.
export function moveSelection(index, delta, total) {
  if (total <= 0) return -1;
  if (index < 0) return 0;
  return Math.max(0, Math.min(total - 1, index + delta));
}

// ---- the page ----

const FILTER_LABELS = { all: "All", look: "Needs a look", active: "Active", hooks: "No model calls" };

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

// the list's columns (073): the select box, then what design.md section 4 names. "hide-m" goes
// below 960px, where the session page still has its facts.
const COLUMNS = [
  { text: "Select sessions", cls: "sel", sr: true },
  { text: "Session", cls: "title" },
  { text: "Needs a look", cls: "look" },
  { text: "What it did", cls: "did hide-m" },
  { text: "Cost", cls: "cost r" },
  { text: "Time", cls: "dur r hide-m" },
  { text: "Last active", cls: "last r" },
];

// GHOST_ROWS is how many grey rows stand in the list's box while it loads.
const GHOST_ROWS = 10;

// rowNode builds a session's row once; fillRow writes its values. A live update refills the
// same row, so the title link it holds, and the focus on it, stay in the page (F1).
function rowNode(id) {
  const tr = el("tr");
  tr.dataset.id = id;
  const td = (cls) => {
    const c = el("td", cls);
    tr.append(c);
    return c;
  };
  const parts = { tr, key: {} };
  // the select box sits in its own cell, never inside the title link, so clicking it
  // cannot open the session (spec 060)
  parts.selCell = td("sel");
  parts.pick = el("input", "rowpick");
  parts.pick.type = "checkbox";
  parts.selCell.append(parts.pick);
  parts.titleCell = td("title");
  parts.a = el("a", "stitle l1");
  parts.a.href = `#/sessions/${encodeURIComponent(id)}`;
  // The title is the row's one link for the keyboard, and its ::after covers the row. A cell
  // with a hover of its own is a second link above that cover, so both click and hover work.
  const cover = (cls) => {
    const link = el("a", cls ? `cover ${cls}` : "cover");
    link.href = parts.a.href;
    link.tabIndex = -1;
    return link;
  };
  parts.place = cover("splace l2");
  parts.where = el("span", "swhere");
  parts.model = el("span", "smodel");
  parts.place.append(parts.where, parts.model);
  parts.titleCell.append(parts.a, parts.place);
  parts.lookCell = cover();
  td("look").append(parts.lookCell);
  parts.did = cover();
  parts.work = el("span", "swork");
  parts.changes = el("span", "schanges l2");
  parts.did.append(parts.work, parts.changes);
  td("did hide-m").append(parts.did);
  parts.costLink = cover();
  parts.cost = el("span", "scost l1");
  parts.usage = el("span", "susage l2");
  parts.costLink.append(parts.cost, parts.usage);
  td("cost r").append(parts.costLink);
  parts.dur = cover();
  td("dur r hide-m").append(parts.dur);
  parts.last = cover();
  td("last r").append(parts.last);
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

// setTitle writes the hover text only when it changed; "" shows none.
function setTitle(e, text) {
  if (e.title !== (text || "")) e.title = text || "";
}

// setHidden writes the hidden flag only when it changed (spec 042 AC3).
function setHidden(e, hidden) {
  if (e.hidden !== hidden) e.hidden = hidden;
}

// lookNodes is the Needs a look cell: the chips, and "No model calls" for a session that only
// the hooks reported.
function lookNodes(c) {
  const out = [];
  if (c.pending) return out;
  if (c.hooksOnly) out.push(chip("", "No model calls", { title: termHelp("no-model-calls") }));
  const chips = lookChips(c.looks);
  if (chips) out.push(chips);
  return out;
}

// drawLast writes the last column: when the session was last active, or "Active" while it is,
// with the time on its hover.
function drawLast(cell, c) {
  const times = `Last active ${exact(c.last)}\nStarted ${exact(c.start)}`;
  if (c.active) {
    cell.replaceChildren(chip("ok", "Active", { glyph: "●", title: `${termHelp("active")}\n${times}` }));
    return;
  }
  const t = timeNode(c.last);
  t.title = times;
  cell.replaceChildren(t);
}

// fillRow writes a row's values; accounts says whether more than one account is known, the
// only case where a row names its account (073 AC16).
function fillRow(parts, s, selected, accounts) {
  // the same session object, selection and account rule: nothing to write (spec 042 AC3)
  if (parts.lastS === s && parts.lastSel === selected && parts.lastAccounts === accounts) return;
  parts.lastS = s;
  parts.lastSel = selected;
  parts.lastAccounts = accounts;
  const c = rowCells(s);
  const { tr, a, key } = parts;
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
  const stamp = `${c.last}|${c.start}|${c.active}`;
  if (key.time !== stamp) {
    key.time = stamp;
    drawLast(parts.last, c);
  }
  setText(a, c.title);
  // both lines are cut where the column is narrow, so their hover text starts with all of the
  // line (spec 068); a pending row's title is a placeholder and is not repeated
  setTitle(a, [c.pending ? "" : c.title, c.key ? `session key ${c.key}` : ""].filter(Boolean).join("\n"));
  const where = [c.folder, accounts ? c.account : ""].filter(Boolean).join(" · ");
  setText(parts.where, where);
  setText(parts.model, c.model ? `${where ? " · " : ""}${c.model}` : "");
  setTitle(parts.place, [[where, c.models].filter(Boolean).join(" · "), c.folderFull === c.folder ? "" : c.folderFull, accounts ? c.orgs : ""].filter(Boolean).join("\n"));
  const looks = `${c.pending}|${c.hooksOnly}|${JSON.stringify(c.looks)}`;
  if (key.looks !== looks) {
    key.looks = looks;
    parts.lookCell.replaceChildren(...lookNodes(c));
  }
  // a pending row holds no text in its heavy cells
  const text = (v) => (c.pending ? "" : v);
  setText(parts.work, text(c.work));
  setText(parts.changes, text(c.changes));
  setTitle(parts.did, text(c.workTitle));
  setText(parts.cost, text(c.cost));
  setText(parts.usage, text(c.usage));
  setTitle(parts.costLink, text(c.usageTitle));
  setText(parts.dur, text(c.time));
}

// loader is what the list's box holds until a page arrives: grey rows the size of real ones,
// with what is coming said for screen readers.
function loader() {
  const box = el("div", "sl-loading");
  box.setAttribute("role", "status");
  box.append(el("p", "sr-only", "Loading sessions…"), el("div", "sl-ghost-head"));
  for (let i = 0; i < GHOST_ROWS; i++) {
    const row = el("div", "sl-ghost");
    for (let k = 0; k < 2; k++) {
      const bar = el("div", "skel");
      bar.setAttribute("aria-hidden", "true");
      row.append(bar);
    }
    box.append(row);
  }
  return box;
}

// chartNode is the strip's one small chart, one bar per hour or per day.
function chartNode(spec, by) {
  const box = el("span", "sl-chart");
  const bars = sparkline(spec);
  if (bars) {
    box.append(bars);
    box.title = `Model calls by ${by}, at most ${num(spec.peak)}`;
  }
  return box;
}

const RANGE_TITLES = { today: "since local midnight", "7d": "since local midnight 6 days ago", "30d": "since local midnight 29 days ago" };

// totalsFacts is the strip's items for the totals t of a range, or grey bars while there are
// none. A count that is not known reads "—".
export function totalsFacts(t, range) {
  const loading = !t;
  const x = todayCells(t);
  const exactOf = (v) => (v === DASH ? "not reported" : num(Number(v)));
  const by = t && t.daily ? "day" : "hour";
  const since = RANGE_TITLES[range];
  const fact = (key, value, label, title = "") => ({ key, value, label, title: loading ? "" : [title, since].filter(Boolean).join("\n"), loading });
  return [
    { ...fact("cost", x.cost.text, `${LABEL_LONG} cost`, x.cost.title), cls: "first" },
    fact("sessions", x.sessions, x.sessions === "1" ? "session" : "sessions"),
    fact("calls", x.calls, x.calls === "1" ? "model call" : "model calls", "side calls included"),
    fact("changed", x.changed, x.changed === "1" ? "file changed" : "files changed"),
    fact("input", tokens(x.input), "tokens in", `Tokens in: ${exactOf(x.input)}`),
    fact("output", tokens(x.output), "tokens out", `Tokens out: ${exactOf(x.output)}`),
    { key: "chart", value: chartNode(sparkCounts(t, "calls"), by), label: `model calls by ${by}`, loading, cls: "end hide-m" },
  ];
}

// commandLine is a command in a box with a button that copies it and says how that went.
function commandLine(command) {
  const box = el("div", "sl-command");
  const copy = button("btn sm", "Copy", async () => {
    try {
      await globalThis.navigator.clipboard.writeText(command);
      copy.textContent = "Copied";
    } catch {
      copy.textContent = "Copy failed";
    }
    setTimeout(() => (copy.textContent = "Copy"), 1500);
  });
  box.append(el("code", "", command), copy);
  return box;
}

// createSessionsPage builds the landing page once; update(state) redraws the table, the
// totals and the notes without touching the search box, so typing keeps its focus.
// state = { items, next_after, error, errorStatus, loaded, switching, kind, q, account,
// accounts, total, scanned, checking, want, stalled, page, today, range, todayLoading,
// todayError, ungrouped: { items, next_after }, unassigned, unassignedGroups }; page is the
// page shown (or being loaded). Until the page has loaded the box shows grey rows. The rows
// are shown as given: the server filtered them.
// handlers = { onPage(n), onKind(kind), onAccount(label), onQuery(text, now), onRange(r),
// onRetry(), onRetryTotals(), readHealth(), getJSON }.
export function createSessionsPage(handlers) {
  const root = el("section", "sessions-page");

  // the heading, the runs that missed the gateway beside it, and the range switch (spec 051);
  // the app owns the pick, stores it and sends it back in update() as state.range
  const range = segment({
    label: "Totals range",
    options: RANGES.map((r) => ({ value: r, text: RANGE_BUTTONS[r], title: RANGE_TITLES[r] })),
    value: "today",
    onPick: (r) => handlers.onRange && handlers.onRange(r),
  });
  const title = titleRow({ title: "Sessions", right: range.el });
  // empty, it keeps its place, so nothing moves when it arrives (spec 066 AC10)
  const missed = el("p", "sl-missed");
  title.el.insertBefore(missed, title.el.children[title.el.children.length - 1]);

  // the totals: the strip, and over it, in the same place, what happened when they failed
  const totals = strip("Totals");
  const totalsFailed = el("div", "sl-totals-failed");
  totalsFailed.hidden = true;
  const totalsBox = el("div", "sl-totals");
  totalsBox.append(totals.el, totalsFailed);

  const bar = el("div", "sl-filters");
  // The server searches: the page only reports the text, once typing settles; Enter, the box's
  // × and Esc report at once.
  const search = searchBox({ label: "Search sessions", cls: "sl-search", onSearch: (q) => handlers.onQuery && handlers.onQuery(q, true) });
  const input = search.el;
  const kinds = segment({
    label: "Show",
    options: FILTERS.map((k) => ({ value: k, text: FILTER_LABELS[k], title: k === "hooks" ? termHelp("no-model-calls") : "" })),
    value: "all",
    // the URL owns the kind: the app sets the hash, and the new kind comes back in update()
    onPick: (k) => {
      kinds.set(kind);
      search.cancel();
      if (handlers.onKind) handlers.onKind(k);
    },
  });
  // The account filter (spec 064) is there only when there is more than one to pick (AC16). It
  // stands last on the left and keeps its place while unseen, so nothing moves when it comes.
  const accounts = dropdown({
    label: "Account",
    onPick: (v) => {
      search.cancel();
      if (handlers.onAccount) handlers.onAccount(v);
    },
  });
  accounts.el.classList.add("sl-account");
  accounts.el.classList.add("off");
  bar.append(input, kinds.el, accounts.el);

  const list = el("div", "sp-list");
  list.tabIndex = -1;

  const foot = el("div", "sl-foot");
  const pages = pager({ go: (d) => handlers.onPage && handlers.onPage((state.page || 1) + d) });
  pages.el.hidden = true;
  // The list's status line sits beside the pager, below the fixed-height box, so it never
  // moves the rows: how many rows a filter is still checking (spec 043 AC6), or that the
  // follow-up gave up, with a Retry (E1). One polite live region, built once.
  const status = el("div", "sp-status");
  status.setAttribute("aria-live", "polite");
  const checkingMsg = el("span", "muted");
  const stalledMsg = el("span", "muted", "Details are not available yet");
  const stalledRetry = button("btn sm", "Try again", () => handlers.onRetry && handlers.onRetry());
  for (const e of [checkingMsg, stalledMsg, stalledRetry]) e.hidden = true;
  status.append(checkingMsg, stalledMsg, stalledRetry);
  foot.append(pages.el, status);

  // the cost and tool tables of the range (spec 070), under the rows they load after; they are
  // not seen until the rows are here
  const cards = [createCostsCard(handlers.getJSON), createToolsCard(handlers.getJSON)];
  const cardBox = el("div", "sp-cards off");
  cardBox.append(...cards.map((c) => c.el));
  const untied = el("p", "sl-untied");
  // firstRun is the page of a store with no session yet (073 AC26): three steps and whether the
  // gateway records. show(on, missed) puts it on screen or takes it off; missed is the line for
  // runs that were not captured.
  function firstRun() {
    const box = el("div", "sl-first");
    box.hidden = true;
    const steps = el("ol", "sl-steps");
    for (const [head, text, command] of [
      ["Open a new terminal", "Terminals that were open before the install do not go through the gateway.", ""],
      ["Start your coding agent and ask it something", "", ""],
      ["Nothing here after a minute? Check the setup", "It names what is wrong and how to fix it.", "gateway doctor"],
    ]) {
      const step = el("li");
      step.append(el("h2", "", head));
      if (text) step.append(el("p", "", text));
      if (command) step.append(commandLine(command));
      steps.append(step);
    }
    const card = el("div", "sl-recording");
    const mark = el("span", "sl-state");
    mark.setAttribute("aria-live", "polite");
    const up = el("span", "sl-up");
    const where = el("span", "sl-where", "Stored only on this computer. ");
    const what = el("a", "", "What gets recorded");
    what.href = "#/help";
    where.append(what);
    card.append(mark, up, where);
    const runs = el("p", "sl-first-missed");
    box.append(
      el("h1", "", "Waiting for your first session"),
      el("p", "sl-lead", "The gateway is running. Use your coding agent as you always do, and each session shows up here with its prompts, commands, changed files and cost. This page updates by itself."),
      steps,
      card,
      runs,
    );

    let shownNow = false;
    let read = 0; // the health read that may still answer
    let said = "";
    const draw = (health) => {
      const r = recordingState(health);
      const key = JSON.stringify(r);
      if (key === said) return;
      said = key;
      mark.replaceChildren(chip(r.tone, r.text, { glyph: r.glyph }));
      setText(up, r.up);
    };
    function show(on, missed) {
      setText(runs, missed);
      setHidden(runs, !missed);
      if (on === shownNow) return;
      shownNow = on;
      box.hidden = !on;
      const mine = ++read;
      if (!on) return;
      draw(null);
      let p;
      try {
        p = Promise.resolve(handlers.readHealth ? handlers.readHealth() : false);
      } catch {
        p = Promise.resolve(false);
      }
      // an answer for a page that is gone (rows arrived) is dropped
      const answer = (v) => mine === read && draw(v && typeof v === "object" ? v : false);
      p.then(answer, () => answer(false));
    }
    return { el: box, show };
  }
  // the first run takes the place of everything but the line for what has no session
  const first = firstRun();
  root.append(title.el, totalsBox, bar, list, foot, cardBox, first.el, untied);
  let fed = false; // update() has given the page its state

  let kind = "all";
  let lastPage = 1;
  let state = { items: [], next_after: null, error: "", loaded: true, page: 1, today: null, ungrouped: { items: [], next_after: null }, unassigned: 0, unassignedGroups: null };

  // narrowed says whether a filter or the search is on
  const narrowed = () => kind !== "all" || (state.q || "") !== "" || (state.account || "") !== "";

  // drawAccounts offers the labels of the answer; a picked label it does not have (yet) stays
  // as an option.
  const manyAccounts = () => (state.accounts || []).length > 1;
  function drawAccounts() {
    const value = state.account || "";
    const names = [...(state.accounts || [])];
    if (value && !names.includes(value)) names.push(value);
    accounts.set([{ value: "", text: "All accounts" }, ...names.map((n) => ({ value: n, text: n }))], value);
    const off = !manyAccounts() && !value;
    if (off) accounts.el.classList.add("off");
    else accounts.el.classList.remove("off");
  }

  // drawPager draws the pager: "Page N of M" ("Page N" when filtered: only each page's
  // next_after says more follow) and the count. A button that has just become disabled cannot
  // keep focus: the other arrow takes it, else the list box.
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
    // an error keeps the pager, so a failed page is never a dead end (spec 042 AC2, spec 030
    // AC12); a list with nothing in it has none, but keeps its place
    const show = Boolean(state.error) || page > 1 || state.total > 0 || Boolean(state.next_after) || (state.items || []).length > 0;
    pages.el.hidden = !show;
    if (!show) return;
    const was = document.activeElement;
    pages.set({
      page,
      pages: filtering || unknownTotal ? null : last,
      more,
      count: !filtering && state.total > 0 ? plural(state.total, "session") : "",
    });
    if ((was !== pages.prev && was !== pages.next) || !was.disabled) return;
    const other = was === pages.prev ? pages.next : pages.prev;
    (other.disabled ? list : other).focus({ preventScroll: true });
  }
  let selected = "";
  let shown = [];
  let retryBtn = null; // the Try again button now in the box, if any
  // The table and one row per session id are kept across redraws (F1): a live update
  // refills the rows in place and moves only rows whose place changed. When a move takes
  // the focused link out of the page for a moment, focus is put back on it.
  const grid = table({ label: "Sessions", columns: COLUMNS, two: true, cls: "sl-table" });
  const rows = new Map();
  // Selection for export (spec 060): session ids in memory only. It survives paging,
  // filtering and live updates; an id that is no longer listed stays until Clear.
  const picked = new Set();
  const headPick = el("input", "rowpick");
  headPick.type = "checkbox";
  headPick.setAttribute("aria-label", "Select all sessions on this page");
  grid.head.children[0].children[0].append(headPick);
  const exporter = createExportDialog();
  root.append(exporter.el);
  // The hint and the selection bar share one place at the end of the filter row, so ticking a
  // row never moves the list: the one that is not wanted is invisible, and the bar's buttons
  // are also disabled; the count has a reserved width and the "at most" message always holds
  // its text, made visible only past the cap (the stylesheet's .sel-msg.on).
  const hint = el("span", "sl-hint muted", "Tick sessions to export them");
  const selBar = el("div", "sel-bar off");
  selBar.setAttribute("role", "group");
  selBar.setAttribute("aria-label", "Selected sessions");
  const selCount = el("span", "sel-count");
  selCount.setAttribute("aria-live", "polite");
  const selMsg = el("span", "sel-msg muted", `Select at most ${EXPORT_MAX} to export`);
  const selExport = button("btn sm primary", "Export selected", () => {
    if (picked.size === 0 || picked.size > EXPORT_MAX) return;
    exporter.open(selExport, exportIds());
  });
  const selClear = button("btn sm", "Clear", () => {
    picked.clear();
    drawSelection();
  });
  selBar.append(selCount, selMsg, selExport, selClear);
  const actions = el("div", "sl-export");
  actions.append(hint, selBar);
  bar.append(actions);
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
    const hintCls = n === 0 ? "sl-hint muted" : "sl-hint muted off";
    if (hint.className !== hintCls) hint.className = hintCls;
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
  drawSelection();

  function drawRows() {
    if (list.children.length !== 1 || list.children[0] !== grid.el) list.replaceChildren(grid.el);
    const focused = document.activeElement;
    const want = [];
    const keep = new Set();
    const many = manyAccounts();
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
      fillRow(parts, s, s.id === selected, many);
      want.push(parts.tr);
      keep.add(s.id);
    }
    for (const id of [...rows.keys()]) if (!keep.has(id)) rows.delete(id);
    drawSelection();
    // move only the rows that are out of place, so an unchanged row is never re-inserted and
    // a live update does not force a full table layout (spec 042 AC3)
    const moved = want.some((tr, i) => grid.body.children[i] !== tr) || grid.body.children.length !== want.length;
    if (!moved) return;
    reconcile(grid.body, want);
    const back = [...rows.values()].find((p) => p.a === focused);
    if (back && document.activeElement !== focused) focused.focus({ preventScroll: true });
  }

  // What the totals, the last line and the error box were last built from: the totals are
  // rebuilt when they changed (compared by value), the line when its words did and the error
  // box when the error did, so a live session event does not replace nodes it does not change
  // (spec 042 AC3).
  let builtToday = "";
  let builtUntied = "";
  let builtError = null;
  let errorBox = null;
  // The no-match box names the filter and the search, with one next step (spec 046 U8). It is
  // built when its text changes and otherwise left in place, so a button with focus survives a
  // redraw.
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
      const onlySearch = kind === "all" && !state.account;
      emptyBox = stateBox({
        title: text,
        action: {
          text: onlySearch ? "Clear the search" : "Show all sessions",
          onClick: () => {
            search.cancel();
            input.value = "";
            accounts.select.value = "";
            if (handlers.onKind) handlers.onKind("all");
            input.focus({ preventScroll: true }); // the redraw removes this button; keep focus in the list
          },
        },
      });
      emptyBox.className += " sp-empty";
    }
    if (list.children.length !== 1 || list.children[0] !== emptyBox) list.replaceChildren(emptyBox);
  }
  const ungroupedCount = () => (state.ungrouped && state.ungrouped.items ? state.ungrouped.items.length : 0);

  // drawTotals writes the strip. While a range loads, the switch says what was picked and the
  // numbers stay, with the chart's words of their own range, until the answer is here (spec 066
  // AC9, spec 051). With no numbers to keep it holds grey bars; a failed read is said over
  // the strip, in its place, with a way to try again.
  let failedText = null;
  function drawTotals() {
    const picked = RANGES.includes(state.range) ? state.range : "today";
    range.set(picked);
    totalsBox.setAttribute("aria-busy", String(Boolean(state.todayLoading)));
    const t = state.today || null;
    const error = t ? "" : state.todayError || "";
    if (error !== failedText) {
      const had = totalsFailed.contains(document.activeElement);
      failedText = error;
      totalsFailed.hidden = !error;
      totalsBox.className = error ? "sl-totals failed" : "sl-totals";
      if (error) totalsFailed.replaceChildren(failedBox("the totals", null, () => handlers.onRetryTotals && handlers.onRetryTotals()));
      else totalsFailed.replaceChildren();
      if (had) range.option(picked).focus({ preventScroll: true });
    }
    const of = t && RANGES.includes(t.range) ? t.range : picked;
    // compared by value: a refetch returns a new object with equal totals (spec 042)
    const key = `${of} ${JSON.stringify(t)}`;
    if (key === builtToday) return;
    builtToday = key;
    totals.el.setAttribute("aria-label", `Totals, ${RANGE_WORDS[of]}`);
    totals.set(totalsFacts(t, of));
    const runs = uncapturedText(t && t.uncaptured);
    setText(missed, runs);
    setTitle(missed, runs && "Runs of your coding agent while the gateway was down went straight to the provider, so nothing was recorded. gateway doctor lists them too.");
  }

  // drawUntied writes the last line: what is not tied to a session, each part a link to it.
  function drawUntied() {
    const own = state.unassignedGroups ? state.unassignedGroups.harness || 0 : 0;
    const parts = untiedParts(state.ungrouped, state.unassigned, own);
    const key = JSON.stringify(parts);
    if (key === builtUntied) return;
    builtUntied = key;
    const nodes = [];
    parts.forEach((p, i) => {
      const a = el("a", "", p.text);
      a.href = p.href;
      nodes.push(i ? " and " : "Not tied to a session: ", a);
      if (p.after) nodes.push(p.after);
    });
    untied.title = nodes.length ? termHelp("not-tied") : "";
    untied.replaceChildren(...nodes);
  }

  // drawStatus writes the status line; each part only when it changed (spec 042 AC3)
  function drawStatus() {
    const filtering = narrowed();
    const shownList = state.loaded && !state.error;
    const n = filtering && shownList ? state.checking || 0 : 0;
    // a requested page the walk has not reached keeps the URL (spec 043 AC6, D13): say so, so the pager's page and the URL's are not a silent mismatch
    const want = n && state.want && state.want !== state.page ? state.want : 0;
    setText(checkingMsg, n ? `${plural(n, "session")} still being checked${want ? ` — page ${want} shows once they are` : ""}` : "");
    setHidden(checkingMsg, !n);
    const stalled = Boolean(state.stalled) && shownList;
    setHidden(stalledMsg, !stalled);
    setHidden(stalledRetry, !stalled);
  }

  let switching = false; // another account was picked and its rows are not here yet

  // drawFirstRun shows the first run while no session was ever recorded and no filter is on, and
  // only once the list is known. Health is read each time it comes to be shown.
  function drawFirstRun() {
    const on = fed && state.loaded && !state.error && state.items.length === 0 && !(state.total > 0) && !narrowed();
    root.className = on ? "sessions-page first" : "sessions-page";
    first.show(on, uncapturedText(state.today && state.today.uncaptured));
  }

  function redraw() {
    drawAccounts();
    if (Boolean(state.switching) !== switching) {
      switching = Boolean(state.switching);
      list.setAttribute("aria-busy", String(switching));
      if (!switching) list.scrollTop = 0; // other rows start at the top of the box
    }
    if (switching) {
      drawTotals();
      return; // the rows, the pager and the notes change together, with the answer (AC11)
    }
    drawFirstRun();
    drawStatus();
    kinds.set(kind);
    drawTotals();
    // a page change starts at the top of the box
    if ((state.page || 1) !== lastPage) {
      lastPage = state.page || 1;
      list.scrollTop = 0;
    }
    drawPager();
    // a Try again that is replaced (the reload shows grey rows) cannot keep focus: the box takes it
    const retryHadFocus = Boolean(retryBtn) && document.activeElement === retryBtn;
    if (!state.error && retryHadFocus) list.focus({ preventScroll: true });
    drawUntied();
    if (state.error) {
      shown = [];
      selected = "";
      // the error and its retry sit in the box; the pager stays usable (spec 042 AC2). The box
      // is built when the error is new or changed, else left in place (spec 042 AC3).
      if (builtError !== state.error || list.children[0] !== errorBox) {
        errorBox = failedBox("the sessions", { status: state.errorStatus, message: state.error }, () => handlers.onRetry && handlers.onRetry());
        errorBox.className += " sp-error";
        list.replaceChildren(errorBox);
        builtError = state.error;
        retryBtn = errorBox.children[errorBox.children.length - 1];
        if (retryHadFocus) retryBtn.focus({ preventScroll: true });
      }
      return;
    }
    builtError = null;
    errorBox = null;
    if (!state.loaded) {
      shown = [];
      selected = "";
      list.replaceChildren(loader());
      return;
    }
    // the server has filtered and searched: every row held is a row shown
    shown = state.items;
    if (!shown.some((s) => s.id === selected)) selected = "";
    if (shown.length === 0) {
      selected = "";
      if (state.total > 0 && state.next_after) list.replaceChildren(stateBox({ title: `No matches in the newest ${plural(state.scanned || 0, "session")} yet` }));
      else if (narrowed()) drawNoMatch();
      else list.replaceChildren(); // the first run stands in the page's place
    } else {
      drawRows();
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
      if (!document.hidden && root.isConnected !== false) readCards();
    }, wait);
  }

  redraw();
  return {
    el: root,
    update(next) {
      state = { ...state, ...next };
      fed = true;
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
      if (input.value.trim() === q) return;
      search.cancel();
      input.value = q;
    },
    query: () => input.value.trim(),
    account: () => accounts.select.value,
    // cancelSearch drops a search still settling: the page is left, or another pick wins.
    cancelSearch: () => search.cancel(),
    // position is the key bar's session n/total, or null when nothing is selected.
    position() {
      const i = shown.findIndex((s) => s.id === selected);
      return i < 0 ? null : { index: i + 1, total: shown.length };
    },
    select(delta) {
      const i = moveSelection(shown.findIndex((s) => s.id === selected), delta, shown.length);
      selected = i < 0 ? "" : shown[i].id;
      redraw();
      const row = root.querySelector("tr.selected");
      if (row && row.scrollIntoView) row.scrollIntoView({ block: "nearest" });
      return this.position();
    },
    selectedId: () => selected,
  };
}
