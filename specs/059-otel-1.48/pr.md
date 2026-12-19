# PR: update otel to 1.48 and prometheus/common to 0.74, fix the flaky view-cache test, monthly dependabot, agent push rules (spec 059)

Spec: [`specs/059-otel-1.48/spec.md`](spec.md). Branch `chore/059-otel-1.48` from main
(2bfd1b3), one commit per item; each commit's git note carries the same evidence.
Decisions are D1–D7 in `research.md`; no new ADR, and a dated note in ADR 0018 records
the versions and the two new indirect modules. `internal/core/` is unchanged; no
provider, client or protocol axis is touched.

**Replaces #97.** This PR takes #97's go.mod and go.sum unchanged (head
1c8c738d97c205bf68e45f107591533b5f2abd12) and adds the test fix, the collector-down check
and the docs. #97 can be closed once this merges.

**#97's CI failure was the flaky test, not the updates.** Its macOS job failed in
`TestRun_UIServesAtOnceAndKeepsAViewCache` with `stat …/view-cache/<id>/m/.tmp-…: no such
file or directory`. The test globbed `*`, which also matches the view-cache writer's
`.tmp-` file, and stat'ed that name after the writer had renamed it. The race does not
involve otel or prometheus; it reproduces on main's code with two forced delays (below).

## Commits

| Item | Commit |
|---|---|
| Spec | `docs(spec): add spec 059 for the otel 1.48 update` |
| 1 — flaky test | `test(ui): skip the writer's temp file when finding the memo` |
| 2 — dependencies | `build(observability): update otel to 1.48 and prometheus/common to 0.74` |
| 3 — tracing with the collector down | `test(observability): bound the stop when the trace collector is down` |
| 4 — changelog and PR text | `docs(changelog): note the otel 1.48 update and collector-down behaviour` |
| GHSA wording | `docs(changelog): say malformed otlp settings never reached our log` |
| Dependabot monthly | `ci(repo): check dependabot updates monthly instead of weekly` |
| Agent push rules | `docs(repo): let agents push branches, open prs and auto-merge small ones` |
| Spec record | `docs(spec): add the dependabot and push-rule items to spec 059` |

## Acceptance criteria and evidence

| AC | Evidence |
|---|---|
| AC1 — test skips `.tmp-` names, keeps permission checks; old fails, new passes | With a temporary 200 ms delay before the writer's rename plus a 300 ms pause between the test's glob and stat, the old test failed 3/3 with the CI message (`stat …/m/.tmp-1759096832: no such file or directory`); the new one passed. The writer delay alone did not make the old test fail (D2). Delays removed; `disk_cache.go` unchanged. `-race -count=50` → ok |
| AC2 — other view-cache listers checked | research.md Notes lists every place checked, with file:line and verdict; none has the race, so only the one test changed |
| AC3 — go.mod/go.sum from 1c8c738, tidy clean, verify ok | FETCH_HEAD = 1c8c738d97c205bf68e45f107591533b5f2abd12; `go mod tidy` left both byte-identical; `go mod verify` → all modules verified; `go 1.26.12` |
| AC4 — new modules reviewed, size, govulncheck | go-abnf v0.5.5 (MIT, via `prometheus/common/expfmt`, linked) and backoff/v7 v7.0.3 (MIT, via otlptracehttp's retry, linked). Binary 36,164,109 → 36,262,135 bytes (+98,026, +0.27 %). govulncheck v1.10.0: no vulnerabilities |
| AC5 — ADR 0018 dated note | `**Note 2026-12-19 (spec 059)**` at the end of ADR 0018; original text unchanged |
| AC6 — 1.47 vs 1.48 measured | First warning, call made at start-up: 1.47 ≈ 5.0 s, 1.48 ≈ 15.0 s (in general 10–15 s after the first span, D6). Stop with spans queued: 1.47 ≈ 1–3 ms, 1.48 ≈ 2.00 s with `trace flush failed` (`context deadline exceeded`). Calls 200, ~1–4 ms on both. Table and log lines in research.md |
| AC7 — real exporter, closed port, bounded stop | `TestRun_TracingCollectorDownDoesNotSlowCallsOrStop`: 3 calls 200, exit `exitOK`, stop ≤ `traceFlushTimeout` + 5 s. `-race -count=20` → ok (42.3 s). A flush made unbounded on purpose fails it at 10.0 s |
| AC8 — docs/observability.md | "Traces: off by default" says the first warning comes 10–15 s after the first span, a short outage may be ridden out by the retry, and a stop waits up to 2 s then logs `trace flush failed` |
| AC9 — 021 research D16 | New dated line under D16 pointing to 059; old entry unchanged |
| AC10 — CHANGELOG `[Unreleased]` | `### Changed` (otel update, collector-down behaviour) and `### Security` (GHSA-g3pw-h497-xqr9 as an upstream fix; in 1.47 malformed header and endpoint settings went only to OTel's logger, which the gateway discards, so they never reached its log; D5, D7) |
| AC11 — this file | — |
| AC12 — `make verify` | Passes on the final commit with a clean tree |
| AC13 — Dependabot monthly | `.github/dependabot.yml`: both `interval: monthly` |
| AC14 — AGENTS.md push rules | New "Pushes and pull requests" under Workflow; step 4, the Enforcement hook line and "Always stop and ask first" (external services, push/merge, hook bypass) changed to match |

## Deviations from the spec
- AC1's proof needed a second temporary delay, in the test, to put the rename between
  the glob and the stat (D2).
- The "short outage may be ridden out" wording comes from the retry source (first retry
  after 5 s ±50 % inside the 10 s export timeout), not a measured recovery (D4).

## Behaviour change to know about
With tracing on and the collector down, stopping the gateway now takes up to 2 s longer,
and the last batch of spans is dropped with a `trace flush failed` line. A stop before the
first warning (10–15 s into an outage) logs no `trace export failed` line at all.
Requests are not slowed or failed.
