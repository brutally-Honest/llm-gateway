import test from "node:test";
import assert from "node:assert/strict";
import { when } from "../web/fmt.js";
import { createSessionsPage } from "../web/sessions-page.js";
import { setClients } from "../web/terms.js";
import { StubElement, all, byTag, installDom, textOf, withClass } from "./dom-stub.js";

// spec 051 AC2-AC4, 073 AC26: the first run.
const setup = () => {
  installDom();
  Object.assign(document, {
    createDocumentFragment: () => new StubElement("fragment"),
    createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
  });
};
const emptyPage = (health, over = {}) => {
  setup();
  const page = createSessionsPage({ readHealth: health });
  page.update({ items: [], total: 0, ...over });
  return page;
};
const flush = async () => {
  for (let i = 0; i < 4; i++) await new Promise((r) => setImmediate(r));
};
const first = (page) => withClass(page.el, "sl-first")[0];
const said = (page) => textOf(first(page)).replace(/\s+/g, " ");
const onFirstRun = (page) => !first(page).hidden;
const row = { id: "h1", first_at: "2026-01-01T00:00:00Z", last_at: "2026-01-01T00:05:00Z", title: "t", has_calls: true, tool_states: {}, usage: {}, effects: {}, list: {} };

test("emptyStoreShowsTheStepsAndThatItRecords", async () => {
  const page = emptyPage(async () => ({ ok: true, status: "ok", since: "2026-01-01T14:02:00Z", lost: 0, counts: {} }));
  assert.ok(onFirstRun(page));
  assert.ok(page.el.className.split(" ").includes("first"), "the list's parts are put away");
  assert.equal(textOf(byTag(first(page), "h1")[0]), "Waiting for your first session");
  assert.deepEqual(byTag(first(page), "h2").map(textOf), ["Open a new terminal", "Start your coding agent and ask it something", "Nothing here after a minute? Check the setup"]);
  assert.match(said(page), /Terminals that were open before the install do not go through the gateway\./);
  assert.deepEqual(byTag(first(page), "code").map((e) => e.textContent), ["gateway doctor"]);
  assert.doesNotMatch(said(page), /Reload/);
  await flush();
  assert.match(said(page), /✓ ?Recording/);
  assert.ok(said(page).includes(`Gateway up since ${when("2026-01-01T14:02:00Z")}`), said(page));
  assert.match(said(page), /Stored only on this computer\. What gets recorded/);
  assert.equal(byTag(first(page), "a")[0].href, "#/help");
});

// The page names no client itself: the server says what it is called and what starts it. The name
// may come after the page is on screen, and with none, or with two, the sentences stay.
test("theFirstRunSaysWhatToTypeOnceTheServerNamesTheClient", (t) => {
  t.after(() => setClients([]));
  const page = emptyPage(async () => ({ status: "ok" }));
  const heads = () => byTag(first(page), "h2").map(textOf);
  assert.equal(heads()[1], "Start your coding agent and ask it something");
  const a = { id: "client-a", name: "Client A", command: "client-a" };
  setClients([a]);
  page.update({});
  assert.equal(heads()[1], "Start Client A and ask it something");
  assert.deepEqual(byTag(first(page), "code").map((e) => e.textContent), ["client-a", "gateway doctor"], "each with its Copy button");
  assert.equal(byTag(first(page), "button").length, 2);
  assert.match(said(page), /Use Client A as you always do/);
  const steps = byTag(first(page), "li");
  page.update({});
  assert.equal(byTag(first(page), "li")[1], steps[1], "the same words are not drawn again, so a Copy button keeps its focus");
  setClients([{ ...a, command: "" }]);
  page.update({});
  assert.deepEqual(byTag(first(page), "code").map((e) => e.textContent), ["gateway doctor"], "no command to type");
  setClients([a, { ...a, id: "client-b", name: "Client B" }]);
  page.update({});
  assert.equal(heads()[1], "Start your coding agent and ask it something");
});

test("theCopyButtonSaysCopiedOnlyWhenItWorked", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const page = emptyPage(async () => ({ status: "ok" }));
  const copied = [];
  let works = true;
  const before = Object.getOwnPropertyDescriptor(globalThis, "navigator");
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: { clipboard: { writeText: async (v) => (works ? copied.push(v) : Promise.reject(new Error("no"))) } } });
  t.after(() => Object.defineProperty(globalThis, "navigator", before));
  const copy = byTag(first(page), "button")[0];
  copy.fire("click");
  await flush();
  assert.deepEqual(copied, ["gateway doctor"]);
  assert.equal(copy.textContent, "Copied");
  t.mock.timers.tick(1500);
  assert.equal(copy.textContent, "Copy");
  works = false;
  copy.fire("click");
  await flush();
  assert.equal(copy.textContent, "Copy failed");
});

