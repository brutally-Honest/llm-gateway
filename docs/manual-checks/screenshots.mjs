// Takes the README screenshots: each URL in light and dark, headless, as PNG. It drives
// Chrome or Chromium over the DevTools protocol, so it needs node 22.12+ and a Chrome binary,
// and no packages. The theme is set the way the page's own toggle stores it (localStorage
// "theme"). Run it through docs/manual-checks/demo-screenshots.sh, which seeds a throwaway
// gateway first; see docs/release-checklist.md "README screenshots".
//
//   node docs/manual-checks/screenshots.mjs --out docs/images [--chrome PATH] [--width 1280]
//        [--height 800] [--wait 4000] [--size NAME=WxH ...] [--click NAME=SELECTOR ...]
//        [--scroll NAME=SELECTOR ...] [--when NAME=SELECTOR ...]
//        NAME=URL [NAME=URL ...]
//
// Each NAME=URL writes <out>/<NAME>-light.png and <out>/<NAME>-dark.png. --size gives one
// shot its own viewport. --click clicks the element SELECTOR matches unless it is already
// expanded (a turn's "All" chip opens its steps); then --scroll scrolls one to the top of
// its scrolling box (the session page's story scrolls inside its own card). --when is a
// check that the element exists: when any of a shot's SELECTORs matches nothing on the page,
// that shot is skipped with a "skipped" line, not an error, so a view that is not built yet
// does not stop the others.
import { spawn } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync, existsSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { parseArgs } from "node:util";

const { values: args, positionals } = parseArgs({
  allowPositionals: true,
  options: {
    out: { type: "string", default: "docs/images" },
    chrome: { type: "string", default: "" },
    width: { type: "string", default: "1280" },
    height: { type: "string", default: "800" },
    wait: { type: "string", default: "4000" },
    size: { type: "string", multiple: true, default: [] },
    click: { type: "string", multiple: true, default: [] },
    scroll: { type: "string", multiple: true, default: [] },
    when: { type: "string", multiple: true, default: [] },
  },
});
const pair = (p) => {
  const i = p.indexOf("=");
  if (i < 1) throw new Error(`want NAME=VALUE, got ${p}`);
  return [p.slice(0, i), p.slice(i + 1)];
};
const sizes = new Map(args.size.map(pair));
const clicks = new Map(args.click.map(pair));
const scrolls = new Map(args.scroll.map(pair));
// A shot may have several --when checks: each NAME gathers its selectors in a list.
const whens = new Map();
for (const [name, sel] of args.when.map(pair)) whens.set(name, [...(whens.get(name) ?? []), sel]);
const shots = positionals.map((p) => {
  const [name, url] = pair(p);
  const [w, h] = (sizes.get(name) ?? `${args.width}x${args.height}`).split("x").map(Number);
  return { name, url, width: w, height: h, click: clicks.get(name), scroll: scrolls.get(name), when: whens.get(name) ?? [] };
});
if (shots.length === 0) throw new Error("no NAME=URL given");

const chrome =
  args.chrome ||
  ["google-chrome", "chromium", "chromium-browser", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"]
    .map((c) => (c.startsWith("/") ? c : process.env.PATH.split(":").map((d) => join(d, c)).find(existsSync)))
    .find((c) => c && existsSync(c));
if (!chrome) throw new Error("no Chrome or Chromium found: pass --chrome PATH");

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const profile = mkdtempSync(join(tmpdir(), "llmgw-shots-"));
const proc = spawn(chrome, [
  "--headless=new", "--remote-debugging-port=0", `--user-data-dir=${profile}`,
  "--no-first-run", "--no-default-browser-check", "--hide-scrollbars", "--disable-gpu",
  "about:blank",
], { stdio: "ignore" });

try {
  // Chrome writes its port to DevToolsActivePort in the profile once it listens.
  let port;
  for (let i = 0; i < 100 && !port; i++) {
    await sleep(100);
    const f = join(profile, "DevToolsActivePort");
    if (existsSync(f)) port = readFileSync(f, "utf8").split("\n")[0];
  }
  if (!port) throw new Error("Chrome did not start its DevTools port");
  // A new tab of our own: the start tab of a headless Chrome can be swapped out under us.
  const page = await (await fetch(`http://127.0.0.1:${port}/json/new?about:blank`, { method: "PUT" })).json();
  const ws = new WebSocket(page.webSocketDebuggerUrl);
  await new Promise((r, j) => { ws.onopen = r; ws.onerror = j; });
  let id = 0;
  const pending = new Map();
  ws.onmessage = (m) => {
    const msg = JSON.parse(m.data);
    if (msg.id && pending.has(msg.id)) {
      const { r, j, method } = pending.get(msg.id);
      pending.delete(msg.id);
      msg.error ? j(new Error(`${msg.error.message} (${method})`)) : r(msg.result);
    }
  };
  const send = (method, params = {}) =>
    new Promise((r, j) => { const n = ++id; pending.set(n, { r, j, method }); ws.send(JSON.stringify({ id: n, method, params })); });

  await send("Page.enable");
  const go = async (url) => { await send("Page.navigate", { url }); await sleep(Number(args.wait)); };

  for (const theme of ["light", "dark"]) {
    for (const s of shots) {
      await send("Emulation.setDeviceMetricsOverride", { width: s.width, height: s.height, deviceScaleFactor: 1, mobile: false });
      // Store the theme on the page's origin, then load the page afresh so boot.js applies it
      // (going straight on to a URL that differs only in its #fragment would not run it again).
      await go(new URL("/", s.url).href);
      await send("Runtime.evaluate", { expression: `localStorage.setItem("theme", ${JSON.stringify(theme)})` });
      await send("Page.navigate", { url: "about:blank" });
      await sleep(300);
      await go(s.url);
      // The --when check: a shot whose element is not on the page is skipped, not an error.
      if (s.when.length) {
        const { result } = await send("Runtime.evaluate", {
          expression: `${JSON.stringify(s.when)}.filter((sel) => !document.querySelector(sel))`,
          returnByValue: true,
        });
        if (result.value.length) {
          console.log(`skipped ${s.name} (${theme}): not on the page: ${result.value.join(", ")}`);
          continue;
        }
      }
      // click acts on every match in document order, so one selector list can open a panel
      // and then the folds inside it; scroll acts on the first match.
      const act = {
        click: 'for (const e of all) if (e.getAttribute("aria-expanded") !== "true") e.click();',
        scroll: 'all[0].scrollIntoView({ block: "start" });',
      };
      for (const [what, sel] of [["click", s.click], ["scroll", s.scroll]]) {
        if (!sel) continue;
        const { result } = await send("Runtime.evaluate", {
          expression: `(() => { const all = [...document.querySelectorAll(${JSON.stringify(sel)})]; if (!all.length) return false; ${act[what]} return true; })()`,
          returnByValue: true,
        });
        if (!result.value) throw new Error(`${s.name}: nothing matches ${sel}`);
        await sleep(800);
      }
      const { data } = await send("Page.captureScreenshot", { format: "png" });
      const file = join(args.out, `${s.name}-${theme}.png`);
      writeFileSync(file, Buffer.from(data, "base64"));
      console.log(`${file}  ${Math.round(Buffer.from(data, "base64").length / 1024)} KB`);
    }
  }
  ws.close();
} finally {
  proc.kill();
  await sleep(300);
  rmSync(profile, { recursive: true, force: true });
}
