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

// fixedWidths sums the sessions table's fixed columns (every th but Session) in px, as
// style.css sets them below 1,600 px, or with the min-width: 1600px overrides applied.
function fixedWidths(src, wide = false) {
  const cols = ["status", "time", "work", "changes", "dur", "tokens"];
  const w = {};
  const apply = (block) => {
    for (const m of block.matchAll(/([^{}]+)\{([^}]*)\}/g)) {
      const width = m[2].match(/(?:^|[;\s])width:\s*(\d+)px/);
      if (!width) continue;
      for (const sel of m[1].split(",")) {
        const c = sel.trim().match(/^\.sessions-page > \.sp-list th\.(\w+)$/);
        if (c) w[c[1]] = Number(width[1]);
      }
    }
  };
  const media = src.match(/@media \(min-width: 1600px\) \{\n((?:\.sessions-page[^\n]*\n)+)\}/);
  apply(src.replace(/@media[^{]*\{[\s\S]*?\n\}\n/g, ""));
  if (wide) {
    assert.ok(media, "the 1,600 px widths are found");
    apply(media[1]);
  }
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
  assert.equal(rule(".sesstabs > .tabs").position, "sticky");
  assert.ok(!/\.story::after/.test(css), "no empty space under the last turn");
});

// Narrower windows give the contents less room; below 760 px they go and the story is alone.
test("narrowWindowFallsBackToOnePage", () => {
  const mid = css.match(/@media \(max-width: 1080px\) \{([\s\S]*?)\n\}/);
  assert.ok(mid, "style.css has a 1080px media block");
  assert.match(mid[1], /\.cols \{ grid-template-columns: 15rem minmax\(0, 1fr\);/);
  const narrow = css.match(/@media \(max-width: 760px\) \{([\s\S]*?)\n\}/);
  assert.ok(narrow, "style.css has a 760px media block");
  assert.match(narrow[1], /grid-template-areas: "story"/);
  assert.match(narrow[1], /\.toc \{ display: none; \}/);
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
  assert.equal(scrim.top, "var(--head-h)", "the header is never covered");
  assert.equal(scrim["z-index"], "-1");
  assert.equal(rule(".call-scrim, .call-scrim:hover").background, "var(--scrim)", "it dims the page, on hover too");
  const inModal = rule("dialog:modal .call-scrim, dialog:modal .call-scrim:hover");
  assert.equal(inModal.background, "transparent", "a browser modal's backdrop dims instead");
  assert.equal(inModal.top, "0");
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
  assert.equal(panel.margin, "calc(var(--head-h) + 8px) 8px 8px auto", "docked on the right, under the header");
  assert.equal(panel.height, "calc(100vh - var(--head-h) - 16px)", "the full height below the header");
  assert.equal(panel.position, "fixed", "placed by itself: it is not in the top layer");
  assert.ok(Number(panel["z-index"]) < 20, "under the header's layer");
  assert.equal(rule(".mb").overflow, "auto", "the body is the one scroll");
});

// spec 017 AC12: the full exchange page's two header tables line up: the Name column has one
// width in both, so Value starts at the same place (seen in the slice 3 check).
test("exchangeHeaderTablesLineUp", () => {
  assert.equal(rule(".exchange-page .sp-list th.hname").width, "18rem");
});

// spec 017 AC1, research D49, spec 020 D17: at 1,440 px the sessions list's Session column
// keeps at least 20rem and nothing is cut — it has that minimum, and Work, Changes and
// Tokens wrap onto two lines at their dots to make the room (Tools and Time stay on one
// line; the Tokens cell's cost stays a line of its own). Checked in the browser at 1,440
// and 2,560.
test("sessionColumnKeepsItsMinimumAt1440", () => {
  // fixed layout (spec 043 D16): Session has no width of its own and gets what the fixed
  // columns leave of the table's 72rem floor; read from style.css at each breakpoint
  assert.equal(rule(".sp-list table")["min-width"], "72rem");
  const floor = 72 * 16;
  const narrowSum = fixedWidths(css);
  const wideSum = fixedWidths(css, true);
  assert.ok(floor - narrowSum >= 20 * 16, `Session keeps 20rem below 1,600 px (has ${floor - narrowSum}px)`);
  // from 1,600 px the table is as wide as the viewport less main#app's side padding and the
  // stable scrollbar strips (17 px each side), never below its 72rem floor
  const pad = Number(css.match(/main#app \{ padding: \d+px (\d+)px/)[1]);
  const wideTable = Math.max(floor, 1600 - 2 * pad - 2 * 17);
  assert.ok(wideTable - wideSum >= 20 * 16, `Session keeps 20rem at 1,600 px (has ${wideTable - wideSum}px)`);
  // below the page's 1,600 px width (1,440 included) the automatic-layout tables wrap theirs too
  const narrow = css.match(/@media \(max-width: 1599px\) \{\n(\.sp-list td\.work, \.sp-list td\.changes, \.sp-list td\.tokens \{[^}]*\}\n\.sessions-page[^}]*\})/);
  assert.ok(narrow, "Work, Changes and Tokens wrap below 1,600 px");
  assert.match(narrow[1], /white-space: normal/);
  // the automatic layout's 12.5rem floor stays for the other .sp-list tables (ungrouped exchanges); the sessions table's fixed columns set its widths
  assert.match(narrow[1], /\.sp-list td\.work, \.sp-list td\.changes, \.sp-list td\.tokens \{[^}]*min-width: 12\.5rem/);
  assert.match(narrow[1], /\.sessions-page > \.sp-list td\.work, \.sessions-page > \.sp-list td\.changes, \.sessions-page > \.sp-list td\.tokens \{[^}]*min-width: 0/);
  assert.equal(rule(".sp-list td.tokens .cost")["display"], "block", "the cost is a line of its own");
  assert.equal(rule(".sp-list td.tokens .cost")["white-space"], "nowrap", "and never breaks inside");
});

// spec 068: a fixed column does not grow with its text, so in every column with a fixed width
// the text wraps inside it, at every width of the window; it used to run into the next column
// from 1,600 px up ("25 failed" into "790 commands").
test("noTextLeavesAFixedColumnAtAnyWidth", () => {
  fixedWidths(css); // these five columns, and the glyph's, have a fixed width
  const sel = ["time", "work", "changes", "dur", "tokens"].map((c) => `.sessions-page > .sp-list td.${c}`);
  const cells = rule(sel.join(", "));
  assert.equal(cells["white-space"], "normal");
  assert.equal(cells["overflow-wrap"], "anywhere", "a word wider than its column breaks");
  const later = css.slice(css.indexOf(`${sel.join(", ")} {`) + 1);
  for (const m of later.matchAll(/\n([^\n{}]*\.sessions-page > \.sp-list td\.[^{}]*)\{([^}]*)\}/g)) assert.doesNotMatch(m[2], /nowrap/, `${m[1]} does not undo it`);
  // a part between two dots stays together, and wraps inside itself only when it is alone wider
  // than the column; an empty one (no failures) takes no line
  const seg = rule(".sp-list td .seg");
  assert.equal(seg.display, "inline-block");
  assert.equal(seg["max-width"], "100%");
  assert.equal(seg["white-space"], undefined);
  assert.equal(rule(".sp-list td .seg:empty").display, "none");
});

