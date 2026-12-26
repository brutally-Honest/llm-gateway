import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

// 051 #32 rework (D35): a box that scrolls vertically ends cleanly. A band at its bottom
// edge (a sticky ::after) fades the text out to the box's background, so no line shows cut
// in half and it is plain there is more below. It shows only while the box overflows and is
// not at its end (fade.js), and takes no space (051 D38).

const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8")
  .replace(/\/\*[\s\S]*?\*\//g, "");

// rules is every top-level rule as [selectors, declarations]; @media blocks are left out.
function rules() {
  const out = [];
  const flat = css.replace(/@media[^{]*\{([\s\S]*?\})\s*\}/g, "");
  for (const m of flat.matchAll(/([^{}]+)\{([^}]*)\}/g)) {
    const decl = {};
    for (const d of m[2].split(";")) {
      const i = d.indexOf(":");
      if (i > 0) decl[d.slice(0, i).trim()] = d.slice(i + 1).trim();
    }
    out.push([m[1].split(",").map((s) => s.trim()), decl]);
  }
  return out;
}
// the declarations for one selector, merged in file order
function decl(sel) {
  const d = {};
  for (const [sels, ds] of rules()) if (sels.includes(sel)) Object.assign(d, ds);
  return d;
}

// The vertically scrolling boxes inside cards (and the card that is one, the sessions list).
const FADED = [
  "pre", // tool inputs and outputs, effect bodies, reminders, dialog message bodies
  ".chapter .tx > .tx-b", // a turn's PROMPT and FINAL ANSWER
  ".call-reply.is-capped .tx-b", // a call's reply, capped until "Show all"
  ".diff",
  ".sessions-page > .sp-list",
  ".files-box", // the Files page's list and one file's history (spec 070)
  ".sp-card-body", // the Sessions page's cost by model and Tools tables
];
// Scrolling areas that are not inside a card: the turn list beside the story and a
// dialog's own body, which scroll like a page.
const NOT_IN_A_CARD = [".toc", "dialog.details", ".mb", ".scroll", ".toc .scroll"];
// Boxes that drop the cap again, so they never scroll on their own and have no band.
const UNCAPPED = [".chapter .tx-b .md pre", ".chapter .tx-b pre.raw", ".call-reply:not(.is-capped) .tx-b pre"];

test("everyVerticalScrollBoxIsKnown", () => {
  const scrolls = (d) => /auto|scroll|hidden/.test(d.overflow ?? d["overflow-y"] ?? "");
  const capped = (d) => (d["max-height"] && d["max-height"] !== "none") || /calc|vh|rem|px/.test(d.height ?? "");
  const known = new Set([...FADED, ...NOT_IN_A_CARD, ...UNCAPPED]);
  for (const [sels, d] of rules()) {
    if (!scrolls(d) || !capped(d)) continue;
    for (const s of sels) {
      if (s.includes("::")) continue;
      // a box whose own descendants scroll sideways only (white-space: nowrap) is no scroll box
      if (/nowrap/.test(d["white-space"] ?? "") || d["text-overflow"]) continue;
      // a selector that ends in a pre (".mb pre") is a pre, and pre::after covers it
      const isPre = /(^|[\s>])pre(\.[\w-]+)*$/.test(s);
      assert.ok(known.has(s) || isPre || /^\.(tokbar|ctx-bar|seg-group|range-group|mode)\b/.test(s) || s.startsWith(".bar") || s.startsWith("html"),
        `${s} scrolls with a height cap: list it in FADED, or say why it is not in a card`);
    }
  }
});

test("eachScrollBoxEndsInAFadingBand", () => {
  for (const sel of FADED) {
    const after = decl(`${sel}::after`);
    assert.equal(after.content, '""', `${sel}::after draws the band`);
    assert.equal(after.position, "sticky", `${sel}: the band stays at the bottom edge while the text scrolls`);
    // a sticky band stops at the padding edge; a negative inset of the box's own bottom
    // padding takes it to the box's edge, so no text shows under it (051 D38)
    assert.equal(after.bottom, "calc(-1 * var(--pad-b))", sel);
    assert.equal(after.left, "0", `${sel}: the band stays in view when the box scrolls sideways`);
    assert.match(after.background ?? "", /linear-gradient\(to bottom, transparent, var\(--fade-bg\) 70%\)/, sel);
    assert.equal(after["pointer-events"], "none", `${sel}: clicks go through the band`);
    assert.equal(after.height, "var(--s6)", `${sel}: the band is about a line and a half tall`);
    // 051 D38: the band takes no space (a box that fits is as tall as before) and is hidden
    // unless fade.js marks the box as overflowing and not at its end
    assert.equal(after["margin-top"], `calc(-1 * ${after.height})`, `${sel}: the band adds no height`);
    assert.equal(after.opacity, "0", `${sel}: no band unless the box overflows`);
    assert.equal(decl(`${sel}.fades::after`).opacity, "1", `${sel}: .fades shows the band`);
    assert.ok(decl(sel)["--fade-bg"], `${sel}: the band fades to the box's own background`);
  }
});

