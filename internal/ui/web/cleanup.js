import { button, bytes, dayWhen, el, exact, num, plural, when } from "./fmt.js";
import { dialogFrame, failedBox, openModal, segment, table, whenSlow } from "./parts.js";

// Storage and cleanup by age (spec 061, ADR 0028): the disk usage, "Delete data older than N
// days" and its preview, the Storage and Clean up sections of the Settings page. Preview opens a
// dialog with what would go. The server counts and deletes; this page shows the preview's
// numbers, asks, then posts the preview's cutoff and one-time token back. The server answers 202
// at once and runs the cleanup in the background; the page follows GET /api/prune/status, which
// also reports a run capture.keep_days started, and shows it on every page and after a reload.
// While one runs, a small ring takes the live dot's place in the header and the bar says how far
// it is. The pure parts are exported for tests.
//
// Clean up also shows and sets how long data is kept (spec 075): GET /api/keep-days, then Save
// asks for a preview and posts its token back, after the same dialog when something would go.

export const DEFAULT_DAYS = 30;
export const MAX_DAYS = 36500;

// storageRows are what the disk usage in /api/storage's answer is made of, in plain words; the
// three add up to its total. The write-ahead log is part of the database, and the free space
// inside the database has a row of its own.
export function storageRows(u) {
  return [
    {
      label: "Sessions, calls and events (database)",
      value: bytes(u.database + u.wal - u.free),
      title: `The database file and its write-ahead log (${bytes(u.wal)}), without the free space below.`,
    },
    { label: `Larger content, kept as files (${num(u.blob_files)})`, value: bytes(u.blobs), title: "" },
    { label: "Free space the database can reuse", value: bytes(u.free), title: "" },
  ];
}

// parseDays is the number typed into the box as a whole number from 1 to MAX_DAYS, or 0.
export function parseDays(text) {
  const s = String(text).trim();
  if (!/^[0-9]{1,5}$/.test(s)) return 0;
  const n = Number(s);
  return n >= 1 && n <= MAX_DAYS ? n : 0;
}

// nothingToDelete is true when a preview finds no row and no earlier cleanup stopped before
// its end. Content normal use queued (p.pending) is not offered: the next cleanup checks it.
export function nothingToDelete(p) {
  return !(p.sessions || p.calls || p.hook_events || p.effects || p.interrupted);
}

const INTERRUPTED = "An earlier cleanup stopped before its end";

// unindexedText says the space estimate leaves out calls stored before the upgrade that
// the gateway has not indexed yet; "" when there are none.
export function unindexedText(n) {
  if (!n) return "";
  return ` The space estimate leaves out ${plural(n, "call")} stored before the upgrade and not indexed yet.`;
}

// previewText says what a cleanup at the preview's cutoff would delete. act is what the button
// that does it is called.
export function previewText(p, act = "Delete") {
  const none = `Nothing is older than ${plural(p.days, "day")}.`;
  if (nothingToDelete(p)) return none;
  if (!(p.sessions || p.calls || p.hook_events || p.effects)) return `${none} ${INTERRUPTED}; ${act} finishes it.`;
  const what = `${plural(p.sessions, "session")} and ${plural(p.calls, "call")} would go`;
  const back = `about ${bytes(p.blob_bytes)} back to the disk`;
  const inline = p.inline_bytes > 0 ? `, and about ${bytes(p.inline_bytes)} freed inside the database for reuse` : "";
  const fin = p.interrupted ? ` ${INTERRUPTED}; this one finishes it too.` : "";
  return `${what}, ${back}${inline}.${unindexedText(p.unindexed)}${fin}`;
}

// cutoffText is the cutoff as a local date and time, for the confirm dialog; exact() is its hover.
export const cutoffText = (p) => (exact(p.cutoff_time) ? when(p.cutoff_time) : String(p.cutoff_time || ""));

// POLL_MS is how often the page reads the status while a cleanup runs, and IDLE_POLL_MS how
// often otherwise, so the header shows a run the schedule or another tab started.
export const POLL_MS = 1000;
export const IDLE_POLL_MS = 5000;
// USAGE_MS is how often the open Settings page reads the sizes while older calls are being made
// smaller, and USAGE_IDLE_MS how often otherwise, so the progress also shows when it starts.
const USAGE_MS = 5000;
const USAGE_IDLE_MS = 30000;

// usedWords stands beside the total. c is /api/storage's "convert", there only while older calls
// are being made smaller.
export function usedWords(c) {
  if (!c) return "used on disk";
  return `used on disk · making older calls smaller, ${num(c.done)} of ${num(c.total)}`;
}

