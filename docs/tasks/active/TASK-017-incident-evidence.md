# TASK-017: 장애 판정 근거 보존 (개시 근거 고정, 복구 근거 분리, points 중복 제거)

- Status: APPROVED (2026-11-28, Human)
- Related ADR: [ADR-006](../../decisions/ADR-006-detection-engine.md) D6 (Accepted), [ADR-005](../../decisions/ADR-005-heartbeat-node-failure.md) D2·D4 (Accepted), [ADR-007](../../decisions/ADR-007-storage-durability.md) K3 (Accepted)
- Date: 2026-11-28
- Branch: `task/017-incident-evidence`
- 승인 근거: 사람이 Development 세션에 준 작업 지시문("장애 판정 근거 보존 … 승인: Human, 2026-11-28"). Task 번호는 Development가 붙였다. 번호나 범위가 다르면 알려 주면 고친다.
- 패키지: `internal/engine`(근거 저장 방식만), `internal/persist`(JSON 컬럼 안의 필드 추가, 마이그레이션 없음), `internal/hub`(API 변환), `internal/api`(필드와 화면)
- 제한: 작업 시간 2시간. 넘기거나 범위가 커지면 멈추고 보고하며, 그 경우 이 변경 없이 재빌드한다. **탐지 규칙·임계값·상태 전이 로직은 바꾸지 않는다.**

## Objective

종료된 장애에서 "처음에 왜 판정했는지"가 사라지는 문제를 없앤다. 2026-11-26 21:30 KST `/api/v1/incidents` 캡처에서 종료된 노드 장애 3건의 `evidence`가 복구 근거(`ADR-005 D4 recovery`, `2 consecutive receipts under 10s apart`)로 덮여 있었고, 같은 장애의 `evidence.points`에 같은 Agent 결과가 수십 번 반복돼 있었다. 과제 채점 항목 "복구 및 근거 기록"과 실험 결과표의 "판정 근거" 열에 직접 걸린다.

## Scope / Out of Scope

### Scope

1. **개시 근거 보존**: 장애가 열릴 때의 `evidence`는 이후 바꾸지 않는다(상태가 바뀌어도, 복구돼도).
2. **복구 근거 분리**: 복구 판정 근거는 `recovery_evidence`(`evidence`와 같은 구조)에 따로 남긴다.
3. **상태 전이**: 의심 → 도달 불가 같은 전이는 이미 있는 전이 기록(`severity_changes`, `incident_transitions`, 이벤트의 evidence)을 쓴다. 없는 것을 이번에 새로 만들지 않는다.
4. **points 중복 제거**: 같은 `(agent, outcome, at)` 항목은 한 번만 저장한다.
5. **저장소**: `incidents.evidence`는 JSONB 컬럼이다. `recovery_evidence`는 그 JSON 안의 필드로 더한다. 스키마 마이그레이션은 하지 않는다.
6. **API 호환**: 기존 `evidence`의 이름과 구조는 그대로이고 그 안의 값이 개시 근거가 된다. `recovery_evidence`는 장애 항목의 새 필드(`omitempty`)다. 예전 형식(복구 근거로 덮인 `evidence`, `recovery_evidence` 없음)으로 저장된 기록도 그대로 읽힌다.
7. **대시보드**: 장애 상세에 "판정 근거(개시)"와 "복구 근거"를 나눠 보인다. 목록의 판정 근거 열은 개시 근거를 보인다. `recovery_evidence`가 없으면 그 줄을 숨긴다.

### Out of Scope

| 항목 | 이유 |
|---|---|
| 탐지 규칙·임계값·상태 전이 로직 | 지시문 제한. 근거 저장 방식만 바꾼다 |
| 새 상태 전이 기록 | 이미 있는 것을 쓴다(Scope 3) |
| DB 스키마 마이그레이션 | 필요해지면 하지 않고 먼저 보고한다 |
| 이미 저장된 기록의 재작성 | 예전 형식은 그대로 읽는다 |

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | 복구가 일어나도 `evidence`(개시)가 바뀌지 않는다 | 엔진 테스트 |
| AC2 | 복구 시 `recovery_evidence`가 기록된다 | 엔진·Hub 테스트 |
| AC3 | 같은 Agent 결과가 반복 수신돼도 `points`에 중복이 없다 | 엔진 테스트 |
| AC4 | 예전 형식 기록도 API와 화면에서 오류 없이 나온다(DB 읽기·메모리 기록 모두) | 테스트, 화면 |
| AC5 | 구현을 되돌리면 AC1·AC3 테스트가 실패한다 | 확인 기록 |
| AC6 | 기존 테스트 통과, 탐지 규칙·상태 전이 코드 변경 없음 | CI, diff |
| AC7 | 대시보드 상세가 개시·복구 근거를 나눠 보이고 `recovery_evidence`가 없으면 줄을 숨긴다 | 화면 |
| AC8 | CI(`verify`)가 head 커밋에서 success | CI 링크 |

## Test Plan

- AI: 엔진 단위 테스트(개시 보존·복구 근거·중복 제거), Hub 변환 테스트, `persist` 읽기 테스트(예전·새 형식), Postgres 컨테이너로 `persist` 쓰기·읽기 통합 테스트, 화면은 Chromium으로 두 형식 확인.
- 사람: 이미지 재빌드·배포 뒤 대시보드에서 종료된 장애 상세 확인.

## Expected Evidence

테스트 로그, 되돌렸을 때 실패하는 테스트, 화면 스크린샷, CI 링크
