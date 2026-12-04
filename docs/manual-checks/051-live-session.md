# 051: Live session page stops jumping, manual check

Covers #31 (spec 051 AC16, AC17, AC23, AC24, AC25). While a session is live, the summary
card, its Time and Context tiles, the "Needs a look" list and the running turn's header are
updated in place: they do not vanish and come back, and the page does not shift. The "Needs
a look" box holds still while a turn runs, and the running clocks keep ticking. In Chrome,
on a session that is running.

## Setup

1. Use the installed gateway only for reading, or a throwaway one as in
   [040](040-incremental-live-updates.md), built from this branch.

2. Size the Chrome window to 900 px wide (DevTools device toolbar off; check
   `window.innerWidth` in the console reads about 900).

3. Start a Claude Code task that keeps working for more than 60 s and ends with a long
   final answer: several tool calls (Bash, Read), then a long written reply. Open its
   session at `#/sessions/<id>` as soon as it appears.

4. Scroll so the top of the page is in view (the newest turn is first).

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

3. Let the session run for 60 seconds while the task is still working. Do not touch the
   page while it does: no scroll, click, key or mouse wheel, and keep the pointer off the
   window.

4. In the console run `__shift()` and `document.querySelector(".card.hero") === __card`.

5. During the same 60 s, watch the "Needs a look" box. It shows "Nothing so far" (or the
   items it had when the turn started) and does not appear, grow or vanish. A tool whose
   call is still on its way shows "… pending" in the turn, not "? unmatched".

6. During the final answer, watch the running turn's clock and the Time tile: both go up
   about once a second though no new call is stored, and nothing on the page moves when
   they do.

7. When the turn ends, the box shows what needs a look, if anything, and the clocks stop
   on the server's numbers.

8. Open the side calls (the `<details>` in the summary card's foot) and click a chip of the
   running turn, then wait for two more updates: both stay open, and the page does not
   scroll.

## Expected

- Cumulative layout shift below 0.01 over the 60 s, at 900 px, during the task.
- `removed` is 0: no summary card or turn chapter is removed.
- The comparison in step 4 is `true`.
- Needs a look, the Time and Context tiles and the running turn's header never blink.
- No "ran with no captured call asking for it" item appears while the turn runs.
- The clocks tick during the final answer and never go back.
- The opened side calls and chip stay open.

## Result

Before (2026-12-02, the installed gateway, a live session, 56 s of updates): cumulative
layout shift 0.0447, largest single shift 0.0433 (from `turn chapter` elements), 169
`.card.hero` or `.turn.chapter` elements removed and replaced, and a summary card marked
before an update was gone after it.

First after (2026-12-04, the human, branch build installed as the service, 900 px, a task
over 60 s): **failed**, cumulative layout shift 0.4719 (target below 0.01). Cause, from a
screen recording: "Needs a look" appeared and vanished about 3 times in 2 minutes, each time
with one "<tool> … with no captured call asking for it" item (a Bash, then two Reads),
pushing the page down and back up. A tool's hook arrives before the capture worker stores
the call that asked for it (research D32). Also seen: the running turn's clock sat at 38s
and the session's Time at 53s for over a minute during a long final answer (D34).

Second after, on the rework (D32, D33, D34): **passed** (2026-12-04, the human, rebuilt
branch build at `58967fe`, 900 px): cumulative layout shift 0.0005 over 60 s during a
running turn. The "Needs a look" box stayed put, and the clocks ticked.
