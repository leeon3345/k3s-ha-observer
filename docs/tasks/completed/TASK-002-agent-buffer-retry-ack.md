# TASK-002: Agent 전송 — Ring Buffer, 재전송, Ack, Hub 인증 헤더

- Status: DONE (2026-11-21, Human)
- Related ADR: [ADR-001](../../decisions/ADR-001-observer-architecture.md) D1·D3·변경 이력 (Accepted), [ADR-006](../../decisions/ADR-006-detection-engine.md) D1 (Accepted), [ADR-008](../../decisions/ADR-008-permissions-isolation.md) D4·D5 (Accepted)
- Date: 2026-11-20
- Branch: `task/002-agent-buffer-retry-ack`
- 선행: TASK-004 머지. 인증 헤더(Scope 4)의 근거 ADR-008은 2026-11-20 승인됨
- 패키지: `internal/agent`만. `cmd/agent/main.go`는 컴파일 유지를 위한 최소 수정만(기능 연결은 TASK-012)
- 병렬: TASK-005·006·007·008·009·010·011과 동시에 진행 가능

> `APPROVED` 전에는 구현하지 않는다(Playbook §4).

## Objective

TASK-001의 "실패하면 버리는" Heartbeat 전송을 ADR-001 D3의 전송 규칙으로 바꾼다. 배치 내용(메트릭·Probe)은 함수로 받아 담기만 한다.

## Scope / Out of Scope

### Scope

1. **타이머의 주인은 이 Task다** (2026-11-20 확정). 배치·Probe용 **고정 주기(fixed-rate) 5초 타이머는 Agent 전체에 이것 하나**다. 메트릭 수집 주기(TASK-005)와 업무 호출 간격(TASK-006)은 각 패키지 안에서 따로 돌고 최신값만 내준다. 이 둘은 배치 시점을 정하지 않는다. 시작 시 노드 이름 해시로 0\~5초 오프셋을 준다(ADR-002 D4). tick마다:
   1. `Round`로 Probe 한 바퀴(연결·헬스, 동시 실행, 최대 약 2초)를 실행하고,
   2. 끝나는 즉시 `Metrics`·`Business`의 최신값과 합쳐,
   3. `seq`를 올려 큐에 넣는다.
   - Probe(TASK-006)는 따로 타이머를 돌리지 않는다. 타이머가 둘이면 Probe 결과가 다음 배치까지 최대 5초 더 기다려 ADR-006 D1의 탐지 지연 계산(최악 약 13초)이 깨진다.
   - 함수 계약(`Options` 필드, 인터페이스 타입은 만들지 않음): `Round func(ctx context.Context, targets []wire.Target) []wire.ProbeResult`, `Metrics func() ([]wire.MetricSample, *wire.MetricsError)`, `Business func() []wire.ProbeResult`. 함수가 없으면 해당 부분을 비우고, 셋 다 없으면 Heartbeat만 보낸다. 대상 목록이 없으면 `Round`를 부르지 않고 `probe_status: no_targets`를 채운다.
2. **Ring Buffer**: 용량은 설정값(기본 12, ADR-001 승인 항목 3). 가득 차면 가장 오래된 항목을 덮어쓰고 덮어쓴 개수를 센다. 큐에 넣기 전에 직렬화 크기를 검사하고(ADR-001 D3 "배치 분할 재전송은 하지 않는다"), `OBSERVER_MAX_BODY_BYTES`를 넘으면 메트릭부터 덜어 내고 덜어 낸 개수를 `dropped_metrics`(TASK-004)에 적는다.
3. **sender 1개, FIFO, Ack**
   - 200(결과 4종 모두)이면 Ack하고 버퍼에서 뺀다.
   - 재시도: 연결 실패·timeout·`5xx`·`503`. 제한된 backoff(제안: 1초 → 2 → 4, 최대 5초, 지터).
   - `401`·`403`: 버리지 않는다. 토큰 파일을 다시 읽고 재시도한다(ADR-001 변경 이력, ADR-008 D5).
   - 그 밖의 `4xx`(`400`·`413`·`415`): 버리고 거부 카운터와 `seq`를 기록한다. FIFO가 막히지 않게 한다.
   - 배치마다 `attempt`(시도 횟수)와 `queue_wait_ms`(버퍼에 들어간 뒤 이번 전송까지, 단조 시계)를 전송 직전에 채운다(ADR-006 D1). 직렬화는 전송마다 다시 한다.
