import { el, plural, timeNode, tokens } from "./fmt.js";
import { cell, chip, failedBox, keepFocus, loadingBox, pager, stateBox, table, titleRow } from "./parts.js";
import { breadcrumb } from "./route.js";
import { counter } from "./sessions-page.js";
import { clientName, termHelp } from "./terms.js";

// The calls that are not tied to a session (#/ungrouped, spec 017 AC12, 073 AC13): what was
// asked, when, by which client and model, how it ended and its tokens, a page at a time.

// ungroupedRow is one call as the page shows it: "—" where the call reported no count, never 0.
export function ungroupedRow(x) {
  const u = x.usage || {};
  const failed = (x.errors || 0) > 0;
  const t = (k) => tokens(counter(u[k]));
  return {
    id: x.id,
    at: x.first_at,
    title: x.title || "no prompt captured",
    client: x.client && x.client !== "unknown" ? clientName(x.client) : "—",
    model: (x.models || []).join(", ") || "—",
    failed,
    tokens: `${t("input")} in · ${t("output")} out`,
    cache: `cache write ${t("cache_write")} · cache read ${t("cache_read")}`,
  };
}

// createUngroupedPage returns { el, render(state) }; state = { page, items, more, loading, busy,
// err, problem }: loading is the first read, busy a page on its way, more says another page
// follows, problem why another page did not load (the rows on screen stay). go(d)
// asks for the page before or after; retry reads again.
export function createUngroupedPage({ go, retry }) {
  const root = el("div", "page loose-page ungrouped-page");
  const head = titleRow({ title: "Calls not tied to a session", trail: breadcrumb({ name: "ungrouped" }) });
  const lead = el("p", "lead", `${termHelp("not-tied")} Most are single requests that were sent without a session id.`);
  const box = el("div");
  const pages = pager({ go, label: "Pages of calls", tells: true });
  root.append(head.el, lead, box, pages.el);

  function rows(items) {
    const list = items.map(ungroupedRow);
    const showClient = list.some((r) => r.client !== "—"); // a column of "—" says nothing
    const t = table({
      label: "Calls not tied to a session",
      cls: "calls-table",
      columns: [
        { text: "When", cls: "at" }, { text: "Prompt", cls: "title" }, ...(showClient ? [{ text: "Client", cls: "client" }] : []),
        { text: "Model", cls: "model" }, { text: "Status", cls: "status" }, { text: "Tokens", cls: "tokens r" },
      ],
    });
    for (const r of list) {
      const tr = el("tr");
      const a = el("a", "stitle", r.title);
      a.href = `#/exchanges/${encodeURIComponent(r.id)}`;
      tr.append(
        cell(timeNode(r.at), "at"), cell(a, "title", r.title), ...(showClient ? [cell(r.client, "client")] : []), cell(r.model, "model"),
        cell(r.failed ? chip("bad", "failed", { glyph: "✗" }) : chip("ok", "ok", { glyph: "✓" }), "status"), cell(r.tokens, "tokens r", r.cache),
      );
      t.body.append(tr);
    }
    return t.el;
  }

  return {
    el: root,
    render({ page = 1, items = [], more = false, loading = false, busy = false, err = null, problem = "" }) {
      const body = err
        ? failedBox("the calls", err, retry)
        : loading
          ? loadingBox("Loading the calls…")
          : items.length
            ? rows(items)
            : stateBox({ title: "Every model call is tied to a session", action: { text: "All sessions", href: "#/" } });
      const bare = err || loading || !items.length;
      box.className = bare ? "card" : "";
      keepFocus(box, () => box.replaceChildren(body), head.h1);
      pages.el.hidden = Boolean(bare && page === 1) || (page === 1 && !more);
      pages.set({ page, more, busy, count: problem || (items.length ? plural(items.length, "call on this page", "calls on this page") : "") });
    },
  };
}
