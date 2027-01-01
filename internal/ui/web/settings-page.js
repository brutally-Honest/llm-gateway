// The Settings page (073 AC24, #/settings): Look (theme and style, saved in this browser), then
// Storage and Clean up, which cleanup.js owns for the page's lifetime.
import { el } from "./fmt.js";
import { segment, titleRow } from "./parts.js";
import { loadStyle, loadTheme, pickStyle, pickTheme } from "./theme.js";

// option is one labelled choice of Look: its name, its switch and, when given, what it means.
function option(name, control, about = "") {
  const row = el("div", "set-opt");
  row.append(el("span", "set-name", name), control);
  if (about) row.append(el("span", "muted", about));
  return row;
}

// createSettingsPage builds the page. storage is where the choices are kept, root carries them
// (data-theme, data-style), storageArea is cleanup.js's sections.
export function createSettingsPage({ storage, root, storageArea }) {
  const page = el("section", "page settings-page");
  // what the page shows now wins over what is stored: storage may be blocked
  const now = (attr, stored) => (root.getAttribute && root.getAttribute(attr)) || stored;
  const theme = segment({
    label: "Theme",
    equal: true,
    options: [{ value: "light", text: "Light" }, { value: "dark", text: "Dark" }],
    value: now("data-theme", loadTheme(storage)),
    onPick: (t) => pickTheme(storage, root, t),
  });
  const styleSwitch = segment({
    label: "Style",
    equal: true,
    options: [{ value: "lean", text: "Lean" }, { value: "stark", text: "Stark" }],
    value: now("data-style", loadStyle(storage)),
    onPick: (s) => pickStyle(storage, root, s),
  });
  const look = el("section", "set");
  look.setAttribute("aria-labelledby", "look-title");
  const head = el("div", "set-head");
  const h2 = el("h2", "", "Look");
  h2.id = "look-title";
  head.append(h2, el("p", "muted", "Saved in this browser."));
  const body = el("div", "set-body set-look");
  body.append(option("Theme", theme.el), option("Style", styleSwitch.el, "Lean is soft and rounded. Stark is square, with capital labels."));
  look.append(head, body);
  page.append(titleRow({ title: "Settings" }).el, look, storageArea.el);
  storageArea.refresh();
  storageArea.status();
  storageArea.readKeep();
  return { el: page };
}
