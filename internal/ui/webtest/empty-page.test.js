import test from "node:test";
import assert from "node:assert/strict";
import { when } from "../web/fmt.js";
import { createSessionsPage } from "../web/sessions-page.js";
import { StubElement, all, byTag, installDom, textOf } from "./dom-stub.js";

// spec 051 AC2-AC4: the guided empty page.
const emptyPage = (health, over = {}) => {
  installDom();
  Object.assign(document, {
    createDocumentFragment: () => new StubElement("fragment"),
    createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
  });
  const page = createSessionsPage({ readHealth: health });
  page.update({ items: [], total: 0, ...over });
  return page;
};
const flush = async () => {
  for (let i = 0; i < 4; i++) await new Promise((r) => setImmediate(r));
};

test("emptyStoreShowsStepsHealthLineAndDoctorPointer", async () => {
  const page = emptyPage(async () => ({ ok: true, status: "ok", since: "2026-01-01T14:02:00Z", lost: 0, counts: {} }));
  const t = () => textOf(page.el).replace(/\s+/g, " ");
  assert.match(t(), /No sessions captured yet\./);
  for (const s of ["Open a new terminal.", "Run your LLM client (after gateway install points it here).", "Reload this page."]) assert.ok(t().includes(s), s);
  assert.match(t(), /Still empty\? Run gateway doctor in a terminal\./);
  const codes = all(page.el).filter((e) => e.tagName === "code").map((e) => e.textContent);
  assert.deepEqual(codes, ["gateway install", "gateway doctor"], "both commands are code elements");
  await flush();
  assert.ok(t().includes(`Gateway up since ${when("2026-01-01T14:02:00Z")} · capture ok`), t());
});

test("emptyStoreSaysDegradedWithLostCount", async () => {
  const page = emptyPage(async () => ({ ok: false, status: "degraded", since: "2026-01-01T14:02:00Z", lost: 7 }));
  await flush();
  assert.match(textOf(page.el), /capture degraded: 7 lost since start/);
});

test("emptyStoreWithUngroupedCallsSaysSoInTheLine", async () => {
  const page = emptyPage(async () => ({ status: "ok", since: "2026-01-01T14:02:00Z", lost: 0 }), { ungrouped: { items: [{ id: "x" }], next_after: null } });
  await flush();
  assert.match(textOf(page.el), /calls were seen, but none belongs to a session yet/);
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
    const t = textOf(page.el);
    assert.match(t, /health check could not be read/);
    assert.match(t, /Open a new terminal\./);
  }
});

test("filteredToNothingKeepsItsClearButtonNotTheGuide", async () => {
  const page = emptyPage(async () => ({}), { total: 12, q: "zzz" });
  await flush();
  const t = textOf(page.el);
  assert.match(t, /No sessions match the search "zzz"\./);
  assert.doesNotMatch(t, /Open a new terminal/);
  assert.ok(byTag(page.el, "button").some((b) => textOf(b) === "Clear"));
});

test("aHealthAnswerThatArrivesAfterRowsDoesNotTouchThePage", async () => {
  let resolve;
  const page = emptyPage(() => new Promise((r) => (resolve = r)));
  page.update({ items: [{ id: "h1", first_at: "2026-01-01T00:00:00Z", last_at: "2026-01-01T00:05:00Z", title: "t", has_calls: true, tool_states: {}, usage: {}, effects: {}, list: {} }], total: 1 });
  resolve({ status: "ok", since: "2026-01-01T14:02:00Z", lost: 0 });
  await flush();
  assert.ok(byTag(page.el, "tr").some((r) => r.dataset && r.dataset.id === "h1"), "the rows stay");
  assert.doesNotMatch(textOf(page.el), /Gateway up|Open a new terminal/);
});

test("theGuideReadsHealthAgainWhenItIsShownAgain", async () => {
  let n = 0;
  const page = emptyPage(async () => ({ status: "ok", since: "2026-01-01T14:02:00Z", lost: n++ }));
  await flush();
  assert.equal(n, 1);
  page.update({ items: [], total: 0, loaded: false });
  page.update({ items: [], total: 0, loaded: true });
  await flush();
  assert.equal(n, 2, "read again after the loader");
  page.update({ items: [], total: 0, error: "boom" });
  page.update({ items: [], total: 0, error: "" });
  await flush();
  assert.equal(n, 3, "read again after an error");
});

test("calls-seen note stays when the health check fails", async () => {
  const page = emptyPage(async () => {
    throw new Error("x");
  }, { ungrouped: { items: [{ id: "x" }], next_after: null } });
  await flush();
  assert.match(textOf(page.el), /health check could not be read\. · calls were seen/);
});
