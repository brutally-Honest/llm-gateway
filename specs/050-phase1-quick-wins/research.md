# 050 research

## Progress
- [x] 2026-11-30 branch fix/050-phase1-quick-wins from origin/main @ e658923; spec and research created
- [ ] wave 1: #7, #8, #16, #17, #21
- [ ] wave 2: #15, #14, #18, #19
- [ ] docs, roadmap, pr.md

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
- **D4** (2026-11-30) — #7: the Host check skips `/metrics` only. Prometheus on Docker Desktop
  scrapes `host.docker.internal:7197` (`deploy/observability/prometheus/prometheus.yml:12`);
  allowing that one Host name instead would still need a list for other Docker setups. `/metrics`
  keeps the Origin/Sec-Fetch-Site check: a rebinding page's GET is same-origin, so it has no
  `Origin`, but current Chrome, Firefox and Safari send `Sec-Fetch-Site: same-origin` on it, so
  it is still refused. Only a browser without Fetch Metadata could read `/metrics` by rebinding
  — accepted, it holds counters only. `/healthz` keeps the Host check.
- **D5** (2026-11-30) — #7: the guard is middleware in `internal/server` (no provider or client
  names), with the loopback test moved there and reused by the hooks handler; not in
  `internal/core`, which is the proxy engine.

## Notes
