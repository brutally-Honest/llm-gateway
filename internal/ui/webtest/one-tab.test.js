import test from "node:test";
import assert from "node:assert/strict";
import { Worker } from "node:worker_threads";

// spec 066 AC14, AC16: the gateway's page never runs out of connections, in a tab used for a
// long time and in many tabs at once. The browser is a model (ADR 0013: the gate has no real
// one), with the rules that made requests wait for good: six connections to one address over all
// tabs, and a page that is left is kept, frozen, with whatever it has open.
// docs/manual-checks/one-tab.mjs does the same in a real Chrome.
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

// Browser owns the connections. A request holds one until it is answered, a stream until the
// page closes it or goes.
class Browser {
  open = new Map(); // what holds a connection: "page/id" -> { page, id, url, stream }
  queue = [];
  asked = []; // the path of every request, in order
  pages = 0;

  key = (page, id) => `${page.n}/${id}`;
  ask(r) {
    this.asked.push(r.url.split("?")[0]);
    this.queue.push(r);
    this.pump();
  }
  pump() {
    while (this.open.size < CONNECTIONS && this.queue.length) {
      const r = this.queue.shift();
      this.open.set(this.key(r.page, r.id), r);
      setImmediate(() => {
        const path = r.url.split("?")[0];
        // a frozen page runs no code: its answer arrives, and is not heard
        if (!r.page.frozen) r.page.worker.postMessage({ type: "answer", id: r.id, status: r.stream || replies[path] ? 200 : 404, body: replies[path] ?? { error: { code: "not_found", message: path } } });
        if (r.stream) return;
        r.page.finished++;
        this.free(r.page, r.id);
      });
    }
  }
  free(page, id) {
    this.open.delete(this.key(page, id));
    this.queue = this.queue.filter((r) => r.page !== page || r.id !== id);
    this.pump();
  }
  streams = (page) => [...this.open.values()].filter((r) => r.stream && (!page || r.page === page));
  waiting = (page) => [...[...this.open.values()].filter((r) => !r.stream), ...this.queue].filter((r) => !page || r.page === page).map((r) => r.url);
  // until waits for ok to hold a few times in a row. The model answers within a millisecond, so
  // what has not come after ten seconds never will.
  async until(what, ok) {
    const end = Date.now() + 10000;
    for (let quiet = 0; quiet < 5; ) {
      await new Promise((r) => setTimeout(r, 1));
      quiet = ok() ? quiet + 1 : 0;
      if (Date.now() > end) assert.fail(`${what}: still waiting for ${this.waiting().join(", ") || "nothing"}; ${this.streams().length} of ${CONNECTIONS} connections are held by streams (${this.streams().map((r) => `page ${r.page.n}`).join(", ")})`);
    }
  }
}

class Tab {
  kept = [];
  page = null;
  constructor(browser = new Browser()) {
    this.browser = browser;
  }
  tell(page, msg) {
    return new Promise((done) => {
      page.done = done;
      if (msg) page.worker.postMessage(msg);
    });
  }
  // idle waits until the page has asked for its data and every request of the browser has
  // ended, with this many streams open: the page's own, or none
  async idle(what, streams = 1) {
    await this.browser.until(what, () => this.page.finished && !this.browser.waiting().length && this.browser.streams().length === streams);
    this.page.finished = 0;
  }
  async load(hash, hidden = false) {
    const page = { n: ++this.browser.pages, frozen: false, finished: 0 };
    page.worker = new Worker(new URL("./one-tab-page.js", import.meta.url), { workerData: { hash, hidden } });
    page.worker.on("error", (e) => assert.fail(e));
    page.worker.on("message", (m) => {
      if (m.type === "done") page.done();
      else if (m.type === "close") this.browser.free(page, m.id);
      else this.browser.ask({ page, id: m.id, url: m.url, stream: m.type === "stream" });
    });
    this.page = page;
    await this.tell(page);
  }
  hide = (hidden) => this.tell(this.page, { type: "hidden", hidden });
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
    for (const r of [...this.browser.open.values(), ...this.browser.queue]) if (r.page === page) this.browser.free(page, r.id);
    await page.worker.terminate();
  }
  async close() {
    for (const p of [...this.kept, this.page]) if (p) await this.end(p);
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
      await tab.idle(`move ${i} to ${hash}`); // every page holds one stream: its live state is true on all (073)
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
    assert.equal(tab.browser.streams().length, 0, "the page that was left holds nothing");
    await tab.load("#/ungrouped");
    await tab.idle("the second page");
    tab.browser.asked = [];
    await tab.back();
    await tab.idle("back");
    assert.deepEqual(tab.browser.streams().map((r) => r.url), ["/api/stream"]);
    for (const path of ["/api/stream", "/api/sessions", "/api/ungrouped", "/api/today"]) assert.ok(tab.browser.asked.includes(path), `${path} is read again`);
  } finally {
    await tab.close();
  }
});

