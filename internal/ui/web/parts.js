import { button, el, num } from "./fmt.js";
import { closable } from "./modal.js";
import { LOOK } from "./terms.js";

// The shared parts of every page (073): what looks and works the same is built here, once, and
// styled by the "shared parts" section of style.css. A page builds none of these itself.

// crumbs are the links back in front of a page's heading (breadcrumb in shell.js), each with a
// slash after it: "Sessions / Fix the login". null when there are none.
export function crumbs(parts) {
  if (!parts || !parts.length) return null;
  const nav = el("nav", "crumbs");
  nav.setAttribute("aria-label", "Back to");
  for (const p of parts) {
    const a = el("a", "", p.text);
    a.href = p.href;
    const slash = el("span", "", "/");
    slash.setAttribute("aria-hidden", "true");
    nav.append(a, slash);
  }
  return nav;
}

// homes are the headings that can take the focus: a page's h1 and a dialog's title. homeOf is the
// nearest one over a node.
const homes = new WeakSet();
function homeOf(node) {
  const find = (n) => (homes.has(n) ? n : Array.from(n.children || []).reduce((got, c) => got || find(c), null));
  for (let p = node.parentNode; p; p = p.parentNode) {
    const h = find(p);
    if (h) return h;
  }
  return null;
}

// titleRow is a page's first row: the links back, the h1, and what stands at its right (the
// range switch, Export), one node or several. It returns { el, h1, setTrail }.
export function titleRow({ title = "", trail = [], right = null } = {}) {
  const row = el("div", "title-row");
  const back = el("span", "title-trail");
  const h1 = el("h1", "", title);
  h1.tabIndex = -1; // takes the focus when the control that had it is gone
  homes.add(h1);
  const setTrail = (parts) => {
    const c = crumbs(parts);
    back.replaceChildren(...(c ? [c] : []));
    back.hidden = !c;
  };
  setTrail(trail);
  row.append(back, h1);
  if (right) {
    const r = el("div", "title-right");
    r.append(...[right].flat());
    row.append(r);
  }
  return { el: row, h1, setTrail };
}

// chip is a status as a glyph and a word. tone is "ok", "bad", "warn" or "" (plain); the colour
// only repeats the word, and the glyph is not read out.
export function chip(tone, text, { glyph = "", title = "" } = {}) {
  const c = el("span", tone ? `chip ${tone}` : "chip");
  if (glyph) {
    const g = el("span", "", glyph);
    g.setAttribute("aria-hidden", "true");
    c.append(g);
  }
  c.append(el("span", "", text));
  if (title) c.title = title;
  return c;
}

// lookChips says what needs a look in a session, from the server's look_kinds ({ kind, count,
// words }): a red chip for the failures, an amber one for the secrets and an amber one for the
// rest, a kind the page does not know included. The list and the session page use it; each
// chip's hover says what it counts. null when nothing needs a look.
export function lookChips(kinds) {
  const groups = { bad: [], secret: [], warn: [] };
  for (const k of kinds || []) {
    if (k && k.count > 0) groups[(LOOK[k.kind] || {}).chip || "warn"].push(k);
  }
  const box = el("span", "chips");
  for (const [group, tone, glyph, text] of [
    ["bad", "bad", "✗", (n) => `${num(n)} failed`],
    ["secret", "warn", "!", (n) => `${num(n)} ${n === 1 ? "secret" : "secrets"}`],
    ["warn", "warn", "!", (n) => `${num(n)} to check`],
  ]) {
    if (!groups[group].length) continue;
    const counted = groups[group].map((k) => {
      const w = LOOK[k.kind];
      return w ? `${num(k.count)} ${k.count === 1 ? w.one : w.many}` : k.words || `${num(k.count)} to check`;
    });
    box.append(chip(tone, text(groups[group].reduce((sum, k) => sum + k.count, 0)), { glyph, title: counted.join("\n") }));
  }
  return box.children.length ? box : null;
}

