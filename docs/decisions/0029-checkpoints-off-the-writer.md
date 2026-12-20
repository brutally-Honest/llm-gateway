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
The store runs a PASSIVE checkpoint every 250 ms on a separate connection, from `Open` to
`Close`. A PASSIVE checkpoint takes SQLite's checkpointer lock, not the writer's, so writes
go on while it copies. The writer's automatic checkpoint stays on as a backstop at 16,384
pages (64 MiB), so the WAL stays bounded if the background loop ever stalls.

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

## Consequences
- Commits no longer carry checkpoints, so a write's time is its own work. A capture write and
  a cleanup transaction both get shorter, whatever the store's size.
- The WAL file holds what is written between two ticks, so it can sit at a few MiB under
  heavy writing instead of about 4 MiB, and at most at the 64 MiB backstop. SQLite reuses
  the file from its start and does not shrink it, as before.
- Every `Store` owns one more goroutine and connection; `Close` stops them. A reader
  (`OpenReader`) is unchanged.
- Reversing it is one setting and one goroutine: no data or schema depends on it.
