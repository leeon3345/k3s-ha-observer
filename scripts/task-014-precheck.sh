#!/usr/bin/env bash
# The human checks S1~S4 that TASK-014 leaves before the classification rule
# (Scope 4) is fixed (TASK-014 "사람이 먼저 할 확인", ADR-011 V1·V12·V14·V16,
# ADR-008 V5). The AI session runs none of this and has no cluster access
# (Playbook §7). The script reads the cluster with `kubectl get` and `logs`
# only. Every command that changes the cluster is PRINTED for you to run:
# creating a Namespace or Pod, `kubectl debug node`, deleting them again.
#
#   where     subcommand     what                                          item
#   --------  -------------  --------------------------------------------  ----------
#   Mac       transfer       print the scp commands that move this script   -
#                            to master-1
#   master-1  facts          read-only: nodes, Pod CIDRs, Hub Pod, frontend S3, S4
#                            NodePort, same-node caller/callee pairs
#   master-1  s1s2           print the steps for S1 and S2 (two diagnostic  S1, S2
#                            Pods on one node: UID 0 and UID 65532)
#   master-1  manifest       print the YAML the s1s2 steps apply            S1, S2
#   master-1  s1s2-collect   read-only: read both Pods' logs, judge S1,     S1, S2
#                            put CapEff side by side
#   master-1  s3             print the steps for the same-node Pod call      S3
#                            (V1) and the Pod -> NodePort call (V12 c)
#   master-1  s3-client      print the YAML of the NodePort client Pod       S3
#   master-1  s4             print the steps that show the source address    S4
#                            a hostNetwork Pod has towards the Hub
#   master-1  cleanup        print the commands that remove everything       -
#
# Where each step runs, and why:
#   - master-1: kubectl (`KUBECTL="sudo k3s kubectl"`) and the node's own
#     sysctl are there, as for scripts/verify.sh. `kubectl debug node` Pods
#     share the node's network namespace, which is what S3 and S4 look at.
#   - Mac: building and pushing the image (scripts/build-push.sh) and the scp.
#
# The collector image is distroless: no shell, no `docker exec`. The test Pods
# therefore run the binary itself (command: agent, args: --mode=conntrack
# --once) and the result is read with `kubectl logs`. The output of --once is
# counts only, no address and no port (TASK-014 AC6).
#
# S3 and S4 look at the kernel, not at our code, so they use conntrack-tools
# from the `nicolaka/netshoot` image through `kubectl debug node`. That is the
# tool earlier measurements (ADR-011 V3, V8, V14) used. The debug Pod's session
# input is kept in the container log; it runs in the throw-away Namespace, and
# deleting that Namespace (cleanup) removes it.
# The conntrack output holds Pod and node addresses: paste it into the Task as
# the S3/S4 record; it has no credential in it.
#
# Environment
#   KUBECTL        kubectl command, e.g. "sudo k3s kubectl" (default kubectl)
#   IMAGE          the collector image to test, `docker.io/leeon3345/
#                  k3s-ha-observer@sha256:...` from scripts/build-push.sh
#                  (required for s1s2, manifest)
#   NODE           node the S1/S2 Pods and the S3 client run on, default master-1
#   PRE_NS         throw-away Namespace for the test Pods, default
#                  observer-net-precheck (created with PSA privileged because
#                  the Pods are hostNetwork + NET_ADMIN, ADR-011 D5)
#   OB_NS          Online Boutique Namespace, default online-boutique
#   HUB_NS         Hub Namespace, default observer-system
#   HUB_IP         Hub Service clusterIP, default 10.43.0.50 (ADR-005 D1)
#   NODEPORT_SVC   the NodePort Service, default frontend-external
#   DEBUG_IMAGE    tool image for `kubectl debug node`, default
#                  nicolaka/netshoot (not digest-pinned: a test tool, not part
#                  of the deployed system, ADR-010 D5)
set -uo pipefail

