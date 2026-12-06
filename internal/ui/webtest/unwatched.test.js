import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createSideCard } from "../web/side-card.js";
import { installDom, textOf } from "./dom-stub.js";

// spec 052 AC21: the Files tab says which folders were too big to watch.
const view = (unwatched) => ({
  overview: { files: { added: 0, removed: 0, read: 0 } },
  files: { changed: [], read: [], searches: [], by_turn: [], coverage: "Files seen at checkpoints.", empty: "No files changed.", unwatched },
  commands: { items: [], coverage: "" },
  sites: { items: [], coverage: "" },
  context: { main: [], subs: [], coverage: "" },
});

test("filesTabNamesFoldersTooBigToWatch", () => {
  installDom();
  const card = createSideCard({});
  card.update(view(["/work/huge", "/work/other"]));
  const t = textOf(card.el).replace(/\s+/g, " ");
  assert.match(t, /Too big to watch: \/work\/huge, \/work\/other\. File changes there are not tracked in this session\./);
  assert.ok(t.includes("No files changed."), "the empty line still shows");
  card.update(view(undefined));
  assert.ok(!textOf(card.el).includes("Too big to watch"), "no mark, no note");
});

test("sideCardNeverWritesHTML", () => {
  const src = readFileSync(new URL("../web/side-card.js", import.meta.url), "utf8");
  assert.ok(!/innerHTML|outerHTML|insertAdjacentHTML/.test(src));
});
