# PR: v1.0.1 install fixes: install.sh on macOS terminals, PATH line on Linux and on reinstall (spec 058)

Spec: [`specs/058-v1.0.1-install-fixes/spec.md`](spec.md). Branch `fix/058-v1.0.1` from
main, one commit per item; each code commit's git note carries the same evidence.
Decisions are D1–D9 in `research.md`; no ADR (nothing outlives the release or is hard to
reverse). `internal/core/` is unchanged; no provider, client or protocol axis is touched.
The v1.0.0 tag stays where it is; this ships as v1.0.1.

## Commits

| Item | Commit |
|---|---|
| Spec | `docs(spec): add spec 058 for the v1.0.1 install fixes` |
| Bug 1 fix + lint | `fix(install): brace the banner expansion before a box character` |
| Bug 1 fancy test | `test(install): run install.sh in fancy mode under a pseudo-terminal` |
| CHANGELOG | `docs(changelog): add the 1.0.1 entry for the three install fixes` |
| Release checklist | `docs(docs): run install.sh in a real terminal in the mac smoke test` |
| Bugs 2 + 3 | `fix(install): always write the guarded path line in the shell block` |
| Doctor | `fix(install): point doctor's path fix at gateway install` |
| Docs | `docs(install): say the shell block puts ~/.local/bin on path on every os` |
| Spec record | `docs(spec): record 058 research and pr` |
| macOS CI fix | `fix(test): type the fancy install answer after the prompt appears` |

## Acceptance criteria and evidence

| AC | Evidence |
|---|---|
| AC1 — no `$name` before a byte ≥ 0x80 in install.sh | `install.sh:126` is `bar="${bar}─"`; audit in research.md Notes; `TestInstallShNoUnbracedExpansionBeforeNonASCII` passes |
| AC2 — lint test on every OS, names the line | `TestInstallShNoUnbracedExpansionBeforeNonASCII`, `TestUnbracedBeforeNonASCII` (E3, E5 cases). Against `git show v1.0.0:install.sh`: `install.sh:126: $name is directly followed by a non-ASCII byte; write ${name} …` |
| AC3 — fancy mode under a pty, UTF-8, `/bin/sh` | `TestInstallShFancyCheck`, `TestInstallShFancyInstall` (exit 0, boxed banner, four ✓ step lines, colour codes, no "unbound variable", Proceed answered `y` through the pty). Ran on Linux (util-linux `script` 2.41.3), not skipped. A planted unset variable on line 126 makes both fail. Runs on the macos-latest job, where `/bin/sh` is bash 3.2 |
| AC4 — block always carries the guarded line, before the function, inside the markers | `TestBlockCarriesPathLine` (linux zsh, linux bash `.bashrc`, darwin zsh, darwin bash, each on and off PATH), `TestGoldenServiceFiles` (`block-linux.sh`, `block-darwin.sh`) |
| AC5 — reinstall with `~/.local/bin` on PATH keeps the line; unchanged reinstall restarts nothing | `TestReinstallWithBinOnPathKeepsPathLine` (failed before the fix on darwin: "PATH line lost on reinstall"; now also checks byte-identical rc, "shell unchanged", no service command), `TestSecondInstallPathBlockUnchanged`, `TestInstallTwiceIdentical` |
| AC6 — uninstall removes the line | `TestUninstallRemovesPathLine` (rc back to its pre-install bytes, both OSes) |
| AC7 — doctor fix text | `TestDoctorBinaryFixNamesInstall` |
| AC8 — docs say the line is on every OS | docs/install.md (shell block, Check: binary, troubleshooting row, `(16 lines)` sample checked by the doc-sample test), docs/getting-started.md |
| AC9 — CHANGELOG 1.0.1 | `## [1.0.1] - release day` with `### Fixed` (three lines), link line above 1.0.0's; 1.0.0 entry untouched |
| AC10 — checklist 2b | new line: run `sh install.sh --check` in a real terminal |
| E1 — upgrade over a 1.0.0 block | `TestUpgradeFrom100BlockAddsPathLine` (diff shows `+` the line, no user lines or secrets; "updated ~/.zshrc"), `TestShellDiffShowsNoUserLines` |
| E2 — no duplicate PATH entry | `TestPathLineAddsOnce` (runs the line in `/bin/sh`, missing and present) |
| E4 — no `script` | `runInstallShPTY` skips with "script not found: the fancy-mode test needs it to make a pseudo-terminal" |

`make verify` passes.

## Deviations from the spec / request

- The fancy install test uses `promptGateway` (the existing fake gateway plus a `Proceed?`
  read from stdin), because the existing fake asks nothing, so there was no Proceed prompt
  to answer (D2).
- AC8 also covers docs/getting-started.md, which still said Linux PATH is left alone (D7).
- The bash 3.2 failure itself cannot reproduce on Linux (dash `/bin/sh`, bash 5); only the
  macos-latest CI job runs the fancy test against it. Locally the fancy test ran and
  passed, and a planted unset variable proved it catches a fancy-mode stop.
- The first macos-latest run (50436191324) failed `TestInstallShFancyInstall`: the
  banner and four ✓ steps printed, so the bash 3.2 fix holds, but the fake gateway exited
  1 at `Proceed? [Y/n]`. The pty echo began `^Dy`. The harness typed `y\n` up front and
  closed stdin, and BSD `script` put the end-of-file ahead of the answer, so the read got
  nothing. install.sh is not at fault: under the pty its stdin is a terminal, so the gateway
  reads it directly. Route taken: fix the harness, not `--yes`. The answer is now typed
  only after the prompt appears in the output, and stdin stays open until `script` exits.
  The fancy install test still answers a real prompt on both OSes and does not skip on
  macOS (D9).
- `shellBlock` keeps an unused `e *Env` parameter (D5).
- The release checklist line uses `sh install.sh --check` (installs nothing) (D4).
