---
feature: 067-macos-ci
kind: fix
created: 2026-12-25
branch: fix/067-macos-ci
status: done
---

## Problem
The macOS verify job is often cancelled after 15 minutes with no steps. main requires it, so
the PR waits until a person restarts it, sometimes five times. The cause is GitHub: it is
short of arm64 Macs and gives up on a job that got none in 15 minutes (research N1-N3).

## Goal
Nobody restarts a macOS job by hand. macOS runs only when it can find something, plus once
a night on main, on a macOS version that changes only when we change it.

## Non-goals
- No change to what each verify job runs, or to branch protection on GitHub.
- No longer wait for a machine: GitHub's 15 minutes cannot be changed from a workflow.
- `internal/core/` is unchanged: this touches `.github/`, `test/ci/` and docs.

## Acceptance criteria
- **AC1** — The macOS job shall run on a fixed macOS version, and keep the check name
  `verify (macos-latest)`, which main requires.
- **AC2** — When a macOS job was cancelled because no machine took it, CI shall restart that
  job alone, again and again, until it gets one or has been restarted 12 times.
- **AC3** — When the macOS job failed, was stopped for another reason, or belongs to a PR run
  that a newer push replaced, CI shall not restart it.
- **AC4** — When 12 restarts found no machine, the retry run shall fail and say so.
- **AC5** — When a push to main changes nothing macOS verify is for, CI shall run Linux only.
- **AC6** — Once a night, CI shall run macOS verify on main.
- **AC7** — When several commits reach main in a row, CI shall run each at once: none waits
  for, or is cancelled by, another.
- **AC8** — The release checklist shall say how to get both results on the release commit.

## Edge cases
- **E1** — GitHub refuses a restart → it is tried again, five times at most (AC2).
- **E2** — GitHub still shows the old attempt just after a restart → it is not restarted
  twice (AC2).
- **E3** — A newer run exists on main → the older one is still retried: they do not share a
  concurrency group (AC2, AC7).
- **E4** — The pushed range cannot be read → both jobs run (AC5).
