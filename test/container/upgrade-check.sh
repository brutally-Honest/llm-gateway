#!/usr/bin/env bash
# test/container/upgrade-check.sh: docs/manual-checks/upgrade-check.py in the test container.
#
# It installs the released old version with the curl line and gives it a made-up session. Then it
# runs the script as a human would, in a terminal, once for each thing that can happen: all goes
# well, the copy's name is taken, a claude is still open, too little disk, a disk that fills up, a
# gateway that does not stop or stops late, an install that fails, a check that fails (and the
# printed way back, run line by line), and Ctrl+C at each step. After each run a gateway must
# answer, no row or blob may be missing, and the copy that was there before must be untouched.
#
# The container has no Go: a stand-in for `go build` hands over the binary given here. One line of
# the script is changed in the container: how long it waits for the gateway to stop.
#
#   make build && test/container/upgrade-check.sh 1.2.0 bin/gateway
#
# Needs docker and network, as test/container/upgrade.sh. Takes about ten minutes.
set -euo pipefail

if [ "$#" -ne 2 ] || [ ! -x "$2" ]; then
	echo "usage: $0 <old version, such as 1.2.0> <path to the built gateway binary>" >&2
	exit 2
fi
old=${1#v}
bin=$2
readonly TITLE=upgrade-check
# shellcheck source=test/container/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

readonly SID=3f9a0c41-7b2e-4d10-9c1a-0000000000a1
readonly SCRIPT=/home/gw/checkout/docs/manual-checks/upgrade-check.py
readonly BACKUP=/home/gw/llm-gateway-backup-$old
new=$("$bin" --version | awk '{print $NF}')

reset() { # the home as it was with the old version installed, and its gateway running
	gwx systemctl --user stop llm-gateway.service >>"$log" 2>&1 || true
	dx pkill -KILL -x gateway || true
	dx sh -c 'find /home/gw -mindepth 1 -delete; tar -C /home/gw -xpf /root/home.tar; echo 0 >/root/slow; rm -f /root/broken'
	dx chmod 755 /root
	gwx systemctl --user daemon-reload
	gwx systemctl --user reset-failed llm-gateway.service >>"$log" 2>&1 || true
	gwx systemctl --user start llm-gateway.service || die "cannot start $old again"
	retry 60 gwx "$GW" doctor >>"$log" 2>&1 || die "$old does not answer after a reset"
}

drive() { # WANTED-EXIT [drive.py option...]: runs the script; its output is $work/out
	local want=$1 rc=0
	shift
	gwx python3 -I "$STAGED/drive.py" "$SCRIPT" "$@" >"$work/out" 2>&1 || rc=$?
	cat "$work/out" >>"$log"
	printf 'exit %s, wanted %s\n' "$rc" "$want"
	[ "$rc" = "$want" ]
}

says() { grep -F -- "$1" "$work/out" >/dev/null; }
says_not() { ! says "$1"; }
runs() { retry 60 gwx "$GW" doctor >/dev/null && version_is "$1"; } # VERSION: it runs, doctor is green
kept() { store kept "$STORE" /root/dump; }

safe() { # NAME VERSION: what must hold after any run
	check "$1: gateway $2 runs, and the script says so" safe_version "$2"
	check "$1: no row and no blob is lost" kept
}
safe_version() { runs "$1" && { says "Gateway $1 runs." || says "not stopped" || says "$1 now"; }; }

way_back() { # runs the lines the script printed, one by one
	sed -n '/^To go back to/,/^Versions/p' "$work/out" | sed -n 's/^  \(.*\)$/\1/p' >"$work/steps"
	[ "$(wc -l <"$work/steps")" -eq 5 ] || return 1
	local step
	while IFS= read -r step <&3; do
		printf '+ %s\n' "$step"
		gwx sh -c "$step" </dev/null || { [[ $step == *doctor ]] && retry 30 gwx "$GW" doctor; } || return 1
	done 3<"$work/steps"
}

# --- the old version, with a session, kept as an archive -------------------------------------

# shellcheck disable=SC2119
container_up
docker cp -q "$bin" "$NAME:/usr/local/bin/gateway-new" && dx chmod 755 /usr/local/bin/gateway-new
gwx mkdir -p /home/gw/.claude /home/gw/made-up-project "$(dirname "$SCRIPT")"
docker cp -q "$repo/docs/manual-checks/upgrade-check.py" "$NAME:$SCRIPT" || die "cannot copy the script"
dx sed -i 's/^STOP_WAIT = 120 /STOP_WAIT = 8 /' "$SCRIPT"
dx grep -q '^STOP_WAIT = 8 ' "$SCRIPT" || die "the wait was not changed"
dx chown -R gw:gw /home/gw/checkout
# Stands for `go build -o FILE`: /root/slow is how long it takes, and with /root/broken the program
# it gives cannot install.
# shellcheck disable=SC2016
dx sh -c 'cat >/usr/local/bin/go <<"END"
#!/bin/sh
sleep "$(cat /root/slow)"
while [ "$1" != -o ]; do shift; done
if [ -e /root/broken ]; then
	printf "#!/bin/sh\n[ \"\$1\" = install ] && { echo this install is broken; exit 3; }\nexec /usr/local/bin/gateway-new \"\$@\"\n" >"$2"
else
	cp /usr/local/bin/gateway-new "$2"
fi
chmod 755 "$2"
END
chmod 755 /usr/local/bin/go'
gwx sh -c "printf '{ \"model\":\"opus\",\n    \"hooks\" : {\"Stop\": [ {\"hooks\":[{\"type\":\"command\",  \"command\":\"true # my own hook\"}]} ]}\n\n}\n' >$SETTINGS"
settings_sum=$(sum_of "$SETTINGS")
install_old "$old"
session terminal "$SID" MADE-UP-OLD || die "no session"
retry 30 has_text "$SID" MADE-UP-OLD || die "the session is not recorded"
sleep 2
gwx systemctl --user stop llm-gateway.service
# Makes the copy take a moment.
gwx sh -c "mkdir -p $STORE/blobs/zz && head -c 300000000 /dev/urandom >$STORE/blobs/zz/made-up"
old_facts="terminal 1 12 9 1 1"
gwx mkdir "$BACKUP-untouched"
store dump "$STORE" "$BACKUP-untouched/dump" >>"$log" || die "cannot read the store"
dx mv "$BACKUP-untouched/dump" /root/dump
gwx rmdir "$BACKUP-untouched"
dx sh -c 'chmod 755 /root; chmod 644 /root/dump; tar -C /home/gw -cpf /root/home.tar .'

# --- all goes well --------------------------------------------------------------------------

say "== all goes well, with a copy of that name there already and a claude still open"
reset
gwx sh -c "mkdir $BACKUP && echo mine >$BACKUP/mine"
gwd bash -c 'exec -a "claude --settings /home/gw/.config/llm-gateway/claude-settings.json" sleep 12'
check "the script ends with exit status 0" drive 0
check "it says PASS and no check failed" says_not FAIL
check "it named the open claude and waited" says "Waiting until these are closed"
grep -E '^(pass|FAIL|skip)' "$work/out" | sed 's/^/  | /' | tee -a "$log"
safe "all went well" "$new"
check "the folder that was there is untouched" gwx sh -c "[ \"\$(cat $BACKUP/mine)\" = mine ] && [ \"\$(ls -A $BACKUP)\" = mine ]"
check "the copy has the next free name, and every row and blob" store kept "$BACKUP-2" /root/dump
check "nothing of the script's own is left in /tmp" gwx sh -c '! ls -d /tmp/llmgw-upgrade-*'
remove=$(sed -n '/remove it with/{n;p;}' "$work/out")
check "its remove command removes the copy only: $remove" gwx sh -c "$remove && [ ! -e $BACKUP-2 ] && [ ! -e $BACKUP-2-program ] && [ ! -e $BACKUP-2-way-back.txt ] && [ -e $BACKUP/mine ] && [ -e $STORE/gateway.db ]"
check "a second run, with both prompts skipped, passes too" drive 0 --skip
check "it says that they were skipped" says "2 of the 2 prompts skipped"
safe "second run" "$new"

# --- it goes wrong --------------------------------------------------------------------------

say "== the answer is no"
reset
pid=$(svc_pid) start=$(svc_start)
check "exit status 2" drive 2 --say-no
check "the gateway was not touched" same_service "$pid" "$start"
check "no copy was made" gwx sh -c "[ ! -e $BACKUP ]"
safe "answer no" "$old"

say "== a check fails at the end: the app's prompt comes from a terminal"
reset
check "exit status 1" drive 1 --wrong
check "it says which check failed" says "FAIL  app: the source is right"
safe "failed check" "$new"
check "the same lines are in a file beside the copy" gwx grep -F "cp -Rp $BACKUP $STORE" "$BACKUP-way-back.txt"
# The dangerous line, when its first part fails: nothing is copied into the store.
gwx sh -c "$(sed -n 's/^  \(.* && .*\)$/\1/p' "$work/out" | sed 's#^[^ ]*mv #/usr/bin/false #')" || true
check "when the move fails, nothing after it happens" gwx sh -c "[ ! -e $STORE/${BACKUP##*/} ] && [ -e $STORE/gateway.db ]"
check "the printed way back runs, line by line" way_back
sed 's/^/  | /' "$work/steps" | tee -a "$log"
check "gateway $old runs again, doctor is green" runs "$old"
check "its old session has the same numbers" facts_are "$SID" "$old_facts"
check "the settings file is byte for byte as before" test "$(sum_of "$SETTINGS")" = "$settings_sum"

say "== the install fails"
reset
dx touch /root/broken
check "exit status 1" drive 1
check "it says that there is nothing to go back from" says "nothing to go back from"
safe "failed install" "$old"

say "== a gateway that does not stop"
reset
gwx sh -c 'mkdir -p ~/.config/systemd/user/llm-gateway.service.d && printf "[Service]\nKillMode=none\n" >~/.config/systemd/user/llm-gateway.service.d/test.conf && systemctl --user daemon-reload'
pid=$(svc_pid)
check "exit status 1" drive 1
check "it says that the old process still runs" says "The old gateway $old, process $pid, still runs"
check "that process was not killed" gwx kill -0 "$pid"
check "no copy was made, and nothing installed" gwx sh -c "[ ! -e $BACKUP ] && ! cmp -s $GW /usr/local/bin/gateway-new"
check "no row and no blob is lost" kept

say "== a gateway that is gone only some seconds after the stop command returned"
reset
gwx sh -c 'mkdir -p ~/.config/systemd/user/llm-gateway.service.d && printf "[Service]\nKillMode=none\n" >~/.config/systemd/user/llm-gateway.service.d/test.conf && systemctl --user daemon-reload'
check "exit status 0" drive 0 --skip --at "[2/7]" "sleep 4; pkill -TERM -x gateway"
safe "late stop" "$new"
check "the copy has every row and blob" store kept "$BACKUP" /root/dump

say "== the disk: the home is a small file system of its own"
dx sh -c 'pkill -KILL -x gateway; mount -t tmpfs -o size=2200m,mode=755,uid=2000,gid=2000 tmpfs /home/gw' || die "cannot mount"
reset
pid=$(svc_pid) start=$(svc_start)
check "too little room: exit status 2" drive 2
check "it says how much is needed" says "not enough room"
check "the gateway was not touched" same_service "$pid" "$start"
check "no copy was made" gwx sh -c "[ ! -e $BACKUP ]"
safe "too little room" "$old"
dx mount -o remount,size=5g /home/gw
dx sh -c 'rm -f /tmp/shrunk'
dx sh -c '(while [ ! -e /tmp/shrink ]; do sleep 0.05; done; mount -o remount,size=1500m /home/gw) >/dev/null 2>&1 &'
check "the disk fills up while the gateway stops: exit status 1" drive 1 --at "[2/7]" "touch /tmp/shrink"
check "it says so" says "not enough room"
safe "full disk" "$old"
dx sh -c 'rm -f /tmp/shrink; mount -o remount,size=5g /home/gw'
dx sh -c '(while [ ! -e /tmp/shrink ]; do sleep 0.01; done; mount -o remount,size=1200m /home/gw) >/dev/null 2>&1 &'
check "the disk fills up during the copy: exit status 1" drive 1 --at "[3/7]" "touch /tmp/shrink"
check "it says so" grep -E 'FAIL  (less than|not enough room|the disk is full)' "$work/out"
safe "full disk during the copy" "$old"
gwx systemctl --user stop llm-gateway.service
dx umount -l /home/gw

say "== the key that kills, Ctrl+Backslash, while the gateway is stopped"
reset
check "Ctrl+Backslash: exit status 130" drive 130 --interrupt "[2/7]" --key '\x1c' --then '\x1c'
safe "Ctrl+Backslash" "$old"

# --- Ctrl+C ----------------------------------------------------------------------------------

say "== Ctrl+C, twice, at each step"
for at in "Go on?" "[1/7]" "[2/7]" "[3/7]" "checking the database" "[4/7]" "Preflight" "pass  the new gateway" "[5/7]" "[6/7]" "Send this prompt"; do
	reset
	dx sh -c 'echo 3 >/root/slow'
	check "Ctrl+C at '$at': exit status 130" drive 130 --interrupt "$at"
	want=$old
	case $at in "[4/7]" | Preflight | "pass "* | "[5/7]" | "[6/7]" | Send*) want=$new ;; esac
	safe "Ctrl+C at '$at'" "$want"
	if [ "$want" = "$new" ]; then
		check "Ctrl+C at '$at': the way back is printed, and the copy is whole" sh -c "grep -F 'To go back to' '$work/out'"
		check "Ctrl+C at '$at': the copy has every row and blob" store kept "$BACKUP" /root/dump
	fi
done

finish
