// Do the Settings page's edges line up, does nothing move when "Keep data" is switched, and does
// Save work against a real gateway (spec 075 AC7 to AC11)? In a real headless Chrome, at four
// window sizes, in Lean and Stark, light and dark. make verify needs no Chrome (ADR 0013), so
// this is run by hand.
//
//   node docs/manual-checks/075-settings.mjs [--out DIR] [--chrome PATH] [--binary PATH]
//
// It builds the gateway (unless --binary), starts a throwaway one on free ports with a made-up
// HOME, its own config file and a store under TMPDIR, sends it five sessions against a local
// stub, and makes three of them 60 days old. Nothing leaves the machine, and the installed
// gateway is not touched. It prints one line per check and exits 1 when one fails. --out keeps
// pictures. Node 22.13+, Chrome or Chromium, and go.
import { execFileSync, spawn } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

const { values: args } = parseArgs({ options: { out: { type: "string", default: "" }, chrome: { type: "string", default: "" }, binary: { type: "string", default: "" } } });
const root = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const chrome =
  args.chrome ||
  ["google-chrome", "chromium", "chromium-browser", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"]
    .map((c) => (c.startsWith("/") ? c : process.env.PATH.split(":").map((d) => join(d, c)).find(existsSync)))
    .find((c) => c && existsSync(c));
if (!chrome) throw new Error("no Chrome or Chromium found: pass --chrome PATH");

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
// until waits for a condition, and gives up after 20 seconds
async function until(what, fn) {
  for (const end = Date.now() + 20000; ; await sleep(30)) {
    const got = await fn();
    if (got) return got;
    if (Date.now() > end) throw new Error(`gave up waiting for ${what}`);
  }
}
let failed = false;
const check = (ok, what, detail = "") => {
  if (!ok) failed = true;
  console.log(`${ok ? "ok  " : "FAIL"} ${what}${ok || !detail ? "" : `: ${detail}`}`);
};

const work = mkdtempSync(join(tmpdir(), "llmgw-075-"));
const home = join(work, "home");
const config = join(home, ".config", "llm-gateway", "config.yaml");
const store = join(work, "store");
mkdirSync(dirname(config), { recursive: true });
writeFileSync(config, `# made for 075-settings.mjs\nlisten_addr: 127.0.0.1:0\ncapture:\n  dir: ${store}\nui:\n  listen_addr: 127.0.0.1:0\neffects:\n  enabled: false\n`, { mode: 0o600 });
if (args.out) mkdirSync(args.out, { recursive: true });

const stub = createServer((req, res) => {
  req.resume();
  req.on("end", () => {
    res.setHeader("content-type", "application/json");
    res.end(JSON.stringify({ id: "msg_1", type: "message", role: "assistant", model: "claude-seed", content: [{ type: "text", text: "Done." }], stop_reason: "end_turn", stop_sequence: null, usage: { input_tokens: 10, output_tokens: 5 } }));
  });
});
await new Promise((r) => stub.listen(0, "127.0.0.1", r));

let gateway = null;
async function startGateway(binary, extra = {}) {
  const env = {
    PATH: process.env.PATH, HOME: home, TMPDIR: work,
    XDG_CONFIG_HOME: join(home, ".config"), XDG_DATA_HOME: join(home, ".local/share"),
    XDG_STATE_HOME: join(home, ".local/state"), XDG_CACHE_HOME: join(home, ".cache"),
    GATEWAY_UPSTREAMS_ANTHROPIC_BASE_URL: `http://127.0.0.1:${stub.address().port}`, ...extra,
  };
  const proc = spawn(binary, ["-config", config], { env, stdio: ["ignore", "pipe", "pipe"] });
  let log = "";
  proc.stdout.on("data", (d) => (log += d));
  proc.stderr.on("data", (d) => (log += d));
  gateway = { proc, exited: new Promise((r) => proc.on("exit", r)) };
  const addr = (msg) => {
    for (const line of log.split("\n")) {
      if (!line.startsWith("{")) continue;
      try {
        const r = JSON.parse(line);
        if (r.msg === msg) return `http://${r.addr}`;
      } catch {
        // a line still being written
      }
    }
    return null;
  };
  try {
    gateway.api = await until("the gateway", () => addr("gateway started"));
    gateway.ui = await until("the UI", () => addr("ui started"));
  } catch (e) {
    console.log(log);
    throw e;
  }
}
async function stopGateway() {
  if (!gateway) return;
  gateway.proc.kill();
  await gateway.exited;
  gateway = null;
}
const getJSON = async (path) => (await fetch(`${gateway.ui}/api/${path}`)).json();
const sessionCount = async () => (await getJSON("sessions")).items.length;

const SESSIONS = ["new-1", "new-2", "old-1", "old-2", "old-3"];
async function seed(binary) {
  await startGateway(binary);
  for (const id of SESSIONS) {
    const res = await fetch(`${gateway.api}/anthropic/v1/messages`, {
      method: "POST",
      headers: { "content-type": "application/json", "user-agent": "claude-cli/2.0.0 (seed)", "x-claude-code-session-id": id, "x-api-key": "seed-not-a-real-key", "anthropic-version": "2023-06-01" },
      body: JSON.stringify({ model: "claude-seed", max_tokens: 64, messages: [{ role: "user", content: `Seeded session ${id}: ${"some text ".repeat(2000)}` }] }),
    });
    if (!res.ok) throw new Error(`seed ${id}: HTTP ${res.status}`);
    await res.arrayBuffer();
  }
  await until("the seeded sessions", async () => (await sessionCount()) === SESSIONS.length);
  await stopGateway();
  const db = new DatabaseSync(join(store, "gateway.db"));
  const age = 60n * 86400n * 1000000000n;
  const done = db.prepare("UPDATE exchanges SET started_at = started_at - ?, ended_at = ended_at - ? WHERE session_key LIKE 'old-%'").run(age, age);
  db.close();
  if (Number(done.changes) !== 3) throw new Error(`made ${done.changes} calls old, want 3`);
}

let browser = null;
async function startBrowser() {
  const profile = join(work, "chrome");
  const proc = spawn(chrome, ["--headless=new", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "--no-first-run", "--no-default-browser-check", "--no-proxy-server", "--disable-gpu", "about:blank"], { stdio: "ignore", env: { ...process.env, HOME: home, TMPDIR: work } });
  browser = { proc, exited: new Promise((r) => proc.on("exit", r)) };
  const portFile = join(profile, "DevToolsActivePort");
  const port = await until("Chrome", () => existsSync(portFile) && readFileSync(portFile, "utf8").split("\n")[0]);
  const page = await (await fetch(`http://127.0.0.1:${port}/json/new?about:blank`, { method: "PUT" })).json();
  const ws = new WebSocket(page.webSocketDebuggerUrl);
  await new Promise((r, j) => { ws.onopen = r; ws.onerror = j; });
  let id = 0;
  const pending = new Map();
  ws.onmessage = (m) => {
    const msg = JSON.parse(m.data);
    if (msg.method === "Runtime.exceptionThrown") check(false, "no error in the page", msg.params.exceptionDetails.exception?.description);
    pending.get(msg.id)?.(msg);
    pending.delete(msg.id);
  };
  browser.send = (method, params = {}) => new Promise((r, j) => {
    pending.set(++id, (msg) => (msg.error ? j(new Error(`${method}: ${msg.error.message}`)) : r(msg.result)));
    ws.send(JSON.stringify({ id, method, params }));
  });
  browser.ws = ws;
  await browser.send("Page.enable");
  await browser.send("Runtime.enable");
}
const ev = async (expression) => {
  const r = await browser.send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
  if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || expression);
  return r.result.value;
};
const size = (width, height) => browser.send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1, mobile: false });

