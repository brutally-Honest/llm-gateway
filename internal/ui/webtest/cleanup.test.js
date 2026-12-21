import test from "node:test";
import assert from "node:assert/strict";
import { all, byTag, installDom, withClass } from "./dom-stub.js";

// Storage and cleanup by age (spec 061): the pure text, and the preview → confirm → post flow.

installDom();
const c = await import("../web/cleanup.js");

const preview = (over = {}) => ({
  days: 30, cutoff: "1700000000123456789", cutoff_time: "2023-11-14T22:13:20Z", sessions: 3, calls: 12,
  hook_events: 0, effects: 0, blob_files: 4, blob_bytes: 3 * 1024 * 1024, inline_bytes: 2048, pending: 0, token: "tok", expires_at: "x", ...over,
});

test("bytes are shown in 1024 units up to TB", () => {
  assert.equal(c.formatBytes(0), "0 B");
  assert.equal(c.formatBytes(1023), "1023 B");
  assert.equal(c.formatBytes(1536), "1.5 KB");
  assert.equal(c.formatBytes(1.2 * 1024 ** 3), "1.2 GB");
  assert.equal(c.formatBytes(5 * 1024 ** 4), "5.0 TB");
  assert.equal(c.formatBytes(undefined), "—");
  assert.equal(c.formatBytes(-1), "—");
});

