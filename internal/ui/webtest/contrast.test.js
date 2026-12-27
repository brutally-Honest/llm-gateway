import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8");

// A colour token is a hex code: #rrggbb, or #rrggbbaa for a see-through one (the scrim), or a
// gradient token (--name-grad) whose stops are hex codes.
function tokens(selector) {
  const block = css.split(selector)[1].split("}")[0];
  const out = Object.fromEntries([...block.matchAll(/--([a-z0-9-]+):\s*(#[0-9a-fA-F]{6}(?:[0-9a-fA-F]{2})?)\b/g)].map((m) => [m[1], m[2]]));
  for (const m of block.matchAll(/--([a-z0-9-]+-grad):\s*([^;]+);/g)) out[m[1]] = [...m[2].matchAll(/#[0-9a-fA-F]{6}\b/g)].map((x) => x[0]);
  return out;
}

const rgb = (hex) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
const alpha = (hex) => (hex.length === 9 ? parseInt(hex.slice(7, 9), 16) / 255 : 1);
function lum(hex) {
  const c = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255);
  const [r, g, b] = c.map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}
const ratio = (a, b) => {
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
};

// every text colour against every background it is drawn on (spec 016 AC14, 073 AC34): the
// text and status colours on the page, card, panel and picked shades and on the tinted chips,
// and the label of the main button on its colour
const TEXTS = ["text", "hi", "muted", "link", "ok", "bad", "warn"];
const BACKS = ["bg", "card", "panel", "sel", "ok-bg", "bad-bg", "warn-bg"];
const PAIRS = [...TEXTS.flatMap((fg) => BACKS.map((bg) => [fg, bg])), ["on-key", "key"]];

// spec 073: a style times a theme is one block of colours, complete in itself.
const STYLES = ["lean", "stark"];
const THEMES = ["dark", "light"];
const styleBlock = (style, theme) => `:root[data-style="${style}"][data-theme="${theme}"]`;
const theme = (style, name) => tokens(styleBlock(style, name));
const ALL = STYLES.flatMap((s) => THEMES.map((th) => [`${s} ${th}`, theme(s, th)]));

test("everyStyleBlockIsChecked", () => {
  const found = [...css.matchAll(/:root\[data-style="([a-z]+)"\]\[data-theme="([a-z]+)"\]/g)].map((m) => [m[1], m[2]]);
  assert.equal(found.length, STYLES.length * THEMES.length, "one block for each");
  for (const [style, name] of found) assert.ok(STYLES.includes(style) && THEMES.includes(name), `${style} ${name} is not checked`);
  const names = Object.keys(ALL[0][1]).sort();
  for (const [name, t] of ALL) assert.deepEqual(Object.keys(t).sort(), names, `${name} defines the same colours as the first`);
});

// spec 066 AC13, 073 AC14: what is live is one green in every style, and ok is a green, failed
// a red and "needs a look" an amber in all four.
test("aColourMeansTheSameInEveryStyle", () => {
  assert.match(css, /\.dot \{[^}]*background: var\(--live\)/);
  for (const th of THEMES) assert.equal(theme("stark", th).live, theme("lean", th).live, th);
  for (const [name, t] of ALL) {
    for (const k of ["live", "ok"]) {
      const [r, g, b] = rgb(t[k]);
      assert.ok(g > r && g > b, `${name}: ${k} ${t[k]} is a green`);
    }
    const [r, g, b] = rgb(t.bad);
    assert.ok(r > g + 60 && r > b + 60, `${name}: bad ${t.bad} is a red`);
    const [wr, wg, wb] = rgb(t.warn);
    assert.ok(wr > wg && wg > wb && wr > wb + 60, `${name}: warn ${t.warn} is an amber`);
  }
});

// 073 AC14: links and what is picked are ink in Lean and violet in Stark, and the charts grey.
test("linksAreInkInLeanAndVioletInStark", () => {
  const spread = (hex) => Math.max(...rgb(hex)) - Math.min(...rgb(hex));
  for (const [name, t] of ALL) {
    assert.equal(t.link, t.key, name);
    if (name.startsWith("lean")) assert.equal(t.key, t.hi, `${name}: ink`);
    else assert.ok(rgb(t.key)[2] > rgb(t.key)[0] && rgb(t.key)[0] > rgb(t.key)[1], `${name}: ${t.key} is a violet`);
    assert.ok(spread(t.bar) < 20, `${name}: ${t.bar} is a grey`);
  }
});

// The three parts of a context are three greys: told apart from each other and from what they are
// drawn on in every theme. Two tokens with one value would pass a check of their names.
test("theTokenGreysAreToldApartInAllFourThemes", () => {
  const spread = (hex) => Math.max(...rgb(hex)) - Math.min(...rgb(hex));
  for (const [name, t] of ALL) {
    const greys = ["tok-in", "tok-read", "tok-write"].map((k) => [k, t[k]]);
    for (const [k, v] of greys) {
      assert.ok(v && spread(v) < 20, `${name}: ${k} ${v} is a grey`);
      for (const bg of ["card", "bg"]) assert.ok(ratio(v, t[bg]) >= 3, `${name}: ${k} on ${bg} is ${ratio(v, t[bg]).toFixed(2)}`);
    }
    for (const [a, b] of [[0, 1], [0, 2], [1, 2]]) {
      const r = ratio(greys[a][1], greys[b][1]);
      assert.ok(r >= 1.9, `${name}: ${greys[a][0]} beside ${greys[b][0]} is ${r.toFixed(2)}`);
    }
  }
});

// the Context tab's chart is drawn in the same greys: what a turn began with was read from the
// cache, what it added was written to it
test("theContextChartUsesTheTokenGreys", () => {
  assert.match(css, /\.ctxchart \.tbar \{[^}]*background: var\(--tok-read\)/);
  assert.match(css, /\.ctxchart \.tbar \.cap \{[^}]*background: var\(--tok-write\)/);
});

test("allTextPairsMeet4_5InAllFourThemes", () => {
  for (const [name, t] of ALL) {
    for (const [fg, bg] of PAIRS) {
      assert.ok(t[fg] && t[bg], `${name}: missing ${fg} or ${bg}`);
      for (const k of [fg, bg]) assert.equal(alpha(t[k]), 1, `${name}: ${k} is opaque`);
      assert.ok(ratio(t[fg], t[bg]) >= 4.5, `${name}: ${fg} on ${bg} is ${ratio(t[fg], t[bg]).toFixed(2)}`);
    }
    // the mark on the logo's tile passes at every stop of its colours
    assert.ok(t["logo-grad"].length >= 2, `${name}: the logo has hex stops`);
    for (const stop of t["logo-grad"]) assert.ok(ratio(t["on-logo"], stop) >= 4.5, `${name}: on-logo on ${stop} is ${ratio(t["on-logo"], stop).toFixed(2)}`);
  }
});

// spec 017 AC12: the ungrouped, unassigned and full exchange pages draw only with the theme's
// tokens, so every colour they use is one of the pairs checked above in both themes.
test("otherPagesUseOnlyThemeColours", () => {
  const rules = [...css.matchAll(/([^{}]+)\{([^}]*)\}/g)].filter((m) => /\.page\b|\.loose-page|\.detail\b|\.group-toggle|\.effect-reason|\.xp-folds|\.unassigned-hidden/.test(m[1]));
  assert.ok(rules.length >= 30, `found ${rules.length} rules for the pages`);
  for (const [, sel, body] of rules) {
    assert.doesNotMatch(body, /#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\(/, `${sel.trim()} uses a colour outside the theme`);
  }
});
