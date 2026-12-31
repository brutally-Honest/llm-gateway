import { askAgain, getJSON, openStream, pauseStreams, postJSON, resumeStreams, stillReading } from "./api.js";
import { IDLE_POLL_MS, createStorage } from "./cleanup.js";
import { createUnassignedPage } from "./effects-list.js";
import { lastID } from "./effects.js";
import { upsertSession } from "./entries.js";
import { mergeRow, mergeRows } from "./merge.js";
import { createStore } from "./store.js";
import { createSessionPage } from "./session-page.js";
import { createSessionsPage, pageCount, PAGE_SIZE } from "./sessions-page.js";
import { initStyle, initTheme } from "./theme.js";
import { initRange, pickRange, rangeQuery } from "./range.js";
import { createTogether, ofQuery } from "./range-read.js";
import { buildRoute, capQuery, parseRoute } from "./route.js";
import { handleKey, isTextInput } from "./keys.js";
import { createCallDialog } from "./call-dialog.js";
import { mountShell } from "./shell.js";
import { startHealthPoll } from "./health.js";
import { installFades } from "./fade.js";
import { createExchangePage, createUnknownPage } from "./exchange-detail.js";
import { createUngroupedPage } from "./ungrouped-list.js";
import { createFilesPage } from "./files-page.js";
import { createSettingsPage } from "./settings-page.js";
import { createHelpPage } from "./help-page.js";
import { setClients } from "./terms.js";

const app = document.getElementById("app");
const root = document.documentElement;
let storage = null;
try {
  storage = window.localStorage;
} catch {
  // storage blocked: the theme falls back to dark, the style to lean
}
// Storage (spec 061): the Storage and Clean up sections of the Settings page, kept for the page's
// lifetime, with their dialog and the indicator in the live dot's place while a cleanup runs;
// shell is read only once the status first changes
const storageArea = createStorage({
  getJSON,
  postJSON,
  reload: reloadAll,
  idlePollMs: IDLE_POLL_MS,
  showStandIn: (on, words) => shell.showStandIn(on, words),
});
initTheme(storage, root);
initStyle(storage, root);
const shell = mountShell({
  head: document.getElementById("shell-head"),
  root,
  dialogs: [storageArea.dialog],
  liveStandIn: storageArea.indicator,
});
// the capture-health banner: read on load and every 15 s, one timer for the page's lifetime
startHealthPoll({ read: () => getJSON("health"), onHealth: (h) => shell.setHealth(h) });
// a scroll box shows its bottom band only while it overflows and is not at its end (051 D38)
installFades(document);
const store = createStore({ sessions: [], sessionsNext: null, sessionsError: "", sessionsErrorStatus: 0, sessionsKind: "all", sessionsQ: "", sessionsAccount: "", sessionsAccounts: [], sessionsSource: "", sessionsHasApp: false, sessionsSwitching: false, sessionsTotal: 0, sessionsScanned: 0, sessionsPage: 1, sessionsChecking: 0, sessionsWant: 0, sessionsStalled: false, ungroupedHead: { items: [], next_after: null }, today: null, range: initRange(storage), todayLoading: initRange(storage) !== "today", todayError: "", todayErrorStatus: 0, unassigned: 0, unassignedGroups: null, showHarness: false });
let closeStream = null;
let view = null;
let page = null; // the Sessions page while it is shown
let tpage = null; // the session page and its call dialog while a session is shown
let help = null; // the Help page while it is shown
// what the clients are called and what starts them, for the sentences that name one; without an
// answer those say "your coding agent"
const worded = getJSON("clients")
  .then((p) => {
    setClients(p.items);
    store.set({ clients: p.items });
    if (help) help.draw();
  })
  .catch(() => {});
// inWords is a read whose answer the page shows in the clients' words: it waits for them, so no
// name on screen changes a moment later
const inWords = (path, params) => Promise.all([getJSON(path, params), worded]).then(([data]) => data);
let todayTimer = null;
let sessionSync = null; // the shown session, so a call URL change does not reload it
let listSync = null; // the shown sessions list, so a filter or search URL change does not rebuild it
let list = { kind: "all", q: "", account: "", source: "" }; // the query the shown list is for
// the parts of the Sessions page that follow the picked range, account and source, which change
// together (074, 076)
const together = createTogether();
const RANGE_PARTS = ["today", "time", "costs", "tools"];
let listGen = 0; // bumps on every query change and page request; an older response is dropped (E7)
let curPage = 1; // the page the list shows or is loading
let starts = [undefined]; // filtered lists: starts[k-1] is the position (after) page k starts at
let scannedAt = []; // filtered lists: the rows the server tested for page k, at index k-1
let checkingAt = []; // filtered lists: the rows page k's answer left undecided, at index k-1
let fetchSeq = 0; // bumps on every list fetch (page load, refetch, follow-up); only the latest answer is applied (spec 043 AC5)
let pageLoading = false; // a loadPage is in flight; no other list fetch starts beside it
let followTimer = null; // the next follow-up fetch of the page on screen (spec 043 AC5)
let followWaited = 0; // ms of follow-up delays spent since the list was last loaded
let followDelay = 1000; // the delay before the next follow-up fetch; grows while answers bring nothing
let unassignedSeen = null; // the unassigned count the list's section was last read for
let forceReload = false; // the next route() builds the page from scratch, whatever it holds: a cleanup deleted data (spec 061)
let forceList = false; // the sessions list is read again from the first page, keeping none of the rows it holds
let headTimer = null; // a live session the filtered list does not hold refetches page 1 after this
let headCool = null; // after a refetch, the next one waits for this (HEAD_EVERY_MS)
let headDirty = false; // an event arrived that no refetch has covered yet
let headFloor = null; // last_at (ms) of the oldest row of page 1, null when unknown or page 1 is not full
const HEAD_MS = 500;
const HEAD_EVERY_MS = 5000;
// the follow-up fetch reads the page again every FOLLOW_MS while rows are pending or a filter
// is still checking, backs off to FOLLOW_MAX_MS while answers bring no progress, and gives up
// once FOLLOW_GIVE_UP_MS of delays are spent (spec 043 D6, E1)
const FOLLOW_MS = 1000;
const FOLLOW_MAX_MS = 4000;
const FOLLOW_GIVE_UP_MS = 120000;

const filtering = () => list.kind !== "all" || list.q !== "" || list.account !== "" || list.source !== "";

