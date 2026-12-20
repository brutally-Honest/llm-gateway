import { timeElement } from "./entries.js";
import { COVERAGE, attributionText, changeGlyph, formatBytes, lastID, outcomeGlyph } from "./effects.js";
import { formatDuration, skeleton } from "./fmt.js";
import { termHelp } from "./terms.js";
import { groupBytes, groupHost, groupKey, groupLabel, hiddenCount, hiddenNote, visibleGroups } from "./unassigned-groups.js";
import { card, note, pageBox, pageHead, startText, tableWithHead, unassignedRow } from "./sessions-page.js";

// The unassigned connections page (spec 014 AC15, restyled by spec 017 AC12): the coverage
// line, then the connections as a table and any unassigned file effects as a list, in the
// sessions list's column and cards, each status and label as glyph and word.

function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined) e.textContent = text;
  return e;
}

// effectSection is the "Effect" section of one file effect: a diff when the server has an
// earlier version, else the stored content. It fetches on open, through getJSON, and
// shows a loading line until then. The text goes in through textContent only.
export function effectSection(effect, getJSON) {
  const what = effect.has_diff ? "diff" : "content";
  const reason = effect.has_diff ? "what changed since the previous copy or the last commit" : "the content as stored";
  const body = el("pre", "effect-body muted", "loading…");
  const box = el("section", "effect-block");
  box.append(el("h3", "effect-section", "Effect"), el("p", "muted effect-reason", reason), body);
  getJSON(`effects/${effect.id}/${what}`)
    .then((r) => {
      body.className = "effect-body";
      body.textContent = what === "diff" ? r.diff || "no difference" : r.content;
      if (r.truncated) box.append(el("p", "muted", "diff truncated"));
    })
    .catch((e) => {
      body.className = "effect-body error";
      body.textContent = `not available: ${e.message}`;
    });
  return box;
}

// attribution appends an effect's label and tool as one more text cell; nothing when the
// server sent none.
function attribution(li, e, ctx) {
  const t = attributionText(e.attribution, ctx.toolNos);
  if (t) li.append(el("span", `effect-attribution attribution-${e.attribution.label}`, ` · ${t}`));
}

// fileList lists file effects, each with its change as glyph and word, its path, size and
// label; a diff or content button opens that effect's section below its row, and stays open
// across redraws. ctx = { isOpen(key), setOpen(key, on), getJSON, redraw }.
export function fileList(files, ctx) {
  const list = el("ul", "effects-files");
  for (const e of files) {
    const li = el("li", `effect-row effect-${e.kind}`);
    const change = e.kind === "file_read" ? "read" : e.change;
    li.append(el("span", `effect-change change-${change}`, changeGlyph(change)), el("span", "effect-path", ` ${e.path}`));
    if (e.kind === "file_change") li.append(el("span", "muted", ` ${formatBytes(e.size)}`));
    if (e.detail) li.append(el("span", "muted", ` ${e.detail}`));
    attribution(li, e, ctx);
    if (e.has_diff || e.has_copy) {
      const key = `effect:${e.id}`;
      const b = el("button", "link-button", e.has_diff ? "diff" : "content");
      b.type = "button";
      b.setAttribute("aria-expanded", String(ctx.isOpen(key)));
      b.addEventListener("click", () => {
        ctx.setOpen(key, !ctx.isOpen(key));
        ctx.redraw();
      });
      li.append(el("span", "", " "), b);
      if (ctx.isOpen(key)) li.append(effectSection(e, ctx.getJSON));
    }
    list.append(li);
  }
  return list;
}

// connectionRow is one unassigned connection as the page's table shows it: the sessions
// list's row (client, host, bytes, time) plus its label and outcome as glyph and word, its
// duration and request. A connection with no label is "○ unassigned" (research D45).
export function connectionRow(e) {
  const r = unassignedRow(e);
  return {
    ...r,
    label: attributionText(e.attribution) || "○ unassigned",
    outcome: outcomeGlyph(e.outcome),
    outcomeKey: e.outcome === "ok" ? "ok" : e.outcome === "refused" || e.outcome === "error" ? "failed" : "",
    dur: formatDuration(e.duration_ms ?? null),
    request: e.detail || e.via || "—",
  };
}

// GROUP_ROWS is how many connections a group's expansion reads at a time.
export const GROUP_ROWS = 200;

// unassignedStats are the page's labelled counts: connections, how many are hidden, groups,
// and files when any (spec 060).
export function unassignedStats(data, files, showHarness) {
  const groups = (data && data.groups) || [];
  const hidden = hiddenCount(data, showHarness);
  const nf = files.length;
  return [
    [data ? data.connections : 0, data && data.connections === 1 ? "connection" : "connections"],
    [hidden || null, "hidden"],
    [groups.length, groups.length === 1 ? "group" : "groups"],
    [nf || null, nf === 1 ? "file" : "files"],
  ];
}

function td(tr, text, cls) {
  const c = el("td", cls);
  if (text !== null) c.textContent = text;
  tr.append(c);
  return c;
}

