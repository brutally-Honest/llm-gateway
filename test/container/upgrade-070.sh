#!/usr/bin/env bash
# test/container/upgrade-070.sh: the upgrade path of spec 070, run in the 053 test container.
#
# What it proves, in a disposable Ubuntu 24.04 container with systemd (see
# docs/manual-checks/053-container.md):
#   1. install.sh 1.1.0 --yes installs the released v1.1.0 the way a user does; install.sh
#      itself checks the release signature and the archive checksum.
#   2. Made-up Claude Code traffic (hooks, and one model call sent with curl to the gateway)
#      makes a session on v1.1.0. The upstream is a tiny fake inside the container: no real
#      key, no real Claude, no network to Anthropic.
#   3. `gateway install --yes` of the binary given as the argument upgrades that install in
#      place, and doctor is green afterwards.
#   4. The old session still opens through the UI API and through `gateway export`.
#   5. A second `gateway install --yes` restarts nothing: same service MainPID and start time.
#   6. Sessions made after the upgrade are captured (view, tool hook, export).
#   7. `gateway uninstall --yes --purge` leaves no file and no user service behind. The
#      binary stays by design; it is then removed by hand, as the docs say. After that only
#      empty folders every program shares (~/.config, ~/.local and the like) may be left:
#      uninstall does not remove them, since they are not the gateway's. They are printed.
#
# Every check prints one PASS or FAIL line, and the inventories (the home's files and folders,
# the shell marker lines and the user services, before and after the purge) are printed too.
# Command output goes to the log file, whose path is printed before the last line. The last line
# is PASS or FAIL; the exit status is 0 only when every check passed.
#
# Run from the repository root, on the branch under test:
#   mkdir -p "$TMPDIR/gw070" && go build -o "$TMPDIR/gw070/gateway" ./cmd/gateway
#   test/container/upgrade-070.sh "$TMPDIR/gw070/gateway"
#
# Needs docker and network (the GitHub release v1.1.0, and the Ubuntu packages the image
# installs). It mounts nothing from the host, publishes no port, and copies in only the
# binary, this checkout's install.sh and its own helper files. It removes its own container
# and its own temporary folder on exit, and leaves the image in the local cache.
set -euo pipefail

if [ "$#" -ne 1 ]; then
	echo "usage: $0 <path to the built gateway binary>" >&2
	exit 2
fi
if [ ! -f "$1" ] || [ ! -x "$1" ]; then
	echo "not an executable file: $1" >&2
	exit 2
fi
bin=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
install_sh=$(cd "$here/../.." && pwd)/install.sh
if [ ! -f "$install_sh" ]; then
	echo "no install.sh next to test/container: $install_sh" >&2
	exit 2
fi
if ! command -v docker >/dev/null 2>&1; then
	echo "docker is needed" >&2
	exit 2
fi

readonly IMAGE=llmgw-070-upgrade
readonly NAME=llmgw-070-upgrade-$$
readonly GW=/home/gw/.local/bin/gateway
readonly CFG=/home/gw/.config/llm-gateway/config.yaml
readonly OLD_SID=3f9a0c41-7b2e-4d10-9c1a-0000000000a1
readonly NEW_SID=3f9a0c41-7b2e-4d10-9c1a-0000000000b2
readonly OLD_MARK=MADE-UP-OLD-070
readonly NEW_MARK=MADE-UP-NEW-070
# The files, links and folders of the home as "type path" lines (d, f or l), sorted; our own
# staging files are left out.
readonly FIND='find /home/gw -mindepth 1 \( -path /home/gw/070-helpers -o -path /home/gw/gateway-new -o -path /home/gw/install.sh \) -prune -o -printf "%y %p\n" | LC_ALL=C sort'

work=$(mktemp -d "${TMPDIR:-/tmp}/llmgw-070.XXXXXX")
log=${UPGRADE_070_LOG:-$(mktemp "${TMPDIR:-/tmp}/upgrade-070.XXXXXX.log")}
: >"$log"
failures=0
checks=0