// segment is the switch: one of two to four choices. options are { value, text, title }; onPick
// runs for a choice that is not the current one. set(value) shows a choice, setText(value, text)
// changes a label (a count in it), option(value) is its button. equal gives every choice the
// width of the widest, picked or not.
export function segment({ label, options, value, onPick, small = false, equal = false }) {
  const root = el("div", ["seg-group", small ? "sm" : "", equal ? "eq" : ""].filter(Boolean).join(" "));
  root.setAttribute("role", "group");
  root.setAttribute("aria-label", label);
  const buttons = new Map();
  let now = value;
  const set = (v) => {
    now = v;
    for (const [k, b] of buttons) b.setAttribute("aria-pressed", String(k === v));
  };
  for (const o of options) {
    const b = button("seg", o.text, () => {
      if (o.value === now) return;
      set(o.value);
      if (onPick) onPick(o.value);
    });
    if (o.title) b.title = o.title;
    if (equal) b.dataset.t = o.text; // the style sheet keeps the picked label's room under it
    buttons.set(o.value, b);
    root.append(b);
  }
  set(value);
  return {
    el: root,
    set,
    value: () => now,
    option: (v) => buttons.get(v),
    setText(v, text) {
      const b = buttons.get(v);
      if (b && b.textContent !== text) b.textContent = text;
    },
  };
}

// dropdown is one of more than four choices. set(options, value) draws them again only when they
// changed, so an open list is not closed by a live update.
export function dropdown({ label, onPick }) {
  const root = el("span", "pick");
  const select = el("select");
  select.setAttribute("aria-label", label);
  select.addEventListener("change", () => onPick && onPick(select.value));
  root.append(select);
  let drawn = "";
  return {
    el: root,
    select,
    set(options, value) {
      const key = JSON.stringify(options);
      if (key !== drawn) {
        drawn = key;
        select.replaceChildren(...options.map((o) => {
          const op = el("option", "", o.text);
          op.value = o.value;
          return op;
        }));
      }
      if (select.value !== value) select.value = value;
    },
  };
}

// SEARCH_MS is how long a search box waits for typing to settle.
export const SEARCH_MS = 300;

// searchBox is a page's search: onSearch(text) runs once typing settles, at once on Enter, on
// the box's own × and when Esc empties it. cancel() drops a search still settling.
export function searchBox({ label, value = "", onSearch, cls = "" }) {
  const input = el("input", `field search${cls ? ` ${cls}` : ""}`);
  input.type = "search";
  input.placeholder = label;
  input.setAttribute("aria-label", label);
  input.value = value;
  let timer = null;
  const cancel = () => {
    if (timer !== null) clearTimeout(timer);
    timer = null;
  };
  const run = () => {
    cancel();
    onSearch(input.value);
  };
  input.addEventListener("input", () => {
    cancel();
    timer = setTimeout(run, SEARCH_MS);
  });
  input.addEventListener("search", run);
  input.addEventListener("keydown", (e) => {
    if (e.key !== "Escape" || input.value === "") return;
    input.value = "";
    run();
  });
  return { el: input, cancel };
}

// table builds a table in its frame. columns are { text, cls, sr }: cls carries the column's
// width and "r" for numbers; sr is a heading that is only read out. two gives rows of two lines.
// It returns { el, head, body }.
export function table({ label, columns, two = false, cls = "" }) {
  const root = el("table", `t ${two ? "two" : "one"}${cls ? ` ${cls}` : ""}`);
  root.setAttribute("aria-label", label);
  const tr = el("tr");
  for (const c of columns) {
    const th = el("th", c.cls || "", c.sr ? undefined : c.text);
    if (c.sr) th.append(el("span", "sr-only", c.text));
    th.scope = "col";
    tr.append(th);
  }
  const head = el("thead");
  head.append(tr);
  const body = el("tbody");
  root.append(head, body);
  return { el: root, head, body };
}

// cell is one table cell: text (cut when too long, so its hover holds all of it) or a node.
export function cell(value, cls = "", title = undefined) {
  const td = el("td", cls);
  if (value && typeof value === "object") td.append(value);
  else td.textContent = value === null || value === undefined ? "—" : String(value);
  const hover = title === undefined && value !== null && typeof value !== "object" ? String(value ?? "") : title;
  if (hover) td.title = hover;
  return td;
}

// twoLines is a cell's two lines: the first is what it is, the second quiet.
export function twoLines(first, second) {
  const box = el("div");
  const line = (cls, v) => {
    if (v && typeof v === "object") {
      v.className = `${v.className} ${cls}`.trim();
      return v;
    }
    return el("span", cls, v);
  };
  box.append(line("l1", first), line("l2", second));
  return box;
}