4. **Hub 인증 헤더** (ADR-008 D4·D5): 설정한 경로의 projected 토큰 파일(audience `observer-hub`)을 요청마다 읽어 `Authorization: Bearer`로 보낸다. 경로 설정이 비어 있으면 헤더를 보내지 않는다(인증 없는 개발 환경). 토큰 값은 로그·`/diag`에 남기지 않는다.
5. **대상 목록 받기**: 200 응답의 `targets_version`·`targets`를 보관하고 다음 배치의 `targets_version`에 싣는다. 보관한 목록은 `Round`에 넘기고, 업무 호출 실행기(TASK-006)용으로 `Targets() (version string, list []wire.Target)`를 내보낸다(동시성 안전). Hub와 연결되지 않아도 마지막 목록을 계속 쓴다(ADR-002 D5).
6. **`/diag`**: 버퍼 길이·용량, 덮어쓴 수, 거부 수, 재시도 중 여부, 마지막 `attempt`·`queue_wait_ms`, 대상 목록 버전을 더한다. 기존 `hub.state` 의미는 유지한다.

### Out of Scope

| 항목 | 담당 |
|---|---|
| 메트릭·Probe 결과 만들기 | TASK-005·006 |
| `main.go`에서 함수 연결 | TASK-012 |
| DNS 대체 경로 코드 | 없음. Hub 주소는 `clusterIP` 고정이라 설정값 `OBSERVER_HUB_URL=http://10.43.0.50:8080`으로 끝난다(ADR-005 D1, TASK-011) |

TASK-012로 넘기는 조건(2026-11-21 사람 확인)

- `internal/agent`는 `internal/config`를 import할 수 없으므로(ADR-001 D1·D2, 경계 테스트) 버퍼 용량·크기 상한·토큰 경로는 `agent.Options` 필드로만 두었다. 환경변수 배선은 TASK-012가 한다.
- **Agent의 `MaxBodyBytes`는 Hub와 같은 `OBSERVER_MAX_BODY_BYTES`에서 읽는다.** 둘이 어긋나면 Agent는 한도 안으로 줄여 보냈다고 보는데 Hub가 `413`으로 버려, 줄인 보람 없이 배치가 사라진다.

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | **속성 기반 테스트**(`testing/quick` 또는 `testing.F`): 임의의 push·ack·실패·용량 초과 순서에서 (a) 보관 중인 `seq`는 단조 증가·중복 없음 (b) 보관 개수는 용량 이하, 덮어쓴 수가 카운터와 일치 (c) Ack한 `seq` 이하는 다시 보내지 않음 | 테스트 로그 |
| AC2 | `httptest` Hub가 일정 시간 503을 돌려준 뒤 회복하면, 버퍼 안의 배치가 `seq` 순서로 전부 도착하고 `attempt`·`queue_wait_ms`가 늘어난 값으로 실린다 | 테스트 로그 |
| AC3 | `401` 뒤 토큰 파일을 바꾸면 같은 배치가 새 토큰으로 재전송되고 버려지지 않는다. `400`은 버려지고 다음 배치가 정상 전송된다 | 테스트 로그 |
| AC4 | 크기 상한을 넘는 배치는 큐에 들어가기 전에 줄어들고, 줄인 개수가 `dropped_metrics`에 적힌다 | 테스트 로그 |
| AC6 | 테스트 시계로 tick 간격이 5초 고정이고, `Round`가 2초 걸려도 다음 tick이 밀리지 않으며, 배치는 `Round`가 끝난 직후 큐에 들어간다 | 테스트 로그 |
| AC5 | `go test -race` 통과, 토큰 값이 로그·`/diag`에 없다 | CI 링크, 테스트 |

## Test Plan

