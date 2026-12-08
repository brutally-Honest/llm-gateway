# PR: release prep for v1.0.0 (spec 055)

Spec: [`specs/055-release-prep/spec.md`](spec.md). Branch `docs/055-release-prep` from
main (`2ed866e`), one commit per item (item 3 is two: the demo-data scripts, then the README
and its images); each commit's git note has the same evidence. Decisions are D1-D12 in
`research.md`; no ADR. Docs and repo files only: no Go code or install.sh changed, and
`internal/core/` is unchanged. Sonnet drafted items 2, 4 and 6; Opus reviewed each diff
before its commit (research D2).

## Acceptance criteria and evidence

- **AC1** (`docs(repo): license the code under mit`): `LICENSE` is the standard MIT text,
  "Copyright (c) 2026 brutally-Honest"; `docs/licenses/geist-OFL.txt` unchanged; README
  "License" section.
- **AC2** (`docs(repo): add a changelog with the 1.0.0 entry`): `CHANGELOG.md`, entry
  `[1.0.0] - release day`, seven groups, four notable changes (052 pr.md doctor names, ADR
  0026, 053 F10 / D31, ADR 0027), specs line.
- **AC3** (`docs(docs): add a demo-data script for the readme screenshots`, `docs(docs):
  lead the readme with the curl install and screenshots`): six PNGs in `docs/images/`,
  light and dark each: `sessions-*.png` (146 / 145 KB) and `session-*.png` (128 / 127 KB)
  at 1440×900, `session-turn-*.png` (148 / 150 KB) at 1440×1480. Made by
  `docs/manual-checks/demo-screenshots.sh` on a throwaway gateway (ports 17395–17399,
  temp store, temp config): five sessions from `seed-session.mjs --offline --no-unassigned`
  and `seed-demo.mjs`, one active, one with "Needs a look" items, finished ones with and
  without file changes and a site (D13–D15). After the run `data/demo-home` is gone and
  ports 17395–17399 are free. Steps in `docs/release-checklist.md`, "README screenshots".
  The README shows each in a `<picture>` that follows the reader's theme.
- **AC4** (`docs(docs): list the known limitations before the release`): four added; cost
  was already stated (E1, D3).
- **AC5** (`docs(roadmap): point done work to the changelog before the release`): Done is
  one line; the Mac checks are marked done with 2026-11-20/21; SOCKS and the
  reinstall-during-stream check are in the checklist's step 2b; three Later items (D9 on
  the view cache).
- **AC6** (`docs(install): lead the install docs with the curl installer`): curl first, build
  from source second in both files. `go test ./internal/install/ -count=1` passes (E3:
  golden samples and `### Check:` anchors unchanged).
- **AC7** (`docs(docs): make the release checklist exact for v1.0.0`): steps 1–8 in order,
  by-hand steps marked (tag, sign, publish, and signing the container's test release).
- **AC8**: `make verify` passes on the branch head.

## Deviations from the spec
- The checklist keeps a draft between `gh release create` and publishing (D10).
- The changelog date is set in a docs PR before the tag rather than at tag time (D11).
- The Makefile's comment pointing to checklist "step 2" now names the step (comment only).
- "A persistent view cache" is scoped to the timeline builds 030 left out (D9).
