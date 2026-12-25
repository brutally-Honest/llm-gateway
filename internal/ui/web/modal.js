import { button } from "./fmt.js";

// The ways out that every dialog shares (spec 066 AC7): its ×, Esc and a click outside it.
// They are built here once; a dialog brings only what closing means for it.

// closable gives dlg its ways out and returns { x, leave }: x is the × button, for the caller
// to put in the dialog's top, and leave() is what every way out runs. close closes the dialog.
// canClose() false keeps it open (a request is on its way): then every way out waits. name is
// what the × is called.
//
// A click outside is a press that both starts and ends outside the dialog's box, on the scrim:
// a button that covers the window behind the dialog's content. So a click on the dialog's own
// blank space is not one, and neither is a drag (selecting text, say) that starts inside and
// ends outside, or the other way round.
export function closable(dlg, { close, canClose = null, name = "Close" }) {
  const may = () => !canClose || canClose();
  const leave = () => {
    if (may()) close();
  };
  const x = button("x", "×", leave);
  x.setAttribute("aria-label", name);

  // inBox says whether a pointer event is within the dialog's own box
  const inBox = (e) => {
    if (!e || typeof dlg.getBoundingClientRect !== "function") return false;
    const r = dlg.getBoundingClientRect();
    return e.clientX >= r.left && e.clientX < r.right && e.clientY >= r.top && e.clientY < r.bottom;
  };
  let inside = false; // the press now held, or the last one, started inside
  const scrim = button("call-scrim", "", (e) => {
    const started = inside;
    inside = false;
    if (!started && !inBox(e)) leave();
  });
  scrim.setAttribute("aria-label", name);
  scrim.setAttribute("tabindex", "-1"); // the × and Esc do the same from the keyboard
  dlg.addEventListener("pointerdown", (e) => {
    inside = e.target !== scrim || inBox(e);
  }, true);

  // Esc: the browser asks to close a modal dialog with "cancel"; close() does it instead, so
  // every way out takes the same path. While canClose says wait the key is stopped as well:
  // Chrome lets a cancel event be refused only after a user gesture, and closes on a second Esc
  // whatever the page says.
  dlg.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && !may()) e.preventDefault();
  });
  dlg.addEventListener("cancel", (e) => {
    e.preventDefault();
    leave();
  });

  dlg.prepend(scrim);
  return { x, leave };
}
