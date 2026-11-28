#!/usr/bin/env bash
# E5 node failure, run on the Mac. The VM of a node WITHOUT the Hub is stopped
# with utmctl for HOLD_E5 seconds (default 180), then started.
#
#   scripts/exp/e5-node.sh [--dry-run] [--repeat N] [--node master-N] [--isolate]
#
# The target is E5_NODE, or the first node with neither the Hub nor CoreDNS.
# The Hub node is refused (ADR-005: a Hub node failure is a separate experiment).
# etcd quorum (2 of 3) is checked before, during (at 60 s) and after. kubectl
# and the Hub query port must stay reachable while the target is down: the
# script moves HUB_URL and FRONTEND_URL to a surviving node when they point at
# the target, and refuses when the kubeconfig's API server is the target.
#
# Variants
#   vmstop   utmctl stop (a power cut). Recovery: utmctl start; then wait for
#            node Ready and for the Agent's heartbeat to be received again, and
#            compare the clocks.
#   isolate  (--isolate adds it, one round) the node stays up but its packets to
#            the Hub Pod are DROPped: "alive but not seen". Recovery deletes the
#            rules (comment k3s-exp-e5) over ssh.
#
# Expectation: Heartbeat missing 10 s -> suspected, 15 s -> unreachable, shown as
# "unreachable/suspected" (the cause cannot be known), the services of the node
# marked as affected.
set -uo pipefail
# shellcheck source-path=SCRIPTDIR
# shellcheck source=lib.sh
. "$(cd "$(dirname "$0")" && pwd)/lib.sh"

EXP_ID=e5-node
EXP_DIR_NAME=E5   # folder under docs/experiments/
EXP_TITLE="E5 node failure"
EXP_VARIANTS="vmstop:R"
EXP_HOLD=$HOLD_E5
EXP_RECOVER_TIMEOUT=${RECOVER_TIMEOUT_E5:-420}
E5_HUBNODE=""
E5_DNSNODE=""
E5_HUBPOD_IP=""
E5_SURVIVOR=""
read -r -a UTMF <<<"$UTM_STOP_FLAGS"

exp_parse_extra() {
	case "$1" in
	--node)
		E5_NODE=${2:-}
		EXP_EXTRA_SHIFT=2
		;;
	--isolate)
		EXP_VARIANTS="vmstop:R,isolate:1"
		EXP_EXTRA_SHIFT=1
		;;
	esac
}

