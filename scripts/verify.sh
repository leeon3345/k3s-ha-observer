#!/usr/bin/env bash
# Prints the ADR-008 verification items that can be checked from the cluster
# on one screen (TASK-011 Scope 7, AC2):
#
#   V1   PSA        observer-system accepts Hub/Agent, rejects a hostNetwork Pod
#   V2   RBAC       hub / agent permissions match ADR-008 D4
#   V4   NetPol     allow/deny pair on the ingest port, both allowed on query
#   V6   kubelet    Hub stays Ready with no restarts
#   V10  default    `default` rejects a hostNetwork Pod
#   C    collector  TASK-014: observer-net PSA, the DaemonSet (Ready, security
#                   fields), no RBAC, the collectors reach the Hub's /v1/flows
#                   with 200 from every node, and each path refuses the other's
#                   account (Agent token on /v1/flows = 403, collector token
#                   on /v1/batches = 403, no token = 401). The 200 from the
#                   collectors is what decides that the ipBlock in 30-
#                   networkpolicy-hub.yaml is enforced by this cluster's policy
#                   engine (ADR-008 D6): a source address it did not open
#                   would show as a collector that never reaches the Hub.
#
# V4 and V6 need a running Hub that listens on the query port, which only the
# TASK-012 image does; until then they are reported as SKIP.
#
#   KUBECTL="sudo k3s kubectl" scripts/verify.sh
#
# V4 starts two short-lived probe Pods (one in observer-system, one in
# default) and deletes them again. PROBE_IMAGE overrides the image; the
# default is pulled anonymously from Docker Hub and is not digest-pinned
# because it is a test tool, not part of the deployed system (ADR-010 D5).
#
# The probe Pods wait PROBE_SETTLE seconds (default 5) before they probe. The
# ingest rule admits a source by its Pod label, and the NetworkPolicy
# controller needs about a second to learn a new Pod's label; a probe that runs
# at container start is refused in that window and reads as a failure for the
# allowed source (measured 2026-11-22 with task-012-check.sh netpol-timing:
# BLOCKED at t=0, REACHED from t=1). The query rule has no source condition and
# does not wait. Set PROBE_SETTLE=0 to see the unsettled result.
set -uo pipefail

NS=observer-system
NET_NS=observer-net
FIXED_CLUSTER_IP=10.43.0.50
# The query port through its NodePort, for the dashboard token's /diag (C).
HUB_QUERY_URL=${HUB_QUERY_URL:-http://192.168.64.11:30080}
PROBE_IMAGE=${PROBE_IMAGE:-busybox:1.37.0}
PROBE_SETTLE=${PROBE_SETTLE:-5}
PROBE_POD_ALLOW=observer-netpol-probe-allow
PROBE_POD_DENY=observer-netpol-probe-deny
DENY_NS=default

KUBECTL_BIN=${KUBECTL:-kubectl}
DEPLOY_DIR=$(cd "$(dirname "$0")/../deploy" && pwd)

pass_count=0
fail_count=0
skip_count=0

kube() {
	# shellcheck disable=SC2086
	$KUBECTL_BIN "$@"
}

head2() { printf '\n== %s\n' "$1"; }

ok() {
	printf '  PASS  %s\n' "$1"
	pass_count=$((pass_count + 1))
}

bad() {
	printf '  FAIL  %s\n' "$1"
	fail_count=$((fail_count + 1))
}

skip() {
	printf '  SKIP  %s\n' "$1"
	skip_count=$((skip_count + 1))
}

cleanup() {
	kube -n "$NS" delete pod "$PROBE_POD_ALLOW" --ignore-not-found --now >/dev/null 2>&1
	kube -n "$DENY_NS" delete pod "$PROBE_POD_DENY" --ignore-not-found --now >/dev/null 2>&1
}
trap cleanup EXIT INT TERM

# A Pod that every PSA level above privileged must reject.
host_network_pod() {
	cat <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: psa-probe
  namespace: $1
spec:
  hostNetwork: true
  restartPolicy: Never
  containers:
    - name: psa-probe
      image: $PROBE_IMAGE
      command: ["sh", "-c", "sleep 1"]
YAML
}

# $1 namespace, $2 label for the output line
psa_reject() {
	local out
	if out=$(host_network_pod "$1" | kube apply --dry-run=server -f - 2>&1); then
		printf '%s\n' "$out" | sed 's/^/        /'
		bad "$2: hostNetwork Pod이 통과했다 (거부되어야 한다)"
	else
		printf '%s\n' "$out" | sed 's/^/        /'
		case $out in
		*PodSecurity*) ok "$2: hostNetwork Pod이 PodSecurity로 거부됐다" ;;
		*) bad "$2: 거부됐지만 PodSecurity 때문이 아니다 (위 메시지 확인)" ;;
		esac
	fi
}

