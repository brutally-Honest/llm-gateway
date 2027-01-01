import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { StubElement, byTag, installDom, textOf, withClass } from "./dom-stub.js";

// How long data is kept, on the Settings page (spec 075 AC7 to AC11).

installDom();
const c = await import("../web/cleanup.js");
const { createSettingsPage } = await import("../web/settings-page.js");
const { dayWhen } = await import("../web/fmt.js");

const NEXT = () => {
  const d = new Date();
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() + 1, 9, 14).toISOString();
};
const keep = (over = {}) => ({ days: 30, source: "file", file: "/tmp/x/config.yaml", editable: true, under: "capture:", line: "keep_days: 30", next_cleanup: NEXT(), rev: "r1", ...over });
const preview = (over = {}) => ({
  days: 7, cutoff: "1700000000123456789", cutoff_time: "2023-11-14T22:13:20Z", sessions: 3, calls: 12, hook_events: 0, effects: 0,
  blob_files: 4, blob_bytes: 3 * 1024 * 1024, inline_bytes: 0, pending: 0, token: "tok", expires_at: "x", forever: false, deletes: true, ...over,
});
const NOTHING = { sessions: 0, calls: 0, blob_bytes: 0, deletes: false };
const RUNNING = { state: "running", source: "page", phase: "delete", sessions_done: 1, sessions_total: 3 };
const delay = () => new Promise((r) => setTimeout(r, 0));
const later = () => new Promise((r) => setTimeout(r, 15));
const refused = (status, code, message = code) => Object.assign(new Error(message), { status, code });

// build makes the sections against a gateway the test plays: state.keep is what it holds.
function build(over = {}) {
  const state = { keep: keep(over.keep), status: { state: "idle" } };
  const calls = { get: [], post: [] };
  const s = c.createStorage({
    pollMs: 60000,
    busyMs: over.busyMs,
    getJSON: async (path, q) => {
      calls.get.push([path, q]);
      if (path === "prune/status") return state.status;
      if (path === "keep-days") return over.getKeep ? over.getKeep(state) : state.keep;
      if (path === "keep-days/preview") {
        const forever = q.days === "forever";
        const base = preview({ days: forever ? 0 : Number(q.days), forever, ...(forever ? { ...NOTHING, cutoff: "0" } : {}) });
        return over.preview ? over.preview(base, q) : base;
      }
      return preview({ days: q && q.days });
    },
    postJSON: async (path, body) => {
      calls.post.push([path, body]);
      if (over.post) return over.post(body, state);
      const days = body.days === "forever" ? 0 : Number(body.days);
      state.keep = keep({ ...over.keep, days, next_cleanup: days ? NEXT() : null, rev: "r2" });
      return { keep: state.keep, cleanup: body.delete ? { ...RUNNING } : null };
    },
  });
  const all = () => byTag(s.el, "button");
  const t = {
    s,
    calls,
    state,
    days: byTag(s.el, "input").find((i) => i.id === "sp-keep"),
    now: byTag(s.el, "input").find((i) => i.id === "sp-days"),
    btn: (text) => all().find((b) => b.textContent === text),
    step: (text) => byTag(s.dialog, "button").find((b) => b.textContent === text),
    buttons: () => byTag(withClass(s.dialog, "mf")[0], "button").filter((b) => !b.hidden).map((b) => b.textContent),
    schedule: () => withClass(s.el, "set-schedule")[0].textContent,
    why: () => withClass(s.el, "set-why")[0],
    result: () => withClass(s.el, "set-result")[0],
    heading: () => byTag(s.el, "h2").find((h) => h.id === "cleanup-head"),
    click: (b) => b.fire("click", {}),
    type: (v) => {
      t.days.value = v;
      t.days.fire("input", {});
    },
    pick: (v) => t.click(t.btn(v)),
    posted: () => calls.post.filter(([p]) => p === "keep-days"),
    reads: () => calls.get.filter(([p]) => p === "keep-days").length,
  };
  return t;
}
// built and read, as when the Settings page is shown
async function shown(over) {
  const t = build(over);
  await t.s.readKeep();
  return t;
}
const pressed = (t) => ["Forever", "For a time"].filter((v) => t.btn(v).attrs["aria-pressed"] === "true");

