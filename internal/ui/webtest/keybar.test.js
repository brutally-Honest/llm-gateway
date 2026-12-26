import test from "node:test";
import assert from "node:assert/strict";
import { handleKey, isTextInput } from "../web/keys.js";
import { HELP } from "../web/terms.js";

const sessions = { name: "sessions" };
const turns = { name: "session", id: "s", call: null };
const call = { name: "session", id: "s", call: "x" };

// 073: the shortcuts are listed on the Help page, not in a bar: every key it lists does something
// where it says, and every key that does something is listed
test("theHelpPageListsEveryWorkingShortcutAndNoOther", () => {
  const files = { name: "files", path: "" };
  const works = {
    "/": [[sessions, "/", "filter"], [files, "/", "filter"]],
    "↑ ↓ then Enter": [[sessions, "ArrowUp", "select"], [sessions, "ArrowDown", "select"], [sessions, "Enter", "open"]],
    "j k": [[turns, "j", "turn"], [turns, "k", "turn"]],
    "↑ ↓": [[call, "ArrowUp", "call"], [call, "ArrowDown", "call"]],
    Esc: [[call, "Escape", "close"]],
    Backspace: ["ungrouped", "exchange", "unassigned", "files", "settings", "help"].map((name) => [{ name, path: "" }, "Backspace", "toSessions"]),
    "?": [sessions, turns, call, files, { name: "help" }].map((r) => [r, "?", "help"]),
  };
  assert.deepEqual(HELP.find((s) => s.id === "keyboard").keys.map(([k]) => k), Object.keys(works));
  const listed = new Set();
  for (const uses of Object.values(works)) {
    for (const [route, key, type] of uses) {
      assert.equal((handleKey(route, { key }) || {}).type, type, `${route.name} ${key}`);
      listed.add(`${route.name}${route.call ? "+call" : ""} ${key}`);
    }
  }
  for (const route of [sessions, turns, call, files, { name: "settings" }]) {
    for (const key of ["/", "?", "Enter", "Escape", "Backspace", "ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "Home", "End", " ", ..."abcdefghijklmnopqrstuvwxyz"]) {
      if (handleKey(route, { key })) assert.ok(listed.has(`${route.name}${route.call ? "+call" : ""} ${key}`) || key === "?", `${route.name} ${key} is not on the Help page`);
    }
  }
});

test("shortcutsIgnoredInInputAndEscLeaves", () => {
  assert.equal(handleKey(turns, { key: "j", inInput: true }), null);
  assert.equal(handleKey(turns, { key: "Backspace", inInput: true }), null);
  assert.deepEqual(handleKey(turns, { key: "Escape", inInput: true }), { type: "leaveInput" });
  assert.deepEqual(handleKey(turns, { key: "j" }), { type: "turn", delta: 1 });
  assert.equal(handleKey(turns, { key: "j", ctrlKey: true }), null);
  assert.deepEqual(handleKey(call, { key: "Escape" }), { type: "close" });
  assert.equal(handleKey(sessions, { key: "j" }), null);
  assert.equal(isTextInput({ tagName: "INPUT", type: "search" }), true);
  assert.equal(isTextInput({ tagName: "INPUT", type: "checkbox" }), false);
  assert.equal(isTextInput({ tagName: "BUTTON" }), false);
});

test("ungroupedAndExchangeGoBackToSessionsWithBackspace", () => {
  for (const route of [{ name: "ungrouped" }, { name: "exchange", id: "e" }]) {
    assert.deepEqual(handleKey(route, { key: "Backspace" }), { type: "toSessions" });
    assert.equal(handleKey(route, { key: "j" }), null);
  }
});

test("turnKeysMoveAndFindErrors", () => {
  // j/k step through turns; 013's other session keys are gone (spec 016 AC13, Q4)
  assert.deepEqual(handleKey(turns, { key: "k" }), { type: "turn", delta: -1 });
  for (const key of ["e", "t", "Enter", "h", "/", "Backspace"]) assert.equal(handleKey(turns, { key }), null, key);
  assert.deepEqual(handleKey(call, { key: "ArrowDown" }), { type: "call", delta: 1 });
  assert.equal(handleKey(call, { key: "t" }), null);
});

// 073 AC17: "?" opens the Help page from every page; the Files list has a search box of its own
test("helpOpensEverywhereAndTheFilesSearchTakesTheSlash", () => {
  for (const route of [sessions, turns, call, { name: "files", path: "" }, { name: "help" }, { name: "settings" }]) assert.deepEqual(handleKey(route, { key: "?" }), { type: "help" });
  assert.equal(handleKey(turns, { key: "?", inInput: true }), null, "not while typing");
  assert.deepEqual(handleKey({ name: "files", path: "" }, { key: "/" }), { type: "filter" });
  assert.equal(handleKey({ name: "files", path: "/w/a" }, { key: "/" }), null);
  for (const name of ["files", "settings", "help"]) assert.deepEqual(handleKey({ name, path: "" }, { key: "Backspace" }), { type: "toSessions" });
});
