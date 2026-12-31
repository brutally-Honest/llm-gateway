// The layout of the Sessions page's All | Terminal | App switch (spec 076), in a real headless
// Chrome, which make verify has no need of (ADR 0013). At four window sizes, both styles, dark
// and light: the switch ends where the list ends (two columns), it shares the range switch's
// line from 1440 px, nothing leaves the window, and nothing else moves when the switch appears
// or a value is picked.
//
//   node docs/manual-checks/source-switch.mjs http://127.0.0.1:PORT [--chrome PATH] [--shot FILE]
//
// PORT is the page of a throwaway gateway whose store holds sessions of the app and of a
// terminal. The script only reads. --shot saves the page at 1512x860. It exits 1 on a failure.
import { spawn } from "node:child_process";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { parseArgs } from "node:util";

const { values: args, positionals } = parseArgs({ allowPositionals: true, options: { chrome: { type: "string", default: "/usr/bin/google-chrome" }, shot: { type: "string", default: "" } } });
if (positionals.length !== 1) throw new Error("want the address of the gateway's page");
const base = new URL(positionals[0]).origin;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const profile = mkdtempSync(join(tmpdir(), "llmgw-switch-"));
const proc = spawn(args.chrome, ["--headless=new", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "--no-first-run", "--no-default-browser-check", "--no-proxy-server", "about:blank"], { stdio: "ignore" });
const exited = new Promise((r) => proc.on("exit", r));
let failed = 0;
try {
  const portFile = join(profile, "DevToolsActivePort");
  for (let i = 0; i < 100 && !existsSync(portFile); i++) await sleep(100);
  await sleep(100);
  const [port, path] = readFileSync(portFile, "utf8").split("\n");
  const ws = new WebSocket(`ws://127.0.0.1:${port}${path}`);
  await new Promise((r) => (ws.onopen = r));
  let last = 0;
  const answers = new Map();
  ws.onmessage = (m) => {
    const d = JSON.parse(m.data);
    answers.get(d.id)?.(d.result);
    answers.delete(d.id);
  };
  const send = (method, params = {}, sessionId = undefined) => new Promise((r) => {
    answers.set(++last, r);
    ws.send(JSON.stringify({ id: last, method, params, sessionId }));
  });
  const { targetId } = await send("Target.createTarget", { url: "about:blank" });
  const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
  const tab = (method, params) => send(method, params, sessionId);
  const ev = async (expression) => (await tab("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true }))?.result?.value;
  const settled = async (what) => {
    for (let i = 0; i < 100; i++) {
      await sleep(100);
      if (await ev(`document.querySelectorAll(".sp-list tbody tr[data-id]").length > 0 && !document.querySelector(".sl-source").classList.contains("off")`)) return sleep(800);
    }
    throw new Error(`the page did not show: ${what}`);
  };
  const rects = () => ev(`(() => {
    const r = (s) => { const b = document.querySelector(s).getBoundingClientRect(); return { left: b.left, right: b.right, top: b.top, width: b.width }; };
    return { title: r(".sl-screen > .title-row h1"), source: r(".sl-source"), range: r('.seg-group[aria-label="Totals range"]'), list: r(".sp-list"),
      over: document.documentElement.scrollWidth - document.documentElement.clientWidth };
  })()`);
  const check = (ok, what) => {
    if (!ok) failed++, console.log(`WRONG ${what}`);
  };
  const near = (a, b) => Math.abs(a - b) <= 1;
  const still = (a, b) => ["title", "source", "range", "list"].every((k) => near(a[k].left, b[k].left) && near(a[k].top, b[k].top) && near(a[k].width, b[k].width));

  await tab("Page.enable");
  for (const [width, height] of [[1280, 720], [1440, 790], [1512, 860], [2082, 1326]]) {
    await tab("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1, mobile: false });
    for (const style of ["lean", "stark"]) {
      for (const theme of ["dark", "light"]) {
        const at = `${width}x${height} ${style} ${theme}`;
        await tab("Page.navigate", { url: `${base}/#/` });
        await sleep(300);
        await ev(`localStorage.setItem("style", "${style}"); localStorage.setItem("theme", "${theme}")`);
        await tab("Page.reload");
        await settled(at);
        const shown = await rects();
        check(shown.over <= 0, `${at}: ${shown.over}px of horizontal scroll`);
        check(shown.source.right <= width, `${at}: the switch leaves the window`);
        if (width >= 1400) check(near(shown.source.right, shown.list.right), `${at}: the switch ends at ${shown.source.right}, the list at ${shown.list.right}`);
        if (width >= 1440) check(near(shown.source.top, shown.range.top), `${at}: the switch is at ${shown.source.top}, the range at ${shown.range.top}`);
        await ev(`document.querySelector(".sl-source").classList.add("off")`);
        check(still(shown, await rects()), `${at}: something moves when the switch appears`);
        await ev(`document.querySelector(".sl-source").classList.remove("off")`);
        for (const label of ["App", "Terminal", "All"]) {
          await ev(`[...document.querySelectorAll(".sl-source button")].find((b) => b.textContent === "${label}").click()`);
          await settled(`${at} ${label}`);
          const picked = await rects();
          check(still(shown, picked), `${at}: something moves when ${label} is picked: ${JSON.stringify(shown)} ${JSON.stringify(picked)}`);
          check(picked.over <= 0, `${at} ${label}: horizontal scroll`);
        }
        console.log(`seen  ${at}: switch ${shown.source.right} at ${shown.source.top}, list ${shown.list.right}, range at ${shown.range.top}`);
        if (args.shot && width === 1512 && style === "lean" && theme === "dark") {
          await ev(`document.activeElement?.blur()`);
          const { data } = await tab("Page.captureScreenshot", { format: "png" });
          writeFileSync(args.shot, Buffer.from(data, "base64"));
        }
      }
    }
  }
  console.log(failed ? `${failed} failures` : "all good");
} finally {
  proc.kill();
  await exited;
  rmSync(profile, { recursive: true, force: true });
}
process.exit(failed ? 1 : 0);
