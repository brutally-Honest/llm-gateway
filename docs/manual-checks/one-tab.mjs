// Does the page ever run out of connections? (spec 066 AC14, AC16.) In a real headless Chrome:
//   - in one tab: 30 reloads, 30 times leaving the page and coming back, 30 moves inside it, and
//     then Back, on a page Chrome kept: it must be live again;
//   - 10 tabs on live pages, one after the other in front, 30 switches: every request of the tab
//     in front must finish; then the hidden ones must have closed their live connections.
// A request that takes over 10 seconds has hung. make verify checks the same against a model of a
// browser (webtest/one-tab.test.js); this script is run by hand, since the gate needs no Chrome
// (ADR 0013).
//
//   node docs/manual-checks/one-tab.mjs http://127.0.0.1:PORT [--chrome PATH] [--times 30] [--tabs 10]
//
// PORT is the page of a gateway, best a throwaway one. The script only reads, and takes about two
// minutes. It exits 1 when
// a request hangs. If your shell has HTTP_PROXY set, unset it for this command.
import { spawn } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, existsSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { parseArgs } from "node:util";

const { values: args, positionals } = parseArgs({ allowPositionals: true, options: { chrome: { type: "string", default: "" }, times: { type: "string", default: "30" }, tabs: { type: "string", default: "10" } } });
if (positionals.length !== 1) throw new Error("want the address of the gateway's page");
const base = new URL(positionals[0]).origin;
const times = Number(args.times);
const chrome =
  args.chrome ||
  ["google-chrome", "chromium", "chromium-browser", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"]
    .map((c) => (c.startsWith("/") ? c : process.env.PATH.split(":").map((d) => join(d, c)).find(existsSync)))
    .find((c) => c && existsSync(c));
if (!chrome) throw new Error("no Chrome or Chromium found: pass --chrome PATH");

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const profile = mkdtempSync(join(tmpdir(), "llmgw-tab-"));
const proc = spawn(chrome, ["--headless=new", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "--no-first-run", "--no-default-browser-check", "--no-proxy-server", "about:blank"], { stdio: "ignore" });
const exited = new Promise((r) => proc.on("exit", r));
let failed = false;
try {
  const portFile = join(profile, "DevToolsActivePort");
  for (let i = 0; i < 100 && !existsSync(portFile); i++) await sleep(100);
  await sleep(100);
  const [port, path] = readFileSync(portFile, "utf8").split("\n");
  const ws = new WebSocket(`ws://127.0.0.1:${port}${path}`);
  await new Promise((r) => (ws.onopen = r));
  let last = 0;
  const answers = new Map();
  const tabs = new Map(); // session id -> tab
  ws.onmessage = (m) => {
    const { id, method, params: p, result, sessionId } = JSON.parse(m.data);
    if (answers.has(id)) answers.get(id)(result);
    answers.delete(id);
    const tab = tabs.get(sessionId);
    if (!tab) return;
    if (method === "Network.requestWillBeSent") {
      if (p.type === "Document") tab.pending.clear(); // what the last page asked went with it
      if (p.type === "EventSource") tab.opened++;
      else if (p.request.url.startsWith(base)) tab.pending.set(p.requestId, new URL(p.request.url).pathname);
    } else if ((method === "Network.loadingFinished" || method === "Network.loadingFailed") && tab.pending.delete(p.requestId)) tab.finished++;
  };
  const send = (method, params = {}, sessionId = undefined) => new Promise((r) => {
    answers.set(++last, r);
    ws.send(JSON.stringify({ id: last, method, params, sessionId }));
  });
  const newTab = async () => {
    const { targetId } = await send("Target.createTarget", { url: "about:blank" });
    const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
    const tab = { targetId, pending: new Map(), finished: 0, opened: 0, send: (method, params) => send(method, params, sessionId) };
    tab.ev = async (expression) => (await Promise.race([tab.send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true }), sleep(5000)]))?.result?.value;
    tab.open = (hash = "#/") => tab.send("Page.navigate", { url: `${base}/${hash}` });
    tabs.set(sessionId, tab);
    await tab.send("Page.enable");
    await tab.send("Network.enable");
    // Chrome does not say when a stream ends, so each page keeps a list of its own
    await tab.send("Page.addScriptToEvaluateOnNewDocument", { source: "window.__streams = []; window.EventSource = class extends EventSource { constructor(url) { super(url); window.__streams.push(this); } };" });
    return tab;
  };

  // step runs go and waits until the tab has asked for something and every request has ended
  let slowest = 0;
  const step = async (tab, what, go, wants = 1) => {
    const before = tab.finished;
    const t0 = Date.now();
    go();
    for (let quiet = 0; quiet < 4; ) {
      await sleep(20);
      quiet = tab.pending.size || tab.finished < before + wants ? 0 : quiet + 1;
      if (Date.now() - t0 > 10000) {
        failed = true;
        console.log(`HUNG  ${what}: waiting for ${[...tab.pending.values()].join(", ") || "an answer"}`);
        return false;
      }
    }
    slowest = Math.max(slowest, Date.now() - t0);
    return true;
  };
  const run = async (what, count, one) => {
    const total = () => [...tabs.values()].reduce((n, t) => n + t.finished, 0);
    const before = total();
    slowest = 0;
    for (let i = 1; i <= count; i++) if (!(await one(i, `${what} ${i}`))) return;
    console.log(`ok    ${count} ${what}: ${total() - before} requests, all finished, the slowest took ${slowest} ms`);
  };
  const check = (ok, what) => {
    if (!ok) failed = true;
    console.log(`${ok ? "ok   " : "WRONG"} ${what}`);
  };

  const tab = await newTab();
  await step(tab, "the first load", () => tab.open(), 5);
  const sessions = (await tab.ev(`fetch("/api/sessions").then((r) => r.json()).then((p) => p.items.map((s) => s.id))`)) || [];
  const places = ["#/", "#/ungrouped", "#/effects/unassigned", "#/?kind=look", ...sessions.slice(0, 4).map((id) => `#/sessions/${encodeURIComponent(id)}`)];

  await run("reloads", times, (_, what) => step(tab, what, () => tab.send("Page.reload"), 5));
  await run("times away and back", times, async (_, what) => {
    await Promise.race([tab.send("Page.navigate", { url: "about:blank" }), sleep(3000)]);
    return step(tab, what, () => tab.open(), 5);
  });
  await run("moves in the page", times, (i, what) => step(tab, `${what} (${places[i % places.length]})`, () => tab.ev(`location.hash = ${JSON.stringify(places[i % places.length])}`)));

  // Back, on the page Chrome kept
  const live = (t) => t.ev(`document.querySelector('[role="status"]').title`);
  await step(tab, "the list", () => tab.open(), 5);
  await tab.ev("window.sameDocument = true");
  await tab.send("Page.navigate", { url: "about:blank" });
  await sleep(300);
  const { currentIndex, entries } = await tab.send("Page.getNavigationHistory");
  const opened = tab.opened;
  await step(tab, "Back", () => tab.send("Page.navigateToHistoryEntry", { entryId: entries[currentIndex - 1].id }));
  if (await tab.ev("window.sameDocument === true")) check(tab.opened > opened && (await live(tab)) === "Live updates connected", `Back shows the kept page: ${await live(tab)}`);
  else console.log("note  Chrome did not keep the page for Back, so that part was not checked");

  // many tabs: pages that hold a live connection whatever the store has (an ended session has none)
  const livePlaces = ["#/", "#/effects/unassigned", "#/?kind=look"];
  const many = [];
  await run("tabs opened in front", Number(args.tabs), async (i, what) => {
    const t = await newTab();
    many.push(t);
    return step(t, what, () => t.open(livePlaces[i % livePlaces.length]), 5);
  });
  // half of the switches come at once after the last, half after a look of over 3 s, by when
  // the hidden tabs have closed
  await run("quick switches", Math.ceil(times / 2), async (i, what) => {
    const t = many[(i * 7) % many.length];
    await send("Target.activateTarget", { targetId: t.targetId });
    // the page is live and answers: a request of its own finishes too
    return step(t, what, () => t.ev(`fetch("/api/health").then((r) => r.status)`));
  });
  await run("slow switches", Math.floor(times / 2), async (i, what) => {
    await sleep(4200);
    const t = many[(i * 7) % many.length];
    const n = t.opened;
    if (!(await step(t, what, () => send("Target.activateTarget", { targetId: t.targetId }), 2))) return false;
    if (t.opened === n) check(false, `${what}: the tab did not connect again`);
    return true;
  });
  await sleep(4500);
  const holding = [];
  for (const t of tabs.values()) if (await t.ev("window.__streams.some((s) => s.readyState !== 2)")) holding.push(await t.ev("document.visibilityState"));
  check(holding.join() === "visible", `${tabs.size} tabs open, live connections held by: ${holding.map((v) => (v === "visible" ? "the tab in front" : "a hidden tab")).join(", ") || "none"}`);
  ws.close();
} finally {
  proc.kill();
  await exited;
  rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
}
process.exitCode = failed ? 1 : 0;
