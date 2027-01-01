---
status: accepted
date: 2027-01-01
---

# 0034 — A call's repeated messages are stored once

## Context
Each call sends the whole conversation again, and the store kept one `events` row for every message
of that conversation in every call. A session's rows grow with the square of its length. ADR 0033
named the same growth for request bodies and fixed it for bodies only.

The forces:
- **Reads.** A session page or an export reads the whole list of a call. The longest session (698,154
  rows) read in 1.5 to 1.6 s, against 1.5 to 2.0 s before the change.
- **Recording.** A call of 2,473 rows is recorded in 9 ms (median), against 107 ms.
- **Fidelity.** `Events` of a call gives the same rows, every column, in the same order (spec 079, rule R1).
- **Disk.** On a made-up store of 17,650 calls and 4.0 million rows (2,312 MiB), the upgrade leaves 0.62
  million rows in a 371 MiB file. It must lose no row, and a stop at any point must leave a store that opens.

## Decision
Each session has one full list, and its later calls share from it. A call either stores its whole list,
or shares rows 1 to `up_to` of one earlier call of its session that has a full list, and stores only its
own rows: the request (`seq` 0), the answer, usage and everything after the shared run. `event_shares`
(`request_id`, `source`, `up_to`) records which.

- Only request history that is equal in every column except `request_id` is shared.
- Never a share of a share. The write transaction checks it.
- The source is the full list, among those the session's last 64 calls use (at most eight), with the
  longest equal run.
- A new full list is stored when the own rows of the calls since would add up to its length, when sharing
  saves less than half of the call's rows, or when there is no session or no usable list.
- A cleanup deletes calls newest first, and never deletes a call that another still shares from.

## Why the argument at the top of refs.go still holds
`refs.go` says that every hash a kept call needs is reachable from one of its own event columns or from
`event_content`. Sharing keeps that:
- A shared row is a row of a stored call, the source. The sharing call's columns read it, so its hash
  is named there.
- The source cannot be deleted while a call shares from it. `event_shares.source` is a foreign key to
  `exchanges`; the trigger `events_shared` refuses to delete a row that a share covers; and a cleanup
  skips such a source and, when nothing else is left, gives the sharing call its own rows first (D6).
- So the column names that hash until the sharing call is deleted or has its own copy. A deleted call
  queues only the hashes of its own rows.
- `event_content` is worked out from the whole list (`readCall` reads `listSQL`), so what no column and no
  link reaches is still listed for the call.

## Reasoning
- **Thesis.** One full list per session, and later calls share its rows. A read is still one statement,
  and the made-up store goes from 2,312 MiB to 371 MiB.
- **Antithesis.** A chain, where each call shares from the call before it. It is much smaller: 0.02 GiB
  against 0.27 GiB for one full list. Its strongest case: the store is the cost people feel, and the view
  cache keeps each built session, so the slower walk is paid once per view. Measured, a chain reads 3.5
  times slower than one full list.
- **Synthesis.** Keep one full list. The page and the export wait for every read of a long session, and
  the chain costs 3.5 times as long on it, for 0.25 GiB saved on a made-up store. One full list keeps reads
  as fast as before and still removes most of the size.
- **Flip.** Choose the chain if disk size becomes the limit and read time does not (long sessions are rare
  or their reads are cached for good), or if the walk can be kept off the reads that people wait for.

## Alternatives
- **Compress the rows.** Every row and its index stay, so the repeated part still costs space. Not measured.
- **Drop the old table and parse each body at read time.** Every read parses again. Not measured.
- **Share across sessions.** Not a goal. A session is the unit that a cleanup hides and deletes, and a share
  across sessions would tie two cleanups together.

## Consequences
- **One way.** A gateway older than this one cannot open the store; it refuses with `schema newer than
  gateway`. The way back is a backup ([capture.md section 7](../capture.md#7-back-up-the-store)). Reversing
  the decision means a migration that gives every sharing call its own rows and drops `event_shares`, checked
  by comparing the lists as the upgrade does.
- **Free space.** The upgrade needs room: about twice the size of the database plus 16 MiB for the rewrite,
  and room for the new rows. `gateway install` checks this before it stops the gateway
  ([capture.md section 8](../capture.md#8-upgrading-to-schema-11), [install.md](../install.md#upgrading-the-store)).
- **Cleanup.** A call stays while a newer call, which is kept, still shares from it. Calls can be stored out
  of order (a session file can bring an old call later), so this case is real.
- **Sharing rules.** A call shares only from a call that started at the same time or earlier (D3), and never
  from a call a cleanup has marked.
- **Memory.** The digests of the last full lists are kept, 16 MiB at most (D4). The upgrade used at most
  51 MiB on the made-up store.
- **Measured** (made-up store above): the upgrade took 45 s (sharing 25 s, comparing 12 s, removing 4 s,
  rewriting 4 s). A call of 2,473 rows is recorded in 9 ms (median), against 107 ms. Reading the longest
  session takes 1.5 to 1.6 s, against 1.5 to 2.0 s. The full numbers are in
  [specs/079-message-rows/research.md](../../specs/079-message-rows/research.md).