cleanup() {
	local rc=$?
	# Only the container this run started: its name carries this run's pid.
	if docker container inspect "$NAME" >/dev/null 2>&1; then
		docker rm -f "$NAME" >/dev/null 2>&1 || true
	fi
	rm -rf "$work"
	exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

say() { # a line for the terminal and the log
	printf '%s\n' "$*" | tee -a "$log"
}

die() { # a setup step failed: nothing after it can be trusted
	printf 'log: %s\n' "$log"
	printf 'FAIL setup: %s\n' "$*"
	exit 1
}

finish() { # prints the last line; returns 0 only when every check passed
	printf 'log: %s\n' "$log"
	if [ "$failures" -eq 0 ]; then
		printf 'PASS upgrade-070: all %s checks passed\n' "$checks"
		return 0
	fi
	printf 'FAIL upgrade-070: %s of %s checks failed\n' "$failures" "$checks"
	return 1
}

check() { # name command...: PASS when the command exits 0; its output goes to the log only
	local name=$1 rc=0
	shift
	checks=$((checks + 1))
	printf '\n### %s\n$ %s\n' "$name" "$*" >>"$log"
	"$@" >>"$log" 2>&1 || rc=$?
	if [ "$rc" -eq 0 ]; then
		printf 'PASS %s\n' "$name"
	else
		printf 'FAIL %s (exit %s)\n' "$name" "$rc"
		failures=$((failures + 1))
	fi
	return 0
}

retry() { # tries command...: runs the command once a second until it exits 0
	local n=$1 i
	shift
	for ((i = 0; i < n; i++)); do
		if "$@"; then
			return 0
		fi
		sleep 1
	done
	return 1
}

# gwx runs a command in the container as the gw user, with its systemd user session.
gwx() {
	docker exec -u gw -w /home/gw \
		-e HOME=/home/gw -e SHELL=/usr/bin/zsh -e XDG_RUNTIME_DIR=/run/user/2000 \
		-e DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/2000/bus \
		-e PATH=/home/gw/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
		"$NAME" "$@"
}

# gwd is gwx for a command that keeps running in the background.
gwd() {
	docker exec -d -u gw -w /home/gw \
		-e HOME=/home/gw -e SHELL=/usr/bin/zsh -e XDG_RUNTIME_DIR=/run/user/2000 \
		-e DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/2000/bus \
		-e PATH=/home/gw/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
		"$NAME" "$@"
}

# dx runs a command in the container as root.
dx() {
	docker exec "$NAME" "$@"
}

svc_pid() {
	gwx systemctl --user show -p MainPID --value llm-gateway.service
}

svc_start() {
	gwx systemctl --user show -p ActiveEnterTimestampMonotonic --value llm-gateway.service
}

# same_service PID START: the service still has this main process and this start time.
same_service() {
	[ "$(svc_pid)" = "$1" ] && [ "$(svc_start)" = "$2" ]
}

# pid_moved PID: the service runs a different, live main process than PID.
pid_moved() {
	local now
	now=$(svc_pid)
	[ "$now" != "$1" ] && [ "$now" != 0 ]
}

systemd_up() {
	local st
	st=$(gwx systemctl --user is-system-running || true)
	case "$st" in
	running | degraded) ;;
	*) return 1 ;;
	esac
}

version_is_1_1_0() {
	gwx "$GW" --version | grep -F '1.1.0' >/dev/null
}

# has_text KEY MARKER: the UI API's view of the session with this session key holds MARKER.
has_text() {
	gwx python3 -I /home/gw/070-helpers/session.py view "$1" | grep -F -- "$2" >/dev/null
}

# export_has KEY MARKER: gateway export of that session holds MARKER.
export_has() {
	local id
	id=$(gwx python3 -I /home/gw/070-helpers/session.py id "$1") && [ -n "$id" ] &&
		gwx "$GW" export -config "$CFG" "$id" | grep -F -- "$2" >/dev/null
}

no_marker_in_zshrc() {
	[ "$(gwx sh -c 'grep -c llm-gateway /home/gw/.zshrc || true')" = 0 ]
}

# zshrc_as_before SHA: no marker line is left, and .zshrc has the checksum it had before install.
zshrc_as_before() {
	[ "$(gwx sha256sum /home/gw/.zshrc | cut -d ' ' -f 1)" = "$1" ] && no_marker_in_zshrc
}

no_service_left() {
	! gwx systemctl --user list-unit-files 'llm-gateway*' --no-legend | grep llm-gateway >/dev/null &&
		! gwx systemctl --user is-active --quiet llm-gateway.service &&
		! gwx test -e /home/gw/.config/systemd/user/llm-gateway.service
}

