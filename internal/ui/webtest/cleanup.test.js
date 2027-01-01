import test from "node:test";
import assert from "node:assert/strict";
import { byTag, installDom, textOf, withClass } from "./dom-stub.js";

// Storage and cleanup by age (spec 061): the pure text, and the preview → confirm → post flow.

installDom();
const c = await import("../web/cleanup.js");

const preview = (over = {}) => ({
  days: 30, cutoff: "1700000000123456789", cutoff_time: "2023-11-14T22:13:20Z", sessions: 3, calls: 12,
  hook_events: 0, effects: 0, blob_files: 4, blob_bytes: 3 * 1024 * 1024, inline_bytes: 2048, pending: 0, token: "tok", expires_at: "x", ...over,
});

test("the disk usage is three rows that add up to the total", () => {
  const u = { total: 1.2 * 1024 ** 3, database: 320 * 1024 ** 2, wal: 4 * 1024 ** 2, blobs: 900 * 1024 ** 2, blob_files: 12345, free: 20 * 1024 ** 2 };
  const rows = c.storageRows(u);
  assert.deepEqual(rows.map((r) => `${r.label}: ${r.value}`), [
    "Sessions, calls and events (database): 304.0 MB",
    "Larger content, kept as files (12,345): 900.0 MB",
    "Free space the database can reuse: 20.0 MB",
  ]);
  assert.match(rows[0].title, /write-ahead log \(4\.0 MB\)/, "the log is part of the database row, and the hover says so");
});

test("days must be a whole number from 1 to 36500", () => {
  for (const [s, n] of [["30", 30], [" 7 ", 7], ["1", 1], ["36500", 36500], ["0", 0], ["36501", 0], ["1.5", 0], ["-3", 0], ["", 0], ["abc", 0], ["1e2", 0], ["+3", 0]]) {
    assert.equal(c.parseDays(s), n, JSON.stringify(s));
  }
});

test("the preview says what would go, or that nothing would", () => {
  assert.equal(c.previewText(preview()), "3 sessions and 12 calls would go, about 3.0 MB back to the disk, and about 2.0 KB freed inside the database for reuse.");
  assert.equal(c.previewText(preview({ sessions: 1, calls: 1, inline_bytes: 0 })), "1 session and 1 call would go, about 3.0 MB back to the disk.");
  assert.equal(c.previewText(preview({ sessions: 0, calls: 0 })), "Nothing is older than 30 days.");
  assert.equal(c.previewText(preview({ days: 1, sessions: 0, calls: 0 })), "Nothing is older than 1 day.");
  // review 2, item 2: content normal use queued is not offered; a stopped cleanup is
  assert.ok(c.nothingToDelete(preview({ sessions: 0, calls: 0, pending: 2 })), "normal leftovers are nothing to delete");
  assert.equal(c.previewText(preview({ sessions: 0, calls: 0, pending: 100000 })), "Nothing is older than 30 days.");
  assert.ok(!c.nothingToDelete(preview({ sessions: 0, calls: 0, interrupted: true })), "a stopped cleanup is work to finish");
  assert.equal(c.previewText(preview({ sessions: 0, calls: 0, interrupted: true })), "Nothing is older than 30 days. An earlier cleanup stopped before its end; Delete finishes it.");
  assert.match(c.previewText(preview({ interrupted: true })), /would go, .*An earlier cleanup stopped before its end; this one finishes it too\.$/);
});

test("the result and the errors are said in words", () => {
  const r = { sessions: 3, calls: 12, hook_events: 5, effects: 0, blob_bytes: 1024 * 1024, free_bytes: 2048 };
  assert.equal(c.resultText(r), "Deleted 3 sessions, 12 calls and 5 hook events. 1.0 MB given back to the disk, 2.0 KB free inside the database for reuse.");
  assert.match(c.errorText({ status: 403, code: "bad_token" }), /expired or was already used.*Preview again/);
  assert.match(c.errorText({ status: 409 }), /already running/);
  assert.equal(c.errorText({ status: 500, message: "boom" }), "boom");
});

