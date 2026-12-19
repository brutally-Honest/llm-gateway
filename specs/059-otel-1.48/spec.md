---
feature: 059-otel-1.48
kind: chore
created: 2026-12-19
branch: chore/059-otel-1.48
status: done
---

## Problem
Dependabot PR #97 bumps six Go modules: prometheus/common 0.72.0 → 0.74.0; otel,
otel/sdk, otel/trace and otlptracehttp 1.47.0 → 1.48.0; proto/otlp 1.11.1 → 1.12.0. Its
macOS CI job failed, but in `TestRun_UIServesAtOnceAndKeepsAViewCache`
(`stat …/view-cache/<id>/m/.tmp-…: no such file or directory`), a test that does not touch
the updated modules. The test globs `*`, which also matches the writer's `.tmp-*` file,
and can stat that name after the writer renamed it.

The updates also change behaviour: otlptracehttp 1.48 retries a refused connection where
1.47 failed at once, so with the trace collector down the first `trace export failed`
warning and the stop of the gateway may come later than docs/observability.md says. They
pull in two new indirect modules, `github.com/pandatix/go-abnf` and
`github.com/cenkalti/backoff/v7`. Upstream also fixed GHSA-g3pw-h497-xqr9 (credentials in
exporter diagnostics).

Two process changes ride along. Dependabot checks weekly, which yields more update PRs
than needed. AGENTS.md requires the human's go-ahead for every push and PR, even for
dependency updates and docs that CI fully checks.

This change touches no provider, client or protocol axis; `internal/core/` is unchanged.

## Goal
The six updates land on our own branch with the flaky test fixed, the new indirect
modules reviewed, and the docs saying what the gateway does now when the trace collector
is down. Dependabot runs monthly, and agents push branches, open PRs and auto-merge the
small ones on their own, within the rules in AGENTS.md.

## Non-goals
- Changing `internal/ui/disk_cache.go` or any other non-test code for the flaky test.
- Turning off or tuning the exporter's retry, or changing `traceFlushTimeout`.
- Any module update beyond the six in #97 and what they pull in.
- Editing #97. It is closed only after this PR merges, as a replaced PR.

## Acceptance criteria
- **AC1** — `TestRun_UIServesAtOnceAndKeepsAViewCache` shall ignore `.tmp-` names and poll
  until a final memo file exists, keeping every permission assertion. With a temporary
  delay before the writer's rename, the old test fails and the new one passes; without it
  the new test passes under `-race -count=50`.
- **AC2** — Every other test that lists or walks the view cache while the writer may run
  is checked for the same race; the list is in research.md, and only ones with the race
  are fixed.
- **AC3** — go.mod and go.sum shall equal those of #97's head commit
  1c8c738d97c205bf68e45f107591533b5f2abd12; `go mod tidy` leaves both unchanged,
  `go mod verify` passes, and the `go` line stays 1.26.12.
- **AC4** — research.md shall record, for each new indirect module: which packages import
  it (`go mod why -m`), whether it is linked into the gateway binary (`go version -m`),
  and its licence; plus the binary size before and after (CGO_ENABLED=0, -trimpath, same
  VERSION) and the govulncheck v1.10.0 result.
- **AC5** — ADR 0018 shall carry a dated note with the versions now in use and why
  go-abnf and backoff/v7 were accepted; the original decision text is unchanged.
- **AC6** — research.md shall record, measured on 1.47 and on 1.48 against a closed
  loopback port: time to the first `trace export failed` warning, time to stop with spans
  queued, and the log lines seen.
- **AC7** — A test using the real exporter and a closed loopback port shall show a proxied
  call returns 200, the gateway exits with exitOK, and the trace flush stays bounded by
  `traceFlushTimeout` with a generous margin; it passes under `-race -count=20`.
- **AC8** — docs/observability.md "Traces: off by default" shall state when the first
  warning appears and that a short collector outage may be ridden out by the retry.
- **AC9** — specs/021-self-observability/research.md shall have a new dated line under
  D16 pointing to 059; the old entry is unchanged.
- **AC10** — CHANGELOG.md shall have an `[Unreleased]` section above 1.0.1 covering the
  otel update, the changed behaviour with the collector down, and GHSA-g3pw-h497-xqr9,
  with no claim that the gateway was affected unless proved.
- **AC11** — specs/059-otel-1.48/pr.md shall link this spec, list each criterion with its
  evidence, say it replaces #97, and explain that #97's CI failure was the flaky test.
- **AC12** — `make verify` passes on the final commit with a clean tree.
- **AC13** — `.github/dependabot.yml` shall check both ecosystems (gomod,
  github-actions) monthly.
- **AC14** — AGENTS.md shall let agents push feature branches and open PRs without
  asking; set auto-merge (`gh pr merge --auto --merge`) only for small fixes, docs and
  dependency updates; open and stop for features and any PR changing `install.sh`; fix
  and push again on a CI failure; never push to main, force-push, bypass hooks, tag or
  release; run only related tests while working and `make verify` once at the end; and
  group small fixes into one PR, one commit each. No other line in AGENTS.md contradicts
  this.

## Edge cases
- **E1** — The glob sees only a `.tmp-` file on a poll → keep polling until the deadline;
  a temp name is never stat'ed. (AC1)
- **E2** — `#97`'s head moved from 1c8c738 → stop and ask; nothing is taken. (AC3)
- **E3** — `go mod tidy` changes go.mod or go.sum → stop and show the diff. (AC3)
- **E4** — A new module other than go-abnf and backoff/v7 → stop and ask. (AC4)
- **E5** — With the collector down a request is slowed or fails, or stop is not bounded
  → stop and ask. (AC6, AC7)