// AC16: a hidden tab closes its stream, so any number of tabs share the six connections
test("tenLiveTabsTakeTurnsAndEveryRequestOfTheOneInFrontFinishes", async () => {
  const browser = new Browser();
  const places = ["#/", "#/sessions/s1", "#/effects/unassigned"];
  const tabs = [];
  let front = null;
  const show = async (tab) => {
    if (front) await front.hide(true);
    front = tab;
    tab.page.finished = 0;
    await tab.hide(false);
  };
  // the tab in front has its stream, and all it asked for has ended
  const settled = (what) => browser.until(what, () => !browser.waiting(front.page).length && browser.streams(front.page).length === 1);
  try {
    for (let i = 0; i < 10; i++) {
      if (front) await front.hide(true);
      front = new Tab(browser);
      tabs.push(front);
      await front.load(places[i % 3]);
      await settled(`tab ${i + 1} opened`);
      assert.ok(front.page.finished > 0);
    }
    for (let i = 1; i <= 30; i++) {
      const n = (i * 7) % 10;
      await show(tabs[n]);
      await settled(`switch ${i}, to tab ${n + 1}`);
    }
    await browser.until("only the tab in front stays connected", () => browser.streams().length === 1 && browser.streams(front.page).length === 1);

    // away long enough to close: the rows and numbers are read again
    const [list, other] = [tabs[0], tabs[3]];
    await show(list);
    await settled("the list");
    await show(other);
    await browser.until("the list closes its stream", () => !browser.streams(list.page).length);
    browser.asked = [];
    await show(list);
    await browser.until("the list reads again", () => list.page.finished >= 4 && !browser.waiting().length);
    for (const path of ["/api/stream", "/api/sessions", "/api/ungrouped", "/api/today"]) assert.ok(browser.asked.includes(path), `${path} is read again`);

    // a quick look at another tab: nothing is closed, opened or read again
    browser.asked = [];
    await list.hide(true);
    await list.hide(false);
    await new Promise((r) => setTimeout(r, 100));
    // (each page asks for the cleanup's status every few seconds, whatever happens)
    assert.deepEqual(browser.asked.filter((p) => p !== "/api/prune/status"), []);
    assert.equal(browser.streams(list.page).length, 1);
  } finally {
    for (const t of tabs) await t.close();
  }
});

test("aTabOpenedInTheBackgroundConnectsWhenItIsFirstSeen", async () => {
  const browser = new Browser();
  const tabs = [];
  try {
    for (const hash of ["#/", "#/sessions/s1", "#/effects/unassigned"]) {
      const tab = new Tab(browser);
      tabs.push(tab);
      await tab.load(hash, true);
      await tab.idle(`${hash} in the background`, 0);
      await tab.hide(false);
      await tab.idle(`${hash} seen`, 1);
      await tab.hide(true);
      await browser.until(`${hash} hidden again`, () => !browser.streams().length);
    }
  } finally {
    for (const t of tabs) await t.close();
  }
});