// ---- the flow ----

const delay = () => new Promise((r) => setTimeout(r, 0));

const queues = new WeakMap();
const statusesFor = (s) => queues.get(s);
// settle lets the polls and their answers run
const settle = async () => {
  for (let i = 0; i < 20; i++) await delay();
};

const RESULT = { sessions: 3, calls: 12, hook_events: 0, effects: 0, blob_bytes: 1024, free_bytes: 0 };
const RUNNING = { state: "running", source: "page", phase: "delete", sessions_done: 3, sessions_total: 33, started_at: "2026-12-20T11:02:13Z" };
const DONE = { state: "done", source: "page", sessions_done: 33, sessions_total: 33, result: RESULT };

// build makes a Storage area. over.statuses are the answers to GET prune/status in turn
// (idle once they run out); polling is immediate.
function build(over = {}) {
  const calls = { get: [], post: [], reload: 0, standIn: [] };
  const statuses = [...(over.statuses || [])];
  const deps = {
    pollMs: over.pollMs || 0,
    idlePollMs: over.idlePollMs || 0,
    usageMs: over.usageMs,
    usageIdleMs: over.usageIdleMs,
    busyMs: over.busyMs,
    showStandIn: (on) => {
      calls.standIn.push(on);
    },
    getJSON: async (path, params) => {
      calls.get.push([path, params]);
      if (path === "storage" && over.storage) return over.storage();
      if (path === "storage") return { total: 10, database: 5, wal: 1, blobs: 4, blob_files: 2, free: 1 };
      if (path === "prune/status" && over.status) return over.status();
      if (path === "prune/status") return statuses.length ? statuses.shift() : { state: "idle" };
      if (over.getJSON) return over.getJSON(path, params);
      return preview(params && { days: params.days });
    },
    postJSON: async (path, body) => {
      calls.post.push([path, body]);
      if (over.postJSON) return over.postJSON(path, body);
      return { ...RUNNING, phase: "prepare", sessions_done: 0, sessions_total: 0 };
    },
    reload: () => {
      calls.reload++;
    },
  };
  const s = c.createStorage(deps);
  queues.set(s, statuses);
  const pick = (cls) => withClass(s.el, cls)[0];
  const btn = (text) => byTag(s.el, "button").find((b) => b.textContent === text);
  // the dialog's own buttons
  const stepBtn = (text) => byTag(s.dialog, "button").find((b) => b.textContent === text);
  const click = (b) => b.fire("click", {});
  return { s, calls, pick, btn, stepBtn, click };
}

// the dialog and what it shows
const shownButtons = (t) => byTag(withClass(t.s.dialog, "mf")[0], "button").filter((b) => !b.hidden).map((b) => b.textContent);
// the text a person sees: hidden elements and everything inside them are left out
const visibleText = (e) => (e.hidden ? [] : [["button", "footer"].includes(e.tagName) ? "" : e.textContent, ...(e.tagName === "footer" ? [] : e.children.flatMap(visibleText))]);
const stepText = (t) => visibleText(t.s.dialog).filter(Boolean).join(" | ");
const onStep = (t) => Boolean(t.s.dialog.open);
const heading = (t) => byTag(t.s.el, "h2").find((h) => h.id === "cleanup-head");

test("the sections start with their places in place, and Delete only in the dialog", () => {
  const { s, btn, pick } = build();
  assert.equal(withClass(s.el, "skel").length, 4, "the total and the three sizes wait as grey bars, never as 0");
  assert.deepEqual(byTag(s.el, "h2").map((h) => h.textContent), ["Storage", "Clean up"]);
  assert.equal(pick("set-days").value, "30");
  assert.ok(btn("Preview"));
  assert.equal(byTag(s.el, "button").filter((b) => b.textContent === "Delete").length, 0, "only the dialog has a Delete");
  assert.equal(byTag(s.dialog, "button").filter((b) => b.textContent === "Delete").length, 1);
  assert.equal(s.dialog.tagName, "dialog");
  assert.match(s.dialog.className, /\bnarrow\b/);
  assert.equal(s.dialogOpen(), false);
});

