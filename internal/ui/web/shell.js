import { healthBanner, bannerVisible, dismissalStore } from "./health.js";

// PAGES is the top bar: every page of it, by name, on every page (073 AC1). under are the routes
// that belong to a page without being it.
const PAGES = [
  { name: "sessions", text: "Sessions", href: "#/", under: ["session", "exchange", "ungrouped", "unassigned"] },
  { name: "files", text: "Files", href: "#/files", under: [] },
  { name: "help", text: "Help", href: "#/help", under: [] },
  { name: "settings", text: "Settings", href: "#/settings", under: [] },
];

// pageName is what the page a route opens is called, in the browser's tab and by a screen reader.
const NAMES = {
  session: "Session",
  exchange: "Model call",
  ungrouped: "Calls not tied to a session",
  unassigned: "Connections not tied to a session",
};
export function pageName(route) {
  if (route.name === "files" && route.path) return "File";
  const page = PAGES.find((p) => p.name === route.name);
  return page ? page.text : NAMES[route.name] || "Page not found";
}

function el(tag, text, cls) {
  const e = document.createElement(tag);
  if (text) e.textContent = text;
  if (cls) e.className = cls;
  return e;
}

// mountShell fills the header and returns the updaters the page uses. dialogs are kept in the
// header, so they outlive the page that opens them; liveStandIn (the cleanup's ring) shares the
// live dot's slot and takes its place while showStandIn(true).
export function mountShell({ head, root, dialogs = [], liveStandIn = null }) {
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
    // the stand-in reads the cleanup's progress out in full, so its short form is not read too
    if (busy) liveWord.setAttribute("aria-hidden", "true");
    else liveWord.removeAttribute("aria-hidden");
    if (liveWord.textContent !== text) liveWord.textContent = text;
    live.className = text.length > 4 ? "live wide" : "live"; // a narrow bar hangs a long word below it
    live.title = busy ? "" : state.title;
    dot.className = `live-dot live-${state.tone}`;
    liveSlot.className = busy ? "live-slot standin" : "live-slot";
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
  nav.append(...links.map((l) => l.a));
  // said is read out when another page opens; the browser reads the first one itself
  const said = el("span", "", "sr-only");
  said.setAttribute("role", "status");
  let name = "";
  head.replaceChildren(brand, nav, live, health, said, ...dialogs);
  // The header can wrap, so its height is published for the turn rail, which sticks
  // below it (F7).
  if (typeof ResizeObserver === "function" && root && root.style && typeof root.style.setProperty === "function") {
    new ResizeObserver(() => root.style.setProperty("--head-h", `${head.offsetHeight}px`)).observe(head);
  }

  return {
    // setRoute marks the page of the top bar the route is, or belongs to, and names the page.
    setRoute(route) {
      const now = pageName(route);
      if (now !== name) {
        document.title = `${now} · Gateway`;
        if (name) said.textContent = now;
        name = now;
      }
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
  };
}