# $1 serviceaccount, $2 verb, $3 resource or resource/subresource,
# $4 expected yes|no
#
# "nodes/stats" has to be split: `kubectl auth can-i VERB TYPE/NAME` reads the
# part after the slash as a resource NAME, so `get nodes/stats` asks about the
# node named "stats" and always comes back no. A subresource belongs in
# --subresource (kubectl auth can-i -h).
cani() {
	local got resource subresource
	resource=${3%%/*}
	subresource=${3#*/}
	if [ "$subresource" = "$3" ]; then
		subresource=""
	fi
	if kube auth can-i "$2" "$resource" ${subresource:+--subresource="$subresource"} \
		-n "$NS" --as="system:serviceaccount:$NS:$1" -q >/dev/null 2>&1; then
		got=yes
	else
		got=no
	fi
	if [ "$got" = "$4" ]; then
		ok "$1: $2 $3 = $got"
	else
		bad "$1: $2 $3 = $got (기대 $4)"
	fi
}

# cani_ns NAMESPACE SERVICEACCOUNT VERB RESOURCE EXPECTED: cani for a
# ServiceAccount that does not live in $NS.
cani_ns() {
	local got
	if kube auth can-i "$3" "$4" -n "$1" --as="system:serviceaccount:$1:$2" -q >/dev/null 2>&1; then
		got=yes
	else
		got=no
	fi
	if [ "$got" = "$5" ]; then
		ok "$2: $3 $4 = $got"
	else
		bad "$2: $3 $4 = $got (기대 $5)"
	fi
}

# field_is LABEL NAMESPACE KIND NAME JSONPATH EXPECTED: one field of an object.
field_is() {
	local got
	got=$(kube -n "$2" get "$3" "$4" -o jsonpath="$5" 2>/dev/null)
	if [ "$got" = "$6" ]; then
		ok "$1 = ${got:-(없음)}"
	else
		bad "$1 = ${got:-(없음)} (기대 ${6:-(없음)})"
	fi
}

# post_code TOKEN URL: the HTTP status of an empty POST. The token goes to curl
# on stdin, never on a command line; an empty TOKEN sends no header. A refusal
# for the account or the token comes before the body is read, so no state is
# created by it.
post_code() {
	if [ -n "$1" ]; then
		printf 'header = "Authorization: Bearer %s"\n' "$1" |
			curl -s -o /dev/null -w '%{http_code}' -m 8 -K - -X POST -H 'Content-Type: application/json' -d '{}' "$2" 2>/dev/null
	else
		curl -s -o /dev/null -w '%{http_code}' -m 8 -X POST -H 'Content-Type: application/json' -d '{}' "$2" 2>/dev/null
	fi
}

# $1 pod name, $2 namespace, $3 extra labels block, $4 query clusterIP
probe_pod() {
	cat <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: $1
  namespace: $2
  labels:
$3
spec:
  restartPolicy: Never
  automountServiceAccountToken: false
  securityContext:
    runAsNonRoot: true
    runAsUser: 65532
    runAsGroup: 65532
    seccompProfile:
      type: RuntimeDefault
  containers:
    - name: probe
      image: $PROBE_IMAGE
      command: ["sh", "-c"]
      args: ['sleep $PROBE_SETTLE; for spec in "CONTROL 10.43.0.1 443" "INGEST $FIXED_CLUSTER_IP 8080" "QUERY $4 8090"; do set -- \$spec; if timeout 5 nc -w 3 \$2 \$3 </dev/null >/dev/null 2>&1; then echo "\$1 REACHED"; else echo "\$1 BLOCKED"; fi; done']
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities:
          drop: ["ALL"]
      resources:
        requests:
          cpu: 10m
          memory: 16Mi
        limits:
          memory: 32Mi
YAML
}

# $1 pod, $2 namespace -> prints "CONTROL x INGEST y QUERY z" or nothing
probe_result() {
	kube -n "$2" wait --for=jsonpath='{.status.phase}'=Succeeded "pod/$1" --timeout=90s >/dev/null 2>&1
	kube -n "$2" logs "$1" 2>/dev/null
}

