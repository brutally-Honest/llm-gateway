# PR: export a session from the UI, and less noise in unassigned connections (spec 060)

Spec: [`specs/060-export-and-noise/spec.md`](spec.md). Branch `feat/060-export-and-noise`
from main (a0f2d06), one commit per logical change; each commit's git note carries its
evidence. Decisions are D1–D23 (with D4a and D10a corrections) in `research.md`; no ADR.
`internal/core/` is unchanged; no provider, client or protocol axis is touched. No new
dependency, no store migration or index; the UI API stays GET-only and the Host, Origin and
CSP checks are untouched. Harness labels still come from the client profiles' attribution
rules at read time; no host name is in the UI code or the store.

## What changes for the user
- **Export…** on the session page opens a dialog: Markdown or JSON, "Include full file
  diffs" (off), and the warning that nothing is redacted, ahead of the Download link.
  `gateway export` gets the same options as `-format` and `-diffs`; without them its output
  is byte-identical to before.
- **Unassigned connections** are grouped by host and port on the sessions page and on the
  unassigned page. The client's own traffic is hidden by default; a line always says how
  many connections are hidden, with Show them / Hide them. A group on the unassigned page
  opens to its rows, 200 at a time.
- **Export from the sessions list**: ticked rows (up to 20) export together as one file with
  "Export selected…"; one ticked row gives the single-session file. The selection bar is
  always shown, so ticking never moves the list. `gateway export` takes several ids for the
  same file. (Added mid-build at the owner's request: AC19–AC23, D19–D23; the per-row
  Export… button was then removed at the owner's request, AC19, D25.)

## Timings, 10,000 unassigned connections + 500 sessions (`BenchmarkUnassigned10k`)

| Request | Before | After |
|---|---|---|
| Sessions list API | 6.41–6.46 ms | 6.42–6.64 ms (unchanged) |
| List's unassigned section | 0.14–0.18 ms (10 rows) | 0.04 ms memoised; 10.3 ms first read after a new effect |
| Unassigned page | 35.4–35.9 ms, 2.73 MB JSON | 0.93 ms memoised; 11.4 ms after a new effect; 1.6 KB |
| One opened group (200 rows) | — | 0.87 ms |

The first read after a new effect scans the effects table (no index without a migration);
the answer is then memoised on the largest effect id (D16).

## Acceptance criteria and evidence

| AC | Evidence |
|---|---|
| AC1 — dialog, defaults, warning first | `export.test.js`: "default options…", "the warning comes before the download link…", "opening focuses into the dialog…"; browser check (dark and light, keyboard, Esc returns focus) |
| AC2 — download URL per option | `export.test.js`: "the URL follows each option", "choosing a format or diffs updates the link…"; browser check: keyboard choices give `format=json&diffs=1` |
| AC3 — headers and safe file name | `TestExportRoute_HeadersErrorsAndSameBytes`, `TestExportRoute_FileNameSafeForHostileKeys`, `TestFileName_IsSafe`; curl on the temp gateway: `session-claude-code-etc-passwd-x-md-db51c06a.md`, nosniff, no-store |
| AC4 — 404 / 400 before the store | `TestExportRoute_HeadersErrorsAndSameBytes` (400 for `format=pdf`, `diffs=yes`, `diffs=2` even on an unknown id); curl: 400, 400, 404 |
| AC5 — CLI flags, default unchanged | `TestExport_DefaultOutputUnchanged`, `TestExport_JSONAndDiffsFlags`, `TestExport_BadFormatIsAConfigError` |
| AC6 — one rendering path | `ui.Export` used by both (D1); `TestExportRoute_HeadersErrorsAndSameBytes`; on the temp gateway `cmp` of route and CLI output: identical for Markdown and JSON with diffs |
| AC7 — JSON v1 | `TestRender_JSONRoundTrip`; format documented in docs/ui.md |
| AC8 — every change gets an entry | `TestExport_DiffStatuses` (ok, created, deleted, no_before, no_copy, binary, unreadable), `TestRender_MarkdownDiffSectionCoversEveryStatus`, `TestRender_MarkdownNoFileChanges` |
| AC9 — limits stated | `TestExport_PerCopyAndTotalLimits` (too_big, limit, `limit_hit`); D4, D4a |
| AC10 — incomplete on unreadable copy | `TestExport_DiffStatuses` (blob deleted), `TestExport_DiffsUnreadableCopy` |
| AC11 — hostile text cannot break Markdown | `TestRender_HostileTextStaysInsideItsStructure`; the seeded hostile session's export: only the document's own `#` headings, paths in code spans |
| AC12 — groups route | `TestUnassignedGroups_ShapeTotalsAndHarness`, `TestUnassignedGroups_NoRulesAndEmpty`, `TestUnassignedGroups_HostileHosts`, `TestUnassignedGroups_MemoMovesWithNewEffects`, `TestUnassignedGroups_SumsAndKinds` |
| AC13 — host/port and kind filters | `TestUnassignedList_Filters`, `TestUnassignedLists_FilterAndPage` |
| AC14 — groups, sort, expand | `TestUnassignedGroups_SortOrder`; `unassigned-groups.test.js` "groupExpandsOnTheButtonReadsItsRowsAndPages"; `effects.test.js` "unassignedPageUsesLabelsAndBreadcrumb"; browser: Enter opens a group, 200 rows + Show more |
| AC15 — hidden by default, always counted | `unassigned-groups.test.js` (hidden unless asked, never "none" when all hidden), `sessions-page.test.js` "unassignedSectionHidesHarnessButSaysSo"; browser: "9000 connections from claude-code's own traffic hidden" |
| AC16 — one count | `TestUnassignedCount_ListHubAndGroupsAgree` (list, live event and groups all 4, files not counted) |
| AC17 — file effects as before | "unassignedPageStillListsFileEffectsWithNoConnections"; browser: 3 files listed |
| AC18 — list not slower, timings recorded | table above; research.md Notes |
| AC19 — removed at the owner's request (D25) | `list-export.test.js` "rows have no Export button; one ticked row exports the single-session file" |
| AC20 — selection bar, survives paging and updates, cap 20 | `list-export.test.js` (bar count, select-all, kept across a live update and a page change, more than 20 disables the export, always shown and disabled at 0, Clear moves focus to select-all); browser: 2 selected, select-all, Clear; layout check: first row top and filter bar height identical at 0/1/20/21/50 selected at 1400, 760 and 420 px (research, 2026-12-20) |
| AC21 — several sessions in one file | `TestExportMany_OrderRepeatsAndBodies`, `TestExportMany_Errors`, `TestExportManyRoute_HeadersErrorsAndSameBytes`, `TestRenderMany_HostileIDAndSafeName`; browser: a 200 file with "Session 1 of 2" and "Session 2 of 2" |
| AC22 — shared diff budget | `TestExportMany_SharedDiffBudget` |
| AC23 — CLI with several ids | `TestExport_SeveralSessions` (order, a repeat counts once, 21 ids is a usage error, an unknown one is named) |

## Deviations from the spec and findings
- The browser check found that "Show them" changed nothing visible in the section when
  more than 10 other groups exist (harness groups sorted last). Fixed: shown groups order
  by recency among the rest (D10a, `fix(ui)` commit).
- The diff budget can be passed by at most one diff (D4a).
- The seed cannot make a missing before copy (the store's foreign key refuses it), and in
  the seeded store small copies live in the database, so the unreadable-copy path is
  covered by Go tests only.

## Not tested
- The unassigned page's own live reload (D17) on a real new connection: covered by code
  review only, not by a test or the browser check.
- The look of the sessions-list checkbox column and selection bar in the light theme: the
  layout check (research, 2026-12-20) ran headless Chrome in the dark theme at 1400, 760 and
  420 px. The rest of the UI was seen in both themes.
- The Download click itself in a browser (it would write to the Downloads folder); the
  same URL was fetched and its headers and bytes checked.

## Manual check
[`docs/manual-checks/060-export-and-noise.md`](../../docs/manual-checks/060-export-and-noise.md):
a temp gateway on free ports with seeded data; it does not touch the installed gateway.
