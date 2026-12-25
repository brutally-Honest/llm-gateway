// Does one tab ever run out of connections? (spec 066 AC14.) In a real headless Chrome, in one
// tab: 30 reloads, 30 times leaving the page and coming back, and 30 moves inside the page.
// Every request must finish within 5 seconds. Then Back, on a page Chrome kept: it must be live
// again. make verify checks the same against a model of a browser (webtest/one-tab.test.js);
// this script is run by hand, since the gate needs no Chrome (ADR 0013).
//
//   node docs/manual-checks/one-tab.mjs http://127.0.0.1:PORT [--chrome PATH] [--times 30]
//
// PORT is the page of a gateway, best a throwaway one. The script only reads. It exits 1 when
// a request hangs. If your shell has HTTP_PROXY set, unset it for this command.
import { spawn } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, existsSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { parseArgs } from "node:util";

const { values: args, positionals } = parseArgs({ allowPositionals: true, options: { chrome: { type: "string", default: "" }, times: { type: "string", default: "30" } } });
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
  const port = readFileSync(portFile, "utf8").split("\n")[0];
  const target = (await (await fetch(`http://127.0.0.1:${port}/json/list`)).json()).find((t) => t.type === "page");
  const ws = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((r) => (ws.onopen = r));
  let last = 0;
  const answers = new Map();
  const pending = new Map(); // requests of the page on screen that have not ended
  let finished = 0;
  let streams = 0;
  ws.onmessage = (m) => {
    const { id, method, params: p, result } = JSON.parse(m.data);
    if (answers.has(id)) answers.get(id)(result);
    answers.delete(id);
    if (method === "Network.requestWillBeSent") {
      if (p.type === "Document") pending.clear(); // what the last page asked went with it
      if (p.type === "EventSource") streams++;
      else if (p.request.url.startsWith(base)) pending.set(p.requestId, new URL(p.request.url).pathname);
    } else if ((method === "Network.loadingFinished" || method === "Network.loadingFailed") && pending.delete(p.requestId)) finished++;
  };
  const send = (method, params = {}) => new Promise((r) => {
    answers.set(++last, r);
    ws.send(JSON.stringify({ id: last, method, params }));
  });
  const ev = async (expression) => (await Promise.race([send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true }), sleep(5000)]))?.result?.value;
  await send("Page.enable");
  await send("Network.enable");

  // step runs go and waits until the page has asked for something and every request has ended
  const step = async (what, go, wants = 1) => {
    const before = finished;
    const t0 = Date.now();
    go();
    for (let quiet = 0; quiet < 4; ) {
      await sleep(20);
      quiet = pending.size || finished < before + wants ? 0 : quiet + 1;
      if (Date.now() - t0 > 5000) {
        failed = true;
        console.log(`HUNG  ${what}: waiting for ${[...pending.values()].join(", ") || "an answer"}`);
        return false;
      }
    }
    return true;
  };
  const run = async (what, one) => {
    const t0 = Date.now();
    const f0 = finished;
    for (let i = 1; i <= times; i++) if (!(await one(i, `${what} ${i}`))) return;
    console.log(`ok    ${times} ${what}: ${finished - f0} requests, all finished, ${Math.round((Date.now() - t0) / times)} ms each`);
  };

  const open = (hash = "#/") => send("Page.navigate", { url: `${base}/${hash}` });
  await step("the first load", () => open(), 5);
  const sessions = await ev(`fetch("/api/sessions").then((r) => r.json()).then((p) => p.items.map((s) => s.id))`);
  const places = ["#/", "#/ungrouped", "#/effects/unassigned", "#/?kind=look", ...(sessions || []).slice(0, 4).map((id) => `#/sessions/${encodeURIComponent(id)}`)];

  await run("reloads", (_, what) => step(what, () => send("Page.reload"), 5));
  await run("times away and back", async (_, what) => {
    await Promise.race([send("Page.navigate", { url: "about:blank" }), sleep(3000)]);
    return step(what, () => open(), 5);
  });
  await run("moves in the page", (i, what) => step(`${what} (${places[i % places.length]})`, () => ev(`location.hash = ${JSON.stringify(places[i % places.length])}`)));

  // Back, on the page Chrome kept
  await step("the list", () => open(), 5);
  await ev("window.sameDocument = true");
  await send("Page.navigate", { url: "about:blank" });
  await sleep(300);
  const { currentIndex, entries } = await send("Page.getNavigationHistory");
  const opened = streams;
  await step("Back", () => send("Page.navigateToHistoryEntry", { entryId: entries[currentIndex - 1].id }));
  const kept = await ev("window.sameDocument === true");
  const live = streams > opened && (await ev(`document.querySelector('[role="status"]').title`));
  if (kept && live !== "Live updates connected") failed = true;
  console.log(kept ? `${live === "Live updates connected" ? "ok   " : "WRONG"} Back shows the kept page: ${live || "no stream"}` : "note  Chrome did not keep the page for Back, so that part was not checked");
  ws.close();
} finally {
  proc.kill();
  await exited;
  rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
}
process.exitCode = failed ? 1 : 0;