// sessionParams is the server's query for page n of the list: kind, q, account and source are left
// out when not set. An unfiltered page is asked for by offset (page 1 sends none); a filtered one by
// the position (after) its previous page ended at.
function sessionParams(n, after) {
  const p = {};
  if (list.kind !== "all") p.kind = list.kind;
  if (list.q) p.q = list.q;
  if (list.account) p.account = list.account;
  if (list.source) p.source = list.source;
  if (filtering()) {
    if (after) p.after = after;
  } else if (n > 1) {
    p.offset = (n - 1) * PAGE_SIZE;
  }
  return p;
}

// fixURL says in the address bar which page is really shown (a page past the end, a filtered
// walk that ran out), without a history entry.
function fixURL(n) {
  history.replaceState(history.state, "", buildRoute({ name: "sessions", ...list, page: n }));
}

// walkFiltered reads a filtered list from page `from` up to page n, as the pages are reached
// only through each page's next_after; if the pages run out first the last page reached is
// answered. It returns { p, k, checking, scanned } for the last answer (k its page, checking
// the rows the walk's answers left undecided), or null when stale() says the answer is no
// longer wanted.
async function walkFiltered(n, from, stale) {
  let k = Math.min(from, n, starts.length);
  let p;
  for (;;) {
    p = await getJSON("sessions", sessionParams(k, starts[k - 1]));
    if (stale()) return null;
    scannedAt[k - 1] = p.scanned || 0;
    checkingAt[k - 1] = p.checking || 0;
    noteNext(k, p.next_after);
    if (k >= n || !p.next_after) break;
    k++;
  }
  // one rule for the count, whichever page the walk began at: the rows still being checked
  // on pages 1 to k, the same pages `scanned` adds up (spec 043 AC4, AC6)
  const sum = (a) => a.slice(0, k).reduce((x, y) => x + (y || 0), 0);
  return { p, k, checking: sum(checkingAt), scanned: sum(scannedAt) };
}

// loadPage shows page n of the list for the current kind, q, account and source: the rows are dropped (a
// skeleton shows in the box) unless keep is set, and the page is read. While
// sessionsSwitching is on, the kept rows are another page's or another query's: the page leaves
// everything as it is until the answer replaces them, and an error drops them, with lost, what
// else was of the old query. Every call bumps
// listGen and fetchSeq, so an answer to an older request (another page, another query) is
// dropped, and it ends the follow-up fetches of the page before it (they start again from
// this answer, with their time spent reset). Rows replace the held ones without the merge
// rule (a new page, a new filter, Retry: spec 043 AC5, E7).
//   Unfiltered: one request with offset (n-1)*50; a page past the last (from total) is
//   corrected to the last page.
//   Filtered: pages are reached only through each page's next_after, so a page whose start
//   is not known is reached by walking from the furthest known start; if the pages run out
//   first, the last page reached is shown, and the URL says so unless rows are still being
//   checked (spec 043 D13: the requested page stays the target, so a later answer can reach it).
const NO_ROWS = { sessions: [], sessionsLoaded: false, sessionsSwitching: false };
async function loadPage(n, keep = false, lost = {}) {
  const gen = ++listGen;
  const seq = ++fetchSeq;
  curPage = n;
  clearHead();
  cancelFollow();
  pageLoading = true;
  const head = { sessionsPage: n, sessionsChecking: 0, sessionsWant: 0, sessionsStalled: false };
  store.set(keep ? head : { ...head, ...NO_ROWS, sessionsError: "" });
  const stale = () => gen !== listGen || seq !== fetchSeq;
  try {
    let p;
    let k = n;
    let checking = 0;
    let scanned = 0;
    if (!filtering()) {
      p = await getJSON("sessions", sessionParams(k));
      if (stale()) return;
      const pages = pageCount(p.total);
      if (k > pages) {
        k = pages;
        curPage = k;
        fixURL(k);
        store.set({ sessionsPage: k });
        p = await getJSON("sessions", sessionParams(k));
        if (stale()) return;
      }
      scanned = p.scanned || 0;
    } else {
      // an earlier page that was (or may still be) checking has a stale count: walk from page 1
      const from = Array.from({ length: n - 1 }, (_, i) => checkingAt[i]).some((c) => c === undefined || c > 0) ? 1 : n;
      const w = await walkFiltered(n, from, stale);
      if (!w) return;
      ({ p, k, checking, scanned } = w);
      if (k !== n && !checking) {
        curPage = k;
        fixURL(k);
      }
      if (k === 1) noteHeadFloor(p);
    }
    await together.turn("sessions");
    if (stale()) return;
    pageLoading = false;
    store.set({
      sessions: p.items,
      sessionsNext: p.next_after,
      sessionsTotal: p.total || 0,
      sessionsScanned: scanned,
      sessionsChecking: checking,
      sessionsWant: checking && k !== n ? n : 0,
      sessionsPage: k,
      sessionsAccounts: p.accounts || [],
      sessionsHasApp: Boolean(p.app_sessions),
      sessionsError: "",
      sessionsLoaded: true,
      sessionsSwitching: false,
      unassigned: p.unassigned_connections || 0,
    });
    // the section is read for page 1, or when the count moved; a page change alone keeps it
    const un = p.unassigned_connections || 0;
    if (k === 1 || un !== unassignedSeen) loadUnassigned(un);
    unassignedSeen = un;
    armFollow();
    // an event during the load may be newer than its answer; refetch once (spec 042 AC2).
    // A filtered refetch reads page 1 only.
    if (headDirty && !headTimer && !headCool && (!filtering() || curPage === 1)) headTimer = setTimeout(fireHead, HEAD_MS);
  } catch (e) {
    if (stale()) return;
    await together.turn("sessions");
    if (stale()) return;
    pageLoading = false;
    store.set({ ...(store.get().sessionsSwitching ? { ...NO_ROWS, ...lost } : {}), sessionsError: e.message, sessionsErrorStatus: e.status || 0 });
  }
  root.removeAttribute("data-boot"); // the first paint waited for this (boot.js)
}

// outstanding is how much of the shown page is still to be filled in: its pending rows and
// the rows a filter is checking.
function outstanding() {
  const s = store.get();
  return s.sessions.filter((r) => r.pending).length + (s.sessionsChecking || 0);
}

// cancelFollow stops the follow-up fetches and forgets the time they spent.
function cancelFollow() {
  pauseFollow();
  followWaited = 0;
  followDelay = FOLLOW_MS;
}

function pauseFollow() {
  if (followTimer) clearTimeout(followTimer);
  followTimer = null;
}