// spec 068: on a phone the turn's times have a line of their own; beside the turn's number they
// were cut off by the card's edge.
test("aTurnsTimesAreNotCutOffOnAPhone", () => {
  assert.equal(rule(".th .dur span")["white-space"], undefined, "the times wrap");
  const phone = css.match(/@media \(max-width: 760px\) \{\n  main#app[\s\S]*?\n\}/)[0];
  assert.match(phone, /\n  \.th \{ grid-template-columns: minmax\(0, 1fr\); \}/);
  assert.match(phone, /\n  \.th \.dur \{ grid-column: 1; grid-row: auto;/);
  assert.match(phone, /\n  \.sesstabs > \.tabs \{ flex-wrap: wrap; \}/, "the tabs never widen the page");
});

// spec 046 U2 (research D13): Tokens holds four figures, so it wraps at the dots at every
// width, not only below 1,600 px.
test("tokensWrapAtTheDotsAtEveryWidth", () => {
  const outsideMedia = css.replace(/@media[^{]*\{[\s\S]*?\n\}\n/g, "");
  const m = outsideMedia.match(/(^|\n)\.sp-list td\.tokens \{([^}]*)\}/);
  assert.ok(m, "a rule outside any @media block styles .sp-list td.tokens");
  assert.match(m[2], /(^|;)\s*white-space:\s*normal\s*(;|$)/, "Tokens wraps outside any media query");
  assert.equal(rule(".sp-list td .seg").display, "inline-block", "each figure stays together");
});

// spec 027 C4 (Karthik, 2026-11-21): nothing shifts sideways when a scrollbar comes or goes:
// the page and every box that scrolls on its own keep room for their scrollbar.
test("scrollbarsNeverShiftTheLayout", () => {
  assert.equal(rule("html")["scrollbar-gutter"], "stable both-edges", "the page, with a matching strip on the left");
  assert.equal(rule(".scroll")["scrollbar-gutter"], "stable", "the turn list");
  assert.equal(rule(".mb")["scrollbar-gutter"], "stable", "a dialog's body");
  assert.equal(rule(".cols")["grid-template-columns"], "20rem minmax(0, 1fr)", "the turn list is 20rem wide");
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

// spec 066 AC11: the cards fill the width evenly at every width, by fixed steps. auto-fit with
// the full-width line in the same grid kept columns open that had no card.
test("theSevenCardsFillTheirRowsEvenly", () => {
  assert.doesNotMatch(css, /\.today \{[^}]*auto-fi/);
  const steps = [...css.matchAll(/(?:@media \(max-width: (\d+)px\) \{\n)?\.sessions-page \.sp-head \.today \{[^}]*grid-template-columns: repeat\((\d+), 1fr\)/g)].map((m) => [Number(m[1] || 0), Number(m[2])]);
  assert.deepEqual(steps, [[0, 7], [1279, 12], [640, 2]]);
  // four and three share the twelve columns: 4 x 3 and 3 x 4, no hole at the end
  assert.equal(rule(".sessions-page .today .stat")["grid-column"], "span 3");
  assert.equal(rule(".sessions-page .today .stat:nth-child(n+5)")["grid-column"], "span 4");
  assert.equal(rule(".sessions-page .today .stat:last-child")["grid-column"], "1 / -1", "two in a row: the seventh takes the last row");
  assert.equal(rule(".sp-head .today .stat b")["white-space"], "nowrap", "a value never breaks");
  assert.equal((css.match(/\.today \.stat \{[^}]*padding: 10px 14px/g) || []).length, 1, "one padding for every card");
});

// spec 066 AC12: the space between the cards and the filter row, and between it and the table,
// is the same with and without the "not captured" line, which stands inside the first one
test("theSpaceAroundTheFilterRowIsEven", () => {
  const px = (v) => v.split(" ").map((x) => Number.parseInt(x, 10));
  const gap = px(rule(".sessions-page, .page").gap)[0];
  const [above, side] = px(rule(".sessions-page > .filter-bar").margin);
  assert.equal(side, 0);
  const space = gap + above;
  const line = rule(".sp-head .uncaptured");
  const headGap = px(rule(".sessions-page .sp-head").gap)[0];
  const [top, , bottom] = px(line.margin);
  assert.equal(px(line.height)[0], space, "the line is as high as the space");
  assert.equal(headGap + top + px(line.height)[0] + bottom, 0, "and adds nothing to it");
  assert.equal(rule(".sel-bar .sel-msg").position, "absolute", "the 'at most' note stands in the space below, so the bar fits on the filter row");
});

// spec 027 C6a: a whole session row opens the session. The title stays the row's one real
// link and stretches over the row, rather than a click handler on the row.
test("wholeSessionRowOpensTheSession", () => {
  assert.equal(rule(".sp-list tbody tr:has(a.stitle)").position, "relative");
  const cover = rule(".sp-list a.stitle::after");
  assert.equal(cover.position, "absolute");
  assert.equal(cover.inset, "0");
  assert.equal(cover.content, '""');
});

// the turn list pins exactly where it starts: its sticky offset under the header equals the
// page's top padding, so it does not slide a few pixels when scrolling begins (027 C7a)
test("turnListPinsWhereItStarts", () => {
  const pad = (decl) => decl.trim().split(/\s+/)[0];
  assert.equal(rule(".toc").top, `calc(var(--head-h) + ${pad(rule(".cols").padding)})`);
  const mid = css.match(/@media \(max-width: 1080px\) \{([\s\S]*?)\n\}/)[1];
  const midPad = mid.match(/\.cols \{[^}]*padding: ([^;]+);/)[1];
  assert.match(mid, new RegExp(`\\.toc \\{ top: calc\\(var\\(--head-h\\) \\+ ${pad(midPad)}\\);`));
});

// spec 043 review P2: the ungrouped exchanges table (an automatic-layout .sp-list) keeps main's
// rules, so a long title is cut with an ellipsis instead of widening the card; only the sessions
// table, whose fixed columns set the widths, turns them off.
test("ungroupedTableKeepsItsAutomaticLayoutTitleAndTokenRules", () => {
  const title = rule(".sp-list th.title, .sp-list td.title");
  assert.equal(title.width, "100%");
  assert.equal(title["max-width"], "0");
  assert.equal(title["min-width"], "20rem");
  const narrow = css.match(/@media \(max-width: 1599px\) \{\n([\s\S]*?)\n\}\n/)[1];
  assert.match(narrow, /^\.sp-list td\.work, \.sp-list td\.changes, \.sp-list td\.tokens \{[^}]*min-width: 12\.5rem/m);
  // the sessions table is the one exception, and its override comes after (same or higher specificity wins)
  const sess = rule(".sessions-page > .sp-list th.title, .sessions-page > .sp-list td.title");
  assert.deepEqual([sess.width, sess["max-width"], sess["min-width"]], ["auto", "none", "0"]);
  assert.ok(css.indexOf(".sessions-page > .sp-list th.title,") > css.indexOf(".sp-list th.title, .sp-list td.title {"), "the override follows the base rule");
  assert.equal(rule(".sessions-page > .sp-list table")["table-layout"], "fixed");
  assert.match(narrow, /^\.sessions-page > \.sp-list td\.work, [^{]*\{[^}]*min-width: 0/m);
});
