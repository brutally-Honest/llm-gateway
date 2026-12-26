import { COVERAGE, attributionText, changeGlyph, lastID, outcomeGlyph } from "./effects.js";
import { bytes, button, dur, el, plural, reconcile, timeNode } from "./fmt.js";
import { cell, chip, failedBox, keepFocus, loadingBox, pager, pathNode, showAll, stateBox, table, titleRow } from "./parts.js";
import { breadcrumb } from "./route.js";
import { clientName, termHelp } from "./terms.js";
import { groupBytes, groupHost, groupKey, groupLabel, hiddenNote, visibleGroups } from "./unassigned-groups.js";

// The connections that are not tied to a session (#/effects/unassigned, specs 014 AC15 and 060,
// 073 AC13 and AC18): one row per host and port, which opens to its connections, then the file
// changes no session claims.

// GROUP_ROWS is how many connections a group's expansion reads at a time; PAGE_ROWS is how many
// hosts one page of the list shows.
export const GROUP_ROWS = 200;
export const PAGE_ROWS = 50;

// hostNode is a host and port that may wrap after a dot, a dash or a colon, and nowhere else.
export function hostNode(text) {
  const box = el("span", "group-name");
  for (const part of String(text).split(/(?<=[.:-])/)) box.append(part, el("wbr"));
  return box;
}

// effectBody is what one file change opens to: a diff when the server has an earlier version, else
// the stored content. It is read once, when it opens; the text goes in through textContent only.
export function effectBody(effect, getJSON) {
  const what = effect.has_diff ? "diff" : "content";
  const pre = el("pre", "effect-body", "Loading…");
  const box = el("div");
  box.append(el("p", "effect-reason", effect.has_diff ? "What changed since the copy before it, or the last commit." : "The content as it was stored."), pre);
  getJSON(`effects/${effect.id}/${what}`)
    .then((r) => {
      pre.textContent = what === "diff" ? r.diff || "No difference." : r.content;
      if (r.truncated) box.append(el("p", "effect-reason", "Cut: the diff is longer than this."));
    })
    .catch((e) => {
      pre.textContent = `Not available: ${e.message}`;
    });
  return box;
}

// connectionRow is one connection as an opened host shows it. One with no label is "○ not tied to
// a session" (research D45 of spec 060).
export function connectionRow(e) {
  const [glyph, ...word] = outcomeGlyph(e.outcome).split(" ");
  return {
    at: e.at,
    client: e.client && e.client !== "unknown" ? clientName(e.client) : "—",
    label: attributionText(e.attribution) || "○ not tied to a session",
    glyph,
    outcome: word.join(" "),
    tone: e.outcome === "ok" ? "ok" : e.outcome === "refused" || e.outcome === "error" ? "bad" : "",
    bytes: groupBytes({ up: e.bytes_up, down: e.bytes_down }),
    dur: dur(e.duration_ms ?? null),
    request: e.detail || e.via || "—",
  };
}

// connectionTable is the connections of one host.
function connectionTable(conns) {
  const t = table({
    label: "Connections to this host",
    columns: [
      { text: "When", cls: "at" }, { text: "Request", cls: "request" }, { text: "Client", cls: "who" }, { text: "Label", cls: "label" },
      { text: "Outcome", cls: "status" }, { text: "Bytes", cls: "bytes r" }, { text: "Time", cls: "took r" },
    ],
  });
  for (const e of conns) {
    const r = connectionRow(e);
    const tr = el("tr");
    tr.append(
      cell(timeNode(r.at), "at"), cell(r.request, "request"), cell(r.client, "who"), cell(r.label, "label"),
      cell(chip(r.tone, r.outcome, { glyph: r.glyph }), "status"), cell(r.bytes, "bytes r"), cell(r.dur, "took r"),
    );
    t.body.append(tr);
  }
  const box = el("div", "scroll-x");
  box.append(t.el);
  return box;
}

