import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { StubElement, installDom } from "./dom-stub.js";

const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8");

// rule returns the declarations of the first rule whose selector is exactly sel.
function rule(sel) {
  const re = new RegExp(`(^|\\n)${sel.replace(/[.#[\]()*+?^$|\\]/g, "\\$&")}\\s*\\{([^}]*)\\}`);
  const m = css.match(re);
  assert.ok(m, `style.css has a rule for ${sel}`);
  const out = {};
  for (const d of m[2].split(";")) {
    const i = d.indexOf(":");
    if (i > 0) out[d.slice(0, i).trim()] = d.slice(i + 1).trim();
  }
  return out;
}

// fixedWidths sums the sessions table's fixed columns (every th but Session) in px.
function fixedWidths(src) {
  const cols = ["status", "time", "work", "changes", "dur", "tokens"];
  const w = {};
  const apply = (block) => {
    for (const m of block.matchAll(/([^{}]+)\{([^}]*)\}/g)) {
      const width = m[2].match(/(?:^|[;\s])width:\s*(\d+)px/);
      if (!width) continue;
      for (const sel of m[1].split(",")) {
        const c = sel.trim().match(/^\.sl-screen > \.sp-list th\.(\w+)$/);
        if (c) w[c[1]] = Number(width[1]);
      }
    }
  };
  apply(src.replace(/@media[^{]*\{[\s\S]*?\n\}\n/g, ""));
  for (const c of cols) assert.ok(w[c] > 0, `a fixed width for th.${c}`);
  return cols.reduce((a, c) => a + w[c], 0);
}

// The session page is one page that scrolls (spec 027 C4, replacing spec 016 AC3's three
// scrolling columns with Karthik's OK, 2026-11-21): the turns as contents on the left stay
// in view, the main column holds the overview and the tabs, the story first; the tab bar
// stays under the header. Nothing in the story scrolls on its own, and the story ends at its
// last turn, with no empty space after it (Karthik, 2026-11-13).
test("sessionPageIsOneScrollWithContentsInView", () => {
  assert.doesNotMatch(css, /body\[data-page="session"\] \{[^}]*(height: 100vh|overflow: hidden)/, "the window scrolls, not columns");
  const cols = rule(".cols");
  assert.equal(cols.display, "grid");
  assert.equal(cols["grid-template-areas"], '"toc story"');
  assert.equal(cols.height, undefined, "the page grows with its story");
  // the turn list stays in view while the story scrolls (any turn one click away); 027 C7a:
  // it scrolls on its own only when taller than the window, and keeps no empty strip
  const toc = rule(".toc");
  assert.equal(toc.position, "sticky");
  assert.equal(toc["align-self"], "start");
  const list = rule(".toc .scroll");
  assert.equal(list.overflow, "auto", "a scrollbar only when there is more to see");
  assert.equal(list["scrollbar-gutter"], "auto", "no strip kept for a scrollbar it does not have");
  const story = rule(".story");
  assert.equal(story.overflow, undefined, "the story does not scroll inside a box");
  assert.equal(story["max-height"], undefined);
  assert.equal(rule(".sesstabs > .tabs-row").position, "sticky");
  assert.ok(!/\.story::after/.test(css), "no empty space under the last turn");
});

// A cut folder keeps room for a letter and its "…", the slash is never cut, and a name longer
// than its cell leaves room for both.
test("aCutFolderNeverShowsALooseLetter", () => {
  const dir = rule(".path .dir");
  assert.deepEqual([dir.flex, dir["min-width"], dir["text-overflow"]], ["0 1 auto", "1.5em", "ellipsis"]);
  assert.equal(rule(".path .dir.whole").flex, "none");
  assert.equal(rule(".path .sep").flex, "none");
  assert.equal(rule(".path .sep + .name")["max-width"], "calc(100% - 2em)");
});

// Under 1280 px the session's tables give the file's name the room: at 960 px, beside the turns,
// the other four columns leave it at least 11rem of the 36.
test("aSessionsTablesGiveTheNameTheRoomInANarrowWindow", () => {
  const narrow = media("max-width: 1279px");
  const width = (c) => Number(narrow.match(new RegExp(`\\.t\\.list \\.${c} \\{ width: ([\\d.]+)rem; \\}`))[1]);
  assert.ok(36 - ["c-what", "c-num", "c-turn", "c-act"].reduce((sum, c) => sum + width(c), 0) >= 11);
});

// The count under a list stands beside Next on every page, not at the far right on some.
test("theCountUnderAListStandsBesideNext", () => {
  assert.equal(rule(".pager .pg-count")["margin-left"], undefined);
  assert.doesNotMatch(css, /pg-count \{[^}]*margin-left: auto/);
});

