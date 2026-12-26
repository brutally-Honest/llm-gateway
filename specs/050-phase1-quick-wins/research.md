# 050 research

## Progress
- [x] 2026-11-30 branch fix/050-phase1-quick-wins from origin/main @ e658923; spec and research created
- [x] 2026-11-30 wave 1: #7, #8, #16, #17, #21 cherry-picked (378b1cc..a18463b); make verify green
- [x] 2026-11-30 wave 2: #15, #14, #18, #19 cherry-picked (ac7ba35..f90ab69); make verify green
- [x] 2026-11-30 Opus reviews: #7, #16, #15, #14, #18, #19 (changes applied by amend before
  cherry-pick); #8, #17, #21 reviewed by the main session
- [x] 2026-11-30 git notes on every item commit; docs, roadmap, pr.md
- [ ] human review; push and PR (#21 turns CI red until module bumps, plan section 6)

## Decisions
- **D1** (2026-11-30) — One PR for the whole phase, one commit per item; ACs numbered AC1..AC16
  across the phase and tagged with their item — the human's phase-1 prompt replaces the plan's
  one-PR-per-row split.
- **D2** (2026-11-30) — Item code is written by subagents in isolated worktrees and
  cherry-picked here in the plan's order; the main session writes spec, research, notes and docs
  — the human's phase-1 prompt.
- **D3** (2026-11-30) — #7: Node's fetch sends no `Origin` and no `Sec-Fetch-Site` on POST, but
  does send `Sec-Fetch-Mode: cors`. Probed with Node v25.2.1 (undici): a local `http` server
  printed `{"content-type":"application/json","accept":"*/*","accept-language":"*",
  "sec-fetch-mode":"cors","user-agent":"node","accept-encoding":"gzip, deflate",...}` for a
  `fetch(url, {method:'POST'})`. So the guard keys on `Origin` and `Sec-Fetch-Site` only, never
  on `Sec-Fetch-Mode` (AC5 pins that). The repo's testdata cannot prove it: the recorded fixtures
  keep request bodies and response headers, not request headers. Limit: Claude Code's native
  build runs on Bun, whose fetch was not probed (no `bun` on this machine); a manual run through
  the gateway after merge is the check for that runtime.
  Update (2026-12-02, the owner's manual check): closed. The native Bun build
  (`~/.local/bin/claude`) ran `claude -p "say hi"` through the gateway at 4fec3c0; the request
  was proxied, not refused, and the session shows in the UI. So Bun's fetch sends neither
  `Origin` nor `Sec-Fetch-Site` on Claude Code's calls, and the guard lets it through.
- **D4** (2026-11-30) — #7: the Host check skips `/metrics` only. Prometheus on Docker Desktop
  scrapes `host.docker.internal:7197` (`deploy/observability/prometheus/prometheus.yml:12`);
  allowing that one Host name instead would still need a list for other Docker setups. `/metrics`
  keeps the Origin/Sec-Fetch-Site check: a rebinding page's GET is same-origin, so it has no
  `Origin`, but current Chrome, Firefox and Safari send `Sec-Fetch-Site: same-origin` on it, so
  it is still refused. Only a browser without Fetch Metadata could read `/metrics` by rebinding
  — accepted, it holds counters only. `/healthz` keeps the Host check.
  Update (2026-12-02, the owner's manual check): confirmed on the running gateway at 4fec3c0 with
  curl — a request with an `Origin` header got 403, a non-loopback Host got 421, and `/metrics`
  with `Host: host.docker.internal:7197` got 200.
- **D5** (2026-11-30) — #7: the guard is middleware in `internal/server` (no provider or client
  names), with the loopback test moved there and reused by the hooks handler; not in
  `internal/core`, which is the proxy engine.
- **D6** (2026-11-30) — #15: the new `ParseInput` field is `ResponseIncomplete`, not the plan's
  `ResponseCut`, to mirror the existing `RequestIncomplete` beside it. It is set from the
  exchange's generic abort flags (`ClientDisconnected`, `UpstreamAborted`) — no provider name.
- **D7** (2026-11-30) — #15 is the one item that changes `internal/core`: one neutral bool on
  `ParseInput` and its doc comment. Justified because the parser cannot otherwise tell a cut body
  from a malformed one; the protocol-specific reading of it stays in
  `internal/protocols/anthropic`.
- **D8** (2026-11-30) — #14: a failed catch-up drops the same streams `readAndSend` drops on a
  failed read — both the session's view streams and the global streams targeting that id —
  under `sendMu`, so the two failure paths behave alike and every affected client resyncs by
  snapshot.

- **D9** (2026-11-30) — #7: the guard refuses a foreign Host with 421 on the whole API router,
  hooks included, so a hook POST with a foreign Host now gets 421 from the middleware before the
  handler's own 403; the handler keeps its check as defence in depth. Safe because
  `config.CheckListenAddr` refuses any non-loopback `listen_addr`; a later spec that allows a
  non-loopback listener with a token must teach the guard about it.
- **D10** (2026-11-30) — #7: one loopback rule. `config` owns the bare-host test; `server`
  splits the port and delegates (review found the rule in two places).
- **D11** (2026-11-30) — #21: govulncheck pinned to v1.7.0, the newest whose `go.mod` says
  `go 1.25` (v1.8.0+ need 1.26 while ours is 1.25.4), so CI never depends on a toolchain
  download. The scan reports reachable vulns on main today; bumping modules is a dependency
  change for the human (plan section 6).
  Update (2026-12-02, the human approved the bumps): superseded. Go 1.25 no longer gets
  security patches (go.dev/dl lists go1.27.4 and go1.26.11 as the supported releases), so
  go.mod moves to go 1.26.11 and the pin moves to govulncheck v1.10.0, the newest release
  (its go.mod says `go 1.26.0`, so it builds on ours with no toolchain download). With otel
  v1.47.0, brotli v1.2.8, compress v1.20.5 and x/net v0.63.0, a local
  `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...` on go1.26.11 prints
  "No vulnerabilities found." and exits 0 (vuln DB updated 2026-11-24).
- **D12** (2026-11-30) — #8: fingerprint = first 8 hex characters of SHA-256 (32 bits), for log
  correlation only; collisions are acceptable for that.
- **D13** (2026-11-30) — #14: the test does not use `quiet()`/`quietNow`, a deviation from the
  human's brief. `quiet()` is a method of `streamEnv`, and this test drives a bare `Hub`; it
  waits instead on each stream's `gone` channel, which closes only after the failed catch-up
  has deleted its `catching` entry and dropped the streams under `sendMu`, so nothing it
  asserts afterwards can race (review: `-race -count=30` green, fails on the old code). No
  sleeps, no looser assertions.
- **D14** (2026-11-30) — #14: a build that keeps failing makes an open page reconnect, get a
  stale snapshot, arm a catch-up and be dropped again. Accepted: each cycle needs a new
  connection paced by the browser's EventSource retry (about 3 s, 30 s after a snapshot
  error), only one catch-up per session waits at a time, and `readAndSend`'s failed-read drop
  already behaves the same way.
- **D15** (2026-11-30) — #15: the sink test in `internal/capture` uses a stub parser, because
  `internal/core/purity_test.go` scans `internal/capture` (tests included) for provider names;
  the real parser's handling of `ResponseIncomplete` is tested in
  `internal/protocols/anthropic`, and end to end (a real upstream drop through the gateway to
  a stored row) in `internal/protocols/anthropic/pipeline_test.go`.
- **D16** (2026-11-30) — #15: when upstream sends the whole JSON and then drops before the end
  of a chunked body, the exchange is aborted, so it is now stored `partial` and its usage
  becomes an "at least" cost although it is exact. Accepted: the exchange really was cut. A
  sharper signal (the response watcher's EOF) would be another `internal/core` change, out of
  scope.
- **D17** (2026-11-30) — #18: the cap is a buffered channel of 2 slots with no config key; the
  slot is released by `defer`, because `logging.Go` recovers a panicking checkpoint and a
  leaked slot would stop every session's checkpoints (found in review). The tests use the
  standard library's `testing/synctest` (Go 1.25, no new dependency) so "the extra sessions
  are parked on the slot" is a fact, not a scheduling bet; the first draft's `Gosched` polling
  and its production test hook were dropped.
- **D18** (2026-12-02) — #8 follow-up, folded into this PR by the human (AC17): the 429 reply
  named the raw key (`%q` in `limited`); it now uses `keyForLog`, the same fingerprint as the
  logs. The 403 reply already used a fixed message, so it needed no change; the new test
  covers both. `TestMiddleware_429Response_HeadersAndEnvelope` expected `"k"` in the message;
  it now expects that key's fingerprint, `8254c329`, so the check that the key is named stays.
- **D19** (2026-12-02) — #19: the SOCKS5 handshake-timeout test now runs on fake time. It
  serves the proxy through a test-only listener that hands out `net.Pipe` ends, inside a
  `testing/synctest` bubble, so the 10 s deadline passes instantly. No production change:
  `ListenSOCKS` already takes any `net.Listener`. The check is now stricter: the disconnect
  must come at exactly 10 s on the fake clock (it was "at least 9 s" in real time). Checked by
  breaking the code: a 5 s deadline fails with "disconnected after 5s", and no deadline fails
  with synctest's deadlock panic. The netproxy package's tests went from about 10 s to about
  1 s.

## Notes
- 2026-11-30 Subagent worktrees had no `bin/golangci-lint`; they ran `make verify` with
  `GOLANGCI_LINT` pointing at the main checkout's pinned binary rather than `make setup`
  (which downloads). The main session's own `make verify` after each wave is the gate.
- 2026-11-30 Isolated worktrees are created from `main`, not the phase branch. Wave 2 was
  told to reset onto a18463b; the permission classifier refused `git reset --hard` and
  `git merge --ff-only` in the subagents, so wave 2 was built on `e658923` instead and
  conflicts are resolved at cherry-pick (wave 2 doesn't depend on wave 1's code). An unchanged
  worktree is removed when its agent stops, so the first #18 agent was relaunched.
