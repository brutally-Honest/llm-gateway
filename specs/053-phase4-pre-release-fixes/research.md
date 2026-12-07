# 053 research

## Progress
- [x] 2026-12-06 branch fix/053-phase4-pre-release-fixes from main @ 4109188; spec and plan
  written, approved by the human with eight answers (spec, "Decisions taken at approval")

## Decisions
- **D1** (2026-12-06) — This phase has a `plan.md`, which AGENTS.md's workflow does not use. The
  human asked for it in the phase-4 prompt and approved it. It holds order, models and lanes
  only; the spec stays the source of intent.
- **D2** (2026-12-06) — Item numbers are the bullets of QUICK-WINS section 6 counted from 1
  (#1 the DecodeLimit entry … #24 the fallback line). The human's prompt uses that numbering.
- **D3** (2026-12-06) — install.sh's steps follow ADR 0023 (human, approval point 1): [2/4]
  fetches `SHA256SUMS` and `SHA256SUMS.sig` and verifies; only then is the archive name read,
  in [3/4]. No ADR 0028.
- **D4** (2026-12-06) — #7: the identity route is mounted on the API listener only
  (`cmd/gateway/run.go`, `identity.Mount`). The identity-check fallback (approval point 4) runs
  against the probed port, as the human asked, so it can pass only for the API port. A UI or
  proxy port with no lsof, no ss and no `/proc` stops the install. Crediting those ports from
  the API port's answer would bring back #7's own bug (a moved listener held by another program
  while the gateway answers on the API port). In practice Linux always has `/proc` and macOS
  always has `/usr/sbin/lsof`, so this case is rare.
- **D5** (2026-12-06) — #24: `gateway probe` prints the reason alone on stderr (no
  `gateway probe:` prefix), so the function relays it as is; the reasons come from typed errors
  in `internal/identity`, and doctor (#11) prints the same `Error()` text.
- **D6** (2026-12-06) — The shell row's detail is `~/.zshrc: adds the claude function (N
  lines)`: the human's two-space separator would be folded by the wrapper, which splits on
  spaces, so a colon separates the path from the words (approval point 8).
- **D7** (2026-12-06) — The settings merge lives in `internal/clients/claudecode`
  (`MergeSettings`), reached through a new `Client.MergeSettings` field, so `internal/install`
  still names no client. → ADR-0026.
- **D8** (2026-12-06) — #4/#22: doctor's `CheckSettings` changed after all, in two small ways:
  it judges only hooks whose URL path is the gateway's route, and a list in the expected
  document matches when the file holds every expected item in any position. Without that, a
  user hook kept beside the gateway's reads as "hooks differs". This keeps the human's rule
  ("doctor ignores user keys"), so it is not a deviation.
- **D9** (2026-12-06) — #4/#22: the Plan and the dry run diff only the keys install owns
  (`claudecode.OwnedSettings`), never the whole file. A user key can hold a secret
  (`env.ANTHROPIC_API_KEY`, `apiKeyHelper`), and a first-time reorder would show every line.
  A reorder-only change prints no diff; the Notes line covers it. Found in the main session's
  review of the subagent's first version.
- **D10** (2026-12-06) — #7: five phase-3 tests were deleted, not edited, because their premise
  was the behaviour this item removes (a health answer credits a port):
  `TestPortsOwnGatewayRecognisedFromRealBodyWithoutTools`, `…DegradedStillRecognised`,
  `…FoundByHealth`, `TestPortsUnknownProcessNotTakenForGateway`,
  `TestPortsOwnGatewayWhileUIWarmsUp`. `TestPortsHealthAnswerAloneDoesNotCreditAnotherPort`
  covers the case now. The fake's identity check answers yes by default (doctor's tests rely on
  it); port tests that need it to fail set `identityErr`.
- **D11** (2026-12-06) — #7: a wildcard or v4-mapped listener in `/proc` counts as holding a
  loopback host's port, since a bind there would collide. A `/proc` holder whose `comm` is
  unreadable is "an unknown process (pid N)": it has a pid, so it is judged by pid, not by the
  identity check.
- **D12** (2026-12-06) — #10/#21: the state file names come from the packages that write them
  (`identity.Path`, `uncaptured.Path`, `startup.Path`, through `statenames.go`), not literals,
  so purge's check of "only files the gateway makes" cannot drift. When purge is declined, the
  state folder and its records stay and are listed under Will keep.
  `TestUninstallPurgeListsWhatItKeeps` asserted the old purge behaviour (records kept) and was
  changed to AC12's.
- **D13** (2026-12-06) — #19: uninstall's `run` rows go through `e.command`, not `e.hang`, so a
  long command is never wrapped (the subagent's first version wrapped them).
- **D14** (2026-12-06) — #6 uses commit scope `capture`, as the earlier `internal/effects`
  commits do (AGENTS.md has no `effects` scope).
- **D15** (2026-12-06) — Wave 1 ran in worktrees off `main`. The subagents did not commit; the
  main session applied each diff with `git apply -3`, ran `make verify` and committed. #24 and
  #11 came from one worktree and were split into two commits. `make verify` ran on the tree
  holding both, not on the #24 commit alone.
- **D16** (2026-12-06) — install.sh look: `ssh-keygen` is listed in step 1 only when present
  and judged in step 2 (refusal, or the skip with `LLM_GATEWAY_SKIP_SIGNATURE=1`); an
  unsupported OS or CPU is a step-1 row; MB is 10^6 bytes with one decimal; the spinner label
  is `Downloading` until the archive is in, and the final line adds version, os/arch and size;
  the TTY path is one `TTY=/dev/tty` line tests replace in a copy, like `RELEASE_KEY`.
- **D17** (2026-12-06) — #15: `StartCommands` takes `restartWhy{unit, inputs}` and reads the
  live status, and `Start` recomputes at apply time, so the commands can differ from the Plan
  if the service changes state in between. A changed unit on a stopped service runs
  daemon-reload, enable, start. On launchd a job that is not loaded takes the full bootstrap
  path even with an unchanged plist. The binary is compared by size, then a streamed sha256.
- **D18** (2026-12-06) — #15: the subagent wrote the code before the tests. The main session
  showed failing-before by running the new `TestReinstall*` tests in a scratch worktree of
  the previous commit (each saw daemon-reload, enable, restart); the table tests use the new
  signature and cannot run against the old code.
- **D19** (2026-12-06) — #13/#14 are one commit, as plan.md lists them. Uninstall's service
  removal, restore and routed warning were extracted and shared, not copied. The routed
  question comes after `Proceed?` and only when there is a stop command; no terminal is "no".
  Only a unit install made (in the state, or carrying the managed mark) is removed.
- **D20** (2026-12-06) — #16 puts the Version row in Summary first; the install look then
  moves it into the Installed section. Dated manual checks 052 and macos-v1-retest-2 still
  quote the old `Upgrade` row; they are records of past runs and are not edited.
- **D21** (2026-12-06) — Install look: the banner prints for `--check` and `--dry-run` too,
  since the no-terminal stop comes after it; doctor and uninstall get colour only; Plan
  Notes, doctor `fix:` lines and Do by hand items are never dimmed because they can hold
  commands. The subagent kept `--no-shell` printing nothing by hand; approval point 8 names
  `--no-shell`, so the main session made it print the block under Do by hand
  (`TestNoShellPrintsTheBlockByHand`, failing before) and pointed its Off line there.
- **D22** (2026-12-07) — F1: `--yes` without `--install-deps` skips every offer before it is
  printed, so neither the offer text nor `/dev/tty` is touched; one line names the skipped
  ones and gives `--install-deps`. A required one skipped (Claude Code) still stops the
  install with the closing line of D29.
- **D23** (2026-12-07) — F2: the leading `v` is stripped where a version is shown
  (`shownVersion`: banner, Installed box, doctor), not where it is recorded, so the state
  keeps the build's version and `v1.2.3` against `1.2.3` reads `(unchanged)`. `gateway
  --version` still prints the raw build version; F2 named only install's output.
- **D24** (2026-12-07) — F3: the consequence is printed once after the Preflight rows, when
  `SandboxOK` is false on Linux; the Off section after install still names the sandbox part
  off, as the install's result.
- **D25** (2026-12-07) — F4: uninstall's shell row counts the marker block's lines and points
  to a `sed` command over the markers (uninstall has no dry run); a path with unusual
  characters is quoted (`shellArg`). At uninstall's 12-column indent the line is 81 columns,
  so the command wraps whole onto its own line.
- **D26** (2026-12-07) — F5: purge says what it deletes as a wrapped sentence, then asks
  `Delete them?` (or `Delete it?`) on its own line.
- **D27** (2026-12-07) — F6: the restart fix uses the service manager's `StartHint`, and
  covers a refused token file, a wrong answer and a gateway with no token; a refused folder
  keeps the install fix, since the gateway cannot write a token there either. The manual
  check's `grep -i identity` hid the old fix line (`gateway install`), which was the wrong
  advice anyway.
- **D28** (2026-12-07) — F7: settings diffs hide user keys by design: `change.view` is
  `OwnedSettings`, so both sides are cut to install's own keys before diffing and no user
  key can be context. No masking was added. Probe: the shell startup file's `--dry-run`
  diff has no such view, and an `export ANTHROPIC_API_KEY=…` within three lines of the
  block prints as context; left for the human to decide (outside F7's settings scope).
- **D29** (2026-12-07) — F8: `blockers` words both closing lines (`--check`'s `Not ready`
  and install's `Stopped`) from the missing required rows: a busy port, the missing
  dependencies, or both; offers are named only for a dependency with an offer command.
- **D30** (2026-12-07) — F9 closes D28's open item: the shell file's diff shows no context line
  outside the managed block (`unifiedDiffShown` with the block spans of both sides), instead
  of masking by key name, so no line of the user's is ever context. Changed lines are still
  shown: replacing a hand-written function prints its removed lines, which are the change
  install makes (and the replace question already shows them). Uninstall prints no shell diff
  since F4. `TestShellDiffShowsNoUserLines` is D28's probe, kept as a regression test.
- **D31** (2026-12-07) — F10 supersedes D23's note on `gateway --version`: it, the startup log's
  `version`, `gateway_build_info{version}` and the tracing `service.version` now use
  `install.ShownVersion` (no leading v). The raw build string stays where it is compared:
  `install-state.json` with upgrade detection, and the UI disk cache's build identity. The UI
  prints no gateway version (its `version` fields are data versions). A Grafana panel that
  matched `version=~"v.*"` would need the new form; the shipped dashboard does not filter.

## Notes
- install.sh already had `LLM_GATEWAY_BASE_URL` (spec 024) and it never skipped the signature
  check: only `LLM_GATEWAY_SKIP_SIGNATURE=1` does, and only when `ssh-keygen -Y verify` is
  missing. AC37 adds the docs and a test.
- The install goldens were stale because `testClient()` has a one-line fake function and the
  fake service manager prints `systemctl --user start`; the doc test compared the doc with that
  stale golden, so both agreed and passed (#23).
- Go has no terminal check in the standard library apart from `ModeCharDevice`, which is true
  for `/dev/null` too; `real.go` already rules out `/dev/null`. The style layer uses an ioctl
  through `syscall` (TCGETS on Linux, TIOCGETA on macOS), so no `golang.org/x/term`.
