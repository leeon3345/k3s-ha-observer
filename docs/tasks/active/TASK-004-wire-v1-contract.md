# TASK-004: wire v1 계약 — 메트릭·Probe 페이로드, 응답 통일, 시각 검증 완화

- Status: DRAFT
- Related ADR: [ADR-001](../../decisions/ADR-001-observer-architecture.md) D3 (Accepted), [ADR-002](../../decisions/ADR-002-probe-strategy.md) D1·D2·D5 (Accepted), [ADR-003](../../decisions/ADR-003-metrics-collection-path.md) D1·D3·D5 (Accepted), [ADR-007](../../decisions/ADR-007-storage-durability.md) D3-1 (Accepted), [ADR-005](../../decisions/ADR-005-heartbeat-node-failure.md) D5 (Proposed), [ADR-006](../../decisions/ADR-006-detection-engine.md) D1 (Proposed)
- Date: 2026-11-20
- Branch: `task/004-wire-v1-contract`
- 선행: TASK-003 머지(경계 위반 수정으로 `Path`·`Result`가 `wire`로 옮겨진 뒤)
- 후행: 묶음 2 전체(TASK-002·005~010)가 이 계약을 쓴다

> `APPROVED` 전에는 구현하지 않는다(Playbook §4).
> ADR-005·006은 Proposed다. 이 Task가 쓰는 부분(ADR-005 D5 입력 상한, ADR-006 D1 `queue_wait_ms`)이 승인 전에 바뀌면 이 Task도 고친다.

## Background

- 지금 `wire.Batch`는 Heartbeat 필드만 있다(TASK-001). 메트릭(ADR-003)·Probe 결과(ADR-002)·늦은 배치 표시(ADR-006 D1)·대상 목록 전달(ADR-002 D5)이 들어갈 자리가 없다.
- 묶음 2에서 Agent 쪽(002·005·006)과 Hub 쪽(007~010)을 **동시에** 만들려면 둘이 주고받는 형식을 먼저 고정해야 한다. 이 Task는 그 형식만 만든다.
- 200 응답의 결과값이 TASK-001(`applied`/`stale_seq`/`stale_boot`)과 ADR-007 D3-1(`AcceptedVolatile`/`Duplicate`)에서 다르다(검토 [27]).
- 입력 검증이 `agent_time`을 Hub 시각 + 30초까지만 받고, `boot_started_at > agent_time`이면 400으로 거부한다. 거부된 배치는 Heartbeat가 아니어서 시계 문제만으로 살아 있는 노드가 Unreachable이 된다(ADR-005 D5, 검토 [24]).

## Objective

1. `wire`에 메트릭·Probe 결과·늦은 배치 표시·대상 목록 버전을 담는 필드를 **추가**한다(같은 스키마 버전 안의 필드 추가, ADR-001 D3).
2. Hub의 200 응답 형식을 하나로 정하고 대상 목록 전달 자리를 둔다.
3. 시각 검증을 ADR-005 D5에 맞게 완화한다.

## Scope / Out of Scope

### Scope (패키지: `internal/wire`, 응답 형식에 맞춘 `internal/collector`·`internal/agent`의 최소 수정, `internal/config` 기본값)

1. **배치 필드 추가** (모두 선택 필드, 없으면 0/빈 값)

   | 필드 | 타입(제안) | 근거 |
   |---|---|---|
   | `attempt` | 정수, 1부터 | ADR-006 D1 (기록만) |
   | `queue_wait_ms` | 정수 ≥ 0, Agent 단조 시계 | ADR-006 D1 (늦은 배치 판별) |
   | `targets_version` | 문자열 | Agent가 가진 대상 목록 버전(ADR-002 D5). 받은 적 없으면 빈 값 |
   | `metrics` | 샘플 배열 | ADR-003 D1 |
   | `metrics_error` | `{kind, detail}` | ADR-003 D5. `kind`: `kubelet_unauthorized`·`kubelet_forbidden`·`kubelet_timeout`·`kubelet_tls`·`kubelet_other`·`proc` |
   | `probes` | 결과 배열 | ADR-002 D1 |
   | `probe_status` | 문자열 | `ok` / `no_targets`(대상 목록을 받은 적 없음, ADR-002 D5) |
   | `dropped_metrics` | 정수 ≥ 0 | 크기 상한 때문에 Agent가 덜어 낸 메트릭 개수(TASK-002) |

   - 메트릭 샘플: `target`(`kind`: `node`·`pod`·`container`, `namespace`, `pod`, `pod_uid`, `container`, `interface`), `name`, `value`(float64), `observed_at`(원본 측정 시각, ADR-003 D3).
   - 메트릭 이름은 상수로 고정한다. 최소 목록: 노드 `cpu_usage_ratio`·`mem_total_bytes`·`mem_available_bytes`·`swap_used_bytes`·`fs_used_bytes`·`fs_capacity_bytes`·`net_rx_bytes_total`·`net_tx_bytes_total`·`cpu_psi_some_avg10`, 컨테이너 `cpu_usage_cores`·`mem_working_set_bytes`, Pod `net_rx_bytes_total`·`net_tx_bytes_total`·`net_rx_errors_total`·`net_tx_errors_total`·`cpu_psi_some_avg10`. CPU는 Agent가 누적값 차분으로 계산한 값을 보낸다(ADR-003 D3).
   - Probe 결과: `target_id`(대상 목록의 ID), `kind`(`connect`·`health`·`business`), `observed_at`, `connect_ms`(`connect`만), `response_ms`(`health`·`business`), `outcome`(`ok`·`refused`·`timeout`·`reset`·`not_serving`·`http_status`·`error`), `http_status`.
   - **한 연결에서 재도 결과는 `connect`와 `health` 두 항목으로 나눈다**(2026-11-20 확정). 연결이 실패하면 `connect` 하나만, 연결이 성공한 뒤 헬스가 실패하면 `connect: ok` + `health: timeout` 식이다. 하나로 합치면 "연결 timeout(경로 차단)"과 "연결 성공 + 헬스 timeout(응답 불능)"을 구분할 수 없다(ADR-006 D3, ADR-002 V4). TASK-006(생성)·008(저장 키 `(agent_id, target_id, kind)`)·009(판정)가 이 형식을 쓴다.
