import test from "node:test";
import assert from "node:assert/strict";
import { omittedNote, hookInputEntry, prettyJSON, readableJSON, upsertSession } from "../web/entries.js";

// RFC 3339 drops trailing zeros, so as plain text "…05.12Z" sorts after "…05.123Z".
test("upsertSession orders by the instant of the last activity, not its text", () => {
  const older = { id: "a", last_at: "2026-01-01T00:00:05.12Z" };
  const newer = { id: "b", last_at: "2026-01-01T00:00:05.123Z" };
  assert.deepEqual(upsertSession([newer], older).map((r) => r.id), ["b", "a"]);
  assert.deepEqual(upsertSession([older], newer).map((r) => r.id), ["b", "a"]);
});

test("omittedNote gives the wording only when bytes were omitted", () => {
  assert.equal(omittedNote(0), "");
  assert.equal(omittedNote(undefined), "");
  assert.equal(omittedNote(42), "… 42 bytes omitted");
});

test("hookInputEntry takes truncation from the hook input, not the call input", () => {
  const call = { id: "c", exchange_id: "ex", truncated: true, hook_omitted_bytes: 0 };
  assert.equal(hookInputEntry(call).truncated, false);
  assert.equal(hookInputEntry(call).exchange_id, "ex");
  assert.equal(hookInputEntry({ ...call, hook_omitted_bytes: 5 }).truncated, true);
  assert.equal(hookInputEntry({ id: "c", exchange_id: "ex" }).truncated, false);
});

// spec 046 U10: the tool dialog's Input shows strings with line breaks as real lines.
test("readableJSONShowsLineBreaksInStrings", () => {
  const text = JSON.stringify({ command: "echo one\necho two", n: 2, flag: true, list: ["a", "b\nc"], nested: { text: "x\ny" } });
  const out = readableJSON(text);
  assert.ok(out.includes("echo one\n    echo two"), "a real newline between the two lines");
  assert.ok(!out.includes("\\n"), "no literal backslash-n");
  assert.equal(out, [
    "{",
    '  "command": "echo one',
    '    echo two",',
    '  "n": 2,',
    '  "flag": true,',
    '  "list": [',
    '    "a",',
    '    "b',
    '      c"',
    "  ],",
    '  "nested": {',
    '    "text": "x',
    '      y"',
    "  }",
    "}",
  ].join("\n"));
  // a string without a newline is its JSON form
  assert.equal(readableJSON(JSON.stringify({ a: "plain" })), prettyJSON(JSON.stringify({ a: "plain" })));
  assert.equal(readableJSON(JSON.stringify({ a: "b" })), prettyJSON(JSON.stringify({ a: "b" })));
  // quotes and backslashes inside a multi-line string are escaped as JSON escapes them
  assert.equal(readableJSON(JSON.stringify({ msg: 'say "hi"\nok\\' })), '{\n  "msg": "say \\"hi\\"\n    ok\\\\"\n}');
  // a top-level multi-line string and an empty container keep their JSON shape
  assert.equal(readableJSON(JSON.stringify("p\nq")), '"p\n  q"');
  assert.equal(readableJSON(JSON.stringify({ e: [], o: {} })), '{\n  "e": [],\n  "o": {}\n}');
});

test("readableJSONReturnsNonJSONUnchanged", () => {
  assert.equal(readableJSON("not json\nat all"), "not json\nat all");
  assert.equal(readableJSON(""), "");
});
