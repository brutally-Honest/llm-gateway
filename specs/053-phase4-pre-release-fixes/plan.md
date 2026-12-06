# 053 plan

The human asked for this file for phase 4. AGENTS.md has no plan.md; research.md records the
exception (D1). The spec says what; this says in what order, by whom, and what each commit holds.

## Rules for the build

- Branch `fix/053-phase4-pre-release-fixes` from `main` @ `4109188`.
- Per item: a failing test first (shown failing on the old code), the fix, `make verify`, one
  commit (commit-conventions skill, AGENTS.md scope list), a git note
  (`Spec:` / `Research:` / `Verified by:`). Judgement calls are D-entries in research.md.
- Subagents write code and never commit. The main session (Opus) reviews every diff, runs
  `make verify`, and commits (memory: blocked-subagent-commit-main-commits).
- Never run install, uninstall or purge on this machine; tests use temp homes and fakes. Never
  touch `~/.zshrc`, the real config, service, capture store or `~/.ssh`. Never stop the running
  gateway. Never push.

## Who does what

| Model | Work |
|---|---|
| Opus (main) | spec, research, ADRs, docs, review of every diff, commits, the shell function (#24) design check, final verify |
| Sonnet | medium items: #13+#14, #15, #4/#22, #7/#8+#17, #24+#11, F gateway install look, F install.sh look, #23 goldens |
| Haiku | small items: #1, #5, #9, #20, #19, #10/#21, #16, #18, #6 |
| Opus subagent | review of the four largest Sonnet diffs: #4/#22, #15+#13, #24+#11, F (both) |

## Order and lanes

Most items touch `internal/install/{install,preflight,uninstall,service,layout}.go`, so they run
one after another in this checkout. Only items in separate files run in parallel, each in an
isolated worktree off `main` and cherry-picked here (memory: worktree-agents-branch-from-main).

**Wave 1, parallel (worktrees; files shared with nothing else):**
1. #1 DecodeLimit — `internal/capture/sink.go` (Haiku)
2. #6 too-big mark publishes a view update — `internal/effects/` (Haiku)
3. #5 `make dist-sign` — `Makefile`, a test under `internal/install/` in its own file,
   `docs/release-checklist.md` (Haiku)
4. #24 + #11 identity reasons — `internal/identity/`, `cmd/gateway/probe.go`,
   `internal/clients/claudecode/install.go` (ShellFunc only), `internal/install/doctor.go`
   (identity row) (Sonnet)

**Wave 2, sequential in this checkout (`internal/install`):**
5. #9 drop curl from preflight and doctor (Haiku)
6. #20 Will keep lists installed deps only (Haiku)
7. #19 Will remove column (Haiku)
8. #10/#21 state folder: token removed, purge removes the folder (Haiku; Opus reviews purge's checks)
9. #7/#8 PID-confirmed port holders, host filter, `/proc` fallback (Sonnet)
10. #17 Ports row wording (Haiku, after 9)
11. #18 `.bak` said once (Haiku)
12. #16 version line (Haiku; it lands in the Summary as it is, and the look moves it into the box)
13. #15 service actions follow what changed, identical binary not copied (Sonnet)
14. #13 + #14 `--no-service` removes the service; dry run prints the hand-start command (Sonnet, after 13)
15. #4/#22 settings merge: `claudecode.MergeSettings`, the `Client.MergeSettings` hook, the
    settings diff in the Plan (Sonnet)

**Wave 3, the look, sequential:**
16. F gateway install: style layer in `layout.go` (colour, bold, dim, boxes, spinner, all off
    when not a terminal or `NO_COLOR`), banner, "Changes", the Installed box, `/dev/tty`
    prompts and the no-terminal stop (Sonnet)
17. F install.sh: banner, four steps with spinner, `/dev/tty` path line, the
    `LLM_GATEWAY_FROM_INSTALL_SH` hand-over; the pipe-into-sh test and the no-escape-code
    tests (Sonnet)
18. #23 real goldens (real client, systemd over the fake runner), the doc sample from the
    golden, and `TestInstallDocSampleMatchesGolden` rendering the install itself (Sonnet)

## Commits (expected)

1. `docs(spec): add the phase 4 spec, plan and research`
2. one commit per item, in the order above (18 commits; #24 and #11 are two)
3. `docs(adr): …` for ADR 0026 (settings ownership), ADR 0027 (service actions follow what
   changed, #13 and #15). No ADR 0028: install.sh keeps ADR 0023's order (approval, point 1)
4. `docs(docs): …` install.md (settings merge, curl, state folder, Testing with
   `LLM_GATEWAY_BASE_URL`), clients/claude-code.md (the fallback reasons), manual checks
   `docs/manual-checks/053-*.md`
5. `docs(roadmap): add the phase 4 done entry`
6. `docs(spec): record phase 4 decisions and the pr evidence` (research, pr.md)

QUICK-WINS.md is git-ignored: section 6 is updated in place with each item's commit, never
committed.

## Manual checks (written, not run)

`docs/manual-checks/053-*.md`, for the Docker container the human described (Ubuntu 24.04,
systemd as PID 1, user `gw` uid 2000 with zsh and lingering, `--privileged --cgroupns=host -v
/sys/fs/cgroup:/sys/fs/cgroup:rw`, entered with the given `docker exec`). Commands copy-paste
ready, no placeholders:
- `053-container.md`: building the image and starting the container, copying `bin/gateway`
  and `dist/` in, a local file server, and the host-side signing commands (the human runs them
  by hand with the real key).
- `053-install-look.md`: `cat install.sh | sh` against the local server, colour vs
  `NO_COLOR` vs `| cat`, no-terminal stop, the four golden shapes.
- `053-service-and-state.md`: #13, #14, #15 (MainPID unchanged after a no-change reinstall),
  #10/#21, #19, #20, #7/#17 with ss removed.
- `053-claude-function.md`: each fallback reason (#24) and doctor's identity row (#11), and
  #4/#22 with `allowAllUnixSockets` and `env.FOO` surviving install.

## End of build

`make verify`; `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...` (the CI pin);
`docs/roadmap.md` Done line; `specs/053-…/pr.md` (each AC with its test, deviations, manual
checks to run); QUICK-WINS section 6 updated per item with its commit; then report and stop
before push.
