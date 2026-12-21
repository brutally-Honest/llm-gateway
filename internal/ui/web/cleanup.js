import { button, el } from "./fmt.js";

// Storage and cleanup by age (spec 061, ADR 0028): the disk-usage line, "Delete data older
// than N days", its preview and the confirm step, in their own section of the Settings
// dialog (round 4, item 1). Preview swaps the dialog's content to a step view; no second
// dialog opens over Settings (round 5, item 1). The server counts and deletes; this page shows
// the preview's numbers, asks, then posts the preview's cutoff and one-time token back. The
// server answers 202 at once and runs the cleanup in the background; the page follows GET
// /api/prune/status, which also reports a run capture.keep_days started, and shows it on every
// page and after a reload (review 2, item 1). While one runs, a small ring takes the live
// dot's place in the header, shows its progress and opens Settings at Storage (round 5,
// item 3). The pure parts are exported for tests.

export const DEFAULT_DAYS = 30;
export const MAX_DAYS = 36500;

// formatBytes is a size in the 1024 units, one decimal from KB up; "—" when not a number.
export function formatBytes(n) {
  if (typeof n !== "number" || !Number.isFinite(n) || n < 0) return "—";
  if (n < 1024) return `${n} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let v = n / 1024;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(1)} ${units[i]}`;
}

// group writes a count with thousands separators, in a way that does not depend on the locale.
export const group = (n) => String(Math.trunc(Number(n) || 0)).replace(/\B(?=(\d{3})+(?!\d))/g, ",");

const count = (n, one, many = `${one}s`) => `${group(n)} ${n === 1 ? one : many}`;

// storageText is the disk-usage line for /api/storage's answer.
export function storageText(u) {
  if (!u) return "Store: …";
  return `Store: ${formatBytes(u.total)} — database ${formatBytes(u.database)}, WAL ${formatBytes(u.wal)}, blob files ${formatBytes(u.blobs)} (${group(u.blob_files)} ${u.blob_files === 1 ? "file" : "files"}), free inside the database ${formatBytes(u.free)}`;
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
  return ` The space estimate leaves out ${count(n, "call")} stored before the upgrade and not indexed yet.`;
}

// previewText says what a cleanup at the preview's cutoff would delete.
export function previewText(p) {
  const none = `Nothing is older than ${count(p.days, "day")}.`;
  if (nothingToDelete(p)) return none;
  if (!(p.sessions || p.calls || p.hook_events || p.effects)) return `${none} ${INTERRUPTED}; Delete finishes it.`;
  const what = `${count(p.sessions, "session")} and ${count(p.calls, "call")} would go`;
  const back = `about ${formatBytes(p.blob_bytes)} back to the disk`;
  const inline = p.inline_bytes > 0 ? `, and about ${formatBytes(p.inline_bytes)} freed inside the database for reuse` : "";
  const fin = p.interrupted ? ` ${INTERRUPTED}; this one finishes it too.` : "";
  return `${what}, ${back}${inline}.${unindexedText(p.unindexed)}${fin}`;
}

// cutoffText is the cutoff as a local date and time, for the confirm dialog.
export function cutoffText(p) {
  const d = new Date(p.cutoff_time);
  if (Number.isNaN(d.getTime())) return String(p.cutoff_time || "");
  return d.toLocaleString();
}

// POLL_MS is how often the page reads the status while a cleanup runs, and IDLE_POLL_MS how
// often otherwise, so the header shows a run the schedule or another tab started.
export const POLL_MS = 1000;
export const IDLE_POLL_MS = 5000;

const PHASES = {
  prepare: "getting ready",
  hide: "hiding the old sessions",
  delete: "deleting sessions",
  loose: "deleting old calls with no session",
  free: "freeing space",
};

const clock = (iso) => {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "" : d.toLocaleTimeString();
};

// whoText names who started a run.
const whoText = (st) => (st.source === "schedule" ? "The scheduled cleanup (capture.keep_days)" : "A cleanup");

