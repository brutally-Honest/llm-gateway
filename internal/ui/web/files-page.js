// The Files page (spec 070, 073 AC23): the files changed in a range (#/files), and one file's
// history (#/files/<path>). The rows come first; who made each change is asked for after them
// and fills a place that is already there, so nothing moves (spec 066).
import { barNode, failedBox, pager, pathNode, segment, SEARCH_MS, searchBox, stateBox, table, titleRow, cell } from "./parts.js";
import { button, bytes, el, num, plural, reconcile, skeleton, timeNode, when } from "./fmt.js";
import { shownTitle, worded } from "./terms.js";
import { diffNode } from "./dialog.js";
import { RANGES, RANGE_BUTTONS, rangeSince } from "./range.js";
import { buildRoute, capQuery } from "./route.js";

// TYPING_MS is how long the search waits for typing to settle.
export const TYPING_MS = SEARCH_MS;
// PAGE_ROWS is how many rows a page of either list holds.
export const PAGE_ROWS = 50;
// BY_BATCH is how many changes one question about who made them names.
export const BY_BATCH = 20;
// BY_TRIES is how many answers in a row may tell of no change before the page stops asking: the
// server leaves what it could not build in time as pending, and each ask gets further.
export const BY_TRIES = 10;

const LEAD = "Every file that changed while your agent was working. Open one to see each change and who made it.";
// how many grey rows stand in the list while it loads
const LOADING_ROWS = 14;

// How a change was linked to a tool call, when it is not by name.
const LABEL_WORDS = {
  only_one: "only one running",
  several: "several running",
  outside: "outside any tool call",
  harness: "the agent itself",
};

// RETRY_MS is the wait before a question the server ran out of time on is asked once more.
const RETRY_MS = 1000;
const retryDelay = () => (globalThis.__retryDelay ? globalThis.__retryDelay(RETRY_MS) : new Promise((ok) => setTimeout(ok, RETRY_MS)));

// focusOn puts the keyboard focus on a node, so it does not fall to the page when the control
// that had it goes away.
function focusOn(node) {
  if (node && typeof node.focus === "function") node.focus();
}

const sessionHref = (id) => buildRoute({ name: "session", id, call: null });
const capital = (s) => s.charAt(0).toUpperCase() + s.slice(1);

// waitRows are the grey rows of a table on its way, each as high as a row to come.
function waitRows(n, columns, label) {
  return Array.from({ length: n }, (_, i) => {
    const tr = el("tr", "files-wait");
    const td = el("td");
    td.colSpan = columns;
    const bar = el("div", "skel");
    bar.setAttribute("aria-hidden", "true");
    td.append(bar);
    if (i === 0) td.append(el("span", "sr-only", label));
    tr.append(td);
    return tr;
  });
}

