# PR: phase 3, install and hardening (spec 052)

Spec: [`specs/052-phase3-install-and-hardening/spec.md`](spec.md). Branch
`fix/052-phase3-install-and-hardening`, one commit per item; each commit's git note has the
same evidence. Decisions are D1-D43 in `research.md`; ADRs 0023 (signed checksums), 0024
(gateway identity check) and 0025 (install writes `capture.dir`).

## Acceptance criteria and evidence

Every test named here fails before its fix unless marked otherwise. Each item passed an Opus
review: a security review for #29, and differential probes for the refactors. `make verify`
passes after each item and each wave. govulncheck v1.10.0, the version CI pins, reports no
vulnerabilities.

### #2, the stop limit
- **AC1:** TestInstallStopLimitFollowsShutdownTimeout,
  TestLaunchdReinstallWaitsForOldStopLimit.
- **AC2:** TestDoctorStopLimit, TestDoctorStopLimitLaunchd.

### #3, the purge folder
- **AC3:** TestPurgeTargetsServiceStoreNotShells, TestInstallAddsDirToExistingCaptureBlock,
  TestInstallParsesQuotedServiceXDG.
- **AC4:** TestPurgeRefusesCaptureDirReachingHomeThroughSymlink, TestSafeToDelete,
  TestPurgeKeepsFolderWithForeignFile, TestPurgeRechecksFolderBeforeDeleting.

### #1, capture off
- **AC5:** TestNetSettings_NoneWithCaptureOff, TestDoctorCaptureOffSkipsProxyAndUIListeners.

### #10, stale settings
- **AC6:** TestCheckSettingsAgainstCurrentConfig, TestCheckSettingsIgnoresUserKeys,
  TestClaudeClientSettingsStale, TestDoctorSettingsComparedWithCurrentConfig,
  TestDoctorSettingsNotComparedWhenConfigFails.

### #20, one source of defaults
- **AC7:** TestStarterConfigMatchesDefaults (fails with a literal port put back),
  TestPreflightFollowsDefaults.

### #6, preflight probes the configured ports
- **AC8:** TestPortsFollowMovedListener and the other `ports_config_test.go` tests,
  TestProbePortBindErrorIsNotUnknownHolder, TestListenerProbesSkipNonLoopback.

### #12, recognising our own gateway
- **AC9:** TestPortsOwnGatewayRecognisedFromRealBodyWithoutTools,
  TestPortsOwnGatewayDegradedStillRecognised, TestPortsUnknownProcessNotTakenForGateway.

### #9, a symlinked shell file
- **AC10:** TestSymlinkedRCStaysLinked, TestSymlinkedRCBackupBesideLink,
  TestDanglingRCLinkRefused, TestChainedRCLinksEditLastTarget,
  TestRelativeRCLinkStaysRelative, TestReadOnlyRCLinkRefused,
  TestUninstallKeepsLinkOfCreatedRC, TestUninstallDanglingRCLink.

### #11, a broken state file
- **AC11:** TestInstallMovesBrokenStateAside, TestBrokenStateDryRunAndCheckDoNotMove,
  TestDoctorBrokenStateFixText, TestUninstallBrokenStateRefusesAndNamesFix,
  TestInstallStateFileIs0600.