# $1 label, $2 output of probe_result, $3 expected INGEST, $4 expected QUERY
judge_probe() {
	local control ingest query
	control=$(printf '%s\n' "$2" | awk '$1 == "CONTROL" {print $2}')
	ingest=$(printf '%s\n' "$2" | awk '$1 == "INGEST" {print $2}')
	query=$(printf '%s\n' "$2" | awk '$1 == "QUERY" {print $2}')
	printf '        %s: CONTROL=%s INGEST=%s QUERY=%s\n' \
		"$1" "${control:-?}" "${ingest:-?}" "${query:-?}"
	if [ "$control" != REACHED ]; then
		bad "$1: 대조군(10.43.0.1:443)에 닿지 못했다. 이미지의 nc/timeout 또는 Pod 실행을 먼저 확인한다"
		return
	fi
	if [ "$ingest" = "$3" ]; then
		ok "$1: 수집 포트 8080 = $ingest"
	else
		bad "$1: 수집 포트 8080 = ${ingest:-?} (기대 $3)"
	fi
	if [ "$query" = "$4" ]; then
		ok "$1: 조회 포트 8090 = $query"
	else
		bad "$1: 조회 포트 8090 = ${query:-?} (기대 $4)"
	fi
}

printf 'kubectl: %s\n' "$KUBECTL_BIN"
command -v "${KUBECTL_BIN%% *}" >/dev/null 2>&1 || {
	printf 'ERROR: kubectl을 찾을 수 없다\n' >&2
	exit 1
}
kube version --request-timeout=10s >/dev/null 2>&1 || {
	printf 'ERROR: API 서버에 연결되지 않는다\n' >&2
	exit 1
}
kube get namespace "$NS" >/dev/null 2>&1 || {
	printf 'ERROR: Namespace %s 가 없다. 먼저 scripts/apply.sh\n' "$NS" >&2
	exit 1
}

head2 "V1 PSA — $NS 는 Hub·Agent를 받고 hostNetwork Pod을 거부한다"
printf '  %s 라벨:\n' "$NS"
# shellcheck disable=SC2016
kube get namespace "$NS" -o go-template='{{range $k, $v := .metadata.labels}}        {{$k}}={{$v}}
{{end}}'
for f in 40-hub-deployment.yaml 50-agent-daemonset.yaml; do
	if out=$(kube apply --dry-run=server -f "$DEPLOY_DIR/$f" 2>&1); then
		ok "$f 서버 dry-run 통과"
	else
		printf '%s\n' "$out" | sed 's/^/        /'
		bad "$f 서버 dry-run 실패"
	fi
done
psa_reject "$NS" "$NS"

head2 "V2 RBAC — ADR-008 D4 표와 같은가"
for sa in hub agent; do
	printf '  can-i --list (%s):\n' "$sa"
	kube auth can-i --list -n "$NS" --as="system:serviceaccount:$NS:$sa" 2>&1 |
		sed 's/^/        /'
done
cani hub list pods yes
cani hub list services yes
cani hub list nodes yes
cani hub create tokenreviews.authentication.k8s.io yes
cani hub get secrets no
cani hub get nodes/proxy no
cani hub get nodes/stats no
cani hub delete pods no
cani agent get nodes/stats yes
cani agent list pods no
cani agent create tokenreviews.authentication.k8s.io no
cani agent get secrets no

head2 "V6 kubelet Probe — Hub가 Ready를 유지하는가"
if kube -n "$NS" get deployment observer-hub >/dev/null 2>&1; then
	hub_deployed=yes
	kube -n "$NS" get deployment observer-hub -o wide 2>&1 | sed 's/^/        /'
	kube -n "$NS" get pods -l app.kubernetes.io/component=hub -o wide 2>&1 | sed 's/^/        /'
else
	hub_deployed=no
	printf '        Hub Deployment이 없다 (apply.sh --no-workloads 로 적용한 상태)\n'
fi
hub_ready=$(kube -n "$NS" get deployment observer-hub \
	-o go-template='{{if .status.readyReplicas}}{{.status.readyReplicas}}{{else}}0{{end}}' 2>/dev/null)
hub_restarts=$(kube -n "$NS" get pods -l app.kubernetes.io/component=hub \
	-o go-template='{{range .items}}{{range .status.containerStatuses}}{{.restartCount}} {{end}}{{end}}' 2>/dev/null)
if [ "$hub_deployed" = no ]; then
	skip "Hub가 배포되지 않았다. 40-hub-deployment.yaml 적용 뒤 다시 실행한다"
