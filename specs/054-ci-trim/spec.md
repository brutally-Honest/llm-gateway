---
feature: 054-ci-trim
kind: chore
created: 2026-12-08
branch: chore/054-ci-trim
status: done
---

## Problem
Every PR runs `make verify` on Linux and macOS (ADR 0019), even one that only edits docs
or specs. The macOS job is the slow one, and most PRs before v1.0.0 change no Go code, so
they wait on runs that cannot find anything.

## Goal
CI runs only the verify jobs a PR's changed files can affect. A push to main still runs
both. The required checks on main always report, as passed or skipped, so no PR hangs at
"Expected: waiting for status".

## Non-goals
- No change to what each verify job runs (scan, lint, tests).
- No change to branch protection on GitHub.
- No change to the local pre-push gate, which still runs `make verify` on every push.
- `internal/core/` is unchanged: this touches only `.github/` and docs.

## Acceptance criteria
- **AC1** — When a PR changes only docs, the workflow shall run neither verify job.
- **AC2** — When a PR changes anything else, the workflow shall run Linux verify.
- **AC3** — When a PR changes `*.go`, `go.mod`, `go.sum`, `install.sh`, the `Makefile`,
  a `testdata` directory or `.github/`, the workflow shall also run macOS verify.
- **AC4** — When a commit is pushed to main, the workflow shall run both verify jobs.
- **AC5** — Which jobs run shall be decided from the changed files by a first job, not by
  workflow-level path filters.
- **AC6** — A doc that a test reads shall count as code.
- **AC7** — The checks main requires, `verify (ubuntu-latest)` and `verify (macos-latest)`,
  shall keep their names and always report, as passed or skipped.
- **AC8** — When a new commit is pushed to a PR, the workflow shall cancel that PR's older
  run.
- **AC9** — Dependabot PRs shall follow the same rules.
- **AC10** — Any new action shall be pinned by full commit sha.
- **AC11** — The behaviour shall be described in one short section of the release docs,
  and the roadmap shall have a Done line.

## Edge cases
- **E1** — The changes job fails or the diff is empty → both verify jobs run (AC7).
- **E2** — A PR edits `docs/install.md` → Linux verify runs (AC6).
- **E3** — A PR edits a README under a `testdata` directory → Linux and macOS run (AC3, AC6).
- **E4** — Two quick pushes to main → neither run is cancelled (AC4).
