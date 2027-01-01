---
feature: 079-message-rows
kind: feat
created: 2027-01-01
branch: feat/079-message-rows
status: draft
---

## Problem
Each call sends the whole conversation again, and the store keeps one row for every older message of
every call. In a store that is used daily those repeated rows are two thirds of the database, and they
grow with the square of a session's length.

## Goal
The rows a call has in common with an earlier call of its session are stored once. A store from before
is brought to this form by the upgrade, which also makes the database file smaller. What can be read
today reads the same afterwards.

## Non-goals
- No change to content, request bodies, or what a page, an export or a command shows.
- No sharing between sessions, and no share of a share.
- No setting. `internal/core/` is unchanged.

## The five rules
- **R1** — `Events` of a call gives exactly the rows it gives today: every column, the same order.
- **R2** — A row that a call still needs is never removed, and neither is content such a row names.
- **R3** — The old rows go only after the list of every call was compared with its new form, in the same
  transaction.
- **R4** — A stop at any moment (crash, full disk, Ctrl+C, shutdown) leaves a store that opens and has
  lost nothing.
- **R5** — Recording and the session pages are not slower than before.

## Acceptance criteria
### How a list is stored
- **AC1** — A call shall have a full list, or share the first rows of one call that has a full list and
  store its own rows; the write transaction checks that it is never a share of a share.
- **AC2** — Only request history that is equal in every column except `request_id` shall be shared. The
  request row, the answer, usage and everything after the shared run stay the call's own.
- **AC3** — The full list shall be the one with the longest equal run among the full lists the session
  used last.
- **AC4** — A new full list shall be stored when the own rows of the calls since add up to its length,
  when sharing saves less than half of the call's rows, or when there is no session or no usable list.

### Cleanup
- **AC5** — A cleanup shall delete the calls of a marked session newest first, and never a call that
  another still shares from, whatever its time.
- **AC6** — A call stored while its session is cleaned up shall not share from a call that is marked.

### The upgrade
- **AC7** — Migration 11 shall build the new form, compare every call, and only then drop the old rows;
  a difference rolls back and names the call.
- **AC8** — After it the file shall be rewritten. When that fails the store is right and only not
  smaller; the next start tries again, and doctor says so.
- **AC9** — With too little free space the upgrade shall not start, and say how much is needed.
- **AC10** — SQLite's temporary files shall be in the store's folder.
- **AC11** — A command that reads during the upgrade shall say that the store is being upgraded.
- **AC12** — `gateway install` shall stop the service, upgrade the store with progress, then start the
  service; when the upgrade fails the gateway that ran before is started again where that is possible.
- **AC13** — A gateway that is started in another way shall upgrade before it listens, with progress in
  its log.

### The check scripts
- **AC14** — `store-shrink-check.py` shall upgrade a copy and compare every call's list between the old
  and the new code.
- **AC15** — `upgrade-check.py --copy-first` shall run that first, and touch nothing when it fails.

## Edge cases
- **E1** — A call is stored later than one that started after it → it may share only from a call that
  started before it (AC3, AC5).
- **E2** — A conversation is compacted or edited → the equal run is short, so a full list is stored (AC4).
- **E3** — Two programs open an old store at once → one upgrades, the other waits (R4).
- **E4** — A gateway from before the upgrade still runs → the database refuses to delete a shared row (R2).
