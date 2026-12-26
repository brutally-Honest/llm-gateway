import { button, bytes, dur, el, num, plural, signed, timeNode, tokens, when } from "./fmt.js";
import { cell, chip, pathNode, segment, showAll, table } from "./parts.js";
import { chipTitle, worded } from "./terms.js";

// The session's tabs (spec 016 AC9, AC10): Files, Commands, Sites and Context, beside the
// story. Every row, count and sentence comes from the view; rows open the details dialog, and
// a model call opens the call details dialog (spec 017 AC5).
// ctx: { open(key, opener), callHref(exchangeId), noteOpener(node), showTurn(n),
// place(elementId), tools, end }.
// ctx.tools is the Tools tab (tools-tab.js), which loads its own figures (spec 070).

const TABS = [
  { id: "files", label: "Files", count: (v) => (v.files.changed || []).length },
  { id: "commands", label: "Commands", count: (v) => (v.commands.items || []).length + (v.commands.yours || []).length },
  { id: "sites", label: "Sites", count: (v) => (v.sites.items || []).length },
  { id: "tools", label: "Tools", count: () => null },
  { id: "context", label: "Context", count: () => null },
];

const cap = (s) => (s ? s[0].toUpperCase() + s.slice(1) : "");
const where = (e) => (e && (e.where || (e.turn ? `turn ${e.turn}` : ""))) || "";

// MANY is the longest list that opens here in full without also naming the Files page.
const MANY = 200;

// linkTo is a model call's link to the call details dialog.
function linkTo(ctx, exchangeId, text) {
  const a = el("a", "linkish", text);
  a.href = ctx.callHref ? ctx.callHref(exchangeId) : "#";
  if (ctx.noteOpener) a.addEventListener("click", () => ctx.noteOpener(a));
  return a;
}

// act is a button in a row. key names it, so the focus finds it again after a redraw.
function act(text, key, run, cls = "linkish") {
  const b = button(cls, text, run && (() => run(b)));
  b.dataset.k = key;
  return b;
}

// openBtn opens key in the details dialog.
const openBtn = (ctx, key, text, cls) => act(text, `open:${key}`, (b) => ctx.open && ctx.open(key, b), cls);

// turnLink goes to a turn in the story, or to the row an effect has there.
const turnLink = (ctx, n, key) => act(`turn ${n}`, `${key}:turn`, () => ctx.showTurn && ctx.showTurn(n));
const placeLink = (ctx, e, key) => (where(e) && e.id !== undefined ? act(where(e), `${key}:where`, () => ctx.place && ctx.place(`eff-${e.id}`)) : null);

const row = (...cells) => {
  const tr = el("tr");
  tr.append(...cells);
  return tr;
};

// listTable is a table of a tab: its first rows, then "Show all N", which stays pressed
// through a live update. It returns the nodes to put in the panel.
function listTable(ctx, key, { label, columns, rows, what, first }) {
  const t = table({ label, columns, cls: `list ${key.split(":")[0]}-t` });
  const box = el("div", "tbox");
  box.append(t.el);
  const more = showAll(rows, (shown) => t.body.replaceChildren(...shown), { first, what, open: { has: () => ctx.shown.has(key), add: () => ctx.shown.add(key) } });
  return more ? [box, more] : [box];
}

const lines = (a, d) => {
  const s = el("span", "lines");
  s.append(el("span", "a", `+${a}`), " ", el("span", "d", `−${d}`));
  return s;
};

// sumLine is a tab's one-line summary, under its lead (027 C4: it was the overview's card).
function sumLine(...parts) {
  const p = el("p", "sum");
  p.append(...parts);
  return p;
}

const note = (text) => el("p", "muted-note", text);
const head = (text) => el("h3", "", text);

const FILE_COLUMNS = [{ text: "File", cls: "c-main" }, { text: "What happened", cls: "c-what" }, { text: "Lines", cls: "c-num r" }, { text: "Turn", cls: "c-turn" }, { text: "Details", cls: "c-act", sr: true }];

// pathCell is a file as its name, whole, and its folder, cut; the full path on hover.
const pathCell = (it) => cell(pathNode(it.path, it.full_path || it.path), "c-main", "");

