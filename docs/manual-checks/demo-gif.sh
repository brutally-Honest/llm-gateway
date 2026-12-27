#!/usr/bin/env bash
# Makes the README's GIF (docs/images/demo.gif) from made-up sessions, on purpose silly ones
# (demo-gif-stories.mjs). Like demo-screenshots.sh, whose header says more, it starts a
# throwaway gateway with a fresh store and a temp config, seeds it through a local stub
# upstream, films the page with demo-gif.mjs, then stops the gateway and removes the store and
# the demo home. Nothing leaves the machine, and your real config, store, ports and service are
# never touched. It takes about seven minutes, five of them the wait until only the last
# session shows as active.
#
#   docs/manual-checks/demo-gif.sh [OUT.gif]      # default docs/images/demo.gif
#
# Needs: go, git, node 22.12+, ffmpeg, Chrome or Chromium (CHROME=<path> to pick one).
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
out=${1:-$root/docs/images/demo.gif}
demo_home=${DEMO_HOME:-$root/data/demo-home}
base=${DEMO_PORT_BASE:-17390}
stub_port=$((base + 6)) # the stub upstream: fixed, see demo-screenshots.sh

# The demo home is removed at the end, so it must be new: never an existing folder.
if [ -e "$demo_home" ]; then
	echo "demo-gif: $demo_home already exists; remove it or set DEMO_HOME to a new path" >&2
	exit 1
fi

work=$(mktemp -d)
gw_pid=
cleanup() {
	if [ -n "$gw_pid" ]; then kill "$gw_pid" 2>/dev/null || true; wait "$gw_pid" 2>/dev/null || true; fi
	rm -rf "$work" "$demo_home"
}
trap cleanup EXIT

# logaddr prints the address of the first log line whose field FIELD is VALUE, and fails when
# there is none yet. The gateway logs each listener's address once it is serving.
logaddr() {
	node -e '
const fs = require("node:fs");
const [file, field, value] = process.argv.slice(1);
let text = "";
try { text = fs.readFileSync(file, "utf8"); } catch { process.exit(1); }
for (const line of text.split("\n")) {
	if (!line.startsWith("{")) continue;
	const r = JSON.parse(line);
	if (r[field] === value) { process.stdout.write(r.addr); process.exit(0); }
}
process.exit(1);' "$work/gateway.log" "$1" "$2"
}

# waitaddr polls the log for a listener's address, and fails after about 10 seconds.
waitaddr() {
	local i
	for i in $(seq 100); do
		if logaddr "$1" "$2" 2>/dev/null; then return 0; fi
		sleep 0.1
	done
	echo "demo-gif: the gateway did not log $2" >&2
	cat "$work/gateway.log" >&2
	return 1
}

command -v ffmpeg >/dev/null || { echo "demo-gif: ffmpeg is needed" >&2; exit 1; }

cd "$root"
make build >/dev/null
mkdir -p "$(dirname "$out")" "$demo_home"
cp config.example.yaml "$work/config.yaml"

# Every path the gateway could derive from HOME or XDG points into the demo home or the
# temp folder.
env -i PATH="$PATH" HOME="$demo_home" TZ="${TZ:-UTC}" \
	XDG_CONFIG_HOME="$demo_home/.config" XDG_DATA_HOME="$demo_home/.local/share" \
	XDG_STATE_HOME="$demo_home/.local/state" XDG_CACHE_HOME="$demo_home/.cache" \
	GATEWAY_LISTEN_ADDR=127.0.0.1:0 GATEWAY_UI_LISTEN_ADDR=127.0.0.1:0 \
	GATEWAY_CAPTURE_DIR="$work/data" \
	GATEWAY_EFFECTS_NETWORK_HTTP_PROXY_ADDR=127.0.0.1:0 \
	GATEWAY_EFFECTS_NETWORK_SOCKS_PROXY_ADDR=127.0.0.1:0 \
	GATEWAY_UPSTREAMS_ANTHROPIC_BASE_URL="http://127.0.0.1:$stub_port" \
	"$root/bin/gateway" -config "$work/config.yaml" >"$work/gateway.log" 2>&1 &
gw_pid=$!

api=$(waitaddr msg "gateway started")
ui=$(waitaddr msg "ui started")
http_proxy=$(waitaddr key effects.network.http_proxy_addr)
socks_proxy=$(waitaddr key effects.network.socks_proxy_addr)

for _ in $(seq 50); do
	if curl -fsS "http://$api/healthz" >/dev/null 2>&1; then break; fi
	sleep 0.2
done
curl -fsS "http://$api/healthz" >/dev/null || { cat "$work/gateway.log" >&2; exit 1; }

# seed MODEL SESSIONS runs sessions of demo-gif-stories.mjs and prints their "open:" lines.
seed() { HOME="$demo_home" node docs/manual-checks/seed-demo.mjs --stories docs/manual-checks/demo-gif-stories.mjs --home "$demo_home" --model "$1" --sessions "$2" --gateway "http://$api" --http-proxy "$http_proxy" --stub-port "$stub_port"; }

seed claude-haiku-5-5 regex >/dev/null
seed claude-sonnet-5-6 todo,rename >/dev/null
seed claude-opus-5-6 tabs,div,prod >/dev/null
tests=$(seed claude-sonnet-5-6 tests | sed -n 's/^open: \([^ ]*\) tests$/\1/p')
[ -n "$tests" ] || { echo "demo-gif: the tests session was not seeded" >&2; exit 1; }

# As in demo-screenshots.sh: a session is active for 5 minutes after its last call.
wait_s=${DEMO_ACTIVE_WAIT:-310}
echo "waiting ${wait_s} s for the finished sessions to leave the active window"
sleep "$wait_s"
seed claude-opus-5-6 rust >/dev/null
sleep 2 # let the last checkpoint and the session views settle

node docs/manual-checks/demo-gif.mjs --out "$out" --ui "http://$ui" --home "$demo_home" \
	--session "$tests" --turn 3 --file cart.test.js ${CHROME:+--chrome "$CHROME"}
