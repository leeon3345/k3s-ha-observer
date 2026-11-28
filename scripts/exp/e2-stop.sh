#!/usr/bin/env bash
# E2-a service stop on the frontend home path (TARGET_SVC, default
# currencyservice).
#
#   scripts/exp/e2-stop.sh [--dry-run] [--repeat N] [--variants scale:3,delete:1]
#
# Variants
#   scale   replicas 0 for HOLD_E2A seconds (default 120), then back to the
#           original value.
#   delete  `kubectl delete pod`: the Deployment recreates it at once. Nobody
#           acts after the injection, so there is no recovery action. The run
#           records whether the Hub catches it at all or the outage is too short
#           to be seen: both are results.
#
# Recovery (idempotent, also run by the exit trap): scale back to the original
# replicas (ORIG_REPLICAS, default what was read, or 1 when it was 0).
set -uo pipefail
# shellcheck source-path=SCRIPTDIR
# shellcheck source=lib.sh
. "$(cd "$(dirname "$0")" && pwd)/lib.sh"

EXP_ID=e2-stop
EXP_DIR_NAME=E2-a   # folder under docs/experiments/
EXP_TITLE="E2-a service stop: $TARGET_SVC"
EXP_VARIANTS="scale:R,delete:R"
EXP_HOLD=$HOLD_E2A
HOLD_E2A_DELETE=${HOLD_E2A_DELETE:-60}
E2_POD=""
E2_NODE=""
E2_ORIG=${ORIG_REPLICAS:-}

exp_variant_setup() {
	EXP_EXPECT=detect
	EXP_PRIMARY_KINDS="availability"
	EXP_PRIMARY_TARGETS="$TARGET_SVC"
	EXP_RELATED="dependency@frontend,latency@frontend,availability@frontend"
	case "$VARIANT" in
	scale)
		EXP_HOLD=$HOLD_E2A
		EXP_NOTE="replicas ${E2_ORIG:-1} -> 0 for ${EXP_HOLD}s, then back"
		;;
	delete)
		EXP_HOLD=$HOLD_E2A_DELETE
		EXP_NO_RECOVERY_ACTION=1
		EXP_NOTE="kubectl delete pod; the Deployment recreates it (no recovery action)"
		;;
	esac
}

exp_prepare() {
	local rep
	if [ "$RECOVER_MODE" = 1 ]; then return 0; fi
	qkc rep 1 -n "$NS" get deploy "$TARGET_SVC" -o 'jsonpath={.spec.replicas}'
	if [ -z "$E2_ORIG" ]; then
		case "$rep" in '' | 0 | *[!0-9]*) E2_ORIG=1 ;; *) E2_ORIG=$rep ;; esac
	fi
	discover_pod "$TARGET_SVC" E2_POD E2_NODE
	exp_note "target $TARGET_SVC, pod $E2_POD on $E2_NODE, original replicas $E2_ORIG"
}

exp_inject() {
	case "$VARIANT" in
	scale) kc -n "$NS" scale "deploy/$TARGET_SVC" --replicas=0 ;;
	delete) kc -n "$NS" delete pod "$E2_POD" --wait=false ;;
	esac
}

# Idempotent: scaling to the value it already has changes nothing.
exp_recover() {
	kc -n "$NS" scale "deploy/$TARGET_SVC" --replicas="${E2_ORIG:-1}"
}

# Wait for a Ready Pod other than the one that was there; its Ready time is the
# observer-independent "really back" time.
exp_after_recover() {
	local out name ready deadline ts ms found=""
	if dry; then
		say "[dry-run] would poll for a Ready Pod other than ${E2_POD} (up to 120 s) and record its Ready time"
		return 0
	fi
	deadline=$(($(date +%s) + 120))
	while [ "$(date +%s)" -lt "$deadline" ]; do
		qkc out "" -n "$NS" get pods -l "app=$TARGET_SVC" \
			-o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
		while read -r name ready; do
			if [ "$name" != "$E2_POD" ] && [ "$ready" = True ]; then found=$name; fi
		done <<<"$out"
		[ -n "$found" ] && break
		sleep 2
	done
	if [ -z "$found" ]; then
		warn "no new Ready Pod within 120 s"
		return 0
	fi
	qkc ts "" -n "$NS" get pod "$found" -o 'jsonpath={.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
	ms=$(hubtool isoms "$ts" 2>/dev/null) || ms=""
	exp_restored "new Pod Ready" "$ms"
}

exp_main "$@"
