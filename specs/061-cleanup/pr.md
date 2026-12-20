## What

Cleanup of old captured data by age (spec [061](specs/061-cleanup/spec.md), ADR [0028](docs/decisions/0028-one-write-route-for-cleanup.md)).

- `gateway prune --older-than 30d` (`--dry-run`, `--yes`): shows what would go, asks, then deletes. It is safe to run while the gateway runs.
- UI: a Storage area under the sessions list, with disk usage, "Delete data older than N days", a preview (counts and space) and a confirm dialog.
- `capture.keep_days: N`: cleans up automatically 1 minute after start, then every 24 hours. It is off by default.
- A session goes whole or not at all, judged by its **last** activity. Calls with no session and unassigned effects go by their own time. Content shared by hash goes only when nothing left refers to it, including references held only inside event payloads (system prompt, message blocks). View-cache entries of deleted sessions are removed too.

## How the known traps are handled

1. **Blob written before its transaction.** The writer re-checks its blob files inside its own write transaction. The cleanup moves a blob (to `.del`) only inside its own `BEGIN IMMEDIATE`, after re-checking references. SQLite serialises the two across processes.
2. **Capture never blocks.** The plan runs on a read-only connection. Transactions are bounded by a 20 ms budget, and the pause after each is at least as long as it held the lock. On a 45,000-call store with capture at about 200 calls/s: longest lock 39 ms, longest capture write 40 ms, no call lost.
3. **Unindexed references.** Step 7 adds partial indexes and `event_content`, the hashes each call's payloads name. It took 1.2 s and +33 MiB on a 142 MiB store. A content delete takes 0.04 ms a row with the indexes and 25 ms without. **An older binary cannot open the store after this upgrade.**
4. **Caches that assume no deletes.** A store-wide prune generation is part of every cache version and of the unassigned memo stamp. Pages get an SSE `pruned` event and reload within 1 s, also for a cleanup run from the CLI.
5. **Space.** Blob files go back to the disk at once. Freed database pages are reported as "free inside the database" and reused, and are zeroed (`secure_delete`). There is no VACUUM, and the WAL is not truncated.
6. **Crash halfway.** Each session is deleted in one transaction. A `prune_pending` queue with a trashed flag is repaired at open and at the start of every run.
7. **GET-only UI.** There is one exception, `POST /api/prune`: Host check, required same-origin `Origin`, JSON content type, and a one-time token tied to the exact cutoff (10 min). Any local program could call it too, as ADR 0028 says.

## Acceptance criteria