elif [ "${hub_ready:-0}" = 1 ]; then
	ok "Hub Ready 1/1"
	case ${hub_restarts:-} in
	*[1-9]*) bad "Hub 재시작이 있다: $hub_restarts" ;;
	*) ok "Hub 재시작 없음" ;;
	esac
else
	skip "Hub가 Ready가 아니다 (readyReplicas=${hub_ready:-0}). 조회 포트 Probe는 TASK-012 이미지부터 통과한다"
fi

head2 "V4 NetworkPolicy — 허용·차단 쌍"
query_ip=$(kube -n "$NS" get service observer-hub-query \
	-o go-template='{{.spec.clusterIP}}' 2>/dev/null)
kube -n "$NS" get networkpolicy observer-hub-ingress 2>&1 | sed 's/^/        /'
if [ "${hub_ready:-0}" != 1 ] || [ -z "${query_ip:-}" ]; then
	skip "Hub가 두 포트로 떠 있어야 판정할 수 있다 (TASK-012 이미지 배포 뒤 같은 스크립트로 다시 실행)"
else
	printf '        조회 Service clusterIP: %s\n' "$query_ip"
	cleanup
	# Only the label the NetworkPolicy selects. The Agent's name/component
	# labels are left off on purpose: with them the DaemonSet controller
	# would treat this Pod as one of its own.
	probe_pod "$PROBE_POD_ALLOW" "$NS" \
		'    observer.k3s/hub-client: "true"
    observer.k3s/probe: netpol' "$query_ip" | kube apply -f - >/dev/null
	probe_pod "$PROBE_POD_DENY" "$DENY_NS" \
		'    observer.k3s/probe: netpol' "$query_ip" | kube apply -f - >/dev/null
	allow_out=$(probe_result "$PROBE_POD_ALLOW" "$NS")
	deny_out=$(probe_result "$PROBE_POD_DENY" "$DENY_NS")
	judge_probe "허용 출발지(hub-client 라벨, $NS)" "$allow_out" REACHED REACHED
	judge_probe "차단 출발지($DENY_NS)" "$deny_out" BLOCKED REACHED
	cleanup
fi

head2 "C 수집기 (TASK-014) — observer-net, 권한, Hub와의 인증·정책"
if ! kube get namespace "$NET_NS" >/dev/null 2>&1; then
	skip "$NET_NS 가 없다 (deploy/00-namespace.yaml 적용 전)"
elif ! kube -n "$NET_NS" get daemonset observer-collector >/dev/null 2>&1; then
	field_is "$NET_NS PSA enforce" "$NET_NS" namespace "$NET_NS" '{.metadata.labels.pod-security\.kubernetes\.io/enforce}' privileged
	if out=$(kube apply --dry-run=server -f "$DEPLOY_DIR/60-collector-daemonset.yaml" 2>&1); then
		ok "60-collector-daemonset.yaml 서버 dry-run 통과 ($NET_NS PSA privileged가 받는다)"
	else
		printf '%s\n' "$out" | sed 's/^/        /'
		bad "60-collector-daemonset.yaml 서버 dry-run 실패"
	fi
	skip "수집기 DaemonSet이 없다 (60-collector-daemonset.yaml 적용 전). Namespace, PSA와 dry-run만 확인했다"
