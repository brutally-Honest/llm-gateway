# 053: re-checks for findings F1-F10

Covers the findings of the 2026-12-07 run, recorded in `053-install-look.md`,
`053-claude-function.md` and `053-service-and-state.md`, and the follow-ups F9 (the shell diff)
and F10 (the version form). Each section is copy-paste: commands,
Expected, and an empty Seen line.

Status: **run 2026-12-07** (a fresh container from this branch at `baf0291`, the release
rebuilt and signed). Every check passed.

Setup: `053-container.md` steps 1-7, rebuilt from this branch: `make build`,
`make dist VERSION=v0.9.9-test`, then `make dist-sign` by hand on the host, and a fresh
container (the image now has bubblewrap and socat). Commands run inside the container as gw
unless they say "Host:". Reset means step 7 of `053-container.md`. Do the sections in order:
F3 runs with the tools F1 moved away, and moves them back at its end.

## F1. `--yes` never asks the offers and never touches /dev/tty

Host:

```sh
docker exec llmgw-053 sh -c 'mv /usr/bin/bwrap /usr/bin/bwrap.off; mv /usr/bin/socat /usr/bin/socat.off'
```

Inside, after a reset:

```sh
setsid -w sh -c 'cat ~/install.sh | LLM_GATEWAY_BASE_URL=http://127.0.0.1:8765 sh -s -- --yes' </dev/null; echo "exit $?"
```

Expected:
- No `Run it now?` and no `(no terminal: no)`.
- One line: `Offers to install bwrap, socat skipped (--yes). Run gateway install --yes
  --install-deps to install them, or gateway install to be asked.` (wrapped).
- It finishes with the Installed box and `exit 0`.

Leave bwrap and socat moved; F3 needs that.

Seen: 2026-12-07, pass: no offer asked, the skip line, the Installed box, `exit 0`.

## F2. The version has no leading v

After a reset:

```sh
cat ~/install.sh | LLM_GATEWAY_BASE_URL=http://127.0.0.1:8765 sh -s -- --yes | tee /tmp/f2.txt | grep -n '0\.9\.9-test'; grep -c 'v0\.9\.9' /tmp/f2.txt
```

Then the direct run, on the installed binary:

```sh
~/.local/bin/gateway install --yes | grep -n 'installer ·\|Version'
```

Expected:
- Step 3 reads `Downloading 0.9.9-test …` and the Installed box `Version 0.9.9-test`.
- The count is `0`: no `v0.9.9` anywhere in the output.
- The direct run prints the banner `llm-gateway installer · 0.9.9-test` and
  `Version 0.9.9-test (unchanged)`.

Seen: 2026-12-07, pass: `0.9.9-test` in step 3, the box and the direct run;
0 matches for `v0.9.9`.

## F3. The sandbox consequence is said once

With bwrap and socat still moved away (F1):

```sh
~/.local/bin/gateway install --check | sed -n '/^Preflight/,/^Environment/p'; ~/.local/bin/gateway install --check | grep -c -i 'no sandbox\|unsandboxed'
```

Expected:
- The bwrap row has `→ Claude Code's Bash sandbox runs commands in it`.
- The socat row has `→ Claude Code's Bash sandbox relays its network through it`.
- The AppArmor row, if restricted (an Ubuntu host kernel), has `→ the restriction stops bwrap
  until it has a profile`.
- Once, after the table: `→ Until bwrap, socat and AppArmor (bwrap) all pass, Claude Code runs
  Bash unsandboxed: its traffic that ignores HTTPS_PROXY is not seen.`
- The count is `1`.

Then, Host, put the tools back:

```sh
docker exec llmgw-053 sh -c 'mv /usr/bin/bwrap.off /usr/bin/bwrap; mv /usr/bin/socat.off /usr/bin/socat'
```

Seen: 2026-12-07, pass: each row gives its own cause, one consequence line after the table,
count `1`.

## F4. Uninstall's shell row has no diff

Installed (`~/gateway install --yes` after a reset), then:

