# Install

One command on Linux or macOS sets up the gateway, starts it at login and wires Claude
Code to it:

```sh
curl -fsSL https://raw.githubusercontent.com/brutally-Honest/llm-gateway/main/install.sh | sh
```

Then open a new terminal and run `claude`. Nothing changes before you have seen the plan
and said yes, and nothing uses `sudo` except a package-manager command you were shown and
approved.

## Requirements

The installer checks all of these first and prints them as one table: `✓` found, `!`
missing and required, `–` optional and missing. Where a package manager can install a
missing item it shows the exact command and asks `Run it now? [y/N]`; `--install-deps`
answers yes to all of them, and `--yes` alone skips them all without asking and says so once. It never installs a package manager: without one (macOS with
no Homebrew, for example) it prints the manual steps.

### Required

Anything here still missing after the offers stops the install before any file is
written.

| Requirement | Linux | macOS | What it is for | How the installer offers it |
|---|---|---|---|---|
| OS and CPU | amd64 or arm64 | amd64 (Intel) or arm64 (Apple silicon) | the release builds | – (other systems: build from source) |
| curl or wget | either | built in (curl) | install.sh downloads the release | install.sh stops with the install hint |
| tar | yes | built in | install.sh unpacks the release | install.sh stops with the install hint |
| sha256sum or shasum | either (coreutils) | built in (shasum) | install.sh verifies the download | install.sh stops with the install hint |
| ssh-keygen with `-Y verify` (OpenSSH 8.1 or later) | yes (openssh-client) | built in | install.sh verifies the signature on `SHA256SUMS`, so the checksum comes from the release's owner | install.sh stops and says so; `LLM_GATEWAY_SKIP_SIGNATURE=1` goes on with the checksum only, which proves nothing about who made the release |
| Claude Code (`claude`) | yes | yes | the client the gateway is wired to | runs Claude Code's official installer, `curl -fsSL https://claude.ai/install.sh \| bash`; logging in stays with you (run `claude` once) |
| Service manager | a systemd **user** session | launchd | starts the gateway at login, restarts it if it crashes | none: without a systemd user session (containers, WSL, minimal distros) use `--no-service` and start the gateway by hand |
| Ports (the addresses the config binds: by default 7195, 7197, 7198, 7199) free | yes | yes | 7197 API, 7199 UI, 7198 HTTP proxy, 7195 SOCKS proxy. Preflight reads the config first, so a moved listener (say `effects.network.http_proxy_addr: 127.0.0.1:7298`) is probed at its new address; with no config, or one that cannot be read, the defaults are probed. A listener that is off (capture off, the UI or network effects disabled) is not probed | none: the table names the process holding a busy port. The running gateway's own ports count as free (upgrade) |

### Optional

Never stops the install; the summary lists each feature that is off and why.