// changedRow is a changed file. Its diffs are in the dialog "Details" opens.
function changedRow(it, ctx, scope) {
  const last = it.last || {};
  const key = `${scope}:${it.full_path}`;
  const changes = it.changes || [];
  const word = changes.length > 1 ? `changed ${changes.length}×` : last.change || "changed";
  const reads = (it.reads || []).length;
  const size = last.size !== undefined && last.size !== null ? bytes(last.size) : "—";
  return row(
    pathCell(it),
    cell(el("span", last.change === "deleted" ? "bad" : "", word), "c-what", reads ? `${word}, read ${reads}×` : word),
    cell(it.lines ? lines(it.added, it.removed) : size, "c-num r", it.lines ? "" : "size now"),
    cell(placeLink(ctx, last, key) || where(last) || "—", "c-turn", where(last)),
    cell(openBtn(ctx, `file:${it.full_path}`, "Details"), "c-act", ""),
  );
}

function filesPanel(f, ctx) {
  const out = [el("p", "lead", f.coverage)];
  // folders the gateway gave up watching (spec 052 AC21): their changes are not in this list
  if ((f.unwatched || []).length) out.push(note(`Too big to watch: ${f.unwatched.join(", ")}. File changes there are not tracked in this session.`));
  if (f.sum) out.push(sumLine(el("span", "a", `+${f.sum.added ?? 0}`), " ", el("span", "d", `−${f.sum.removed ?? 0}`), ` lines · ${f.sum.read ?? 0} read`));
  if (f.empty) {
    out.push(note(f.empty));
    return out;
  }
  const changed = f.changed || [];
  const read = f.read || [];
  // Changed is by file or by turn (027 C5): the server sends both, the switch only picks one
  const top = el("div", "with-seg");
  top.append(head(`Changed · ${changed.length}`));
  const box = el("div", "changed");
  const draw = () => {
    const byTurn = ctx.filesBy.mode === "turn";
    let rows;
    if (byTurn) {
      // newest turn first, like the story (027 newest-first)
      rows = [...(f.by_turn || [])].reverse().flatMap((g) => {
        const th = el("th", "fgroup", `${g.label} · ${plural((g.files || []).length, "file")}`);
        th.setAttribute("colspan", String(FILE_COLUMNS.length));
        th.scope = "colgroup";
        return [row(th), ...(g.files || []).map((it) => changedRow(it, ctx, `t${g.turn || 0}-${g.label}`))];
      });
    } else {
      rows = changed.map((it) => changedRow(it, ctx, "all"));
    }
    box.replaceChildren(...listTable(ctx, byTurn ? "files:turn" : "files", { label: "Changed files", columns: FILE_COLUMNS, rows, what: byTurn ? "rows" : "files" }));
  };
  if ((f.by_turn || []).length > 1) {
    const seg = segment({
      label: "Show changed files",
      options: [{ value: "file", text: "By file" }, { value: "turn", text: "By turn" }],
      value: ctx.filesBy.mode,
      small: true,
      onPick: (mode) => {
        ctx.filesBy.mode = mode;
        draw();
      },
    });
    for (const m of ["file", "turn"]) seg.option(m).dataset.k = `by:${m}`;
    top.append(seg.el);
  } else {
    ctx.filesBy.mode = "file";
  }
  if (changed.length) {
    draw();
    out.push(top, box);
  }
  if (read.length) {
    const rows = read.map((it) => row(
      pathCell(it),
      cell(it.count > 1 ? `read ${it.count}×` : "read", "c-what"),
      cell("", "c-num r"),
      cell(it.where || "—", "c-turn", it.where || ""),
      cell(openBtn(ctx, `file:${it.full_path}`, "Details"), "c-act", ""),
    ));
    out.push(head(`Read · ${read.length}`), ...listTable(ctx, "read", { label: "Files read", columns: FILE_COLUMNS, rows, what: "files" }));
  }
  const searches = f.searches || [];
  if (searches.length) {
    const rows = searches.map((it) => {
      const b = openBtn(ctx, `tool:${it.tool_id}`, undefined, "linkish one-line");
      b.append(it.summary ? el("code", "", it.summary) : it.name);
      return row(
        cell(b, "c-main", it.summary || it.name),
        cell(it.name, "c-what"),
        cell(it.agent ? `subagent ${worded(it.agent)}` : "", "c-num"),
        cell(it.where || "—", "c-turn", it.where || ""),
        cell("", "c-act"),
      );
    });
    out.push(head(`Searched · ${searches.length}`), ...listTable(ctx, "searches", { label: "Searches", columns: [{ text: "Search", cls: "c-main" }, { text: "Tool", cls: "c-what" }, { text: "Who", cls: "c-num" }, { text: "Turn", cls: "c-turn" }, { text: "", cls: "c-act", sr: true }], rows, what: "searches" }));
  }
  if (changed.length > MANY || read.length > MANY) {
    const p = el("p", "muted-note", "A list this long is also on the ");
    const a = el("a", "", "Files page");
    a.href = "#/files";
    p.append(a, ".");
    out.push(p);
  }
  return out;
}

