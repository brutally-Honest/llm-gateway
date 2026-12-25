// The "All history" link of a changed file in a session (spec 070): it opens the file's page.
import { el } from "./fmt.js";
import { buildRoute } from "./route.js";

// allHistoryLink is the link for a file's absolute path, or null when there is none to show.
export function allHistoryLink(path) {
  if (!path) return null;
  const a = el("a", "linkish small all-history", "All history");
  a.href = buildRoute({ name: "files", path, range: "30d", q: "" });
  a.setAttribute("aria-label", `All history of ${path}`);
  return a;
}
