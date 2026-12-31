import test from "node:test";
import assert from "node:assert/strict";
import { breadcrumb } from "../web/route.js";

test("breadcrumbStartsAtSessions", () => {
  for (const name of ["sessions", "files", "settings", "help"]) assert.deepEqual(breadcrumb({ name }), [], `${name} is in the top bar, with no trail`);
  for (const route of [{ name: "ungrouped" }, { name: "exchange", id: "e" }, { name: "session", id: "s", call: null }]) {
    const b = breadcrumb(route);
    assert.deepEqual(b[0], { text: "Sessions", href: "#/" });
  }
});

// spec 027 C7a item 4: the page heading says the session's title, so the trail stops at the
// link back; no crumb repeats the heading
test("breadcrumbDropsTheCrumbThatRepeatsTheHeading", () => {
  const back = { text: "Sessions", href: "#/" };
  assert.deepEqual(breadcrumb({ name: "session", id: "s1", call: null }), [back]);
  assert.deepEqual(breadcrumb({ name: "ungrouped" }), [back]);
  assert.deepEqual(breadcrumb({ name: "unassigned" }), [back]);
  assert.deepEqual(breadcrumb({ name: "exchange", id: "e" }), [back]);
  assert.deepEqual(breadcrumb({ name: "exchange", id: "e" }, { sessionId: "" }), [back, { text: "Calls not tied to a session", href: "#/ungrouped" }]);
  assert.deepEqual(breadcrumb({ name: "exchange", id: "e" }, { sessionId: "s 1", sessionTitle: "Seeded" }), [back, { text: "Seeded", href: "#/sessions/s%201" }]);
});

// spec 027 C2, 073 AC24: the Settings page's Look holds a Theme and a Style switch; a pick
// applies and stores at once and marks the pressed button.
test("settingsPagePicksThemeAndStyle", async () => {
  const { StubElement, all, installDom, textOf } = await import("./dom-stub.js");
  installDom();
  const { createSettingsPage } = await import("../web/settings-page.js");
  const root = new StubElement("html");
  const m = {};
  const storage = { getItem: (k) => m[k] ?? null, setItem: (k, v) => { m[k] = v; } };
  let reads = 0;
  let keepReads = 0;
  const storageArea = { el: new StubElement("div"), refresh: () => reads++, status: () => reads++, readKeep: () => keepReads++ };
  const page = createSettingsPage({ storage, root, storageArea });
  assert.equal(reads, 2, "the sizes and a cleanup's status are read each time the page shows");
  assert.equal(keepReads, 1, "and so is how long data is kept (spec 075)");
  assert.equal(all(page.el).includes(storageArea.el), true, "Storage and Clean up are on the page");
  assert.match(textOf(page.el), /Settings.*Look.*Saved in this browser\..*Theme.*Style.*Lean is soft and rounded\. Stark is square, with capital labels\./s);
  const button = (text) => all(page.el).find((e) => e.tagName === "button" && e.textContent === text);
  assert.equal(button("Dark").attrs["aria-pressed"], "true");
  assert.equal(button("Lean").attrs["aria-pressed"], "true");
  button("Stark").fire("click");
  assert.equal(root.attrs["data-style"], "stark");
  assert.equal(m.style, "stark");
  assert.equal(button("Stark").attrs["aria-pressed"], "true");
  assert.equal(button("Lean").attrs["aria-pressed"], "false");
  button("Light").fire("click");
  assert.equal(root.attrs["data-theme"], "light");
  assert.equal(root.attrs["data-style"], "stark", "the theme keeps the style");
});

// 073 AC37: another page is read out and named in the browser's tab; the first one is not read
// twice, and staying on a page says nothing.
test("aPageChangeIsReadOutAndNamesTheTab", async () => {
  const { StubElement, all, installDom } = await import("./dom-stub.js");
  installDom();
  const { mountShell } = await import("../web/shell.js");
  const head = new StubElement("header");
  const shell = mountShell({ head, root: new StubElement("html") });
  const said = all(head).find((e) => e.className === "sr-only");
  assert.equal(said.attrs.role, "status");
  shell.setRoute({ name: "sessions" });
  assert.equal(document.title, "Sessions · Gateway");
  assert.equal(said.textContent, "", "the browser reads the first page");
  for (const [route, name] of [
    [{ name: "session", id: "x" }, "Session"],
    [{ name: "files", path: "" }, "Files"],
    [{ name: "files", path: "/a/b.go" }, "File"],
    [{ name: "exchange", id: "x" }, "Model call"],
    [{ name: "ungrouped" }, "Calls not tied to a session"],
    [{ name: "unassigned" }, "Connections not tied to a session"],
    [{ name: "help" }, "Help"],
    [{ name: "settings" }, "Settings"],
    [{ name: "unknown" }, "Page not found"],
    [{ name: "sessions" }, "Sessions"],
  ]) {
    shell.setRoute(route);
    assert.equal(said.textContent, name);
    assert.equal(document.title, `${name} · Gateway`);
  }
  said.textContent = "";
  shell.setRoute({ name: "sessions", page: 2 });
  assert.equal(said.textContent, "", "the next page of a list is not another page");
});

// 073 AC1: every page's header names the four pages, and marks the one that is shown.
test("theTopBarNamesFourPagesAndMarksTheOneShown", async () => {
  const { StubElement, all, installDom, textOf } = await import("./dom-stub.js");
  installDom();
  const { mountShell } = await import("../web/shell.js");
  const head = new StubElement("header");
  const storage = { getItem: () => null, setItem: () => {} };
  const shell = mountShell({ head, storage, root: new StubElement("html"), theme: "dark" });
  const nav = all(head).find((e) => e.tagName === "nav");
  assert.equal(nav.attrs["aria-label"], "Pages");
  assert.deepEqual(nav.children.map((e) => e.textContent), ["Sessions", "Files", "Help", "Settings"], "by name, on every page (073 AC1)");
  const current = () => nav.children.filter((e) => e.attrs["aria-current"]).map((e) => `${e.textContent} ${e.attrs["aria-current"]}`);
  assert.equal(nav.children[1].href, "#/files");
  assert.equal(nav.children[2].href, "#/help");
  assert.ok(nav.children.every((e) => e.tagName === "a"), "all four are links");
  assert.equal(nav.children[3].href, "#/settings");
  shell.setRoute({ name: "files", path: "" });
  assert.deepEqual(current(), ["Files page"]);
  shell.setRoute({ name: "sessions" });
  assert.deepEqual(current(), ["Sessions page"]);
  shell.setRoute({ name: "help" });
  assert.deepEqual(current(), ["Help page"]);
  shell.setRoute({ name: "settings" });
  assert.deepEqual(current(), ["Settings page"]);
  for (const name of ["session", "exchange", "ungrouped", "unassigned"]) {
    shell.setRoute({ name, id: "x" });
    assert.deepEqual(current(), ["Sessions true"], `${name} is under Sessions, and not the page itself`);
  }
  shell.setRoute({ name: "notfound" });
  assert.deepEqual(current(), []);
  assert.equal(all(head).filter((e) => e.className === "crumbs").length, 0, "the way back is in the page's own title row");
  assert.ok(textOf(nav).trim());
});