KUBECTL_BIN=${KUBECTL:-kubectl}
NODE=${NODE:-master-1}
PRE_NS=${PRE_NS:-observer-net-precheck}
OB_NS=${OB_NS:-online-boutique}
HUB_NS=${HUB_NS:-observer-system}
HUB_IP=${HUB_IP:-10.43.0.50}
NODEPORT_SVC=${NODEPORT_SVC:-frontend-external}
DEBUG_IMAGE=${DEBUG_IMAGE:-nicolaka/netshoot}
MASTER_HOST=${MASTER_HOST:-192.168.64.11}
MASTER_USER=${MASTER_USER:-leeon}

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

# Only read verbs may pass through here. A later edit that adds a changing
# verb to a read-only subcommand fails loudly instead of changing the cluster.
kube_read() {
	local a skip=no verb=""
	for a in "$@"; do
		if [ "$skip" = yes ]; then
			skip=no
			continue
		fi
		case $a in
		-n | --namespace) skip=yes ;;
		-*) ;;
		*)
			verb=$a
			break
			;;
		esac
	done
	case $verb in
	get | logs | version) kube "$@" ;;
	*) die "kube_read refuses '${verb:-?}': this script only reads the cluster" ;;
	esac
}

# ---------------------------------------------------------------------- Mac

transfer() {
	local repo_root
	repo_root=$(cd "$(dirname "$0")/.." && pwd)
	cat <<TXT
== on the Mac: send the script to master-1 ==
(each command asks for the password of ${MASTER_USER}@${MASTER_HOST})

  ssh ${MASTER_USER}@${MASTER_HOST} 'mkdir -p ~/k3s-ha-observer/scripts'
  scp "${repo_root}/scripts/task-014-precheck.sh" ${MASTER_USER}@${MASTER_HOST}:~/k3s-ha-observer/scripts/

== on master-1: run it ==

  ssh ${MASTER_USER}@${MASTER_HOST}
  cd ~/k3s-ha-observer
  chmod +x scripts/task-014-precheck.sh
  export KUBECTL="sudo k3s kubectl"
  export IMAGE=docker.io/leeon3345/k3s-ha-observer@sha256:<digest from build-push.sh>
  scripts/task-014-precheck.sh facts
  scripts/task-014-precheck.sh s1s2
TXT
}

# ---------------------------------------------------------------- master-1

# app ip node, one Pod per line, Online Boutique only.
ob_pods() {
	kube_read -n "$OB_NS" get pods -o jsonpath='{range .items[*]}{.metadata.labels.app}{" "}{.status.podIP}{" "}{.spec.nodeName}{"\n"}{end}' 2>/dev/null |
		awk 'NF == 3 && $1 != ""'
}

pod_field() { # pod_field <app> <1=ip|2=node>
	ob_pods | awk -v a="$1" -v f="$2" '$1 == a { print $(f + 1); exit }'
}

svc_ip() { kube_read -n "$OB_NS" get svc "$1" -o jsonpath='{.spec.clusterIP}' 2>/dev/null; }

node_ip() { kube_read get node "$1" -o jsonpath='{.status.addresses[?(@.type=="InternalIP")].address}' 2>/dev/null; }

# The call edges of the upstream architecture that can be a same-node pair.
# Only the pairs that matter for V1; the full list is not needed.
EDGES="frontend:adservice frontend:cartservice frontend:currencyservice frontend:productcatalogservice frontend:recommendationservice frontend:checkoutservice frontend:shippingservice checkoutservice:cartservice checkoutservice:emailservice checkoutservice:paymentservice checkoutservice:productcatalogservice checkoutservice:shippingservice checkoutservice:currencyservice recommendationservice:productcatalogservice"