test("the two rows are in one grid, in the order of the columns", () => {
  const t = build();
  const grid = withClass(t.s.el, "set-keep")[0];
  assert.deepEqual(grid.children.map((e) => e.textContent || e.tagName), ["Keep data", "div", "input", "days", "Save", "div", "Delete now, older than", "input", "days", "Preview", "div"]);
  const labels = byTag(grid, "label").map((l) => [l.textContent, l.htmlFor]);
  assert.deepEqual(labels, [["Keep data", "sp-keep"], ["Delete now, older than", "sp-days"]]);
  assert.match(textOf(t.s.el), /Choose how long data stays\. You see what would go before anything is deleted\./);
  assert.doesNotMatch(textOf(t.s.el), /keep_days/);
  assert.equal(withClass(t.s.el, "set-status")[0].parentNode, grid);
});

test("while the setting loads, the row is there, off, and shows no number", async () => {
  let answer;
  const t = build({ getKeep: () => new Promise((r) => (answer = r)) });
  const read = t.s.readKeep();
  assert.equal(t.days.value, "");
  assert.deepEqual(pressed(t), []);
  assert.deepEqual([t.btn("Forever").disabled, t.btn("For a time").disabled, t.days.disabled, t.btn("Save").disabled], [true, true, true, true]);
  assert.equal(t.schedule(), "");
  answer(keep());
  await read;
  assert.equal(t.days.value, "30");
  assert.deepEqual(pressed(t), ["For a time"]);
  assert.deepEqual([t.btn("Forever").disabled, t.days.disabled, t.btn("Save").disabled], [false, false, true], "Save is off until something differs");
  assert.equal(t.schedule(), "Older sessions are deleted once a day. Next cleanup: tomorrow, 09:14.");
});

test("the next cleanup is said as today, tomorrow or a date", () => {
  const now = new Date(2026, 11, 31, 10, 0);
  assert.equal(dayWhen(new Date(2026, 11, 31, 23, 5), now), "today, 23:05");
  assert.equal(dayWhen(new Date(2027, 0, 1, 9, 14), now), "tomorrow, 09:14");
  assert.equal(dayWhen(new Date(2027, 0, 3, 9, 14), now), "3 Jan 2027");
  assert.equal(dayWhen(new Date(2026, 11, 20, 9, 14), now), "20 Dec 09:14");
  assert.equal(c.scheduleText({ days: 0, next_cleanup: null }, now), "Nothing is deleted by itself.");
  assert.equal(c.scheduleText({ days: 30, next_cleanup: null }, now), "Older sessions are deleted once a day.");
});

test("Forever disables the number, which keeps its value, and Save follows what differs", async () => {
  const t = await shown();
  t.pick("Forever");
  assert.deepEqual([t.days.disabled, t.days.value, t.btn("Save").disabled], [true, "30", false]);
  assert.equal(t.schedule(), "Older sessions are deleted once a day. Next cleanup: tomorrow, 09:14.", "the line is about what is saved");
  t.pick("For a time");
  assert.deepEqual([t.days.disabled, t.days.value, t.btn("Save").disabled], [false, "30", true]);
  t.type("7");
  assert.equal(t.btn("Save").disabled, false);
  t.type("30");
  assert.equal(t.btn("Save").disabled, true);
});

test("saved as forever, the box holds 30, off, and For a time can be saved at once", async () => {
  const t = await shown({ keep: { days: 0, source: "not_set", next_cleanup: null } });
  assert.deepEqual([pressed(t), t.days.value, t.days.disabled, t.btn("Save").disabled], [["Forever"], "30", true, true]);
  assert.equal(t.schedule(), "Nothing is deleted by itself.");
  t.pick("For a time");
  assert.equal(t.btn("Save").disabled, false);
});

test("an invalid number turns Save off and is said in plain words; Enter says it as Preview does", async () => {
  const t = await shown();
  for (const bad of ["0", "36501", "1.5", ""]) {
    t.type(bad);
    assert.equal(t.btn("Save").disabled, true, JSON.stringify(bad));
    assert.equal(t.schedule(), "Enter a whole number of days, 1 to 36,500.");
    assert.equal(t.days.attrs["aria-invalid"], "true");
  }
  t.days.focus();
  t.days.fire("keydown", { key: "Enter", preventDefault() {} });
  assert.match(textOf(t.s.dialog), /Check the number of days/);
  assert.deepEqual(t.buttons(), ["Close"]);
  t.click(t.step("Close"));
  assert.equal(globalThis.document.activeElement, t.days);
  assert.equal(t.calls.get.filter(([p]) => p === "keep-days/preview").length, 0);
  t.type("36500");
  assert.equal(t.days.attrs["aria-invalid"], undefined);
  assert.equal(t.btn("Save").disabled, false);
});

