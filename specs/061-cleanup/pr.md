## What

Cleanup of old captured data by age (spec [061](specs/061-cleanup/spec.md), ADR [0028](docs/decisions/0028-one-write-route-for-cleanup.md)).

- `gateway prune --older-than 30d` (`--dry-run`, `--yes`, `--json`): shows what would go, asks, then deletes. It is safe to run while the gateway runs. With no terminal it refuses at once unless `--yes` or `--dry-run`; `--json` writes one documented JSON document (plan, result or error code) for agents.
- UI: a Storage section in Settings (the gear), with disk usage and "Delete data older than N days"; Preview swaps Settings to a confirm step with the counts and space, and Delete there starts the cleanup. While one runs, a small ring takes the live dot's place in the header and shows its progress.
- Rule: every change the UI can make can also be made from the command line, with the same checks, by an agent with no terminal (AGENTS.md, ADR 0028; `docs/ui.md` lists each UI write and its command).
- `capture.keep_days: N`: cleans up automatically 1 minute after start, then every 24 hours. It is off by default.
- A session goes whole or not at all, judged by its **last** activity, whatever its size: it is hidden from every reader in one short transaction, then deleted in short batches while capture runs. Calls with no session and unassigned effects go by their own time. Content shared by hash goes only when nothing left refers to it, including references held only inside event payloads (system prompt, message blocks). View-cache entries of deleted sessions are removed too.

## How the known traps are handled

