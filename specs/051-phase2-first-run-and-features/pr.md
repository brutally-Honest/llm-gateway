# feat: phase-2 quick wins — first run and features (051)

Spec: `specs/051-phase2-first-run-and-features/spec.md`

One PR for the whole phase, one commit per item (D1). `make verify` passes after each wave
and at the end. `govulncheck@v1.10.0 ./...` reports no vulnerabilities.

| Commit | Item |
|---|---|
| `docs(docs): lead install docs with the source build` | #5 |
| `feat(ui): guide the empty sessions page through a first run` | #4 (F1) |
| `feat(ui): explain on-screen jargon in plain words and add a legend` | #13 (F8) |
| `feat(server): add gateway export to write one session as markdown` | #26 (F6) |
| `feat(ui): add 7 and 30 day ranges to the sessions tiles` | #22 (F2) |
| `fix(ui): keep space below sideways scrollbars in cards` | #32 |
| `fix(ui): patch the live session page in place instead of rebuilding it` | #31 |
| `feat(install): record claude runs that miss the gateway` | #24 (F5) |
| `docs(spec): reopen 051 after the #31 and #32 manual checks failed` | #31, #32 |
| `fix(timeline): keep a running turn's hook-only tools pending` | #31 rework |
| `fix(ui): hold the needs-a-look box still while a turn runs` | #31 rework |
| `fix(ui): tick a running turn's clocks between live updates` | #31 rework |
| `fix(ui): fade the bottom edge of boxes that scroll up and down` | #32 rework |
| `test(server): read the task-notice session both settled and live` | #31 rework |
| `fix(ui): show the scroll fade only while a box overflows` | #32 re-check fix |
| `fix(ui): hold a running turn's items back in the sessions list too` | #31 follow-up |
| `test(ui): drive the scroll fade through its resize and change observers` | #32 re-check fix |

#31 and #32 failed the human's manual checks on the branch build and were reworked in new
commits on top; the earlier commits are unchanged. On the re-check #31 passed. #32's scroll
boxes were fine except that the fade band also drew on boxes that fit, a one-line prompt or
a sessions list of one or two rows; that is fixed (D38, D40), and the human checked it on
the branch build (900 px, light and dark).

`internal/core/` is unchanged. #24 changes the Claude Code shell function in
`internal/clients/claudecode/` and the client-neutral installer.

## Acceptance criteria

