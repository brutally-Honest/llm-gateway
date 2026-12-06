# 052: the install output on a real upgrade (#33)

Covers spec 052 #33 (AC29-AC33, E18, E19). The goldens are produced against a fake
environment. This check reads the real output on a machine with a real service, shell and
package manager.

Status: **run 2026-12-06**. Fill in "Seen" with the date and the result.

## Setup

Use a throwaway user or a container, never your own home folder, config or service.

1. Install the previous release, or `main`'s build, as that user with
   `./gateway install --yes`.
2. Build this branch with `make build`, then copy `bin/gateway` over.
3. When done, run `./gateway uninstall --yes --purge` and delete the user or the container.

## Checks

Each check gives what to do, the expected result, then the result seen.

### 1. An upgrade with nothing to change

Run `./gateway install --yes 2>&1 | tee /tmp/upgrade.txt`, then
`awk 'length > 80' /tmp/upgrade.txt`.

Expected:
- **Sections.** Every section has a heading: Preflight, Environment, Plan, Summary,
  Installed, and Do by hand or Off only when they apply.
- **Markers.** Every row uses ✓, – or !, and the columns line up across sections.
- **The service.** It is listed once, with its kind and log command under it. The log
  command is on one line.
- **No new terminal.** There is no "Open a new terminal" line, because the shell file was
  unchanged.
- **Line length.** `awk` prints nothing, or only lines that are a whole path, a command, or
  a line of the shell block (E18, E19).

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass, with findings: a reinstall with nothing to change still reloads, enables and restarts the service; the Summary reads "Upgrade 1c94891 → 1c94891"; the Preflight Ports row reads "free on 127.0.0.1 (… held by the running gateway)", which contradicts itself; the config `.bak` is said in Notes and again in the Plan row (AC30).

### 2. An upgrade that changes the shell block

Upgrade from a build before #29, whose block still uses `curl`.

Expected:
- The Plan shows the shell file as `update`, with a diff whose `+` lines match
  `~/.zshrc` byte for byte: compare by eye with `sed -n '/>>> llm-gateway/,/<<< llm-gateway/p' ~/.zshrc`.
- "Open a new terminal, then run claude." is printed at the end.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass.

### 3. A problem said once

On Ubuntu 24.04 with AppArmor restricting unprivileged user namespaces, and no bwrap
profile, run `./gateway install --yes`.

Expected:
- The AppArmor problem appears once, in the Preflight row and its `→` line.
- The fix appears once, under "Do by hand".
- Off only says the sandbox part is off and what that means.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass. The AppArmor problem appears once in Preflight, the fix once under "Do by hand", and Off doesn't repeat the cause.

### 4. Doctor and uninstall markers

Run `./gateway doctor`, then `./gateway uninstall` and answer no.

Expected:
- Doctor rows use ✓ for a pass, – for a warning and ! for a failure.
- Uninstall's "Will keep" items use –.
- Neither prints a line over 80 columns except a path or a command.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass, with findings: in uninstall's "Will remove" the settings row's path is out of column; "Will keep" names dependencies that are not installed (Docker) and still lists curl.

### 5. The docs sample

Open `docs/install.md` at the sample output.

Expected: it reads like check 1's output, apart from versions and paths.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): partial. The layout matches, but the sample's shell block is a one-line `claude()` with no probe or fallback, the Plan runs only `systemctl --user start`, and there is no Notes section. `TestInstallDocSampleMatchesGolden` passes, so the golden is wrong too.
