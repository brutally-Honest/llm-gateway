# test/container/lib.sh: what the scripts in this folder share. Sourced by them, never run.
#
# A script sets TITLE (its name in the last line) and then calls container_up. The container is
# the one of docs/manual-checks/053-container.md: Ubuntu 24.04 with systemd and the user gw. It
# mounts nothing from the host and publishes no port, and is removed when the script ends.
# shellcheck shell=bash disable=SC2034

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo=$(cd "$here/../.." && pwd)

readonly IMAGE=llmgw-upgrade
readonly NAME=llmgw-upgrade-$$
readonly GW=/home/gw/.local/bin/gateway
readonly CFG=/home/gw/.config/llm-gateway/config.yaml
readonly STORE=/home/gw/.local/share/llm-gateway
readonly STAGED=/home/gw/staged
readonly SETTINGS=/home/gw/.claude/settings.json

command -v docker >/dev/null 2>&1 || { echo "docker is needed" >&2; exit 2; }

work=$(mktemp -d "${TMPDIR:-/tmp}/llmgw-upgrade.XXXXXX")
log=${UPGRADE_LOG:-$(mktemp "${TMPDIR:-/tmp}/upgrade.XXXXXX.log")}
: >"$log"
failures=0
checks=0

cleanup() {
	local rc=$?
	# Only the container this run started: its name carries this run's pid.
	docker rm -fv "$NAME" >/dev/null 2>&1 || true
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
		printf 'PASS %s: all %s checks passed\n' "$TITLE" "$checks"
		return 0
	fi
	printf 'FAIL %s: %s of %s checks failed\n' "$TITLE" "$failures" "$checks"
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

as_gw=(-u gw -w /home/gw -e HOME=/home/gw -e SHELL=/usr/bin/zsh -e XDG_RUNTIME_DIR=/run/user/2000
	-e DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/2000/bus
	-e PATH=/home/gw/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin)

gwx() { # runs a command in the container as gw, with its systemd user session
	docker exec "${as_gw[@]}" "$NAME" "$@"
}

gwd() { # gwx for a command that keeps running in the background
	docker exec -d "${as_gw[@]}" "$NAME" "$@"
}

dx() { # runs a command in the container as root
	docker exec "$NAME" "$@"
}

session() { gwx python3 -I "$STAGED/session.py" "$@"; }
store() { gwx python3 -I "$STAGED/store.py" "$@"; }

svc_pid() { gwx systemctl --user show -p MainPID --value llm-gateway.service; }
svc_start() { gwx systemctl --user show -p ActiveEnterTimestampMonotonic --value llm-gateway.service; }

same_service() { # PID START: the service still has this main process and this start time
	[ "$(svc_pid)" = "$1" ] && [ "$(svc_start)" = "$2" ]
}

pid_moved() { # PID: the service runs a different, live main process than PID
	local now
	now=$(svc_pid)
	[ "$now" != "$1" ] && [ "$now" != 0 ]
}

systemd_up() {
	case "$(gwx systemctl --user is-system-running || true)" in
	running | degraded) ;;
	*) return 1 ;;
	esac
}

version_is() { gwx "$GW" --version | grep -F -- "$1" >/dev/null; }
sum_of() { gwx sha256sum "$1" | cut -d ' ' -f 1; }

has_text() { # KEY MARKER: the view of the session with this key holds MARKER
	session view "$1" | grep -F -- "$2" >/dev/null
}

facts_are() { # KEY "source calls input output prompts tools": what the view says
	local got
	got=$(session facts "$1")
	printf 'wanted %s, got %s\n' "$2" "$got"
	[ "$got" = "$2" ]
}

calls_are() { # KEY N: the store has exactly N calls of the session
	[ "$(store calls "$STORE" "$1")" = "$2" ]
}

# container_up [docker run option...]: builds the image, starts the container and copies the
# helpers and install.sh in.
container_up() {
	say "== build the image $IMAGE and start the container $NAME"
	docker build -t "$IMAGE" "$here/helpers" >>"$log" 2>&1 || die "docker build failed; see the log"
	docker run -d --name "$NAME" --privileged --cgroupns=host "$@" "$IMAGE" >>"$log" 2>&1 || die "cannot start the container"
	retry 60 dx loginctl enable-linger gw >>"$log" 2>&1 || die "systemd did not come up"
	retry 60 dx test -S /run/user/2000/bus || die "the user bus did not come up"
	dx install -d -o gw -g gw "$STAGED"
	docker cp -q "$here/helpers/." "$NAME:$STAGED" || die "cannot copy the helpers"
	docker cp -q "$repo/install.sh" "$NAME:$STAGED/install.sh" || die "cannot copy install.sh"
	dx chown -R gw:gw "$STAGED"
	# The fake upstream stands where api.anthropic.com would be, inside the container only.
	gwd python3 -I "$STAGED/fake-upstream.py" 18080 || die "cannot start the fake upstream"
}

# install_old VERSION: installs a published release with the line a user runs, then points its
# upstream at the fake one: install's config has no upstreams block, so it is appended.
install_old() {
	check "the curl line installs the released $1" gwx sh -c \
		"curl -fsSL https://raw.githubusercontent.com/brutally-Honest/llm-gateway/main/install.sh | sh -s -- $1 --yes"
	check "the installed gateway is $1" version_is "$1"
	gwx sh -c "printf 'upstreams:\n  anthropic:\n    base_url: http://127.0.0.1:18080\n' >>$CFG" || die "cannot set the upstream"
	[ "$(gwx grep -c '^upstreams:$' "$CFG")" = 1 ] || die "the config already had an upstreams block"
	gwx systemctl --user restart llm-gateway.service >>"$log" 2>&1 || die "cannot restart the service"
	check "$1: doctor is green" retry 60 gwx "$GW" doctor
}
