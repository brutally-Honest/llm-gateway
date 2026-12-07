# 053: the service, the ports and the state folder

Covers spec 053 #7, #8, #9, #10, #13, #14, #17, #18, #19, #20 and #21.

Status: **run 2026-12-07** (2026-12-06 and 2026-12-07, in the container of 053-container.md,
Claude Code stub). Findings F1-F8 are fixed on this branch; 053-recheck.md re-runs them.

Setup: `053-container.md` steps 1-5. Commands run inside the container as gw unless they say
"host". Each check starts from a reset (step 7), then `~/gateway install --yes`, unless it says
otherwise.

## 1. `--no-service` removes the service (#13)

```sh
~/gateway install --yes --no-service; systemctl --user is-enabled llm-gateway.service; ls ~/.config/systemd/user/; grep -c '"service"' ~/.config/llm-gateway/install-state.json
```

Expected: the Plan has `service  run  systemctl --user disable --now llm-gateway.service` and
`service  remove  ~/.config/systemd/user/llm-gateway.service`; Changes says the service was
removed; then `not-found` (or `disabled`), no `llm-gateway.service` in the listing, and `0`.
`Do by hand` prints the hand-start command on its own line.

Seen: 2026-12-07, pass: the disable --now and remove rows, not-found, the hand-start command.

## 2. The dry run prints the hand-start command (#14)

```sh
~/.local/bin/gateway install --no-service --dry-run | grep -A1 'Start the gateway'
```

Expected: `! Start the gateway (it won't start at login):` and, under it, the same
`~/.local/bin/gateway -config … -token-file …` command a real run prints.

Seen: 2026-12-07, pass.

## 3. Ports held by the running gateway, by pid (#7, #17)

```sh
~/.local/bin/gateway install --check | grep -A1 Ports; systemctl --user show -p MainPID --value llm-gateway.service
```

Expected: `held by the running gateway (pid N), reused`, N equal to the MainPID; the row never
says `free` for those ports.

Then on the host, take lsof and ss away, and check again inside:

```sh
docker exec llmgw-053 sh -c 'mv /usr/bin/lsof /usr/bin/lsof.off; mv /usr/bin/ss /usr/bin/ss.off'
```

```sh
~/.local/bin/gateway install --check | grep -A1 Ports
```

Expected: the same line, named from `/proc` with no tool. Put the tools back (host):

```sh
docker exec llmgw-053 sh -c 'mv /usr/bin/lsof.off /usr/bin/lsof; mv /usr/bin/ss.off /usr/bin/ss'
```

Seen: 2026-12-07, pass: the pid credited with lsof and ss, and from /proc without them.

## 4. Another program on a moved port (#7, #8)

```sh
sed -i 's/^\( *http_proxy_addr:\).*/\1 127.0.0.1:7298/' ~/.config/llm-gateway/config.yaml && grep http_proxy_addr ~/.config/llm-gateway/config.yaml
(python3 -m http.server 7298 --bind 127.0.0.1 >/dev/null 2>&1 &) ; sleep 1
~/.local/bin/gateway install --check; echo "exit $?"
```

Expected: the Ports row names `python3 (pid …)` on 7298 with the fix to stop that program or
move the listener, then the closing line `Not ready: a port the gateway needs is busy.` with
no mention of offers, and `exit 1`.

Clean up: `pkill -f 'http.server 7298'`, then reset.

Seen: 2026-12-07, pass: python3 named with its pid on 7298, the fix shown, exit 1. Found F8: the
closing line says a required dependency is missing and that install offers to install it, though
a busy port blocked. The appended effects block was a duplicate key (install always writes one);
the check now edits the line with sed.

## 5. curl is not required (#9)

Host:

```sh
docker exec llmgw-053 mv /usr/bin/curl /usr/bin/curl.off
```

Inside, after a reset:

```sh
~/gateway install --check; echo "exit $?"
```

Expected: no curl row, `Ready to install`, `exit 0`. Host, put it back:

```sh
docker exec llmgw-053 mv /usr/bin/curl.off /usr/bin/curl
```

Seen: 2026-12-07, pass: no curl row, Ready to install, exit 0.

## 6. The config backup said once (#18)

Reset, then:

```sh
mkdir -p ~/.config/llm-gateway && printf 'listen_addr: 127.0.0.1:7197\n' > ~/.config/llm-gateway/config.yaml && chmod 600 ~/.config/llm-gateway/config.yaml
~/gateway install --yes | sed -n '/^Notes/,/^Proceed\|Gateway answers/p' | grep -c '\.bak'
```

Expected: `1` (the Plan's config row); the note says only that `capture.dir` was added.

Seen: 2026-12-07, pass: the .bak said once, before Gateway answers.

## 7. Uninstall's lists (#10, #19, #20)

First make a run that the gateway did not capture:

```sh
systemctl --user stop llm-gateway.service; zsh -ic 'claude -p hi'; systemctl --user start llm-gateway.service
```

```sh
~/.local/bin/gateway uninstall; ls -A ~/.local/state/llm-gateway
```

Answer `n`.

Expected:
- Will remove: every path starts in the same column; a `token` row names
  `~/.local/state/llm-gateway/gateway-token`.
- The shell row is one row, `shell    ~/.zshrc: removes the claude function (15 lines)`, with one
  dim line under it, `see the lines: sed -n '/>>> llm-gateway/,/<<< llm-gateway/p' ~/.zshrc`
  (at uninstall's indent it is 81 columns, so `see the lines:` and the command may wrap onto
  two lines; the command itself is never broken). No diff.
- Will keep: `~/.local/state/llm-gateway/uncaptured-runs` and `dependencies found: Claude
  Code, git, bubblewrap, socat` (the image installs the last two), with no Docker or curl.

Then `~/.local/bin/gateway uninstall --yes` and `ls -A ~/.local/state/llm-gateway`: no
`gateway-token`, `uncaptured-runs` still there.

Seen: 2026-12-07, pass: one column, the token row; Will keep shows uncaptured-runs and only the
installed dependencies; after uninstall only uncaptured-runs is left. Found F4: uninstall's shell
row prints the full 15-line diff.

## 8. Purge removes the state folder (#21)

```sh
~/.local/bin/gateway uninstall --yes --purge; ls -A ~/.local/state 2>&1
```

Expected: the purge line names `~/.local/state/llm-gateway`; Will keep lists nothing from it;
afterwards the folder is gone. The purge confirmation reads `Purge deletes … of captured data in
~/.local/share/llm-gateway, the config in ~/.config/llm-gateway and the state in
~/.local/state/llm-gateway. This cannot be undone.` wrapped within 80 columns, then
`Delete them? yes (--yes)` on its own last line.

Then, after a reinstall, a foreign file:

```sh
~/gateway install --yes >/dev/null; touch ~/.local/state/llm-gateway/mine.txt; ~/.local/bin/gateway uninstall --yes --purge; ls -A ~/.local/state/llm-gateway
```

Expected: Will keep names the folder with `holds files the gateway did not make; delete it by
hand`; the listing shows `mine.txt` (and `uncaptured-runs` if present) but no `gateway-token`.

Seen: 2026-12-07, pass: purge removes the state folder; with mine.txt it keeps the folder and says
why. Found F5: the purge confirmation is one line of about 170 characters.
