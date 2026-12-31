// How the parts of the Sessions page that follow the picked range, account and source are read, and how
// they change on screen together (074).
import { askAgain, getJSON as apiGet, stillReading } from "./api.js";
import { rangeSince } from "./range.js";

// ofQuery names what a part's numbers are of: the range, the account and the source (076), "" for
// all of them.
export const ofQuery = (range, account, source) => `${range} ${source || ""} ${account || ""}`;

// createTogether lets parts change in one go. start(parts) says which ones are read for a new
// pick; each of them, once it has its answer, waits in turn(part) until every other has its own.
// One whose answer is "still reading" says so with later: the rest goes on without it, and it
// waits the next time only for those that said the same. A part that was not started does not
// wait. drop() lets everybody go on, when the page is left. What a part does after its turn is
// its own business: by then its answer may be an older pick's.
export function createTogether() {
  let due = new Set(); // the parts that are waited for
  let late = new Set(); // those of them that are still reading
  let held = new Map(); // part -> what ends its wait
  const end = (part) => {
    const go = held.get(part);
    held.delete(part);
    if (go) go();
  };
  const endAll = (next) => {
    const parts = [...held.keys()];
    due = next;
    late = new Set();
    parts.forEach(end);
  };
  return {
    start(parts) {
      for (const p of parts) {
        due.add(p);
        late.delete(p);
        end(p);
      }
    },
    turn(part, later = false) {
      if (!due.has(part)) return Promise.resolve();
      end(part);
      if (later) late.add(part);
      else late.delete(part);
      return new Promise((go) => {
        held.set(part, go);
        if (held.size === due.size) endAll(late);
      });
    },
    drop: () => endAll(new Set()),
  };
}

// createRangeRead reads /api/<path> for { range, account, source }. load(query) reads it now: another
// query's read is dropped, and more calls for the one being read end in one more read. The answer
// goes to onAnswer(query, data), what went wrong to onFail(query, err); while the gateway is still
// reading the range the page asks again by itself, after telling onWait(query). onBusy says
// whether a read is on. together is the page's createTogether, gone() says that the page is left.
export function createRangeRead({ path, together = null, getJSON = apiGet, gone, onAnswer, onFail, onWait = () => {}, onBusy }) {
  let reading = ""; // the query whose answer is awaited, "" when none
  let turn = 0; // that read's number; an older one's answer is dropped
  let again = false;

  async function read(query) {
    reading = ofQuery(query.range, query.account, query.source);
    again = false;
    const mine = ++turn;
    const params = { since: rangeSince(query.range) };
    if (query.account) params.account = query.account;
    if (query.source) params.source = query.source;
    let data;
    let failed = null;
    try {
      data = await getJSON(path, params);
    } catch (err) {
      failed = err;
    }
    if (mine !== turn) return;
    const unread = stillReading(failed);
    if (together) {
      await together.turn(path, unread);
      if (mine !== turn) return;
    }
    if (unread) {
      onWait(query);
      askAgain(() => {
        if (mine === turn && !gone()) read(query);
      });
      return;
    }
    reading = "";
    if (failed) onFail(query, failed);
    else onAnswer(query, data);
    if (again) read(query);
    else onBusy(false);
  }

  return function load(query) {
    onBusy(true);
    if (reading === ofQuery(query.range, query.account, query.source)) again = true;
    else read(query);
  };
}