2. **검증 규칙**: 필드별 범위·열거값·개수 상한(제안: `metrics` ≤ 1,000, `probes` ≤ 200)과 이름 규칙. 위반은 기존처럼 `ValidationError`(400). 기존 Heartbeat만 있는 배치는 그대로 통과한다.
3. **200 응답 통일** (`wire`에 타입)

   ```json
   {"result": "applied", "excluded": {"count": 0, "reason": ""},
    "targets_version": "…", "targets": null}
   ```

   - `result`: `applied`(새로 반영) / `duplicate`(같은 키가 이미 있음) / `stale_seq` / `stale_boot`(받았지만 현재 상태에 반영 안 함). ADR-007의 `AcceptedVolatile`=`applied`, `Duplicate`=`duplicate`로 대응한다. 모두 200이며 Agent는 Ack한다(ADR-001 D3).
   - **경계**: 이 Task는 `duplicate` 상수와 응답 타입만 정의한다. 중복 키 집합 판정은 TASK-008이 한다. 그전까지 `collector`는 지금처럼 `seq ≤ lastSeq`를 `stale_seq`로 돌려준다(기존 `collector_test.go` 유지).
   - `targets`는 요청의 `targets_version`과 Hub 버전이 다를 때만 싣는다(ADR-002 D5). 대상 항목 타입(ID, Namespace, Service, 묶인 Service 이름, ClusterIP, Port, 방식 `grpc`·`http`·`tcp`, HTTP 경로·헤더, 업무 호출 여부, Pod 목록 `{uid, ip}`)도 `wire`에 둔다(ADR-002 D2, 검토 [3]).
   - 오류 응답(`4xx`·`503`)의 `{"error": "<code>"}` 형식은 유지한다.
4. **시각 검증 완화** (ADR-005 D5)
   - `OBSERVER_MAX_CLOCK_SKEW` 기본값 30초 → 1시간. 쓰레기 값 방어용 상한으로만 쓴다.
   - `boot_started_at > agent_time`은 거부하지 않는다. Hub 카운터 `clock_backward_total`을 올리고 `/diag`에 보인다.
5. **퍼징 seed 갱신**: TASK-003의 `FuzzBatchDecodeValidate` seed에 새 필드가 들어간 예시를 넣는다.

### Out of Scope

| 항목 | 담당 |
|---|---|
| 메트릭 수집·Probe 실행 | TASK-005·006 |
| 버퍼·재전송·`attempt`·`queue_wait_ms` 채우기, 인증 헤더 | TASK-002 |
| Hub가 샘플을 저장·조회 | TASK-008 |
| 대상 목록 만들기 | TASK-007 |
| conntrack 흐름 경로(예: `/v1/flows`) 타입 | TASK-014 (필드 추가로 붙임) |

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | `internal/wire/testdata/`에 배치·응답 JSON 예시(정상 3개 이상, Heartbeat만 있는 옛 형식 1개)가 있고 디코드 → 검증 → 다시 인코드 왕복 테스트가 통과한다 | 테스트 로그 |
| AC2 | 새 필드 검증 표 테스트가 범위·열거값·상한 위반을 각각 400 사유로 거부한다 | 테스트 로그 |
| AC3 | `agent_time`이 +2분인 배치와 `boot_started_at > agent_time`인 배치가 200을 받고, 후자는 `clock_backward_total`이 오른다 | 테스트 로그 |
| AC4 | Hub 200 응답이 통일 형식이고, Agent가 네 `result` 값을 모두 Ack한다. `/diag`의 Agent 상태 의미(TASK-001 `connected`·`not_applied`)는 유지된다 | 테스트 로그 |
| AC5 | TASK-003 CI 6단계와 경계 테스트가 통과한다 | CI 링크 |
| AC6 | 퍼징 seed가 새 필드를 포함하고, `fuzz.yml`로 60초 실행해 crash가 없다 | 실행 링크 |

## Test Plan

- AI: 표 기반 테스트, 왕복 테스트, CI 확인, `fuzz.yml` 실행(TASK-003).
- 사람: 없음(클러스터 영향 없음).

## Expected Evidence

- JSON 예시 파일과 필드 표(이 문서 갱신)
- CI 링크, 퍼징 실행 링크
- 변경 파일 목록과 Diff

## 승인 전 확인할 질문

| ID | 질문 | 제안 |
|---|---|---|
| Q1 | `schema_version`을 1로 두는가 | 1 유지. 모두 선택 필드 추가라 ADR-001 D3의 "같은 버전 안에서는 필드 추가만 허용"에 해당한다. Agent·Hub는 같은 이미지라 응답 형식 변경도 함께 배포된다 |
| Q2 | 메트릭 샘플을 이름·값 배열(제안)로 할지, 노드·Pod별 구조체로 할지 | 이름·값 배열. 지표가 늘어도 스키마가 바뀌지 않고 Hub 저장(시계열 키)과 맞다 |
