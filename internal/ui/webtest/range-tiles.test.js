import test from "node:test";
import assert from "node:assert/strict";
import { createSessionsPage, sparkCounts } from "../web/sessions-page.js";
import { StubElement, byTag, installDom, textOf, withClass } from "./dom-stub.js";

// spec 051 (#22): the range picker on the sessions page tiles.
const counter = (v) => ({ value: v, unreported: 0 });
const totals = (o = {}) => ({ sessions: 2, calls: 5, changed: 7, sites: 1, input: counter(3707), output: counter(1), ...o });

function mount(handlers = {}) {
  installDom();
  Object.assign(document, {
    createDocumentFragment: () => new StubElement("fragment"),
    createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
  });
  const page = createSessionsPage({ onMore() {}, ...handlers });
  page.update({ items: [], loaded: true });
  return page;
}
const buttons = (page) => byTag(withClass(page.el, "range-group")[0], "button");
const todayEl = (page) => withClass(page.el, "today")[0];
const tileTexts = (page) => withClass(todayEl(page), "stat").map((t) => textOf(t).replace(/\s+/g, " ").trim());
const when = (page) => withClass(byTag(page.el, "h1")[0], "sp-when")[0];

test("rangePickerOffersTodaySevenAndThirtyDays", () => {
  const picked = [];
  const page = mount({ onRange: (r) => picked.push(r) });
  const btns = buttons(page);
  assert.deepEqual(btns.map((b) => b.textContent), ["Today", "7 days", "30 days"]);
  assert.equal(btns[0].attrs["aria-pressed"], "true", "Today by default");
  btns[1].fire("click");
  btns[2].fire("click");
  assert.deepEqual(picked, ["7d", "30d"]);
  page.update({ range: "7d" });
  assert.deepEqual(buttons(page).map((b) => b.attrs["aria-pressed"]), ["false", "true", "false"]);
  assert.equal(buttons(page)[1], btns[1], "the buttons are kept, not rebuilt");
});

test("headingNamesTheRange", () => {
  const page = mount();
  page.update({ range: "7d" });
  assert.equal(when(page).textContent, "last 7 days");
  assert.match(when(page).title, /6 days ago/);
  page.update({ range: "30d" });
  assert.equal(when(page).textContent, "last 30 days");
  assert.match(when(page).title, /29 days ago/);
  page.update({ range: "today" });
  assert.equal(when(page).textContent, "today");
  assert.equal(when(page).title, "since local midnight");
});

// While a range loads the tiles show their loading state: no numbers, so never the old
// range's under the new label.
test("tilesShowALoadingStateWhileARangeLoads", () => {
  const page = mount();
  page.update({ range: "30d", today: totals(), todayLoading: false });
  assert.match(tileTexts(page)[1], /^5 model calls/);
  page.update({ range: "7d", today: null, todayLoading: true });
  const today = todayEl(page);
  assert.equal(today.attrs["aria-busy"], "true");
  const tiles = withClass(today, "stat");
  assert.equal(tiles.length, 7, "the tiles keep their places");
  for (const t of tiles) {
    assert.ok(t.className.split(" ").includes("loading"));
    assert.equal(byTag(t, "b")[0].textContent, "…", "no number while loading");
  }
  assert.ok(!/\d/.test(textOf(today)), "no figures at all");
  // the answer replaces the loading tiles
  page.update({ today: totals({ sessions: 9, calls: 40 }), todayLoading: false });
  assert.equal(today.attrs["aria-busy"], "false");
  assert.match(tileTexts(page)[0], /^9 sessions/);
  assert.ok(!withClass(today, "stat").some((t) => t.className.split(" ").includes("loading")));
});

// A ranged answer carries "daily"; the sparklines draw it the way they draw "hourly".
test("sparklinesReadTheDailySeriesWhenThereIsOne", () => {
  const daily = { calls: [1, 4, 2], sessions: [1, 1, 1], peak_calls: 4, peak_sessions: 1 };
  assert.deepEqual(sparkCounts({ daily }, "calls"), { counts: [1, 4, 2], peak: 4 });
  assert.deepEqual(sparkCounts({ hourly: { calls: [3], peak_calls: 3 } }, "calls"), { counts: [3], peak: 3 });
  assert.equal(sparkCounts({ daily: { calls: [0, 0], peak_calls: 0 } }, "calls"), null);
  const page = mount();
  page.update({ range: "7d", today: totals({ daily }), todayLoading: false });
  assert.equal(withClass(todayEl(page), "spark").length, 2, "sessions and calls tiles draw bars");
});