url_host() { local u=${1#*://}; u=${u%%/*}; printf '%s' "${u%%:*}"; }
url_port() { local u=${1#*://}; u=${u%%/*}; printf '%s' "${u##*:}"; }

# Choose the target, refuse the Hub node, and keep every tool pointed at a node
# that stays up.
exp_pre_run() {
	local n srv tip sip
	if [ "$RECOVER_MODE" = 1 ]; then
		# Recovery only: no discovery that needs the dead node's API server.
		[ -n "$E5_NODE" ] || die "give the node: $0 --recover --node master-N [--variants isolate:1]"
		return 0
	fi
	qkc E5_HUBNODE master-3 -n "$HUB_NS" get pods -l app.kubernetes.io/component=hub -o 'jsonpath={.items[*].spec.nodeName}'
	qkc E5_DNSNODE master-2 -n kube-system get pods -l k8s-app=kube-dns -o 'jsonpath={.items[*].spec.nodeName}'
	[ -n "$E5_HUBNODE" ] || die "cannot find the Hub Pod's node"
	if [ -z "$E5_NODE" ]; then
		for n in $NODE_NAMES; do
			case " $E5_HUBNODE $E5_DNSNODE " in *" $n "*) continue ;; esac
			E5_NODE=$n
			break
		done
		if [ -z "$E5_NODE" ]; then
			for n in $NODE_NAMES; do
				case " $E5_HUBNODE " in *" $n "*) continue ;; esac
				E5_NODE=$n
				break
			done
		fi
	fi
	[ -n "$E5_NODE" ] || die "no node without the Hub to stop"
	case " $E5_HUBNODE " in
	*" $E5_NODE "*) die "$E5_NODE runs the Hub. A Hub node failure is not part of E5 (ADR-005); pick another node with --node." ;;
	esac
	case " $E5_DNSNODE " in
	*" $E5_NODE "*) warn "$E5_NODE also runs CoreDNS: cluster DNS goes down with it, which mixes into the result" ;;
	esac
	for n in $NODE_NAMES; do
		[ "$n" != "$E5_NODE" ] && { E5_SURVIVOR=$n; break; }
	done
	[ -n "$E5_SURVIVOR" ] || die "no surviving node"
	tip=$(node_ip "$E5_NODE")
	sip=$(node_ip "$E5_SURVIVOR")
	[ -n "$tip" ] && [ -n "$sip" ] || die "NODE_NAMES and NODE_IPS do not match"
	if [ "$(url_host "$HUB_URL")" = "$tip" ]; then
		HUB_URL="http://$sip:$(url_port "$HUB_URL")"
		say "HUB_URL pointed at the target node: now $E5_SURVIVOR's"
	fi
	if [ "$(url_host "$FRONTEND_URL")" = "$tip" ]; then
		FRONTEND_URL="http://$sip:$(url_port "$FRONTEND_URL")"
		say "FRONTEND_URL pointed at the target node: now $E5_SURVIVOR's"
	fi
	qkc srv https://surviving-node:6443 config view --minify -o 'jsonpath={.clusters[0].cluster.server}'
	srv=${srv#*://}
	srv=${srv%%:*}
	[ "$srv" = "$tip" ] && die "the kubeconfig's API server is $E5_NODE itself: kubectl would die with it. Use a kubeconfig that points at a node that stays up (KUBECTL=\"kubectl --server https://<other node>:6443\")."
	say "target node: $E5_NODE (Hub on $E5_HUBNODE, CoreDNS on ${E5_DNSNODE:-?}); survivor for the tools: $E5_SURVIVOR"
}

exp_variant_setup() {
	EXP_EXPECT=detect
	EXP_PRIMARY_KINDS="node"
	EXP_PRIMARY_TARGETS="$E5_NODE"
	case "$VARIANT" in
	vmstop) EXP_NOTE="utmctl stop of the VM of $E5_NODE" ;;
	isolate) EXP_NOTE="$E5_NODE stays up, packets to the Hub Pod dropped" ;;
	esac
}

etcd_check() { # LABEL
	local nodes rz ready
	qkc nodes "master-1 Ready" get nodes --no-headers
	qkc rz "[+]etcd ok" get --raw '/readyz?verbose'
	ready=$(printf '%s\n' "$nodes" | awk '$2 == "Ready" { n++ } END { print n + 0 }')
	exp_note "etcd check $1: nodes Ready=${ready}/$(printf '%s\n' "$nodes" | grep -c .), $(printf '%s\n' "$rz" | grep -E 'etcd' | tr '\n' ' ')"
	printf '%s' "$rz" | grep -q '^\[-\]etcd' && return 1
	return 0
}

exp_extra_preflight() {
	local out
	if ! command -v "$UTMCTL" >/dev/null 2>&1; then
		pf_fail "$UTMCTL is not on PATH (set UTMCTL)"
		return 1
	fi
	qrun out started "$UTMCTL" status "$(node_vm "$E5_NODE")"
	case "$out" in
	*started*) pf_ok "VM $(node_vm "$E5_NODE") is started" ;;
	*) pf_fail "VM $(node_vm "$E5_NODE") is not started ('$out')" ;;
	esac
	if etcd_check preflight; then pf_ok "etcd quorum: all members answer"; else pf_fail "etcd is not ok before the experiment"; fi
}

exp_prepare() {
	local out
	[ "$RECOVER_MODE" = 1 ] && [ "$VARIANT" = isolate ] && return 0
	qkc out "" get pods -A --field-selector "spec.nodeName=$E5_NODE" \
		-o 'custom-columns=NS:.metadata.namespace,NAME:.metadata.name,READY:.status.containerStatuses[0].ready' --no-headers
	exp_note "Pods on $E5_NODE: $(printf '%s' "$out" | awk '{ printf "%s/%s ", $1, $2 }')"
	if [ "$VARIANT" = isolate ]; then
		qkc E5_HUBPOD_IP 10.42.2.9 -n "$HUB_NS" get pods -l app.kubernetes.io/component=hub -o 'jsonpath={.items[0].status.podIP}'
		[ -n "$E5_HUBPOD_IP" ] || die "no Hub Pod IP"
	fi
}

