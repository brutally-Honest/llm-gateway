# PR: phase 4, pre-release fixes (spec 053)

Spec: [`specs/053-phase4-pre-release-fixes/spec.md`](spec.md). Branch
`fix/053-phase4-pre-release-fixes`, one commit per item (#13 and #14 share one, as plan.md
lists them); each commit's git note has the same evidence. Decisions are D1-D31 in
`research.md`; ADRs 0026 (install owns only its settings keys) and 0027 (service actions
follow what changed). ADR 0023 is unchanged (approval point 1).

## Acceptance criteria and evidence

Every test named here fails before its fix unless marked otherwise. Sonnet's changes had an
Opus review before each commit. `make verify` passes after each item. govulncheck v1.10.0,
the version CI pins, reports no vulnerabilities.

### #13, #14: `--no-service`
- **AC1:** TestNoServiceRemovesTheInstalledService.
- **AC2:** TestNoServiceRestoresTheUsersOwnUnit.
- **AC3:** TestDryRunPrintsHandStart.
- **E1, E2:** TestNoServiceAsksWhenRouted, TestNoServiceUnitAlreadyGone (passed before: the
  old code never touched the unit), TestNoServiceDryRunListsRemoval.

### #15: service actions follow what changed
- **AC4:** TestReinstallNothingChangedRunsNoServiceCommand.
- **AC5:** TestReinstallNotActiveOnlyStarts, TestReinstallNotEnabledOnlyEnables.
- **AC6:** TestReinstallChangedBinaryRestartsWithoutReload, TestReinstallChangedConfigRestarts,
  TestReinstallChangedUnitReloadsBeforeRestart; tables TestSystemdStartCommandsFollowWhatChanged,
  TestLaunchdStartCommandsFollowWhatChanged (new signature, cannot run on the old code).
- **E3, E4, E5:** TestReinstallIdenticalBinaryFromAnotherPathIsKept,
  TestReinstallSettingsOnlyDoesNotRestart, TestReinstallConfigModeOnlyDoesNotRestart.

### #4, #22: settings keys
- **AC7-AC9, AC10a, E6-E8:** merge_test.go (claudecode and install), merge_secret_test.go,
  TestReinstallKeepsUserSettingsKeys, TestStableOrderNoteOnce,
  TestInvalidSettingsReplacedWithBackupAndNote.
- **AC10:** `docs/install.md`, "Claude Code settings" (install owns only the keys it writes).

### #10, #21: the state folder
- **AC11:** TestUninstallRemovesTokenKeepsRecords, TestUninstallUsesStateFolderRecordedAtInstall.
- **AC12, E9, E10:** TestUninstallPurgeDeletesStateFolder,
  TestUninstallPurgeKeepsStateFolderWithForeignFile, TestUninstallStateSymlinkNotFollowed.

### #20, #9
- **AC13:** TestUninstallKeepListNamesOnlyFoundDeps, TestUninstallKeepListNoDepsFound,
  TestUninstallKeepListPerOS.
- **AC14:** TestNoCurlRequirement.

### #7, #8: port holders
- **AC15:** TestPortsCreditedByPIDMatchOnly, TestPortsHandStartedGatewayIsNamedNotCredited.
- **AC16:** TestPortsUnknownHolderCreditedByIdentity, TestPortsUnknownHolderFailingIdentityStops,
  TestPortsHealthAnswerAloneDoesNotCreditAnotherPort.
- **AC16a, AC17, E11:** portholder_test.go (`/usr/sbin/lsof` on macOS, host filters, `/proc`).

### #24, #11: the claude function and doctor
- **AC18, AC19, E12, E13:** TestShellFuncSaysWhy (bash and zsh, with and without `set -e`),
  TestProbe_StderrIsTheReason, `internal/identity` reasons_test.go.
- **AC20, E14:** TestDoctorIdentityPasses, TestDoctorIdentityFailures, TestDoctorLinksMatchDocs.

### #16, #17, #18, #19
- **AC21:** TestSummaryVersionRow (four cases); goldens install-upgrade.txt (`(unchanged)`) and
  install-newversion.txt (`1.2.4 (was 1.2.3)`).
- **AC22:** TestPortsAllHeldByRunningGatewayWording,
  TestPortsMixedRowNeverCallsAPortFreeAndHeld, TestPortsIdentityCreditedWording.