| AC | Evidence |
|---|---|
| AC1 (#5) | README.md and docs/getting-started.md lead with `make build && ./bin/gateway install`; the curl line is labelled "after the first release" (docs review) |
| AC2 (#4) | `emptyStoreShowsStepsHealthLineAndDoctorPointer`, `emptyStoreSaysDegradedWithLostCount`, `emptyStoreWithUngroupedCallsSaysSoInTheLine` (empty-page.test.js); docs/manual-checks/051-first-run.md |
| AC3 (#4) | `filteredToNothingKeepsItsClearButtonNotTheGuide` |
| AC4 (#4) | `emptyStoreWhenHealthFailsStillShowsStepsAndNeverThrows`, `calls-seen note stays when the health check fails` |
| AC5 (#13) | `realToolMarksForUnmatchedAndNoHooksHoverWithTheMapsWords`, `sessionsPageLabelsCarryTheirHelp`, `sessionPageTurnLabelAndHooksFoldCarryTheirHelp` (legend.test.js) |
| AC6 (#13) | `legendDialogListsEveryTermAndClosesWithItsButton`, `legendIsTheSameOnEveryPage` |
| AC7 (#26) | `TestExport_MatchesTheSessionView` (turns, every tool line counted, changed files, sites), `TestSessionView_EqualsTheServedView`, `TestMarkdown_MatchesView`, `TestExport_WritesMarkdownToStdout`, `TestExport_WorksWhileStoreIsOpenForWrite`, `TestMarkdown_CostKnownAndUnknown` |
| AC8 (#26) | `TestExport_UnknownSessionExits1NamingIt`, `TestExport_UnknownSessionLeavesNoFile` |
| AC9 (#26) | `TestExport_OutputFileIs0600AndNeverOverwritten` |
| AC10 (#26) | `TestMarkdown_OpensWithSecretsWarning` |
| AC11 (#22) | `TestTodayDaily_SpringForwardBucketsStartAtLocalMidnight`, `TestTodayDaily_FallBackDayHas25Hours`, `TestTodayDaily_SessionsFromCallsAndHooks`, `rangeSinceIsLocalMidnightOfTheFirstDay`, `rangeSinceCountsCalendarDaysAcrossDst` |
| AC12 (#22) | Measured on a copy of a real 6,117-call store (research.md, Notes #22): 30 days in 71 ms warm, 1.95 s on the first request after a restart, inside the D13 limits (250 ms / 2.5 s); docs/manual-checks/051-cost-over-time.md |
| AC13 (#22) | `TestTodayDaily_UnpricedModelIsUnknownNotAnError` |
| AC14 (#22) | `pickedRangeSurvivesAReload`, `rangeStorageFailuresFallBackToToday` |
| AC15 (#32) | Kept after the rework (D36): code blocks, wide tables and the sessions list really scroll sideways. docs/manual-checks/051-scrollbar-spacing.md checks 2 and 4 — **after screenshots still to take** |
| AC16 (#31) | Before: CLS 0.0447 over 56 s (research.md, Notes #31). First after, **failed**: CLS 0.4719 over 60 s at 900 px during a task over 60 s (the human, 2026-12-04; cause in D32). **Second after, on the rework: passed**, CLS 0.0005 over 60 s during a running turn at 900 px (the human, 2026-12-04, rebuilt branch build; docs/manual-checks/051-live-session.md) |
| AC17 (#31) | `liveUpdateKeepsSummaryCardTilesAndNeedsLookNodes`, `liveUpdateKeepsTheRunningTurnsBoxAndHeader`, `liveUpdateKeepsAnOpenChipAndFocusInTheRunningTurn`, `activeSessionReservesTheMoreLine` (live-stable.test.js) |
| AC18 (#24) | `TestShellFuncRecordsUncapturedRun` (real bash and zsh, with and without `set -e`, a path with a quote and a space; file 0600, folder 0700) |
| AC19 (#24) | `TestShellFuncUnwritableRecord` (bash and zsh: Claude Code starts, nothing extra printed) |
| AC20 (#24) | `TestDoctorUncapturedRuns` (gateway up: since its start; gateway down: every line, said so; old install: no check). **Manual check passed** (the human, 2026-12-04, branch build as the service): with the service stopped, `claude` started through the fallback, and `gateway doctor` and the UI both showed "1 run not captured: the gateway was down" |
| AC21 (#24) | `TestUncaptured_CountsSinceAndSaysWhenUnknown`, `tilesShowTheUncapturedLineOnlyWhenThereAreRuns`, `uncapturedTextSaysNothingUnlessKnownAndAboveZero`; the same manual check as AC20 |
| AC22 (#32) | **Reworked after a failed manual check** (D35). `everyVerticalScrollBoxIsKnown`, `eachScrollBoxEndsInAFadingBand`, `theBandFadesToTheBoxBackground`, `uncappedBoxesHaveNoBand` (scroll-ends.test.js); headless Chrome at 900 px, light and dark (research D35). Re-check (the human, 2026-12-04): scroll boxes fine, but the band also drew on boxes that fit; fixed in D38/D40: `aBoxThatFitsHasNoBand`, `aBoxThatOverflowsHasABandUntilItsEnd`, `aBoxThatStopsOverflowingLosesItsBand`, `scrollingABoxUpdatesItsBandOncePerFrame`, `theScriptWatchesTheBoxesTheStylesheetBands`, `theBandFollowsContentAddedAndRemoved`, `aBoxAddedLaterIsWatched` (fade.test.js); headless Chrome, a one-line prompt and a two-row sessions list show no band. **Fade band checked by the human** on the branch build (2026-12-04, 900 px, light and dark): no band on the Active / Hooks only sessions list or on a one-line prompt; a long final answer fades at the bottom and the band clears at the scroll end |
| AC23 (#31) | `TestView_HookBeforeItsCallIsNotUnmatchedWhileTurnRuns`, `TestView_RunningTurnWithNoCallYetIsNotHooksOnlyItem`, `TestView_HookWithNoCallIsUnmatchedOnceTurnEnds`, `TestView_FinishedTurnUnmatchedListedWhileActive` (internal/timeline/look_race_test.go); end to end, `TestRun_TaskNotificationsStayWithTheirCalls` (live page and live sessions list, D37, D39); `TestView_SettledViewNamesItemsARunningTurnHolds`, `TestWithoutHeld` (the list holds the same items back, D39) |
| AC24 (#31) | `activeSessionWithNothingToLookAtKeepsTheBoxPlace`, `needsLookChangesWaitForTheRunningTurnToEnd`, `aPageOpenedMidTurnShowsTheItemsItWasSent`, `endedSessionWithNothingToLookAtHasNoBox` (live-stable.test.js); manual check passed: the box stayed put (the human, 2026-12-04) |
| AC25 (#31) | `runningTurnClocksTickWithoutNewData`, `finishedTurnClocksDoNotTick` (live-stable.test.js); manual check passed: the clocks ticked (the human, 2026-12-04) |

## Deviations from the spec

- **#4 step 2 wording (D16).** The page says "Run your LLM client (after `gateway install`
  points it here)", not "run `claude`". The UI must not name a client (purity test). The
  docs and the manual check name `claude`.
- **#13 has six Legend terms, not five (D17).** "hooks only" on a session and on a turn mean
  different things, so each gets its own line.
- **#22 adds no time index (D12).** Measured: the time goes to reading each call's usage, not
  to the missing index. The batching fix is on the roadmap's speed list.
- **#24 path handling changed from the plan (D8, D9).** Install resolves the record's path
  once and writes it into the shell block, the service's `-uncaptured-runs` flag and
  install-state.json. Existing installs get it on their next `gateway install`.
- **AC15 and AC16 still need a manual check (D30).** The after numbers need a live session in
  Chrome through a second gateway, so they are left to the human.
- **#31 and #32 were reworked after failed manual checks (D31).** #31's first fix kept the
  DOM nodes, but the "Needs a look" content itself came and went, because of a race
  between hook events and the capture worker (D32). #32's first fix addressed sideways
  scrollbars, while the fault seen at 900 px was half-cut lines in vertically scrolling
  boxes (D35). The sideways spacing is kept (D36).
- **#31 adds one field to the session view (D34).** Each turn says whether it is `running`.
  The spec's non-goal said the view would not change. The page needs the field because a
  hooks-only running turn has no end mark.
- **A running turn's hook-only tools show as pending, not unmatched (D32).** In the session
  view only; `/api/timeline` still says `unmatched`. A tool that still matches no call
  after the turn ends, or after the session goes inactive, is unmatched as before.
- **The "Needs a look" box holds its list while a turn runs (D33).** A failed tool shows in
  its turn at once, but in the box only when the turn ends.
- **The sessions list holds the same items back while a session is active (D39).** Its
  cached memo names them and the row leaves them out, so its count matches the session
  page mid-turn.
- **The scroll fade needs a small script (D38).** `fade.js` marks a box that overflows and
  is not at its end, using ResizeObserver and MutationObserver, with no polling. Without
  the script no band shows, which is the look from before 051.
