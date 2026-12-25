import { button, bytes, el } from "./fmt.js";
import { copyButton } from "./tool-card.js";

// A `!` command the user ran (spec 070): its turn's body and its line in the Commands tab.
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

// yoursNodes is the Commands tab's "You ran" part; showTurn(n) opens a command's turn.
export function yoursNodes(list, showTurn) {
  const ul = el("ul", "rows");
  for (const c of list) {
    const li = el("li");
    const b = button("row", undefined, () => showTurn && showTurn(c.turn));
    const ic = el("span", "ic", "!");
    ic.setAttribute("aria-hidden", "true");
    const t1 = el("span", "t1");
    t1.append(el("code", "", c.text));
    const first = String(c.stdout || c.stderr || "").trim().split("\n")[0];
    b.append(ic, t1, el("span", "r", "not reported"), el("span", "t2", [`turn ${c.turn}`, first].filter(Boolean).join(" · ")));
    b.title = c.text;
    li.append(b);
    ul.append(li);
  }
  return [el("h3", "", `You ran · ${list.length}`), ul];
}
