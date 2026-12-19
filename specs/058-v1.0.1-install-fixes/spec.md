---
feature: 058-v1.0.1-install-fixes
kind: fix
created: 2026-12-19
branch: fix/058-v1.0.1
status: draft
---

## Problem
Release-checklist step 8 (install the published release the way a user would) found three
install bugs after v1.0.0 was published. The v1.0.0 tag stays where it is; the fixes ship
as v1.0.1.

1. **install.sh fails on every Mac in a terminal (blocker).** `curl -fsSL …/install.sh | sh`
   stops with `sh: line 126: bar<byte>: unbound variable`. Line 126 is `bar="$bar─"`.
   macOS `/bin/sh` is bash 3.2; in a UTF-8 locale it reads the first byte of `─` as part of
   the variable name, and `set -eu` stops on the unknown name. The line runs only in fancy
   mode (stdout is a terminal, `NO_COLOR` unset). Every test pipes stdout and the Linux
   container has a C locale, so no test reached it.
2. **On Linux, `gateway` is not on PATH after install.** Ubuntu 24.04, zsh, after the real
   v1.0.0 curl install and `exec zsh`: `zsh: command not found: gateway`. Only `~/.profile`
   adds `~/.local/bin`, and zsh never reads it. Bash users are hit too on a first install:
   Ubuntu's `~/.profile` adds `~/.local/bin` only if it existed at login, and the installer
   creates it. Cause: `shellBlock` writes the PATH line only on darwin.
3. **A reinstall drops the PATH line (latent, macOS today).** `shellBlock` writes the PATH
   line only when `~/.local/bin` is not on the current PATH. The shell a user reinstalls
   from has it on PATH because the block put it there, so the rewritten block has no PATH
   line and the next terminal loses `gateway`. This hits the 1.0.0 → 1.0.1 upgrade.

Also: doctor's fix for "gateway on PATH" says "or run install.sh", which does not help on
Linux today.

This change touches no provider, client or protocol axis; `internal/core/` is unchanged.

## Goal
`curl … | sh` works in a real terminal on macOS, and after any install or reinstall, on
any OS and shell, a new terminal finds `gateway`.

## Non-goals
- Moving or re-signing the v1.0.0 tag or its release.
- Editing `~/.profile`, `~/.bash_profile` or any file outside the marker block.
- New install.sh flags or test-only knobs.

## Acceptance criteria
- **AC1** — install.sh shall have no `$name` expansion directly followed by a byte ≥ 0x80;
  every such expansion is braced (`${bar}─`).
- **AC2** — A lint test, run on every OS, shall fail on any `$name`
  (`[A-Za-z_][A-Za-z0-9_]*`) in install.sh directly followed by a byte ≥ 0x80, naming the
  line. Run against v1.0.0's install.sh, it fails on line 126.
- **AC3** — When install.sh runs through `/bin/sh` under a pseudo-terminal with
  `LANG`/`LC_ALL=en_US.UTF-8` against a local test release, `--check` and a full install
  (answering the Proceed prompt, with the fake gateway) shall exit 0, print the boxed
  banner and the step lines, and never print "unbound variable". The test runs on the
  macos-latest CI job (bash 3.2 `/bin/sh`) and skips with a clear message only when
  `script` is missing.
- **AC4** — The marker block shall always carry the guarded PATH line
  `case ":$PATH:" in *":$HOME/.local/bin:"*) ;; *) export PATH="$HOME/.local/bin:$PATH" ;; esac`,
  on every OS and shell rc, whatever the current PATH, before the function and inside the
  markers.
- **AC5** — When install runs again with `~/.local/bin` on PATH, the rewritten block shall
  still carry the PATH line, and a second install over a 1.0.1 block leaves the file
  unchanged (nothing restarted, ADR 0027).
- **AC6** — Uninstall shall remove the PATH line with the rest of the block.
- **AC7** — Doctor's fix for "gateway on PATH" shall say: add `~/.local/bin` to PATH, or run
  `~/.local/bin/gateway install` (it adds the line to your shell's startup file), then
  open a new terminal.
- **AC8** — docs/install.md shall say the block always carries the guarded line, on every
  OS (shell-block description, "Check: binary", troubleshooting row), and so shall
  docs/getting-started.md.
- **AC9** — CHANGELOG.md shall have a `[1.0.1]` entry with a `### Fixed` line per bug and
  its link line; the 1.0.0 entry is untouched.
- **AC10** — Release-checklist step 2b shall say the Mac smoke test also runs install.sh
  itself in a real terminal.

## Edge cases
- **E1** — Upgrading over a 1.0.0 block that has no PATH line → one `updated ~/.zshrc`
  (or the bash rc), the shell diff shows only block lines (spec 053 F4, F9). (AC4, AC5)
- **E2** — `~/.local/bin` already on PATH when the new terminal starts → the line is a
  no-op; PATH gets no duplicate. (AC4)
- **E3** — Non-ASCII in install.sh not preceded by an expansion (spinner frames, `✓`
  arguments, `┌%s┐` in printf formats) → allowed by the lint. (AC2)
- **E4** — `script` missing on the test machine → the fancy test skips and says why. (AC3)
- **E5** — A `${name}` expansion followed by a non-ASCII byte → allowed; braces end the
  name. (AC2)
