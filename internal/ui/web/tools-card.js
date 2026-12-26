// The tool table of the Sessions page (spec 070), and the part both of the range's tables are
// built from. A part keeps one height while it loads, fails or gets another range's numbers, so
// nothing moves; only "Show all", a click, makes it longer.
import { askAgain, getJSON as apiGet, stillReading } from "./api.js";
import { dur, el, num, plural } from "./fmt.js";
import { TOOL_ROWS, failedBox, keepFocus, loadingBox, showAll, stateBox, table } from "./parts.js";
import { RANGE_WORDS, rangeSince } from "./range.js";
import { toolLabel } from "./terms.js";

// createRangeCard builds a part that reads /api/<path>?since= for a range. title is its
// heading, words(data, range) the quiet words beside it, draw(data) the nodes of its body and
// note(data) the line under them, "" for none. load(range) reads it again: the numbers on
// screen stay, under the words of their own range, until the new ones are here. Another range
// is read at once and the old read's answer is dropped; more calls for the range being read
// end in one more read.
export function createRangeCard({ cls, title, path, draw, note, words = (_, range) => RANGE_WORDS[range] ?? "", getJSON = apiGet }) {
  const box = el("section", `sp-card ${cls}`);
  box.setAttribute("aria-label", title);
  const head = el("div", "sp-card-head");
  const quiet = el("span", "sp-card-range");
  head.append(el("h2", "", title), quiet);
  const body = el("div", "sp-card-body");
  // it can scroll, so the keyboard must be able to reach it
  body.tabIndex = 0;
  body.setAttribute("role", "region");
  body.setAttribute("aria-label", `${title} table`);
  const foot = el("p", "sp-card-note");
  const what = title.toLowerCase();
  body.append(loadingBox(`Loading ${what}…`));
  box.append(head, body, foot);

  let want = ""; // the range last asked for
  let shown = ""; // the range and answer on screen
  let shownRange = "";
  let reading = ""; // the range of the read whose answer is awaited, "" when none
  let turn = 0; // that read's number; an older one's answer is dropped
  let again = false;
  let failedWith = null; // the words of the failed read the body shows

  function show(range, data) {
    const key = `${range} ${JSON.stringify(data)}`;
    if (key === shown) return;
    shown = key;
    shownRange = range;
    failedWith = null;
    quiet.textContent = words(data, range);
    keepFocus(body, () => body.replaceChildren(...draw(data)), body); // the focus stays in the part
    const text = note(data);
    foot.textContent = text;
    foot.title = text;
  }

  // fail keeps the numbers of this range; without them it says what happened and offers to
  // try again. The box stays in place while that is tried and if it fails the same way.
  function fail(range, err) {
    if (shownRange === range) return;
    shown = "";
    shownRange = "";
    quiet.textContent = RANGE_WORDS[range] ?? "";
    foot.textContent = "";
    foot.title = "";
    if (failedWith === err.message) return;
    const fresh = failedBox(`the ${what}`, err, () => load(want));
    // a box already there takes the new words and keeps its button, and the focus on it
    if (failedWith !== null) body.children[0].children[1].replaceChildren(...fresh.children[1].children);
    else body.replaceChildren(fresh);
    failedWith = err.message;
  }

  async function read(range) {
    reading = range;
    again = false;
    const mine = ++turn;
    let data;
    let failed = null;
    try {
      data = await getJSON(path, { since: rangeSince(range) });
    } catch (err) {
      failed = err;
    }
    if (mine !== turn) return;
    if (stillReading(failed)) {
      // the box waits as it is; a page left behind asks no more
      askAgain(() => {
        if (mine === turn && box.isConnected !== false) read(range);
      });
      return;
    }
    reading = "";
    if (failed) fail(range, failed);
    else show(range, data);
    if (again) read(range);
    else box.setAttribute("aria-busy", "false");
  }

  function load(range) {
    want = range;
    box.setAttribute("aria-busy", "true");
    if (reading === range) again = true;
    else read(range);
  }

  return { el: box, load };
}

// cardTable builds a table from columns [text, class, title], rows of cells [text, class,
// title] and, when given, one closing row of totals.
export function cardTable(label, columns, rows, total = null) {
  const t = table({ label, columns: columns.map(([text, cls]) => ({ text, cls })), cls: "card-t" });
  columns.forEach(([, , title], i) => {
    if (title) t.head.children[0].children[i].title = title;
  });
  const row = (cells) => {
    const tr = el("tr");
    for (const [text, cls, title] of cells) {
      const td = el("td", cls, text);
      if (title) td.title = title;
      tr.append(td);
    }
    return tr;
  };
  const nodes = rows.map(row);
  t.body.append(...nodes);
  if (total) {
    const foot = el("tfoot");
    foot.append(row(total));
    t.el.append(foot);
  }
  return { el: t.el, body: t.body, rows: nodes };
}

// time is a tool's time cell; "≈" marks one that includes times measured between hooks.
function time(ms, stat) {
  if (ms === null || ms === undefined) return ["—", "r", "not known"];
  if (!stat.approx) return [dur(ms), "r"];
  return [`≈${dur(ms)}`, "r", `${num(stat.approx)} of ${plural(stat.timed, "timed call")} measured between the hooks, waits for approval included`];
}

// toolRows are the cells of the tool table, in the server's order. No failure is a quiet 0.
export function toolRows(items) {
  return (items || []).map((s) => [
    [toolLabel(s.name), "name", toolLabel(s.name)],
    [num(s.calls), "r"],
    s.failed ? [`✗ ${num(s.failed)}`, "r bad"] : ["0", "r muted"],
    time(s.median_ms, s),
    time(s.longest_ms, s),
    time(s.total_ms, s),
  ]);
}

// the column classes carry the set widths: a value that grows moves no column
export const TOOL_COLUMNS = [["Tool", "name"], ["Calls", "r w-calls"], ["Failed", "r w-failed"], ["Typical", "r w-time"], ["Longest", "r w-time"], ["Total", "r w-time"]];

// noHooksText says how many sessions of the range had no hooks, "" when all had.
export function noHooksText(data) {
  const n = data.sessions_without_hooks || 0;
  if (!n) return "";
  return `${num(n)} of ${plural(data.sessions, "session")} had no hooks, so ${n === 1 ? "its" : "their"} tool calls are not counted.`;
}

// createToolsCard builds the part; load(range) reads it for "today", "7d" or "30d". It shows
// the first tools, and all of them on a click, which a later read keeps.
export function createToolsCard(getJSON) {
  let all = false;
  const open = { has: () => all, add: () => (all = true) };
  return createRangeCard({
    cls: "sp-tools",
    title: "Tools",
    path: "tools",
    getJSON,
    words: (data, range) => `${RANGE_WORDS[range] ?? ""}${(data.items || []).some((s) => s.approx) ? ", run times are approximate" : ""}`,
    draw: (data) => {
      if (!(data.items || []).length) return [stateBox({ title: "No tool calls seen by hooks in this range." })];
      const t = cardTable("Tools", TOOL_COLUMNS, toolRows(data.items));
      const more = showAll(t.rows, (nodes) => t.body.replaceChildren(...nodes), { first: TOOL_ROWS, what: "tools", open });
      return more ? [t.el, more] : [t.el];
    },
    note: noHooksText,
  });
}