// a wait over 400 ms is shown, by the words and by the button that waits
test("a slow Preview and a slow Delete say that they wait", async () => {
  const { BUSY_MS } = await import("../web/parts.js");
  assert.equal(BUSY_MS, 400);
  let answer;
  const slow = (value) => () => new Promise((r) => (answer = () => r(value)));
  const t = build({ busyMs: 5, getJSON: slow(preview()), postJSON: slow(RUNNING) });
  const { btn, stepBtn, click, pick } = t;
  const late = () => new Promise((r) => setTimeout(r, 15));
  btn("Preview").focus();
  click(btn("Preview"));
  await late();
  assert.equal(pick("set-msg").textContent, "Looking…");
  assert.deepEqual([btn("Preview").attrs["aria-busy"], btn("Preview").attrs["aria-disabled"]], ["true", "true"], "marked, not disabled, so the focus stays on it");
  assert.equal(globalThis.document.activeElement, btn("Preview"));
  click(btn("Preview"));
  assert.equal(t.calls.get.filter(([p]) => p === "prune/preview").length, 1);
  answer();
  await delay();
  assert.ok(onStep(t));
  assert.equal(pick("set-msg").textContent, "");
  assert.equal(btn("Preview").attrs["aria-busy"], undefined);
  click(stepBtn("Delete"));
  await late();
  assert.equal(stepBtn("Delete").attrs["aria-busy"], "true");
  for (const b of [stepBtn("Delete"), stepBtn("Cancel"), withClass(t.s.dialog, "x")[0]]) assert.equal(b.attrs["aria-disabled"], "true");
  assert.match(textOf(t.s.dialog), /Starting the cleanup…/);
  assert.equal(t.calls.post.length, 1);
  answer();
  await delay();
  assert.equal(onStep(t), false);
  assert.equal(stepBtn("Delete").attrs["aria-busy"], undefined);
  t.s.stop();
});

test("a failed read of the sizes says so and can be tried again; later it keeps the sizes", async () => {
  let fail = true;
  const sizes = { total: 10, database: 5, wal: 1, blobs: 4, blob_files: 2, free: 1 };
  const t = build({ storage: () => { if (fail) throw new Error("no answer"); return sizes; } });
  await t.s.refresh();
  assert.match(textOf(t.s.el), /Could not load the storage sizes/);
  fail = false;
  t.click(t.btn("Try again"));
  await delay();
  assert.equal(t.pick("set-total").children[0].textContent, "10 B");
  assert.match(textOf(t.s.el), /kept as files \(2\)/);
  fail = true;
  await t.s.refresh();
  assert.doesNotMatch(textOf(t.s.el), /Could not load/);
  assert.equal(t.pick("set-total").children[0].textContent, "10 B");
});