// armFollow schedules the next follow-up fetch when the page on screen still has pending
// rows or rows being checked (spec 043 AC5, D6). It is called after every applied list
// answer and event. Nothing is scheduled while the tab is hidden (visibilitychange calls it
// again) or after Retry is on offer; once FOLLOW_GIVE_UP_MS are spent the list says the
// details are not available yet (E1).
function armFollow() {
  const s = store.get();
  if (!page || followTimer || pageLoading || !s.sessionsLoaded || s.sessionsError) return;
  if (!outstanding()) {
    // the last pending row may be filled in after the give-up (a stream event): the note goes
    cancelFollow();
    if (s.sessionsStalled) store.set({ sessionsStalled: false });
    return;
  }
  if (s.sessionsStalled) return;
  if (document.hidden) return;
  if (followWaited >= FOLLOW_GIVE_UP_MS) {
    store.set({ sessionsStalled: true });
    return;
  }
  followTimer = setTimeout(fireFollow, followDelay);
}

// fireFollow reads the page on screen again and folds the answer in by the merge rule, so a
// row the answer still has pending keeps what the page already knows. A filtered page n
// walks from page 1 so the page boundaries are worked out again (no row twice, none
// skipped: spec 043 E4). Rows and counts that did not change cause no write.
async function fireFollow() {
  followTimer = null;
  followWaited += followDelay;
  if (pageLoading || !page) return;
  const gen = listGen;
  const seq = ++fetchSeq;
  const stale = () => gen !== listGen || seq !== fetchSeq;
  const n = curPage;
  const before = outstanding();
  try {
    let p;
    let k = n;
    let checking = 0;
    let scanned = 0;
    if (!filtering()) {
      p = await getJSON("sessions", sessionParams(n));
      if (stale()) return;
      scanned = p.scanned || 0;
    } else {
      const w = await walkFiltered(n, 1, stale);
      if (!w) return;
      ({ p, k, checking, scanned } = w);
      if (k !== n && !checking) {
        curPage = k;
        fixURL(k);
      }
      if (k === 1) noteHeadFloor(p);
    }
    const s = store.get();
    store.set({
      sessions: mergeRows(s.sessions, p.items),
      sessionsNext: p.next_after,
      sessionsTotal: p.total || 0,
      sessionsScanned: scanned,
      sessionsChecking: checking,
      sessionsWant: checking && k !== n ? n : 0,
      sessionsPage: k,
      sessionsAccounts: p.accounts || [],
      sessionsHasApp: Boolean(p.app_sessions),
      sessionsError: "",
    });
    followDelay = outstanding() < before ? FOLLOW_MS : Math.min(followDelay * 2, FOLLOW_MAX_MS);
  } catch {
    // the rows shown stay; the next fetch tries again, until the time is up
    if (stale()) return;
    followDelay = Math.min(followDelay * 2, FOLLOW_MAX_MS);
  }
  armFollow();
}

// A tab that is hidden makes no follow-up fetches; showing it again carries on. Its live
// connection closes too, after HIDDEN_MS, so a quick look at another tab costs nothing; shown
// again, the page connects and reads what it missed (spec 066 AC16).
const HIDDEN_MS = 3000;
let hiddenTimer = null;
function seenAgain() {
  if (hiddenTimer) clearTimeout(hiddenTimer);
  hiddenTimer = null;
  resumeStreams();
}
if (typeof document.addEventListener === "function") {
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) {
      seenAgain();
      armFollow();
      return;
    }
    pauseFollow();
    if (!hiddenTimer) {
      hiddenTimer = setTimeout(() => {
        hiddenTimer = null;
        pauseStreams();
      }, HIDDEN_MS);
    }
  });
}

// noteNext records where page k+1 of a filtered list starts (next, null when page k is the
// last). When that differs from what was held, the starts after it were measured against
// the old position (a row came in, one left) and are dropped; a later jump to such a page
// walks from the last known start.
function noteNext(k, next) {
  if (!next) starts.length = k;
  else if (starts[k] !== next) {
    starts[k] = next;
    starts.length = k + 1;
  }
}

// noteHeadFloor remembers the last_at of the oldest row of a filtered page 1 answer; an event
// older than that could not land on page 1. A page 1 that is not full holds every match, so
// no floor.
function noteHeadFloor(p) {
  const times = p.next_after ? p.items.map((x) => Date.parse(x.last_at)).filter((n) => !Number.isNaN(n)) : [];
  headFloor = times.length ? Math.min(...times) : null;
}

// listFailedOrLoading: a refetch scheduled before an error or a reload must not clear it (spec 042).
function listFailedOrLoading() {
  const s = store.get();
  return Boolean(s.sessionsError) || !s.sessionsLoaded;
}

// refetchHead reads the page on screen again after live events. A filtered page 1 takes the
// answer's rows through the merge rule (which also renews where page 2 starts); an unfiltered
// list only takes the new total, since its rows were already updated in place or inserted.
async function refetchHead() {
  // a page load in flight reads the page itself, and an answer is dropped when a later fetch
  // started (spec 043 AC5); so none starts beside a load, which refetches once it is done
  if (pageLoading) {
    headDirty = true;
    return;
  }
  const gen = listGen;
  const seq = ++fetchSeq;
  const stale = () => gen !== listGen || seq !== fetchSeq || listFailedOrLoading();
  const n = curPage;
  try {
    if (!filtering()) {
      // only the total is wanted: one row is enough to get it
      const t = await getJSON("sessions", { ...sessionParams(n), limit: 1 });
      if (stale()) return;
      store.set({ sessionsTotal: t.total || 0, sessionsAccounts: t.accounts || [], sessionsHasApp: Boolean(t.app_sessions), sessionsError: "" });
      armFollow();
      return;
    }
    const p = await getJSON("sessions", sessionParams(n, starts[n - 1]));
    if (stale()) return;
    noteHeadFloor(p);
    noteNext(1, p.next_after);
    scannedAt[0] = p.scanned || 0;
    checkingAt[0] = p.checking || 0;
    store.set({ sessions: mergeRows(store.get().sessions, p.items), sessionsNext: p.next_after, sessionsTotal: p.total || 0, sessionsChecking: p.checking || 0, sessionsAccounts: p.accounts || [], sessionsHasApp: Boolean(p.app_sessions), sessionsError: "" });
    armFollow();
  } catch {
    // the rows shown stay; the next event tries again. This fetch superseded a follow-up
    // (which returned without arming), so the follow-up timer is armed again unless a newer
    // fetch took over (it arms itself), or the two-minute note never comes (spec 043 E1)
    if (!stale()) armFollow();
  }
}

// turnTo shows page n of the list with the rows on screen kept until the answer replaces them
// (spec 064 AC11, 074); with none to keep, before the first answer or after an error, a skeleton
// shows. query is the new query in the store's words, set with the rest at once, and lost is
// loadPage's.
function turnTo(n, query = {}, lost = {}) {
  const s = store.get();
  const keep = s.sessionsLoaded && !s.sessionsError;
  store.set({ ...query, ...(keep ? { sessionsSwitching: true } : lost) });
  loadPage(n, keep, lost);
}

