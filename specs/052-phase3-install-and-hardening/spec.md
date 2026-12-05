---
feature: 052-phase3-install-and-hardening
kind: fix
created: 2026-12-05
branch: fix/052-phase3-install-and-hardening
status: in progress
---

Phase 3 of the quick-wins list: install, uninstall and doctor fixes, then hardening, a speed
fix, signed release checksums, three refactors and the install output layout. One PR, one
commit per item. ACs are numbered across the phase and tagged with their item.

Agnosticism: no item adds a provider or client name to `internal/core/`. #27 changes how the
capture worker joins a body (`internal/core/capture.go`'s `Body` and `internal/capture`), which
stays client- and provider-neutral. #1 and #10 change Claude Code's settings document and its
check, in `internal/clients/claudecode/` and the neutral installer. #29 adds a neutral identity
check (a token file, a route, a `gateway` subcommand). Only the shell function that calls it is
Claude Code's.

## #2 Stop limit follows `shutdown_timeout` (I1)

### Problem
The service unit gives the gateway a fixed 30 s to stop (`TimeoutStopSec`, launchd
`ExitTimeOut`). A stop can take the grace (`shutdown_timeout`), a 2 s tunnel cut, and then the
capture drain on a fresh budget equal to `shutdown_timeout` (spec 019 D3, D5). With
`shutdown_timeout: 20s` that is about 42 s. The service manager sends SIGKILL at 30 s, during the
drain, and queued captures are lost.

### Goal
Install writes `max(30, 2 × shutdown_timeout + 15)` seconds, rounded up, into the unit or plist.
Doctor warns when the installed value is below what the current config needs.

### Non-goals
- No change to how the gateway shuts down.

### Acceptance criteria
- **AC1 (#2)** — When `shutdown_timeout` is 20 s, install shall write a stop limit of at least
  55 s into the systemd unit and the launchd plist.
- **AC2 (#2)** — When the config needs a longer stop limit than the installed unit or plist
  allows, doctor shall warn and name the fix (`gateway install`).

### Edge cases
- **E1** — `shutdown_timeout` is the default 10 s → the limit stays 35 s (AC1).
- **E2** — The unit has no readable stop limit (edited by hand) → doctor warns and names the
  fix, as for a low value (AC2).

## #3 Purge deletes the right folder (I2)

### Problem
Install and purge resolve the data folder from the CLI's environment, so `XDG_DATA_HOME` from
`~/.zshrc` counts. The systemd or launchd service doesn't read `~/.zshrc`, so it stores in
another folder (usually `~/.local/share/llm-gateway`). `uninstall --purge` then deletes the
shell's folder, says "Deleted", and leaves the real captures.

### Goal
At install, when `capture.dir` is not set, install writes the folder the service will use into
`config.yaml`. That folder comes from the service manager's environment, never from the shell's
`XDG_DATA_HOME`. Purge reads `capture.dir` from the config, the value the service reads, and names
that folder before it deletes anything.

### Non-goals
- No move of existing captures between folders.
- No change to a `capture.dir` the user already set.

### Acceptance criteria
- **AC3 (#3)** — When the shell's and the service's `XDG_DATA_HOME` differ, purge shall target the
  service's store and name it in the confirmation.
- **AC4 (#3)** — When `capture.dir` is not set, install shall write the service's folder into
  `config.yaml`, keeping the file's other lines and its 0600 mode. When `capture.dir` is
  already set, install shall leave it alone.

### Edge cases
- **E3** — A store exists at the service's path → that path is written, even if another store
  sits at the shell's path; install names the other store and leaves it alone (AC4).
- **E4** — The config has a `capture:` block without `dir` → `dir` is added inside that block
  (AC4).
- **E5** — The config is in a form install can't edit safely (flow style, anchors) → install
  doesn't touch it, says so, and gives the line to add by hand; purge falls back to the
  service's folder (AC3).
- **E6** — `--no-service`, or no service manager → the path is resolved from `HOME` alone, the
  same rule as the service (AC4).

## #1 Capture off also turns off the proxy settings (I3)

### Problem
With `capture.enabled: false` the gateway starts neither the network proxies nor the UI, but
Claude Code's settings still carry `HTTPS_PROXY` and related variables pointing at a proxy that
isn't running. Doctor then fails three listeners and exits 1.

### Goal
Capture off means effects off and UI off, both in the settings install writes and in doctor's
listener list.

### Acceptance criteria
- **AC5 (#1)** — When capture is off, the settings file shall carry no proxy variables, and
  doctor shall not check the proxy or UI listeners.

### Edge cases
- **E7** — Capture off, effects on in the config → treated as effects off (AC5).

## #10 Doctor catches stale proxy settings (I15)

### Problem
Doctor passes `claude-settings.json` even when its `HTTPS_PROXY` points at a port nothing
serves, after `effects.network.enabled: false` or a moved `http_proxy_addr` without a reinstall.

### Goal
Doctor rebuilds the expected settings document from the current config and compares it with
the file. On a mismatch it fails and says "run gateway install".

### Acceptance criteria
- **AC6 (#10)** — When the settings file differs from what the current config produces, doctor
  shall fail and name the fix.

### Edge cases
- **E8** — The settings file differs only in key order or whitespace → it passes (AC6).

## #20 One source for default ports and the launchd label (I16)

### Problem
Default ports and the launchd label are written in several places. A changed default goes
out of sync while every test stays green.

### Goal
The starter config, the preflight port list and the service files take their defaults from
`config.Defaults()` and one label constant.

### Acceptance criteria
- **AC7 (#20)** — The starter config, preflight and the service files shall take their default
  addresses and the launchd label from one place, and a test shall fail when a copy differs.

## #6 Preflight probes the configured ports (I6)

### Problem
Preflight checks the fixed ports 7195-7199, including 7196 which nothing binds, and ignores the
configured addresses. Moving `effects.network.http_proxy_addr` to `127.0.0.1:7298` and running
install again still stops at 7198.

### Goal
Install loads the config before preflight and probes the addresses in `config.Listeners`. 7196
is gone from the list.

### Acceptance criteria
- **AC8 (#6)** — When a listener address is moved in the config, preflight shall probe the new
  address and pass when it is free.

### Edge cases
- **E9** — No config yet → the defaults are probed (AC8).
- **E10** — The config can't be read → preflight probes the defaults; the config error is
  reported where it is today (AC8).

## #12 Preflight recognises its own gateway (I7)

### Problem
Preflight expects `/healthz` to answer exactly `{"status":"ok"}`. The real answer has more
fields, so on a machine without `lsof` or `ss` a running gateway is reported as an "unknown
process".

### Goal
Preflight parses the JSON and accepts a `status` field of `ok`.

### Acceptance criteria
- **AC9 (#12)** — When the gateway itself holds its API port and `lsof` and `ss` are missing,
  preflight shall recognise it.

## #9 Keep symlinked shell files linked (I4)

### Problem
Install writes the rc file through a temp file renamed onto the link's path, which replaces
a symlink (GNU stow, chezmoi, yadm) with a plain file. A later `stow -R` or a fresh machine
loses the block.

### Goal
Install and uninstall resolve the link and write beside the real target.

### Acceptance criteria
- **AC10 (#9)** — When `~/.zshrc` is a symlink, install and uninstall shall edit its target
  and leave the link in place.

### Edge cases
- **E11** — A dangling link → install refuses to write that file and says why (AC10).
- **E12** — A chain of links → the last target is edited (AC10).

## #11 Doctor's fix for a broken state file works (I14)

### Problem
For an unreadable `install-state.json` doctor suggests `gateway install`, but install and
uninstall both refuse to run.

### Goal
Install shows in its plan that it will move the broken file aside (a timestamped `.broken`
copy), then rebuilds the state and finishes. Doctor's text matches. The file is moved, never
deleted.

### Acceptance criteria
- **AC11 (#11)** — When `install-state.json` is unreadable, install shall move it aside, rebuild
  the state and finish, and doctor's fix text shall describe exactly that.

### Edge cases
- **E13** — Uninstall with a broken state file → it still refuses and names the same fix
  (`gateway install` first) (AC11).

## #29 The `claude` function verifies the real gateway (I8)

### Problem
The `claude` function trusts any program answering 200 on the API port. On a shared machine,
another user can bind that port while your gateway is stopped, and Claude Code then sends
credentials and prompts to that program.

### Goal
At each start the gateway writes a random 32-byte token to a 0600 file. The `claude` function
calls a small `gateway` subcommand, which sends a random nonce to the gateway and checks the
answer is HMAC-SHA256(token, nonce). The token file's absolute path is resolved at install and
written into the shell block. On a mismatch, a missing file or a timeout, the function starts
plain `claude` and records the uncaptured run, as #24 does.

### Non-goals
- No new runtime dependency: no `openssl`, no `curl` in the check.
- The health routes never return the token.

### Acceptance criteria
- **AC12 (#29)** — When a different program answers on the API port, the function shall not
  route Claude Code to it.
- **AC13 (#29)** — When the real gateway is up, the function shall route Claude Code through it,
  as today.
- **AC14 (#29)** — When a program replays an answer the real gateway gave earlier, the check
  shall not trust it.
- **AC15 (#29)** — The gateway shall write a new token at each start, in a file of mode 0600, and
  no route shall return it.
- **AC16 (#29)** — When the token file is missing or the gateway doesn't answer within the
  check's limit, the function shall start plain `claude` and record the uncaptured run.

### Edge cases
- **E14** — A gateway started without the token-file flag (by hand) → it answers the
  challenge with "unknown", and the function starts plain `claude` (AC16).
- **E15** — The installed `gateway` binary is missing → plain `claude` (AC16).

## Panicking checkpoint stops its session's checkpoints (section 6)

### Problem
A panic in a checkpoint is recovered by `logging.Go`, but the reset of the session's `running`
flag is skipped. Later hook events for that session only set `dirty`, and no checkpoint runs
for it again until restart.

### Goal
A panic in one checkpoint is recovered and logged, the scan slot is released (#18's defer),
and that session's later checkpoints run.

### Acceptance criteria
- **AC17** — When a checkpoint panics, the next hook event for that session shall start a new
  checkpoint.

## #23 Scan-mode limits (I5)

### Problem
In a non-git folder every checkpoint walks the whole tree and stats each file. The first
checkpoint hashes every file and upserts one row each in a single transaction, which holds the
one database writer, so capture writes queue behind it.

### Goal
A file-count cap and a time budget per checkpoint, as new `effects.files` keys with defaults set
from `BenchmarkCheckpointScan`. Past either limit the folder is marked "too big to watch" for the
session, shown in the UI and in doctor. The first snapshot is written in batches.

### Acceptance criteria
- **AC18 (#23)** — When a folder has more files than the cap, the checkpoint shall stop, mark the
  folder, and not run again for that session.
- **AC19 (#23)** — When a checkpoint runs past its time budget, it shall stop and mark the folder
  the same way.
- **AC20 (#23)** — When the first snapshot is written, no single transaction shall hold more rows
  than the batch size.
- **AC21 (#23)** — When a folder is marked too big to watch, the session page and doctor shall
  say so.

### Edge cases
- **E16** — A git folder → unchanged; the limits apply to scan mode only (AC18).
- **E17** — A cap of 0 in the config → refused at load, like other counts (AC18).

## #27 Fewer body copies in the capture workers

### Problem
The worker joins each body twice (once for the parser, once for the store), and
`Body.Bytes` joins the chunks on every call. None of it counts against the 256 MiB budget.

### Goal
Each body is joined once and the same slice goes to the parser and the store; the chunks are
released after joining; a gauge shows the bytes the workers hold.

### Acceptance criteria
- **AC22 (#27)** — When one 8.8 MB exchange is processed, total allocated bytes shall drop
  compared with the recorded baseline (`BenchmarkSinkProcess`).
- **AC23 (#27)** — Stored bytes shall be identical: the golden tests stay green.

## #28 Signed release checksums

### Problem
install.sh checks the archive against `SHA256SUMS` downloaded from the same release. Whoever
can replace the archive can replace the checksums.

### Goal
`SHA256SUMS` is signed at release with `ssh-keygen -Y sign` by a key the human holds.
install.sh embeds the public key and verifies the signature before it trusts any checksum
(ADR 0023).

### Acceptance criteria
- **AC24 (#28)** — When the signature is missing, doesn't verify, or was made by another key,
  install.sh shall stop before unpacking anything, with a clear message.
- **AC25 (#28)** — When `ssh-keygen` lacks `-Y verify`, install.sh shall refuse by default, say
  why and how to proceed.
- **AC26 (#28)** — The release checklist shall include the signing step.

## API server not shut down cleanly on serve failure (section 6)

### Problem
When the API listener's `Serve` fails with a non-temporary error, the `serveErr` branch never
calls `srv.Shutdown`, `srv.Cancel(core.ErrShutdown)` or `capt.recordShutdown`. A streaming call is
cut without a `gateway_shutdown` record, and no shutdown metrics are written.

### Goal
A non-temporary serve error shuts the API server down the way the signal path does.

### Acceptance criteria
- **AC27** — When the API listener fails, the gateway shall shut the API server down, record
  the shutdown for in-flight calls and write the shutdown metrics, as on a signal.

## #30 Split `serve`, `parseFile` and `Uninstall`

### Goal
Each long function becomes named steps in the same order. No behaviour change.

### Acceptance criteria
- **AC28 (#30a, #30b, #30c)** — `make verify` shall pass after each split with no existing test
  edited.

## #33 Clean, organised, symmetrical install output

### Problem
A real upgrade prints the AppArmor problem three times, uses three marker sets and three column
widths, prints a summary with no heading, lists the service twice, wraps notes unpredictably,
and always says "Open a new terminal".

### Goal
One layout for every section of `gateway install`: a heading for each section, the summary
included; one column width; one marker set (✓ ok, – optional or skipped, ! needs action); each
fact once (a problem in Preflight, its fix once in a "Do by hand" section); notes wrapped at 80
columns; "Open a new terminal" only when the shell file changed.

`gateway uninstall` and `gateway doctor` take the marker set, and uninstall takes the new-terminal
rule. Their section layout stays as it is (research D-entry for #33).

### Non-goals
- No new dependency (no table or wrapping library).
- The reports in `docs/manual-checks/` keep the old output as history.

### Acceptance criteria
- **AC29 (#33)** — When install runs for a fresh install, an upgrade with nothing changed, or
  with an optional tool missing, the output shall match a golden file for that case.
- **AC30 (#33)** — When install prints its output, each fact shall appear once.
- **AC31 (#33)** — When install prints its output, no line shall be longer than 80 columns.
- **AC32 (#33)** — When install did not change the shell file, it shall not print "Open a new
  terminal"; uninstall shall follow the same rule.
- **AC33 (#33)** — The example output in `docs/install.md` shall match a golden file, checked by
  a test.

### Edge cases
- **E18** — A path longer than 80 columns → it is printed whole on its own line, never broken;
  AC31's check allows such a line only when it is one unbroken path (AC31).
- **E19** — A line the user copies (a command, a line of the shell block, a diff line) longer
  than 80 columns → printed verbatim, never wrapped, because wrapping corrupts what is pasted.
  AC31's check allows it as it allows E18's path. Added during the build (research D42).
