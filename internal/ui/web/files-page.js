// The Files page (spec 070, #/files): the files changed in a range, and one file's history.
// The rows come first; who made each change is asked for after them and fills a place that is
// already there, so nothing moves (spec 066).
import { button, bytes, clock, el, plural, reconcile, skeleton } from "./fmt.js";
import { diffNode } from "./dialog.js";
import { RANGES, RANGE_BUTTONS, RANGE_WORDS, rangeSince } from "./range.js";
import { buildRoute, capQuery } from "./route.js";

// TYPING_MS is how long the search waits for typing to settle.
export const TYPING_MS = 300;
// BY_BATCH is how many changes one question about who made them names.
export const BY_BATCH = 20;
// BY_TRIES is how many answers in a row may tell of no change before the page stops asking: the
// server leaves what it could not build in time as pending, and each ask gets further.
export const BY_TRIES = 10;

// PAGE and PAGE_MAX are the server's default and largest page. A list read again asks for as
// many rows as it shows, so "Load more" is not undone.
const PAGE = 100;
const PAGE_MAX = 500;
const pageLimit = (shown) => (shown > PAGE ? Math.min(shown, PAGE_MAX) : undefined);

// What a label other than "named" says: the tool was only guessed, or there is none.
const LABEL_WORDS = {
  only_one: "only one running",
  several: "several running",
  outside: "outside any tool call",
  harness: "harness",
};

// RETRY_MS is the wait before a question the server ran out of time on is asked once more.
const RETRY_MS = 1000;
const retryDelay = () => (globalThis.__retryDelay ? globalThis.__retryDelay(RETRY_MS) : new Promise((ok) => setTimeout(ok, RETRY_MS)));

// focusOn puts the keyboard focus on a node, so it does not fall to the page when the control
// that had it goes away.
function focusOn(node) {
  if (node && typeof node.focus === "function") node.focus();
}