test("Preview opens the dialog with what would go, Cancel focused; Delete posts the cutoff and token, closes and the page follows the run", async () => {
  const t = build();
  const { s, calls, pick, btn, stepBtn, click } = t;
  click(btn("Preview"));
  assert.equal(pick("set-msg").textContent, "", "a fast answer flashes no words");
  assert.deepEqual([btn("Preview").attrs["aria-busy"], btn("Preview").attrs["aria-disabled"]], [undefined, undefined], "and no spinner");
  assert.equal(onStep(t), false, "the dialog opens once, with its answer");
  click(btn("Preview"));
  await delay();
  assert.equal(calls.get.filter(([p]) => p === "prune/preview").length, 1, "a second click does nothing");
  assert.deepEqual(calls.get.at(-1), ["prune/preview", { days: 30 }]);
  assert.ok(onStep(t));
  assert.equal(btn("Preview").attrs["aria-busy"], undefined);
  assert.equal(pick("set-msg").textContent, "");
  assert.match(stepText(t), /Delete data older than 30 days\? \| .*3 sessions and 12 calls would go/);
  assert.match(stepText(t), /Everything last active before .* goes\. This cannot be undone\./);
  assert.match(stepText(t), /Newer sessions stay\. A session goes whole or not at all/);
  assert.deepEqual(shownButtons(t), ["Cancel", "Delete"], "the main action is last");
  assert.match(stepBtn("Delete").className, /\bdanger\b/);
  assert.equal(globalThis.document.activeElement, stepBtn("Cancel"), "Cancel has the focus");
  assert.ok(s.dialogOpen());
  statusesFor(s).push(RUNNING, DONE);
  click(stepBtn("Delete"));
  assert.equal(stepBtn("Delete").textContent, "Delete", "no label changes width while it sends");
  for (const b of [stepBtn("Delete"), stepBtn("Cancel"), withClass(s.dialog, "x")[0]]) assert.equal(b.attrs["aria-disabled"], undefined, "a fast answer flashes nothing");
  assert.equal(stepBtn("Delete").attrs["aria-busy"], undefined);
  assert.doesNotMatch(textOf(s.dialog), /Starting the cleanup…/);
  assert.equal(s.busy(), true, "the dialog may not close while it sends");
  click(stepBtn("Cancel"));
  click(stepBtn("Delete"));
  assert.equal(onStep(t), true, "and no button of it does anything");
  await delay();
  assert.deepEqual(calls.post, [["prune", { cutoff: "1700000000123456789", token: "tok" }]]);
  assert.equal(s.busy(), false);
  assert.equal(onStep(t), false, "the 202 closes the dialog");
  assert.equal(s.dialogOpen(), false);
  assert.match(pick("set-msg").textContent, /^A cleanup is running since .*: getting ready…$/);
  assert.equal(btn("Preview").disabled, true);
  assert.equal(globalThis.document.activeElement, heading(t), "Preview waits, so the focus goes to the Clean up heading");
  assert.equal(calls.reload, 0);
  await settle();
  assert.equal(calls.reload, 1, "the page is read again once the run ends");
  assert.match(pick("set-msg").textContent, /^Deleted 3 sessions and 12 calls\./);
  assert.equal(btn("Preview").disabled, false);
});

test("Cancel posts nothing, keeps the days and gives the focus back to Preview", async () => {
  const t = build();
  t.pick("set-days").value = "45";
  t.click(t.btn("Preview"));
  await delay();
  assert.ok(onStep(t));
  t.click(t.stepBtn("Cancel"));
  assert.equal(t.calls.post.length, 0);
  assert.equal(onStep(t), false);
  assert.equal(t.pick("set-days").value, "45", "the days are kept");
  assert.equal(globalThis.document.activeElement, t.btn("Preview"));
  t.click(t.stepBtn("Delete"));
  await delay();
  assert.equal(t.calls.post.length, 0, "the dropped offer's token is never sent");
});

test("leaving the page drops an open offer", async () => {
  const t = build();
  t.click(t.btn("Preview"));
  await delay();
  assert.ok(onStep(t));
  t.s.reset();
  assert.equal(onStep(t), false);
  assert.equal(t.s.dialogOpen(), false);
  t.click(t.stepBtn("Delete"));
  await delay();
  assert.equal(t.calls.post.length, 0);
});

test("a preview that answers after the page was left opens nothing", async () => {
  let answer;
  const t = build({ getJSON: () => new Promise((r) => { answer = r; }) });
  t.click(t.btn("Preview"));
  t.s.reset(); // another page is shown while it counts
  answer(preview());
  await delay();
  assert.equal(t.s.dialogOpen(), false);
  assert.equal(onStep(t), false);
  assert.equal(t.btn("Preview").disabled, false);
  t.click(t.btn("Preview"));
  answer(preview());
  await delay();
  assert.ok(onStep(t), "the next preview shows as usual");
});

