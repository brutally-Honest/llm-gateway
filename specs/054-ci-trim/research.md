# 054 research

## Decisions
- **D1** (2026-12-08) — A `changes` job diffs the PR's merge commit against its first
  parent (`git diff --name-only HEAD^1 HEAD`, checkout depth 2). That is what the PR adds on
  top of main as it is now, with no third-party action. The classifier is
  `.github/scripts/ci-changes.sh`, a script rather than inline YAML so it can be run on a
  list of paths locally. Rejected: `dorny/paths-filter` (a new dependency for a ten-line
  `case`), workflow-level `paths-ignore` (the required checks would never report on a
  docs-only PR and the PR would hang).
- **D2** (2026-12-08) — Docs are `*.md` anywhere, `docs/**` and `specs/**`. Code is
  everything else, plus the doc files a test reads: `docs/install.md` and anything under a
  `testdata` directory (see Notes). Classifying by an allowlist of docs, not of code, means
  a new kind of file runs verify by default.
- **D3** (2026-12-08) — The matrix is split into two jobs named `verify (ubuntu-latest)` and
  `verify (macos-latest)`, the names main's branch protection requires. A skipped matrix
  job reports as `verify (${{ matrix.os }})`, unexpanded, which matches no required check.
  The two jobs no longer need `if: runner.os == …` on their steps.
- **D4** (2026-12-08) — The verify jobs use `!cancelled() && (needs.changes.result !=
  'success' || …)`. If the changes job breaks, both run instead of both being skipped, which
  branch protection would count as passing (E1). `!cancelled()` rather than `always()`, so
  a superseded run still stops.
- **D5** (2026-12-08) — An empty diff counts as everything changed (E1): the safe answer
  when git saw nothing is to run.
- **D6** (2026-12-08) — `docs/install.md` runs Linux only. Its two tests fake the OS
  (`TestDoctorLinksMatchDocs` loops over linux and darwin itself), so macOS adds nothing.
- **D7** (2026-12-08) — Concurrency already existed (`verify-${{ github.ref }}`, cancel in
  progress). `cancel-in-progress` is now only for `pull_request`: on main a quick second push
  used to cancel the first commit's run, and release checklist step 1 needs both results on
  the release commit (E4).
- **D8** (2026-12-08) — No new ADR. This narrows ADR 0019 (which jobs run per PR), it does
  not reverse it, and reverting is one workflow file. ADR 0019 gets a dated line, the
  convention it already uses for its 031 change.

## Notes
- Branch protection on main (read 2026-12-08, `gh api …/branches/main/protection`):
  required checks `verify (ubuntu-latest)` and `verify (macos-latest)`, both from app 15368
  (GitHub Actions), strict. `gh api …/rulesets` returns `[]`. Nothing was changed on GitHub.
- Files outside Go code that tests read (grep of `*_test.go` for `ReadFile`, `Glob` and
  `../..`):
  - `docs/install.md` — `TestInstallDocSampleMatchesGolden` (layout_test.go),
    `TestDoctorLinksMatchDocs` (doctor_test.go). The only file under `docs/` or `specs/` read
    at test time.
  - `testdata/**` and `*/testdata/**`, including three `README.md` files there —
    `TestFixtures_NoIdentifiers` scans every file under a testdata directory.
  - Not docs anyway, so already code: `config.example.yaml`, `install.sh`, `Makefile`,
    `.githooks/*`, `deploy/observability/*`.
  - `docs/manual-checks/*.mjs` are run by hand only (no test, Makefile or workflow calls
    them), so they stay docs.
- Web tests (`internal/ui/webtest/*.test.js`) read no docs; their `.md` strings are data.
- Classifier checked locally on path lists: docs-only set → `code=false macos=false`;
  `docs/install.md`, `config.example.yaml`, `deploy/…`, `prices.csv`, a web file →
  `code=true macos=false`; `*.go`, `go.mod`+`go.sum`, `install.sh`, `Makefile`, the workflow,
  a testdata README, root `testdata/…` → `code=true macos=true`; empty → both true.