test("emptyStoreSaysDegradedWithLostCount", async () => {
  const page = emptyPage(async () => ({ ok: false, status: "degraded", since: "2026-01-01T14:02:00Z", lost: 7 }));
  await flush();
  assert.match(said(page), /Capture degraded: 7 lost since start/);
  assert.ok(withClass(first(page), "chip")[0].className.includes("warn"));
});

test("emptyStoreWithUngroupedCallsStillSaysThemWithALink", () => {
  const page = emptyPage(async () => ({ status: "ok" }), { ungrouped: { items: [{ id: "x" }], next_after: null } });
  const line = withClass(page.el, "sl-untied")[0];
  assert.match(textOf(line).replace(/\s+/g, " "), /Not tied to a session: ?1 model call/);
  assert.equal(byTag(line, "a")[0].href, "#/ungrouped");
});

test("emptyStoreWhenHealthFailsStillShowsStepsAndNeverThrows", async () => {
  const reads = [
    async () => {
      throw new Error("down");
    },
    () => {
      throw new Error("sync");
    },
    async () => null,
    undefined,
  ];
  for (const read of reads) {
    const page = emptyPage(read);
    await flush();
    assert.match(said(page), /The health check could not be read/);
    assert.match(said(page), /Open a new terminal/);
    assert.ok(withClass(first(page), "chip")[0].className.includes("bad"));
  }
});

test("runsNotCapturedAreSaidOnTheFirstRunToo", () => {
  const page = emptyPage(async () => ({}), { today: { uncaptured: { known: true, count: 2 } } });
  assert.match(said(page), /2 runs not captured: the gateway was down/);
});

test("theFirstRunIsNotShownBeforeTheListIsKnown", async () => {
  let n = 0;
  setup();
  const page = createSessionsPage({ readHealth: async () => ({ lost: n++ }) });
  assert.equal(onFirstRun(page), false, "a page just made");
  page.update({ items: [], loaded: false });
  assert.equal(onFirstRun(page), false, "while the list loads");
  page.update({ items: [], loaded: true, total: 0, error: "boom" });
  assert.equal(onFirstRun(page), false, "after an error");
  page.update({ items: [row], total: 1, error: "" });
  assert.equal(onFirstRun(page), false, "with a session");
  await flush();
  assert.equal(n, 0, "health is not read for a list");
});

test("filteredToNothingKeepsItsClearButtonNotTheFirstRun", () => {
  for (const over of [{ total: 12, q: "zzz" }, { total: 0, q: "zzz" }]) {
    const page = emptyPage(async () => ({}), over);
    assert.equal(onFirstRun(page), false);
    assert.equal(page.el.className, "sessions-page");
    assert.match(textOf(page.el), /No sessions match the search "zzz"\./);
    assert.ok(byTag(page.el, "button").some((b) => textOf(b) === "Clear search"));
  }
});

test("aHealthAnswerThatArrivesAfterRowsDoesNotTouchThePage", async () => {
  let resolve;
  const page = emptyPage(() => new Promise((r) => (resolve = r)));
  page.update({ items: [row], total: 1 });
  resolve({ status: "ok", since: "2026-01-01T14:02:00Z", lost: 0 });
  await flush();
  assert.equal(onFirstRun(page), false);
  assert.ok(all(page.el).some((r) => r.tagName === "tr" && r.dataset && r.dataset.id === "h1"), "the rows stay");
  assert.doesNotMatch(said(page), /Gateway up/);
});

test("theFirstRunReadsHealthAgainWhenItIsShownAgain", async () => {
  let n = 0;
  const page = emptyPage(async () => ({ status: "ok", lost: n++ }));
  await flush();
  assert.equal(n, 1);
  page.update({ items: [], total: 0 });
  await flush();
  assert.equal(n, 1, "not for another draw");
  page.update({ loaded: false });
  page.update({ loaded: true });
  await flush();
  assert.equal(n, 2, "read again after the loader");
  page.update({ error: "boom" });
  page.update({ error: "" });
  await flush();
  assert.equal(n, 3, "read again after an error");
});
