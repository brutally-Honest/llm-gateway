import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { StubElement, all, byTag, installDom, textOf, withClass } from "./dom-stub.js";

// Spec 027 C7a: a batch of small declutter items in the shell, the session page, the call
// panel, the full exchange page and the ungrouped list. Each test pins one item's new
// behaviour.

installDom();
Object.assign(document, {
  createDocumentFragment: () => new StubElement("fragment"),
  createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
});
const { mountShell } = await import("../web/shell.js");
const { handleKey } = await import("../web/keys.js");
const { createSessionPage } = await import("../web/session-page.js");
const { createCallDialog } = await import("../web/call-dialog.js");
const { createExchangePage } = await import("../web/exchange-detail.js");
const { createUngroupedPage } = await import("../web/ungrouped-list.js");

const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8");
const html = readFileSync(new URL("../web/index.html", import.meta.url), "utf8");
const tick = () => new Promise((r) => setTimeout(r, 0));

function shell() {
  const head = new StubElement("header");
  const m = mountShell({ head, storage: null, root: new StubElement("html"), theme: "dark", look: "lean" });
  return { head, m };
}
const find = (root, pred) => all(root).find(pred);

// item 1: the brand is a logo-only home link
test("brandIsALogoOnlyHomeLink", () => {
  const { head } = shell();
  const brand = find(head, (e) => e.className === "brand");
  assert.equal(brand.tagName, "a");
  assert.equal(brand.href, "#/");
  assert.equal(brand.attrs["aria-label"], "LLM Gateway — home");
  assert.equal(brand.title, "Sessions");
  assert.equal(textOf(brand).trim(), "", "no visible text");
  assert.ok(!byTag(head, "h1").length, "no Gateway heading");
  assert.match(css, /\na\.brand \{[^}]*background: var\(--logo-grad\); border-radius: var\(--radius\)/, "the theme's logo colour and corners");
  assert.match(css, /:root\[data-style="stark"\] \{ --radius: 0;/);
});

// item 3, 073: the way back stands in front of a deeper page's own heading
test("aPagesTitleRowStartsWithTheWayBackAndATopPagesDoesNot", async () => {
  const { crumbs, titleRow } = await import("../web/parts.js");
  const { breadcrumb } = await import("../web/route.js");
  assert.equal(crumbs(breadcrumb({ name: "sessions" })), null);
  assert.equal(textOf(crumbs(breadcrumb({ name: "session", id: "s" }))).replace(/\s+/g, " ").trim(), "Sessions /");
  const row = titleRow({ title: "Fix it", trail: breadcrumb({ name: "session", id: "s" }) });
  assert.equal(textOf(row.el).replace(/\s+/g, " ").trim(), "Sessions / Fix it");
  assert.equal(byTag(row.el, "h1").length, 1);
  row.setTrail([]);
  assert.equal(textOf(row.el).trim(), "Fix it");
});

// item 2: the live dot
test("theLiveStateIsADotAndItsWord", () => {
  const { head, m } = shell();
  const live = find(head, (e) => e.className === "live");
  const dot = find(live, (e) => e.className.startsWith("live-dot"));
  const word = find(live, (e) => e.className === "live-word");
  assert.equal(live.hidden, true, "nothing known yet, nothing shown");
  m.setLive("Live", "It updates by itself.", "ok");
  assert.equal(live.hidden, false);
  assert.equal(dot.className, "live-dot live-ok");
  assert.equal(word.textContent, "Live", "the word is on screen, not only in a tooltip (073 AC20)");
  assert.equal(word.attrs.role, "status", "a change of it is read out");
  assert.equal(dot.attrs["aria-hidden"], "true", "the word speaks for the dot");
  assert.equal(live.title, "It updates by itself.");
  m.setLive("Reconnecting", "It is down.", "warn");
  assert.equal(dot.className, "live-dot live-warn");
  assert.equal(word.textContent, "Reconnecting");
  m.setLive("");
  assert.equal(live.hidden, true);
  // the colours are checked in liveDotIsGreenOrRedAndRoundInBothStyles
});

// item 6: no key bar; the "?" key opens the Help page, which lists the shortcuts (073 AC17)
test("theShortcutsAreOnTheHelpPage", async () => {
  const { HELP } = await import("../web/terms.js");
  assert.doesNotMatch(html, /keybar/);
  assert.doesNotMatch(css, /keybar/);
  const { head } = shell();
  const help = all(head).filter((e) => e.tagName === "a" && e.textContent === "Help");
  assert.equal(help.length, 1, "one Help link in the header");
  assert.equal(help[0].href, "#/help");
  const keys = HELP.find((s) => s.id === "keyboard").keys.map(([k]) => k);
  assert.deepEqual(keys, ["/", "↑ ↓ then Enter", "j k", "↑ ↓", "Esc", "Backspace", "?"]);
  const app = readFileSync(new URL("../web/app.js", import.meta.url), "utf8");
  assert.match(app, /querySelector\?\.\("dialog\[open\]"\)\) location\.hash = "#\/help"/, "never over a dialog");
});

