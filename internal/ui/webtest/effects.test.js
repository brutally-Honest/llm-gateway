import test from "node:test";
import assert from "node:assert/strict";
import { attributionText } from "../web/effects.js";

// spec 015 AC12: the label as glyph and word, then "#n Name" from the model call that asked
// for the tool, the name alone when no captured call asked, every candidate for several;
// nothing when the server sent no label.
test("attributionText", () => {
  const nos = new Map([["t1", 1], ["t2", 2]]);
  assert.equal(attributionText({ label: "named", tool: { id: "t2", name: "Edit" } }, nos), "● named: #2 Edit");
  assert.equal(attributionText({ label: "only_one", tool: { id: "t9", name: "Bash" } }, nos), "◐ only one running: Bash");
  assert.equal(
    attributionText({ label: "several", candidates: [{ id: "t1", name: "Bash" }, { id: "t3", name: "Bash", agent_id: "a1" }] }, nos),
    "◌ several running: #1 Bash, Bash (agent)",
  );
  assert.equal(attributionText({ label: "outside" }, nos), "○ outside any tool call");
  assert.equal(attributionText({ label: "harness" }, nos), "⚙ the agent's own traffic");
  assert.equal(attributionText({ label: "harness", client: "client-a" }, nos), "⚙ Client A's own traffic");
  assert.equal(attributionText(undefined, nos), "");
});

// spec 017 AC12, spec 060: the unassigned connections page sits in the sessions list's column
// under a title with labelled counts; the connections are grouped by host and port and a
// group opens to its connections, each with its label and outcome as glyph and word, a
// failure in the failure colour; unassigned file effects follow in their own card; the
// breadcrumb leads back to Sessions.
test("unassignedPageUsesLabelsAndBreadcrumb", async () => {
  const { installDom, textOf, withClass, byTag } = await import("./dom-stub.js");
  installDom();
  const { createUnassignedPage } = await import("../web/effects-list.js");
  const { breadcrumb } = await import("../web/route.js");
  const conns = [
    { id: 1, kind: "net_conn", client: "unknown", at: "2026-01-01T00:00:00Z", host: "example.com", port: 443, via: "http", bytes_up: 0, bytes_down: 32, duration_ms: 850, outcome: "ok", detail: "GET http://example.com/" },
    { id: 2, kind: "net_conn", client: "unknown", at: "2026-01-01T00:01:00Z", host: "harness.example", port: 443, via: "connect", bytes_up: 10, bytes_down: 0, duration_ms: 12, outcome: "error", attribution: { label: "harness", client: "client-a" } },
  ];
  const files = [{ id: 3, kind: "file_change", change: "modified", path: "notes.md", size: 20, at: "2026-01-01T00:02:00Z" }];
  const groups = {
    connections: 2, harness: 1, files: 1,
    groups: [
      { host: "example.com", port: 443, count: 1, up: 0, down: 32, last: "2026-01-01T00:00:00Z", harness: false },
      // older than example.com, so it stays second once shown (D10a)
      { host: "harness.example", port: 443, count: 1, up: 10, down: 0, last: "2025-12-31T23:59:00Z", harness: true, client: "client-a" },
    ],
  };
  const asked = [];
  const getJSON = async (path, params) => {
    asked.push([path, params]);
    const host = params.host;
    return { effects: conns.filter((c) => c.host === host) };
  };
  const pg = createUnassignedPage({ getJSON, retry() {} });
  pg.render({ groups, files, showHarness: true });
  assert.ok(pg.el.className.split(" ").includes("page"), "the column of every page");
  assert.equal(byTag(pg.el, "h1")[0].textContent, "Connections not tied to a session");
  assert.equal(withClass(pg.el, "pg-count")[0].textContent, "2 connections to 2 hosts");
  const cells = (cls) => withClass(pg.el, cls).filter((c) => c.tagName === "td").map((c) => textOf(c).replace(/\s+/g, " ").trim());
  assert.deepEqual(cells("host").map((c) => c.replace(/ /g, "")), ["▸example.com:443", "▸harness.example:443"]);
  // 073 AC18: a host may wrap after a dot or a dash, never inside a word
  assert.deepEqual(withClass(pg.el, "group-name")[0].children.map((n) => n.tagName === "wbr" ? "|" : n.textContent).join(""), "example.|com:|443|");
  assert.deepEqual(cells("count"), ["1", "1"]);
  const toggles = withClass(pg.el, "group-toggle");
  assert.deepEqual(toggles.map((b) => [b.tagName, b.attrs["aria-expanded"]]), [["button", "false"], ["button", "false"]], "a real button, closed");
  assert.equal(asked.length, 0, "nothing is read until a group opens");
  toggles[1].fire("click");
  await new Promise((r) => setTimeout(r, 0));
  assert.deepEqual(asked, [["effects/unassigned", { host: "harness.example", port: 443, limit: 200, after: undefined }]]);
  assert.equal(toggles[1].attrs["aria-expanded"], "true");
  assert.deepEqual(cells("label").slice(-1), ["⚙ Client A's own traffic"]);
  assert.deepEqual(cells("status"), ["! error"]);
  assert.equal(withClass(withClass(pg.el, "detail")[1], "bad").length, 1, "the failure is in the failure colour");
  assert.deepEqual(cells("bytes").slice(-1), ["↑ 10 B · ↓ 0 B"]);
  toggles[1].fire("click");
  assert.equal(toggles[1].attrs["aria-expanded"], "false", "a second click closes it");
  assert.equal(cells("status").length, 0);
  assert.match(textOf(byTag(withClass(pg.el, "files-table")[0], "tbody")[0]).replace(/\s+/g, " "), /notes\.md ~ modified 20 B/);
  assert.equal(byTag(pg.el, "table").length, 2, "the hosts and the files each in a table");
  assert.equal(byTag(pg.el, "img").length, 0);
  assert.deepEqual(breadcrumb({ name: "unassigned" }).map((p) => [p.text, p.href]), [["Sessions", "#/"]], "the page's own heading names it");
  pg.render({ groups: null, files: [], loading: true });
  assert.match(textOf(pg.el), /Loading the connections…/);
});
