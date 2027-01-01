---
feature: 078-store-shrink
kind: feat
created: 2027-01-01
branch: feat/078-store-shrink
status: draft
---

## Problem
Each call sends the whole conversation again, and the store keeps each request body whole. In a
store that is used daily, request bodies take most of the space. The store grows with the square of a session's length.

## Goal
A request body is stored as a small difference to an earlier body of its session. Bodies stored before
the upgrade are converted in the background. What can be read today reads the same afterwards.

## Non-goals
- No change to response bodies, parsed content, or bodies up to `InlineMax`.
- Making `gateway.db` itself smaller (079).
- No setting and no button. `internal/core/` is unchanged.

## The five rules
- **R1** — A body that can be read today reads the same, byte for byte. One that cannot be rebuilt right
  is "not stored", never a wrong body.
- **R2** — The old file of a body goes only after its delta was read back from the disk, rebuilt, its hash
  was right, and the row was switched.
- **R3** — A full copy is never removed while a delta needs it.
- **R4** — A stop at any moment (crash, full disk, shutdown) loses nothing that was stored.
- **R5** — Recording comes first: the client never waits for this, and no call is dropped because of it.

## Acceptance criteria
### How a body is stored
- **AC1** — A request body shall be a full copy or a delta against one full copy, never against a delta;
  this is checked inside the write transaction.
- **AC2** — Migration 10 shall add `content.base` and its partial index, and rewrite no content row.
- **AC3** — The full copy shall be the one of the session's last few with the longest common start.
- **AC4** — A new full copy shall be stored when the deltas on the present one add up to its stored size,
  its group has 25 calls, its last delta was half its stored size or more, or there is no session key or
  no usable full copy.
- **AC5** — Above a written size limit a body shall be stored whole.
- **AC6** — When a full copy that was lost is stored again, its deltas shall read again.

### Reading and cleanup
- **AC7** — A reader that meets a row while it is converted shall still get the body.
- **AC8** — A cleanup shall keep a full copy while a delta needs it, remove it with the last one, and
  remove the files of either form that no row uses. Its preview shall name the bytes really given back.

### Old bodies
- **AC9** — Some time after the start the gateway shall convert the old request bodies, newest sessions
  first, one at a time with pauses, standing still while a call is recorded or a cleanup runs.
- **AC10** — It shall go on at the next start, and never try a missing, damaged or unsuited body twice.
- **AC11** — With less than 1 GiB free or a write that fails for lack of space it shall wait, log once
  and try again later.

### What a person sees
- **AC12** — Settings, Storage shall show the progress on the line of the total while it runs, and nothing
  of it when it is done.
- **AC13** — `gateway storage`, with `--json`, shall give the split and the progress, with the gateway
  running or stopped. `gateway doctor` shall give one line, never a failure.
- **AC14** — A failed tool call and "Not tied to one tool call" shall no longer be items of "Needs a
  look", and stay visible where they happened.

### The check script
- **AC15** — `store-shrink-check.py` shall convert a copy of the store, compare every request body, print
  PASS or the number that failed, and never change the real store.

## Edge cases
- **E1** — The full copy goes between the choice and the insert → this body is stored whole (AC1).
- **E2** — The same body is sent again → nothing is written twice, and a missing file is healed (AC6).
- **E3** — A body is a full copy for one session and used by another → it stays for both (AC8).
- **E4** — A cleanup from the command line beside the running gateway → every check is made under the
  store's write lock (AC8).
- **E5** — The power fails after the switch → the switch was synced before the old file went (R4).
