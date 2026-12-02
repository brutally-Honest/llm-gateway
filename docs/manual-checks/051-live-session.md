# 051: Live session page stops jumping, manual check

Covers #31 (spec 051 AC16, AC17). While a session is live, the summary card, its Time and
Context tiles, the "Needs a look" list and the running turn's header are updated in place:
they do not vanish and come back, and the page does not shift. In Chrome, on a session that
is running.

## Setup

1. Use the installed gateway only for reading, or a throwaway one as in
   [040](040-incremental-live-updates.md). Open a session that is active and producing
   calls (start a Claude Code run that keeps working for at least a minute) at
   `#/sessions/<id>`.

2. Scroll so the top of the page is in view (the newest turn is first).

## Steps

1. Open the browser console on the session page and paste this. It sums layout-shift
   entries that were not caused by your own input, and counts summary cards and turn
   chapters that were removed from the page:

   ```js
   (() => {
     let cls = 0, worst = 0, removed = 0;
     new PerformanceObserver((list) => {
       for (const e of list.getEntries()) {
         if (e.hadRecentInput) continue;
         cls += e.value;
         worst = Math.max(worst, e.value);
       }
     }).observe({ type: "layout-shift", buffered: false });
     new MutationObserver((muts) => {
       for (const m of muts) for (const n of m.removedNodes) {
         if (n.nodeType === 1 && n.matches && n.matches(".card.hero, .turn.chapter")) removed++;
       }
     }).observe(document.body, { childList: true, subtree: true });
     window.__shift = () => ({ cls: +cls.toFixed(4), worst: +worst.toFixed(4), removed });
     console.log("watching; call __shift() to read the score");
   })();
   ```

2. Mark the summary card: `window.__card = document.querySelector(".card.hero")`.

3. Let the session run for 60 seconds. Do not scroll, click or type while it does.

4. In the console run `__shift()` and `document.querySelector(".card.hero") === __card`.

5. Open the side calls (the `<details>` in the summary card's foot) and click a chip of the
   running turn, then wait for two more updates: both stay open, and the page does not
   scroll.

## Expected

- Cumulative layout shift below 0.01 over the 60 s.
- `removed` is 0: no summary card or turn chapter is removed.
- The comparison in step 4 is `true`.
- Needs a look, the Time and Context tiles and the running turn's header never blink.
- The opened side calls and chip stay open.

## Result

Before (2026-12-02, the installed gateway, a live session, 56 s of updates): cumulative
layout shift 0.0447, largest single shift 0.0433 (from `turn chapter` elements), 169
`.card.hero` or `.turn.chapter` elements removed and replaced, and a summary card marked
before an update was gone after it.

After: not yet measured. Record the score, the `removed` count, the date and the commit here.
