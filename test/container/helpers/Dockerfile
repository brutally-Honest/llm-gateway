# The image of docs/manual-checks/053-container.md, for the scripts in test/container.
FROM ubuntu:24.04
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
      systemd systemd-sysv dbus-user-session zsh curl ca-certificates tar \
      openssh-client python3 git iproute2 lsof sudo less bubblewrap socat \
    && rm -rf /var/lib/apt/lists/*
RUN userdel -r ubuntu 2>/dev/null || true; \
    useradd -m -u 2000 -s /usr/bin/zsh gw && touch /home/gw/.zshrc && chown gw:gw /home/gw/.zshrc && \
    mkdir -p /var/lib/systemd/linger && touch /var/lib/systemd/linger/gw
RUN printf '#!/bin/sh\nif [ "$1" = --version ]; then echo "2.1.358 (Claude Code)"; exit 0; fi\necho "claude stub: $*"\nexit "${CLAUDE_STUB_EXIT:-0}"\n' > /usr/local/bin/claude && chmod 755 /usr/local/bin/claude
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