test("Save that would delete opens the dialog with what would go; Cancel saves nothing", async () => {
  const t = await shown();
  t.type("7");
  t.click(t.btn("Save"));
  await delay();
  assert.deepEqual(t.calls.get.at(-1), ["keep-days/preview", { days: "7", rev: "r1" }]);
  assert.equal(t.s.dialogOpen(), true);
  assert.match(textOf(t.s.dialog), /Keep data for 7 days\?.*3 sessions and 12 calls would go, about 3\.0 MB back to the disk\..*This cannot be undone\./s);
  assert.deepEqual(t.buttons(), ["Cancel", "Save and delete"]);
  assert.equal(globalThis.document.activeElement, t.step("Cancel"));
  t.click(t.step("Cancel"));
  assert.equal(t.s.dialogOpen(), false);
  assert.equal(t.posted().length, 0);
  assert.equal(t.days.value, "7", "what was typed stays");
  assert.equal(globalThis.document.activeElement, t.btn("Save"));
  assert.equal(t.result().textContent, "");
});

test("Save and delete posts the preview's cutoff and token, once, and the page follows the run", async () => {
  const t = await shown();
  t.type("7");
  t.click(t.btn("Save"));
  t.click(t.btn("Save"));
  await delay();
  assert.equal(t.calls.get.filter(([p]) => p === "keep-days/preview").length, 1, "a double click asks once");
  t.click(t.step("Save and delete"));
  t.click(t.step("Save and delete"));
  await delay();
  assert.deepEqual(t.posted(), [["keep-days", { days: "7", cutoff: "1700000000123456789", token: "tok", delete: true }]]);
  assert.equal(t.s.dialogOpen(), false);
  assert.equal(t.result().textContent, "Saved");
  assert.match(withClass(t.s.el, "set-msg")[0].textContent, /^A cleanup is running/);
  assert.deepEqual([t.btn("Save").disabled, t.btn("Preview").disabled], [true, true]);
  assert.equal(globalThis.document.activeElement, t.heading());
  t.pick("Forever");
  assert.equal(t.btn("Save").disabled, true, "Save waits while a cleanup runs");
  t.s.stop();
});

test("a number that deletes nothing, and Forever, are saved at once", async () => {
  for (const [choose, body] of [
    [(t) => t.type("90"), { days: "90", cutoff: "1700000000123456789", token: "tok", delete: false }],
    [(t) => t.pick("Forever"), { days: "forever", cutoff: "0", token: "tok", delete: false }],
  ]) {
    const t = await shown({ preview: (p) => ({ ...p, ...NOTHING }) });
    choose(t);
    t.btn("Save").focus();
    t.click(t.btn("Save"));
    await delay();
    assert.equal(t.s.dialogOpen(), false);
    assert.deepEqual(t.posted(), [["keep-days", body]]);
    assert.equal(t.result().textContent, "Saved");
    assert.equal(t.btn("Save").disabled, true);
    assert.equal(globalThis.document.activeElement, t.heading(), "Save is off and cannot hold the focus");
    assert.equal(t.schedule().startsWith(body.days === "forever" ? "Nothing is deleted" : "Older sessions"), true);
  }
});

test("a slow Save waits as Preview does, keeps the focus and does nothing twice", async () => {
  let answer;
  const t = await shown({
    busyMs: 5,
    preview: (p) => new Promise((r) => (answer = () => r({ ...p, ...NOTHING }))),
    post: (_b, state) => new Promise((r) => (answer = () => r({ keep: (state.keep = keep({ days: 90 })), cleanup: null }))),
  });
  t.type("90");
  const save = t.btn("Save");
  save.focus();
  for (const part of ["Looking…", ""]) {
    t.click(save);
    t.click(save);
    await later();
    assert.deepEqual([save.attrs["aria-busy"], save.attrs["aria-disabled"], Boolean(save.disabled)], ["true", "true", false]);
    assert.equal(globalThis.document.activeElement, save);
    if (part) assert.equal(t.result().textContent, part);
    t.click(t.btn("Preview"));
    answer();
    await delay();
    if (part) continue;
    break;
  }
  assert.equal(t.calls.get.filter(([p]) => p === "keep-days/preview").length, 1);
  assert.equal(t.calls.get.filter(([p]) => p === "prune/preview").length, 0);
  assert.equal(t.posted().length, 1);
  assert.equal(save.attrs["aria-busy"], undefined);
  assert.equal(t.result().textContent, "Saved");
});

test("leaving the page drops an open offer, and a preview that lands after it saves nothing", async () => {
  const t = await shown();
  t.type("7");
  t.click(t.btn("Save"));
  await delay();
  t.s.reset();
  assert.equal(t.s.dialogOpen(), false);
  t.click(t.step("Save and delete"));
  await delay();
  assert.equal(t.posted().length, 0);
  for (const over of [{}, NOTHING]) {
    let answer;
    const u = await shown({ preview: (p) => new Promise((r) => (answer = () => r({ ...p, ...over }))) });
    u.type("7");
    u.click(u.btn("Save"));
    u.s.reset();
    answer();
    await delay();
    assert.equal(u.s.dialogOpen(), false);
    assert.equal(u.posted().length, 0);
  }
});

