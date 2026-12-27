import { dur, el, num, skeleton } from "./fmt.js";
import { TOOL_ROWS, cell, failedBox, keepFocus, part, showAll, someParts, table } from "./parts.js";
import { agentName, toolLabel } from "./terms.js";

// The Tools tab of a session (spec 070): each tool's calls and times, then the same split by
// agent. The figures are the server's (GET /api/sessions/{id}/tools), loaded when the tab is
// first opened and again, once it is seen, after the session changed. What is on screen
// stays until the new answer is there.

const COLUMNS = [{ text: "Tool", cls: "c-main" }, { text: "Calls", cls: "c-num r" }, { text: "Failed", cls: "c-num r" }, { text: "Typical", cls: "c-num r" }, { text: "Longest", cls: "c-num r" }, { text: "Total", cls: "c-num r" }];

// toolTable is a list of tools: the first five, then "Show all N tools", which stays pressed
// through a reload of the figures.
function toolTable(items, label, shown) {
  const t = table({ label, columns: COLUMNS, cls: "list tools-t" });
  const rows = items.map((it) => {
    const tr = el("tr");
    const name = el("th", "c-main", toolLabel(it.name));
    name.setAttribute("scope", "row");
    name.title = toolLabel(it.name);
    // ≈ marks a time taken from the gap between two hooks, not from the tool's own figure
    const time = (ms) => cell(ms === null || ms === undefined ? "—" : `${it.approx ? "≈" : ""}${dur(ms)}`, "c-num r");
    tr.append(name, cell(num(it.calls), "c-num r"), cell(num(it.failed), it.failed ? "c-num r bad" : "c-num r"), time(it.median_ms), time(it.longest_ms), time(it.total_ms));
    return tr;
  });
  const box = el("div", "tbox");
  box.append(t.el);
  const more = showAll(rows, (list) => t.body.replaceChildren(...list), { first: TOOL_ROWS, what: "tools", key: label, open: { has: () => shown.has(label), add: () => shown.add(label) } });
  return more ? [box, more] : [box];
}

function figures(d, shown) {
  const out = [];
  if (!d.has_hooks) out.push(el("p", "muted-note", "Run times need the hooks: no hook event was captured for this session."));
  const items = d.items || [];
  if (!items.length) {
    out.push(el("p", "muted-note", "No tool ran in this session."));
    return out;
  }
  out.push(...toolTable(items, "Every tool in this session", shown));
  // with no subagent the split would only repeat the table
  const agents = d.agents || [];
  if (agents.length > 1) {
    const parts = agents.map((a) => part(el("h3", "", agentName(a.name)), ...toolTable(a.items || [], `Tools of ${agentName(a.name)}`, shown)));
    out.push(...someParts(parts, "agents", "agents", shown));
  }
  if (items.some((i) => i.approx)) out.push(el("p", "tabfoot", "≈ timed from the gap between hooks."));
  return out;
}

// createToolsTab builds the tab's panel; el is null when there is nothing to load it with.
// setOpen(open) says whether the tab is shown; changed(view) that a view arrived.
export function createToolsTab({ load } = {}) {
  if (!load) return { el: null, setOpen() {}, changed() {} };
  const root = el("div", "tools-tab");
  // a failed load is said under the tables, so it moves none of them
  const status = el("div", "tools-status");
  status.setAttribute("aria-live", "polite");
  const body = el("div");
  root.append(body, status);

  let open = false;
  let stale = true;
  let busy = false;
  let loaded = false;
  let drawn = "";
  let seen = "";
  const shown = new Set(); // the lists shown whole

  function fail(err) {
    status.replaceChildren(failedBox("the tool figures", err, () => {
      stale = true;
      status.replaceChildren();
      fetchFigures();
    }));
    if (!loaded) body.replaceChildren();
  }
  function fetchFigures() {
    if (!open || !stale || busy) return;
    busy = true;
    stale = false;
    if (!loaded) body.replaceChildren(skeleton("Loading the tool figures…", 6, "rows"));
    Promise.resolve()
      .then(load)
      .then((d) => {
        status.replaceChildren();
        loaded = true;
        const sig = JSON.stringify(d);
        if (sig === drawn) return;
        drawn = sig;
        keepFocus(body, () => body.replaceChildren(...figures(d, shown)));
      })
      .catch(fail)
      .then(() => {
        busy = false;
        fetchFigures(); // the session changed while this answer was on its way
      });
  }

  return {
    el: root,
    setOpen(on) {
      open = on;
      fetchFigures();
    },
    changed(view) {
      const sig = JSON.stringify([(view.turns || []).map((t) => t.hash), (view.agents || []).map((a) => a.hash), view.version]);
      if (sig === seen) return;
      seen = sig;
      stale = true;
      fetchFigures();
    },
  };
}