// each banded box keeps its bottom padding, and names it for the band's inset
test("eachScrollBoxKeepsItsPaddingAndNamesIt", () => {
  for (const sel of [...FADED, ".md pre", ".reminder-list pre", ".mb pre"]) {
    const d = { ...(/(^| )pre$/.test(sel) ? decl("pre") : {}), ...decl(sel) }; // every pre has the first one's
    assert.ok(d["--pad-b"], `${sel}: --pad-b is set`);
    const all = String(d.padding ?? "0px").split(" ");
    const bottom = d["padding-bottom"] === "var(--pad-b)" ? d["--pad-b"] : d["padding-bottom"] ?? all[2] ?? all[0];
    assert.equal(bottom, d["--pad-b"], `${sel}: --pad-b is its bottom padding`);
  }
});

// the closing row of the cost table stays at the box's lower edge: the band stands over it
test("theBandLeavesTheClosingRowInView", () => {
  assert.equal(decl(".sp-costs > .sp-card-body::after").bottom, "var(--row)");
  assert.equal(decl(".card-t tfoot td").position, "sticky");
  assert.equal(decl(".card-t tfoot td").bottom, "0");
  assert.equal(decl(".card-t thead th").position, "sticky");
  assert.equal(decl(".card-t thead th").top, "0");
  assert.equal(decl(".card-t").overflow, "visible", "the box scrolls, not the table");
});

// the band must fade to the colour the box is painted with, in light and dark alike: each
// box that paints its own background names the same variable for the band
test("theBandFadesToTheBoxBackground", () => {
  for (const sel of ["pre", ".md pre", ".reminder-list pre", ".mb pre", ".diff"]) {
    const d = { ...(/pre$/.test(sel) ? decl("pre") : {}), ...decl(sel) };
    assert.equal(d["--fade-bg"], d.background, `${sel}: --fade-bg is its background`);
  }
});

test("uncappedBoxesHaveNoBand", () => {
  for (const sel of UNCAPPED) {
    assert.equal(decl(sel)["max-height"], "none", `${sel} has no cap`);
    assert.equal(decl(`${sel}::after`).content, "none", `${sel}: no band`);
  }
});

// 074: a word that is only read out is position: absolute. In a box that scrolls and is not
// positioned it is placed on the page, below everything, and the page scrolls into empty space.
test("everyBoxThatScrollsHoldsItsHiddenWords", () => {
  const boxes = new Set([".toc .scroll", ".tbox"]);
  for (const [sels, d] of rules()) {
    if (!/auto|scroll/.test([d.overflow, d["overflow-y"], d["overflow-x"]].join(" "))) continue;
    for (const s of sels) if (!s.includes("::")) boxes.add(s);
  }
  // text of a call or a file, never a word of ours
  const text = /(^|[\s>])pre(\.[\w-]+)*$|^\.diff$|\.tx-b$|^\.md |> \.diff$/;
  assert.ok(boxes.size > 8, `found ${boxes.size}`);
  for (const s of boxes) {
    if (text.test(s)) continue;
    const last = s.split(/[\s>]+/).at(-1);
    assert.ok([s, last].some((x) => /relative|sticky|absolute|fixed/.test(decl(x).position ?? "")), `${s} scrolls inside and is not positioned`);
  }
});

// 074: on every tab but the story the turn list does not make the page longer than the window.
test("theTurnListAddsNoHeightBesideAShortTab", () => {
  const short = (sel) => decl(`.session-page:has(#tp-story[hidden])${sel}`);
  assert.equal(short("")["min-height"], "calc(100vh - var(--head-h) - var(--s4) - var(--s5))", "the window less the bar and the page's padding");
  assert.deepEqual([short(" .toc").contain, short(" .toc").height], ["size", "100%"]);
  assert.equal(short(" .cols").flex, "1 0 auto");
  assert.equal(decl("main#app").padding, "var(--s4) var(--s5) var(--s5)");
  assert.match(decl(".toc")["max-height"], /100vh/, "and beside the story it is a window high at most");
});