const PHASES = {
  prepare: "getting ready",
  hide: "hiding the old sessions",
  delete: "deleting sessions",
  loose: "deleting old calls with no session",
  free: "freeing space",
};

// whoText names who started a run.
const whoText = (st) => (st.source === "schedule" ? "The scheduled cleanup (capture.keep_days)" : "A cleanup");

// progressText says where a running cleanup is: its phase, and from the delete phase on how
// many of its sessions are gone.
export function progressText(st) {
  const phase = PHASES[st.phase] || "running";
  const n = st.sessions_total || 0;
  let where = phase;
  if (st.phase === "hide" && n) where = `${phase} (${num(n)})`;
  else if (n && st.phase !== "prepare" && st.phase !== "hide") where = `${phase}, ${num(st.sessions_done || 0)} of ${plural(n, "session")} done`;
  const since = st.started_at ? when(st.started_at) : "";
  return `${whoText(st)} is running${since ? ` since ${since}` : ""}: ${where}…`;
}

// statusText is the Storage area's line for /api/prune/status: a running cleanup's progress,
// the last one's result or failure, or "" when there is none to show. A scheduled run that
// deleted nothing is not worth a line.
export function statusText(st) {
  if (!st || !st.state) return "";
  if (st.state === "running") return progressText(st);
  if (st.state === "failed") return errorText({ status: 500, code: st.error && st.error.code, message: st.error && st.error.message });
  if (st.state === "done" && st.result) {
    const r = st.result;
    if (st.source === "schedule") {
      if (!(r.sessions || r.calls || r.hook_events || r.effects)) return "";
      return `${whoText(st)}: ${resultText(r)}`;
    }
    return resultText(r);
  }
  return "";
}

// progressShare is how far a running cleanup is, from 0 to 1, or null while no count says so
// (getting ready, hiding): the header's ring then turns without a share.
export function progressShare(st) {
  const n = (st && st.sessions_total) || 0;
  if (!n || st.phase === "prepare" || st.phase === "hide") return null;
  return Math.min(1, Math.max(0, (st.sessions_done || 0) / n));
}

// resultText says what a finished cleanup deleted and what space it gave back.
export function resultText(r) {
  const parts = [plural(r.sessions, "session"), plural(r.calls, "call")];
  if (r.hook_events) parts.push(plural(r.hook_events, "hook event"));
  if (r.effects) parts.push(plural(r.effects, "effect"));
  const head = `Deleted ${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`;
  return `${head}. ${bytes(r.blob_bytes)} given back to the disk, ${bytes(r.free_bytes)} free inside the database for reuse.`;
}

// shortProgress is the same for the top bar: "Cleaning up 3 of 33", or without the count while
// it is not known.
export function shortProgress(st) {
  const n = st.sessions_total || 0;
  return n && st.phase !== "prepare" && st.phase !== "hide" ? `Cleaning up ${num(st.sessions_done || 0)} of ${num(n)}` : "Cleaning up";
}

// errorText is the page's words for a refused or failed cleanup request.
export function errorText(err) {
  const status = err && err.status;
  const code = err && err.code;
  if (status === 403 && code === "bad_token") return "The preview has expired or was already used. Preview again.";
  if (status === 409 && code === "older_writer") return "An older gateway is still writing to this store. Restart the gateway with this version, then try again.";
  if (status === 409) return "A cleanup is already running.";
  if (status === 403) return "The gateway refused the request.";
  if (code === "older_writer") return "An older gateway is still writing to this store. Restart the gateway with this version, then try again.";
  if (code === "prune_failed") return "The cleanup stopped before it finished. No session is half deleted; run it again.";
  return (err && err.message) || "The cleanup failed.";
}

// scheduleText says what is deleted by itself, from /api/keep-days' answer.
export function scheduleText(k, now = new Date()) {
  if (!k.days) return "Nothing is deleted by itself.";
  const head = "Older sessions are deleted once a day.";
  return k.next_cleanup ? `${head} Next cleanup: ${dayWhen(k.next_cleanup, now)}.` : head;
}

const sentence = (s) => `${s.charAt(0).toUpperCase()}${s.slice(1)}${/[.!?]$/.test(s) ? "" : "."}`;

