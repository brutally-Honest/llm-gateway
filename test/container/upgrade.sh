#!/usr/bin/env bash
# test/container/upgrade.sh: the upgrade from a published release to a build, in the test container.
#
# What it proves, in a disposable Ubuntu 24.04 container with systemd (see
# docs/manual-checks/053-container.md):
#   1. The old version, installed with the curl line a user runs, with app recording on, records
#      made-up sessions: terminal ones (one of several turns, with a failed tool call and two tool
#      calls at once) and two of the Claude app. Each is exported.
#   2. `gateway install --yes` of the new binary, in a terminal, asks nothing. It says before it
#      stops the service that open sessions get no answer and new ones are not recorded, shows
#      how far the store upgrade is, and leaves the settings file as it was.
#   3. Every row and blob of the old store is still there (a row that calls now share counts),
#      every session opens with the same numbers, and once the older bodies are made smaller every
#      export (markdown and JSON, with and without diffs) is byte for byte as before. The one
#      difference allowed: JSON without the "Needs a look" kinds failed_tool and unpinned (078).
#   4. A second install restarts nothing and changes nothing in the store, and doctor is green.
#   5. `--no-app-sessions` gives the user's own settings file back byte for byte, and
#      `--app-sessions` records an app and a terminal session again; each once.
#   6. The old version does not start on the upgraded store, says why, and changes nothing in it.
#      A copy of the store made before the upgrade still opens with the old version, and the curl
#      line with the old version's number goes back to it; the upgrade then works again.
#   7. `gateway uninstall --yes --purge`, with the app hooks on, leaves nothing behind. The binary
#      stays by design and is then removed by hand, as the docs say, and so do the backups of the
#      user's own settings file. After that only empty folders every program shares (~/.config,
#      ~/.local and the like) may be left. They are printed.
#
# No real key, no real Claude and no network to Anthropic: the upstream is a tiny fake inside the
# container. Every check prints one PASS or FAIL line; the exit status is 0 only when all passed.
#
# Run from the repository root, on the branch under test:
#   make build && test/container/upgrade.sh 1.3.0 bin/gateway
#
# The old version must be 1.3.x: it records app sessions, and its store is schema 9. Needs docker
# and network (the GitHub release, and the Ubuntu packages of the image).
set -euo pipefail

if [ "$#" -ne 2 ] || [ ! -f "$2" ] || [ ! -x "$2" ]; then
	echo "usage: $0 <old version, such as 1.3.0> <path to the built gateway binary>" >&2
	exit 2