// the stream's dot is green while connected and red otherwise, in both styles, and round
test("liveDotIsGreenOrRedAndRoundInBothStyles", () => {
  // contrast.test.js checks that --live is one green in every style and --bad a red in each
  const dot = css.match(/\n\.live-dot \{([^}]*)\}/)[1];
  assert.match(dot, /border-radius: 50%/);
  assert.match(dot, /background: var\(--live\)/);
  assert.match(css, /\.live-dot\.live-warn, \.live-dot\.live-bad \{ background: var\(--bad\); \}/);
  assert.doesNotMatch(css, /data-style[^{]*\.live-dot/, "no style overrides the dot");
});

// no underline on header links, at rest or on hover
test("headerLinksAreNeverUnderlined", () => {
  assert.match(css, /\.nav a:hover \{[^}]*text-decoration: none; \}/);
});

test("questionMarkKeyAsksForHelpOnEveryPageButNotInAnInput", () => {
  for (const route of [{ name: "sessions" }, { name: "session", id: "s", call: null }, { name: "ungrouped" }]) {
    assert.deepEqual(handleKey(route, { key: "?" }), { type: "help" });
  }
  assert.equal(handleKey({ name: "sessions" }, { key: "?", inInput: true }), null);
  assert.equal(handleKey({ name: "sessions" }, { key: "?", ctrlKey: true }), null);
});

// ---- session page ----
const step = (n) => ({ n, exchange_id: `e${n}`, at: "2026-01-01T00:00:01Z", dur_ms: 1000, did: "wrote", tools: [] });
const turn = (n, o = {}) => ({ n, hash: `h${n}`, prompt: `prompt ${n}`, reminders: [], at: "2026-01-01T00:00:00Z", clock_ms: 1000, counts: { calls: 2, tools: 1 }, steps: [step(n)], hook_tools: [], loose: [], models: ["m1"], ...o });
const view = (o = {}, ov = {}) => ({
  version: "v1",
  overview: { title: "T", status: { glyph: "■", word: "ended" }, client: "c", key: "k", folder: "proj", models: ["m1"], time: {}, files: {}, commands: {}, sites: {}, context: { last: 5 }, needs_look: [], tokens: {}, ...ov },
  side_calls: [], between: [], turns: [turn(1)],
  files: { changed: [], read: [], searches: [], coverage: "" }, commands: { items: [], coverage: "" }, sites: { items: [], coverage: "" }, context: { main: [], subs: [], coverage: "" },
  ...o,
});
const mount = (v) => {
  const page = createSessionPage({ callHref: (id) => `#/c/${id}`, loadTool: async () => ({}), loadDiff: async () => ({}), loadContent: async () => ({}), openCall() {} });
  globalThis.document.getElementById = (id) => all(page.el).find((e) => e.id === id) || null;
  page.setView(v);
  return page;
};

test("activeMarkShowsOnlyWhileActive", () => {
  const marks = (v) => textOf(withClass(mount(v).el, "title-marks")[0]);
  assert.equal(marks(view()), "", "ended: no mark");
  assert.match(marks(view({}, { status: { glyph: "●", word: "active" } })), /Active/);
});

test("theQuietLineNamesOneModelAndCountsTheRest", () => {
  const line = (v) => withClass(mount(v).el, "qline")[0];
  const one = textOf(line(view()));
  assert.match(one, /m1/);
  assert.match(one, /proj/, "the path stays");
  assert.match(one, /C/, "the client stays");
  const two = line(view({}, { models: ["m1", "m2"] }));
  assert.match(textOf(two), /m1 and 1 more/);
  assert.equal(withClass(two, "f-models")[0].title, "m1\nm2", "the hover names them all");
});

