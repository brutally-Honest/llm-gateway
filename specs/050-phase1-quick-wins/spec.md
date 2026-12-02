---
feature: 050-phase1-quick-wins
kind: fix
created: 2026-11-30
branch: fix/050-phase1-quick-wins
status: done
---

Phase 1 of the quick-wins list: nine small, independent fixes in one PR, one commit each.
None touches a provider, client or protocol axis except #15, which adds one neutral field to
`internal/core` (see #15). ACs are numbered across the phase and tagged with their item.

## #7 Host and Origin guard on the API listener (I10)

### Problem
The API listener (7197) checks neither Host nor Origin outside the hooks route. A web page the
user visits can POST to `/anthropic/v1/messages` with `mode: 'no-cors'`; the gateway forwards
it and stores the exchange as an unknown client's call. A DNS-rebinding page can read
`/metrics` and `/healthz`.

### Goal
Browser-originated requests are refused on every API route, and a non-loopback Host is refused
everywhere except `/metrics`, which the macOS observability stack scrapes as
`host.docker.internal:7197`.

### Non-goals
- No gateway token on the API listener (it binds loopback; PLAN §5 covers non-local routes).
- No change to the UI listener or the forward proxies.

### Acceptance criteria
- **AC1 (#7, I10)** — When a request to a proxy route carries an `Origin` or `Sec-Fetch-Site`
  header, the gateway shall answer 403 and store nothing.
- **AC2 (#7, I10)** — When a request to a proxy route has a non-loopback Host, the gateway shall
  answer 421 and store nothing.
- **AC3 (#7, I10)** — When Claude Code's recorded request shapes are replayed, the golden tests
  shall pass unchanged.
- **AC4 (#7, I10)** — When `/metrics` is requested with Host `host.docker.internal:7197` and no
  Origin, the gateway shall answer 200.
- **AC5 (#7, I10)** — When a request carries `Sec-Fetch-Mode` but neither `Origin` nor
  `Sec-Fetch-Site` (what Node's fetch sends), the gateway shall forward it.

### Edge cases
- **E1** — `Origin: null` (sandboxed page) → 403 (AC1).
- **E2** — Host `localhost:7197`, `[::1]:7197`, `127.0.0.1:7197` → allowed (AC2).
- **E3** — `/metrics` with an `Origin` header → 403 (AC1 holds on every route).

## #8 Log a key fingerprint, not the key (I9)

### Problem
The rate limiter writes the raw `X-Gateway-Key` value into `usage_missing` and
`ratelimit_rejected` log lines. A user who pastes a real API key there by mistake gets it in
the journal or `gateway.log`.

### Goal
Log lines identify a key by a short fingerprint only.

### Non-goals
- No change to how keys are matched, limited or stored.

### Acceptance criteria
- **AC6 (#8, I9)** — When a request is rejected or has no usage, the log line shall not contain
  the key value, only a fingerprint (first 8 hex characters of its SHA-256).

- **AC17 (#8, added 2026-12-02)** — When a request gets a 403 or 429 from the rate limiter, the
  reply's body and headers shall not contain the key value. The 429 message names the key
  by the same fingerprint as AC6; the 403 message doesn't name it at all.

### Edge cases
- **E4** — No key sent → the log still says `absent` (AC6).

## #16 A server failure cuts tunnels at once (I13)

### Problem
When `Serve` returns a non-temporary accept error, the gateway waits the full
`shutdown_timeout` for open CONNECT tunnels before it exits and is restarted.

### Goal
The serve-error path cuts tunnels at the start, as the signal path does.

### Non-goals
- No change to the signal path or to drain budgets.

### Acceptance criteria
- **AC7 (#16, I13)** — When `Serve` fails with a non-temporary error while a tunnel is open, the
  gateway shall cut the tunnel at once and exit within about 2 s.

## #17 CLI help and flag errors (I17)

### Problem
`gateway hooks --help` prints `invalid flags` and exits 2; `gateway dump` with an unknown flag
prints `invalid flags` with no reason.

### Goal
Help asked for is help given; a bad flag names itself.

### Acceptance criteria
- **AC8 (#17, I17)** — When `gateway hooks --help` (or `-h`) runs, the system shall print usage
  and exit 0.
- **AC9 (#17, I17)** — When `gateway dump` gets an unknown flag, the system shall print the
  parser's message and exit 2.

## #21 Dependency scanning in CI

### Problem
Nothing scans the Go modules for known vulnerabilities, and nothing proposes updates.

### Goal
CI runs a pinned `govulncheck`; Dependabot watches `gomod` and `github-actions`.

### Non-goals
- No change to `make verify` (it stays offline-capable); the scan is CI-only.

### Acceptance criteria
- **AC10 (#21)** — When the verify workflow runs, a `govulncheck` step pinned to an exact
  version shall scan the module and fail the job on a reachable known vulnerability.
- **AC11 (#21)** — `.github/dependabot.yml` shall cover `gomod` and `github-actions`, and every
  action in the workflows shall stay pinned by SHA.

## #15 A cut non-streamed reply is kept as partial (I11)

### Problem
A non-streamed reply cut mid-body (for example the client leaves) is stored with parse status
`failed`, keeps no events, and logs `capture_failed` at error level for an ordinary cancel.

### Goal
It is stored as partial with what was read, like a truncated body.

### Non-goals
- No provider name in `internal/core`: the new `ParseInput` field is generic.

### Acceptance criteria
- **AC12 (#15, I11)** — When a non-streamed reply is cut mid-body, the exchange shall be stored
  with a partial parse status and the events read so far, and no error-level log line.

## #14 An open page recovers after a failed catch-up (I12)

### Problem
When a deferred catch-up rebuild fails (2-minute build timeout or a store read error), the new
call never reaches the open session page.

### Goal
A failed catch-up drops the session's watchers so EventSource reconnects to a fresh snapshot.

### Acceptance criteria
- **AC13 (#14, I12)** — When a catch-up build fails, the hub shall close that session's view
  streams so the clients reconnect and receive the current view.

## #18 Cap parallel checkpoint scans

### Problem
The effects runner starts one checkpoint per session with no cap across sessions; scans on
large folders compete for disk and CPU.

### Goal
A small semaphore (2 slots, no new config key) bounds concurrent checkpoints.

### Acceptance criteria
- **AC14 (#18)** — When more sessions than the cap signal at once, at most the cap's number of
  checkpoints shall run at the same time.
- **AC15 (#18)** — When the gateway stops during a wait, the runner shall return without
  waiting for a slot.

## #19 Forward-proxy failure-path tests (test only)

### Problem
A failed dial, a half-close and a SOCKS5 handshake timeout have no tests.

### Goal
Each path has a named test that fails if its behaviour changes.

### Acceptance criteria
- **AC16 (#19)** — A failed upstream dial (502), a half-close in each direction and a SOCKS5
  handshake timeout shall each have a named test that fails if the behaviour changes.
