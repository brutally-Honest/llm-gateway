# Roadmap

What comes next, in order. PLAN.md §7 holds the phases; this is the short list of
features. Update it when the order changes.

v1 is complete (PLAN §7: every phase in the v1 order is done) apart from the Later items
below and AC44, the API-key smoke test of Phase 1.

## Next
- **Secret alerts, account labels and per-session network**: flag secrets seen in captured
  traffic, label which account a session used, and show each session's network use.
- **File history and tool stats**: a file's changes across sessions, and per-tool counts
  and failures.

## Done
What each release changed is in [CHANGELOG.md](../CHANGELOG.md).
- [x] 060 export and noise (`specs/060-export-and-noise/`): export a session from its page as
  Markdown or JSON, with optional file diffs; unassigned connections grouped by host and
  port, with the client's own traffic hidden by default — merged in #102.
- [x] 061 cleanup of old data (`specs/061-cleanup/`): delete sessions, calls and blobs older
  than N days from `gateway prune`, the Storage section of the web UI's Settings, or
  `capture.keep_days` on a schedule — see [ADR 0028](decisions/0028-one-write-route-for-cleanup.md) and
  [capture.md](capture.md#6-cleanup).

## Later
- Agent-loop kit: reinstall from brutally-Honest/agent-loop if a stricter spec flow is wanted again (removed in 031; settings in specs/031-remove-clutter/research.md; see ADR 0021).
- [x] The 025 Mac check: the changed-plist path against real `launchctl`, sub-second
  back-to-back reinstalls, the own-gateway preflight without lsof and the crash-loop
  backoff — 2026-11-21 (`docs/manual-checks/macos-v1-retest-2.md`).
- [x] The 023 macOS check: launchd, doctor, logs, the PATH line, brew offers, the
  Seatbelt sandbox block, `shasum` in install.sh and `lsof` — 2026-11-20, re-tested after
  024 on 2026-11-21 (`docs/manual-checks/macos-v1.md`, `macos-v1-retest.md`).
- Fast-mode and US-only inference prices (020 D6, D16): nothing captured uses them yet;
  a `speed` column in the price table when something does.
- AC44, the API-key smoke test of Phase 1 (Claude Code in API-key mode through the
  gateway; `specs/001-core-and-anthropic-passthrough/research.md` Q4): needs a Console
  account and prepaid credits.
- [x] The 014 Mac check: step 11 of `docs/manual-checks/014-effects.md`, step 10 on
  launchd, the sandbox part of V1, V3 (HTTP) and V4 — 2026-11-20; Node's `fetch` with the
  sandbox on (014 Q2) — 2026-11-21 (`docs/manual-checks/macos-v1.md`,
  `macos-v1-retest.md`). SOCKS (7195), not exercised then, is now in the release smoke test
  ([release-checklist.md](release-checklist.md)).
- On Ubuntu, test `sandbox.network.allowAllUnixSockets: true` as the workaround for the
  sandbox bug (014 D17).
- Per-session network attribution when several Claude Code sessions run at once (today
  connections go to unassigned unless exactly one session has a hook event in the active
  window and has not ended; 014 AC10's rule). Idea: tag each claude launch with its own id in the proxy URL.
- Label sessions by account: when several Claude accounts are used on one machine, show
  which account each session came from; today their sessions are mixed.
- The speed follow-ups, re-measured after 016.
  - Cold view build for large sessions (2.3 s server build at 2,000 calls; 016 research
    2026-11-13).
  - `/api/today` takes ~930 ms at 500 sessions (10,000 calls), unchanged from before 017;
    the hook_events scan slice 1 added to it (017 D30) is not measured yet
    (`specs/017-sessions-list-and-call-details/research.md`, Notes).
  - The today query scans the effects table, which has no index on time (017 D25).
  - These two may share one fix (a time index, or running totals); neither is chosen.
  - Measured in 051 (D12): the slow part of `/api/today` is not the missing index. It is
    reading each call's usage one by one (`callUsageOf`, about 200 µs a call). On a store of
    6,000 calls, the first 30-day answer after a restart takes about 1.9 s; later ones take
    about 70 ms. Reading usage in one batch would fix the first answer.
- A session-summary table in the store: per-session totals (calls, tokens, cost, effects)
  kept as calls land, so the sessions list and `/api/today` read one row per session
  instead of rebuilding from every call. A store change, so it needs an ADR.
- Extend the persistent view cache (030) to the timeline builds behind `/timeline`,
  `/tools/{tid}` and `/calls/{eid}`, which 030 left in memory, so those drawers are warm
  after a restart too.
- eBPF-based effects on Linux: see file writes and connections from every process of a
  session at the kernel, including Bash traffic that skips the proxy without the sandbox.

## Not now
- Remote access with auth: a gateway token on every route, then listeners off loopback.
  Until then v1 refuses any non-loopback address (spec 022).
- OpenTelemetry ingestion from harnesses (taking a client's own OTel events as ground
  truth, Phase 6). This is not the gateway's own tracing, which Phase 8 built
  (`docs/observability.md`).
- Other harnesses
