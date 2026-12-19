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