test("nothing closes the dialog while the request is on its way", async () => {
  let answer;
  const t = build({ postJSON: () => new Promise((r) => { answer = r; }) });
  t.click(t.btn("Preview"));
  await delay();
  t.click(t.stepBtn("Delete"));
  assert.equal(t.s.busy(), true);
  t.click(t.stepBtn("Cancel"));
  t.click(withClass(t.s.dialog, "x")[0]);
  withClass(t.s.dialog, "call-scrim")[0].fire("click", {});
  t.s.reset(); // the reader goes back in the browser
  assert.ok(onStep(t), "every way out waits");
  answer({ ...RUNNING, phase: "prepare" });
  await settle();
  assert.equal(t.s.busy(), false);
  assert.equal(onStep(t), false);
});

test("a status read that started before Delete's answer cannot hide the run it started", async () => {
  // every status read waits until the test answers it
  const pending = [];
  const t = build({ status: () => new Promise((r) => pending.push(r)) });
  pending.shift()({ state: "idle" }); // the read the section makes when it is built
  await delay();
  // a read starts (the idle poll, or Settings opening) and is still on its way...
  const reading = t.s.status();
  assert.equal(pending.length, 1);
  t.click(t.btn("Preview"));
  await delay();
  // ...when Delete is pressed and the 202 says the run started
  t.click(t.stepBtn("Delete"));
  await delay();
  assert.doesNotMatch(t.s.indicator.className, /\boff\b/);
  // the read lands afterwards with the status from before the run
  pending.shift()({ state: "idle" });
  await reading;
  await delay();
  assert.doesNotMatch(t.s.indicator.className, /\boff\b/, "the stale idle answer is dropped");
  assert.match(t.pick("set-msg").textContent, /^A cleanup is running/);
  t.s.stop();
});

test("nothing older opens the same dialog with only Close", async () => {
  const t = build({ getJSON: async (_p, q) => preview({ days: q.days, sessions: 0, calls: 0 }) });
  t.click(t.btn("Preview"));
  await delay();
  assert.ok(onStep(t), "always the dialog, whatever the answer");
  assert.match(stepText(t), /Nothing to delete \| Nothing is older than 30 days\.$/);
  assert.deepEqual(shownButtons(t), ["Close"]);
  assert.equal(globalThis.document.activeElement, t.stepBtn("Close"));
  t.click(t.stepBtn("Close"));
  assert.equal(onStep(t), false);
  assert.equal(t.calls.post.length, 0);
});

test("a stopped cleanup with nothing older is still offered", async () => {
  const t = build({ getJSON: async (_p, q) => preview({ days: q.days, sessions: 0, calls: 0, interrupted: true }) });
  t.click(t.btn("Preview"));
  await delay();
  assert.deepEqual(shownButtons(t), ["Cancel", "Delete"]);
  assert.match(stepText(t), /An earlier cleanup stopped before its end; Delete finishes it\./);
});

test("a bad number shows its error in the dialog and fetches nothing", async () => {
  const t = build();
  t.pick("set-days").value = "0";
  t.click(t.btn("Preview"));
  await delay();
  assert.equal(t.calls.get.filter(([path]) => path === "prune/preview").length, 0);
  assert.ok(onStep(t));
  assert.match(stepText(t), /Check the number of days \| Enter a whole number of days, 1 to 36,500\./);
  assert.deepEqual(shownButtons(t), ["Close"]);
  assert.equal(globalThis.document.activeElement, t.stepBtn("Close"));
  t.click(t.stepBtn("Close"));
  t.pick("set-days").value = "30";
  t.pick("set-days").fire("keydown", { key: "Enter", preventDefault() {} });
  await delay();
  assert.deepEqual(shownButtons(t), ["Cancel", "Delete"], "Enter in the box previews too");
});

test("a failed preview shows its error in the dialog", async () => {
  const t = build({ getJSON: async () => { throw Object.assign(new Error("boom"), { status: 500, message: "store unavailable" }); } });
  t.click(t.btn("Preview"));
  await delay();
  assert.match(stepText(t), /Preview failed \| store unavailable/);
  assert.deepEqual(shownButtons(t), ["Close"]);
  assert.equal(t.pick("set-msg").textContent, "", "the section's line is not where errors go");
});

