# fix: phase-1 quick wins (spec 050)

Spec: [specs/050-phase1-quick-wins/spec.md](spec.md) · decisions: [research.md](research.md)

Nine small fixes, one commit each, in this order: #7, #8, #16, #17, #21, #15, #14, #18, #19.
Then, in this PR at the human's request: the Go and module bumps that clear govulncheck, a
fix so 429 replies no longer echo the key (AC17), and #19's SOCKS5 test moved to fake time.
`make verify` passes on the branch head (lint, `go test -race ./...`, 314 web tests), and
`govulncheck@v1.10.0 ./...` finds no vulnerabilities.

## Acceptance criteria and evidence

| AC | Item | Evidence |
|---|---|---|
| AC1 Origin / Sec-Fetch-Site → 403, nothing stored | #7 | `TestGuardRefusesBrowserHeadersBeforeAnyHandler` (proxy route, `/metrics`, `/healthz`; Origin URL and `null`; handler reached 0 times); manual curl with `Origin` → 403 (D4) |
| AC2 non-loopback Host → 421, nothing stored | #7 | `TestGuardRefusesNonLoopbackHostBeforeAnyHandler`, `TestGuardMetricsExemptionIsExact` (`/metricsX`, `/metrics/`, `/metric%73`), `TestLoopbackHost`; manual curl with a non-loopback Host → 421 (D4) |
| AC3 recorded Claude Code shapes replay unchanged | #7 | golden and replay tests pass with no assertion or testdata change; test request fixtures moved from `Host: gateway.local`/`x` to `127.0.0.1`. Live: native (Bun) `claude -p "say hi"` went through the gateway at 4fec3c0 and its session shows in the UI (D3) |
| AC4 `/metrics` with `host.docker.internal:7197` → 200 | #7 | `TestGuardLetsMetricsBeScrapedFromDockerHost`; manual curl to `/metrics` with `Host: host.docker.internal:7197` → 200 (D4) |
| AC5 `Sec-Fetch-Mode` alone is forwarded | #7 | `TestGuardForwardsSecFetchModeAndLoopbackHosts`. Supporting: Node v25 fetch probe (D3); native (Bun) `claude -p "say hi"` proxied at 4fec3c0, session in the UI (D3) |
| AC6 log lines carry a fingerprint, not the key | #8 | `TestMiddleware_RejectedLogsFingerprintNotKey`, `TestMiddleware_UsageMissingLogsFingerprintNotKey`, `TestMiddleware_RejectionLogsOneLine` |
| AC7 serve failure cuts tunnels at once, exits in about 2 s | #16 | `TestRun_ServeFailureCutsTunnelsAtOnce` (5.03 s timeout before, ~0.01 s after) |
| AC8 `hooks --help` / `-h` → usage, exit 0 | #17 | `TestHooks_HelpPrintsUsageExitsZero` |
| AC9 `dump` bad flag → parser message, exit 2 | #17 | `TestDump_BadArguments` |
| AC10 pinned govulncheck fails CI on a reachable vuln | #21 | `.github/workflows/verify.yml` step "Vulnerability scan (Linux)", `govulncheck@v1.10.0`. Local run on go1.26.11 after the bumps: "No vulnerabilities found.", exit 0 (D11) |
| AC11 Dependabot for gomod and github-actions; actions SHA-pinned | #21 | `.github/dependabot.yml`; no action pin changed |
| AC12 cut non-streamed reply stored partial, no error log | #15 | `TestParse_CutJSONResponseStoredPartial` (`upstream_dropped`, `client_left`, end to end), `TestParse_IncompleteJSONResponse`, `TestParse_IncompleteFlagLeavesStreamUnchanged`, `TestSink_CutNonStreamedReplyIsPartial` |
| AC13 failed catch-up closes the session's streams | #14 | `TestHub_FailedCatchUpDropsTheSessionsStreams` (`-race -count=50`), `go test -race -count=20 -run TestHub` |
| AC14 at most the cap's checkpoints at once | #18 | `TestRunner_ScanLimitCapsConcurrentCheckpoints` (`testing/synctest`) |
| AC15 stop during a slot wait returns at once | #18 | `TestRunner_ScanLimitWaiterReturnsOnStop`; also `TestRunner_ScanLimitPanicFreesSlot` |
| AC16 named tests for failed dial, half-close, SOCKS5 timeout | #19 | `TestNetProxy_FailedDialAnswers502`, `TestNetProxy_ConnectHalfCloseFromClient`, `TestNetProxy_ConnectHalfCloseFromUpstream`, `TestNetProxy_Socks5HandshakeStallDisconnects` (fake time, exact 10 s; D19); each mutated to fail |
| AC17 403/429 replies never hold the key; 429 names it by fingerprint | #8 | `TestMiddleware_RepliesNeverEchoTheKey` (failed on the old code: the 429 body held the key), `TestMiddleware_429Response_HeadersAndEnvelope` (D18) |

Every new test was shown failing on the old code first, except AC4/AC5 (which pass before
by design) and #19 (test-only; mutation checks instead).

## Dependency bumps (approved by the human, one commit each)

Go 1.25 no longer gets security patches: Go 1.27 is out, and Go supports only the two newest
releases. So the `go` line moves to 1.26.11, the newest 1.26 patch.

| Module | From | To | Fixes |
|---|---|---|---|
| Go (`go.mod` `go` line) | 1.25.4 | 1.26.11 | standard-library findings |
| `go.opentelemetry.io/otel/*` | v1.46.0 | v1.47.0 | GO-2026-6974 |
| `github.com/andybalholm/brotli` | v1.2.5 | v1.2.8 | GO-2026-6888 |
| `github.com/klauspost/compress` | v1.20.1 | v1.20.5 | GO-2026-6865 |
| `golang.org/x/net` | v0.58.0 | v0.63.0 | GO-2026-6610, 6611, 6612, 6617 |
| govulncheck pin in CI | v1.7.0 | v1.10.0 | newest; builds on Go 1.26 |

Go also moved some indirect modules with these: x/sys, x/text, grpc and genproto.
`make verify` and the golden/replay tests passed after each bump.

## Deviations from the spec and the plan

- **Building from source now needs Go 1.26.11 or later** (was 1.25.4). `docs/install.md` says so.
- **AC17 is new.** The human added it to this PR after review. It extends #8 from log lines
  to replies (D18).
- #15 names the field `ResponseIncomplete`, not the plan's `ResponseCut`, to mirror
  `RequestIncomplete` (D6). It is the one `internal/core` change: a neutral bool (D7).
- #14's test waits on the streams' `gone` channels instead of `quiet()`/`quietNow`, which
  belong to `streamEnv`; the test drives a bare `Hub` (D13).
- #7's Host check also covers the hooks route, which now answers 421 (from the guard) rather
  than 403 for a foreign Host (D9). The loopback rule now has one home in `internal/config`
  (D10).
- #17: `gateway hooks` with no or an unknown subcommand still prints `invalid flags`; out of
  scope.

## Docs

`docs/architecture.md` (API listener row, serve-failure shutdown), `docs/what-gets-recorded.md`
(key fingerprint in logs and 429 replies), `docs/capture.md` (cut reply is partial),
`docs/ui.md` (live updates after a failed rebuild), `docs/clients/claude-code.md` (two
checkpoints at a time), `docs/install.md` (Go version to build from source),
`.github/workflows/verify.yml` header, `docs/roadmap.md` Done list.
