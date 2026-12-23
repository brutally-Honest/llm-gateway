# Inventory (spec 062, round 1)

Every tracked file, what needs it, and a verdict. Taken from main at `f7222c3` (929 files) plus
the two files of this spec. The summary, the rows and their verdicts are kept as they were
when the owner read them; what was decided and done comes first.

## Owner's decisions, 2026-12-22
Approved, with changes to A2, A6 and A7. Nothing had to be put back.

| # | Decision | Done |
|---|---|---|
| R1–R6 | remove | removed |
| T1–T9 | correct | corrected |
| A1 | remove | 33 files removed |
| A2 | keep, and fix the first command | both checks start from main |
| A3 | remove | 2 files removed |
| A4 | keep | unchanged |
| A5 | remove, with their tests | removed; the ordering case moved to `upsertSession`, which still needs it (research D2) |
| A6 | replace the names, the two lines in `specs/014-file-and-network-effects/research.md` included | replaced with `you` |
| A7 | fix all three; report a product bug before fixing it | the two limits are fixed with fix 1, and both tests turned out not to test what they claimed (research D9, D10); the third test fails because of a product bug, reported and not fixed (research D7); fixed on 2026-12-23 after the owner decided so (research D11) |

## Summary

| Verdict | Files | What it means |
|---|---|---|
| keep | 892 | something needs it; removing the dead parts R1–R6 edits 25 of these |
| remove | 0 | no whole file is both unused and invisible to everyone |
| ask | 39 | 35 I would remove, 4 I would keep (A1–A3) |

| If you approve the defaults | Files deleted | Lines | Bytes |
|---|---|---|---|
| R1–R6, dead parts inside kept files | 0 | 126 | 4,682 |
| A1, finished manual checks and their helpers | 33 | 4,551 | 234,798 |
| A3, the store oracle | 2 | 427 | 12,924 |
| A5, code only its own tests call, and a broken benchmark | 0 | 93 | 4,010 |
| **Total** | **35** | **5,197** | **256,414** |

No Go module, Makefile target, CI step, web file or test fixture can go.

### Remove: dead parts inside kept files
Nobody can notice these. All of them were removed together in a scratch copy: lint, `go vet`
(Linux and macOS), `go test -race ./...` and the 429 web tests pass.

| # | What | Where | Why |
|---|---|---|---|
| R1 | 4 Go functions | `UserTexts` `internal/timeline/digest.go:308`; `Table.Models` `internal/cost/table.go:141`; `State.Options` `internal/timeline/incremental.go:215`; `Store.BlobPathForTest` `internal/store/export_test.go:79` | no caller, tests included |
| R2 | 6 Go struct fields | `Upstream.Status` `internal/observability/metrics.go:223`; `Proxy.ownProxies` `internal/core/proxy.go:31`; `plan.shell` `internal/install/install.go:121`; `rcFile.trailNL` `internal/install/shell.go:41`; `Handler.log` `internal/hooks/handler.go:22`, with the `NewHandler` parameter that fills it; `atNS` `internal/timeline/view.go:312` | never read; five are written, `Upstream.Status` not even that. `ownProxies` is a leftover copy: the proxy still skips its own listeners through the parameter (`proxy.go:56`) |
| R3 | JavaScript | `entries.js:90-145` (`pairTools`, `isRealPrompt`, `groupTurns`, `matchIds`); `tool-card.js:26-34` `truncatedLink`; `call-dialog.js:17` `plainCount`; `sessions-page.js:1184` `focusFilter`; `sessions-page.js:22` `loadingMore`; `export-dialog.js:146` `setSessions`; `cleanup.js:529` `preview` in the returned object; `side-card.js:280` parameter `ctx`; `app.js:107` the `ungroupedLoaded` key (all in `internal/ui/web/`) | no caller or reader, tests included |
| R4 | CSS in `internal/ui/web/style.css` | `:55`, `:72` `--accent-wash`, `--accent-ring`; `:159` `.mono`; `:270` `.filter-bar select`; `:273-274` `.chip-failed`, `.chip-ok`; `:496-497` `.live`, `.err-text`; `:557-559` `.toc-item.btw`; `:584` `.kpi .s.one-line`; `:830` `.row .t2 .warn` | no code builds a matching element, names built at run time included (table under Evidence) |
| R5 | Web test leftovers | 3 lines of `dom-stub.js` (`HTMLElement`, `customElements`, `createElementNS`); the unused `all` import in `cleanup.test.js:3` | nothing uses them |
| R6 | `.gitignore:4` `/llm-gateway` | | no build writes that name |

### Remove: text about things that are gone
Corrected in round 2, not just deleted, so the page says what is true.

| # | Where | What is wrong |
|---|---|---|
| T1 | `docs/clients/claude-code.md:205-250`, the hand-made login service | **Following it does not work.** The unit and the plist start the gateway without `-token-file`, but the `claude` function on the same page (`:296`) needs that file, so `claude` always starts without the gateway. Stop timeout, `KeepAlive` and log path also differ from what `gateway install` writes (`internal/install/service.go:217`, `:351-370`) |
| T2 | `docs/architecture.md:184`, `docs/what-gets-recorded.md:53`, `docs/observability.md:46` | say or imply that the `claude` function checks the health URL (architecture.md: with `curl -f`); it runs `gateway probe` (ADR 0024) |
| T3 | `config.example.yaml:103`, `internal/ui/ui.go:1` | call the web UI read-only; it can delete old data since 1.1.0 (ADR 0028) |
| T4 | `docs/manual-checks/seed-session.mjs:534`, `:1-8` | prints a `gateway timeline` command removed in 031, and names a mockup that is not in the repo |
| T5 | `docs/release-checklist.md:148` | says v1.0.0 has no tag yet; v1.0.0, v1.0.1 and v1.1.0 exist |
| T6 | `PLAN.md:151`, `:155`, `:159` | config does not hold prices, client profiles or routes; `tiktoken-go` is marked decided but is not used; the UI uses no custom elements or `<template>` |
| T7 | `docs/ui.md:6-9` | "as it is on this branch" and a placeholder comment for screenshots that went to the README |
| T8 | `docs/capture.md:36` | the table list misses the five tables 1.1.0 added |
| T9 | `docs/roadmap.md:27-41` | three finished Mac checks still listed under Later |

If A1 goes, these kept lines are edited with it: `docs/roadmap.md:29`, `:32`, `:41`,
`docs/manual-checks/053-container.md:45`, `docs/manual-checks/seed-session.mjs:8`,
`docs/manual-checks/seed-effects.mjs:298`, and code comments at `internal/install/service.go:88`
and `internal/effects/checkpoint_test.go:279`. About 95 mentions inside `specs/` stay as
written and point at nothing (E1).

### Ask

| # | What | My default | Reason |
|---|---|---|---|
| A1 | 33 files in `docs/manual-checks/`: 26 checks of finished specs, 2 macOS re-test records, 5 helper scripts only those checks run | remove | your default: no link from the release checklist, a test or a current doc, apart from ticked lines in the roadmap. Two were **never run**: `051-first-run.md` and `051-cost-over-time.md` |
| A2 | Manual checks `060-export-and-noise.md` and `061-cleanup.md` with their seeds `cmd/gateway/seed060_test.go` and `seed061_test.go` (4 files, 706 lines) | keep | a test names each check, so your rule keeps them. But the seeds test nothing and exist only for these checks: all four stay or all four go. Their first command switches to a merged feature branch and needs a fix if they stay |
| A3 | The store oracle, `internal/ui/store_oracle.go` and `cmd/gateway/store_oracle_test.go` | remove | behind a build tag that no Makefile target, CI step or current doc uses. It replays a real store by hand to compare the two session builders (spec 040). `incremental_oracle_test.go` makes the same comparison on test data on every run |
| A4 | API the page never calls: `GET /api/sessions/{id}`, `/api/sessions/{id}/timeline`, `/api/sessions/{id}/effects`, and `/api/sessions/{id}/stream` without `view=1` | keep | read-only routes a script of yours may use; I cannot see who calls them |
| A5 | Code only its own tests call: `compareEntries`, `hookLabel` (`entries.js:59`, `:82`), `localMidnight` (`sessions-page.js:266`); and `BenchmarkSessionList_WarmCache` (`internal/ui/digest_cache_test.go:216`), which fails every time it is run | remove, with their tests | asked because AGENTS.md forbids deleting assertions, and these go with 4 tests and 2 assertions |
| A6 | A real macOS user name in three paths of `docs/manual-checks/macos-v1.md` (`:62`, `:118`, `:119`) | replace with `you` | the repo is public. The name stays in git history. `specs/014-file-and-network-effects/research.md:238` and `:240` hold a Linux user name; specs are left alone unless you say otherwise |
| A7 | More tests with the same weakness as fix 1: `internal/store/prune_review_test.go:96` and `:207` fail when a lock passes 250 ms, and the macOS run saw 255 ms. Separately, `TestPrune_StreamsGetPrunedEvent` (`internal/ui/prune_cache_test.go:109`) failed twice in a scratch copy: once in a full run and once in 200 runs | fix the two limits with fix 1; leave the third for its own change | the third is a different fault, not analysed yet |

### Two fixes for round 2
1. **Flaky test.** `TestPrune_HiddenSessionBatchesDoNotGrowWithIt`
   (`internal/store/prune_attack_lock_test.go:82`) failed once on macOS CI at 255 ms against a
   252 ms limit. The limit is 4 times one timing of the small session plus 20 ms, so one stall
   in the large run fails it. It will compare growth in a way one stall cannot fail, and still
   fail when the old defect is put back. Proven with `-count=50`.
2. **Backup docs.** `launchctl bootout` returns before the gateway has exited, so a copy made
   right after it can catch the gateway still writing. No "back up the store" how-to exists. The
   only instruction is the 1.1.0 note (`CHANGELOG.md:12-16`). Round 2 adds "Back up the store" to
   `docs/capture.md` with a wait until the process is gone (macOS and Linux) and a
   `PRAGMA integrity_check` on the copy, and links it from that note. `docs/capture.md:303`
   (stop, then `VACUUM`) needs the same wait. The stop commands in `docs/install.md:290` and
   `:349` are not about copying and stay.

## Personal data scan: `testdata/sessions/claude-code-task`
**No secret found, and the files are needed**: tests in `cmd/gateway` and `internal/timeline`
fail without them. Two separate scripts decoded every JSON line, nested JSON string and base64
value and looked for the kinds below; a sample of the free text was read by eye.

| Looked for | Found |
|---|---|
| API keys, tokens, JWTs, private keys, `Authorization` values | none (`[REDACTED]`) |
| Email addresses | none (replaced by placeholders in spec 003) |
| Home paths, user names, host names, IP addresses, phone numbers, git remotes | none |
| Account, organization, device, workspace and session ids | none (the session id is `fixture-id-1`) |
| People's names | the owner's first name, 3 places (`content.jsonl:10`, `:15`, `:74`), kept on purpose (spec 003 research) |
| Company names | no employer or customer; names of the services and skills connected to the account (`content.jsonl:2`, `:10`, `:15`, `:54`, `:74`), which the 2026-10-11 review does not mention |
| Provider ids | 10 `req_` and 9 `msg_` ids, network edge codes that hint at the region, and rate-limit percentages (`exchanges.jsonl:1-11`, `events.jsonl`) |
| Cannot be read | 4 thinking signatures and 4 redacted thinking blocks |

- The files came in with `9a41b45` (2026-10-11) and are in v1.0.0, v1.0.1 and v1.1.0, so
  removing them now would not take them out of history.
