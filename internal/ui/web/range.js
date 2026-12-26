// Range: how far back the sessions page tiles reach: "today" (the default), "7d" or "30d"
// (spec 051). The choice lives in localStorage like the theme; storage may be missing, throw
// or hold anything, so every access is guarded.
export const RANGES = ["today", "7d", "30d"];
// the picker's button text and the heading's words for each range
export const RANGE_BUTTONS = { today: "Today", "7d": "7 days", "30d": "30 days" };
export const RANGE_WORDS = { today: "today", "7d": "last 7 days", "30d": "last 30 days" };
// what a range starts at, as the end of a sentence
export const RANGE_TITLES = { today: "since local midnight", "7d": "since local midnight 6 days ago", "30d": "since local midnight 29 days ago" };
const RANGE_DAYS = { today: 1, "7d": 7, "30d": 30 };
// a range over this many days gets daily buckets; Today keeps hourly
const DAILY_OVER_DAYS = 2;
const STORAGE_NAME = "range";

// loadRange returns the stored range, or "today" when storage fails or holds another value.
export function loadRange(storage) {
  try {
    const v = storage.getItem(STORAGE_NAME);
    return RANGES.includes(v) ? v : "today";
  } catch {
    return "today";
  }
}

// pickRange stores the range; a storage failure only skips the store. It returns the range.
export function pickRange(storage, range) {
  if (!RANGES.includes(range)) range = "today";
  try {
    storage.setItem(STORAGE_NAME, range);
  } catch {
    // unavailable storage: the range still applies for this page load
  }
  return range;
}

export const initRange = loadRange;

// rangeSince is the browser's local midnight of the first day of the range, as an RFC 3339
// instant: today, 6 days ago, 29 days ago. Days are counted on the calendar, so a daylight-
// saving change does not move it off midnight.
export function rangeSince(range, now = new Date()) {
  const days = RANGE_DAYS[range] ?? 1;
  return new Date(now.getFullYear(), now.getMonth(), now.getDate() - (days - 1)).toISOString();
}

// rangeQuery is the /api/today query for a range.
export function rangeQuery(range, now = new Date()) {
  const q = { since: rangeSince(range, now) };
  if ((RANGE_DAYS[range] ?? 1) > DAILY_OVER_DAYS) q.bucket = "day";
  return q;
}
