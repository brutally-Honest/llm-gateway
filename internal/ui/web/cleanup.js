import { button, el } from "./fmt.js";

// Storage and cleanup by age (spec 061, ADR 0028): the disk-usage line, "Delete data older
// than N days", its preview and the confirm dialog, in their own section of the Settings
// dialog (round 4, item 1). The server counts and deletes; this page shows the preview's
// numbers, asks, then posts the preview's cutoff and one-time token back. The server answers
// 202 at once and runs the cleanup in the background; the page follows GET /api/prune/status,
// which also reports a run capture.keep_days started, and shows it on every page and after a
// reload (review 2, item 1). While one runs, a small ring in the header shows its progress and
// opens Settings at Storage. The pure parts are exported for tests.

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
// Settings dialog, indicator into the header. deps: getJSON(path, params), postJSON(path,
// body), reload() (the page is read again after a cleanup), openSettings() (the indicator's
// click), pollMs and idlePollMs (tests; idlePollMs 0 reads the status only while a run goes on).
export function createStorage(deps) {
  const pollMs = deps.pollMs ?? POLL_MS;
  const idlePollMs = deps.idlePollMs ?? 0;
  const root = el("section", "sp-storage");
  root.setAttribute("aria-labelledby", "storage-title");
  const heading = el("h3", "setting-name", "Storage");
  heading.id = "storage-title";
  heading.tabIndex = -1; // the header's indicator lands here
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
  const out = el("div", "sp-storage-out");
  out.setAttribute("aria-live", "polite");
  const msg = el("span", "sp-storage-msg", "");
  const deleteBtn = button("btn sm danger", "Delete", () => openConfirm());
  deleteBtn.setAttribute("aria-haspopup", "dialog");
  deleteBtn.hidden = true;
  out.append(msg, deleteBtn);
  root.append(heading, line, form, out);

  // the header's indicator: always in the header, so it moves nothing when a run starts or
  // ends; while none runs it is invisible and out of the Tab order
  const indicator = el("button", "cleanup-ind off");
  indicator.type = "button";
  const ring = el("span", "cleanup-ring");
  ring.setAttribute("aria-hidden", "true");
  indicator.append(ring);
  indicator.addEventListener("click", () => {
    if (deps.openSettings) deps.openSettings(heading);
  });
  const setIndicator = (st) => {
    const on = !!st && st.state === "running";
    indicator.className = on ? "cleanup-ind" : "cleanup-ind off";
    if (!on) {
      indicator.tabIndex = -1;
      indicator.setAttribute("aria-hidden", "true");
      indicator.removeAttribute("aria-label");
      indicator.title = "";
      return;
    }
    const share = progressShare(st);
    indicator.tabIndex = 0;
    indicator.removeAttribute("aria-hidden");
    const words = `${progressText(st)} Open Storage in Settings.`;
    indicator.setAttribute("aria-label", words);
    indicator.title = words;
    if (share === null) indicator.className = "cleanup-ind busy";
    else ring.style.setProperty("--p", String(share));
  };
  setIndicator(null);

  // the confirm dialog: Cancel has the focus, Escape cancels, Tab stays inside (showModal)
  const dlg = el("dialog", "details cleanup-dialog");
  dlg.setAttribute("aria-labelledby", "cleanup-title");
  const head = el("header", "mh");
  const tx = el("div", "tx");
  const title = el("h2", "", "Delete old data?");
  title.id = "cleanup-title";
  tx.append(title);
  head.append(tx);
  const body = el("div", "mb cleanup-body");
  const dMsg = el("p", "");
  const dCut = el("p", "");
  const dWarn = el("p", "export-warn", "This cannot be undone. A session goes whole or not at all, by its last activity.");
  dWarn.setAttribute("role", "note");
  const dErr = el("p", "error");
  dErr.hidden = true;
  body.append(dMsg, dCut, dWarn, dErr);
  const foot = el("footer", "mf");
  const cancel = button("btn", "Cancel", () => closeDialog());
  const confirm = button("btn danger", "Delete", () => send());
  foot.append(el("span", "muted-note grow", "Esc cancels"), cancel, confirm);
  dlg.append(head, body, foot);
  root.append(dlg);

  let p = null; // the preview on offer
  let looking = false; // a preview is on its way
  let sending = false; // the POST is on its way
  let running = false; // a cleanup runs, from this page, another tab or the schedule
  let shown = false;
  let timer = null;
  let timerMs = 0;
  let stopped = false;

  const say = (text, bad = false) => {
    msg.textContent = text;
    msg.className = bad ? "sp-storage-msg error" : "sp-storage-msg";
  };
  // Preview and Delete wait while a preview is on its way, the POST is, or a cleanup runs.
  const sync = () => {
    previewBtn.disabled = looking || sending || running;
    deleteBtn.disabled = sending || running;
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
      p = null; // a preview made before the run no longer says what would go
      deleteBtn.hidden = true;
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
      let st;
      try {
        st = await deps.getJSON("prune/status");
      } catch {
        poll(); // the gateway did not answer: try again
        return;
      }
      show(st);
    }, ms);
    // under node (the webtests) the timer is unref'd, as the health poll's, so a page that is
    // built but never closed does not keep the process alive; a browser timer is a number
    if (timer && typeof timer.unref === "function") timer.unref();
  }

  // status reads the run in hand, or the last one: when the page loads (a reload, a second
  // tab) and each time Settings opens.
  async function status() {
    try {
      show(await deps.getJSON("prune/status"));
    } catch {
      // no status: the area works as before, and the next read tries again
      poll();
    }
  }

  input.addEventListener("input", () => {
    // another number is another cutoff: the old preview and its token no longer apply
    p = null;
    deleteBtn.hidden = true;
    if (!running) say("");
  });
  input.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      preview();
    }
  });

  async function preview() {
    if (looking || sending || running) return;
    const days = parseDays(input.value);
    if (!days) {
      p = null;
      deleteBtn.hidden = true;
      say(`Enter a whole number of days, 1 to ${group(MAX_DAYS)}.`, true);
      return;
    }
    looking = true;
    sync();
    say("Looking…");
    try {
      const got = await deps.getJSON("prune/preview", { days });
      p = got;
      say(previewText(got));
      deleteBtn.hidden = nothingToDelete(got);
    } catch (e) {
      p = null;
      deleteBtn.hidden = true;
      say(errorText(e), true);
    } finally {
      looking = false;
      sync();
    }
  }

  function setSending(on) {
    sending = on;
    confirm.disabled = on;
    cancel.disabled = on;
    confirm.textContent = on ? "Starting…" : "Delete";
    sync();
  }

  let opener = null;
  function openConfirm() {
    if (!p || sending || running) return;
    dMsg.textContent = `${previewText(p)}`;
    dCut.textContent = `Everything last active before ${cutoffText(p)} (${count(p.days, "day")} ago).`;
    title.textContent = `Delete data older than ${count(p.days, "day")}?`;
    dErr.hidden = true;
    dErr.textContent = "";
    opener = deleteBtn;
    shown = true;
    if (typeof dlg.showModal === "function" && dlg.isConnected !== false) {
      try {
        dlg.showModal();
      } catch {
        dlg.open = true;
      }
    } else {
      dlg.open = true;
    }
    if (typeof cancel.focus === "function") cancel.focus();
  }

  function finish() {
    if (!shown) return;
    shown = false;
    const o = opener;
    opener = null;
    if (o && o.isConnected !== false && !o.hidden && typeof o.focus === "function") o.focus();
    else if (typeof previewBtn.focus === "function") previewBtn.focus();
  }
  dlg.addEventListener("close", finish);
  // Esc while the request is on its way must not leave the dialog half-working: it waits
  dlg.addEventListener("cancel", (e) => {
    if (sending) e.preventDefault();
  });
  function closeDialog() {
    if (sending) return;
    if (typeof dlg.close === "function" && dlg.open) dlg.close();
    else dlg.open = false;
    finish();
  }

  async function send() {
    if (!p || sending) return;
    const sent = p;
    p = null; // the token is single use whatever the answer
    setSending(true);
    dErr.hidden = true;
    try {
      // 202: the cleanup runs in the background; the answer is its status
      const st = await deps.postJSON("prune", { cutoff: sent.cutoff, token: sent.token });
      setSending(false);
      deleteBtn.hidden = true;
      closeDialog();
      show(st && st.state ? st : { state: "running", source: "page", phase: "prepare" });
    } catch (e) {
      setSending(false);
      confirm.disabled = true; // its preview is used up: preview again
      deleteBtn.hidden = true;
      dErr.textContent = errorText(e);
      dErr.hidden = false;
      say(errorText(e), true);
      // the dialog stays so the message is read; Cancel closes it
    }
  }

  const api = {
    el: root,
    indicator,
    refresh,
    status,
    isDialogOpen: () => shown,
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
