// The chart in the Sessions page's totals: where the time inside turns went (074). One bar in
// three parts, each with its value beside its name, so it needs no axes. The server adds the
// times up (/api/time); here is only how they look.
import { button, dur, durShort, el, plural } from "./fmt.js";
import { RANGE_TITLES } from "./range.js";
import { createRangeRead, ofQuery } from "./range-read.js";
import { TERMS, termHelp } from "./terms.js";

const TITLE = "Where the time went";
// the parts, in the order they are drawn: the class that marks one, its word and its number
const PARTS = [["model", "time-model", "model_ms"], ["tools", "time-tools", "tools_ms"], ["waiting", "time-waiting", "waiting_ms"]];

// share is a part of all in percent. A little is not nothing, and nearly all is not all.
export function share(part, all) {
  const p = Math.round((100 * part) / all);
  if (p === 0 && part > 0) return "< 1%";
  if (p === 100 && part < all) return "> 99%";
  return `${p}%`;
}

// timeWords is what the chart says of an answer: the total, its hover, and per part the name,
// the time, and the hover with its share and what it is. No turn, or none that took any time, has
// no parts.
export function timeWords(data, range) {
  const since = RANGE_TITLES[range] ?? "";
  if (!data.turns) return { total: "no turns", title: `No turn started ${since}.`, parts: [] };
  const over = `${plural(data.turns, "turn")} that started ${since}, in ${plural(data.sessions, "session")}`;
  const parts = data.clock_ms > 0
    ? PARTS.map(([cls, term, key]) => ({ cls, ms: data[key], name: TERMS[term].label, value: durShort(data[key]), title: `${dur(data[key])}, ${share(data[key], data.clock_ms)} of the time in turns\n${termHelp(term)}` }))
    : [];
  return {
    total: `${durShort(data.clock_ms)} in turns`,
    title: `${dur(data.clock_ms)} in ${over}. Sessions that ran side by side each count. The time between turns is not in it.`,
    parts,
  };
}

// createTimeChart builds the chart, one fact of the totals strip; load({ range, account, source }) reads
// it. Its three lines are there from the start, so nothing moves when they are filled. Numbers of
// another range stay until the new ones are here; while the gateway is still reading the range
// the bar is a grey one, because a part of the time must not look like all of it.
export function createTimeChart({ getJSON, together }) {
  const root = el("div", "fact end hide-m time-chart");
  const total = el("span", "tc-total");
  const head = el("div", "tc-head");
  head.append(el("span", "tc-title", TITLE), total);
  const bar = el("div", "tc-bar");
  const names = el("div", "tc-parts");
  root.append(head, bar, names);
  let want = null;
  let shown = "";
  let shownOf = ""; // the query of the numbers on screen
  let again = null; // the Try again button on screen

  function draw(state, words, nodes) {
    const had = again !== null && document.activeElement === again;
    again = null;
    root.className = `fact end hide-m time-chart${state ? ` ${state}` : ""}`;
    total.textContent = words.total;
    head.title = words.title || "";
    // one image for a screen reader; its text is the three values
    root.setAttribute("role", "img");
    root.setAttribute("aria-label", [TITLE, [words.total, words.parts.map((p) => `${p.name} ${p.value}`).join(", ")].filter(Boolean).join(": ")].join(". "));
    bar.replaceChildren(...words.parts.filter((p) => p.ms > 0).map((p) => {
      const part = el("span", `tc-${p.cls}`);
      part.style.setProperty("flex-grow", String(p.ms));
      part.title = `${p.name}: ${p.title}`;
      return part;
    }));
    names.replaceChildren(...(nodes || words.parts.map((p) => {
      const name = el("span", "tc-part");
      name.title = `${p.name}: ${p.title}`;
      name.append(el("span", `tc-mark tc-${p.cls}`), `${p.name} `, el("b", "", p.value));
      return name;
    })));
    if (had) {
      root.tabIndex = -1; // the button is gone: the focus stays in its place
      root.focus({ preventScroll: true });
    }
  }
  const wait = () => {
    shown = shownOf = "";
    draw("wait", { total: "reading…", parts: [] });
  };

  const read = createRangeRead({
    path: "time",
    together,
    getJSON,
    gone: () => root.isConnected === false,
    onAnswer(query, data) {
      const of = ofQuery(query.range, query.account, query.source);
      const key = `${of} ${JSON.stringify(data)}`;
      if (key === shown) return;
      shown = key;
      shownOf = of;
      const words = timeWords(data, query.range);
      draw(words.parts.length ? "" : "none", words);
    },
    // the numbers of this query stay; without them the place says so, with a way to try again
    onFail(query, err) {
      if (shownOf === ofQuery(query.range, query.account, query.source)) return;
      shown = shownOf = "";
      const retry = button("btn sm", "Try again", () => load(want));
      const why = el("span", "", "Could not load the time");
      why.title = err.message;
      draw("failed", { total: "", parts: [] }, [why, retry]);
      root.setAttribute("role", "group"); // the button in it is no part of an image
      root.setAttribute("aria-label", TITLE);
      again = retry;
    },
    onWait: (query) => shownOf !== ofQuery(query.range, query.account, query.source) && wait(),
    onBusy: (on) => root.setAttribute("aria-busy", String(on)),
  });
  function load(query) {
    want = query;
    read(query);
  }
  wait();
  total.textContent = ""; // nothing is read before the first rows are here
  return { el: root, load };
}