test("a row changed while the preview is on its way saves nothing", async () => {
  let answer;
  const t = await shown({ preview: (p) => new Promise((r) => (answer = () => r({ ...p, ...NOTHING }))) });
  t.type("90");
  t.click(t.btn("Save"));
  t.type("7");
  answer();
  await delay();
  assert.equal(t.posted().length, 0);
});

const CODES = [
  [403, "bad_token", /preview has expired or was already used/],
  [409, "confirmation_required", /deletes data now/],
  [409, "prune_running", /cleanup is already running/],
  [409, "config_changed", /config file changed in the meantime, so the setting was read again/],
  [409, "config_busy", /writing the config file/],
  [409, "environment_set", /GATEWAY_CAPTURE_KEEP_DAYS is set/],
  [409, "no_config_file", /without a config file/],
  [409, "config_not_editable", /cannot be changed safely/],
  [500, "save_failed", /Saving failed: no space left on device\./],
];

for (const [status, code, words] of CODES) {
  const message = code === "save_failed" ? "no space left on device; nothing was saved and nothing was deleted" : code;
  test(`${code} from the save is said in plain words, at once and in the dialog`, async () => {
    for (const deletes of [false, true]) {
      const t = await shown({ preview: (p) => ({ ...p, deletes }), post: () => { throw refused(status, code, message); } });
      t.type("7");
      t.click(t.btn("Save"));
      await delay();
      if (deletes) {
        t.click(t.step("Save and delete"));
        await delay();
        assert.equal(t.s.dialogOpen(), true, "the dialog stays, so the message is read");
        assert.equal(t.step("Save and delete").disabled, true);
        assert.deepEqual(t.buttons(), ["Close", "Save and delete"]);
      }
      await delay();
      const said = deletes ? withClass(t.s.dialog, "cleanup-err")[0].textContent : t.result().textContent;
      assert.match(said, words);
      assert.match(said, /Nothing was saved or deleted\.$/);
      assert.doesNotMatch(said, new RegExp(code), "no code on the page");
      assert.equal(t.posted().length, 1);
      assert.equal(t.reads(), 2, "the setting is read again");
      assert.equal(t.days.value, "7", "and, unchanged, leaves what was typed");
    }
  });

  test(`${code} from the preview saves nothing and says so`, async () => {
    const t = await shown({ preview: () => { throw refused(status, code, message); } });
    t.type("7");
    t.click(t.btn("Save"));
    await delay();
    assert.match(t.result().textContent, words);
    assert.match(t.result().textContent, /Nothing was saved or deleted\.$/);
    assert.equal(t.posted().length, 0);
    assert.equal(t.s.dialogOpen(), false);
    assert.equal(t.reads(), 2);
  });
}

test("a lost answer to the save is not said to have saved nothing", async () => {
  assert.match(c.keepErrorText(new Error("gone"), true), /not known whether the number was saved/);
  assert.match(c.keepErrorText(new Error("gone"), false), /Nothing was saved or deleted/);
});

test("on config_changed the new number is shown", async () => {
  const t = await shown({ post: (_b, state) => { state.keep = keep({ days: 90, rev: "r9" }); throw refused(409, "config_changed"); }, preview: (p) => ({ ...p, ...NOTHING }) });
  t.type("7");
  t.click(t.btn("Save"));
  await delay();
  await delay();
  assert.deepEqual([t.days.value, t.btn("Save").disabled], ["90", true]);
  assert.match(t.result().textContent, /changed in the meantime/);
});

test("reading again keeps an unsaved edit of an unchanged setting, and follows a changed one", async () => {
  const t = await shown();
  t.type("7");
  t.state.keep = keep({ rev: "r2" });
  await t.s.readKeep();
  assert.equal(t.days.value, "7");
  t.pick("Forever");
  await t.s.readKeep();
  assert.deepEqual(pressed(t), ["Forever"]);
  t.state.keep = keep({ days: 90, rev: "r3" });
  await t.s.readKeep();
  assert.deepEqual([pressed(t), t.days.value], [["For a time"], "90"]);
  t.state.keep = keep({ days: 0, rev: "r4", next_cleanup: null });
  await t.s.readKeep();
  assert.deepEqual([pressed(t), t.days.value], [["Forever"], "90"]);
});