// applyList makes kind, q, account and source the list's query and shows page n of it (1 unless the URL
// names another); the page positions are forgotten. fresh is a page just built: it has no rows on
// screen to keep. loadPage ends any follow-up fetches of the old query.
const NO_COUNTS = { sessionsNext: null, sessionsScanned: 0, sessionsTotal: 0 };
function applyList({ kind, q, account, source }, n = 1, fresh = false) {
  const s = store.get();
  // another account or source is another page: its numbers are read with its rows
  const moved = account !== s.sessionsAccount || source !== s.sessionsSource;
  if (moved && !fresh) startTogether(["sessions"]);
  list = { kind, q, account, source };
  starts = [undefined];
  scannedAt = [];
  checkingAt = [];
  if (fresh) store.set(NO_ROWS);
  const totals = moved ? { todayLoading: true, todayError: "" } : {};
  turnTo(n, { sessionsKind: kind, sessionsQ: q, sessionsAccount: account, sessionsSource: source, ...totals }, NO_COUNTS);
  if (moved && !fresh) readTotals();
}

// startTogether makes the parts that follow the range, and more, change in one go, once the page
// has read them all. Before its first rows are here each shows as it comes.
function startTogether(more = []) {
  const s = store.get();
  if (s.sessionsLoaded && !s.sessionsError) together.start([...RANGE_PARTS, ...more]);
}

// onSession folds a live session event into the list (E10). A session the page holds is
// updated in place. An unfiltered page 1 also inserts a new session at the top and keeps its
// 50 rows; a later unfiltered page inserts nothing, and neither does a filtered page after
// the first. A session a filtered page 1 does not hold may now match, which only the server
// can say, so the page is read again once events settle; an unfiltered list the same way,
// but only for its total (and so its page count).
function onSession(row) {
  const s = store.get();
  // the source switch comes with the first app session (076)
  if (row.source === "app" && !s.sessionsHasApp) store.set({ sessionsHasApp: true });
  // a failed page keeps its error and Retry (spec 042 AC3)
  if (s.sessionsError) return;
  // a load in flight may predate this event: note it, and loadPage refetches after it (spec 042
  // AC2). Rows kept until then are of the page before: they take no new row
  if (!s.sessionsLoaded || s.sessionsSwitching) {
    headDirty = true;
    return;
  }
  const held = s.sessions.find((x) => x.id === row.id);
  if (held) {
    // the event may carry a pending row or an older one than the page holds (spec 043 AC5)
    const merged = mergeRow(held, row);
    if (merged === held) return;
    // only an unfiltered page 1 re-sorts; elsewhere the row keeps its place under the reader
    if (!filtering() && curPage === 1) store.set({ sessions: upsertSession(s.sessions, merged) });
    else store.set({ sessions: s.sessions.map((x) => (x.id === row.id ? merged : x)) });
    armFollow();
    return;
  }
  if (filtering()) {
    if (curPage !== 1) return;
    // older than page 1's oldest row: it could not land there
    if (headFloor !== null && Date.parse(row.last_at) < headFloor) return;
  } else if (curPage === 1 && s.sessionsLoaded) {
    store.set({ sessions: upsertSession(s.sessions, row).slice(0, PAGE_SIZE) });
    armFollow();
  }
  headDirty = true;
  if (!headTimer && !headCool) headTimer = setTimeout(fireHead, HEAD_MS);
}

// fireHead refetches page 1 and starts the cooldown; events during it set headDirty, and the
// trailing refetch when it ends keeps the last of them from being lost.
function fireHead() {
  headTimer = null;
  headDirty = false;
  refetchHead();
  headCool = setTimeout(() => {
    headCool = null;
    if (headDirty) fireHead();
  }, HEAD_EVERY_MS);
}

function clearHead() {
  if (headTimer) clearTimeout(headTimer);
  if (headCool) clearTimeout(headCool);
  headTimer = null;
  headCool = null;
  headDirty = false;
  headFloor = null;
}

// loadUnassigned reads the unassigned connections grouped by host and port for the list's
// own section (spec 060); nothing is read when there are none. An answer for a count that is
// no longer the latest is dropped.
let unassignedGen = 0;
async function loadUnassigned(count) {
  const gen = ++unassignedGen;
  if (!count) {
    store.set({ unassignedGroups: null });
    return;
  }
  try {
    const p = await getJSON("effects/unassigned/groups");
    if (gen === unassignedGen) store.set({ unassignedGroups: p });
  } catch {
    // the section still says how many there are and links to the full page
  }
}

// setShowHarness is the one in-memory flag both unassigned views share: whether the
// client's own (harness) connections are listed. It is not saved.
const setShowHarness = (on) => store.set({ showHarness: Boolean(on) });

// The range the tiles total over (spec 051), kept in storage like the theme, and the account and
// source in the URL (074, 076). An answer for a pick that is no longer the picked one is dropped. While
// the picked one has no answer the store says todayLoading, and today still holds the totals shown
// before, which say what range and account they are for (spec 066 AC9). A page loaded with a stored 7 or 30 days starts in that state,
// with no totals to show yet.
async function loadToday() {
  const { range, sessionsAccount: account, sessionsSource: source } = store.get();
  const shown = page;
  // of another range, account or source, or for a page that is left: nothing asks again behind another page
  const stale = () => page !== shown || ofQuery(store.get().range, store.get().sessionsAccount, store.get().sessionsSource) !== ofQuery(range, account, source);
  try {
    const q = rangeQuery(range);
    if (account) q.account = account;
    if (source) q.source = source;
    // runs that missed the gateway in the same range (spec 051 AC21); a failure only hides
    // the line, never the totals
    const [today, uncaptured] = await Promise.all([getJSON("today", q), getJSON("uncaptured", { since: q.since }).catch(() => null)]);
    if (stale()) return;
    await together.turn("today");
    if (stale()) return;
    store.set({ today: { ...today, uncaptured, range, account, source }, todayLoading: false, todayError: "" });
  } catch (e) {
    if (stale()) return;
    await together.turn("today", stillReading(e));
    if (stale()) return;
    // totals of the picked range stay as they were; with none to keep the strip says so. The
    // list itself still works
    const s = store.get();
    if (stillReading(e)) {
      // not failed, not finished: what the strip shows stays, and it is asked again
      if (!s.today) store.set({ todayLoading: true, todayError: "" });
      todayAgain = askAgain(readTotals);
      return;
    }
    if (s.today && !s.todayLoading) return;
    store.set({ today: null, todayLoading: false, todayError: e.message || "not read", todayErrorStatus: e.status || 0 });
  }
}

