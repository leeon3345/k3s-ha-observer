#!/usr/bin/env bash
# Creates the two optional Secrets the Hub mounts (TASK-011 Scope 7).
#
#   observer-db                key "dsn"    PostgreSQL connection string
#   observer-dashboard-token   key "token"  read-only query token
#
# Run this on master-1 as the cluster administrator (ADR-008 D9). Nothing is
# written to disk and no value is passed as a command-line argument, so the
# values do not reach the shell history, a file, or `ps` output.
#
# Rotation: run this again, answer "y" when asked to replace, then restart the
# Hub (the command is printed at the end).
#
#   KUBECTL="sudo k3s kubectl" scripts/create-secrets.sh
set -euo pipefail

NS=observer-system
KUBECTL_BIN=${KUBECTL:-kubectl}

kube() {
	# Unquoted on purpose: KUBECTL may be "sudo k3s kubectl".
	# shellcheck disable=SC2086
	$KUBECTL_BIN "$@"
}

die() {
	printf 'ERROR: %s\n' "$1" >&2
	exit 1
}

# Returns 0 when the Secret exists and the operator agreed to replace it,
# 1 when it should be skipped.
replace_or_skip() {
	local name answer
	name=$1
	if ! kube -n "$NS" get secret "$name" >/dev/null 2>&1; then
		return 0
	fi
	printf 'Secret %s/%s 이(가) 이미 있다. 교체할까? [y/N] ' "$NS" "$name"
	read -r answer
	case $answer in
	y | Y | yes | YES)
		kube -n "$NS" delete secret "$name"
		return 0
		;;
	*)
		printf '건너뜀: %s\n' "$name"
		return 1
		;;
	esac
}

command -v "${KUBECTL_BIN%% *}" >/dev/null 2>&1 || die "kubectl을 찾을 수 없다: $KUBECTL_BIN"

kube get namespace "$NS" >/dev/null 2>&1 ||
	die "Namespace $NS 가 없다. 먼저 실행: $KUBECTL_BIN apply -f deploy/00-namespace.yaml"

printf '== %s/observer-db (DB 연결 문자열) ==\n' "$NS"
printf '입력은 화면에 보이지 않는다. 빈 입력이면 DB Secret을 만들지 않는다\n'
printf '(DB 없이 뜨면 Hub는 메모리 저장소만 쓰고 storage degraded 로 보고한다).\n'
printf 'DSN: '
read -rs dsn
printf '\n'

if [ -z "$dsn" ]; then
	printf '빈 입력 — observer-db 를 만들지 않는다.\n\n'
else
	printf 'DSN 확인 입력: '
	read -rs dsn2
	printf '\n'
	[ "$dsn" = "$dsn2" ] || die "두 입력이 다르다. 아무것도 만들지 않았다"
	unset dsn2
	case $dsn in
	*sslmode=verify-full*) : ;;
	*) printf 'WARN: DSN에 sslmode=verify-full 이 없다 (ADR-007 Security).\n' ;;
	esac
	if replace_or_skip observer-db; then
		printf '%s' "$dsn" |
			kube -n "$NS" create secret generic observer-db --from-file=dsn=/dev/stdin
	fi
	unset dsn
	printf '\n'
fi

printf '== %s/observer-dashboard-token (조회 토큰) ==\n' "$NS"
if replace_or_skip observer-dashboard-token; then
	# 32 random bytes, hex encoded (ADR-009 D5). od is used so the value never
	# becomes a command-line argument.
	token=$(head -c 32 /dev/urandom | od -An -v -tx1 | tr -d ' \n')
	[ ${#token} -eq 64 ] || die "토큰 생성 실패 (길이 ${#token})"
	printf '%s' "$token" |
		kube -n "$NS" create secret generic observer-dashboard-token --from-file=token=/dev/stdin
	printf '\n조회 토큰 (이 화면에서 한 번만 보여 준다. 암호 관리자에 넣고 파일로 저장하지 않는다):\n\n'
	printf '  %s\n\n' "$token"
	unset token
else
	printf '기존 토큰을 그대로 쓴다.\n\n'
fi

printf '사용법\n'
printf '  브라우저: NodePort 30080 접속 뒤 토큰 입력 화면에 붙여넣는다\n'
printf '  curl:     -H "Authorization: Bearer <토큰>"\n\n'
printf 'Hub가 이미 떠 있으면 새 값을 읽히려면 재시작한다:\n'
printf '  %s -n %s rollout restart deployment/observer-hub\n\n' "$KUBECTL_BIN" "$NS"
printf '지우려면:\n'
printf '  %s -n %s delete secret observer-db observer-dashboard-token\n' "$KUBECTL_BIN" "$NS"
