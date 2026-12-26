import { button, dur, el, num, skeleton } from "./fmt.js";

// The Tools tab of a session (spec 070): each tool's calls and times, then the same split by
// agent. The figures are the server's (GET /api/sessions/{id}/tools), loaded when the tab is
// first opened and again, once it is seen, after the session changed. What is on screen
// stays until the new answer is there.

const HEADS = ["Tool", "Calls", "Failed", "Typical", "Longest", "Total"];

function table(items, label) {
  const wrap = el("div", "tooltable");
  const t = el("table");
  t.setAttribute("aria-label", label);
  const head = el("tr");
  for (const h of HEADS) {
    const th = el("th", "", h);
    th.setAttribute("scope", "col");
    head.append(th);
  }
  const thead = el("thead");
  thead.append(head);
  const body = el("tbody");
  for (const it of items) {
    const tr = el("tr");
    const name = el("th", "", it.name);
    name.setAttribute("scope", "row");
    // ≈ marks a time taken from the gap between two hooks, not from the tool's own figure
    const time = (ms) => el("td", "", ms === null || ms === undefined ? "—" : `${it.approx ? "≈" : ""}${dur(ms)}`);
    tr.append(name, el("td", "", num(it.calls)), el("td", it.failed ? "bad" : "", num(it.failed)), time(it.median_ms), time(it.longest_ms), time(it.total_ms));
    body.append(tr);
  }
  t.append(thead, body);
  wrap.append(t);
  return wrap;
}

function figures(d) {
  const out = [];
  if (!d.has_hooks) out.push(el("p", "muted-note pad", "Run times need the hooks: no hook event was captured for this session."));
  const items = d.items || [];
  if (!items.length) {
    out.push(el("p", "muted-note pad", "No tool ran in this session."));
    return out;
  }
  out.push(table(items, "Every tool in this session"));
  // with no subagent the split would only repeat the table
  const agents = d.agents || [];
  if (agents.length > 1) {
    for (const a of agents) out.push(el("h3", "", a.name), table(a.items || [], `Tools of ${a.name}`));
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

  function fail(err) {
    const retry = button("btn sm", "Retry", () => {
      stale = true;
      status.replaceChildren();
      fetchFigures();
    });
    status.replaceChildren(el("span", "bad", `Could not load the tool figures: ${(err && err.message) || "request failed"}`), " ", retry);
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
        body.replaceChildren(...figures(d));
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
