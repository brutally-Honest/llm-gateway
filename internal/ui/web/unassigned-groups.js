import { bytes } from "./fmt.js";
import { clientName } from "./terms.js";

// Unassigned connections grouped by host and port (spec 060). The server groups, labels
// each group harness or not from the clients' attribution rules, and orders them; this file
// only decides what is visible and says what is hidden. All text goes in through
// textContent, so a hostile host is shown as text.

const DASH = "—";

// groupHost is a group's host and port as one label.
export function groupHost(g) {
  const host = g.host || DASH;
  return g.port ? `${host}:${g.port}` : host;
}

// groupKey names a group in a map.
export const groupKey = (g) => `${g.host}\u0000${g.port}`;

// groupBytes is a group's bytes each way.
export const groupBytes = (g) => `↑ ${bytes(g.up ?? null)} · ↓ ${bytes(g.down ?? null)}`;

// groupLabel is the label of a harness group; "" for any other.
export function groupLabel(g) {
  if (!g.harness) return "";
  return g.client ? `⚙ ${clientName(g.client)}'s own traffic` : "⚙ the agent's own traffic";
}

// visibleGroups is the groups the page shows: the ones that are not the agent's own traffic,
// in the server's order; or, when showHarness, every group ordered by the server's later keys
// alone (newest last seen, then most connections, then host, then port), so the groups just
// shown take their place among the rest instead of all trailing below the first page of rows
// (research D10a).
export function visibleGroups(data, showHarness) {
  const groups = (data && data.groups) || [];
  if (!showHarness) return groups.filter((g) => !g.harness);
  const at = (g) => Date.parse(g.last) || 0;
  return [...groups].sort(
    (a, b) => at(b) - at(a) || (b.count || 0) - (a.count || 0) || (a.host < b.host ? -1 : a.host > b.host ? 1 : 0) || (a.port || 0) - (b.port || 0),
  );
}

// hiddenCount is how many connections the page hides now.
export function hiddenCount(data, showHarness) {
  return showHarness || !data ? 0 : data.harness || 0;
}

// harnessWhose names whose own traffic the harness groups are.
function harnessWhose(data) {
  const clients = new Set();
  for (const g of data.groups || []) if (g.harness && g.client) clients.add(g.client);
  return clients.size === 1 ? `${clientName([...clients][0])}'s` : "the agent's";
}

function findToggle(node) {
  if (typeof node.className === "string" && node.className.split(" ").includes("unassigned-toggle")) return node;
  for (const c of node.children || []) {
    const f = c && typeof c === "object" ? findToggle(c) : null;
    if (f) return f;
  }
  return null;
}

// hiddenNote is the line that says how many harness connections there are and the button
// that shows or hides them; null when there are none. root is the stable box the views draw
// into, where the redrawn button takes the focus back. The flag is the app's, not saved.
export function hiddenNote(data, showHarness, onToggle, root) {
  const n = data && data.harness ? data.harness : 0;
  if (!n) return null;
  const p = document.createElement("p");
  p.className = "unassigned-hidden muted";
  const text = document.createElement("span");
  const word = n === 1 ? "connection" : "connections";
  text.textContent = `${n} ${word} from ${harnessWhose(data)} own traffic ${showHarness ? "shown" : "hidden"} `;
  const b = document.createElement("button");
  b.type = "button";
  b.className = "link-button unassigned-toggle";
  b.textContent = showHarness ? "Hide them" : "Show them";
  b.setAttribute("aria-pressed", String(Boolean(showHarness)));
  b.addEventListener("click", () => {
    if (!onToggle) return;
    onToggle(!showHarness);
    // the views redraw on the change; keep the keyboard on the button
    const again = root && findToggle(root);
    if (again && again.focus) again.focus();
  });
  p.append(text, b);
  return p;
}
