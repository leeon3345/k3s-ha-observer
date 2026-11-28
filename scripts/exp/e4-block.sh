#!/usr/bin/env bash
# E4 network block, ADR-002 E4 option A: the read path frontend ->
# productcatalogservice (port 3550).
#
#   scripts/exp/e4-block.sh [--dry-run] [--repeat N] [--hold S] [--shots]
#
# Inside the frontend Pod's network namespace (nsenter on its node) iptables
# DROPs every outgoing packet to the productcatalog ClusterIP and Pod IPs on
# port 3550, for HOLD_E4 seconds (default 180). Every rule carries the comment
# k3s-exp-e4; recovery deletes the rules by that comment, so it needs no address
# and can run any number of times.
#
# Expectation: the Agents' own probes of productcatalogservice stay healthy, so
# it must stay UP; what shows is the failing business call of the frontend and
# the blocked path. productcatalogservice reported DOWN is recorded as a false
# positive ("forbidden"). frontend's dependency incident is a related display.
# The really-back time is the first frontend GET / that answers 200.
set -uo pipefail
# shellcheck source-path=SCRIPTDIR
# shellcheck source=lib.sh
. "$(cd "$(dirname "$0")" && pwd)/lib.sh"

EXP_ID=e4-block
EXP_DIR_NAME=E4   # folder under docs/experiments/
EXP_TITLE="E4 network block: $E4_CALLER -> $E4_CALLEE:$E4_PORT"
EXP_VARIANTS="block:R"
EXP_HOLD=$HOLD_E4
B_POD=""
B_NODE=""
B_PID=""
B_IPS=""

exp_variant_setup() {
	EXP_EXPECT=detect
	EXP_PRIMARY_KINDS="dependency"
	EXP_PRIMARY_TARGETS="$E4_CALLER"
	EXP_RELATED="dependency@,latency@$E4_CALLER,availability@$E4_CALLER"
	EXP_FORBID="availability@$E4_CALLEE"
	EXP_NOTE="iptables DROP in the $E4_CALLER Pod namespace to $E4_CALLEE:$E4_PORT; $E4_CALLEE must stay UP"
}

exp_prepare() {
	local cip pips out
	discover_pod "$E4_CALLER" B_POD B_NODE || return 0
	if [ "$RECOVER_MODE" = 1 ]; then
		ctr_pid "$B_NODE" "$B_POD" B_PID soft
		return 0
	fi
	ctr_pid "$B_NODE" "$B_POD" B_PID
	qkc cip 10.43.0.1 -n "$NS" get svc "$E4_CALLEE" -o 'jsonpath={.spec.clusterIP}'
	qkc pips "10.42.0.2" -n "$NS" get pods -l "app=$E4_CALLEE" -o 'jsonpath={.items[*].status.podIP}'
	[ -n "$cip" ] || die "no ClusterIP for service $E4_CALLEE"
	B_IPS="$cip $pips"
	qnssh out iptables-ok "$B_NODE" "sudo -n nsenter -t $B_PID -n iptables -S OUTPUT >/dev/null && echo iptables-ok"
	[ "$out" = iptables-ok ] || die "iptables does not work inside the Pod namespace on $B_NODE. Report to Design; nothing was injected."
	exp_note "caller $B_POD on $B_NODE (PID $B_PID); blocking $(printf '%s' "$B_IPS" | wc -w | tr -d ' ') address(es) of $E4_CALLEE on port $E4_PORT"
}

exp_inject() {
	nssh "$B_NODE" "for ip in $B_IPS; do sudo -n nsenter -t $B_PID -n iptables -I OUTPUT 1 -d \$ip -p tcp --dport $E4_PORT -m comment --comment k3s-exp-e4 -j DROP || exit 1; done"
}

B_SHOWN=0
exp_tick() {
	local n code
	[ "$B_SHOWN" = 1 ] && [ "$1" -lt 60 ] && return 0
	qnssh n 4 "$B_NODE" "sudo -n nsenter -t $B_PID -n iptables -S OUTPUT | grep -c k3s-exp-e4"
	qrun code 500 curl -s -o /dev/null -m 8 -w '%{http_code}' "$FRONTEND_URL/"
	exp_note "at ${1}s: ${n:-?} k3s-exp-e4 rule(s) in the frontend namespace; frontend GET / answers ${code:-none}"
	B_SHOWN=1
}

# Delete every rule with the comment, in the stored PID's namespace and in the
# container's current one. No address needed; nothing happens when none exist.
b_clear() { # PID
	nssh "$B_NODE" "sudo -n nsenter -t $1 -n iptables -S OUTPUT </dev/null | grep -- 'k3s-exp-e4' | sed 's/^-A /-D /' | while read -r r; do sudo -n nsenter -t $1 -n iptables \$r </dev/null; done; true"
}

exp_recover() {
	local cur=""
	B_SHOWN=0
	[ -n "$B_NODE" ] || return 0
	[ -n "$B_PID" ] && b_clear "$B_PID"
	if [ -n "$B_POD" ]; then
		ctr_pid "$B_NODE" "$B_POD" cur soft
		if [ -n "$cur" ] && [ "$cur" != "$B_PID" ]; then b_clear "$cur"; fi
	fi
	return 0
}

# The first GET / that answers 200 after the rules are gone. gRPC reconnects with
# a backoff, so this can be well after the recovery action: that is the measure.
exp_after_recover() {
	local code deadline now
	if dry; then
		say "[dry-run] would curl the frontend every 1 s until it answers 200 (up to 120 s) and record that time"
		return 0
	fi
	deadline=$(($(date +%s) + 120))
	while [ "$(date +%s)" -lt "$deadline" ]; do
		code=$(curl -s -o /dev/null -m 6 -w '%{http_code}' "$FRONTEND_URL/" 2>/dev/null)
		now=$(now_ms)
		if [ "$code" = 200 ]; then
			exp_restored "frontend GET / answers 200" "$now"
			return 0
		fi
		sleep 1
	done
	warn "the frontend did not answer 200 within 120 s of the recovery"
}

exp_main "$@"