// pathNode is a path with its file name whole and its folder cut to "…/" when there is no room for
// it; all of it on hover. The slash is a part of its own, so no cut takes it.
export function pathNode(path, full = path) {
  const p = String(path || "");
  const i = p.replace(/\/$/, "").lastIndexOf("/");
  const box = el("span", "path");
  // a folder no longer than its "…" would only lose by a cut
  if (i >= 0) box.append(el("span", i > 2 ? "dir" : "dir whole", p.slice(0, i)), el("span", "sep", "/"));
  box.append(el("span", "name", p.slice(i + 1)));
  box.title = full;
  return box;
}

// pager ends a page's main list: Previous, "Page N of M", Next and the count. go(delta) is asked
// for -1 or 1. set({ page, pages, count, busy }) draws it; pages null means not known yet. rest
// returns what takes the focus when neither button can; tells reads the count and say() out.
export function pager({ go, label = "Pages", tells = false, rest = () => null }) {
  const root = el("nav", "pager");
  root.setAttribute("aria-label", label);
  const prev = button("btn sm", "‹ Previous", () => go(-1));
  const next = button("btn sm", "Next ›", () => go(1));
  const at = el("span", "pg-label");
  at.setAttribute("role", "status");
  const total = el("span", "pg-count");
  if (tells) total.setAttribute("role", "status");
  root.append(prev, at, next, total);
  return {
    el: root,
    prev,
    next,
    // say puts a note in the count's place, such as why another page did not load
    say(text) {
      if (total.textContent !== text) total.textContent = text;
    },
    set({ page, pages = null, more = false, count = "", busy = false }) {
      const was = document.activeElement;
      const text = pages === null ? `Page ${page}` : `Page ${page} of ${pages}`;
      if (at.textContent !== text) at.textContent = text;
      if (total.textContent !== count) total.textContent = count;
      const last = pages === null ? !more : page >= pages;
      for (const [b, off] of [[prev, page <= 1], [next, last]]) {
        b.disabled = off;
        if (busy && !off) b.setAttribute("aria-disabled", "true");
        else b.removeAttribute("aria-disabled");
      }
      // a button that has just become disabled cannot keep the focus
      if ((was !== prev && was !== next) || !was.disabled) return;
      const other = was === prev ? next : prev;
      const to = other.disabled ? rest() : other;
      if (to) to.focus({ preventScroll: true });
    },
  };
}

// FIRST_ROWS is how many rows a list inside a page shows before "Show all N"; TOOL_ROWS is the
// same for the tools.
export const FIRST_ROWS = 10;
export const TOOL_ROWS = 5;

// showAll shows the first rows of a list inside a page, and the rest on a click. nodes are the
// rows; draw(nodes) puts them on screen. It returns the button, or null when all rows fit.
// open is { has(), add() }: where "shown all" is kept, so a live update does not fold it again.
export function showAll(nodes, draw, { first = FIRST_ROWS, what = "", open = null, key = what } = {}) {
  if (nodes.length <= first || (open && open.has())) {
    draw(nodes);
    return null;
  }
  draw(nodes.slice(0, first));
  const b = button("linkish show-all", `Show all ${nodes.length}${what ? ` ${what}` : ""}`, () => {
    if (open) open.add();
    draw(nodes);
    // the focus goes on to the first row that was hidden, where the reader was going
    let target = focusable(nodes[first]);
    if (!target) {
      target = nodes[first]; // a row of numbers has no control of its own
      target.tabIndex = -1;
    }
    target.focus({ preventScroll: true });
    b.remove();
  });
  b.dataset.k = `all:${key}`; // the focus finds it again after a redraw, whatever it counts
  return b;
}

// part is one of several parts that are alike, such as a subagent's own table: its heading and what
// is under it. someParts is a list of them: the first ten, then "Show all N" (shown is the set of
// lists that are shown whole).
export function part(...nodes) {
  const box = el("section", "part");
  box.append(...nodes);
  return box;
}
export function someParts(parts, key, what, shown) {
  const box = el("div", "part-list");
  const more = showAll(parts, (list) => box.replaceChildren(...list), { what, key: `parts:${key}`, open: { has: () => shown.has(`parts:${key}`), add: () => shown.add(`parts:${key}`) } });
  return more ? [box, more] : [box];
}