# snapshot LABEL: the home's file and folder list, kept on the host for comparisons.
snapshot() {
	gwx sh -c "$FIND" >"$work/$1.txt"
}

# show_inventory LABEL: what a purge must leave nothing of, printed and logged.
show_inventory() {
	say "inventory $1:"
	sed 's/^/  files: /' "$work/$1.txt" | tee -a "$log"
	say "  marker lines in ~/.zshrc: $(gwx sh -c 'grep -c llm-gateway /home/gw/.zshrc || true')"
	say "  user services:"
	# systemctl exits 1 when no unit is listed; that is an empty list here, not a failure.
	{ gwx systemctl --user list-unit-files 'llm-gateway*' --no-legend || true; } | sed 's/^/    /' | tee -a "$log"
}

# left_behind LABEL: the entries that are in the snapshot LABEL and were not there at the start.
left_behind() {
	LC_ALL=C comm -13 "$work/start.txt" "$work/$1.txt"
}

# files_left LABEL [keep-binary]: nothing new is a file or a link. With keep-binary, the gateway
# binary may be there (the docs keep it until it is removed by hand). Folders are not judged here.
files_left() {
	local line bad=0
	while IFS= read -r line; do
		case "$line" in
		"d "*) ;;
		"f $GW") [ "${2:-}" = keep-binary ] || { printf 'left behind: %s\n' "$line"; bad=1; } ;;
		*) printf 'left behind: %s\n' "$line"; bad=1 ;;
		esac
	done < <(left_behind "$1")
	[ "$bad" -eq 0 ]
}

# The folders any program may make and share. One of them left empty is not the gateway's.
readonly SHARED=' /home/gw/.config /home/gw/.config/systemd /home/gw/.config/systemd/user /home/gw/.local /home/gw/.local/bin /home/gw/.local/share /home/gw/.local/state '

# only_shared_left LABEL: nothing new but shared folders. Any file or link inside one, or any
# other folder, is an entry of its own and fails.
only_shared_left() {
	local line bad=0
	while IFS= read -r line; do
		if [[ $line == "d "* && $SHARED == *" ${line#d } "* ]]; then
			continue
		fi
		printf 'left behind: %s\n' "$line"
		bad=1
	done < <(left_behind "$1")
	[ "$bad" -eq 0 ]
}

# --- the image and the helpers, written here and copied into the container ---------------

mkdir "$work/helpers"
cat >"$work/Dockerfile" <<'EOF'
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

# The fake upstream: answers every POST with one fixed message, as the Messages API does.
cat >"$work/helpers/fake-upstream.py" <<'EOF'
# Made-up test upstream (test/container/upgrade-070.sh): every POST gets one fixed reply.
import http.server
import json
import sys

REPLY = {
    "id": "msg_made_up_070",
    "type": "message",
    "role": "assistant",
    "model": "claude-fake-1",
    "content": [{"type": "text", "text": "A made-up reply from the test upstream."}],
    "stop_reason": "end_turn",
    "stop_sequence": None,
    "usage": {"input_tokens": 12, "output_tokens": 9},
}


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def do_POST(self):
        self.rfile.read(int(self.headers.get("Content-Length") or 0))
        body = json.dumps(REPLY).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, fmt, *args):
        pass


http.server.ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), Handler).serve_forever()
EOF

# One session of made-up traffic: its hooks, and one model call that must answer 200.
cat >"$work/helpers/drive.sh" <<'EOF'
#!/bin/sh
# Made-up test helper (test/container/upgrade-070.sh): one Claude Code session of made-up
# traffic through the gateway. Usage: drive.sh <session key> <marker>. Exits 0 only when the
# model call answers 200.
set -eu
sid=$1
marker=$2
settings=$HOME/.config/llm-gateway/claude-settings.json
base=$(python3 -I -c 'import json, sys; s = json.load(open(sys.argv[1])); print(s["env"]["ANTHROPIC_BASE_URL"])' "$settings")
hooks=$(python3 -I -c 'import json, sys; s = json.load(open(sys.argv[1])); print(s["hooks"]["Stop"][0]["hooks"][0]["url"])' "$settings")

