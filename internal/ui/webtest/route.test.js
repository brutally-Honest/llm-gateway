import test from "node:test";
import assert from "node:assert/strict";
import { buildRoute, parseRoute } from "../web/route.js";

test("callUrlRoundTrips", () => {
  const r = { name: "session", id: "s 1/x", call: "ex#2" };
  const h = buildRoute(r);
  assert.equal(h, "#/sessions/s%201%2Fx/call/ex%232");
  assert.deepEqual(parseRoute(h), r);
});

// research D43: a call's Headers link lands on the full exchange page's headers.
test("exchangeHeadersUrlRoundTrips", () => {
  const r = { name: "exchange", id: "e 1", focus: "headers" };
  const h = buildRoute(r);
  assert.equal(h, "#/exchanges/e%201/headers");
  assert.deepEqual(parseRoute(h), r);
});

// spec 070: the Files page's range, search and file are in the hash.
test("filesUrlRoundTrips", () => {
  assert.deepEqual(parseRoute("#/files"), { name: "files", path: "", q: "", range: "30d" });
  assert.equal(parseRoute("#/files?range=never").range, "30d");
  assert.equal(parseRoute("#/filesystem").name, "unknown");
  for (const r of [
    { name: "files", path: "", q: "", range: "30d" },
    { name: "files", path: "", q: "a b&c?", range: "7d" },
    { name: "files", path: "/home/me/a b/c?d#e&f.go", q: "x", range: "today" },
  ]) assert.deepEqual(parseRoute(buildRoute(r)), r);
});

test("oldRoutesStillParse", () => {
  assert.deepEqual(parseRoute(""), { name: "sessions", kind: "all", q: "", account: "", page: 1 });
  assert.deepEqual(parseRoute("#/"), { name: "sessions", kind: "all", q: "", account: "", page: 1 });
  assert.deepEqual(parseRoute("#/ungrouped"), { name: "ungrouped" });
  assert.deepEqual(parseRoute("#/sessions/abc"), { name: "session", id: "abc", call: null });
  assert.deepEqual(parseRoute("#/exchanges/e1"), { name: "exchange", id: "e1" });
  assert.equal(parseRoute("#/nope").name, "unknown");
  assert.equal(parseRoute("#/sessions/%E0%A4%A").name, "unknown");
  for (const h of ["#/", "#/ungrouped", "#/sessions/abc", "#/exchanges/e1"]) assert.equal(buildRoute(parseRoute(h)), h);
});

// 017 AC5: a call's URL names the session and the call, and round-trips; the session's own
// URL names no call.
test("callRouteNamesSessionAndCall", () => {
  assert.equal(buildRoute({ name: "session", id: "s1", call: "e7" }), "#/sessions/s1/call/e7");
  assert.deepEqual(parseRoute("#/sessions/s1/call/e7"), { name: "session", id: "s1", call: "e7" });
  assert.equal(buildRoute({ name: "session", id: "s1", call: null }), "#/sessions/s1");
});

// spec 029: the list's kind and search live in the hash query; kind is left out when all and
// q when empty, and buildRoute is the exact inverse of parseRoute.
test("sessionsRouteCarriesKindAndSearch", () => {
  assert.equal(buildRoute({ name: "sessions", kind: "active", q: "some text" }), "#/?kind=active&q=some%20text");
  assert.deepEqual(parseRoute("#/?kind=active&q=some%20text"), { name: "sessions", kind: "active", q: "some text", account: "", page: 1 });
  assert.equal(buildRoute({ name: "sessions", kind: "all", q: "" }), "#/");
  assert.equal(buildRoute({ name: "sessions" }), "#/");
  assert.equal(buildRoute({ name: "sessions", kind: "look", q: "" }), "#/?kind=look");
  assert.equal(buildRoute({ name: "sessions", kind: "all", q: "x" }), "#/?q=x");
  assert.deepEqual(parseRoute("#/?"), { name: "sessions", kind: "all", q: "", account: "", page: 1 });
  assert.deepEqual(parseRoute("#/?q=x"), { name: "sessions", kind: "all", q: "x", account: "", page: 1 });
});

test("sessionsRouteRoundTripsAwkwardText", () => {
  for (const q of ["a b", "a&b=c", "#hash", "100%", "%20", "a+b", "naïve 日本語 ✓", "x?y/z", " lead and trail "]) {
    for (const kind of ["all", "look", "active", "hooks"]) {
      const r = { name: "sessions", kind, q, account: "", page: 1 };
      const h = buildRoute(r);
      assert.deepEqual(parseRoute(h), r, h);
      assert.equal(buildRoute(parseRoute(h)), h);
    }
  }
  assert.equal(buildRoute({ name: "sessions", kind: "all", q: "a&b #%" }), "#/?q=a%26b%20%23%25");
});

