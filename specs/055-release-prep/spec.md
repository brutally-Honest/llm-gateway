---
feature: 055-release-prep
kind: chore
created: 2026-12-08
branch: docs/055-release-prep
status: done
---

## Problem
v1 is complete but has never been released. The repo has no license or changelog, the
README and install docs lead with building from source and promise a curl installer
"after the first release", the README has a placeholder where screenshots belong, a few
known limits are written nowhere a user looks, the roadmap's Done list duplicates what a
changelog is for, and the release checklist is a release-candidate flow rather than the
exact steps the maintainer will run for v1.0.0.

## Goal
Everything in the repo is ready for the maintainer to tag and publish v1.0.0 by following
`docs/release-checklist.md`. Docs and repo files only; no behaviour change. `internal/core/`
is unchanged.

## Non-goals
- Tagging, signing, building the release or publishing it: the maintainer does those by
  hand.
- Setting the changelog date: it stays "release day" until the tag.
- Running install, uninstall or purge on this machine, or touching the real config,
  service or capture store.
- Any change to Go code or install.sh.

## Acceptance criteria
- **AC1** — When the repo is read, it shall have an MIT `LICENSE` ("Copyright (c) 2026
  brutally-Honest"), keep `docs/licenses/geist-OFL.txt`, and the README shall have a License
  section naming both.
- **AC2** — `CHANGELOG.md` shall be in Keep a Changelog form with one entry, `[1.0.0] -
  release day`: what v1 does for a user, grouped (capture, hooks, file and network effects,
  web UI, tokens and cost, install/doctor/uninstall, self-observability), the notable
  changes for pre-release users (052 doctor JSON names, ADR 0026, 053 F10 versions, ADR
  0027), and a line linking `specs/` 000 to 054.
- **AC3** — The README shall lead its Install section with the curl line and a link to the
  flags table, put building from source second, link Limitations and Roadmap in its Docs
  list, and show the sessions list and a session page in light and dark, made from seeded
  demo data on a throwaway gateway, each PNG under 300 KB in `docs/images/`. The seeder and
  the steps shall be in `docs/release-checklist.md`.
- **AC4** — `docs/what-gets-recorded.md` shall state each of: the `claude` function only in
  terminals opened after install; the identity check once, when claude starts; cost is
  API-equivalent from a price table; single user, loopback only, no login; a 30-minute
  daylight-saving shift can put a hook in the next day's sparkline.
- **AC5** — `docs/roadmap.md` shall replace Done with one line pointing to CHANGELOG.md,
  drop "The first release", mark the 023, 025 and 014 Mac checks done with their dates,
  move the still-open items (SOCKS on 7195; a reinstall during a long stream on macOS) to
  the release smoke test, keep the Ubuntu `allowAllUnixSockets` item, and add three Later
  items (a store-side session-summary table, a persistent view cache, eBPF-based effects).
- **AC6** — `docs/getting-started.md` and `docs/install.md` shall lead with the curl
  install, then build from source, with every command copy-paste ready.
- **AC7** — `docs/release-checklist.md` shall list the release steps in order with
  copy-paste commands (smoke test on main in the Linux container and on a real Mac, tag,
  `make dist VERSION=v1.0.0`, `make dist-sign`, `gh release create` with the four archives,
  `SHA256SUMS`, `SHA256SUMS.sig` and the changelog entry as notes, a curl install from the
  real release) and mark the steps the maintainer runs by hand.
- **AC8** — `make verify` shall pass.

## Edge cases
- **E1** — A limitation is already stated → it is left as it is, not repeated (AC4).
- **E2** — The screenshot environment has no browser → the seeder and the exact steps are
  added and the maintainer takes the screenshots (AC3).
- **E3** — `docs/install.md` is read by tests (golden samples, `### Check:` anchors) → those
  stay byte-for-byte, and `go test ./internal/install/` passes (AC6).
