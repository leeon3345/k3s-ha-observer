# TASK-006: Agent Probe — 연결·헬스·업무 호출 (한 바퀴 함수, 타이머 없음)

- Status: APPROVED (2026-11-21, Human)
- Related ADR: [ADR-002](../../decisions/ADR-002-probe-strategy.md) D1~D5 (Accepted), [ADR-006](../../decisions/ADR-006-detection-engine.md) D1 판정 전제 (Accepted)
- Date: 2026-11-20
- Branch: `task/006-agent-probe`
- 선행: TASK-004 머지
- 패키지: 새 `internal/probe`. 다른 패키지는 건드리지 않는다
- 병렬: 묶음 2의 다른 Task와 동시에 진행 가능

> `APPROVED` 전에는 구현하지 않는다(Playbook §4).

## Objective

Hub가 준 대상 목록으로 ADR-002의 Probe를 한 바퀴 보내고 `[]wire.ProbeResult`를 내놓는 함수(`Round`)와 업무 호출 goroutine을 만든다. 5초 주기는 TASK-002의 타이머가 정한다.

## Scope / Out of Scope

### Scope

1. **실행 방식** (ADR-006 D1 판정 전제, 2026-11-20 확정)
   - **타이머는 TASK-002가 갖는다.** 이 패키지는 따로 타이머를 돌리지 않고, 한 바퀴를 실행하는 함수를 제공한다: `Round(ctx context.Context, targets []wire.Target) []wire.ProbeResult`. 대상은 **동시에** 보내므로 연결·헬스 제한 시간(2초) 안에 끝난다. 시작 오프셋도 TASK-002가 준다.
   - **`ctx`가 끝나면 `Round`는 곧바로 반환한다.** TASK-002가 한 바퀴에 상한(`DefaultRoundTimeout`, 3초)을 걸어 `ctx`로 넘긴다. `ctx`를 무시하고 매달려 있으면 배치 루프가 멈춰 Heartbeat가 끊기고, Hub가 그 노드를 Unreachable로 판정한다(ADR-005 D1). 즉 Probe 버그가 노드 장애 오탐이 된다. 그때까지 모은 결과를 그대로 돌려주면 된다.
   - **업무 호출은 따로 돈다.** 자체 goroutine에서 5초 간격, 제한 시간 4초, 직전 호출이 안 끝났으면 건너뛴다. 대상은 `func() (string, []wire.Target)`(TASK-002의 `Targets`)로 받는다. 결과는 보관했다가 `TakeBusiness() []wire.ProbeResult`로 내준다(가져가면 비움). `Round`를 막지 않는다.
2. **Probe 종류** (ADR-002 D1)
   - 연결: TCP 연결 시간(RTT), 실패 종류(`refused`·`timeout`·`reset`). 매번 새 연결을 쓴다.
   - 헬스: **같은 연결에서** gRPC Health Check 또는 HTTP(readinessProbe와 같은 경로·헤더). 연결 시간과 응답 완료 시간을 따로 잰다. 연결·헬스 제한 시간 2초.
   - gRPC Health는 표준 라이브러리(`net/http`의 cleartext HTTP/2)로 직접 구현한다. 요청 메시지는 protobuf를 손으로 인코딩한다(`HealthCheckRequest`는 빈 메시지 또는 필드 1개). 응답 `status`와 trailer `grpc-status`를 읽는다.
   - 업무 호출: frontend `GET /`(고정 세션 쿠키). 응답 시간과 HTTP 상태.
   - `redis-cart` 같은 TCP 대상은 연결만.
3. **결과 형식**: 한 연결에서 재도 `connect`와 `health`를 두 항목으로 나눈다(TASK-004). 대상 목록이 없을 때의 `probe_status: no_targets`는 TASK-002가 채운다.
4. 시간은 단조 시계로 잰다(ADR-002 D4). 결과의 `observed_at`은 Probe 시작 시각.

### Out of Scope

| 항목 | 담당 |
|---|---|
| 결과를 배치에 싣기 | TASK-002, TASK-012 |
| 결과 해석(DOWN·지연·원인 분류) | TASK-009 |
| Pod별 Probe(replica 2개 이상일 때 보조) | 지금은 대상 없음(ADR-002 D2). 목록 형식만 TASK-004에 있음 |

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | 대상 11개 중 일부가 2초 timeout이어도 `Round`가 약 2초 안에 끝난다(동시 실행). 연결 실패면 `connect` 1항목, 연결 성공 + 헬스 실패면 2항목이다 | 테스트 로그 |
| AC2 | 업무 호출이 4초 걸려도 `Round`가 막히지 않는다. 업무 호출이 겹치면 건너뛰고, `TakeBusiness`는 가져간 뒤 비어 있다 | 테스트 로그 |
| AC3 | `httptest`(cleartext HTTP/2)로 만든 gRPC Health 서버에서 `SERVING`·`NOT_SERVING`·응답 지연을 구분한다. 연결 거부·리셋·timeout이 각 `outcome`으로 분류된다 | 테스트 로그 |
| AC4 | (사람, TASK-012 전에도 가능) 클러스터에서 Online Boutique gRPC 서비스 1개에 대해 `SERVING`을 받는다 — ADR-002 V1 | 실행 출력 |
| AC5 | (사람) 대상 프로세스 `SIGSTOP` 시 연결 성공 + 헬스 timeout으로 기록된다 — ADR-002 V4 | 실행 출력 |
| AC7 | `ctx`를 취소하면 `Round`가 곧바로 반환하고, 그때까지 모은 결과를 돌려준다(TASK-002가 거는 한 바퀴 상한의 전제) | 테스트 로그 |
| AC6 | `go test -race`·CI 통과 | CI 링크 |

## Test Plan

- AI: 가짜 시계·`httptest` 서버 테스트, CI.
- 사람: AC4·AC5. AC4는 AI가 만든 임시 Pod 스크립트로 실행한다(대상 Namespace 무수정, 실행 후 삭제).

## Expected Evidence

- 테스트·CI 링크, AC4·AC5 출력, 변경 파일과 Diff

## 승인 전 확인할 질문

| ID | 질문 | 제안 | 결정 (2026-11-21, Human) |
|---|---|---|---|
| Q1 | 표준 라이브러리로 gRPC Health가 안 되면(AC3·AC4 실패) gRPC 라이브러리(`google.golang.org/grpc`)를 들이는가 | 그때 사람에게 묻는다(ADR-002 D1). 먼저 표준 라이브러리로 시도 | 제안대로. 표준 라이브러리로 먼저 하고, 안 되면 그때 사람에게 묻는다 |
