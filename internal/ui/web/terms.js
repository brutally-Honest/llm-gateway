// The one source of the plain-word help for on-screen jargon (spec 051 AC5, AC6). The hover
// titles and the header's Legend dialog both read this map, so they cannot drift. The wording
// follows docs/ui.md and the match states in docs/clients/*-hooks.md.

export const TERMS = {
  "hooks-only": {
    label: "hooks only",
    text: "Known only from hook events: no model calls were captured for this session.",
  },
  "seen-by-hooks": {
    label: "Seen by hooks only",
    text: "Tool calls that hook events reported but that no captured model call asked for.",
  },
  "turn-hooks-only": {
    label: "hooks only (a turn)",
    text: "A turn known only from hook events: no model call was captured, so it has no duration.",
  },
  unmatched: {
    label: "? unmatched",
    text: "A hook event names a tool call the gateway did not capture, for example because the exchange was not stored yet.",
  },
  "no-hooks": {
    label: "– no hooks",
    text: "The session has no hook events at all. This does not mean the tool did not run.",
  },
  unassigned: {
    label: "Unassigned connections",
    text: "Connections through the gateway's proxy that could not be linked to one session.",
  },
};

// termHelp is a term's one-line explanation; "" for a key with none.
export const termHelp = (key) => (TERMS[key] ? TERMS[key].text : "");

// chipTitle is the hover for a tool call's state mark: its word and, for the chips that need
// it (? unmatched, - no hooks), the plain explanation. "" for a chip with no help, so the mark
// keeps no title of its own.
export function chipTitle(l) {
  const help = l && (l.chip === "unmatched" || l.chip === "no-hooks") ? termHelp(l.chip) : "";
  if (!help) return "";
  const word = l.state && l.state.word ? `${l.state.word}: ` : "";
  return `${word}${help}`;
}