- AI: 단위·속성 테스트, CI.
- 사람: TASK-012 통합 뒤 Hub Pod 삭제 실험에서 확인(ADR-001 Verification "Hub 재시작").

## Expected Evidence

- 테스트·CI 링크, `/diag` 예시, 변경 파일과 Diff

## Evidence

구현 PR: [#49](https://github.com/leeon3345/k3s-ha-observer/pull/49) (머지 `02697b0`). head 커밋 `8a20701`의 CI check run `verify`는 `success`였다.

| 커밋 | 내용 |
|---|---|
| `7635681` | Ring Buffer·재전송·Ack·Hub 인증 헤더 구현 |
| `0cf339c` | 사람 검토 반영: 목록 없는 응답에서 버전도 바꾸지 않음, `Round`에 한 바퀴 상한(`DefaultRoundTimeout` 3초) |
| `57ddf7a` | `wire.Target` 오타 정정(TASK-002·006·007), TASK-006 AC7, TASK-012 크기 상한 조건 |

변경 파일: `internal/agent/agent.go`·`agent_test.go`(수정), `buffer.go`·`send_test.go`·`targets.go`·`token.go`(새 파일).

### AC별 판정

| AC | 판정 | 근거 테스트 (`internal/agent`) |
|---|---|---|
| AC1 | 충족 | `TestBufferInvariantsUnderArbitraryOperations`(`testing/quick`, 2,000회), `TestFullBufferOverwritesTheOldest`, `TestRemoveIgnoresAnOverwrittenInFlightEntry`, `TestBufferCapsAndCountsOverwritesDuringAnOutage` |
| AC2 | 충족 | `TestBufferedBatchesSurviveServiceUnavailable` |
| AC3 | 충족 | `TestAuthFailureKeepsTheBatchAndRereadsTheToken`, `TestKnownInputErrorIsDiscardedAndFIFOKeepsMoving` |
| AC4 | 충족 | `TestOversizedBatchDropsMetricsBeforeQueueing`, `TestProbesAreDroppedOnlyAfterEveryMetric` |
| AC5 | 충족 | CI `verify`(`go test -race`), `TestTokenIsSentPerRequestAndNeverLeaks`, `TestURLQueryTokenNeverLeaks` |
| AC6 | 충족 | `TestFixedRateClockKeepsItsPhase`, `TestStuckProbeLapDoesNotStopTheHeartbeat` |

### 사람이 결정한 것과 넘긴 것 (2026-11-21, Human)

- `Round`·`Targets()`는 TASK-004가 확정한 `[]wire.Target`을 쓴다(문서의 `wire.ProbeTarget`은 오타).
- `dropped_probes`는 wire 필드로 만들지 않고 `/diag` 카운터로만 둔다. 메트릭을 다 덜어도 상한을 넘는 경우에만 생긴다.
- 한 바퀴 상한은 ctx 신호다. `Round`가 ctx를 지키는지는 TASK-006 AC7로 확인한다. goroutine으로 감싸 버리는 방식은 쓰지 않는다.
- 버퍼 용량·크기 상한·토큰 경로의 환경변수 배선은 TASK-012가 한다. Agent의 `MaxBodyBytes`는 Hub와 같은 `OBSERVER_MAX_BODY_BYTES`에서 읽는다.
- Hub Pod 삭제 실험(Test Plan의 사람 검증)은 AC가 아니므로 TASK-012 통합 뒤 실험에서 확인한다.
- **(2026-11-22 추가) Hub Pod 삭제 실험**: TASK-012 배선 뒤 사람이 `scripts/task-012-check.sh hub-restart`로 확인했다. Hub Pod 삭제 뒤 새 Hub가 03:33:24.6Z에 시작하고 첫 TokenReview 성공이 5.3초 뒤였으며 그동안 `503`은 0건이었다. Agent는 한 건씩 재전송(`late=3 resent=3`)했고 관측 시점에 3개 모두 connected, `buffer_len` 0, Heartbeat 3개 수신. 복귀 구간을 직접 재지 못했고 seq 공백은 확인하지 못했다(ADR-001 Verification "Hub 재시작").