```sh
~/.local/bin/gateway uninstall
```

Answer `n`.

Expected:
- One row `shell    ~/.zshrc: removes the claude function (15 lines)`, with one dim line
  under it: `see the lines: sed -n '/>>> llm-gateway/,/<<< llm-gateway/p' ~/.zshrc`. At
  uninstall's indent that is 81 columns, so `see the lines:` and the command may wrap onto two
  lines; the command itself is never broken.
- No line from the block starting with `-` or `+`, and no `@@`.

Seen: 2026-12-07, pass: one row, the `sed` hint on its own line, no diff.

## F5. The purge question wraps within 80 columns

Installed, then:

```sh
~/.local/bin/gateway uninstall --yes --purge | sed -n '/Purge deletes/,/Delete them/p' | awk '{ print length($0) }'
```

Then reinstall:

```sh
~/gateway install --yes >/dev/null
```

Expected: every printed length is 80 or less (awk counts bytes; the paths are ASCII, so a
line holding `~` is fine). The text reads `Purge deletes … of captured data in
~/.local/share/llm-gateway, the config in ~/.config/llm-gateway and the state in
~/.local/state/llm-gateway. This cannot be undone.` and the last line starts
`Delete them? yes (--yes)`.

Seen: 2026-12-07, pass: lengths 75, 76, 22, 24.

## F6. Doctor says how to fix a refused token

Installed. A token readable by others:

```sh
chmod 644 ~/.local/state/llm-gateway/gateway-token; ~/.local/bin/gateway doctor | grep -A2 'Gateway identity'; systemctl --user restart llm-gateway.service
```

A token the gateway does not hold:

```sh
head -c 32 /dev/urandom > ~/.local/state/llm-gateway/gateway-token; chmod 600 ~/.local/state/llm-gateway/gateway-token; ~/.local/bin/gateway doctor | grep -A2 'Gateway identity'; systemctl --user restart llm-gateway.service
```

Then, after each restart:

```sh
~/.local/bin/gateway doctor | grep 'Gateway identity'; stat -c %a ~/.local/state/llm-gateway/gateway-token
```

Expected:
- Under the row, `fix: restart the gateway (systemctl --user restart llm-gateway.service); it
  writes a fresh private token`, for both cases.
- After the restart the identity row passes and `stat` prints `600`.

Seen: 2026-12-07, pass: the restart fix for both cases; after each restart the identity
row passes and `stat` prints `600`.

## F7. A user key is never diff context (no change made)

By design the settings diff is taken over the keys install owns only, so a user key such as
`ANTHROPIC_API_KEY` is never diff context; this check confirms it, and nothing was changed for
F7.

Installed. Run the python edit of `053-claude-function.md` check 6:

```sh
python3 - <<'EOF'
import json, os
p = os.path.expanduser('~/.config/llm-gateway/claude-settings.json')
d = json.load(open(p))
d.setdefault('sandbox', {}).setdefault('network', {})['allowAllUnixSockets'] = True
d.setdefault('env', {})['FOO'] = 'bar'
d['env']['ANTHROPIC_API_KEY'] = 'sk-not-a-real-key'
d['env']['ANTHROPIC_BASE_URL'] = 'http://127.0.0.1:9999'
d = {k: d[k] for k in reversed(list(d))}
json.dump(d, open(p, 'w'), indent=4)
EOF
```

```sh
~/.local/bin/gateway install --dry-run | grep -c 'sk-not-a-real-key\|ANTHROPIC_API_KEY'
```

```sh
~/.local/bin/gateway install --yes | grep -c 'sk-not-a-real-key\|ANTHROPIC_API_KEY'
```

For uninstall, `printf 'n\n' | …` would not work, because the question reads the terminal.
Run it on the terminal, answer `n`, and look:

```sh
~/.local/bin/gateway uninstall
```

Expected: `0` from each of the two counts, and neither `sk-not-a-real-key` nor
`ANTHROPIC_API_KEY` anywhere in uninstall's output.