exp_inject() {
	case "$VARIANT" in
	vmstop) run "$UTMCTL" stop "${UTMF[@]+"${UTMF[@]}"}" "$(node_vm "$E5_NODE")" ;;
	isolate) nssh "$E5_NODE" "for ch in FORWARD OUTPUT; do sudo -n iptables -I \$ch 1 -d $E5_HUBPOD_IP -j DROP -m comment --comment k3s-exp-e5 || exit 1; done" ;;
	esac
}

E5_QUORUM_DONE=0
exp_tick() {
	if [ "$1" -ge 60 ] && [ "$E5_QUORUM_DONE" = 0 ]; then
		E5_QUORUM_DONE=1
		etcd_check "during the fault (2 of 3 must stay)" || warn "etcd does NOT look ok during the fault"
	fi
}

e5_unisolate() {
	nssh "$E5_NODE" "for ch in FORWARD OUTPUT; do sudo -n iptables -S \$ch </dev/null | grep -- 'k3s-exp-e5' | sed 's/^-A /-D /' | while read -r r; do sudo -n iptables \$r </dev/null; done; done; true"
}

exp_recover() {
	local st
	E5_QUORUM_DONE=0
	[ -n "$E5_NODE" ] || return 0
	case "$VARIANT" in
	vmstop)
		qrun st stopped "$UTMCTL" status "$(node_vm "$E5_NODE")"
		case "$st" in
		*started*) log_cmd "# the VM is already started: nothing to do" ;;
		*) run "$UTMCTL" start "$(node_vm "$E5_NODE")" ;;
		esac
		;;
	isolate) e5_unisolate ;;
	esac
}

exp_after_recover() {
	local deadline ts ms out lines n t0 t1 ep st="" rc=1
	if dry; then
		say "[dry-run] would wait for node Ready and for the Agent's heartbeat to be received again, then re-check etcd and the clocks"
		return 0
	fi
	if [ "$VARIANT" = vmstop ]; then
		say "waiting for $E5_NODE to be Ready again (up to 420 s)"
		deadline=$(($(date +%s) + 420))
		while [ "$(date +%s)" -lt "$deadline" ]; do
			qkc out "" get node "$E5_NODE" -o 'jsonpath={.status.conditions[?(@.type=="Ready")].status} {.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
			read -r st ts <<<"$out"
			if [ "$st" = True ]; then
				ms=$(hubtool isoms "$ts" 2>/dev/null) || ms=""
				exp_restored "node Ready" "$ms"
				break
			fi
			sleep 5
		done
		[ "$st" = True ] || warn "$E5_NODE is not Ready after 420 s"
	fi
	say "waiting for the Agent heartbeat of $E5_NODE to be received again (up to 300 s)"
	deadline=$(($(date +%s) + 300))
	while [ "$(date +%s)" -lt "$deadline" ]; do
		out=$(hubtool node-healthy --node "$E5_NODE" --after-ms "$REC0")
		rc=$?
		if [ $rc -eq 0 ]; then
			ev agent_heartbeat_seen "node=$E5_NODE" "detail=$out"
			say "heartbeat received again ($out)"
			break
		fi
		sleep 3
	done
	[ $rc -eq 0 ] || warn "no healthy heartbeat of $E5_NODE after 300 s"
	etcd_check "after recovery" || warn "etcd does not look ok after recovery"
	lines=""
	for n in $NODE_NAMES; do
		t0=$(now_ms)
		ep=$(ssh "${SSHO[@]}" "$(node_target "$n")" -- 'date -u +%s.%N' 2>/dev/null)
		t1=$(now_ms)
		log_cmd "ssh $n -- date -u +%s.%N"
		lines="$lines$n $t0 $t1 ${ep:-0}
"
	done
	out=$(printf '%s' "$lines" | hubtool clockdiff --max-s "$CLOCK_MAX_SKEW_S" 2>&1)
	exp_note "clocks after recovery: $out"
	case "$out" in
	FAIL*) warn "the clocks disagree after the restart. Fix them before the next round (scripts/clock-check.sh prints the fix)." ;;
	esac
}

exp_main "$@"
