// The Files page (spec 070, #/files): the files changed in a range, and one file's history.
import { el } from "./fmt.js";

// createFilesPage builds the page. route is { q, range, path }; ctx is { getJSON, onRoute }.
export function createFilesPage(route, ctx = {}) {
  return { el: el("section", "page files-page"), apply() {} };
}