// keepWhy says why the number is not the file's, or cannot be changed from the page: its words
// and, when a person has to write the line by hand, the line and where. null when all is well.
export function keepWhy(k) {
  const words = [];
  if (k.problem) words.push(sentence(k.problem), k.days ? `${plural(k.days, "day")} stays in use.` : "Data is still kept forever.");
  const byHand = !k.editable && (k.code === "no_config_file" || k.code === "config_not_editable");
  // a problem with the file has said already why it cannot be changed
  if (!k.editable && !(k.problem && k.code === "config_not_editable") && k.reason) words.push(k.reason);
  if (!words.length && !byHand) return null;
  return { text: words.join(" "), byHand: byHand ? { line: k.line, under: k.under, file: k.file || "the config file" } : null };
}

const NONE_SAVED = " Nothing was saved or deleted.";

// keepErrorText is the page's words for a preview or a save that failed. posted says the save
// itself was asked: only then can a lost answer leave it unknown what happened.
export function keepErrorText(err, posted) {
  const code = err && err.code;
  const words = {
    bad_token: "The preview has expired or was already used. Save again.",
    confirmation_required: "This number deletes data now. Save again to see what would go.",
    prune_running: "A cleanup is already running. Save again when it has ended.",
    config_changed: "The config file changed in the meantime, so the setting was read again.",
    config_busy: "Something else is writing the config file. Save again in a moment.",
    environment_set: "GATEWAY_CAPTURE_KEEP_DAYS is set, and it wins over the config file.",
    no_config_file: "The gateway runs without a config file.",
    config_not_editable: "The config file cannot be changed safely.",
  }[code];
  if (words) return words + NONE_SAVED;
  if (!err || !err.status) {
    return posted ? "The gateway did not answer, so it is not known whether the number was saved. Open Settings again to check." : `The gateway did not answer.${NONE_SAVED}`;
  }
  if (code === "save_failed") return `Saving failed: ${String(err.message).replace(/; nothing was saved and nothing was deleted$/, "")}.${NONE_SAVED}`;
  if (err.status === 403) return `The gateway refused the request.${NONE_SAVED}`;
  return `${sentence(err.message || "Saving failed")}${NONE_SAVED}`;
}

// section is one of the page's parts: its name and what it is for at the left, what it holds at
// the right.
function section(id, title, about, body) {
  const s = el("section", "set");
  s.setAttribute("aria-labelledby", id);
  const head = el("div", "set-head");
  const h2 = el("h2", "", title);
  h2.id = id;
  h2.tabIndex = -1;
  head.append(h2, el("p", "muted", about));
  body.className = "set-body";
  s.append(head, body);
  return { el: s, h2 };
}