// keepFocus runs redraw, which draws box's content anew, and hands the focus to the control that
// is what the focused one was: of the same data-k or address, and of several the one at the same
// place. fallback, a node or what returns it, takes the focus when there is none.
export function keepFocus(box, redraw, fallback = null) {
  const at = document.activeElement;
  const keyOf = (n) => (n.dataset && n.dataset.k) || n.href || "";
  const named = (n, key) => Array.from(n.children || []).flatMap((c) => [...(keyOf(c) === key ? [c] : []), ...named(c, key)]);
  const held = Boolean(at) && at !== box && box.contains(at);
  const key = held && keyOf(at);
  const place = key ? named(box, key).indexOf(at) : 0;
  redraw();
  if (!held || box.contains(document.activeElement)) return; // it is still there, or moved on
  const now = key ? named(box, key) : [];
  const twin = now[Math.min(place, now.length - 1)] || (typeof fallback === "function" ? fallback() : fallback);
  if (twin) twin.focus({ preventScroll: true });
}

// focusable is the first link or button in a node, or null.
export function focusable(node) {
  if (!node) return null;
  const tag = String(node.tagName || "").toLowerCase();
  if ((tag === "a" && node.href) || (tag === "button" && !node.disabled)) return node;
  for (const c of node.children || []) {
    const f = focusable(c);
    if (f) return f;
  }
  return null;
}

// strip is a page's numbers. set(items) draws them and keeps each fact's node, so a live update
// moves nothing and keeps the focus. An item is { key, value, label, title, loading, onClick,
// expanded, controls, cls }: value is text or a node, loading shows a grey bar, never a 0, and
// onClick makes the fact a button. An item with a node is that node, which draws itself.
export function strip(label) {
  const root = el("section", "strip");
  root.setAttribute("aria-label", label);
  const made = new Map(); // key -> { node, value, name, click, sig }
  return {
    el: root,
    fact: (key) => (made.get(key) || {}).node,
    set(items) {
      const keep = new Set(items.map((i) => `${i.key}|${Boolean(i.onClick)}`));
      for (const k of [...made.keys()]) if (!keep.has(`${k}|${made.get(k).clicks}`)) made.delete(k);
      const nodes = items.map((i) => {
        if (i.node) return i.node;
        let m = made.get(i.key);
        if (!m) {
          m = { clicks: Boolean(i.onClick), sig: "" };
          m.node = i.onClick ? button("fact", undefined, () => m.click()) : el("div", "fact");
          m.value = el("b");
          m.name = el("span");
          m.node.append(m.value, m.name);
          made.set(i.key, m);
        }
        m.click = i.onClick;
        if (i.cls) m.node.className = `fact ${i.cls}`;
        const text = typeof i.value === "object" && i.value !== null ? null : String(i.value ?? "—");
        const sig = i.loading ? "loading" : text;
        if (text === null || sig !== m.sig) {
          m.sig = sig;
          if (i.loading) m.value.replaceChildren(barNode());
          else if (text === null) m.value.replaceChildren(i.value);
          else m.value.textContent = text;
        }
        if (typeof i.label === "object") m.name.replaceChildren(i.label);
        else if (m.name.textContent !== i.label) m.name.textContent = i.label;
        m.node.title = i.title || "";
        if (i.expanded !== undefined) m.node.setAttribute("aria-expanded", String(i.expanded));
        if (i.controls) m.node.setAttribute("aria-controls", i.controls);
        return m.node;
      });
      if (nodes.length !== root.children.length || nodes.some((n, k) => root.children[k] !== n)) root.replaceChildren(...nodes);
    },
  };
}

// factList is names and values, one under the other: the details of one thing. An item is
// [name, value, title]; the value is text or a node, "—" when it is not known. An empty item is
// left out.
export function factList(items) {
  const dl = el("dl", "fact-list");
  for (const i of items) {
    if (!i) continue;
    const [name, value, title] = i;
    const dd = el("dd");
    if (value && typeof value === "object") dd.append(value);
    else dd.textContent = value === undefined || value === null || value === "" ? "—" : String(value);
    if (title) dd.title = title;
    dl.append(el("dt", "", name), dd);
  }
  return dl;
}

// factRow is a few facts side by side, each its name over its value. An item is [name, value,
// { title, tone, cls }]: title is its hover, tone colours the value, cls is the item's class. An
// unknown value is "—"; an empty item is left out.
export function factRow(items, cls = "") {
  const dl = el("dl", `facts ${cls}`.trim());
  for (const i of items) {
    if (!i) continue;
    const [name, value, o = {}] = i;
    const box = el("div", o.cls);
    const dd = el("dd", o.tone);
    if (value && typeof value === "object") dd.append(value);
    else dd.textContent = value === undefined || value === null || value === "" ? "—" : String(value);
    if (o.title) box.title = o.title;
    box.append(el("dt", "", name), dd);
    dl.append(box);
  }
  return dl;
}

