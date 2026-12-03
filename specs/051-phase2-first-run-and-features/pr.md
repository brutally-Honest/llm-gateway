# feat: phase-2 quick wins — first run and features (051)

Spec: [specs/051-phase2-first-run-and-features/spec.md](spec.md)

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
| AC15 (#32) | docs/manual-checks/051-scrollbar-spacing.md — **after screenshots still to take** (see Deviations) |
| AC16 (#31) | Before: CLS 0.0447 over 56 s (research.md, Notes #31). **After: still to measure** with docs/manual-checks/051-live-session.md (see Deviations) |
| AC17 (#31) | `liveUpdateKeepsSummaryCardTilesAndNeedsLookNodes`, `liveUpdateKeepsTheRunningTurnsBoxAndHeader`, `liveUpdateKeepsAnOpenChipAndFocusInTheRunningTurn`, `activeSessionReservesTheMoreLine` (live-stable.test.js) |
| AC18 (#24) | `TestShellFuncRecordsUncapturedRun` (real bash and zsh, with and without `set -e`, a path with a quote and a space; file 0600, folder 0700) |
| AC19 (#24) | `TestShellFuncUnwritableRecord` (bash and zsh: Claude Code starts, nothing extra printed) |
| AC20 (#24) | `TestDoctorUncapturedRuns` (gateway up: since its start; gateway down: every line, said so; old install: no check) |
| AC21 (#24) | `TestUncaptured_CountsSinceAndSaysWhenUnknown`, `tilesShowTheUncapturedLineOnlyWhenThereAreRuns`, `uncapturedTextSaysNothingUnlessKnownAndAboveZero` |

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