// createStorage builds the Storage and Clean up sections once for the page's lifetime: el goes
// into the Settings page, dialog and indicator into the header, so they outlive the page. deps:
// getJSON(path, params), postJSON(path, body), reload() (the page is read again after a
// cleanup), showStandIn(on, words) (the indicator takes the live dot's place, or gives it back),
// pollMs and idlePollMs (tests; idlePollMs 0 reads the status only while a run goes on),
// usageMs and usageIdleMs (tests; how often the sizes are read while the page is open).
export function createStorage(deps) {
  const pollMs = deps.pollMs ?? POLL_MS;
  const idlePollMs = deps.idlePollMs ?? 0;
  const usageMs = deps.usageMs ?? USAGE_MS;
  const usageIdleMs = deps.usageIdleMs ?? USAGE_IDLE_MS;
  const root = el("div", "set-storage");

  // Storage: the total and what it is made of. The places are there before the numbers are.
  const usage = el("div");
  const totalLine = el("p", "set-total");
  const total = el("b", "", "");
  // the words come with the number, so its width moves nothing
  const used = el("span", "muted", "used on disk");
  used.hidden = true;
  totalLine.append(total, used);
  const parts = table({ label: "What the disk space holds", cls: "set-usage", columns: [{ text: "What", sr: true }, { text: "Size", sr: true, cls: "r" }] });
  const sizeRows = [0, 1, 2].map(() => {
    const tr = el("tr");
    const name = el("th");
    name.scope = "row";
    const size = el("td", "r");
    tr.append(name, size);
    parts.body.append(tr);
    return { tr, name, size };
  });
  const bar = () => {
    const b = el("span", "skel num");
    b.setAttribute("aria-hidden", "true");
    return b;
  };
  total.append(bar());
  for (const [i, name] of ["Sessions, calls and events (database)", "Larger content, kept as files", "Free space the database can reuse"].entries()) {
    sizeRows[i].name.textContent = name;
    sizeRows[i].size.append(bar());
  }
  parts.head.className = "sr-only";
  usage.append(totalLine, parts.el);
  let known = false; // sizes are on screen

  const storageSection = section("storage-title", "Storage", "Everything is kept on this computer. It grows with every session.", usage);

  // Clean up: two rows in one grid. How long data is kept, with what is deleted by itself under
  // it; then "delete now" with its Preview, and the line that says what a run is doing.
  const clean = el("div");
  const daysBox = (id, value) => {
    const i = el("input", "field");
    i.type = "number";
    i.min = "1";
    i.max = String(MAX_DAYS);
    i.step = "1";
    i.value = value;
    i.id = id;
    return i;
  };
  const rowLabel = (cls, text, id) => {
    const l = el("label", cls, text);
    l.htmlFor = id;
    return l;
  };
  // empty and off until the setting is read, so no number passes for the saved one
  const keepSwitch = segment({
    label: "Keep data",
    options: [{ value: "forever", text: "Forever" }, { value: "time", text: "For a time" }],
    value: "",
    equal: true,
    onPick: () => edited(),
  });
  const keepInput = daysBox("sp-keep", "");
  keepInput.setAttribute("aria-describedby", "sp-keep-note");
  const saveBtn = button("btn set-save", "Save", () => save());
  const keepNote = el("div", "set-note muted");
  keepNote.id = "sp-keep-note";
  const schedule = el("p", "set-schedule");
  const why = el("p", "set-why");
  why.hidden = true;
  const result = el("p", "set-result");
  result.setAttribute("aria-live", "polite");
  keepNote.append(schedule, why, result);
  const input = daysBox("sp-days", String(DEFAULT_DAYS));
  input.className = "field set-days";
  const previewBtn = button("btn set-preview", "Preview", () => preview());
  const out = el("div", "set-status");
  out.setAttribute("aria-live", "polite");
  const msg = el("span", "set-msg", "");
  out.append(msg);
  clean.append(
    rowLabel("set-keep-label", "Keep data", "sp-keep"), keepSwitch.el, keepInput, el("span", "", "days"), saveBtn,
    keepNote,
    rowLabel("set-now-label", "Delete now, older than", "sp-days"), input, el("span", "set-now-days", "days"), previewBtn,
    out,
  );
  const cleanSection = section("cleanup-head", "Clean up", "Choose how long data stays. You see what would go before anything is deleted.", clean);
  clean.className = "set-body set-keep";
  const heading = cleanSection.h2; // the focus lands here when Preview cannot take it
  root.append(storageSection.el, cleanSection.el);

  // the header's indicator: it shares the live dot's slot (spec 061) and takes the dot's place
  // while a run goes on, so it moves nothing when a run starts or ends; while none runs it is
  // invisible and out of the Tab order, and the dot is back. It is a plain status, not a
  // control: hovering shows the progress, a click does nothing, and keyboard focus skips it;
  // screen readers hear the progress through its live text.
  let standIn = false;
  let standInWords = "";
  const indicator = el("span", "cleanup-ind off");
  indicator.setAttribute("role", "status");
  indicator.setAttribute("aria-live", "polite");
  const ring = el("span", "cleanup-ring");
  ring.setAttribute("aria-hidden", "true");
  const said = el("span", "sr-only", "");
  indicator.append(ring, said);
  const setIndicator = (st) => {
    const on = !!st && st.state === "running";
    indicator.className = on ? "cleanup-ind" : "cleanup-ind off";
    // only a change is told, so the first (idle) call, made while the header is not built
    // yet, tells nothing
    const short = on ? shortProgress(st) : "";
    if (on !== standIn || short !== standInWords) {
      standIn = on;
      standInWords = short;
      if (deps.showStandIn) deps.showStandIn(on, short);
    }
    if (!on) {
      indicator.setAttribute("aria-hidden", "true");
      said.textContent = "";
      indicator.title = "";
      return;
    }
    const share = progressShare(st);
    indicator.removeAttribute("aria-hidden");
    const words = progressText(st);
    if (said.textContent !== words) said.textContent = words;
    indicator.title = words;
    if (share === null) indicator.className = "cleanup-ind busy";
    else ring.style.setProperty("--p", String(share));
  };
  setIndicator(null);

  // The confirm dialog: every answer of Preview opens it, with what would go, Cancel and Delete,
  // or with why there is nothing to delete and Close. Cancel has the focus, so Enter deletes
  // nothing. Its content is set before it shows, so nothing in it moves; a failed Delete puts
  // its error where "what stays" was, in a slot of the same height, and its Delete stays in
  // place, disabled. While Delete's request is on its way no way out closes it.
  const note = el("span", "muted-note grow", "");
  note.setAttribute("role", "status");
  const cancel = button("btn", "Cancel", () => dismiss());
  const confirm = button("btn danger", "Delete", () => send());
  const frame = dialogFrame({
    id: "cleanup-title",
    narrow: true,
    cls: "cleanup-dialog",
    close: () => dismiss(),
    canClose: () => !sending,
    foot: [note, cancel, confirm],
  });
  const dialog = frame.el;
  dialog.setAttribute("aria-describedby", "cleanup-msg");
  const dMsg = el("p", "");
  dMsg.id = "cleanup-msg";
  const dCut = el("p", "");
  const slot = el("div", "cleanup-slot");
  const dStays = el("p", "muted", "Newer sessions stay. A session goes whole or not at all, by its last activity.");
  const dErr = el("p", "cleanup-err");
  dErr.setAttribute("role", "alert");
  slot.append(dStays, dErr);
  frame.body.append(dMsg, dCut, slot);

  let p = null; // the preview on offer
  let looking = ""; // a preview is on its way: "delete" or "save", the button that asked
  let sending = ""; // the POST is on its way, "delete" or "save"
  let keep = null; // /api/keep-days' last answer
  let keepReads = 0; // a read that another read or a save has overtaken is dropped
  let slow = false; // one of the two takes long enough to say so
  let waited = () => {}; // ends that wait
  let running = false; // a cleanup runs, from this page, another tab or the schedule
  let shown = false; // the dialog is open
  let opener = null; // what opened it, and takes the focus back
  let closings = 0; // counts the times the page was left: a preview that lands after one is dropped
  let timer = null;
  let timerMs = 0;
  let stopped = false;
  // seq counts the statuses the page has been given another way (the POST's answer): a status
  // read that started before one is stale when it lands, and is dropped
  let seq = 0;

  const say = (text, bad = false) => {
    msg.textContent = text;
    msg.className = bad ? "set-msg bad" : "set-msg";
  };
  const tell = (text, bad = false) => {
    result.textContent = text;
    result.className = bad ? "set-result bad" : "set-result";
  };
  const mark = (b, name, on) => (on ? b.setAttribute(name, "true") : b.removeAttribute(name));
  const forever = () => keepSwitch.value() === "forever";
  // choice is what the first row says: days, 0 for forever, null while the number is not one.
  const choice = () => (forever() ? 0 : parseDays(keepInput.value) || null);
  const changed = () => Boolean(keep) && choice() !== null && choice() !== keep.days;
  const invalid = () => Boolean(keep && keep.editable) && !forever() && !parseDays(keepInput.value);
  // drawNote writes what is under the first row: what is deleted by itself, or what is wrong
  // with the number in the box, and why the row is not the file's.
  function drawNote() {
    if (!keep) return;
    const bad = invalid();
    schedule.textContent = bad ? `Enter a whole number of days, 1 to ${num(MAX_DAYS)}.` : scheduleText(keep);
    schedule.className = bad ? "set-schedule bad" : "set-schedule";
    mark(keepInput, "aria-invalid", bad);
    const w = keepWhy(keep);
    why.hidden = !w;
    why.textContent = "";
    if (!w) return;
    if (w.text) why.append(w.byHand ? `${w.text} ` : w.text);
    if (w.byHand) why.append("To set it, add ", el("code", "", w.byHand.line), " under ", el("code", "", w.byHand.under), " in ", el("code", "", w.byHand.file), ".");
  }
  // sync shows what the buttons wait for. Preview waits while a preview is on its way, the POST is,
  // or a cleanup runs; Save also while nothing has changed. A button that waits for its own answer
  // keeps its label and the focus, so it is marked aria-disabled (a disabled button would drop the
  // focus), and turns a spinner; it shows that only once the answer is slow, and does nothing from
  // the click on.
  const sync = () => {
    const usable = Boolean(keep && keep.editable);
    for (const v of ["forever", "time"]) keepSwitch.option(v).disabled = !usable;
    keepInput.disabled = !usable || forever();
    const saving = looking === "save" || (sending === "save" && !shown);
    saveBtn.disabled = !saving && (!usable || running || !changed() || (sending !== "" && slow));
    mark(saveBtn, "aria-busy", saving && slow);
    mark(saveBtn, "aria-disabled", saving && slow);
    previewBtn.disabled = running || (sending !== "" && slow);
    mark(previewBtn, "aria-busy", looking === "delete" && slow);
    mark(previewBtn, "aria-disabled", looking === "delete" && slow);
    for (const b of [cancel, confirm, frame.x]) mark(b, "aria-disabled", sending !== "" && slow);
    mark(confirm, "aria-busy", sending !== "" && slow);
    note.textContent = sending && slow ? (sending === "save" ? "Saving…" : "Starting the cleanup…") : "";
  };
  // wait starts or ends a wait for an answer.
  const wait = (on) => {
    waited();
    slow = false;
    waited = on ? whenSlow(() => {
      slow = true;
      if (looking === "delete" && !running) say("Looking…");
      if (looking === "save" && !running) tell("Looking…");
      sync();
    }, deps.busyMs) : () => {};
    sync();
  };
  // edited is every change of the first row by a person: the last Save's answer is old then.
  function edited() {
    tell("");
    drawNote();
    sync();
  }

  // take puts an answer of /api/keep-days on screen. The switch and the box follow it when the
  // saved number is another one, or the row cannot be used; else what a person typed stays.
  function take(k) {
    const follow = !keep || keep.days !== k.days || !k.editable;
    keep = k;
    if (follow) {
      keepSwitch.set(k.days ? "time" : "forever");
      if (k.days) keepInput.value = String(k.days);
      else if (!parseDays(keepInput.value)) keepInput.value = String(DEFAULT_DAYS);
    }
    drawNote();
    sync();
  }

  // readKeep reads how long data is kept: each time the Settings page is shown, after a save
  // that failed and after a cleanup.
  async function readKeep() {
    const at = ++keepReads;
    let k;
    try {
      k = await deps.getJSON("keep-days");
    } catch {
      if (at !== keepReads || keep) return; // what is shown stays; a later read brings it up to date
      schedule.textContent = "Could not read how long data is kept. ";
      schedule.append(button("linkish", "Try again", () => {
        schedule.textContent = "";
        heading.focus();
        readKeep();
      }));
      return;
    }
    if (at === keepReads) take(k);
  }

  // The sizes are read again for as long as the Settings page is open: watching is set by the
  // page's refresh and cleared when the page is left (reset).
  let watching = false;
  let usageTimer = null;
  let converting = false;
  function watchUsage() {
    clearTimeout(usageTimer);
    usageTimer = null;
    if (!watching || stopped) return;
    usageTimer = setTimeout(readUsage, converting ? usageMs : usageIdleMs);
    if (usageTimer && typeof usageTimer.unref === "function") usageTimer.unref();
  }

  function refresh() {
    watching = true;
    return readUsage();
  }

  // readUsage reads the disk usage. The sizes on screen stay until the new ones are here.
  async function readUsage() {
    let u;
    try {
      u = await deps.getJSON("storage");
    } catch (e) {
      // sizes already shown stay: a later read brings them up to date
      if (!known) usage.replaceChildren(failedBox("the storage sizes", e, () => {
        usage.replaceChildren(totalLine, parts.el);
        refresh();
      }));
      else watchUsage();
      return;
    }
    known = true;
    total.textContent = bytes(u.total);
    used.textContent = usedWords(u.convert);
    used.hidden = false;
    converting = !!u.convert;
    for (const [i, r] of storageRows(u).entries()) {
      sizeRows[i].name.textContent = r.label;
      sizeRows[i].size.textContent = r.value;
      sizeRows[i].tr.title = r.title;
    }
    if (usage.children[0] !== totalLine) usage.replaceChildren(totalLine, parts.el);
    watchUsage();
  }

  // show puts a status on screen. A run that ended while this page watched it reloads the
  // list and the disk-usage line; one found ended on arrival is only shown.
  function show(st) {
    const was = running;
    running = !!st && st.state === "running";
    setIndicator(st);
    // the header reads a run's progress out, on every page; this section only its result
    out.setAttribute("aria-live", running ? "off" : "polite");
    sync();
    if (running) {
      // a preview made before the run no longer says what would go: an offer on screen
      // (a run another tab or the schedule started) turns into the reason it cannot go ahead
      if (p && shown && !sending) refuse(errorText({ status: 409 }));
      p = null;
      say(progressText(st));
      poll();
      return;
    }
    const text = statusText(st);
    if (text || was) say(text, !!st && st.state === "failed");
    if (was) {
      readUsage();
      readKeep(); // the next cleanup has another time
      if (deps.reload) deps.reload();
    }
    poll();
  }

  // poll reads the status again: every pollMs while a run goes on, every idlePollMs otherwise
  // (none when that is 0). A run that starts cuts a slower wait short.
  function poll() {
    const ms = running ? pollMs : idlePollMs;
    if (stopped || (!running && !(ms > 0))) return;
    if (timer !== null) {
      if (timerMs <= ms) return;
      clearTimeout(timer);
    }
    timerMs = ms;
    timer = setTimeout(async () => {
      timer = null;
      const at = seq;
      let st;
      try {
        st = await deps.getJSON("prune/status");
      } catch {
        poll(); // the gateway did not answer: try again
        return;
      }
      if (at !== seq) return poll();
      show(st);
    }, ms);
    // under node (the webtests) the timer is unref'd, as the health poll's, so a page that is
    // built but never closed does not keep the process alive; a browser timer is a number
    if (timer && typeof timer.unref === "function") timer.unref();
  }

  // status reads the run in hand, or the last one: when the page loads (a reload, a second
  // tab) and each time the Settings page is shown.
  async function status() {
    const at = seq;
    try {
      const st = await deps.getJSON("prune/status");
      if (at !== seq) return poll();
      show(st);
    } catch {
      // no status: the area works as before, and the next read tries again
      poll();
    }
  }

  input.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      preview();
    }
  });

  keepInput.addEventListener("input", () => edited());
  keepInput.addEventListener("keydown", (e) => {
    if (e.key !== "Enter") return;
    e.preventDefault();
    if (invalid()) wrongNumber();
    else save();
  });
  const wrongNumber = () => openStep("error", { title: "Check the number of days", text: `Enter a whole number of days, 1 to ${num(MAX_DAYS)}.` });

  // save asks what the chosen number would delete. When something would go, the dialog asks
  // first; else it is saved at once.
  async function save() {
    if (looking || sending || running || shown || !keep || !keep.editable || !changed()) return;
    const days = choice();
    p = null;
    tell("");
    looking = "save";
    wait(true);
    const at = closings;
    let got = null;
    let err = null;
    try {
      got = await deps.getJSON("keep-days/preview", { days: days ? String(days) : "forever", rev: keep.rev });
    } catch (e) {
      err = e;
    }
    looking = "";
    if (!running) say("");
    tell("");
    wait(false);
    // a run started, the page was left or the row was changed meanwhile: nothing is saved
    if (running || at !== closings || choice() !== days) return;
    if (err) {
      tell(keepErrorText(err, false), true);
      readKeep();
      return;
    }
    // only a plain "nothing goes" saves without asking
    if (got.deletes === false) return post(got, false);
    p = { ...got, save: true };
    openStep("offer", { title: `Keep data for ${plural(got.days, "day")}?`, text: previewText(got, "Save and delete") });
  }

  // post saves the number of a preview; remove is "Save and delete".
  async function post(got, remove) {
    setSending("save");
    const held = document.activeElement === saveBtn;
    let res;
    try {
      res = await deps.postJSON("keep-days", { days: got.forever ? "forever" : String(got.days), cutoff: got.cutoff, token: got.token, delete: remove });
    } catch (e) {
      setSending("");
      const text = keepErrorText(e, true);
      if (shown) refuse(text);
      else tell(text, true);
      readKeep();
      return;
    }
    setSending("");
    keepReads++; // a read still on its way has the old number
    take(res.keep);
    tell("Saved");
    if (res.cleanup) {
      seq++;
      show(res.cleanup); // the run shows first, so the buttons wait when the focus moves
    }
    if (shown) dismiss();
    else if (held && saveBtn.disabled) focus(heading); // Save is off now and cannot hold it
  }

  // preview asks the server what a cleanup would delete, then opens the dialog with the
  // answer, once, with its final content. When the count is slow the status line says "Looking…"
  // and Preview shows that it waits.
  async function preview() {
    if (looking || sending || running || shown) return;
    p = null;
    const days = parseDays(input.value);
    if (!days) {
      openStep("error", { title: "Check the number of days", text: `Enter a whole number of days, 1 to ${num(MAX_DAYS)}.` });
      return;
    }
    looking = "delete";
    wait(true);
    const at = closings;
    let got = null;
    let err = null;
    try {
      got = await deps.getJSON("prune/preview", { days });
    } catch (e) {
      err = e;
    }
    looking = "";
    if (!running) say(""); // the preview replaces the last result
    wait(false);
    if (running) return; // a run started meanwhile: the line says so, and nothing is offered
    if (at !== closings) return; // the page was left meanwhile: nothing opens over another page
    if (err) openStep("error", { title: "Preview failed", text: errorText(err) });
    else if (nothingToDelete(got)) openStep("nothing", { title: "Nothing to delete", text: previewText(got) });
    else {
      p = got;
      openStep("offer", { title: `Delete data older than ${plural(got.days, "day")}?`, text: previewText(got) });
    }
  }

  const focus = (b) => {
    if (b && typeof b.focus === "function") b.focus();
  };

  // openStep fills the dialog for one kind of answer and opens it, focus on Cancel.
  function openStep(kind, { title, text }) {
    const offer = kind === "offer";
    frame.title.textContent = title;
    dMsg.textContent = text;
    dMsg.className = kind === "error" ? "cleanup-err" : "";
    dCut.hidden = !offer;
    const goes = offer && p.save ? "goes now, and from then on older sessions go once a day" : "goes";
    dCut.textContent = offer ? `Everything last active before ${cutoffText(p)} (${plural(p.days, "day")} ago) ${goes}. This cannot be undone.` : "";
    dCut.title = offer ? exact(p.cutoff_time) : "";
    slot.hidden = !offer;
    dStays.hidden = false;
    dErr.hidden = true;
    dErr.textContent = "";
    cancel.textContent = offer ? "Cancel" : "Close";
    confirm.hidden = !offer;
    confirm.textContent = offer && p.save ? "Save and delete" : "Delete";
    opener = offer && p.save ? saveBtn : kind === "error" && document.activeElement === keepInput ? keepInput : previewBtn;
    confirm.disabled = false;
    confirm.removeAttribute("aria-disabled");
    note.textContent = "";
    shown = true;
    openModal(dialog);
    focus(cancel);
  }

  // refuse turns an offer into its error: the error takes the place of what stays and Delete
  // stays in place, disabled; Cancel, now Close, has the focus.
  function refuse(text) {
    p = null;
    dStays.hidden = true;
    dErr.textContent = text;
    dErr.hidden = false;
    note.textContent = "";
    cancel.textContent = "Close";
    focus(cancel);
    confirm.disabled = true; // after the focus moved: its preview is used up
    confirm.removeAttribute("aria-disabled");
  }

  function setSending(kind) {
    sending = kind;
    wait(Boolean(kind));
  }

  // hide takes the dialog off screen and drops the offer: its token is never sent.
  function hide() {
    shown = false;
    p = null;
    if (typeof dialog.close === "function") dialog.close();
    else dialog.open = false;
  }

  // dismiss is what every way out of the dialog does. The focus goes back to what opened it, or,
  // when that waits (a cleanup runs) or is off, to the section's heading.
  function dismiss() {
    if (sending || !shown) return;
    hide();
    sync();
    if (!opener.disabled) focus(opener);
    else focus(heading);
  }

  // reset is what leaving the Settings page does: a preview still on its way opens nothing, and
  // an open offer is dropped. A request on its way keeps its dialog until the answer.
  function reset() {
    watching = false;
    watchUsage();
    closings++;
    tell("");
    if (shown && !sending) hide();
  }

  async function send() {
    if (!p || sending) return;
    const sent = p;
    p = null; // the token is single use whatever the answer
    if (sent.save) return post(sent, true);
    setSending("delete");
    try {
      // 202: the cleanup runs in the background; the answer is its status
      const st = await deps.postJSON("prune", { cutoff: sent.cutoff, token: sent.token });
      setSending("");
      seq++;
      // the run shows first, so Preview already waits when the page gets the focus back
      show(st && st.state ? st : { state: "running", source: "page", phase: "prepare" });
      dismiss();
    } catch (e) {
      setSending("");
      // the dialog stays so the message is read; its preview is used up: close, then preview again
      refuse(errorText(e));
    }
  }

  const api = {
    el: root,
    dialog,
    indicator,
    refresh,
    status,
    readKeep,
    // dialogOpen is true while the confirm dialog is on screen: the page takes no keys
    dialogOpen: () => shown,
    // busy is true while Delete's request is on its way: nothing closes the dialog meanwhile
    busy: () => sending !== "",
    reset,
    // stop ends the status reads (tests)
    stop() {
      stopped = true;
      watchUsage();
      if (timer !== null) clearTimeout(timer);
      timer = null;
    },
  };
  sync();
  status();
  return api;
}
