---
feature: 061-cleanup
kind: feat
created: 2026-12-20
branch: feat/061-cleanup
status: draft
---

## Problem
The store only grows. Every call keeps its raw bodies, parsed content, hook events and
file copies forever (ADR 0004 left "retention and pruning" for a later spec), and the
docs say so: "Nothing is pruned yet." A user who has run the gateway for months has no
way to get rid of old sessions except deleting the whole capture folder, which loses the
recent days too.

Deleting is the riskiest thing the gateway can do with the user's data. Content is shared
between sessions by hash, the writer puts blob files on disk before its transaction, the
store has one writer connection that capture depends on, several UI caches assume rows are
never deleted, and the UI is GET-only (ADR 0009).

This change touches no provider, client or protocol axis; `internal/core/` is unchanged.

## Goal
The user can delete everything older than N whole days, from the CLI, from the UI or on a
schedule set in the config, and keep the recent days intact. A session goes whole or not
at all, by its last activity. Shared content survives while anything still refers to it.
Capture keeps working at full speed during a cleanup, a crash at any point leaves a store
that opens and is finished by the next run, and no deleted data or wrong number shows
anywhere afterwards.

## Non-goals
- Deleting a single session, or choosing sessions by anything but age.
- Size-based limits ("keep 5 GB").
- Compacting the database file (VACUUM). Freed database pages are reused by new captures;
  only blob files give space back to the disk (AC20).
- Wiping freed disk blocks or free database pages beyond what SQLite's `secure_delete`
  does (AC21).
- Redaction (ADR 0005).
- Any route that writes besides the one in ADR 0028.

## Acceptance criteria

### What goes
- **AC1** — When a cleanup runs with N days (a whole number, 1 to 36500), the cutoff shall
  be the run's start time minus N × 24 hours, to the nanosecond; anything at or after the
  cutoff stays.
- **AC2** — A session (principal, client, session key) shall be deleted when its last
  activity is before the cutoff, and only then. Last activity is the latest of its
  exchanges' start and end times, its hook events' receive times, and its effects' start
  and end times. A session that started long ago and was active after the cutoff stays
  whole.
- **AC3** — A session shall be deleted in one transaction: its exchanges, their events, its
  hook events, its effects and its effect snapshots. Its last activity is checked again in
  that transaction, under the write lock, so a session that became active after the plan
  stays whole.
- **AC4** — An exchange with no session shall be deleted when it ended before the cutoff;
  a hook event with no session when it was received before the cutoff; an effect with no
  session when it started and ended before the cutoff.
- **AC5** — A content row, and its blob file, shall be deleted only when no row of
  `exchanges`, `events`, `hook_events`, `effects` or `effect_snapshots` refers to its hash,
  either in a column or inside a call's event payloads (system prompt, tool definitions,
  message blocks, raw values), checked under the write lock. Content shared with a kept
  session, call or effect stays; content only deleted rows named goes.
- **AC6** — The view-cache entries of every deleted session shall be removed from every
  build folder under `view-cache/`, and so shall any entry whose session no longer exists
  in the store when the run ends.
- **AC7** — When a cleanup finds nothing older than the cutoff (an empty store, or a second
  run with the same N), it shall delete nothing and report zeros.

### Command line
- **AC8** — When `gateway prune --older-than <N>d` runs, it shall print the cutoff and what
  would go (sessions, calls, hook events, effects, and about how much space), ask
  `Delete? [y/N]` and delete only on `y` or `yes`. `--yes` skips the question; `--dry-run`
  prints the plan and changes nothing. `-config` is read as by every other command.
- **AC9** — When `--older-than` is missing or is not a whole number of days from 1 to
  36500 followed by `d`, or when stdin is not a terminal and neither `--yes` nor
  `--dry-run` is given, the command shall change nothing and exit with the usage exit code.
- **AC10** — When the capture folder holds no store, the command shall say there is nothing
  to clean up, create nothing and exit 0.
- **AC11** — After a cleanup, the command shall print what was deleted, the space given
  back to the disk, the space now free inside the database for reuse, and the time taken.