// connectionTable is the table of unassigned connections: one row each with its label,
// client, host, outcome, bytes, duration and request.
function connectionTable(conns) {
  const { table, body } = tableWithHead([["Time", "time"], ["Label", "label"], ["Client", "src"], ["Host", "host"], ["Outcome", "status"], ["Bytes", "bytes"], ["Duration", "dur"], ["Request", "request"]]);
  for (const e of conns) {
    const r = connectionRow(e);
    const tr = document.createElement("tr");
    const t = timeElement(r.at);
    t.textContent = startText(r.at);
    td(tr, null, "time").append(t);
    td(tr, r.label, "label");
    td(tr, r.client, "src");
    td(tr, r.host, "host");
    td(tr, null, "status").append(el("span", r.outcomeKey ? `st st-${r.outcomeKey}` : "st", r.outcome));
    td(tr, r.bytes, "bytes");
    td(tr, r.dur, "dur");
    td(tr, r.request, "request");
    body.append(tr);
  }
  return table;
}

// createUnassignedPage returns { el, render(data) }; data = { groups, files, loading, error,
// showHarness, onToggleHarness } and ctx = { isOpen, setOpen, getJSON, redraw } for the file
// rows' sections. groups is the server's grouping (spec 060): a table of groups, the client's
// own traffic hidden unless showHarness, each group a button that reads its connections when
// opened. A new groups object closes every group.
export function createUnassignedPage(ctx) {
  const box = pageBox("unassigned-page");
  const expanded = new Map(); // groupKey -> { items, loading, error, more }
  let seenGroups = null;

  // paintDetail fills a group's detail cell from its entry.
  function paintDetail(cell, g, entry) {
    cell.replaceChildren();
    if (entry.items.length) cell.append(connectionTable(entry.items));
    if (entry.loading) cell.append(note("muted", "Loading…"));
    if (entry.error) cell.append(note("error", entry.error));
    if (entry.more && !entry.loading) {
      const b = el("button", "link-button group-more", "Show more");
      b.type = "button";
      b.addEventListener("click", () => fetchRows(cell, g, entry));
      cell.append(b);
    }
  }

  async function fetchRows(cell, g, entry) {
    entry.loading = true;
    entry.error = "";
    paintDetail(cell, g, entry);
    try {
      const p = await ctx.getJSON("effects/unassigned", { host: g.host, port: g.port, limit: GROUP_ROWS, after: lastID(entry.items) || undefined });
      const rows = (p && p.effects) || [];
      entry.items = entry.items.concat(rows);
      entry.more = rows.length >= GROUP_ROWS;
    } catch (e) {
      entry.error = `not available: ${e.message}`;
    }
    entry.loading = false;
    if (expanded.get(groupKey(g)) === entry) paintDetail(cell, g, entry);
  }

  function groupRows(groups, body, cols) {
    for (const g of groups) {
      const key = groupKey(g);
      const tr = el("tr", "group-row");
      const detailTr = el("tr", "group-detail");
      const cell = el("td", "group-cell");
      cell.colSpan = cols;
      detailTr.append(cell);
      const b = el("button", "link-button group-toggle");
      b.type = "button";
      const glyph = el("span", "group-glyph", "▸");
      glyph.setAttribute("aria-hidden", "true");
      const name = el("span", "group-name", groupHost(g));
      b.append(glyph, el("span", "", " "), name);
      const sync = () => {
        const open = expanded.has(key);
        b.setAttribute("aria-expanded", String(open));
        glyph.textContent = open ? "▾" : "▸";
        detailTr.hidden = !open;
        if (!open) cell.replaceChildren();
      };
      b.addEventListener("click", () => {
        if (expanded.has(key)) {
          expanded.delete(key);
          sync();
          return;
        }
        const entry = { items: [], loading: false, error: "", more: false };
        expanded.set(key, entry);
        sync();
        fetchRows(cell, g, entry);
      });
      const t = timeElement(g.last);
      t.textContent = startText(g.last);
      td(tr, null, "host").append(b);
      if (cols === 5) td(tr, groupLabel(g), "label");
      td(tr, String(g.count), "count");
      td(tr, groupBytes(g), "bytes");
      td(tr, null, "time").append(t);
      body.append(tr, detailTr);
      sync();
      const open = expanded.get(key);
      if (open) paintDetail(cell, g, open);
    }
  }

  return {
    el: box,
    render({ groups = null, files = [], loading = false, error = "", showHarness = false, onToggleHarness }) {
      if (groups !== seenGroups) {
        seenGroups = groups;
        expanded.clear();
      }
      const head = pageHead("Unassigned connections", loading || error ? [] : unassignedStats(groups, files, showHarness));
      head.children[0].title = termHelp("unassigned");
      box.replaceChildren(head);
      box.append(note("muted", "Connections made while no session, or more than one, was active."), note("muted effects-coverage", COVERAGE));
      if (error) return box.append(card(note("error", error)));
      if (loading) return box.append(card(skeleton("Loading…", 4, "rows")));
      const total = groups ? groups.connections : 0;
      if (!total && !files.length) return box.append(card(note("empty", "No unassigned connections.")));
      if (total) {
        const visible = visibleGroups(groups, showHarness);
        const hidden = hiddenNote(groups, showHarness, onToggleHarness, box);
        if (hidden) box.append(hidden);
        if (visible.length) {
          const cols = visible.some((g) => g.harness) ? 5 : 4;
          const { table, body } = tableWithHead([
            ["Host", "host"], ...(cols === 5 ? [["Label", "label"]] : []), ["Connections", "count"], ["Bytes", "bytes"], ["Last seen", "time"],
          ]);
          groupRows(visible, body, cols);
          box.append(card(table));
        }
      }
      if (files.length) {
        const h = el("h2", "page-sub", "Files");
        box.append(h, card(fileList(files, ctx)));
      }
    },
  };
}
