// copyButton is an icon button that copies getText() to the clipboard (027 C4). The icon is
// drawn by the stylesheet from data-state; its label and tooltip say "Copy", then "Copied"
// or "Copy failed" for a moment.
export function copyButton(getText) {
  const b = document.createElement("button");
  b.type = "button";
  b.className = "copy";
  const say = (state, word) => {
    b.dataset.state = state;
    b.title = word;
    b.setAttribute("aria-label", word);
  };
  say("idle", "Copy");
  b.addEventListener("click", async () => {
    try {
      await globalThis.navigator.clipboard.writeText(getText());
      say("copied", "Copied");
    } catch {
      say("failed", "Copy failed");
    }
    setTimeout(() => say("idle", "Copy"), 1500);
  });
  return b;
}