# facts_pairs prints "caller callee node" for every edge whose two Pods are on
# the same node.
same_node_pairs() {
	local e caller callee n1 n2
	for e in $EDGES; do
		caller=${e%%:*}
		callee=${e##*:}
		n1=$(pod_field "$caller" 2)
		n2=$(pod_field "$callee" 2)
		if [ -n "$n1" ] && [ "$n1" = "$n2" ]; then
			printf '%s %s %s\n' "$caller" "$callee" "$n1"
		fi
	done
}

facts() {
	command -v "${KUBECTL_BIN%% *}" >/dev/null 2>&1 || die "kubectl not found (set KUBECTL, e.g. \"sudo k3s kubectl\")"
	head2 "nodes (name, InternalIP, podCIDR)"
	kube_read get nodes -o jsonpath='{range .items[*]}{.metadata.name}{"  "}{.status.addresses[?(@.type=="InternalIP")].address}{"  "}{.spec.podCIDR}{"\n"}{end}' || die "kubectl get nodes failed"

	head2 "Hub Pod (namespace $HUB_NS)"
	kube_read -n "$HUB_NS" get pods -l app.kubernetes.io/component=hub -o wide || printf '(no Hub Pod found; S4 still works against the clusterIP)\n'

	head2 "$NODEPORT_SVC (V12 a)"
	kube_read -n "$OB_NS" get svc "$NODEPORT_SVC" -o jsonpath='type={.spec.type} externalTrafficPolicy={.spec.externalTrafficPolicy} nodePort={.spec.ports[*].nodePort} clusterIP={.spec.clusterIP}{"\n"}' || printf '(not found)\n'

	head2 "Online Boutique Pods (app, podIP, node)"
	ob_pods | sort

	head2 "same-node caller/callee pairs (V1 candidates)"
	local pairs
	pairs=$(same_node_pairs)
	if [ -z "$pairs" ]; then
		printf '  none right now. Placement changes on a reschedule (baseline 2.1);\n'
		printf '  V1 needs one same-node pair: look again after a rollout restart, or tell the session.\n'
	else
		printf '%s\n' "$pairs" | sed 's/^/  /'
	fi

	head2 "this node (read locally, V1 premise)"
	if command -v sysctl >/dev/null 2>&1; then
		sysctl net.bridge.bridge-nf-call-iptables 2>&1 | sed 's/^/  /'
	else
		printf '  sysctl is not on this host\n'
	fi
	printf '\nnext: scripts/task-014-precheck.sh s1s2\n'
}

# ------------------------------------------------------------- S1 and S2

# One diagnostic Pod. $1 name, $2 runAsUser. Everything else is the D5 set,
# so the only difference between the two Pods is the user (S2).
diag_pod() {
	local name=$1 uid=$2 nonroot=false
	[ "$uid" != 0 ] && nonroot=true
	cat <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: $name
  namespace: $PRE_NS
  labels:
    app.kubernetes.io/part-of: k3s-ha-observer
    observer.k3s/precheck: task-014
spec:
  restartPolicy: Never
  # Fixed node: S2 compares the two users on the same kernel (ADR-011 V14
  # ran them on different nodes with different patch versions).
  nodeName: $NODE
  hostNetwork: true
  automountServiceAccountToken: false
  securityContext:
    runAsNonRoot: $nonroot
    runAsUser: $uid
    runAsGroup: $uid
    seccompProfile:
      type: RuntimeDefault
  containers:
    - name: collector
      image: $IMAGE
      imagePullPolicy: IfNotPresent
      command: ["agent"]
      args: ["--mode=conntrack", "--once"]
      securityContext:
        privileged: false
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities:
          drop: ["ALL"]
          add: ["NET_ADMIN"]
YAML
}

manifest() {
	[ -n "${IMAGE:-}" ] || die "IMAGE is required (docker.io/leeon3345/k3s-ha-observer@sha256:...)"
	case $IMAGE in
	*@sha256:*) ;;
	*) printf 'WARN: IMAGE is not digest-pinned; a tag can move between the two Pods.\n' >&2 ;;
	esac
	cat <<YAML
