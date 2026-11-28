#!/usr/bin/env bash
# Tests the result aggregation (exp_tool.py report -> summary.md, results.json)
# on the stored JSON samples in testdata/: no Hub, no cluster.
#   sample-run  4 rounds of E2-a: round 1 with the new incident format
#               (recovery_evidence), round 2 with the old one, a control round
#               (nothing may open) and a miss; a related and a false-positive
#               incident in round 1; a Hub event export for round 1.
#   sample-e0   a baseline with one incident: counted as a false positive.
# A control round that DOES open an incident is built from sample-run by a
# mutation and must be reported as a false positive.
#
#   scripts/exp/test-report.sh
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/exp-report.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
fails=0
check() { # description, command...
	local d=$1
	shift
	if "$@" >/dev/null 2>&1; then echo "  ok    $d"; else
		echo "  FAIL  $d"
		fails=$((fails + 1))
	fi
}
tool() { python3 -I "$here/exp_tool.py" "$@"; }

cp -R "$here/testdata/sample-run" "$tmp/run"
cp -R "$here/testdata/sample-e0" "$tmp/e0"
tool report "$tmp/run" >/dev/null
s=$tmp/run/summary.md
echo "== sample-run"
check "summary.md written" test -s "$s"
check "round 1 detect latency 13.2s, confirmed +14.9s" grep -q '^| 1 | scale | 10:00:00.000Z | 10:00:13.200Z | 13.2s (확정 +14.9s)' "$s"
check "round 1 recovery latency 40.0s from the action, 29.0s from the Pod Ready" grep -q '40.0s (독립 복구 신호 대비 29.0s)' "$s"
check "round 1: one false-positive candidate, one related" grep -q '1 (latency/cartservice) + 연관 1' "$s"
check "round 1 shows the recovery_evidence" grep -q '복구 근거(recovery_evidence)' "$s"
check "round 2 (old format) says there is no recovery_evidence" grep -q 'recovery_evidence) 필드 없음' "$s"
check "round 2 detect latency 13.4s" grep -q '^| 2 | scale | 10:07:10.000Z | 10:07:23.400Z | 13.4s' "$s"
check "control round: not a miss" grep -q '^| 3 | control .*해당 없음(대조' "$s"
check "round 4 (nothing opened) is a miss" grep -q '^| 4 | delete .*예(미탐)' "$s"
check "round 4 shows the recovery as automatic" grep -q '조치 없음: 자동 복구' "$s"
check "aggregate: scale min 13.2s avg 13.3s max 13.4s" grep -q '^| scale | 2 | 13.2s | 13.3s | 13.4s' "$s"
# shellcheck disable=SC2016
check "state transitions come with the Hub events" grep -q '`Hub` incident_updated suspected → down' "$s"
check "Hub log transition row (time, from -> to, evidence)" grep -q '^| 10:00:14.900Z | suspected → down | ADR-006 D2 DOWN' "$s"
check "full transition evidence is shown" grep -q '전이 근거 전문 suspected → down' "$s"
check "round 2 without a transition log says so" grep -q '전이 근거 로그 없음' "$s"
check "the log address is masked" test -z "$(grep -E '10\.42\.0\.7' "$s")"
check "commands are listed" grep -q 'scale deploy/currencyservice --replicas=0' "$s"
check "results.json is valid" python3 -I -c "import json,sys; d=json.load(open(sys.argv[1])); assert len(d)==4 and d[0]['detect_ms']==13200" "$tmp/run/results.json"

echo "== control round that opens an incident"
python3 -I - "$tmp/run" <<'PY'
import json, sys
sys.path.insert(0, sys.argv[1] + "/../../")
d = sys.argv[1]
with open(d + "/incident-trace.jsonl", "a") as f:
    f.write(json.dumps({"t": 1795860835000, "inc": {
        "id": "i-c", "kind": "latency", "target": "currencyservice", "open": True, "severity": "warn",
        "class": "latency", "opened_at": "2026-11-28T10:13:55.000Z",
        "evidence": {"rule": "latency", "actual": "90ms", "threshold": "60ms"}}}) + "\n")
PY
tool report "$tmp/run" >/dev/null
check "the control round reports a false positive" grep -q '대조 회차 오탐' "$s"
check "the false-positive count of the control round is 1" grep -q '^| 3 | control .*| 1 (latency/currencyservice) |' "$s"

echo "== sample-e0"
tool report "$tmp/e0" >/dev/null
check "baseline row has no injection" grep -q '^| 1 | idle | (주입 없음)' "$tmp/e0/summary.md"
check "the incident is a false positive" grep -q '| 1 (latency/adservice) |' "$tmp/e0/summary.md"
check "false-positive rate per hour" grep -q '시간당 2.00건' "$tmp/e0/summary.md"

echo "== addresses are masked"
printf '{"t": 1795860000000, "type": "note", "round": 1, "variant": "scale", "msg": "10.42.0.7 and 192.168.64.11"}\n' >>"$tmp/run/events.jsonl"
tool report "$tmp/run" >/dev/null
check "no IPv4 address in any output file" test -z "$(grep -rE '([0-9]{1,3}\.){3}[0-9]{1,3}' "$tmp/run/summary.md" "$tmp/run/results.json")"
tool event --file "$tmp/run/events.jsonl" --type note msg="x 10.1.2.3 y" >/dev/null
check "event writer masks addresses" test -z "$(grep -E '10\.1\.2\.3' "$tmp/run/events.jsonl")"

if [ "$fails" -eq 0 ]; then
	echo "all checks passed"
	exit 0
fi
echo "$fails check(s) failed"
exit 1