// what the page's parts are called here
const $ = (sel) => `document.querySelector(${JSON.stringify(sel)})`;
const button = (text, within = ".settings-page") => `[...document.querySelectorAll(${JSON.stringify(`${within} button`)})].find((b) => b.textContent === ${JSON.stringify(text)} && !b.hidden)`;
const click = (expression) => ev(`(${expression}).click()`);
const type = (value) => ev(`(() => { const i = ${$("#sp-keep")}; i.value = ${JSON.stringify(value)}; i.dispatchEvent(new Event("input", { bubbles: true })); })()`);
const dialogOpen = () => ev(`${$("dialog.cleanup-dialog")}.open`);
const result = () => ev(`${$(".set-result")}.textContent`);

async function openSettings() {
  await browser.send("Page.navigate", { url: "about:blank" });
  await browser.send("Page.navigate", { url: `${gateway.ui}/#/settings` });
  await until("the Settings page", () => ev(`Boolean(${$("#sp-keep")}?.value) && !${$(".set-usage .skel")} && document.fonts.status === "loaded"`).catch(() => false));
}
// look picks a theme and a style with the page's own switches
async function look(style, theme) {
  await click(button(style === "stark" ? "Stark" : "Lean"));
  await click(button(theme === "dark" ? "Dark" : "Light"));
}
async function picture(name) {
  if (!args.out) return;
  // colours ease over 200 ms after a change of theme
  await until("the colours", () => ev(`document.getAnimations().every((a) => a.playState !== "running")`));
  const { data } = await browser.send("Page.captureScreenshot", { format: "png" });
  writeFileSync(join(args.out, `${name}.png`), Buffer.from(data, "base64"));
}