// detailRow is the row under one that opens: a cell over every column.
function detailRow(cols) {
  const tr = el("tr", "detail");
  const td = el("td", "detail-cell");
  td.colSpan = cols;
  tr.append(td);
  tr.hidden = true;
  return { tr, td };
}

// createUnassignedPage returns { el, render(state) }; state = { groups, files, loading, err,
// showHarness, onToggleHarness }. groups is the server's grouping (spec 060); the agent's own
// traffic is hidden unless showHarness. A new groups object closes every host. ctx = { getJSON,
// retry }.
export function createUnassignedPage({ getJSON, retry }) {
  const root = el("div", "page loose-page unassigned-page");
  const head = titleRow({ title: "Connections not tied to a session", trail: breadcrumb({ name: "unassigned" }) });
  const lead = el("p", "lead", `They were made while no session was active, or more than one. ${COVERAGE}`);
  const box = el("div", "loose-page");
  let page = 1;
  let last = null;
  const pages = pager({
    label: "Pages of hosts",
    go: (d) => {
      page += d;
      draw();
    },
  });
  root.append(head.el, lead, box);
  const expanded = new Map(); // groupKey -> { items, loading, error, more }
  const openFiles = new Map(); // effect id -> its opened body, kept over a redraw
  let seenGroups = null;

  // paintDetail fills a host's detail cell from its entry.
  function paintDetail(td, g, entry) {
    td.replaceChildren();
    if (entry.items.length) td.append(connectionTable(entry.items));
    if (entry.loading) td.append(el("p", "effect-reason", "Loading…"));
    if (entry.error) td.append(el("p", "error", entry.error));
    if (entry.more && !entry.loading) {
      td.append(button("linkish group-more", `Show ${GROUP_ROWS} more`, () => fetchRows(td, g, entry)));
    }
  }

  async function fetchRows(td, g, entry) {
    entry.loading = true;
    entry.error = "";
    paintDetail(td, g, entry);
    try {
      const p = await getJSON("effects/unassigned", { host: g.host, port: g.port, limit: GROUP_ROWS, after: lastID(entry.items) || undefined });
      const rows = (p && p.effects) || [];
      entry.items = entry.items.concat(rows);
      entry.more = rows.length >= GROUP_ROWS;
    } catch (e) {
      entry.error = `Not available: ${e.message}`;
    }
    entry.loading = false;
    if (expanded.get(groupKey(g)) === entry) paintDetail(td, g, entry);
  }

  function hostTable(groups) {
    const labels = groups.some((g) => g.harness);
    const t = table({
      label: "Hosts",
      cls: "hosts-table",
      columns: [
        { text: "Host", cls: "host" }, ...(labels ? [{ text: "Label", cls: "label" }] : []), { text: "Connections", cls: "count r" },
        { text: "Bytes", cls: "bytes r" }, { text: "Last seen", cls: "at" },
      ],
    });
    for (const g of groups) {
      const key = groupKey(g);
      const { tr: detail, td } = detailRow(labels ? 5 : 4);
      const glyph = el("span", "group-glyph");
      glyph.setAttribute("aria-hidden", "true");
      const b = button("group-toggle", undefined, () => {
        if (expanded.has(key)) {
          expanded.delete(key);
          sync();
          return;
        }
        const entry = { items: [], loading: false, error: "", more: false };
        expanded.set(key, entry);
        sync();
        fetchRows(td, g, entry);
      });
      b.append(glyph, hostNode(groupHost(g)));
      const sync = () => {
        const open = expanded.has(key);
        b.setAttribute("aria-expanded", String(open));
        glyph.textContent = open ? "▾" : "▸";
        detail.hidden = !open;
        if (!open) td.replaceChildren();
      };
      const tr = el("tr", "group-row");
      tr.append(cell(b, "host"), ...(labels ? [cell(groupLabel(g), "label")] : []), cell(g.count, "count r"), cell(groupBytes(g), "bytes r"), cell(timeNode(g.last), "at"));
      t.body.append(tr, detail);
      sync();
      if (expanded.has(key)) paintDetail(td, g, expanded.get(key));
    }
    return t.el;
  }

  function fileTable(files) {
    const t = table({
      label: "Files",
      cls: "files-table",
      columns: [{ text: "File", cls: "file" }, { text: "Change", cls: "change" }, { text: "Size", cls: "size r" }, { text: "When", cls: "at" }, { text: "Diff", cls: "act" }],
    });
    const details = new Map(); // a file's row -> the row it opens
    const rows = files.map((e) => {
      const { tr: detail, td } = detailRow(5);
      const change = e.kind === "file_read" ? "read" : e.change;
      const why = [e.detail, attributionText(e.attribution)].filter(Boolean).join(" · ");
      const what = cell(changeGlyph(change), "change", why || undefined);
      let show = "—";
      if (e.has_diff || e.has_copy) {
        show = button("linkish", "", () => {
          if (openFiles.has(e.id)) openFiles.delete(e.id);
          else openFiles.set(e.id, effectBody(e, getJSON));
          sync();
        });
        show.setAttribute("aria-label", `${e.has_diff ? "Diff" : "Content"} of ${e.path}`);
      }
      const sync = () => {
        const body = openFiles.get(e.id);
        detail.hidden = !body;
        td.replaceChildren(...(body ? [body] : []));
        if (typeof show !== "object") return;
        show.textContent = body ? "Hide" : "Show";
        show.setAttribute("aria-expanded", String(Boolean(body)));
      };
      sync();
      const tr = el("tr", `effect-${e.kind}`);
      tr.append(cell(pathNode(e.path), "file"), what, cell(e.kind === "file_change" ? bytes(e.size) : null, "size r"), cell(timeNode(e.at), "at"), cell(show, "act"));
      details.set(tr, detail);
      return tr;
    });
    const more = showAll(rows, (list) => t.body.replaceChildren(...list.flatMap((tr) => [tr, details.get(tr)])), { what: "files", open: allFiles });
    return [t.el, ...(more ? [more] : [])];
  }
  let filesOpen = false;
  const allFiles = { has: () => filesOpen, add: () => (filesOpen = true) };

  const carded = (node) => {
    const c = el("div", "card");
    c.append(node);
    return c;
  };

  function draw() {
    const { groups = null, files = [], loading = false, err = null, showHarness = false, onToggleHarness } = last;
    if (err) return box.replaceChildren(carded(failedBox("the connections", err, retry)));
    if (loading) return box.replaceChildren(carded(loadingBox("Loading the connections…")));
    const total = groups ? groups.connections : 0;
    if (!total && !files.length) {
      return box.replaceChildren(carded(stateBox({ title: "Every connection is tied to a session", action: { text: "All sessions", href: "#/" } })));
    }
    const out = [];
    if (total) {
      const visible = visibleGroups(groups, showHarness);
      const hidden = hiddenNote(groups, showHarness, onToggleHarness, box);
      if (hidden) out.push(hidden);
      if (visible.length) {
        const count = Math.ceil(visible.length / PAGE_ROWS);
        page = Math.max(1, Math.min(page, count));
        out.push(hostTable(visible.slice((page - 1) * PAGE_ROWS, page * PAGE_ROWS)));
        const n = visible.reduce((sum, g) => sum + (g.count || 0), 0);
        pages.set({ page, pages: count, count: `${plural(n, "connection")} to ${plural(visible.length, "host")}` });
        out.push(pages.el);
      }
    }
    if (files.length) out.push(el("h2", "", "Files not tied to a session"), ...fileTable(files));
    reconcile(box, out); // the pager stays, and with it the focus
  }

  return {
    el: root,
    render(state) {
      if ((state.groups || null) !== seenGroups) {
        seenGroups = state.groups || null;
        expanded.clear();
      }
      last = state;
      head.h1.title = termHelp("not-tied");
      keepFocus(box, draw, head.h1);
    },
  };
}
