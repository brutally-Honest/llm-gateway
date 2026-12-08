# 055 release prep: research

## Decisions
- **D1** (2026-12-08) — The branch is `docs/055-release-prep`, as the maintainer named it,
  though AGENTS.md lists feat/fix/chore prefixes; the spec's `kind` is `chore`, the nearest
  of the three. Commits use the `docs` type, which the commit-msg hook accepts.
- **D2** (2026-12-08) — Sonnet subagents drafted CHANGELOG.md (item 2), the limitations
  (item 4) and the install-doc reorder (item 6) in the shared tree, files only; Opus
  reviewed each diff and made every commit. Review changes: the "no login" line says any
  program or user on the machine can read the store (not "the loopback port as a local
  user"); the DST line says a hook goes to the day holding the start of its hour, as
  `dailyBuckets` in `internal/ui/api_today.go` does; in install.md the new "Build from
  source" heading had swallowed "What it writes" and the rest of the installer text, so it
  moved to the end of the Install section; version examples use 1.0.0, not 0.3.0.
- **D3** (2026-12-08) — Limitations: API-equivalent cost was already stated
  (what-gets-recorded.md, "API-equivalent cost"), so not repeated (E1). "Loopback only" was
  in Privacy, but "no login, one user" was not, so that line was added there. The DST
  limit got its own short section: no existing section is about the charts. Lord Howe
  Island is named only as an example of a 30-minute shift.
- **D4** (2026-12-08) — install.md pins a version with `sh -s -- 1.0.0`; install.sh accepts
  it with or without the leading `v`. The look-first flags table is linked as
  `install.md#one-line-installer`, the heading's new anchor (the old
  `#one-line-installer-after-the-first-release` had no inbound links).
- **D5** (2026-12-08) — Seeder: the repo already has one, `docs/manual-checks/seed-session.mjs`,
  which seeds a session holding every case of the session page through a real gateway and
  a stub upstream. It is reused instead of adding a new one. Two options were added, both
  off by default so every manual check reads as before: `--model` (the default
  `claude-seed-016` has no price, so the demo would show no cost; the demo uses
  `claude-sonnet-5-5`), and `--offline`, which skips the one connection that leaves the
  machine (a CONNECT to `downloads.claude.ai:443` that shows a harness host).
- **D6** (2026-12-08) — Screenshots: Chrome is installed, Playwright is not as a package, so
  `docs/manual-checks/screenshots.mjs` drives headless Chrome over the DevTools protocol
  with node's built-in WebSocket, no packages (adding Playwright would be a dependency).
  The theme is set through localStorage `theme`, as the page's toggle stores it, then the
  page is loaded afresh (about:blank between) so `boot.js` applies it; `Page.reload` right
  after a navigate failed with "Not attached to an active page". 1440×900 shows the session
  page's three columns. Sizes: 86–122 KB.
- **D7** (2026-12-08) — The gateway never watches a temp folder or the home folder
  (`internal/effects/roots.go`), so a scratch repo under `/tmp` would have no file effects.
  `demo-screenshots.sh` puts the demo home in the repo's git-ignored `data/demo-home`, runs
  the gateway and the seed with `HOME` and every `XDG_*` there and `env -i` otherwise (no
  proxy variables, no real config), so the page shows `~/shop-api` and nothing reaches the
  real config, state or store. The store is in a `mktemp -d` folder. Ports 17395–17399.
  The script refuses to run if the demo home exists, since it deletes it at the end.
- **D8** (2026-12-08) — Roadmap Done is one line pointing to CHANGELOG.md, as asked; the
  removed entries stay in git history and in each spec. The v1.0.0 release is the one Next
  item, since releases no longer have a Done list to land in.
- **D9** (2026-12-08) — "A persistent view cache" is partly done: 030 persists list rows and
  views in `<capture.dir>/view-cache/`, and its spec names the timeline builds behind
  `/timeline`, `/tools/{tid}` and `/calls/{eid}` as a non-goal. The Later item is scoped to
  those. The session-summary table is a store change, so it notes it needs an ADR.
- **D10** (2026-12-08) — The release checklist follows the maintainer's order (smoke test on
  main, then tag, dist, sign, release, curl install) and drops the release-candidate flow.
  It keeps a draft between `gh release create` and publishing, so the six assets are
  checked before anyone can download them. "Which jobs CI runs" stays, since AGENTS.md and
  ADR 0019 point to it, and a "README screenshots" section holds the seeder steps.
- **D11** (2026-12-08) — The CHANGELOG date is set in a small docs PR merged before the tag
  (step 3), so the tagged commit carries it; a docs-only change does not invalidate the
  smoke test, and CI runs no verify job for it (spec 054).
- **D12** (2026-12-08) — The Linux smoke test installs a local `0.9.9-test` release through
  install.sh in the 053 container, because there is no real release to test before the
  tag; the real-release install comes last (step 8). The macOS reinstall-during-stream
  check covers both paths: nothing changed (no restart, ADR 0027) and a forced restart with
  `shutdown_timeout: 20s` (052 D22's case). The Makefile comment that pointed to "step 2"
  of the checklist now names the "Sign the checksums" step (comment only).

- **D13** (2026-12-08) — Correction to D5 after the maintainer's review: one seeded session
  left the list mostly empty, and seed-session.mjs's turn-6 second session showed as a
  stray "Hooks only · claude-code" row. seed-session.mjs gains `--no-unassigned` (off by
  default) to skip that second session, and a new `docs/manual-checks/seed-demo.mjs` seeds
  four short ordinary sessions (notes-app clean, billing-service with file changes and a
  site, queue-worker read only, export-cli still running). The site is a local server
  reached through the proxy as `docs.localhost` (RFC 6761 loopback), so it reads as a
  host name and nothing leaves the machine.
- **D14** (2026-12-08) — A session is active while its last call started under 5 minutes
  ago (`ActiveWindow`, `internal/ui/api_sessions.go`), and a store's times cannot be
  back-dated, so demo-screenshots.sh waits 310 s after the finished sessions before it
  seeds export-cli; only that row then shows as active. `DEMO_ACTIVE_WAIT` shortens the wait
  for a preview, where every row is active. The run takes about six minutes.
- **D15** (2026-12-08) — The session page story opens with each turn folded ("How it got
  there"), so a taller viewport alone showed no steps. screenshots.mjs gains `--size`,
  `--click` (every match in document order, skipping one already expanded, so the theme
  pass after a remembered open does not close it) and `--scroll`. The third image,
  `session-turn-*.png`, is billing-service at 1440×1480 with the "All" chip and every step
  fold opened: prompt, five tool calls with their file changes and the site, the answer.
  The shop-api summary stays at 1440×900, since its newest turn is a hooks-only one.

## Notes
- `gateway --version` prints `gateway 1.0.0` for `VERSION=v1.0.0`
  (`install.ShownVersion`, 053 F10); the old checklist expected `gateway vX.Y.Z-rc.N`.
- The notes extraction `awk '/^## \[1\.0\.0\]/{p=1; next} /^## \[/{p=0} /^\[1\.0\.0\]:/{p=0} p'
  CHANGELOG.md` gives the entry body (86 lines today), without the heading or link line.
- `demo-screenshots.sh` was run three times; afterwards no listener on 1739x and no
  `data/demo-home`.
