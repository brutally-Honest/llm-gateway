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

// createExportDialog builds the dialog once for a session. open(opener) shows it and
// moves focus in; closing (Esc, Cancel, ×, Download) returns focus to the opener.
export function createExportDialog({ sessionId } = {}) {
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
  body.append(formats, diffsLabel, warn);

  const foot = el("footer", "mf");
  const cancel = button("btn", "Cancel", () => close());
  const download = el("a", "btn primary", "Download");
  download.setAttribute("download", "");
  download.addEventListener("click", () => close());
  foot.append(el("span", "muted-note grow", "Esc closes"), cancel, download);
  root.append(head, body, foot);

  function set(patch) {
    state = normalizeOptions({ ...state, ...patch });
    download.href = exportURL(sessionId, state);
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
    open(from) {
      if (shown && !root.open) finish();
      if (shown) return;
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