test("an expired token shows in the dialog in the place of what stays, posts once, and Delete stays disabled", async () => {
  const t = build({
    postJSON: async () => {
      throw Object.assign(new Error("expired"), { status: 403, code: "bad_token" });
    },
  });
  t.click(t.btn("Preview"));
  await delay();
  t.click(t.stepBtn("Delete"));
  await delay();
  await delay();
  assert.equal(t.calls.post.length, 1);
  assert.ok(t.s.dialogOpen(), "the dialog stays, so the message is read");
  const slot = withClass(t.s.dialog, "cleanup-slot")[0];
  const visible = slot.children.filter((e) => !e.hidden);
  assert.equal(visible.length, 1);
  assert.match(visible[0].textContent, /expired or was already used.*Preview again/);
  assert.deepEqual(shownButtons(t), ["Close", "Delete"], "Delete stays in place, so nothing moves");
  assert.equal(t.stepBtn("Delete").disabled, true, "the used preview cannot be sent again");
  assert.equal(t.stepBtn("Delete").attrs["aria-disabled"], undefined);
  assert.equal(globalThis.document.activeElement, t.stepBtn("Close"));
  assert.equal(t.calls.reload, 0);
  t.click(t.stepBtn("Close"));
  assert.equal(t.s.dialogOpen(), false);
});

test("a running cleanup is said in words in the dialog", async () => {
  const t = build({
    postJSON: async () => {
      throw Object.assign(new Error("running"), { status: 409, code: "prune_running" });
    },
  });
  t.click(t.btn("Preview"));
  await delay();
  t.click(t.stepBtn("Delete"));
  await delay();
  await delay();
  assert.match(stepText(t), /A cleanup is already running\./);
});

test("the result stays until the next preview", async () => {
  const again = build({ statuses: [DONE] });
  await settle();
  assert.match(again.pick("set-msg").textContent, /^Deleted 3 sessions/);
  assert.equal(again.calls.reload, 0, "a result found on arrival reloads nothing");
  again.pick("set-days").value = "31";
  again.pick("set-days").fire("input", {});
  assert.match(again.pick("set-msg").textContent, /^Deleted 3 sessions/, "typing a number keeps it");
  again.click(again.btn("Preview"));
  await delay();
  assert.equal(again.pick("set-msg").textContent, "");
});

test("after a reload or in a second tab, a running cleanup is shown and Preview waits", async () => {
  const { pick, btn, click, calls, s } = build({ statuses: [RUNNING, RUNNING] });
  await delay();
  assert.match(pick("set-msg").textContent, /^A cleanup is running since .*: deleting sessions, 3 of 33 sessions done…$/);
  assert.equal(btn("Preview").disabled, true);
  click(btn("Preview"));
  pick("set-days").fire("keydown", { key: "Enter", preventDefault() {} });
  await settle();
  assert.equal(calls.get.filter(([path]) => path === "prune/preview").length, 0, "no preview while it runs");
  assert.equal(s.dialogOpen(), false);
  assert.equal(calls.reload, 1, "the page is read again when the run it watched ends");
  assert.equal(btn("Preview").disabled, false);
});

test("an offer on screen when a run starts elsewhere loses its Delete and says why", async () => {
  const t = build();
  t.click(t.btn("Preview"));
  await delay();
  assert.deepEqual(shownButtons(t), ["Cancel", "Delete"]);
  statusesFor(t.s).push(RUNNING);
  await t.s.status();
  assert.deepEqual(shownButtons(t), ["Close", "Delete"]);
  assert.equal(t.stepBtn("Delete").disabled, true);
  assert.match(stepText(t), /A cleanup is already running\./);
  assert.equal(t.btn("Preview").disabled, true);
  t.click(t.stepBtn("Close"));
  assert.equal(globalThis.document.activeElement, heading(t), "Preview waits, so the heading has the focus");
  await settle();
});

