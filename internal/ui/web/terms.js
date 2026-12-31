// The one source of the words on screen (073 AC9, AC25): the Help page, every tooltip that
// explains a word or a mark, and the labels of the marks read this file, so they cannot drift.
// Each sentence says what the code does; docs/ui.md and docs/clients/ hold the details. No client
// is named here (internal/core/purity_test.go): a client's name comes from the server, setClients.

import { AT_LEAST_SAMPLE } from "./cost.js";

// clients are the clients that say what they are called: { id, name, command, tool_labels } of
// GET /api/clients.
let clients = [];
export function setClients(items) {
  clients = items || [];
}

// theClient is the one client there is to name, null when the server named none or several.
export const theClient = () => (clients.length === 1 ? clients[0] : null);

// toolLabel is what a table of tools calls a tool: a client's own word for it ("Subagent" for the
// tool that starts one), else its name.
export const toolLabel = (name) => clients.map((c) => (c.tool_labels || {})[name]).find(Boolean) || name;

// named says a sentence about "your coding agent" with the client's name, and leaves it as it is
// when there is no one name to say.
export function named(text) {
  const c = theClient();
  return c ? text.replace(/\b[Yy]our coding agent\b/g, () => c.name) : text;
}

// The words of the Help page's "Words", in its order.
const WORDS = {
  session: { label: "Session", text: "One conversation with your coding agent, from its start to its end." },
  prompt: { label: "Prompt", text: "What you typed." },
  turn: { label: "Turn", text: "A prompt, a ! command you ran or a finished background task, and everything done about it." },
  "model-call": { label: "Model call", text: "One request to the model. A turn often needs several." },
  "tool-call": { label: "Tool call", text: "One thing the agent did: read a file, run a command, fetch a page." },
  step: { label: "Step", text: "One model call of a turn, with the tool calls it asked for." },
  subagent: { label: "Subagent", text: "A helper that an agent started for one task. Its calls are kept apart from the main agent's." },
  "side-call": { label: "Side call", text: "A call the agent makes for itself, such as naming the session or shortening a long conversation. It counts in the cost." },
  terminal: { label: "Terminal", text: "A session in a terminal. Its calls pass through the gateway." },
  app: { label: "App", text: "A session in a desktop app's code tab. Its calls do not pass through the gateway: answers and tokens are read from the session file the agent writes, and network connections are not recorded." },
  rebuilt: { label: "Rebuilt", text: "A request of an app session, put together from the session file. It says what was sent, but is not the exact bytes: headers are not in it." },
  context: { label: "Context", text: "What the model was sent in a call, in tokens. It usually grows during a session." },
};

// The marks and colors, in the Help page's order. glyph and tone draw the chip.
const MARKS = {
  active: { label: "Active", glyph: "●", tone: "ok", text: "The session did something in the last 5 minutes." },
  failed: { label: "failed", glyph: "✗", tone: "bad", text: "A model call or a tool call failed." },
  check: { label: "to check", glyph: "!", tone: "warn", text: "Not a failure, but worth a look, such as a file that changed with no tool running, a change that can't be tied to one tool call, or a turn with no model calls. A secret is named by itself." },
  "no-model-calls": { label: "No model calls", glyph: "", tone: "", text: "Only the hooks reported it. The gateway saw no request to the model." },
  unmatched: { label: "unmatched", glyph: "?", tone: "", text: "A hook reported a tool call, but the gateway has no request that asked for it." },
  "no-hooks": { label: "no hooks", glyph: "–", tone: "", text: "The session sent no hook reports. The tool may still have run." },
};

// The Help page's "Cost and tokens".
const COST = {
  "api-cost": { label: "API-equivalent cost", text: "What the tokens would cost at the published API price. It is not your bill, and a subscription is not charged this way." },
  "at-least": { label: AT_LEAST_SAMPLE, text: "At least this much. Some calls had no price or no token count, or a reply was cut short." },
  "tokens-in-out": { label: "Tokens in, tokens out", text: "What was sent to the model, leaving out what went to or came from its cache, and what the model wrote. The Context tab also shows the cache tokens." },
  approx: { label: "≈0.4s", text: "The agent did not report how long it ran, so this was measured from outside. Waiting for your approval can be included." },
};

