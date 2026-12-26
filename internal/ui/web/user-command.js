import { bytes, el } from "./fmt.js";
import { copyButton } from "./tool-card.js";

// A `!` command the user ran (spec 070): its turn's body.
// The client sends the command and its output only, so exit code and time are never known.

function output(label, text, cls = "") {
  const box = el("div", `cmd-out ${cls}`.trim());
  box.append(el("span", "l", label), el("pre", "", text));
  return box;
}

// userCommandNode is what a command turn shows, or null for any other turn.
export function userCommandNode(t) {
  const c = t && t.command;
  if (!c) return null;
  const box = el("section", "usercmd");
  const head = el("div", "cmd-head");
  head.append(el("code", "", `! ${c.text}`), copyButton(() => c.text));
  box.append(head);
  if (c.stdout) box.append(output("Output", c.stdout));
  if (c.stderr) box.append(output("Errors", c.stderr, "err"));
  if (!c.stdout && !c.stderr) box.append(el("p", "muted small", "No output."));
  if (c.omitted_bytes) box.append(el("p", "muted small", `${bytes(c.omitted_bytes)} of this command are not shown here. The stored request is complete: open the call’s details to read it.`));
  const facts = ["Exit code: not reported", "Time: not reported"];
  if (c.waited) facts.push("It reached the agent together with what you typed next");
  box.append(el("p", "muted small cmd-facts", facts.join(" · ")));
  return box;
}