- The other test data and seed scripts (108 files) hold only placeholders and made-up values.
- `TestFixtures_NoIdentifiers` guards these folders, but would miss home paths, people's and
  host names, IP addresses, `ghp_`, `AKIA` and `sk-proj-` keys, private keys and JWTs. Making
  it stricter is a separate change.

## Evidence

### Go
- `deadcode -test ./...`, Linux and macOS: `UserTexts` and `BlobPathForTest`. It cannot see
  exported methods reached by reflection, so a second script deleted each function without a
  caller outside tests and rebuilt; that found `Table.Models` and `State.Options`.
- `staticcheck -checks U1000`, both systems: nothing. With `-tests=false`: the test-only list
  below.
- **Used only by tests, kept** (about 234 lines): `startCapture`
  (`cmd/gateway/run.go:841`); `NewProxy` (`internal/core/proxy.go:43`); `New`, `NewWithMetrics`
  (`internal/server/server.go:31`, `:38`); `Markdown` (`internal/export/markdown.go:28`);
  `CallFacts` (`internal/timeline/facts.go:143`); older store reads (`SessionRows`,
  `SessionsByKey`, `SessionExchanges`, `UngroupedSummary`, `UngroupedExchanges`, `HookEvents`,
  `UngroupedHookCount` in `reader_sessions.go`; `SessionPageAt`, `ExchangesSince`, `RowID` in
  `reader_ctx.go`; `Unindexed` in `refs.go:302`); and in `internal/ui`: `sessionMatches`,
  `SessionView`, `Timelines`, `Digests`, `newDigestCache`, `callFacts`, `Build`, `sessionView`,
  `sessionViewChecked`. Tests use several of them as the known-good answer the newer code is
  compared with. The rest are observation points such as `SetClock`, `InUse` and `len`.

### Modules
`go mod tidy -diff` prints nothing, and `go mod why -m` finds a path for every direct module.

| Used by the gateway | Used only by tests in `cmd/gateway` |
|---|---|
| `brotli`, `chi`, `logr`, `compress`, `client_golang`, `otel`, `otel/trace`, `otel/sdk`, `otlptracehttp`, `zap`, `yaml/v3`, `modernc.org/sqlite` | `client_model`, `prometheus/common`, `proto/otlp`, `protobuf` |

### Web
Class names built at run time, traced to every value they can take:

| Where | Values |
|---|---|
| `sessions-page.js:357` `tokseg-…`, `:491` `sicon-…` | in, out, cw, cache; active, hooks-only, pending, failed, ended |
| `shell.js:350` `live-…` | ok, warn |
| `call-dialog.js:260` `tone-…`, `session-page.js:347` | bad, warn, info |
| `story.js:51` `lbl-…` | named, only_one, several, outside, harness |
| `dialog.js:243` `st-…`; `story.js:99`, `:380`, `:471` `si …` | ok, failed, not-run, unmatched, pending, no-hooks |
| `effects-list.js:129`, `exchange-detail.js:165`, `ungrouped-list.js:67` `st-…` | ok, failed |
| `story.js:504` `cp-…`, `cleanup.js:432` `cleanup-…` | chip ids; cleanup steps |

Every file under `internal/ui/web` is imported, linked or served. Kept although dead:
`.live-dot.live-bad` (`style.css:245`) and `.sp-list td.tools` (`:403`), each one name in a
longer selector that a test pins word for word; and 41 `export` keywords nothing imports, on
functions their own file uses.

### Makefile targets
| Target | What refers to it |
|---|---|
| `setup` | README, AGENTS.md, pre-push hook, CI, `test/githooks` |
| `setup-git`, `setup-shellcheck`, `setup-node` | `setup`, CI (macOS job) |
| `setup-lint` | `setup` |
| `build` | `run`, README, `docs/{capture,getting-started,install,release-checklist}.md`, `docs/clients/claude-code.md` |
| `run` | AGENTS.md, `docs/observability.md`, `docs/clients/claude-code.md` |
| `dist`, `dist-sign` | release checklist, `docs/install.md`, `internal/install/distsign_test.go` |
| `lint`, `web-test` | `verify`, CI |
| `test` | `verify` |
| `verify` | pre-push hook, README, AGENTS.md, `test/githooks` |
| `observability-up`, `observability-down` | AGENTS.md, `docs/observability.md`, compose file comments |

### Scripts, CI and deploy
Every job, step and output in `verify.yml` is used, and so are all three files in
`.github/scripts`. `install.sh` passes shellcheck and has no unreached function. Every metric and
label on the dashboard exists in the code.

### Links
No relative link or heading anchor in a current doc is broken. Three links inside `specs/` are,
and stay as history. The program itself links to `docs/install.md`, `config.example.yaml` and
`docs/observability.md`, so those can never move.

### Looked dead, kept on purpose
- `internal/protocols/anthropic/testdata/server_tool/websearch.sse` and
  `tool_turn/response.headers`: no test reads them, but they are the recordings that smaller
  fixtures were cut from, as `testdata/README.md` documents.
- `docs/manual-checks/014-effects.md` and `seed-effects.mjs`: the macOS check that the release
  checklist runs sends the reader to 014 for its steps.
- `docs/manual-checks/macos-v1.md`: the release checklist runs it, though some of its steps
  name things removed in 031.
- `*_other.go` and `*_generic.go`: builds for other systems.

### Not checked
- No page was opened in a browser. R4 rests on tracing class names, not on seeing the page.
- Systems other than Linux and macOS, and who calls the routes in A4.
- The store oracle was built but not run, because it needs a real store.
- `docs/ui.md` was compared with the code by sample, not sentence by sentence.

## Files

### (root)

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `Makefile` | Build, test, release and observability targets | The local gate and the release build | pre-push hook (`make verify`), verify.yml, `distsign_test.go`, `test/githooks`, AGENTS.md, release checklist; every target is referenced | No gate, build or release | keep |
| `install.sh` | Release installer | The documented install path | Users (`curl \| sh`), `internal/install/installsh*_test.go`, Makefile `dist-sign` reads `RELEASE_KEY` | Install and signing break | keep |
| `.gitignore` | Ignore rules | Keeps binaries, secrets and stores out of git | git | Secrets or stores could be committed | keep, two stale lines listed above |
| `.golangci.yml` | Lint and format config | Lint rules of the gate | `make lint`, CI Linux job; `golangci-lint config verify` passes | Logging and errorlint rules lost | keep |
| `AGENTS.md` | How work is done: workflow, rules, commits | Rules every agent follows | CLAUDE.md includes it; README, PLAN, architecture.md link it; .githooks messages name it | Agents and contributors lose the rules | keep |
| `CLAUDE.md` | One line: `@AGENTS.md` | Makes Claude Code load AGENTS.md | Claude Code | Claude Code no longer loads the rules | keep |
| `PLAN.md` | Plan: intent, design rules, phases, stack, open questions | Owner of design rules | README, architecture.md, clients/claude-code.md, AGENTS.md link it | Design rules and known client limits lost | keep (stale lines listed above) |
| `README.md` | Front page | Entry point for users | Users on GitHub | No front page; broken entry point | keep |
| `CHANGELOG.md` | Release notes | Release notes source | release-checklist.md steps 3 and 7 (`awk`); README, roadmap link it | Release steps fail | keep |
| `LICENSE` | MIT licence | Legal terms of the code | README link; users | Code has no licence | keep |
| `config.example.yaml` | Every config key at its default | Reference and tested sample config | `cmd/gateway/run_config_test.go:330`, `internal/config/docs_test.go`, demo-screenshots.sh, install.go:296 writes its URL into the user's config, doctor.go:166 | Tests fail; URL in installed configs 404s | keep (one stale comment listed above) |
| `go.mod` | Module file: Go version and dependencies | The build needs it | go build, CI, release; `go mod tidy -diff` prints nothing | Nothing builds | keep |
| `go.sum` | Dependency checksums | Module verification | go build, CI, release | Builds fail | keep |

### .claude

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `.claude/settings.json` | Shared Claude Code settings: no co-author line, read-only allow list | Keeps AI attribution off and cuts prompts | Claude Code sessions in this repo | More prompts; attribution could appear (commit-msg still rejects it) | keep |

### .githooks

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `.githooks/commit-msg` | Commit message check | Enforces the commit rules | `core.hooksPath` (`make setup-git`), `pre-push`, `test/githooks` | Bad messages pass; githooks tests fail | keep |
| `.githooks/pre-push` | Local push gate | ADR 0001, ADR 0022 | git on push, `test/githooks/prepush_test.go` | No gate before push; tests fail | keep |

### .github

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `.github/dependabot.yml` | Monthly Go module and Actions update PRs | Keeps pins current | GitHub Dependabot | Updates stop | keep |
| `.github/workflows/verify.yml` | CI workflow | Required checks on main | GitHub Actions, branch protection, README badge, release checklist | No CI; required checks never report | keep |
| `.github/scripts/ci-changes.sh` | Picks which CI jobs a PR needs | Spec 054 | `verify.yml` changes job; release checklist | changes job fails | keep |
| `.github/scripts/go-test-ci.sh` | Runs `go test -race -json` and prints whole failures | Readable CI failures (spec 041) | `verify.yml`, both verify jobs | CI test step fails | keep |
| `.github/scripts/go-test-ci.jq` | Log filter | Used by the script above | `go-test-ci.sh:25` | Script exits non-zero | keep |