// progressText says where a running cleanup is: its phase, and from the delete phase on how
// many of its sessions are gone.
export function progressText(st) {
  const phase = PHASES[st.phase] || "running";
  const n = st.sessions_total || 0;
  let where = phase;
  if (st.phase === "hide" && n) where = `${phase} (${group(n)})`;
  else if (n && st.phase !== "prepare" && st.phase !== "hide") where = `${phase}, ${group(st.sessions_done || 0)} of ${count(n, "session")} done`;
  const since = clock(st.started_at);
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
  const parts = [count(r.sessions, "session"), count(r.calls, "call")];
  if (r.hook_events) parts.push(count(r.hook_events, "hook event"));
  if (r.effects) parts.push(count(r.effects, "effect"));
  const head = `Deleted ${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`;
  return `${head}. ${formatBytes(r.blob_bytes)} given back to the disk, ${formatBytes(r.free_bytes)} free inside the database for reuse.`;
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

// createStorage builds the Storage section once for the page's lifetime: el goes into the
// Settings dialog as a section of its main view, step beside that view as the confirm step,
// indicator into the header. deps: getJSON(path, params), postJSON(path, body), reload() (the
// page is read again after a cleanup), showStandIn(on) (the indicator takes the live dot's place, or gives it back),
// showStep(view, titleId) (Settings shows view in place of its main view; null brings the
// main view back), closeSettings() (the step's Cancel), pollMs and idlePollMs (tests;
// idlePollMs 0 reads the status only while a run goes on).
export function createStorage(deps) {
  const pollMs = deps.pollMs ?? POLL_MS;
  const idlePollMs = deps.idlePollMs ?? 0;
  const root = el("section", "sp-storage");
  root.setAttribute("aria-labelledby", "storage-title");
  const heading = el("h3", "setting-name", "Storage");
  heading.id = "storage-title";
  heading.tabIndex = -1; // Back lands here when Preview cannot take the focus
  const line = el("p", "sp-storage-line muted", storageText(null));
  const form = el("div", "sp-storage-form");
  const label = el("label", "", "Delete data older than");
  const input = el("input", "sp-days");
  input.type = "number";
  input.min = "1";
  input.max = String(MAX_DAYS);
  input.step = "1";
  input.value = String(DEFAULT_DAYS);
  input.id = "sp-days";
  label.htmlFor = "sp-days";
  const unit = el("span", "", "days");
  const previewBtn = button("btn sm", "Preview", () => preview());
  form.append(label, input, unit, previewBtn);
  // the section's status line: "Looking…", a running cleanup's progress, its result or failure
  const out = el("div", "sp-storage-out");
  out.setAttribute("aria-live", "polite");
  const msg = el("span", "sp-storage-msg", "");
  out.append(msg);
  root.append(heading, line, form, out);

  // the header's indicator: it shares the live dot's slot (round 5, item 3) and takes the
  // dot's place while a run goes on, so it moves nothing when a run starts or ends; while
  // none runs it is invisible and out of the Tab order, and the dot is back
  // It is a plain status, not a control: hovering shows the progress, a click does nothing,
  // and keyboard focus skips it; screen readers hear the progress through its live text.
  let standIn = false;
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
    if (on !== standIn) {
      standIn = on;
      if (deps.showStandIn) deps.showStandIn(on);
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

  // The confirm step (round 5, item 1): every answer of Preview swaps the Settings dialog's
  // content to it, in the same box: what would go with Back, Cancel and Delete, "Nothing is
  // older than N days" with Back, or an error with Back. Back brings the main view back with
  // the days kept; Cancel, Escape and a click outside close Settings. Back has the focus. Its
  // content is set before it shows, so nothing in it moves; a failed Delete puts its error
  // where the warning was, in a slot of the same height, and its Delete stays in place,
  // disabled.
  const step = el("div", "settings-view cleanup-step");
  step.setAttribute("role", "group");
  step.setAttribute("aria-labelledby", "cleanup-title");
  step.setAttribute("aria-describedby", "cleanup-msg");
  const title = el("h2", "", "");
  title.id = "cleanup-title";
  title.tabIndex = -1;
  const body = el("div", "cleanup-body");
  const dMsg = el("p", "");
  dMsg.id = "cleanup-msg";
  const dCut = el("p", "");
  const slot = el("div", "cleanup-slot");
  const dWarn = el("p", "export-warn", "This cannot be undone. A session goes whole or not at all, by its last activity.");
  dWarn.setAttribute("role", "note");
  const dErr = el("p", "export-warn cleanup-err");
  dErr.setAttribute("role", "alert");
  slot.append(dWarn, dErr);
  body.append(dMsg, dCut, slot);
  const foot = el("div", "settings-foot cleanup-foot");
  const note = el("span", "muted-note grow", "");
  const back = button("btn", "Back", () => goBack());
  const cancel = button("btn", "Cancel", () => cancelStep());
  const confirm = button("btn danger", "Delete", () => send());
  foot.append(note, back, cancel, confirm);
  step.append(title, body, foot);

  let p = null; // the preview on offer
  let looking = false; // a preview is on its way
  let sending = false; // the POST is on its way
  let running = false; // a cleanup runs, from this page, another tab or the schedule
  let shown = false; // the step is on screen
  let closings = 0; // counts the times Settings closed: a preview that lands after one is dropped
  let timer = null;
  let timerMs = 0;
  let stopped = false;
  // seq counts the statuses the page has been given another way (the POST's answer): a status
  // read that started before one is stale when it lands, and is dropped
  let seq = 0;

  const say = (text, bad = false) => {
    msg.textContent = text;
    msg.className = bad ? "sp-storage-msg error" : "sp-storage-msg";
  };
  // Preview waits while a preview is on its way, the POST is, or a cleanup runs.
  const sync = () => {
    previewBtn.disabled = looking || sending || running;
  };

  async function refresh() {
    try {
      line.textContent = storageText(await deps.getJSON("storage"));
    } catch {
      line.textContent = "Store: size not available";
    }
  }

  // show puts a status on screen. A run that ended while this page watched it reloads the
  // list and the disk-usage line; one found ended on arrival is only shown.
  function show(st) {
    const was = running;
    running = !!st && st.state === "running";
    setIndicator(st);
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
      refresh();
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
  // tab) and each time Settings opens.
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

  // preview asks the server what a cleanup would delete, then shows the step with the
  // answer. While it counts, the status line says "Looking…" and Preview waits (AC24); the
  // step shows once, with its final content.
  async function preview() {
    if (looking || sending || running) return;
    p = null;
    const days = parseDays(input.value);
    if (!days) {
      openStep("error", { title: "Check the number of days", text: `Enter a whole number of days, 1 to ${group(MAX_DAYS)}.` });
      return;
    }
    looking = true;
    sync();
    say("Looking…");
    const at = closings;
    let got = null;
    let err = null;
    try {
      got = await deps.getJSON("prune/preview", { days });
    } catch (e) {
      err = e;
    }
    looking = false;
    if (!running) say(""); // the preview replaces the last result (AC26)
    sync();
    if (running) return; // a run started meanwhile: the line says so, and nothing is offered
    if (at !== closings) return; // Settings closed meanwhile: its next opening shows the main view
    if (err) openStep("error", { title: "Preview failed", text: errorText(err) });
    else if (nothingToDelete(got)) openStep("nothing", { title: "Nothing to delete", text: previewText(got) });
    else {
      p = got;
      openStep("offer", { title: `Delete data older than ${count(got.days, "day")}?`, text: previewText(got) });
    }
  }

  const focus = (b) => {
    if (b && typeof b.focus === "function") b.focus();
  };

  // openStep fills the step for one kind of answer and swaps it in, focus on Back.
  function openStep(kind, { title: t, text }) {
    const offer = kind === "offer";
    title.textContent = t;
    dMsg.textContent = text;
    dMsg.className = kind === "error" ? "cleanup-err" : "";
    dCut.hidden = !offer;
    dCut.textContent = offer ? `Everything last active before ${cutoffText(p)} (${count(p.days, "day")} ago).` : "";
    slot.hidden = !offer;
    dWarn.hidden = false;
    dErr.hidden = true;
    dErr.textContent = "";
    cancel.hidden = !offer;
    confirm.hidden = !offer;
    confirm.disabled = false;
    confirm.removeAttribute("aria-disabled");
    note.textContent = "";
    step.className = `settings-view cleanup-step cleanup-${kind}`;
    shown = true;
    if (deps.showStep) deps.showStep(step, "cleanup-title");
    focus(back);
  }

  // refuse turns an offer into its error: the error takes the warning's place and Delete
  // stays in place, disabled; Back has the focus.
  function refuse(text) {
    p = null;
    dWarn.hidden = true;
    dErr.textContent = text;
    dErr.hidden = false;
    note.textContent = "";
    focus(back);
    confirm.disabled = true; // after the focus moved: its preview is used up
    confirm.removeAttribute("aria-disabled");
  }

  // setSending keeps every label and the focus where they are: the buttons are marked
  // aria-disabled (a disabled button would drop the focus) and do nothing meanwhile; the note
  // says what is going on.
  function setSending(on) {
    sending = on;
    for (const b of [back, cancel, confirm]) {
      if (on) b.setAttribute("aria-disabled", "true");
      else b.removeAttribute("aria-disabled");
    }
    if (on) confirm.setAttribute("aria-busy", "true");
    else confirm.removeAttribute("aria-busy");
    note.textContent = on ? "Starting the cleanup…" : "";
    sync();
  }

  // leave takes the step off screen and gives the main view back; the focus goes to
  // Preview, or while a cleanup runs (Preview waits) to the Storage heading.
  function leave() {
    if (!shown) return;
    shown = false;
    p = null;
    if (deps.showStep) deps.showStep(null);
    if (!previewBtn.disabled) focus(previewBtn);
    else focus(heading);
  }

  function goBack() {
    if (sending) return;
    leave();
  }

  function cancelStep() {
    if (sending) return;
    if (deps.closeSettings) deps.closeSettings();
    reset();
  }

  // reset is what closing Settings does to the step: the next Settings opens on its main
  // view, and the offer is dropped (its token is never sent).
  function reset() {
    closings++;
    if (!shown) return;
    shown = false;
    p = null;
    if (deps.showStep) deps.showStep(null);
  }

  async function send() {
    if (!p || sending) return;
    const sent = p;
    p = null; // the token is single use whatever the answer
    setSending(true);
    try {
      // 202: the cleanup runs in the background; the answer is its status
      const st = await deps.postJSON("prune", { cutoff: sent.cutoff, token: sent.token });
      setSending(false);
      seq++;
      // the run shows first, so Preview already waits when the main view gets the focus back
      show(st && st.state ? st : { state: "running", source: "page", phase: "prepare" });
      leave();
    } catch (e) {
      setSending(false);
      // the step stays so the message is read; its preview is used up: Back, then preview again
      refuse(errorText(e));
    }
  }

  const api = {
    el: root,
    step,
    indicator,
    refresh,
    status,
    // isStepOpen is true while the confirm step is on screen
    isStepOpen: () => shown,
    // busy is true while Delete's request is on its way: nothing closes Settings meanwhile
    busy: () => sending,
    reset,
    preview,
    // stop ends the status reads (tests)
    stop() {
      stopped = true;
      if (timer !== null) clearTimeout(timer);
      timer = null;
    },
  };
  status();
  return api;
}
