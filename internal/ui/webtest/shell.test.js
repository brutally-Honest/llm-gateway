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

// spec 027 C2: the header's Settings button opens a dialog with a Theme and a Style picker;
// a pick applies and stores at once and marks the pressed button.
test("settingsDialogPicksThemeAndStyle", async () => {
  const { StubElement, all, installDom } = await import("./dom-stub.js");
  installDom();
  const { mountShell } = await import("../web/shell.js");
  const head = new StubElement("header");
  const bar = new StubElement("footer");
  const root = new StubElement("html");
  const m = {};
  const storage = { getItem: (k) => m[k] ?? null, setItem: (k, v) => { m[k] = v; } };
  const shell = mountShell({ head, bar, storage, root, theme: "dark", look: "lean" });
  const open = all(head).find((e) => e.className === "settings-open");
  const dlg = all(head).find((e) => e.tagName === "dialog");
  assert.ok(open && dlg, "a Settings button and its dialog");
  assert.equal(open.attrs["aria-haspopup"], "dialog");
  let shown = false;
  dlg.showModal = () => { shown = true; dlg.open = true; };
  dlg.close = () => { dlg.open = false; };
  open.fire("click");
  assert.ok(shown && shell.settingsOpen(), "the button opens it");
  const button = (text) => all(dlg).find((e) => e.tagName === "button" && e.textContent === text);
  const names = all(dlg).filter((e) => e.className === "setting-name").map((e) => e.textContent);
  assert.deepEqual(names, ["Theme", "Style"]);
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
  button("Close").fire("click");
  assert.equal(shell.settingsOpen(), false);
  assert.ok(!all(head).some((e) => e.attrs && e.attrs["aria-label"] === "Theme" && e.parentNode === head), "no theme picker left in the header itself");
});

// spec 061 round 4, item 1: a page adds sections to Settings, and Settings can open at a
// section. Round 5, item 1: a section's step takes the main view's
// place in the same dialog, and canCloseSettings keeps it open while a request is on its way
test("settingsTakesSectionsAndStepsAndOpensAtOne", async () => {
  const { StubElement, all, installDom } = await import("./dom-stub.js");
  installDom();
  const { mountShell } = await import("../web/shell.js");
  const head = new StubElement("header");
  const section = new StubElement("section");
  const target = new StubElement("h3");
  section.append(target);
  const step = new StubElement("div");
  let opened = 0;
  let closed = 0;
  let busy = false;
  const shell = mountShell({ head, storage: null, root: new StubElement("html"), theme: "dark", settingsSections: [section], settingsSteps: [step], onSettingsOpen: () => opened++, onSettingsClose: () => closed++, canCloseSettings: () => !busy });
  const dlg = all(head).find((e) => e.tagName === "dialog");
  dlg.showModal = () => { dlg.open = true; };
  dlg.close = () => { dlg.open = false; dlg.fire("close"); };
  const home = all(dlg).find((e) => e.className.includes("settings-home"));
  assert.equal(section.parentNode, home, "the section is in Settings' main view");
  assert.equal(step.parentNode, home.parentNode, "the step sits beside the main view, in the same box");
  assert.ok(step.classes.has("off") && step.attrs.inert === "", "the step starts invisible and inert");
  assert.equal(all(dlg).filter((e) => e.tagName === "dialog").length, 1, "no dialog inside Settings");
  let scrolled = null;
  target.scrollIntoView = (o) => { scrolled = o; };
  shell.openSettings(target);
  assert.equal(dlg.open, true);
  assert.equal(opened, 1);
  assert.deepEqual(scrolled, { block: "nearest" });
  assert.equal(globalThis.document.activeElement, target);
  all(head).find((e) => e.className === "settings-open").fire("click");
  assert.equal(opened, 2, "the gear runs the hook too");

  shell.showSettingsStep(step, "step-title");
  assert.ok(!step.classes.has("off") && step.attrs.inert === undefined, "the step is shown");
  assert.ok(home.classes.has("off") && home.attrs.inert === "", "the main view is invisible and inert");
  assert.equal(dlg.attrs["aria-labelledby"], "step-title");
  busy = true;
  const scrim = all(dlg).find((e) => e.className === "call-scrim");
  scrim.fire("click");
  shell.closeSettings();
  let prevented = false;
  dlg.fire("cancel", { preventDefault: () => { prevented = true; } });
  assert.equal(dlg.open, true, "neither a click outside nor closeSettings closes it while busy");
  assert.ok(prevented, "Escape waits too");
  let keyStopped = false;
  dlg.fire("keydown", { key: "Escape", preventDefault: () => { keyStopped = true; } });
  assert.ok(keyStopped, "the key itself is stopped, so a second Escape cannot close it either");
  busy = false;
  scrim.fire("click");
  assert.equal(dlg.open, false, "a click outside closes it");
  assert.equal(closed, 1, "the close hook runs");
  assert.ok(!home.classes.has("off") && step.classes.has("off"), "a closed Settings opens again on its main view");
  assert.equal(dlg.attrs["aria-labelledby"], "settings-title");
  assert.equal(shell.modalOpen(), false);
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
  shell.setRoute({ name: "files", path: "" });
  assert.deepEqual(current(), ["Files page"]);
  shell.setRoute({ name: "sessions" });
  assert.deepEqual(current(), ["Sessions page"]);
  for (const name of ["session", "exchange", "ungrouped", "unassigned"]) {
    shell.setRoute({ name, id: "x" });
    assert.deepEqual(current(), ["Sessions true"], `${name} is under Sessions, and not the page itself`);
  }
  shell.setRoute({ name: "notfound" });
  assert.deepEqual(current(), []);
  assert.equal(all(head).filter((e) => e.className === "crumbs").length, 0, "the way back is in the page's own title row");
  assert.ok(textOf(nav).trim());
});