test("a run of the schedule is named, and one that deleted nothing is not shown", () => {
  assert.equal(c.progressText({ state: "running", source: "schedule", phase: "hide", sessions_total: 4 }),
    "The scheduled cleanup (capture.keep_days) is running: hiding the old sessions (4)…");
  assert.equal(c.progressText({ state: "running", source: "page", phase: "free", sessions_done: 4, sessions_total: 4 }),
    "A cleanup is running: freeing space, 4 of 4 sessions done…");
  assert.equal(c.progressText({ state: "running", phase: "prepare" }), "A cleanup is running: getting ready…");
  assert.match(c.statusText({ state: "done", source: "schedule", result: RESULT }), /^The scheduled cleanup \(capture\.keep_days\): Deleted 3 sessions/);
  assert.equal(c.statusText({ state: "done", source: "schedule", result: { ...RESULT, sessions: 0, calls: 0 } }), "");
  assert.equal(c.statusText({ state: "idle" }), "");
  assert.equal(c.statusText({ state: "failed", error: { code: "prune_failed", message: "x" } }), "The cleanup stopped before it finished. No session is half deleted; run it again.");
  assert.equal(c.statusText({ state: "failed", error: { code: "older_writer", message: "x" } }), "An older gateway is still writing to this store. Restart the gateway with this version, then try again.");
});

test("a failed run is said as an error", async () => {
  const t = build({ statuses: [RUNNING, { state: "failed", source: "page", error: { code: "prune_failed", message: "x" } }] });
  await settle();
  assert.match(t.pick("set-msg").textContent, /^The cleanup stopped before it finished/);
  assert.match(t.pick("set-msg").className, /\bbad\b/);
});

test("calls not indexed yet are named in the estimate, and an older gateway is said in words", () => {
  const p = { days: 30, sessions: 2, calls: 5, hook_events: 0, effects: 0, pending: 0, blob_bytes: 0, inline_bytes: 0, unindexed: 3 };
  assert.match(c.previewText(p), /The space estimate leaves out 3 calls stored before the upgrade and not indexed yet\.$/);
  assert.match(c.previewText({ ...p, unindexed: 1 }), /leaves out 1 call stored/);
  assert.equal(c.previewText({ ...p, unindexed: 0 }).includes("indexed"), false);
  assert.match(c.errorText({ status: 409, code: "older_writer" }), /older gateway/);
  assert.equal(c.errorText({ status: 409, code: "prune_running" }), "A cleanup is already running.");
});

// ---- round 4, item 1: the header's indicator ----

test("the progress share counts sessions from the delete phase on", () => {
  assert.equal(c.progressShare({ state: "running", phase: "prepare", sessions_total: 6 }), null);
  assert.equal(c.progressShare({ state: "running", phase: "hide", sessions_total: 6 }), null);
  assert.equal(c.progressShare({ state: "running", phase: "delete", sessions_total: 0 }), null);
  assert.equal(c.progressShare({ state: "running", phase: "delete", sessions_done: 3, sessions_total: 6 }), 0.5);
  assert.equal(c.progressShare({ state: "running", phase: "free", sessions_done: 6, sessions_total: 6 }), 1);
});

test("the indicator is a status, not a control: invisible until a run goes on, then its tooltip and live text say the progress", async () => {
  const t = build({ statuses: [RUNNING, DONE] });
  const ind = t.s.indicator;
  assert.equal(ind.tagName, "span", "not a button");
  assert.equal(ind.attrs.role, "status");
  assert.equal(ind.attrs["aria-live"], "polite");
  assert.equal(ind.tabIndex, undefined, "keyboard focus skips it");
  assert.equal(ind.listeners && ind.listeners.click, undefined, "a click does nothing");
  assert.match(ind.className, /\boff\b/, "built invisible, but built: the header keeps its space");
  assert.equal(ind.attrs["aria-hidden"], "true");
  const said = withClass(ind, "sr-only")[0];
  assert.equal(said.textContent, "");
  await delay();
  assert.doesNotMatch(ind.className, /\boff\b/);
  assert.equal(ind.attrs["aria-hidden"], undefined);
  assert.match(said.textContent, /^A cleanup is running since .*: deleting sessions, 3 of 33 sessions done…$/);
  assert.equal(ind.title, said.textContent, "the tooltip says the same");
  assert.equal(t.pick("set-status").attrs["aria-live"], "off", "the progress is read out once, by the header");
  assert.doesNotMatch(ind.title, /Open Storage/);
  const ring = withClass(ind, "cleanup-ring")[0];
  assert.equal(ring.styleProps["--p"], String(3 / 33));
  await settle();
  assert.match(ind.className, /\boff\b/, "gone once the run ends");
  assert.equal(said.textContent, "");
  assert.equal(t.pick("set-status").attrs["aria-live"], "polite", "the section reads the result out");
  assert.deepEqual(t.calls.standIn, [true, false], "it takes the live dot's place while the run goes on, then gives it back; the first idle status tells nothing");
});