const CMD_COLUMNS = [{ text: "Command", cls: "c-main" }, { text: "State", cls: "c-state" }, { text: "Turn", cls: "c-turn" }, { text: "Time", cls: "c-num r" }];

function commandsPanel(c, ctx) {
  const out = [el("p", "lead", c.coverage)];
  if (c.sum) {
    // the longest command on one line, cut with an ellipsis; the whole command on hover
    const longest = el("span", "one-line", c.sum.longest ? `longest ${dur(c.sum.longest_ms)} · ${c.sum.longest}` : "none ran");
    if (c.sum.longest) longest.title = c.sum.longest;
    out.push(sumLine(longest));
  }
  // the ! commands the user ran are listed apart from the ones the agent ran (spec 070)
  const yours = c.yours || [];
  if (yours.length) {
    const rows = yours.map((y) => {
      const first = String(y.stdout || y.stderr || "").trim().split("\n")[0];
      const b = act(undefined, `yours:${y.turn}:${y.text}`, () => ctx.showTurn && ctx.showTurn(y.turn), "linkish one-line");
      b.append(el("code", "", y.text));
      return row(cell(b, "c-main", [y.text, first].filter(Boolean).join("\n")), cell("not reported", "c-state"), cell(y.turn ? turnLink(ctx, y.turn, `yours:${y.turn}`) : "—", "c-turn", ""), cell("—", "c-num r", "not reported"));
    });
    out.push(head(`You ran · ${yours.length}`), ...listTable(ctx, "yours", { label: "Commands you ran", columns: CMD_COLUMNS, rows, what: "commands" }));
  }
  if (c.empty) {
    // the server's note says no command was seen at all, which yours would contradict
    out.push(note(yours.length ? "The agent ran no commands." : c.empty));
    return out;
  }
  const items = c.items || [];
  if (yours.length) out.push(head(`The agent ran · ${items.length}`));
  const rows = items.map((it) => {
    const b = openBtn(ctx, `tool:${it.tool_id}`, undefined, "linkish one-line");
    b.append(it.summary ? el("code", "", it.summary) : "(no command text)");
    const hover = [it.summary, it.did, it.hooks_only ? "reported only by the hooks" : ""].filter(Boolean).join("\n");
    const state = chip(it.chip === "failed" ? "bad" : it.chip === "ok" ? "ok" : "", it.state.word, { glyph: it.state.glyph, title: chipTitle(it) });
    const time = it.dur_ms === undefined || it.dur_ms === null ? "—" : `${it.approx ? "≈" : ""}${dur(it.dur_ms)}`;
    return row(cell(b, "c-main", hover), cell(state, "c-state", ""), cell(it.turn ? turnLink(ctx, it.turn, `cmd:${it.tool_id}`) : "—", "c-turn", ""), cell(time, "c-num r"));
  });
  if (rows.length) out.push(...listTable(ctx, "commands", { label: "Commands the agent ran", columns: CMD_COLUMNS, rows, what: "commands" }));
  return out;
}

