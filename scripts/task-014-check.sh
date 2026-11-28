#!/usr/bin/env bash
# The human checks of TASK-014 that need the cluster (AC8~AC10, ADR-011 V2, V6,
# V7). One file, one subcommand per check. Everything it runs only READS: the
# cluster (`kubectl get`, `logs`) and the Hub's query port. Every command that
# changes the cluster (applying manifests, scaling a Deployment, the E4 policy)
# is PRINTED for you to run (Playbook §7.4·§7.5). The AI session runs none of
# this and holds no token.
#
#   where     subcommand            what                                    item
#   --------  --------------------  --------------------------------------  ------
#   Mac       transfer              print the scp commands that move deploy/ AC8
#                                   and scripts/ to master-1
#   Mac       apply-order           print the build, the digest commit and  AC8
#                                   the apply order (nothing is run)
#   master-1  ac8                   collectors Ready, their logs, the       AC8
#                                   security fields (then run verify.sh)
#   master-1  v2                    the Edge table against the upstream     AC9, V2
#                                   architecture: recall and precision, per
#                                   Edge, while ob-traffic.sh runs
#   master-1  v7 steps              the E4 sequence to follow               AC9, V7
#   master-1  v7 snapshot <label>   what the screen shows for the callers   AC9, V7
#                                   of productcatalogservice, appended to
#                                   the record file
#   master-1  v6 steps              how to make a new path, and to stop it  AC10, V6
#   master-1  v6 appear FROM TO     seconds until FROM -> TO is an Edge     AC10, V6
#   master-1  v6 idle FROM TO       when FROM -> TO turns idle after the    AC10, V6
#                                   traffic stopped
#   master-1  v6 check FROM TO      is the Edge active, and is its          AC10, V6
#                                   last_activity_at recent? (before you
#                                   stop the traffic)
#   master-1  v6 watch FROM TO [S [M]]  every S seconds (default 30) for M
#                                   minutes (default 12): state,            AC10, V6
#                                   last_activity_at, new connections; then
#                                   idle time against last_activity_at + 10 min
#
# Every subcommand but `transfer` and `apply-order` runs on master-1: kubectl
# (`KUBECTL="sudo k3s kubectl"`) and the Hub's NodePort are reachable there.
# It reads the dashboard token from the Secret into a shell variable and hands
# it to curl on stdin, never on a command line, and prints no token. A token
# already in the environment (TOKEN=...) is used instead of reading the Secret;
# it is never written to a file.
#
# The traffic itself is the experiment's: scripts/ob-traffic.sh run on the Mac
# (ADR-011 D6). It must be running for `v2`, and its start and stop times go in
# the record (the file below carries the UTC time of every line).
#
# Environment
#   KUBECTL        kubectl command, e.g. "sudo k3s kubectl"
#   HUB_QUERY_URL  query port, default http://192.168.64.11:30080 (NodePort).
#                  Use a node that is up: any node's NodePort reaches the Hub.
#   STATE_DIR      where the record file is kept, default $HOME/.task014
#   OB_NS, HUB_NS  Namespaces, defaults online-boutique and observer-system
set -uo pipefail