apiVersion: v1
kind: Namespace
metadata:
  name: $PRE_NS
  labels:
    app.kubernetes.io/part-of: k3s-ha-observer
    # hostNetwork and NET_ADMIN need a privileged Namespace (ADR-011 D5).
    # This one is throw-away; the permanent observer-net is a separate step.
    pod-security.kubernetes.io/enforce: privileged
---
YAML
	diag_pod ct-diag-root 0
	printf -- '---\n'
	diag_pod ct-diag-nonroot 65532
}

s1s2() {
	[ -n "${IMAGE:-}" ] || die "IMAGE is required (docker.io/leeon3345/k3s-ha-observer@sha256:...)"
	local me
	me=$0
	cat <<TXT
S1 (library fields) and S2 (which user can dump). Both run on $NODE.
These commands CHANGE the cluster. Run them yourself.

== 1. create the Namespace and the two Pods ==

  $me manifest | $KUBECTL_BIN apply -f -

  ct-diag-root     UID 0,     drop [ALL], add [NET_ADMIN], hostNetwork
  ct-diag-nonroot  UID 65532, the same everything else

== 2. wait for both to finish (they run once and exit) ==

  $KUBECTL_BIN -n $PRE_NS get pods -o wide -w
  (Ctrl-C when both show Completed or Error)

== 3. read the result (read-only) ==

  $me s1s2-collect

  Send that output back as it is. It holds counts, CapEff and the sysctl
  value, no address and no port.

== 4. remove them ==

  $KUBECTL_BIN delete namespace $PRE_NS

The S3 client Pod uses the same Namespace, so delete it after S3 (cleanup).
TXT
}

# value_of <key> <text>: the value of the first key=value line.
value_of() { printf '%s\n' "$2" | awk -F= -v k="$1" '$1 == k { print substr($0, length(k) + 2); exit }'; }

collect_one() { # name
	local name=$1 phase logs
	phase=$(kube_read -n "$PRE_NS" get pod "$name" -o jsonpath='{.status.phase}' 2>/dev/null)
	if [ -z "$phase" ]; then
		printf '  %s: pod not found in %s\n' "$name" "$PRE_NS"
		return 1
	fi
	printf '  phase: %s\n' "$phase"
	logs=$(kube_read -n "$PRE_NS" logs "$name" 2>&1)
	printf '%s\n' "$logs" | sed 's/^/  | /'
	COLLECTED=$logs
	return 0
}

judge() { # ok|fail, label
	if [ "$1" = ok ]; then printf '  PASS  %s\n' "$2"; else printf '  FAIL  %s\n' "$2"; fi
}

num_gt0() { [ -n "$1" ] && [ "$1" -gt 0 ] 2>/dev/null; }