fi
old=${1#v}
bin=$2
readonly TITLE=upgrade
# shellcheck source=test/container/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

readonly OLD_SID=3f9a0c41-7b2e-4d10-9c1a-0000000000a1
readonly APP_SID=3f9a0c41-7b2e-4d10-9c1a-0000000000b2
readonly TERM_SID=3f9a0c41-7b2e-4d10-9c1a-0000000000c3
readonly OFF_SID=3f9a0c41-7b2e-4d10-9c1a-0000000000d4
readonly LONG_SID=3f9a0c41-7b2e-4d10-9c1a-0000000000e5
readonly APP2_SID=3f9a0c41-7b2e-4d10-9c1a-0000000000f6
readonly NEW_APP_SID=3f9a0c41-7b2e-4d10-9c1a-000000000107
# The sessions the old version records.
readonly OLD_SIDS=("$OLD_SID" "$LONG_SID" "$APP_SID" "$APP2_SID")
readonly EXPORTS=("md" "md -diffs" "json" "json -diffs")
readonly COPY=/home/gw/staged/store-copy
# The files, links and folders of the home as "type path" lines (d, f or l), sorted; what this
# test made itself is left out.
readonly FIND='find /home/gw -mindepth 1 \( -path /home/gw/staged -o -path /home/gw/made-up-project -o -path /home/gw/.claude/projects \) -prune -o -printf "%y %p\n" | LC_ALL=C sort'

# exports_of FOLDER: every old session, exported in every form by the installed gateway.
exports_of() {
	local key id form ext
	gwx mkdir -p "$STAGED/$1" || return 1
	for key in "${OLD_SIDS[@]}"; do
		id=$(session id "$key") && [ -n "$id" ] || return 1
		for form in "${EXPORTS[@]}"; do
			ext=${form// /}
			# shellcheck disable=SC2086
			gwx sh -c "$GW export -config $CFG -format ${form/md/markdown} $id >$STAGED/$1/$key.$ext" || return 1
			gwx test -s "$STAGED/$1/$key.$ext" || return 1
		done
	done
}

# exports_as_before FOLDER: markdown byte for byte; JSON too, but for what 078 dropped. At least
# one session must have had each dropped kind, or the check says nothing about them.
exports_as_before() {
	local key form ext got dropped=
	exports_of "$1" || return 1
	for key in "${OLD_SIDS[@]}"; do
		for form in "${EXPORTS[@]}"; do
			ext=${form// /}
			if [[ $ext == md* ]]; then
				gwx cmp "$STAGED/exports-old/$key.$ext" "$STAGED/$1/$key.$ext" || return 1
			else
				got=$(session export-diff "$STAGED/exports-old/$key.$ext" "$STAGED/$1/$key.$ext") || { printf '%s\n' "$got"; return 1; }
				printf '%s %s: %s\n' "$key" "$ext" "$got"
				dropped+=" $got"
			fi
		done
	done
	[[ $dropped == *failed_tool* && $dropped == *unpinned* ]]
}

every_session_opens() { # each old session opens, with the numbers it had
	local i
	for i in "${!OLD_SIDS[@]}"; do
		facts_are "${OLD_SIDS[$i]}" "${old_facts[$i]}" || return 1
	done
}

# upgrade_install: the new binary's install in a terminal of its own, where it could ask. What it
# printed is kept in $work/install.txt, without colours and as one line.
upgrade_install() {
	local rc=0
	gwx sh -c "NO_COLOR=1 timeout 600 script -qec '$STAGED/gateway-new install --yes' $STAGED/install.out </dev/null >/dev/null" || rc=$?
	gwx cat "$STAGED/install.out" >"$work/install.raw"
	cat "$work/install.raw"
	sed 's/\x1b\[[0-9;]*[A-Za-z]//g' "$work/install.raw" | tr '\r' '\n' >"$work/install.lines"
	tr '\n' ' ' <"$work/install.lines" | tr -s ' ' >"$work/install.txt"
	return "$rc"
}
install_says() { grep -F -- "$1" "$work/install.txt" >/dev/null; }
install_asks_nothing() { ! grep -E '\[[yY]/[nN]\]|\?[[:space:]]*$' "$work/install.lines"; }
# install_order FIRST THEN: both are printed, FIRST before THEN.
install_order() {
	python3 -I -c 'import sys
s = open(sys.argv[1]).read()
sys.exit(not 0 <= s.find(sys.argv[2]) < s.find(sys.argv[3]))' "$work/install.txt" "$1" "$2"
}

older_calls_done() {
	local got
	got=$(gwx "$GW" storage -config "$CFG" --json) || return 1
	printf '%s\n' "$got"
	[[ $got == *'"state":"done"'* ]]
}
has_delta() { [ -n "$(gwx find "$STORE/blobs" -name '*.delta' -print -quit)" ]; }

settings_state() { gwx stat -c '%i %y %a' "$SETTINGS"; sum_of "$SETTINGS"; }
settings_are() { [ "$(settings_state)" = "$1" ]; }

app_recording() { # on|off: the gateway's own note
	gwx python3 -I -c 'import json, sys
n = json.load(open("/home/gw/.local/state/llm-gateway/app-recording.json"))
print(n)
sys.exit(n["on"] is not (sys.argv[1] == "on"))' "$1"
}

hooks_beside() { # the user's own hook is there, and the gateway's in every event
	gwx python3 -I -c 'import json
s = json.load(open("/home/gw/.claude/settings.json"))
own = [h["command"] for g in s["hooks"]["Stop"] for h in g["hooks"]]
print(own)
assert "true # my own hook" in own and any("app-hook" in c for c in own)
assert s["model"] == "opus" and len(s["hooks"]) > 5'
}

both_sessions() { # a terminal and an app session at the same time
	local rc=0
	session terminal "$TERM_SID" MADE-UP-TERM &
	session app "$NEW_APP_SID" MADE-UP-NEW-APP || rc=1
	wait $! || rc=1
	return "$rc"
}

old_does_not_start() { # the old version on the upgraded store: it exits and names the store
	local rc=0
	gwx timeout 30 "$STAGED/gateway-old" -config "$CFG" >"$work/refusal" 2>&1 || rc=$?
	cat "$work/refusal"
	[ "$rc" -ne 0 ] && [ "$rc" -ne 124 ] && grep -F 'cannot open store' "$work/refusal" >/dev/null
}

old_says_why() { # its read commands name the reason
	local rc=0
	gwx "$STAGED/gateway-old" sessions >"$work/refusal" 2>&1 || rc=$?
	cat "$work/refusal"
	[ "$rc" -ne 0 ] && grep -F 'schema newer than gateway' "$work/refusal" >/dev/null
}

old_opens_copy() { # the old version serves the session of the copy
	gwx sh -c "sed 's#^\( *dir: *\).*#\1$COPY#' $CFG >$STAGED/copy.yaml && grep -n '$COPY' $STAGED/copy.yaml" || return 1
	gwd "$STAGED/gateway-old" -config "$STAGED/copy.yaml"
	retry 30 has_text "$OLD_SID" MADE-UP-OLD || return 1
	facts_are "$OLD_SID" "${old_facts[0]}" || return 1
	gwx pkill -TERM -x gateway-old && retry 30 gwx sh -c '! pgrep -x gateway-old'
}

upgrade_second() {
	gwx sh -c "$GW install --yes </dev/null >$STAGED/second.out 2>&1"
}
upgrade_not_said() {
	gwx cat "$STAGED/second.out" || return 1
	! gwx grep -E 'Upgrading the store|Store upgraded|get no answer|gets no answer' "$STAGED/second.out"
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
		"d "* | "f $SETTINGS.bak"*) ;;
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
		if [[ $line == "f $SETTINGS.bak"* || $line == "d "* && $SHARED == *" ${line#d } "* ]]; then
			continue
		fi
		printf 'left behind: %s\n' "$line"
		bad=1
	done < <(left_behind "$1")
	[ "$bad" -eq 0 ]
}

# --- the old version and a session on it --------------------------------------------------

# shellcheck disable=SC2119
container_up
docker cp -q "$bin" "$NAME:$STAGED/gateway-new" || die "cannot copy the binary"
dx chown gw:gw "$STAGED/gateway-new"
check "the user systemd session is up" systemd_up
gwx mkdir -p /home/gw/.claude /home/gw/made-up-project
# A settings file of the user's own, with a hook and a layout no program would write.
gwx sh -c "printf '{ \"model\":\"opus\",\n    \"hooks\" : {\"Stop\": [ {\"hooks\":[{\"type\":\"command\",  \"command\":\"true # my own hook\"}]} ]}\n\n}\n' >$SETTINGS && chmod 640 $SETTINGS"
settings_sum=$(sum_of "$SETTINGS")
snapshot start
zsh_start=$(sum_of /home/gw/.zshrc) || die "cannot read .zshrc"

say "== $old, with a session in its store"
install_old "$old"
check "$old: install turns app recording on" gwx "$GW" install --yes --app-sessions
check "$old: app recording is on, and its hooks are beside the user's own" hooks_beside
check "$old: a made-up session is answered and sent through its hooks" session terminal "$OLD_SID" MADE-UP-OLD
check "$old: a session of several turns, with tool calls" session long "$LONG_SID" MADE-UP-LONG
check "$old: a session of the Claude app" session app "$APP_SID" MADE-UP-APP
check "$old: a second session of the Claude app" session app "$APP2_SID" MADE-UP-APP2
check "$old: the session is recorded" retry 30 has_text "$OLD_SID" MADE-UP-OLD
sleep 5 # the last hooks, and the session files
old_facts=()
for sid in "${OLD_SIDS[@]}"; do
	old_facts+=("$(session facts "$sid")") || die "cannot read the session $sid"
	say "  session $sid (source calls input output prompts tools): ${old_facts[-1]}"
done
check "$old: every session is exported" exports_of exports-old
gwx cp "$GW" "$STAGED/gateway-old"
gwx systemctl --user stop llm-gateway.service || die "cannot stop the service"
gwx cp -Rp "$STORE" "$COPY" || die "cannot copy the store"
store dump "$STORE" "$STAGED/dump" >>"$log" || die "cannot read the store"
[ "$(gwx find "$STORE/blobs" -type f | wc -l)" -gt 0 ] || die "the old store has no blob file"
gwx systemctl --user start llm-gateway.service || die "cannot start the service"
retry 60 session id "$OLD_SID" >>"$log" 2>&1 || die "$old did not come back"

# --- the upgrade ---------------------------------------------------------------------------

say "== the upgrade, with --yes alone"
pid=$(svc_pid)
settings_old=$(settings_state)
check "gateway install --yes upgrades $old in place, in a terminal" upgrade_install
check "it asks nothing" install_asks_nothing
check "it says that the service is stopped" install_says "systemctl --user stop llm-gateway"
check "it says that an open claude session gets no answer" install_says "an open \`claude\` session gets no answer"
check "it says that a new one is not recorded" install_says "a new one is not recorded"
check "it says both before it upgrades" install_order "gets no answer" "Upgrading the store:"
check "it shows how far the upgrade is, and the time" grep -E 'Upgrading the store: step [1-4] of 4, .*so far' "$work/install.lines"
check "it says that the store is upgraded" install_says "Store upgraded"
check "the installed gateway is this build, byte for byte" gwx cmp "$GW" "$STAGED/gateway-new"
check "the service runs a new process" pid_moved "$pid"
check "doctor is green" gwx "$GW" doctor
check "the store is schema 11" test "$(store schema "$STORE")" = 11
check "calls of the long session share rows" test "$(store shares "$STORE")" -gt 0
check "nothing is lost: every old row and blob is there" store kept "$STORE" "$STAGED/dump"
check "every session opens, with the same numbers" every_session_opens
check "app recording stays on" app_recording on
check "the settings file is as $old left it" settings_are "$settings_old"
check "the exports are as before" exports_as_before exports-new
check "the older request bodies are made smaller" retry 180 older_calls_done
check "some are deltas now" has_delta
check "every session still opens" every_session_opens
check "the exports are still as before" exports_as_before exports-small

say "== the second install"
pid=$(svc_pid) start=$(svc_start)
before=$(store sum "$STORE") || die "cannot read the store"
check "a second gateway install --yes exits 0" upgrade_second
check "it upgrades nothing" upgrade_not_said
check "it restarts nothing: same process and start time" same_service "$pid" "$start"
check "it changes nothing in the store: schema, rows and files" test "$(store sum "$STORE")" = "$before"
check "doctor is green" gwx "$GW" doctor

say "== --no-app-sessions, and --app-sessions again"
check "gateway install --yes --no-app-sessions exits 0" gwx "$GW" install --yes --no-app-sessions
check "the settings file is byte for byte the user's own" test "$(sum_of "$SETTINGS")" = "$settings_sum"
check "app recording is off" app_recording off
check "doctor is green" gwx "$GW" doctor
check "a terminal session after that runs" session terminal "$OFF_SID" MADE-UP-OFF
check "it is recorded once" retry 60 facts_are "$OFF_SID" "terminal 1 12 9 1 1"
check "gateway install --yes --app-sessions exits 0" gwx "$GW" install --yes --app-sessions
check "app recording is on" app_recording on
check "the hooks are in the settings file beside the user's own" hooks_beside
check "an app and a terminal session run at the same time" both_sessions
check "the app session: 2 calls, 107 in, 13 out, 1 prompt, 1 tool" retry 60 facts_are "$NEW_APP_SID" "app 2 107 13 1 1"
check "the terminal session: 1 call, 12 in, 9 out, 1 prompt, 1 tool" retry 60 facts_are "$TERM_SID" "terminal 1 12 9 1 1"
sleep 5 # a second read of the session file would have stored its calls again by now
check "the store has the app session's calls once" calls_are "$NEW_APP_SID" 2
check "the store has the terminal session's call once" calls_are "$TERM_SID" 1

# --- the way back ----------------------------------------------------------------------------

say "== $old on the upgraded store, and on the copy made before"
gwx systemctl --user stop llm-gateway.service || die "cannot stop the service"
before=$(store sum "$STORE") || die "cannot read the store"
check "$old does not start on the upgraded store: 'cannot open store'" old_does_not_start
check "$old says 'schema newer than gateway' when it is asked for sessions" old_says_why
check "$old changed nothing in the store: schema, rows and files" test "$(store sum "$STORE")" = "$before"
check "$old opens the copy, and its session has the same numbers" old_opens_copy
gwx systemctl --user start llm-gateway.service || die "cannot start the service"
check "the new gateway runs on: doctor is green" retry 60 gwx "$GW" doctor

say "== the way back to $old with the copy, then the upgrade again"
gwx systemctl --user stop llm-gateway.service || die "cannot stop the service"
gwx mv "$STORE" "$STAGED/store-new" || die "cannot move the store"
gwx cp -Rp "$COPY" "$STORE" || die "cannot put the copy back"
check "the curl line installs $old over this build" gwx sh -c \
	"curl -fsSL https://raw.githubusercontent.com/brutally-Honest/llm-gateway/main/install.sh | sh -s -- $old --yes"
check "the installed gateway is $old" version_is "$old"
check "$old: doctor is green" retry 60 gwx "$GW" doctor
check "$old: the old session has the same numbers" retry 30 facts_are "$OLD_SID" "${old_facts[0]}"
check "gateway install --yes upgrades again" gwx "$STAGED/gateway-new" install --yes
check "doctor is green" retry 60 gwx "$GW" doctor
check "every old session opens again, with the same numbers" every_session_opens

# --- the purge ---------------------------------------------------------------------------

say "== uninstall --purge with the app hooks on, then what is left"
check "app recording is still on" app_recording on
snapshot before-purge
show_inventory before-purge
check "gateway uninstall --yes --purge exits 0" gwx "$GW" uninstall --yes --purge
snapshot after-purge
show_inventory after-purge
check "the settings file is byte for byte as before" test "$(sum_of "$SETTINGS")" = "$settings_sum"
check "no marker line is left in ~/.zshrc, and the file is as before install" zshrc_as_before "$zsh_start"
check "no llm-gateway user service or unit file is left" no_service_left
check "no file is left but the gateway binary and the backups of ~/.claude/settings.json" files_left after-purge keep-binary
gwx rm -f "$GW" || die "cannot remove the binary"
snapshot after-rm
say "empty shared folders that were not there before install:"
left_behind after-rm | sed -n 's/^d /  /p' | tee -a "$log"
check "with the binary removed by hand, only those backups and empty shared folders are left" only_shared_left after-rm

finish