// BUSY_MS is how long an answer may take before a button shows that it waits for it. Under that a
// spinner and its words would only flash.
export const BUSY_MS = 400;

// whenSlow runs show once a wait has lasted ms; the function it returns ends the wait.
export function whenSlow(show, ms = BUSY_MS) {
  const timer = setTimeout(show, ms);
  return () => clearTimeout(timer);
}

// barNode is the grey bar in a number's place while the number is on its way.
export function barNode() {
  const s = el("span", "skel num");
  s.setAttribute("aria-hidden", "true");
  return s;
}

// stateBox stands in the content's own place when there is nothing yet, or it failed: what
// happened, in plain words, and one next step. text may hold nodes (a link, a command). action
// is { text, onClick } or { text, href }.
export function stateBox({ title, text = "", action = null, failed = false }) {
  const box = el("div", failed ? "state failed" : "state");
  box.setAttribute("role", failed ? "alert" : "status");
  box.append(el("b", "", failed ? `✗ ${title}` : title));
  if (text) {
    const p = el("p");
    p.append(...(Array.isArray(text) ? text : [text]));
    box.append(p);
  }
  if (action) {
    if (action.href) {
      const a = el("a", "btn sm", action.text);
      a.href = action.href;
      box.append(a);
    } else {
      box.append(button("btn sm", action.text, action.onClick));
    }
  }
  return box;
}

// loadingBox is the same part while the content is on its way: a line that says what is coming
// and grey bars.
export function loadingBox(title, bars = 3) {
  const box = el("div", "state loading-box");
  box.setAttribute("role", "status");
  box.append(el("b", "", title));
  for (let i = 0; i < bars; i++) {
    const bar = el("div", "skel");
    bar.setAttribute("aria-hidden", "true");
    box.append(bar);
  }
  return box;
}

// failedBox is a read that failed, with the way to try it again. what is what did not load
// ("the sessions"); err is the error, whose words follow when the gateway did answer.
export function failedBox(what, err, retry) {
  const code = el("code", "", "gateway doctor");
  const text = err && err.status ? [`${err.message}.`.replace(/\.\.$/, ".")] : ["The gateway did not answer. Is it running? ", code, " tells you."];
  const box = stateBox({ title: `Could not load ${what}`, text, failed: true, action: retry ? { text: "Try again", onClick: again } : null });
  // the box goes when the answer is here, and the button with it, so the focus goes to the
  // heading over it, unless the page puts it somewhere better
  function again() {
    const home = homeOf(box);
    retry();
    const at = document.activeElement;
    if (home && (!at || at === document.body || box.contains(at))) home.focus({ preventScroll: true });
  }
  return box;
}

// dialogFrame is the one frame of every dialog: a title with ✕ at the top right, a body that
// scrolls and, when foot is given, a footer with its buttons on the right, the main one last.
// close is what every way out runs; canClose and name are closable's (modal.js). lead goes
// before the title (a Back button). It returns { el, head, title, sub, body, foot, x }.
export function dialogFrame({ id, title = "", narrow = false, cls = "", close, canClose = null, name = "Close", lead = null, foot = null }) {
  const root = el("dialog", ["details", narrow ? "narrow" : "", cls].filter(Boolean).join(" "));
  root.setAttribute("aria-labelledby", id);
  const head = el("header", "mh");
  const tx = el("div", "tx");
  const h = el("h2", "", title);
  h.id = id;
  h.tabIndex = -1;
  homes.add(h);
  const sub = el("span", "subt");
  sub.hidden = true;
  tx.append(h, sub);
  const { x } = closable(root, { close, canClose, name });
  head.append(...(lead ? [lead] : []), tx, x);
  const body = el("div", "mb");
  root.append(head, body);
  let footer = null;
  if (foot) {
    footer = el("footer", "mf");
    footer.append(...foot);
    root.append(footer);
  }
  return {
    el: root,
    head,
    title: h,
    sub,
    body,
    foot: footer,
    x,
    // setSub writes the quiet line under the title; "" hides it
    setSub(text) {
      sub.textContent = text;
      sub.hidden = !text;
    },
  };
}

// openModal shows a dialog as the browser's modal one, or marks it open where there is none.
export function openModal(dlg) {
  if (typeof dlg.showModal === "function" && dlg.isConnected !== false) {
    try {
      dlg.showModal();
      return;
    } catch {
      // not in the document: marked open below
    }
  }
  dlg.open = true;
}