test("the disk-usage line names every part", () => {
  const t = c.storageText({ total: 1.2 * 1024 ** 3, database: 300 * 1024 ** 2, wal: 4 * 1024 ** 2, blobs: 900 * 1024 ** 2, blob_files: 12345, free: 20 * 1024 ** 2 });
  assert.equal(t, "Store: 1.2 GB — database 300.0 MB, WAL 4.0 MB, blob files 900.0 MB (12,345 files), free inside the database 20.0 MB");
  const one = c.storageText({ total: 2048, database: 1024, wal: 0, blobs: 137, blob_files: 1, free: 0 });
  assert.match(one, /\(1 file\)/);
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
  const calls = { get: [], post: [], reload: 0 };
  const statuses = [...(over.statuses || [])];
  const deps = {
    pollMs: over.pollMs || 0,
    idlePollMs: over.idlePollMs || 0,
    openSettings: (at) => {
      calls.opened = at;
    },
    getJSON: async (path, params) => {
      calls.get.push([path, params]);
      if (path === "storage") return { total: 10, database: 5, wal: 1, blobs: 4, blob_files: 2, free: 1 };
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
  // the dialog's own buttons: its Delete has the area's label too
  const dlgBtn = (text) => byTag(byTag(s.el, "dialog")[0], "button").find((b) => b.textContent === text);
  const click = (b) => b.fire("click", {});
  return { s, calls, pick, btn, dlgBtn, click };
}

test("the area starts with its lines in place and no Delete button", () => {
  const { s, pick, btn } = build();
  assert.equal(pick("sp-storage-line").textContent, "Store: …");
  assert.equal(btn("Delete").hidden, true);
  assert.equal(pick("sp-days").value, "30");
  assert.ok(all(s.el).some((e) => e.tagName === "dialog"), "the confirm dialog is built once, not on demand");
});

test("preview, then Delete… opens the dialog with Cancel focused, then Delete posts the cutoff and token", async () => {
  const { s, calls, pick, btn, dlgBtn, click } = build();
  await s.refresh();
  assert.match(pick("sp-storage-line").textContent, /^Store: 10 B — database 5 B/);
  click(btn("Preview"));
  await delay();
  assert.deepEqual(calls.get.at(-1), ["prune/preview", { days: 30 }]);
  assert.match(pick("sp-storage-msg").textContent, /3 sessions and 12 calls would go/);
  assert.equal(btn("Delete").hidden, false);
  click(btn("Delete"));
  const dlg = all(s.el).find((e) => e.tagName === "dialog");
  assert.equal(dlg.open, true);
  assert.equal(globalThis.document.activeElement, btn("Cancel"), "Cancel has the focus");
  assert.ok(s.isDialogOpen());
  statusesFor(s).push(RUNNING, DONE);
  click(dlgBtn("Delete"));
  await delay();
  assert.deepEqual(calls.post, [["prune", { cutoff: "1700000000123456789", token: "tok" }]]);
  // review 2, item 1: the 202 closes the dialog and the area follows the run
  assert.equal(dlg.open, false);
  assert.match(pick("sp-storage-msg").textContent, /^A cleanup is running since .*: getting ready…$/);
  assert.equal(btn("Preview").disabled, true);
  assert.equal(calls.reload, 0);
  await settle();
  assert.equal(calls.reload, 1, "the list is read again once the run ends");
  assert.match(pick("sp-storage-msg").textContent, /^Deleted 3 sessions and 12 calls\./);
  assert.equal(btn("Preview").disabled, false);
});

test("Cancel posts nothing", async () => {
  const { s, calls, btn, dlgBtn, click } = build();
  click(btn("Preview"));
  await delay();
  click(btn("Delete"));
  click(btn("Cancel"));
  assert.equal(calls.post.length, 0);
  assert.equal(s.isDialogOpen(), false);
});

test("a bad number asks again and fetches nothing; changing the number drops the preview", async () => {
  const { calls, pick, btn, click } = build();
  pick("sp-days").value = "0";
  click(btn("Preview"));
  await delay();
  assert.equal(calls.get.filter(([path]) => path === "prune/preview").length, 0);
  assert.match(pick("sp-storage-msg").textContent, /whole number of days, 1 to 36,500/);
  pick("sp-days").value = "30";
  click(btn("Preview"));
  await delay();
  assert.equal(btn("Delete").hidden, false);
  pick("sp-days").value = "31";
  pick("sp-days").fire("input", {});
  assert.equal(btn("Delete").hidden, true);
});

test("nothing older shows no Delete button", async () => {
  const { pick, btn, click } = build({ getJSON: async (_p, q) => preview({ days: q.days, sessions: 0, calls: 0 }) });
  click(btn("Preview"));
  await delay();
  assert.equal(pick("sp-storage-msg").textContent, "Nothing is older than 30 days.");
  assert.equal(btn("Delete").hidden, true);
});

test("an expired token says to preview again, keeps the dialog's message and posts once", async () => {
  const { s, calls, pick, btn, dlgBtn, click } = build({
    postJSON: async () => {
      throw Object.assign(new Error("expired"), { status: 403, code: "bad_token" });
    },
  });
  click(btn("Preview"));
  await delay();
  click(btn("Delete"));
  click(dlgBtn("Delete"));
  await delay();
  await delay();
  assert.equal(calls.post.length, 1);
  assert.match(pick("sp-storage-msg").textContent, /Preview again/);
  assert.equal(calls.reload, 0);
  assert.ok(s.isDialogOpen(), "the dialog stays until Cancel, so the message is read");
  assert.equal(dlgBtn("Delete").disabled, true, "the used preview cannot be sent again");
  click(btn("Cancel"));
  assert.equal(s.isDialogOpen(), false);
});

test("a running cleanup is said in words", async () => {
  const { pick, btn, dlgBtn, click } = build({
    postJSON: async () => {
      throw Object.assign(new Error("running"), { status: 409, code: "prune_running" });
    },
  });
  click(btn("Preview"));
  await delay();
  click(btn("Delete"));
  click(dlgBtn("Delete"));
  await delay();
  await delay();
  assert.equal(pick("sp-storage-msg").textContent, "A cleanup is already running.");
});

test("the result survives a redraw of the page until the next preview", async () => {
  // the page is built again (the reload after a cleanup, another tab): the server still has the result
  const again = build({ statuses: [DONE] });
  await settle();
  assert.match(again.pick("sp-storage-msg").textContent, /^Deleted 3 sessions/);
  assert.equal(again.calls.reload, 0, "a result found on arrival reloads nothing");
  again.click(again.btn("Preview"));
  await delay();
  assert.match(again.pick("sp-storage-msg").textContent, /would go/);
});

test("after a reload or in a second tab, a running cleanup is shown and Preview waits", async () => {
  const { pick, btn, click, calls } = build({ statuses: [RUNNING, RUNNING] });
  await delay();
  assert.match(pick("sp-storage-msg").textContent, /^A cleanup is running since .*: deleting sessions, 3 of 33 sessions done…$/);
  assert.equal(btn("Preview").disabled, true);
  assert.equal(btn("Delete").hidden, true);
  click(btn("Preview"));
  pick("sp-days").fire("keydown", { key: "Enter", preventDefault() {} });
  await settle();
  assert.equal(calls.get.filter(([path]) => path === "prune/preview").length, 0, "no preview while it runs");
  assert.equal(calls.reload, 1, "the list is read again when the run it watched ends");
  assert.equal(btn("Preview").disabled, false);
});

test("a preview on screen when a run starts elsewhere loses its Delete", async () => {
  const t = build();
  t.click(t.btn("Preview"));
  await delay();
  assert.equal(t.btn("Delete").hidden, false);
  statusesFor(t.s).push(RUNNING);
  await t.s.status();
  assert.equal(t.btn("Delete").hidden, true);
  assert.equal(t.btn("Delete").disabled, true);
  assert.equal(t.btn("Preview").disabled, true);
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
  assert.match(t.pick("sp-storage-msg").textContent, /^The cleanup stopped before it finished/);
  assert.match(t.pick("sp-storage-msg").className, /error/);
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

test("the indicator is invisible and out of the Tab order until a run goes on, then names it and opens Settings at Storage", async () => {
  const t = build({ statuses: [RUNNING, DONE] });
  const ind = t.s.indicator;
  assert.equal(ind.tagName, "button");
  assert.match(ind.className, /\boff\b/, "built invisible, but built: the header keeps its space");
  assert.equal(ind.tabIndex, -1);
  assert.equal(ind.attrs["aria-hidden"], "true");
  await delay();
  assert.doesNotMatch(ind.className, /\boff\b/);
  assert.equal(ind.tabIndex, 0);
  assert.equal(ind.attrs["aria-hidden"], undefined);
  assert.match(ind.attrs["aria-label"], /^A cleanup is running since .*: deleting sessions, 3 of 33 sessions done… Open Storage in Settings\.$/);
  assert.equal(ind.title, ind.attrs["aria-label"], "the tooltip says the same");
  const ring = withClass(ind, "cleanup-ring")[0];
  assert.equal(ring.styleProps["--p"], String(3 / 33));
  ind.fire("click", {});
  assert.equal(t.calls.opened, withClass(t.s.el, "setting-name")[0], "opens Settings at the Storage heading");
  assert.equal(t.calls.opened.textContent, "Storage");
  await settle();
  assert.match(ind.className, /\boff\b/, "gone once the run ends");
  assert.equal(ind.tabIndex, -1);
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
  assert.match(t.s.indicator.attrs["aria-label"], /^The scheduled cleanup \(capture\.keep_days\) is running/);
  t.s.stop();
});