### cmd/gateway

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `cmd/gateway/dump.go` | `gateway dump` | Prints one stored exchange | run.go; users; docs/capture.md | The command is lost | keep |
| `cmd/gateway/export.go` | `gateway export` | CLI twin of the UI export (ADR 0028) | run.go; users; docs/capture.md, docs/ui.md | The command is lost | keep |
| `cmd/gateway/hooks.go` | `gateway hooks print` | Prints the Claude Code hook settings | run.go; users; docs | The command is lost | keep |
| `cmd/gateway/install.go` | Help text and `install`, `uninstall`, `doctor` flags | CLI for internal/install | run.go; install.sh runs `gateway install` | No install commands | keep |
| `cmd/gateway/main.go` | Process entry point | The binary | Release, Makefile, install.sh | No binary | keep |
| `cmd/gateway/probe.go` | `gateway probe` and the identity start token | The claude shell function checks the gateway is real | run.go; internal/install shell block; docs/install.md | The shell function cannot route | keep |
| `cmd/gateway/prune.go` | `gateway prune` | CLI twin of the UI cleanup (ADR 0028) | run.go; users; docs | The command is lost | keep |
| `cmd/gateway/run.go` | Command dispatch, serve flags, wiring and shutdown | Runs the gateway | main.go; `run_*_test.go` | No gateway. Holds test-only `startCapture` (:841) | keep |
| `cmd/gateway/seed060_test.go` | Writes a made-up store for a manual check; skips without `LLMGW_SEED_060` | Seed for manual check 060 | docs/manual-checks/060-export-and-noise.md:14 tells you to set it | That manual check cannot be run | ask: default keep, with check 060 (A2) |
| `cmd/gateway/seed061_test.go` | Same for cleanup; `LLMGW_SEED_061` | Seed for manual check 061 | docs/manual-checks/061-cleanup.md:14 | That manual check cannot be run | ask: default keep, with check 061 (A2) |
| `cmd/gateway/startgate.go` | Start wrapper that slows a crash loop under a login service | Crash-loop backoff | run.go; startgate_test.go | Service restarts hot after a failed start | keep |
| `cmd/gateway/store_oracle_test.go` | Runner for the store oracle | Only way to run it | `go test -tags storeoracle` by hand; specs/040 research D31 only | Goes with store_oracle.go | ask: default remove (A3) |
| `cmd/gateway/{binary_test.go,cli_agent_test.go,dump_test.go,export_formats_test.go,export_many_test.go,export_test.go,freeaddr_test.go,hooks_test.go,install_test.go,keep_days_test.go,main_test.go,plain_output_test.go,probe_reason_test.go,probe_test.go,prune_test.go,run_auto_mode_test.go,run_capture_test.go,run_close_order_test.go,run_config_test.go,run_cost_test.go,run_dashboard_test.go,run_fast_shutdown_test.go,run_health_captureoff_test.go,run_health_test.go,run_hooks_test.go,run_logging_test.go,run_metrics_test.go,run_old_grouping_test.go,run_own_traffic_test.go,run_prompt_title_test.go,run_proxy_test.go,run_ratelimit_test.go,run_serve_failure_test.go,run_session_test.go,run_shutdown_test.go,run_side_calls_test.go,run_task_notifications_test.go,run_test.go,run_tracing_down_test.go,run_tracing_test.go,run_ui_test.go,run_viewcache_test.go,startgate_test.go,ui_attribution_test.go,version_form_test.go,watchdog_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### deploy/observability

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `deploy/observability/compose.yml` | Prometheus, Grafana, Jaeger stack | The self-observability stack (spec 021) | `make observability-up/down`, `run_dashboard_test.go`, docs/observability.md | Targets and test fail | keep |
| `deploy/observability/compose.linux.yml` | Linux host-network override | Linux cannot reach host loopback from a bridge | Makefile `OBS_COMPOSE`, `run_dashboard_test.go`, docs/observability.md | No scraping on Linux; test fails | keep |
| `deploy/observability/prometheus/prometheus.yml` | Scrape config (macOS) | Scrape target | mounted by `compose.yml` | Prometheus does not scrape | keep |
| `deploy/observability/prometheus/prometheus.linux.yml` | Scrape config (Linux) | Scrape target | mounted by `compose.linux.yml` | Prometheus does not scrape on Linux | keep |
| `deploy/observability/grafana/dashboards/llm-gateway.json` | The Grafana dashboard | The stack home page | `compose.yml` mount, `TestDashboard_QueriesOnlyExposedMetrics`; every queried metric and label exists | No dashboard; test fails | keep |
| `deploy/observability/grafana/provisioning/dashboards/dashboards.yml` | Dashboard provider | Loads the dashboard | `compose.yml` mounts the provisioning folder | Dashboard not loaded | keep |
| `deploy/observability/grafana/provisioning/datasources/prometheus.yml` | Prometheus datasource | Panels need it | `compose.yml` mounts the provisioning folder | Panels have no data | keep |

### docs

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `docs/architecture.md` | How the gateway is built | Developer map | README, ui.md | Developer map lost; 2 links break | keep (stale line listed above) |
| `docs/capture.md` | Capture store, dump, export, cleanup, JSON schemas | Contract for store and CLI JSON | README, ui.md, what-gets-recorded.md, CHANGELOG; cmd/gateway/{export,prune}.go comments name it | Public JSON contract undocumented; links break | keep |
| `docs/getting-started.md` | Plain-words install and first use | First-time users | README | README link breaks | keep |
| `docs/install.md` | Install, upgrade, doctor, paths, troubleshooting | The program links to it | `internal/install/doctor.go:23` (every doctor check link), service.go:210, `cmd/gateway/install.go` help, `install.sh:23`, `TestDoc*`/goldens (ci-changes.sh:20) | Doctor, help and installer links 404; tests fail | keep |
| `docs/observability.md` | Metrics, health, traces, compose stack | Operator reference | README, architecture.md, ui.md, install.md; doctor.go:528 fix text; config.example.yaml | Doctor fix text points nowhere | keep |
| `docs/release-checklist.md` | Release steps | Needed by the release | README, install.md, roadmap; Makefile:79 | Release process lost | keep |
| `docs/roadmap.md` | What comes next | Planning | README, install.md | Links break | keep |
| `docs/ui.md` | Web UI page by page; UI write to command table | Owner of that table (ADR 0028, AGENTS.md) | README, capture.md, architecture.md, CHANGELOG, AGENTS.md | Rule in AGENTS.md loses its list | keep (stale comment listed above) |
| `docs/what-gets-recorded.md` | What is kept and missed; privacy; disk growth | User privacy reference | README, getting-started.md, capture.md, ui.md | Links break; privacy notes lost | keep (stale line listed above) |

### docs/clients

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `docs/clients/claude-code.md` | How Claude Code connects; manual setup; limits | Client page | README, install.md, ui.md, hooks doc; config.example.yaml | Links break | keep (stale manual setup listed above) |
| `docs/clients/claude-code-hooks.md` | Hook events and match states | Client page | README, ui.md, what-gets-recorded.md | Links break | keep |

### docs/decisions

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `docs/decisions/{0000-template,0001-local-gate-instead-of-ci,0002-config-format-and-loader,0003-reverseproxy-with-rewrite-as-proxy-engine,0004-capture-store,0005-secrets-in-captured-content,0006-drop-cursor-from-v1,0007-viewer-cli-first,0008-in-memory-fixed-window-limiter,0009-web-ui-vanilla-js-read-only,0010-remove-routing-and-auth-from-v1,0011-shellcheck-in-the-kit-tests,0012-harness-event-kind,0013-node-test-runner,0014-effect-kind-and-no-root-sensors,0015-effect-attribution-at-read-time,0016-server-built-session-view,0017-question-reader-and-ask-tool-kind,0018-prometheus-client-and-otel-sdk,0019-ci-on-linux-and-macos,0020-bundled-geist-fonts,0021-remove-the-agent-loop-kit,0022-git-notes-stay-local,0023-signed-release-checksums,0024-gateway-identity-challenge,0025-install-writes-capture-dir,0026-install-owns-only-its-settings-keys,0027-service-actions-follow-what-changed,0028-one-write-route-for-cleanup,0029-checkpoints-off-the-writer}.md` | ADRs and their template | Project history | PLAN.md, docs, AGENTS.md, code comments | Decision history lost | keep |

### docs/images

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `docs/images/{sessions-light,sessions-dark,session-light,session-dark,session-turn-light,session-turn-dark}.png` | README screenshots | Shown in README | README.md:26-37; made by demo-screenshots.sh + screenshots.mjs (release-checklist "README screenshots") | README images break | keep |

### docs/licenses

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `docs/licenses/geist-OFL.txt` | Geist font licence | The OFL requires it to ship with the fonts | README.md:125, ADR 0020, style.css:82 | Licence breach for bundled fonts | keep |

### docs/manual-checks

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `docs/manual-checks/010-hooks-ui.md` | Check, spec 010 (done) | Record of a finished spec | Only 013-web-ui.md:19 (also going) | Uses the removed `gateway timeline`; 5 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/013-web-ui.md` | Check, spec 013 (done) | Record of a finished spec | 016-session-page.md, cold-open.mjs, seed-calls.mjs (all going); "013 manual check" comments in 4 test files name no file | Those comments lose their source file; 13 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/014-effects.md` | Check, spec 014 (done) | Record of a finished spec | Release checklist, through `macos-v1.md:63`; roadmap.md:38 | The macOS release check loses its steps for file and network effects | keep: the macOS release check sends the reader here |
| `docs/manual-checks/015-attribution.md` | Check, spec 015 (done) | Record of a finished spec | Only seed-effects.mjs comment (going) | 5 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/016-session-page.md` | Check, spec 016 (done) | Record of a finished spec | Only seed-session.mjs:8 comment (kept script) | Edit that comment; check already cites a missing mockup and `gateway timeline`; 7 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/017-sessions-and-calls.md` | Check, spec 017 (done) | Record of a finished spec | History only (specs/) | 10 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/020-cost.md` | Check, spec 020 (done) | Record of a finished spec | History only (specs/) | 1 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/021-self-observability.md` | Check, spec 021 (done) | Record of a finished spec | History only (specs/) | 1 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/029-ui-and-small-fixes.md` | Check, spec 029 (done) | Record of a finished spec | Nothing | no spec mentions | ask: default remove (A1) |
| `docs/manual-checks/030-persistent-view-cache.md` | Check, spec 030 (done) | Record of a finished spec | History only (specs/) | 1 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/040-incremental-live-updates.md` | Check, spec 040 (done) | Record of a finished spec | Only 051-live-session.md (going) | 2 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/042-sessions-list-ui.md` | Check, spec 042 (done) | Record of a finished spec | Nothing | no spec mentions | ask: default remove (A1) |
| `docs/manual-checks/043-fast-rows-first.md` | Check, spec 043 (done) | Record of a finished spec | History only (specs/) | 1 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/045-failures-visible.md` | Check, spec 045 (done) | Record of a finished spec | History only (specs/) | 1 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/046-ui-polish.md` | Check, spec 046 (done) | Record of a finished spec | Only 051-scrollbar-spacing.md (going) | 3 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/051-cost-over-time.md` | Check, spec 051 (done); says "Not yet run" | Record of a finished spec | History only (specs/) | An unrun check is lost; 1 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/051-first-run.md` | Check, spec 051 (done); says "Not run yet" | Record of a finished spec | History only (specs/) | An unrun check is lost; 1 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/051-live-session.md` | Check, spec 051 (done) | Record of a finished spec | History only (specs/) | 2 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/051-scrollbar-spacing.md` | Check, spec 051 (done); some items "not run" | Record of a finished spec | History only (specs/) | 2 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/052-claude-function.md` | Check, spec 052 (done) | Record of a finished spec | History only (specs/) | 1 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/052-doctor-and-symlinks.md` | Check, spec 052 (done) | Record of a finished spec | History only (specs/) | 2 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/052-install-output.md` | Check, spec 052 (done) | Record of a finished spec | History only (specs/) | 2 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/053-claude-function.md` | Check, spec 053 (done) | Record of a finished spec | Only 053-recheck.md (going) | 2 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/053-container.md` | Test container for install checks, spec 053 (done) | Release smoke test runs it | release-checklist.md:47 and :262 | Release smoke test on Linux cannot be run | keep |
| `docs/manual-checks/053-install-look.md` | Check, spec 053 (done) | Record of a finished spec | 053-container.md:45 (kept, names it in passing); 053-recheck.md | Edit 053-container.md:45; 2 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/053-recheck.md` | Re-check, spec 053 (done) | Record of a finished spec | Only other 053 checks (going) | 1 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/053-service-and-state.md` | Check, spec 053 (done) | Record of a finished spec | Only 053-recheck.md (going) | 2 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/056-auto-mode-turns.md` | Mac check, spec 056 (done) | Record of a finished spec | History only (specs/) | 3 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/056-capture-classifier.sh` | Script that exports one session, sanitised, from a real store | One-off capture for the 056 fix, done 2026-12-10 | Only 056-auto-mode-turns.md (going) | 1 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/060-export-and-noise.md` | Check, spec 060 (done) | A test names it | `cmd/gateway/seed060_test.go:18` (seed test made for this check) | Its seed test is left with no purpose | ask: default keep (A2) |
| `docs/manual-checks/061-cleanup.md` | Check, spec 061 (done) | A test names it | `cmd/gateway/seed061_test.go:18` (seed test made for this check) | Its seed test is left with no purpose | ask: default keep (A2) |
| `docs/manual-checks/macos-v1.md` | Full Mac check and its 2026-11-20 results | Release checklist runs it | release-checklist.md:146; ADR 0019; roadmap; Makefile:123 and Go comments cite B1-B13 | The full Mac release check is lost | keep (partly outdated; see above) |
| `docs/manual-checks/macos-v1-retest.md` | Run record, spec 024 re-test | Past-run record | roadmap.md:32,41 (dated ticks); macos-v1-retest-2.md; comments internal/install/service.go:88, internal/effects/checkpoint_test.go:279 | Roadmap and 2 code comments dangle; 3 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/macos-v1-retest-2.md` | Run record, spec 025 re-test | Past-run record | roadmap.md:29 (dated tick) | Edit that roadmap line; no spec mentions | ask: default remove (A1) |
| `docs/manual-checks/cold-open.mjs` | Times a session page cold load in Chrome | Helper for 013 only | Only 013-web-ui.md:41 | 2 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/demo-screenshots.sh` | Makes the README screenshots | Retakes docs/images | README.md:22, release-checklist.md:289 | Screenshots cannot be remade | keep |
| `docs/manual-checks/screenshots.mjs` | Headless Chrome shots | Run by demo-screenshots.sh:93 | demo-screenshots.sh, release-checklist.md:306 | Screenshot script fails | keep |
| `docs/manual-checks/seed-call-kinds.mjs` | Seeds one session of call kinds | Helper for 017, 029 | 017 and 029 checks only (both going) | 2 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/seed-calls.mjs` | Seeds N calls | Helper for 013, 016, 017 | 013, 016, 017 checks only (all going) | 14 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/seed-cost.mjs` | Seeds a cost session | Helper for 020 | 020-cost.md only | 1 spec line(s) would point at nothing | ask: default remove (A1) |
| `docs/manual-checks/seed-demo.mjs` | Seeds demo sessions | Run by demo-screenshots.sh:80,90 | demo-screenshots.sh, release-checklist.md:302 | Screenshot script fails | keep |
| `docs/manual-checks/seed-effects.mjs` | Seeds file and network effects | Helper for 014, 015 | 014-effects.md, which stays; 015-attribution.md | 014 cannot be run | keep with 014 |
| `docs/manual-checks/seed-session.mjs` | Seeds the full session page case | Run by demo-screenshots.sh:75 | demo-screenshots.sh, release-checklist.md:299; `internal/timeline/view_test.go:16` mirrors it | Screenshot script fails | keep (stale lines listed above) |