// media is every block of rules for one width query, joined.
const media = (query) => [...css.matchAll(new RegExp(`@media \\(${query}\\) \\{\\n([\\s\\S]*?)\\n\\}`, "g"))].map((m) => m[1]).join("\n");

// Narrower windows give the contents less room; on a phone they go and the story is alone.
test("narrowWindowFallsBackToOnePage", () => {
  assert.match(media("max-width: 959px"), /\.cols \{ grid-template-columns: 15\.5rem minmax\(0, 1fr\);/);
  assert.match(media("max-width: 959px"), /\.tabs-row > \.tabs \{ flex-wrap: wrap;/, "seven tabs beside the turn list take a second row before the page scrolls sideways");
  const narrow = media("max-width: 639px");
  assert.match(narrow, /grid-template-areas: "story"/);
  assert.match(narrow, /\.toc \{ display: none; \}/);
});

// The header can wrap to two lines, so the shell measures it and publishes its height,
// which places the sticky rail below it. The key bar is gone (027 C7a), so no space is
// reserved for one.
test("shellPublishesHeaderHeightAndReservesNoKeyBarRoom", async () => {
  installDom();
  const watched = new Map();
  globalThis.ResizeObserver = class {
    constructor(fn) {
      this.fn = fn;
    }
    observe(e) {
      watched.set(e, this.fn);
    }
  };
  Object.assign(document, {
    createDocumentFragment: () => new StubElement("fragment"),
    createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
  });
  try {
    const { mountShell } = await import("../web/shell.js");
    const head = Object.assign(new StubElement("header"), { offsetHeight: 41 });
    const props = {};
    const root = new StubElement("html");
    root.style = { setProperty: (k, v) => (props[k] = v) };
    mountShell({ head, storage: null, root, theme: "dark" });
    assert.ok(watched.has(head), "the shell watches the header");
    assert.equal(watched.size, 1, "and nothing else");
    for (const fn of new Set(watched.values())) fn([]);
    assert.equal(props["--head-h"], "41px");
    assert.equal(props["--keybar-h"], undefined, "no key bar height is published");
    head.offsetHeight = 70; // the header wrapped to two lines
    watched.get(head)([]);
    assert.equal(props["--head-h"], "70px");
    assert.doesNotMatch(css, /keybar/, "no CSS is left for the key bar");
  } finally {
    delete globalThis.ResizeObserver;
  }
});

// The call dialog's scrim is a button inside the dialog at z-index -1, under its content. The
// 013 drawer's scrim, painted the same way, dimmed the drawer itself and turned opaque under
// the global button:hover rule (Karthik, 2026-11-14). The dialog's ::backdrop does the
// dimming, so its scrim paints nothing, hovered or not, and the dialog's card stays bright.
// changed by 027 C7a with Karthik's OK: the call panel is not a browser modal (the header
// stays usable), so its scrim does the dimming, from below the header down; in the browser
// modals (settings, shortcuts) the ::backdrop dims and the scrim stays clear.
test("callScrimDimsOnlyThePageBehind", () => {
  const scrim = rule(".call-scrim");
  assert.equal(scrim.all, "unset");
  assert.equal(scrim.position, "fixed");
  assert.equal(scrim.inset, "0");
  assert.equal(scrim["z-index"], "-1");
  assert.equal(rule(".call-scrim, .call-scrim:hover").background, "transparent", "a browser modal's backdrop dims, not its scrim");
  const panel = rule("dialog.call-details > .call-scrim, dialog.call-details > .call-scrim:hover");
  assert.equal(panel.background, "var(--scrim)", "the call panel's dims the page, on hover too");
  assert.equal(panel.top, "var(--head-h)", "the header is never covered");
  assert.equal(rule("dialog.details::backdrop").background, "var(--scrim)", "the backdrop dims behind a modal");
});

// A dialog's title block is class "tx", as is a turn's prompt and answer box (017 AC13): the
// box's border and padding must not reach the dialog head (seen in the 017 slice 2 check).
test("dialogTitleBlockIsNotATextBox", () => {
  const head = rule(".mh .tx");
  assert.equal(head.border, "0");
  assert.equal(head.padding, "0");
});

// The call dialog's reply is folded until "Show all"; shown all, the Raw view's <pre> drops
// the generic pre cap too, so the whole reply shows (research D41, seen in the 017 slice 2
// check). Spec 027 C3 (Karthik, 2026-11-21): the panel is one scroll, so neither the folded
// reply nor a message box scrolls on its own, and the panel is docked full height on the right.
test("callPanelFoldsWithoutInnerScrolls", () => {
  const capped = rule(".call-reply.is-capped .tx-b");
  assert.equal(capped["max-height"], "12rem");
  assert.equal(capped.overflow, "hidden", "folded, not a box that scrolls");
  assert.equal(rule(".call-reply:not(.is-capped) .tx-b pre")["max-height"], "none", "Raw shows all too");
  const msg = rule(".call-messages .msg");
  assert.equal(msg["max-height"], undefined, "a message is not capped into a scroll box");
  assert.equal(msg.overflow, undefined);
  const panel = rule("dialog.call-details");
  // docked on the right under the header, which stays visible and undimmed (027 C7a)
  assert.equal(panel.margin, "calc(var(--head-h) + var(--s2)) var(--s2) var(--s2) auto", "docked on the right, under the header");
  assert.equal(panel.height, "calc(100vh - var(--head-h) - var(--s4))", "the full height below the header");
  assert.equal(panel.position, "fixed", "placed by itself: it is not in the top layer");
  assert.ok(Number(panel["z-index"]) < 20, "under the header's layer");
  assert.equal(rule(".mb").overflow, "auto", "the body is the one scroll");
});

// spec 017 AC12: the full exchange page's two header tables line up: the Name column has one
// width in both, so Value starts at the same place (seen in the slice 3 check).
test("exchangeHeaderTablesLineUp", () => {
  assert.equal(rule(".xp-folds .t th.hname").width, "16rem");
});

// ownWidths are the sessions table's set column widths (every column but Session), as a window
// below the given width has them.
function ownWidths(below) {
  const out = {};
  const take = (src) => {
    for (const m of src.matchAll(/(?:^|\n)\.sl-table th\.(\w+) \{ width: (\d+)px; \}/g)) out[m[1]] = Number(m[2]);
  };
  take(css.replace(/@media[^{]*\{[\s\S]*?\n\}\n/g, ""));
  if (below <= 1279) take(media("max-width: 1279px"));
  if (below >= 1400) take(media("min-width: 1400px"));
  return out;
}

// spec 017 AC1, 073 AC2: the Session column has no width of its own and takes what the set
// columns leave, which is never a sliver: 20rem at 1280px, 11rem at 960px and 900px. From 1400px
// the two tables and the gap take 24.5rem beside the list (074), and it keeps 14rem.
test("sessionColumnKeepsItsMinimumAtEveryWidth", () => {
  const left = (width) => {
    const w = ownWidths(width);
    const hidden = width <= 959 ? ["did", "dur"] : [];
    return width - 48 - (width >= 1400 ? 376 : 0) - Object.entries(w).filter(([k]) => !hidden.includes(k)).reduce((a, [, v]) => a + v, 0);
  };
  for (const c of ["sel", "look", "did", "cost", "dur", "last"]) assert.ok(ownWidths(1440)[c] > 0, `a set width for th.${c}`);
  assert.ok(left(1280) >= 20 * 16, `${left(1280)}px at 1280`);
  assert.ok(left(1400) >= 14 * 16, `${left(1400)}px at 1400`);
  assert.ok(left(1512) >= 20 * 16, `${left(1512)}px at 1512`);
  assert.ok(left(960) >= 11 * 16, `${left(960)}px at 960`);
  assert.ok(left(900) >= 11 * 16, `${left(900)}px at 900`);
  assert.match(media("max-width: 959px"), /\.sl-table \.hide-m \{ display: none; \}/);
});

// spec 068: a fixed column does not grow with its text, so no cell lets its text out: the
// shared table cuts it, each line of a two-line cell is cut too, and the chips wrap.
test("noTextLeavesAFixedColumnAtAnyWidth", () => {
  const cells = rule(".t th, .t td");
  assert.equal(cells.overflow, "hidden");
  assert.equal(cells["text-overflow"], "ellipsis");
  for (const sel of [".l1, .l2", ".swork", ".srest", ".swhere, .smodel"]) assert.equal(rule(sel).overflow, "hidden", sel);
  assert.equal(rule(".sl-table td.look")["white-space"], "normal");
  assert.doesNotMatch(css, /\.sl-table td[^{,]*\{[^}]*overflow: visible/);
});

// spec 068: a turn's times are never cut off by the card's edge on a phone: the header wraps,
// so the duration takes a line of its own when there is no room beside the number.
test("aTurnsTimesAreNotCutOffOnAPhone", () => {
  assert.equal(rule(".th")["flex-wrap"], "wrap");
  assert.equal(rule(".th .dur")["white-space"], undefined);
  const phone = media("max-width: 639px");
  assert.match(phone, /\n  \.sesstabs > \.tabs-row \{ flex-wrap: wrap; \}/, "the tabs never widen the page");
  assert.match(phone, /\n  \.tabs-row > \.tabs \{ flex-wrap: wrap;/);
});

// spec 046 U2, 073: the calls' table holds the tokens in and out in one cell: its column is wide
// enough for both on one line, and the exact counts are on its hover.
test("tokensFitTheirColumn", () => {
  assert.equal(rule(".loose-page th.tokens").width, "11rem");
  assert.ok("999.9k in · 999.9k out".length * 7 <= 11 * 16 - 24 + 8, "the longest pair of figures, at 7px a character");
});

// spec 027 C4 (Karthik, 2026-11-21): nothing shifts sideways when a scrollbar comes or goes:
// the page and every box that scrolls on its own keep room for their scrollbar.
test("scrollbarsNeverShiftTheLayout", () => {
  assert.equal(rule("html")["scrollbar-gutter"], "stable both-edges", "the page, with a matching strip on the left");
  assert.equal(rule(".scroll")["scrollbar-gutter"], "stable", "the turn list");
  assert.equal(rule(".mb")["scrollbar-gutter"], "stable", "a dialog's body");
  assert.equal(rule(".cols")["grid-template-columns"], "18.75rem minmax(0, 1fr)", "the turn list is 300px wide");
});

// spec 027 C6a: a click outside an open dialog lands on its scrim, a fixed child that must
// cover the window. backdrop-filter (and filter, transform) on a dialog would make the dialog
// the box that scrim is placed in, so the click outside would hit nothing; and while a modal
// is open the page behind it does not scroll.
test("dialogsCloseOnAClickOutsideAndHoldThePage", () => {
  const dialogRules = [...css.matchAll(/([^{}]+)\{([^}]*)\}/g)].filter((m) => /\bdialog\b/.test(m[1]) && !/::backdrop/.test(m[1]));
  assert.ok(dialogRules.length >= 3, "the dialog rules are found");
  for (const [, sel, body] of dialogRules) assert.doesNotMatch(body, /(^|[;\s])(-webkit-)?(backdrop-filter|filter|transform)\s*:/, `${sel.trim()} would trap the scrim`);
  assert.equal(rule("html:has(dialog:modal), html:has(dialog.call-details[open])").overflow, "hidden", "the call panel holds the page too");
});

// spec 066 AC11, 073: the totals are one strip: a value never breaks, a narrow window wraps the
// facts and drops the chart.
test("theTotalsStripWrapsAndNoValueBreaks", () => {
  assert.equal(rule(".strip .fact")["white-space"], "nowrap");
  const narrow = media("max-width: 959px");
  assert.match(narrow, /\.strip \{ flex-wrap: wrap; \}/);
  assert.match(narrow, /\.strip \.fact\.hide-m \{ display: none; \}/);
});

// spec 066 AC12: the space around the filter row is the page's one gap, with and without the
// "not captured" line, which stands beside the heading.
test("theSpaceAroundTheFilterRowIsEven", () => {
  assert.equal(rule(".page, .sessions-page").gap, "var(--s3)");
  assert.equal(rule(".sl-filters").margin, undefined);
  assert.equal(rule(".sel-bar .sel-msg").position, "absolute", "the 'at most' note stands in the space below, so the bar fits on the filter row");
});

// spec 027 C6a: a whole session row opens the session: the title link's ::after covers the row,
// and what has a hover of its own is a link above the cover.
test("wholeSessionRowOpensTheSession", () => {
  assert.equal(rule(".sl-table tbody tr").position, "relative");
  assert.equal(rule(".sl-table a.stitle::after").position, "absolute");
  assert.equal(rule(".sl-table a.stitle::after").inset, "0");
  assert.equal(rule(".sl-table a.cover, .sl-table .check")["z-index"], "1");
  assert.match(rule(".sl-table tbody tr:has(a.stitle:focus-visible)").outline, /2px solid var\(--key\)/);
});

// the turn list and the tab row beside it pin on the same line, under the header, so neither
// slides past the other when scrolling begins (027 C7a, 073)
test("turnListPinsWhereItStarts", () => {
  assert.equal(rule(".toc").top, "var(--head-h)");
  assert.equal(rule(".sesstabs > .tabs-row").top, "var(--head-h)");
});

// spec 043 review P2, 073: the calls' table is the shared one: its columns are fixed and the
// call's own takes what they leave, so a long title is cut instead of widening the card.
test("theCallsTableKeepsItsColumnsAndCutsALongTitle", () => {
  assert.equal(rule(".t")["table-layout"], "fixed");
  assert.equal(rule(".t th, .t td")["text-overflow"], "ellipsis");
  for (const c of ["at", "model", "client", "status", "tokens"]) assert.ok(rule(`.loose-page th.${c}`).width, `a set width for th.${c}`);
  assert.doesNotMatch(css, /\.loose-page th\.title \{/, "the prompt's column has none");
});
