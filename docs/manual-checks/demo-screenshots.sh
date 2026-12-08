#!/usr/bin/env bash
# Makes the README screenshots (docs/images/*.png) from seeded demo data only. It builds the
# gateway, starts a throwaway one on its own ports with a fresh store in a temp folder and a
# temp config, and seeds five sessions through it, all against a local stub upstream, so
# nothing reaches a provider or leaves the machine:
#   - shop-api (seed-session.mjs --offline --no-unassigned): eight turns with a failed edit,
#     a failed call and an edit made between turns, so it has "Needs a look" items;
#   - notes-app, billing-service, queue-worker (seed-demo.mjs): finished sessions, one clean,
#     one with file changes and a site, one read only;
#   - export-cli (seed-demo.mjs): seeded last, after the others have passed the sessions
#     list's 5-minute active window, so it is the one active session.
# It then takes the sessions list, the shop-api session page and billing-service's turn in
# light and dark with screenshots.mjs, stops that gateway and removes the store and the demo
# home. It never reads or writes your real config, store, ports or service. It takes about
# six minutes, most of it the wait for the active window.
#
#   docs/manual-checks/demo-screenshots.sh [OUT_DIR]      # default docs/images
#
# Needs: go, git, node 22.12+, Chrome or Chromium (CHROME=<path> to pick one).
#
# The gateway never watches a temp folder or the home folder, so the seeds' scratch repos
# live in a demo home under the repo's git-ignored data/ folder (DEMO_HOME to change it).
# The gateway and the seeds run with HOME set to it, so the pages show ~/shop-api and the
# like, not your own home path.
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
out=${1:-$root/docs/images}
demo_home=${DEMO_HOME:-$root/data/demo-home}
base=${DEMO_PORT_BASE:-17390}
api=127.0.0.1:$((base + 7)) ui=127.0.0.1:$((base + 9))
http_proxy=127.0.0.1:$((base + 8)) socks_proxy=127.0.0.1:$((base + 5)) stub_port=$((base + 6))

# The demo home is removed at the end, so it must be new: never an existing folder.
if [ -e "$demo_home" ]; then
	echo "demo-screenshots: $demo_home already exists; remove it or set DEMO_HOME to a new path" >&2
	exit 1
fi

work=$(mktemp -d)
gw_pid=
cleanup() {
	if [ -n "$gw_pid" ]; then kill "$gw_pid" 2>/dev/null || true; wait "$gw_pid" 2>/dev/null || true; fi
	rm -rf "$work" "$demo_home"
}
trap cleanup EXIT

cd "$root"
make build >/dev/null
mkdir -p "$out" "$demo_home"
cp config.example.yaml "$work/config.yaml"

# Every path the gateway could derive from HOME or XDG points into the demo home or the
# temp folder.
env -i PATH="$PATH" HOME="$demo_home" TZ="${TZ:-UTC}" \
	XDG_CONFIG_HOME="$demo_home/.config" XDG_DATA_HOME="$demo_home/.local/share" \
	XDG_STATE_HOME="$demo_home/.local/state" XDG_CACHE_HOME="$demo_home/.cache" \
	GATEWAY_LISTEN_ADDR="$api" GATEWAY_UI_LISTEN_ADDR="$ui" \
	GATEWAY_CAPTURE_DIR="$work/data" \
	GATEWAY_EFFECTS_NETWORK_HTTP_PROXY_ADDR="$http_proxy" \
	GATEWAY_EFFECTS_NETWORK_SOCKS_PROXY_ADDR="$socks_proxy" \
	GATEWAY_UPSTREAMS_ANTHROPIC_BASE_URL="http://127.0.0.1:$stub_port" \
	"$root/bin/gateway" -config "$work/config.yaml" >"$work/gateway.log" 2>&1 &
gw_pid=$!

for _ in $(seq 50); do
	if curl -fsS "http://$api/healthz" >/dev/null 2>&1; then break; fi
	sleep 0.2
done
curl -fsS "http://$api/healthz" >/dev/null || { cat "$work/gateway.log" >&2; exit 1; }


seed() { HOME="$demo_home" node "$@" --gateway "http://$api" --http-proxy "$http_proxy" --stub-port "$stub_port"; }

shop_out=$(seed docs/manual-checks/seed-session.mjs --fast --offline --no-unassigned \
	--model claude-sonnet-5-5 --dir "$demo_home/shop-api" --ui "http://$ui")
shop=$(printf '%s\n' "$shop_out" | sed -n 's/^open: *//p')
[ -n "$shop" ] || { printf '%s\n' "$shop_out" >&2; exit 1; }

demo_out=$(seed docs/manual-checks/seed-demo.mjs --home "$demo_home" \
	--sessions notes-app,billing-service,queue-worker)
billing=$(printf '%s\n' "$demo_out" | sed -n 's/^open: \([^ ]*\) billing-service$/\1/p')
[ -n "$billing" ] || { printf '%s\n' "$demo_out" >&2; exit 1; }

# A session is active while its last call started under 5 minutes ago (internal/ui
# ActiveWindow): wait that out, so only the session seeded next shows as active.
wait_s=${DEMO_ACTIVE_WAIT:-310} # set lower only for a quick preview: then every row shows as active
echo "waiting ${wait_s} s for the finished sessions to leave the active window"
sleep "$wait_s"
seed docs/manual-checks/seed-demo.mjs --home "$demo_home" --sessions export-cli >/dev/null
sleep 2 # let the last checkpoint and the session views settle

node docs/manual-checks/screenshots.mjs --out "$out" --width 1440 --height 900 \
	--size session-turn=1440x1480 --click 'session-turn=#turn-1 [data-chip=all], #turn-1 .steps button.fold' --scroll 'session-turn=#turn-1' ${CHROME:+--chrome "$CHROME"} \
	"sessions=http://$ui/" "session=$shop" "session-turn=http://$ui/#/sessions/$billing"
