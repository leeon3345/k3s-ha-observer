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

## Evidence

2026-11-28, 개발 세션. 사람이 하는 확인(배포 뒤 대시보드)과 CI 링크는 아직 없다.

### 변경 커밋 (`task/017-incident-evidence`)

| 커밋 | 내용 |
|---|---|
| 8ccff64 | TASK-017 APPROVED 기록(Task 문서·INDEX만) |
| 9cb8a29 | 엔진: 개시 근거 고정, `RecoveryEvidence`, points 중복 제거, 옛 동작을 검사하던 테스트 3개 수정, 새 테스트 |
| 5f5a091 | persist·Hub·API: `recovery_evidence`를 JSON 컬럼 안에 저장, 읽기(예전 형식 포함), API 필드, 새 테스트 |
| c2ea59a | 대시보드: 개시·복구 근거를 나눠 보임, 예전 형식 표시, "no receipt for …" 한국어 |

### 어떻게 구현했나

- **개시 근거 고정**: `Incident.Evidence`는 `openOrUpdate`가 장애를 열 때만 정해진다. 상태가 바뀌어도(`updated`) 복구돼도 바뀌지 않는다. 전이의 기록은 `SeverityChanges`와 `updated` 이벤트가 싣는 그 단계의 `evidence`가 이미 하고 있어서 새 전이 기록은 만들지 않았다.
- **복구 근거 분리**: `closing()`이 받은 근거는 `Incident.RecoveryEvidence`와 `closed` 이벤트의 `RecoveryEvidence`에 들어간다. `closed` 이벤트의 `Evidence`는 개시 근거 그대로다.
- **points 중복 제거**: `Evidence.fit`이 같은 `(agent, outcome, at)`를 한 번만 남긴다. 중복의 원인은 노드 근거가 노드 위 서비스마다 각 Agent의 결과를 나열하는 것이었고, 같은 배치에서 온 결과라 `at`·`outcome`이 같았다.
- **저장**: `incidents.evidence`는 JSONB다. 개시 근거의 멤버는 그대로 두고, 종료되면 같은 JSON에 `recovery_evidence` 멤버를 더한다. **마이그레이션 없음.** `updated` 이벤트는 컬럼을 건드리지 않고, 스냅샷 없는 `closed` 이벤트는 `jsonb_set`으로 그 멤버만 넣는다.
- **읽기·API**: `evidence`의 이름과 구조는 그대로(값이 개시 근거). `recovery_evidence`는 장애 항목의 새 필드(`omitempty`)다. 예전 형식은 `recovery_evidence`가 없는 채로 읽힌다.
- **대시보드**: 상세에 "판정 근거 (개시)"와 "복구 근거"를 나눠 보이고, `recovery_evidence`가 없으면 복구 줄을 숨긴다. 목록의 판정 근거 열은 `evidence`, 곧 개시 근거다. 예전 형식(종료됐는데 `evidence`가 복구 근거)은 제목에 "예전 기록: 복구 근거만 남아 있음"을 붙인다.

### Acceptance Criteria

