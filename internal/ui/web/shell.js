import { STYLES, THEMES, pickStyle, pickTheme } from "./theme.js";
import { keyBar } from "./keys.js";
import { healthBanner, bannerVisible, dismissalStore } from "./health.js";
import { closable } from "./modal.js";
import { TERMS } from "./terms.js";

// PAGES is the top bar: every page of it, by name, on every page (073 AC1). under are the routes
// that belong to a page without being it.
const PAGES = [
  { name: "sessions", text: "Sessions", href: "#/", under: ["session", "exchange", "ungrouped", "unassigned"] },
  { name: "files", text: "Files", href: "#/files", under: [] },
];

function el(tag, text, cls) {
  const e = document.createElement(tag);
  if (text) e.textContent = text;
  if (cls) e.className = cls;
  return e;
}

// picker builds one labelled row of the Settings dialog: a button per choice, the current
// one pressed; pick(choice) applies and stores it and returns what was applied.
function picker(label, choices, current, pick) {
  const row = el("div", "", "setting");
  const id = `setting-${label.toLowerCase()}`;
  const name = el("span", label, "setting-name");
  name.id = id;
  const group = el("div", "", "picker");
  group.setAttribute("role", "group");
  group.setAttribute("aria-labelledby", id);
  const buttons = new Map();
  const mark = (now) => {
    for (const [c, b] of buttons) b.setAttribute("aria-pressed", String(c === now));
  };
  for (const [value, text] of choices) {
    const b = el("button", text);
    b.type = "button";
    b.addEventListener("click", () => mark(pick(value)));
    buttons.set(value, b);
    group.append(b);
  }
  mark(current);
  row.append(name, group);
  return row;
}

// setInert takes a view out of reach (focus, clicks, assistive tech) or gives it back.
function setInert(v, on) {
  if (on) v.setAttribute("inert", "");
  else v.removeAttribute("inert");
}

// settingsDialog is the header's Settings: the theme (dark or light) and the style (Lean or
// Stark), each applied at once and remembered (spec 027 C2), then any sections the page adds
// (Storage, spec 061 round 4). That is its main view; steps are other views a section swaps
// in (the cleanup's confirm step, spec 061 round 5). Every view sits in the same grid cell,
// so the dialog is as big as its biggest view and keeps its size when they swap; the views
// not shown are invisible and inert. canClose() false keeps it open (a request on its way):
// the Close button and every other way out wait.
function settingsDialog({ storage, root, theme, look, sections = [], steps = [], canClose = null }) {
  const dlg = el("dialog", "", "settings settings-main");
  dlg.setAttribute("aria-labelledby", "settings-title");
  // the dialog itself takes focus on open (focusDialog): a ring on the first option read as
  // a choice
  dlg.tabIndex = -1;
  const { x, leave: close } = closable(dlg, { close: () => dlg.open && dlg.close(), canClose });
  const title = el("h2", "Settings");
  title.id = "settings-title";
  const themes = [...THEMES].reverse().map((t) => [t, t === "light" ? "Light" : "Dark"]);
  const styles = STYLES.map((s) => [s, s === "stark" ? "Stark" : "Lean"]);
  const closeBtn = el("button", "Close");
  closeBtn.type = "button";
  closeBtn.addEventListener("click", close);
  const foot = el("div", "", "settings-foot");
  foot.append(closeBtn);
  const home = el("div", "", "settings-view settings-home");
  home.append(
    title,
    picker("Theme", themes, theme, (t) => pickTheme(storage, root, t)),
    picker("Style", styles, look, (s) => pickStyle(storage, root, s)),
    ...sections,
    foot,
  );
  const views = el("div", "", "settings-views");
  views.append(home, ...steps);
  for (const s of steps) {
    s.classList.add("off");
    setInert(s, true);
  }
  dlg.append(x, views);
  // show puts view on screen in place of the others (null: the main view), and names the
  // dialog by titleId while it is shown
  const show = (view, titleId = "") => {
    const on = view && steps.includes(view) ? view : home;
    for (const v of [home, ...steps]) {
      if (v === on) v.classList.remove("off");
      else v.classList.add("off");
      setInert(v, v !== on);
    }
    dlg.setAttribute("aria-labelledby", on === home ? "settings-title" : titleId || "settings-title");
  };
  // a closed Settings opens again on its main view
  dlg.addEventListener("close", () => show(null));
  return { dlg, show, close };
}

// textDialog is a small dialog of the header with one text to read: its heading, content and a
// Close button beside the ways out all dialogs have (modal.js).
function textDialog(cls, id, heading, content) {
  const dlg = el("dialog", "", cls);
  dlg.tabIndex = -1;
  dlg.setAttribute("aria-labelledby", id);
  const { x, leave } = closable(dlg, { close: () => dlg.open && dlg.close() });
  const title = el("h2", heading);
  title.id = id;
  const close = el("button", "Close");
  close.type = "button";
  close.addEventListener("click", leave);
  const foot = el("div", "", "settings-foot");
  foot.append(close);
  dlg.append(x, title, content, foot);
  return dlg;
}

