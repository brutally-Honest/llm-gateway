import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

// 051 #32 (D38): a scroll box's bottom band shows only while its content overflows and it
// is not scrolled to the end. A one-line prompt shows no band and gains no space.

const { FADE_SELECTOR, updateFade, installFades } = await import("../web/fade.js");

// box is a fake element with the sizes updateFade reads and a classList.
function box({ scrollHeight, clientHeight, scrollTop = 0 }) {
  const classes = new Set();
  return {
    scrollHeight, clientHeight, scrollTop, classes,
    classList: { toggle: (c, on) => (on ? classes.add(c) : classes.delete(c)), contains: (c) => classes.has(c) },
    matches: (sel) => sel === FADE_SELECTOR,
    closest(sel) { return this.matches(sel) ? this : null; },
  };
}

test("aBoxThatFitsHasNoBand", () => {
  const b = box({ scrollHeight: 40, clientHeight: 40 });
  updateFade(b);
  assert.equal(b.classes.has("fades"), false);
});

test("aBoxThatOverflowsHasABandUntilItsEnd", () => {
  const b = box({ scrollHeight: 400, clientHeight: 100 });
  updateFade(b);
  assert.equal(b.classes.has("fades"), true, "at the top, more below");
  b.scrollTop = 150;
  updateFade(b);
  assert.equal(b.classes.has("fades"), true, "part way");
  b.scrollTop = 300;
  updateFade(b);
  assert.equal(b.classes.has("fades"), false, "at the end, the last line shows whole");
  b.scrollTop = 299.5; // a fractional scroll position at the end
  updateFade(b);
  assert.equal(b.classes.has("fades"), false);
});

test("aBoxThatStopsOverflowingLosesItsBand", () => {
  const b = box({ scrollHeight: 400, clientHeight: 100 });
  updateFade(b);
  b.scrollHeight = 100; // its content shrank, or "Show all" lifted the cap
  updateFade(b);
  assert.equal(b.classes.has("fades"), false);
});

// installFades: a scroll anywhere in the page (captured, since scroll does not bubble)
// updates the box scrolled, once per frame.
test("scrollingABoxUpdatesItsBandOncePerFrame", () => {
  const listeners = {};
  const frames = [];
  const doc = {
    addEventListener: (type, fn, opts) => {
      assert.equal(opts.capture, true, "scroll is listened to in the capture phase");
      listeners[type] = fn;
    },
    querySelectorAll: () => [],
  };
  installFades(doc, { raf: (fn) => frames.push(fn) });
  const b = box({ scrollHeight: 400, clientHeight: 100 });
  updateFade(b);
  b.scrollTop = 300;
  listeners.scroll({ target: b });
  listeners.scroll({ target: b });
  assert.equal(frames.length, 1, "one frame for several scroll events");
  assert.equal(b.classes.has("fades"), true, "not before the frame");
  frames.shift()();
  assert.equal(b.classes.has("fades"), false, "scrolled to the end: no band");
  listeners.scroll({ target: { closest: () => null } }); // the page itself scrolling
  assert.equal(frames.length, 0);
});

// the boxes the script watches are the boxes the stylesheet gives a band
test("theScriptWatchesTheBoxesTheStylesheetBands", () => {
  const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  const m = css.match(/([^{}]+)::after\s*\{[^}]*position:\s*sticky[^}]*\}/);
  assert.ok(m, "the band rule");
  const banded = m[1].split(",").map((s) => s.trim().replace(/::after$/, "")).sort();
  assert.deepEqual(FADE_SELECTOR.split(",").map((s) => s.trim()).sort(), banded);
});

// pageWith installs the fades on a fake page holding the boxes given, with fake
// ResizeObserver and MutationObserver whose callbacks the test fires; frames run on flush().
function pageWith(...boxes) {
  const obs = { resize: null, mutate: null, observed: [] };
  const saved = { RO: globalThis.ResizeObserver, MO: globalThis.MutationObserver };
  globalThis.ResizeObserver = class {
    constructor(cb) { obs.resize = cb; }
    observe(el) { obs.observed.push(el); }
  };
  globalThis.MutationObserver = class {
    constructor(cb) { obs.mutate = cb; }
    observe() {}
  };
  const frames = [];
  const doc = { body: {}, addEventListener: () => {}, querySelectorAll: () => boxes };
  try {
    installFades(doc, { raf: (fn) => frames.push(fn) });
  } finally {
    globalThis.ResizeObserver = saved.RO;
    globalThis.MutationObserver = saved.MO;
  }
  const flush = () => { while (frames.length) frames.shift()(); };
  flush();
  // a change inside a box: the mutation's target is a text node or element in it
  const changed = (b, added = []) => { obs.mutate([{ target: { nodeType: 3, parentElement: b }, addedNodes: added }]); flush(); };
  const resized = (b) => { obs.resize([{ target: b }]); flush(); };
  return { obs, changed, resized };
}

// 051 #32 (D38, the human's addition): each box is watched for size changes, and the band
// follows its content as live updates or filters add and remove it, with no polling.
test("theBandFollowsContentAddedAndRemoved", () => {
  const prompt = box({ scrollHeight: 40, clientHeight: 40 }); // a one-line prompt
  const list = box({ scrollHeight: 120, clientHeight: 600 }); // the sessions list, 2 rows
  const p = pageWith(prompt, list);
  assert.deepEqual(p.obs.observed, [prompt, list], "every box is watched for size changes");
  assert.equal(prompt.classes.has("fades"), false, "a prompt that fits: no band");
  assert.equal(list.classes.has("fades"), false, "a list of two rows that fits: no band");

  prompt.scrollHeight = 900; // a live update made the answer long
  p.changed(prompt);
  assert.equal(prompt.classes.has("fades"), true, "content added: the band shows");

  list.scrollHeight = 2400; // the filter was cleared: many rows
  p.changed(list);
  assert.equal(list.classes.has("fades"), true);
  list.scrollHeight = 80; // the Active filter: one row
  p.changed(list);
  assert.equal(list.classes.has("fades"), false, "content removed: the band goes");

  prompt.clientHeight = 900; // the window grew, so the box fits again
  p.resized(prompt);
  assert.equal(prompt.classes.has("fades"), false, "resized to fit: the band goes");
});

test("aBoxAddedLaterIsWatched", () => {
  const p = pageWith();
  const later = box({ scrollHeight: 500, clientHeight: 100 });
  later.querySelectorAll = () => [];
  p.changed(null, [Object.assign(later, { nodeType: 1 })]);
  assert.deepEqual(p.obs.observed, [later]);
  assert.equal(later.classes.has("fades"), true);
});
