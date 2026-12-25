// One loaded page of one-tab.test.js: the real app.js and its modules in a thread of their own,
// so each load starts from nothing, as in a browser. Its requests and streams are asked of the
// main thread, which plays the browser: it owns the connections and says when a page is left.
import { parentPort, workerData } from "node:worker_threads";
import { StubElement, installDom } from "./dom-stub.js";

installDom();
const nodes = new Map();
const listeners = {};
const fire = (name, e = {}) => (listeners[name] || []).forEach((fn) => fn(e));
const waiting = new Map();
let last = 0;
const ask = (msg) => {
  const id = ++last;
  parentPort.postMessage({ ...msg, id });
  return id;
};

class PageEventSource {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSED = 2;
  readyState = PageEventSource.CONNECTING;
  constructor(url) {
    this.id = ask({ type: "stream", url });
    waiting.set(this.id, () => {
      this.readyState = PageEventSource.OPEN;
      if (this.onopen) this.onopen();
    });
  }
  addEventListener() {}
  close() {
    this.readyState = PageEventSource.CLOSED;
    waiting.delete(this.id);
    parentPort.postMessage({ type: "close", id: this.id });
  }
}

// node warns, once per thread, when its own localStorage is read without a file
Object.defineProperty(globalThis, "localStorage", { value: undefined, configurable: true });
// the page's waits (three seconds before a hidden tab closes its stream) pass 100 times faster
const wait = globalThis.setTimeout;
globalThis.setTimeout = (fn, ms = 0, ...args) => wait(fn, ms / 100, ...args);

const docListeners = {};
let hash = workerData.hash;
Object.assign(document, {
  hidden: Boolean(workerData.hidden),
  addEventListener: (name, fn) => (docListeners[name] ||= []).push(fn),
  getElementById: (id) => {
    if (!nodes.has(id)) nodes.set(id, new StubElement("div"));
    return nodes.get(id);
  },
  documentElement: Object.assign(new StubElement("html"), { scrollHeight: 0 }),
  createDocumentFragment: () => new StubElement("fragment"),
  createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
});
Object.assign(globalThis, {
  EventSource: PageEventSource,
  window: { localStorage: null, addEventListener: (name, fn) => (listeners[name] ||= []).push(fn), scrollTo() {}, scrollY: 0, innerHeight: 0 },
  location: { get hash() { return hash; }, set hash(h) { hash = h; fire("hashchange"); }, replace() {} },
  history: { back() {}, replaceState() {}, state: null },
  fetch: (url) => new Promise((done) => {
    waiting.set(ask({ type: "request", url: String(url) }), ({ status, body }) => done({ ok: status === 200, status, statusText: "", json: async () => body, headers: { get: () => null } }));
  }),
});

parentPort.on("message", (m) => {
  if (m.type === "answer") {
    const fn = waiting.get(m.id);
    waiting.delete(m.id);
    if (fn) fn(m);
    return;
  }
  if (m.type === "go") location.hash = m.hash;
  else if (m.type === "hidden") {
    document.hidden = m.hidden;
    for (const fn of docListeners.visibilitychange) fn();
  }
  else fire(m.type, { persisted: m.persisted });
  parentPort.postMessage({ type: "done" });
});

await import("../web/app.js");
parentPort.postMessage({ type: "done" });
