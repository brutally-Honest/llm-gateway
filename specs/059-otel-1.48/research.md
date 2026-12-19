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

- **D3** (2026-12-19) — The collector-down test bounds the stop at `traceFlushTimeout` +
  5 s (7 s), and its own wait at `traceFlushTimeout` + 10 s, instead of a tight bound near
  2 s: it must pass on slow CI, and 7 s is still under the exporter's 10 s export timeout
  an unbounded flush would run to. It asserts no log lines, whose timing is the
  exporter's. It waits on `g.code` itself because `g.wait()` caps at 5 s and would hide
  the measured time.
- **D4** (2026-12-19) — docs/observability.md says a collector back "within a few seconds"
  may still receive the batch. This is from the retry source (first retry after 5 s
  ±50 %, all inside the 10 s export timeout), not a measured outage-and-recovery run.
- **D5** (2026-12-19) — CHANGELOG mentions GHSA-g3pw-h497-xqr9 as an upstream fix the
  update includes, with no claim that the gateway was affected. The advisory (read with
  `gh api /repos/open-telemetry/opentelemetry-go/security-advisories/…`) lists
  otlptracehttp 1.11.2–1.47.0 and needs a malformed `OTEL_EXPORTER_OTLP_HEADERS` or
  `OTEL_EXPORTER_OTLP_TRACES_HEADERS` to be resolved at exporter construction. The gateway
  sets only `WithEndpointURL`, so those variables would still be read, and its error
  handler sends OTel errors to the gateway log, not stderr. Whether a malformed header
  setting would have put a credential in that log was not tested, so it is neither claimed
  nor ruled out. govulncheck v1.10.0 reports nothing on main or this branch.
- **D6** (2026-12-19) — Docs say the first warning comes 10–15 s after the first span,
  not "about 15 s": the batch timer starts when the processor is created and resets after
  each export (`sdk@v1.48.0/trace/batch_span_processor.go:112, 287`), so a span waits 0–5 s
  for its batch, then the export retries for 10 s. The measured 15 s is the case where the
  call came right at start-up.
- **D7** (2026-12-19) — Supersedes D5's "neither claimed nor ruled out", for header and
  endpoint settings only. In otlptracehttp 1.47, malformed header and endpoint
  environment settings are reported only through `go.opentelemetry.io/otel/internal/global`
  `Error` (`internal/envconfig/envconfig.go:98` parse url, `:166`, `:174`, `:181` parse
  headers; `internal/otlpconfig/options.go:300` for `WithEndpointURL`), which calls
  `GetLogger().Error` (`otel@v1.47.0/internal/global/internal_logging.go:49-50`), the
  logger `otel.SetLogger` sets — not the error handler. The env is read when the exporter
  is built (`NewHTTPConfig` → `ApplyHTTPEnvConfigs`, `options.go:101`), not at init, and
  `otlptracehttp.New` returns no error carrying those values. `StartTracing` calls
  `otel.SetLogger(logr.Discard())` (`internal/observability/tracing.go:36`) before
  `otlptracehttp.New` (line 40), so those values never reached the gateway's log. The
  CHANGELOG says so in one sentence, limited to header and endpoint settings.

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
- (2026-12-19) Collector down, measured in-process through `run()` (the gateway test
  helpers, temp capture dir, `GATEWAY_TRACING_OTLP_ENDPOINT` = a bound-then-closed
  loopback port, fake JSON upstream), on 1.47 (main, temporary worktree, since removed)
  and on this branch (1.48). Times from the first proxied call; three runs each.

  | Measure | 1.47 | 1.48 |
  |---|---|---|
  | First `trace export failed` | 4.980 s, 5.006 s, 5.006 s | 14.985 s, 15.015 s, 15.009 s |
  | Proxied call | 200, ~0.6–3.8 ms | 200, ~0.6–3.8 ms |
  | Stop right after one call (spans queued) | 3.0 ms, 0.8 ms, 0.8 ms | 2.002 s, 2.003 s, 2.001 s |
  | Stop at t = 6 s (export in flight) | < 1 ms (warning already at 5 s) | 2.001 s ×3 |

  Log lines. 1.47: `trace export failed` (warn, `observability/tracing.go:90`) with
  `traces export: Post "http://127.0.0.1:<port>/v1/traces": dial tcp …: connect: connection
  refused`, `failed_batches: 1`, `next_warning_in: 1m0s`; at a stop with spans queued the
  same warning, logged at once. 1.48: `trace export failed` with `traces export: exporter
  export timeout: retry-able request failure: Post "…/v1/traces": dial tcp …: connect:
  connection refused`, same fields, only once 15 s have passed; at a stop
  `trace flush failed` (warn, `cmd/gateway/run.go:343`), `context deadline exceeded`, and
  no `trace export failed` if the stop comes in the first 15 s. Both log `tracing on`; no
  `tracing error` line in any run. The final batch is lost on both versions.
- (2026-12-19) 1.48 retry defaults, under `otlptracehttp@v1.48.0`: retry on, initial
  interval 5 s, max interval 30 s, max elapsed 1 min (`internal/retry/retry.go:24-27`);
  export timeout `DefaultTimeout = 10 * time.Second` (`internal/otlpconfig/options.go:45`),
  applied per export with `context.WithTimeoutCause(…, "exporter export timeout")`
  (`client.go:492`); a refused connection is retryable (`retryableNetworkError`). The
  10 s export timeout ends the retries long before the 1 min max elapsed; the batch
  processor's own 30 s timeout never applies. At stop the flush context (2 s) is tighter
  still.
- (2026-12-19) `TestRun_TracingCollectorDownDoesNotSlowCallsOrStop`: 3 calls inside the
  5 s batch interval (each 200, < 5 s), then stop; exit `exitOK`, stop ≤ 7 s.
  `go test -race -count=20 -run TestRun_TracingCollectorDown ./cmd/gateway` → ok, 42.3 s
  (~2.1 s a run, the real 2 s flush). Probe: with the flush context temporarily set to
  30 s in run.go, the test failed with `stop took 10.003309798s, want within
  traceFlushTimeout (2s) plus 5s`; run.go reverted. The process-level signal path was not
  exercised (the test cancels `run()`'s context), which is the same path the other run
  tests use.