// The parts of "Where the time went", in the order the chart draws them.
const TIME = {
  "time-model": { label: "Model", text: "A model call was running." },
  "time-tools": { label: "Tools", text: "A tool was running and no model call was." },
  "time-waiting": { label: "Waiting", text: "The rest of the turn: approvals, hooks and your coding agent's own work." },
};

// Words that only a tooltip explains.
const HOVERS = {
  "tools-only-hooks": { label: "Reported only by the hooks", text: "Tool calls that the hooks reported and no recorded model call asked for." },
  "turn-no-calls": { label: "no model calls", text: "Only the hooks reported this turn, so the gateway does not know how long it took." },
  "not-tied": { label: "Not tied to a session", text: "The gateway recorded it, but could not tell which session it belongs to." },
  "own-traffic": { label: "The agent's own traffic", text: "Connections the coding agent makes for itself, not for a tool." },
  "not-reported": { label: "not reported", text: "The agent does not say when a ! command started, how long it ran or how it ended." },
};

export const TERMS = { ...WORDS, ...MARKS, ...COST, ...TIME, ...HOVERS };

// LOOK is the kinds of the server's "Needs a look" items (internal/timeline, LookKind): the word
// for one and for several, and which chip counts it: "bad" is a failure, "secret" says so by
// name, "warn" is the rest. A kind this page does not know counts with the rest.
export const LOOK = {
  secret_touched: { chip: "secret", one: "secret touched", many: "secrets touched" },
  secret_attempt: { chip: "secret", one: "tool call that named a secret file and did not go through", many: "tool calls that named a secret file and did not go through" },
  failed_tool: { chip: "bad", one: "tool call failed", many: "tool calls failed" },
  failed_call: { chip: "bad", one: "model call failed", many: "model calls failed" },
  outside_change: { chip: "warn", one: "file changed with no tool running", many: "files changed with no tool running" },
  unpinned: { chip: "warn", one: "group of changes that can't be tied to one tool call", many: "groups of changes that can't be tied to one tool call" },
  hooks_only_turn: { chip: "warn", one: "turn with no model calls", many: "turns with no model calls" },
  unmatched: { chip: "warn", one: "tool call that no recorded model call asked for", many: "tool calls that no recorded model call asked for" },
};

const terms = (map) => Object.keys(map);

// HELP is the Help page, section by section. A section has text (paragraphs), terms (keys of
// TERMS), keys ([keys, what they do]) or a mix; "`" in a text marks a command to type.
export const HELP = [
  { id: "how", title: "How it works", text: ["Your coding agent talks to the model through the gateway on this computer. The gateway passes everything on unchanged and keeps a copy. These pages show that copy, without the sign-in headers. The agent also reports each tool it runs, through its hooks."] },
  { id: "words", title: "Words", terms: terms(WORDS) },
  { id: "marks", title: "Marks and colors", terms: terms(MARKS) },
  { id: "cost", title: "Cost and tokens", terms: terms(COST) },
  { id: "time", title: "Where the time went", text: ["The bar on the Sessions page splits the time inside the turns that started in the range into three parts, which add up to all of it. Sessions that run side by side each count. The time between turns is not counted."], terms: terms(TIME) },
  { id: "missing", title: "What is not here", text: ["Sessions that do not go through the gateway are not recorded: those in a terminal opened before the install, in an IDE, or started while the gateway was not running. A desktop app's code sessions are recorded only if that was turned on at install. Secrets inside prompts and files are stored as they were sent. Nothing is uploaded."] },
  { id: "keyboard", title: "Keyboard", keys: [["/", "Jump to the search box, on Sessions and Files."], ["↑ ↓ then Enter", "Pick a session and open it."], ["j k", "Next and previous turn on a session page."], ["↑ ↓", "Previous and next call, while a call is open."], ["Esc", "Close a dialog or an open call, or leave a search box."], ["Backspace", "Go to Sessions, from any page but Sessions and a session."], ["?", "Open this page."]] },
  { id: "commands", title: "Commands", text: ["Is something missing? Run `gateway doctor` in a terminal. It checks the setup and says how to fix it.", "Most of what these pages show is also there as a command: run `gateway help`.", "How long data is kept is set on the Settings page, under Clean up, or in a terminal with gateway keep-days 30. A deleted session is gone for good: it goes whole, by its last activity, and cannot be brought back."] },
];

