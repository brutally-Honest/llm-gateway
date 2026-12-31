import { shownTitle } from "./terms.js";

// Hash routes. A call's URL is #/sessions/{id}/call/{exchangeId} (spec 017 AC5).
import { normalizeKind, normalizeSource } from "./filters.js";
import { RANGES } from "./range.js";

const enc = encodeURIComponent;

// Q_MAX_BYTES is the longest search text the server accepts (UTF-8 bytes).
export const Q_MAX_BYTES = 200;

// capQuery cuts search text to Q_MAX_BYTES of UTF-8, on a code point boundary so no
// character is split. It is the one place text becomes q, whether typed or read from the URL.
export function capQuery(text) {
  const utf8 = new TextEncoder();
  let bytes = 0;
  let out = "";
  for (const ch of String(text || "")) {
    bytes += utf8.encode(ch).length;
    if (bytes > Q_MAX_BYTES) break;
    out += ch;
  }
  return out;
}

// readPage reads the list's page number from the URL: a positive integer, else page 1.
function readPage(text) {
  return /^[0-9]+$/.test(text || "") && Number(text) >= 1 && Number.isSafeInteger(Number(text)) ? Number(text) : 1;
}

// source is the list's picked source (076) as a route holds it: left out when it is all.
const source = (p) => (normalizeSource(p.get("source")) ? { source: p.get("source") } : {});

// parseRoute turns a location hash into { name, id?, call? }; anything else is "unknown".
export function parseRoute(hash) {
  const h = hash || "#/";
  try {
    if (h === "#/" || h === "#") return { name: "sessions", kind: "all", q: "", account: "", page: 1 };
    // the list's state is in the hash query: #/?kind=active&q=some%20text&account=work&source=app&page=3 (spec 029, 064, 076)
    if (h.startsWith("#/?")) {
      const p = new URLSearchParams(h.slice(3));
      return { name: "sessions", kind: normalizeKind(p.get("kind")), q: capQuery(p.get("q")), account: p.get("account") || "", page: readPage(p.get("page")), ...source(p) };
    }
    // the Files page (spec 070): #/files?range=30d&q=api and one file's #/files/<path>
    if (h === "#/files" || h.startsWith("#/files?") || h.startsWith("#/files/")) {
      const [at, query = ""] = h.split("?");
      const p = new URLSearchParams(query);
      return { name: "files", path: decodeURIComponent(at.slice(8)), q: capQuery(p.get("q")), range: RANGES.includes(p.get("range")) ? p.get("range") : "30d" };
    }
    if (h === "#/ungrouped") return { name: "ungrouped" };
    if (h === "#/settings") return { name: "settings" };
    if (h === "#/help") return { name: "help" };
    if (h === "#/effects/unassigned") return { name: "unassigned" };
    if (h.startsWith("#/exchanges/")) {
      // #/exchanges/{id}/headers lands on the page's headers (research D43)
      const rest = h.slice(12);
      if (rest.endsWith("/headers")) return { name: "exchange", id: decodeURIComponent(rest.slice(0, -8)), focus: "headers" };
      return { name: "exchange", id: decodeURIComponent(rest) };
    }
    if (h.startsWith("#/sessions/")) {
      const rest = h.slice(11);
      const i = rest.indexOf("/call/");
      if (i < 0) return { name: "session", id: decodeURIComponent(rest), call: null };
      return { name: "session", id: decodeURIComponent(rest.slice(0, i)), call: decodeURIComponent(rest.slice(i + 6)) };
    }
  } catch {
    // malformed escape: fall through
  }
  return { name: "unknown" };
}

// buildRoute is the inverse of parseRoute.
export function buildRoute(r) {
  switch (r.name) {
    case "sessions": {
      // kind is left out when all, q, account and source when empty, page when 1
      const parts = [];
      const kind = normalizeKind(r.kind);
      if (kind !== "all") parts.push(`kind=${enc(kind)}`);
      if (r.q) parts.push(`q=${enc(r.q)}`);
      if (r.account) parts.push(`account=${enc(r.account)}`);
      if (normalizeSource(r.source)) parts.push(`source=${r.source}`);
      if (readPage(String(r.page)) > 1) parts.push(`page=${readPage(String(r.page))}`);
      return parts.length ? `#/?${parts.join("&")}` : "#/";
    }
    case "files": {
      const parts = [];
      if (r.range && r.range !== "30d") parts.push(`range=${enc(r.range)}`);
      if (r.q) parts.push(`q=${enc(r.q)}`);
      return `#/files${r.path ? `/${enc(r.path)}` : ""}${parts.length ? `?${parts.join("&")}` : ""}`;
    }
    case "ungrouped":
      return "#/ungrouped";
    case "settings":
      return "#/settings";
    case "help":
      return "#/help";
    case "unassigned":
      return "#/effects/unassigned";
    case "exchange":
      return `#/exchanges/${enc(r.id)}${r.focus === "headers" ? "/headers" : ""}`;
    case "session":
      return r.call ? `#/sessions/${enc(r.id)}/call/${enc(r.call)}` : `#/sessions/${enc(r.id)}`;
    default:
      return "#/";
  }
}

// breadcrumb is the way back a page's title row starts with (crumbs in parts.js draws it): the
// links before the page's own heading, so no part repeats it. trail = { sessionId, sessionTitle }
// names the session a call belongs to; a call no session claims sits under the calls not tied to
// one (017 AC12). The pages of the top bar have none.
export function breadcrumb(route, trail = null) {
  const root = { text: "Sessions", href: "#/" };
  switch (route.name) {
    case "session":
    case "ungrouped":
    case "unassigned":
      return [root];
    case "exchange":
      if (!trail) return [root];
      if (!trail.sessionId) return [root, { text: "Calls not tied to a session", href: "#/ungrouped" }];
      return [root, { text: shownTitle(trail.sessionTitle) || "Session", href: `#/sessions/${encodeURIComponent(trail.sessionId)}` }];
    default:
      return [];
  }
}