// pickTodayRange stores the pick and fetches its totals at once: the old range's numbers stay,
// under their own label, until the new ones are here; a fetch in flight for the old range is
// dropped when it lands, and the next fetch is not held back by the spacing window.
function pickTodayRange(r) {
  const range = pickRange(storage, r);
  if (range === store.get().range) return;
  startTogether();
  store.set({ range, todayLoading: true, todayError: "" });
  readTotals();
}

// retryTotals is the strip's "Try again".
function retryTotals() {
  store.set({ todayError: "", todayLoading: true });
  readTotals();
}

// readTotals reads the totals at once, past the spacing window.
function readTotals() {
  todayAgain();
  todayDirty = true;
  clearTimeout(todayTimer);
  todayTimer = null;
  if (!todayBusy) runToday();
}

// TODAY_SPACING_MS is the least time between two fetches of the totals while session
// events keep arriving.
const TODAY_SPACING_MS = 5000;
let todayBusy = false; // a fetch is in flight
let todayAgain = () => {}; // calls off the next ask of a read that was not finished
let todayDirty = false; // an event arrived that no fetch started since has covered

// runToday fetches the totals and holds the next fetch back for TODAY_SPACING_MS.
async function runToday() {
  todayDirty = false;
  todayTimer = setTimeout(() => {
    todayTimer = null;
    if (todayDirty && !todayBusy) runToday();
  }, TODAY_SPACING_MS);
  await fetchToday();
}

// fetchToday is the one place that fetches the totals: it marks the fetch in flight, so no
// other starts beside it, and when it ends starts the one an event during it asked for.
async function fetchToday() {
  todayBusy = true;
  try {
    await loadToday();
  } finally {
    todayBusy = false;
    if (todayDirty && !todayTimer) runToday();
  }
}

// loadTodayNow is the fetch made when the list is shown. It starts no spacing window, so
// the first event after it is still fetched at once, but it counts as in flight: an event
// during it (or a list shown again before it ends) is fetched when it ends, never beside it.
function loadTodayNow() {
  if (todayBusy) {
    todayDirty = true;
    return;
  }
  todayDirty = false;
  fetchToday();
}

// scheduleToday refetches the totals for a session event: at once when none was fetched
// in the last TODAY_SPACING_MS, otherwise once that time is up, so a burst costs one fetch
// per spacing and the last event of the burst is always covered by a fetch that starts
// after it. Fetches never overlap.
function scheduleToday() {
  todayDirty = true;
  if (!todayTimer && !todayBusy) runToday();
}

async function loadUngroupedHead() {
  try {
    const p = await getJSON("ungrouped", { limit: 200 });
    store.set({ ungroupedHead: { items: p.items, next_after: p.next_after } });
  } catch {
    // the link is quiet: without the count it is not shown
  }
}

// liveText is the top bar's live state for a stream state: its word, its hover and the dot's
// tone, green when live and red while it retries.
function liveText(state) {
  if (state === "connected") return ["Live", "This page is connected to the gateway and updates by itself.", "ok"];
  if (state === "snapshot_error") return ["Reconnecting", "The gateway could not read this page's data. The page tries again in 30 seconds.", "warn"];
  return ["Reconnecting", "The connection to the gateway is down. The page keeps trying.", "warn"];
}

function stopStream() {
  if (closeStream) closeStream();
  closeStream = null;
}

// keepStream is the stream of a page that has nothing of its own to update: the page still goes
// when its data is deleted, and the top bar's live state is true on it too.
function keepStream(onReturn = () => {}, onSession = () => {}) {
  stopStream();
  closeStream = openStream((name, data) => {
    if (name === "pruned") reloadAll();
    else if (name === "session") onSession(data);
  }, (st) => shell.setLive(...liveText(st)), "stream", onReturn);
}

function startStream() {
  stopStream();
  closeStream = openStream(
    (name, data) => {
      if (name === "pruned") {
        reloadAll();
        return;
      }
      if (name === "session") {
        onSession(data);
        scheduleToday();
      } else if (name === "effects") {
        // effect counts move without a summary rebuild (spec 014)
        if (data.unassigned_connections !== undefined) store.set({ unassigned: data.unassigned_connections });
        const s = store.get().sessions.find((x) => x.id === data.session);
        if (s && data.counts) store.set({ sessions: upsertSession(store.get().sessions, { ...s, effects: data.counts }) });
      }
    },
    (st) => {
      shell.setLive(...liveText(st));
    },
    "stream",
    // the page is seen again: its rows and numbers stay until the new ones are here
    () => {
      loadPage(curPage, true);
      loadUngroupedHead();
      loadTodayNow();
    },
  );
}

let seq = 0;

// The server answers 504 while it is still building a large session; the build finishes and
// is cached, so one retry after about a second finds it (AC36, AC19). The delay is injectable
// through globalThis.__retryDelay so tests do not wait.
const retryDelay = (ms) => (globalThis.__retryDelay ? globalThis.__retryDelay(ms) : new Promise((r) => setTimeout(r, ms)));

// retryOn504 runs fn; on a 504 it calls onWait, waits and runs fn once more. Any other error,
// and a second 504, reach the caller.
async function retryOn504(fn, onWait) {
  try {
    return await fn();
  } catch (e) {
    if (e.status !== 504) throw e;
    onWait();
    await retryDelay(1000);
    return fn();
  }
}

