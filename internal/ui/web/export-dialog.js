import { button, el } from "./fmt.js";

// The export dialog (spec 060): a format, "Include full file diffs", the warning, and a
// Download link that is a plain <a download> to GET /api/sessions/{id}/export. The server
// builds the file; this page only picks the options and says what the file holds. The pure
// parts (options, URL) are exported for tests.

// WARNING is shown before the download control: the file is not redacted.
export const WARNING = "The file holds prompts, replies and tool output as sent, secrets included. Nothing is redacted.";

export const FORMATS = [
  { value: "markdown", label: "Markdown", hint: "Readable text, opens anywhere" },
  { value: "json", label: "JSON", hint: "Versioned, for other tools" },
];

export const DEFAULT_OPTIONS = Object.freeze({ format: "markdown", diffs: false });

// normalizeOptions is o with an unknown format replaced by the default and diffs a boolean.
export function normalizeOptions(o = {}) {
  const format = FORMATS.some((f) => f.value === o.format) ? o.format : DEFAULT_OPTIONS.format;
  return { format, diffs: o.diffs === true };
}

// exportURL is the download address for a session: the id and the options are encoded, so
// no value can add a parameter or leave the path.
export function exportURL(sessionId, o = DEFAULT_OPTIONS) {
  const { format, diffs } = normalizeOptions(o);
  return `/api/sessions/${encodeURIComponent(sessionId)}/export?format=${encodeURIComponent(format)}&diffs=${diffs ? 1 : 0}`;
}

// EXPORT_MAX is the most sessions one file can hold; the server refuses more.
export const EXPORT_MAX = 20;

// exportManyURL is the download address for one or more sessions. One id gives the
// single-session address; two or more give the combined one, ids in the order given, each
// encoded, repeats dropped. No id gives "". More than EXPORT_MAX distinct ids throw: the
// server would refuse them, so no such address is built.
export function exportManyURL(ids, o = DEFAULT_OPTIONS) {
  const list = [...new Set((ids || []).map(String))];
  if (list.length > EXPORT_MAX) throw new RangeError(`at most ${EXPORT_MAX} sessions in one export`);
  if (list.length === 0) return "";
  if (list.length === 1) return exportURL(list[0], o);
  const { format, diffs } = normalizeOptions(o);
  const q = list.map((id) => `id=${encodeURIComponent(id)}`).join("&");
  return `/api/sessions/export?${q}&format=${encodeURIComponent(format)}&diffs=${diffs ? 1 : 0}`;
}

// createExportDialog builds the dialog once. With { sessionId } it exports that session;
// setSessions(ids) or open(opener, ids) names the sessions to export (one or several).
// open(opener) shows it and moves focus in; closing (Esc, Cancel, ×, Download, a click outside) returns
// focus to the opener.
export function createExportDialog({ sessionId } = {}) {
  let ids = sessionId === undefined || sessionId === null ? [] : [sessionId];
  const root = el("dialog", "details export-dialog");
  root.setAttribute("aria-labelledby", "export-title");
  const head = el("header", "mh");
  const tx = el("div", "tx");
  const title = el("h2", "", "Export this session");
  title.id = "export-title";
  tx.append(title);
  const x = button("x", "×", () => close());
  x.setAttribute("aria-label", "Close");
  head.append(tx, x);

  let state = { ...DEFAULT_OPTIONS };
  const body = el("div", "mb export-body");
  const formats = el("fieldset", "export-formats");
  formats.append(el("legend", "", "Format"));
  const radios = FORMATS.map((f) => {
    const label = el("label", "export-opt");
    const input = el("input");
    input.type = "radio";
    input.name = "export-format";
    input.value = f.value;
    input.checked = f.value === state.format;
    input.addEventListener("change", () => {
      if (input.checked) set({ format: f.value });
    });
    label.append(input, el("span", "", f.label), el("span", "muted-note", f.hint));
    formats.append(label);
    return input;
  });
  const diffsLabel = el("label", "export-opt");
  const diffsBox = el("input");
  diffsBox.type = "checkbox";
  diffsBox.checked = false;
  diffsBox.addEventListener("change", () => set({ diffs: diffsBox.checked }));
  diffsLabel.append(diffsBox, el("span", "", "Include full file diffs"), el("span", "muted-note", "Off by default: diffs can be large"));
  const warn = el("p", "export-warn", WARNING);
  warn.setAttribute("role", "note");
  const tooMany = el("p", "export-warn", `Select at most ${EXPORT_MAX} sessions to export.`);
  tooMany.hidden = true;
  body.append(formats, diffsLabel, warn, tooMany);

  const foot = el("footer", "mf");
  const cancel = button("btn", "Cancel", () => close());
  const download = el("a", "btn primary", "Download");
  download.setAttribute("download", "");
  download.addEventListener("click", () => close());
  foot.append(el("span", "muted-note grow", "Esc closes"), cancel, download);
  // a click outside closes it, as Cancel and Esc do, on the scrim button the other dialogs
  // use (spec 061 round 5, item 2)
  const scrim = button("call-scrim", "", () => close());
  scrim.setAttribute("aria-label", "Close");
  scrim.setAttribute("tabindex", "-1");
  root.append(scrim, head, body, foot);

  function set(patch) {
    state = normalizeOptions({ ...state, ...patch });
    const distinct = [...new Set(ids.map(String))];
    const over = distinct.length > EXPORT_MAX;
    title.textContent = distinct.length > 1 ? `Export ${distinct.length} sessions` : "Export this session";
    tooMany.hidden = !over;
    if (over || distinct.length === 0) {
      download.href = "";
      download.removeAttribute("href");
      download.setAttribute("aria-disabled", "true");
    } else {
      download.removeAttribute("aria-disabled");
      download.href = exportManyURL(distinct, state);
    }
  }
  set({});

  let opener = null;
  let shown = false;
  function finish() {
    if (!shown) return;
    shown = false;
    const o = opener;
    opener = null;
    if (o && o.isConnected !== false && typeof o.focus === "function") o.focus();
  }
  root.addEventListener("close", finish);
  function close() {
    if (!shown) return;
    if (typeof root.close === "function" && root.open) root.close();
    else root.open = false;
    finish();
  }
  return {
    el: root,
    download,
    options: () => ({ ...state }),
    // open resets the options (the default is the safe choice) and shows the dialog.
    // setSessions names the sessions the file holds (one or several).
    setSessions(next) {
      ids = [...next];
      set({});
    },
    sessions: () => [...ids],
    open(from, next) {
      if (shown && !root.open) finish();
      if (shown) return;
      if (next) ids = [...next];
      state = { ...DEFAULT_OPTIONS };
      radios.forEach((r) => {
        r.checked = r.value === state.format;
      });
      diffsBox.checked = false;
      set({});
      opener = from || null;
      shown = true;
      if (typeof root.showModal === "function" && root.isConnected !== false) {
        try {
          root.showModal();
        } catch {
          root.open = true;
        }
      } else {
        root.open = true;
      }
      if (typeof radios[0].focus === "function") radios[0].focus();
    },
    isOpen: () => shown,
    close,
  };
}
