---
status: accepted
date: 2027-01-01
---

# 0033 — Request bodies are stored as deltas

## Context
Each call sends the whole conversation again. A long Claude Code session therefore sends
request bodies that differ from the one before by a few messages, and ADR 0004 stored each
of them whole. Its consequences named the cost: raw request storage grows with the square of a
session's length.
The forces:
- **Fidelity.** A body that can be read today must read the same, byte for byte (ADR 0004,
  PLAN §5). A delta must never give a wrong body.
- **Cost of writing.** Recording comes first. A call must not wait for the store, and no call
  may be dropped because of it.
- **Old data.** A store written by 1.3.0 holds its bodies whole, and they must become smaller
  without losing any of them.

## Decision
A request body over `InlineMax` is stored in one of two forms:
- **A full copy:** the body, zstd-compressed, as before.
- **A delta:** zstd with one earlier full copy of the same session as a raw dictionary. A delta
  is always against a full copy, never against another delta. The write transaction checks this.

How it is kept:
- The row's `content.base` names the full copy (NULL for a full copy). Migration 10 adds the
  column and a partial index and rewrites no row.
- `content.hash` stays the sha256 of the whole body. It is the body's identity, and no reference
  changes.
- A delta file is named `<hash>.<full copy's hash>.delta`. The name says what is in the file, so
  two writers that choose different full copies for one body never overwrite each other.
- The full copy is the one of the session's last eight full copies with the longest common start
  with the new body; the search, newest first, ends at one of which nine tenths are in it. The store names no client, so subagents find their own copies this way.
- A new full copy starts when the deltas on the present one add up to its stored size, when the
  group has 25 calls, when the last delta was half its size or more, or when there is no session
  key or no usable full copy.
- A full copy and a body above 16 MiB together are not paired: the body is stored whole.
- Reading a delta rebuilds the body and checks its size and sha256. A missing or damaged full copy
  or delta, or a wrong hash, is `ErrContentUnavailable`. A caller never gets a wrong body.
- A delta is read back from the disk with its full copy and rebuilt before its row is written. When that
  fails, the body is stored whole.
- **At most 25 calls lean on one full copy.** A full copy is never removed while a delta needs it.

**What stays whole:** response bodies, parsed content, and every body up to `InlineMax`.

**Older bodies.** A background job converts the bodies stored whole before migration 10, newest
sessions first. For each body:
1. Read the old file and check its hash.
2. Write the delta under its own name, sync it, and sync the folder.
3. Read both files back from the disk, rebuild the body and compare its hash.
4. Switch the row in one short transaction with `synchronous = FULL`. The transaction checks again
   that the row is still a full copy and the full copy is still there.
5. Remove the old file, in its own transaction, after it looks at the row again.

A stop anywhere leaves a row whose files are there, and at most a file no row uses, which the
cleanup's sweep removes. A body that cannot be made smaller, or is missing or damaged, is recorded
in `whole_bodies` and not tried again. The job waits while a call is recorded or a cleanup runs, and
while less than 1 GiB is free on the disk.

## Alternatives
- **Keep bodies whole and rely on zstd.** Measured: a 5.4 MB body took 2.2 MB whole, and 36 KB as a
  delta. Compression alone does not remove the repeated part.
- **Chunked or message-level dedup of raw bodies** (ADR 0004's rejected option). The stored bytes would
  no longer be the wire bytes, and it is more code than this needs.
- **A delta against the previous body of the same call chain.** Every delta would then lean on
  another, so one damaged body would take a whole chain with it. Only full copies are bases.
- **A `.delta` name without the full copy's hash.** Two writers could choose different full copies for
  one body, and the row could name one while the file holds the other (D5).
- **Convert all old bodies in a migration.** A migration that reads and rewrites gigabytes would hold the
  start of the gateway. The background job converts them while the gateway serves.
- **Encode each body twice to pick the smaller form.** Doubles the write cost. The size rule judges the
  delta that was just written.

## Consequences
- **Smaller.** Measured with zstd at the levels in use (made-up conversations, body and base differing by
  five messages of 16 KB): a 5.4 MB body is 36 KB as a delta against 2.2 MB whole, and a 12.8 MB body is
  779 KB against 5.1 MB. Encoding a 5.4 MB body takes 25 ms, decoding it 1.9 ms.
- **Store measured against `main`** (four sessions at once, 300 calls each, growing to 5 MB, 1,200 calls
  and 3.0 GB written): the store is 124 MB, against 1,180 MB on `main`. Time of a write, mean, 95th
  percentile and longest: 51, 102 and 220 ms, against 33, 55 and 137 ms. The most memory of the process is
  504 MB, against 296 MB. No call was dropped in either. Converting 1,200 bodies took 75 s (63 s for 1,000),
  pauses included.
- **One-way upgrade.** Schema 10 is written when the gateway starts. A gateway older than this one cannot
  open the store afterwards: it refuses with `schema newer than gateway`. A backup first is the way back
  ([capture.md section 7](../capture.md#7-back-up-the-store)).
- **A damaged full copy takes its deltas with it.** Up to 24 deltas read a full copy. If the full copy is
  lost, they show `[content unavailable]`. When the same body is sent again, it is stored whole and the
  row heals (D10); a body that is not sent again stays unavailable.
- **More memory while writing.** The encoder's window must reach over the full copy and the body together,
  so one encode allocates up to about 24 MB, and the store keeps recent full copies in memory, within a
  fixed total (64 MiB for recording, 32 MiB while converting). Two deltas are made at a time.
- **A reader can meet a conversion.** A row switches and its old file goes, so a reader that takes the row
  reads it again once. Every process that reads does this, the command line too.
- **Reversing** means an engine change or a rewrite of every delta back to a full copy. The stored hash does
  not change, so the rebuild is checked against it.
