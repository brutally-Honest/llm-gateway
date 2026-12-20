import { button, el } from "./fmt.js";

// Storage and cleanup by age (spec 061, ADR 0028): the disk-usage line, "Delete data older
// than N days", its preview and the confirm dialog. The server counts and deletes; this page
// shows the preview's numbers, asks, then posts the preview's cutoff and one-time token back.
// The pure parts are exported for tests.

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
  return (err && err.message) || "The cleanup failed.";
}

// the newest result survives a page redraw (a cleanup reloads the list), and the storage area
// on screen is told when one lands.
let lastNote = "";
let current = null;

export function resetCleanupNote() {
  lastNote = "";
}

// createStorage builds the Storage area once per sessions page. deps: getJSON(path, params),
// postJSON(path, body), reload() (the list is read again after a cleanup).
export function createStorage(deps) {
  const root = el("section", "sp-storage");
  root.setAttribute("aria-label", "Storage");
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
  const msg = el("span", "sp-storage-msg", lastNote);
  const deleteBtn = button("btn sm danger", "Delete…", () => openConfirm());
  deleteBtn.hidden = true;
  out.append(msg, deleteBtn);
  root.append(line, form, out);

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
  const confirm = button("btn danger", "Delete", () => run());
  foot.append(el("span", "muted-note grow", "Esc cancels"), cancel, confirm);
  dlg.append(head, body, foot);
  root.append(dlg);

  let p = null; // the preview on offer
  let busy = false;
  let shown = false;

  const say = (text, bad = false) => {
    msg.textContent = text;
    msg.className = bad ? "sp-storage-msg error" : "sp-storage-msg";
  };

  async function refresh() {
    try {
      line.textContent = storageText(await deps.getJSON("storage"));
    } catch {
      line.textContent = "Store: size not available";
    }
  }

  input.addEventListener("input", () => {
    // another number is another cutoff: the old preview and its token no longer apply
    p = null;
    deleteBtn.hidden = true;
    lastNote = "";
    say("");
  });
  input.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      preview();
    }
  });

  async function preview() {
    if (busy) return;
    const days = parseDays(input.value);
    if (!days) {
      p = null;
      deleteBtn.hidden = true;
      say(`Enter a whole number of days, 1 to ${group(MAX_DAYS)}.`, true);
      return;
    }
    busy = true;
    previewBtn.disabled = true;
    lastNote = "";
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
      busy = false;
      previewBtn.disabled = false;
    }
  }

  function setBusy(on) {
    busy = on;
    confirm.disabled = on;
    cancel.disabled = on;
    previewBtn.disabled = on;
    confirm.textContent = on ? "Deleting…" : "Delete";
  }

  let opener = null;
  function openConfirm() {
    if (!p || busy) return;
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
  }
  dlg.addEventListener("close", finish);
  // Esc during a running cleanup must not leave the dialog half-working: it just waits
  dlg.addEventListener("cancel", (e) => {
    if (busy) e.preventDefault();
  });
  function closeDialog() {
    if (busy) return;
    if (typeof dlg.close === "function" && dlg.open) dlg.close();
    else dlg.open = false;
    finish();
  }

  async function run() {
    if (!p || busy) return;
    const sent = p;
    p = null; // the token is single use whatever the answer
    setBusy(true);
    dErr.hidden = true;
    try {
      const r = await deps.postJSON("prune", { cutoff: sent.cutoff, token: sent.token });
      lastNote = resultText(r);
      setBusy(false);
      closeDialog();
      deleteBtn.hidden = true;
      // the page may have been redrawn by the pruned event meanwhile: tell the one on screen
      const on = current || api;
      on.showNote();
      on.refresh();
      if (deps.reload) deps.reload();
    } catch (e) {
      setBusy(false);
      confirm.disabled = true; // its preview is used up: preview again
      deleteBtn.hidden = true;
      dErr.textContent = errorText(e);
      dErr.hidden = false;
      lastNote = "";
      say(errorText(e), true);
      // the dialog stays so the message is read; Cancel closes it
    }
  }

  const api = {
    el: root,
    refresh,
    showNote() {
      say(lastNote);
    },
    isDialogOpen: () => shown,
    preview,
  };
  current = api;
  return api;
}