hook() { # event name, then extra JSON fields, each starting with a comma
	curl -sS -o /dev/null -w "hook $1 %{http_code}\n" \
		-H 'Content-Type: application/json' \
		--data-binary "{\"session_id\":\"$sid\",\"cwd\":\"/home/gw/made-up-project\",\"hook_event_name\":\"$1\"$2}" \
		"$hooks"
}

hook SessionStart ""
hook UserPromptSubmit ",\"prompt\":\"$marker asks for a made-up summary\""
code=$(curl -sS -o /dev/null -w '%{http_code}' \
	-H 'Content-Type: application/json' \
	-H 'anthropic-version: 2023-06-01' \
	-H 'User-Agent: claude-cli/2.1.358 (external, cli)' \
	-H "X-Claude-Code-Session-Id: $sid" \
	--data-binary "{\"model\":\"claude-fake-1\",\"max_tokens\":64,\"messages\":[{\"role\":\"user\",\"content\":\"$marker asks for a made-up summary\"}]}" \
	"$base/v1/messages")
echo "model call $code"
[ "$code" = 200 ]
hook PreToolUse ",\"tool_name\":\"Bash\",\"tool_use_id\":\"toolu_$marker\",\"tool_input\":{\"command\":\"echo made-up\"}"
hook PostToolUse ",\"tool_name\":\"Bash\",\"tool_use_id\":\"toolu_$marker\",\"tool_input\":{\"command\":\"echo made-up\"},\"duration_ms\":12"
hook Stop ""
EOF

# session.py: finds a session by its session key in the UI API; "id" prints its store id,
# "view" prints its view.
cat >"$work/helpers/session.py" <<'EOF'
# Made-up test helper (test/container/upgrade-070.sh): finds a session by its session key in
# the UI API. Usage: session.py id|view <session key>. Exits 3 when it is not captured.
import json
import sys
import urllib.parse
import urllib.request

mode, key = sys.argv[1], sys.argv[2]
BASE = "http://127.0.0.1:7199"


def get(path):
    with urllib.request.urlopen(BASE + path, timeout=20) as r:
        return r.read()


def ids(node):
    if isinstance(node, dict):
        if node.get("session_key") == key and "id" in node:
            yield node["id"]
        for v in node.values():
            yield from ids(v)
    elif isinstance(node, list):
        for v in node:
            yield from ids(v)


found = next(ids(json.loads(get("/api/sessions"))), None)
if found is None:
    sys.exit(3)
if mode == "id":
    print(found)
else:
    sys.stdout.buffer.write(get("/api/sessions/" + urllib.parse.quote(found, safe="") + "/view"))
EOF

# --- the container -----------------------------------------------------------------------

say "== build the image $IMAGE (the 053 Dockerfile)"
docker build -t "$IMAGE" "$work" >>"$log" 2>&1 || die "docker build failed; see the log"

say "== start the container $NAME (no mounts, no published ports)"
docker run -d --name "$NAME" --privileged --cgroupns=host "$IMAGE" >>"$log" 2>&1 ||
	die "cannot start the container"
retry 60 dx loginctl enable-linger gw >>"$log" 2>&1 || die "systemd did not come up"
retry 60 dx test -S /run/user/2000/bus || die "the user bus did not come up"

docker cp "$bin" "$NAME:/home/gw/gateway-new" >>"$log" 2>&1 || die "cannot copy the binary"
docker cp "$install_sh" "$NAME:/home/gw/install.sh" >>"$log" 2>&1 || die "cannot copy install.sh"
docker cp "$work/helpers" "$NAME:/home/gw/070-helpers" >>"$log" 2>&1 || die "cannot copy the helpers"
dx chown -R gw:gw /home/gw/gateway-new /home/gw/install.sh /home/gw/070-helpers >>"$log" 2>&1 ||
	die "cannot change the owner of the staged files"
dx chmod 755 /home/gw/gateway-new >>"$log" 2>&1 || die "cannot make the binary executable"

# The fake upstream stands where api.anthropic.com would be, inside the container only.
gwd python3 -I /home/gw/070-helpers/fake-upstream.py 18080 >>"$log" 2>&1 ||
	die "cannot start the fake upstream"

snapshot start
zsh_start=$(gwx sha256sum /home/gw/.zshrc | cut -d ' ' -f 1) || die "cannot read .zshrc"