// when is a change's local date and time.
function when(iso) {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const pad = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${clock(iso, false)}`;
}

const sessionHref = (id) => buildRoute({ name: "session", id, call: null });

// errorNote is a failed read in place of the rows, with a way to try again.
function errorNote(text, retry) {
  const box = el("div", "files-note");
  box.append(el("span", "error", text));
  if (retry) box.append(button("btn", "Retry", retry));
  return box;
}

// fillWho fills a change's place with who made it: the lines, the tool, the agent, the turn and
// the session. The words are also the place's tooltip, as a long line is cut off.
function fillWho(place, by) {
  place.removeAttribute("aria-busy");
  if (!by) {
    place.textContent = "who made it is not recorded";
    place.title = "";
    return;
  }
  const words = [];
  if (by.lines) words.push(`+${by.added} −${by.removed}`);
  if (by.tool) words.push(by.tool.name, by.agent ? by.agent.name : "main agent");
  if (by.label !== "named" && LABEL_WORDS[by.label]) words.push(LABEL_WORDS[by.label]);
  else if (!by.tool) words.push("no tool call recorded");
  if (by.turn) words.push(`turn ${by.turn}`);
  const title = (by.session && by.session.title) || "untitled session";
  const link = el("a", "", title);
  link.href = sessionHref(by.session.id);
  place.textContent = "";
  place.replaceChildren(el("span", "", `${words.join(" · ")} · `), link);
  place.title = `${words.join(" · ")} · ${title}`;
}

// changeBody loads what opening a change shows: its diff, else the file as it was then when no
// earlier copy is kept, else why there is none. An answer that is no longer current is dropped.
function changeBody(change, path, body, getJSON, current) {
  // once it is known who made the change, that session's record says what changed
  const by = change.by;
  const id = by ? by.credit_id : change.effect_id;
  const hasDiff = by ? by.has_diff : change.has_diff;
  const note = (text) => body.replaceChildren(el("p", "muted-note", text));
  if (!hasDiff && !change.has_copy) {
    note(change.change === "deleted" ? "The file was deleted." : "No copy of this version is kept, so there is no diff.");
    return Promise.resolve(true);
  }
  body.className = "files-body sized"; // the loader and what it loads share one height
  body.replaceChildren(skeleton(hasDiff ? "Loading the diff…" : "Loading the file…", 3, "lines"));
  return getJSON(`effects/${id}/${hasDiff ? "diff" : "content"}`).then(
    (data) => {
      if (!current()) return false;
      if (hasDiff) {
        body.replaceChildren(data.diff ? diffNode(data.diff, path) : el("p", "muted-note", "No difference."));
        if (data.truncated) body.append(el("p", "muted-note", "The diff is cut short."));
      } else if (data.utf8 === false) {
        note("Binary content: not shown.");
      } else {
        body.replaceChildren(el("p", "muted-note", "No earlier copy: the full content."), el("pre", "content", data.content || ""));
      }
      return true;
    },
    (e) => {
      if (!current()) return false;
      note(`Not loaded: ${e.message}. Close and open the change to try again.`);
      return false;
    },
  );
}

// createFilesPage builds the page. route is { q, range, path }; ctx is { getJSON, onRoute }.
export function createFilesPage(route, ctx = {}) {
  let range = RANGES.includes(route.range) ? route.range : "30d";
  let q = route.q || "";
  const root = el("section", "page files-page");

  // ---- the list ----
  const listView = el("div", "files-view");
  const title = el("div", "files-title");
  const picker = el("span", "range-group");
  picker.setAttribute("role", "group");
  picker.setAttribute("aria-label", "Range");
  const rangeButtons = new Map();
  for (const r of RANGES) {
    const b = button("seg", RANGE_BUTTONS[r], () => {
      if (r === range) return;
      range = r;
      showQuery();
    });
    rangeButtons.set(r, b);
    picker.append(b);
  }
  title.append(el("h1", "", "Files"), picker);
  const input = el("input", "files-search");
  input.type = "search";
  input.placeholder = "Search paths";
  input.setAttribute("aria-label", "Search paths");
  input.value = q;
  const box = el("div", "files-box");
  const count = el("span", "muted");
  count.setAttribute("role", "status");
  box.tabIndex = -1;
  let busy = false; // a list request is in flight
  const more = button("btn", "Load more", () => !busy && loadList(next));
  more.hidden = true;
  const slot = el("span", "files-slot"); // keeps the button's place while it is hidden
  slot.append(more);
  const foot = el("div", "files-foot");
  count.className = "files-status muted";
  foot.append(count, slot);
  listView.append(title, input, box, foot);

  let rows = null; // the list's <ul> while rows are shown
  let next = null;
  let listGen = 0;
  let asked = null; // the range and search last asked for
  const made = new Map(); // path to its row on screen: { key, li, link }
  let drawn = null; // the range and search the rows on screen answer; null while they are none
  let back = null; // the path whose row takes the focus once the list is shown

  const focusList = (path) => focusOn((made.get(path) || {}).link || (rows && rows.children[0] && rows.children[0].children[0]) || box);

  const marks = () => {
    for (const [r, b] of rangeButtons) b.setAttribute("aria-pressed", String(r === range));
  };

  function fileItem(f, range, q) {
    const li = el("li");
    const a = el("a", "files-row");
    a.href = buildRoute({ name: "files", path: f.path, range, q });
    a.title = f.path;
    const name = el("span", "files-name");
    name.append(el("b", "", f.name), " ", el("span", "muted", f.folder));
    a.append(
      name,
      el("span", "files-n", plural(f.changes, "change")),
      el("span", "files-n files-sessions", `seen in ${plural(f.sessions, "session")}`),
      el("span", "files-kind", f.last_change),
      el("span", "files-when", when(f.last_at)),
    );
    li.append(a);
    return { li, link: a };
  }

  // rowOf is a file's row: the one on screen while it says the same, so it keeps the focus.
  function rowOf(f, range, q) {
    const key = JSON.stringify([f, range, q]);
    let m = made.get(f.path);
    if (!m || m.key !== key) {
      m = { key, ...fileItem(f, range, q) };
      made.set(f.path, m);
    }
    return m.li;
  }

  const setBusy = (on) => {
    busy = on;
    if (on) more.setAttribute("aria-disabled", "true");
    else more.removeAttribute("aria-disabled");
  };

  // loadList reads the list, or its next page. The same list read again keeps its place, and
  // draws only the rows that changed. quiet is a read nobody asked for: when it fails, what is
  // shown stays.
  async function loadList(after, quiet = false) {
    const [askedRange, askedQ] = [range, q]; // the answer is worded by what was asked
    const items = (list) => list.map((f) => rowOf(f, askedRange, askedQ));
    const gen = ++listGen;
    const query = `${range}\n${q}`;
    const again = !after && drawn === query;
    asked = query;
    marks();
    setBusy(true);
    if (!after && !quiet) {
      box.setAttribute("aria-busy", "true");
      if (!rows) box.replaceChildren(skeleton("Loading files…", 8, "rows"));
    }
    const params = { since: rangeSince(range), q: q || undefined, after: after || undefined, limit: again ? pageLimit(made.size) : undefined };
    try {
      const page = await ctx.getJSON("files", params);
      if (gen !== listGen) return;
      box.removeAttribute("aria-busy");
      next = page.next_after;
      more.hidden = !next;
      setBusy(false);
      const span = askedRange === "today" ? "today" : `in the ${RANGE_WORDS[askedRange]}`;
      const words = askedQ ? `${plural(page.total, "file")} ${page.total === 1 ? "matches" : "match"}` : `${plural(page.total, "file")} changed ${span}`;
      if (count.textContent !== words) count.textContent = words;
      if (after && rows) {
        const added = items(page.items);
        rows.append(...added);
        if (added.length) focusOn(added[0].children[0]);
        return;
      }
      drawn = query;
      const had = again ? [...made].find(([, m]) => m.link === document.activeElement) : undefined;
      const paths = new Set(page.items.map((f) => f.path));
      for (const path of [...made.keys()]) if (!paths.has(path)) made.delete(path);
      if (!again) box.scrollTop = 0;
      if (!page.items.length) {
        rows = null;
        const none = askedQ ? `No changed file has “${askedQ}” in its path.` : "No file changes in this range.";
        box.replaceChildren(el("p", "empty files-note", none));
        if (had) focusOn(box);
        return;
      }
      const want = items(page.items);
      if (!rows) {
        rows = el("ul", "files-rows");
        box.replaceChildren(rows);
      }
      reconcile(rows, want);
      if (back !== null && !listView.hidden) focusList(back);
      else if (had && document.activeElement !== had[1].link) focusList(had[0]);
      back = null;
    } catch (e) {
      if (gen !== listGen) return;
      box.removeAttribute("aria-busy");
      setBusy(false);
      if (after) {
        count.textContent = `Could not load more: ${e.message}`;
        return;
      }
      asked = null;
      if (quiet && drawn === query) return;
      rows = null;
      drawn = null;
      made.clear();
      more.hidden = true;
      count.textContent = "";
      box.replaceChildren(errorNote(e.message, () => {
        focusOn(box);
        loadList().then(() => focusList());
      }));
    }
  }

  // showQuery puts the range and the search in the address bar, without a history entry for
  // each, and reads the list again.
  function showQuery() {
    const to = { name: "files", path: "", range, q };
    if (typeof history === "object" && typeof history.replaceState === "function") {
      history.replaceState(history.state, "", buildRoute(to));
    } else if (ctx.onRoute) {
      ctx.onRoute({ path: "", range, q });
    }
    if (asked !== `${range}\n${q}`) loadList();
  }

  let typing = null;
  const typed = (now) => {
    clearTimeout(typing);
    const settle = () => {
      if (root.isConnected === false) return; // the page was left: the address is another's now
      const text = capQuery(input.value);
      if (text === q) return;
      q = text;
      showQuery();
    };
    if (now) settle();
    else typing = setTimeout(settle, TYPING_MS);
  };
  input.addEventListener("input", () => typed(false));
  input.addEventListener("search", () => typed(true));
  input.addEventListener("keydown", (e) => {
    if (e.key !== "Escape" || input.value === "") return;
    input.value = "";
    typed(true);
  });

  // ---- one file's history ----
  const fileView = el("div", "files-view");
  let shownPath = null; // null until the first route is shown
  let readFileAgain = null; // reads the file on screen again
  let fileGen = 0;

  function loadFile(path) {
    const gen = ++fileGen;
    // another file is shown, or the page was left: no answer is wanted and nothing more is asked
    const stale = () => gen !== fileGen || root.isConnected === false;
    const up = el("a", "files-back", "← All files");
    up.href = buildRoute({ name: "files", path: "", range, q });
    const slash = path.lastIndexOf("/");
    const head = el("div", "files-title");
    const h1 = el("h1", "", path.slice(slash + 1));
    h1.title = path;
    h1.tabIndex = -1;
    head.append(h1);
    const folder = el("p", "files-folder muted", path.slice(0, slash) || "/");
    folder.title = path;
    const list = el("div", "files-box");
    list.tabIndex = -1;
    // two messages, so that one never wipes the other
    const moreNote = el("span", "files-status muted");
    moreNote.setAttribute("role", "status");
    const byNote = el("span", "files-status muted");
    byNote.setAttribute("role", "status");
    let after = null;
    let paging = false;
    const older = button("btn", "Load more", () => !paging && page(after));
    older.hidden = true;
    const retryBy = button("btn", "Retry", () => {
      const first = [...waiting.keys()][0];
      focusOn(toggles.get(first) || list);
      askWho();
    });
    retryBy.hidden = true;
    const bottom = el("div", "files-foot");
    const retrySlot = el("span", "files-slot");
    retrySlot.append(retryBy);
    const olderSlot = el("span", "files-slot");
    olderSlot.append(older);
    bottom.append(moreNote, byNote, retrySlot, olderSlot);
    fileView.replaceChildren(up, head, folder, list, bottom);
    const toggles = new Map(); // effect id to its row's button

    let ul = null;
    const waiting = new Map(); // effect id to the place of a row not yet told who made it
    const tell = new Map(); // effect id to what a row does once it knows
    const made = new Map(); // effect id to its row on screen: { key, li }
    let asking = false;

    // itemOf is a change's row: the one on screen while the change is the same, so its diff stays
    // open and who made it is not asked for again.
    function itemOf(c) {
      const key = JSON.stringify(c);
      const held = made.get(c.effect_id);
      if (held && held.key === key) return held.li;
      const li = changeItem(c);
      made.set(c.effect_id, { key, li });
      return li;
    }

    function changeItem(c) {
      const li = el("li", "files-change");
      const line = el("div", "files-line");
      const body = el("div", "files-body");
      body.hidden = true;
      body.id = `files-change-${c.effect_id}`;
      let loaded = false;
      let asked = 0;
      const load = () => {
        const mine = ++asked;
        loaded = true;
        changeBody(c, path, body, ctx.getJSON, () => mine === asked).then((ok) => {
          if (mine === asked) loaded = ok;
        });
      };
      tell.set(c.effect_id, (by) => {
        const other = by.credit_id !== c.effect_id || by.has_diff !== c.has_diff;
        c.by = by;
        if (!other || !loaded) return;
        if (body.hidden) {
          asked++; // an answer still on its way is the other record's
          loaded = false;
        } else load();
      });
      const toggle = button("files-toggle", undefined, () => {
        body.hidden = !body.hidden;
        toggle.setAttribute("aria-expanded", String(!body.hidden));
        if (!body.hidden && !loaded) load();
      });
      toggles.set(c.effect_id, toggle);
      toggle.setAttribute("aria-expanded", "false");
      toggle.setAttribute("aria-controls", body.id);
      const chev = el("span", "chev", "▸");
      chev.setAttribute("aria-hidden", "true");
      toggle.append(chev, el("span", "files-when", when(c.at)), el("span", "files-kind", c.change),
        el("span", "files-n", c.size === null ? "" : bytes(c.size)));
      const who = el("span", "files-who muted", "Looking up who made it…");
      who.setAttribute("aria-busy", "true");
      waiting.set(c.effect_id, who);
      line.append(toggle, who);
      li.append(line, body);
      return li;
    }

    async function askWho() {
      if (asking) return; // the loop below takes the new rows too
      asking = true;
      retryBy.hidden = true;
      let empty = 0; // answers in a row that told of no change
      const giveUp = (why) => {
        for (const who of waiting.values()) {
          who.removeAttribute("aria-busy");
          who.textContent = "who made it: not loaded";
        }
        byNote.textContent = why;
        retryBy.hidden = false;
      };
      while (waiting.size) {
        const ids = [...waiting.keys()].slice(0, BY_BATCH);
        let by;
        const ask = () => ctx.getJSON("files/by", { path, ids: ids.join(",") });
        try {
          by = await ask().catch(async (e) => {
            if (e.status !== 504) throw e;
            await retryDelay();
            return ask();
          });
        } catch (e) {
          if (stale()) return;
          giveUp(e.message);
          break;
        }
        if (stale()) return;
        byNote.textContent = "";
        const told = new Map(by.items.map((b) => [b.effect_id, b]));
        const later = new Set(by.pending || []);
        for (const id of ids) {
          const who = waiting.get(id);
          if (!who) continue; // its change was deleted meanwhile
          waiting.delete(id);
          if (later.has(id)) {
            waiting.set(id, who); // to the back of the line
            continue;
          }
          const b = told.get(id);
          fillWho(who, b);
          if (b) tell.get(id)(b);
        }
        empty = ids.every((id) => later.has(id)) ? empty + 1 : 0;
        if (empty >= BY_TRIES) {
          giveUp("Finding who made some changes takes too long.");
          break;
        }
      }
      asking = false;
    }

    // draw shows the changes of one answer, after the ones shown or in their place.
    function draw(h, from) {
      after = h.next_after;
      older.hidden = !after;
      moreNote.textContent = "";
      folder.textContent = h.folder;
      if (!ul) {
        ul = el("ul", "files-rows");
        list.replaceChildren(ul);
      }
      if (from) {
        ul.append(...h.items.map(itemOf));
      } else {
        const ids = new Set(h.items.map((c) => c.effect_id));
        for (const id of [...made.keys()]) if (!ids.has(id)) for (const m of [made, toggles, waiting, tell]) m.delete(id);
        reconcile(ul, h.items.map(itemOf));
      }
      askWho();
    }

    // none is the end of a file whose last stored change is gone.
    function none() {
      ul = null;
      older.hidden = true;
      for (const m of [made, toggles, waiting, tell]) m.clear();
      list.replaceChildren(el("p", "empty files-note", "No stored change of this file."));
    }

    async function page(from) {
      paging = true;
      older.setAttribute("aria-disabled", "true");
      if (!from) list.replaceChildren(skeleton("Loading the history…", 6, "rows"));
      try {
        const h = await ctx.getJSON("files/history", { path, after: from || undefined });
        if (stale()) return;
        paging = false;
        older.removeAttribute("aria-disabled");
        draw(h, from);
        if (from && h.items.length) focusOn(toggles.get(h.items[0].effect_id));
      } catch (e) {
        if (stale()) return;
        paging = false;
        older.removeAttribute("aria-disabled");
        if (from) moreNote.textContent = `Could not load more: ${e.message}`;
        else if (e.status === 404) none();
        else {
          list.replaceChildren(errorNote(e.message, () => {
            focusOn(list);
            page().then(() => focusOn(ul ? [...toggles.values()][0] : list));
          }));
        }
      }
    }

    readFileAgain = async () => {
      if (paging) return;
      paging = true; // "Load more" waits, so the two answers cannot cross
      let h = null;
      let failed = false;
      try {
        h = await ctx.getJSON("files/history", { path, limit: pageLimit(made.size) });
      } catch (e) {
        failed = e.status !== 404; // what is shown stays; its own buttons ask again
      }
      if (stale()) return;
      paging = false;
      if (failed) return;
      const inside = fileView.contains(document.activeElement);
      if (h) draw(h);
      else none();
      if (inside && !fileView.contains(document.activeElement)) focusOn(h1);
    };
    page();
    return h1;
  }

  root.append(listView, fileView);

  // apply shows what the route names, keeping the list and its place while a file is read.
  function apply(r) {
    range = RANGES.includes(r.range) ? r.range : "30d";
    q = r.q || "";
    // a search still settling is dropped, and the box shows what the address says
    clearTimeout(typing);
    input.value = q;
    marks();
    const path = r.path || "";
    const left = shownPath;
    shownPath = path;
    listView.hidden = path !== "";
    fileView.hidden = path === "";
    if (path) {
      if (path === left) return;
      const heading = loadFile(path);
      if (left !== null) focusOn(heading);
      return;
    }
    fileGen++; // a file left behind takes no more answers
    if (asked !== `${range}\n${q}`) {
      back = left || null;
      loadList();
    } else if (left) focusList(left);
  }
  apply(route);

  // refresh reads again what is on screen, after the tab was away. Only what changed is drawn
  // again: the open changes, the focus and the place in the list are kept.
  function refresh() {
    if (!shownPath) return busy ? Promise.resolve() : loadList(undefined, true);
    asked = null; // the list behind the file is as old: Back reads it again
    return readFileAgain();
  }

  return { el: root, apply, refresh };
}