# The A && judge ok || judge fail lines below are verdict printers: judge never
# fails, so the usual objection (C runs when B fails) does not apply.
# shellcheck disable=SC2015
s1s2_collect() {
	head2 "ct-diag-root (UID 0)"
	local root_logs="" nonroot_logs=""
	if collect_one ct-diag-root; then root_logs=$COLLECTED; fi
	head2 "ct-diag-nonroot (UID 65532)"
	if collect_one ct-diag-nonroot; then nonroot_logs=$COLLECTED; fi

	head2 "S1: are the fields read? (judged on the Pod whose dump worked)"
	local logs=""
	if [ "$(value_of dump_ok "$root_logs")" = true ]; then
		logs=$root_logs
		printf '  using ct-diag-root\n'
	elif [ "$(value_of dump_ok "$nonroot_logs")" = true ]; then
		logs=$nonroot_logs
		printf '  using ct-diag-nonroot\n'
	else
		printf '  neither Pod dumped the table, so S1 cannot be judged yet. If both failed\n'
		printf '  with a permission error, that is itself the S2 result: send both outputs.\n'
		logs=""
	fi
	if [ -n "$logs" ]; then
		local total ts sum st
		total=$(value_of entries_tcp "$logs")
		num_gt0 "$total" && judge ok "TCP entries read ($total)" || judge fail "TCP entries read (${total:-none})"
		num_gt0 "$(value_of timeout_nonzero "$logs")" && judge ok "timeout is read (max $(value_of timeout_max_seconds "$logs") s)" || judge fail "timeout is read"
		sum=0
		for st in syn_sent syn_recv established fin_wait close_wait last_ack time_wait close syn_sent2; do
			ts=$(value_of "state_$st" "$logs")
			sum=$((sum + ${ts:-0}))
		done
		{ num_gt0 "$sum" && [ "$(value_of state_missing "$logs")" = 0 ] && [ "$(value_of state_unknown "$logs")" = 0 ]; } && judge ok "TCP state is read ($sum entries, none missing or unknown)" || judge fail "TCP state is read (named=$sum missing=$(value_of state_missing "$logs") unknown=$(value_of state_unknown "$logs"))"
		num_gt0 "$(value_of status_seen_reply "$logs")" && judge ok "status SEEN_REPLY is read" || judge fail "status SEEN_REPLY is read"
		num_gt0 "$(value_of status_dst_nat "$logs")" && judge ok "status DST_NAT is read ($(value_of status_dst_nat "$logs"))" || judge fail "status DST_NAT is read (no entry carries it; is any Service traffic running?)"
		num_gt0 "$(value_of status_src_nat "$logs")" && judge ok "status SRC_NAT is read ($(value_of status_src_nat "$logs"))" || judge fail "status SRC_NAT is read (no entry carries it; masquerade traffic may be absent)"
		num_gt0 "$(value_of id_nonzero "$logs")" && judge ok "conntrack ID is read ($(value_of id_distinct "$logs") distinct)" || judge fail "conntrack ID is read"
		printf '  (S1 stays open if a flag shows FAIL only because no such traffic exists: DST_NAT and\n'
		printf '   SRC_NAT need Service and masquerade traffic during the dump. Run ob-traffic.sh and again.)\n'
		printf '  established-timeout sysctl on a read-only root filesystem: %s\n' "$(value_of sysctl_established_timeout_seconds "$logs")$(value_of sysctl_established_timeout_error "$logs")"
	fi

	head2 "S2: which user can dump, with CapEff side by side"
	printf '  %-18s %-8s %-6s %-18s %s\n' pod dump uid CapEff NoNewPrivs
	local n l
	for n in root nonroot; do
		if [ "$n" = root ]; then l=$root_logs; else l=$nonroot_logs; fi
		printf '  %-18s %-8s %-6s %-18s %s\n' "ct-diag-$n" "$(value_of dump_ok "$l")" "$(value_of uid "$l")" "$(value_of cap_eff "$l")" "$(value_of no_new_privs "$l")"
	done
	printf '  CAP_NET_ADMIN is bit 12: CapEff has 0x1000 set when it is effective.\n'
	printf '  Decide the UID from this table and Q6; send the output to the session.\n'
}

# --------------------------------------------------------------------- S3

# The debug Pod is created in $PRE_NS: the default Namespace carries PSA
# baseline, which rejects hostNetwork and NET_ADMIN (seen 2026-11-24). $PRE_NS
# is privileged and is created by the s1s2 step.
DEBUG_RUN="$KUBECTL_BIN debug -n $PRE_NS"