// showSession shows the session page (spec 016): it loads the server's view of the session
// (one retry on 504 while the build runs), then, for an active session, opens the session's
// view stream, whose events replace only the turns that changed. A call named in the URL
// opens in the call details dialog (spec 017 AC5), which the server fills one call at a time.
async function showSession(id) {
  const mine = ++seq;
  const enc = encodeURIComponent;
  setPage("session");
  const nav = {
    push: (r) => { location.hash = buildRoute(r); },
    replace: (r) => location.replace(buildRoute(r)),
    back: () => history.back(),
  };
  let page = null;
  let missingNoted = false; // the "no such call" note is up; the next call URL clears it
  const calls = createCallDialog({
    nav,
    // the session page goes inert under the open call; the header stays usable (027 C7a)
    behind: () => (page ? page.el : null),
    // a call's details get the view's single retry on 504; the dialog shows "Loading call…"
    // meanwhile (F9)
    loadCall: (callId) => retryOn504(() => getJSON(`sessions/${enc(id)}/calls/${enc(callId)}`), () => {}),
    // a tool the call asked for opens its 016 dialog over this one (research D39)
    openTool: (toolId, from) => {
      if (!page) return;
      if (page.dialogOpen()) page.dialog.close();
      page.dialog.open(`tool:${toolId}`, from);
    },
    callHref: (exchangeId) => buildRoute({ name: "session", id, call: exchangeId }),
    turnHeading: () => (page ? page.turnHeading() : null),
    onMissing: () => {
      if (!page) return;
      missingNoted = true;
      page.setStatus("No such call in this session.", "error");
    },
  });
  page = createSessionPage({
    sessionId: id,
    callHref: (exchangeId) => buildRoute({ name: "session", id, call: exchangeId }),
    noteOpener: (node) => calls.noteOpener(node),
    openCall: (exchangeId, from) => calls.openCall(exchangeId, from),
    loadTool: (tid) => getJSON(`sessions/${enc(id)}/tools/${enc(tid)}`),
    loadTools: () => inWords(`sessions/${enc(id)}/tools`),
    // the list already read says how many accounts there are; a page opened on its own asks
    loadAccounts: async () => (store.get().sessionsLoaded ? store.get().sessionsAccounts : (await getJSON("sessions", { limit: 1 })).accounts),
    loadDiff: (eid) => getJSON(`effects/${enc(eid)}/diff`),
    loadContent: (eid) => getJSON(`effects/${enc(eid)}/content`),
  });
  app.replaceChildren(page.el, calls.el);
  tpage = { page, calls };

  // followCall opens, moves or closes the call dialog to the call the URL names. The call
  // dialog replaces an open tool dialog (one item dialog at a time, research D39).
  let callId = parseRoute(location.hash).call || null;
  const followCall = () => {
    if (missingNoted) {
      missingNoted = false;
      page.setStatus("");
    }
    if (callId && page.dialogOpen()) page.dialog.close();
    calls.sync({ sessionId: id, callId });
  };
  sessionSync = {
    id,
    apply: (call) => {
      callId = call || null;
      followCall();
    },
  };

  // read returns the view, or null when it could not be read or the page was left; a failed
  // read offers to read again
  const read = async () => {
    try {
      return await retryOn504(() => getJSON(`sessions/${enc(id)}/view`), () => page.setStatus("building session…"));
    } catch (e) {
      if (mine !== seq) return null;
      if (e.status === 404) {
        shell.setRoute(parseRoute(location.hash));
        page.setMissing();
      } else page.setFailed(e, () => {
        showSession(id);
        app.focus({ preventScroll: true }); // the button that was pressed is gone with its page
      });
      return null;
    }
  };
  // the page's own stream carries its live updates while the session runs. Before that, and on a
  // session that is over, missing or not read, the plain stream says whether the gateway is
  // there; it also tells when a session that was over goes on
  let shown = false;
  keepStream(undefined, (s) => {
    if (shown && s && s.id === id && s.active) watch();
  });
  const view = await read();
  if (!view || mine !== seq) return;
  page.setStatus("");
  page.setView(view);
  shell.setRoute(parseRoute(location.hash));
  followCall();
  shown = true;
  if (view.overview.status.word === "active") watch();

  function watch() {
    stopStream();
    closeStream = openStream(
      (name, data) => {
        if (mine !== seq) return;
        if (name === "pruned") {
          reloadAll();
          return;
        }
        if (name === "snapshot_error") {
          page.setStatus(`Live snapshot failed: ${data.error ? data.error.message : "unknown"}`, "error");
          // a cleanup may have deleted the session while the page had no stream to hear it on
          getJSON(`sessions/${enc(id)}`).catch((e) => {
            if (e.status === 404 && mine === seq) reloadAll();
          });
          return;
        }
        if (name !== "view") return;
        page.setStatus("");
        page.applyEvent(data);
        calls.refresh(); // the open call stays; its details are fetched again (AC10)
      },
      (state) => shell.setLive(...liveText(state)),
      `sessions/${enc(id)}/stream?view=1`,
    );
  }
}

// setPage marks the page shown on <body>, so the stylesheet can give the session page the
// whole window.
function setPage(name) {
  const body = document.body;
  if (body && body.dataset) {
    if (name) body.dataset.page = name;
    else delete body.dataset.page;
  }
}

// showUnassigned lists the connections linked to no session, grouped by host and port, and
// the unassigned file effects (spec 014 AC15, 017 AC12, 060). While it is open a small stream
// of its own reloads the groups when the unassigned count moves.
async function showUnassigned() {
  const mine = ++seq;
  let state = { groups: null, files: [], loading: true, err: null };
  const draw = () => pg.render({ ...state, showHarness: store.get().showHarness, onToggleHarness: setShowHarness });
  const pg = createUnassignedPage({
    getJSON,
    retry: () => {
      reloadAll();
      app.focus({ preventScroll: true }); // the button that was pressed is gone with its page
    },
  });
  app.replaceChildren(pg.el);
  draw();
  let shownHarness = store.get().showHarness;
  view = store.subscribe((s) => {
    if (s.showHarness !== shownHarness) {
      shownHarness = s.showHarness;
      if (!state.loading) draw();
    }
  });
  const readGroups = () => getJSON("effects/unassigned/groups");
  const readFiles = async () => {
    let files = [];
    for (;;) {
      const p = await getJSON("effects/unassigned", { kind: "file", after: lastID(files), limit: 5000 });
      files = files.concat(p.effects);
      if (p.effects.length < 5000 || mine !== seq) return files;
    }
  };
  try {
    const [groups, files] = await Promise.all([readGroups(), readFiles()]);
    if (mine !== seq) return;
    state = { groups, files, loading: false, err: null };
  } catch (e) {
    if (mine !== seq) return;
    state = { groups: null, files: [], loading: false, err: e };
  }
  draw();
  // the count moved: read the groups again; a group that was open closes
  // A count that arrives while a read runs is read again once that read ends, so the last
  // change is never dropped.
  let reading = false;
  let again = false;
  let filesToo = false; // the files have no event of their own: they are read when the page is seen again
  const refresh = async () => {
    if (reading) {
      again = true;
      return;
    }
    reading = true;
    try {
      do {
        again = false;
        const both = filesToo;
        filesToo = false;
        try {
          const [groups, files] = await Promise.all([readGroups(), both ? readFiles() : state.files]);
          if (mine !== seq) return;
          // nothing new: what is on screen stays, with the groups that are open
          if (!state.err && JSON.stringify([groups, files]) === JSON.stringify([state.groups, state.files])) continue;
          state = { ...state, groups, files, err: null };
          draw();
        } catch {
          filesToo ||= both; // the page keeps what it shows; the next read asks again
        }
      } while (again && mine === seq);
    } finally {
      reading = false;
    }
  };
  closeStream = openStream(
    (name, data) => {
      if (name === "pruned" && mine === seq) {
        reloadAll();
        return;
      }
      if (name !== "effects" || data.unassigned_connections === undefined || mine !== seq) return;
      if (state.groups && data.unassigned_connections === state.groups.connections) return;
      refresh();
    },
    (st) => shell.setLive(...liveText(st)),
    "stream",
    () => {
      filesToo = true;
      refresh();
    },
  );
}

