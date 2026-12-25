import test from "node:test";
import assert from "node:assert/strict";
import { Worker } from "node:worker_threads";

// spec 066 AC14: a tab used for a long time never runs out of connections. The browser is a
// model (ADR 0013: the gate has no real one), with the two rules that made requests wait for
// good: six connections to one address, and a page that is left is kept, frozen, with whatever
// it has open. docs/manual-checks/one-tab.mjs does the same in a real Chrome.
const CONNECTIONS = 6;
const KEPT_PAGES = 6;

const at = "2026-01-01T00:00:00Z";
const session = { id: "s1", title: "Seeded", client: "c", models: ["m"], first_at: at, last_at: at, exchange_count: 1, model_calls: 1, main_errors: 0, active: true, usage: {}, tool_states: {} };
const none = { items: [], coverage: "" };
const replies = {
  "/api/sessions": { items: [session], next_after: null, total: 1, scanned: 1 },
  "/api/ungrouped": { items: [], next_after: null },
  "/api/today": { sessions: 1, model_calls: 1, usage: {}, daily: [] },
  "/api/uncaptured": { known: true, count: 0 },
  "/api/health": { status: "ok" },
  "/api/prune/status": { running: false },
  "/api/effects/unassigned": { effects: [] },
  "/api/effects/unassigned/groups": { connections: 0, harness: 0, groups: [] },
  "/api/sessions/s1/view": {
    version: "v1",
    overview: { title: "Seeded", status: { glyph: "●", word: "active" }, client: "c", key: "k", models: ["m"], time: {}, files: {}, commands: {}, sites: {}, context: {}, needs_look: [], tokens: {} },
    side_calls: [], between: [], turns: [], files: { changed: [], read: [], searches: [], coverage: "" }, commands: none, sites: none, context: { main: [], subs: [], coverage: "" },
  },
};

class Tab {
  open = new Map(); // what holds a connection: "page/id" -> { page, url, stream }
  queue = [];
  kept = [];
  page = null;
  asked = []; // the path of every request, in order
  finished = 0;
  loads = 0;

  key = (page, id) => `${page.n}/${id}`;
  pump() {
    while (this.open.size < CONNECTIONS && this.queue.length) {
      const r = this.queue.shift();
      this.open.set(this.key(r.page, r.id), r);
      setImmediate(() => {
        const path = r.url.split("?")[0];
        // a frozen page runs no code: its answer arrives, and is not heard
        if (!r.page.frozen) r.page.worker.postMessage({ type: "answer", id: r.id, status: r.stream || replies[path] ? 200 : 404, body: replies[path] ?? { error: { code: "not_found", message: path } } });
        if (r.stream) return;
        this.finished++;
        this.free(r.page, r.id);
      });
    }
  }
  free(page, id) {
    this.open.delete(this.key(page, id));
    this.queue = this.queue.filter((r) => r.page !== page || r.id !== id);
    this.pump();
  }
  streams = () => [...this.open.values()].filter((r) => r.stream);
  asks = () => [...this.open.values(), ...this.queue].filter((r) => !r.stream || this.queue.includes(r)).map((r) => r.url);

  tell(page, msg) {
    return new Promise((done) => {
      page.done = done;
      if (msg) page.worker.postMessage(msg);
    });
  }
  // idle waits until the page has asked for its data, every request has ended and only the
  // page on screen has a stream (or none does). The model answers within a millisecond, so
  // what has not ended after ten seconds never will.
  async idle(what, streams = 1) {
    const until = Date.now() + 10000;
    for (let quiet = 0; quiet < 5; ) {
      await new Promise((r) => setTimeout(r, 1));
      quiet = this.asks().length || !this.finished || this.streams().length !== streams ? 0 : quiet + 1;
      if (Date.now() > until) assert.fail(`${what}: ${this.finished} requests ended, still waiting for ${this.asks().join(", ") || "none"}; ${this.streams().length} of ${CONNECTIONS} connections are held by streams, want ${streams}`);
    }
    this.finished = 0;
  }
  async load(hash) {
    const page = { n: ++this.loads, frozen: false };
    page.worker = new Worker(new URL("./one-tab-page.js", import.meta.url), { workerData: { hash } });
    page.worker.on("error", (e) => assert.fail(e));
    page.worker.on("message", (m) => {
      if (m.type === "done") page.done();
      else if (m.type === "close") this.free(page, m.id);
      else {
        this.asked.push(m.url.split("?")[0]);
        this.queue.push({ page, id: m.id, url: m.url, stream: m.type === "stream" });
        this.pump();
      }
    });
    this.page = page;
    await this.tell(page);
  }
  async leave() {
    const page = this.page;
    await this.tell(page, { type: "pagehide", persisted: true });
    page.frozen = true;
    this.kept.push(page);
    if (this.kept.length > KEPT_PAGES) await this.end(this.kept.shift());
  }
  async back() {
    const page = this.kept.pop();
    await this.end(this.page);
    page.frozen = false;
    this.page = page;
    await this.tell(page, { type: "pageshow", persisted: true });
  }
  async end(page) {
    for (const r of [...this.open.values(), ...this.queue]) if (r.page === page) this.free(page, r.id);
    await page.worker.terminate();
  }
  async close() {
    for (const p of [...this.kept, this.page]) await this.end(p);
  }
}

test("everyRequestFinishesAfterThirtyLoadsAndThirtyMovesInOneTab", async () => {
  const tab = new Tab();
  try {
    await tab.load("#/");
    await tab.idle("the first page");
    for (let i = 1; i <= 30; i++) {
      await tab.leave();
      await tab.load(i % 2 ? "#/" : "#/sessions/s1");
      await tab.idle(`load ${i}`);
    }
    const places = ["#/sessions/s1", "#/", "#/ungrouped", "#/effects/unassigned", "#/?kind=look"];
    for (let i = 1; i <= 30; i++) {
      const hash = places[i % places.length];
      await tab.tell(tab.page, { type: "go", hash });
      await tab.idle(`move ${i} to ${hash}`, hash === "#/ungrouped" ? 0 : 1);
    }
  } finally {
    await tab.close();
  }
});

// AC15: the Back button shows the kept page; it is live again and has what it missed
test("aPageBroughtBackIsLiveAndReadsItsRowsAgain", async () => {
  const tab = new Tab();
  try {
    await tab.load("#/");
    await tab.idle("the first page");
    await tab.leave();
    assert.equal(tab.streams().length, 0, "the page that was left holds nothing");
    await tab.load("#/ungrouped");
    await tab.idle("the second page", 0);
    tab.asked = [];
    await tab.back();
    await tab.idle("back");
    assert.deepEqual(tab.streams().map((r) => r.url), ["/api/stream"]);
    for (const path of ["/api/stream", "/api/sessions", "/api/ungrouped", "/api/today"]) assert.ok(tab.asked.includes(path), `${path} is read again`);
  } finally {
    await tab.close();
  }
});