test("theContextFactHasNoArrowButStillOpensTheContextTab", () => {
  const page = mount(view());
  const fact = byTag(withClass(page.el, "strip")[0], "button").find((b) => /tokens of context/.test(textOf(b)));
  assert.ok(fact, "the context fact is a button");
  assert.doesNotMatch(textOf(fact), /→/);
  fact.fire("click");
  assert.equal(page.side.selected(), "context");
});

test("anUnknownCostIsADashAndSideCallsAreListedInContext", () => {
  const none = mount(view({ side_calls: [{ n: 1, exchange_id: "q", name: "probe", at: "2026-01-01T00:00:00Z", dur_ms: 5, status: "ok" }] }));
  const cost = (p) => textOf(withClass(withClass(p.el, "strip").at(-1), "first")[0]).trim();
  assert.match(cost(none), /^—/);
  none.side.select("context");
  assert.match(textOf(all(none.el).find((e) => e.id === "tp-context")), /Side calls · 1.*probe/s);
  const priced = mount(view({}, { tokens: { cost: { priced: 1, usd: 1.5, source: "table" } } }));
  assert.match(cost(priced), /\$1\.50 API-equivalent cost/);
  const noCalls = mount(view({}, { calls: 0, tokens: { cost: { priced: 1, usd: 0, source: "table" } } }));
  assert.match(cost(noCalls), /^—/, "no model calls is not $0.00");
});

test("aTurnNamesItsModelsOnlyWhenTheyDiffer", () => {
  assert.equal(withClass(mount(view()).el, "mdls").length, 0);
  const page = mount(view({}, { models: ["m1", "m2"] }));
  const mdls = withClass(page.el, "mdls")[0];
  assert.deepEqual(withClass(mdls, "mdl").map((m) => m.textContent), ["m1"]);
  assert.doesNotMatch(textOf(mdls), /Model/);
});

// "Show all steps" is not a default view but the button that opens the turn's whole stepper,
// so it stays visible whatever is selected.
test("showAllStepsStaysAsTheWayIntoTheWholeStepper", () => {
  const page = mount(view());
  const buttons = byTag(page.el, "button").filter((b) => b.dataset.chip);
  const all_ = buttons.find((b) => b.dataset.chip === "all");
  const calls = buttons.find((b) => /model call/.test(b.textContent));
  assert.ok(all_ && calls);
  assert.equal(all_.textContent, "Show all steps");
  calls.fire("click");
  assert.ok(!all_.hidden);
  all_.fire("click");
  assert.equal(all_.attrs["aria-expanded"], "true");
  assert.equal(all_.textContent, "Hide all steps");
});

// ---- call panel ----
function detail(cost) {
  return {
    n: 1, exchange_id: "a", turn: 1,
    facts: { model: "m1", dur_ms: 1000, start: "2026-01-01T00:00:01Z", stop: { word: "end turn" }, thread: { kind: "main", label: "main" }, ctx: 160 },
    context: { size: 160, first: true, input: 1, cache_write: 0, cache_read: 0, output: 1, cost },
    saw: { first: true, carried: 0, new: 1, messages: [{ role: "user", text: "hi", new: true }] }, thinking: false,
    response: { text: "ok", stop_reason: "end turn" }, tools: [], health: { status: "200 OK", ok: true, items: [] },
    raw: { request: "/api/exchanges/a/body?part=request", response: "/api/exchanges/a/body?part=response", headers: "#/exchanges/a", page: "#/exchanges/a" },
    nav: { index: 1, total: 1, prev: "", next: "" },
  };
}
async function callText(cost) {
  const d = createCallDialog({ nav: { push() {}, replace() {}, back() {} }, loadCall: async () => detail(cost) });
  d.sync({ sessionId: "s", callId: "a" });
  await tick();
  return { d, text: textOf(d.el) };
}

test("callTopLineHidesAnUnknownCostAndRawHasNoNote", async () => {
  const unknown = await callText({ status: "no_usage", reason: "cut" });
  assert.doesNotMatch(unknown.text, /API-eq/);
  assert.doesNotMatch(unknown.text, /unparsed/);
  assert.match(unknown.text, /Raw/);
  const known = await callText({ status: "priced", usd: 0.5, source: "table" });
  assert.match(known.text, /API-equivalent cost/);
});

