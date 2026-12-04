import test from "node:test";
import assert from "node:assert/strict";
import { RANGES, initRange, loadRange, pickRange, rangeQuery, rangeSince } from "../web/range.js";

const memory = (init = {}) => {
  const m = { ...init };
  return { m, getItem: (k) => (k in m ? m[k] : null), setItem: (k, v) => { m[k] = v; } };
};

// spec 051 AC11: the browser sends its own local midnight: today, 6 days ago, 29 days ago.
test("rangeSinceIsLocalMidnightOfTheFirstDay", () => {
  const now = new Date(2026, 5, 15, 13, 30);
  const at = (r) => new Date(rangeSince(r, now)).getTime();
  assert.equal(at("today"), new Date(2026, 5, 15).getTime());
  assert.equal(at("7d"), new Date(2026, 5, 9).getTime());
  assert.equal(at("30d"), new Date(2026, 4, 17).getTime());
  assert.equal(at("nonsense"), new Date(2026, 5, 15).getTime(), "an unknown range is Today");
});

// 7 local days across a daylight-saving change still begin at local midnight: the count is
// in calendar days, not 24-hour steps.
test("rangeSinceCountsCalendarDaysAcrossDst", () => {
  const was = process.env.TZ;
  process.env.TZ = "America/New_York";
  try {
    const now = new Date(2026, 2, 10, 15, 0); // two days after the spring-forward day
    const since = new Date(rangeSince("7d", now));
    assert.equal(since.getHours() + since.getMinutes(), 0, "local midnight");
    assert.equal(since.getDate(), 4);
    assert.equal(since.getMonth(), 2);
  } finally {
    if (was === undefined) delete process.env.TZ;
    else process.env.TZ = was;
  }
});

// Today keeps the hourly series (no bucket); longer ranges ask for daily buckets.
test("rangeQueryAsksForDailyBucketsOverTwoDays", () => {
  const now = new Date(2026, 5, 15, 13, 30);
  assert.deepEqual(Object.keys(rangeQuery("today", now)), ["since"]);
  assert.equal(rangeQuery("7d", now).bucket, "day");
  assert.equal(rangeQuery("30d", now).bucket, "day");
  assert.equal(rangeQuery("30d", now).since, rangeSince("30d", now));
});

// spec 051 AC14: the picked range is kept in storage the way the theme is, so a reload keeps it.
test("pickedRangeSurvivesAReload", () => {
  const st = memory();
  assert.equal(loadRange(st), "today", "the default");
  assert.equal(pickRange(st, "30d"), "30d");
  assert.equal(st.m.range, "30d");
  assert.equal(initRange(st), "30d", "a new page load reads it back");
  for (const r of RANGES) assert.equal(pickRange(st, r) && loadRange(st), r);
});

test("rangeStorageFailuresFallBackToToday", () => {
  assert.equal(loadRange(null), "today", "no storage");
  assert.equal(loadRange(memory({ range: "90d" })), "today", "a value nobody offers");
  const broken = { getItem() { throw new Error("blocked"); }, setItem() { throw new Error("blocked"); } };
  assert.equal(loadRange(broken), "today");
  assert.equal(pickRange(broken, "7d"), "7d", "the pick still applies for this page load");
  assert.equal(pickRange(memory(), "bogus"), "today");
});
