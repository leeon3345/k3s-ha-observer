# TASK-011: 배포 매니페스트와 적용·검증 스크립트

- Status: APPROVED (2026-11-21, Human)
- Related ADR: [ADR-008](../../decisions/ADR-008-permissions-isolation.md) D1~D6·D9 (Accepted), [ADR-001](../../decisions/ADR-001-observer-architecture.md) D2·D4 (Accepted), [ADR-005](../../decisions/ADR-005-heartbeat-node-failure.md) D1 (Accepted), [ADR-009](../../decisions/ADR-009-dashboard.md) D5 (Accepted), [ADR-010](../../decisions/ADR-010-go-build-image.md) D3~D5 (Accepted), [ADR-007](../../decisions/ADR-007-storage-durability.md) Security (Accepted)
- Date: 2026-11-20
- Branch: `task/011-deploy-manifests`
- 선행: ADR-008 Accepted(2026-11-20 승인됨, D8 보류). 코드 Task와 독립이라 TASK-004 없이도 시작 가능
- 패키지: 새 `deploy/`(YAML), 새 `scripts/`(사람이 실행할 셸). Go 코드는 건드리지 않는다
- 병렬: 묶음 2의 다른 Task와 동시에 진행 가능

> `APPROVED` 전에는 구현하지 않는다(Playbook §4). 적용은 사람이 한다(Playbook §7.4, ADR-008 D9).

## Objective

`observer-system`에 Hub·Agent를 올리는 매니페스트와, 사람이 한 번에 적용·검증할 스크립트를 만든다.

## Scope / Out of Scope

### Scope

1. **Namespace·PSA** (ADR-008 D1·D3): `observer-system`(`enforce`·`warn`·`audit` = `restricted`). 비운 `default`에 `baseline` 라벨을 거는 명령은 스크립트에 따로 둔다(사람이 실행 여부 결정). `observer-net`은 TASK-014.
2. **ServiceAccount·RBAC** (ADR-008 D4): `hub`(ClusterRole `pods`·`services`·`nodes` `list`, `tokenreviews` `create`), `agent`(ClusterRole `nodes/stats` `get`). 그 밖의 권한 없음.
3. **Hub Deployment** (ADR-001 D2·D4)
   - replica 1, `not-ready`·`unreachable` toleration 30초, master-3 soft affinity, Burstable(limit 256Mi 초기값).
   - 이미지는 digest 고정·`IfNotPresent`(ADR-010), `command`로 `hub` 선택.
   - 컨테이너 포트: 수집 8080, 조회 8090(제안). readiness·liveness는 조회 포트의 `/readyz`·`/healthz`(ADR-008 D6).
   - Secret 마운트(파일): DB 연결 문자열(`observer-db`), 조회 토큰(`observer-dashboard-token`). 두 볼륨 모두 `optional: true`라 Secret이 없어도 Hub가 뜬다(DB 없음 → 메모리만, `storage degraded`. 토큰 없음 → 조회 전부 거부). API로 Secret을 읽지 않는다.
   - 조회 포트 Probe(8090)는 **TASK-012 이미지부터** 유효하다. TASK-001 이미지는 8080 하나만 연다.
   - securityContext: `runAsNonRoot`, `allowPrivilegeEscalation: false`, `capabilities.drop: [ALL]`, `seccompProfile: RuntimeDefault`, `readOnlyRootFilesystem: true`.
4. **Hub Service**: 수집 `observer-hub` ClusterIP **`10.43.0.50`**:8080(ADR-005 D1), 조회 `observer-hub-query` NodePort **30080** → 8090(ADR-009 D5).
5. **Agent DaemonSet**: 같은 이미지·`command: agent`, downward API(노드 이름, `status.hostIP`), `OBSERVER_HUB_URL=http://10.43.0.50:8080`, 기본 SA 토큰(kubelet용) + Hub 전용 projected 토큰(audience `observer-hub`, 만료 1시간), 메모리 64Mi 초기값, Hub와 같은 securityContext.
6. **NetworkPolicy** (ADR-008 D6): Hub ingress — 수집 포트는 Agent Pod 라벨만, 조회 포트는 `ports`만 지정(출발지 제한 없음). egress 제한 없음.
7. **스크립트** (사람이 master-1에서 실행)
   - `scripts/create-secrets.sh`: DB 연결 문자열을 `read -s`로 입력받아 Secret 생성(셸 기록·파일에 남기지 않음, 빈 입력이면 DB Secret은 건너뜀), 조회 토큰을 무작위 32바이트로 생성해 Secret에 넣고 한 번만 화면에 보여 줌. 교체는 재실행 + Hub 재시작.
   - `scripts/apply.sh`: 적용 전에 `10.43.0.50`·NodePort 30080을 쓰는 Service가 이미 있는지 확인하고 있으면 멈춘다. 그다음 서버 dry-run → 순서대로 적용.
   - `scripts/verify.sh`: ADR-008 V1(PSA dry-run), V2(`can-i --list` hub·agent), V4(NetworkPolicy 허용·차단 쌍), V6(Hub Ready 유지), V10(`default` PSA) 결과를 한 화면에 출력.
   - 지워야 할 리소스가 생기면 삭제 명령을 같이 보여 준다.

### Out of Scope

| 항목 | 담당 |
|---|---|
| AI 읽기 계정(ADR-008 D8) | 보류 |
| conntrack 수집기 DaemonSet·`observer-net` | TASK-014 |
| 이미지 빌드·Push | TASK-001 경로(H1~H5) |
| E4 주입용 NetworkPolicy | TASK-013 |

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | 모든 매니페스트가 `kubectl apply --dry-run=server`를 통과한다(사람 실행) | 실행 출력 |
| AC2 | `verify.sh`의 V1·V2·V10이 기대값과 같다. V4(NetworkPolicy 쌍)·V6(Hub Ready)은 TASK-012 이미지 배포 뒤 같은 스크립트로 확인한다 | 실행 출력 |
| AC3 | 저장소에 Secret 값·토큰·연결 문자열이 없다(`git grep` 검사) | 검사 출력 |
| AC4 | Hub Service ClusterIP가 `10.43.0.50`, NodePort가 30080으로 만들어진다 | `kubectl get svc -n observer-system` |
| AC5 | (TASK-012 이미지 뒤) Agent 3/3, Hub 1/1 Ready | 실행 출력 |

## Test Plan

- AI: YAML 작성, 정적 검사(필수 필드·securityContext·Secret 미포함), 스크립트 `bash -n`·`shellcheck`(가능하면).
- 사람: dry-run → 적용 → `verify.sh`.

## Expected Evidence

- `verify.sh` 출력, `kubectl get` 출력, 변경 파일과 Diff
