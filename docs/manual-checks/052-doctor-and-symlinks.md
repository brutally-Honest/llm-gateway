# 052: doctor's new warnings and a symlinked shell file

Covers spec 052 items:
- #2: the stop limit follows `shutdown_timeout` (AC1, AC2)
- #10: doctor catches stale settings (AC6)
- #9: a symlinked `~/.zshrc` stays linked (AC10, E11)

Status: **run 2026-12-06**. These need a real service manager and a real shell, which the tests
fake. Fill in "Seen" with the date and the result when each is run.

## Setup

1. Use a throwaway user or a container (Ubuntu 24.04 with a systemd user session, or a
   spare macOS user). Never run these against your own home folder, config, service or
   capture store: install, uninstall and their `--purge` change files in HOME.
2. Build the branch: `make build`. Copy `bin/gateway` into the throwaway user's home.
3. As that user, run `./gateway install --yes` once, so there is a service and a settings
   file to check.
4. When done, run `./gateway uninstall --yes --purge` as that user, then delete the user or
   the container.

## Checks

Each check gives what to do, the expected result, then the result seen.

### 1. The stop limit follows shutdown_timeout (#2, AC1)

Set `shutdown_timeout: 20s` in `~/.config/llm-gateway/config.yaml` and run
`./gateway install --yes`. Then read the unit: `grep TimeoutStopSec
~/.config/systemd/user/llm-gateway.service` (on macOS:
`grep -A1 ExitTimeOut ~/Library/LaunchAgents/dev.llm-gateway.plist`).

Expected: `TimeoutStopSec=55` (`<integer>55</integer>` on macOS). With the default 10 s it
reads 35.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass. `TimeoutStopSec=55` with `shutdown_timeout: 20s`.

### 2. Doctor warns about a stop limit that is too short (#2, AC2)

Raise `shutdown_timeout` to `40s` in the config without reinstalling, then run
`./gateway doctor`.

Expected: a "Stop limit" row at warn level, reading "the service is stopped after 55 s,
but shutdown_timeout 40s needs 95 s: a slow stop is killed during the capture drain", with
the fix "run gateway install". After `./gateway install --yes` the row passes: "95 s, enough
for shutdown_timeout 40s".

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass. The row warned at 55 s against the 95 s needed, and passed after the reinstall.

### 3. A reinstall on macOS waits out a long stop (#2, review fix)

macOS only. With `shutdown_timeout: 20s`, start a long streaming `claude` request through
the gateway, then run `./gateway install --yes` while it streams.

Expected: install waits for launchd to remove the old job (up to the old limit plus 5 s)
and succeeds. No "launchd had not removed the old job" error, and the gateway is up
afterwards (`./gateway doctor` passes the service row).

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): not run. macOS only; moved to the release smoke test.

### 4. Doctor fails stale settings (#10, AC6)

Move the proxy in the config: `effects.network.http_proxy_addr: 127.0.0.1:7298`. Don't
reinstall. Run `./gateway doctor`.

Expected: the "Claude Code settings" row fails with "… differs from what this config and
machine give: HTTPS_PROXY is http://127.0.0.1:7198, the config gives
http://127.0.0.1:7298". The fix reads "run gateway install". After
`./gateway install --yes` the row passes.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass.

### 5. Doctor ignores keys you add yourself (#10, review fix)

Add `"allowAllUnixSockets": true` under `sandbox.network` in
`~/.config/llm-gateway/claude-settings.json`, and an extra `env` entry such as
`"FOO": "bar"`. Run `./gateway doctor`.

Expected: the settings row passes, and neither key is named in the output.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass. Doctor passes and neither key is named.

### 6. A symlinked ~/.zshrc stays linked (#9, AC10)

As the throwaway user, with zsh as the login shell:
`mkdir -p ~/dotfiles/zsh && mv ~/.zshrc ~/dotfiles/zsh/.zshrc && ln -s
dotfiles/zsh/.zshrc ~/.zshrc`. Run `./gateway install --yes`. Then run `ls -l ~/.zshrc`
and `grep -c llm-gateway ~/dotfiles/zsh/.zshrc`.

Expected: the plan shows `~/.zshrc (→ ~/dotfiles/zsh/.zshrc)`. `~/.zshrc` is still a link
to `dotfiles/zsh/.zshrc`, and the target holds the block. A new terminal has the
`claude` function. Then run `./gateway uninstall --yes`: the link is still a link and the
block is gone from the target.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass. The plan shows the arrow, `~/.zshrc` stays a link, the target holds the block and a new terminal loads the function. Uninstall removes the block and keeps the link.

### 7. A dangling link is refused, not replaced (#9, E11)

Point the link at a missing file: `ln -sf dotfiles/zsh/missing ~/.zshrc`. Run
`./gateway install --yes`.

Expected: install finishes. Under the features that are off, it says the `claude` function
was not added because `~/.zshrc` "is a link to a file that does not exist", and it prints
the block to add by hand. `~/.zshrc` is still the same dangling link.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass.
