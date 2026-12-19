# 059 research

## Decisions
- **D1** (2026-12-19) — The flaky test skips glob matches whose base name starts with
  `.tmp-` and keeps polling; it does not glob a narrower pattern, because memo file names
  are the writer's business and the test should not pin their shape. disk_cache.go is
  unchanged (spec non-goal).
- **D2** (2026-12-19) — The proof needed two temporary delays, not one: 200 ms in
  `writeFile` before `os.Rename` and 300 ms in the test between the poll and the stat. With
  the writer delay alone the old test still passed: the `.tmp-` file exists during the
  delay, so the stat finds it. The race needs the rename to land between the glob and the
  stat, which the test-side pause forces. Both delays were removed;
  `git diff -- internal/ui/disk_cache.go` is empty.

## Notes
- (2026-12-19) Cause confirmed: `internal/ui/disk_cache.go` `writeFile` does
  `os.CreateTemp(dir, diskTmp)` (line 738, `diskTmp = ".tmp-"` at line 47), writes, closes,
  then `os.Rename` (line 764). `filepath.Glob(".../view-cache/*/m/*")` matches dotfiles.
- (2026-12-19) Proof, both delays in place: old test `-count=3` failed 3/3 with
  `run_viewcache_test.go:65: stat …/view-cache/b3839bd5bf6af2ba/m/.tmp-1759096832: no such
  file or directory` (65 rather than 64 only because of the inserted pause line) — the CI
  message. New test `-count=3`: ok. Without delays:
  `go test -race -count=50 -run TestRun_UIServesAtOnceAndKeepsAViewCache ./cmd/gateway` → ok
  (11.9 s).
- (2026-12-19) Other tests that list or walk view-cache or the capture dir, checked for the
  same race (a `.tmp-` name picked up and then used while the writer runs):
  - `internal/ui/disk_cache_test.go:132-145` `diskEnv.files()` — already drops `diskTmp`
    names. No race.
  - `internal/ui/disk_cache_test.go:1223` `TestDiskCache_CleanupTempFiles` — makes its own
    temp files; no writer running. No race.
  - `internal/ui/shutdown_wait_test.go:72-83` — walks after `disk.Wait` returned, and only
    looks for a leftover temp file. No race.
  - `cmd/gateway/run_capture_test.go:1150-1180` `scanStore` (callers
    `run_capture_test.go:1194`, `run_ratelimit_test.go:204, 325`) — reads every file, but
    only after `g.stop()` via `storedExchange`, and those tests make no UI request, so no
    view-cache writer runs. No race. It would have the same shape if a test ever called
    the UI before scanning without stopping first.
  - `cmd/gateway/run_capture_test.go:148-150` — ReadDir after `g.stop()`. No race.
  - `cmd/gateway/dump_test.go:341-415, 439-445` `storeFiles` — sizes and mtimes, no UI
    path. No race.
  - `internal/install/capturedir_test.go:443` — writes a fixture view-cache and uninstalls;
    no writer. No race.
  - Directory walks in `hooks_test.go`, `export_test.go`, `run_task_notifications_test.go`,
    `run_side_calls_test.go`, `run_auto_mode_test.go` — not the view cache. No race.
  Only `TestRun_UIServesAtOnceAndKeepsAViewCache` was changed.
- (2026-12-19) #97: `git fetch origin pull/97/head` → FETCH_HEAD
  1c8c738d97c205bf68e45f107591533b5f2abd12, as expected. Its parent is 209fa10 (#96), an
  older main; go.mod and go.sum are identical between 209fa10 and our base 2bfd1b3, so
  taking only those two files from 1c8c738 is exactly Dependabot's change. The rest of
  #97's diff against main is main having moved on, not part of the bump.
- (2026-12-19) After `git checkout 1c8c738 -- go.mod go.sum`: `go mod tidy` left both
  byte-identical to 1c8c738, `go mod verify` → "all modules verified", `go 1.26.12`.
  Direct bumps as expected (prometheus/common 0.74.0; otel, sdk, trace, otlptracehttp
  1.48.0; proto/otlp 1.12.0). Indirect bumps of modules already present: otlptrace, log,
  metric 1.48.0; auto/sdk 1.2.2; grpc-gateway/v2 2.34.0; grpc 1.85.0; genproto api/rpc
  20261208174415. New modules: only `github.com/pandatix/go-abnf` v0.5.5 and
  `github.com/cenkalti/backoff/v7` v7.0.3 (v5 v5.0.3 dropped). Both pre-approved.
- (2026-12-19) New module review:

  | Module | Imported by (`go mod why -m`) | In gateway binary (`go version -m`) | Licence |
  |---|---|---|---|
  | `github.com/pandatix/go-abnf` v0.5.5 | `prometheus/common/expfmt` (OpenMetrics 1.0/2.0 parsers, `openmetrics_2_0_parse.go`), reached from `cmd/gateway` via client_golang's `prometheus` and `promhttp` | yes, `dep … v0.5.5` | MIT |
  | `github.com/cenkalti/backoff/v7` v7.0.3 | `otlptracehttp/internal/retry`, reached from `internal/observability` | yes, `dep … v7.0.3` | MIT |

  go-abnf is linked because `expfmt` is one package that both writes and parses; the
  gateway only writes the exposition (only `cmd/gateway/run_metrics_test.go` parses).
  The grammar is built in a `sync.Once` on first parse (`getOpenMetrics20Grammar`), so
  nothing runs at init. go-abnf's own requirements (testify, yaml) are test-only and not
  linked. The grpc `backoff` packages in `go list -deps` are grpc's own, not cenkalti's.
- (2026-12-19) Binary size, `CGO_ENABLED=0 go build -trimpath -ldflags "-X
  main.version=0.0.0-size" ./cmd/gateway`, linux/amd64, go1.26.12: main (2bfd1b3, built in
  a temporary worktree) 36,164,109 bytes; this branch 36,262,135 bytes; +98,026 bytes
  (+0.27 %). Every other dep line of `go version -m` is the same between the two except
  the version bumps listed above.
- (2026-12-19) `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...` → "No
  vulnerabilities found." on this branch, and the same on main. GHSA-g3pw-h497-xqr9 is
  not reported against 1.47 either, so govulncheck does not show the gateway as affected;
  `gh api /advisories/GHSA-g3pw-h497-xqr9` returned 404, so the advisory text was not read
  here.