// ---- full exchange page ----
const base = { id: "x", method: "POST", path: "/v1/m", protocol: "p", client: "c", model: "m", stream: false, parse: "ok", status: 200, status_word: "200 OK", started_at: "2026-01-01T00:00:00Z", ended_at: "2026-01-01T00:00:01Z", ttfb_ms: 1, duration_ms: 2, request_body_stored: true, response_body_stored: true, request_headers: { A: ["1"], B: ["2"] }, response_headers: { C: ["3"] }, usage: null };
const facts = (x) => {
  const pg = createExchangePage();
  pg.render({ exchange: { ...base, ...x } });
  const dl = withClass(pg.el, "fact-list")[0];
  const values = byTag(dl, "dd").map((d) => textOf(d).replace(/\s+/g, " ").trim());
  return { pg, facts: Object.fromEntries(byTag(dl, "dt").map((d, i) => [d.textContent, values[i]])) };
};

test("exchangeCaptureShowsOnlyWhenSomethingIsWrong", () => {
  const ok = facts({});
  assert.equal(ok.facts.Recorded, "in full");
  assert.equal(withClass(ok.pg.el, "warn").length, 0);
  for (const [k, v, name, says] of [
    ["request_truncated", true, "Request", /cut/], ["response_truncated", true, "Response", /cut/], ["request_incomplete", true, "Request", /incomplete/],
    ["client_disconnected", true, "Client", /disconnected/], ["upstream_aborted", true, "Provider", /broke off/], ["gateway_error", "boom", "Gateway error", /boom/],
  ]) {
    const bad = facts({ [k]: v });
    assert.ok(!("Recorded" in bad.facts), k);
    assert.match(bad.facts[name], says, k);
    assert.equal(withClass(bad.pg.el, "warn").length, 1, `${k} is an amber chip`);
  }
});

test("exchangeSaysHowItWasSentAndThatItCouldNotBeReadOnlyWhenSo", () => {
  const plain = facts({}).facts;
  assert.equal(plain.Answer, "sent in one piece");
  assert.ok(!("Read by the gateway" in plain));
  assert.equal(facts({ stream: true }).facts.Answer, "streamed");
  assert.equal(facts({ parse: "failed" }).facts["Read by the gateway"], "✗ failed");
});

test("exchangeHeadersAreFoldedBehindDetails", () => {
  const { pg } = facts({});
  const ds = byTag(pg.el, "details").filter((d) => d.className === "hdrs");
  assert.deepEqual(ds.map((d) => textOf(byTag(d, "summary")[0])), ["Request headers (2)", "Response headers (1)"]);
  assert.ok(ds.every((d) => !d.open), "closed by default");
  assert.ok(ds.every((d) => byTag(d, "table").length === 1));
});

// ---- ungrouped list ----
test("ungroupedClientColumnIsDroppedWhenEveryClientIsUnknown", () => {
  const item = (id, client) => ({ id, client, models: ["m"], first_at: "2026-01-01T00:00:00Z", errors: 0, title: "t", usage: {} });
  const headsOf = (items) => {
    const pg = createUngroupedPage({ go() {}, retry() {} });
    pg.render({ items });
    return { heads: byTag(pg.el, "th").map((h) => h.textContent), cells: byTag(byTag(pg.el, "table")[0], "tr").slice(1).map((r) => byTag(r, "td").length) };
  };
  const none = headsOf([item("1", "unknown"), item("2", "")]);
  assert.ok(!none.heads.includes("Client"));
  assert.deepEqual(none.cells, [5, 5]);
  const some = headsOf([item("1", "unknown"), item("2", "client-a")]);
  assert.ok(some.heads.includes("Client"));
  assert.deepEqual(some.cells, [6, 6]);
});

// the browser tab keeps its name, Gateway, and carries the funnel logo
test("browserTabIsNamedAndCarriesTheLogo", () => {
  assert.match(html, /<title>Gateway<\/title>/);
  assert.match(html, /<link rel="icon" href="favicon\.svg" type="image\/svg\+xml">/);
  const icon = readFileSync(new URL("../web/favicon.svg", import.meta.url), "utf8");
  const mark = readFileSync(new URL("../web/logo.svg", import.meta.url), "utf8");
  // the same funnel as the header mark: its three lanes, gate and exit
  for (const part of ["M3 5l7 5.5M3 12h7M3 19l7-5.5", 'x="10.5" y="8" width="3" height="8"', "M14.5 12h6.5"]) {
    assert.ok(icon.includes(part) && mark.includes(part), `both carry ${part}`);
  }
});