| AC | Evidence |
|---|---|
| AC1 cutoff, N bounds | `TestPruneCutoff`, `TestPrune_CutoffBoundary`, `TestPrune_RejectsBadOlderThan`, `TestPrunePreviewValidation` |
| AC2 session by last activity | `TestPrune_SessionsWholeAndSharedContent` (the session started 90 days ago but active yesterday stays) |
| AC3 one transaction per session | `TestPrune_CrashAtEachStep`, `TestPrune_RecheckUnderLock` |
| AC4 loose rows by own time | `TestPrune_LooseRows`, `TestPrune_CutoffBoundary` |
| AC5 shared content | `TestPrune_SessionsWholeAndSharedContent`, `TestPrune_ContentNamedOnlyInPayloads` |
| AC6 view cache | `TestPrune_ViewCacheEntriesRemoved`, `TestPrune_DiskEntryWrittenDuringCleanupRemoved` |
| AC7 nothing to do / second run | `TestPrune_ActiveEmptyAndSecondRun` |
| AC8–AC11 CLI | `TestPrune_Asks`, `TestPrune_DryRunChangesNothing`, `TestPrune_NoTerminalWithoutYesRefuses`, `TestPrune_YesWithoutTerminal`, `TestPrune_BadValueChangesNothing`, `TestPrune_NoStoreCreatesNothing`, `TestPrune_FlagForms` |
| AC12–AC13 UI | `TestStorageShape`, `TestPrunePreviewShape`, `webtest/cleanup.test.js`, browser check below |
| AC14 POST rules | `TestPruneRefusalsDeleteNothing`, `TestPruneTwoOriginsRefused`, `TestPruneBadHostRefused`, `TestPruneTokenRefusals`, `TestPruneTokenExactExpiry`, `TestPruneMalformedBody`, `TestPrunePostDeletesOldKeepsRecent` (reused token) |
| AC15 every other route GET-only | `TestMethodGateEveryRoute` |
| AC16 one at a time | `TestPrune_OneAtATime`, `TestPruneSecondPostWhileRunning409` |
| AC17 keep_days | `TestLoad_CaptureKeepDays`, `TestRun_KeepDaysCleansUp`, `TestRun_KeepDaysOffDeletesNothing`, `TestRun_KeepDaysStopsAtShutdown` |
| AC18 no stale display | `TestPrune_UnassignedGroupsMemoMoves`, `TestPrune_RecreatedSessionNotServedFromCache`, `TestPrune_StreamsGetPrunedEvent`, `TestPrune_HighWaterRebasedAfterCleanup` |
| AC19 capture during cleanup | `TestPrune_CaptureDuringCleanup`, `TestPrune_CaptureDuringCleanupOtherProcess` (both `-race`), `TestPrune_LargeStoreTimings` |
| AC20–AC21 space | `TestPrune_SessionsWholeAndSharedContent` (blob bytes), `TestDiskUsage` |
| AC22 crash | `TestPrune_CrashAtEachStep`, `TestPrune_KilledProcess`, `TestPrune_BlobRemovedBetweenBlobsAndRows` |
| AC23 step 7 | existing migration tests, `TestPrune_LargeStoreTimings` |

Timings are in `specs/061-cleanup/research.md` (Notes). The browser check (dark and light themes, 1400/760/420 px, keyboard dialog) is in `docs/manual-checks/061-cleanup.md`.

## Adversarial review

A fresh reviewer tried to make the deletion code lose recent data or keep old data. It found no way to do either with this binary alone. Each finding below has a test in `internal/store/prune_review_test.go` that failed before its fix:
- **Older gateway still running after the upgrade.** Its parses write no `event_content`, so content they name could look unused. Every parse now writes a marker row. A cleanup that finds a parse without one refuses ("restart the gateway") and lists what that call names (D20).
- **One giant session held the lock for 6.9 s** and a writer in another process lost its write. Such a session now stays whole and is reported (D19).
- **The repair walked the whole queue in one transaction.** It now runs in short transactions, and at `Open` it is best effort (D21).
- **Blob files left by failed writes were never removed.** They are now swept under the write lock (D22).
- **A rolled-back content transaction left blobs under their trash name.** They are now moved back before the ROLLBACK (D23).

Earlier, my own tests found two more problems, both fixed: content named only inside payloads was ignored by the GC (D11), and a recreated session could show its deleted text while its new build ran (D5).

## Browser check

Done in Chrome against a seeded temp gateway at 1400 px:
- No layout shift (PerformanceObserver) when the disk-usage line or the preview loads.
- The dialog is modal and opens with Cancel focused. Cancel closes it and gives focus back to "Delete…".
- A delete from the page left exactly today's, the 10-day and the old-but-active sessions. The shared system-prompt blob stayed.

Not done by me: screenshots timed out and the window could not be resized, so the 760 and 420 px widths, the dark and light themes, and a real key press for Escape were left to the manual check `docs/manual-checks/061-cleanup.md`.

## Deviations from the spec

- The schedule runs every 24 h (not more often), so the cache rebuild after a cleanup happens at most daily (D13).
- Pages with no live stream (the ungrouped list, an ended session) do not reload on a cleanup until the next navigation.
- An old session over about 250,000 rows (events included) stays whole and is reported, instead of being deleted (E14, D19).
- A cleanup refuses while an older gateway still writes to the store (E15, D20).