// rects are the boxes of the parts the order names
const rects = () => ev(`(() => {
  const box = (e) => { const r = e.getBoundingClientRect(); return { x: r.left, y: r.top, w: r.width, h: r.height, r: r.right, b: r.bottom, mid: r.top + r.height / 2 }; };
  const one = (s) => box(document.querySelector(s));
  const all = (s) => [...document.querySelectorAll(s)].map(box);
  return {
    theme: one('[aria-label="Theme"]'), style: one('[aria-label="Style"]'), keep: one('[aria-label="Keep data"]'),
    halves: all('[aria-label="Theme"] > button, [aria-label="Style"] > button'), keepHalves: all('[aria-label="Keep data"] > button'),
    inputs: [one("#sp-keep"), one("#sp-days")], days: all(".set-keep > span"), buttons: all(".set-keep > .btn"), labels: all(".set-keep > label"),
    wide: document.documentElement.scrollWidth, high: document.documentElement.scrollHeight, view: innerWidth,
  };
})()`);
const same = (...v) => Math.max(...v) - Math.min(...v) < 0.01;
const say = (list) => list.map((n) => Math.round(n * 100) / 100).join(", ");
function lineUp(at, m) {
  const eq = (what, values) => check(same(...values), `${at} ${what}`, say(values));
  eq("the three switches start on one x", [m.theme.x, m.style.x, m.keep.x]);
  eq("Theme and Style are equally wide", [m.theme.w, m.style.w]);
  eq("their four halves are equally wide", m.halves.map((h) => h.w));
  eq("the halves of Keep data are equally wide", m.keepHalves.map((h) => h.w));
  eq("the number fields start on one x", m.inputs.map((e) => e.x));
  eq("the number fields end on one x", m.inputs.map((e) => e.r));
  eq('both "days" start on one x', m.days.map((e) => e.x));
  eq("both buttons start on one x", m.buttons.map((e) => e.x));
  eq("both buttons are equally wide", m.buttons.map((e) => e.w));
  eq("the labels start on one x", m.labels.map((e) => e.x));
  eq("row 1 is on one line", [m.labels[0], m.keep, m.inputs[0], m.days[0], m.buttons[0]].map((e) => e.mid));
  eq("row 2 is on one line", [m.labels[1], m.inputs[1], m.days[1], m.buttons[1]].map((e) => e.mid));
  check(m.wide <= m.view, `${at} nothing is wider than the window`, `${m.wide} of ${m.view}`);
}
// every is every element's box on the page
const every = () => ev(`[...document.querySelectorAll("#shell-head *, .settings-page *")].map((e) => { const r = e.getBoundingClientRect(); return [e.tagName, e.className, r.left, r.top, r.width, r.height].join(" "); })`);
async function switchMovesNothing(at) {
  const [first, second] = (await ev(`(${button("Forever")}).getAttribute("aria-pressed")`)) === "true" ? ["For a time", "Forever"] : ["Forever", "For a time"];
  const before = await every();
  await click(button(first));
  const after = await every();
  await click(button(second));
  const back = await every();
  const moved = before.filter((b, i) => b !== after[i] || b !== back[i]);
  check(before.length === after.length && !moved.length, `${at} nothing moves between Forever and For a time`, moved.slice(0, 3).join(" | "));
}

const SIZES = [[1280, 720], [1440, 790], [1512, 860], [2082, 1326]];
const LOOKS = [["lean", "dark"], ["lean", "light"], ["stark", "dark"], ["stark", "light"]];

