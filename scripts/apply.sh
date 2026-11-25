#!/usr/bin/env bash
# Applies deploy/ to the cluster in order (TASK-011 Scope 7, ADR-008 D9: the
# operator applies, never the AI session).
#
#   scripts/apply.sh                 preflight -> server dry-run -> apply
#   scripts/apply.sh --dry-run       preflight -> server dry-run, applies nothing
#   scripts/apply.sh --no-workloads  dry-run everything, apply 00..30 only
#   KUBECTL="sudo k3s kubectl" scripts/apply.sh
#
# --no-workloads is for the TASK-001 image: its Hub opens the ingest port
# only, so the readiness and liveness probes on the query port would never
# pass. The Namespace, RBAC, Services and NetworkPolicy are applied and
# verifiable (ADR-008 V1, V2, V10) while the Hub and Agent are left out until
# the TASK-012 image exists.
#
# Two addresses are fixed and cannot be shared (ADR-005 D1, ADR-009 D5):
# clusterIP 10.43.0.50 and nodePort 30080. The preflight stops if anything
# else already holds them.
set -euo pipefail

NS=observer-system
NET_NS=observer-net
FIXED_CLUSTER_IP=10.43.0.50
FIXED_NODE_PORT=30080
OUR_SERVICES="$NS/observer-hub $NS/observer-hub-query"

KUBECTL_BIN=${KUBECTL:-kubectl}
DEPLOY_DIR=$(cd "$(dirname "$0")/../deploy" && pwd)

# Apply order: Namespaces (PSA labels must exist before any Pod is admitted;
# 00 holds observer-system and observer-net), RBAC, Services (take the fixed
# addresses), NetworkPolicy (closed before the Hub listens, and holding the
# collectors' source addresses before they exist), Hub, Agent, collector.
# The collector goes last: it needs the Hub to answer, and the Hub's policy
# to admit it.
FILES="00-namespace.yaml
10-rbac.yaml
20-hub-service.yaml
30-networkpolicy-hub.yaml
40-hub-deployment.yaml
50-agent-daemonset.yaml
60-collector-daemonset.yaml"

# Everything above the workloads: what --no-workloads applies.
BASE_FILES="10-rbac.yaml
20-hub-service.yaml
30-networkpolicy-hub.yaml"

WORKLOAD_FILES="40-hub-deployment.yaml
50-agent-daemonset.yaml
60-collector-daemonset.yaml"

DRY_RUN_ONLY=no
WITH_WORKLOADS=yes
case ${1:-} in
"") : ;;
--dry-run) DRY_RUN_ONLY=yes ;;
--no-workloads) WITH_WORKLOADS=no ;;
*)
	printf 'usage: %s [--dry-run|--no-workloads]\n' "$0" >&2
	exit 2
	;;
esac

kube() {
	# shellcheck disable=SC2086
	$KUBECTL_BIN "$@"
}

die() {
	printf 'ERROR: %s\n' "$1" >&2
	exit 1
}

step() {
	printf '\n== %s\n' "$1"
}

step "전제 확인"
command -v "${KUBECTL_BIN%% *}" >/dev/null 2>&1 || die "kubectl을 찾을 수 없다: $KUBECTL_BIN"
kube version --request-timeout=10s >/dev/null 2>&1 || die "API 서버에 연결되지 않는다"
for f in $FILES; do
	[ -f "$DEPLOY_DIR/$f" ] || die "매니페스트가 없다: $DEPLOY_DIR/$f"
done
printf 'kubectl: %s\n매니페스트: %s\n' "$KUBECTL_BIN" "$DEPLOY_DIR"

