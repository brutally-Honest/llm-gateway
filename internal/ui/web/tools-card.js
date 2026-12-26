// The tool table of the Sessions page (spec 070), and the part both of the range's tables are
// built from. The two have one height whatever they hold and scroll inside, so nothing beside or
// under them moves (074). In a wide window they stand beside the list with fewer columns: what
// goes is in each row's hover, read out with its name, and in the heading's line for the row the
// arrow keys are on.
import { askAgain, getJSON as apiGet, stillReading } from "./api.js";
import { dur, el, num, plural } from "./fmt.js";
import { failedBox, keepFocus, loadingBox, stateBox, table } from "./parts.js";
import { RANGE_WORDS, rangeSince } from "./range.js";
import { toolLabel } from "./terms.js";

// the heights of style.css: a header, a closing row and a row of two lines
const [HEAD_PX, FOOT_PX, TWO_PX] = [32, 36, 56];

// createRangeCard builds a part that reads /api/<path>?since= for a range. title is its
// heading, words(data, range) the quiet words beside it, which start with how many rows there
// are, draw(data) the nodes of its body and note(data) what its numbers leave out, as [a few
// words for the heading's line, all of it for their hover], or null. load(range) reads it again: the numbers on
// screen stay, under the words of their own range, until the new ones are here. Another range
// is read at once and the old read's answer is dropped; more calls for the range being read
// end in one more read.
export function createRangeCard({ cls, title, path, draw, note, words = (_, range) => RANGE_WORDS[range] ?? "", getJSON = apiGet }) {
  const box = el("section", `sp-card ${cls}`);
  box.setAttribute("aria-label", title);
  const head = el("div", "sp-card-head");
  const quiet = el("span", "sp-card-range");
  const left = el("span", "sp-card-note");
  head.append(el("h2", "", title), quiet, left);
  const body = el("div", "sp-card-body");
  // it can scroll, so the keyboard must be able to reach it; with the focus here the arrow keys
  // go through its rows, and are not the page's, which move through the sessions
  body.tabIndex = 0;
  body.addEventListener("keydown", (e) => {
    if (e.key !== "ArrowUp" && e.key !== "ArrowDown") return;
    e.stopPropagation();
    const rows = cardRows(body);
    if (!rows.length) return;
    if (e.preventDefault) e.preventDefault(); // the row that takes the focus is scrolled to
    const at = rows.indexOf(document.activeElement);
    toRow(rows[at < 0 ? 0 : Math.min(rows.length - 1, Math.max(0, at + (e.key === "ArrowDown" ? 1 : -1)))]);
  });
  body.addEventListener("focusout", () => line(said));
  body.setAttribute("role", "region");
  body.setAttribute("aria-label", `${title} table`);
  const what = title.toLowerCase();
  body.append(loadingBox(`Loading ${what}…`));
  box.append(head, body);
  // roomForTwo gives the rows of a narrow table a second line when all of them have room for it
  const roomForTwo = () => {
    const n = cardRows(body).length - 1; // without the closing row
    body.classList[n > 0 && body.clientHeight - HEAD_PX - FOOT_PX >= n * TWO_PX ? "add" : "remove"]("two-line");
  };
  if (typeof ResizeObserver === "function") new ResizeObserver(roomForTwo).observe(body);
  // say writes the heading's line; both parts of it can be cut, so each says all of it on hover
  let said = "";
  const line = (text) => {
    quiet.textContent = text;
    quiet.title = text;
  };
  const say = (text, note) => {
    said = text;
    line(text);
    [left.textContent, left.title] = note || ["", ""];
  };
  // toRow gives a row the focus, and the heading's line says what the row's columns leave out
  const toRow = (tr) => {
    tr.focus();
    line(tr.dataset.more);
  };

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
    const top = shownRange === range ? body.scrollTop : 0; // another range starts at its first row
    shown = key;
    shownRange = range;
    failedWith = null;
    say(words(data, range), note(data));
    keepFocus(body, () => body.replaceChildren(...draw(data)), body); // the focus stays on its row, or in the part
    roomForTwo();
    body.scrollTop = top;
    const on = cardRows(body).find((tr) => tr === document.activeElement);
    if (on) line(on.dataset.more);
  }

  // fail keeps the numbers of this range; without them it says what happened and offers to
  // try again. The box stays in place while that is tried and if it fails the same way.
  function fail(range, err) {
    if (shownRange === range) return;
    shown = "";
    shownRange = "";
    say(RANGE_WORDS[range] ?? "", null);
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

// cardRows are the rows of a part's table that hold something, the closing one included.
const cardRows = (body) => Array.from(body.children[0].children).flatMap((part) => Array.from(part.children)).filter((tr) => tr.dataset.more);

// cardTable builds a table from columns [text, class, title], rows of cells [text, class,
// title, more] and, when given, one closing row of totals, over which an empty row takes the room
// that is left. more is what the row's other cells say in columns that a narrow table leaves out
// (class "roomy").
export function cardTable(label, columns, rows, total = null) {
  const t = table({ label, columns: columns.map(([text, cls]) => ({ text, cls })), cls: "card-t" });
  columns.forEach(([, , title], i) => {
    if (title) t.head.children[0].children[i].title = title;
  });
  const row = (cells) => {
    const tr = el("tr");
    for (const [text, cls, title, more] of cells) {
      const td = el("td", cls, more ? undefined : text);
      if (title) td.title = title;
      if (more) {
        // the row's hover, for every cell that has none of its own; the arrow keys reach the row
        tr.tabIndex = -1;
        tr.dataset.k = text;
        tr.dataset.more = more;
        tr.title = `${title}\n${more}`;
        td.title = tr.title;
        td.append(el("span", "what", text), " ", el("span", "more", more));
      }
      tr.append(td);
    }
    return tr;
  };
  t.body.append(...rows.map(row));
  if (total) {
    const fill = el("tr", "fill");
    fill.setAttribute("aria-hidden", "true");
    fill.append(el("td"));
    t.body.append(fill);
    const foot = el("tfoot");
    foot.append(row(total));
    t.el.append(foot);
  }
  return t.el;
}

// rangeLine is the quiet words of a part: how many rows it has, its range and one thing more.
// With no rows the box itself says so.
export const rangeLine = (count, range, more = "") => [count.startsWith("0 ") ? "" : count, RANGE_WORDS[range] ?? "", more].filter(Boolean).join(", ");

// time is a tool's time cell; "≈" marks one that includes times measured between hooks.
function time(ms, stat) {
  if (ms === null || ms === undefined) return ["—", "r", "not known"];
  if (!stat.approx) return [dur(ms), "r"];
  return [`≈${dur(ms)}`, "r", `${num(stat.approx)} of ${plural(stat.timed, "timed call")} measured between the hooks, waits for approval included`];
}

// roomy marks a cell of a column that a narrow table leaves out.
export const roomy = ([text, cls, title]) => [text, `${cls} roomy`, title];

// toolRows are the cells of the tool table, in the server's order. No failure is a quiet 0.
export function toolRows(items) {
  return (items || []).map((s) => {
    const [typical, longest] = [time(s.median_ms, s), time(s.longest_ms, s)];
    const known = s.median_ms !== null && s.median_ms !== undefined;
    return [
      [toolLabel(s.name), "name", toolLabel(s.name), known ? `typical ${typical[0]} · longest ${longest[0]}` : "run time not known"],
      [num(s.calls), "r"],
      s.failed ? [`✗ ${num(s.failed)}`, "r bad"] : ["0", "r muted"],
      roomy(typical),
      roomy(longest),
      time(s.total_ms, s),
    ];
  });
}

// the column classes carry the set widths: a value that grows moves no column
export const TOOL_COLUMNS = [["Tool", "name"], ["Calls", "r w-calls"], ["Failed", "r w-failed"], ["Typical", "r w-time roomy"], ["Longest", "r w-time roomy"], ["Total", "r w-time w-total"]];

// noHooksText says how many sessions of the range had no hooks, "" when all had.
export function noHooksText(data) {
  const n = data.sessions_without_hooks || 0;
  if (!n) return "";
  return `${num(n)} of ${plural(data.sessions, "session")} had no hooks, so ${n === 1 ? "its" : "their"} tool calls are not counted.`;
}

// createToolsCard builds the part; load(range) reads it for "today", "7d" or "30d".
export function createToolsCard(getJSON) {
  return createRangeCard({
    cls: "sp-tools",
    title: "Tools",
    path: "tools",
    getJSON,
    words: (data, range) => rangeLine(plural((data.items || []).length, "tool"), range, (data.items || []).some((s) => s.approx) ? "run times are approximate" : ""),
    draw: (data) => {
      if (!(data.items || []).length) return [stateBox({ title: "No tool calls seen by hooks in this range." })];
      return [cardTable("Tools", TOOL_COLUMNS, toolRows(data.items))];
    },
    note: (data) => (data.sessions_without_hooks ? [`${plural(data.sessions_without_hooks, "session")} without hooks`, noHooksText(data)] : null),
  });
}