test("sessionsRouteUnknownKindReadsAsAll", () => {
  assert.deepEqual(parseRoute("#/?kind=bogus&q=x"), { name: "sessions", kind: "all", q: "x", account: "", page: 1 });
  assert.deepEqual(parseRoute("#/?kind="), { name: "sessions", kind: "all", q: "", account: "", page: 1 });
  assert.deepEqual(parseRoute("#/?kind=ALL"), { name: "sessions", kind: "all", q: "", account: "", page: 1 });
  assert.equal(buildRoute({ name: "sessions", kind: "bogus", q: "" }), "#/");
  assert.deepEqual(parseRoute("#/?other=1&kind=hooks"), { name: "sessions", kind: "hooks", q: "", account: "", page: 1 });
});

// spec 029 amendment: page joins the hash query, left out on page 1; anything that is not a
// positive integer reads as page 1.
test("sessionsRouteCarriesThePage", () => {
  assert.equal(buildRoute({ name: "sessions", kind: "active", q: "x", account: "", page: 3 }), "#/?kind=active&q=x&page=3");
  assert.equal(buildRoute({ name: "sessions", kind: "all", q: "", account: "", page: 3 }), "#/?page=3");
  assert.equal(buildRoute({ name: "sessions", kind: "all", q: "", account: "", page: 1 }), "#/");
  assert.equal(buildRoute({ name: "sessions", kind: "look", q: "", account: "", page: 1 }), "#/?kind=look");
  assert.deepEqual(parseRoute("#/?kind=active&q=x&page=3"), { name: "sessions", kind: "active", q: "x", account: "", page: 3 });
  for (const bad of ["0", "-2", "abc", "", "1.5", "2e3", " 3", "99999999999999999999"]) {
    assert.equal(parseRoute(`#/?page=${encodeURIComponent(bad)}`).page, 1, `page=${bad}`);
    assert.equal(buildRoute({ name: "sessions", kind: "all", q: "", account: "", page: bad }), "#/", `build page=${bad}`);
  }
  for (const r of [{ kind: "all", q: "", account: "", page: 7 }, { kind: "hooks", q: "a&b #", account: "", page: 2 }, { kind: "look", q: "", account: "", page: 12 }]) {
    const h = buildRoute({ name: "sessions", ...r });
    assert.deepEqual(parseRoute(h), { name: "sessions", ...r }, h);
    assert.equal(buildRoute(parseRoute(h)), h);
  }
});

test("aLongQInTheUrlIsCappedAt200BytesOnACodePointBoundary", () => {
  const bytes = (s) => new TextEncoder().encode(s).length;
  const url = (q) => `#/?q=${encodeURIComponent(q)}`;
  assert.equal(parseRoute(url("a".repeat(300))).q, "a".repeat(200));
  // 'a' + two-byte characters: byte 200 falls inside a character, which is dropped whole
  const two = "a" + "é".repeat(149);
  const q2 = parseRoute(url(two)).q;
  assert.equal(q2, "a" + "é".repeat(99));
  assert.ok(bytes(q2) <= 200);
  // four-byte characters (surrogate pairs) and three-byte ones
  for (const ch of ["😀", "€", "日"]) {
    for (const pad of ["", "a", "ab", "abc"]) {
      const q = parseRoute(url(pad + ch.repeat(100))).q;
      assert.ok(bytes(q) <= 200, `${pad}${ch}: ${bytes(q)} bytes`);
      assert.equal(q, pad + ch.repeat(Math.floor((200 - pad.length) / bytes(ch))));
      assert.ok(!q.includes("�"));
      assert.equal(decodeURIComponent(encodeURIComponent(q)), q, "valid text");
    }
  }
  assert.equal(parseRoute(url("short")).q, "short");
});

// spec 064 AC6: the picked account joins the hash query and is left out when empty.
test("sessionsRouteCarriesTheAccount", () => {
  assert.equal(buildRoute({ name: "sessions", kind: "active", q: "x", account: "work", page: 2 }), "#/?kind=active&q=x&account=work&page=2");
  assert.equal(buildRoute({ name: "sessions", account: "" }), "#/");
  for (const account of ["work", "~/.agent-personal", "a&b #c", "unknown"]) {
    const r = { name: "sessions", kind: "all", q: "", account, page: 1 };
    assert.deepEqual(parseRoute(buildRoute(r)), r, account);
  }
});

// 073 AC24, AC32: the Settings page has its own address
test("settingsHasAnAddress", async () => {
  const { buildRoute, parseRoute } = await import("../web/route.js");
  assert.deepEqual(parseRoute("#/settings"), { name: "settings" });
  assert.equal(buildRoute({ name: "settings" }), "#/settings");
});

// 073 AC6: the Help page has its own address
test("helpHasAnAddress", async () => {
  const { buildRoute, parseRoute } = await import("../web/route.js");
  assert.deepEqual(parseRoute("#/help"), { name: "help" });
  assert.equal(buildRoute({ name: "help" }), "#/help");
});