else
	field_is "$NET_NS PSA enforce" "$NET_NS" namespace "$NET_NS" '{.metadata.labels.pod-security\.kubernetes\.io/enforce}' privileged
	field_is "$NET_NS PSA warn" "$NET_NS" namespace "$NET_NS" '{.metadata.labels.pod-security\.kubernetes\.io/warn}' baseline
	field_is "$NET_NS PSA audit" "$NET_NS" namespace "$NET_NS" '{.metadata.labels.pod-security\.kubernetes\.io/audit}' baseline

	if out=$(kube apply --dry-run=server -f "$DEPLOY_DIR/60-collector-daemonset.yaml" 2>&1); then
		ok "60-collector-daemonset.yaml 서버 dry-run 통과 ($NET_NS PSA privileged가 받는다)"
	else
		printf '%s\n' "$out" | sed 's/^/        /'
		bad "60-collector-daemonset.yaml 서버 dry-run 실패"
	fi

	# AC8: Ready n/n
	want=$(kube -n "$NET_NS" get daemonset observer-collector -o jsonpath='{.status.desiredNumberScheduled}' 2>/dev/null)
	have=$(kube -n "$NET_NS" get daemonset observer-collector -o jsonpath='{.status.numberReady}' 2>/dev/null)
	kube -n "$NET_NS" get pods -l app.kubernetes.io/component=collector -o wide 2>&1 | sed 's/^/        /'
	if [ -n "${want:-}" ] && [ "${want:-0}" -gt 0 ] && [ "${have:-0}" = "$want" ]; then
		ok "수집기 Ready $have/$want"
	else
		bad "수집기 Ready ${have:-0}/${want:-?}"
	fi
	restarts=$(kube -n "$NET_NS" get pods -l app.kubernetes.io/component=collector \
		-o go-template='{{range .items}}{{range .status.containerStatuses}}{{.restartCount}} {{end}}{{end}}' 2>/dev/null)
	case ${restarts:-} in
	*[1-9]*) bad "수집기 재시작이 있다: $restarts (kubectl -n $NET_NS logs <pod> --previous)" ;;
	*) ok "수집기 재시작 없음" ;;
	esac

	# The security fields of TASK-014 Scope 7, read from the DaemonSet as the
	# cluster holds it. Why UID 0: TASK-014 Evidence S2.
	T='{.spec.template.spec'
	C="$T.containers[0].securityContext"
	field_is "hostNetwork" "$NET_NS" daemonset observer-collector "$T.hostNetwork}" true
	field_is "hostPID" "$NET_NS" daemonset observer-collector "$T.hostPID}" ""
	field_is "hostIPC" "$NET_NS" daemonset observer-collector "$T.hostIPC}" ""
	field_is "privileged" "$NET_NS" daemonset observer-collector "$C.privileged}" false
	field_is "allowPrivilegeEscalation" "$NET_NS" daemonset observer-collector "$C.allowPrivilegeEscalation}" false
	field_is "readOnlyRootFilesystem" "$NET_NS" daemonset observer-collector "$C.readOnlyRootFilesystem}" true
	field_is "capabilities.drop" "$NET_NS" daemonset observer-collector "$C.capabilities.drop[*]}" ALL
	field_is "capabilities.add" "$NET_NS" daemonset observer-collector "$C.capabilities.add[*]}" NET_ADMIN
	field_is "seccompProfile" "$NET_NS" daemonset observer-collector "$T.securityContext.seccompProfile.type}" RuntimeDefault
	field_is "runAsUser (S2 결과)" "$NET_NS" daemonset observer-collector "$T.securityContext.runAsUser}" 0
	field_is "automountServiceAccountToken" "$NET_NS" daemonset observer-collector "$T.automountServiceAccountToken}" false
	field_is "volumes (토큰 하나뿐)" "$NET_NS" daemonset observer-collector "$T.volumes[*].name}" hub-token
	field_is "token audience" "$NET_NS" daemonset observer-collector "$T.volumes[0].projected.sources[0].serviceAccountToken.audience}" observer-hub
	field_is "hostPath 없음" "$NET_NS" daemonset observer-collector "$T.volumes[*].hostPath.path}" ""

	cani_ns "$NET_NS" collector list pods no
	cani_ns "$NET_NS" collector get secrets no
	cani_ns "$NET_NS" collector create tokenreviews.authentication.k8s.io no

	# The ingest port and the two accounts. Needs a Hub that is up, curl, and a
	# way to mint tokens; `kubectl create token` asks the API server for a
	# short-lived token and stores nothing.
	if [ "${hub_ready:-0}" != 1 ]; then
		skip "Hub가 Ready가 아니라 /v1/flows 판정을 할 수 없다"
	elif ! command -v curl >/dev/null 2>&1; then
		skip "curl이 없어 /v1/flows 판정을 할 수 없다"
	else
		flows_url="http://$FIXED_CLUSTER_IP:8080/v1/flows"
		batches_url="http://$FIXED_CLUSTER_IP:8080/v1/batches"
		agent_tok=$(kube -n "$NS" create token agent --audience=observer-hub 2>/dev/null)
		coll_tok=$(kube -n "$NET_NS" create token collector --audience=observer-hub 2>/dev/null)
		if [ -z "$agent_tok" ] || [ -z "$coll_tok" ]; then
			skip "kubectl create token이 되지 않아 계정 교차 판정을 건너뛴다"
		else
			code=$(post_code "$agent_tok" "$flows_url")
			case $code in
			403) ok "Agent 토큰으로 /v1/flows = 403 (수집기 계정만 받는다)" ;;
			000) bad "이 노드에서 수집 포트 $FIXED_CLUSTER_IP:8080에 닿지 못했다 (30-networkpolicy-hub.yaml의 ipBlock이 이 노드의 출발 주소를 열지 못했거나 Hub가 응답하지 않는다)" ;;
			*) bad "Agent 토큰으로 /v1/flows = $code (기대 403)" ;;
			esac
			code=$(post_code "$coll_tok" "$batches_url")
			if [ "$code" = 403 ]; then ok "수집기 토큰으로 /v1/batches = 403"; else bad "수집기 토큰으로 /v1/batches = $code (기대 403)"; fi
			code=$(post_code "" "$flows_url")
			if [ "$code" = 401 ]; then ok "토큰 없이 /v1/flows = 401"; else bad "토큰 없이 /v1/flows = $code (기대 401)"; fi
		fi
		agent_tok=""
		coll_tok=""

		# The collectors' own batches, from /diag of the Hub: every node's
		# collector has been applied, none is stopped, none was refused. This is
		# the "수집기 → Hub /v1/flows 200" from every node, with the source
		# address each node's traffic carries.
		dash=$(kube -n "$NS" get secret observer-dashboard-token -o jsonpath='{.data.token}' 2>/dev/null | base64 -d 2>/dev/null)
		if [ -z "$dash" ] || ! command -v python3 >/dev/null 2>&1; then
			skip "대시보드 토큰 또는 python3이 없어 Hub /diag의 수집기 표를 읽지 못했다"
		else
			diag=$(printf 'header = "Authorization: Bearer %s"\n' "$dash" | curl -fsS -m 10 -K - "$HUB_QUERY_URL/diag" 2>/dev/null)
			dash=""
			if [ -z "$diag" ]; then
				skip "Hub /diag를 읽지 못했다 ($HUB_QUERY_URL)"
			else
				nodes=$(kube get nodes -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' 2>/dev/null)
				# The node names are the words of $nodes on purpose.
				# shellcheck disable=SC2086
				printf '%s' "$diag" | python3 -c '
import json, sys
d = json.load(sys.stdin)
f = d.get("flows") or {}
c = f.get("counters") or {}
rows = {r["node"]: r for r in (f.get("collectors") or [])}
print("        flows counters: applied=%s duplicate=%s forbidden=%s unauthenticated=%s rejected=%s too_large=%s" % tuple(c.get(k, "?") for k in ("applied_total", "duplicate_total", "forbidden_total", "unauthenticated_total", "rejected_total", "too_large_total")))
for n in sys.argv[1:]:
    r = rows.get(n)
    if r is None:
        print("NODE %s MISSING" % n)
    else:
        print("NODE %s %s seq=%s flows=%s dropped=%s age=%.0fs" % (n, "STOPPED" if r.get("stopped") else "OK", r.get("last_seq"), r.get("last_flows"), r.get("last_dropped"), r.get("age_seconds", 0)))
' $nodes >"${TMPDIR:-/tmp}/verify-flows.$$" 2>&1
				while IFS= read -r line; do
					case $line in
					"        flows counters"*) printf '%s\n' "$line" ;;
					"NODE "*" OK "*) ok "수집기 ${line#NODE }" ;;
					"NODE "*" STOPPED "*) bad "수집기가 멈췄다: ${line#NODE }" ;;
					"NODE "*" MISSING") bad "Hub에 이 노드의 수집기 행이 없다: ${line#NODE } (이 노드의 출발 주소가 ipBlock에 없거나 수집기가 뜨지 않았다)" ;;
					*) printf '        %s\n' "$line" ;;
					esac
				done <"${TMPDIR:-/tmp}/verify-flows.$$"
				rm -f "${TMPDIR:-/tmp}/verify-flows.$$"
			fi
		fi
	fi
fi

head2 "V10 default PSA — hostNetwork Pod을 거부한다"
default_enforce=$(kube get namespace "$DENY_NS" \
	-o go-template='{{with index .metadata.labels "pod-security.kubernetes.io/enforce"}}{{.}}{{end}}' 2>/dev/null)
printf '        enforce 라벨: %s\n' "${default_enforce:-없음}"
case ${default_enforce:-} in
baseline | restricted) psa_reject "$DENY_NS" "$DENY_NS" ;;
*) skip "$DENY_NS 에 PSA 라벨이 없다 (적용 여부는 사람이 정한다: scripts/default-ns-psa.sh)" ;;
esac

head2 "요약"
printf '  PASS %d  FAIL %d  SKIP %d\n' "$pass_count" "$fail_count" "$skip_count"
if [ "$fail_count" -gt 0 ]; then
	exit 1
fi
