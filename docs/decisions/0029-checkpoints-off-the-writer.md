---
status: accepted
date: 2026-12-20
---

# 0029 — WAL checkpoints run off the writer connection

## Context
The store has one writer connection, shared by capture and the cleanup (ADR 0004, spec
061). SQLite checkpoints a WAL database automatically: the commit that pushes the WAL past
1,000 pages also copies the WAL back into the database file, on the committing connection,
before the commit returns. On a store of gigabytes that took 150–165 ms. Whichever write
crossed the line paid all of it, and every other write waited behind it on the one
connection: on the realistic benchmark of spec 061, the cleanup's longest "lock" was 378 ms
(the transaction's own work was a few ms, the rest its commit's checkpoint), and capture
alone had writes of 149 ms. Capture ranks first (priority order), and spec 061 asks that no
write wait more than about 100 ms.

## Decision
The store runs a PASSIVE checkpoint on a separate connection every 250 ms while writes go
on, from `Open` to `Close`. Every commit on the writer connection wakes it; a pass that saw
no write since the one before puts it back to sleep, so an idle gateway does no checkpoint
work at all (amended 2026-12-20, second review of PR #103). A PASSIVE checkpoint takes
SQLite's checkpointer lock, not the writer's, so writes go on while it copies. The writer's automatic checkpoint stays on as a backstop at 16,384
pages (64 MiB), so the WAL stays bounded if the background loop ever stalls.

When the loop goes to sleep it runs one TRUNCATE checkpoint, which empties the WAL file
(amended 2026-12-21, fourth review of PR #103). A PASSIVE checkpoint only lets SQLite reuse
the file from its start, so after a burst of writes (a cleanup, a long session) the WAL kept
its largest size, up to the backstop, for as long as the gateway ran: 70–79 MB on the seeded
store of spec 061. TRUNCATE takes the write lock, so it runs on the checkpointer's own
connection with no busy timeout: if a write holds the lock, or a reader still uses the WAL, it
answers busy at once instead of waiting, and it never waits while it holds the lock. It runs
only after a pass has copied every frame, so holding the lock it has nothing or almost nothing
to copy and one truncate to do (at most 3 ms in the tests). Refused, it is tried again every
5 s, at most 12 times, until the next write wakes the loop.

## Alternatives
- **SQLite's default (automatic checkpoint at 1,000 pages).** Simple and well tested, but it
  puts the whole checkpoint inside one write. Rejected for the measured pauses.
- **Turn the automatic checkpoint off and rely on the loop alone.** One less setting, but a
  stalled loop would let the WAL grow without bound. Rejected: the backstop costs nothing
  while the loop runs.
- **Checkpoint only from the cleanup, between its transactions.** It helps the cleanup and
  leaves capture's own pauses. Rejected.
- **A larger page cache or `synchronous=OFF`.** It does not move the checkpoint out of the
  commit, and the second loses durability. Rejected.
- **`journal_size_limit` instead of the TRUNCATE checkpoint.** It takes no lock of its own,
  but SQLite applies it only when a later write starts the WAL over, so the file stays large
  for as long as no write comes: exactly the idle case. Rejected.
- **TRUNCATE (or RESTART) on every pass.** It would keep the file small under nonstop writes
  too, but each pass would take the write lock and wait for readers, which is the pause this
  ADR removes. Rejected: only the pass before sleep runs it.

## Consequences
- Commits no longer carry checkpoints, so a write's time is its own work. A capture write and
  a cleanup transaction both get shorter, whatever the store's size.
- SQLite starts the WAL over only once a checkpoint has copied all of it. Under nonstop
  writing a PASSIVE checkpoint is always a little behind, so the WAL file can grow to the
  64 MiB backstop (instead of about 4 MiB). The backstop's checkpoint then copies only the
  frames the loop has not copied yet, so that write's pause stays short. Once writes stop,
  the file is emptied within about 250 ms (measured on the seeded store of spec 061: 78 MB
  during a cleanup, 0 bytes 1 s after it ended; the build before this amendment kept 79.5 MB
  for as long as it ran). A capture write that arrives during the TRUNCATE waits for it on the
  writer's busy timeout, for the length of one truncate.
- Every `Store` owns one more goroutine and connection; `Close` stops them. Idle, the
  goroutine waits on a channel and wakes nothing, apart from the at most 12 retries of a
  refused TRUNCATE. A reader (`OpenReader`) is unchanged.
- Reversing it is one setting and one goroutine: no data or schema depends on it.