KUBECTL_BIN=${KUBECTL:-kubectl}
MASTER_HOST=${MASTER_HOST:-192.168.64.11}
MASTER_USER=${MASTER_USER:-leeon}
HUB_QUERY_URL=${HUB_QUERY_URL:-http://$MASTER_HOST:30080}
STATE_DIR=${STATE_DIR:-$HOME/.task014}
OB_NS=${OB_NS:-online-boutique}
HUB_NS=${HUB_NS:-observer-system}
NET_NS=observer-net
RECORD=$STATE_DIR/record.txt

die() {
	printf 'ERROR: %s\n' "$1" >&2
	exit 1
}

usage() {
	awk 'NR == 1 { next } /^#/ { sub(/^# ?/, ""); print; next } { exit }' "$0"
	exit "${1:-0}"
}

kube() {
	# shellcheck disable=SC2086
	$KUBECTL_BIN "$@"
}

head2() { printf '\n== %s\n' "$1"; }
utc() { date -u +%Y-%m-%dT%H:%M:%SZ; }

# ---------------------------------------------------------------------- Mac

transfer() {
	local repo_root
	repo_root=$(cd "$(dirname "$0")/.." && pwd)
	cat <<TXT
== on the Mac: send deploy/ and scripts/ to master-1 ==
(run it in the repository on the commit you built the image from; each command
asks for the password of ${MASTER_USER}@${MASTER_HOST})

  ssh ${MASTER_USER}@${MASTER_HOST} 'mkdir -p ~/k3s-ha-observer'
  scp -r "${repo_root}/deploy" "${repo_root}/scripts" ${MASTER_USER}@${MASTER_HOST}:~/k3s-ha-observer/

== on master-1 ==

  ssh ${MASTER_USER}@${MASTER_HOST}
  cd ~/k3s-ha-observer
  chmod +x scripts/*.sh
  export KUBECTL="sudo k3s kubectl"
TXT
}

apply_order() {
	cat <<TXT
Nothing here is run. The order, with where each step runs. Read it once whole
before the first one: step 2 restarts the Hub and the Agents, which breaks the
record of a running experiment (E1~E5), so pick the time for it first.

1. Mac, in the repository, on a clean tree at the commit to publish:

     scripts/build-push.sh

   It builds linux/arm64, pushes to Docker Hub (a public repository) and prints
   the index digest. Tell the session the digest. The session then commits the
   new digest into deploy/40, 50 and 60 on the Task branch (build-push.sh
   --write-manifests does the same rewrite). That commit waits for your word.

2. Mac -> master-1: \`$0 transfer\` prints the scp commands.

3. master-1, in this order (each applies, none is run by the session):

     $KUBECTL_BIN apply -f deploy/00-namespace.yaml      # observer-net, PSA privileged
     scripts/apply.sh --dry-run                          # every manifest, server-side
     scripts/apply.sh                                    # 00, 10, 20, 30, 40, 50, 60 in order

   What each file does to what is running:
     00  adds observer-net; observer-system is unchanged
     10  adds the collector ServiceAccount; the others are unchanged
     30  adds the six collector source addresses to the Hub's ingress rule; no
         Pod restarts
     40  the Hub restarts when its digest changed (Recreate: a short gap, the
         Agents buffer and retry)
     50  the Agents restart when their digest changed
     60  starts the collectors (new)

4. master-1: wait, then verify.

     $KUBECTL_BIN -n ${HUB_NS} rollout status deployment/observer-hub --timeout=120s
     $KUBECTL_BIN -n ${NET_NS} rollout status daemonset/observer-collector --timeout=120s
     scripts/verify.sh
     scripts/task-014-check.sh ac8

   verify.sh decides the ipBlock: every node's collector must have reached the
   Hub with 200, and the Agent token on /v1/flows must be refused 403.

Roll back (the collectors only): $KUBECTL_BIN delete -f deploy/60-collector-daemonset.yaml
TXT
}

# ---------------------------------------------------------------- master-1

need_tools() {
	command -v "${KUBECTL_BIN%% *}" >/dev/null 2>&1 || die "kubectl not found (set KUBECTL, e.g. \"sudo k3s kubectl\")"
	command -v curl >/dev/null 2>&1 || die "curl not found"
	command -v python3 >/dev/null 2>&1 || die "python3 not found"
}

TOKEN=${TOKEN:-}
load_token() {
	[ -n "$TOKEN" ] && return 0
	TOKEN=$(kube -n "$HUB_NS" get secret observer-dashboard-token -o jsonpath='{.data.token}' 2>/dev/null | base64 -d 2>/dev/null)
	[ -n "$TOKEN" ] || die "cannot read secret $HUB_NS/observer-dashboard-token"
}

# hub_get PATH: the body of a GET on the query port. The token goes to curl on
# stdin, never on a command line.
hub_get() {
	printf 'header = "Authorization: Bearer %s"\n' "$TOKEN" | curl -fsS -m 15 -K - "$HUB_QUERY_URL$1"
}

record() {
	mkdir -p "$STATE_DIR" || return 0
	printf '%s %s\n' "$(utc)" "$1" >>"$RECORD"
}

# ---------------------------------------------------------------------- AC8

ac8() {
	need_tools
	head2 "AC8: the collectors ($NET_NS)"
	kube -n "$NET_NS" get daemonset observer-collector -o wide || die "no DaemonSet observer-collector in $NET_NS"
	kube -n "$NET_NS" get pods -l app.kubernetes.io/component=collector -o wide
	local want have
	want=$(kube -n "$NET_NS" get daemonset observer-collector -o jsonpath='{.status.desiredNumberScheduled}')
	have=$(kube -n "$NET_NS" get daemonset observer-collector -o jsonpath='{.status.numberReady}')
	if [ "${want:-0}" -gt 0 ] && [ "${have:-0}" = "$want" ]; then
		printf '  PASS  Ready %s/%s\n' "$have" "$want"
	else
		printf '  FAIL  Ready %s/%s\n' "${have:-0}" "${want:-?}"
	fi

	head2 "what each collector says (last lines; the status line comes once a minute)"
	kube -n "$NET_NS" logs -l app.kubernetes.io/component=collector --tail=4 --prefix 2>&1 | cut -c1-300

	head2 "the security fields as the Pod has them"
	kube -n "$NET_NS" get pods -l app.kubernetes.io/component=collector \
		-o jsonpath='{range .items[*]}{.metadata.name}{"  node="}{.spec.nodeName}{" hostNetwork="}{.spec.hostNetwork}{" uid="}{.spec.securityContext.runAsUser}{" privileged="}{.spec.containers[0].securityContext.privileged}{" ape="}{.spec.containers[0].securityContext.allowPrivilegeEscalation}{" rorfs="}{.spec.containers[0].securityContext.readOnlyRootFilesystem}{" add="}{.spec.containers[0].securityContext.capabilities.add}{" drop="}{.spec.containers[0].securityContext.capabilities.drop}{" automount="}{.spec.automountServiceAccountToken}{"\n"}{end}'
	printf '\nSend this output and the output of scripts/verify.sh as the AC8 record.\n'
}

# ---------------------------------------------------------------------- V2

# The edges of the upstream architecture (GoogleCloudPlatform/microservices-demo)
# that a browsing, cart and order session produces, as names in this cluster.
EXPECTED='external>frontend
frontend>adservice
frontend>cartservice
frontend>checkoutservice
frontend>currencyservice
frontend>productcatalogservice
frontend>recommendationservice
frontend>shippingservice
checkoutservice>cartservice
checkoutservice>currencyservice
checkoutservice>emailservice
checkoutservice>paymentservice
checkoutservice>productcatalogservice
checkoutservice>shippingservice
recommendationservice>productcatalogservice
cartservice>redis-cart'

topo_json() {
	load_token
	hub_get /api/v1/topology || die "the Hub's query port did not answer ($HUB_QUERY_URL)"
}

v2() {
	need_tools
	local json
	json=$(topo_json) || exit 1
	head2 "V2: observed Edges against the upstream architecture ($(utc))"
	printf 'Run scripts/ob-traffic.sh run on the Mac (it must include an order: OB_ORDER_EVERY) a minute before this.\n\n'
	printf '%s' "$json" | EXPECTED="$EXPECTED" python3 -c '
import json, os, sys
d = json.load(sys.stdin)
expected = [l for l in os.environ["EXPECTED"].splitlines() if l]
edges = {}
hidden_obs = hidden_sys = 0
for e in d.get("edges") or []:
    # The screen hides these by default (ADR-011 D6, TASK-016 Q5); they are not
    # application calls, so they stay out of recall and precision.
    if e.get("observer"):
        hidden_obs += 1
        continue
    if e.get("system"):
        hidden_sys += 1
        continue
    edges[(e["from"], e["to"])] = e
hit = 0
print("%-52s %-8s %-6s %5s %5s %5s  %s" % ("expected edge", "state", "via", "new1m", "open", "fail", "last seen"))
for x in expected:
    f, t = x.split(">")
    e = edges.get((f, t))
    if e is None:
        print("%-52s %s" % (x, "MISSING"))
        continue
    hit += 1
    print("%-52s %-8s %-6s %5s %5s %5s  %s" % (x, e.get("state", "?"), "yes" if e.get("via_service") else "-", e.get("new_conns_1m"), e.get("active_conns"), e.get("failed_attempts_1m"), e.get("last_seen_at", "")))
extra = [k for k in edges if "%s>%s" % k not in expected]
print()
print("recall    %d/%d = %.0f%%" % (hit, len(expected), 100.0 * hit / len(expected)))
seen = hit + len(extra)
print("precision %d/%d = %.0f%%  (observed Edges that are in the upstream list)" % (hit, seen, 100.0 * hit / seen if seen else 0))
if extra:
    print("not in the upstream list (look at each: a real call, or a misclassification?):")
    for k in sorted(extra):
        e = edges[k]
        print("  %s>%s  state=%s via=%s" % (k[0], k[1], e.get("state"), e.get("via_service", "")))
print("left out (hidden by default): observer %d, system %d" % (hidden_obs, hidden_sys))
print("collectors stopped:", ",".join(d.get("collectors_stopped") or []) or "none")
' | tee -a "${TMPDIR:-/tmp}/task014-v2.$$"
	record "v2 $(grep -E '^(recall|precision)' "${TMPDIR:-/tmp}/task014-v2.$$" | tr '\n' ' ')"
	rm -f "${TMPDIR:-/tmp}/task014-v2.$$"
	printf '\nPaste the table into the Task (ADR-011 V2). A MISSING Edge means no traffic made it in this window, or the origin node has no entry (ADR-011 D2 "남는 위험"); say which.\n'
}

# ---------------------------------------------------------------------- V7

v7_steps() {
	cat <<TXT
V7 / AC9: what the screen does while E4 blocks the path to productcatalogservice
(docs/experiments/PROCEDURES.md "E4"; the procedure and the record are TASK-013's,
this adds the topology column).

 1. Traffic on: scripts/ob-traffic.sh run on the Mac, kept running to the end.
 2. Before:     scripts/task-014-check.sh v7 snapshot before
 3. Apply the E4 policy yourself (this changes the cluster):

      $KUBECTL_BIN apply -f deploy/experiments/e4-deny-productcatalog.yaml

 4. During, at 15 s, 45 s and 90 s after step 3:

      scripts/task-014-check.sh v7 snapshot during-15s     (then during-45s, during-90s)

 5. Roll back yourself:

      $KUBECTL_BIN -n ${OB_NS} delete -f deploy/experiments/e4-deny-productcatalog.yaml

 6. After, at 30 s and 90 s:

      scripts/task-014-check.sh v7 snapshot after-30s      (then after-90s)

What to read in the snapshots (ADR-011 Consequences, E4): the block is on the
target's ingress, so the caller's node should keep an unanswered SYN_SENT entry
and \`fail\` should rise on the callers' Edges. That is an assumption the run
confirms or refutes; write down which. If \`fail\` stays 0 while the business
call fails, say so: it is the E4 blind spot of ADR-011, not a result to hide.
Take the screenshot of the topology tab at the same moments (red dotted Edges).
TXT
}

# callers of productcatalogservice, the Edges E4 cuts
V7_EDGES='frontend>productcatalogservice
checkoutservice>productcatalogservice
recommendationservice>productcatalogservice'

v7_snapshot() {
	local label=${1:-} json
	[ -n "$label" ] || die "usage: v7 snapshot <label>   (before, during-15s, after-30s, ...)"
	need_tools
	json=$(topo_json) || exit 1
	head2 "V7 snapshot '$label' ($(utc))"
	local out
	out=$(printf '%s' "$json" | V7_EDGES="$V7_EDGES" python3 -c '
import json, os, sys
d = json.load(sys.stdin)
edges = {(e["from"], e["to"]): e for e in d.get("edges") or []}
nodes = {n["name"]: n for n in d.get("nodes") or []}
print("target productcatalogservice state=%s" % (nodes.get("productcatalogservice", {}).get("state") or "?"))
for x in os.environ["V7_EDGES"].splitlines():
    f, t = x.split(">")
    e = edges.get((f, t))
    if e is None:
        print("  %-48s no Edge" % x)
        continue
    rtt = e.get("rtt_ms")
    print("  %-48s state=%-6s new1m=%s open=%s fail=%s probe_rtt=%s probe_timeout=%s last_seen=%s" % (
        x, e.get("state"), e.get("new_conns_1m"), e.get("active_conns"), e.get("failed_attempts_1m"),
        "-" if rtt is None else "%.1fms" % rtt, "yes" if e.get("probe_timeout") else "no", e.get("last_seen_at")))
print("collectors stopped: %s" % (",".join(d.get("collectors_stopped") or []) or "none"))
')
	printf '%s\n' "$out"
	printf '%s\n' "$out" | while IFS= read -r line; do record "v7 $label $line"; done
	printf '\nAppended to %s\n' "$RECORD"
}

# ---------------------------------------------------------------------- V6

v6_steps() {
	cat <<TXT
V6 / AC10: a new path appears within 20 seconds, and goes idle ten minutes
after it stops.

Make a path that is not an Edge right now. Look first (it only reads):

  scripts/task-014-check.sh v6 appear checkoutservice emailservice 2

(an immediate "already an Edge" means pick another path). Two ways to make one:

 a. An order: the order flow starts checkoutservice -> emailservice and
    checkoutservice -> paymentservice. On the Mac:
      OB_BASE=http://<a node IP>:30349 OB_ORDER_EVERY=1 scripts/ob-traffic.sh run
    Stop it with Ctrl-C when you want the path to go quiet.
 b. Cut and restore a Deployment (this changes the cluster):
      $KUBECTL_BIN -n ${OB_NS} scale deployment emailservice --replicas=0
      $KUBECTL_BIN -n ${OB_NS} scale deployment emailservice --replicas=1
    The Edge goes gone when its connection leaves the table and comes back as a
    new one when the Deployment is up and called.

Before anything: the clocks of the Mac and the three nodes must agree (a node
that was behind made the Hub's times wrong by 1 h 12 min on 2026-11-27), and
the Mac must not sleep while this runs:

  Mac:  scripts/clock-check.sh        (compares date -u; prints the fix, runs none)
  Mac:  caffeinate -dims              (leave it running in its own terminal)

Then, in this order and with no gap:

  0. when the path is an Edge and you are about to stop its traffic:
       scripts/task-014-check.sh v6 check checkoutservice emailservice
     It says whether the Edge is active and last_activity_at is recent. Stop
     the traffic only when it says READY.
  1. start the path (a or b), and in the same breath
       scripts/task-014-check.sh v6 appear checkoutservice emailservice
     It prints the seconds from the moment it started until the Edge is there.
     AC10 asks for 20 s or less. Note the time you started the path as well:
     the script counts from its own start.
  2. let it run a minute, then stop the traffic (Ctrl-C of ob-traffic.sh)
  3. scripts/task-014-check.sh v6 watch checkoutservice emailservice
     It records, every 30 s for 12 minutes, the state, last_activity_at and the
     new connections of the Edge, then compares the time it turned idle with
     last_activity_at + 10 minutes (AC10 / V6 expect the two to agree). An
     ESTABLISHED connection whose timeout is reset by keepalive can hold it
     active longer (ADR-011 V13), and if so that is the finding.
     (v6 idle FROM TO is the shorter form that only waits for idle.)
TXT
}

edge_state() { # edge_state FROM TO -> "state|last_seen|new1m|open|last_activity"  or "absent"
	topo_json | python3 -c '
import json, sys
d = json.load(sys.stdin)
for e in d.get("edges") or []:
    if e["from"] == sys.argv[1] and e["to"] == sys.argv[2]:
        print("%s|%s|%s|%s|%s" % (e.get("state"), e.get("last_seen_at"), e.get("new_conns_1m"), e.get("active_conns"), e.get("last_activity_at", "-")))
        sys.exit(0)
print("absent")
' "$1" "$2"
}

v6_appear() {
	local from=${1:-} to=${2:-} limit=${3:-60} st t0
	[ -n "$from" ] && [ -n "$to" ] || die "usage: v6 appear FROM TO [seconds to wait, default 60]"
	need_tools
	load_token
	head2 "V6: waiting for $from -> $to ($(utc), up to ${limit}s)"
	st=$(edge_state "$from" "$to") || die "the Hub's query port did not answer"
	if [ "$st" != absent ]; then
		printf '  already an Edge: %s\n  Pick a path that is not one yet, or wait for it to be gone (v6 steps).\n' "$st"
		return 1
	fi
	t0=$SECONDS
	while [ $((SECONDS - t0)) -lt "$limit" ]; do
		st=$(edge_state "$from" "$to") || st=error
		case $st in
		absent | error) sleep 2 ;;
		*)
			printf '  Edge appeared %ds after this started: %s\n' "$((SECONDS - t0))" "$st"
			record "v6 appear $from>$to after=$((SECONDS - t0))s $st"
			if [ $((SECONDS - t0)) -le 20 ]; then printf '  PASS  within 20 s (AC10)\n'; else printf '  FAIL  over 20 s (AC10)\n'; fi
			return 0
			;;
		esac
	done
	printf '  FAIL  no Edge within %ss\n' "$limit"
	record "v6 appear $from>$to none-within=${limit}s"
	return 1
}

v6_idle() {
	local from=${1:-} to=${2:-} st t0 state
	[ -n "$from" ] && [ -n "$to" ] || die "usage: v6 idle FROM TO"
	need_tools
	load_token
	head2 "V6: following $from -> $to until idle ($(utc), up to 14 minutes)"
	t0=$SECONDS
	while [ $((SECONDS - t0)) -lt 840 ]; do
		st=$(edge_state "$from" "$to") || st=error
		state=${st%%|*}
		printf '  +%4ds  %s\n' "$((SECONDS - t0))" "$st"
		case $state in
		idle)
			record "v6 idle $from>$to after=$((SECONDS - t0))s $st"
			printf '  Edge idle %ds after this started. Count from the moment the traffic stopped, not from here.\n' "$((SECONDS - t0))"
			return 0
			;;
		gone)
			record "v6 idle $from>$to went-gone-first after=$((SECONDS - t0))s $st"
			printf '  Edge went GONE before it was idle: its connection left the table (V6 allows either; write down which).\n'
			return 0
			;;
		esac
		sleep 30
	done
	record "v6 idle $from>$to not-idle-within=840s"
	printf '  Edge still not idle after 14 minutes: something keeps the connection active (V13: keepalive). Write it down.\n'
	return 1
}


# edge_row FROM TO -> "state<TAB>last_activity<TAB>new1m<TAB>open<TAB>last_seen" or "absent"
edge_row() {
	topo_json | python3 -c '
import json, sys
d = json.load(sys.stdin)
for e in d.get("edges") or []:
    if e["from"] == sys.argv[1] and e["to"] == sys.argv[2]:
        print("\t".join(str(x) for x in (e.get("state"), e.get("last_activity_at", "-"), e.get("new_conns_1m"), e.get("active_conns"), e.get("last_seen_at", "-"))))
        sys.exit(0)
print("absent")
' "$1" "$2"
}

# age_s ISO8601Z -> whole seconds from that time to now (UTC), "-" if unusable
age_s() {
	python3 -c '
import sys
from datetime import datetime, timezone
def parse(s):
    s = s.rstrip("Z")
    if "." in s:
        base, frac = s.split(".", 1)
        s = base + "." + frac[:6].ljust(6, "0")
    return datetime.fromisoformat(s).replace(tzinfo=timezone.utc)
try:
    print(int((datetime.now(timezone.utc) - parse(sys.argv[1])).total_seconds()))
except Exception:
    print("-")
' "$1"
}

v6_check() {
	local from=${1:-} to=${2:-} row state la new1m open seen age
	[ -n "$from" ] && [ -n "$to" ] || die "usage: v6 check FROM TO"
	need_tools
	load_token
	head2 "V6: is $from -> $to ready for the traffic to stop? ($(utc))"
	row=$(edge_row "$from" "$to") || die "the Hub's query port did not answer"
	if [ "$row" = absent ]; then
		printf '  NOT READY  %s -> %s is not an Edge.\n' "$from" "$to"
		return 1
	fi
	IFS=$'\t' read -r state la new1m open seen <<<"$row"
	age=$(age_s "$la")
	printf '  state=%s  last_activity_at=%s  (%ss ago)  new1m=%s  open=%s  last_seen_at=%s\n' "$state" "$la" "$age" "$new1m" "$open" "$seen"
	record "v6 check $from>$to state=$state last_activity_at=$la age=${age}s new1m=$new1m"
	if [ "$state" = active ] && [ "$age" != - ] && [ "$age" -le 60 ]; then
		printf '  READY  active, last activity %ss ago. Note this time, then stop the traffic.\n' "$age"
		return 0
	fi
	if [ "$la" = - ]; then
		printf '  NOT READY  the Hub sent no last_activity_at (an older image?). Check the image digest.\n'
	else
		printf '  NOT READY  the Edge is %s and its last activity is %ss old. Let the traffic run and look again.\n' "$state" "$age"
	fi
	return 1
}

v6_watch() {
	local from=${1:-} to=${2:-} every=${3:-30} minutes=${4:-12} row state la new1m open seen t0 log
	[ -n "$from" ] && [ -n "$to" ] || die "usage: v6 watch FROM TO [seconds between looks, default 30] [minutes, default 12]"
	need_tools
	load_token
	log=$(mktemp "${TMPDIR:-/tmp}/task014-watch.XXXXXX") || die "mktemp failed"
	head2 "V6: watching $from -> $to every ${every}s for ${minutes} min ($(utc))"
	printf '  Stop the traffic first (note the time), then this. Clocks of the Mac and the nodes must agree (scripts/clock-check.sh).\n\n'
	printf '  %-9s %-9s %-26s %-6s %s\n' "UTC" "state" "last_activity_at" "new1m" "open"
	t0=$SECONDS
	while [ $((SECONDS - t0)) -lt $((minutes * 60)) ]; do
		row=$(edge_row "$from" "$to") || row=error
		if [ "$row" = absent ] || [ "$row" = error ]; then
			state=$row la=- new1m=- open=-
		else
			IFS=$'\t' read -r state la new1m open seen <<<"$row"
		fi
		printf '  %-9s %-9s %-26s %-6s %s\n' "$(date -u +%H:%M:%S)" "$state" "$la" "$new1m" "$open"
		printf '%s\t%s\t%s\t%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$state" "$la" "$new1m" >>"$log"
		record "v6 watch $from>$to state=$state last_activity_at=$la new1m=$new1m"
		[ "$state" = idle ] && break
		[ "$state" = gone ] && break
		sleep "$every"
	done
	python3 -c '
import sys
from datetime import datetime, timedelta, timezone
def t(s):
    # Go trims trailing zeros of the fraction and drops it when it is zero
    s = s.rstrip("Z")
    if "." in s:
        base, frac = s.split(".", 1)
        s = base + "." + frac[:6].ljust(6, "0")
    return datetime.fromisoformat(s).replace(tzinfo=timezone.utc)
every = int(sys.argv[2])
rows = [l.rstrip("\n").split("\t") for l in open(sys.argv[1])]
idle = [r for r in rows if r[1] == "idle"]
gone = [r for r in rows if r[1] == "gone"]
print()
if idle:
    seen_at, la = t(idle[0][0]), idle[0][2]
    if la == "-":
        print("  idle seen at %s, but the Hub sent no last_activity_at." % idle[0][0])
    else:
        expect = t(la) + timedelta(minutes=10)
        diff = (seen_at - expect).total_seconds()
        ok = -every <= diff <= every + 10
        print("  last_activity_at      %s" % la)
        print("  expected idle at      %s   (last_activity_at + 10 min)" % expect.strftime("%Y-%m-%dT%H:%M:%SZ"))
        print("  idle first seen at    %s   (%+.0f s from expected; looks are %d s apart)" % (idle[0][0], diff, every))
        if ok:
            print("  AGREE   idle appeared at last_activity_at + 10 min (within one look)")
        else:
            print("  DIFFER  idle appeared %+.0f s from last_activity_at + 10 min" % diff)
        if not ok:
            print("  If the Mac and the nodes disagree on the time, fix that first (scripts/clock-check.sh) and run again.")
elif gone:
    print("  The Edge went GONE (its connection left the table) at %s before it was idle; V6 allows either, write down which." % gone[0][0])
else:
    print("  Not idle within the time watched. The last look: %s" % "  ".join(rows[-1][1:]) if rows else "  no looks")
    print("  Something kept the Edge active, or the time was too short (a keepalive that resets the timeout: ADR-011 V13). Write it down.")
' "$log" "$every"
	rm -f "$log"
	printf '\nAppended to %s\n' "$RECORD"
}

case ${1:-} in
transfer) transfer ;;
apply-order) apply_order ;;
ac8) ac8 ;;
v2) v2 ;;
v7)
	case ${2:-} in
	steps) v7_steps ;;
	snapshot) v7_snapshot "${3:-}" ;;
	*) die "usage: v7 steps | v7 snapshot <label>" ;;
	esac
	;;
v6)
	case ${2:-} in
	steps) v6_steps ;;
	appear) v6_appear "${3:-}" "${4:-}" "${5:-}" ;;
	idle) v6_idle "${3:-}" "${4:-}" ;;
	check) v6_check "${3:-}" "${4:-}" ;;
	watch) v6_watch "${3:-}" "${4:-}" "${5:-}" "${6:-}" ;;
	*) die "usage: v6 steps | v6 appear FROM TO [secs] | v6 idle FROM TO | v6 check FROM TO | v6 watch FROM TO [secs] [min]" ;;
	esac
	;;
-h | --help | help) usage 0 ;;
"") usage 2 ;;
*)
	printf 'unknown subcommand: %s\n\n' "$1" >&2
	usage 2
	;;
esac
