# TASK-009: 탐지 엔진 — Heartbeat·노드 판정, 서비스·자원 판정, Incident

- Status: DONE (2026-11-22, Human)
- Related ADR: [ADR-005](../../decisions/ADR-005-heartbeat-node-failure.md) D1\~D6 (Accepted), [ADR-006](../../decisions/ADR-006-detection-engine.md) D1\~D8 (Accepted), [ADR-007](../../decisions/ADR-007-storage-durability.md) D5 (Accepted)
- Date: 2026-11-20
- Branch: `task/009-detection-engine`
- 선행: TASK-004 머지, ADR-005·006 Accepted(2026-11-20 승인됨)
- 패키지: 새 `internal/engine`. 다른 패키지를 import하지 않는다(`wire` 제외). 입력은 엔진 패키지 안의 작은 구조체로 받고, 저장소·K8s 캐시와의 연결은 TASK-012
- 병렬: 묶음 2의 다른 Task와 동시에 진행 가능. 묶음 2에서 가장 큰 Task라 한 세션이 맡는다

> `APPROVED` 전에는 구현하지 않는다(Playbook §4).

## Objective

ADR-005·006의 규칙을 **순수 함수**로 구현한다: `Step(현재 상태, 입력, 현재 시각) → (다음 상태, 이벤트)`. 시계와 I/O는 함수 밖에 둔다. 이 설계가 표 기반·속성 기반 테스트의 전제다(TASK-003 "후속 Task에 넣을 테스트").

## Scope / Out of Scope

### Scope

1. **입력 구조체**: Agent별 Heartbeat(마지막 수신, boot, 인증 실패 수), 인증 검증 불가 상태(TASK-008), 지점별 Probe 결과, 메트릭 샘플, K8s 정보(Pod 배치·Ready·`restartCount`·UID·limit, Node Ready, 캐시 나이·준비 여부), Hub 가동 시각.
2. **Heartbeat·노드** (ADR-005)
   - 1초 평가, 10초 Suspected·15초 Unreachable. 연속 2회 수신으로 복구, 복구 시각은 첫 수신.
   - 유예: Hub 가동 15초 + TokenReview 첫 성공 뒤 15초. 인증 검증 불가 가드(마지막 503 뒤 15초까지 새 판정 보류, 관측자 문제 표시).
   - 교차 근거 분류(노드 장애 의심 / Agent 이상 / 원인 미상 / Agent 재시작), 새 `boot_id`면 Incident 없이 이벤트.
3. **서비스 판정** (ADR-006 D1\~D4-1)
   - 지점별 연속 결과, 1초 평가, 신선도 만료 15초. DOWN = 2곳 이상이 각각 연속 2회 실패. Suspected 규칙, Agent 2곳 이상 Unreachable이면 Suspected까지만.
   - 단기 재시작 보조 규칙(앞뒤 10초 K8s 근거), 실패 없는 재시작은 이벤트.
   - 원인 분류표(연결 거부·연결 timeout·헬스 timeout·`NOT_SERVING`·업무 호출 실패 → 의존 구간 의심).
   - 지연 WARN: 기준선 × 3 이상이면서 + 50ms 이상, 2곳 × 연속 2회. **기준선은 설정 초기값(연결·헬스 10ms, 업무 호출 25ms)만 구현한다.** 학습·DB 저장은 3단계(requirements-analysis §5.1)로 미루고 자리만 둔다.
   - 오류율 WARN: 연결·헬스 실패율만, 2곳 이상 1분 20%, 닫기 10% 미만 + UP.
4. **자원 판정** (ADR-006 D5): 컨테이너 CPU/limit 80%·메모리 90%, 노드 CPU 90%·가용 메모리 10%, 연속 3샘플. limit 없으면 "limit 없음". `psi`는 근거로만.
5. **Incident** (ADR-006 D6·D7)
   - 키 (대상, 종류), 대상은 서비스·컨테이너·노드. 종류: 가용성(WARN·오류율 < Suspected < DOWN), 지연, 의존 구간, 자원-CPU, 자원-메모리, 노드.
   - 승격·강등, 히스테리시스(D6 표 전 행), 복구 시각·확정 시각, 재발 표시(60초).
   - 노드-서비스 연결(노드 Incident가 열린 시각의 Pod 배치), 의존 구간-가용성 순서 무관 연결·흡수.
   - 판정 근거 필드(규칙, 기준값, 실제 값, 지점별 결과, 결과 시각, 관련 K8s 상태), 2KiB 상한.
6. 이벤트 타입: 상태 전이, Incident 열기·갱신·닫기, 관측자 이벤트. DB 기록은 TASK-012가 이벤트를 받아 한다.

