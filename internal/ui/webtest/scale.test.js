import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

// spec 073 AC10, AC34: the stylesheet keeps to its scale. A font size, a space, a breakpoint or
// a colour is one of the tokens at its top; only a hairline (1 or 2px) and the drawings of icons
// are written as numbers.
const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");

const token = (name) => css.match(new RegExp(`--${name}: ([^;]+);`))[1];
const rules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({ sel: m[1].trim(), body: m[2] }));
const decls = rules.flatMap(({ sel, body }) => body.split(";").map((d) => ({ sel, i: d.indexOf(":"), d })).filter((x) => x.i > 0).map((x) => ({ sel: x.sel, prop: x.d.slice(0, x.i).trim(), value: x.d.slice(x.i + 1).trim() })));

// offScale are the lengths in a value that are not a token, zero or a hairline.
export function offScale(value) {
  const plain = value.replace(/var\(--(s[1-6]|head-h)(, *0)?\)/g, "").replace(/\bvar\(--pad-b\)/g, "");
  return [...plain.matchAll(/-?[\d.]+(px|rem|em|ch|lh|vh|vw|%)/g)].map((m) => m[0]).filter((l) => !/^-?(0|1|2|1\.5)px$/.test(l));
}

test("theScaleIsTheDesigns", () => {
  assert.deepEqual(["xs", "sm", "md", "lg", "xl"].map((n) => token(`fs-${n}`)), ["12px", "13px", "14px", "16px", "20px"]);
  assert.deepEqual([1, 2, 3, 4, 5, 6].map((n) => token(`s${n}`)), ["4px", "8px", "12px", "16px", "24px", "32px"]);
});

test("everyFontSizeIsOneOfTheFive", () => {
  const seen = decls.filter((d) => d.prop === "font-size" || d.prop === "font");
  assert.ok(seen.length > 50, `found ${seen.length}`);
  for (const { sel, prop, value } of seen) assert.match(value, /^(inherit|.*var\(--fs-(xs|sm|md|lg|xl)\).*)$/, `${sel}: ${prop}: ${value}`);
});

test("everyGapAndPaddingIsOnTheSixSteps", () => {
  const seen = decls.filter((d) => /^(padding|margin)(-|$)|(^|-)gap$/.test(d.prop));
  assert.ok(seen.length > 100, `found ${seen.length}`);
  for (const { sel, prop, value } of seen) assert.deepEqual(offScale(value), [], `${sel}: ${prop}: ${value}`);
  assert.deepEqual(offScale("10px 2px"), ["10px"], "the check sees a length off the scale");
});

// 1400 is the sessions page's own: from there its two tables stand beside the list (074)
test("everyBreakpointIsOneOfTheFour", () => {
  const seen = [...css.matchAll(/@media \(((?:min|max)-width): (\d+)px\)/g)];
  assert.equal(seen.length, (css.match(/@media[^{]*width/g) || []).length, "every width query has the plain form");
  assert.ok(seen.length > 3);
  for (const [, side, px] of seen) assert.ok([640, 960, 1280, 1400].includes(Number(px) + (side === "max-width" ? 1 : 0)), `${side}: ${px}px`);
  assert.equal(seen.filter(([, , px]) => px === "1400").length, 1);
});

test("everyColourIsAThemeToken", () => {
  for (const { sel, prop, value } of decls) {
    if (prop.startsWith("--")) continue;
    // a mask's black is what shows, not a colour on screen
    if (/mask/.test(prop)) continue;
    assert.doesNotMatch(value, /#[0-9a-fA-F]{3,8}\b|\b(rgb|hsl)a?\(|\b(white|black|red|green)\b/, `${sel}: ${prop}: ${value}`);
  }
});

test("everyTokenThatIsUsedExists", () => {
  const defined = new Set([...css.matchAll(/(--[a-z0-9-]+):/g)].map((m) => m[1]));
  // set from the page's code, per element
  for (const n of ["--v", "--peak", "--p", "--at", "--len", "--all"]) defined.add(n);
  for (const [, n] of css.matchAll(/var\((--[a-z0-9-]+)/g)) assert.ok(defined.has(n), `${n} is not defined`);
});