- **AC23:** TestCaptureDirBakSaidOnce.
- **AC24:** TestUninstallWillRemoveDetailsAlign.

### #23: real goldens
- **AC25:** TestInstallOutputGoldens, rendered with the real claudecode client and systemd
  over the fake runner (the shell row reads 15 lines; the real Notes appear).
- **AC26:** TestInstallDocSampleMatchesGolden renders the install itself; a stale golden
  (a 9.9.9 probe) failed both tests, then was restored.

### #5, #6, #1
- **AC27, AC28, E15:** TestDistSignSignsAndVerifiesWithInstallShKey,
  TestDistSignRejectsKeyNotInInstallSh (throwaway keys in a temp dir, `HOME` a temp dir).
- **AC29:** TestCheckpoint_MarkingTooBigPublishesViewUpdate.
- **AC30:** TestNewSink_ZeroDecodeLimitUsesDefault (TestNewSink_ExplicitDecodeLimitKept
  guards the other case).

### F: the install look
- **AC31:** TestUnstyledOutputHasNoEscapeOrBox (install, dry run, unhealthy, doctor,
  uninstall), TestInstallshPlainOutput (pipe and `NO_COLOR=1`).
- **AC32:** TestPromptReadsTTYWhenStdinIsNot, TestNoTerminalStopsBeforePreflight,
  TestQuestionWithNoTerminalAnswersNo (passed before; a guard).
- **AC33:** TestInstallshGoldens (ok, badsig, missing tool).
- **AC34:** TestStyledInstallHasBoxAndColour, TestBannerSkippedFromInstallSh,
  TestInstalledSectionAndOrder, TestStyledWidthIgnoresEscapes,
  TestStyledDoctorAndUninstallColourOnly.
- **AC35:** goldens install-fresh, install-upgrade (no-change reinstall),
  install-newversion, install-sandbox-off, installsh-ok, installsh-badsig,
  installsh-missing-tool.
- **AC36:** TestInstallshPipeReadsTTY.
- **AC37:** TestInstallshBaseURLKeepsSignatureCheck; `docs/install.md`, "Testing".
- **AC38:** TestShellRowShowsNoDiffOutsideDryRun, TestRealShellFunctionPrintsVerbatim (now
  checks the dry run), TestNoShellPrintsTheBlockByHand.
- **AC39:** TestGatewayAnswersLine, TestStyledUnhealthyIsRed.

## Deviations from the spec

- **#7: five phase-3 tests deleted.** Their premise was crediting a port from the health
  route's answer, which #7 replaces with the pid and the identity check (D10). A new test
  covers the health answer alone.
- **#7: the identity route is on the API listener only.** A UI or proxy port whose holder no
  tool and no `/proc` can name stops the install (D4).
- **#15: tests written after the code.** The subagent wrote the code first. The main session
  ran the new reinstall tests against the previous commit: each failed, seeing
  daemon-reload, enable and restart (D18).
- **`--no-shell` prints the block under Do by hand,** as approval point 8 says. The subagent
  had kept the old behaviour, which printed nothing; the main session corrected it (D21). Its
  Off line now points to Do by hand instead of the docs.
- **The banner also prints for `--check` and `--dry-run`** (D21). Doctor and uninstall get
  colour only.
- **The shell row uses a colon:** `~/.zshrc: adds the claude function (15 lines)` (D6).
- **install.sh step 1** lists ssh-keygen only when present; a missing one is judged in step 2
  (D16).
- **`install-upgrade.txt` kept its name** though it is the no-change reinstall; the new
  `install-newversion.txt` is the upgrade.
- **`realClient()` in layout_test.go** mirrors `claudeClient()` in `cmd/gateway` (package
  main), so a change to that wiring must be repeated in the test.
- **An old managed shell block still calls curl** until install rewrites it.
- **Dated manual checks** 052 and macos-v1-retest-2 still quote the old `Upgrade` row; they
  record past runs (D20).
- **Manual-check fixes (D22-D31).** The raw build version is kept only where it is compared:
  `install-state.json` and the UI cache's build identity (F10). After install, the Off section still names the sandbox part, as the
  install's result (F3). Uninstall's `sed` line is 81 columns at its indent, so the command
  wraps whole onto its own line (F4). The shell file's diff still prints changed lines,
  so replacing a hand-written `claude` function shows its removed lines (F9, D30).

