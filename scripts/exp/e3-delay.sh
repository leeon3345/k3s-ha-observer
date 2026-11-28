#!/usr/bin/env bash
# E3 network delay on the target (TARGET_SVC, default currencyservice).
#
#   scripts/exp/e3-delay.sh [--dry-run] [--repeat N] [--variants high:3,control:1]
#
# On the node of the target Pod, nsenter enters the Pod's network namespace and
# `tc qdisc add dev eth0 root netem delay <D>ms` delays what the Pod sends
# (SYN-ACK, health answers). HOLD_E3 seconds (default 180), then
# `tc qdisc del dev eth0 root`.
#
# Variants
#   high     D = 3 x the engine's WARN line (rounded up to 10 ms): must be caught.
#   control  D = the WARN line / 3: must NOT open a latency incident. When one
#            opens, it is recorded as a false positive.
# The WARN line is read from the Hub (the threshold drawn on the service's
# response chart). When the Hub does not give it, E3_WARN_LINE_MS is used (the
# engine's initial value: baseline 10 ms x3 and +50 ms = 60 ms, ADR-006 D4).
# E3_DELAY_HIGH_MS and E3_DELAY_CONTROL_MS set the delays by hand.
#
# Recovery (idempotent, also run by the exit trap): delete the root qdisc in the
# stored PID's namespace and in the container's current one.
set -uo pipefail
# shellcheck source-path=SCRIPTDIR
# shellcheck source=lib.sh
. "$(cd "$(dirname "$0")" && pwd)/lib.sh"

EXP_ID=e3-delay
EXP_DIR_NAME=E3   # folder under docs/experiments/
EXP_TITLE="E3 network delay: $TARGET_SVC"
EXP_VARIANTS="high:R,control:1"
EXP_HOLD=$HOLD_E3
D_POD=""
D_NODE=""
D_PID=""
D_HIGH=""
D_CTRL=""
D_USE=""
D_CHECKED=0

exp_variant_setup() {
	EXP_PRIMARY_KINDS="latency"
	EXP_PRIMARY_TARGETS="$TARGET_SVC"
	EXP_RELATED="dependency@frontend,latency@frontend"
	case "$VARIANT" in
	high)
		EXP_EXPECT=detect
		EXP_NOTE="netem delay = 3 x WARN line, must be detected"
		;;
	control)
		EXP_EXPECT=none
		EXP_NOTE="netem delay = WARN line / 3, must NOT be detected (a latency incident is a false positive)"
		;;
	esac
}

exp_prepare() {
	local line out
	discover_pod "$TARGET_SVC" D_POD D_NODE || return 0
	if [ "$RECOVER_MODE" = 1 ]; then
		ctr_pid "$D_NODE" "$D_POD" D_PID soft
		return 0
	fi
	ctr_pid "$D_NODE" "$D_POD" D_PID
	qnssh out netem-available "$D_NODE" 'sudo -n modinfo sch_netem >/dev/null && echo netem-available'
	[ "$out" = netem-available ] || die "sch_netem is not available on $D_NODE"
	if [ "$D_CHECKED" = 0 ]; then
		log_cmd "GET /api/v1/metrics?target=service:$TARGET_SVC&since=15m  -> the WARN threshold of the response chart (python3 exp_tool.py warn-line)"
		line=""
		if ! dry; then line=$(hubtool warn-line --service "$TARGET_SVC" 2>/dev/null); fi
		if [ -z "$line" ]; then
			line=$E3_WARN_LINE_MS
			say "the Hub gave no WARN line; using E3_WARN_LINE_MS=${line} ms"
		fi
		D_HIGH=${E3_DELAY_HIGH_MS:-$(awk -v l="$line" 'BEGIN { d = 3 * l; printf "%d", int((d + 9.999) / 10) * 10 }')}
		D_CTRL=${E3_DELAY_CONTROL_MS:-$(awk -v l="$line" 'BEGIN { d = int(l / 3 + 0.5); if (d < 1) d = 1; printf "%d", d }')}
		awk -v h="$D_HIGH" -v l="$line" 'BEGIN { exit !(h >= 3 * l) }' ||
			die "the high delay ${D_HIGH} ms is below 3 x the WARN line (${line} ms)"
		exp_note "WARN line ${line} ms: high delay ${D_HIGH} ms (>= 3x), control delay ${D_CTRL} ms (~1/3)"
		D_CHECKED=1
	fi
	exp_note "target $D_POD on $D_NODE, container main PID $D_PID"
}

exp_inject() {
	case "$VARIANT" in
	high) D_USE=$D_HIGH ;;
	control) D_USE=$D_CTRL ;;
	esac
	nssh "$D_NODE" "sudo -n nsenter -t $D_PID -n tc qdisc add dev eth0 root netem delay ${D_USE}ms"
}

# Show the qdisc once during the fault: the proof that netem was in place.
D_SHOWN=0
exp_tick() {
	local q
	[ "$D_SHOWN" = 1 ] && return 0
	qnssh q "qdisc netem root delay ${D_USE:-200}ms" "$D_NODE" "sudo -n nsenter -t $D_PID -n tc qdisc show dev eth0"
	exp_note "qdisc during the fault: ${q:-n/a}"
	D_SHOWN=1
}

d_clear() { # PID
	nssh "$D_NODE" "sudo -n nsenter -t $1 -n tc qdisc del dev eth0 root 2>/dev/null; true"
}

exp_recover() {
	local cur=""
	D_SHOWN=0
	[ -n "$D_NODE" ] || return 0
	[ -n "$D_PID" ] && d_clear "$D_PID"
	if [ -n "$D_POD" ]; then
		ctr_pid "$D_NODE" "$D_POD" cur soft
		if [ -n "$cur" ] && [ "$cur" != "$D_PID" ]; then d_clear "$cur"; fi
	fi
	return 0
}

exp_after_recover() {
	local q
	[ -n "$D_PID" ] || return 0
	qnssh q "qdisc noqueue 0: root refcnt 2" "$D_NODE" "sudo -n nsenter -t $D_PID -n tc qdisc show dev eth0"
	exp_note "qdisc after recovery: ${q:-n/a}"
	case "$q" in
	*netem*)
		warn "netem is STILL on $D_POD: clearing again"
		d_clear "$D_PID"
		;;
	esac
}

exp_main "$@"