s3_client() {
	local own other
	own=$(node_ip "$NODE")
	[ -n "$own" ] || die "cannot read the InternalIP of $NODE"
	other=${OTHER_NODE_IP:-}
	if [ -z "$other" ]; then
		other=$(kube_read get nodes -o jsonpath='{range .items[*]}{.metadata.name}{" "}{.status.addresses[?(@.type=="InternalIP")].address}{"\n"}{end}' 2>/dev/null | awk -v n="$NODE" '$1 != n { print $2; exit }')
	fi
	[ -n "$other" ] || die "cannot find another node's InternalIP (set OTHER_NODE_IP)"
	local np
	np=$(kube_read -n "$OB_NS" get svc "$NODEPORT_SVC" -o jsonpath='{.spec.ports[0].nodePort}' 2>/dev/null)
	[ -n "$np" ] || die "cannot read the nodePort of $NODEPORT_SVC"
	cat <<YAML
# A Pod that calls a NodePort twice per round: its own node's IP and another
# node's IP (V12 c). It is an ordinary Pod, not hostNetwork.
apiVersion: v1
kind: Pod
metadata:
  name: ct-s3-client
  namespace: $PRE_NS
  labels:
    observer.k3s/precheck: task-014
spec:
  restartPolicy: Never
  nodeName: $NODE
  automountServiceAccountToken: false
  containers:
    - name: client
      image: $DEBUG_IMAGE
      command: ["sh", "-c"]
      args:
        - |
          i=0
          while [ \$i -lt 20 ]; do
            i=\$((i+1))
            own=\$(curl -s -m 3 -o /dev/null -w '%{http_code}' http://$own:$np/ || true)
            oth=\$(curl -s -m 3 -o /dev/null -w '%{http_code}' http://$other:$np/ || true)
            echo "round \$i own-node:\$own other-node:\$oth"
            sleep 2
          done
          sleep 600
YAML
}

s3() {
	local me pairs np
	me=$0
	pairs=$(same_node_pairs)
	np=$(kube_read -n "$OB_NS" get svc "$NODEPORT_SVC" -o jsonpath='{.spec.ports[0].nodePort}' 2>/dev/null)
	[ -n "$np" ] || np='<nodePort>'
	cat <<TXT
S3: does the origin node get an entry? (ADR-011 D2 rule "출발 노드 항목만 인정")
Two paths. If a path shows NO entry on the node it starts from, stop and send
the output: that path gets a D2 amendment (candidate-key merge) and nothing
else is decided for it.

Run the traffic from the Mac while you look:

  OB_BASE=http://<a node IP>:30349 scripts/ob-traffic.sh run

TXT
	printf '== path A: a Pod calls a Pod on the SAME node (V1) ==\n\n'
	if [ -z "$pairs" ]; then
		printf '  no caller/callee pair shares a node right now (see facts). Send that\n'
		printf '  line back; placement can be changed with a rollout restart, which is your call.\n\n'
	else
		local caller callee node cip sip pip
		printf '%s\n' "$pairs" | head -3 | while read -r caller callee node; do
			cip=$(pod_field "$caller" 1)
			pip=$(pod_field "$callee" 1)
			sip=$(svc_ip "$callee")
			cat <<TXT
  pair: $caller -> $callee, both on $node
        caller Pod IP $cip, callee Pod IP $pip, callee Service clusterIP $sip

  $DEBUG_RUN node/$node --profile=netadmin --image=$DEBUG_IMAGE -it -- \\
    sh -c 'conntrack -L -p tcp -s $cip -d $sip 2>&1 | head -20'

  expect: at least one entry. Its reply source should be the callee Pod IP.
  (the Pod IP and the clusterIP are the ones read just now; they change on a restart)

TXT
		done
	fi

	printf '== path B: a Pod calls a NodePort (V12 c) ==\n\n'
	cat <<TXT
  1. create the client Pod on $NODE (changes the cluster; Namespace $PRE_NS exists after S1/S2,
     otherwise create it first with: $me manifest | $KUBECTL_BIN apply -f -   [needs IMAGE]):

       $me s3-client | $KUBECTL_BIN apply -f -

  2. read its rounds and its Pod IP (read-only):

       $KUBECTL_BIN -n $PRE_NS logs ct-s3-client
       $KUBECTL_BIN -n $PRE_NS get pod ct-s3-client -o jsonpath='{.status.podIP}{"\\n"}'

  3. on $NODE, look for the client's entries (replace <clientIP> with step 2):

       $DEBUG_RUN node/$NODE --profile=netadmin --image=$DEBUG_IMAGE -it -- \\
         sh -c 'conntrack -L -p tcp -s <clientIP> 2>&1 | head -20'

     expect: an entry whose source is the client Pod IP for BOTH the own-node
     NodePort and the other-node NodePort, so rule 1 (Pod origin) classifies it.
     For the other-node NodePort, record the reply source (V12 c): is it still
     the node IP:NodePort, or the backend Pod IP?

  4. on the other node, the same connection after the NodePort handling (the
     entry the D2 rule drops). Replace <otherNode> and the port:

       $DEBUG_RUN node/<otherNode> --profile=netadmin --image=$DEBUG_IMAGE -it -- \\
         sh -c 'conntrack -L -p tcp --dport $np 2>&1 | head -20'

Send both paths' output. Delete the Pods when done (cleanup).
TXT
}

# --------------------------------------------------------------------- S4

s4() {
	local hubnode other
	hubnode=$(kube_read -n "$HUB_NS" get pods -l app.kubernetes.io/component=hub -o jsonpath='{.items[0].spec.nodeName}' 2>/dev/null)
	other=$(kube_read get nodes -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' 2>/dev/null | awk -v h="$hubnode" '$1 != h { print; exit }')
	[ -n "$hubnode" ] || hubnode="<the Hub's node>"
	[ -n "$other" ] || other="<another node>"
	cat <<TXT
S4: the source address a hostNetwork Pod has towards the Hub (ADR-008 V5).
It decides the ipBlock value in the Hub NetworkPolicy. The \`kubectl debug node\`
Pod shares the node's network namespace, so it connects the way the collector
will. The Hub ingest port is closed to it by the NetworkPolicy, so the request
times out; the entry it leaves on the sender node is what is read.

Hub Pod is on: $hubnode. Run it on that node (same node) and on $other (another node).

  $DEBUG_RUN node/$hubnode --profile=netadmin --image=$DEBUG_IMAGE -it -- \\
    sh -c 'curl -s -m 3 -o /dev/null http://$HUB_IP:8080/; conntrack -L -p tcp -d $HUB_IP 2>&1 | head -10'

  $DEBUG_RUN node/$other --profile=netadmin --image=$DEBUG_IMAGE -it -- \\
    sh -c 'curl -s -m 3 -o /dev/null http://$HUB_IP:8080/; conntrack -L -p tcp -d $HUB_IP 2>&1 | head -10'

Read, per node: the source of the entry (src=...) and the reply destination
(the second dst=...). They are the address the Hub sees; it is an address of
the node, its cni0 (10.42.N.1) or its flannel (10.42.N.0) interface, not a Pod.
Send the output. Record the two addresses; a wide range (a whole /16) means stop
and report (ADR-008 D6 fallback), not apply.
TXT
}

cleanup() {
	cat <<TXT
These commands CHANGE the cluster. Run them yourself.

  $KUBECTL_BIN delete namespace $PRE_NS --ignore-not-found

The \`kubectl debug node\` Pods are in $PRE_NS, so deleting the Namespace above
removes them. If you ran one in another Namespace, list and delete it:

  $KUBECTL_BIN get pods -A | grep node-debugger
  $KUBECTL_BIN delete pod -n <namespace> <node-debugger-...>
TXT
}

case ${1:-} in
transfer) transfer ;;
facts) facts ;;
s1s2) s1s2 ;;
manifest) manifest ;;
s1s2-collect) s1s2_collect ;;
s3) s3 ;;
s3-client) s3_client ;;
s4) s4 ;;
cleanup) cleanup ;;
-h | --help | help) usage 0 ;;
"") usage 2 ;;
*)
	printf 'unknown subcommand: %s\n\n' "$1" >&2
	usage 2
	;;
esac
