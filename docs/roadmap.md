# Roadmap

What comes next, in order. PLAN.md §7 holds the phases; this is the short list of
features. Update it when the order changes. What each release changed is in
[CHANGELOG.md](../CHANGELOG.md).

v1 is complete (PLAN §7: every phase in the v1 order is done) apart from the Later items
below and AC44, the API-key smoke test of Phase 1.

## Next
Nothing is planned here yet.

## Later
- Request bodies stored as deltas. Each call sends the whole conversation again; storing only
  what is new would make the store smaller (by how much is not measured). A schema change; it
  replaces part of
  [ADR 0004](decisions/0004-capture-store.md).
- Decide from real counts which alerts belong in "Needs a look".
- "You" in a file's history, for changes you made yourself.
- A total for calls not tied to a session.
- The cost of side calls: it is in a session's cost, but not shown on its own.
- JSON export version 2: new turn numbers and an agents list in place of steps nested in the Agent call; then remove the old grouping. Scripts that read version 1 must be updated.
- Agent-loop kit: reinstall from brutally-Honest/agent-loop if a stricter spec flow is wanted again (removed in 031; settings in specs/031-remove-clutter/research.md; see ADR 0021).
- Fast-mode and US-only inference prices (020 D6, D16): nothing captured uses them yet;
  a `speed` column in the price table when something does.
- AC44, the API-key smoke test of Phase 1 (Claude Code in API-key mode through the
  gateway; `specs/001-core-and-anthropic-passthrough/research.md` Q4): needs a Console
  account and prepaid credits.
- On Ubuntu, test `sandbox.network.allowAllUnixSockets: true` as the workaround for the
  sandbox bug (014 D17).
- Network connections of sandboxed commands and over SOCKS carry no launch tag, so with several
  sessions at once they are not tied to a session. Idea: a proxy listener per launch (ADR 0030).
- The speed follow-ups.
  - Cold view build for large sessions (2.3 s server build at 2,000 calls; 016 research
    2026-11-13).
  - A long range on a large store is now read on after its request has ended, newest first, so
    the page fills instead of failing. What was read is kept in memory, so the first load after a
    restart reads it all again: 6.2 s for 30 days on a seeded store of 65,000 calls (11.6 GB),
    2.2 s for 7 days (074).
  - The today totals still scan the effects table, which has no index on time (017 D25), and the
    hook events. A time index or running totals could fix it; neither is chosen.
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