test("the Settings page reads the setting each time it is shown", async () => {
  const t = build();
  const root = new StubElement("html");
  const storage = { getItem: () => null, setItem() {} };
  createSettingsPage({ storage, root, storageArea: t.s });
  await delay();
  createSettingsPage({ storage, root, storageArea: t.s });
  await delay();
  assert.equal(t.reads(), 2);
});

test("a setting that cannot be read leaves the row off and can be tried again", async () => {
  let fail = true;
  const t = await shown({ getKeep: (state) => { if (fail) throw new Error("no answer"); return state.keep; } });
  assert.match(textOf(t.s.el), /Could not read how long data is kept\./);
  assert.deepEqual([t.days.value, t.days.disabled, t.btn("Save").disabled], ["", true, true]);
  fail = false;
  t.click(t.btn("Try again"));
  await delay();
  assert.equal(t.days.value, "30");
  assert.equal(t.btn("Try again"), undefined);
});

test("a row that cannot be changed shows its number, is off and says why", async () => {
  const off = async (over) => {
    const t = await shown({ keep: { editable: false, ...over } });
    assert.deepEqual([t.btn("Forever").disabled, t.btn("For a time").disabled, t.days.disabled, t.btn("Save").disabled], [true, true, true, true]);
    assert.equal(t.why().hidden, false);
    assert.equal(t.btn("Preview").disabled, false, "Delete now still works");
    return [t, textOf(t.why()).replace(/\s+/g, " ").replace(/ \./g, ".").trim()];
  };
  const [env, envText] = await off({ days: 14, source: "environment", code: "environment_set", reason: "GATEWAY_CAPTURE_KEEP_DAYS is set for the gateway." });
  assert.deepEqual([env.days.value, envText], ["14", "GATEWAY_CAPTURE_KEEP_DAYS is set for the gateway."]);
  for (const code of ["no_config_file", "config_not_editable"]) {
    const [t, text] = await off({ code, reason: "The reason." });
    assert.equal(text, "The reason. To set it, add keep_days: 30 under capture: in /tmp/x/config.yaml.");
    assert.deepEqual(byTag(t.why(), "code").map((e) => e.textContent), ["keep_days: 30", "capture:", "/tmp/x/config.yaml"]);
  }
  const [, bad] = await off({ code: "config_not_editable", reason: "The config file cannot be changed safely: it is not valid: x.", problem: "the config file is not valid: x" });
  assert.equal(bad, "The config file is not valid: x. 30 days stays in use. To set it, add keep_days: 30 under capture: in /tmp/x/config.yaml.");
});

test("a problem with the file is said with the number that stays in use", async () => {
  const t = await shown({ keep: { problem: "the config file is empty" } });
  assert.equal(textOf(t.why()).trim(), "The config file is empty. 30 days stays in use.");
  const u = await shown({ keep: { days: 0, next_cleanup: null, problem: "the config file is empty" } });
  assert.match(textOf(u.why()), /Data is still kept forever\./);
  const ok = await shown();
  assert.equal(ok.why().hidden, true);
});

test("aria-live is on the results alone", async () => {
  const t = await shown();
  assert.equal(t.result().attrs["aria-live"], "polite");
  assert.equal(withClass(t.s.el, "set-note")[0].attrs["aria-live"], undefined);
  assert.equal(t.why().attrs["aria-live"], undefined);
  assert.equal(t.days.attrs["aria-describedby"], "sp-keep-note");
});

test("Theme, Style and Keep data are switches of equal halves, and the first two share a column", async () => {
  const t = build();
  const page = createSettingsPage({ storage: { getItem: () => null, setItem() {} }, root: new StubElement("html"), storageArea: t.s });
  const switches = withClass(page.el, "seg-group");
  assert.deepEqual(switches.map((e) => [e.attrs["aria-label"], e.classes.has("eq") || /\beq\b/.test(e.className)]), [["Theme", true], ["Style", true], ["Keep data", true]]);
  for (const seg of switches.flatMap((e) => e.children)) assert.equal(seg.dataset.t, seg.textContent, "the bold label's room is kept");
  const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8");
  assert.match(css, /\.seg-group\.eq \{ display: inline-grid; grid-auto-flow: column; grid-auto-columns: 1fr; \}/);
  assert.match(css, /\.set-look \{[^}]*grid-template-columns: 4\.5rem max-content minmax\(0, 1fr\);[^}]*column-gap: var\(--s4\);/);
  assert.match(css, /\.set-keep \{[^}]*grid-template-columns: calc\(4\.5rem \+ var\(--s2\)\)[^}]*column-gap: var\(--s2\);/, "4.5rem and --s4 as in Look, as --s2 is half of --s4");
});
