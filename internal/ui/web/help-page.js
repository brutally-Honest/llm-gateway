// The Help page (073 AC6, #/help): how it works, the words, the marks, cost, what is missing,
// keys and commands. Every word of it is HELP and TERMS in terms.js, which every tooltip reads too.
import { el } from "./fmt.js";
import { chip, titleRow } from "./parts.js";
import { HELP, TERMS, named } from "./terms.js";
import { copyButton } from "./tool-card.js";

// prose is a paragraph's text with what stands between backticks as a command to type; copy adds
// a button that copies it.
function prose(text, copy) {
  const p = el("p", "help-text");
  named(text).split("`").forEach((part, i) => {
    if (i % 2 === 0) {
      if (part) p.append(part);
      return;
    }
    p.append(el("code", "", part));
    if (!copy) return;
    const b = copyButton(() => part);
    b.setAttribute("aria-label", `Copy ${part}`);
    p.append(b);
  });
  return p;
}

// pair is one entry of a list: what is explained and what it means.
function pair(term, text) {
  const d = el("div");
  const dt = el("dt");
  dt.append(...term);
  d.append(dt, el("dd", "", named(text)));
  return d;
}

// keyNodes are the keys of a shortcut: each in its own cap, "then" between them as a word.
const keyNodes = (keys) => keys.split(" ").map((k) => (k === "then" ? el("span", "", k) : el("kbd", "", k)));

function body(section) {
  const out = (section.text || []).map((t) => prose(t, section.id === "commands"));
  const list = [];
  for (const key of section.terms || []) {
    const t = TERMS[key];
    list.push(pair([section.id === "marks" ? chip(t.tone, t.label, { glyph: t.glyph }) : t.label], t.text));
  }
  for (const [keys, what] of section.keys || []) list.push(pair(keyNodes(keys), what));
  if (list.length) {
    const dl = el("dl", "help-list");
    dl.append(...list);
    out.push(dl);
  }
  return out;
}

// createHelpPage builds the page: the contents at the left, the sections beside it. A link of
// the contents scrolls to its section and moves the focus there; the address stays #/help. draw()
// writes the sections again, once the client's name is known.
export function createHelpPage() {
  const page = el("section", "page help-page");
  const toc = el("nav", "help-toc");
  toc.setAttribute("aria-label", "On this page");
  const sections = el("div", "help-sections");
  const links = [];
  const redraw = []; // one for each section
  const draw = () => redraw.forEach((f) => f());
  let picked = false;
  const mark = (link) => {
    for (const other of links) other.removeAttribute("aria-current");
    link.setAttribute("aria-current", "true");
  };
  for (const s of HELP) {
    const box = el("section", "help-sec");
    const h2 = el("h2", "", s.title);
    h2.id = `help-${s.id}`;
    h2.tabIndex = -1;
    box.setAttribute("aria-labelledby", h2.id);
    redraw.push(() => box.replaceChildren(h2, ...body(s)));
    sections.append(box);
    const link = el("a", "", s.title);
    link.href = "#/help";
    link.addEventListener("click", (e) => {
      e.preventDefault();
      mark(link);
      if (typeof box.scrollIntoView === "function") box.scrollIntoView({ block: "start" });
      h2.focus({ preventScroll: true });
      picked = true;
    });
    links.push(link);
    toc.append(link);
  }
  draw();
  mark(links[0]);
  // the contents follow the reading: the section nearest the top is marked. A picked section stays
  // marked until the reader scrolls on, as the last ones never reach the top.
  if (typeof IntersectionObserver === "function") {
    for (const ev of ["wheel", "touchmove", "keydown"]) page.addEventListener(ev, () => (picked = false), { passive: true });
    const inView = new Set();
    const watch = new IntersectionObserver((entries) => {
      for (const e of entries) {
        if (e.isIntersecting) inView.add(e.target);
        else inView.delete(e.target);
      }
      const k = [...sections.children].findIndex((s) => inView.has(s));
      if (!picked && k >= 0) mark(links[k]);
    }, { rootMargin: "-64px 0px 0px 0px" });
    for (const s of sections.children) watch.observe(s);
  }
  const grid = el("div", "help-grid");
  grid.append(toc, sections);
  page.append(titleRow({ title: "Help" }).el, grid);
  return { el: page, draw };
}
