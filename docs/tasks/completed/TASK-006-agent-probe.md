# TASK-006: Agent Probe — 연결·헬스·업무 호출 (한 바퀴 함수, 타이머 없음)

- Status: DONE (2026-11-21, Human)
- Related ADR: [ADR-002](../../decisions/ADR-002-probe-strategy.md) D1\~D5 (Accepted), [ADR-006](../../decisions/ADR-006-detection-engine.md) D1 판정 전제 (Accepted)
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

## Evidence

구현 PR: [#52](https://github.com/leeon3345/k3s-ha-observer/pull/52) (머지 `c623f14`). head 커밋 `7d981ec`의 CI check run `verify`는 `success`였다.
검증 스크립트 수정 PR: [#53](https://github.com/leeon3345/k3s-ha-observer/pull/53) (머지 `a43582a`). head 커밋 `25ad25a`의 `verify`는 `success`였다.

| 커밋 | 내용 |
|---|---|
| `7d981ec` | `internal/probe` 구현 — `Round`, 연결·헬스 한 연결 측정, gRPC Health, 업무 호출 goroutine |
| `c93db3d` | 검증 스크립트: 빌드(워크스테이션)와 실행(노드) 분리, `PROBE_BIN`, kubectl 확인을 실제 바이너리로 |
| `31e942f` | 검증 스크립트: 기본 `NS`를 `online-boutique`로, `POD_NS` 분리, tar 전송 명령 출력 |
| `25ad25a` | 검증 스크립트: AC5 안내를 distroless 대상용 `crictl` 절차로 |

변경 파일: `internal/probe/`의 `probe.go`·`connect.go`·`http.go`·`grpc.go`·`business.go`와 `probe_test.go`·`grpc_test.go`·`business_test.go`·`cluster_test.go`(모두 새 파일), `scripts/task-006-probe-check.sh`(새 파일).
`internal/archtest/boundary_test.go`·`internal/wire/`·`cmd/agent/main.go`는 바꾸지 않았다. `internal/probe`는 `internal/wire`만 import한다(경계 테스트가 확인).

### AC별 판정

| AC | 판정 | 근거 |
|---|---|---|
| AC1 | 충족 | `TestRoundAtADRTimeout` — 대상 11개 중 4개 무응답, 실제 2초 제한에서 `Round`가 2.0017초에 끝나고 결과 22개(직렬이면 8초 이상). `TestRoundFinishesWithinTimeoutWithHangingTargets` — 정상 4 + 무응답 4 + 거부 3 → 19개(연결 실패 1항목, 연결 성공+헬스 실패 2항목) |
| AC2 | 충족 | `TestBusinessDoesNotBlockRound` — 4초 제한 업무 호출이 떠 있는 동안 `Round`가 0.15초. `TestBusinessSkipsWhileRunning` — 600ms에 틱 30회 제안, 호출 3회, `TakeBusiness` 두 번째는 빈 값 |
| AC3 | 충족 | `TestGRPCHealthServingStatuses`(h2c `httptest`) — `SERVING`→`ok`, `NOT_SERVING`·`SERVICE_UNKNOWN`·`UNKNOWN`→`not_serving`. `TestGRPCHealthSlowResponse` — 200ms 지연은 `ok`+`response_ms≥180`, 무응답은 `timeout`. `TestGRPCHealthCallFailure`(`grpc-status` 12)·`TestGRPCHealthNonOKHTTPStatus`(502). 거부는 실제 닫힌 포트로 `refused`, 리셋은 `classifyConnect`·`classifyResponse` 단위 테스트(연결 단계 RST는 이식 가능하게 재현 불가) |
| AC4 | 충족 | 사람 실행 2026-11-21, master-1. `scripts/task-006-probe-check.sh ac4`. `online-boutique/productcatalogservice` → `10.43.221.117:3550`에서 `connect ok connect_ms=1.839`, `health ok response_ms=2.479`, 한 바퀴 4.49ms. 표준 라이브러리만으로 `SERVING` 수신 → **ADR-002 V1 통과** |
| AC5 | 충족 | 사람 실행 2026-11-21, master-3 호스트 PID 4429에 `SIGSTOP`. `AC5_ROUNDS=40`. 13\~18바퀴가 `connect ok` + `health timeout`(`response_ms` 1998.459\~2001.193), 19바퀴에 `health ok response_ms=660.532`로 회복. 집계 `connect/ok 40`, `health/ok 34`, `health/timeout 6`, `connect/refused 0` → **ADR-002 V4 통과** |
| AC6 | 충족 | PR #52 head `7d981ec`의 CI `verify` `success`. 워크플로가 `gofmt`·`go vet`(host·`linux/arm64`)·`staticcheck`·`go test -race -count=1 ./...`·크로스 빌드를 돈다 |
| AC7 | 충족 | `TestRoundReturnsOnCancel` — 제한 30초인데 진행 중 취소와 이미 취소된 ctx 모두 즉시 반환하고, 반환 결과에 실패 항목이 하나도 없다 |

### AC5가 보여준 것

멈춘 6바퀴 동안 `connect`는 전부 `ok`이고 1.6ms 안쪽이다. 커널이 핸드셰이크를 끝내 주기 때문에 연결 Probe만으로는 이 서비스가 멀쩡해 보인다. ADR-002 D1이 "TCP 연결만"을 기각한 이유이자, 구두 요구사항의 "프로세스는 살아 있지만 요청 처리가 먹통"을 헬스 Probe가 잡아낸다는 실측이다.

`connect/refused`가 0건이므로 `SIGCONT`가 readinessProbe의 `failureThreshold × periodSeconds`(이 대상 30초) 안에 들어갔고, Pod가 endpoint에서 빠지지 않은 상태가 유지됐다. 그 창을 넘기면 결과가 `connect/refused`로 바뀌어 서비스 장애와 구분되지 않는다.

회복 바퀴(19)의 `response_ms` 660.532는 `SIGCONT` 직후 밀린 처리를 흘려보내는 동안의 값이고 다음 바퀴에 2.544로 돌아온다. 지연 판정(ADR-006 D4)이 쓸 신호가 실제로 생긴다.

### 정상 상태 기준선 (AC4·AC5 실측 100바퀴, Agent 발이 아닌 임시 Pod 발)

- `connect_ms` 0.648\~2.244. 튐 2회: 79.603·83.408(그 바퀴의 헬스는 5.237·2.928로 정상이라 연결 단계 쪽 잡음)
- `response_ms` 1.076\~3.625. 튐 1회: 25.198
- 한 바퀴 1.93\~5.22ms — 연결·헬스 2초 제한에 세 자리 여유

### 실측으로 확인한 설계 전제

대상의 readinessProbe는 `{"failureThreshold":3,"grpc":{"port":3550,"service":""},"periodSeconds":10,"successThreshold":1,"timeoutSeconds":1}`이다. `service: ""`는 전체 서버 헬스를 묻는 것이고, 구현이 보내는 빈 `HealthCheckRequest`가 kubelet과 같은 호출이다(ADR-002 D1 "readinessProbe와 같은").

### Q1 결말

표준 라이브러리로 됐다. `net/http`의 cleartext HTTP/2(`Protocols.SetUnencryptedHTTP2`)에 길이 접두 framing과 손으로 인코딩한 빈 `HealthCheckRequest`를 올려 AC3(테스트)·AC4(실클러스터) 모두 통과했다. `google.golang.org/grpc`를 넣지 않았고 `go.mod`는 표준 라이브러리만으로 남는다. Q1의 "안 되면 묻는다" 분기는 닫힌다.

### 남은 것과 넘긴 것

- `wire.ProbeResult.ObservedAt`의 주석("when this probe finished")과 이 Task Scope 4("Probe 시작 시각")가 어긋난다. 구현은 Task를 따라 한 바퀴의 시작 시각을 쓰고 한 바퀴의 모든 결과가 같은 값을 갖는다. `internal/wire` 수정은 별도 PR이다(INDEX "병렬 진행 규칙" 2).
- gRPC 결과의 `http_status`는 비-200일 때만 기록한다. gRPC 호출의 200은 `grpc-status` 외에 정보가 없다. HTTP 헬스·업무 호출은 항상 기록한다.
- 업무 호출 보관 상한은 64개이고 넘으면 오래된 것부터 버리며 `DroppedBusiness()`로 센다. TASK-002가 5초마다 가져가므로 정상 동작에서는 닿지 않는다.
- **(2026-11-22 추가) 업무 호출 실측**: TASK-012 배선 뒤 사람이 `scripts/task-012-check.sh business`로 Agent 출발 업무 호출을 쟀다. 117건 전부 성공, p50 / p95 / max는 master-1 29.5 / 142.9 / 325.8 ms, master-2 30.3 / 129.1 / 159.7 ms, master-3 41.5 / 244.4 / 1394.7 ms(1건, 원인 미확인). `kubectl top`의 frontend는 9m. ADR-002 V2 재측정으로 기록했고 허용·5초 유지로 정리했다(ADR-002 Verification V2).
- 업무 호출(frontend `GET /`)의 클러스터 실측은 이 Task의 AC가 아니다. ADR-002 V2의 "Agent 출발 재측정"과 함께 TASK-012 통합 뒤에 한다.
- `Round`·`TakeBusiness`를 배치에 싣는 배선은 TASK-012가 한다. `cmd/agent/main.go`는 이 Task에서 바꾸지 않았다.

## 승인 전 확인할 질문

| ID | 질문 | 제안 | 결정 (2026-11-21, Human) |
|---|---|---|---|
| Q1 | 표준 라이브러리로 gRPC Health가 안 되면(AC3·AC4 실패) gRPC 라이브러리(`google.golang.org/grpc`)를 들이는가 | 그때 사람에게 묻는다(ADR-002 D1). 먼저 표준 라이브러리로 시도 | 제안대로. 표준 라이브러리로 먼저 하고, 안 되면 그때 사람에게 묻는다 |
