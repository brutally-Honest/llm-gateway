## What

Session pages no longer move while they load (spec [066](specs/066-page-shift/spec.md)).

**The bug.** The page drew its tabs and a loader at the top at once. The overview came with the data and pushed them down by 300 to 1,000 pixels, on every reload and every session opened from the list.

**The fix.**
- While the page waits, a card made of the overview's own parts holds its place: title, facts with the account, export button, the two tiles, "Needs a look" with one item, and the cost line.
- The tabs and the story are first drawn together with the real overview, so they are never pushed. Its height cannot be known before the data: "Needs a look" alone can be 0 to 715 px.
- When the answer comes within 0.2 s, no loader is drawn at all, so a fast page does not flash.
- "building session…" takes the place of "Loading the session…" instead of adding a line.
- Both fonts load with the stylesheet. Before, the turn list's times jumped 4 px when the monospace font came late.
- Found on the way: the "Nothing so far" row of a running session was 12 px taller than the first item that replaces it, so that item moved the page. It is now the same height.

Only the page changes: no API, store or `internal/core/` change, no new dependency.

## Layout shift, before and after

11 made-up sessions, dark and light, Lean and Stark (44 loads per width and column); 0 is no movement, 0.1 the usual limit for a good page.

| Width | Before | After | After, slow answer |
|---|---|---|---|
| 1400 px | up to 0.21 | 0 | 0 |
| 760 px | 0.26 to 0.42 | 0 | 0 |
| 420 px | 0.34 to 0.38 | 0 | 0 |

Also 0: opened from the list, a session still being built (504, then the answer), two running sessions with their live stream open for 6 s, an error, and a session that does not exist. Nothing covers the sticky header and nothing scrolls sideways.

## Acceptance criteria

| AC | Evidence |
|---|---|
| AC1 the held place | `aWaitingCardHoldsTheOverviewsPlace`; the parts' heights compared in `research.md` |
| AC2 nothing moves | the table above; `nothingDrawnWhileWaitingIsMovedByTheView`, `bothFontsLoadWithTheStylesheet`, `nothingSoFarIsAsTallAsAnItem` |
| AC3 no flash | `aFastAnswerDrawsNoLoader`; frame by frame, 0 frames with a loader on a fast load |
| AC4 "building session…" | `aWaitingCardHoldsTheOverviewsPlace`; the 504 run above |
| AC5 errors | `aFailedLoadLeavesNoWaitingCard`, `sessionPageShowsASkeletonUntilItsViewArrivesAndAnErrorReplacesIt` |
| AC6 screen readers | `aWaitingCardHoldsTheOverviewsPlace` |

Each test was checked against a planted mistake (tabs not hidden, a note on its own line, the card left after an error, no delay, the taller row) and failed as it should.

`sessionPageShowsLoadersUntilItsView` now expects "building session…" instead of, not above, "Loading the session…" (AC4).

## Known limits

- When the answer takes longer than 0.2 s, the overview's lower edge changes once as the content comes: 107 px shorter with nothing to look at, taller with several items. Nothing else is on screen below it, so nothing is pushed.
- The shift is measured by hand with headless Chrome. CI has no browser, so the web tests guard the causes, not the number.
- Measured in Chrome only.
