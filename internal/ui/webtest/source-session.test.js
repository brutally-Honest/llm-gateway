// An app session's own page and a call of it (076). All of it is made up.
import test from "node:test";
import assert from "node:assert/strict";
import { installDom, textOf, withClass } from "./dom-stub.js";

installDom();
const { createSessionPage } = await import("../web/session-page.js");
const { createExchangePage, statusOf } = await import("../web/exchange-detail.js");

const view = (overview, turn) => ({
  version: "v1",
  overview: { title: "T", status: { glyph: "●", word: "active" }, client: "c", key: "k", models: [], from: "2026-11-10T10:00:00Z", to: "2026-11-10T10:05:00Z", time: {}, files: {}, commands: {}, sites: {}, context: {}, needs_look: [], more_look: 0, tokens: {}, ...overview },
  side_calls: [],
  turns: [{ n: 1, hash: "h", prompt: "p", answer: "the reply", at: "2026-11-10T10:00:00Z", counts: {}, steps: [], ...turn }],
  between: [],
  files: { changed: [], read: [], searches: [] }, commands: { items: [] }, sites: { items: [] }, context: { main: [], subs: [] },
});

test("anAppSessionSaysWhereItsAnswersComeFrom", () => {
  const page = createSessionPage({ callHref: () => "#" });
  page.setView(view({ source_note: "From the app.", source_trouble: "The file is not there.", client_version: "9.9.9" }, { answer_source: "hook" }));
  const [note] = withClass(page.el, "source-note");
  const [trouble] = withClass(page.el, "source-trouble");
  assert.deepEqual([note.textContent, note.hidden, trouble.textContent, trouble.hidden], ["From the app.", false, "The file is not there.", false]);
  assert.ok(textOf(page.el).includes("9.9.9"));
  assert.ok(textOf(page.el).includes("Tokens not known yet"));
});

test("aTerminalSessionSaysNoneOfIt", () => {
  const page = createSessionPage({ callHref: () => "#" });
  page.setView(view({}, {}));
  assert.ok(withClass(page.el, "source-note")[0].hidden && withClass(page.el, "source-trouble")[0].hidden);
  assert.ok(!textOf(page.el).includes("Tokens not known yet"));
});

test("aCallReadFromAFileShowsNoHeadersAndWhatIsNotKnown", () => {
  installDom();
  const x = {
    id: "f1", method: "", path: "", status: 0, status_word: "", protocol: "p", client: "c", ttfb_ms: null, duration_ms: 1,
    origin: "session_file", origin_note: "Read from a file.", request_missing: "a message is not in the file",
    request_headers: {}, response_headers: {}, request_body_stored: false, response_body_stored: true, parse: "ok",
  };
  assert.equal(statusOf(x).text, "status not known");
  const page = createExchangePage();
  page.render({ exchange: x, focus: "headers" });
  const said = textOf(page.el);
  for (const want of ["method and path not known", "Read from a file.", "The request is not recorded: a message is not in the file."]) assert.ok(said.includes(want), want);
  for (const not of ["Request headers", "Response headers", "sent in one piece", "in full"]) assert.ok(!said.includes(not), not);
});

test("aTurnWhoseCallsAreNotReadIsNotOneWithoutCalls", () => {
  const page = createSessionPage({ callHref: () => "#" });
  page.setView(view({ source: "app", calls: 0 }, { answer_source: "hook", hooks_only: true, calls_unread: true }));
  assert.ok(!/no model calls/i.test(textOf(page.el)));
  page.setView(view({ calls: 0 }, { hooks_only: true }));
  assert.ok(/no model calls/i.test(textOf(page.el)));
});