function sitesPanel(s, ctx) {
  const out = [el("p", "lead", s.coverage)];
  if (s.sum) out.push(sumLine(plural(s.sum.connections ?? 0, "connection")));
  if (s.empty) out.push(note(s.empty));
  else {
    const rows = (s.items || []).map((it) => {
      const name = it.port && it.port !== 443 ? `${it.host}:${it.port}` : it.host;
      const b = openBtn(ctx, `site:${it.host}`, name, "linkish host");
      return row(
        cell(b, "c-main", name),
        cell(num(it.connections), "c-num r"),
        cell(`↓ ${bytes(it.down)} ↑ ${bytes(it.up)}`, "c-bytes r"),
        cell(it.where || "—", "c-turn", it.where || ""),
      );
    });
    out.push(...listTable(ctx, "sites", { label: "Sites", columns: [{ text: "Host", cls: "c-main" }, { text: "Connections", cls: "c-num r" }, { text: "Bytes", cls: "c-bytes r" }, { text: "Turn", cls: "c-turn" }], rows, what: "sites" }));
  }
  const u = s.unassigned;
  if (u && u.count) {
    const p = el("p", "tabfoot", "Not tied to a session: ");
    const a = el("a", "", plural(u.count, "connection"));
    a.href = "#/effects/unassigned";
    p.append(a, ` to ${u.host} at ${when(u.at)}${u.label ? `, ${u.label}` : ""}.`);
    out.push(p);
  }
  return out;
}

const CTX_COLUMNS = [{ text: "Call", cls: "c-call" }, { text: "Tokens", cls: "c-num r" }, { text: "Change", cls: "c-num r" }, { text: "Turn", cls: "c-turn" }, { text: "Added", cls: "c-main" }];

// ctxTable is a thread's calls; each row keeps its turn, so the chart can show it.
function ctxTable(list, ctx, label) {
  const t = table({ label, columns: CTX_COLUMNS, cls: "list ctx-t" });
  for (const r of list) {
    const why = worded(r.why || "");
    const tr = row(
      cell(linkTo(ctx, r.exchange_id, `#${r.n}`), "c-call", ""),
      cell(num(r.ctx), "c-num r"),
      cell(signed(r.delta), "c-num r"),
      cell(r.turn ? `turn ${r.turn}` : "—", "c-turn"),
      cell(why, "c-main", why),
    );
    tr.dataset.turn = String(r.turn || 0);
    t.body.append(tr);
  }
  const box = el("div", "tbox");
  box.append(t.el);
  return { el: box, body: t.body };
}

// LABELS is how many turn labels fit under the chart; past that every k-th is shown, the
// first and last always.
const LABELS = 24;

// chart is the main thread's context as one bar per turn (Karthik 2026-11-13, replacing
// one bar per call): the bar is the context at the turn's last call over the peak, its
// darker cap what the turn added since its first call. A bar shows that turn's calls in
// the list below.
function chart(c, pick) {
  const box = el("div", "ctxchart");
  box.setAttribute("role", "group");
  box.setAttribute("aria-label", "Context at the end of each turn");
  const groups = [];
  for (const r of c.main || []) {
    if (!groups.length || groups[groups.length - 1].turn !== (r.turn || 0)) groups.push({ turn: r.turn || 0, rows: [] });
    groups[groups.length - 1].rows.push(r);
  }
  const every = Math.ceil(groups.length / LABELS);
  groups.forEach((g, i) => {
    const known = g.rows.filter((r) => r.ctx !== null && r.ctx !== undefined);
    const last = known.length ? known[known.length - 1].ctx : null;
    const first = known.length ? known[0].ctx : null;
    const ct = el("div", "ct");
    const bars = el("div", "bars");
    const name = g.turn ? `Turn ${g.turn}` : "Before the first prompt";
    const grew = last !== null && first !== null ? last - first : null;
    const b = button("tbar", undefined, () => pick(g.turn));
    b.style.transform = `scaleY(${(c.peak > 0 && last !== null ? last / c.peak : 0).toFixed(3)})`;
    if (grew > 0 && last > 0) {
      // the cap and the rest share the bar's height in proportion to their tokens
      const cap = el("span", "cap");
      cap.style.flexGrow = String(grew);
      const rest = el("span", "rest");
      rest.style.flexGrow = String(last - grew);
      b.append(cap, rest);
    }
    b.setAttribute("aria-label", `${name}: ${num(last)} tokens at its end${grew ? `, ${signed(grew)} inside the turn` : ""}`);
    bars.append(b);
    const label = i === 0 || i === groups.length - 1 || i % every === 0 ? (g.turn ? `T${g.turn}` : "·") : "";
    ct.append(bars, el("span", "tl2", label));
    box.append(ct);
  });
  return box;
}

