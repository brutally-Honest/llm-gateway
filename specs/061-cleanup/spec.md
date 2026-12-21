---
feature: 061-cleanup
kind: feat
created: 2026-12-20
branch: feat/061-cleanup
status: done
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
- **AC3** — A session shall be hidden in one short transaction, then deleted in short
  batches: its exchanges, their events, its hook events, its effects and its effect
  snapshots. The hiding transaction checks its last activity again under the write lock, so
  a session that became active after the plan stays whole. From that commit no reader shows
  any of its old rows (lists, totals, search, export, dump, live streams), so to every
  reader a session is whole or gone, whatever its size. A row the session gets after it was
  hidden is kept and shown; only its old rows go.
- **AC4** — An exchange with no session shall be deleted when it ended before the cutoff;
  a hook event with no session when it was received before the cutoff; an effect with no
  session when it started and ended before the cutoff.
- **AC5** — A content row, and its blob file, shall be deleted only when no row of
  `exchanges`, `events`, `hook_events`, `effects` or `effect_snapshots` refers to its hash,
  either in a column or inside a call's event payloads (system prompt, tool definitions,
  message blocks, raw values) or inside other kept content (a message's blocks), checked
  under the write lock. What the store keeps to know this shall grow with unique content,
  not with messages × calls: on the realistic benchmark (sessions that resend their growing
  history on every call) step 7 and the indexing of existing calls add at most 15% to the
  database. Content shared with a kept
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
  `--dry-run` is given, the command shall change nothing and exit with the usage exit code,
  at once, without reading stdin (round 5).
- **AC10** — When the capture folder holds no store, the command shall say there is nothing
  to clean up, create nothing and exit 0.
- **AC11** — After a cleanup, the command shall print what was deleted, the space given
  back to the disk, the space now free inside the database for reuse, and the time taken.
- **AC31** — When `gateway prune` runs with `--json`, it shall write exactly one JSON
  document on stdout for every outcome: the plan of a dry run, the plan and result of a real
  run, and every error with a stable `error.code`, with the exit codes of the text mode. It
  shall never ask: a real run without `--yes` is refused at once (`confirmation_required`).
  The schema and the exit codes are documented in `docs/capture.md` (round 5).
- **AC32** — When `gateway export` runs with `--json` and fails, it shall write one JSON
  error document on stdout with a stable `error.code`; a success writes the export as
  without it. It shall never read stdin (round 5).
- **AC33** — Every change the UI can make shall also be possible from the command line, with
  the same checks, by an agent with no terminal; `AGENTS.md` and ADR 0028 state the rule, and
  `docs/ui.md` lists each UI write with its command (round 5).

### Web UI
- **AC12** — The Settings dialog (the header's gear) shall have a Storage section with a
  disk-usage line (database, its WAL, blob files, and free space inside the database) and a
  "Delete data older than [N] days" control, with their space reserved so nothing shifts
  when they load or change. The sessions page has no Storage area (round 4).
- **AC13** — When the user asks for a preview, the Settings dialog shall swap its content to
  a step view with the answer of `GET /api/prune/preview?days=N`, always, and open no second
  dialog: "Delete data older than N days?", how many sessions and calls would go, about how
  much space comes back, the cutoff and the warning, with Back, Cancel and Delete; or
  "Nothing is older than N days" with only Back; or the error (a bad number, a failed
  preview) with only Back. The dialog keeps its size when the views swap. Back has the focus
  and returns to the main view with the days kept; Cancel, Escape and a click outside close
  Settings; Tab stays inside; Enter on Delete deletes. When Delete is refused, the error
  shows in the same step and nothing in it moves; when it is accepted, Settings returns to
  its main view, which shows the progress (round 5, item 1). A preview that answers after
  Settings closed shows nothing.
- **AC34** — A click outside Settings (main view or the cleanup step) or the export dialog
  shall close it, as Cancel and Escape do; a click on the dialog's own blank space shall not.
  While a Delete request is on its way, nothing shall close Settings: not Back, Cancel,
  Escape (even a second Escape) nor a click outside (round 5, item 2).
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
  reader shall show a session half deleted (a hidden session stays hidden), no content row
  shall point at a missing blob file, and the next cleanup (with any N) shall finish the
  interrupted session and content removal.
- **AC23** — Schema step 7 shall add indexes on every column that refers to `content(hash)`
  and has none, the tables of what calls and content name, and the cleanup's state tables,
  and shall only change the schema, so the upgrade adds little to the gateway's start. The
  calls stored before it are indexed after start, in the background, in short transactions;
  a cleanup indexes what is left first, and its preview says how many calls its space
  estimate leaves out. A store migrated by this version shall be refused by an older binary
  ("schema newer than gateway"); the docs and the changelog shall say so.
- **AC24** — The page preview shall not time out on a store of 10,000 realistic calls: it
  has its own limit, longer than the page reads', and the page shows that it is working
  until it answers.
- **AC25** — A brand-new session's snapshot rows shall never be deleted by a cleanup.
- **AC26** — When every check of `POST /api/prune` holds, the system shall start the cleanup
  in the background and answer 202 at once; `GET /api/prune/status` shall report it (idle,
  running with phase, sessions done and total and start time, done with the result, failed
  with the same messages), a run `capture.keep_days` started included. The Storage section shall
  show the progress without moving, with Preview and Delete waiting, after a reload and in a
  second tab too, and keep the result until the next preview. One cleanup runs at a time;
  shutdown stops it between transactions.
- **AC27** — Content that normal use queues (file tracking replacing its copies) shall not be
  described as an interrupted cleanup: with nothing old, the page and the CLI say nothing is
  older than N days. Only marks left behind or files in their trash state are. The work at
  gateway start shall not grow with the queue, and a stopped cleanup is still repaired.
- **AC28** — The checkpointer shall run only while there have been writes since its last
  pass, and sleep otherwise; the 64 MiB backstop stays.
- **AC29** — When writes stop, the WAL file shall shrink to zero bytes within a few seconds
  (the checkpointer's last pass before it sleeps truncates it), and that truncation shall
  never wait for a writer or a reader: refused, it is tried again later.
- **AC30** — While a cleanup runs (from the page, another tab or `capture.keep_days`), the
  header shall show a small ring of its progress in place of the live dot, on every page,
  named by its tooltip and an aria-live status; it is no control (a click does nothing and
  keyboard focus skips it, round 6). With no
  cleanup the dot is back. No space is reserved for the ring: the header has the spacing it
  had before spec 061, and never moves when the ring and the dot swap. The live dot has a
  tooltip and an accessible name saying what it means (live updates connected or not). A run
  that starts while a page is open shows within about 5 seconds (round 5, item 3).

## Edge cases
- **E1** — Activity exactly at the cutoff → kept (AC1).
- **E2** — A session started 90 days ago, last call yesterday, N = 30 → kept whole, its old
  calls too (AC2).
- **E3** — A session idle past the cutoff that resumes during the cleanup → if its new row
  commits before the hiding transaction, the re-check keeps it whole; if after, its old
  rows are hidden and deleted, and the new row is kept and shown, as a session with the same
  key; its snapshot rows stay (AC3).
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
  by this binary (gateway, prune, dump or export open it as they do today); the calls
  already stored are indexed after the gateway starts, or by the first cleanup (AC23).
- **E14** — An old session of any size (thousands of calls, each resending the whole
  conversation) → hidden at once, then deleted in short batches while capture runs; no
  lock is longer than about 100 ms (AC3, AC19; research.md D24).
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
   A transaction stops adding work after 20 ms (at least one item always runs; a long
   call's events go 32 at a time); loose rows go 200 at a time. The pause after each
   transaction is at least as long as it held the lock, and WAL checkpoints run off the
   writer connection (ADR 0029). On the realistic benchmark no call was lost; the measured
   locks and capture times, and why they stay above 100 ms under the benchmark's heavy
   capture load, are in research.md (D33, Notes).
3. **Unindexed references.** Measured on a made-up large store (research.md): without
   indexes each content delete scans the referring tables: 25 ms a row on 45,000 calls,
   against 0.04 ms with them. Step 7 adds partial indexes (`WHERE col IS NOT NULL`) on the
   seven columns, `content_links` (a message's hash to its blocks' hashes, a tool block's
   hash to its tool values), written once per piece of content however often a conversation
   resends it, and `event_content`, the few hashes a call names that no column or link
   reaches (its system prompt and tools). Step 7 only builds the schema; the calls stored
   before it are indexed after start (research.md D25, D27). An older binary refuses the
   store afterwards (AC23).
4. **Caches that assume no deletes.** The store keeps a prune generation, raised in every
   cleanup transaction. It is part of `store.Version` (session caches, disk-cache keys,
   timeline builds) and of the unassigned-groups memo key. The UI polls it every second and,
   when it moves, drops its live streams so every page reloads, and resets the view-cache
   high-water mark. Row id reuse in `exchanges` (no AUTOINCREMENT) cannot alias a cached
   version across a cleanup, because the generation differs.
5. **Space.** Blob files are deleted, so their bytes go back to the disk at once. Freed
   database pages stay in the file and are reused by new captures; the cleanup reports them
   as "free inside the database". No VACUUM: it locks the store for its whole run and needs
   twice the space. The cleanup itself does not truncate the WAL; the checkpointer empties
   it once writes stop (AC29, ADR 0029).
6. **Crash halfway.** A session is hidden by one transaction (a row in `prune_marks`), and
   every reader leaves out a hidden session's old rows, so the batches that then delete it
   are never seen half done; after a crash it stays hidden and the next run finishes it.
   Content removal records each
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