## Manual checks

Run on 2026-12-06 and 2026-12-07 in the Ubuntu 24.04 systemd container from
[`docs/manual-checks/053-container.md`](../../docs/manual-checks/053-container.md), with the
Claude Code stub. All 053 checks and rechecks pass; each file's Seen lines record the result.

1. [`053-install-look.md`](../../docs/manual-checks/053-install-look.md): 1-6 pass. Check 2's
   box count of 18 was a false positive (grep in a C locale counted ✓ – → ·); the check now
   uses `LC_ALL=C.UTF-8`. Check 1 found F1, F2 and F3.
2. [`053-claude-function.md`](../../docs/manual-checks/053-claude-function.md): 1-6 pass.
   Checks 3 and 4 found F6, and check 6 raised F7.
3. [`053-service-and-state.md`](../../docs/manual-checks/053-service-and-state.md): 1-8 pass.
   Check 4 found F8, check 7 found F4 and check 8 found F5.

The findings, each fixed in its own commit with a test (run against the old code, they fail
unless marked otherwise):

- **F1** `--yes` still asked the dependency offers. With `--yes` and no `--install-deps`, every
  offer is now skipped without reading `/dev/tty`, and one line says so:
  TestYesSkipsOffersWithoutTouchingTTY, TestOutputLinesFitEightyColumns (offers skipped).
- **F2** `0.9.9-test` in install.sh but `v0.9.9-test` in the banner and the box. The version is
  shown with no leading `v` everywhere install prints it: TestSummaryVersionRow/leading_v.
- **F3** "no sandbox" in three rows. Each row now gives only its own cause, and one line after
  the table gives the consequence: TestSandboxConsequenceSaidOnce, golden
  install-sandbox-off.txt.
- **F4** uninstall printed the shell block as a 15-line diff. It is now one row,
  `~/.zshrc: removes the claude function (15 lines)`, plus a dim `sed` line:
  TestUninstallShellRowShowsNoDiff (fails to compile against the old code, which has no
  `shellArg`), TestShellArgQuotesOnlyWhenNeeded.
- **F5** the purge question was one line of about 170 characters. It is now a wrapped
  sentence, with `Delete them?` on its own line: TestPurgeQuestionWrapsWithQuestionLast.
- **F6** doctor had no useful fix for a refused token or a wrong answer. The fix line now
  says to restart the gateway, with the platform's command, because the gateway writes a
  fresh private token: TestDoctorIdentityFailures, TestDoctorIdentityRefusedFolderKeepsInstallFix.
- **F7** settings diffs hide user keys **by design**. The diff is taken over `OwnedSettings`,
  only the keys install owns, so a user key is never diff context, whatever its name. No
  masking was added. TestSettingsSecretNextToChangedLineNotShown puts a secret on the line
  next to the changed `ANTHROPIC_BASE_URL` and checks the plan, the dry run and uninstall
  (passes before: a guard).
- **F8** a busy port ended with "a required dependency is missing … offers". Both closing
  lines now name what blocks (a busy port, a missing dependency, or both) and mention offers
  only for an offerable dependency: TestClosingLineNamesWhatBlocks.
- **F9** (follow-up to F7) the shell file's `--dry-run` diff printed the user's lines around
  the block as context, so an `export ANTHROPIC_API_KEY=…` next to it was shown. The diff now
  shows no context line outside the managed block (by position, not by key name):
  TestShellDiffShowsNoUserLines (secrets right above and below the block; new, updated and
  replacing blocks; uninstall). No golden or doc sample changed.
- **F10** (follow-up to F2) `gateway --version`, the startup log, `gateway_build_info{version}`
  and the tracing `service.version` printed `v0.9.9-test`. They now print `0.9.9-test`, as
  install does: TestVersionShownWithoutLeadingV. The UI prints no gateway version.

The check docs were fixed too: the image has bubblewrap and socat, so no sudo offer appears;
the release server runs with `docker exec -d`; the port check edits `http_proxy_addr` with
`sed`; uninstall's check makes its own uncaptured run first; and the box count uses a UTF-8
locale.

The rechecks in [`053-recheck.md`](../../docs/manual-checks/053-recheck.md) re-ran F1-F10 on
2026-12-07 in a fresh container from this branch at `baf0291`, with the release rebuilt and
signed. All ten pass.