// facts is a list of labelled values.
function factList(cls, pairs) {
  const dl = el("dl", `facts ${cls}`);
  for (const [l, v, hover] of pairs) {
    const d = el("div");
    const dd = el("dd", "", v);
    if (hover) dd.title = hover;
    d.append(el("dt", "", l), dd);
    dl.append(d);
  }
  return dl;
}

// sideName is a side call's link, with the subagent that made it.
function sideName(ctx, s) {
  const box = el("span");
  box.append(linkTo(ctx, s.exchange_id, `#${s.n} ${s.name}`));
  if (s.agent) box.append(el("span", "muted", ` · ${worded(s.agent)}`));
  return box;
}

function contextPanel(c, ctx) {
  const out = [el("p", "lead", c.coverage)];
  out.push(factList("ctx-facts", [["Now", num(c.now)], ["First call", num(c.first)], ["Grew by", signed(c.growth)]]));
  if ((c.main || []).length) {
    const list = ctxTable(c.main, ctx, "The main agent’s calls");
    const pick = (turn) => {
      const tr = Array.from(list.body.children).find((x) => x.dataset.turn === String(turn || 0));
      if (!tr) return;
      if (typeof tr.scrollIntoView === "function") tr.scrollIntoView({ block: "center", behavior: "smooth" });
      if (tr.classList) {
        tr.classList.remove("flash");
        void tr.offsetWidth;
        tr.classList.add("flash");
      }
    };
    out.push(chart(c, pick));
    out.push(head(`Main agent · ${plural(c.main.length, "model call")}`), list.el);
  }
  for (const th of c.subs || []) out.push(head(`${worded(th.label)} · its own context`), ctxTable(th.rows || [], ctx, `${worded(th.label)} calls`).el);
  if (c.note) out.push(el("p", "tabfoot", worded(c.note)));
  // the side calls and the session's tokens close the tab (073 AC22)
  const side = c.side || [];
  if (side.length) {
    const rows = side.map((s) => row(
      cell(sideName(ctx, s), "c-main", [s.name, s.agent ? worded(s.agent) : ""].filter(Boolean).join(" · ")),
      cell(timeNode(s.at), "c-time", ""),
      cell(s.status, "c-what"),
      cell(dur(s.dur_ms ?? 0), "c-num r"),
    ));
    out.push(head(`Side calls · ${side.length}`), note("The agent’s own calls: never a turn, never counted as an error."), ...listTable(ctx, "side", { label: "Side calls", columns: [{ text: "Call", cls: "c-main" }, { text: "Time", cls: "c-time" }, { text: "Status", cls: "c-what" }, { text: "Took", cls: "c-num r" }], rows, what: "side calls" }));
  }
  const tk = c.tokens;
  if (tk) {
    const pair = (l, v) => [l, tokens(v), v === null || v === undefined ? "" : `${num(v)} tokens`];
    out.push(head("Tokens"), factList("token-facts", [pair("Tokens in", tk.input), pair("Tokens out", tk.output), pair("Cache write", tk.cache_write), pair("Cache read", tk.cache_read)]));
    if (tk.incomplete) out.push(note("Some calls did not report their tokens."));
  }
  return out;
}

const PANELS = { files: filesPanel, commands: commandsPanel, sites: sitesPanel, context: contextPanel };
// each tab draws its part of the view and, under its lead, the overview's summary of it (027 C4)
const ov = (v) => v.overview || {};
const SOURCE = {
  files: (v) => v.files && { ...v.files, sum: ov(v).files },
  commands: (v) => v.commands && { ...v.commands, sum: ov(v).commands },
  sites: (v) => v.sites && { ...v.sites, sum: ov(v).sites },
  context: (v) => v.context && { ...v.context, tokens: ov(v).tokens, side: v.side_calls },
};

const named = (n, key) => (n.dataset && n.dataset.k === key ? n : Array.from(n.children || []).reduce((hit, c) => hit || named(c, key), null));

// keepFocus runs redraw and hands the focus to the new button of the same name, so a live
// update does not drop it.
function keepFocus(panel, redraw) {
  let at = globalThis.document.activeElement;
  const key = at && at.dataset && at.dataset.k;
  while (at && at !== panel) at = at.parentNode;
  redraw();
  const twin = key && at ? named(panel, key) : null;
  if (twin) twin.focus({ preventScroll: true });
}