// termHelp is a term's explanation; "" for a key with none.
export const termHelp = (key) => (TERMS[key] ? named(TERMS[key].text) : "");

// shownTitle is a session's title in the page's words: the server names a session that only the
// hooks reported "Hooks only · <folder>".
export function shownTitle(title, client = "") {
  const t = String(title || "").replace(/^Hooks only(?= ·|$)/, "No model calls");
  // a session with no prompt and no folder is titled by its client's id
  return client && t.endsWith(` · ${client}`) ? t.slice(0, -client.length) + clientName(client) : t;
}

// SERVER_WORDS are the server's own phrases that the page says in other words. Each is matched whole
// and in its own place, so a name or a path with the same letters in it ("docs/sub-agent.md") stays.
const SERVER_WORDS = [
  [/^sub-agent(?= |$)/, () => "subagent"],
  [/ · sub-agent$/, () => " · subagent"],
  [/^Sub-agent(?= |$)/, () => "Subagent"],
  [/^first call of the sub-agent: /, () => "first call of the subagent: "],
  [/(?<=^| )(Turn \d+ has no model calls) captured(?=\.|$)/g, (_, said) => said],
  [/^No main-thread model calls were captured\.(?= |$)/, () => "The main agent has no model calls."],
  [/^Only side calls were captured: /, () => "Only side calls were recorded: "],
  [/^Nothing was captured for this session yet\.$/, () => "Nothing was recorded for this session yet."],
  [/ ran with no captured call asking for it$/, () => " ran, but no recorded model call asked for it"],
  [/not part of a thread's context$/, () => "not part of the agent's context"],
  [/ can't be pinned to one tool call$/, () => " can't be tied to one tool call"],
  [/(?<=^| · )(\d+ effects?) not pinned to one call$/, (_, effects) => `${effects} not tied to one call`],
];

// agentName is a subagent's name. The client gave it, so it stays as it is; only the server's word
// for one without a name is the page's. subagentNamed puts what it is before it, once: the server
// calls one without a name "Subagent 3f2a".
export const agentName = (name) => (name === "sub-agent" ? "subagent" : String(name || ""));
export const subagentNamed = (name, what = "subagent") => (name && name !== "sub-agent" ? `${what} ${name.replace(/^Subagent (?=[0-9a-z]{1,4}$)/, "")}` : what);

// ownTraffic is the server's label of a connection in the page's words: whose own traffic it was.
export function ownTraffic(label) {
  const m = /^⚙ harness(?: · (.+))?$/.exec(label || "");
  return m ? `⚙ ${m[1] ? clientName(m[1]) : "the agent"}'s own traffic` : label || "";
}

// worded puts a fixed sentence or label of the server's in the page's words.
export const worded = (text) => SERVER_WORDS.reduce((s, [from, to]) => s.replace(from, to), String(text || ""));

// clientName is a client's name; of one the server does not name, its id as people write a name:
// "some-client" is "Some Client".
export const clientName = (id) => (clients.find((c) => c.id === id) || {}).name || String(id || "").split("-").map((w) => w.charAt(0).toUpperCase() + w.slice(1)).join(" ");

// chipTitle is the hover for a tool call's state mark: its word and, for the marks that need
// it (? unmatched, – no hooks), the explanation. "" for a mark with no help.
export function chipTitle(l) {
  const help = l && (l.chip === "unmatched" || l.chip === "no-hooks") ? termHelp(l.chip) : "";
  if (!help) return "";
  const word = l.state && l.state.word ? `${l.state.word}: ` : "";
  return `${word}${help}`;
}