// showExchange loads one call's own page; its bodies load only when their sections open. Once it
// lands, the way back names its session, or the calls not tied to one (017 AC12).
async function showExchange(r) {
  const mine = ++seq;
  const pg = createExchangePage();
  app.replaceChildren(pg.el);
  const read = async () => {
    pg.render({ exchange: null });
    try {
      const exchange = await getJSON(`exchanges/${encodeURIComponent(r.id)}`);
      if (mine === seq) pg.render({ exchange, focus: r.focus || "" });
    } catch (e) {
      if (mine === seq) pg.render({ exchange: null, err: e, retry: read });
    }
  };
  await read();
}

// showUngrouped lists the calls that are not tied to a session, a page at a time: the server
// answers a page with the position the next one starts at, and the positions passed are kept, so
// Previous asks for a page that was already seen.
async function showUngrouped() {
  const mine = ++seq;
  const starts = [undefined]; // starts[n - 1] is where page n starts
  let state = { page: 1, items: [], more: false, loading: true, busy: false, err: null };
  const pg = createUngroupedPage({ go: (d) => read(state.page + d), retry: () => read(1) });
  const draw = (change) => {
    state = { ...state, ...change };
    pg.render(state);
  };
  async function read(n) {
    if (state.busy) return;
    if (state.err) draw({ err: null, loading: true });
    draw({ busy: true, problem: "" });
    try {
      const p = await getJSON("ungrouped", { after: starts[n - 1] });
      if (mine !== seq) return;
      starts[n] = p.next_after || undefined;
      draw({ page: n, items: p.items || [], more: Boolean(p.next_after), loading: false, busy: false });
    } catch (e) {
      if (mine !== seq) return;
      // the rows of the page on screen stay, as on the Files page, and Next or Previous tries again
      if (state.items.length) draw({ busy: false, problem: `Could not load page ${n}: ${e.message}` });
      else draw({ err: e, loading: false, busy: false });
    }
  }
  app.replaceChildren(pg.el);
  keepStream(() => read(state.page));
  await read(1);
}

function cancelTyping() {
  if (page) page.cancelSearch();
}

function showSessions() {
  const r = { source: "", ...parseRoute(location.hash) };
  const pg = createSessionsPage({
    revisit: opened,
    // a page click is a history entry; the hashchange loads it (see listSync)
    onPage: (n) => {
      cancelTyping();
      location.hash = buildRoute({ name: "sessions", ...list, page: n });
    },
    // Retry asks for the same page again; the URL stays, and listGen drops an older answer (spec 042 AC2, E3)
    onRetry: () => turnTo(curPage),
    // the empty page's live line reads /api/health once per time it is shown (spec 051)
    readHealth: () => getJSON("health"),
    // a filter click is a history entry; the hashchange loads it (see listSync). It goes
    // back to page 1
    onKind: (kind) => {
      cancelTyping();
      location.hash = buildRoute({ name: "sessions", kind, q: capQuery(pg.query()).trimEnd(), account: pg.account(), source: pg.source() });
    },
    // a picked account is a history entry too, and goes back to page 1
    onAccount: (account) => {
      cancelTyping();
      location.hash = buildRoute({ name: "sessions", kind: list.kind, q: capQuery(pg.query()).trimEnd(), account, source: list.source });
    },
    // and so is a picked source (076)
    onSource: (source) => {
      cancelTyping();
      location.hash = buildRoute({ name: "sessions", kind: list.kind, q: capQuery(pg.query()).trimEnd(), account: list.account, source });
    },
    onRange: pickTodayRange,
    onRetryTotals: retryTotals,
    getJSON: inWords, // the time chart and the cost and tool tables read by themselves
    together,
    // the search box reports once typing settles (parts.js); the current history entry is then
    // replaced, so Back steps through filter changes, not keystrokes
    onQuery: (text) => {
      cancelTyping();
      const q = capQuery(text.trim()).trimEnd();
      pg.setQuery(q); // the box shows what is sent
      if (q === list.q) return;
      history.replaceState(history.state, "", buildRoute({ name: "sessions", ...list, q }));
      applyList({ ...list, q });
    },
  });
  page = pg;
  app.replaceChildren(pg.el);
  pg.setQuery(r.q);
  // Back, Forward or a link to another filter: the page stays, the box and picker follow the
  // URL and page 1 is read again; the stream is not restarted and the box keeps its focus
  listSync = {
    apply: (next) => {
      cancelTyping();
      pg.setQuery(next.q);
      if (next.kind !== list.kind || next.q !== list.q || next.account !== list.account || next.source !== list.source) applyList(next, next.page);
      else if (next.page !== curPage) turnTo(next.page);
    },
  };
  const draw = (s) => {
    page.update({
      items: s.sessions,
      next_after: s.sessionsNext,
      error: s.sessionsError,
      errorStatus: s.sessionsErrorStatus,
      loaded: Boolean(s.sessionsLoaded),
      switching: s.sessionsSwitching,
      kind: s.sessionsKind,
      q: s.sessionsQ,
      account: s.sessionsAccount,
      accounts: s.sessionsAccounts,
      source: s.sessionsSource,
      hasApp: s.sessionsHasApp,
      total: s.sessionsTotal,
      scanned: s.sessionsScanned,
      checking: s.sessionsChecking,
      want: s.sessionsWant,
      stalled: s.sessionsStalled,
      page: s.sessionsPage,
      today: s.today,
      range: s.range,
      todayLoading: s.todayLoading,
      todayError: s.todayError,
      todayErrorStatus: s.todayErrorStatus,
      ungrouped: s.ungroupedHead,
      unassigned: s.unassigned,
      unassignedGroups: s.unassignedGroups,
    });
  };
  view = store.subscribe(draw);
  // rows held for another query or page are dropped; the same ones are kept while the page
  // is read again. So are the totals of another account or source: beside this one's rows they would pass
  // for its own (those of another range say which range they are for)
  const held = store.get();
  if (held.today && ((held.today.account || "") !== r.account || (held.today.source || "") !== r.source)) store.set({ today: null, todayLoading: true, todayError: "" });
  list = { kind: r.kind, q: r.q, account: r.account, source: r.source };
  const forced = forceList;
  forceList = false;
  // rows held from a switch that never got its answer are another query's or another page's
  if (forced || held.sessionsSwitching || held.sessionsKind !== r.kind || held.sessionsQ !== r.q || held.sessionsAccount !== r.account || held.sessionsSource !== r.source) {
    applyList(r, r.page, true);
  } else if (held.sessionsPage !== r.page) {
    loadPage(r.page);
  } else {
    loadPage(r.page, true);
  }
  loadUngroupedHead();
  loadTodayNow();
}

