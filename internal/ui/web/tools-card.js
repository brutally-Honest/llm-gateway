// The tool stats card of the Sessions page (spec 070), and the card both of the range's cards
// are built from. A card has one height in every state, so nothing moves when its numbers come.
import { getJSON as apiGet } from "./api.js";
import { button, dur, el, plural } from "./fmt.js";
import { RANGE_WORDS, rangeSince } from "./range.js";

// createRangeCard builds a card that reads /api/<path>?since= for a range. draw(data) gives the
// nodes of its body; note(data) the line under them, "" for none. load(range) reads it again:
// the numbers on screen stay, under the words of their own range, until the new ones are here.
// Another range is read at once and the old read's answer is dropped; more calls for the range
// being read end in one more read.
export function createRangeCard({ cls, title, path, draw, note, getJSON = apiGet }) {
  const box = el("section", `sp-card ${cls}`);
  box.setAttribute("aria-label", title);
  const head = el("div", "sp-card-head");
  const words = el("span", "sp-card-range");
  head.append(el("h2", "", title), words);
  const body = el("div", "sp-card-body");
  // it scrolls inside, so the keyboard must be able to reach it
  body.tabIndex = 0;
  body.setAttribute("role", "region");
  body.setAttribute("aria-label", `${title} table`);
  const foot = el("p", "sp-card-note");
  body.append(el("p", "muted", "Loading…"));
  box.append(head, body, foot);

  let want = ""; // the range last asked for
  let shown = ""; // the range and answer on screen
  let shownRange = "";
  let reading = ""; // the range of the read whose answer is awaited, "" when none
  let turn = 0; // that read's number; an older one's answer is dropped
  let again = false;
  let error = null; // { text, retry } while the body shows a failed read

  function show(range, data) {
    const key = `${range} ${JSON.stringify(data)}`;
    if (key === shown) return;
    shown = key;
    shownRange = range;
    words.textContent = RANGE_WORDS[range] ?? "";
    // the Retry button goes with the error: its focus stays in the card
    if (error && document.activeElement === error.retry) body.focus({ preventScroll: true });
    error = null;
    body.replaceChildren(...draw(data));
    const text = note(data);
    foot.textContent = text;
    foot.title = text;
  }

  // fail keeps the numbers of this range; without them it says what happened and offers a
  // retry, whose button stays in place while it is tried and if it fails again
  function fail(range, err) {
    if (shownRange === range) return;
    shown = "";
    shownRange = "";
    words.textContent = RANGE_WORDS[range] ?? "";
    foot.textContent = "";
    foot.title = "";
    if (!error) {
      error = { text: el("p", "error"), retry: button("btn sm", "Retry", () => load(want)) };
      body.replaceChildren(error.text, error.retry);
    }
    error.text.textContent = err.message;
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

// cardTable builds a table from headers [text, class] and rows of cells [text, class, title].
export function cardTable(columns, rows) {
  const table = el("table");
  const head = el("tr");
  for (const [text, cls] of columns) {
    const th = el("th", cls, text);
    th.scope = "col";
    head.append(th);
  }
  const thead = el("thead");
  thead.append(head);
  const tbody = el("tbody");
  for (const cells of rows) {
    const tr = el("tr");
    for (const [text, cls, title] of cells) {
      const td = el("td", cls, text);
      if (title) td.title = title;
      tr.append(td);
    }
    tbody.append(tr);
  }
  table.append(thead, tbody);
  return table;
}

// time is a tool's time cell; "≈" marks one that includes times measured between hooks.
function time(ms, stat) {
  if (ms === null || ms === undefined) return ["—", "num", "not known"];
  if (!stat.approx) return [dur(ms), "num"];
  return [`≈ ${dur(ms)}`, "num", `${stat.approx} of ${plural(stat.timed, "timed call")} measured between the hooks, waits for approval included`];
}

// toolRows are the cells of the tool table, in the server's order.
export function toolRows(items) {
  return (items || []).map((s) => [
    [s.name, "name", s.name],
    [String(s.calls), "num"],
    [String(s.failed), s.failed ? "num bad" : "num"],
    time(s.median_ms, s),
    time(s.longest_ms, s),
    time(s.total_ms, s),
  ]);
}

// the column classes carry the set widths: a value that grows moves no column
export const TOOL_COLUMNS = [["Tool", "name"], ["Calls", "num w-calls"], ["Failed", "num w-failed"], ["Typical", "num w-time"], ["Longest", "num w-time"], ["Total", "num w-time"]];

// noHooksText says how many sessions of the range had no hooks, "" when all had.
export function noHooksText(data) {
  const n = data.sessions_without_hooks || 0;
  if (!n) return "";
  return `${n} of ${plural(data.sessions, "session")} had no hooks, so ${n === 1 ? "its" : "their"} tool calls are not counted.`;
}

// createToolsCard builds the card; load(range) reads it for "today", "7d" or "30d".
export function createToolsCard(getJSON) {
  return createRangeCard({
    cls: "sp-tools",
    title: "Tools",
    path: "tools",
    getJSON,
    draw: (data) => ((data.items || []).length ? [cardTable(TOOL_COLUMNS, toolRows(data.items))] : [el("p", "muted", "No tool calls seen by hooks in this range.")]),
    note: noHooksText,
  });
}
