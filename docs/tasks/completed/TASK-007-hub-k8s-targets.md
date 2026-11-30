# TASK-007: Hub K8s 조회와 Probe 대상 목록

- Status: DONE (2026-11-22, Human)
- Related ADR: [ADR-004](../../decisions/ADR-004-k8s-api-access.md) D1\~D5 (Accepted), [ADR-002](../../decisions/ADR-002-probe-strategy.md) D2·D5 (Accepted)
- Date: 2026-11-20
- Branch: `task/007-hub-k8s-targets`
- 선행: TASK-004 머지
- 패키지: 새 `internal/k8s`(조회·캐시), 새 `internal/targets`(대상 목록). 다른 패키지는 건드리지 않는다
- 병렬: 묶음 2의 다른 Task와 동시에 진행 가능

> `APPROVED` 전에는 구현하지 않는다(Playbook §4).

## Objective

Hub가 5초마다 Kubernetes API를 읽어 스냅샷을 만들고, 그 스냅샷에서 Probe 대상 목록(`wire` 타입)과 버전을 만든다.

## Scope / Out of Scope

### Scope

1. **조회** (ADR-004 D1·D3)
   - 표준 `net/http`. 주소는 `KUBERNETES_SERVICE_HOST`·`PORT`, 서버 인증서는 `ca.crt`, 토큰은 요청마다 다시 읽는다.
   - `pods`·`services`·`nodes`를 각각 `list`. 주기 5초, 제한 시간 3초(설정값). `resourceVersion`을 지정하지 않는다.
   - ADR-004 D3 표의 필드만 디코딩한다(`readinessProbe`·`resources` 포함). 원본 JSON을 보관·출력하지 않는다(평문 `env` 노출 방지).
2. **캐시** (ADR-004 D4)
   - 리소스별 스냅샷을 통째로 교체한다. 리소스별 마지막 성공 시각을 기록하고, 3주기(15초)를 넘으면 "K8s 조회 지연" 상태를 낸다.
   - 세 리소스의 첫 LIST가 모두 성공하기 전에는 "준비 안 됨"을 낸다(엔진·매핑이 쓰지 않게). readiness와 묶지 않는다.
   - 읽기 함수: Pod 찾기(UID·IP), Service 찾기(ClusterIP·NodePort), 노드 Ready 조건, 컨테이너 limit, workload 이름(ReplicaSet 이름에서 `pod-template-hash` 제거).
3. **대상 목록** (ADR-002 D2, 검토 [3])
   - 관측 대상 Namespace(설정값, 기본 `online-boutique`)의 Service 중 selector와 ClusterIP가 있는 것.
   - selector와 targetPort가 같은 Service는 하나로 묶고 type `ClusterIP`를 대표로 쓴다. 이름 포트는 Pod 컨테이너 포트 번호로 바꿔 비교한다(`frontend`·`frontend-external` → 1개).
   - 방식은 백엔드 Pod의 readinessProbe에서 고른다: gRPC → gRPC Health, HTTP → 같은 경로·헤더, TCP·없음 → 연결만. 포트는 readinessProbe 포트와 같은 targetPort의 Service 포트.
   - frontend는 업무 호출 대상으로 표시한다(ADR-002 D8).
   - Pod 목록: 삭제 중이 아니고 IP가 있는 Pod(Ready 여부로 빼지 않음), UID로 식별.
   - 버전: 목록 내용의 해시. 바뀔 때만 버전이 바뀐다.
4. **함수 계약**: `k8s.Cache`의 `Run(ctx)`·`Snapshot()`, `targets.Build(snap k8s.Snapshot, namespace string) (version string, list []wire.Target)`. TASK-008의 `Targets` 함수로 TASK-012가 연결한다.

### Out of Scope

| 항목 | 담당 |
|---|---|
| IP → workload 매핑을 Edge에 적용 | TASK-014 |
| 배치 응답에 목록 싣기 | TASK-008 |
| RBAC 매니페스트 | TASK-011 |

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | 기준선 §2.3의 11개 대상을 담은 합성 fixture(Online Boutique 12 Service + 11 Deployment의 Pod, `env` 없음)에서 대상 목록이 11개이고 방식·포트가 기준선 표와 같다. `frontend-external`은 `frontend`에 묶인다 | 테스트 로그 |
| AC2 | `httptest` API 서버로 토큰 교체 뒤 새 토큰 사용, 제한 시간, 조회 실패 시 마지막 스냅샷 유지와 15초 뒤 지연 상태를 확인한다 | 테스트 로그 |
| AC3 | 디코딩 구조체에 `env`·Secret 관련 필드가 없다(테스트로 고정) | 테스트 |
| AC4 | (사람, TASK-012 뒤) Hub 진단 API의 대상 목록을 `kubectl get svc,pods -n online-boutique -o wide`와 대조해 일치 — ADR-002 V3, ADR-004 V5 | 실행 출력 |
| AC5 | `go test -race`·CI 통과 | CI 링크 |

## Test Plan

- AI: 합성 fixture와 `httptest` 테스트, CI. 실제 클러스터 출력은 `env`가 섞일 수 있어 fixture로 쓰지 않는다.
- 사람: AC4.

## Expected Evidence

- 테스트·CI 링크, 대상 목록 예시, 변경 파일과 Diff

## Evidence

Status는 `APPROVED`(2026-11-21, Human)에서 `DONE`(2026-11-22, Human)으로 사람이 정했다.

### AC4 — 대상 목록과 클러스터 대조 (사람 실행, 2026-11-22, master-1)

`scripts/task-012-check.sh targets`(이미지 `sha256:e31b6042…c9a1`): PASS 6, FAIL 0.

- Hub `/diag`의 대상 11개(앱 10 + redis-cart)가 `kubectl get svc,pods -n online-boutique -o wide`와 일치했다. gRPC 9, HTTP 1(frontend, 업무 호출 대상), TCP 1(redis-cart).
- Service 12개 중 `frontend-external`은 `frontend`에 묶여 따로 나오지 않았다. selector와 ClusterIP가 있는 Service 12개가 모두 대상 또는 묶인 이름으로 설명된다. selector 없는 Service는 없다.
- 대상별 ClusterIP·포트가 Service와 같고, 대상별 Pod 목록이 selector가 고르는 Pod와 같다. Hub의 Pod 캐시가 관측 Namespace의 Pod 11개를 모두 갖고 있다.
- ADR-002 V3, ADR-004 V5(관측 Namespace 기준)의 근거다.
