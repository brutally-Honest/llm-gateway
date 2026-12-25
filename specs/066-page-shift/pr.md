## What

Session pages no longer move while they load, four fixes from a check on a Mac (spec [066](specs/066-page-shift/spec.md)): how dialogs close, the range switch, the spacing of the sessions page, and the live dot in Stark; and an older bug, tabs that stop loading.

### Session pages

**The bug.** The page drew its tabs and a loader at the top at once. The overview came with the data and pushed them down by 300 to 1,000 pixels, on every reload and every session opened from the list.

**The fix.**
- While the page waits, a card made of the overview's own parts holds its place: title, facts with the account, export button, the two tiles, "Needs a look" with one item, and the cost line.
- The tabs and the story are first drawn together with the real overview, so they are never pushed. Its height cannot be known before the data: "Needs a look" alone can be 0 to 715 px.
- When the answer comes within 0.2 s, no loader is drawn at all, so a fast page does not flash.
- "building session…" takes the place of "Loading the session…" instead of adding a line.
- Both fonts load with the stylesheet. Before, the turn list's times jumped 4 px when the monospace font came late.
- Found on the way: the "Nothing so far" row of a running session was 12 px taller than the first item that replaces it, so that item moved the page. It is now the same height.

### Dialogs

Every dialog now closes on its ×, on Esc and on a click outside it, and never on a click or a drag that touches the inside. The details of a tool call, a file or a site ignored a click outside; Settings, the Legend and the shortcuts had no ×. The ways out are written once, in `modal.js`.

### The sessions page

- **Range switch.** Today / 7 days / 30 days keeps the old numbers, under their own range's name, until the new ones arrive, then changes both in one step. The "runs not captured" line has a fixed place.
- **Cards.** That line kept empty columns open beside the cards, so on a machine with such runs they were 123 px wide with 400 px empty on the right, and "≥ $157.33" broke onto two lines. They now fill the width evenly: seven from 1280 px, 4 + 3 below, two in a row on a phone. A value never breaks.
- **Spacing.** 24 px above and below the filter row at every width. The invisible selection bar had a row of its own below about 1,320 px; it now fits on the filter row, and on a phone it stands at the window's bottom edge while something is selected.
- **Live dot.** Green in Stark too, the same as in Lean.

### Tabs that stop loading

After the page was left and opened again about ten times in one tab, every request waited for good. The browser keeps a page you leave for its Back button, with its live connection open, and allows six connections to one address. v1.1.0 has this too.

The page now closes its live connection when it is left. If Back shows it again, it connects again and reads its rows and numbers again, with the old ones on screen until then: a cleanup may have deleted some meanwhile, and no live event says so afterwards.

A hidden tab (another in front, or the window minimised) closes its live connection after 3 seconds, and connects and refreshes in place when it is seen again. So any number of tabs can be open; before, the seventh did not load.

| In a real Chrome | Before | After |
|---|---|---|
| 30 reloads | all requests finish | all requests finish |
| 30 times away and back | hangs at the 5th to 12th | all requests finish |
| 30 moves in the page | hangs after the above | all requests finish |
| 10 tabs on live pages, opened in front | hangs at the 5th to 7th | all requests finish |
| 30 switches between them | hangs | all requests finish; 2.6 s at worst while going through tabs quickly, else 0.1 s |

Only the page changes: no API, store or `internal/core/` change, no new dependency.

## Layout shift, before and after

11 made-up sessions, dark and light, Lean and Stark (44 loads per width and column); 0 is no movement, 0.1 the usual limit for a good page.

| Width | Before | After | After, slow answer |
|---|---|---|---|
| 1400 px | up to 0.21 | 0 | 0 |
| 760 px | 0.26 to 0.42 | 0 | 0 |
| 420 px | 0.34 to 0.38 | 0 | 0 |

| Range switch on the sessions page | Before | After |
|---|---|---|
| 1400 px | 0.015 to 0.031 | 0 |
| 760 px | 0.021 to 0.060 | 0 |
| 420 px | 0.027 to 0.154 | 0 |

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
| AC7, AC8 dialogs | `modal-close.test.js`: opens all ten and tries every way out, inside clicks and drags; 1,884 checks with real mouse and keys in Chrome |
| AC9 range switch | `aRangeSwitchKeepsNumbersAndWordsUntilTheAnswer`, `pickingARangeAsksForItsSinceAndDailyBucketsAndKeepsTheOldNumbersUntilItArrives`; the table above |
| AC10 the line's place | `theUncapturedLineSaysSoOnlyWhenThereAreRunsAndKeepsItsPlace` |
| AC11 cards | `theSevenCardsFillTheirRowsEvenly`; measured at eleven widths |
| AC12 spacing | `theSpaceAroundTheFilterRowIsEven`, `theListBoxHasAFixedHeightThatDoesNotDependOnItsContent`; ticking a row moves nothing at seven widths |
| AC13 live dot | `aRunningSessionsDotIsTheSameGreenInEveryStyle`, `allTextPairsMeet4_5InBothThemes` |
| AC14 one tab | `everyRequestFinishesAfterThirtyLoadsAndThirtyMovesInOneTab` (a model of a browser with six connections; the old code hangs in it at load 6), `aPausedStreamHoldsNothingAndOpensAgainOnce`; `docs/manual-checks/one-tab.mjs` in a real Chrome: 2,928 requests, all finished |
| AC15 Back | `aPageBroughtBackIsLiveAndReadsItsRowsAgain`, `aListShownAgainByBackKeepsItsRowsUntilTheNewOnesArrive`; in Chrome the scroll place stays and the shift is 0 |
| AC16 hidden tabs | `tenLiveTabsTakeTurnsAndEveryRequestOfTheOneInFrontFinishes`, `aTabOpenedInTheBackgroundConnectsWhenItIsFirstSeen`, `aHiddenTabClosesItsStreamAfterThreeSecondsAndReadsAgainWhenSeen`, `aPageOpenedWhileTheTabIsHiddenConnectsWhenItIsSeen`, `theUnassignedPageIsReadAgainInPlaceWhenTheTabIsSeen`, `aSessionDeletedWhileItsTabWasHiddenSaysNotFound`; `one-tab.mjs`; 48 returns in Chrome with changed data at three widths in four looks: shift 0, same rows in view |

Each test was checked against a planted mistake (tabs not hidden, a note on its own line, the card left after an error, no delay, the taller row) and failed as it should; the tests of AC7 to AC13 caught all 13 planted in them, those of AC14 and AC15 all 12, and those of AC16 all 16.

`sessionPageShowsLoadersUntilItsView` now expects "building session…" instead of, not above, "Loading the session…" (AC4).

## Known limits

- When the answer takes longer than 0.2 s, the overview's lower edge changes once as the content comes: 107 px shorter with nothing to look at, taller with several items. Nothing else is on screen below it, so nothing is pushed.
- The shift is measured by hand with headless Chrome. CI has no browser, so the web tests guard the causes, not the number.
- With scroll bars that are always shown, the 15 px strip at the window's edge beside a model call's panel does not close it. Esc, the × and the rest of the page do.
- Going through more than six tabs within 3 seconds makes the next one wait until the first has closed, up to about 4 s. Seven live pages in windows side by side, all in view, are still one too many. Both are in `docs/ui.md`.
- `make verify` and CI have no browser, so AC14 and AC16 are checked there against a model of one; the real Chrome check is a script run by hand.
- In Stark, the word "active" on a session page is still plain ink; only the list's dot was changed.
- Measured in Chrome only.
