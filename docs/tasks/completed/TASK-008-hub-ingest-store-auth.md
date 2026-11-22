# TASK-008: Hub 수신 확장 — 메모리 저장소, Heartbeat 표, Pod 토큰 인증

- Status: DONE (2026-11-22, Human)
- Related ADR: [ADR-001](../../decisions/ADR-001-observer-architecture.md) D1·D3 (Accepted), [ADR-007](../../decisions/ADR-007-storage-durability.md) D1·D2·D3-1 (Accepted), [ADR-005](../../decisions/ADR-005-heartbeat-node-failure.md) D1 (Accepted), [ADR-006](../../decisions/ADR-006-detection-engine.md) D1 (Accepted), [ADR-008](../../decisions/ADR-008-permissions-isolation.md) D4·D5 (Accepted)
- Date: 2026-11-20
- Branch: `task/008-hub-ingest-store-auth`
- 선행: TASK-004 머지. 인증(Scope 3)의 근거 ADR-008은 2026-11-20 승인됨
- 패키지: `internal/collector`, 새 `internal/store`, 새 `internal/auth`. `cmd/hub/main.go`는 컴파일 유지를 위한 최소 수정만
- 병렬: 묶음 2의 다른 Task와 동시에 진행 가능

> `APPROVED` 전에는 구현하지 않는다(Playbook §4).

## Objective

Hub가 v1 배치를 받아 1차 메모리 저장소(최근 15분)에 넣고, 엔진·대시보드가 읽을 수 있게 하며, 수집 API를 Pod 토큰으로 보호한다.

## Scope / Out of Scope

### Scope

1. **수신·순서** (ADR-001 D3, ADR-007 D3-1)
   - 중복 키 `(agent_id, boot_id, seq)` 집합(15분 범위)과 `(agent_id, boot_id)`별 `lastAppliedSeq`. 같은 키가 이미 있으면 `duplicate`, 키는 처음이지만 `lastAppliedSeq`보다 작으면 이력에만 넣고 `stale_seq`(ADR-001 D3). TASK-004가 정의한 `duplicate`를 여기서 처음 돌려준다.
   - **늦게 몰려온 배치**: `queue_wait_ms ≥ 5000`이면 이력에만 넣는다(ADR-006 D1). `attempt`는 기록만 한다.
   - 상태는 **송신 경로별로 따로** 둔다(ADR-001 변경 이력). 이 Task는 주 Agent 경로(`/v1/batches`)만 만들고, 수집기 경로는 TASK-014가 같은 방식으로 붙인다.
   - 200 응답은 TASK-004 형식. 대상 목록(TASK-007)을 함수로 받아 버전이 다를 때만 싣는다.
   - **빈 목록은 `[]`로 보낸다** (2026-11-21, Human): Agent는 `"targets": null`을 "버전 같음, 보관 목록 유지"로, `[]`를 "대상 없음"으로 읽는다(TASK-002 `targetStore.apply`). Go의 nil 슬라이스는 JSON `null`로 인코딩되므로, 버전이 달라 목록을 실을 때 대상이 0개면 빈 슬라이스(`[]wire.Target{}`)를 넣는다. 그러지 않으면 Agent가 옛 목록으로 계속 Probe한다. `null`은 버전이 같을 때만 쓴다.
2. **메모리 저장소** (ADR-007 D1·D2)
   - 시계열: 키 `(agent_id, target, name)`, 최근 15분, 시계열 2,000개 상한(초과 시 새 시계열의 샘플만 제외하고 응답 `excluded`에 개수·사유).
   - Probe 결과: `(agent_id, target_id, kind)`별 최근 15분.
   - Heartbeat 표(K6): Agent별 마지막 수신 시각(`recv_time`), 현재 boot, 인증 실패 도착 수.
   - 메모리 상한(전체 64Mi 초기값). 메트릭 DB 저장은 3단계라 "DB 미저장" 표시는 만들지 않는다.
   - 읽기 함수: 시계열 구간 조회, Agent·대상별 최신 결과, Heartbeat 표 스냅샷. 잠금 구간 안에서 외부 호출을 하지 않는다(ADR-001 D1).
   - **같은 샘플 중복 저장 방지** (2026-11-21, Human): Scope 1의 중복 검사는 `(agent_id, boot_id, seq)` 배치 단위라 이 경우를 못 걸러낸다. Agent의 메트릭 수집 주기와 배치 타이머는 둘 다 5초지만 따로 돌고, TASK-005의 `Latest()`는 꺼내도 값을 비우지 않으므로, 같은 샘플이 `seq`가 다른 두 배치에 실릴 수 있다. 시계열 `(agent_id, target, name)`에 추가할 때 **`observed_at`이 그 시계열의 마지막 값보다 새로울 때만** 넣고, 같거나 더 오래된 샘플은 버린다(응답 `excluded`에는 넣지 않는다).
3. **Pod 토큰 인증** (ADR-008 D5, ADR-005 D1)
   - `Authorization: Bearer` → TokenReview(`authentication.k8s.io/v1`, audience `observer-hub`). API 서버 주소·CA·Hub 토큰은 TASK-007과 같은 방식.
   - 역할 분담: `auth`는 헤더의 토큰만 검증해 `Identity{ServiceAccount, NodeName}`을 돌려준다(본문을 보지 않는다). `collector`는 경로에 맞는 ServiceAccount(`observer-system:agent`)인지 보고, 본문을 디코딩한 직후 `NodeName != "" && NodeName != batch.AgentID`면 `403`을 돌려준다. 노드 이름이 응답에 없으면 건너뛰고 기록한다(ADR-008 V3).
   - 캐시: 토큰 해시 키, 5분과 토큰 만료 중 짧은 쪽.
   - 실패: 토큰 없음·검증 실패·계정 불일치 → `401`·`403`. TokenReview 호출 실패 → 캐시가 유효하면 통과, 아니면 `503`. **검증 없이 받지 않는다.**
   - **인증 검증 불가 상태**: TokenReview 실패로 `503`을 돌려준 마지막 시각과 TokenReview 첫 성공 시각을 내보낸다. 엔진(TASK-009)이 ADR-005 D1의 가드·유예 판단에 쓴다. 종료 중·테이블 포화 `503`은 여기에 넣지 않는다.
   - 인증을 끄는 설정(개발용)은 두되 기본값은 켜짐이다. 꺼져 있으면 `/diag`에 표시한다.
