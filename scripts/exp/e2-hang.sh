#!/usr/bin/env bash
# E2-b no answer: the process is alive but handles no request. The main process
# of the target container gets SIGSTOP from the node (via crictl) for HOLD_E2B
# seconds (default 120) and SIGCONT afterwards.
#
#   scripts/exp/e2-hang.sh [--dry-run] [--repeat N] [--hold S]
#
# What to look at: the Pod stays Running; the Hub should call it DOWN or
# suspected because probes time out, with a cause that differs from "process
# stopped" (`unresponsive` against `process_stopped_or_no_backend`). Pod phase,
# Ready and restartCount are recorded every 30 s: kubelet's readiness probe
# fails after ~30 s and a liveness failure would restart the container.
#
# Recovery (idempotent, also run by the exit trap): SIGCONT to the stored PID
# and to the container's current PID.
set -uo pipefail
# shellcheck source-path=SCRIPTDIR
# shellcheck source=lib.sh
. "$(cd "$(dirname "$0")" && pwd)/lib.sh"

EXP_ID=e2-hang
EXP_DIR_NAME=E2-b   # folder under docs/experiments/
EXP_TITLE="E2-b no answer (SIGSTOP): $TARGET_SVC"
EXP_VARIANTS="hang:R"
EXP_HOLD=$HOLD_E2B
H_POD=""
H_NODE=""
H_PID=""

exp_variant_setup() {
	EXP_EXPECT=detect
	EXP_PRIMARY_KINDS="availability"
	EXP_PRIMARY_TARGETS="$TARGET_SVC"
	EXP_RELATED="dependency@frontend,latency@frontend,availability@frontend"
	EXP_NOTE="kill -STOP on the main process of $TARGET_SVC for ${EXP_HOLD}s"
}

exp_prepare() {
	discover_pod "$TARGET_SVC" H_POD H_NODE || return 0
	if [ "$RECOVER_MODE" = 1 ]; then
		ctr_pid "$H_NODE" "$H_POD" H_PID soft
		return 0
	fi
	ctr_pid "$H_NODE" "$H_POD" H_PID
	exp_note "target $H_POD on $H_NODE, container main PID $H_PID"
	pod_state before
}

pod_state() { # LABEL
	local st
	qkc st "Running ready=true restarts=0" -n "$NS" get pod "$H_POD" \
		-o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
	exp_note "pod $H_POD $1: ${st:-n/a}"
}

exp_inject() {
	nssh "$H_NODE" "sudo -n kill -STOP $H_PID"
}

exp_tick() {
	pod_state "at ${1}s"
}

exp_recover() {
	local cur=""
	[ -n "$H_NODE" ] || return 0
	[ -n "$H_PID" ] && nssh "$H_NODE" "sudo -n kill -CONT $H_PID 2>/dev/null; true"
	# The container may have been restarted: continue its current process too.
	if [ -n "$H_POD" ]; then
		ctr_pid "$H_NODE" "$H_POD" cur soft
		if [ -n "$cur" ] && [ "$cur" != "$H_PID" ]; then
			nssh "$H_NODE" "sudo -n kill -CONT $cur 2>/dev/null; true"
		fi
	fi
	return 0
}

# The Pod may have left Ready while the process was stopped. When it did, its
# return to Ready (after the injection) is the independent "back" time.
exp_after_recover() {
	local ts ms deadline
	if dry; then
		say "[dry-run] would record the Pod's Ready transition time if it left Ready"
		return 0
	fi
	pod_state "after recovery"
	deadline=$(($(date +%s) + ${HANG_READY_WAIT_S:-25}))
	while [ "$(date +%s)" -lt "$deadline" ]; do
		qkc ts "" -n "$NS" get pod "$H_POD" -o 'jsonpath={.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
		ms=$(hubtool isoms "$ts" 2>/dev/null) || ms=""
		if [ -n "$ms" ] && [ "$ms" -ge "$INJ0" ]; then
			exp_restored "Pod Ready transition" "$ms"
			return 0
		fi
		sleep 3
	done
	exp_note "the Pod never left Ready (no independent recovery signal)"
}

exp_main "$@"
