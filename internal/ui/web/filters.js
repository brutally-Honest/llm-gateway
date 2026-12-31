// The list's filter kinds. The server filters and searches (GET /api/sessions takes kind and
// q, spec 029); the browser only names the kinds and reads one back from the URL.

export const FILTERS = ["all", "look", "active", "hooks"];

// normalizeKind reads a kind from the URL: an unknown or empty one is "all".
export function normalizeKind(k) {
  return FILTERS.includes(k) ? k : "all";
}

// SOURCES are the picks of where sessions ran (076): "" is all of them.
export const SOURCES = ["", "terminal", "app"];
export const SOURCE_LABELS = { "": "All", terminal: "Terminal", app: "App" };

// normalizeSource reads a source from the URL: an unknown or empty one is "", all.
export function normalizeSource(s) {
  return SOURCES.includes(s) ? s : "";
}
