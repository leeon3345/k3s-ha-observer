#!/usr/bin/env bash
# Puts PSA `baseline` on the emptied `default` Namespace (ADR-008 D3).
#
# Kept out of scripts/apply.sh on purpose: this changes a Namespace the
# observer does not own, and whether to do it is the operator's call
# (TASK-011 Scope 1).
#
# Consequence to know before running it: `kubectl debug node/...` creates a
# privileged Pod in `default` and will be refused afterwards. Run node debug
# with `-n observer-net` instead (ADR-008 D3).
#
#   scripts/default-ns-psa.sh            show what is there now and the plan
#   scripts/default-ns-psa.sh --apply    label it
#   scripts/default-ns-psa.sh --remove   take the three labels off again
set -euo pipefail

NS=default
KUBECTL_BIN=${KUBECTL:-kubectl}

kube() {
	# shellcheck disable=SC2086
	$KUBECTL_BIN "$@"
}

mode=show
case ${1:-} in
"") : ;;
--apply) mode=apply ;;
--remove) mode=remove ;;
*)
	printf 'usage: %s [--apply|--remove]\n' "$0" >&2
	exit 2
	;;
esac

command -v "${KUBECTL_BIN%% *}" >/dev/null 2>&1 || {
	printf 'ERROR: kubectl을 찾을 수 없다\n' >&2
	exit 1
}

printf '== 현재 %s 라벨\n' "$NS"
# shellcheck disable=SC2016
kube get namespace "$NS" -o go-template='{{range $k, $v := .metadata.labels}}  {{$k}}={{$v}}
{{end}}'

printf '\n== 현재 %s 안의 리소스 (ADR-008 D1: kubernetes Service만 남아야 한다)\n' "$NS"
kube -n "$NS" get all 2>&1 | sed 's/^/  /'

case $mode in
show)
	printf '\n위 목록에 kubernetes Service 외의 것이 있으면 라벨을 걸지 않는다.\n'
	printf '적용: %s --apply\n' "$0"
	printf '해제: %s --remove\n' "$0"
	;;
apply)
	printf '\n== 적용\n'
	kube label --overwrite namespace "$NS" \
		pod-security.kubernetes.io/enforce=baseline \
		pod-security.kubernetes.io/warn=baseline \
		pod-security.kubernetes.io/audit=baseline
	printf '\n확인: scripts/verify.sh 의 V10\n'
	printf '해제: %s --remove\n' "$0"
	;;
remove)
	printf '\n== 해제\n'
	kube label namespace "$NS" \
		pod-security.kubernetes.io/enforce- \
		pod-security.kubernetes.io/warn- \
		pod-security.kubernetes.io/audit-
	;;
esac