| Optional | Linux | macOS | What it is for | Without it | How the installer offers it |
|---|---|---|---|---|---|
| zsh or bash | from `$SHELL` | from `$SHELL` | adding the `claude` function to `~/.zshrc`, `~/.bashrc` (Linux) or `~/.bash_profile` (macOS) | the lines are printed, with the file they belong in, to add by hand | – |
| git | yes | yes | file checkpoints and diffs of what a session changed | diffs only from stored copies of small text files | `apt-get`/`dnf`/`pacman`/`brew install git` |
| bubblewrap and socat | both | not needed (Seatbelt is built in) | Claude Code's Bash sandbox, so every command's traffic reaches the gateway's proxy | the sandbox is off: only programs that honour `HTTPS_PROXY` are seen | `apt-get`/`dnf`/`pacman install bubblewrap`, `… socat` |
| AppArmor allows bwrap | Ubuntu 24.04 and later | – | the same sandbox | the sandbox is off until bwrap has a profile | never fixed by the installer (it needs root): see [Check: apparmor](#check-apparmor) |
| Docker | yes | yes | the observability stack only (`make observability-up`, [observability.md](observability.md)) | no Prometheus, Grafana or Jaeger | – (see docs.docker.com) |

### Not needed

Go, Node, make, golangci-lint and shellcheck are only for building and testing from
source. Building needs Go 1.26.12 or later, the version on the `go` line in `go.mod`.
ripgrep comes with Claude Code.

## Install

### One-line installer

Run this line:

```sh
curl -fsSL https://raw.githubusercontent.com/brutally-Honest/llm-gateway/main/install.sh | sh
```

install.sh checks curl or wget, tar and a checksum tool, downloads `SHA256SUMS` and the
archive for your OS and CPU from the latest release, verifies the release signature on
`SHA256SUMS` (`SHA256SUMS.sig`, checked with `ssh-keygen -Y verify` against the key
embedded in the script), then the archive's checksum, and runs
`gateway install` from the download. That command prints the preflight table, makes its
offers, shows the plan and asks `Proceed? [Y/n]`. The first step of the plan copies the
binary to `~/.local/bin/gateway`.

Flags go after `sh -s --`; a version goes first:

```sh
curl -fsSL https://raw.githubusercontent.com/brutally-Honest/llm-gateway/main/install.sh | sh -s -- --check
curl -fsSL https://raw.githubusercontent.com/brutally-Honest/llm-gateway/main/install.sh | sh -s -- 1.0.0 --yes
```

| Flag | What it does |
|---|---|
| `--check` | the preflight table only: no offers, nothing installed. Through install.sh the archive is downloaded to a temporary folder for the check and removed |
| `--dry-run` | the preflight table, then every file it would write (full contents for a new file, the exact diff for an existing one; a shell file's diff shows only the managed block's lines, never yours as context) and every command it would run; nothing written or run |
| `--install-deps` | answers yes to every offer to install a missing dependency |
| `--yes` | does not ask `Proceed?`, nor before replacing a hand-written setup; does **not** install dependencies: it skips every offer without asking (add `--install-deps` to run them) |
| `--no-shell` | does not touch your shell's startup file |
| `--no-service` | no login service; the summary prints how to start the gateway by hand. It won't start at login |
| `--app-sessions` | also record Claude Code sessions in the Claude desktop app, without asking. See [Claude app sessions](#claude-app-sessions) |
| `--no-app-sessions` | do not record them, and take the hooks out again. Cannot be combined with `--app-sessions` |
| `--keep-days <N\|forever>` | for a new config: keep data for N days, or forever, without asking. An existing config is not changed. See [Keeping data](#keeping-data) |

To pin a release, put its version right after `sh -s --`, before any flag: `sh -s -- 1.0.0`
installs release 1.0.0. A leading `v` is accepted. To build from source instead, see
[Build from source](#build-from-source) below.

What it writes:

- `~/.local/bin/gateway`, the binary.
- `~/.config/llm-gateway/config.yaml`, loopback only, **only if there is none**. An existing
  config is never overwritten, with one exception: when `capture.dir` is not set, install adds
  it, set to the folder the login service stores in (a text edit that keeps your comments and
  order, with a `.bak` of the file and mode 0600). The service does not read `~/.zshrc`, so
  that folder comes from the service manager's environment (`XDG_DATA_HOME` in
  `systemctl --user show-environment`, or `launchctl getenv XDG_DATA_HOME`), else
  `~/.local/share/llm-gateway`; with `--no-service`, from `HOME` alone. Your shell's
  `XDG_DATA_HOME` is never used. A store found at the shell's path is named in the plan and
  left alone. A `capture.dir` you set is never changed. When the file's form can't be edited
  safely (flow style, anchors), install leaves it and prints the line to add by hand. Every
  key is in [config.example.yaml](../config.example.yaml).
- `~/.config/llm-gateway/claude-settings.json`, the settings the `claude` function loads:
  the gateway's address, the hooks, the proxy, and the sandbox block when its
  prerequisites passed. Install owns only the keys it writes: `env.ANTHROPIC_BASE_URL`,
  `env.CLAUDE_CODE_GATEWAY_HINT_HEADERS` (`1`, so Claude Code labels its helper calls and
  subagents for the gateway; [Check: settings-hint](#check-settings-hint)) and the proxy
  variables (`HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY`, `NODE_USE_ENV_PROXY`), the
  gateway's hook entries (any whose URL path is `/_gateway/hooks/claude-code`, at any
  address), and `sandbox.enabled`, `sandbox.network.httpProxyPort` and
  `sandbox.network.socksProxyPort`. Each install rewrites those from your config, keeps
  every other key you added at any depth (an env variable, a permission, a hook of your
  own, `sandbox.network.allowAllUnixSockets`), and removes an owned key your config no
  longer gives (the proxy variables once network effects are off). If you edited an owned
  key, install's value wins. The keys are written in sorted order; the first time that
  reorders your file, install says so once. A file that is not valid JSON is replaced and
  kept as a `.bak`.
- If you say yes to [Claude app sessions](#claude-app-sessions), hooks in your own Claude
  settings file, `~/.claude/settings.json`. Nothing else in that file is changed.
- The login service (see [Paths](#paths)), with a stop timeout that follows `shutdown_timeout` (35 s by default, see [Check: stop-limit](#check-stop-limit)).
- A block between `# >>> llm-gateway >>>` and `# <<< llm-gateway <<<` in your shell's
  startup file: a guarded line that puts `~/.local/bin` on PATH, on every OS (it does
  nothing when the folder is already there), then the `claude` function. Nothing outside
  the markers is edited. If the file is a symlink (GNU stow, chezmoi, yadm), install and uninstall edit the file it points to and leave the link in
  place; a `.bak` goes beside the link, not into your dotfiles folder; a link to a missing
  file, or into a read-only place, is left alone and the lines are printed to add by hand.
- `~/.config/llm-gateway/install-state.json`, what install made, for uninstall and doctor.

Install also picks two paths once, under `~/.local/state/llm-gateway` (or
`$XDG_STATE_HOME/llm-gateway` if you set it when you installed), and gives the same ones to the
login service, the `claude` function and `install-state.json`. The service's command line
carries them as `-uncaptured-runs <file>` (see [Check: uncaptured](#check-uncaptured)) and
`-token-file <file>`. At each start a gateway given `-token-file` writes 32 fresh random bytes
there (the file is mode 0600, its folder 0700). The `claude` function runs `gateway probe`,
which asks `GET /api/identity?nonce=<hex>` on the API listener for HMAC-SHA256(token, nonce);
only the real gateway can answer, and the answer is bound to the `listen_addr` it was started with
(change `listen_addr` and run install again). The probe trusts the token file only when it is a
regular file (not a link or pipe) that you own with mode 0600, in a folder you own that others
cannot write; the gateway refuses to write it into any other folder. Nothing returns the token. A gateway you start by hand needs
the same flag (`gateway -config <file> -token-file <file>`); without it the function starts
plain Claude Code and counts the run as uncaptured. Shell blocks written before this keep their
`curl` check until you run install again.

**An older, hand-made setup** (a `claude` function you wrote, or a unit or plist install did
not make) is shown and replaced only if you say yes; the original is kept as `.bak` next to
it. The managed block goes where your function was, so there is never a second definition.
A function in another shell's file (say `~/.bashrc` while you use zsh) is reported and left
alone.

It starts with a one-line banner (skipped when `install.sh` already printed one), then waits
for `/healthz` and prints `✓ Gateway answers on <address>`, the files it changed (`Changes`),
the notes, what is off and why, and a closing `Installed` section with the version and the UI
address. "Open a new terminal, then run claude" is in that section only when the shell's
startup file changed; an upgrade that left it as it was does not say it. In the plan, the
shell row says `adds the claude function (N lines)` or `updates the claude function` and
points at `gateway install --dry-run`, which prints the exact lines; a block install cannot
write is printed in full under "Do by hand". A fresh install prints this (the paths and
versions are the ones of a test machine):

<!-- golden: install-fresh.txt -->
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
  ✓ shell             write      ~/.zshrc: adds the claude function (22 lines)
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
  – Data is kept forever: nothing is deleted by itself. To change it, run:
    gateway keep-days 30
  – Lingering is off: the gateway starts when you log in and stops when your
    last session ends.
  – To keep it running without a login session (for example over ssh), run:
    loginctl enable-linger u
  – Node programs' network calls are seen on Node 22.21+ or 24+ (fetch;
    http/https from 22.21 or 24.5), through NODE_USE_ENV_PROXY=1 in the
    settings. Older Node ignores it: with the sandbox off its calls are not
    seen, with it on they fail (ENOTFOUND).

Installed
    Version           1.2.3
    UI                http://127.0.0.1:7199
    Open a new terminal, then run claude.
```
<!-- /golden -->

Every section has a heading and uses the same columns and markers: `✓` done or found, `–`
optional, skipped or kept, `!` needs action. Each fact is said once: a missing tool is
reported in Preflight, and what to do about it is in "Do by hand". Long lines wrap at 80
columns. A path, a command, and a line of code or of a diff are never broken, so such a line
may be longer; the `--dry-run` diff shows exactly the bytes written into the managed block
of your shell file, and none of your own lines around it.
On a terminal the banner and the `Installed` section are in thin boxes, headings are bold,
`✓` is green, `–` yellow, `!` and `✗` red, explanations are dim, and a spinner shows while
the gateway starts; the commands and lines you copy are never coloured or boxed. When the
output is not a terminal, or `NO_COLOR` is set, it is the plain text shown above, with no
escape codes. Questions (`Proceed?`, the offers) are read from the terminal, or from
`/dev/tty` when the script is piped into `sh`; with neither, and no `--yes`, `--check` or
`--dry-run`, install stops before the preflight and says to use one of them.
`gateway uninstall` and `gateway doctor` use the same markers; in doctor `pass` is `✓`, `warn`
(the gateway still works) is `–` and `fail` is `!`. The reason a shell file is left alone, and every
manual step, is printed once, before `Proceed?`, so a declined run or `--dry-run` shows them too.

On Linux, if lingering is off the summary says so: the gateway then runs while you are
logged in. `loginctl enable-linger $USER` keeps it running without a session; the
installer prints that command and never runs it.

### Build from source

Instead of the one-line installer, build the binary in a copy of this repository and run
the installer from the build. This needs the requirements above and Go 1.26.12 or later:

```sh
make build && ./bin/gateway install
```

It takes the same flags as the table above, for example `./bin/gateway install --dry-run`,
and writes the same files. The manual setup, step by step, is in
[clients/claude-code.md §6](clients/claude-code.md#6-files-and-network-014).

## Keeping data

The gateway keeps data for a number of days that you choose, or forever. The number is
`capture.keep_days` in the config file. [capture.md section 6](capture.md#6-cleanup) says
how each way of setting it works.

When install writes a new config, it asks:

```text
How many days of data should the gateway keep? [30, or forever]
```

- **Enter** takes 30. You can also type a whole number from 1 to 36500, or `forever`. A
  wrong answer is asked again, up to three times. After the third, data is kept forever,
  and install says so.
- Install also says that older sessions are deleted for good, whole, by their last activity.
- A store that already holds data (for example, the config was lost, or an uninstall kept
  the store) is named with how much it holds. The number then shows what it would delete
  now, and asks for a yes before it is written. Enter takes yes when nothing would go, and
  no when something would. If that plan cannot be made, data is kept forever, and install
  names the command to run later.

Flags answer the same question without asking:

- `--keep-days <N|forever>` gives the answer. Over a store with data the preview still
  shows, and the question still comes, unless `--yes` is given too.
- `--yes`, a dry run and a run with no terminal ask nothing and keep data forever, and
  install says so. `--yes` with `--keep-days 30` writes 30 after it prints the preview.
- Without a terminal, `--keep-days 30` is taken when it would delete nothing now. When it would
  delete something, nobody can say yes, so data is kept forever. Add `--yes` to take the number.

An existing config is never changed. Install asks nothing, and `--keep-days` changes nothing
either. The summary says what is set and which command changes it: `gateway keep-days`.

A new config that keeps data forever holds the key as a comment, `# keep_days: 30`, so you
can see it and set it later. `gateway doctor` shows the number, or forever
([Check: keep-days](#check-keep-days)).

## Claude app sessions

The Claude desktop app's **Code** tab does not send its model calls through the gateway, so
install can record those sessions another way. Install asks once:

> Also record Claude Code sessions in the Claude desktop app?

Before it asks, install says what it changes. Answer yes, and it adds small hooks to your own
Claude settings file, `~/.claude/settings.json` (or `CLAUDE_CONFIG_DIR/settings.json` if that
variable is set in your shell). Each hook runs `gateway app-hook`, which does nothing outside the
app. The answers and token counts are read from the session files that Claude Code writes, so
those files are read too.

Without a terminal, use a flag:

- `gateway install --app-sessions` turns it on.
- `gateway install --no-app-sessions` turns it off and takes the hooks out.
- `--yes` alone never turns it on the first time. Install then leaves it off and prints the
  flag to use. A later install keeps the answer you gave before.
- `--dry-run` does not ask. It shows the change that `--app-sessions` would make.

**What is added.** One hook for each event the gateway reads from Claude Code, such as before and
after a tool, when a turn stops and when a session ends. Each hook runs the gateway's own
`app-hook` command, with the gateway's address and the identity token file. Install owns only
those entries; a hook of your own stays as it is. If you use
`CLAUDE_CONFIG_DIR`, the app must run with the same one; that was not tested.

**Changing the file.** Install shows the change first, keeps a backup beside the file
(`settings.json.bak`, or `.bak.1` and so on when that name is taken), keeps the key order,
formatting, file mode and any symlink, and writes the file in one step. If the file is not valid
JSON, install changes nothing and prints the lines to add by hand.

**Since when.** Install notes when recording was turned on or off in
`~/.local/state/llm-gateway/app-recording.json`. Running install again does not move that time, and
calls made while only the gateway was stopped are still taken. An install that leaves recording off
notes that too, so no session file is read after it, also when recording was on before an uninstall.
When you take the hooks out by hand, recording is off from the gateway's next start; use
`--no-app-sessions` to turn it off at once. When you add them by hand after that, it is on from their
first event. That works for the settings file install would use; with hooks in another file, such as a
project's own, run `gateway install --app-sessions` too. With no note at all, as when the hooks were
there before the gateway was installed, recording starts at the first event the store got. A gateway
you start by hand reads the note only with the `-token-file` that install prints.

**Uninstall.** `gateway uninstall` takes out exactly the entries that run `gateway app-hook`. It
removes an empty hooks object or event list only when install made it. The file is then as it was
before install.

**What is read, and from where.** Session files are read only from `~/.claude`, from the folder
`CLAUDE_CONFIG_DIR` names for the gateway's login service, and from the folders named in
`ui.accounts` in your config. Nothing else is opened. Links are followed only to a file that lies
inside one of those folders.

**What is not recorded.**

- The network connections of app sessions.
- Normal chats, Cowork, and SSH, WSL and cloud sessions.
- Sessions, and parts of sessions, from before recording was turned on, or from a time when it was
  off. A call that began while it was off is left out even when it ended after it was on again.
  While it is off, no session file is read.
- The request as Claude Code sent it. The gateway rebuilds it from the session file, so headers
  and the exact bytes are not known. The page of a call says that its request is rebuilt.

The desktop app's behaviour and the Claude Code versions this was tested with are in
[clients/claude-desktop.md](clients/claude-desktop.md). The decisions are in
[ADR 0031](decisions/0031-read-the-clients-session-file.md) and
[ADR 0032](decisions/0032-command-hooks-for-the-desktop-app.md).

## Upgrade

Run the same curl line again. If you built from source, pull the repository and run
`make build && ./bin/gateway install` again. Install keeps the config and the captured data,
rewrites the managed files, restarts the service only if its binary, unit or config changed or its
store needs an upgrade (below), and lists each file as new, updated or unchanged, with the version before and after. Running
it twice with nothing new changes no file.

An upgrade that changes the binary, the unit or the config restarts the gateway; a reinstall
with nothing changed leaves a running one alone, and the settings file and shell block never
restart it. For a sub-second gap (about 50–80 ms
when measured on Linux, about 0.6 s on macOS) the gateway's ports refuse connections. On
macOS, launchd starts the gateway no sooner than 1 s after its last start (the plist's
`ThrottleInterval`), so an install within a second of a start waits out the rest of that
second. Claude Code retries a
refused request on its own, so a running session carries on. Nothing in flight is lost
silently: a model call still streaming when the restart begins gets the shutdown grace
period, then is cut and stored as cut by the gateway.

### Upgrading the store

A store from an older gateway is upgraded once, and after it an older gateway cannot open the store.
Back up the store first, with the gateway stopped: [Back up the store](capture.md#7-back-up-the-store)
has the steps. A backup is the way back. What the upgrade does, and why it needs room, is in
[capture.md section 8](capture.md#8-upgrading-to-schema-11).

**What install does.** Before it stops anything, install looks at the store. When an upgrade is due,
the plan has a `store` row, `upgrade`, that says what it will do, and the service is stopped for it.
When a gateway is running, the plan also says that an open `claude` session gets no answer until the
gateway is back, and that a new one is not recorded meanwhile. Close the open sessions first. Then
install:

1. stops the service;
2. upgrades the store, and shows the step, the percentage and the time so far. On a terminal that is one
   line, written again; otherwise a line at each step and one every ten seconds;
3. writes its files and starts the service, then waits for `/healthz`. The time the upgrade holds the
   store is not counted in that wait of 30 seconds.

When all goes well, install prints `Store upgraded in <time>: <size> before, <size> now`.

With `--no-service`, install does not upgrade the store: it cannot know whether a gateway started by hand
still writes to it. The plan says that the gateway upgrades the store when it starts. `--dry-run` only
shows the row.

**Free space.** Install checks the room before it stops anything. With too little, it stops, changes
nothing, and says `upgrading the store in <folder> needs about <size> of free disk space and <size> is
free; free some space and run gateway install again`.

**When the upgrade fails.** Nothing has changed. The message says `The store could not be upgraded:`,
gives the reason, and says `The store is as it was, and nothing was installed.` The gateway that ran
before starts again. Fix what the reason names, then run `gateway install` again. If that gateway cannot
start, install prints the command to start it.

**When you stop it.** Ctrl+C before the file is made smaller gives `The upgrade of the store was stopped.`,
with the same outcome: the store is as it was, and the gateway from before starts again. Ctrl+C while the
file is made smaller does not stop install. The store is already upgraded, and the gateway from before
cannot open it, so install goes on with the new gateway.

**When the file stays large.** The store is upgraded and complete, but its file is not smaller yet. Install
says `Store upgraded and complete in <time>, but its file is not smaller yet` and goes on. The gateway
tries again at each start, before it answers. `gateway doctor` says what it needs: free disk space, or a
restart of the gateway. The words are in [reference.md](reference.md#the-store-during-an-upgrade).

**When writing the files fails after the upgrade.** Install says that the store is upgraded, so the
gateway from before cannot open it, and that the service is stopped. Run `gateway install` again; it does
the rest.

**Request bodies from before schema 10.** The request bodies stored before the upgrade to schema 10 are
made smaller in the background, a little after the start, one at a time. They wait while a call is
recorded or a cleanup runs. Until that is done nothing is unusable; the store is only larger. Its
progress is in [Check: store](#check-store) and in `gateway storage`.

## Stop, start and restart

Install runs the gateway as a login service: `llm-gateway.service` (a systemd user service)
on Linux, `dev.llm-gateway` (a launchd job) on macOS. It starts when you log in and runs in
the background. Copy a command into a terminal as it is; `$(id -u)` fills in your user id.

Stop the gateway only when no `claude` started through it is still open: such a session
sends its calls to the gateway, and they fail until it is back.

| To… | Linux | macOS |
|---|---|---|
| stop it now (it starts again at your next login) | `systemctl --user stop llm-gateway.service` | `launchctl bootout gui/$(id -u)/dev.llm-gateway` |
| start it again | `systemctl --user start llm-gateway.service` | `launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/dev.llm-gateway.plist` |
| restart it (for example after editing `config.yaml`) | `systemctl --user restart llm-gateway.service` | `launchctl kickstart -k gui/$(id -u)/dev.llm-gateway` |
| see whether it is running | `systemctl --user status llm-gateway.service` | `launchctl print gui/$(id -u)/dev.llm-gateway \| grep -E 'state =\|pid ='` |
| read its log as it is written (Ctrl-C to stop reading) | `journalctl --user -u llm-gateway.service -f` | `tail -f ~/Library/Logs/llm-gateway/gateway.log` |
| stop it starting at login (it keeps running until you stop it) | `systemctl --user disable llm-gateway.service` | `launchctl disable gui/$(id -u)/dev.llm-gateway` |
| start it at login again | `systemctl --user enable llm-gateway.service` | `launchctl enable gui/$(id -u)/dev.llm-gateway` |

On Linux with lingering on (`loginctl show-user $USER -p Linger` says `Linger=yes`), the
gateway runs from boot, not from login: after "stop it now" it starts again at the next
boot. On macOS, "restart it" needs the job loaded: if it prints `Could not find service`, the
gateway is stopped, so use "start it again". A job you turned off with `launchctl disable`
does not start again until you run its `launchctl enable` line first. `gateway doctor`
gives the same commands for the state it finds (see [Check: service](#check-service)); for
"running, but not started at login" it suggests `gateway install`, which also turns start
at login back on.

**Run one Claude Code session without the gateway**, with the gateway still running:

```sh
command claude
```

`command` skips the `claude` function, so this is plain Claude Code: nothing is captured,
and the run is not counted as an uncaptured run either.

**While the gateway is stopped**, `claude` still works. It prints

```text
llm-gateway: gateway not answering, starting plain Claude Code; run gateway doctor
```

and starts plain Claude Code. Nothing of that session is captured. The run is added to the
record of runs that missed the gateway, which `gateway doctor`
([Check: uncaptured](#check-uncaptured)) and the sessions page count. Start the gateway
again and new `claude` runs are captured as before; a session that started plain stays
plain.

**Use `gateway uninstall` instead** when you want the gateway gone rather than paused: it
removes the login service, the `claude` function and the Claude Code settings it added, and
keeps your config and captured data (see [Uninstall](#uninstall)).

## Uninstall

```sh
gateway uninstall
```

It shows what it will remove and what it will keep, and asks. The shell row gives the
function's length and a `sed` command that prints its lines, as install's row does. It stops and removes the login
service, removes the marker block (putting back a function it replaced, in its place) and
the settings file, and restores any `.bak` install made of a file it replaced. It keeps the
config, the captured data and the `gateway` binary (remove that last with
`rm ~/.local/bin/gateway`). It never uninstalls a dependency. It takes out the hooks that [Claude app sessions](#claude-app-sessions)
added to your Claude settings file, and nothing else in it. The backups install made beside that file
(`settings.json.bak` and so on) stay, also with `--purge`. It removes the `gateway-token` and `app-recording.json` files and the `launches` folder in the state folder (`~/.local/state/llm-gateway`) and keeps `uncaptured-runs` (the record of runs that missed the gateway) and the startup-error record.

If install replaced a service file of your own, uninstall puts it back **as it was before
install**: enabled at login and running again if it was (install recorded both in
`install-state.json`). It prints what it did and the command to stop it
(`systemctl --user disable --now llm-gateway.service`, or
`launchctl bootout gui/$(id -u)/dev.llm-gateway`).

Run from a session routed through this gateway (a `claude` started by the function, whose
commands carry `ANTHROPIC_BASE_URL` pointing at it), uninstall warns that stopping the
service cuts that session off, and asks first, even with `--yes`. Answer no and nothing
changes; run it from a plain terminal instead, or pass `--yes --force` to skip the question.

`gateway uninstall --purge` also deletes the config folder (`~/.config/llm-gateway`, which holds
`config.yaml`, the Claude Code settings file, `install-state.json` and any
`install-state.json.broken-*` copy) and the data folder
that `capture.dir` in the config names, which is the folder the service stores in (install writes
it, see above); it asks once more, naming that folder and its size. If the config can't be read or
has no `capture.dir`, it uses the folder the service would resolve, never your shell's
`XDG_DATA_HOME`. It deletes that folder only when every entry in it is one the gateway makes
(`gateway.db` and its `-wal`, `-shm` and `-journal` files, `blobs`, `view-cache` and
`last-shutdown.json`), or when it is empty. A folder that holds anything else is kept untouched and
listed ("holds files the gateway did not make; delete it by hand"). A `capture.dir` that is itself a
symlink is kept and listed ("a symlink; not deleted"), and so is a folder whose entry is a symlink;
purge never follows a link. Purge stops before changing anything when the folder is empty, relative,
the root, your home folder or a parent of it, and this holds when the path reaches those through a
symlink or a differently cased name (the check compares the folders themselves, not their spelling).
`--purge` also deletes the state folder (`~/.local/state/llm-gateway`, or the one install recorded),
with the same checks: only when every entry in it is one the gateway makes (`gateway-token`,
`uncaptured-runs`, `startup-error.json`, `app-recording.json`, `launches`, and the temp files of the token and of that note). A folder that holds
anything else is kept and listed with the reason, and a symlink is never followed.

It keeps, on macOS, the logs in `~/Library/Logs/llm-gateway`, the `gateway` binary and every
dependency; the "Will keep" list shows the ones that exist. `--yes` answers both questions.

## Doctor

```sh
gateway doctor          # or --json
```

Each check is `pass`, `warn` or `fail`; a warn or fail has a one-line fix and a link to its
section below. Doctor exits 1 if any check fails.

### Check: platform
Linux or macOS on amd64 or arm64. **Fail** elsewhere: build from source.

### Check: client
Claude Code is on PATH (or in `~/.local/bin`), with its version. **Fix:** run
`curl -fsSL https://claude.ai/install.sh | bash`, then `claude` once to log in.

### Check: service-manager
A systemd user session (`systemctl --user show-environment` works) or launchd
(`launchctl print gui/$UID` works). **Fail** in containers, WSL and minimal distros:
reinstall with `--no-service` and start the gateway by hand. **Warn** when installed with
`--no-service`.

### Check: shell
Your `$SHELL` is zsh or bash. **Warn** otherwise: add the lines `gateway install` prints to
your shell's startup file.

### Check: git
**Warn** without git: file diffs only come from stored copies of small text files.
**Fix:** install the `git` package.

### Check: bwrap
Linux only. **Warn** without bubblewrap: no Bash sandbox. **Fix:** install `bubblewrap`,
then `gateway install` to rewrite the settings.

### Check: socat
Linux only. **Warn** without socat: no Bash sandbox. **Fix:** install `socat`, then
`gateway install`.

### Check: apparmor
Linux only. **Warn** when `kernel.apparmor_restrict_unprivileged_userns` is 1 and there is
no `/etc/apparmor.d/bwrap` profile (Ubuntu 24.04 and later): Claude Code then runs Bash
unsandboxed. **Fix**, from [Claude Code's sandboxing docs](https://code.claude.com/docs/en/sandboxing):
add the bwrap profile, then run `gateway install` again.

```sh
sudo tee /etc/apparmor.d/bwrap > /dev/null <<'EOF'
abi <abi/4.0>,
include <tunables/global>

profile bwrap /usr/bin/bwrap flags=(unconfined) {
  userns,
  include if exists <local/bwrap>
}
EOF
sudo systemctl reload apparmor
```

### Check: sandbox
macOS only: Seatbelt is built in, so this always passes.

### Check: docker
**Warn** without Docker: only the observability stack needs it.

### Check: binary
`gateway` on PATH is `~/.local/bin/gateway`. **Fail** when it is not on PATH at all;
**warn** when another copy comes first. **Fix:** put `~/.local/bin` first on PATH (install's
marker block adds it on every OS: run `~/.local/bin/gateway install`, then open a new
terminal), or remove the other copy.

### Check: config
`~/.config/llm-gateway/config.yaml` exists, is valid and listens on loopback only. **Fix:**
the detail names the key; see [config.example.yaml](../config.example.yaml). The gateway
has no auth, so a non-loopback address fails, with the message the gateway itself stops
with ([Troubleshooting](#troubleshooting)).

### Check: keep-days

How many days of data the gateway keeps, or "forever". It always passes. `gateway keep-days`
shows and changes the number.

### Check: service
The login service is installed, loaded, running and starts at login. Each state has its
own fix:

| doctor says | Linux (systemd) | macOS (launchd) |
|---|---|---|
| `… not found` | `gateway install` | `gateway install` |
| `installed, not loaded` | `systemctl --user daemon-reload && systemctl --user enable --now llm-gateway.service` | `launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/dev.llm-gateway.plist` |
| `loaded, not running` | read `journalctl --user -u llm-gateway.service -f`, then `systemctl --user restart llm-gateway.service` | read `tail -f ~/Library/Logs/llm-gateway/gateway.log`, then `launchctl kickstart -k gui/$(id -u)/dev.llm-gateway` |
| `running, but not started at login` | `gateway install` | `gateway install` |
| `service is restarting after a startup error: …` | fix what the error names (often a config key); the service tries again every 10 s | the same |

On macOS, launchd refuses to load a job that `launchctl disable` turned off. For such a job,
the `installed, not loaded` fix starts with `launchctl enable gui/$(id -u)/dev.llm-gateway &&`.

A gateway that fails its start under the service waits 10 s before it exits, so the
service restarts it about every 10 s, not every second, and writes the same startup error
to the log at most once every 10 minutes. The last error is kept in
`~/.local/state/llm-gateway/startup-error.json` for doctor and removed once a start
succeeds. Run by hand, outside the service, a failed start exits at once.

### Check: stop-limit
How long the service manager waits for the gateway to stop (`TimeoutStopSec` in the
systemd unit, `ExitTimeOut` in the launchd plist). A stop can take `shutdown_timeout`, a
2 s tunnel cut and the capture drain, which gets a fresh budget of `shutdown_timeout`. So
`gateway install` writes `max(30, 2 × shutdown_timeout + 15)` seconds, rounded up: 35 s
with the default 10 s, 55 s with 20 s. Doctor reads the number back and warns when it is
below what the current config needs, or when it cannot read it (a hand-edited file). A low
limit loses queued captures only on a slow stop; the gateway still works. **Fix:** run
`gateway install` again after changing `shutdown_timeout`.

### Check: listeners
Each listener answers on loopback: the API (`/healthz`), the UI (`/api/health`), the HTTP
and SOCKS proxies (a TCP connect). **Fix:** start the gateway; if it runs, check the ports
in the config and whether another process holds one (`ss -ltnp` or `lsof -iTCP -sTCP:LISTEN`).
The UI answers as soon as the gateway starts. While the API answers and the gateway started
under 2 minutes ago, a silent UI is a **warn**, "warming up, about N s since the gateway
started" (from the API's `/metrics`); after that it is a **fail**.
With `capture.enabled: false` the gateway starts only the API listener, so doctor checks only
that one, and the settings file `gateway install` writes carries no proxy variables, even if
`effects.network.enabled` and `ui.enabled` are on in the config.

### The UI's view cache
The UI keeps a per-session cache of list rows and session views in `<capture.dir>/view-cache/`
(by default `~/.local/share/llm-gateway/view-cache/`). It holds only results built from the
store, so it is disposable: delete the folder at any time, even while the gateway runs. It is
rebuilt in the background after a start. `gateway uninstall --purge` removes it with the
data folder (the `capture.dir` folder). Restoring an older `gateway.db` from a backup is detected, and that
build's cache is dropped; deleting `view-cache/` when you restore is the simple rule. A view
over 32 MiB is not cached, and the folder is kept under 1 GiB (the oldest views go first).
Folders are 0700 and files 0600. There is no config key for it.

The cache is empty right after an install or an upgrade (it is tied to the gateway binary) and
on a new install. The sessions list still answers at once and fills in the details over a few
seconds; see [ui.md](ui.md#the-list).

### Check: capture-health
Reads the `/healthz` body. **Pass** when no capture data was lost since the gateway started;
**warn** when it is degraded, with the lost count and the reason. The gateway still proxies
while degraded. See [Capture health](observability.md#capture-health) for each counter and its fix.

### Check: watch-limits
Reads the `unwatched_folders` count in the `/healthz` body. Silent when it is 0. **Warn** when
the file sensor gave up on folders that are not git folders: more files than
`effects.files.max_files` (10000), or a checkpoint that took longer than
`effects.files.scan_budget` (2s). Those folders are not scanned again for that session, so
their file changes are not recorded; the session page says which folder (Files tab). Model
calls, tool calls and network effects are unaffected. Fix: work in a git folder or a smaller
one, or raise the two keys in the config and restart the gateway. The mark is kept in memory:
it lasts for `effects.files.snapshot_retention` (7 days) from when it was set, or until the
gateway restarts, whichever comes first.

### Check: uncaptured
Counts the times `claude` ran while the gateway was down. Those runs went straight to the
provider, so nothing was captured. The `claude` function writes one line (the time) to
`~/.local/state/llm-gateway/uncaptured-runs` each time this happens, or to
`$XDG_STATE_HOME/llm-gateway/uncaptured-runs` if you set `XDG_STATE_HOME` when you installed.
`gateway install` picks that path once and gives the same one to the `claude` function, the
login service and doctor, so they always agree.

When the gateway is up, doctor counts the runs since it last started. When it is down, doctor
counts every line in the file and says so. **Pass** at 0, **warn** above 0. **Fix:** keep the
gateway running (see the Login service check).

An install made before this check existed has no path, so doctor skips the check. Run
`gateway install` again to get it. The file only grows by one short line per missed run.
`gateway uninstall` keeps it, like the startup-error record next to it.

### Check: settings
`~/.config/llm-gateway/claude-settings.json` exists and matches what your current config
produces: doctor builds the document the way `gateway install` does (with the sandbox part
on only when its prerequisites pass) and compares the two as JSON values, so key order and
whitespace do not matter. It fails when the file lacks something the config gives, or holds
a proxy variable or sandbox setting of the gateway's that the config no longer gives, and
names the first one, such as `HTTPS_PROXY is http://127.0.0.1:7198, the config gives none`
after you turned network effects or capture off, or moved `http_proxy_addr`. Keys you add
yourself (a permission, a model, an extra env variable, the `allowAllUnixSockets` line of
the Ubuntu 24.04 workaround) are ignored, and their values are never printed. With a config
that does not load, the check is skipped until you fix the config. **Fix:** `gateway
install` rewrites the gateway's part from your config, for example after you change
`listen_addr`. A file written by 1.1.0 or earlier has no
`sandbox.network.allowedDomains` entry, and doctor says so.

### Check: settings-hint
The settings file sets `CLAUDE_CODE_GATEWAY_HINT_HEADERS` to `1`, so Claude Code adds the
headers the gateway reads to label its own helper calls and subagents. **Pass** when it does;
**warn** when it is missing or set to another value, and the detail names it. A gap never
fails doctor: the calls are still recorded, only some of them may count under the wrong
agent. **Fix:** `gateway install` writes the value (an install made before this key
existed has none).

### Check: function
The `claude` function is in your shell's startup file, in the managed block, exactly once.
**Fail** when it is missing or defined twice; **warn** when it is hand-written. **Fix:**
`gateway install` (say yes to replacing a hand-written one).

### Check: launches
Whether the installed `claude` function tags each launch, so that a network connection goes to
its own session when several run at once
([how](clients/claude-code.md#one-settings-file-per-launch)). **Pass** when it does, or when
network effects are off and nothing needs a tag. **Warn** for a function from before this
version, or a hand-written one: everything works as before, but with two or more sessions at
once their connections are not tied to a session. **Fix:** `gateway install`, then open a new
terminal; a terminal that is already open keeps the old function. **Warn** also when the
function tags launches but the folder for their settings files,
`~/.local/state/llm-gateway/launches`, cannot be written, with the reason. Claude Code then
starts untagged, with one line saying so. **Fix:** make it a folder you own and can write.
Doctor reads the startup file, not the function an open terminal holds.

### Check: user-sandbox
Whether your own Claude Code settings turn its Bash sandbox on while `effects.network.sandbox`
is `false`. Claude Code joins your settings with the gateway's, so the sandbox then runs with a
network filter of its own: a command's request to a host you did not allow is blocked, and one
that gets through does not pass the gateway. **Warn** names the file: your user settings
(`~/.claude/settings.json`, or the folder in `CLAUDE_CONFIG_DIR`), the settings of the folder
doctor runs in or of your home folder (`.claude/settings.json`, `.claude/settings.local.json`,
which is where `/sandbox` writes), or your organization's `managed-settings.json`. **Fix:**
either set `effects.network.sandbox: true` and run `gateway install`, or turn the sandbox off
in the file named. With the first, sandboxed commands use the gateway's proxy, which lets every
host through and records it: Claude Code's own list of allowed hosts no longer applies. The
sandbox's limits on files stay. `gateway install` prints the same warning. Doctor does not see
a sandbox turned on in another project, or by a policy from an MDM profile or Anthropic's console.
If your organization sets `allowManagedDomainsOnly`, Claude Code takes neither the gateway's
proxy nor its allowed address, and only your administrator can add them. The hooks arrive
either way in all other cases ([why](clients/claude-code.md#the-sandbox-optional)).

### Check: identity
The program on the API address proves it is the gateway: doctor runs the check the `claude`
function runs (see [`gateway probe`](clients/claude-code.md#the-claude-shell-function)) with
the token file recorded at install. **Pass** when the answer is right. **Fail** shows the
reason `claude` would print: `gateway not answering`, `token file refused (…)` (missing, not
a regular file, not owned by you, readable by group or others, wrong size, or its folder not
owned by you or writable by group or others) or `identity check failed (…)` (wrong answer,
the gateway has no token, status `<code>`, unreadable answer). **Warn** for an install from
before the token. **Fix:** for a gateway that does not answer, the command that starts it
from the state the login service is in, the same as in [Check: service](#check-service):
`systemctl --user restart llm-gateway.service` on Linux; on macOS,
`launchctl kickstart -k gui/$(id -u)/dev.llm-gateway` for a loaded job, and
`launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/dev.llm-gateway.plist` for a job
launchd no longer knows (after `launchctl bootout`, or a restart of the Mac with the job
disabled); `gateway install` when the unit or plist is gone. For a refused token file (not
its folder), a wrong answer or a gateway with no token, restart the gateway (the same
commands); it writes a fresh private token. If the login service is not loaded but
something answers, that is a gateway started by hand: stop it, then load the service.
Otherwise `gateway install` restarts it, and another program may hold the port.

### Check: hooks
The hooks route answers on the API listener. **Fix:** start the gateway; a 404 means an old
gateway, so upgrade.

### Check: app-sessions
Whether Claude app sessions are recorded, and if so, whether the hooks are in your Claude
settings file and run the installed gateway. **Pass** and one plain line, not a warning, when
recording is off: `not recorded (off); to record them: gateway install --app-sessions`. **Pass**
when the hooks are there and point at the installed binary. **Fail** when the file is missing, is
not a regular file, is a link to nothing, cannot be read, or lacks hooks, or when the binary they
run is not there, and the detail says which. **Warn** when the config does not load, so the check
is not made. **Fix:** `gateway install`; if the file is not valid JSON, fix it first. The
settings file is described in [Claude app sessions](#claude-app-sessions).

### Check: app-version
The Claude Code version of the last app session the gateway saw, and the last version it was
tested with. It always passes: a newer version is not an error, the gateway reads on as long as it
understands the lines. Its detail says `none seen yet in an app session; last tested: <version>`
until a session is seen. The tested versions are in
[clients/claude-desktop.md](clients/claude-desktop.md).

### Check: store
The capture store is writable, with its size and the free disk. **Warn** under 1 GiB free,
or before the gateway's first start (it creates the store). It also warns while the store is being
upgraded, when an older gateway wrote it, or when its file is still to be made smaller; the words and
the fixes are in [reference.md](reference.md#the-store-during-an-upgrade).

**Older calls** is one more line, for the request bodies that are made smaller after an upgrade
to schema 10. It is never a failure. It says that the progress is unknown (the store is not upgraded
yet), that the work is going on, waiting (and why), not running now, or done, with the count of
bodies looked at. The words are the same as in `gateway storage`
([reference.md](reference.md#the-storage-command)).

### Check: leftover
An older install left over: a unit or plist install did not make, or a hand-written
`claude` function in any zsh or bash startup file. **Fix:** `gateway install` replaces the
one in your shell's file; remove one in another shell's file by hand.

### Check: state
`~/.config/llm-gateway/install-state.json` is readable. **Fix:** run `gateway install`: it
moves the broken file aside (to `install-state.json.broken-<UTC time>` beside it, never
deleted by install; `uninstall --purge` deletes it with the config folder) and rebuilds it. The plan, `--dry-run` and `--check` show the move first. The
rebuilt state owns the service file (it carries the "Managed by gateway install" mark), the
shell block, and a settings file identical to what install writes; any other settings file
is kept as a `.bak`. Anything only the old state knew is not restored automatically: earlier
`.bak` copies, a `claude` function install replaced, your own earlier service file. The
`.broken` copy and the `.bak` files are kept for you to restore by hand. `gateway uninstall` refuses while the file is unreadable and says to
install first.

## Paths

| What | Linux | macOS |
|---|---|---|
| Binary | `~/.local/bin/gateway` | `~/.local/bin/gateway` |
| Config | `~/.config/llm-gateway/config.yaml` | `~/.config/llm-gateway/config.yaml` |
| Claude Code settings | `~/.config/llm-gateway/claude-settings.json` | `~/.config/llm-gateway/claude-settings.json` |
| Install state | `~/.config/llm-gateway/install-state.json` | `~/.config/llm-gateway/install-state.json` |
| Captured data | `capture.dir`, which install sets to the service's folder: `$XDG_DATA_HOME/llm-gateway` from the service manager's environment, else `~/.local/share/llm-gateway` | the same |
| Login service | `~/.config/systemd/user/llm-gateway.service` | `~/Library/LaunchAgents/dev.llm-gateway.plist` |
| Logs | `journalctl --user -u llm-gateway.service` | `~/Library/Logs/llm-gateway/gateway.log` |
| Settings of running launches | `~/.local/state/llm-gateway/launches/` | `~/.local/state/llm-gateway/launches/` |
| Shell function | `~/.zshrc` (or `$ZDOTDIR/.zshrc`), `~/.bashrc` | `~/.zshrc` (or `$ZDOTDIR/.zshrc`), `~/.bash_profile` |
| UI | http://127.0.0.1:7199 | http://127.0.0.1:7199 |

## Known limits

- **Several sessions at once: some connections are not tied to a session.** The `claude` function tags
  each launch, so its connections go to its own session. Commands in Claude Code's sandbox and
  SOCKS connections carry no tag: they are linked only while exactly one session is active, and
  are not tied to a session otherwise
  ([details](what-gets-recorded.md#several-sessions-at-once)).

- **Node needs 22.21 or later, or 24 or later, for network effects.** The settings file
  sets `NODE_USE_ENV_PROXY=1`, so Node sends its calls through the gateway's proxy:
  `fetch` from Node 22.21 (22 line) or 24.0, and the `http`/`https` modules from 22.21 or
  24.5. Older Node ignores it: with the sandbox off
  its calls go direct and are not seen; with it on they fail with `ENOTFOUND`. Check with
  `node --version`. Install's summary says the same.

- **Loopback only in v1.** Every listener (the API on 7197, with the hooks and `/metrics`,
  the UI on 7199 and the proxies on 7198 and 7195) binds 127.0.0.0/8, `::1` or
  `localhost`. Any other address stops the gateway at start, and there is no override:
  v1 has no auth, and captures hold prompts and tool results as sent, secrets included.
  Remote access with auth is not planned for now ([roadmap](roadmap.md#not-now)).

## Troubleshooting

| Symptom | Cause | Fix |
|---|---|---|
| `claude` runs but nothing shows in the UI | the terminal predates the install, so the function is not defined | open a new terminal; `type claude` should say it is a shell function |
| Claude Code stops answering (connection errors) while it runs `gateway uninstall` | the session goes through the gateway, and uninstall stopped it | uninstall now warns and asks first; answer no and run it from a plain terminal. To recover a cut-off session: `gateway install` from another terminal, or `systemctl --user start llm-gateway` |
| The UI does not load right after install or a restart | the gateway is still starting (the UI serves as soon as it binds its port) | wait a few seconds, then reload; if it still fails, run `gateway doctor` |
| "llm-gateway: <reason>, starting plain Claude Code; run gateway doctor" | the reason says why: `gateway binary missing`, `gateway not answering` (stopped), `token file refused (…)` or `identity check failed (…)` (see [Check: identity](#check-identity)) | `gateway doctor`; for a stopped gateway `systemctl --user restart llm-gateway` or `launchctl kickstart -k gui/$(id -u)/dev.llm-gateway` |
| `install.sh: checksum mismatch` | a corrupted or tampered download | run it again; if it repeats, report it and do not install |
| `install.sh: the signature on SHA256SUMS does not verify …` or `… this release is not signed` | the checksums were changed, signed with another key, or the release has no `SHA256SUMS.sig` | do not install; report it. An old install.sh holds an old key, so after a key rotation fetch the current script |
| `install.sh: cannot verify the release signature: ssh-keygen …` | OpenSSH older than 8.1, or no ssh-keygen | update OpenSSH; or `LLM_GATEWAY_SKIP_SIGNATURE=1` to go on with the checksum alone |
| `install.sh: this release has no build for …` | an unsupported OS or CPU | build from source |
| "No terminal to answer questions on" | no terminal and no `/dev/tty` (CI, a container with no tty), and none of `--yes`, `--check`, `--dry-run` | run with `--yes` (and `--install-deps` to install dependencies), or with `--check` or `--dry-run` to look first |
| Preflight: a port held by another process | something else uses a port the config binds (7195, 7197, 7198, 7199 by default) | stop it, or move that listener in the config (for example `effects.network.http_proxy_addr: 127.0.0.1:7298`), then install again; preflight probes the new address |
| Preflight: a port held by an unknown process | neither `lsof` nor `ss` is on PATH, so the owner cannot be named, and the port does not answer as this gateway (a running gateway is found by its health routes and counts as free) | put `/usr/sbin` (macOS) or `/usr/bin` back on PATH to see the owner, then stop it, or move the listener in the config, and install again |
| Preflight: no systemd user session | a container, WSL or a minimal distro | `--no-service`, then start the gateway by hand |
| The gateway stops when you log out (Linux) | lingering is off | `loginctl enable-linger $USER` |
| Bash commands fail with `apply-seccomp: … nested userns is capability-restricted` | Claude Code's sandbox on Ubuntu 24.04+ | see [Check: apparmor](#check-apparmor); or set `effects.network.sandbox: false` and run `gateway install` |
| `claude` is defined twice | a hand-written function beside the managed block | `gateway install`, and say yes to replacing it |
| The gateway won't start, or doctor and install stop, with `listen_addr "0.0.0.0:7197": not loopback: v1 has no auth, and captures hold prompts and secrets as sent; use 127.0.0.1, ::1 or localhost` (or the same for `ui.listen_addr` or an `effects.network` proxy address) | a listener is set to a host other than loopback: `0.0.0.0`, `::`, an empty host, a LAN IP or a hostname. v1 refuses it, with no override, because anyone who can reach the port could read every capture | set the key named in the message to a `127.0.0.1` address (or `::1`, `localhost`) in `~/.config/llm-gateway/config.yaml`, or unset the `GATEWAY_*` env var that sets it, then `gateway doctor`. To use the gateway from another machine, tunnel to it (`ssh -L 7197:127.0.0.1:7197 <host>`) |
| `gateway: command not found` (Linux) | `~/.local/bin` is not on PATH | add `export PATH="$HOME/.local/bin:$PATH"` to your startup file, or run `~/.local/bin/gateway install` (it adds the line to your shell's startup file), then open a new terminal |
| The UI shows "capture degraded: N lost since start"; doctor warns Capture health | the gateway dropped or could not store capture data since it started; the reason names which | see the counters in [Capture health](observability.md#capture-health); fix the cause (space, permissions, queue sizes), then restart the gateway to clear the count |
| A message shows `[content unavailable]` | its blob file under `capture.dir/blobs` is missing or unreadable, or could not be written | check permissions and free space of `capture.dir`; the rest of the session is unaffected |
| `gateway install` says the disk has too little free space for the store upgrade | the store's disk is too full for the upgrade; nothing was stopped or changed | free some space, then run `gateway install` again ([Upgrading the store](#upgrading-the-store)) |
| `gateway install` says the store could not be upgraded, and the gateway from before runs again | the upgrade stopped with the reason it names; the store is as it was | fix the reason, then run `gateway install` again ([Upgrading the store](#upgrading-the-store)) |
| Doctor's Store line says the file is not smaller yet | the upgrade is done, but making the file smaller did not finish (a full disk, or a stop) | free disk space if doctor asks for it, then restart the gateway ([Upgrading the store](#upgrading-the-store)) |

## Releases

For maintainers: `make dist` builds what install.sh downloads, and a release publishes
exactly these files: `llm-gateway_<version>_<os>_<arch>.tar.gz` for linux and darwin on
amd64 and arm64, each holding `gateway`, and `SHA256SUMS`, plus `SHA256SUMS.sig`, the
signature the maintainer adds by running `make dist-sign` after `make dist` (it signs with
`~/.ssh/llm-gateway-release`, or `SIGNING_KEY=<path>`, and checks the result against the key
install.sh embeds). `<version>` is the tag without its `v`. The steps before every release are in [the release checklist](release-checklist.md).

### Testing

To try install.sh before a release exists, point it at a local copy of one.
`LLM_GATEWAY_BASE_URL` is for tests only. It points install.sh at a folder that holds
`SHA256SUMS`, `SHA256SUMS.sig` and the archives. It never skips the signature check
against the embedded key: only `LLM_GATEWAY_SKIP_SIGNATURE=1` does, and only when
`ssh-keygen -Y verify` is missing. So sign the local release with the release key first:

```sh
make dist
make dist-sign
(cd dist && python3 -m http.server 8765 --bind 127.0.0.1) &
cat install.sh | LLM_GATEWAY_BASE_URL=http://127.0.0.1:8765 sh -s -- --dry-run
```

Nothing swaps the key: to try it with your own, run a copy of install.sh whose
`RELEASE_KEY` line holds your public key, as the tests do.