### Out of Scope

| 항목 | 담당 |
|---|---|
| 기준선 학습·DB 저장(ADR-006 D4) | 3단계 |
| 저장소·K8s 캐시에서 입력 만들기, 이벤트 저장 | TASK-012 |
| 화면 표시 | TASK-010 |

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | ADR-005 D1·D4, ADR-006 D2·D3·D4·D4-1·D5·D6 표의 **모든 행**에 표 기반 테스트가 있다 | 테스트 목록 |
| AC2 | **속성 기반 테스트**: (a) 근거가 3곳 중 2곳 미만이면 DOWN이 아니다 (b) Suspected를 거치지 않고 Unreachable로 가지 않는다 (c) 연속 2회 정상 수신 전에는 노드 복구 이벤트가 없다 (d) 같은 (대상, 종류)에 열린 Incident는 항상 1개 이하 (e) 같은 입력·시각이면 같은 출력(결정적) | 테스트 로그 |
| AC3 | 탐지 지연: 가짜 시계로 "장애 → DOWN 확정"이 연결 거부 11초, timeout 13초 이내(ADR-006 D2 계산), 노드 Unreachable 16초 이내 | 테스트 로그 |
| AC4 | 시나리오 테스트: E2(Pod 삭제·짧은 재시작), E3(지연), E4(업무 호출 실패 + 헬스 정상), E5(노드 Agent 무수신 + 다른 지점 Probe 실패) 입력열에서 기대 Incident 수·분류·연결이 나온다 | 테스트 로그 |
| AC5 | 엔진 패키지가 `wire` 외 모듈 내부 패키지를 import하지 않는다(TASK-003 경계 테스트 표에 추가) | 경계 테스트 |
| AC6 | CI 통과 | CI 링크 |

## Test Plan

- AI: 표·속성·시나리오 테스트, CI.
- 사람: E1\~E5 실험(TASK-013 절차)에서 실제 탐지 지연·오탐 확인.

## Expected Evidence

- 규칙 ↔ 테스트 대응표, 속성 테스트 로그, CI 링크, 변경 파일과 Diff

## Evidence

구현 PR: [#60](https://github.com/leeon3345/k3s-ha-observer/pull/60) (머지 `8ce2f46`). head 커밋 `620d89f`의 CI check run `verify`는 `success`였다.

### AC별 판정

| AC | 판정 | 근거 테스트 (`internal/engine`) |
|---|---|---|
| AC1 | 충족 | ADR-005: `TestHeartbeatPhaseTable`, `TestNodeClassificationTable`, `TestRecoveryNeedsTwoReceipts`, `TestGraceHoldsJudgment`, `TestUnverifiableGuard` · ADR-006 D2·D3: `TestAvailabilityTable`, `TestCauseTable`, `TestShortRestartRule` · D4·D4-1: `TestLatencyTable`, `TestLatencyHysteresis`, `TestErrorRateOpensTheWarnStep` · D5: `TestResourceTable`, `TestResourceHysteresis` · D6: `TestPromotionAndDemotion`, `TestOneIncidentPerKeyThroughALongOutage`, `TestRecurrenceIsMarked` |
| AC2 | 충족 | (a) `TestPropertyDownNeedsTwoPoints` (b) `TestPropertyUnreachablePassesThroughSuspected` (c) `TestPropertyRecoveryNeedsTwoReceipts` (d) `TestPropertyOneOpenIncidentPerKey` (e) `TestPropertyDeterministic` |
| AC3 | 충족 | `TestDetectionLatencyService`(연결 거부·timeout), `TestDetectionLatencyNode` |
| AC4 | 충족 | `TestScenarioE2PodDeleteShortRestart`, `TestScenarioE3Latency`, `TestScenarioE4DependencyFailure`, `TestScenarioE5NodeStopped` (추가: `TestScenarioE1CPUOverload`) |
| AC5 | 충족 | `internal/archtest` 경계 표의 `internal/engine` → `internal/wire`만 허용 |
| AC6 | 충족 | PR #60 CI `verify` success |

### 남는 일 (2026-11-22, Human)

- 기준선은 설정 초기값(연결·헬스 10ms, 업무 호출 25ms)만 쓴다. 학습·DB 저장은 3단계다.
- 업무 호출 지연 판정선 75ms가 ADR-002 V2 실측 p95 66ms에 가깝다([adr-006-review-log.md](../../architecture/adr-006-review-log.md) DR-13). E1\~E5 실험(TASK-013)에서 정상 상태 지연 WARN이 뜨면 `BaselineBusiness`부터 조정한다.
- 실제 탐지 지연·오탐은 Test Plan의 사람 검증(E1\~E5)으로 확인한다.