// showFiles shows the Files page; a change of its range, search or file keeps the page.
let filesSync = null;
function showFiles(r) {
  const pg = createFilesPage(r, { getJSON, onRoute: (next) => (location.hash = buildRoute({ name: "files", ...next })) });
  filesSync = { apply: (next) => pg.apply(next) };
  app.replaceChildren(pg.el);
  keepStream(() => pg.refresh());
}

// showSettings shows the Settings page. Its storage sections are the same nodes every time, so
// a read after a cleanup keeps the focus and what was typed.
function showSettings() {
  const had = document.activeElement;
  app.replaceChildren(createSettingsPage({ storage, root, storageArea }).el);
  if (had && storageArea.el.contains?.(had) && typeof had.focus === "function") had.focus({ preventScroll: true });
  keepStream(() => {
    storageArea.refresh();
    storageArea.status();
    storageArea.readKeep();
  });
}

let opened = false; // a page was shown before this one
function route() {
  const forced = forceReload;
  forceReload = false;
  const next = parseRoute(location.hash);
  if (forced) {
    // nothing the page holds may outlive the data it was built from
    sessionSync = null;
    listSync = null;
    forceList = true;
    store.set({ sessions: [], sessionsLoaded: false, ungroupedHead: { items: [], next_after: null }, unassigned: 0, unassignedGroups: null });
  }
  if (sessionSync && next.name === "session" && next.id === sessionSync.id) {
    sessionSync.apply(next.call);
    return;
  }
  if (listSync && next.name === "sessions") {
    listSync.apply({ source: "", ...next });
    return;
  }
  if (filesSync && next.name === "files" && !forced) {
    shell.setRoute(next);
    filesSync.apply(next);
    return;
  }
  if (next.name !== "sessions") root.removeAttribute("data-boot");
  // an offer to delete is left with its page
  if (next.name !== "settings") storageArea.reset();
  filesSync = null;
  sessionSync = null;
  listSync = null;
  cancelTyping();
  clearHead();
  cancelFollow();
  pageLoading = false;
  listGen++;
  if (view) view();
  view = null;
  page = null;
  tpage = null;
  if (todayTimer) clearTimeout(todayTimer);
  todayTimer = null;
  todayAgain();
  todayDirty = false;
  together.drop();
  stopStream();
  setPage("");
  help = null;
  seq++;
  const r = parseRoute(location.hash);
  // a new page starts at its top, not at the last page's scroll (seen in the 017 slice 3
  // check); the exchange page's headers route scrolls to them once drawn
  if (typeof window.scrollTo === "function" && !(forced && r.name === "settings")) window.scrollTo(0, 0);
  shell.setRoute(r);
  if (r.name === "sessions") {
    showSessions();
    startStream();
  } else if (r.name === "ungrouped") {
    showUngrouped();
  } else if (r.name === "session") {
    showSession(r.id);
  } else if (r.name === "exchange") {
    showExchange(r);
    keepStream();
  } else if (r.name === "unassigned") {
    showUnassigned();
  } else if (r.name === "files") {
    showFiles(r);
  } else if (r.name === "settings") {
    showSettings();
  } else if (r.name === "help") {
    help = createHelpPage();
    app.replaceChildren(help.el);
    keepStream();
  } else {
    app.replaceChildren(createUnknownPage().el);
    keepStream();
  }
  // the link that was followed may have gone with its page: the next Tab starts in the new one
  const at = document.activeElement;
  if (opened && !forced && (!at || at === document.body)) app.focus({ preventScroll: true });
  opened = true;
}

// Shortcuts act per level (keys.js); the input guard and Esc-to-leave live in handleKey.
window.addEventListener("keydown", (e) => {
  if (storageArea.dialogOpen()) return; // a dialog takes no page keys
  // the sessions list's export dialog is a dialog too: the list's keys are off while it is open
  if (page && typeof page.dialogOpen === "function" && page.dialogOpen()) return;
  const act = handleKey(parseRoute(location.hash), {
    key: e.key,
    ctrlKey: e.ctrlKey,
    metaKey: e.metaKey,
    altKey: e.altKey,
    inInput: isTextInput(document.activeElement),
  });
  if (!act) return;
  if (act.type === "leaveInput") {
    document.activeElement.blur();
  } else if (act.type === "help") {
    // not over a dialog: it would be left open on a page that is gone
    if (!document.querySelector?.("dialog[open]")) location.hash = "#/help";
  } else if (act.type === "toSessions") {
    location.hash = "#/";
  } else if (act.type === "select" && page) {
    e.preventDefault();
    page.select(act.delta);
  } else if (act.type === "open" && page) {
    // Enter on a focused button or box (Export, a row's checkbox) is theirs, not "open the row"
    const ae = document.activeElement;
    if (ae && ["BUTTON", "INPUT"].includes(String(ae.tagName || "").toUpperCase())) return;
    if (page.selectedId()) location.hash = `#/sessions/${encodeURIComponent(page.selectedId())}`;
  } else if (tpage && act.type === "turn") {
    // j/k step through turns; a dialog takes no turn keys (AC13)
    if (tpage.page.dialogOpen() || tpage.calls.isOpen()) return;
    e.preventDefault();
    tpage.page.moveTurn(act.delta);
  } else if (tpage && act.type === "call") {
    // a tool dialog opened over the call takes the keys until it closes
    if (tpage.page.dialogOpen()) return;
    e.preventDefault();
    tpage.calls.step(act.delta);
  } else if (tpage && act.type === "close") {
    if (tpage.page.dialogOpen()) return;
    tpage.calls.close();
  } else if (act.type === "filter") {
    const f = app.querySelector("input");
    if (f) {
      e.preventDefault();
      f.focus();
    }
  }
});

// reloadAll runs the current route again from scratch: after a cleanup, from this page, the CLI or
// the schedule, the server sends "pruned" on every stream and closes it.
function reloadAll() {
  forceReload = true;
  route();
}

// A page that is left gives its live connection back at once; the Back button may show the same
// page again. A tab opened in the background connects when it is first seen.
window.addEventListener("pagehide", pauseStreams);
window.addEventListener("pageshow", (e) => {
  if (e.persisted && !document.hidden) seenAgain();
});
if (document.hidden) pauseStreams();

window.addEventListener("hashchange", route);
route();
