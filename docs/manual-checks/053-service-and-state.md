# 053: the service, the ports and the state folder

Covers spec 053 #7, #8, #9, #10, #13, #14, #17, #18, #19, #20 and #21.

Status: **not run yet**. Fill in "Seen" with the date and the result.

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

Seen:

## 2. The dry run prints the hand-start command (#14)

```sh
~/.local/bin/gateway install --no-service --dry-run | grep -A1 'Start the gateway'
```

Expected: `! Start the gateway (it won't start at login):` and, under it, the same
`~/.local/bin/gateway -config … -token-file …` command a real run prints.

Seen:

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

Seen:

## 4. Another program on a moved port (#7, #8)

```sh
printf '\neffects:\n  network:\n    http_proxy_addr: 127.0.0.1:7298\n' >> ~/.config/llm-gateway/config.yaml
(python3 -m http.server 7298 --bind 127.0.0.1 >/dev/null 2>&1 &) ; sleep 1
~/.local/bin/gateway install --check; echo "exit $?"
```

Expected: the Ports row names `python3 (pid …)` on 7298 and the check stops with `exit 1` and
the fix to stop that program or move the listener. If the config already had an `effects:`
block, the gateway refuses the duplicate key instead: reset and run again.

Clean up: `pkill -f 'http.server 7298'`, then reset.

Seen:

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

Seen:

## 6. The config backup said once (#18)

Reset, then:

```sh
mkdir -p ~/.config/llm-gateway && printf 'listen_addr: 127.0.0.1:7197\n' > ~/.config/llm-gateway/config.yaml && chmod 600 ~/.config/llm-gateway/config.yaml
~/gateway install --yes | sed -n '/^Notes/,/^Proceed\|Gateway answers/p' | grep -c '\.bak'
```

Expected: `1` (the Plan's config row); the note says only that `capture.dir` was added.

Seen:

## 7. Uninstall's lists (#10, #19, #20)

```sh
~/.local/bin/gateway uninstall; ls -A ~/.local/state/llm-gateway
```

Answer `n`.

Expected:
- Will remove: every path starts in the same column; a `token` row names
  `~/.local/state/llm-gateway/gateway-token`.
- Will keep: `~/.local/state/llm-gateway/uncaptured-runs` (if a run missed the gateway; make
  one with check 2 of `053-claude-function.md`) and `dependencies found: Claude Code, git`,
  with no Docker, bubblewrap, socat or curl.

Then `~/.local/bin/gateway uninstall --yes` and `ls -A ~/.local/state/llm-gateway`: no
`gateway-token`, `uncaptured-runs` still there.

Seen:

## 8. Purge removes the state folder (#21)

```sh
~/.local/bin/gateway uninstall --yes --purge; ls -A ~/.local/state 2>&1
```

Expected: the purge line names `~/.local/state/llm-gateway`; Will keep lists nothing from it;
afterwards the folder is gone.

Then, after a reinstall, a foreign file:

```sh
~/gateway install --yes >/dev/null; touch ~/.local/state/llm-gateway/mine.txt; ~/.local/bin/gateway uninstall --yes --purge; ls -A ~/.local/state/llm-gateway
```

Expected: Will keep names the folder with `holds files the gateway did not make; delete it by
hand`; the listing shows `mine.txt` (and `uncaptured-runs` if present) but no `gateway-token`.

Seen:
