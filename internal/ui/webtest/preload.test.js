// index.html names every module of the page, so the browser asks for all of them at once and the first
// session rows do not wait for one file to name the next.
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const read = (f) => readFileSync(new URL(`../web/${f}`, import.meta.url), "utf8");

test("indexNamesEveryModuleTheAppReaches", () => {
  const reached = new Set(["app.js"]);
  for (const f of reached) {
    for (const m of read(f).matchAll(/^(?:import|export)\b[^;]*?from "\.\/([^"]+)";/gm)) reached.add(m[1]);
  }
  reached.delete("app.js"); // the script itself
  const named = [...read("index.html").matchAll(/<link rel="modulepreload" href="([^"]+)">/g)].map((m) => m[1]);
  assert.ok(reached.size > 30, "the imports were found");
  assert.deepEqual(named, [...reached].sort(), "add a new module to index.html, take a removed one out, in order of name");
});