### Web UI
- **AC12** — The sessions page shall show a disk-usage line (database, its WAL, blob files,
  and free space inside the database) and a "Delete data older than [N] days" control,
  with their space reserved so nothing shifts when they load.
- **AC13** — When the user asks for a preview, the UI shall show how many sessions and calls
  would go and about how much space comes back, from `GET /api/prune/preview?days=N`, and
  then ask for confirmation in a dialog that works by keyboard (focus moves into it, Escape
  cancels, Enter on the confirm button deletes).
- **AC14** — `POST /api/prune` shall delete only when the request has a loopback Host, an
  `Origin` header equal to the UI's own origin, `Content-Type: application/json`, and a
  token from a preview that is unused, at most 10 minutes old and issued for exactly the
  cutoff in the body. A missing, wrong or cross-site Origin, another content type, a reused,
  expired or unknown token, or a changed cutoff shall delete nothing and answer 403 or 400
  (ADR 0028).
- **AC15** — Every other UI route shall stay GET-only (405 for any other method, HEAD included), as before.
- **AC16** — While a cleanup runs, a second one (UI, CLI or schedule) in the same gateway
  shall be refused with 409 or wait; two cleanups in separate processes shall both stay
  correct.

### Config
- **AC17** — When `capture.keep_days` (env `GATEWAY_CAPTURE_KEEP_DAYS`) is set to a whole
  number from 1 to 36500, the gateway shall run a cleanup with that N one minute after it
  starts and every 24 hours after, and log what it deleted. Unset is off, the default; any
  other value is a config error.

### Nothing stale, nothing lost
- **AC18** — After any cleanup, from any process, no deleted session, call, effect or count
  shall show in the UI: every cache keyed on store versions includes the store's prune
  generation, and open live streams are closed (the page reloads its data) within 2 seconds
  of the generation changing.
- **AC19** — While capture runs at full speed, a cleanup from the UI (same process) or the
  CLI (another process) shall lose no call and leave no captured row without its content.

### Space
- **AC20** — A cleanup shall delete the blob files of deleted content and report their
  bytes as given back; it shall report the database's free pages as reusable, not given
  back, and never run VACUUM.
- **AC21** — Deletes run with `PRAGMA secure_delete = ON`, so the deleted rows' bytes are
  overwritten in the database pages the cleanup writes. The docs shall say what may remain:
  older copies in WAL frames until they are overwritten, and blob file blocks on the disk
  until the file system reuses them.

### Crashes and the schema
- **AC22** — When the process stops at any point of a cleanup, the store shall open, no
  session shall be half deleted, no content row shall point at a missing blob file, and the
  next cleanup (with any N) shall finish the interrupted content removal.
- **AC23** — Schema step 7 shall add indexes on every column that refers to `content(hash)`
  and has none, a table of the hashes each call's event payloads name (filled from the
  existing payloads), and the cleanup's state tables. A store migrated by this version shall be
  refused by an older binary ("schema newer than gateway"); the docs and the changelog shall
  say so.

## Edge cases
- **E1** — Activity exactly at the cutoff → kept (AC1).
- **E2** — A session started 90 days ago, last call yesterday, N = 30 → kept whole, its old
  calls too (AC2).
- **E3** — A session idle past the cutoff that resumes during the cleanup → if its new row
  commits before the session's transaction, the re-check keeps it whole; if after, the old
  session is gone whole and the new row starts a session with the same key (AC3).