// pagerFoot is a list's pager. It keeps its place while there is nothing to page through, and
// hands the focus over when the button that has it has no further page to go to.
function pagerFoot(label, go) {
  const p = pager({ label, go });
  p.el.className = "pager files-pager off";
  p.el.children[3].setAttribute("role", "status");
  let last = { page: 1, pages: 1 };
  return {
    el: p.el,
    state: () => last,
    // wait marks the buttons while the next page is on its way; the focus stays on them
    wait() {
      p.set({ ...last, busy: true });
    },
    set(state) {
      const had = document.activeElement;
      last = state;
      p.set(state);
      if (had === p.next && p.next.disabled && !p.prev.disabled) focusOn(p.prev);
      else if (had === p.prev && p.prev.disabled && !p.next.disabled) focusOn(p.next);
    },
    show(on) {
      p.el.className = on ? "pager files-pager" : "pager files-pager off";
    },
    say(text) {
      p.el.children[3].textContent = text;
    },
  };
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
    body.className = "files-load";
    note(change.change === "deleted" ? "The file was deleted." : "No copy of this version is kept, so there is no diff.");
    return Promise.resolve(true);
  }
  body.className = "files-load sized"; // the loader and what it loads share one height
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
  const picker = segment({
    label: "Range",
    options: RANGES.map((r) => ({ value: r, text: RANGE_BUTTONS[r] })),
    value: range,
    onPick: (r) => {
      range = r;
      showQuery();
    },
  });
  const head = titleRow({ title: "Files", right: picker.el });
  const search = searchBox({
    label: "Search paths",
    value: q,
    cls: "files-search",
    onSearch: (text) => {
      if (root.isConnected === false) return; // the page was left: the address is another's now
      const next = capQuery(text);
      if (next === q) return;
      q = next;
      showQuery();
    },
  });
  const input = search.el;
  const box = el("div", "files-box");
  box.tabIndex = -1;
  const list = table({
    label: "Files",
    cls: "files-table",
    columns: [{ text: "File" }, { text: "Changes", cls: "r c-n" }, { text: "Sessions", cls: "r c-n" }, { text: "Last change", cls: "c-kind" }, { text: "When", cls: "r c-when" }],
  });
  let busy = false; // a list request is in flight
  let pageNo = 1; // the page on screen
  let starts = [undefined]; // starts[n-1] is the API's next_after page n starts at
  const foot = pagerFoot("Pages of files", (delta) => !busy && loadList(pageNo + delta));
  listView.append(head.el, el("p", "files-lead muted", LEAD), input, box, foot.el);

  let listGen = 0;
  let asked = null; // the range and search last asked for
  const made = new Map(); // path to its row on screen: { key, tr, link }
  let drawn = null; // the query and page the rows on screen answer; null while there are none
  let back = null; // the path whose row takes the focus once the list is shown

  const focusList = (path) => {
    const first = list.body.children.length && made.size ? [...made.values()].find((m) => m.tr === list.body.children[0]) : null;
    focusOn((made.get(path) || {}).link || (first && first.link) || box);
  };

  function fileRow(f, range, q) {
    const tr = el("tr", "files-row");
    const th = el("th");
    th.scope = "row";
    const a = el("a", "files-link");
    a.href = buildRoute({ name: "files", path: f.path, range, q });
    a.title = f.path;
    a.append(pathNode(`${f.folder.replace(/\/$/, "")}/${f.name}`, f.path));
    th.append(a);
    const last = el("td", "r");
    last.append(timeNode(f.last_at));
    tr.append(th, cell(num(f.changes), f.changes > 1 ? "r strong" : "r", ""), cell(num(f.sessions), "r", ""), cell(f.last_change), last);
    return { tr, link: a };
  }

  // rowOf is a file's row: the one on screen while it says the same, so it keeps the focus.
  function rowOf(f, range, q) {
    const key = JSON.stringify([f, range, q]);
    let m = made.get(f.path);
    if (!m || m.key !== key) {
      m = { key, ...fileRow(f, range, q) };
      made.set(f.path, m);
    }
    return m.tr;
  }

  // inBox puts one node in the list's box: the table, or what stands in its place.
  const inBox = (node) => {
    if (box.children[0] !== node || box.children.length !== 1) box.replaceChildren(node);
  };

  // emptyBox is the list with no file in it: what that means and the one next step.
  function emptyBox(askedRange, askedQ) {
    if (askedQ) {
      return stateBox({
        title: "No file matches",
        text: `No changed file has “${askedQ}” in its path.`,
        action: {
          text: "Clear the search",
          onClick: () => {
            input.value = "";
            q = "";
            focusOn(input);
            showQuery();
          },
        },
      });
    }
    const wider = askedRange !== "30d";
    return stateBox({
      title: "No file changes in this range",
      text: "A file shows here once it changes while your agent is working.",
      action: wider
        ? {
            text: "Show 30 days",
            onClick: () => {
              range = "30d";
              focusOn(picker.option(range));
              showQuery();
            },
          }
        : { text: "Go to Sessions", href: "#/" },
    });
  }

  // loadList reads page n of the list. The same page read again keeps its place, and draws only
  // the rows that changed. quiet is a read nobody asked for: when it fails, what is shown stays.
  async function loadList(n = 1, quiet = false) {
    const [askedRange, askedQ] = [range, q]; // the answer is worded by what was asked
    const query = `${askedRange}\n${askedQ}`;
    if (asked !== query) {
      starts = [undefined];
      n = 1;
    }
    const gen = ++listGen;
    const key = `${query}\n${n}`;
    const again = drawn === key;
    asked = query;
    picker.set(range);
    busy = true;
    if (!again && !quiet) {
      box.setAttribute("aria-busy", "true");
      if (drawn === null) {
        list.body.replaceChildren(...waitRows(LOADING_ROWS, 5, "Loading files…"));
        inBox(list.el);
        foot.show(false);
      } else foot.wait();
    }
    try {
      const page = await ctx.getJSON("files", { since: rangeSince(askedRange), q: askedQ || undefined, after: starts[n - 1], limit: PAGE_ROWS });
      if (gen !== listGen) return undefined;
      // what a cleanup deleted can leave a later page with nothing on it
      if (n > 1 && !page.items.length) {
        starts = [undefined];
        return loadList(1, quiet);
      }
      box.removeAttribute("aria-busy");
      busy = false;
      pageNo = n;
      starts.length = n;
      if (page.next_after) starts[n] = page.next_after;
      const pages = page.next_after ? Math.max(Math.ceil(page.total / PAGE_ROWS), n + 1) : n;
      const count = askedQ ? `${plural(page.total, "file")} ${page.total === 1 ? "matches" : "match"}` : plural(page.total, "file");
      const had = [...made].find(([, m]) => m.link === document.activeElement);
      const inside = had || box.contains(document.activeElement);
      const turned = drawn !== key;
      drawn = key;
      foot.set({ page: n, pages, count });
      const paths = new Set(page.items.map((f) => f.path));
      for (const path of [...made.keys()]) if (!paths.has(path)) made.delete(path);
      if (turned) box.scrollTop = 0;
      if (!page.items.length) {
        drawn = null;
        foot.show(false);
        inBox(emptyBox(askedRange, askedQ));
        if (inside) focusOn(box);
        return undefined;
      }
      foot.show(true);
      reconcile(list.body, page.items.map((f) => rowOf(f, askedRange, askedQ)));
      inBox(list.el);
      if (back !== null && !listView.hidden) focusList(back);
      else if (had && document.activeElement !== had[1].link) focusList(had[0]);
      back = null;
    } catch (e) {
      if (gen !== listGen) return undefined;
      box.removeAttribute("aria-busy");
      busy = false;
      if (quiet && drawn !== null) return undefined;
      // another page of the same list: its rows stay, and the foot says what happened
      if (drawn !== null && drawn.startsWith(`${query}\n`) && n !== pageNo) {
        foot.set({ ...foot.state(), busy: false });
        foot.say(`Could not load page ${n}: ${e.message}`);
        return undefined;
      }
      asked = null;
      drawn = null;
      made.clear();
      foot.show(false);
      inBox(failedBox("the files", e, () => {
        focusOn(box);
        loadList(n).then(() => focusList());
      }));
    }
    return undefined;
  }

  // showQuery puts the range and the search in the address bar, without a history entry for
  // each, and reads the list again from page 1.
  function showQuery() {
    const to = { name: "files", path: "", range, q };
    if (typeof history === "object" && typeof history.replaceState === "function") {
      history.replaceState(history.state, "", buildRoute(to));
    } else if (ctx.onRoute) {
      ctx.onRoute({ path: "", range, q });
    }
    if (asked !== `${range}\n${q}`) loadList();
  }

  // ---- one file's history ----
  const fileView = el("div", "files-view");
  let shownPath = null; // null until the first route is shown
  let readFileAgain = null; // reads the file on screen again
  let fileGen = 0;

  function loadFile(path) {
    const gen = ++fileGen;
    // another file is shown, or the page was left: no answer is wanted and nothing more is asked
    const stale = () => gen !== fileGen || root.isConnected === false;
    const slash = path.lastIndexOf("/");
    const up = buildRoute({ name: "files", path: "", range, q });
    const top = titleRow({ title: path.slice(slash + 1), trail: [{ text: "Files", href: up }] });
    const h1 = top.h1;
    h1.title = path;
    h1.tabIndex = -1;
    const folder = el("span", "files-folder muted", path.slice(0, slash) || "/");
    folder.title = path;
    top.el.append(folder);
    const hist = el("div", "files-box fit");
    hist.tabIndex = -1;
    const columns = [
      { text: "When", cls: "c-at" }, { text: "Session" }, { text: "Turn", cls: "c-turn" }, { text: "Who", cls: "c-who" },
      { text: "Tool", cls: "c-tool" }, { text: "Lines", cls: "r c-lines" }, { text: "Diff", cls: "r c-diff" },
    ];
    const tbl = table({ label: "Changes of this file", cls: "history-table", columns });
    // two messages, so that one never wipes the other
    const moreNote = el("span", "files-status muted");
    moreNote.setAttribute("role", "status");
    const byNote = el("span", "files-status muted");
    byNote.setAttribute("role", "status");
    const retryBy = button("btn sm", "Try again", () => {
      const first = [...waiting.keys()][0];
      focusOn(toggles.get(first) || hist);
      askWho();
    });
    retryBy.hidden = true;
    const notes = el("div", "files-notes");
    notes.append(byNote, retryBy, moreNote);
    let at = 1; // the page of changes on screen
    let after = [undefined]; // after[n-1] is the API's next_after page n starts at
    let paging = false;
    const pages = pagerFoot("Pages of changes", (delta) => !paging && page(at + delta));
    fileView.replaceChildren(top.el, hist, notes, pages.el);
    const toggles = new Map(); // effect id to its row's button

    let shown = false; // rows of this file are on screen
    const waiting = new Map(); // effect id to what fills the row once it is known who made it
    const tell = new Map(); // effect id to what a row does with the answer
    const made = new Map(); // effect id to its rows on screen: { key, rows }
    let asking = false;

    // itemOf is a change's two rows, its line and what opens under it: the ones on screen while
    // the change is the same, so its diff stays open and who made it is not asked for again.
    function itemOf(c) {
      const key = JSON.stringify(c);
      const held = made.get(c.effect_id);
      if (held && held.key === key) return held.rows;
      const rows = changeRows(c);
      made.set(c.effect_id, { key, rows });
      return rows;
    }

    function changeRows(c) {
      const tr = el("tr", "files-change");
      const detail = el("tr", "files-detail");
      detail.hidden = true;
      const holder = el("td");
      holder.colSpan = columns.length;
      const body = el("div", "files-body");
      body.id = `files-change-${c.effect_id}`;
      const facts = el("p", "files-facts muted");
      const load = el("div", "files-load");
      body.append(facts, load);
      holder.append(body);
      detail.append(holder);

      const whenCell = el("th");
      whenCell.scope = "row";
      whenCell.append(timeNode(c.at));
      const session = el("td", "files-session");
      const turn = el("td");
      const who = el("td", "files-who");
      const tool = el("td", "files-tool");
      const lines = el("td", "r files-lines");
      const last = el("td", "r");

      const size = c.size === null || c.size === undefined ? "" : bytes(c.size);
      const kind = [capital(c.change), size].filter(Boolean).join(" · ");
      // the change's kind is said in the lines' place unless it is an ordinary one with counts
      const fillLines = (by) => {
        const parts = [];
        if (c.change !== "modified") parts.push(el("span", c.change === "deleted" ? "bad" : "ok", c.change));
        if (by && by.lines) parts.push(el("span", "ok", `+${num(by.added)}`), el("span", "bad", `−${num(by.removed)}`));
        lines.replaceChildren(...(parts.length ? parts : [el("span", "muted", "—")]));
        lines.title = kind;
      };
      const say = (td, text, title = text) => {
        td.textContent = text;
        td.title = title === "—" ? "" : title;
      };
      const fill = (by) => {
        session.removeAttribute("aria-busy");
        fillLines(by);
        if (!by) {
          say(session, "not recorded", "Who made it is not recorded");
          for (const td of [turn, who, tool]) say(td, "—");
          facts.textContent = kind;
          return;
        }
        const title = shownTitle(by.session && by.session.title) || "untitled session";
        const link = el("a", "", title);
        link.href = sessionHref(by.session.id);
        session.textContent = "";
        session.replaceChildren(link);
        session.title = title;
        say(turn, by.turn ? `turn ${by.turn}` : "—");
        const how = by.label !== "named" ? LABEL_WORDS[by.label] || "" : "";
        if (by.tool) {
          say(who, by.agent ? worded(by.agent.name) : "Main agent");
          say(tool, how ? `${by.tool.name} · ${how}` : by.tool.name);
        } else if (by.label === "outside" || by.label === "harness") {
          say(who, how.charAt(0).toUpperCase() + how.slice(1)); // it starts its cell
          say(tool, "—");
        } else {
          say(who, "—");
          say(tool, how || "no tool call recorded");
        }
        facts.textContent = [kind, how || (by.tool ? "" : "no tool call recorded")].filter(Boolean).join(" · ");
      };

      let loaded = false;
      let asked = 0;
      const open = () => {
        const mine = ++asked;
        loaded = true;
        changeBody(c, path, load, ctx.getJSON, () => mine === asked).then((ok) => {
          if (mine === asked) loaded = ok;
        });
      };
      tell.set(c.effect_id, (by) => {
        fill(by);
        if (!by) return;
        const other = by.credit_id !== c.effect_id || by.has_diff !== c.has_diff;
        c.by = by;
        if (!other || !loaded) return;
        if (detail.hidden) {
          asked++; // an answer still on its way is the other record's
          loaded = false;
        } else open();
      });
      const toggle = button("linkish files-toggle", "Show", () => {
        detail.hidden = !detail.hidden;
        toggle.textContent = detail.hidden ? "Show" : "Hide";
        toggle.setAttribute("aria-expanded", String(!detail.hidden));
        if (!detail.hidden && !loaded) open();
      });
      toggle.title = `The change of ${when(c.at)}`;
      toggle.setAttribute("aria-expanded", "false");
      toggle.setAttribute("aria-controls", body.id);
      toggles.set(c.effect_id, toggle);
      last.append(toggle);

      const bar = barNode();
      session.setAttribute("aria-busy", "true");
      session.append(bar, el("span", "sr-only", "Looking up who made it…"));
      fillLines(null);
      facts.textContent = kind;
      waiting.set(c.effect_id, {
        notLoaded() {
          session.removeAttribute("aria-busy");
          say(session, "who made it: not loaded");
        },
      });
      tr.append(whenCell, session, turn, who, tool, lines, last);
      return [tr, detail];
    }

    async function askWho() {
      if (asking) return; // the loop below takes the new rows too
      asking = true;
      retryBy.hidden = true;
      let empty = 0; // answers in a row that told of no change
      const giveUp = (why) => {
        for (const w of waiting.values()) w.notLoaded();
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
          const row = waiting.get(id);
          if (!row) continue; // its change was deleted meanwhile
          waiting.delete(id);
          if (later.has(id)) {
            waiting.set(id, row); // to the back of the line
            continue;
          }
          tell.get(id)(told.get(id));
        }
        empty = ids.every((id) => later.has(id)) ? empty + 1 : 0;
        if (empty >= BY_TRIES) {
          giveUp("Finding who made some changes takes too long.");
          break;
        }
      }
      asking = false;
    }

    const inHist = (node) => {
      if (hist.children[0] !== node || hist.children.length !== 1) hist.replaceChildren(node);
    };

    // draw shows the changes of page n.
    function draw(h, n) {
      at = n;
      after.length = n;
      if (h.next_after) after[n] = h.next_after;
      shown = true;
      pages.set({ page: n, more: Boolean(h.next_after) });
      pages.show(n > 1 || Boolean(h.next_after));
      moreNote.textContent = "";
      folder.textContent = h.folder;
      const ids = new Set(h.items.map((c) => c.effect_id));
      for (const id of [...made.keys()]) if (!ids.has(id)) for (const m of [made, toggles, waiting, tell]) m.delete(id);
      reconcile(tbl.body, h.items.flatMap(itemOf));
      inHist(tbl.el);
      askWho();
    }

    // none is the end of a file whose last stored change is gone.
    function none() {
      shown = false;
      pages.show(false);
      for (const m of [made, toggles, waiting, tell]) m.clear();
      inHist(stateBox({ title: "No stored change of this file", text: "It may have been deleted by a cleanup.", action: { text: "All files", href: up } }));
    }

    const read = (n) => ctx.getJSON("files/history", { path, after: after[n - 1], limit: PAGE_ROWS });

    async function page(n) {
      paging = true;
      if (!shown) {
        tbl.body.replaceChildren(...waitRows(3, columns.length, "Loading the history…"));
        inHist(tbl.el);
      } else {
        hist.setAttribute("aria-busy", "true");
        pages.wait();
      }
      const turning = shown;
      try {
        const h = await read(n);
        if (stale()) return;
        paging = false;
        hist.removeAttribute("aria-busy");
        draw(h, n);
        if (turning) hist.scrollTop = 0;
      } catch (e) {
        if (stale()) return;
        paging = false;
        hist.removeAttribute("aria-busy");
        if (turning) {
          pages.set(pages.state());
          moreNote.textContent = `Could not load page ${n}: ${e.message}`;
        } else if (e.status === 404) none();
        else {
          inHist(failedBox("the history", e, () => {
            focusOn(hist);
            page(n).then(() => focusOn(shown ? [...toggles.values()][0] : hist));
          }));
        }
      }
    }

    readFileAgain = async () => {
      if (paging) return;
      paging = true; // the pager waits, so the two answers cannot cross
      let n = at;
      let h = null;
      let failed = false;
      try {
        h = await read(n);
        if (n > 1 && !h.items.length) h = await read((n = 1));
      } catch (e) {
        failed = e.status !== 404; // what is shown stays; its own buttons ask again
      }
      if (stale()) return;
      paging = false;
      if (failed) return;
      const inside = fileView.contains(document.activeElement);
      if (h) draw(h, n);
      else none();
      if (inside && !fileView.contains(document.activeElement)) focusOn(h1);
    };
    page(1);
    return h1;
  }

  root.append(listView, fileView);

  // apply shows what the route names, keeping the list and its place while a file is read.
  function apply(r) {
    range = RANGES.includes(r.range) ? r.range : "30d";
    q = r.q || "";
    // a search still settling is dropped, and the box shows what the address says
    search.cancel();
    input.value = q;
    picker.set(range);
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
    if (!shownPath) return busy ? Promise.resolve() : loadList(pageNo, true);
    asked = null; // the list behind the file is as old: Back reads it again
    return readFileAgain();
  }

  return { el: root, apply, refresh };
}