try {
  let binary = args.binary;
  if (!binary) {
    binary = join(work, "gateway");
    execFileSync("go", ["build", "-o", binary, "./cmd/gateway"], { cwd: root, stdio: "inherit" });
  }
  await seed(binary);
  await startGateway(binary);
  await startBrowser();
  await size(1512, 860);
  await openSettings();
  const file = () => readFileSync(config, "utf8");
  const original = file();
  const save = () => click(button("Save"));
  const saveOff = () => ev(`(${button("Save")}).disabled`);

  check((await ev(`${$("#sp-keep")}.value`)) === "30" && (await ev(`${$("#sp-keep")}.disabled`)) && (await saveOff()), "with nothing set: Forever, 30 off, Save off");
  check((await ev(`${$(".set-schedule")}.textContent`)) === "Nothing is deleted by itself.", "it says that nothing is deleted by itself");

  // Save, the dialog, Cancel
  await click(button("For a time"));
  await save();
  await until("the dialog", dialogOpen);
  const offer = await ev(`${$("dialog.cleanup-dialog")}.textContent`);
  check(/Keep data for 30 days\?.*3 sessions and 3 calls would go/.test(offer), "Save shows what would go", offer);
  check((await ev("document.activeElement.textContent")) === "Cancel", "Cancel has the focus");
  await picture("settings-dialog-1512x860");
  await click(button("Cancel", "dialog.cleanup-dialog"));
  check(!(await dialogOpen()) && file() === original && (await sessionCount()) === 5, "Cancel saves and deletes nothing");

  // Save and delete
  await save();
  await until("the dialog", dialogOpen);
  await click(button("Save and delete", "dialog.cleanup-dialog"));
  await until("the save", async () => (await result()) === "Saved");
  await until("the cleanup", async () => (await getJSON("prune/status")).state === "done" && (await sessionCount()) === 2);
  check(/^ {2}keep_days: 30$/m.test(file()) && file().startsWith("# made for"), "Save and delete writes keep_days: 30 and keeps the rest", file());
  check((await sessionCount()) === 2, "the three old sessions are gone, the two new ones stay");
  const line = await ev(`${$(".set-schedule")}.textContent`);
  check(/^Older sessions are deleted once a day\. Next cleanup: (today|tomorrow), \d\d:\d\d\.$/.test(line), "it says when the next cleanup runs", line);
  check(await saveOff(), "Save is off again");

  // a number that deletes nothing is saved at once
  await type("90");
  await save();
  await until("the save", async () => (await result()) === "Saved");
  check(!(await dialogOpen()) && /^ {2}keep_days: 90$/m.test(file()), "a number that deletes nothing is saved without a dialog", file());
  await type("30");
  await save();
  await until("the save", async () => /^ {2}keep_days: 30$/m.test(file()) && (await result()) === "Saved");

  // a change by hand shows the next time the page is opened
  writeFileSync(config, file().replace("keep_days: 30", "keep_days: 45"));
  await until("the hand change", async () => (await getJSON("keep-days")).days === 45);
  await openSettings();
  check((await ev(`${$("#sp-keep")}.value`)) === "45", "a change by hand is on the page when it is opened again");
  writeFileSync(config, file().replace("keep_days: 45", "keep_days: 30"));
  await until("the hand change", async () => (await getJSON("keep-days")).days === 30);
  await openSettings();

  // the layout, at every size and look
  for (const [w, h] of SIZES) {
    await size(w, h);
    let first = null;
    for (const [style, theme] of LOOKS) {
      await look(style, theme);
      const at = `${w}x${h} ${style} ${theme}:`;
      const m = await rects();
      lineUp(at, m);
      const edges = say([m.theme, m.style, m.keep, ...m.inputs, ...m.buttons].flatMap((e) => [e.x, e.r, e.y]));
      first ??= edges;
      check(edges === first, `${at} the switches, numbers and buttons are where they were before the change of look`, `${edges} / ${first}`);
      await switchMovesNothing(at);
      if (w === 1512) {
        check(m.buttons.every((b) => b.b <= h), `${at} Save and Preview are in view without scrolling`, say(m.buttons.map((b) => b.b)));
        await ev("document.activeElement.blur()");
        await picture(`settings-${w}x${h}-${style === "lean" ? "" : "stark-"}${theme}`);
      }
    }
  }
  await look("lean", "dark");

  // saved as Forever, the switch moves nothing either
  await size(1512, 860);
  await click(button("Forever"));
  await save();
  await until("the save", async () => (await result()) === "Saved");
  check(/# keep_days: 30/.test(file()) && !/^ {2}keep_days:/m.test(file()), "Forever is saved without a dialog, the key as a comment", file());
  await openSettings();
  await switchMovesNothing("saved as Forever:");

  // a narrow window
  await size(420, 900);
  const narrow = await rects();
  check(narrow.wide <= narrow.view && same(...narrow.inputs.map((e) => e.x)) && same(...narrow.buttons.map((e) => e.x)), "at 420 wide nothing sticks out, and numbers and buttons line up", `${narrow.wide} of ${narrow.view}`);
  await picture("settings-420x900-dark");

  // the variable wins: the row is off and says why, and the row under it stays in place
  await size(1512, 860);
  const free = (await rects()).buttons[1].y;
  await stopGateway();
  await startGateway(binary, { GATEWAY_CAPTURE_KEEP_DAYS: "14" });
  await openSettings();
  const why = await ev(`${$(".set-why")}.textContent`);
  check((await ev(`${$("#sp-keep")}.value === "14" && ${$("#sp-keep")}.disabled`)) && (await saveOff()) && why.includes("GATEWAY_CAPTURE_KEEP_DAYS"), "with the variable set the row is off and says why", why);
  check(same(free, (await rects()).buttons[1].y), "and the row under it is where it was", say([free, (await rects()).buttons[1].y]));
  await picture("settings-1512x860-environment");
} catch (e) {
  check(false, "the run went through", e.stack);
} finally {
  if (browser) {
    browser.ws?.close();
    browser.proc.kill();
    await browser.exited;
  }
  await stopGateway();
  stub.close();
  rmSync(work, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
}
console.log(failed ? "FAILED" : "all checks passed");
process.exitCode = failed ? 1 : 0;