// ctx.lead, when given, is a first tab the page owns: { id, label, count(view), el }. Its
// panel is ctx.lead.el, never redrawn here (spec 027 C4: the story is the first tab).
export function createSideCard(ctx = {}) {
  // the lists shown whole, and by file or by turn, stay as they were when a live update
  // redraws a tab
  ctx = { ...ctx, shown: new Set(), filesBy: { mode: "file" } };
  const lead = ctx.lead || null;
  const tools = ctx.tools && ctx.tools.el ? ctx.tools : null;
  const own = TABS.filter((t) => t.id !== "tools" || tools);
  const specs = lead ? [lead, ...own] : own;
  const root = el(lead ? "section" : "aside", lead ? "sesstabs" : "sidebar card");
  root.setAttribute("aria-label", lead ? "The session" : "What this session touched");
  const list = el("div", "tabs");
  list.setAttribute("role", "tablist");
  const names = own.map((t) => t.label.toLowerCase());
  const all = `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
  list.setAttribute("aria-label", lead ? `${lead.label}, ${all}` : all[0].toUpperCase() + all.slice(1));
  const scroll = el("div", lead ? "tabpanels" : "scroll");
  // ctx.end stands at the tab row's right end, on the lead tab only
  const bar = el("div", "tabs-row");
  bar.append(list);
  if (ctx.end) bar.append(ctx.end);
  root.append(bar, scroll);
  let selected = lead ? lead.id : "files";
  const tabs = new Map();
  const panels = new Map();
  const sigs = new Map();

  function select(id, focus = false) {
    if (!tabs.has(id)) return;
    selected = id;
    for (const [tid, t] of tabs) {
      const on = tid === id;
      t.btn.setAttribute("aria-selected", String(on));
      t.btn.tabIndex = on ? 0 : -1;
      panels.get(tid).hidden = !on;
      if (on && focus && typeof t.btn.focus === "function") t.btn.focus();
    }
    if (ctx.end) ctx.end.classList[lead && id === lead.id ? "remove" : "add"]("off");
    if (tools) tools.setOpen(id === "tools");
  }

  specs.forEach((spec, i) => {
    const btn = button("tab", spec.label, () => select(spec.id, true));
    btn.id = `tab-${spec.id}`;
    btn.setAttribute("role", "tab");
    btn.setAttribute("aria-controls", `tp-${spec.id}`);
    const count = el("b");
    btn.append(count);
    // arrow keys move between tabs (roving tabindex)
    btn.addEventListener("keydown", (e) => {
      const k = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: specs.length - 1 }[e.key];
      if (k === undefined) return;
      if (e.preventDefault) e.preventDefault();
      select(specs[(k + specs.length) % specs.length].id, true);
    });
    list.append(btn);
    tabs.set(spec.id, { btn, count, spec });
    const panel = el("div", "tabp");
    panel.id = `tp-${spec.id}`;
    panel.setAttribute("role", "tabpanel");
    panel.setAttribute("aria-labelledby", btn.id);
    if (spec === lead) panel.append(lead.el);
    if (spec.id === "tools") panel.append(tools.el);
    scroll.append(panel);
    panels.set(spec.id, panel);
  });
  select(selected);

  return {
    el: root,
    // update redraws a tab only when its part of the view changed, so a live update keeps
    // focus and scroll inside unchanged tabs.
    update(view) {
      if (!view) return;
      if (tools) tools.changed(view);
      for (const [id, t] of tabs) {
        if (id === "tools") continue;
        if (t.spec === lead) {
          const n = lead.count(view);
          t.count.textContent = n === null || n === undefined ? "" : String(n);
          continue;
        }
        const data = SOURCE[id](view) || {};
        const n = t.spec.count({ ...view, files: view.files || {}, commands: view.commands || {}, sites: view.sites || {} });
        t.count.textContent = n === null ? "" : String(n);
        const sig = JSON.stringify(data);
        if (sigs.get(id) === sig) continue;
        sigs.set(id, sig);
        keepFocus(panels.get(id), () => panels.get(id).replaceChildren(...PANELS[id](data, ctx)));
      }
    },
    select,
    selected: () => selected,
  };
}
