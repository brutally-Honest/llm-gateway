// The shortcut reducer: which key does what on which page. Pure: the page feeds it keyboard
// events. The Help page lists the shortcuts (HELP in terms.js).
export const SHORTCUTS = {
  SESSIONS: [["↑/↓", "select"], ["Enter", "open"], ["/", "filter"]],
  // The session page has no key bar (spec 016 AC13, Q4): j/k step through turns, the tabs
  // take arrow keys, Esc closes a dialog or the call details, and every action is a button
  // or link reachable by Tab and Enter.
  TURNS: [],
  CALL: [],
  // #/ungrouped and #/exchanges/{id}: level SESSIONS, no position, one way out (E17)
  BACK: [["Backspace", "Sessions"]],
};

// keyLevel names the level a route is at and which shortcut set works there.
export function keyLevel(route) {
  switch (route.name) {
    case "sessions":
      return { level: "SESSIONS", set: "SESSIONS", noun: "session" };
    case "session":
      return route.call ? { level: "CALL", set: "CALL", noun: "call #" } : { level: "TURNS", set: "TURNS", noun: "turn" };
    default:
      return { level: "SESSIONS", set: "BACK", noun: "" };
  }
}

// keyBar returns { level, position, shortcuts }; pos is { index, total } or null. A level
// with no shortcuts has no bar: level is "".
export function keyBar(route, pos) {
  const { level, set, noun } = keyLevel(route);
  if (SHORTCUTS[set].length === 0) return { level: "", position: "", shortcuts: [] };
  let position = "";
  if (noun && pos && pos.total > 0) {
    position = noun.endsWith("#") ? `${noun}${pos.index}/${pos.total}` : `${noun} ${pos.index}/${pos.total}`;
  }
  return { level, position, shortcuts: SHORTCUTS[set].map(([key, label]) => ({ key, label })) };
}

// isTextInput says whether an element takes typed text (shortcuts must not fire there).
export function isTextInput(node) {
  if (!node) return false;
  const tag = String(node.tagName || "").toUpperCase();
  if (tag === "TEXTAREA" || tag === "SELECT") return true;
  if (tag === "INPUT") return !["button", "checkbox", "radio", "submit", "reset"].includes(String(node.type || "text").toLowerCase());
  return Boolean(node.isContentEditable);
}

// handleKey maps a keyboard event ({ key, ctrlKey, metaKey, altKey, inInput }) to an action
// or null. In a text input only Esc acts: it leaves the input.
export function handleKey(route, press) {
  if (press.ctrlKey || press.metaKey || press.altKey) return null;
  const k = press.key;
  if (press.inInput) return k === "Escape" ? { type: "leaveInput" } : null;
  if (k === "?") return { type: "help" };
  const { set } = keyLevel(route);
  if (set === "SESSIONS") {
    if (k === "ArrowUp") return { type: "select", delta: -1 };
    if (k === "ArrowDown") return { type: "select", delta: 1 };
    if (k === "Enter") return { type: "open" };
    if (k === "/") return { type: "filter" };
  } else if (set === "TURNS") {
    if (k === "j") return { type: "turn", delta: 1 };
    if (k === "k") return { type: "turn", delta: -1 };
  } else if (set === "CALL") {
    if (k === "ArrowUp") return { type: "call", delta: -1 };
    if (k === "ArrowDown") return { type: "call", delta: 1 };
    if (k === "Escape") return { type: "close" };
  } else if (k === "Backspace") {
    return { type: "toSessions" };
  } else if (k === "/" && route.name === "files" && !route.path) {
    return { type: "filter" };
  }
  return null;
}
