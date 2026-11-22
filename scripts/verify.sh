#!/usr/bin/env bash
# Prints the ADR-008 verification items that can be checked from the cluster
# on one screen (TASK-011 Scope 7, AC2):
#
#   V1   PSA        observer-system accepts Hub/Agent, rejects a hostNetwork Pod
#   V2   RBAC       hub / agent permissions match ADR-008 D4
#   V4   NetPol     allow/deny pair on the ingest port, both allowed on query
#   V6   kubelet    Hub stays Ready with no restarts
#   V10  default    `default` rejects a hostNetwork Pod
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
FIXED_CLUSTER_IP=10.43.0.50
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