| ID | 판정 | 근거 |
|---|---|---|
| AC1 | 충족 | `TestRecoveryDoesNotReplaceTheOpeningEvidence`, `TestPromotionDoesNotReplaceTheOpeningEvidence`, `TestServiceCloseKeepsTheOpeningEvidence`(엔진), `TestEvidenceKeptThroughUpdateAndCloseFromEvents`·`…FromSnapshot`(PostgreSQL) |
| AC2 | 충족 | 같은 엔진 테스트가 `ADR-005 D4 recovery`와 측정값이 `RecoveryEvidence`에 있는 것을 확인. Hub 변환 테스트(`TestToAPIIncidentAndClosedFromState`)와 DB 읽기 테스트가 API까지 확인 |
| AC3 | 충족 | `TestNodeEvidenceListsAnAgentResultOnce`(노드 위 서비스 둘, 점 2개), `TestDedupePoints` |
| AC4 | 충족 | DB: `TestRowBeforeTask017ReadsUnchanged`, JSON: `TestStoredEvidenceJSONBothFormats`, 메모리 기록: Hub 테스트의 "복구 근거 없는 닫힘". 화면: Chromium에서 새 형식·예전 형식·열린 장애를 눌러 확인(콘솔 오류 없음) |
| AC5 | 확인함 | 구현을 되돌렸다. ① `closing()`이 `Evidence`를 덮고 `updated`도 `Evidence`를 바꾸게 되돌리면 개시 보존 테스트 3개가 실패한다. ② `dedupePoints` 호출을 지우면 `TestNodeEvidenceListsAnAgentResultOnce`와 `TestDedupePoints`가 실패한다. 되돌린 뒤 원상 복구해 다시 통과 |
| AC6 | 충족 | `gofmt`·`go vet`(linux/arm64 포함)·`staticcheck` 오류 없음. `go test -race -count=1 ./...` 전부 통과(CI와 같은 trust 인증 PostgreSQL 16 컨테이너로 persist·Hub DB 테스트 포함). 탐지 규칙·임계값·상태 전이 코드는 바뀌지 않았다 |
| AC7 | 충족 | 위 화면 확인 |
| AC8 | PR 뒤 | CI 링크는 머지 뒤 기록 |

### 사람이 확인해 줄 것 (결정이 필요한 점)

1. **옛 동작을 검사하던 엔진 테스트 3개를 새 계약에 맞게 고쳤다.** 근거를 장애가 열릴 때로 고정하면 열린 뒤에 생기는 값이 장애의 근거에 더 이상 반영되지 않는다.
   - `TestNodeEvidenceCarriesNodeReady`: Node Ready 조건은 열린 시점 값(`Ready=True`)을 담고, 약 50초 뒤의 `Unknown` 전환은 근거에 들어가지 않는다.
   - `TestCompleteOutageOpensOneIncident`: DOWN 근거의 오류율은 DOWN을 판정한 시점의 값이다(예전에는 창이 차서 80%가 된 값).
   - `TestDependencyAbsorbedWhenItOpensFirst`: 흡수로 닫힌 근거(`absorbing incident …`)는 `RecoveryEvidence`에 있다.
   - 이것이 의도한 결과인지 확인해 달라. 열린 뒤에 바뀌는 값을 근거에 보태고 싶으면(예: 변화가 생길 때마다 단계 기록) 별도 결정이다.
2. **저장 한도(ADR-007 K3 2KiB)를 개시 근거와 복구 근거 각각에 적용했다.** 그래서 `evidence` 컬럼 전체는 최대 약 4KiB다. 합쳐서 2KiB로 하면 개시 근거를 더 잘라야 해서 각각으로 했다. 합계 한도를 원하면 알려 달라.
3. **`incidents.observed_at`은 이제 개시 근거 시각에 머문다.** `updated`·`closed` 이벤트가 이 값을 바꾸지 않는다(근거가 바뀌지 않으므로).
4. **이미 저장된 기록은 다시 쓰지 않았다.** 11/26의 종료 장애 3건 같은 예전 형식 기록은 복구 근거를 `evidence`에 담은 채 읽히고, 화면이 "예전 기록"이라고 표시한다. 같은 Agent 결과가 반복된 `points`도 그 기록에서는 저장된 채이고 화면이 걸러서 보인다.

### 남는 일

- 이미지 재빌드·digest PR·적용. `last_activity_at`(PR #99)과 이번 변경이 한 이미지에 들어간다. 적용 뒤 종료된 장애의 상세에서 "판정 근거 (개시)"와 "복구 근거"를 확인한다.
- 작업 시간은 따로 재지 않았다. 범위는 지시문 안에 머물렀고(마이그레이션 불필요), 중간에 멈추고 보고해야 할 일은 없었다.
