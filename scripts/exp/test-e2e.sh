#!/usr/bin/env bash
# Local end-to-end test of lib.sh with e2-hang.sh: a fake Hub (testdata/mock/
# mock_hub.py) and stubs for kubectl, ssh, curl and pgrep stand in for the
# cluster. It checks the real (non dry-run) path: preflight, the watcher,
# detection, hold, recovery, recovery wait, the report, the recovery run by the
# TERM trap, and that no token or IP address reaches the result folder. It takes
# about one minute and touches no cluster.
#
#   scripts/exp/test-e2e.sh
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/exp-e2e.XXXXXX")
fails=0
check() { # description, command...
	local d=$1
	shift
	if "$@" >/dev/null 2>&1; then echo "  ok    $d"; else
		echo "  FAIL  $d"
		fails=$((fails + 1))
	fi
}
hub_pid=""
# shellcheck disable=SC2329
cleanup() {
	[ -n "$hub_pid" ] && kill "$hub_pid" 2>/dev/null
	rm -rf "$tmp"
}
trap cleanup EXIT

port=$((20000 + RANDOM % 20000))
mkdir -p "$tmp/mock" "$tmp/results"
python3 -I "$here/testdata/mock/mock_hub.py" "$port" "$tmp/mock" &
hub_pid=$!
sleep 1

export PATH="$here/testdata/mock/bin:$PATH" MOCK_DIR="$tmp/mock"
export HUB_TOKEN=testtoken HUB_URL="http://127.0.0.1:$port" FRONTEND_URL="http://127.0.0.1:1"
export RESULTS_ROOT="$tmp/results" HOLD_E2B=6 DETECT_TIMEOUT=15 RECOVER_TIMEOUT=25 FP_AFTER_S=2
export PREFLIGHT_WAIT_S=40 HOME="$tmp" HANG_READY_WAIT_S=2

echo "== run 1: two rounds"
"$here/e2-hang.sh" --repeat 2 --no-traffic >"$tmp/run1.log" 2>&1
rc=$?
check "script exits 0" test "$rc" -eq 0
# shellcheck disable=SC2012
d=$(ls -d "$tmp"/results/E2-b/runs/* 2>/dev/null | head -1)
check "result folder exists" test -d "$d"
check "events.jsonl has 2 inject_before" test "$(grep -c '"type": "inject_before"' "$d/events.jsonl")" -eq 2
check "events.jsonl has 2 recover_found" test "$(grep -c '"type": "recover_found"' "$d/events.jsonl")" -eq 2
check "detect_found recorded" grep -q '"type": "detect_found"' "$d/events.jsonl"
check "summary.md has two table rows" test "$(grep -c '^| [12] | hang |' "$d/summary.md")" -eq 2
check "no miss" test "$(grep -c '| 아니오 |' "$d/summary.md")" -eq 2
check "recovery_evidence shown" grep -q 'recovery_evidence' "$d/summary.md"
check "commands.log has kill -STOP" grep -q 'kill -STOP 4242' "$d/commands.log"
check "commands.log has kill -CONT" grep -q 'kill -CONT 4242' "$d/commands.log"
check "ssh is logged by node name" grep -q 'ssh master-3 --' "$d/commands.log"
check "snapshots saved" test -f "$d/snapshots/r1-hang-baseline-summary.json"
check "no token in the results" test -z "$(grep -r testtoken "$d")"
check "no IPv4 address in the results" test -z "$(grep -rE '([0-9]{1,3}\.){3}[0-9]{1,3}' "$d")"
check "hub-transitions.jsonl saved for round 1" test -s "$d/snapshots/r1-hang-hub-transitions.jsonl"
check "summary shows the Hub log transition row" grep -q 'suspected → down | mock rule' "$d/summary.md"
check "logs command is in commands.log" grep -q 'logs deploy/observer-hub' "$d/commands.log"
check "aggregate table present" grep -q '탐지 지연 집계' "$d/summary.md"

echo "== run 2: TERM during the hold must still send SIGCONT"
rm -rf "$tmp/mock" && mkdir -p "$tmp/mock"
HOLD_E2B=60 "$here/e2-hang.sh" --repeat 1 --no-traffic >"$tmp/run2.log" 2>&1 &
pid=$!
for _ in $(seq 1 40); do
	[ -f "$tmp/mock/cycle-1-fault" ] && break
	sleep 1
done
check "the fault was injected" test -f "$tmp/mock/cycle-1-fault"
kill -TERM "$pid" 2>/dev/null
wait "$pid" 2>/dev/null
check "the TERM trap sent SIGCONT" test -f "$tmp/mock/cycle-1-recover"
check "the trap says so in the log" grep -q 'running the recovery' "$tmp/run2.log"

echo "== dry-run runs nothing"
rm -rf "$tmp/mock" && mkdir -p "$tmp/mock"
"$here/e2-hang.sh" --dry-run >"$tmp/dry.log" 2>&1
check "dry-run exits 0" test $? -eq 0
check "dry-run printed the injection" grep -q 'kill -STOP' "$tmp/dry.log"
check "dry-run injected nothing" test ! -f "$tmp/mock/cycle-1-fault"

if [ "$fails" -eq 0 ]; then
	echo "all checks passed"
	exit 0
fi
echo "$fails check(s) failed; logs: $tmp (kept)"
trap - EXIT
[ -n "$hub_pid" ] && kill "$hub_pid" 2>/dev/null
exit 1
