// fade.js shows a scroll box's bottom band only when it means something (051 #32, D38):
// while the box's content overflows (scrollHeight > clientHeight) and the box is not
// scrolled to its end. The band itself is CSS (style.css, "::after" on these boxes); this
// file only sets or clears the "fades" class on them.

// FADE_SELECTOR is the boxes the stylesheet gives a band; fade.test.js keeps the two lists
// equal.
export const FADE_SELECTOR = "pre, .chapter .tx > .tx-b, .call-reply.is-capped .tx-b, .diff, .sessions-page > .sp-list, .files-box, .sp-costs > .sp-card-body";

// updateFade sets "fades" on el while its content overflows and is not scrolled to the end.
// One pixel of slack covers fractional sizes and scroll positions.
export function updateFade(el) {
  const over = el.scrollHeight > el.clientHeight + 1;
  const atEnd = el.scrollTop + el.clientHeight >= el.scrollHeight - 1;
  el.classList.toggle("fades", over && !atEnd);
}

// installFades keeps every box's class right for the page's lifetime: on scroll (listened
// to in the capture phase, since scroll does not bubble), when a box changes size, and when
// the page adds boxes or changes what is in them (a live update, "Show all"). Work is
// batched to one pass per frame, which reads the sizes once.
export function installFades(doc, { raf = (fn) => globalThis.requestAnimationFrame(fn) } = {}) {
  // a document with no events (the tests' stub) has nothing to watch
  if (!doc || typeof doc.addEventListener !== "function") return;
  const due = new Set();
  let queued = false;
  const flush = () => {
    queued = false;
    for (const el of due) updateFade(el);
    due.clear();
  };
  const mark = (el) => {
    if (!el) return;
    due.add(el);
    if (!queued) {
      queued = true;
      raf(flush);
    }
  };
  const boxOf = (n) => (n && typeof n.closest === "function" ? n.closest(FADE_SELECTOR) : null);

  doc.addEventListener("scroll", (e) => mark(boxOf(e.target)), { capture: true, passive: true });

  const RO = globalThis.ResizeObserver;
  const resized = RO ? new RO((entries) => entries.forEach((en) => mark(en.target))) : null;
  const watched = new WeakSet();
  const watch = (el) => {
    if (resized && !watched.has(el)) {
      watched.add(el);
      resized.observe(el);
    }
    mark(el);
  };
  const scan = (root) => {
    if (typeof root.matches === "function" && root.matches(FADE_SELECTOR)) watch(root);
    if (typeof root.querySelectorAll === "function") for (const el of root.querySelectorAll(FADE_SELECTOR)) watch(el);
  };
  scan(doc);

  const MO = globalThis.MutationObserver;
  if (MO && doc.body) {
    new MO((muts) => {
      for (const m of muts) {
        // text that changed inside a box changes its scroll height, not its size
        const at = m.target.nodeType === 1 ? m.target : m.target.parentElement;
        mark(boxOf(at));
        for (const n of m.addedNodes || []) if (n.nodeType === 1) scan(n);
      }
    }).observe(doc.body, { childList: true, subtree: true, characterData: true, attributes: true, attributeFilter: ["class"] });
  }
}