// helpDialog is the header's "?" panel: the current page's shortcuts, the same content the
// bottom key bar used to show.
function helpDialog() {
  const list = el("div", "", "shortcuts");
  return { dlg: textDialog("settings help", "help-title", "Keyboard shortcuts", list), list };
}

// legendDialog is what the header's Help button opens: each on-screen term with its plain explanation, read
// from the same map as the hover titles (spec 051 AC6).
function legendDialog() {
  const list = el("div", "", "legend-list");
  for (const t of Object.values(TERMS)) {
    const row = el("div", "", "legend-row");
    row.append(el("b", t.label), el("span", t.text));
    list.append(row);
  }
  return textDialog("settings help legend", "legend-title", "Legend", list);
}

// openDialog opens a header dialog as a modal and puts focus on the dialog itself, not on
// its first option, so nothing looks chosen by a focus ring (027 C7a).
function openDialog(dlg) {
  dlg.showModal();
  if (typeof dlg.focus === "function") dlg.focus();
}

// mountShell fills the header and returns the updaters the page uses. settingsSections go into
// the Settings dialog after its pickers; liveStandIn (the cleanup's ring) shares the live
// dot's slot and takes its place while showStandIn(true);
// settingsSteps are views a section swaps in place of Settings' main view (showSettingsStep);
// onSettingsOpen runs each time Settings opens and onSettingsClose each time it closes;
// canCloseSettings() false keeps it open (a request of a section is on its way).
export function mountShell({ head, storage, root, theme, look = "lean", settingsSections = [], settingsSteps = [], liveStandIn = null, onSettingsOpen = null, onSettingsClose = null, canCloseSettings = null }) {
  // the live state: a dot and its word, "Live" or "Reconnecting"; a page with nothing live yet
  // shows neither. The hover says it in full.
  const live = el("span", "", "live");
  live.hidden = true;
  const dot = el("span", "", "live-dot");
  dot.setAttribute("aria-hidden", "true");
  // the dot's slot keeps the dot's size and place whatever it shows (spec 061 round 5,
  // item 3): the stand-in, the cleanup's ring, is drawn over it, centred, so nothing moves
  const liveSlot = el("span", "", "live-slot");
  liveSlot.append(dot);
  if (liveStandIn) liveSlot.append(liveStandIn);
  const liveWord = el("span", "", "live-word");
  liveWord.setAttribute("role", "status");
  live.append(liveSlot, liveWord);
  let state = { text: "", title: "", tone: "ok" };
  let busy = ""; // the cleanup's short progress, shown in place of the live state
  const drawLive = () => {
    live.hidden = !busy && !state.text;
    const text = busy || state.text;
    if (liveWord.textContent !== text) liveWord.textContent = text;
    live.title = busy ? "" : state.title;
    dot.className = `live-dot live-${state.tone}`;
    liveSlot.className = busy ? "live-slot standin" : "live-slot";
  };
  const sv = settingsDialog({ storage, root, theme, look, sections: settingsSections, steps: settingsSteps, canClose: canCloseSettings });
  const settings = sv.dlg;
  if (onSettingsClose) settings.addEventListener("close", () => onSettingsClose());
  // openSettings opens Settings; with a target (a section's heading) it scrolls to it and puts
  // the focus there instead of on the dialog
  const openSettings = (target = null) => {
    if (!settings.open) openDialog(settings);
    if (onSettingsOpen) onSettingsOpen();
    if (target) {
      if (typeof target.scrollIntoView === "function") target.scrollIntoView({ block: "nearest" });
      if (typeof target.focus === "function") target.focus();
    }
  };
  const open = el("button", "Settings", "settings-open");
  open.type = "button";
  open.setAttribute("aria-haspopup", "dialog");
  open.addEventListener("click", () => openSettings());
  // Help opens the words and marks of the pages
  const legend = legendDialog();
  const legendOpen = el("button", "Help", "help-open");
  legendOpen.type = "button";
  legendOpen.setAttribute("aria-haspopup", "dialog");
  legendOpen.addEventListener("click", () => openDialog(legend));
  // the page's shortcuts open with the "?" key (no button in the header, 027 C7a)
  const help = helpDialog();
  let bar = { level: "", position: "", shortcuts: [] };
  const showHelp = () => {
    if (!bar.level || help.dlg.open) return;
    const frag = document.createDocumentFragment();
    const lead = el("p", "", "muted");
    lead.append(document.createTextNode(bar.position ? `${bar.level} · ${bar.position}` : bar.level));
    frag.append(lead);
    for (const s of bar.shortcuts) {
      const row = el("div", "", "shortcut");
      row.append(el("kbd", s.key), el("span", s.label));
      frag.append(row);
    }
    help.list.replaceChildren(frag);
    openDialog(help.dlg);
  };
  // the brand is a logo-only home link: no visible text, a name for assistive tech
  const brand = el("a", "", "brand");
  brand.href = "#/";
  brand.setAttribute("aria-label", "LLM Gateway — home");
  brand.title = "Sessions";
  // the capture-health banner: its own full-width row of the header, shown while the gateway
  // reports degraded. Its dismiss button hides it for this tab until the lost count rises or the
  // gateway restarts (spec 047 U11, D1); the dismissal lives in sessionStorage.
  const health = el("div", "", "health-banner");
  health.setAttribute("role", "status");
  health.hidden = true;
  const healthText = el("span", "", "health-text");
  const healthReason = el("span", "", "health-reason");
  const healthLink = el("a", "details", "health-link");
  healthLink.href = "/api/health";
  healthLink.target = "_blank";
  healthLink.rel = "noopener";
  healthLink.setAttribute("aria-label", "capture health details");
  const healthDismiss = el("button", "×", "health-dismiss");
  healthDismiss.type = "button";
  healthDismiss.setAttribute("aria-label", "dismiss capture health banner");
  healthDismiss.title = "dismiss for this tab";
  // the answer on screen, and the dismissal the tab has stored for it
  const dismissal = dismissalStore();
  let shown = null;
  healthDismiss.addEventListener("click", () => {
    if (shown) dismissal.set({ since: shown.since, lost: Number.isFinite(shown.lost) ? shown.lost : 0 });
    health.hidden = true;
  });
  health.append(healthText, healthReason, healthLink, healthDismiss);
  const nav = el("nav", "", "nav");
  nav.setAttribute("aria-label", "Pages");
  const links = PAGES.map((p) => {
    const a = el("a", p.text);
    a.href = p.href;
    return { ...p, a };
  });
  nav.append(...links.map((l) => l.a), legendOpen, open);
  head.replaceChildren(brand, nav, live, settings, help.dlg, legend, health);
  // The header can wrap, so its height is published for the turn rail, which sticks
  // below it (F7).
  if (typeof ResizeObserver === "function" && root && root.style && typeof root.style.setProperty === "function") {
    new ResizeObserver(() => root.style.setProperty("--head-h", `${head.offsetHeight}px`)).observe(head);
  }

  return {
    settingsOpen() {
      return Boolean(settings.open);
    },
    // modalOpen is true while the Settings or the shortcuts dialog is up: the page takes no keys
    modalOpen() {
      return Boolean(settings.open || help.dlg.open || legend.open);
    },
    openSettings,
    // showSettingsStep shows one of settingsSteps in place of Settings' main view, named by
    // titleId; null brings the main view back
    showSettingsStep: (view, titleId) => sv.show(view, titleId),
    // closeSettings closes Settings, unless canCloseSettings says wait
    closeSettings: () => sv.close(),
    openHelp: showHelp,
    // setRoute marks the page of the top bar the route is, or belongs to.
    setRoute(route) {
      for (const l of links) {
        if (l.name === route.name) l.a.setAttribute("aria-current", "page");
        else if (l.under.includes(route.name)) l.a.setAttribute("aria-current", "true");
        else l.a.removeAttribute("aria-current");
      }
    },
    // setLive shows the stream's state: its word, its hover in full and the dot, green while
    // connected ("ok") and red otherwise ("warn", "bad"), in both styles. "" shows nothing.
    setLive(text, title = "", tone = "ok") {
      state = { text, title, tone };
      drawLive();
    },
    // showStandIn puts liveStandIn in the dot's place with its words in place of the state's
    // (on), or the state back (off)
    showStandIn(on, words = "") {
      busy = on ? words || "Cleaning up" : "";
      drawLive();
    },
    // setHealth shows or hides the capture-health banner from a parsed /api/health answer.
    setHealth(h) {
      const b = healthBanner(h);
      const dismissed = dismissal.get();
      const visible = bannerVisible(h, dismissed);
      // a degraded answer that still shows is past the stored dismissal (a new restart or a
      // higher count): the dismissal no longer applies, so it is cleared
      if (b.show && dismissed && visible) dismissal.clear();
      if (b.show) shown = h;
      // written only when they change: the banner is a live region, and a rewrite of the same
      // text makes a screen reader announce it again on every poll (spec 047 U12)
      const reason = b.reason ? ` — ${b.reason}` : "";
      if (health.hidden !== !visible) health.hidden = !visible;
      if (healthText.textContent !== b.text) healthText.textContent = b.text;
      if (healthReason.textContent !== reason) healthReason.textContent = reason;
    },
    // setKeyBar records the page's shortcuts for the "?" dialog.
    setKeyBar(route, pos) {
      bar = keyBar(route, pos);
    },
  };
}
