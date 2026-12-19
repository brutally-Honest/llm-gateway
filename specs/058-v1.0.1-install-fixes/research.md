# 058 research

## Decisions
- **D1** (2026-12-19) — The fancy-mode test drives install.sh through the system `script`
  utility (`script -q /dev/null /bin/sh -c …` on macOS, `script -qec … /dev/null` on
  Linux), not a Go pty package — no new dependency, and no test-only knob in install.sh.
  install.sh's exit status is written to a file by the inner `/bin/sh -c`, because
  `script`'s own exit status differs between util-linux and BSD.
- **D2** (2026-12-19) — The fancy install test uses `promptGateway`, `fakeGateway` plus a
  `Proceed? [Y/n]` read from stdin (skipped under `--check`). The existing fake asks
  nothing, so there was no Proceed prompt to answer; the answer `y` is fed through the pty.
- **D3** (2026-12-19) — CHANGELOG heading is the literal `## [1.0.1] - release day`, as
  1.0.0 had until 3ee838a dated it on release.
- **D4** (2026-12-19) — Release-checklist 2b runs `sh install.sh --check`: it exercises
  fancy mode in a real terminal and installs nothing, so it does not disturb the
  `./bin/gateway install` the step already did.
- **D5** (2026-12-19) — `shellBlock` keeps its now-unused `e *Env` parameter: dropping
  it touches seven call sites for no behaviour change in a patch release; a later
  refactor commit can remove it.
- **D6** (2026-12-19) — The plan line still reads "adds the claude function (16 lines)";
  the count now includes the PATH line, and rewording the plan is out of scope.
- **D7** (2026-12-19) — docs/getting-started.md joins AC8: the review found it still said
  Linux PATH is left alone, and it is the first page a user hitting bug 2 reads.
- **D8** (2026-12-19) — The upgrade case for AC5 is tested in
  `TestReinstallWithBinOnPathKeepsPathLine` (install off PATH, reinstall on PATH, file
  byte-identical, "shell unchanged", no service command), as the review asked;
  `TestSecondInstallPathBlockUnchanged` stays as the plain invariant on both OSes.
- **D9** (2026-12-19) — macOS CI (run 50436191324) failed `TestInstallShFancyInstall`: the
  harness typed `y\n` up front and closed stdin; BSD `script` put the EOF ahead of the
  answer (pty echo `^Dy`), so the fake read nothing and exited 1. install.sh is not
  involved: under the pty stdin is a terminal, so the `-t 0` branch runs and gateway reads
  it directly. Fixed in the harness: the answer is typed only after `Proceed? [Y/n]`
  shows in the output, and stdin stays open until script exits (60 s cap). Chosen over
  `--yes` because it keeps the fancy test answering a real prompt on both OSes.

## Notes
- (2026-12-19) This Linux machine's `/bin/sh` is dash and local bash 5 does not treat
  the `─` byte as part of the name (`LC_ALL=en_US.UTF-8 bash -c 'set -u; bar=x;
  bar="$bar─"'` prints `ok x─`), so the bash 3.2 failure reproduces only on macOS. On
  Linux the fancy test still runs (util-linux 2.41.3 `script` present) and checks the
  banner and step lines.
- (2026-12-19) Probe: with line 126 changed to `bar="${bar}${nosuch}─"`, both fancy tests
  fail (dash: parameter not set, non-zero status); restored afterwards.
- (2026-12-19) Lint check against v1.0.0: `git show v1.0.0:install.sh` copied over
  install.sh, the lint test reports `install.sh:126: $name is directly followed by a
  non-ASCII byte`; restored afterwards.
- (2026-12-19) Audit of install.sh: the only non-ASCII bytes after an expansion were on
  line 126. Others (spinner frames line 77, `✓ ✗ –` arguments, `┌%s┐` printf format,
  `·` in the banner text, `…` in comments) follow no `$name`.
- (2026-12-19) Bug 3 confirmed before the fix: `TestReinstallWithBinOnPathKeepsPathLine`
  failed on darwin ("PATH line lost on reinstall"; the rewritten block had no `case`
  line) and on linux (never there).
- (2026-12-19) Review (Opus subagent) of the bug 2/3 diff: the new tests fail against the
  old shell.go/doctor.go except the unchanged-reinstall invariant; ADR 0027 and spec 053
  F4/F9 still hold; no real HOME used (`newFake` temp home, in-memory env). fish never
  gets the block written (it is printed under "Do by hand", with the existing fish hint).
- (2026-12-19) The `(16 lines)` sample in docs/install.md is checked against
  `install-fresh.txt` by the doc-sample test, so that hunk went into the shell-block
  commit, not the docs commit.
- (2026-12-19) `make verify` passes on 445a6cc plus these spec files.