1. **Blob written before its transaction.** The writer re-checks its blob files inside its own write transaction. The cleanup moves a blob (to `.del`) only inside its own `BEGIN IMMEDIATE`, after re-checking references. SQLite serialises the two across processes.
2. **Capture never blocks.** The plan runs on a read-only connection. Transactions are bounded by a 20 ms budget (a long call's events go in chunks), and the pause after each is at least as long as it held the lock. Figures on the realistic benchmark are in the table below.
3. **Unindexed references.** Step 7 adds partial indexes, `content_links` (content named inside other content, written once) and `event_content` (per call, only the few hashes nothing else reaches), and only builds the schema; calls stored before it are indexed in the background after start. **An older binary cannot open the store after this upgrade.**
4. **Caches that assume no deletes.** A store-wide prune generation is part of every cache version and of the unassigned memo stamp. Pages get an SSE `pruned` event and reload within 1 s, also for a cleanup run from the CLI.
5. **Space.** Blob files go back to the disk at once. Freed database pages are reported as "free inside the database" and reused, and are zeroed (`secure_delete`). There is no VACUUM. The WAL is emptied by the checkpointer once writes stop (AC29).
6. **Crash halfway.** A hidden session stays hidden after a crash and the next run finishes it. A `prune_pending` queue with a trashed flag is repaired at open and at the start of every run.
7. **GET-only UI.** There is one exception, `POST /api/prune`: Host check, required same-origin `Origin`, JSON content type, and a one-time token tied to the exact cutoff (10 min). Any local program could call it too, as ADR 0028 says.

## Acceptance criteria

| AC | Evidence |
|---|---|
| AC1 cutoff, N bounds | `TestPruneCutoff`, `TestPrune_CutoffBoundary`, `TestPrune_RejectsBadOlderThan`, `TestPrunePreviewValidation` |
| AC2 session by last activity | `TestPrune_SessionsWholeAndSharedContent` (the session started 90 days ago but active yesterday stays) |
| AC3 hidden, then deleted in batches | `TestPrune_EveryReaderHidesMarkedSessions` (every reader against a twin store without the session), `TestPrune_LargeSessionNeverSeenHalfGone`, `TestPrune_SessionUsedAgainAfterMark`, `TestPrune_GiantSessionDeletedCaptureGoesOn`, `TestPrune_RecheckUnderLock` |
| AC4 loose rows by own time | `TestPrune_LooseRows`, `TestPrune_CutoffBoundary` |
| AC5 shared content, size follows unique content | `TestPrune_KeptCallsKeepEveryHashTheyName` (random stores, crashes at random commits), `TestSaveParse_RefsDoNotGrowWithHistory`, `TestPrune_SessionsWholeAndSharedContent`, `TestPrune_ContentNamedOnlyInPayloads`, `TestPrune_RealisticTimings` |
| AC6 view cache | `TestPrune_ViewCacheEntriesRemoved`, `TestPrune_DiskEntryWrittenDuringCleanupRemoved` |
| AC7 nothing to do / second run | `TestPrune_ActiveEmptyAndSecondRun` |
| AC8–AC11 CLI | `TestPrune_Asks`, `TestPrune_DryRunChangesNothing`, `TestPrune_NoTerminalWithoutYesRefuses`, `TestPrune_YesWithoutTerminal`, `TestPrune_BadValueChangesNothing`, `TestPrune_NoStoreCreatesNothing`, `TestPrune_FlagForms` |
| AC12–AC13 UI | `TestStorageShape`, `TestPrunePreviewShape`, `webtest/cleanup.test.js` (every step state, Back keeps the days, a late preview after close), `webtest/shell.test.js` (`settingsTakesSectionsAndStepsAndOpensAtOne`), browser check below (round 5) |
| AC14 POST rules | `TestPruneRefusalsDeleteNothing`, `TestPruneTwoOriginsRefused`, `TestPruneBadHostRefused`, `TestPruneTokenRefusals`, `TestPruneTokenExactExpiry`, `TestPruneMalformedBody`, `TestPrunePostDeletesOldKeepsRecent` (reused token) |
| AC15 every other route GET-only | `TestMethodGateEveryRoute` |
| AC16 one at a time | `TestPrune_OneAtATime`, `TestPruneSecondPostWhileRunning409` |
| AC17 keep_days | `TestLoad_CaptureKeepDays`, `TestRun_KeepDaysCleansUp`, `TestRun_KeepDaysOffDeletesNothing`, `TestRun_KeepDaysStopsAtShutdown` |
| AC18 no stale display | `TestPrune_UnassignedGroupsMemoMoves`, `TestPrune_RecreatedSessionNotServedFromCache`, `TestPrune_StreamsGetPrunedEvent`, `TestPrune_HighWaterRebasedAfterCleanup` |
| AC19 capture during cleanup | `TestPrune_CaptureDuringCleanup`, `TestPrune_CaptureDuringCleanupOtherProcess` (both `-race`), `TestPrune_LargeStoreTimings` |
| AC20–AC21 space | `TestPrune_SessionsWholeAndSharedContent` (blob bytes), `TestDiskUsage` |
| AC22 crash | `TestPrune_CrashAtEachStep`, `TestPrune_KilledProcess` (both check what readers show), `TestPrune_MarkedSessionStaysHiddenAfterCrash`, `TestPrune_BlobRemovedBetweenBlobsAndRows` |
| AC23 step 7, background indexing | `TestPrune_LegacyCallsIndexedFirst`, `TestRun_IndexesLegacyCallsAfterStart`, `TestPrune_RealisticTimings` |
| AC24 preview limit | `TestPrune_RealisticTimings` (preview times), `webtest/cleanup.test.js`, browser check below ("Looking…", Preview disabled) |
| AC25 new session's snapshots | `TestSnapshotsFollowTheFirstHookRow` |
| AC30 header indicator | `webtest/cleanup.test.js` (indicator tests, `showStandIn`), `webtest/declutter.test.js` (`theCleanupRingTakesTheLiveDotsPlaceWithNoSpaceOfItsOwn`, `liveIndicatorIsADotWithItsWordAsNameAndTitle`), `webtest/app.test.js` (dot words), browser check below (round 5) |
| AC31 `prune --json` | `TestPruneJSON_DryRunWritesThePlanAndChangesNothing`, `TestPruneJSON_RealRunWritesTheResult`, `TestPruneJSON_ErrorsAndEmptyAnswers`, `TestJSONFlagIn` |
| AC9 refuses at once with nobody to ask | `TestPrune_RefusesAtOnceWithNobodyToAsk` (stdin fails the test if read; 10 s guard) |
| AC32 `export --json` | `TestExportJSON_ErrorsAreOneDocumentAndNothingIsAsked`, `TestExportJSON_NoStore` |
| AC33 the rule | `AGENTS.md` (hard rules), ADR 0028 (amended), `docs/ui.md` ("Every UI write and its command") |
| AC34 click outside, nothing closes while sending | `webtest/shell.test.js` (scrim, `closeSettings`, cancel and Escape keydown while busy), `webtest/export.test.js` (`a click outside closes it…`), browser check below (round 5) |
| AC29 WAL shrinks when idle | `TestStore_WALShrinksWhenWritesStop`, `TestStore_WALShrinkWaitsForNoReader`; seeded store: 79.5 MB idle before, 0 B after (round 4) |

Timings are in `specs/061-cleanup/research.md` (Notes). The browser check (dark and light themes, 1400/760/420 px, keyboard dialog) is in `docs/manual-checks/061-cleanup.md`.

## Review of this PR (round 2)

The first review found that Claude Code resends the whole conversation on every call, so `event_content` grew with messages × calls and sessions over 250,000 rows were never deleted. Fixed as asked, one commit per item where the code allowed (items 2, 3 and the store part of 6 share one commit: they rewrite the same functions).

Realistic benchmark (`TestPrune_RealisticTimings`): sessions that resend their growing history every call, through the real write path; capture at about 200 calls a second during each phase. Before = HEAD bd6ed0d, after = this branch.

| | before (3,500 calls) | after (3,500 calls) | after (10,000 calls) |
|---|---|---|---|
| Database growth from step 7 (+ indexing) | +70.5% (+2.8 GiB) | +0.7% (+29 MiB) | +1.0% (+61 MiB) |
| Step 7 time (gateway start) | 6 min 14 s | 14 ms | 54 ms |
| Background indexing | — | 3 min, longest lock 54 ms | 5 min 17 s, longest lock 83 ms |
| Preview | 17.3 s (3 old sessions left out) | 7.0 s | 13.0 s |
| Cleanup | 22.9 s, 1 of 4 old sessions | 4–5 min, all 4 | 8 min 19 s, all 33 |
| Longest lock, this process / another | 727 ms / 1.06 s | 431 ms / 191 ms | 477 ms / 152 ms |
| Capture write during cleanup, p99 / longest | 300 ms / 828 ms | 204 ms / 584 ms | 262 ms / 566 ms |
| Capture alone on the same store, p99 / longest | — | 71 ms / 81 ms | 87 ms / 99 ms |

The 3,500-call "after" column mixes two runs: this-process lock and capture are from the run with 32-event chunks; the other-process lock (191 ms) is from the run just before that change. No call was lost in any run. The remaining long locks are disk I/O inside commits and statements under that capture load (D33): about 200 full-history calls a second, tens of thousands of event rows a second into a 4–7 GB store. **The "under about 100 ms" target is met by capture alone and by the indexing's transactions, not by the cleanup under this load.**

A second fresh reviewer then attacked items 2 and 3 (`internal/store/prune_attack_*_test.go`). Fixed, each with a test that failed before: an older gateway parsing during the content phase could lose shared content (now rechecked in every content transaction); baseline copies dropped by a session end or the hourly sweep were never collected (now queued); hook batches sorted the whole remainder (215 ms a batch at 200,000 hook events, now 18 ms). Kept as known limits (D31): the raw value of a tool block shared with a kept session (a fork or `--resume`) stays until that session goes; the mark reads all of a session's effects, about 100 ms near 350,000 effects in one session. Item 7: `TestRun_MetricsAfterRequest` read a histogram vector mid-scrape (Prometheus reads series one by one); the test re-scrapes, no product bug (D30).

## Review of this PR (round 3)

The deletion code, links, marks and checkpointer were approved, and the missed 100 ms target was accepted. Three fixes, one commit each:

1. **Long cleanups from the page** (`56d44f6`, AC26, D35, ADR 0028 amended). `POST /api/prune` runs its checks, then starts the cleanup in the background and answers 202. `GET /api/prune/status` reports `idle`, `running` (phase, sessions done and total, start time), `done` (the result) or `failed` (the old messages), for a run the page or `capture.keep_days` started. The dialog closes after the 202. The Storage area polls the status every second while a run goes on, reads it whenever it is built (reload, second tab), and keeps the result until the next preview. Preview and Delete wait while it runs. Shutdown stops a page run between transactions, and the gateway waits for it before closing the store. Tests: `TestPrunePostDeletesOldKeepsRecent`, `TestPruneStatusReportsScheduledRun`, `TestPruneStatusResultStaysUntilPreview`, `TestPruneShutdownStopsPageRun`, `TestPruneSecondPostWhileRunning409`, `webtest/cleanup.test.js`.
2. **Pending items from normal use** (`57e2d22`, AC27, D34). Trash files moved to one folder, `blobs/trash/`, so "a cleanup stopped" is marks, `trashed` rows (new partial index) or a file in that folder, never the queue alone. The page says "Nothing is older than N days" with no Delete, and the CLI says "nothing older than N days". Repair at start reads only those, so the start no longer grows with the queue: **Open with 100,000 normal leftovers took 1.37 s before and 0.44 ms after** (0.43 ms with an empty queue). Tests: `TestFileTrackingLeftoversAreNotAnInterruptedCleanup` (file tracking on, through the effects runner), `TestPrune_StartDoesNotWalkNormalLeftovers`, `TestPrune_StartRepairsAStoppedCleanupAmongLeftovers`, `TestPrune_PlanSaysInterruptedOnlyForAStoppedCleanup`, `TestPrune_NormalLeftoversAreNothingOld`.
3. **Checkpointer when idle** (`884e3b8`, AC28, ADR 0029 amended). Every commit wakes it; a pass with no write since the one before puts it back to sleep. Test: `TestStore_CheckpointerSleepsWhenIdle` (a loop that never sleeps makes 3 passes while idle and fails it).

## Review of this PR (round 4)

UI changes from the browser check, and the WAL size. The cleanup itself was approved and is unchanged. One commit per item.

1. **Storage in Settings** (AC12, AC26, AC30, D37, D38). The Storage area left the bottom of the sessions page; it is a "Storage" section of Settings (disk-usage line, "Delete data older than N days", Preview). While a cleanup runs, from the page or `capture.keep_days`, a 30 px ring in the header (left of Help) fills with its progress; its tooltip and an aria-live status say where it is. It is a status, not a control: a click does nothing and keyboard focus skips it (round 6). The ring is invisible while none runs. The page reads the status every 5 s while idle. Tests: `webtest/cleanup.test.js` (indicator states, idle poll, no control), `webtest/shell.test.js` (`settingsTakesSectionsAndOpensAtOne`).
2. **Preview result in a dialog** (AC13, D39, D40). Preview opens one dialog with the answer, always: what would go with Cancel and Delete, "Nothing is older than N days" with only Close, or the error (a bad number, a failed preview) with only Close. Focus on Cancel or Close, Escape closes it (not while Delete is being sent), Tab and Shift+Tab stay inside. A refused Delete shows its error in the same dialog, in the warning's place, and nothing moves. An accepted Delete closes it and the progress shows in Settings and the header. Tests: `webtest/cleanup.test.js` (every state, Tab trap, Escape while sending, stale status read).
3. **Button labels.** "Delete…", "Export…" and "Export selected…" lose their "…". The header's "Legend" button is a "?" icon button named "Help" by its `aria-label` and tooltip, opening the same Legend. Tests: `webtest/legend.test.js` (icon, label, tooltip), `webtest/list-export.test.js`, `webtest/cleanup.test.js`.
4. **WAL size** (AC29, D36, ADR 0029 amended). When the checkpointer goes to sleep it runs one `wal_checkpoint(TRUNCATE)` on its own connection, which has no busy timeout: a write holding the lock or a reader on the WAL makes it answer busy at once, and it is retried every 5 s, at most 12 times. Measured on the seeded 061 store, a 30-day cleanup from the page (6 sessions, 1,011 calls): **before (HEAD e99bd1f) the WAL stayed at 79.5 MB for the whole 60 s idle window; after, it peaked at 78 MB during the cleanup and was 0 B 1 s after it ended.** The longest TRUNCATE in the tests took 3 ms. Tests: `TestStore_WALShrinksWhenWritesStop`, `TestStore_WALShrinkWaitsForNoReader` (both fail with the shrink turned off).

## Review of this PR (round 5)

From the browser check. What gets deleted and how is unchanged. One commit per item, and two fixes the round's own browser check found.

1. **No dialog on top of Settings** (`dab95e0`, AC13, D41). Preview swaps Settings' content to a step view: "Delete data older than N days?", what would go, the cutoff, the warning, with Back, Cancel and Delete; "Nothing is older than N days" and errors in the same step with only Back. Back returns to the main view with the days kept; Delete returns to it and it shows the progress. Both views share one grid cell, so the dialog keeps its size: measured equal in every view at every width.
2. **Click outside closes** (`a3ca357`, AC34, D42). Settings (either view) already closed on the scrim; the export dialog now does too. While Delete's request is on its way, nothing closes Settings.
3. **Top bar gap** (`0348af4`, AC30, D43). No reserved slot: the ring is drawn over the live dot's own 9 px slot while a cleanup runs, and the dot is back after. Help is 16 px from the dot, as before spec 061, with the ring or the dot. The dot's tooltip and `aria-label` say "Live updates connected" or "Live updates not connected, retrying".
4. **Command line for agents** (`2fcb9b9`, AC9, AC31–AC33, D44, ADR 0028 amended). `gateway prune --json` (schema and exit codes in `docs/capture.md`), refusal at once with no terminal and no `--yes` (and always with `--json`), `gateway export --json` errors; the rule is in AGENTS.md and ADR 0028, and `docs/ui.md` lists the cleanup as today's one UI write.
- **Fix: a late preview** (`b8a3945`). A preview still counting when Settings closed swapped its step in on arrival, so Settings reopened on a stale offer. Found by the browser check; test `a preview that answers after Settings closed shows nothing`.
- **Fix: Escape while sending** (`9f081db`). Chrome refuses a cancelled `cancel` event without a user gesture and closes on a second Escape whatever the page says; Settings now stops the Escape key itself while busy. Found by the browser check (two Escapes after a real click on Delete); test in `webtest/shell.test.js`.

## Review of this PR (round 6)

1. **The ring is no control** (AC30, D46). The cleanup ring in the header was a button that opened Settings at Storage; it is now a plain `span` with `role="status"` and `aria-live="polite"`. Hovering shows the progress in its tooltip, a click does nothing, and keyboard focus skips it; screen readers hear the progress through its live text. Its box (30 px, centred on the dot's 9 px slot) is unchanged, so nothing in the header moves. Tests: `webtest/cleanup.test.js` (`the indicator is a status, not a control…`), `webtest/declutter.test.js` (no pointer cursor). Not rechecked in Chrome: the box's CSS size and place are unchanged.

## First adversarial review

A fresh reviewer tried to make the deletion code lose recent data or keep old data. It found no way to do either with this binary alone. Each finding below has a test in `internal/store/prune_review_test.go` that failed before its fix:
- **Older gateway still running after the upgrade.** Its parses write no `event_content`, so content they name could look unused. Every parse now writes a marker row. A cleanup that finds a parse without one refuses ("restart the gateway") and lists what that call names (D20).
- **One giant session held the lock for 6.9 s** and a writer in another process lost its write. Such a session first stayed whole and was reported (D19); round 2 replaced that with hide-then-delete (D24).
- **The repair walked the whole queue in one transaction.** It now runs in short transactions, and at `Open` it is best effort (D21).
- **Blob files left by failed writes were never removed.** They are now swept under the write lock (D22).
- **A rolled-back content transaction left blobs under their trash name.** They are now moved back before the ROLLBACK (D23).

Earlier, my own tests found two more problems, both fixed: content named only inside payloads was ignored by the GC (D11), and a recreated session could show its deleted text while its new build ran (D5).

## Browser check

Round 5, headless Google Chrome over DevTools with a throwaway profile, against a temp gateway on the 061 seed, at 1400, 760 and 420 px in dark and light (theme checked applied after each reload):
- **Step view.** Offer (6 sessions, 1,011 calls), nothing older (36,500 days) and a bad number: Settings shows the step, the main view is inert, Back has the focus, the dialog rectangle is equal to the main view's (420×452 at 1400 and 760 px, 356×452 at 420 px), nothing overflows the dialog or the page. Back returns to the main view with the days kept and the focus on Preview.
- **Closing.** Escape and Cancel close Settings from the step; it reopens on the main view. A click on the dimmed page closes it from either view; a click on the dialog's own blank corner does not. The export dialog closes on a click outside and gives the focus back to Export.
- **Sending** (the POST held by a patched `fetch`, nothing sent): after a real mouse click on Delete, two Escapes, a click outside, Back and Cancel leave Settings open on the step, with the same rectangle, at all six combinations. Before the Escape fix two Escapes closed it.
- **Ring** (one real 30-day cleanup on the seed): Help and the gear have the same rectangles idle, while the ring shows and after the run; the ring (30 px, centred on the dot's 9 px slot) is visible and the dot hidden while it runs, the dot is back after; its tooltip is the progress. Since round 6 the ring is a status and a click does nothing (unit-tested; see "Round 6").
- Not checked: the 15 px `scrollbar-gutter` strips at the window's left and right edges are outside the scrim, so a click there does not close a dialog (all dialogs, as before this round).

Round 4, headless Google Chrome over DevTools with a throwaway profile, against a temp gateway on a copy of the 061 seed, statuses and preview answers faked by request interception, at 1400, 760 and 420 px in dark and light:
- **Settings and the header.** The header's rectangles (Help, gear, ring, page) are equal before a run, while it runs and after it, and the ring is invisible and out of the Tab order while none runs. A run that starts with the page open shows within the 5 s idle read; the ring is a status that a click and Tab pass by (round 6). The Storage section is 290 px in all six statuses (idle, running from the page or the schedule, done from each, failed), its lines never overflow their reserved height, and nothing overflows the dialog or the page.
- **The dialog.** Offer, nothing older, a bad number, a failed preview, sending and a refused Delete: Cancel or Close has the focus on open; Tab and Shift+Tab stay inside; Escape closes it and gives the focus back to Preview, but not while Delete is being sent; Enter on Close closes it. The dialog and its footer buttons have the same rectangles before, during and after a refused Delete. An accepted Delete closes it, the Storage line shows the run, the focus goes to the Storage heading (Preview waits) and the ring appears. The layout-shift observer recorded no shift after the page's first paint in any of these.
- The one shift recorded is at the sessions list's first paint (0.013, `filter-bar`, about 90 ms after load); the build before round 4 records it too (0.025, with the old Storage area).

Round 3, headless Google Chrome with a throwaway profile (`storagecheck2.mjs`), against a copy of the seed with two 500-call sessions (60 and 50 days old). Every status (idle, running from the page, running from the schedule, done from each, failed) faked through request interception at 1400, 760 and 420 px, light and dark: no overflow, no overlap, and the area's height equal to the idle page's in every case. This found that an error in the Storage line took the page-wide `.error` padding and pushed the area down 48 px at 1400 px; fixed. Then one real cleanup from the page: 6 sessions and 1,011 calls in about a minute; the dialog closed 103 ms after Delete; progress ("deleting sessions, 2 of 6 sessions done…", then "freeing space") in a second tab and after a reload, with no height change while it ran; the result shown in both tabs after it ended, and cleared by the next preview ("Nothing is older than 30 days.", no Delete).

Round 2, headless Google Chrome over DevTools with a throwaway profile, against the temp gateway seeded with the new 500-call session: 1400, 760 and 420 px in light and dark. Every case: no page overflow, no control cut off or overlapping; Preview shows "Looking…" and is disabled until the answer (5 sessions, 511 calls); the dialog is modal, fits the window, opens on Cancel, Esc closes it and gives focus back to "Delete…". The dialog's Delete was not pressed.

Round 1, in Chrome against a seeded temp gateway at 1400 px:
- No layout shift (PerformanceObserver) when the disk-usage line or the preview loads.
- The dialog is modal and opens with Cancel focused. Cancel closes it and gives focus back to "Delete…".
- A delete from the page left exactly today's, the 10-day and the old-but-active sessions. The shared system-prompt blob stayed.

Round 1 left the 760 and 420 px widths, the themes and a real Escape key press to the manual check; round 2 covered them above.

## Deviations from the spec

- The schedule runs every 24 h (not more often), so the cache rebuild after a cleanup happens at most daily (D13).
- Pages with no live stream (the ungrouped list, an ended session) do not reload on a cleanup until the next navigation.
- The space estimate "freed inside the database" counts content rows only, not the event rows the deleted calls free, so on long sessions it is far below what the cleanup frees (found in the round-2 browser check; not changed here).
- A cleanup refuses while an older gateway still writes to the store (E15, D20).