step "고정 주소 충돌 검사 ($FIXED_CLUSTER_IP, NodePort $FIXED_NODE_PORT)"
# {{...}} is a go-template for kubectl, not shell.
# shellcheck disable=SC2016
holders=$(kube get services --all-namespaces -o go-template='{{range .items}}{{$ns := .metadata.namespace}}{{$name := .metadata.name}}{{if eq (printf "%v" .spec.clusterIP) "'"$FIXED_CLUSTER_IP"'"}}{{$ns}}/{{$name}} clusterIP
{{end}}{{range .spec.ports}}{{if eq (printf "%v" .nodePort) "'"$FIXED_NODE_PORT"'"}}{{$ns}}/{{$name}} nodePort
{{end}}{{end}}{{end}}')

conflict=no
while read -r svc kind; do
	[ -n "$svc" ] || continue
	mine=no
	for ours in $OUR_SERVICES; do
		[ "$svc" = "$ours" ] && mine=yes
	done
	if [ "$mine" = yes ]; then
		printf '이미 우리 Service가 쓰고 있다 (재적용으로 유지됨): %s %s\n' "$svc" "$kind"
	else
		printf 'CONFLICT: %s 가 %s 를 쓰고 있다\n' "$svc" "$kind"
		conflict=yes
	fi
done <<EOF
$holders
EOF

if [ "$conflict" = yes ]; then
	printf '\n' >&2
	printf '다른 Service가 고정 주소를 쓰고 있어 멈춘다. 그 Service를 지우거나 옮긴 뒤\n' >&2
	printf '다시 실행한다. 지울 때의 명령 형식:\n' >&2
	printf '  %s -n <namespace> delete service <name>\n' "$KUBECTL_BIN" >&2
	exit 1
fi
[ -n "$holders" ] || printf '충돌 없음\n'

step "Namespace"
kube apply --dry-run=server -f "$DEPLOY_DIR/00-namespace.yaml"
if [ "$DRY_RUN_ONLY" = yes ] && { ! kube get namespace "$NS" >/dev/null 2>&1 || ! kube get namespace "$NET_NS" >/dev/null 2>&1; }; then
	printf '\n--dry-run: Namespace %s 또는 %s 가 아직 없다. 나머지 매니페스트는 두 Namespace가\n' "$NS" "$NET_NS"
	printf '있어야 서버 dry-run이 되므로 여기서 멈춘다. 먼저 다음을 실행한다:\n'
	printf '  %s apply -f %s/00-namespace.yaml\n' "$KUBECTL_BIN" "$DEPLOY_DIR"
	exit 0
fi
if [ "$DRY_RUN_ONLY" = no ]; then
	kube apply -f "$DEPLOY_DIR/00-namespace.yaml"
fi

step "서버 dry-run (나머지)"
for f in $FILES; do
	[ "$f" = 00-namespace.yaml ] && continue
	printf -- '-- %s\n' "$f"
	kube apply --dry-run=server -f "$DEPLOY_DIR/$f"
done

if [ "$DRY_RUN_ONLY" = yes ]; then
	printf '\n--dry-run 이므로 적용하지 않았다.\n'
	exit 0
fi

if [ "$WITH_WORKLOADS" = yes ]; then
	apply_files="$BASE_FILES
$WORKLOAD_FILES"
else
	apply_files=$BASE_FILES
fi

step "적용"
for f in $apply_files; do
	printf -- '-- %s\n' "$f"
	kube apply -f "$DEPLOY_DIR/$f"
done
if [ "$WITH_WORKLOADS" = no ]; then
	printf '\n--no-workloads: 아래는 서버 dry-run만 하고 적용하지 않았다.\n'
	for f in $WORKLOAD_FILES; do
		printf '  %s\n' "$f"
	done
	printf 'TASK-012 이미지에서 digest를 바꾼 뒤 옵션 없이 다시 실행한다.\n'
fi

step "결과"
kube -n "$NS" get serviceaccount,service,networkpolicy,deployment,daemonset,pod -o wide || true
kube -n "$NET_NS" get serviceaccount,daemonset,pod -o wide || true
printf '\nSecret (없어도 Hub는 뜬다. scripts/create-secrets.sh 참고):\n'
kube -n "$NS" get secret observer-db observer-dashboard-token 2>&1 || true

printf '\n검증: scripts/verify.sh'
if [ "$WITH_WORKLOADS" = no ]; then
	printf ' (V1·V2·V10만 판정되고 V4·V6은 SKIP이다)'
fi
printf '\n'
if [ "$WITH_WORKLOADS" = yes ]; then
	printf 'Hub Ready 대기: %s -n %s rollout status deployment/observer-hub --timeout=120s\n' "$KUBECTL_BIN" "$NS"
	printf 'Agent 대기:     %s -n %s rollout status daemonset/observer-agent --timeout=120s\n' "$KUBECTL_BIN" "$NS"
	printf '수집기 대기:   %s -n %s rollout status daemonset/observer-collector --timeout=120s\n' "$KUBECTL_BIN" "$NET_NS"
fi

printf '\n전부 되돌리려면 (Secret은 남는다):\n'
for f in 60-collector-daemonset.yaml 50-agent-daemonset.yaml 40-hub-deployment.yaml 30-networkpolicy-hub.yaml 20-hub-service.yaml 10-rbac.yaml; do
	printf '  %s delete -f %s/%s\n' "$KUBECTL_BIN" "$DEPLOY_DIR" "$f"
done
printf '  %s delete -n %s secret observer-db observer-dashboard-token\n' "$KUBECTL_BIN" "$NS"
printf '  %s delete -f %s/00-namespace.yaml\n' "$KUBECTL_BIN" "$DEPLOY_DIR"
