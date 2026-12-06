---
feature: 053-phase4-pre-release-fixes
kind: fix
created: 2026-12-06
branch: fix/053-phase4-pre-release-fixes
status: in progress
---

Phase 4 of the quick-wins list, the last code phase before v1.0.0: the bugs in QUICK-WINS
section 6 that phase 3's build and manual checks found, plus the new install look. No other
features. One PR, one commit per item. Items keep their section-6 numbers (#1..#24). ACs are
numbered across the phase and tagged with their item.

Agnosticism: `internal/core/` is unchanged. The settings merge (#4, #22) decides which keys
are install's in Claude Code's settings file, so it lives in `internal/clients/claudecode/`;
`internal/install` gets a neutral `MergeSettings` hook on its `Client`. The identity reasons
(#24, #11) live in the neutral `internal/identity`; only the shell function that prints them
is Claude Code's. #1 touches `internal/capture`, #6 `internal/effects`, both neutral.

## A. Install, uninstall and state

### #13 `--no-service` over a service install removes the service

**Problem.** `gateway install --no-service` over a service install leaves the unit active,
enabled and on disk, but drops it from install-state.json. Uninstall can then no longer
remove it.

**Goal.** Install stops, disables and removes the unit (or plist), lists that in the Plan, and
writes install-state.json without it. Nothing is orphaned. A user's own service file that
install replaced is put back, as uninstall does.

- **AC1 (#13)** — When install runs with `--no-service` and install-state.json lists a
  service, the Plan shall show the stop command and a `remove` row for the service file, and
  install shall run the stop command, remove the file and write install-state.json without a
  service.
- **AC2 (#13)** — When that service replaced a user's own file (a `.bak` is recorded),
  install shall put the original back and restore its prior state, as uninstall does.
- **E1** — The command runs inside a session routed through this gateway → install asks
  before stopping it, as uninstall does; "no" stops with nothing changed (AC1).
- **E2** — The unit is already gone by hand → no stop command, no remove row; the state still
  drops it (AC1).

### #14 `--dry-run` prints the hand-start command

- **AC3 (#14)** — When a real run would print the hand-start command (`--no-service`, or no
  service manager), `--dry-run` shall print the same command.

### #15 Install restarts the service only when something it reads changed

**Problem.** A reinstall that changes nothing still runs daemon-reload, enable and restart, and
the restart cuts in-flight sessions.

**Goal.** What install runs follows what changed. The service reads the binary, the unit (or
plist) and the config; the settings file and the shell block are Claude Code's.

| What changed | systemd | launchd |
|---|---|---|
| the unit or plist | daemon-reload, enable, restart (start if not active) | bootout, enable, bootstrap, kickstart |
| the binary or the config | restart (start if not active) | `kickstart -k` (`kickstart` if not running) |
| nothing it reads, running | nothing | nothing |
| nothing it reads, not running | start | kickstart |
| not enabled at login | enable, added to the row above | enable, added to the row above |

A binary with the same bytes as the installed one counts as unchanged and is not copied.

- **AC4 (#15)** — When nothing the service reads changed and it is active and enabled, install
  shall run no service command, and the Plan shall say the service keeps running.
- **AC5 (#15)** — When nothing it reads changed and it is not active, install shall only
  start it.
- **AC6 (#15)** — When the binary or the config changed, install shall restart the service
  without a daemon-reload; when the unit changed, it shall daemon-reload first.
- **E3** — The binary is copied from install.sh's download with identical bytes → `keep`, no
  restart (AC4).
- **E4** — Only the settings file changed → no restart; Claude Code reads it at its next start
  (AC4).
- **E5** — Only the config's modes were tightened (content unchanged) → no restart (AC4).

### #4, #22 Install keeps the user's keys in claude-settings.json

**Problem.** Install rewrites `claude-settings.json` from the config on every run, so keys the
user added, such as `sandbox.network.allowAllUnixSockets`, which `docs/clients/claude-code.md`
tells Ubuntu 24.04 users to add, and `env.FOO`, are dropped without a word.

**Goal.** Install owns only the keys it writes: its env keys (`ANTHROPIC_BASE_URL` and the proxy
variables), its hooks (entries whose URL is the gateway's hooks route), and the sandbox keys it
writes when the sandbox is on. It rewrites those and keeps every other key, at any depth. An
owned key the config no longer gives (a proxy variable after network effects went off) is
removed. If the user changed an owned key, install's value wins and the Plan shows the diff.
Doctor is unchanged: it still ignores user keys. → ADR 0026.

- **AC7 (#4, #22)** — When claude-settings.json holds keys install does not own, at any depth,
  install shall keep them with their values.
- **AC8 (#4, #22)** — When the user changed a key install owns, install shall write its own
  value, and the Plan shall show the settings file as `update` with a diff of the change.
- **AC9 (#4, #22)** — When a hook the user added sits beside install's hooks for the same
  event, install shall keep the user's hook and replace only its own.
- **AC10 (#4, #22)** — `docs/install.md` shall say install owns only its keys and keeps the
  rest, instead of "rewritten on every install".
- **E6** — The file is not valid JSON → nothing can be merged: install writes its own
  document, keeps the old file as `.bak`, and says so in the Plan (AC7).
- **E7** — The sandbox goes off → install removes only the sandbox keys it owns;
  `sandbox.network.allowAllUnixSockets` stays (AC7).
- **AC10a (#4, #22)** — When install first rewrites an existing settings file whose keys were
  in another order, Notes shall say once that the file's keys were put in a stable order and
  nothing of yours was removed. A later install that finds the file already in that order
  says nothing.
- **E8** — A hook of install's that points at an old address (the API moved) → it is install's
  (same route), so it is replaced, not kept beside the new one (AC9).

### #10, #21 The state folder `~/.local/state/llm-gateway`

- **AC11 (#10)** — When uninstall runs, it shall remove the gateway-token file and list it under
  Will remove, and list `uncaptured-runs` (and the startup-error record, when present) under
  Will keep.
- **AC12 (#21)** — When `uninstall --purge` runs, it shall remove the whole state folder after
  the same checks purge applies to the data folder (`safeToDelete`: under HOME or
  `XDG_STATE_HOME`, named `llm-gateway`, not a link, only files the gateway makes), name it on
  the purge line, and list nothing from it under Will keep.
- **E9** — The state folder holds a file the gateway did not make → purge keeps the folder,
  says why under Will keep, and still removes the token file (AC12).
- **E10** — `XDG_STATE_HOME` was set at install → the folder recorded in install-state.json
  (the token's folder) is the one used, not today's environment (AC11, AC12).

### #20 Will keep lists only installed dependencies

- **AC13 (#20)** — Uninstall's Will keep shall name only the dependencies found on PATH, and
  never curl; with none found it shall print no dependency line.

### #9 Preflight no longer requires curl

- **AC14 (#9)** — Preflight and doctor shall not check curl. install.sh still checks for curl
  or wget itself.

### #7, #8 Port holders confirmed by PID

**Problem.** Without lsof or ss, any busy port counts as the running gateway's when the gateway
answers its health route, so a port held by another program passes and the restart then fails
to bind. lsof and ss look ports up by port only, ignoring the host.

**Goal.** A port is the gateway's only when its holder's PID is the service's main PID
(systemd `MainPID`, launchd `pid`). lsof and ss filter by host and port. On Linux without
lsof or ss, `/proc/net/tcp{,6}` and `/proc/<MainPID>/fd` give the same answer with no tool. On
macOS lsof is called as `/usr/sbin/lsof`, so a PATH without `/usr/sbin` still works. When no
tool and no `/proc` can name the holder, install runs the gateway identity check (the one the
claude function runs, with the token file) against that port. A correct answer means it is
the running gateway. Otherwise the holder is unknown, never assumed to be the gateway.

- **AC15 (#7)** — When a busy port's holder PID equals the service's main PID, preflight shall
  count it as the running gateway's; any other PID is another program's.
- **AC16 (#7)** — When no tool and no `/proc` can name the holder, preflight shall run the
  identity check against that port; when it passes, the port is the running gateway's. When it
  fails, the Ports row shall say the holder is unknown and stop the install, saying to stop the
  program holding the port or install lsof. A health-route answer alone never credits a port.
- **AC16a (#7)** — On macOS, preflight shall run lsof as `/usr/sbin/lsof`.
- **AC17 (#8)** — When lsof or ss names a holder, it shall be the one on the probed host and
  port, not another address's.
- **E11** — A gateway started by hand (no service, so no main PID) holds the ports → the holder
  is named but not credited; the row says to stop it or move the listener (AC15).

## B. The claude function and doctor

### #24 The fallback line says why

**Problem.** Every fallback prints "llm-gateway is not running", even when a running gateway
refuses the token.

**Goal.** One line on stderr naming the cause, ending in "run gateway doctor". The uncaptured
record is still written. `gateway probe` prints the reason; the function relays it.

The four causes, and the line for each:

```text
llm-gateway: gateway not answering, starting plain Claude Code; run gateway doctor
llm-gateway: token file refused (readable by group or others), starting plain Claude Code; run gateway doctor
llm-gateway: identity check failed (wrong answer), starting plain Claude Code; run gateway doctor
llm-gateway: gateway binary missing, starting plain Claude Code; run gateway doctor
```

The token-file reasons: `missing`, `not a regular file`, `not owned by you`,
`readable by group or others`, `wrong size`, `its folder is not owned by you`,
`its folder is writable by group or others`. The identity reasons: `wrong answer`,
`the gateway has no token` (it could not write one), `status <code>` (another program, or a
gateway before #29), `unreadable answer`.

The new function (Linux golden; `$why` is local, so nothing leaks into the shell):

```sh
claude() {
  local why
  if [ ! -x "$HOME/.local/bin/gateway" ]; then
    why="gateway binary missing"
  elif why=$("$HOME/.local/bin/gateway" probe -url 'http://127.0.0.1:7197' -token-file '/home/u/.local/state/llm-gateway/gateway-token' 2>&1 >/dev/null); then
    command claude --settings "$HOME/.config/llm-gateway/claude-settings.json" "$@"
    return
  fi
  echo "llm-gateway: ${why:-identity check failed}, starting plain Claude Code; run gateway doctor" >&2
  ( umask 077; mkdir -p '/home/u/.local/state/llm-gateway' && date +%s >>'/home/u/.local/state/llm-gateway/uncaptured-runs' ) 2>/dev/null || :
  command claude "$@"
}
```

- **AC18 (#24)** — When the function falls back, it shall print one line on stderr that names
  the cause as above and ends with "run gateway doctor", append to the uncaptured record, and
  start plain Claude Code with the same arguments.
- **AC19 (#24)** — When the probe succeeds, the function shall print nothing and return
  Claude Code's exit status.
- **E12** — The probe prints nothing and fails (killed, crashed) → "identity check failed"
  (AC18).
- **E13** — A reason never holds the token, the nonce, the answer or a path (AC18).

### #11 Doctor runs the same identity check

- **AC20 (#11)** — When install-state.json records a token file, doctor shall run the identity
  check the function runs and show an `identity` row: ✓ when it passes, ! with the same
  reason as the fallback line when it fails, and the fix.
- **E14** — An install from before #29 (no token path in the state) → the row is – with "run
  gateway install" (AC20).

## C. Output text

- **AC21 (#16)** — When the installed version equals the new one, the Installed box shall show
  `Version  1c94891 (unchanged)`; an upgrade shows `Version  1.2.4 (was 1.2.3)`; a fresh install
  shows the version alone. "Upgrade X → X" is gone.
- **AC22 (#17)** — When the running gateway holds the ports, the Ports row shall say they are
  held by the running gateway (with its PID) and will be reused; a row never calls the same
  port free and held.
- **AC23 (#18)** — When install adds `capture.dir` to an existing config, the `.bak` shall be
  said once, in the Plan row, before install runs.
- **AC24 (#19)** — Uninstall's Will remove labels shall share one column width, so every path
  starts in the same column.
- **AC25 (#23)** — The fresh-install golden shall be produced with the real Claude Code shell
  function, settings and network note, and the real systemd commands and notes (over a fake
  runner). The `docs/install.md` sample shall be that golden.
- **AC26 (#23)** — `TestInstallDocSampleMatchesGolden` shall render the fresh install itself
  and compare the whole sample with it, not only with the golden file, so a stale golden
  fails.

## D. Release signing

### #5 `make dist-sign`

- **AC27 (#5)** — When `make dist-sign` runs after `make dist`, it shall sign
  `dist/SHA256SUMS` with `ssh-keygen -Y sign -n llm-gateway-release` using `SIGNING_KEY`
  (default `~/.ssh/llm-gateway-release`), write `dist/SHA256SUMS.sig`, then verify it the way
  install.sh does (principal `release@llm-gateway`, the key embedded in install.sh) and fail if
  it does not verify.
- **AC28 (#5)** — Its test shall make a throwaway key in a temp dir and a copy of install.sh
  carrying that key, and never read `~/.ssh`. `docs/release-checklist.md` step 2 shall use
  `make dist-sign`.
- **E15** — `SIGNING_KEY` is not the release key → the verify step fails and the target exits
  non-zero, so a wrongly signed release is never published (AC27).

## E. Small leftovers

- **AC29 (#6)** — When a checkpoint marks a folder too big to watch, the session's view
  shall be updated at once, so the Files tab shows the mark without waiting for the next hook.
- **AC30 (#1)** — When `capture.Config.DecodeLimit` is 0, the sink shall use the default
  limit (`capture.max_body_bytes`' default), never decode bodies to nothing.

## F. The new install look

### Rules

- **Style.** Colour, spinners and boxes only when stdout is a terminal and `NO_COLOR` is unset.
  Otherwise the output is plain text with the same words. The marks ✓ – ✗ ! are characters, so
  they stay in plain output. On a terminal: headings bold; ✓ green; – yellow; ✗ and ! red;
  explanations (the continuation lines under a row, Notes, Off) dim.
- **Copy lines.** Commands, shell-block lines and diff lines are never inside a box border and
  never wrapped. Only the banner and the Installed summary are boxed, and neither holds one.
- **Phase 3's rules stay.** Each fact once; 80 columns outside copy-paste lines.
- **Prompts.** `Proceed?` and the dependency offers read stdin when it is a terminal, else
  `/dev/tty`, so they work under `curl … | sh`. With neither, and no `--yes`, `--check` or
  `--dry-run`, install stops before preflight with a clear message instead of answering for
  the user.

- **AC31 (F)** — When stdout is not a terminal, or `NO_COLOR` is set, install.sh and gateway
  install shall print no escape code and no box drawing, and the words shall match the
  terminal output's.
- **AC32 (F)** — When stdin is not a terminal, the prompts shall read `/dev/tty`. When there is
  no `/dev/tty` and none of `--yes`, `--check`, `--dry-run` is given, gateway install shall
  stop before preflight, exit 1, and say to run again with `--yes`, or `--check` / `--dry-run`
  to look first.
- **AC33 (F)** — install.sh shall print a banner, then four numbered steps (tools, release
  signature, download, checksum), each ending in ✓ or ✗; a ✗ prints its reason and stops
  with nothing installed.
- **AC34 (F)** — gateway install shall print a banner (unless install.sh started it and
  already printed one), bold section headings and a boxed Installed summary: the version, the
  UI address, and "Open a new terminal, then run claude." when the shell file changed.
- **AC35 (F)** — The plain output of a fresh install, an upgrade, a no-change reinstall and
  install.sh's steps shall match golden files.
- **AC36 (F)** — A test shall pipe install.sh into `sh` with stdin not a terminal and check that
  the prompt is read from `/dev/tty` (a copy of the script whose tty path line points at a
  test file, as the key line is replaced today).
- **AC37 (F)** — `LLM_GATEWAY_BASE_URL` (already in install.sh) shall be documented in
  `docs/install.md`, Testing, and a test shall show it never skips the signature check against
  the embedded key.

### Rendered output (plain form)

The goldens are the exact bytes; these show the look for approval. Paths and versions are the
test machine's. Where colour, spinners and boxes go on a terminal is noted after each.

#### 1. install.sh, the four steps

Nothing from `SHA256SUMS` is trusted before its signature passes (ADR 0023 unchanged): step 2
downloads `SHA256SUMS` and `SHA256SUMS.sig` and verifies them; step 3 downloads the archive the
verified file names.

```text
llm-gateway installer · latest release

✓ [1/4] Checking tools (curl, tar, sha256sum, ssh-keygen)
✓ [2/4] Verifying release signature (llm-gateway-release)
✓ [3/4] Downloading 1.2.3 (linux/amd64, 9.8 MB)
✓ [4/4] Verifying checksum (sha256)

```

Then gateway install's output, without its own banner. A version argument shows in the
banner (`llm-gateway installer · 0.3.0`). With `LLM_GATEWAY_BASE_URL` set, a line under the
banner names it: `Release URL: http://127.0.0.1:8765 (LLM_GATEWAY_BASE_URL)`.

A failed step:

```text
✓ [1/4] Checking tools (curl, tar, sha256sum, ssh-keygen)
✗ [2/4] Verifying release signature
install.sh: the signature on SHA256SUMS does not verify against the release key; nothing was downloaded or installed
```

A missing tool fails step 1 with one line per tool:

```text
✗ [1/4] Checking tools
    tar: not found. Install the tar package with your package manager (for example: sudo apt-get install tar), then run this again
install.sh: a requirement above is missing; nothing was downloaded. Requirements: https://github.com/brutally-Honest/llm-gateway/blob/main/docs/install.md#requirements
```

Terminal: the banner is in a thin box (`┌─┐ │ └─┘`). While a step runs its line shows a
spinner (`⠋⠙⠹…`) in place of the mark, and step 3 reads `Downloading 1.2.3 (linux/amd64)` until
the size is known. The line is then rewritten with a green ✓ or a red ✗. The reason line goes
to stderr, uncoloured.

#### 2. gateway install, fresh

```text
llm-gateway installer · 1.2.3

Preflight
  ✓ OS and CPU        required   linux/amd64
  ✓ Claude Code       required   2.1.329 (Claude Code) /usr/bin/claude
  ✓ Service manager   required   systemd user session
  ✓ Ports             required   7195, 7197, 7198, 7199 free on 127.0.0.1
  ✓ Shell             optional   zsh ~/.zshrc
  ✓ git               optional   2.43.0
  ✓ bwrap             optional   /usr/bin/bwrap
  ✓ socat             optional   /usr/bin/socat
  ✓ AppArmor (bwrap)  optional   no restriction
  ✓ docker            optional   /usr/bin/docker

Environment
    Install location  ~/.local/bin
    Config            ~/.config/llm-gateway
    Data              ~/.local/share/llm-gateway
    Free disk         100.0 GiB
    Package manager   apt

Plan
  ✓ binary            copy       ~/.local/bin/gateway
                                 from this gateway binary
  ✓ config            write      ~/.config/llm-gateway/config.yaml
  ✓ settings          write      ~/.config/llm-gateway/claude-settings.json
  ✓ service           write      ~/.config/systemd/user/llm-gateway.service
  ✓ shell             write      ~/.zshrc: adds the claude function (15 lines)
                                 see the lines: gateway install --dry-run
  ✓ state             write      ~/.config/llm-gateway/install-state.json
  ✓ service           run        systemctl --user daemon-reload
  ✓ service           run        systemctl --user enable llm-gateway.service
  ✓ service           run        systemctl --user start llm-gateway.service

✓ Gateway answers on 127.0.0.1:7197

Changes
  ✓ binary            copied     ~/.local/bin/gateway
  ✓ config            new        ~/.config/llm-gateway/config.yaml
  ✓ settings          new        ~/.config/llm-gateway/claude-settings.json
  ✓ service           new        ~/.config/systemd/user/llm-gateway.service
                                 systemd, starts at login
                                 log: journalctl --user -u llm-gateway.service -f
  ✓ shell             new        ~/.zshrc
  ✓ state             new        ~/.config/llm-gateway/install-state.json

Notes
  – Node programs' network calls are seen on Node 22.21+ or 24+ (fetch;
    http/https from 22.21 or 24.5), through NODE_USE_ENV_PROXY=1 in the
    settings. Older Node ignores it: with the sandbox off its calls are not
    seen, with it on they fail (ENOTFOUND).

Installed
    Version           1.2.3
    UI                http://127.0.0.1:7199
    Open a new terminal, then run claude.
```

The table that phase 3 called "Installed" is now "Changes", so the boxed summary can take the
name. The "Summary" section and the "Done: … is installed." line are gone: their facts are in
the box. The curl row is gone (#9). Without `--yes`, `Proceed? [Y/n]` comes after the Plan.

The shell row no longer shows the block in a normal install: a new block reads `adds the claude
function (N lines)`, a changed one `updates the claude function`, each with the one line `see
the lines: gateway install --dry-run`. `--dry-run` keeps the full diff exactly as before. When
install can't write the block (an unknown shell, a dangling or read-only link, `--no-shell`),
the full block is still printed under Do by hand, outside any box.

- **AC38 (F)** — In a normal install the Plan's shell row shall show `adds the claude function
  (N lines)` or `updates the claude function` and `see the lines: gateway install --dry-run`,
  with no diff; `--dry-run` shall print the full diff as before; a block install cannot write
  shall still be printed in full under Do by hand.
- **AC39 (F)** — Install shall print "✓ Gateway answers on <API address>" once the gateway
  answers (a spinner line on a terminal), in place of "Waiting for … ok".

Terminal: the banner is boxed. Headings are bold. ✓ is green, – yellow, ! red. Continuation
lines under a row (`from this gateway binary`, `systemd, starts at login`, `see the lines: …`)
and the Notes text are dim; the `log:` command is not dim, so it stays readable to copy. The
gateway line shows a spinner until the gateway answers. The Installed section is a box:

```text
┌─ Installed ──────────────────────────────────┐
│ Version   1.2.3                              │
│ UI        http://127.0.0.1:7199              │
│ Open a new terminal, then run claude.        │
└──────────────────────────────────────────────┘
```

#### 3. gateway install, upgrade (new binary, nothing else changed)

```text
llm-gateway installer · 1.2.4

Preflight
  ✓ OS and CPU        required   linux/amd64
  ✓ Claude Code       required   2.1.329 (Claude Code) /usr/bin/claude
  ✓ Service manager   required   systemd user session
  ✓ Ports             required   7195, 7197, 7198, 7199 on 127.0.0.1: held by
                                 the running gateway (pid 4242), reused
  ✓ Shell             optional   zsh ~/.zshrc
  ✓ git               optional   2.43.0
  ✓ bwrap             optional   /usr/bin/bwrap
  ✓ socat             optional   /usr/bin/socat
  ✓ AppArmor (bwrap)  optional   no restriction
  ✓ docker            optional   /usr/bin/docker

Environment
    Install location  ~/.local/bin
    Config            ~/.config/llm-gateway
    Data              ~/.local/share/llm-gateway
    Free disk         100.0 GiB
    Package manager   apt

Plan
  ✓ binary            copy       ~/.local/bin/gateway
                                 from this gateway binary
  – config            keep       ~/.config/llm-gateway/config.yaml
  – settings          keep       ~/.config/llm-gateway/claude-settings.json
  – service           keep       ~/.config/systemd/user/llm-gateway.service
  – shell             keep       ~/.zshrc
  ✓ state             update     ~/.config/llm-gateway/install-state.json
  ✓ service           run        systemctl --user restart llm-gateway.service

✓ Gateway answers on 127.0.0.1:7197

Changes
  ✓ binary            copied     ~/.local/bin/gateway
  – config            unchanged  ~/.config/llm-gateway/config.yaml
  – settings          unchanged  ~/.config/llm-gateway/claude-settings.json
  – service           unchanged  ~/.config/systemd/user/llm-gateway.service
                                 systemd, starts at login
                                 log: journalctl --user -u llm-gateway.service -f
  – shell             unchanged  ~/.zshrc
  ✓ state             updated    ~/.config/llm-gateway/install-state.json

Notes
  – Node programs' network calls are seen on Node 22.21+ or 24+ (fetch;
    http/https from 22.21 or 24.5), through NODE_USE_ENV_PROXY=1 in the
    settings. Older Node ignores it: with the sandbox off its calls are not
    seen, with it on they fail (ENOTFOUND).

Installed
    Version           1.2.4 (was 1.2.3)
    UI                http://127.0.0.1:7199
```

No "Open a new terminal": the shell file did not change. Terminal: as in 2; the box has two
rows.

#### 4. gateway install, no-change reinstall (same binary, service running)

```text
llm-gateway installer · 1c94891

Preflight
  ✓ OS and CPU        required   linux/amd64
  ✓ Claude Code       required   2.1.329 (Claude Code) /usr/bin/claude
  ✓ Service manager   required   systemd user session
  ✓ Ports             required   7195, 7197, 7198, 7199 on 127.0.0.1: held by
                                 the running gateway (pid 4242), reused
  ✓ Shell             optional   zsh ~/.zshrc
  ✓ git               optional   2.43.0
  ✓ bwrap             optional   /usr/bin/bwrap
  ✓ socat             optional   /usr/bin/socat
  ✓ AppArmor (bwrap)  optional   no restriction
  ✓ docker            optional   /usr/bin/docker

Environment
    Install location  ~/.local/bin
    Config            ~/.config/llm-gateway
    Data              ~/.local/share/llm-gateway
    Free disk         100.0 GiB
    Package manager   apt

Plan
  – binary            keep       ~/.local/bin/gateway
  – config            keep       ~/.config/llm-gateway/config.yaml
  – settings          keep       ~/.config/llm-gateway/claude-settings.json
  – service           keep       ~/.config/systemd/user/llm-gateway.service
                                 running; nothing it reads changed, so it is
                                 not restarted
  – shell             keep       ~/.zshrc
  – state             keep       ~/.config/llm-gateway/install-state.json

✓ Gateway answers on 127.0.0.1:7197

Changes
  – binary            unchanged  ~/.local/bin/gateway
  – config            unchanged  ~/.config/llm-gateway/config.yaml
  – settings          unchanged  ~/.config/llm-gateway/claude-settings.json
  – service           unchanged  ~/.config/systemd/user/llm-gateway.service
                                 systemd, starts at login
                                 log: journalctl --user -u llm-gateway.service -f
  – shell             unchanged  ~/.zshrc
  – state             unchanged  ~/.config/llm-gateway/install-state.json

Notes
  – Node programs' network calls are seen on Node 22.21+ or 24+ (fetch;
    http/https from 22.21 or 24.5), through NODE_USE_ENV_PROXY=1 in the
    settings. Older Node ignores it: with the sandbox off its calls are not
    seen, with it on they fail (ENOTFOUND).

Installed
    Version           1c94891 (unchanged)
    UI                http://127.0.0.1:7199
```

The binary row now always shows, as `keep` when the bytes are the same. Terminal: as in 2.

#### 5. Other shapes, for reference (no golden change beyond the look)

- `--no-service` over a service install (#13), Plan rows:
  ```text
    ✓ service           run        systemctl --user disable --now llm-gateway.service
    ✓ service           remove     ~/.config/systemd/user/llm-gateway.service
  ```
  then "Do by hand" with the hand-start command on its own line, outside any box (#14: the
  dry run prints it too).
- Uninstall, Will remove with one column (#19, #10):
  ```text
  Uninstall
    Will remove
      run       systemctl --user disable --now llm-gateway.service
      service   ~/.config/systemd/user/llm-gateway.service
      settings  ~/.config/llm-gateway/claude-settings.json
      shell     the marker block from ~/.zshrc
      token     ~/.local/state/llm-gateway/gateway-token
      state     ~/.config/llm-gateway/install-state.json
    Will keep
      – ~/.local/bin/gateway (the gateway binary; remove it last with `rm ~/.local/bin/gateway`)
      – ~/.config/llm-gateway/config.yaml (your config)
      – ~/.local/share/llm-gateway (captured data, 1.2 MiB)
      – ~/.local/state/llm-gateway/uncaptured-runs (the record of runs that missed the gateway)
      – dependencies found: Claude Code, git, bubblewrap, socat
  ```
- Doctor's new row (#11): `✓ identity  pass  the gateway on 127.0.0.1:7197 proved its identity`,
  or `! identity  fail  token file refused (readable by group or others)` with the fix.

## Non-goals

- No other features, and no change to capture, the UI or the proxy beyond #1 and #6.
- No new dependency. Terminal detection uses `syscall` (no `golang.org/x/term`), boxes and
  colours are plain escape codes.
- `gateway doctor` and `gateway uninstall` keep phase 3's layout. They get the colour rules,
  #11, #19, #20 and #10/#21 only, with no banner or box.
- No Windows support, no `TERM=dumb` handling beyond what `NO_COLOR` gives.
- The manual check never runs the real key: it lists the host-side signing commands for the
  human to run by hand.

## Decisions taken at approval (2026-12-06)

1. install.sh keeps ADR 0023: step 2 verifies the release signature before anything in
   `SHA256SUMS` is read; step 3 downloads the archive the verified file names. No ADR 0028.
2. One banner per run: install.sh sets `LLM_GATEWAY_FROM_INSTALL_SH=1`, and gateway install
   then skips its own.
3. No terminal and no `--yes` (nor `--check` or `--dry-run`): stop before preflight; the
   message names `--yes`.
4. Port holders: no tool and no `/proc` → the identity check against that port decides
   (AC16); macOS lsof is `/usr/sbin/lsof` (AC16a).
5. Sorted keys in claude-settings.json, with one Notes line the first time (AC10a).
6. plan.md is kept for this phase (research D1).
7. "✓ Gateway answers on …" replaces the Waiting line (AC39).
8. The shell row shows no diff outside `--dry-run` (AC38).