### #29, the claude function checks the gateway's identity
- **AC12:** TestCheck (another server, a fixed or garbage MAC, another gateway's token),
  TestCheckRejectsRelayToAnotherAddress.
- **AC13:** TestProbe_RealGatewayAndTokenFile, TestShellFuncProbePassRoutes (bash, zsh).
- **AC14:** TestCheckReplay.
- **AC15:** TestWriteTokenFile; TestProbe_RealGatewayAndTokenFile (a new token at each
  start; neither the token nor its hex appears in `/healthz`, `/metrics` or
  `/api/health`); TestCheckRefusesUntrustedTokenFile; TestNewTokenRefusesSharedFolder.
- **AC16:** TestCheckNoTokenFile, TestCheckSlowServer, TestShellFuncProbeFailureFallsBack
  (a failed probe and a missing binary).

### Panicking checkpoint
- **AC17:** TestRunner_PanickingCheckpointDoesNotStopSession (-race -count=20),
  TestRunner_ScanLimitPanicFreesSlot.

### #23, scan limits
- **AC18-AC21:**
  - TestCheckpoint_TooManyFilesIsMarkedAndNeverRunsAgain,
    TestCheckpoint_TimeBudgetIsMarkedAndNeverRunsAgain
  - TestCheckpoint_FirstSnapshotIsWrittenInBatches,
    TestCheckpoint_SnapshotedFolderGoingTooBigIsDroppedInOneDelete,
    TestCheckpoint_FailedBatchIsWipedByTheRetry
  - TestCheckpoint_GitFolderIgnoresScanLimits, TestLoad_EffectsScanLimits
  - TestView_NamesFoldersTooBigToWatch, TestDoctorWatchLimits, unwatched.test.js
  - TestRun_HealthzWithCaptureOff, for the regression found in review (D38)
  - The defaults come from BenchmarkCheckpointScan (research Notes).

### #27, fewer body copies
- **AC22-AC23:** BenchmarkSinkProcess (17.6 MB/op down to 8.8 MB/op on an 8.8 MB body),
  TestSink_BodiesJoinedOnce, TestExchange_JoinBodiesLetsTheTeesGo. The goldens are
  unchanged.

### #28, signed checksums
- **AC24:** TestInstallShSignatureVerified, TestInstallShEmbeddedKeyFingerprint.
- **AC25:** TestInstallShSignatureRefusals, TestInstallShSignatureWrongNamespace,
  TestInstallShOldSSHKeygen, TestInstallShSkipDoesNotWaiveBadSignature.
- **AC26:** the signing step in `docs/release-checklist.md`.
- shellcheck is clean.

### Serve failure
- **AC27:** TestRun_ServeFailureShutsDownLikeASignal, and
  TestRun_ServeFailureCutsTunnelsAtOnce, which now also asserts the shutdown record.

### #30, the refactors
- **AC28:** no existing test edited in any of the three commits, checked with
  `git diff --stat -- '*_test.go'`. Each split was checked against its parent:
  - `serve` (#30a): `-race` runs, and a run of both binaries (SIGTERM, capture off, a busy
    proxy port, a busy UI port) gave the same exits and logs;
  - `parseFile` (#30b): 75 config files gave byte-identical errors, values and line maps;
  - `Uninstall` (#30c): 27 scenarios gave byte-identical stdout, exits, commands and file
    trees.

### #33, install output
- **AC29:** TestInstallOutputGoldens (fresh, upgrade, sandbox off).
- **AC30:** TestInstallSaysEachFactOnce.
- **AC31:** TestOutputLinesFitEightyColumns (the goldens, doctor and uninstall),
  TestWrapKeepsALongPathWhole, TestRealShellFunctionPrintsVerbatim.
- **AC32:** TestNewTerminalOnlyWhenShellFileChanged (install and uninstall).
- **AC33:** TestInstallDocSampleMatchesGolden.

## Manual checks

Run 2026-12-06 in an Ubuntu 24.04 systemd container (Docker, user `gw`). 18 of 19 checks
were run: 17 pass and one is partial (`052-install-output.md` check 5, the docs sample).
`052-doctor-and-symlinks.md` check 3 is macOS only and moves to the release smoke test.
Each result is on its check's "Seen" line:
- `docs/manual-checks/052-doctor-and-symlinks.md`: the stop limit and its doctor warning
  (#2), stale settings and user keys (#10), a symlinked and a dangling `~/.zshrc` (#9).
- `docs/manual-checks/052-claude-function.md`: the `claude` function with the gateway up,
  down, impersonated, replayed, with the binary missing and started by hand (#29, #24).
- `docs/manual-checks/052-install-output.md`: the new install output on a real upgrade,
  doctor and uninstall markers, and the docs sample (#33).

New findings went to QUICK-WINS section 6, for phase 4:
- `install --no-service` over a service install leaves the unit running and on disk but
  drops it from install-state, so uninstall can't remove it.
- `install --no-service --dry-run` doesn't print the hand-start command; the real run does.
- An install with nothing to change still reloads, enables and restarts the service, which
  cuts in-flight sessions.
- Summary prints "Upgrade 1c94891 → 1c94891" on a same-version reinstall.
- The Preflight Ports row contradicts itself: "free on 127.0.0.1 (… held by the running
  gateway)".
- The config `.bak` is mentioned in Notes and again in the Plan row (AC30).
- In uninstall's "Will remove", the settings row's path is out of column.
- Uninstall's "Will keep" names dependencies that aren't installed (Docker) and still lists
  curl.
- `uninstall --purge` keeps `uncaptured-runs`; with the token file, the state folder is in
  neither list.
- Install dropped the user keys `sandbox.network.allowAllUnixSockets` and `env.FOO` from
  `claude-settings.json`, which confirms the existing settings finding.
- The `docs/install.md` sample output is out of date: a one-line `claude()`, a Plan that only
  runs `systemctl --user start`, and no Notes section. Its golden is wrong too, since
  `TestInstallDocSampleMatchesGolden` passes.
- The fallback line "llm-gateway is not running" is printed for every cause, including a
  running gateway that refuses the token.

## Deviations from the spec

- **AC31, line length (#33).** Lines the user copies (commands, shell-block lines and diff
  lines) are printed verbatim and may pass 80 columns. E19 was added during the build
  (D42). AC31 as first written said "no line"; wrapping those lines would corrupt what is
  pasted.
- **#29 goes beyond the spec in two ways.**
  - The HMAC covers the listen address as well as the nonce.
  - The probe trusts the token file only when it is private and owned by the user.

  Both came from the security review (D39, ADR 0024 updated). A group-writable state folder
  therefore makes the function fall back to plain `claude`.
- **#29: doctor does not run the identity check.** It is logged in QUICK-WINS section 6.
- **#3: purge is stricter.** It deletes only a folder holding nothing but gateway-made
  entries, and checks again right before deleting (two review rounds, D3-D4 and D-entries
  for #3).
- **#9: a link into a read-only location** is refused as an off-feature, like a dangling
  link.
- **#11: the state file is 0600 on every path**, where it used to be 0644 (D37).
- **The state folder token file.** It is not listed by uninstall's "Will keep", and
  preflight still requires curl, which the function no longer needs. Both are in section 6.
- **#23 regression.** The #29 review found that `/healthz` answered 500 with capture off.
  It was fixed inside #23's commit and the branch was rebuilt (D38).
- **Serve failure.** It now waits up to `shutdown_timeout` for in-flight calls, as a signal
  does, so a restart after a listener failure can take that long.
- **#33, doctor's JSON names.** The `name` values of two doctor checks changed: "Shell (zsh
  or bash)" is now "Shell", and "AppArmor and bwrap" is now "AppArmor (bwrap)". The `id`
  and `level` values are unchanged, and nothing in the repo reads `name` (D43).
- **#33, Do by hand before the prompt.** Every manual step is now printed once, before
  `Proceed?`, instead of after install. The reason a shell file is left alone moved there
  too, so `--dry-run` and a declined run show it (D43).