### internal/capture

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/capture/pipeline.go` | Worker steps: save, parse, store events | Turns an exchange into stored events | sink.go | No capture | keep |
| `internal/capture/sink.go` | Bounded capture queue and workers | Capture never blocks | cmd/gateway, internal/ui | No capture | keep |
| `internal/capture/store.go` | The Store interface the workers write through | Seam between sink and store | sink.go; internal/store satisfies it | Build fails | keep |
| `internal/capture/{bench_test.go,capture_test.go,cutreply_test.go,decodelimit_test.go,helpers_test.go,oncommit_test.go,sink_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/clients/claudecode

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/clients/claudecode/attribution.go` | Harness hosts and target naming for effects | The client profile (agnosticism rule) | effects, ui through core interfaces | Effects attributed wrongly | keep |
| `internal/clients/claudecode/effects.go` | Read targets, read content, extra folders from hook payloads | The client profile (agnosticism rule) | effects through core.EffectRules | No read or file effects | keep |
| `internal/clients/claudecode/harness.go` | Maps hook events to neutral phases | The client profile (agnosticism rule) | hooks through core.HarnessMapper | No hook data | keep |
| `internal/clients/claudecode/install.go` | What `gateway install` needs from Claude Code | The client profile (agnosticism rule) | cmd/gateway, install | Install cannot set up hooks | keep |
| `internal/clients/claudecode/merge.go` | Merges gateway settings into settings.json | The client profile (agnosticism rule) | install through cmd/gateway | Install would overwrite user settings | keep |
| `internal/clients/claudecode/profile.go` | Profile: detects Claude Code, session key | The client profile (agnosticism rule) | cmd/gateway registered() | Claude Code labelled unknown | keep |
| `internal/clients/claudecode/questions.go` | AskUserQuestion summaries | The client profile (agnosticism rule) | timeline through core.QuestionReader | Questions not shown | keep |
| `internal/clients/claudecode/rules.go` | Side-call, title and reminder rules | The client profile (agnosticism rule) | timeline and ui through rule interfaces | Side calls shown as turns | keep |
| `internal/clients/claudecode/snippet.go` | The hooks settings document | The client profile (agnosticism rule) | `gateway hooks print`, install | No hooks document | keep |
| `internal/clients/claudecode/summary.go` | One-line tool summaries | The client profile (agnosticism rule) | session view through core.ToolSummarizer | Tool rows lose their text | keep |
| `internal/clients/claudecode/{attribution_test.go,classifier_test.go,effects_test.go,harness_test.go,install_test.go,merge_test.go,profile_test.go,questions_test.go,rules_test.go,shellfunc_test.go,snippet_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/clients/claudecode/testdata

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/clients/claudecode/testdata/hook_tool_start.json` | Hook payload | Hook ingest test | cmd/gateway/run_hooks_test.go:32 | Test fails | keep |
| `internal/clients/claudecode/testdata/{auto_mode/README.md,side_calls/README.md,task_notifications/README.md}` | Where the fixtures came from and how they were scrubbed | Provenance | Named by comments in cmd/gateway/run_*_test.go | Lose provenance and the scrub record | keep |
| `internal/clients/claudecode/testdata/{auto_mode/one_classifier/01-quota-probe.answer.json,auto_mode/one_classifier/01-quota-probe.json,auto_mode/one_classifier/02-title-generation.answer.sse,auto_mode/one_classifier/02-title-generation.json,auto_mode/one_classifier/03-turn.answer.sse,auto_mode/one_classifier/03-turn.json,auto_mode/one_classifier/04-classifier-claude-md.answer.json,auto_mode/one_classifier/04-classifier-claude-md.json,auto_mode/one_classifier/05-turn-answer.answer.sse,auto_mode/one_classifier/05-turn-answer.json,auto_mode/one_classifier/06-prompt-suggestion.answer.sse,auto_mode/one_classifier/06-prompt-suggestion.json,auto_mode/two_classifiers/01-quota-probe.answer.json,auto_mode/two_classifiers/01-quota-probe.json,auto_mode/two_classifiers/02-title-generation.answer.sse,auto_mode/two_classifiers/02-title-generation.json,auto_mode/two_classifiers/03-turn.answer.sse,auto_mode/two_classifiers/03-turn.json,auto_mode/two_classifiers/04-classifier-claude-md.answer.json,auto_mode/two_classifiers/04-classifier-claude-md.json,auto_mode/two_classifiers/05-classifier-transcript.answer.json,auto_mode/two_classifiers/05-classifier-transcript.json,auto_mode/two_classifiers/06-turn-answer.answer.sse,auto_mode/two_classifiers/06-turn-answer.json,auto_mode/two_classifiers/07-prompt-suggestion.answer.sse,auto_mode/two_classifiers/07-prompt-suggestion.json,auto_mode/two_classifiers_new_title/01-quota-probe.answer.json,auto_mode/two_classifiers_new_title/01-quota-probe.json,auto_mode/two_classifiers_new_title/02-title-generation.answer.sse,auto_mode/two_classifiers_new_title/02-title-generation.json,auto_mode/two_classifiers_new_title/03-turn.answer.sse,auto_mode/two_classifiers_new_title/03-turn.json,auto_mode/two_classifiers_new_title/04-classifier-claude-md.answer.json,auto_mode/two_classifiers_new_title/04-classifier-claude-md.json,auto_mode/two_classifiers_new_title/05-classifier-transcript.answer.json,auto_mode/two_classifiers_new_title/05-classifier-transcript.json,auto_mode/two_classifiers_new_title/06-turn-answer.answer.sse,auto_mode/two_classifiers_new_title/06-turn-answer.json,auto_mode/two_classifiers_new_title/07-prompt-suggestion.answer.sse,auto_mode/two_classifiers_new_title/07-prompt-suggestion.json}` | Auto-mode session fixtures (requests and answers) | Classifier rules | claudecode/classifier_test.go; cmd/gateway/run_auto_mode_test.go (test log shows every file opened) | Tests fail | keep |
| `internal/clients/claudecode/testdata/{post_edit.json,post_glob.json,post_grep.json,post_multiedit.json,post_notebookedit.json,post_read.json,post_write.json}` | PostToolUse payloads | Effect rules | claudecode/effects_test.go:30-58 | Tests fail | keep |
| `internal/clients/claudecode/testdata/{side_calls/01-turn.json,side_calls/02-away-summary.json,side_calls/03-turn-quotes-markers.json,side_calls/04-prompt-suggestion.json,side_calls/05-turn-after-suggestion.json}` | Side-call fixtures | Side-call rules | claudecode/rules_test.go; cmd/gateway/run_side_calls_test.go | Tests fail | keep |
| `internal/clients/claudecode/testdata/{task_notifications/01-hook-prompt.json,task_notifications/02-call-starts-turn.json,task_notifications/03-hook-notice-turn-open.json,task_notifications/03a-hook-second-notice-same-moment.json,task_notifications/04-call-answers-notice-turn-open.json,task_notifications/05-hook-notice-turn-ended.json,task_notifications/06-call-answers-notice-turn-ended.json,task_notifications/07-hook-prompt-no-call.json}` | Task-notification fixtures | Harness event rules | claudecode/harness_test.go; cmd/gateway/run_task_notifications_test.go | Tests fail | keep |

### internal/config

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/config/capture.go` | capture.* keys and default capture dir | Settings are read and checked here | load.go; capture, store | Build fails; keys lost | keep |
| `internal/config/config.go` | Config type, defaults, errors | Settings are read and checked here | every command | Build fails; keys lost | keep |
| `internal/config/effects.go` | effects.* keys | Settings are read and checked here | load.go; effects, netproxy | Build fails; keys lost | keep |
| `internal/config/hooks.go` | hooks.* keys | Settings are read and checked here | load.go; hooks sink | Build fails; keys lost | keep |
| `internal/config/listen.go` | Listener list and the loopback-only check | Settings are read and checked here | load.go, install preflight | Build fails; keys lost | keep |
| `internal/config/load.go` | File and env loading, validation | Settings are read and checked here | config.Load from cmd/gateway, install | Build fails; keys lost | keep |
| `internal/config/ratelimit.go` | ratelimit.* keys | Settings are read and checked here | load.go; ratelimit | Build fails; keys lost | keep |
| `internal/config/tracing.go` | tracing.* keys | Settings are read and checked here | load.go; observability | Build fails; keys lost | keep |
| `internal/config/ui.go` | ui.* keys | Settings are read and checked here | load.go; ui listener | Build fails; keys lost | keep |
| `internal/config/upstream.go` | upstreams.* keys | Settings are read and checked here | load.go; core proxy | Build fails; keys lost | keep |
| `internal/config/{docs_test.go,load_capture_test.go,load_effects_test.go,load_hooks_test.go,load_ratelimit_test.go,load_scanlimits_test.go,load_test.go,load_ui_test.go,load_upstream_test.go,tracing_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/contentcoding

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/contentcoding/decode.go` | Decodes a whole captured body | Parse needs plain bytes | protocols/anthropic, ui, cmd/gateway dump | Compressed bodies unreadable | keep |
| `internal/contentcoding/stream.go` | Streaming decoder | Token counting on compressed streams | protocols/anthropic usage.go | No usage on compressed streams | keep |
| `internal/contentcoding/{decode_test.go,stream_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/core

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/core/adapter.go` | Adapter and Profile interfaces | Core proxy | every protocol and client | Build fails | keep |
| `internal/core/canonical.go` | Canonical content and events with hashes | Core proxy | capture pipeline | No parsed events | keep |
| `internal/core/capture.go` | Capture hand-off and memory budget | Core proxy | proxy.go, capture | No capture | keep |
| `internal/core/effect.go` | Effect types | Core proxy | effects, netproxy, store | Build fails | keep |
| `internal/core/event.go` | Canonical event model and schema version | Core proxy | everything downstream | Build fails | keep |
| `internal/core/harness.go` | Neutral harness event types | Core proxy | hooks, claudecode | Build fails | keep |
| `internal/core/meta.go` | Per-request facts for logs and limits | Core proxy | proxy, server middleware | Build fails | keep |
| `internal/core/parser.go` | Parser and secret-declaring interfaces | Core proxy | adapters, capture | Build fails | keep |
| `internal/core/principal.go` | Principal resolver (one local principal) | Core proxy | proxy | Build fails | keep |
| `internal/core/proxy.go` | The reverse proxy | Core proxy | registry.go | No proxying. Holds test-only `NewProxy` (:43) | keep |
| `internal/core/ratelimit.go` | Usage and limit-error interfaces | Core proxy | ratelimit, adapters | Build fails | keep |
| `internal/core/redact.go` | Removes credentials before storage | Core proxy | capture.go | Credentials would be stored | keep |
| `internal/core/registry.go` | Adapters and their proxies | Core proxy | cmd/gateway | Build fails | keep |
| `internal/core/tee.go` | Copies bodies as they pass | Core proxy | proxy, capture | No capture | keep |
| `internal/core/tools.go` | Tool kinds and summarizer interface | Core proxy | claudecode, timeline | Build fails | keep |
| `internal/core/trace.go` | Spans for a proxied call | Core proxy | proxy (tracing.enabled) | No traces | keep |
| `internal/core/usage.go` | Response usage watcher | Core proxy | proxy, rate limiter | Token limits and metrics lose usage | keep |
| `internal/core/{canonical_test.go,capture_fidelity_test.go,capture_pipeline_test.go,capture_test.go,export_test.go,harness_test.go,helpers_test.go,join_test.go,meta_test.go,parser_test.go,principal_test.go,proxy_test.go,purity_test.go,redact_test.go,registry_test.go,sessionid_test.go,settle_race_test.go,tee_test.go,upstream_proxy_test.go,usage_test.go,watcher_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/cost

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/cost/cost.go` | Prices a call from captured usage | Cost (priority 2) | timeline, ui, anthropic | No cost shown | keep |
| `internal/cost/cost_test.go` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |
| `internal/cost/json.go` | Cost JSON as the API sends it | API output format | ui, export | No cost in JSON | keep |
| `internal/cost/table.go` | Price table parsing and exact money types | Cost | cost.go, anthropic/cost.go | Build fails. `Table.Models` (:141) is unused | keep |

### internal/effects

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/effects/attribute.go` | Links effects to tool calls | File and read effects (spec 014) | ui, timeline view input | Effects unattributed | keep |
| `internal/effects/checkpoint.go` | File checkpoint of a watched folder | File and read effects (spec 014) | runner.go | No file changes | keep |
| `internal/effects/diff.go` | Bounded unified diff | File and read effects (spec 014) | ui effect diff, export | No diffs | keep |
| `internal/effects/git.go` | Read-only git use and file hashing | File and read effects (spec 014) | checkpoint.go | No git checkpoints | keep |
| `internal/effects/gitindex.go` | Reads git index files | File and read effects (spec 014) | git.go; FuzzReadIndex | Slower or no git checkpoints | keep |
| `internal/effects/reads.go` | Read sensor: effects from hook payloads | File and read effects (spec 014) | cmd/gateway startEffects | No read effects | keep |
| `internal/effects/rootid_darwin.go` | Same for macOS | File and read effects (spec 014) | roots, checkpoint | macOS build fails | keep |
| `internal/effects/rootid_generic.go` | Same for other OSes | File and read effects (spec 014) | other-OS builds | Other-OS builds fail | keep |
| `internal/effects/rootid_linux.go` | Directory identity without following symlinks (Linux) | File and read effects (spec 014) | roots, checkpoint | Linux build fails | keep |
| `internal/effects/roots.go` | Which folders may be watched | File and read effects (spec 014) | runner.go | Unsafe folders watched | keep |
| `internal/effects/runner.go` | Checkpoint scheduling per session | File and read effects (spec 014) | cmd/gateway startEffects | No file effects | keep |
| `internal/effects/scan.go` | Limits for folders without git | File and read effects (spec 014) | checkpoint.go | Huge folders scanned without bound | keep |
| `internal/effects/stat_bsd.go` | Inode and ctime (macOS, BSD) | File and read effects (spec 014) | git.go | macOS build fails | keep |
| `internal/effects/stat_linux.go` | Inode and ctime (Linux) | File and read effects (spec 014) | git.go | Linux build fails | keep |
| `internal/effects/stat_other.go` | Fallback stat | File and read effects (spec 014) | other-OS builds | Other-OS builds fail | keep |
| `internal/effects/unwatched.go` | Marks folders too big to watch | File and read effects (spec 014) | runner.go; ui | The page cannot say a folder is unwatched | keep |
| `internal/effects/{attribute_test.go,checkpoint_test.go,escape_test.go,fifo_root_test.go,git_test.go,gitindex_fuzz_test.go,gitindex_test.go,leftovers_test.go,readfile_ctx_test.go,scanbench_test.go,scanlimit_test.go,snapshot_order_test.go,symlink_test.go,toobig_retry_test.go,toobig_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/effects/testdata

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/effects/testdata/fuzz/FuzzReadIndex/6e8242082b016071` | Fuzz corpus entry for FuzzReadIndex | Regression input | `go test` runs it (opened in the test log) | Lose a regression case | keep |

### internal/export

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/export/many.go` | Several sessions in one export | Multi-session export | ui/export.go, api_export.go | No multi export | keep |
| `internal/export/markdown.go` | Markdown rendering of a session view | Export format | render.go, many.go | No Markdown export. Holds test-only `Markdown` (:28) | keep |
| `internal/export/render.go` | Format choice and JSON export | Export format | ui/export.go, cmd/gateway export.go | No export | keep |
| `internal/export/{many_test.go,markdown_test.go,render_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/hooks

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/hooks/handler.go` | `POST /_gateway/hooks/{client}` | Harness event ingest | cmd/gateway mounts it; claude hooks post to it | No hook data. Holds test-only `SetClock` (:41) | keep |
| `internal/hooks/sink.go` | Bounded hook queue and workers | Hooks never block | cmd/gateway | No hook data | keep |
| `internal/hooks/{handler_test.go,purity_test.go,sink_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/identity

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/identity/identity.go` | Proves the listener is the real gateway | `gateway probe`, doctor | cmd/gateway, install | Shell function could send keys to another program | keep |
| `internal/identity/secure_other.go` | Refuse-all fallback | Security check on other OSes | other-OS builds | Other-OS builds fail | keep |
| `internal/identity/secure_unix.go` | Token folder and file safety checks (Linux, macOS) | Security check | identity.go | Build fails | keep |
| `internal/identity/{identity_test.go,reasons_test.go,secure_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/install

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/install/capturedir.go` | Which capture folder the service uses | Install, uninstall and doctor | install, doctor, uninstall | Wrong folder reported | keep |
| `internal/install/diff.go` | Diff shown before a file is changed | Install, uninstall and doctor | install.go | No preview | keep |
| `internal/install/doctor.go` | `gateway doctor` | Install, uninstall and doctor | cmd/gateway | No doctor | keep |
| `internal/install/env.go` | The outside world as an interface, for tests | Install, uninstall and doctor | all of install | Build fails | keep |
| `internal/install/free_other.go` | Fallback | Install, uninstall and doctor | other-OS builds | Other-OS builds fail | keep |
| `internal/install/free_unix.go` | Free disk space | Install, uninstall and doctor | preflight | Build fails | keep |
| `internal/install/install.go` | `gateway install` | Install, uninstall and doctor | cmd/gateway; install.sh | No install | keep |
| `internal/install/isatty_darwin.go` | Terminal check (macOS) | Install, uninstall and doctor | real.go | macOS build fails | keep |
| `internal/install/isatty_linux.go` | Terminal check (Linux) | Install, uninstall and doctor | real.go | Linux build fails | keep |
| `internal/install/isatty_other.go` | Fallback | Install, uninstall and doctor | other-OS builds | Other-OS builds fail | keep |
| `internal/install/layout.go` | The one printer of command output | Install, uninstall and doctor | install, uninstall, doctor | Build fails | keep |
| `internal/install/pkg.go` | Package manager commands for optional tools | Install, uninstall and doctor | install --install-deps | Flag stops working | keep |
| `internal/install/portholder.go` | Who holds a busy port | Install, uninstall and doctor | preflight, doctor | Worse error messages | keep |
| `internal/install/preflight.go` | Checks before install changes anything | Install, uninstall and doctor | install.go | Install fails half way | keep |
| `internal/install/real.go` | The real implementation of Env | Install, uninstall and doctor | cmd/gateway | Build fails | keep |
| `internal/install/service.go` | launchd and systemd units | Install, uninstall and doctor | install, uninstall, doctor | No service | keep |
| `internal/install/shell.go` | Managed claude function in the shell startup file | Install, uninstall and doctor | install, uninstall | Claude Code not routed | keep |
| `internal/install/state.go` | install-state.json | Install, uninstall and doctor | uninstall, doctor | Uninstall cannot restore | keep |
| `internal/install/statenames.go` | State file names | Install, uninstall and doctor | uninstall | Build fails | keep |
| `internal/install/uninstall.go` | `gateway uninstall` | Install, uninstall and doctor | cmd/gateway | No uninstall | keep |
| `internal/install/{brokenstate_test.go,capturedir_test.go,defaults_test.go,distsign_test.go,docs_stopstart_test.go,doctor_identity_test.go,doctor_test.go,doctor_watch_test.go,fake_test.go,golden_test.go,install_test.go,installsh_fancy_test.go,installsh_lint_test.go,installsh_look_test.go,installsh_test.go,launchd_test.go,layout_test.go,loopback_test.go,merge_secret_test.go,merge_test.go,modes_test.go,noservice_remove_test.go,portholder_test.go,ports_config_test.go,real_test.go,restart_test.go,shell_path_test.go,shell_test.go,stoplimit_test.go,style_test.go,symlink_rc_test.go,token_test.go,uninstall_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/install/testdata

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/install/testdata/{block-darwin.sh,block-linux.sh,install-fresh.txt,install-newversion.txt,install-sandbox-off.txt,install-upgrade.txt,installsh-badsig.txt,installsh-missing-tool.txt,installsh-ok.txt,launchd.plist,systemd.service}` | Golden output of install, install.sh, units and shell blocks | Pins user-visible output | golden_test.go, layout_test.go, installsh_look_test.go, docs_stopstart_test.go (all opened in the test log) | Tests fail | keep |

### internal/logging

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/logging/go.go` | Goroutine with panic recovery | Logging | server, capture, others | Build fails | keep |
| `internal/logging/logging.go` | zap JSON loggers | Logging | cmd/gateway and most packages | Build fails | keep |
| `internal/logging/panic.go` | Logs a recovered panic without its value | Logging | middleware, sinks | Build fails | keep |
| `internal/logging/plain.go` | Plain logger for commands a person runs | Logging | cmd/gateway dump, hooks | Build fails | keep |
| `internal/logging/{go_test.go,logging_test.go,plain_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/netproxy

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/netproxy/http.go` | HTTP and CONNECT forward proxy | Network effects | cmd/gateway startProxy | No network effects | keep |
| `internal/netproxy/record.go` | Records connections as effects | Network effects | http.go, socks5.go | Connections not stored | keep |
| `internal/netproxy/socks5.go` | SOCKS5 listener | Network effects | cmd/gateway (effects.network.socks_proxy_addr) | SOCKS clients unseen | keep |
| `internal/netproxy/{export_test.go,failure_paths_test.go,netproxy_test.go,own_test.go,shutdown_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/observability

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/observability/health.go` | Capture health and loss counts | `/healthz`, `/api/health` | server, ui | No health | keep |
| `internal/observability/metrics.go` | Prometheus metrics | `/metrics` | cmd/gateway, server, ui | No metrics. `Upstream.Status` (:223) is unused | keep |
| `internal/observability/middleware.go` | Request counting middleware | Metrics | server, ui | No request metrics | keep |
| `internal/observability/shutdown.go` | last-shutdown.json | Reports lost work at next start | cmd/gateway; doctor | Losses at stop unseen | keep |
| `internal/observability/tracing.go` | OTLP exporter setup | tracing.enabled | cmd/gateway | No traces | keep |
| `internal/observability/{bench_test.go,health_test.go,metrics_test.go,tracing_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/protocols/anthropic

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/protocols/anthropic/adapter.go` | Anthropic adapter | The protocol adapter | cmd/gateway registered() | No /anthropic route | keep |
| `internal/protocols/anthropic/cost.go` | Embeds prices.csv and reads cost facts | The protocol adapter | internal/cost | No cost | keep |
| `internal/protocols/anthropic/parser.go` | Parser entry | The protocol adapter | capture through core.Parser | No events | keep |
| `internal/protocols/anthropic/prices.csv` | Published price table | Cost | `//go:embed` in cost.go:13 | Build fails | keep |
| `internal/protocols/anthropic/ratelimit.go` | Model-call test and limit error body | The protocol adapter | ratelimit | Rate limiter cannot word errors | keep |
| `internal/protocols/anthropic/request.go` | Parses a Messages request | The protocol adapter | parser.go | No request events | keep |
| `internal/protocols/anthropic/response.go` | Parses a JSON reply | The protocol adapter | parser.go | No reply events | keep |
| `internal/protocols/anthropic/stream.go` | Parses an SSE reply | The protocol adapter | parser.go | No stream events | keep |
| `internal/protocols/anthropic/usage.go` | Live usage reader | The protocol adapter | core/usage.go | No token limits or metrics | keep |
| `internal/protocols/anthropic/{adapter_test.go,capture_fidelity_test.go,cost_test.go,golden_test.go,helpers_test.go,parser_test.go,pipeline_test.go,ratelimit_test.go,stream_test.go,stream_usage_partial_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/protocols/anthropic/testdata

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/protocols/anthropic/testdata/README.md` | Fixture provenance and scrub record | Says which bytes are real | Readers of the fixtures | Lose provenance | keep |
| `internal/protocols/anthropic/testdata/{error/response_429.json,error/stream_error.sse,non_streaming/events.golden.json,non_streaming/request.json,non_streaming/response.json,non_streaming/response.sse,server_tool/response.sse,stream.events.golden.json,stream.headers,stream.sse,stream.sse.br,stream.sse.deflate,stream.sse.gz,stream.sse.zst,tool_order/response.sse,tool_turn/next_request.json,tool_turn/response.sse}` | Recorded, synthetic and compressed protocol fixtures with golden events | Parser, usage and replay tests | anthropic tests; some also cmd/gateway dump, ratelimit tests (test log shows every file opened) | Tests fail | keep |

### internal/protocols/anthropic/testdata/server_tool

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/protocols/anthropic/testdata/server_tool/websearch.sse` | Recorded web-search stream (570 lines, 50 KB) | Source the assembled server_tool and tool_order fixtures were cut from | No code; only testdata/README.md and specs/002. Tests pass without it | Lose the recording; README would need editing | keep: the documented recording |

### internal/protocols/anthropic/testdata/tool_turn

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/protocols/anthropic/testdata/tool_turn/response.headers` | Recorded headers of the tool turn (22 lines) | Record of the content type | No code (one comment, pipeline_test.go:630); README. Tests pass without it | README and comment need editing | keep: the documented recording |

### internal/ratelimit

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/ratelimit/fixedwindow.go` | Fixed-window in-memory limiter | The one strategy | limiter.go | No limiting | keep |
| `internal/ratelimit/limiter.go` | Limiter interface | Rate limiting | cmd/gateway | Build fails | keep |
| `internal/ratelimit/middleware.go` | Per-key HTTP middleware | Rate limiting | cmd/gateway | No limiting | keep |
| `internal/ratelimit/{fixedwindow_test.go,middleware_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/server

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/server/middleware.go` | Request id, access log, recover, host and origin guard | Security and logging | server.go | Unguarded routes | keep |
| `internal/server/server.go` | HTTP server, router, health | The API listener | cmd/gateway, hooks | No listener. Holds test-only `New`, `NewWithMetrics` | keep |
| `internal/server/{accesslog_test.go,guard_test.go,metrics_test.go,server_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/startup

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/startup/startup.go` | Backoff state of a run under a login service | Crash-loop backoff | cmd/gateway, identity, install, uncaptured | Build fails | keep |
| `internal/startup/startup_test.go` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/store

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/store/content.go` | Content-addressed inline and blob storage | The capture store | store writes and reads | No bodies | keep |
| `internal/store/effects.go` | Effects and snapshots | The capture store | effects, netproxy, ui | No effects | keep |
| `internal/store/exchange.go` | Saves exchanges and parses | The capture store | capture | No capture | keep |
| `internal/store/hidden.go` | Hides rows a cleanup has marked | The capture store | every read query | Deleted data shows again | keep |
| `internal/store/hooks.go` | Saves hook events | The capture store | hooks sink | No hook data | keep |
| `internal/store/migrate.go` | Store migrations | The capture store; migrations are never removed | store.Open | Existing stores cannot open | keep |
| `internal/store/prune.go` | Cleanup by age | The capture store | `gateway prune`, UI cleanup, keep_days | No cleanup | keep |
| `internal/store/reader.go` | Read-only store handle and rows | The capture store | dump, export, ui | Nothing readable | keep |
| `internal/store/reader_cache.go` | Max row ids for cache checks | The capture store | ui/hub.go, disk_cache.go | Caches cannot check freshness | keep |
| `internal/store/reader_ctx.go` | Queries under a request context | The capture store | ui | No page data. Holds test-only methods | keep |
| `internal/store/reader_sessions.go` | Session list queries | The capture store | ui, export | No session list. Holds test-only methods | keep |
| `internal/store/reader_today.go` | Day totals queries | The capture store | ui/api_today.go | No totals | keep |
| `internal/store/reader_versions.go` | Cache version keys | The capture store | ui caches | Stale pages | keep |
| `internal/store/refs.go` | Content reference index for cleanup | The capture store | exchange.go, prune.go | Cleanup could delete shared content | keep |
| `internal/store/store.go` | Opens and writes the SQLite store | The capture store | capture, hooks, effects, cmd/gateway | No capture | keep |
| `internal/store/{blob_write_fail_test.go,clearroots_test.go,content_test.go,effects_test.go,export_test.go,hooks_test.go,migrate_041_test.go,prune_attack_links_test.go,prune_attack_lock_test.go,prune_attack_marks_test.go,prune_attack_olderwriter_test.go,prune_attack_plan_test.go,prune_attack_race_test.go,prune_attack_snapshot_test.go,prune_bench_real_test.go,prune_bench_test.go,prune_hidden_test.go,prune_leftovers_test.go,prune_process_test.go,prune_refs_test.go,prune_review_test.go,prune_test.go,reader_cache_test.go,reader_ctx_test.go,reader_folders_test.go,reader_sessions_test.go,reader_test.go,reader_today_plan_test.go,reader_today_test.go,reader_versions_plan_test.go,reader_versions_test.go,session_key_test.go,store_test.go,unassigned_test.go}` | Tests, test helpers and benchmarks of this package; prune_bench*, parts of prune_review and prune_leftovers run only with `LLMGW_*_BENCH*` set | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/timeline

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/timeline/build.go` | Builds timeline entries from events | Read model behind the page and export | ui, export | No session view | keep |
| `internal/timeline/digest.go` | Cheap per-session summary | Read model behind the page and export | ui session list | No titles. `UserTexts` (:308) is unused | keep |
| `internal/timeline/exchange.go` | One exchange in detail | Read model behind the page and export | ui/api_exchange.go | No exchange page | keep |
| `internal/timeline/facts.go` | Per-call facts | Read model behind the page and export | build, ui | Side calls and threads lost. Holds test-only `CallFacts` (:143) | keep |
| `internal/timeline/harness.go` | Joins hook events to tool calls | Read model behind the page and export | build.go | Tool states lost | keep |
| `internal/timeline/incremental.go` | Incremental rebuild | Read model behind the page and export | ui/build_session.go | Slow live updates. `State.Options` (:215) is unused | keep |
| `internal/timeline/sessions.go` | Session stats and prompt preview | Read model behind the page and export | ui | Build fails | keep |
| `internal/timeline/usage.go` | Token and cost totals | Read model behind the page and export | ui, export | No totals | keep |
| `internal/timeline/view.go` | Session view types | Read model behind the page and export | ui, export | Build fails | keep |
| `internal/timeline/view_build.go` | Groups calls into turns | Read model behind the page and export | view.go | No turns | keep |
| `internal/timeline/view_call.go` | Call details | Read model behind the page and export | ui calls route | No call dialog | keep |
| `internal/timeline/view_effects.go` | Effects in the view | Read model behind the page and export | view.go | No effects in view | keep |
| `internal/timeline/view_lists.go` | Files, commands and sites tabs | Read model behind the page and export | view.go | Tabs empty | keep |
| `internal/timeline/view_overview.go` | Overview and "Needs a look" | Read model behind the page and export | view.go | No overview | keep |
| `internal/timeline/view_turns.go` | Renders turns | Read model behind the page and export | view.go | No turns | keep |
| `internal/timeline/{blocktext_test.go,build_test.go,cost_test.go,export_test.go,fixture_test.go,harness_test.go,helpers_test.go,incremental_internal_test.go,look_race_test.go,memo_test.go,stats_test.go,title_test.go,usage_test.go,view_classifier_test.go,view_prompt_test.go,view_test.go}` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/ui

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/ui/api_effects.go` | Effect routes | The UI API | page (unassigned, content, diff) | No effects. `/sessions/{id}/effects` is not called by the page | keep |
| `internal/ui/api_exchange.go` | One exchange JSON | The UI API | page | No exchange page | keep |
| `internal/ui/api_export.go` | Export routes | The UI API | page; docs/ui.md | No download | keep |
| `internal/ui/api_prune.go` | Storage and cleanup routes | The UI API | page cleanup | No cleanup in the page | keep |
| `internal/ui/api_sessions.go` | Session list, ungrouped, session routes | The UI API | page | No list. `/api/sessions/{id}` is not called by the page; test-only `sessionMatches` (:761) | keep |
| `internal/ui/api_timeline.go` | Timeline, exchange and body routes | The UI API | page (exchange, body) | No exchange page. `/timeline` is not called by the page | keep |
| `internal/ui/api_today.go` | `/api/today` | The UI API | page | No day totals | keep |
| `internal/ui/api_unassigned_groups.go` | Unassigned connections grouped | The UI API | page; docs/ui.md | No unassigned page | keep |
| `internal/ui/api_uncaptured.go` | `/api/uncaptured` | The UI API | page | Missed runs not shown | keep |
| `internal/ui/api_view.go` | View, tool and call routes, view memo | The UI API | page | No session page | keep |
| `internal/ui/build_gate.go` | Limits concurrent computes | The UI API | caches | Load spikes | keep |
| `internal/ui/build_session.go` | One full or incremental build | The UI API | caches, routes | No builds | keep |
| `internal/ui/call_facts.go` | Call facts JSON | The UI API | build_session.go, routes | Build fails. Holds test-only `callFacts` (:31) | keep |
| `internal/ui/digest_cache.go` | Session summary cache | The UI API | session list | Slow list. Holds test-only `newDigestCache`, `len` | keep |
| `internal/ui/disk_cache.go` | Persistent view cache (spec 030) | The UI API | cmd/gateway, view route | Slow after restart. Holds test-only `Build`, `flush` | keep |
| `internal/ui/entries.go` | Entry JSON | The UI API | timeline route, hub | Build fails | keep |
| `internal/ui/errors.go` | JSON error envelope | The UI API | all routes | Build fails | keep |
| `internal/ui/export.go` | Export built from the store, for CLI and routes | The UI API | cmd/gateway export, api_export.go | No export. Holds test-only `SessionView` (:29) | keep |
| `internal/ui/flight.go` | Detached build lifetime and shutdown wait | The UI API | caches, hub | Unsafe shutdown | keep |
| `internal/ui/hub.go` | Live update hub | The UI API | stream.go, capture OnCommit | No live updates | keep |
| `internal/ui/hub_effects.go` | Live effect events | The UI API | hub.go | Effects not live | keep |
| `internal/ui/hub_prune.go` | Tells streams a cleanup ran | The UI API | hub.go | Page keeps deleted data | keep |
| `internal/ui/middleware.go` | Security headers, host and origin checks, GET only | The UI API | ui.go | Unguarded UI | keep |
| `internal/ui/prune.go` | Runs cleanups for route, schedule and CLI | The UI API | cmd/gateway, api_prune.go | No cleanup | keep |
| `internal/ui/store_oracle.go` | Replays a real store copy through both build paths; build tag `storeoracle` | Manual check of spec 040 AC3; not in the binary or `make verify` | Only cmd/gateway/store_oracle_test.go (tag and `GATEWAY_STORE_ORACLE_DIR`) | Lose the real-store oracle; incremental_oracle_test.go still covers fixtures | ask: default remove (A3) |
| `internal/ui/stream.go` | SSE stream routes | The UI API | page | No live updates | keep |
| `internal/ui/timeline_cache.go` | Built-session cache | The UI API | routes, hub | Slow pages. Holds test-only `len`, `buildCounts` | keep |
| `internal/ui/ui.go` | UI router, deps, embeds web/; `/api/health`, `/metrics` | The UI API | cmd/gateway | No page | keep |
| `internal/ui/view.go` | Session view assembly shared by API and CLI | The UI API | api_view.go, export.go | No view. Holds test-only `sessionView`, `sessionViewChecked` | keep |
| `internal/ui/{api_digest_test.go,api_effects_test.go,api_exchange_cache_test.go,api_exchange_test.go,api_export_many_test.go,api_export_test.go,api_prune_test.go,api_sessions_page_test.go,api_sessions_test.go,api_timeline_test.go,api_today_equiv_test.go,api_today_range_test.go,api_today_test.go,api_unassigned_groups_test.go,api_uncaptured_test.go,api_unwatched_test.go,api_view_test.go,blob_unavailable_test.go,build_session_test.go,call_facts_test.go,chips_test.go,cost_test.go,digest_cache_test.go,disk_cache_test.go,end_only_test.go,export_test.go,fast_rows_test.go,hub_catchup_test.go,hub_hook_test.go,hub_test.go,incremental_oracle_test.go,incremental_test.go,live_build_test.go,prune_cache_test.go,prune_status_test.go,review_round2_test.go,shutdown_wait_test.go,stale_digest_test.go,stale_stream_test.go,stream_test.go,text_memo_test.go,timeline_bench_test.go,timeline_cache_test.go,ui_test.go,unassigned_bench_test.go,web_test.go}` | Tests, test helpers and benchmarks of this package; BenchmarkSessionList_WarmCache in digest_cache_test.go fails today | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### internal/ui/web

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/ui/web/index.html` | the single HTML page | the page shell | served at `/`; `web_test.go` | no web UI | keep |
| `internal/ui/web/boot.js` | pre-paint theme and style script | stops a flash of the wrong theme | `index.html`; `theme.test.js` | light or stark users see a dark flash | keep |
| `internal/ui/web/style.css` | the stylesheet | all styling | `index.html`; contrast, layout, sticky, scroll tests | unstyled page | keep |
| `internal/ui/web/app.js` | page entry: routing, loading, streams | runs the UI | `index.html`; `app.test.js`, `app-list.test.js` | blank page | keep |
| `internal/ui/web/api.js` | fetch and SSE helpers | all API reads | `app.js`, `exchange-detail.js`; `api.test.js` | no data | keep |
| `internal/ui/web/store.js` | small state store | holds list state | `app.js` | app.js fails to load | keep |
| `internal/ui/web/route.js` | hash route parse and build | URLs and Back | `app.js`; `route.test.js` | navigation breaks | keep |
| `internal/ui/web/filters.js` | list filter kinds | filter buttons and URL | `route.js`, `sessions-page.js`; `filters.test.js` | imports fail | keep |
| `internal/ui/web/range.js` | today / 7d / 30d range | totals tiles | `app.js`, `sessions-page.js`; `range.test.js` | imports fail | keep |
| `internal/ui/web/merge.js` | merges a live row with the held one | no stale rows on live updates | `app.js`; `merge.test.js` | imports fail | keep |
| `internal/ui/web/keys.js` | keyboard shortcuts | key handling and help dialog | `app.js`, `shell.js`; keybar tests | imports fail | keep |
| `internal/ui/web/theme.js` | theme and style choice | Settings pickers | `app.js`, `shell.js`; `theme.test.js` | imports fail | keep |
| `internal/ui/web/terms.js` | help text for on-screen terms | hover help and Legend | `shell.js`, `story.js`, others; `legend.test.js` | imports fail | keep |
| `internal/ui/web/fmt.js` | formatting and DOM builders | shared by most modules | 12 web modules | page fails to load | keep |
| `internal/ui/web/entries.js` | pure helpers for rows and entries | time, merge and JSON display | `app.js`, `dialog.js`, list pages; `entries.test.js` | imports fail; holds dead functions (listed above) | keep |
| `internal/ui/web/cost.js` | API-equivalent cost text | the only file that writes money | `call-dialog.js`, `session-page.js`, `sessions-page.js`; `web_test.go` | imports fail | keep |
| `internal/ui/web/effects.js` | effect glyphs and texts | unassigned page and effect rows | `app.js`, `effects-list.js`; `effects.test.js` | imports fail | keep |
| `internal/ui/web/effects-list.js` | unassigned connections and files page | the `#/unassigned` page | `app.js`; effects and unassigned-groups tests | page lost | keep |
| `internal/ui/web/unassigned-groups.js` | grouping of unassigned connections | list section and page | `effects-list.js`, `sessions-page.js`; its test | imports fail | keep |
| `internal/ui/web/sessions-page.js` | sessions list page | landing page | `app.js`; many tests | UI lost | keep |
| `internal/ui/web/session-page.js` | one session page | session view | `app.js`; view, live-stable tests | UI lost | keep |
| `internal/ui/web/story.js` | turns and tool rows | session story | `session-page.js`, `dialog.js`, `call-dialog.js` | imports fail | keep |
| `internal/ui/web/side-card.js` | files, commands, sites, context tabs | session view tabs | `session-page.js`; `view.test.js`, `unwatched.test.js` | tabs lost | keep |
| `internal/ui/web/dialog.js` | details dialog for tool, file, site | session view | `session-page.js`, `side-card.js` | imports fail | keep |
| `internal/ui/web/call-dialog.js` | model call details dialog | session view | `app.js`; `call-dialog.test.js` | UI lost | keep |
| `internal/ui/web/exchange-detail.js` | full exchange page | `#/exchanges/{id}` | `app.js`; `declutter.test.js`, `app.test.js` | page lost | keep |
| `internal/ui/web/ungrouped-list.js` | ungrouped exchanges page | `#/ungrouped` | `app.js`; `declutter.test.js` | page lost | keep |
| `internal/ui/web/export-dialog.js` | export dialog | download sessions | `session-page.js`, `sessions-page.js`; export tests | export from UI lost | keep |
| `internal/ui/web/cleanup.js` | storage and cleanup section of Settings | spec 061; ADR 0028 | `app.js`; `cleanup.test.js` | cleanup from UI lost | keep |
| `internal/ui/web/health.js` | capture-health banner | spec 045/047 | `app.js`, `shell.js`; `health-banner.test.js` | banner lost | keep |
| `internal/ui/web/shell.js` | header, Settings, help, Legend | frame of every page | `app.js`; shell tests | UI lost | keep |
| `internal/ui/web/markdown.js` | safe Markdown renderer | prompts and answers | `story.js`; `markdown.test.js` | imports fail | keep |
| `internal/ui/web/tool-card.js` | copy button (and an unused link) | copy buttons | `story.js`, `dialog.js`, `exchange-detail.js` | imports fail; `truncatedLink` is dead (listed above) | keep |
| `internal/ui/web/fade.js` | fade band on scroll boxes | shows more text below | `app.js`; `fade.test.js` | no fade band; app.js import fails | keep |
| `internal/ui/web/logo.svg` | one-colour logo used as a CSS mask | header brand mark | `style.css` `url("logo.svg")` | logo blank | keep |
| `internal/ui/web/favicon.svg` | coloured tab icon | browser tab | `index.html` `<link rel="icon">`; `web_test.go` | no tab icon; test fails | keep |

### internal/ui/web/fonts

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/ui/web/fonts/{Geist-Variable,GeistMono-Variable}.woff2` | Geist fonts (ADR 0020) | UI type; no font is fetched from elsewhere | `style.css` `@font-face`; embedded by `internal/ui/ui.go` (`//go:embed web`) | page falls back to system fonts | keep |

### internal/ui/webtest

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/ui/webtest/dom-stub.js` | minimal DOM for node tests | page builders run without a browser | 26 test files | those tests fail; 3 unused lines (listed above) | keep |
| `internal/ui/webtest/{api,app,app-list}.test.js` | fetch helpers and the whole app through `app.js` | cover live code | `node --test` in the Makefile and CI | that coverage is lost | keep |
| `internal/ui/webtest/{call-dialog,live}.test.js` | call details dialog, incl. live refresh | cover live code | `node --test` in the Makefile and CI | that coverage is lost | keep |
| `internal/ui/webtest/{view,live-stable,chip-live,prompt-source,story-layout}.test.js` | session page, turns, live updates | cover live code | `node --test` in the Makefile and CI | that coverage is lost | keep |
| `internal/ui/webtest/{sessions-page,pending-rows,range-tiles,uncaptured,empty-page,list-export}.test.js` | sessions list page | cover live code | `node --test` in the Makefile and CI | that coverage is lost | keep |
| `internal/ui/webtest/{effects,unassigned-groups,unwatched}.test.js` | unassigned page and too-big folders note | cover live code | `node --test` in the Makefile and CI | that coverage is lost | keep |
| `internal/ui/webtest/{export,cost,merge,range,route,filters,markdown,keybar}.test.js` | pure modules | cover live code | `node --test` in the Makefile and CI | that coverage is lost | keep |
| `internal/ui/webtest/entries.test.js` | `entries.js` helpers | covers live code, plus `compareEntries` and `hookLabel` which only tests call | `node --test` in the Makefile and CI | that coverage is lost | keep |
| `internal/ui/webtest/{shell,legend,health-banner,declutter,theme,fade}.test.js` | header, help, banner, theme, fade | cover live code | `node --test` in the Makefile and CI | that coverage is lost | keep |
| `internal/ui/webtest/cleanup.test.js` | storage and cleanup section | covers live code | `node --test` in the Makefile and CI | that coverage is lost | keep |
| `internal/ui/webtest/{contrast,layout,sticky-header,scroll-ends}.test.js` | checks on `style.css` text | guard contrast and layout rules | `node --test` in the Makefile and CI | that coverage is lost | keep |
| `internal/ui/webtest/dom-api.test.js` | forbids array methods on `.children` | guards a browser-only bug the stub cannot show | `node --test` in the Makefile and CI | that coverage is lost | keep |

### internal/uncaptured

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `internal/uncaptured/uncaptured.go` | Record of runs that missed the gateway | Page and doctor report them | install, ui | Build fails; count lost | keep |
| `internal/uncaptured/uncaptured_test.go` | Tests, test helpers and benchmarks of this package | Proves the package | `go test ./...` (make verify, CI) | Lose coverage | keep |

### specs

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `specs/000-foundation/{plan.md,research.md,spec.md,tasks.md}` | Spec folder 000 | Project history (never removed) | ADR 0002-config-format-and-loader.md, internal/config/load.go | History of the feature lost | keep |
| `specs/001-core-and-anthropic-passthrough/{plan.md,research.md,spec.md,tasks.md}` | Spec folder 001 | Project history (never removed) | PLAN.md, docs/roadmap.md | History of the feature lost | keep |
| `specs/002-capture-and-canonical-events/{plan.md,research.md,spec.md,tasks.md}` | Spec folder 002 | Project history (never removed) | ADR 0004-capture-store.md, ADR 0005-secrets-in-captured-content.md | History of the feature lost | keep |
| `specs/003-sessions-and-timeline/{changes/CR-001.md,plan.md,research.md,spec.md,tasks.md}` | Spec folder 003 | Project history (never removed) | AGENTS.md, PLAN.md | History of the feature lost | keep |
| `specs/004-session-key-absent-header-warning/{brief.md,research.md}` | Spec folder 004 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/005-session-token-usage/{changes/CR-001.md,plan.md,research.md,spec.md,tasks.md}` | Spec folder 005 | Project history (never removed) | PLAN.md | History of the feature lost | keep |
| `specs/006-rate-limiting/{plan.md,research.md,spec.md,tasks.md}` | Spec folder 006 | Project history (never removed) | ADR 0008-in-memory-fixed-window-limiter.md | History of the feature lost | keep |
| `specs/007-settle-disconnect-race/{brief.md,research.md}` | Spec folder 007 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/009-web-ui/{changes/CR-001.md,changes/CR-002.md,changes/CR-003.md,plan.md,research.md,spec.md,tasks.md}` | Spec folder 009 | Project history (never removed) | PLAN.md, ADR 0007-viewer-cli-first.md, internal/core/purity_test.go | History of the feature lost | keep |
| `specs/010-harness-hooks/{changes/CR-001.md,plan.md,research.md,spec.md,tasks.md}` | Spec folder 010 | Project history (never removed) | check 010-hooks-ui.md | History of the feature lost | keep |
| `specs/011-capture-memory-limit-flake/{brief.md,research.md}` | Spec folder 011 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/012-session-header-live/{brief.md,research.md}` | Spec folder 012 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/013-web-ui-redesign/{changes/CR-001.md,changes/CR-002.md,changes/CR-003.md,gateway-ui-v4.html,plan.md,research.md,spec.md,tasks.md}` | Spec folder 013 | Project history (never removed) | check 013-web-ui.md | History of the feature lost | keep |
| `specs/014-file-and-network-effects/{plan.md,research.md,spec.md,tasks.md}` | Spec folder 014 | Project history (never removed) | docs/clients/claude-code.md, check 014-effects.md | History of the feature lost | keep |
| `specs/015-effect-attribution/{plan.md,research.md,spec.md,tasks.md}` | Spec folder 015 | Project history (never removed) | check 015-attribution.md, docs/what-gets-recorded.md | History of the feature lost | keep |
| `specs/016-web-ui-v2/{plan.md,research.md,spec.md,tasks.md}` | Spec folder 016 | Project history (never removed) | check 016-session-page.md, check seed-session.mjs | History of the feature lost | keep |
| `specs/017-sessions-list-and-call-details/{research.md,spec.md,tasks.md}` | Spec folder 017 | Project history (never removed) | check 017-sessions-and-calls.md, docs/roadmap.md | History of the feature lost | keep |
| `specs/018-side-call-turns/{research.md,spec.md}` | Spec folder 018 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/019-fast-shutdown/{research.md,spec.md}` | Spec folder 019 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/020-api-equivalent-cost/{research.md,spec.md}` | Spec folder 020 | Project history (never removed) | check 020-cost.md, internal/protocols/anthropic/prices.csv | History of the feature lost | keep |
| `specs/021-self-observability/{research.md,spec.md}` | Spec folder 021 | Project history (never removed) | PLAN.md, ADR 0018-prometheus-client-and-otel-sdk.md, check 021-self-observability.md | History of the feature lost | keep |
| `specs/022-loopback-only/{research.md,spec.md}` | Spec folder 022 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/023-one-command-install/{research.md,spec.md}` | Spec folder 023 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/024-macos-fixes/{research.md,spec.md}` | Spec folder 024 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/025-macos-retest-fixes/{research.md,spec.md}` | Spec folder 025 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/026-github-actions/{research.md,spec.md}` | Spec folder 026 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/027-ui-polish/{research.md,spec.md}` | Spec folder 027 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/028-ci-flakes/{research.md,spec.md}` | Spec folder 028 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/029-ui-and-small-fixes/{research.md,spec.md}` | Spec folder 029 | Project history (never removed) | check 029-ui-and-small-fixes.md | History of the feature lost | keep |
| `specs/030-persistent-view-cache/{research.md,spec.md}` | Spec folder 030 | Project history (never removed) | check 030-persistent-view-cache.md | History of the feature lost | keep |
| `specs/031-remove-clutter/{research.md,spec.md}` | Spec folder 031 | Project history (never removed) | AGENTS.md, ADR 0021-remove-the-agent-loop-kit.md, docs/roadmap.md | History of the feature lost | keep |
| `specs/032-kit-removal-adr/{research.md,spec.md}` | Spec folder 032 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/033-docs-correctness/{research.md,spec.md}` | Spec folder 033 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/034-effects-git-hardening/{research.md,spec.md}` | Spec folder 034 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/036-macos-stream-test-hang/{research.md,spec.md}` | Spec folder 036 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/040-incremental-live-updates/{research.md,spec.md}` | Spec folder 040 | Project history (never removed) | docs/architecture.md, check 040-incremental-live-updates.md, check 051-live-session.md | History of the feature lost | keep |
| `specs/041-flakes-and-quick-speed/{research.md,spec.md}` | Spec folder 041 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/042-sessions-list-ui/{research.md,spec.md}` | Spec folder 042 | Project history (never removed) | check 042-sessions-list-ui.md | History of the feature lost | keep |
| `specs/043-fast-rows-first/{research.md,spec.md}` | Spec folder 043 | Project history (never removed) | check 043-fast-rows-first.md | History of the feature lost | keep |
| `specs/044-netproxy-shutdown-race/{research.md,spec.md}` | Spec folder 044 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/045-failures-visible/{research.md,spec.md}` | Spec folder 045 | Project history (never removed) | check 045-failures-visible.md | History of the feature lost | keep |
| `specs/046-ui-polish/{research.md,spec.md}` | Spec folder 046 | Project history (never removed) | check 046-ui-polish.md, check 051-scrollbar-spacing.md | History of the feature lost | keep |
| `specs/047-flake-and-banner/{research.md,spec.md}` | Spec folder 047 | Project history (never removed) | docs/architecture.md | History of the feature lost | keep |
| `specs/048-full-docs/{research.md,spec.md}` | Spec folder 048 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/049-notes-purge-cleanup/{research.md,spec.md}` | Spec folder 049 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/050-phase1-quick-wins/{pr.md,research.md,spec.md}` | Spec folder 050 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/051-phase2-first-run-and-features/{pr.md,research.md,spec.md}` | Spec folder 051 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/052-phase3-install-and-hardening/{pr.md,research.md,spec.md}` | Spec folder 052 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/053-phase4-pre-release-fixes/{plan.md,pr.md,research.md,spec.md}` | Spec folder 053 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/054-ci-trim/{research.md,spec.md}` | Spec folder 054 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/055-release-prep/{pr.md,research.md,spec.md}` | Spec folder 055 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/056-auto-mode-turns/{pr.md,research.md,spec.md}` | Spec folder 056 | Project history (never removed) | check 056-auto-mode-turns.md, internal/protocols/anthropic/prices.csv | History of the feature lost | keep |
| `specs/058-v1.0.1-install-fixes/{pr.md,research.md,spec.md}` | Spec folder 058 | Project history (never removed) | History; no path reference outside specs/ | History of the feature lost | keep |
| `specs/059-otel-1.48/{pr.md,research.md,spec.md}` | Spec folder 059 | Project history (never removed) | ADR 0018-prometheus-client-and-otel-sdk.md | History of the feature lost | keep |
| `specs/060-export-and-noise/{pr.md,research.md,spec.md}` | Spec folder 060 | Project history (never removed) | cmd/gateway/seed060_test.go, check 060-export-and-noise.md, docs/roadmap.md | History of the feature lost | keep |
| `specs/061-cleanup/{pr.md,research.md,spec.md}` | Spec folder 061 | Project history (never removed) | cmd/gateway/seed061_test.go, check 061-cleanup.md, docs/roadmap.md | History of the feature lost | keep |
| `specs/062-dead-code/{inventory.md,spec.md}` | Spec folder 062 | This change | The owner, for approval | The list of what goes and why is lost | keep |

### test

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `test/conventions/fixtures_test.go` | Fails on identifiers in any testdata folder | Privacy guard (spec 001 AC25) | `make test`, CI | Privacy guard lost | keep |
| `test/conventions/nobarego_test.go` | Fails on a bare `go` statement | Panic recovery rule; `internal/logging/go.go` still exists | `make test`, CI | Rule unenforced | keep |
| `test/githooks/{prepush_test,setup_test,world_test}.go` | Tests of the hooks and `make setup-git` | The hooks and target they guard exist | `make test`, CI | Hooks untested | keep |

### testdata/sessions/claude-code-task

| File | What it is | Why it is needed | What uses it | If removed | Verdict |
|---|---|---|---|---|---|
| `testdata/sessions/claude-code-task/{content,events,exchanges}.jsonl` | Scrubbed real Claude Code session (547 kB) | The one real-session fixture | `internal/timeline/fixture_test.go`, `cmd/gateway/{export_test,run_old_grouping_test}.go` and the other export tests through `fixtureStore` | Tests in cmd/gateway and internal/timeline fail (proved on a copy) | keep |
