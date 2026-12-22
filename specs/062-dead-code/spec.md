---
feature: 062-dead-code
kind: chore
created: 2026-12-22
branch: chore/062-dead-code
status: draft
---

## Problem
The repo has grown over sixty specs in three months and holds things nobody has checked
since: manual checks for finished specs, functions and CSS rules that may have lost their
last caller, and docs that may describe what is gone. A reader, human or agent, cannot tell
what is still needed, and every search and review pays for the rest.

Two defects found since 1.1.0 go in the same change:
- `TestPrune_HiddenSessionBatchesDoNotGrowWithIt` failed once on macOS CI, at 255 ms against
  a limit of 252 ms. The limit comes from one timing on the same busy runner, so one slow
  moment fails the build with nothing wrong.
- The 1.1.0 changelog tells users to stop the gateway and back up `capture.dir`. On macOS
  `launchctl bootout` returns before the gateway has exited, so a copy made right after it
  can catch the gateway still writing, and that backup may be the only way back to 1.0.x.

## Goal
Every tracked file has a written reason to be there, or is gone. What a user or an agent can
notice changes only where the owner said so. The prune test fails when batches grow with the
session and never because a runner is slow. A user who follows the docs gets a backup that is
whole, and can see that it is.

## Non-goals
- Any behaviour change the owner did not approve in `inventory.md`.
- Refactoring, renaming or merging code that is in use.
- Removing store migrations, `specs/`, `docs/decisions/`, testdata a test uses, a security
  check, or anything the release, `install.sh` or CI needs.
- Rewriting git history: a removed file stays in it.
- New dependencies. The analysis tools run with `go run` and are not added to `go.mod`.

`internal/core/` changes only if the inventory marks something in it for removal; no
provider, client or protocol axis is touched.

## Acceptance criteria

### Round 1: the inventory (no code changes)
- **AC1** — `inventory.md` shall name every file of `git ls-files` exactly once, grouped by
  folder, with what it is, why it is needed, what uses it, what happens if it is removed,
  and a verdict: keep, remove or ask.
- **AC2** — Every remove and ask verdict shall rest on evidence from a tool or a file:line,
  recorded in the inventory. Anything a user or an agent could notice is ask, never remove.
- **AC3** — `testdata/sessions/claude-code-task` shall be scanned for personal data and
  secrets, and the findings reported by kind and place, never by value.
- **AC4** — When the inventory is pushed, the work shall stop until the owner replies
  "approved"; the owner may change verdicts first.

### Round 2: after approval
- **AC5** — Everything marked remove, and every ask the owner decided to remove, shall be
  gone, one commit per logical group. When a removal makes a test, lint, build or CI check
  fail, it shall be put back and marked keep with the reason.
- **AC6** — No current doc shall link to a removed file or describe a removed thing.
- **AC7** — The prune lock test shall pass 50 runs in a row (`-count=50`), and shall pass on
  a runner that stalls once in a while. It shall still fail when the defect it guards (a
  batch that sorts every remaining hook event) is put back.
- **AC8** — Wherever the docs or the changelog tell the user to stop the gateway and copy
  `capture.dir`, they shall say how to wait until the process is gone, on macOS and on Linux,
  and how to check the copy with SQLite's `PRAGMA integrity_check`. `docs/capture.md` shall
  hold these steps once, and the 1.1.0 upgrade note shall link to them.
- **AC9** — `CHANGELOG.md` [Unreleased], `docs/roadmap.md` and this spec shall say what
  changed, and `make verify` and CI shall pass.

## Edge cases
- **E1** — A file only history refers to (a spec, an ADR, a past changelog entry) → that is
  not a use; the mention stays as written and points at nothing (AC5).
- **E2** — A function used on one operating system only → not dead (AC2).
- **E3** — A CSS class whose name is built at run time → not dead while any value can produce
  it (AC2).
- **E4** — A file removed because it holds personal data → still in git history and in past
  releases; the inventory says so (AC3).
- **E5** — The gateway never exits after the stop command → the wait step ends with a message
  instead of waiting for ever, and the user is told not to copy yet (AC8).