Seen: 2026-12-07, pass: `0`, `0`, and uninstall's output clean.

## F8. The closing line names what blocked

Reset, then install, and move the proxy port:

```sh
~/gateway install --yes >/dev/null
sed -i 's/^\( *http_proxy_addr:\).*/\1 127.0.0.1:7298/' ~/.config/llm-gateway/config.yaml && grep http_proxy_addr ~/.config/llm-gateway/config.yaml
(python3 -m http.server 7298 --bind 127.0.0.1 >/dev/null 2>&1 &) ; sleep 1
~/.local/bin/gateway install --check; echo "exit $?"
~/.local/bin/gateway install --yes; echo "exit $?"
```

Expected:
- `--check` ends `Not ready: a port the gateway needs is busy.`, with no mention of offers.
- install ends `Stopped: a port the gateway needs is busy. Nothing was written.`
- Both exit `1`.

Clean up, then reset:

```sh
pkill -f 'http.server 7298'
```

A missing client instead. Host:

```sh
docker exec llmgw-053 mv /usr/local/bin/claude /usr/local/bin/claude.off
```

Inside, after a reset:

```sh
~/gateway install --check > /tmp/f8.txt; echo "exit $?"; tail -2 /tmp/f8.txt
```

Expected: the last lines read `Not ready: a required dependency is missing (Claude Code).
`gateway install` offers to install Claude Code.`, after `exit 1`.

Host, put it back:

```sh
docker exec llmgw-053 mv /usr/local/bin/claude.off /usr/local/bin/claude
```

Seen: 2026-12-07, pass: the busy-port lines for `--check` and install; the missing Claude
Code named, `exit 1`.

## F9. The shell diff shows none of your lines

After a reset, put a secret right above the place the block goes, install, then one right
below the block and change a line inside it:

```sh
printf 'export A=1\nexport ANTHROPIC_API_KEY=sk-above-not-real\n' > ~/.zshrc
~/gateway install --dry-run | grep -c 'sk-above-not-real\|export A=1'
~/gateway install --yes >/dev/null
printf 'export OPENAI_API_KEY=sk-below-not-real\n' >> ~/.zshrc
sed -i '/^# >>> llm-gateway >>>$/a # an old line' ~/.zshrc
~/.local/bin/gateway install --dry-run | sed -n '/^--- ~\/.zshrc/,/^[^-+@ ]/p'
~/.local/bin/gateway install --dry-run | grep -c 'not-real\|export A=1'
```

Expected: `0`, then a diff of `~/.zshrc` whose lines are only the block's (`-# an old line`
with the markers and the block's own lines as context), then `0`. The secrets stay in the
file: `grep -c not-real ~/.zshrc` prints `2`.

Seen: 2026-12-07, pass: `0`; the diff holds only the block's lines; `0`; both secrets still in
`~/.zshrc`.

## F10. The version has no leading v everywhere it is printed

Installed from the release (`0.9.9-test`):

```sh
~/.local/bin/gateway --version
curl -s http://127.0.0.1:7197/metrics | grep "^gateway_build_info"
journalctl --user -u llm-gateway.service -o cat | grep "gateway started" | tail -1 | grep -o '"version":"[^"]*"'
~/.local/bin/gateway doctor | grep -i 'version'
```

Expected: `gateway 0.9.9-test`; `gateway_build_info{go_version="…",version="0.9.9-test"} 1`;
`"version":"0.9.9-test"`; doctor's `gateway on PATH` row says `(version 0.9.9-test)`. No
`v0.9.9` in any of them. `install-state.json` still records the raw build string:
`grep version ~/.config/llm-gateway/install-state.json` may show `v0.9.9-test`, and a
reinstall still reads `(unchanged)`.

Seen: 2026-12-07, pass: `--version`, `/metrics`, the startup log and doctor show `0.9.9-test`;
`install-state.json` keeps `v0.9.9-test`.

## Done

Reset (step 7 of `053-container.md`), then step 8 of `053-container.md`.
