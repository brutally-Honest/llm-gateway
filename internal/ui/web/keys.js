// The shortcut reducer: which key does what on which page. Pure: the page feeds it keyboard
// events. The Help page lists the shortcuts (HELP in terms.js); on the session page every action
// is also a button or a link (spec 016 AC13, Q4).

// keyLevel is the set of shortcuts that works on a page: the list's, the session page's, an open
// call's, or, everywhere else, one way out (E17).
export function keyLevel(route) {
  if (route.name === "sessions") return "SESSIONS";
  if (route.name === "session") return route.call ? "CALL" : "TURNS";
  return "BACK";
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
  const set = keyLevel(route);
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