test("before a count, the indicator turns without a share", async () => {
  const t = build({ statuses: [{ ...RUNNING, phase: "hide", sessions_done: 0 }, DONE] });
  await delay();
  assert.match(t.s.indicator.className, /\bbusy\b/);
  await settle();
});

test("while idle the status is read again, so a run the schedule starts shows in the header", async () => {
  const t = build({ idlePollMs: 1, pollMs: 60000, statuses: [{ state: "idle" }, { state: "idle" }, { ...RUNNING, source: "schedule" }] });
  const until = Date.now() + 2000;
  while (/\boff\b/.test(t.s.indicator.className) && Date.now() < until) await new Promise((r) => setTimeout(r, 5));
  assert.doesNotMatch(t.s.indicator.className, /\boff\b/);
  assert.match(t.s.indicator.title, /^The scheduled cleanup \(capture\.keep_days\) is running/);
  t.s.stop();
});

// ---- older calls being made smaller (spec 078) ----

const sizes = (convert) => ({ total: 10, database: 5, wal: 1, blobs: 4, blob_files: 2, free: 1, ...(convert ? { convert } : {}) });
const usedText = (t) => t.pick("set-total").children[1].textContent;
const wait = (ms) => new Promise((r) => setTimeout(r, ms));

test("the line of the total says how far making older calls smaller is", () => {
  assert.equal(c.usedWords(undefined), "used on disk");
  assert.equal(c.usedWords({ state: "running", done: 1240, total: 5300 }), "used on disk · making older calls smaller, 1,240 of 5,300");
  assert.equal(c.usedWords({ state: "waiting", waiting: "disk", done: 0, total: 3 }), "used on disk · making older calls smaller, 0 of 3");
});

test("the open page follows the progress by itself and drops it when done", async () => {
  const answers = [sizes({ state: "running", done: 1, total: 3 }), sizes({ state: "waiting", done: 2, total: 3, waiting: "recording" })];
  let reads = 0;
  const t = build({ usageMs: 1, usageIdleMs: 1, storage: () => (reads++, answers.length ? answers.shift() : sizes()) });
  const line = t.pick("set-total");
  const parts = line.children.length;
  await t.s.refresh();
  assert.equal(usedText(t), "used on disk · making older calls smaller, 1 of 3");
  for (let i = 0; i < 100 && usedText(t) !== "used on disk"; i++) await wait(2);
  assert.equal(usedText(t), "used on disk");
  assert.equal(t.pick("set-total"), line, "the same line");
  assert.equal(line.children.length, parts, "no place is added for the progress or left empty");

  // leaving the page ends the reads
  t.s.reset();
  await wait(5);
  const seen = reads;
  await wait(20);
  assert.equal(reads, seen);
  t.s.stop();
});

test("a failed read keeps the words and the next one comes", async () => {
  let n = 0;
  const t = build({
    usageMs: 1,
    usageIdleMs: 1,
    storage: () => {
      n++;
      if (n === 2) throw new Error("gone");
      return sizes(n < 3 ? { state: "running", done: 1, total: 3 } : undefined);
    },
  });
  await t.s.refresh();
  for (let i = 0; i < 100 && n < 3; i++) await wait(2);
  await wait(2);
  assert.equal(usedText(t), "used on disk");
  t.s.stop();
});