// the call panel's scrim is in the panel's own layer, so the panel repaints its background
// over it: the panel is never dimmed by its own scrim
test("callPanelIsNotDimmedByItsOwnScrim", () => {
  const m = css.match(/dialog\.details::after \{([^}]*)\}/); // the call panel is one of them
  assert.ok(m, "the panel repaints its background");
  for (const d of ["content: \"\"", "position: absolute", "inset: 0", "z-index: -1", "background: inherit"]) assert.ok(m[1].includes(d), d);
});

// input, cache read and cache write differ in the context bar, in greys and ink (073 AC14)
test("theContextBarTellsItsPartsApart", () => {
  const colour = (c) => css.match(new RegExp(`\\.ctx-bar \\.${c}, \\.sw-${c} dt::before \\{ background: var\\(--([a-z-]+)\\); \\}`))[1];
  assert.equal(new Set(["in", "cr", "cw"].map(colour)).size, 3, "input, cache read and cache write have a shade each");
});

// the header has no dialog of its own: Help and Settings are pages
test("theHeaderHoldsNoDialogOfItsOwn", () => {
  const { head } = shell();
  assert.equal(byTag(head, "dialog").length, 0);
});

// a dialog's own blank space is not a click outside it: its ::after covers the scrim within its box
test("aDialogsBoxCoversItsScrim", () => {
  const cover = css.match(/dialog\.details::after \{([^}]*)\}/);
  assert.ok(cover && /z-index: -1/.test(cover[1]) && /background: inherit/.test(cover[1]), "the dialog's box covers the scrim");
});

// spec 061 round 5, item 3: the cleanup's ring shares the dot's slot, nothing is reserved beside
// the dot, and the ring takes the dot's place only while a cleanup runs
test("theCleanupRingTakesTheLiveDotsPlaceWithNoSpaceOfItsOwn", () => {
  const head = new StubElement("header");
  const ring = new StubElement("button");
  const m = mountShell({ head, storage: null, root: new StubElement("html"), theme: "dark", look: "lean", liveStandIn: ring });
  const dot = find(head, (e) => e.className.startsWith("live-dot"));
  const word = find(head, (e) => e.className === "live-word");
  const slot = dot.parentNode;
  assert.equal(slot.className, "live-slot");
  assert.equal(ring.parentNode, slot, "the ring sits in the dot's slot");
  const kids = head.children.filter((e) => e.tagName !== "dialog" && e.className !== "health-banner" && e.className !== "sr-only");
  assert.deepEqual(kids.map((e) => e.className), ["brand", "nav", "live"], "the live state is the bar's end");
  m.setLive("Live");
  m.showStandIn(true, "Cleaning up 3 of 33");
  assert.equal(slot.className, "live-slot standin");
  assert.equal(word.textContent, "Cleaning up 3 of 33", "its words take the state's place too (073 AC20)");
  m.setLive("Reconnecting", "", "warn");
  assert.equal(word.textContent, "Cleaning up 3 of 33", "and keep it until the cleanup ends");
  assert.equal(word.attrs["aria-hidden"], "true", "the ring says it in full, so it is not read twice");
  m.showStandIn(false);
  assert.equal(word.attrs["aria-hidden"], undefined);
  assert.equal(slot.className, "live-slot", "the dot is back");
  assert.equal(word.textContent, "Reconnecting", "with the state of now");
  // the slot keeps the dot's size, and the ring is drawn over it, so neither moves the header
  assert.match(css, /\.live-slot \{[^}]*position: relative;[^}]*width: 8px; height: 8px;/);
  assert.match(css, /\.live-dot \{[^}]*width: 8px; height: 8px;/);
  assert.match(css, /\.cleanup-ind \{[^}]*position: absolute;/);
  assert.doesNotMatch(css, /\.cleanup-ind[^{]*\{[^}]*: pointer/, "the ring is no control: no pointer hand");
  assert.match(css, /\.live-slot\.standin > \.live-dot \{ visibility: hidden; \}/);
});
