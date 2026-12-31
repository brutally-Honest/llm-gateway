# 053: the test container

Every phase 4 manual check (`053-*.md`) runs in this container, never on your own machine:
install, uninstall and purge change files in HOME and start a login service.

Status: **run 2026-12-07** (used for every 053 check on 2026-12-06 and 2026-12-07).

The container is Ubuntu 24.04 with systemd as PID 1 and a user `gw` (uid 2000, zsh, lingering
on), so `systemctl --user` works as on a desktop. Claude Code is a stub that prints its
version and its arguments, so no login and no network to Anthropic is needed; the checks are
about install, the service and the shell function, not about model calls.

Run every host command from the repository root, on the branch under test.

## 1. Build the image (host)

```sh
mkdir -p /tmp/llmgw-053 && cat > /tmp/llmgw-053/Dockerfile <<'EOF'
FROM ubuntu:24.04
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
      systemd systemd-sysv dbus-user-session zsh curl ca-certificates tar \
      openssh-client python3 git iproute2 lsof sudo less bubblewrap socat \
    && rm -rf /var/lib/apt/lists/*
RUN userdel -r ubuntu 2>/dev/null || true; \
    useradd -m -u 2000 -s /usr/bin/zsh gw && touch /home/gw/.zshrc && chown gw:gw /home/gw/.zshrc && \
    mkdir -p /var/lib/systemd/linger && touch /var/lib/systemd/linger/gw
RUN printf '#!/bin/sh\nif [ "$1" = --version ]; then echo "2.1.329 (Claude Code)"; exit 0; fi\necho "claude stub: $*"\nexit "${CLAUDE_STUB_EXIT:-0}"\n' > /usr/local/bin/claude && chmod 755 /usr/local/bin/claude
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
EOF
docker build -t llmgw-053 /tmp/llmgw-053
```

`bubblewrap` and `socat` are in the image so the installer finds them and makes no sudo offer.

## 2. Build what goes in (host)

```sh
make build
make dist VERSION=v0.9.9-test
```

`bin/gateway` is the binary for the `./gateway install` checks; `dist/` is the release
install.sh downloads in the release smoke test (`docs/release-checklist.md`).

## 3. Sign the test release (host, by hand, with your real key)

install.sh trusts only the key embedded in it, so the local release must be signed with the
real release key. Run this yourself; it reads `~/.ssh/llm-gateway-release` and asks for its
passphrase:

```sh
make dist-sign
```

It prints `Signed …/dist/SHA256SUMS.sig and verified it with the release key in …/install.sh`.
If it says the signature does not verify, the key is not the one install.sh embeds: stop.

## 4. Start the container (host)

```sh
docker rm -f llmgw-053 2>/dev/null; docker run -d --name llmgw-053 --privileged --cgroupns=host -v /sys/fs/cgroup:/sys/fs/cgroup:rw llmgw-053
sleep 5
docker exec llmgw-053 loginctl enable-linger gw
docker exec llmgw-053 sh -c 'until [ -S /run/user/2000/bus ]; do sleep 1; done; echo user bus up'
docker cp bin/gateway llmgw-053:/home/gw/gateway
docker cp dist llmgw-053:/home/gw/dist
docker cp install.sh llmgw-053:/home/gw/install.sh
docker exec llmgw-053 chown -R gw:gw /home/gw/gateway /home/gw/dist /home/gw/install.sh
```

## 5. Enter it as gw (host)

```sh
docker exec -it -u gw -e SHELL=/usr/bin/zsh -e XDG_RUNTIME_DIR=/run/user/2000 -e DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/2000/bus -w /home/gw llmgw-053 zsh
```

Inside, check the user session works:

```sh
systemctl --user is-system-running
```

`running` or `degraded` is fine; an error about the bus means step 4's wait did not finish.

## 6. The local release server (host, after step 4)

Run this on the host. It starts the release server inside the container, in the background,
so step 5's shell stays free:

```sh
docker exec -d -u gw -w /home/gw/dist llmgw-053 python3 -m http.server 8765 --bind 127.0.0.1
```

## 7. Reset between checks (inside)

Each check says when to reset. This removes everything install made, then the binary:

```sh
~/.local/bin/gateway uninstall --yes --purge; rm -f ~/.local/bin/gateway; ls -A ~/.config ~/.local/state ~/.local/share 2>/dev/null
```

## 8. Done (host)

```sh
docker rm -f llmgw-053
```

## The upgrade run

`test/container/upgrade.sh <old version> <gateway binary>` runs this container by itself, in one
go: it installs the released old version with the curl line, makes a session of made-up traffic,
upgrades to the binary given with `gateway install`, turns app sessions on and off, and checks
doctor, the old and new sessions, a second install that restarts nothing, the way back to the old
version, and `uninstall --purge`. It starts and removes its own container (named
`llmgw-upgrade-<pid>`) and mounts nothing from the host. Run it from the repository root, on the
branch under test; the header of the script says what each check proves. It replaces
`upgrade-070.sh`, which upgraded v1.1.0.

`test/container/upgrade-check.sh <old version> <gateway binary>` does the same for
[upgrade-check.py](upgrade-check.py), the script that upgrades your own machines: it runs the script
once for each thing that can happen, from a full disk to Ctrl+C at each step.
