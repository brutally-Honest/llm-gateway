// Makes the README's moving picture: the sessions list with its chart and two tables, one
// session, one of its turns and the diff of a file it changed, in about 20 seconds. It drives
// headless Chrome over the DevTools protocol, draws a pointer of its own (a headless page has
// none), takes a picture ten times a second and lets ffmpeg make one GIF of them. It needs node
// 22.12+, Chrome or Chromium and ffmpeg, and no packages. Run it through
// docs/manual-checks/demo-gif.sh, which seeds a throwaway gateway first. The window is 1440
// pixels wide, because the tables stand beside the list only from 1400.
//
//   node docs/manual-checks/demo-gif.mjs --out docs/images/demo.gif --ui http://127.0.0.1:PORT
//        --session ID --turn N --file NAME [--home DIR] [--chrome PATH] [--theme dark]
//        [--width 1440] [--height 810]
//
// --home is the demo's home folder: the page shows it as /home/you, so that the picture does not
// name the folder of whoever made it.
import { spawn, spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { parseArgs } from "node:util";

const { values: args } = parseArgs({
  options: {
    out: { type: "string", default: "docs/images/demo.gif" },
    ui: { type: "string" },
    session: { type: "string" },
    turn: { type: "string", default: "1" },
    file: { type: "string" },
    home: { type: "string", default: "" },
    chrome: { type: "string", default: "" },
    theme: { type: "string", default: "dark" },
    width: { type: "string", default: "1440" },
    height: { type: "string", default: "810" },
  },
});
for (const k of ["ui", "session", "file"]) if (!args[k]) throw new Error(`--${k} is needed`);
const [width, height] = [Number(args.width), Number(args.height)];
const FPS = 10;

const chrome =
  args.chrome ||
  ["google-chrome", "chromium", "chromium-browser", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"]
    .map((c) => (c.startsWith("/") ? c : process.env.PATH.split(":").map((d) => join(d, c)).find(existsSync)))
    .find((c) => c && existsSync(c));
if (!chrome) throw new Error("no Chrome or Chromium found: pass --chrome PATH");

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const work = mkdtempSync(join(tmpdir(), "llmgw-gif-"));
const profile = join(work, "profile");
const proc = spawn(chrome, [
  "--headless=new", "--remote-debugging-port=0", `--user-data-dir=${profile}`,
  "--no-first-run", "--no-default-browser-check", "--hide-scrollbars", "--disable-gpu", "about:blank",
], { stdio: "ignore" });

try {
  let port;
  for (let i = 0; i < 100 && !port; i++) {
    await sleep(100);
    const f = join(profile, "DevToolsActivePort");
    if (existsSync(f)) port = readFileSync(f, "utf8").split("\n")[0];
  }
  if (!port) throw new Error("Chrome did not start its DevTools port");
  const page = await (await fetch(`http://127.0.0.1:${port}/json/new?about:blank`, { method: "PUT" })).json();
  const ws = new WebSocket(page.webSocketDebuggerUrl);
  await new Promise((r, j) => { ws.onopen = r; ws.onerror = j; });
  let id = 0;
  const pending = new Map();
  ws.onmessage = (m) => {
    const msg = JSON.parse(m.data);
    if (!msg.id || !pending.has(msg.id)) return;
    const { r, j, method } = pending.get(msg.id);
    pending.delete(msg.id);
    msg.error ? j(new Error(`${msg.error.message} (${method})`)) : r(msg.result);
  };
  const send = (method, params = {}) =>
    new Promise((r, j) => { const n = ++id; pending.set(n, { r, j, method }); ws.send(JSON.stringify({ id: n, method, params })); });
  const run = async (expression) => {
    const { result, exceptionDetails } = await send("Runtime.evaluate", { expression, returnByValue: true });
    if (exceptionDetails) throw new Error(exceptionDetails.exception?.description || exceptionDetails.text);
    return result.value;
  };
  const until = async (what, expression) => {
    for (let i = 0; i < 100; i++) {
      if (await run(`Boolean(${expression})`)) return;
      await sleep(100);
    }
    throw new Error(`the page never showed ${what}`);
  };

  await send("Page.enable");
  await send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1, mobile: false });
  await send("Page.navigate", { url: args.ui });
  await sleep(800);
  await run(`localStorage.setItem("theme", ${JSON.stringify(args.theme)})`);
  await send("Page.navigate", { url: "about:blank" });
  await sleep(200);
  await send("Page.navigate", { url: `${args.ui}/#/` });
  const row = `document.querySelector('tr[data-id="${args.session}"] a.stitle')`;
  await until("the session", row);
  await until("the tables", `document.querySelector(".sp-tools table")`);

  // the pointer is an element over everything, so an open dialog, which has the top layer, holds it
  await run(`(() => {
    const p = document.createElement("div");
    p.id = "demo-pointer";
    p.style.cssText = "position:fixed;left:0;top:0;width:22px;height:22px;z-index:99999;pointer-events:none;translate:${width * 0.62}px ${height * 0.86}px;transition:translate .5s ease-in-out";
    p.innerHTML = '<svg viewBox="0 0 22 22" width="22" height="22"><path d="M3 2l15 9-7 1.4L7.6 19z" fill="#fff" stroke="#000" stroke-width="1.4" stroke-linejoin="round"/></svg>';
    document.body.append(p);
  })()`);
  if (args.home) {
    await run(`(() => {
      const home = ${JSON.stringify(args.home)};
      const rename = () => {
        const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
        while (w.nextNode()) if (w.currentNode.data.includes(home)) w.currentNode.data = w.currentNode.data.replaceAll(home, "/home/you");
      };
      new MutationObserver(rename).observe(document.body, { childList: true, subtree: true });
      rename();
    })()`);
  }
  const pointAt = (el) => run(`(() => {
    const b = (${el}).getBoundingClientRect();
    const p = document.getElementById("demo-pointer");
    (document.querySelector("dialog[open]") || document.body).append(p);
    p.getBoundingClientRect();
    p.style.translate = Math.round(b.left + Math.min(b.width / 2, 90)) + "px " + Math.round(b.top + b.height / 2) + "px";
  })()`);

  // film takes pictures at an even pace while the steps run
  let filming = true;
  let shots = 0;
  const film = (async () => {
    for (let due = Date.now(); filming; due += 1000 / FPS) {
      const { data } = await send("Page.captureScreenshot", { format: "png", optimizeForSpeed: true });
      const now = Date.now();
      // a slow picture stands for the ones it missed, so the time in the GIF is the real one
      do {
        writeFileSync(join(work, `f-${String(shots++).padStart(4, "0")}.png`), Buffer.from(data, "base64"));
        if (due + 1000 / FPS < now) due += 1000 / FPS;
        else break;
      } while (filming);
      await sleep(Math.max(0, due + 1000 / FPS - Date.now()));
    }
  })();
  const click = async (what, el, rest) => {
    await until(what, el);
    await pointAt(el);
    await sleep(800);
    await run(`(${el}).click()`);
    await sleep(rest);
  };
  const byText = (sel, text) => `[...document.querySelectorAll(${JSON.stringify(sel)})].find((e) => e.textContent.trim().startsWith(${JSON.stringify(text)}))`;
  const show = async (el, rest) => {
    await pointAt(el);
    await sleep(500 + rest);
  };
  await sleep(2200);
  await show(`document.querySelector(".time-chart .tc-bar")`, 1000);
  await show(`document.querySelector(".sp-costs tbody tr")`, 1200);
  await show(`document.querySelectorAll(".sp-tools tbody tr")[1]`, 1200);
  await click("the session's row", row, 2600);
  await click("the turn", `[...document.querySelectorAll(".toc-item")].find((b) => b.querySelector(".n").textContent === ${JSON.stringify(args.turn)})`, 2600);
  await click("the Files tab", byText('.tabs [role="tab"]', "Files"), 1300);
  await click("the file", `[...document.querySelectorAll(".files-t tbody tr")].filter((r) => r.textContent.includes(${JSON.stringify(args.file)})).map((r) => [...r.querySelectorAll("button")].at(-1))[0]`, 4000);
  await until("a diff", `document.querySelector("dialog[open] .diff")`);
  filming = false;
  await film;
  ws.close();

  const made = spawnSync("ffmpeg", [
    "-v", "error", "-y", "-framerate", String(FPS), "-i", join(work, "f-%04d.png"),
    "-vf", "split[a][b];[a]palettegen=stats_mode=full[p];[b][p]paletteuse=dither=none:diff_mode=rectangle",
    "-loop", "0", args.out,
  ], { stdio: "inherit" });
  if (made.error || made.status !== 0) throw new Error(`ffmpeg could not make the GIF: ${made.error || `exit ${made.status}`}`);
  console.log(`${args.out}  ${Math.round(statSync(args.out).size / 1024)} KB, ${(shots / FPS).toFixed(1)} s`);
} finally {
  proc.kill();
  await sleep(300);
  rmSync(work, { recursive: true, force: true, maxRetries: 5 });
}