- **E4** — An active session (last activity within the UI's 5-minute window) → never old
  enough, since N ≥ 1 day (AC1, AC2).
- **E5** — Content used by a deleted session and a kept one → stays (AC5).
- **E6** — A capture write that reuses a hash the cleanup is removing at that moment → the
  write's blob is on disk when it commits (AC19, trap 1 below).
- **E7** — Everything is old → all of it goes; the next capture starts on an empty store,
  and caches and the view-cache high-water mark accept the lower ids (AC18).
- **E8** — The CLI cleans while the gateway serves the UI → the UI notices the new
  generation within 2 seconds (AC18).
- **E9** — Crash between the session transaction and the content removal → unreferenced
  content stays until the next run removes it; nothing shows it (AC22).
- **E10** — A view-cache entry written for a session while the cleanup deletes it → removed
  by the end-of-run sweep or by the writer's own check (AC6).
- **E11** — An effect with no session that points (hook_id) at a deleted hook event → the
  effect stays when it is recent; its hook payload link reads as empty, as it already does
  for a missing hook.
- **E12** — `--older-than 0d`, `-1d`, `30`, `30h`, `1.5d` → usage error (AC9).
- **E13** — The store was migrated by an older binary only → step 7 runs at the first open
  by this binary (gateway, prune, dump or export open it as they do today).
- **E14** — An old session so large that deleting it would hold the write lock for about a
  second or more → it stays whole and the plan, the result, the CLI and the page say how
  many such sessions stay (AC3, AC19; research.md D19).
- **E15** — An older gateway started before the upgrade still writes to the migrated store
  → the cleanup refuses and says to restart the gateway; nothing is deleted before the
  refusal, and the next run after the restart goes ahead (AC5; research.md D20).
- **E16** — A blob file no content row names (a write failed after writing it) → removed
  by the next cleanup when older than 10 minutes (AC20).

## How the known traps are handled
1. **Blob written before the transaction.** The writer keeps writing blobs first, then, in
   its transaction after the content rows are inserted (so it holds SQLite's write lock),
   checks that each blob file it relies on is on disk and writes it again if not. The
   cleanup removes a blob only inside its own write transaction, by renaming it to a trash
   name after re-checking that nothing refers to the hash. Write transactions are serialised
   by SQLite across processes, so either the writer sees the cleanup's result and rewrites
   the blob, or the cleanup sees the writer's reference and keeps it. No in-process lock is
   relied on.
2. **Capture never blocks or drops.** Work is planned on a read-only connection without the
   write lock, then done in short transactions, with the write lock released between them.
   A session or content transaction stops adding work after 20 ms (at least one session or
   hash always runs); loose rows go 200 at a time. The pause after each transaction is at
   least as long as it held the lock. Measured on a large store with capture at about 200
   calls a second: longest lock 39 ms, longest capture write 40 ms, nothing lost
   (research.md). A pause stays far below the 5-second busy timeout of the other process.
3. **Unindexed references.** Measured on a made-up large store (research.md): without
   indexes each content delete scans the referring tables: 25 ms a row on 45,000 calls,
   against 0.04 ms with them. Step 7 adds partial indexes (`WHERE col IS NOT NULL`) on the
   seven columns, and `event_content`, the hashes each call's payloads name, which no column
   held. On 45,000 calls it took 1.2 s and added 33 MiB to 142 MiB. An older binary refuses
   the store afterwards (AC23).
4. **Caches that assume no deletes.** The store keeps a prune generation, raised in every
   cleanup transaction. It is part of `store.Version` (session caches, disk-cache keys,
   timeline builds) and of the unassigned-groups memo key. The UI polls it every second and,
   when it moves, drops its live streams so every page reloads, and resets the view-cache
   high-water mark. Row id reuse in `exchanges` (no AUTOINCREMENT) cannot alias a cached
   version across a cleanup, because the generation differs.
5. **Space.** Blob files are deleted, so their bytes go back to the disk at once. Freed
   database pages stay in the file and are reused by new captures; the cleanup reports them
   as "free inside the database". No VACUUM: it locks the store for its whole run and needs
   twice the space. The WAL is not truncated by the cleanup; SQLite's own checkpoints reuse
   it.
6. **Crash halfway.** Session deletes are single transactions. Content removal records each
   candidate hash in `prune_pending` in the same transaction that removed its last known
   reference, renames blob files to a trash name inside the content transaction and marks the
   row `trashed`, and unlinks trash files only after the commit. Opening the store and every
   cleanup run first repair what a crash left: a trash file whose content row came back with a
   rollback is renamed back; a committed one is unlinked.
7. **GET-only UI.** ADR 0028 makes one exception, `POST /api/prune`, with the Host check, a
   required same-origin `Origin`, a JSON content type and a one-time token bound to the exact
   cutoff of the preview. Any program running on this machine as any user who can reach the
   loopback port could also call it, as it can already read every captured prompt through the
   GET routes.