# --- v1.1.0, a session on it, the upgrade ------------------------------------------------

say "== the release, a session on it, then the upgrade"
check "the user systemd session is up" systemd_up
check "install.sh 1.1.0 --yes installs the released v1.1.0" gwx sh /home/gw/install.sh 1.1.0 --yes
check "the installed gateway reports 1.1.0" version_is_1_1_0

# Point the upstream at the fake: install's config has no upstreams block (the default is
# api.anthropic.com), so the block is appended to the file install wrote, which is the user's
# from then on. Then restart the service so it reads the file.
gwx sh -c 'printf "upstreams:\n  anthropic:\n    base_url: http://127.0.0.1:18080\n" >>/home/gw/.config/llm-gateway/config.yaml' >>"$log" 2>&1 ||
	die "cannot append the upstream to config.yaml"
if [ "$(gwx grep -c '^upstreams:$' "$CFG" || true)" != 1 ] || ! gwx grep -q '^    base_url: http://127.0.0.1:18080$' "$CFG"; then
	gwx grep -n 'upstreams\|base_url' "$CFG" >>"$log" 2>&1 || true
	die "the upstream block did not land in config.yaml; the lines are in the log"
fi
gwx systemctl --user restart llm-gateway.service >>"$log" 2>&1 || die "cannot restart the service"

check "v1.1.0 doctor is green (up to 60 s, while the service starts)" retry 60 gwx "$GW" doctor
check "made-up session on v1.1.0 is answered and sent through its hooks" \
	gwx sh /home/gw/070-helpers/drive.sh "$OLD_SID" "$OLD_MARK"
check "the old session shows in the UI API on v1.1.0" retry 30 has_text "$OLD_SID" "$OLD_MARK"

pid_v110=$(svc_pid) || die "cannot read the service pid"
check "gateway install --yes of this build upgrades v1.1.0 in place" \
	gwx /home/gw/gateway-new install --yes
check "the installed gateway is this build (byte for byte)" gwx cmp "$GW" /home/gw/gateway-new
check "the upgrade restarted the service onto the new main process" pid_moved "$pid_v110"
check "doctor is green after the upgrade" gwx "$GW" doctor
check "the old session still opens in the UI API after the upgrade" has_text "$OLD_SID" "$OLD_MARK"
check "the old session exports with gateway export after the upgrade" export_has "$OLD_SID" "$OLD_MARK"

say "== a second install, and sessions after the upgrade"
pid_2=$(svc_pid) || die "cannot read the service pid"
start_2=$(svc_start) || die "cannot read the service start time"
check "a second gateway install --yes exits 0" gwx "$GW" install --yes
check "the second install restarts nothing: same MainPID and start time" same_service "$pid_2" "$start_2"
check "doctor is green after the second install" gwx "$GW" doctor
check "made-up session after the upgrade is answered and sent through its hooks" \
	gwx sh /home/gw/070-helpers/drive.sh "$NEW_SID" "$NEW_MARK"
check "the new session is captured: its prompt shows in the UI API" retry 30 has_text "$NEW_SID" "$NEW_MARK"
check "the new session is captured: its tool hook shows in the UI API" retry 30 has_text "$NEW_SID" "echo made-up"
check "the new session exports with gateway export" retry 30 export_has "$NEW_SID" "$NEW_MARK"

# --- the purge ---------------------------------------------------------------------------

say "== uninstall --purge, then what is left"
snapshot before-purge
show_inventory before-purge
check "gateway uninstall --yes --purge exits 0" gwx "$GW" uninstall --yes --purge
snapshot after-purge
show_inventory after-purge
check "no marker line is left in ~/.zshrc, and the file is as before install" zshrc_as_before "$zsh_start"
check "no llm-gateway user service or unit file is left" no_service_left
check "uninstall --purge leaves no file behind, the gateway binary aside (kept by design)" \
	files_left after-purge keep-binary

say "== the binary removed by hand, as the docs say"
gwx rm -f "$GW" >>"$log" 2>&1 || die "cannot remove the binary"
snapshot after-rm
say "empty shared folders that were not there before install:"
left_behind after-rm | sed -n 's/^d /  /p' | tee -a "$log"
check "with the binary removed by hand, only empty shared folders are left" only_shared_left after-rm

finish
