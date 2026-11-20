# TASK-006: Agent Probe — 연결·헬스·업무 호출, 고정 주기

- Status: DRAFT
- Related ADR: [ADR-002](../../decisions/ADR-002-probe-strategy.md) D1~D5 (Accepted), [ADR-006](../../decisions/ADR-006-detection-engine.md) D1 판정 전제 (Proposed)
- Date: 2026-11-20
- Branch: `task/006-agent-probe`
- 선행: TASK-004 머지
- 패키지: 새 `internal/probe`. 다른 패키지는 건드리지 않는다
- 병렬: 묶음 2의 다른 Task와 동시에 진행 가능

> `APPROVED` 전에는 구현하지 않는다(Playbook §4).

## Objective

Hub가 준 대상 목록으로 ADR-002의 Probe를 고정 주기로 보내고 `[]wire.ProbeResult`를 내놓는 실행기를 만든다.

## Scope / Out of Scope

### Scope

1. **실행 주기** (ADR-006 D1 판정 전제)
   - **고정 주기(fixed-rate) 5초**: 시작 시각 기준으로 다음 실행 시각을 정한다. 직전 Probe가 끝난 뒤 5초를 쉬는 방식이 아니다.
   - 대상 Probe는 **동시에** 보낸다.
   - Agent마다 시작 시점을 다르게 한다(노드 이름 해시로 0~5초 지연, ADR-002 D4).
   - 한 바퀴의 연결·헬스 결과는 끝나는 즉시 내보낸다(배치에 바로 실리도록). **업무 호출은 따로 돈다.** 제한 시간 4초이고, 직전 호출이 끝나지 않았으면 건너뛴다. 끝나면 다음 배치에 실린다.
2. **Probe 종류** (ADR-002 D1)
   - 연결: TCP 연결 시간(RTT), 실패 종류(`refused`·`timeout`·`reset`). 매번 새 연결을 쓴다.
   - 헬스: **같은 연결에서** gRPC Health Check 또는 HTTP(readinessProbe와 같은 경로·헤더). 연결 시간과 응답 완료 시간을 따로 잰다. 연결·헬스 제한 시간 2초.
   - gRPC Health는 표준 라이브러리(`net/http`의 cleartext HTTP/2)로 직접 구현한다. 요청 메시지는 protobuf를 손으로 인코딩한다(`HealthCheckRequest`는 빈 메시지 또는 필드 1개). 응답 `status`와 trailer `grpc-status`를 읽는다.
   - 업무 호출: frontend `GET /`(고정 세션 쿠키). 응답 시간과 HTTP 상태.
   - `redis-cart` 같은 TCP 대상은 연결만.
3. **대상 목록**: TASK-002가 보관한 목록을 읽는다. 받은 적이 없으면 Probe를 하지 않고 `probe_status: no_targets`를 낸다(ADR-002 D5).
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
| AC1 | 테스트 시계로 실행 간격이 5초 고정이고, 한 대상이 2초 timeout이어도 다음 바퀴 시작이 밀리지 않는다 | 테스트 로그 |
| AC2 | 업무 호출이 4초 걸려도 연결·헬스 결과는 바퀴가 끝나는 즉시 나온다. 업무 호출이 겹치면 건너뛴다 | 테스트 로그 |
| AC3 | `httptest`(cleartext HTTP/2)로 만든 gRPC Health 서버에서 `SERVING`·`NOT_SERVING`·응답 지연을 구분한다. 연결 거부·리셋·timeout이 각 `outcome`으로 분류된다 | 테스트 로그 |
| AC4 | (사람, TASK-012 전에도 가능) 클러스터에서 Online Boutique gRPC 서비스 1개에 대해 `SERVING`을 받는다 — ADR-002 V1 | 실행 출력 |
| AC5 | (사람) 대상 프로세스 `SIGSTOP` 시 연결 성공 + 헬스 timeout으로 기록된다 — ADR-002 V4 | 실행 출력 |
| AC6 | `go test -race`·CI 통과 | CI 링크 |

## Test Plan

- AI: 가짜 시계·`httptest` 서버 테스트, CI.
- 사람: AC4·AC5. AC4는 AI가 만든 임시 Pod 스크립트로 실행한다(대상 Namespace 무수정, 실행 후 삭제).

## Expected Evidence

- 테스트·CI 링크, AC4·AC5 출력, 변경 파일과 Diff

## 승인 전 확인할 질문

| ID | 질문 | 제안 |
|---|---|---|
| Q1 | 표준 라이브러리로 gRPC Health가 안 되면(AC3·AC4 실패) gRPC 라이브러리(`google.golang.org/grpc`)를 들이는가 | 그때 사람에게 묻는다(ADR-002 D1). 먼저 표준 라이브러리로 시도 |