4. `/diag`: 저장소 크기·시계열 수·제외 수, 인증 성공·실패·캐시 적중·검증 불가 수를 더한다.

### Out of Scope

| 항목 | 담당 |
|---|---|
| Incident·K4 DB 저장, 재시작 복구 | TASK-012 |
| 메트릭(K1·K2) DB 비동기 저장, `PERSIST_GAP` | 3단계(requirements-analysis §5.1) |
| 판정 | TASK-009 |
| 조회 API·대시보드 | TASK-010 |
| 수집 포트·조회 포트 분리(리스너) | TASK-012(`main.go`), 포트는 수집 8080 / 조회는 TASK-010에서 정함 |

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | 같은 키 동시 전송·뒤섞인 순서에서 한 번만 반영된다(`-race`). 늦은 `seq`와 `queue_wait_ms ≥ 5000` 배치는 이력에만 들어간다 | 테스트 로그 |
| AC2 | 15분이 지난 샘플은 빠지고, 시계열 상한 초과 시 응답 `excluded`가 채워진다 | 테스트 로그(가짜 시계) |
| AC3 | `httptest` TokenReview 서버로 올바른 토큰 200 / audience 다름 401 / 다른 계정 403 / 노드 이름 다름 403 / API 응답 없음 + 캐시 없음 503 / 캐시 있음 200 | 테스트 로그 |
| AC4 | 검증 불가 상태가 TokenReview 실패 503에서만 갱신되고, 종료 중 503에서는 갱신되지 않는다 | 테스트 로그 |
| AC5 | 토큰 원문이 로그·`/diag`·메모리 캐시 키에 없다(해시만) | 테스트 |
| AC6 | CI 통과 | CI 링크 |
| AC7 | 같은 시계열에 `observed_at`이 같거나 더 오래된 샘플이 `seq`가 다른 두 배치로 와도 한 번만 저장된다 | 테스트 로그 |
| AC8 | 버전이 다르고 대상이 0개면 응답 JSON에 `"targets":[]`가 찍히고, 버전이 같으면 `"targets":null`이 찍힌다 | 테스트 로그 |

## Test Plan

- AI: 단위·동시성 테스트, CI.
- 사람: TASK-012 뒤 ADR-008 V3(토큰 4종)·V7(Hub 재배치 직후)을 스크립트로.

## Expected Evidence

- 테스트·CI 링크, `/diag` 예시, 변경 파일과 Diff

## Evidence

구현 PR: [#59](https://github.com/leeon3345/k3s-ha-observer/pull/59) (머지 `50ee426`). head 커밋 `0105a3a`의 CI check run `verify`는 `success`였다.

### AC별 판정

| AC | 판정 | 근거 테스트 |
|---|---|---|
| AC1 | 충족 | `collector`: `TestConcurrentSameKeyAppliedOnce`(`-race`), `TestShuffledSeqAppliedOnce`, `TestDuplicateBatchStoredOnce`, `TestStaleSeqIsHistoryOnly`, `TestLateBatchIsHistoryOnly`, `TestStaleBootIsHistoryOnly` · `store`: `TestClaimConcurrentSameKey` |
| AC2 | 충족 | `store`: `TestRetentionDropsOldSamples`, `TestSeriesLimitExcludesNewSeriesOnly` · `collector`: `TestRetentionThroughReceivePath`, `TestExcludedReachesTheResponse` |
| AC3 | 충족 | `auth`: `TestVerifyAcceptsAgentToken`, `TestVerifyRefusesOtherAudience`, `TestVerifyFallsBackToCacheThenFails`, `TestVerifyAPIErrorIsUnavailable` · `collector`: `TestTokenRefusals`, `TestTokenReviewEndToEnd` |
| AC4 | 충족 | `collector`: `TestUnavailableStateOnlyFromTokenReview` |
| AC5 | 충족 | `auth`: `TestTokenNeverLeaves` · `collector`: `TestTokenIsNotInLogsOrDiag` |
| AC6 | 충족 | PR #59 CI `verify` success |
| AC7 | 충족 | `store`: `TestSameObservedAtStoredOnce` · `collector`: `TestSameSampleOnTwoBatchesStoredOnce` |
| AC8 | 충족 | `collector`: `TestTargetsOnlyWhenVersionDiffers` |

### 남는 일 (2026-11-22, Human)

- `cmd/hub/main.go`는 `AuthDisabled: true`로 둔다(병렬 진행 규칙 3). Hub는 시작 로그 `WARN "pod token verification is disabled"`와 `/diag`의 `auth.enabled: false`로 이를 드러낸다. 인증을 켜고 검증기를 연결하는 일은 TASK-012 범위에 적었다(INDEX).
- ADR-008 V3(토큰 4종)·V7(Hub 재배치 직후)은 Test Plan의 사람 검증이다. 실제 검증기가 연결된 Hub가 필요하므로 TASK-012 뒤에 한다.
