# TASK-001: Go 모듈·바이너리 골격과 빌드·이미지 경로 1회 통과

- Status: DONE (2026-11-20, Human)
- Related ADR: [ADR-001](../../decisions/ADR-001-observer-architecture.md) D1·D2·D3 (Accepted), [ADR-010](../../decisions/ADR-010-go-build-image.md) 전체 (Accepted), [adr-010-review-log.md](../../architecture/adr-010-review-log.md) DR-6
- Date: 2026-11-11
- Branch: `task/001-go-skeleton`

> `APPROVED` 전에는 Go 코드, `go.mod`, 패키지 구조를 만들지 않는다(Playbook §4). 이 문서는 설계 초안이다.
> 아래 **"승인 전 확인할 질문"**(Q1\~Q6)은 2026-11-11에 모두 결정됐다(사람). `APPROVED`는 사람이 따로 결정한다. **선행 조건(충족)**: Q4에 따른 ADR-010·CLAUDE.md 개정이 PR #16(머지 커밋 `a078d7b`)으로 머지되었고, 이 문서의 Go 버전 표기를 `go1.27.4`로 맞췄다. 외부 리뷰 반영 내역은 맨 끝 "검토 반영 기록"에 있다.

## Objective

Go 모듈과 `cmd/agent`·`cmd/hub` 골격을 만들고, ADR-010의 빌드·이미지 경로(교차 컴파일 → distroless 이미지 → Docker Hub 공개 저장소 → 클러스터에서 실행)를 처음부터 끝까지 한 번 통과시킨다.
두 바이너리는 버전·Git SHA, 비밀값을 가린 설정 요약, health/readiness를 내보낸다. Agent는 Hub로 최소 Heartbeat를 보내고 연결 상태를 보여 준다.

이 Task가 끝나면 TASK-002(Ring Buffer·재전송·Ack)를 이 골격 위에서 바로 시작할 수 있어야 한다.

## Scope / Out of Scope

### Scope

1. **모듈**: `go.mod` — `module github.com/leeon3345/k3s-ha-observer`, `go 1.27`. `toolchain` 지시어는 넣지 않는다(정확한 툴체인은 빌더 이미지로 고정, ADR-010 D1). 외부 의존성 없음(표준 라이브러리만). 의존성이 없으면 `go.sum`이 생기지 않으며, 생기면 커밋한다.
2. **패키지 구조** (아래 "패키지 구조와 이유")
3. **버전 주입**: `-ldflags -X`로 `buildinfo.Version`·`buildinfo.GitSHA`를 넣는다. 시작 로그와 진단 API에 출력한다. 주입하지 않은 빌드는 `dev` / `unknown`.
4. **설정**: 환경 변수와 플래그. 우선순위는 플래그 > 환경 변수 > 기본값. 잘못된 값이면 시작하지 않고 종료 코드 2. 진단 API·시작 로그의 설정 요약은 **허용 목록 방식**으로 만들고 비밀값을 가린다(테스트 포함).
5. **HTTP**: 두 바이너리 공통 `/healthz`, `/readyz`, `/diag`. Hub는 Heartbeat 수신 `POST /v1/batches`를 더한다. Agent `/diag`는 Hub 연결 상태와 마지막 성공 시각을 보여 준다(ADR-010 D4 1단계, DR-6).
6. **Agent → Hub 최소 연결**: ADR-001 D3의 HTTP POST(JSON) 5초 주기. 배치 하나 = Heartbeat 하나, 샘플 없음. 스키마 안은 아래 "인터페이스"(Q1에서 확인).
7. **종료**: `signal.NotifyContext`(SIGTERM·SIGINT) → readiness 실패 → 수신 API 503 → `http.Server.Shutdown`(제한 시간) → 종료 코드 0. 제한 시간 초과는 종료 코드 1.
8. **로그**: `log/slog` JSON, `component` 필드(`agent`/`hub`/`collector`) (ADR-001 D1).
9. **이미지**: 멀티스테이지 `Dockerfile`과 `.dockerignore` (아래 "이미지 빌드")
10. **단위 테스트**: 아래 Test Plan A

### Out of Scope

| 항목 | 담당 |
|---|---|
| Ring Buffer, 재전송·backoff, Ack, 크기 사전 검사 | TASK-002 |
| 중복 판정(`(agent_id, boot_id, seq)` 고유 키), 유실 집계, 저장소 | TASK-002 / [ADR-007](../../decisions/ADR-007-storage-durability.md) |
| ADR-001 D1 panic middleware·fatal 표시·임계 구역 guard | 공유 상태 임계 구역이 생기는 Task(TASK-002 이후). 이 Task는 `net/http` 기본 복구만 쓴다 |
| 메트릭 수집(ADR-003), K8s API(ADR-004), Probe(ADR-002) | 각 ADR 이후 Task |
| conntrack 요약(ADR-011, Proposed) | ADR-008·011 승인 후 Task (DR-6) |
| 탐지 엔진·liveness의 engine 평가 시각 기준·대시보드 | 이후 Task. 이 Task의 `/healthz`는 프로세스 생존만 본다 |
| Hub 주소 DNS 대체 경로 선택(ADR-001 D3 (a)/(b)) | 운영 Manifest Task. 이 Task는 DNS 실패를 **원인 분류만** 한다 |
| 운영 Manifest·Service·RBAC·NetworkPolicy(ADR-008) | 이후 Task. ADR-010 "실행" 확인용 테스트 Pod 명세는 사람 실행용으로만 아래에 둔다 |
| ADR-010 Verification 중 보조 검사(Trivy), 노드 캐시, 진단 경로(`kubectl debug`), 실험 전 교체 | 운영 배포·실험 준비 Task. Trivy는 사람이 실행하면 결과만 기록(선택) |
| digest를 Manifest에 반영하는 스크립트·Makefile (ADR-010 Consequences) | 운영 Manifest Task |

## 패키지 구조와 이유

```
go.mod
cmd/agent/main.go        진입점: run(ctx, args, getenv, stdout) error 호출, 종료 코드 결정
cmd/hub/main.go          진입점: 위와 같음
internal/buildinfo/      Version, GitSHA (ldflags -X 대상), GoVersion()
internal/config/         Agent·Hub 설정 구조체, 로드(env+flag), 검증, Summary()
internal/diag/           /healthz, /readyz, /diag 핸들러, readiness 상태
internal/wire/           Agent↔Hub 전송 계약: Batch 타입, 검증, 스키마 버전
internal/agent/          Heartbeat sender 루프, Hub 연결 상태, 오류 원인 분류
internal/collector/      Hub 수신 핸들러(POST /v1/batches), Agent별 마지막 수신 표(메모리)
```

| 결정 | 이유 | 버린 대안 |
|---|---|---|
| `wire`를 따로 둔다 | 두 바이너리가 같은 타입·검증을 써야 스키마가 어긋나지 않는다. TASK-002가 샘플 필드를 여기에 더한다 | `agent`·`collector`에 각자 정의 → 중복, 불일치 위험 |
| Hub 수신 패키지 이름은 `collector` | ADR-001 D1의 Hub 내부 패키지 이름(`collector`·`engine`·`api`)을 따른다 | `hub` 패키지 → ADR 용어와 어긋남 |
| `engine`·`api`는 만들지 않는다 | 이 Task에 넣을 코드가 없다. 빈 패키지를 미리 만들지 않는다 | 빈 디렉터리·스텁 |
| `diag`를 공통으로 둔다 | health·readiness·진단 형식이 두 바이너리에서 같다. 내용(연결 상태, Agent 표)은 각자 함수로 넘긴다 | 바이너리마다 따로 구현 |
| `config`를 한 패키지에 둔다 | 공통 항목(listen, log level, shutdown timeout)과 Summary 규칙을 한 곳에서 테스트한다 | 바이너리별 패키지 |
| `main`은 `run(...)`만 호출 | 인자·환경 변수·출력을 주입해 시작·종료 흐름을 테스트할 수 있다 | `main`에 로직 → 테스트 불가 |
| 인터페이스는 만들지 않는다 | 구현이 하나뿐이다. 테스트는 `httptest.Server`로 한다 | Sender/Store 인터페이스 → 지금은 불필요한 추상화 |

## 인터페이스

### 설정

| 환경 변수 | 플래그 | 기본값 | 대상 | 비밀 | 비고 |
|---|---|---|---|---|---|
| `OBSERVER_LISTEN_ADDR` | `-listen` | Hub `:8080`, Agent `:8081` | 공통 | 아님 | |
| `OBSERVER_LOG_LEVEL` | `-log-level` | `info` | 공통 | 아님 | `debug`/`info`/`warn`/`error` |
| `OBSERVER_SHUTDOWN_TIMEOUT` | `-shutdown-timeout` | `10s` | 공통 | 아님 | Pod 기본 grace 30초보다 짧게 |
| `OBSERVER_NODE_NAME` | `-node-name` | (필수) | Agent | 아님 | `agent_id`로 쓴다. downward API `spec.nodeName` (ADR-001 D3) |
| `OBSERVER_HUB_URL` | `-hub-url` | (필수) | Agent | **URL 안의 userinfo·query는 비밀로 취급** | `http`/`https`만 허용 |
| `OBSERVER_INTERVAL` | `-interval` | `5s` | Agent | 아님 | ADR-001 D3 |
| `OBSERVER_HUB_TIMEOUT` | `-hub-timeout` | `3s` | Agent | 아님 | interval보다 작아야 함(검증) |
| `OBSERVER_MAX_BODY_BYTES` | `-max-body-bytes` | `65536` | Hub | 아님 | 초과 시 413 |
| `OBSERVER_MAX_CLOCK_SKEW` | `-max-clock-skew` | `30s` | Hub | 아님 | `boot_started_at`·`agent_time`이 Hub `recv_time`보다 이만큼 넘게 미래면 400 |
| `OBSERVER_MAX_AGENTS` | `-max-agents` | `16` | Hub | 아님 | Agent 표 항목 상한(노드 3대 기준 여유). 아래 만료 규칙으로도 자리가 없으면 새 `agent_id`는 503 |
| `OBSERVER_BOOT_TAKEOVER_AFTER` | `-boot-takeover-after` | `15s` | Hub | 아님 | 현재 boot가 이 시간 동안 `applied`를 받지 못하면 다른 boot가 시작 시각과 관계없이 교체할 수 있다(Agent 주기 5초 × 3) |
| `OBSERVER_AGENT_EXPIRY` | `-agent-expiry` | `60s` | Hub | 아님 | 표가 가득 찼을 때, 이 시간 넘게 수신이 없는 가장 오래된 항목을 비우고 새 `agent_id`를 넣는다 |

설정 요약(Summary) 규칙

- 위 표의 키만 출력한다(허용 목록). 환경 변수 전체를 덤프하지 않으므로, 나중에 `OBSERVER_DB_DSN` 같은 비밀 변수가 생겨도 표에 넣기 전에는 나가지 않는다.
- `hub_url`은 userinfo를 `REDACTED`로 바꾸고 query 전체를 `REDACTED`로 바꾼다. 예: `http://u:p@hub:8080/?token=x` → `http://REDACTED@hub:8080/?REDACTED`.
- 지금 이 Task에는 실제 비밀 설정이 없다. 그래서 테스트는 (1) URL 자격 증명 가림, (2) 표에 없는 비밀 환경 변수가 진단 출력에 섞이지 않음을 확인한다.

### HTTP

| 바이너리 | 경로 | 응답 |
|---|---|---|
| 공통 | `GET /healthz` | 200 `ok` (프로세스 생존) |
| 공통 | `GET /readyz` | 준비 완료 200, 시작 전·종료 중 503 |
| 공통 | `GET /diag` | 200 JSON (아래) |
| Hub | `POST /v1/batches` | 아래 "Heartbeat" |

- **Agent readiness는 Hub 연결과 묶지 않는다.** 묶으면 Hub 장애 때 Agent DaemonSet 전체가 NotReady가 되어 롤아웃이 멈추고, 장애 원인이 Hub인지 Agent인지 흐려진다. 연결 상태는 `/diag`로 본다.
- Hub readiness는 수신 가능 여부만 본다(ADR-001 D1 "헬스 판정").

`/diag` 예시 (Agent)

```json
{
  "component": "agent",
  "version": "sha-02ce441",
  "git_sha": "02ce441c60ee464a86d3841f94f089c0c13668ea",
  "go_version": "go1.27.4",
  "started_at": "2026-11-11T03:00:00Z",
  "boot_id": "4f0c…(32 hex)",
  "config": {"node_name": "master-1", "hub_url": "http://hub:8080", "interval": "5s", "hub_timeout": "3s",
             "listen_addr": ":8081", "log_level": "info", "shutdown_timeout": "10s"},
  "hub": {"state": "connected", "last_attempt_at": "…", "last_success_at": "…", "last_seq": 42,
          "last_result": "applied", "not_applied_total": 0,
          "consecutive_failures": 0, "last_error_kind": "", "last_error": ""}
}
```

- `hub.state`: `unknown`(아직 시도 전) / `connected`(마지막 응답이 200 `applied`) / `not_applied`(200이지만 `stale_seq`·`stale_boot` — Hub는 받았지만 현재 상태에 반영하지 않음) / `disconnected`(재시도 가능 실패: 연결·timeout·5xx) / `rejected`(4xx).
- `last_success_at`은 `applied` 응답을 받은 시각만 뜻한다. `not_applied`는 갱신하지 않고 `not_applied_total`만 올린다. 그래서 Hub가 이 Agent의 Heartbeat를 현재 상태로 쓰지 않는데도 `/diag`가 정상으로 보이는 일이 없다.
- `last_error_kind`: `dns` / `connect` / `timeout` / `http_status` / `other`. DNS 실패를 따로 분류한다(ADR-001 D3 "DNS 원인의 전송 실패는 별도 원인으로 기록").
- **`last_error`에 오류 원문을 넣지 않는다.** `net/http`의 `*url.Error` 문자열에는 요청 URL이 들어가며, 비밀번호는 `***`로 가려지지만 query는 그대로 남는다(작업 공간 go1.24.7에서 확인: `Post "http://u:***@127.0.0.1:1/v1?token=SECRETQ": dial tcp …`). 그래서 `last_error`에는 `*url.Error`를 벗긴 내부 오류만 넣는다(예: `dial tcp 10.42.0.5:8080: connect: connection refused`). `http_status`이면 상태 코드만 넣는다. 로그에도 같은 규칙을 적용한다.
- Hub `/diag`는 같은 공통 필드에 `agents`(Agent별 현재 boot의 `agent_id`, `boot_id`, `boot_started_at`, `last_seq`, `agent_version`, `last_recv_time`, `age_seconds`)와 수신·거부·이전 boot 무시 카운터를 더한다.

### Heartbeat (Q1에서 확인)

`POST /v1/batches`, `Content-Type: application/json`

```json
{
  "schema_version": 1,
  "agent_id": "master-1",
  "boot_id": "4f0c2a…(32 hex)",
  "seq": 42,
  "boot_started_at": "2026-11-11T03:00:00.000000001Z",
  "agent_time": "2026-11-11T03:00:05.123456789Z",
  "agent_version": "sha-02ce441"
}
```

| 필드 | 근거 | 규칙 |
|---|---|---|
| `schema_version` | ADR-001 D3 "스키마" | `1`만 받는다. 다르면 400(미지원 버전) |
| `agent_id` | ADR-001 D3 | 노드 이름 규칙(소문자·숫자·`-`·`.`, 1\~253자). 위반 400 |
| `boot_id` | ADR-001 D3 | 프로세스 시작마다 `crypto/rand` 16바이트 → 32자 소문자 hex. 위반 400 |
| `seq` | ADR-001 D3 | boot 안에서 1부터 증가. 0이면 400 |
| `boot_started_at` | ADR-001 D3 "현재 상태는 가장 최근 boot 기준" | 이 boot의 시작 시각(RFC 3339, Agent 시계). 빈 값, `agent_time`보다 늦음, Hub `recv_time` + `max-clock-skew`(30초)보다 늦음 → 400. 아래 "현재 boot 판정"에 쓴다 |
| `agent_time` | ADR-001 D3 | RFC 3339. 빈 값, Hub `recv_time` + `max-clock-skew`보다 늦음 → 400. **진단용이다.** Heartbeat 신선도는 Hub `recv_time`으로 판정한다(ADR-001 D3) |
| `agent_version` | ADR-001 D2 트레이드오프(롤링 중 버전 공존) | 선택 필드. 0\~64자, `[A-Za-z0-9._+-]`만. 위반 400. Hub `/diag`에 그대로 노출되므로 제한한다 |

- **별도 Heartbeat 경로를 만들지 않고 배치 경로를 그대로 쓴다.** ADR-001 D3이 "전송 자체가 Heartbeat"로 정했으므로, 샘플 없는 배치가 곧 Heartbeat다. 경로를 둘로 만들면 나중에 Heartbeat 판정 기준이 둘이 된다.
- **샘플 없는 배치에는 `samples` 키를 넣지 않는다.** TASK-002는 같은 경로·같은 `schema_version: 1`에 `samples` 필드를 **추가**한다(같은 버전 안 필드 추가 허용, ADR-001 D3). 호환 규칙: `samples`가 없거나 `[]`이면 샘플 0개로 읽는다. 그래서 TASK-002 Hub는 TASK-001 Agent의 배치를 그대로 받고, TASK-001 Hub는 모르는 필드인 `samples`를 무시한다(배포 순서 Hub → Agent는 ADR-001 D3).
- 모르는 필드는 무시한다(`DisallowUnknownFields`를 쓰지 않음, ADR-001 D3).
응답 의미

- **HTTP 200 = 수락.** 검증을 통과했고 현재 Hub 프로세스가 이 배치를 받았다는 뜻이다. 재시작 후 보존은 뜻하지 않는다(ADR-001 D3 메모리 저장소 문구와 같음).
- **현재 상태 반영 여부는 응답 본문 `result`로 따로 알린다.** `{"result":"applied"}` / `{"result":"stale_seq"}` / `{"result":"stale_boot"}`.
- 200을 반영 여부와 묶지 않는 이유: ADR-001 D3은 늦게 도착한 배치를 "이력에만 저장하고 현재 상태 전이에 쓰지 않는다"고 했다. TASK-002 이후 이런 배치도 저장소에 들어가므로 Agent는 200을 받고 Ack해야 하고, 4xx로 돌려주면 ADR-001 D1의 영구 거부(폐기) 의미와 섞인다.
- 다른 응답: 400 검증 실패(본문 `{"error":"<사유 코드>"}`), 413 크기 초과, 415 Content-Type 오류, 503 종료 중·Agent 표 가득 참(`{"error":"agent_table_full"}`).

현재 boot 판정 (Hub 메모리 표, `agent_id`마다 현재 boot 하나)

검증(위 필드 규칙, 미래 시각 제한 포함)을 통과한 배치만 이 표로 온다.

| 들어온 배치 | 응답 | 현재 상태 |
|---|---|---|
| 처음 보는 `agent_id`, 표에 자리 있음 | 200 `applied` | 새 항목. 이 boot가 현재 boot |
| 처음 보는 `agent_id`, 표가 가득 참, `agent-expiry`(60초) 넘게 수신 없는 항목 있음 | 200 `applied` | 가장 오래된 그 항목을 비우고 새 항목. `evicted` 카운터 증가 |
| 처음 보는 `agent_id`, 표가 가득 참, 비울 항목 없음 | 503 `agent_table_full` | 안 바뀜. 카운터 증가 |
| 현재 boot와 같은 `boot_id`, `seq` > 마지막 값 | 200 `applied` | 갱신 |
| 현재 boot와 같은 `boot_id`, `seq` ≤ 마지막 값 | 200 `stale_seq` | 안 바뀜(ADR-001 D3 `lastAppliedSeq`의 최소 형태). 카운터 증가 |
| 다른 `boot_id`, `boot_started_at`이 현재 boot보다 늦음 | 200 `applied` | 현재 boot 교체 |
| 다른 `boot_id`, `boot_started_at`이 같거나 이른, 현재 boot의 마지막 `applied`가 `boot-takeover-after`(15초) 이내 | 200 `stale_boot` | 안 바뀜. 늦게 도착한 이전 프로세스의 배치가 새 프로세스 상태를 덮지 않는다. 카운터 증가 |
| 다른 `boot_id`, `boot_started_at`이 같거나 이른, 현재 boot의 마지막 `applied`가 15초보다 오래됨 | 200 `applied` | 현재 boot 교체. `takeover` 카운터 증가. 현재 boot가 더 이상 보내지 않으면 시작 시각이 이른 boot라도 넘겨받는다 |

- 메모리 상한: `agent_id`마다 현재 boot **한 항목만** 둔다(이전 boot 목록을 쌓지 않음). 전체 항목 수는 `max-agents`로 제한하고, 가득 찼을 때만 `agent-expiry`를 넘긴 항목을 비운다. 주기적인 정리 goroutine은 두지 않는다.
- 교체 규칙(`boot-takeover-after`)은 정상 상황에서는 동작하지 않는다. 정상 Agent는 5초마다 `applied`를 받으므로, 늦게 도착한 이전 boot 배치는 계속 `stale_boot`이다. 현재 boot가 15초 넘게 조용할 때만 교체가 허용된다.
- 미래 시각 제한의 효과는 **입력 범위 제한뿐이다.** 인증이 없으므로 클러스터의 다른 Pod가 실제 노드 이름으로 `boot_started_at = recv_time + 30초`(허용 범위 안)를 보내면, 그 시각은 정상 Agent의 현재 boot 시작 시각보다 늦어 현재 boot를 차지한다. 이후 정상 Agent의 배치는 `stale_boot`이 된다. 미래 시각 제한만으로는 이 상태가 끝나지 않는다.
- 교체 규칙과 만료 규칙을 두면, 공격자가 **보내기를 멈춘 뒤** 15초(boot 선점)·60초(표 자리)가 지나 정상 Agent가 되찾는다. 공격자가 계속 보내는 동안에는 선점과 표 점유가 **계속 유지된다**. Hub 재시작으로도 풀리지만 공격이 계속되면 다시 생긴다.

- `boot_started_at`끼리의 비교는 같은 노드의 시계끼리라 노드 간 시계 차이의 영향을 받지 않는다. 미래 시각 제한만 Hub 시계와 비교하므로, Agent 노드 시계가 Hub보다 30초 넘게 빠르면 정상 Agent도 400을 받는다. 이 경우 Agent `/diag`가 `rejected`로 보여 드러난다. 노드 시계가 뒤로 크게 바뀌어 새 boot가 이전 boot보다 이른 시각을 가지면, 이전 boot(이미 종료)가 15초 동안 `applied`를 받지 못한 뒤 교체 규칙으로 새 boot가 넘겨받는다. 그 사이는 Agent `not_applied`와 Hub `stale_boot` 카운터로 드러난다.
- **남는 위험 (수용 여부는 Q6)**: 인증이 없으므로 클러스터 안의 Pod는 누구든 (1) 살아 있는 노드의 현재 boot를 계속 차지해 정상 Agent를 `stale_boot`으로 만들 수 있고, (2) 죽은 노드 이름으로 Heartbeat를 보내 장애를 가릴 수 있으며, (3) 가짜 `agent_id`로 표 16자리를 채워 새 Agent에 503을 줄 수 있다. 이 위험은 **일시적이지 않다.** 공격이 계속되는 동안 지속되며, 이 Task의 규칙은 공격이 멈춘 뒤 회복만 보장한다. 송신자 확인(인증·NetworkPolicy)은 ADR-008·Playbook §8 이후 Task에서 다룬다.
- `observer-dev`는 Namespace일 뿐 네트워크 격리가 아니다. NetworkPolicy가 없으므로 다른 Namespace의 Pod도 테스트 Pod에 접근할 수 있다. 따라서 수용 조건은 "사람 한 명이 쓰는 신뢰된 클러스터"이며, Namespace 이름은 실행 위치를 정할 뿐이다.
- 그래서 이 Task의 결과물은 **`observer-dev`의 테스트 Pod(H6)로만 실행**하고, `observer-system` 운영 배포와 E1\~E5 실험에는 송신자 확인 Task가 끝난 뒤 쓴다(Q6 권장안).
- 중복 판정·이력 저장은 하지 않는다(TASK-002/ADR-007).

Agent 전송 순서

- Agent는 sender goroutine 하나에서 요청을 하나씩 보낸다. 앞 요청이 끝나거나(응답·오류) timeout(`hub-timeout` 3초 < `interval` 5초)이 지난 뒤에만 다음 요청을 시작하므로, Agent 안에서 요청이 겹치지 않는다.
- 그래도 Hub에는 역순으로 도착할 수 있다. 클라이언트가 timeout으로 포기한 요청을 Hub가 늦게 처리할 수 있기 때문이다(ADR-001 D3 "이유"). 위 표의 `seq` ≤ 마지막 값 규칙이 이 경우를 처리한다.
- Agent는 이 Task에서 **재시도하지 않는다**. 실패하면 상태만 갱신하고 다음 주기에 새 `seq`로 보낸다. 그래서 이 Task의 seq 공백은 유실 지표로 쓰지 않는다(유실 집계는 TASK-002).

## 이미지 빌드

`Dockerfile` (요지. digest는 H0 결과(아래 "Evidence")의 index digest로 고정했다)

```dockerfile
# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.27.4-bookworm@sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea AS build
ARG TARGETOS TARGETARCH
ARG GIT_SHA
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /src
COPY go.* ./
COPY cmd/ cmd/
COPY internal/ internal/
RUN go version \
 && printf '%s' "$GIT_SHA" | grep -Eq '^[0-9a-f]{40}$' \
 && V="sha-$(printf '%s' "$GIT_SHA" | cut -c1-7)" \
 && LDF="-s -w -X github.com/leeon3345/k3s-ha-observer/internal/buildinfo.Version=$V -X github.com/leeon3345/k3s-ha-observer/internal/buildinfo.GitSHA=$GIT_SHA" \
 && GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "$LDF" -o /out/agent ./cmd/agent \
 && GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "$LDF" -o /out/hub ./cmd/hub

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/agent /out/hub /usr/local/bin/
USER nonroot:nonroot
```

- `GIT_SHA`는 40자 hex만 받는다. 비어 있거나 다른 값이면 빌드가 실패한다. "SHA 없는 이미지"와 "build-arg에 다른 값이 섞이는 것"을 함께 막는다.
- `GOTOOLCHAIN=local`: 빌더가 다른 툴체인을 내려받지 않게 해서, 빌드 버전이 빌더 이미지의 `go1.27.4`와 같음을 보장한다.
- `ENTRYPOINT`는 두지 않는다. Manifest `command: [agent]`/`[hub]`로 고른다(ADR-001 D2). distroless의 `PATH`에 `/usr/local/bin`이 있다.
- 최종 스테이지에는 `RUN`이 없으므로 arm64 대상이라도 QEMU가 필요 없다.
- 빌더 배포판은 `-bookworm`으로 정했다. H0에서 `-bookworm`·`-trixie` 둘 다 `linux/arm64`·`linux/amd64`가 있음을 확인했고, 둘 다 있으면 `-bookworm`을 쓴다는 규칙(최종 이미지 debian12와 표기 일치, 정적 바이너리라 동작 차이 없음)을 따랐다. ADR-010 D1의 가정("`golang:1.27.x` 태그가 있음")은 H0으로 확인됐다.

`.dockerignore` — **허용 목록 방식**

```
*
!go.mod
!go.sum
!cmd/**
!internal/**
**/.env*
**/*.key
**/*.pem
**/kubeconfig*
**/*.kubeconfig
```

- ADR-010 D5가 나열한 제외 대상(`.git`, `docs/`, `.env*`, `*.key`, `*.pem`, kubeconfig, 로컬 산출물)은 첫 줄 `*`로 모두 빠진다. 허용한 디렉터리 안에 비밀 파일이 잘못 들어가도 아래 줄로 다시 뺀다. 나열식보다 새 파일이 생겼을 때 빠뜨릴 위험이 적다.

## Acceptance Criteria

| # | 기준 | 판정 주체 |
|---|---|---|
| AC1 | `gofmt -l .` 출력이 비어 있음. `go vet ./...`, `go test ./...`, `go test -race ./...` 종료 코드 0 | AI |
| AC2 | `GOOS=linux GOARCH=arm64 CGO_ENABLED=0` 빌드 성공. `go version -m`에 `CGO_ENABLED=0`, `GOARCH=arm64`, `-trimpath=true`가 보임 | AI(작업 공간 빌드), 사람(이미지 안 바이너리) |
| AC3 | `/diag`가 `version`·`git_sha`·`go_version`을 돌려줌. ldflags로 넣은 값과 같음(실행 확인) | AI |
| AC4 | 비밀값이 나가지 않음: 설정 요약의 URL userinfo·query 가림, 표에 없는 비밀 환경 변수 미출력, 전송 오류의 URL query가 `/diag`·로그에 없음(테스트) | AI |
| AC5 | Agent가 Hub에 Heartbeat를 보내고 Agent `/diag`의 `hub.state=connected`, `last_success_at` 갱신. `stale_seq`·`stale_boot` 응답이면 `not_applied`이고 `last_success_at`이 바뀌지 않음. Hub 중단 시 `disconnected`와 오류 원인이 보임(테스트) | AI |
| AC6 | SIGTERM 시 `/readyz` 503, Hub 수신 API `POST /v1/batches`도 503(종료 중)을 돌려주고, 종료 코드 0으로 제한 시간 안에 끝남(테스트) | AI |
| AC7 | Heartbeat 처리: 400(필드 규칙, `agent_id`·`agent_version` 제한, `boot_started_at`·`agent_time` 미래 시각 초과, `boot_started_at` > `agent_time`)·413·415·503(종료 중, `agent_table_full`). 현재 boot 판정 표의 모든 행이 표대로 응답(`result` 포함)하고 상태를 바꿈/안 바꿈. `recv_time + 30초`를 넘는 미래 시각은 거부되고, 허용 범위 안의 선점은 공격 중지 15초 뒤 정상 Agent가 되찾음. 표가 찼을 때 60초 넘게 조용한 항목만 비워짐(테스트, 시각은 주입한 시계로) | AI |
| AC8 | ADR-010 Verification 행별 결과 (아래 표) | 행마다 다름 |

AC8 — ADR-010 Verification 대응 (P = 머지 전, H = 머지 후, 아래 Test Plan)

| 행 | 통과 기준 (ADR-010) | 판정 주체 | 근거 단계 |
|---|---|---|---|
| Go 버전 | 빌더 `go1.27.4`, `go.mod` `go 1.27` | 사람(빌더 로그), AI(`go.mod`) | P2·H2, A1 |
| 바이너리 속성 | `CGO_ENABLED=0`, `GOARCH=arm64`, `-trimpath` | AI(작업 공간), 사람(이미지에서 꺼낸 바이너리) | A4, P3·H4 |
| 이미지 플랫폼 | `linux/arm64`만 있음 → 이 Task의 판정: **실행 가능한 플랫폼 manifest가 `linux/arm64` 하나**. attestation manifest(`unknown/unknown`, `vnd.docker.reference.type=attestation-manifest`)는 플랫폼으로 세지 않는다(Q4에서 ADR-010 문구 정리) | 사람 | P3(로컬 이미지), H3(레지스트리 index) |
| 이미지 내용 | 바이너리 2개와 distroless 기본 파일뿐. `.go`·`.git`·`.env`·`*.key` 없음 | 사람 | P3·H4 |
| CA 묶음 | `/etc/ssl/certs/ca-certificates.crt` 있음 | 사람 | P3·H4 |
| 이미지 메타데이터 | 자격 증명·토큰 없음. build-arg는 `GIT_SHA`뿐 | 사람 | P3·H4 |
| 익명 Pull | 로그아웃 상태 `docker pull --platform linux/arm64 …@sha256:<digest>` 성공 | 사람 | H5 |
| 실행 | 테스트 Pod 2개(`[agent]`, `[hub]`), 같은 digest, 둘 다 기동해 버전(SHA)을 로그와 진단 API에 출력 | 사람 | H6 |

사람이 실행하는 행은 사람이 준 출력으로만 판정한다. 받지 못한 행은 "미실행"으로 남긴다.

## Test Plan

> Go 패치 버전은 ADR-010 D1을 따른다(현재 `go1.27.4`). ADR-010이 다시 바뀌면 이 문서의 버전 표기(A0, H0, Dockerfile, AC8, Q2, `/diag` 예시)를 함께 바꾼다.

### A. AI가 실행 (클라우드 작업 공간, linux/amd64)

| 단계 | 내용 |
|---|---|
| A0 | **툴체인 확보**: `go version`이 `go1.27.4`인지 확인. 현재 작업 공간은 go1.24.7이고 `proxy.golang.org`가 막혀 있다(2026-11-11 확인, egress 403). 확보 방법은 Q2. `go version`, `go env GOROOT GOVERSION`과 확보 방식을 기록한다. 소스 빌드라면 부트스트랩 툴체인 버전(`go1.24.7`)과 소스 태그 커밋도 기록한다. 표준 라이브러리만 쓰므로 모듈 다운로드는 필요 없다 |
| A1 | `go mod edit -json`으로 `Module.Path`·`Go: "1.27"`·`Toolchain` 없음 확인 |
| A2 | `gofmt -l .`, `go vet ./...`, `go test ./...`, `go test -race ./...` (race는 작업 공간 기본 CGO·gcc로 실행) |
| A3 | 단위 테스트 범위: `config`(기본값·env·플래그 우선순위·검증 실패·Summary 가림), `wire`(검증 표 테스트: 필드 규칙, `agent_id`·`agent_version` 길이·문자 제한, `samples` 키 무시), `collector`(200/400/413/415/503, 현재 boot 판정 표의 여섯 행과 응답 `result`, 미래 `boot_started_at`·`agent_time` 거부와 선점 시도 거부, `max-agents` 초과 503, `agent-expiry` 만료 항목만 비움, `boot-takeover-after` 교체(정상 주기에서는 교체 안 됨·선점 후 공격 중지 시 회복), 시계는 함수 주입으로 테스트, 병렬 POST를 `-race`로), `agent`(httptest 서버로 `applied`→`connected`, `stale_seq`·`stale_boot`→`not_applied`이고 `last_success_at` 유지, 500·연결 실패→`disconnected`, 400→`rejected`, `*net.DNSError` 분류, query에 넣은 토큰이 `/diag`·로그에 없음, seq 증가, boot_id 형식, 요청이 겹치지 않음), `diag`(healthz/readyz 전환, diag JSON), `cmd/*`의 `run`(context 취소 → 제한 시간 안 nil 반환, 종료 중 `/readyz` 503, 종료 중 Hub `POST /v1/batches` 503) |
| A4 | `GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X …Version=sha-test123 -X …GitSHA=<40 hex>"` 후 `go version -m`으로 속성 확인 |
| A5 | 작업 공간용(amd64) 바이너리로 Hub·Agent를 실제로 띄워 `curl /diag`, `/readyz`, SIGTERM 후 종료 코드 확인(AC3·AC5·AC6 실행 증거) |

작업 공간에는 Docker 데몬이 없고 Docker Hub·gcr.io에 접근할 수 없다(2026-11-11 확인). Dockerfile은 사람 빌드(P2·H2)로만 검증된다.
Linux 전용 코드가 없으므로 arm64에서 따로 테스트하지 않는다(CLAUDE.md "빌드 태그" 규칙 해당 없음).

### 사람 검증의 순서와 승인 범위 (Q5)

| 단계 | 시점 | 이미지 | 외부 게시 |
|---|---|---|---|
| H0 | 구현 전 | 베이스 이미지 digest 확인만 | 없음 |
| P1\~P3 | 구현 PR 생성 후, **머지 전** | PR head 커밋으로 Mac에서 `--load` 빌드(로컬에만) | 없음 |
| H1\~H6 | 머지 후 | `main` 머지 커밋으로 빌드해 Docker Hub에 Push | **있음**(공개 저장소) |

- 구현 단계의 Git Push 승인은 **Push·PR 생성까지만** 받는다. P1\~P3 결과를 받은 뒤 머지 승인을 따로 받는다. 이 Task만 승인을 둘로 나누는 것이며 Playbook §5를 바꾸지 않는다(승인 범위를 좁혀 받는 것).
- Docker Hub Push(H2)는 저장소 Git Push와 별개인 공개 게시다. 사람의 Mac 자격 증명으로 사람이 직접 실행하며, 실행 여부는 사람이 정한다. Claude는 Docker Hub에 Push하지 않는다.
- 머지 커밋과 PR head 커밋의 SHA가 다르므로, P 단계 이미지와 H 단계 이미지는 다른 이미지다. P는 Dockerfile과 이미지 구성을 머지 전에 확인하는 단계이고, 최종 판정은 H 단계 digest로 한다.

**H0 · Mac 터미널 — 베이스 이미지 확인 (구현 전, Q3)**

```bash
docker buildx imagetools inspect golang:1.27.4-bookworm
docker buildx imagetools inspect golang:1.27.4-trixie
docker buildx imagetools inspect gcr.io/distroless/static-debian12:nonroot
```

- 세 출력 **전체**를 준다(잘라내지 않음). 태그가 없으면 오류 메시지 그대로.
- Claude가 기록하는 것: 태그별 index digest(`Digest:` 줄), `linux/arm64`·`linux/amd64` 플랫폼 manifest digest. Dockerfile에는 index digest를 고정한다(빌더는 `$BUILDPLATFORM`, 최종 스테이지는 `linux/arm64`로 BuildKit이 index에서 고른다).

**이미지 검사 블록 C** — P3와 H4에서 같은 명령을 쓴다. `REF`만 바꾼다.

```bash
# 입력: REF(검사할 이미지), BASE(H0에서 확인한 distroless index digest 참조)
BASE=gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
W=$(mktemp -d); cd "$W"

# (1) 플랫폼·설정·이력
docker image inspect "$REF" --format '{{.Os}}/{{.Architecture}} user={{.Config.User}} entrypoint={{json .Config.Entrypoint}} cmd={{json .Config.Cmd}} env={{json .Config.Env}}'
docker history --no-trunc "$REF"

# (2) 최종 파일시스템: 베이스 대비 추가된 파일 (docker export는 archive 형식과 무관)
docker pull --platform linux/arm64 "$BASE" >/dev/null
B=$(docker create --platform linux/arm64 "$BASE" x); docker export "$B" | tar -t | sed 's#^\./##' | sort -u > base.txt; docker rm "$B" >/dev/null
C=$(docker create --platform linux/arm64 "$REF" agent); docker export "$C" | tar -t | sed 's#^\./##' | sort -u > rootfs.txt
docker cp "$C":/usr/local/bin/agent ./agent && docker cp "$C":/usr/local/bin/hub ./hub; docker rm "$C" >/dev/null
comm -13 base.txt rootfs.txt          # 기대: usr/local/bin/agent, usr/local/bin/hub (디렉터리 항목이 더 나올 수 있음)
grep -xE 'usr/local/bin/(agent|hub)|etc/ssl/certs/ca-certificates.crt' rootfs.txt

# (3) 레이어 단위 목록: 지운 파일도 레이어에는 남으므로 따로 본다. OCI(blobs/)·기존(<id>/layer.tar) 형식 모두 처리
docker save "$REF" -o img.tar && mkdir x && tar -xf img.tar -C x
find x -type f -exec sh -c 'tar -tf "$1" 2>/dev/null' _ {} \; | sed 's#^\./##' | sort -u > layers.txt
wc -l base.txt rootfs.txt layers.txt
grep -cE '\.go$|(^|/)\.git(/|$)|(^|/)\.env|\.key$|\.pem$|kubeconfig|(^|/)go\.(mod|sum)$|(^|/)docs/' rootfs.txt layers.txt   # 둘 다 0

# (4) 바이너리 속성
go version -m ./agent | grep -E 'go1\.|CGO_ENABLED|GOARCH|GOOS|-trimpath|-ldflags'
go version -m ./hub   | grep -E 'go1\.|CGO_ENABLED|GOARCH|GOOS|-trimpath'
cd - >/dev/null
```

- 통과: 실행 가능한 플랫폼 `linux/arm64`, user `nonroot:nonroot`, entrypoint 없음, Env에 distroless 기본값(`PATH`, `SSL_CERT_FILE`)만(추가 `ENV`·자격 증명 없음), 베이스 대비 추가 파일이 두 바이너리뿐, CA 묶음 있음, 금지 패턴 0, `-ldflags`에는 `Version`·`GitSHA` 값만.
- `docker history`·Env에 비밀값이 보이면 출력 대신 "비밀값 보임 — 어느 줄"만 알려 준다.

**P1 · Mac 터미널 — PR head 준비 (머지 전)**

```bash
cd ~/Desktop/분산시스템/k3s-ha-observer
git fetch origin && git checkout --detach origin/task/001-go-skeleton
git status --short                     # 비어 있어야 함
git rev-parse HEAD                     # PR에 적힌 head SHA와 같아야 함
go version && go mod verify
```

**P2 · Mac 터미널 — 로컬 빌드 (Push 없음)**

```bash
set -o pipefail
SHA=$(git rev-parse HEAD); TAG=sha-${SHA:0:7}
docker buildx build --platform linux/arm64 \
  --build-arg GIT_SHA=$SHA -t k3s-ha-observer:pr-$TAG --load --progress=plain . 2>&1 | tee /tmp/t001-p-build.log
BUILD_EXIT=$?; echo "build exit=$BUILD_EXIT"
grep -E 'go version go' /tmp/t001-p-build.log
```

**P3 · Mac 터미널 — 로컬 이미지 검사**: `REF=k3s-ha-observer:pr-$TAG` 로 블록 C 실행. 끝나면 `git checkout main`.

→ P1\~P3 결과를 받으면 Claude가 PR에 기록하고 **머지 승인**을 요청한다.

**H1 · Mac 터미널 — 머지 후 준비**

```bash
cd ~/Desktop/분산시스템/k3s-ha-observer
git checkout main && git pull --ff-only && git status --short   # 출력이 비어 있어야 함
go version && go mod verify
```

**H2 · Mac 터미널 — 빌드·Docker Hub Push (공개 게시, 사람이 실행)**

```bash
set -o pipefail
SHA=$(git rev-parse HEAD); TAG=sha-${SHA:0:7}; IMG=docker.io/leeon3345/k3s-ha-observer
docker buildx build --platform linux/arm64 \
  --build-arg GIT_SHA=$SHA -t $IMG:$TAG --push --progress=plain . 2>&1 | tee /tmp/t001-build.log
BUILD_EXIT=$?; echo "build exit=$BUILD_EXIT"
grep -E 'go version go|pushing manifest|exporting manifest list' /tmp/t001-build.log
```

- attestation은 buildx 기본값을 그대로 둔다: provenance `mode=min`, SBOM 없음. `mode=min`에는 build-arg 값이 들어가지 않고, 소스 저장소와 revision, 빌드 시각, 베이스 이미지 같은 빌드 재료가 들어간다([Docker provenance](https://docs.docker.com/build/metadata/attestations/slsa-provenance/)). attestation manifest는 index 안에서 `unknown/unknown` 플랫폼과 `attestation-manifest` 주석으로 표시되어 런타임이 실행하지 않는다([attestation storage](https://docs.docker.com/build/metadata/attestations/attestation-storage/)). `mode=max`는 build-arg 값을 드러내므로 쓰지 않는다.
- provenance가 붙으면 결과는 항상 index다(index digest와 `linux/arm64` manifest digest가 다름).

**H3 · Mac 터미널 — 레지스트리 플랫폼·digest**

```bash
docker buildx imagetools inspect $IMG:$TAG
docker buildx imagetools inspect $IMG:$TAG --format '{{json .Provenance}}' > /tmp/t001-provenance.json
grep -oE '"(source|revision)": *"[^"]*"' /tmp/t001-provenance.json
grep -cE 'GIT_SHA|build-arg' /tmp/t001-provenance.json    # mode=min이면 0
```

- 통과: `Manifests`에 실행 가능한 플랫폼은 `linux/arm64` 하나, 나머지는 `unknown/unknown` attestation뿐. provenance의 `source`에 자격 증명(`user:token@`)이 없음. build-arg 값 없음.
- 출력 전체를 준다. Claude는 index digest와 `linux/arm64` manifest digest를 구분해 기록한다. Manifest·테스트 Pod에는 index digest를 쓴다.

**H4 · Mac 터미널 — 게시된 이미지 검사**: `DIGEST=<H3 index digest>; REF=$IMG@$DIGEST; docker pull --platform linux/arm64 $REF` 후 블록 C 실행.

**H5 · Mac 터미널 — 익명 Pull**

```bash
docker logout
docker rmi $IMG:$TAG; docker rmi $IMG@$DIGEST 2>/dev/null; docker images --digests | grep k3s-ha-observer   # 남은 것 없어야 함
docker pull --platform linux/arm64 $IMG@$DIGEST; echo "exit=$?"
docker login    # 끝나고 다시 로그인
```

**H6 · master-1 VM 셸 — 실행 (테스트 Pod 2개, `observer-dev`, 머지 후 index digest)**

`kubectl`은 master-1에서 평소 쓰는 방식(예: `sudo k3s kubectl`)으로 바꿔 실행한다.

```bash
kubectl get ns observer-dev      # 없으면 생성 여부는 사람이 판단(클러스터 변경)
```

아래 명세를 `t001-pods.yaml`로 저장하고 `<DIGEST>`를 채운다. 운영 Manifest가 아니라 이 Task 확인용이다.

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: t001-hub
  namespace: observer-dev
spec:
  restartPolicy: Never
  automountServiceAccountToken: false
  securityContext:
    runAsNonRoot: true
    runAsUser: 65532
    runAsGroup: 65532
    seccompProfile: {type: RuntimeDefault}
  containers:
  - name: hub
    image: docker.io/leeon3345/k3s-ha-observer@sha256:<DIGEST>
    imagePullPolicy: IfNotPresent
    command: ["hub"]
    ports: [{containerPort: 8080}]
    securityContext:
      allowPrivilegeEscalation: false
      readOnlyRootFilesystem: true
      capabilities: {drop: ["ALL"]}
    resources:
      requests: {cpu: 10m, memory: 16Mi}
      limits: {memory: 64Mi}
```

```bash
kubectl apply -f t001-pods.yaml
kubectl -n observer-dev wait --for=condition=Ready pod/t001-hub --timeout=120s
HUB_IP=$(kubectl -n observer-dev get pod t001-hub -o jsonpath='{.status.podIP}'); echo $HUB_IP
```

Agent Pod는 Hub IP를 넣어 만든다(Service를 만들지 않기 위해).

```bash
cat <<EOF | kubectl apply -f -
apiVersion: v1
kind: Pod
metadata: {name: t001-agent, namespace: observer-dev}
spec:
  restartPolicy: Never
  automountServiceAccountToken: false
  securityContext: {runAsNonRoot: true, runAsUser: 65532, runAsGroup: 65532, seccompProfile: {type: RuntimeDefault}}
  containers:
  - name: agent
    image: docker.io/leeon3345/k3s-ha-observer@sha256:<DIGEST>
    imagePullPolicy: IfNotPresent
    command: ["agent"]
    env:
    - name: OBSERVER_NODE_NAME
      valueFrom: {fieldRef: {fieldPath: spec.nodeName}}
    - name: OBSERVER_HUB_URL
      value: "http://${HUB_IP}:8080"
    securityContext:
      allowPrivilegeEscalation: false
      readOnlyRootFilesystem: true
      capabilities: {drop: ["ALL"]}
    resources:
      requests: {cpu: 10m, memory: 16Mi}
      limits: {memory: 64Mi}
EOF
kubectl -n observer-dev wait --for=condition=Ready pod/t001-agent --timeout=120s
AGENT_IP=$(kubectl -n observer-dev get pod t001-agent -o jsonpath='{.status.podIP}')
sleep 12
kubectl -n observer-dev logs t001-hub   | head -5
kubectl -n observer-dev logs t001-agent | head -5
curl -s http://$HUB_IP:8080/diag; echo
curl -s http://$AGENT_IP:8081/diag; echo
kubectl -n observer-dev get pod t001-hub t001-agent -o jsonpath='{range .items[*]}{.metadata.name} {.status.containerStatuses[0].imageID}{"\n"}{end}'
kubectl -n observer-dev delete pod t001-hub t001-agent    # 정리
```

- 통과: 두 Pod 모두 Ready, 두 로그의 시작 줄에 `version`·`git_sha`, 두 `/diag`에 같은 SHA, Agent `hub.state=connected`, Hub `agents`에 해당 노드, 두 Pod의 `imageID`가 서로 같음.
- `imageID`는 런타임에 따라 index digest가 아니라 `linux/arm64` manifest digest로 보일 수 있다. H3에서 기록한 두 digest 중 어느 쪽과 같은지 적고, index digest와 섞어 판정하지 않는다.
- `gcr.io/distroless/static-debian12:nonroot`는 이미지 설정의 `User`가 숫자 UID가 아니라 `"nonroot:nonroot"` 문자열이므로, Pod `securityContext`에 `runAsNonRoot: true`만 두면 kubelet이 root 여부를 검증하지 못해 `CreateContainerConfigError`(`image has non-numeric user (nonroot), cannot verify user is non-root`)로 거부한다. 따라서 테스트 Pod에 숫자 `runAsUser: 65532`, `runAsGroup: 65532`를 함께 지정한다.

## Expected Evidence

- AI 단계: 명령, 종료 코드, 실제 출력 발췌(A0\~A5). 툴체인 확보 방식. `go version -m` 출력. `/diag` 응답 원문.
- 사람 단계: H0, P1\~P3, H1\~H6에서 사람이 준 출력 그대로. 이미지 tag, index digest와 `linux/arm64` manifest digest(구분). 받지 못한 단계는 "미실행".
- P 단계 결과는 머지 전에 PR 설명(또는 이 문서)에 기록한다. H 단계 결과는 머지 후 이 문서의 "Evidence" 절에 별도 Commit으로 기록한다(새 Push 승인 필요, Playbook §5).
- `DONE`은 사람이 이 증거를 검토한 뒤 결정한다(Playbook §4).

## Evidence

### H0 · 베이스 이미지 (2026-11-11, 사람이 Mac에서 실행, 출력 원문에서 발췌)

| 이미지 | index digest (Dockerfile 고정값) | `linux/arm64/v8` manifest | `linux/amd64` manifest |
|---|---|---|---|
| `golang:1.27.4-bookworm` (**선택**) | `sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea` | `sha256:8d18482ddade3123e2288535ea760ac7027541b54b3e655802327607306f5da9` | `sha256:fb7cceb528b47141eccd9b60bf3cbd27d5ef5f8cf5b7d338bec866da495b50dc` |
| `golang:1.27.4-trixie` | `sha256:b54b2639de8c1bfe538ec5ffc45f29b1932235ac5f6d63c059853646677112d9` | `sha256:96335ac31f35abde9f40cbb1032e06d8571fc43c51230e9a90e14145debc6199` | `sha256:2cd7e1ebf475c6208122d2b9cefc638d98fcc8dfd8554c8872c9dd0c21f4ac61` |
| `gcr.io/distroless/static-debian12:nonroot` | `sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab` | `sha256:06c3c14b7fa252d9f4285242d2d665ce3b51f74b02d3c529464f220f2912aecb` | `sha256:52dcfbabb7457ea47c82f6e13af8c8a4a1d9f7b0145142b3ecab20f2b888411d` |

- `golang:1.27.4-*` index는 OCI image index이며, 실행 플랫폼마다 `unknown/unknown` attestation manifest(`vnd.docker.reference.type: attestation-manifest`)가 붙어 있다. AC8 "이미지 플랫폼" 판정 방식과 같은 구조다.
- `golang:1.27.4-bookworm` arm64 manifest 주석: `org.opencontainers.image.version: 1.27.4-bookworm`, `created: 2026-11-10T18:18:57Z`, `source: https://github.com/docker-library/golang.git#6aa5c5f09346fb65fdefa941a23eb3cb25ba7b1a:1.27/bookworm`.
- distroless index에는 attestation manifest가 없고 `linux/amd64`·`arm64/v8`·`arm/v7`·`s390x`·`ppc64le` 다섯 플랫폼이 있다.
- Mac(arm64)의 buildx는 빌더 스테이지에 `linux/arm64/v8` manifest를, 최종 스테이지(`--platform linux/arm64`)에 distroless `linux/arm64/v8` manifest를 고른다.

### A0\~A5 · AI 실행 (2026-11-12, Claude)

실행 환경은 Test Plan A가 적은 "클라우드 작업 공간, linux/amd64"가 **아니다**. 세션이 사람의 Mac에서 돌았고 사람이 그 자리에서 실행을 승인했다. 따라서 A2·A3·A5의 플랫폼은 **darwin/arm64**이고, A4의 교차 컴파일 대상만 `linux/arm64`다. Linux 전용 코드가 없어 동작 차이는 없지만, 증거 플랫폼이 문서와 다르다.

**A0 · 툴체인 확보**

작업 공간이 아니라 Mac이었고 Go가 전혀 설치돼 있지 않아, `GOTOOLCHAIN=go1.27.4`를 실행할 부트스트랩 Go 자체가 없었다. Q2 (a)의 취지(공식 배포본)를 따라 go.dev 공식 tarball을 직접 받아 세션 스크래치패드에만 풀었다. 시스템 설치·`sudo`·`PATH` 변경 없음.

| 항목 | 값 |
|---|---|
| 확보 방식 | go.dev 공식 배포 tarball `go1.27.4.darwin-arm64.tar.gz` (**소스 빌드 아님**) |
| sha256 (go.dev 인덱스) | `91a44a2b8a716600ad94a4f143e156116620db8828086a6e3602291be9bd0bb4` |
| sha256 (내려받은 파일) | `91a44a2b8a716600ad94a4f143e156116620db8828086a6e3602291be9bd0bb4` — **일치** |
| `go version` | `go version go1.27.4 darwin/arm64` (exit 0) |
| `go env GOVERSION` | `go1.27.4` |
| `GOTOOLCHAIN` | `local` (추가 내려받기 차단) |
| 부트스트랩 툴체인 | 해당 없음 (소스 빌드를 하지 않았다) |

**A1 · 모듈**

```
$ go mod edit -json      # exit 0
{"Module": {"Path": "github.com/leeon3345/k3s-ha-observer"}, "Go": "1.27"}
```

`Toolchain` 키 없음. 외부 의존성이 없어 `go.sum`은 생성되지 않았다.

**A2 · 정적 검사와 단위 테스트** (darwin/arm64)

| 명령 | 종료 코드 | 결과 |
|---|---|---|
| `gofmt -l .` | 0 | 출력 없음 |
| `go vet ./...` | 0 | 출력 없음 |
| `go test -count=1 ./...` | 0 | 7패키지 `ok`, `internal/buildinfo`는 `[no test files]` |
| `go test -race -count=1 ./...` | 0 | 7패키지 `ok` (race는 Apple clang + CGO로 실행) |
| `go test -count=3 ./...` | 0 | flaky 확인용 반복 |
| `go test -race -count=3 ./internal/agent ./internal/collector` | 0 | 〃 |

`=== RUN` 라인 172개(서브테스트 포함).

**A4 · 교차 컴파일과 바이너리 속성**

```
$ GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X …buildinfo.Version=sha-test123 -X …buildinfo.GitSHA=<40 hex>" \
    -o out/agent ./cmd/agent          # exit 0 (hub도 동일)

$ go version -m out/agent
out/agent: go1.27.4
	path	github.com/leeon3345/k3s-ha-observer/cmd/agent
	build	-trimpath=true
	build	CGO_ENABLED=0
	build	GOARCH=arm64
	build	GOOS=linux
```

`file`: `ELF 64-bit LSB executable, ARM aarch64, statically linked, stripped`.

> **블록 C 주의**: `-trimpath`를 쓰면 Go가 `-ldflags` 설정을 빌드 정보에 기록하지 않는다(확인: `-trimpath` 없이 빌드하면 `build -ldflags="…"` 줄이 나오고, 붙이면 사라진다). 따라서 P3·H4의 `go version -m … | grep -E '…-ldflags…'`는 **아무 줄도 내지 않는 것이 정상**이며 실패로 읽어서는 안 된다. 주입이 실제로 됐는지는 `/diag`의 `version`·`git_sha`로 확인한다(A5).

**A5 · 실제 기동** (`GIT_SHA=b201ec4e09273772a711a8b8bcce8bdb8a9efdfe`, `Version=sha-b201ec4`)

| 확인 | 결과 |
|---|---|
| `GET /healthz`·`/readyz` (hub, agent) | 4/4 **200** |
| Agent `/diag` `hub.state` | `connected`, `last_seq 4`, `last_result applied`, `consecutive_failures 0`, `last_error_kind ""` |
| Hub `/diag` | `agents[0].agent_id master-1`, `agent_version sha-b201ec4`, `applied_total 4` |
| `version`·`git_sha`·`go_version` (로그·`/diag` 양쪽) | 주입값과 일치, `go1.27.4` |
| AC4 시크릿 스캔 (`hub-url`에 `?token=SECRETQ`) | `/diag`·두 로그 모두에서 `SECRETQ`·`token=` **없음**. 요약은 `http://127.0.0.1:18080/?REDACTED` |
| `POST /v1/batches` 415 / 400 / 413 | `text/plain`→415, `schema_version:2`→400 `unsupported_schema_version`, 70KB 본문→413 |
| 두 번째 JSON 값 / 후행 쓰레기 / 후행 공백 / 공백 패딩 초과 | 400 `malformed_json` / 400 `malformed_json` / **200 applied** / **413** |
| 리다이렉트 Hub(307)에 붙인 Agent | `state disconnected`, `last_error "status 307"`, 실제 Hub의 `agents`에 `node-redirect` **미유입** = 따라가지 않음 |
| SIGTERM | agent exit **0**, hub exit **0**, `shutting down`→`stopped` 로그 후 두 포트 모두 connection refused |
| 잘못된 설정 | agent exit **2**, hub exit **2** |

**AI 검증의 한계 (완료 판정 시 고려할 것)**

- **AC6의 일부는 `cmd/*` 레벨에서 결정적으로 재현하지 못했다.** "드레인 중에 도착한 신규 요청이 503을 받는" 창은 `http.Server.Shutdown`이 리스너를 즉시 닫고 활성 연결은 핸들러 종료 후 닫기 때문에 in-process로 재현할 수 없다. 503 자체는 `collector` 테스트(실 HTTP)로, 순서(readiness=false → 수신 503 → `Shutdown`)는 코드로 고정했다.
- `TestDNSFailureClassifiedAsDNS`는 처음 작성 시 실제 DNS 조회에 의존해 **flaky**했다(해석이 전송 timeout보다 늦으면 `timeout`으로 분류됨). 스텁 dialer로 `*net.DNSError`를 주입하도록 바꿔 결정적으로 만들었고 30회 반복 통과를 확인했다.
- **Dockerfile은 AI가 한 번도 실행하지 못했다.** 이 Mac에 Docker 데몬이 떠 있지 않다(`/Users/leeon/.docker/run/docker.sock` 없음). 문법·digest·`GIT_SHA` 40자 검증은 P2에서 처음 검증된다.
- AI는 클러스터·노드·레지스트리에 접근하지 않았다. Docker Hub Push 없음.

**사람 실행 단계 현황 (A0\~A5 기록 시점; P1\~P3은 2026-11-12, H1\~H6는 2026-11-20 아래에서 완료)**

| 단계 | 당시 상태 | 최종 상태 |
|---|---|---|
| H0 | 완료 (위 표) | 완료 |
| P1·P2·P3 | 미실행 | 완료 (2026-11-12, 아래 `P1~P3`) |
| H1·H2·H3·H4·H5 | 미실행 | 완료 (2026-11-20, 아래 `H1~H6`) |
| H6 | 미실행 | 완료 (2026-11-20, 아래 `H1~H6`) |

### P1\~P3 · 머지 전 로컬 빌드·검사 (2026-11-12, Claude가 사람의 Mac에서 실행)

사람이 이 세션에서 "P2·P3 진행"을 지시해 Claude가 실행했다. **P2는 `--load`(로컬 적재)이므로 공개 게시가 아니다.** Q5의 "Docker Hub Push(H2)는 사람이 실행"이라는 경계는 그대로이며, H2는 실행하지 않았다.

실행 전제로 Mac에 Go를 설치했다: 공식 `go1.27.4.darwin-arm64.tar.gz`(A0에서 sha256 대조한 그 파일)를 `~/sdk/go1.27.4`에 풀었다. `sudo`·시스템 디렉터리 변경 없음. **셸 프로필(`~/.zshrc`) 등록은 하네스가 차단해 하지 않았으므로, 사람이 쓰려면 PATH 한 줄을 직접 추가해야 한다.**

대상: `HEAD = 4580f35a331b79d4d7b8cd7219c804a838eb1977`, 태그 `k3s-ha-observer:pr-sha-4580f35`.
Push를 하지 않았으므로 P1의 `git checkout --detach origin/task/001-go-skeleton`은 쓸 수 없고, 워크트리(브랜치 `task/001-go-skeleton`)에서 직접 빌드했다.

**P1 상당**

| 확인 | 결과 |
|---|---|
| `git status --short` | 출력 없음 (변경 0건) |
| `git rev-parse HEAD` | `4580f35a331b79d4d7b8cd7219c804a838eb1977` |
| `go version` | `go version go1.27.4 darwin/arm64` |
| `go mod verify` | `all modules verified`, exit 0 |

**P2 · `docker buildx build --platform linux/arm64 --build-arg GIT_SHA=$SHA -t … --load`**

| 확인 | 결과 |
|---|---|
| `build exit` | **0** |
| 빌더 스테이지 `go version` | **`go version go1.27.4 linux/arm64`** (AC8 "Go 버전" 행) |
| `GIT_SHA` 40자 hex 검증 | 빌드 로그의 `RUN` 줄에 `grep -Eq '^[0-9a-f]{40}$'`가 실제 실행됨 |
| 고정 digest resolve | `golang:1.27.4-bookworm@sha256:4fa7c968…`, `distroless@sha256:afa5c872…` 둘 다 정상 (H0 값이 유효함을 확인) |
| **빌드 컨텍스트 전송량** | **149.10kB** — `.dockerignore` 허용 목록이 동작함(저장소 전체가 아니라 `go.mod`·`cmd`·`internal`만) |
| 결과 이미지 | 24.9MB |
| manifest list digest (index) | `sha256:3d86692e52ef26ca609b518af60da825186309463f3cc8666af13f25f4ced649` |
| `linux/arm64` manifest | `sha256:dacd255edfdfa65555aa4d67672fa24859e3708193e924585002b2b350315de4` |
| attestation manifest | `sha256:e5a03e67eaf91f988a25224713eb2a0afbe7c9840d1962f64806e9cb237a536c` |

`--load`여도 buildx가 provenance attestation을 붙여 manifest list를 만든다. AC8 "이미지 플랫폼" 판정 구조(실행 가능한 플랫폼 1개 + `unknown/unknown` attestation)가 로컬에서도 같다.

**P3 · 블록 C (`REF=k3s-ha-observer:pr-sha-4580f35`)**

| 블록 C 항목 | 통과 기준 | 결과 |
|---|---|---|
| (1) 플랫폼 | `linux/arm64` | **`linux/arm64`** ✅ |
| (1) user | `nonroot:nonroot` | **`nonroot:nonroot`** ✅ |
| (1) entrypoint / cmd | 없음 | `entrypoint=null cmd=null` ✅ (Manifest가 `command: [agent]`/`[hub]`로 고름) |
| (1) Env | 자격 증명 없음 | `PATH`, `SSL_CERT_FILE` 둘뿐 — 아래 주석 참고 ✅ |
| (1) `docker history` | 자격 증명·토큰 없음 | 최종 이미지 이력은 `USER`와 `COPY` 2줄 + distroless bazel 레이어뿐. **`GIT_SHA` 값이 이력에 남지 않는다**(멀티스테이지라 `RUN` 레이어가 최종 이미지에 없음) ✅ |
| (2) 베이스 대비 추가 파일 | 두 바이너리뿐 | `usr/local/`, `usr/local/bin/`(디렉터리 항목) + `usr/local/bin/agent`, `usr/local/bin/hub` ✅ |
| (2) CA 묶음 | 있음 | `etc/ssl/certs/ca-certificates.crt` ✅ |
| (3) 금지 패턴 | rootfs·layers 둘 다 0 | `rootfs.txt:0`, `layers.txt:0` ✅ (`base.txt` 1443 / `rootfs.txt` 1447 / `layers.txt` 1440줄) |
| (4) 바이너리 속성 | `CGO_ENABLED=0`·`GOARCH=arm64`·`-trimpath` | agent·hub **둘 다** `go1.27.4`, `-trimpath=true`, `CGO_ENABLED=0`, `GOARCH=arm64`, `GOOS=linux` ✅ |
| (4) 주입값 | `Version`·`GitSHA` | 바이너리 안에 `sha-4580f35`, `4580f35a331b79d4d7b8cd7219c804a838eb1977` 존재 ✅ |
| (5) Labels | — | `null` ✅ |

**P3+ · 이미지 실제 기동 (H6 아님. Kubernetes 없이 컨테이너로만)**

UTM이 꺼져 있어 H6를 할 수 없으므로, H6 Pod 명세와 같은 제약(`nonroot` 65532, `--read-only`, `--cap-drop ALL`, `no-new-privileges`)을 걸고 컨테이너로 기동해 봤다.

| 확인 | 결과 |
|---|---|
| 두 컨테이너 기동 | `Up`, 같은 이미지 |
| 두 컨테이너 `Image` | **동일** `sha256:3d86692e52ef…` (H6의 `imageID` 비교 상당) |
| hub 시작 로그 | `version sha-4580f35`, `git_sha 4580f35a…`, `go_version go1.27.4` |
| agent 시작 로그 | 같은 `version`·`git_sha`·`go_version` |
| Agent → Hub | Hub `/diag`에 `agent_id p-test-node`, `applied_total 3`; Agent `/diag` `hub.state connected` |
| `read-only` 루트 + nonroot | `ReadonlyRootfs=true`, `User=65532:65532`에서 정상 동작 |

이것은 H6를 대체하지 않는다. Kubernetes 스케줄링, downward API(`spec.nodeName`), Pod `securityContext`, 노드 이미지 캐시, 실제 Pod IP 경로는 검증되지 않았다.

**P 단계에서 나온, 사람이 판단할 사항 2건**

1. **블록 C의 Env 통과 기준 문구**: Task는 "Env에 `PATH`(distroless 기본)만"이라고 적었으나, 실제 distroless `static-debian12:nonroot`는 `PATH`와 **`SSL_CERT_FILE`** 두 개를 넣는다. 베이스 이미지와 우리 이미지의 `Config.Env`가 **완전히 동일**함을 확인했으므로 우리가 추가한 `ENV`는 없고 자격 증명도 없다. 기준 문구를 "distroless 기본값(`PATH`, `SSL_CERT_FILE`)만"으로 고칠지는 사람이 정한다(Task 수정이므로 Claude가 바꾸지 않았다).
2. **`# syntax=docker/dockerfile:1`이 digest 고정이 아니다.** 이번 빌드는 `sha256:4edf897a3ffa55b89f906fc8cc78afdb3f1834cc9c7083565e611a8a7d5fe99e`로 resolve됐다. ADR-010 D5는 베이스 이미지 digest 고정을 정했지만 Dockerfile frontend는 다루지 않는다. 빌드마다 다른 frontend가 올 수 있으므로 재현성·공급망 관점에서 고정 여부를 정할 가치가 있다. 새 기술 결정이라 ADR 사안으로 올리고 이 Task에서 바꾸지 않았다.

**P 단계 시점 미실행 (아래 `H1~H6`에서 2026-11-20 모두 실행 완료)**

| 단계 | P 단계 시점 상태 | 이후 결과 |
|---|---|---|
| H1\~H5 | 미실행 (머지 전) | 완료 (`sha-775323f`) |
| H6 | 미실행 (UTM 꺼짐) | 완료 (`t001-hub`, `t001-agent`) |
| AC8 "익명 Pull" | 미실행 | 충족 (H5) |
| AC8 "실행" | 미실행 | 충족 (H6) |

### H1\~H6 · 머지 후 공개 게시·익명 Pull·클러스터 실행 (2026-11-20, 사람 실행)

사람이 Mac과 `master-1` VM에서 H1\~H6를 실행하고 출력을 제출했다.

- **빌드 대상 커밋**: `775323f04050c8d9a42edf4e145d7263a404a74b` (`TAG=sha-775323f`). `H1`의 `git pull --ff-only` 시점에 TASK-003(PR #37, CI 워크플로·경계 테스트·`collector.Path`/`Result*` → `wire` 이동, 런타임 동작 변경 없음)이 `main`에 머지돼 있어 `775323f`에서 빌드·게시했다.
- H1의 `go mod verify` 출력은 사람이 붙여 준 로그에 포함되지 않았다(P1에서 `all modules verified`를 이미 확인했고 외부 의존성은 없다).

**H2 · 빌드 및 Docker Hub 공개 Push**

- 명령: `docker buildx build --platform linux/arm64 --build-arg GIT_SHA=$SHA -t docker.io/leeon3345/k3s-ha-observer:sha-775323f --push --progress=plain .` (`SHA=775323f04050c8d9a42edf4e145d7263a404a74b`)
- 결과:
  - 첫 시도는 Docker Hub에 `leeon3345/k3s-ha-observer` 저장소가 아직 없는 상태에서 `insufficient_scope: authorization failed`로 실패했다(`build exit=1`).
  - 같은 명령을 재실행하자 저장소 생성(`2026-11-20T14:02:26Z`, `is_private: false` 공개 저장소) 및 레이어·매니페스트 Push가 완료됐다(`build exit=0`).

**H3 · 레지스트리 플랫폼·digest·provenance**

| 항목 | 값 |
|---|---|
| 이미지 태그 | `docker.io/leeon3345/k3s-ha-observer:sha-775323f` |
| **OCI Image Index digest** | `sha256:4a19d3fc3e562f45787852388caafb56d6dec8b39a7282f123b2dd8caae40574` (`application/vnd.oci.image.index.v1+json`) |
| **`linux/arm64` manifest digest** | `sha256:f872441a21a6cf632c9c2df8cdcb7b4d9f79112b336fce3b800012898f6946fb` (`application/vnd.oci.image.manifest.v1+json`) |
| **attestation manifest digest** | `sha256:f5d88f3895060f57d57188c0e9ff8000c16bd352f0cb2febc788868586e293d9` (`Platform: unknown/unknown`, `vnd.docker.reference.type: attestation-manifest`, `vnd.docker.reference.digest: sha256:f872441a21a6cf632c9c2df8cdcb7b4d9f79112b336fce3b800012898f6946fb`) |
| 실행 가능한 플랫폼 | `linux/arm64` 하나만 있음 (AC8 "이미지 플랫폼" 충족) |
| Provenance (`source`·`revision`) | `"source": "docker/dockerfile:1"`, `"revision": "775323f04050c8d9a42edf4e145d7263a404a74b"`, `"source": "https://github.com/leeon3345/k3s-ha-observer.git"` (자격 증명 없음) |
| `grep -cE 'GIT_SHA\|build-arg'` | `0` (`mode=min`) |

**H4 · 게시된 이미지 블록 C 검사 (`REF=docker.io/leeon3345/k3s-ha-observer@sha256:4a19d3fc3e562f45787852388caafb56d6dec8b39a7282f123b2dd8caae40574`)**

| 블록 C 항목 | 결과 |
|---|---|
| (1) `docker image inspect` | `linux/arm64 user=nonroot:nonroot entrypoint=null cmd=null env=["PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin","SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt"]` |
| (1) `docker history` | 붙여 준 부분(`COPY /out/agent /out/hub /usr/local/bin/ # buildkit 13.2MB`와 distroless bazel 레이어 12개) 기준 비밀값·`GIT_SHA` 없음(상단 일부는 터미널 스크롤로 잘림) |
| (2) `docker cp` | `agent` 6.88MB, `hub` 6.29MB |
| (2) `comm -13 base.txt rootfs.txt` | `usr/local/`, `usr/local/bin/`, `usr/local/bin/agent`, `usr/local/bin/hub` |
| (2) CA 묶음·바이너리 확인 | `etc/ssl/certs/ca-certificates.crt`, `usr/local/bin/agent`, `usr/local/bin/hub` |
| (3) 줄 수·금지 패턴 | `1443 base.txt`, `1447 rootfs.txt`, `1440 layers.txt`, 금지 패턴 `rootfs.txt:0`, `layers.txt:0` |
| (4) `go version -m ./agent` | `go1.27.4`, `-trimpath=true`, `CGO_ENABLED=0`, `GOARCH=arm64`, `GOOS=linux` |
| (4) `go version -m ./hub` | `go1.27.4`, `-trimpath=true`, `CGO_ENABLED=0`, `GOARCH=arm64`, `GOOS=linux` |

**H5 · 익명 Pull**

- `docker logout`으로 `https://index.docker.io/v1/` 자격 증명을 지우고 로컬 `sha-775323f` 및 `@sha256:4a19d3fc…` 이미지를 삭제했다(P2 로컬 이미지 `k3s-ha-observer:pr-sha-4580f35`만 남음).
- 로그아웃 상태에서 `docker pull --platform linux/arm64 docker.io/leeon3345/k3s-ha-observer@sha256:4a19d3fc3e562f45787852388caafb56d6dec8b39a7282f123b2dd8caae40574` 성공(`exit=0`) 후 `docker login`으로 재로그인했다.

**H6 · 클러스터 실행 (`master-1` VM, `observer-dev`)**

- 첫 시도는 `observer-dev` Namespace가 없어 실패했고, Namespace 생성 뒤에는 이미지 `User`가 `"nonroot:nonroot"`(비숫자)이고 Pod에 `runAsNonRoot: true`만 지정돼 `CreateContainerConfigError`(`Error: container has runAsNonRoot and image has non-numeric user (nonroot), cannot verify user is non-root`)가 발생했다.
- 두 Pod의 `securityContext`에 `runAsUser: 65532`, `runAsGroup: 65532`를 추가해 재실행하자 `t001-hub`(`10.42.1.50`)와 `t001-agent`(`10.42.0.54`) 모두 `Ready`에 도달했다(위 H6 명세에도 반영).

시작 로그(발췌):

```json
{"time":"2026-11-20T14:23:34.72219422Z","level":"INFO","msg":"starting","component":"hub","version":"sha-775323f","git_sha":"775323f04050c8d9a42edf4e145d7263a404a74b","go_version":"go1.27.4","boot_id":"f798e3fa4b853b3eef5c8ba44a0016a5","config":{"agent_expiry":"1m0s","boot_takeover_after":"15s","listen_addr":":8080","log_level":"info","max_agents":"16","max_body_bytes":"65536","max_clock_skew":"30s","shutdown_timeout":"10s"}}
{"time":"2026-11-20T14:23:34.724033148Z","level":"INFO","msg":"listening","component":"hub","addr":"[::]:8080"}
{"time":"2026-11-20T14:23:47.875921333Z","level":"INFO","msg":"starting","component":"agent","version":"sha-775323f","git_sha":"775323f04050c8d9a42edf4e145d7263a404a74b","go_version":"go1.27.4","boot_id":"a39bb68c3eac25485183de81a5e1c8a5","config":{"hub_timeout":"3s","hub_url":"http://10.42.1.50:8080","interval":"5s","listen_addr":":8081","log_level":"info","node_name":"master-1","shutdown_timeout":"10s"}}
{"time":"2026-11-20T14:23:47.876718879Z","level":"INFO","msg":"listening","component":"agent","addr":"[::]:8081"}
```

`/diag` 응답 원문 (`hub`, `agent`):

```json
{"agents":[{"agent_id":"master-1","boot_id":"a39bb68c3eac25485183de81a5e1c8a5","boot_started_at":"2026-11-20T14:23:47.875880958Z","last_seq":5,"agent_version":"sha-775323f","last_recv_time":"2026-11-20T14:24:07.899370153Z","age_seconds":2.917541984}],"boot_id":"f798e3fa4b853b3eef5c8ba44a0016a5","component":"hub","config":{"agent_expiry":"1m0s","boot_takeover_after":"15s","listen_addr":":8080","log_level":"info","max_agents":"16","max_body_bytes":"65536","max_clock_skew":"30s","shutdown_timeout":"10s"},"counters":{"received_total":5,"applied_total":5,"stale_seq_total":0,"stale_boot_total":0,"rejected_total":0,"too_large_total":0,"unsupported_media_total":0,"malformed_total":0,"table_full_total":0,"evicted_total":0,"takeover_total":0,"shutting_down_total":0},"git_sha":"775323f04050c8d9a42edf4e145d7263a404a74b","go_version":"go1.27.4","started_at":"2026-11-20T14:23:34.72215972Z","version":"sha-775323f"}
```

```json
{"boot_id":"a39bb68c3eac25485183de81a5e1c8a5","component":"agent","config":{"hub_timeout":"3s","hub_url":"http://10.42.1.50:8080","interval":"5s","listen_addr":":8081","log_level":"info","node_name":"master-1","shutdown_timeout":"10s"},"git_sha":"775323f04050c8d9a42edf4e145d7263a404a74b","go_version":"go1.27.4","hub":{"state":"connected","last_attempt_at":"2026-11-20T14:24:07.883100278Z","last_success_at":"2026-11-20T14:24:07.883100278Z","last_seq":5,"last_result":"applied","not_applied_total":0,"consecutive_failures":0,"last_error_kind":"","last_error":""},"started_at":"2026-11-20T14:23:47.875880958Z","version":"sha-775323f"}
```

- `imageID` 비교:
  - `t001-hub`: `docker.io/leeon3345/k3s-ha-observer@sha256:4a19d3fc3e562f45787852388caafb56d6dec8b39a7282f123b2dd8caae40574`
  - `t001-agent`: `docker.io/leeon3345/k3s-ha-observer@sha256:4a19d3fc3e562f45787852388caafb56d6dec8b39a7282f123b2dd8caae40574`
  - 두 Pod의 `imageID`가 서로 같으며, **H3에서 기록한 OCI Image Index digest와 일치**한다.
- 확인 후 `kubectl -n observer-dev delete pod t001-hub t001-agent`로 테스트 Pod를 정리했다(`observer-dev` Namespace는 유지).

**AC8 최종 판정 요약 (P + H 통합)**

| 행 | 결과 | 근거 |
|---|---|---|
| Go 버전 | 충족 | `go.mod` `go 1.27`(A1), 빌더 `go1.27.4`(P2), 바이너리 `go1.27.4`(H4) |
| 바이너리 속성 | 충족 | `agent`·`hub` 모두 `CGO_ENABLED=0`, `GOARCH=arm64`, `-trimpath=true` (H4) |
| 이미지 플랫폼 | 충족 | 실행 가능한 플랫폼 `linux/arm64` 하나, 나머지는 `unknown/unknown` attestation (H3) |
| 이미지 내용 | 충족 | 베이스 대비 추가 파일 두 바이너리뿐, 금지 패턴 `rootfs.txt:0`·`layers.txt:0` (H4) |
| CA 묶음 | 충족 | `etc/ssl/certs/ca-certificates.crt` 존재 (H4) |
| 이미지 메타데이터 | 충족 | Env는 distroless 기본값(`PATH`, `SSL_CERT_FILE`)만, provenance `GIT_SHA|build-arg` `0` (H3·H4) |
| 익명 Pull | 충족 | `docker logout` 후 digest Pull `exit=0` (H5) |
| 실행 | 충족 | 두 Pod Ready, 로그·`/diag`의 `version`=`sha-775323f`·`git_sha`=`775323f0…`, Agent `hub.state=connected`, Hub `agents`에 `master-1`, 동일 `imageID` (H6) |

**P 단계에서 열어 두었던 판단 사항 2건 처리**

1. **블록 C의 Env 기준 문구**: 사람이 판단을 위임함에 따라, 베이스 이미지와 동일한 distroless 기본값(`PATH`, `SSL_CERT_FILE`)을 허용하도록 본 문서 블록 C 기준 문구를 보완했다.
2. **`# syntax=docker/dockerfile:1` digest 고정 여부**: 새 기술 결정(ADR 사안)이므로 이 문서 수정에 포함하지 않고 그대로 열어 둔다.

## Security Considerations

- 이미지·build-arg·ENV에 자격 증명 없음. build-arg는 `GIT_SHA` 하나이고 40자 hex로 검증한다(ADR-010 D5). provenance는 `mode=min`이라 build-arg 값이 들어가지 않으며, 들어가는 소스 저장소 주소에 자격 증명이 없는지 H3에서 확인한다.
- 진단 API는 허용 목록 요약만 출력한다. 진단 포트에 인증이 없으므로 비밀값을 내보내지 않는 것을 테스트로 고정한다. 전송 오류는 URL을 뺀 내부 오류만 노출한다.
- Hub `/diag`에 Agent가 보낸 문자열(`agent_id`, `agent_version`)이 그대로 나가므로 길이·문자를 제한한다. 미래 시각 제한과 `max-agents`로 현재 boot 선점과 메모리 고갈을 막는다. 클러스터 안 누구나 수신 경로에 POST할 수 있다는 점(인증·NetworkPolicy 없음)은 이 Task에서 해결하지 않는다(ADR-008·Playbook §8 이후).
- 테스트 Pod는 nonroot, 권한 상승 금지, capability 전부 제거, 읽기 전용 루트, SA 토큰 미마운트. 클러스터 권한 변경 없음.
- Docker Hub Push는 사람이 실행한다. AI는 클러스터·노드·레지스트리에 접근하지 않는다(Playbook §6.2, §7).

## 승인 전 확인할 질문

| # | 질문 | 권장안 | 이유 |
|---|---|---|---|
| Q1 | Heartbeat 스키마, 경로 `POST /v1/batches`, 응답 의미(200 = 수락, `result` = 반영 여부), 현재 boot 판정과 미래 시각 제한(30초)·교체(15초)·`max-agents`(16)·만료(60초)를 이대로 정해도 되는가? | **결정: 권장안대로 (2026-11-11, Human).** 이대로 | ADR-001 D3 필드에 `boot_started_at`(현재 boot 판정)과 `agent_version`(버전 공존 확인)만 더했다. 샘플 없는 배치는 `samples` 키를 생략하고, TASK-002가 같은 버전에 필드를 추가한다. 200을 반영 여부와 분리해야 TASK-002 Ack 의미(ADR-001 D3)와 맞는다 |
| Q2 | 클라우드 작업 공간에서 go1.27.4를 어떻게 확보하는가? `proxy.golang.org`가 막혀 있다 | **결정: (a) `proxy.golang.org` 허용 (2026-11-11, Human).** 사람이 claude.ai 설정에서 허용한다. 2026-11-11 PR #18 머지 직후 확인 시점에는 아직 막혀 있었다(A0에서 다시 확인). 허용되지 않으면 (b)로 가기 전에 사람에게 다시 묻는다. (a) 사람이 claude.ai 설정(Capabilities)에서 `proxy.golang.org` 허용 → `GOTOOLCHAIN=go1.27.4`로 공식 배포본 사용. 안 되면 (b) GitHub `go1.27.4` 태그(커밋 `7b2881024c95a11ddb86663a616340aa3a88b67f`, `git ls-remote`로 확인) 소스를 작업 공간의 go1.24.7로 부트스트랩 빌드 | (b)의 `go version`은 go1.27.4지만 공식 배포 바이너리와 같은 파일은 아니므로 증거에 "소스 빌드"로 구분해 적는다. go1.24 계열로 부트스트랩할 수 있다는 점은 외부 검토 의견과 같지만 작업 공간에서 공식 문서를 열 수 없어, A0의 빌드 성공으로 확인한다. (c) go1.24.7로 테스트하는 방법은 `go 1.27` 지시어 때문에 쓸 수 없다. "Go 버전" 행의 최종 증거는 빌더 로그(P2·H2)다 |
| Q3 | H0 출력 전체를 줄 수 있는가? | **받음 (2026-11-11, Human 실행).** 결과는 "Evidence" 절, Dockerfile 요지에 index digest 고정 | 작업 공간에서 Docker Hub·gcr.io에 접근할 수 없어 AI가 태그 존재(ADR-010 가정), 플랫폼, digest를 확인할 수 없다 |
| Q4 | **go1.27.4**(2026-11-10, 표준 라이브러리·툴체인 보안 수정 릴리스. 수정 목록은 [Go 릴리스 기록](https://go.dev/doc/devel/release) 참고)를 첫 공개 이미지 전에 반영하는가? | **결정·반영 완료 (2026-11-11, Human).** ADR-010 D1·Verification("Go 버전", "이미지 플랫폼")과 CLAUDE.md 개정을 PR #16(머지 커밋 `a078d7b`)으로 머지했고, 이 문서의 버전 표기를 1.27.4로 맞췄다 | 이 프로젝트는 `net/http` 서버를 공개 이미지로 내보내므로, 알려진 보안 수정이 빠진 툴체인으로 첫 이미지를 만들 이유가 작다. `go.mod`는 `go 1.27` 그대로라 코드 영향은 없다. 다만 Task만 바꾸면 Accepted ADR과 어긋나므로 ADR·정책 문서를 먼저 고친다. 이 세션은 ADR·CLAUDE.md를 고치지 않으며, 사람이 지시하면 별도 브랜치로 진행한다 |
| Q5 | 사람 검증을 머지 전(P: 로컬 빌드·검사)과 머지 후(H: 공개 Push·Pull·실행)로 나누고, 구현 PR의 머지 승인을 Push 승인과 따로 받는가? | **결정: 권장안대로 (2026-11-11, Human).** 나눈다 | 머지 후에만 검증하면 Dockerfile과 이미지 구성이 검증 없이 `main`에 들어간다. P 단계는 공개 게시 없이 Mac에서만 하므로 외부 영향이 없다 |
| Q6 | 인증 없는 수신 경로의 남는 위험(위 "남는 위험": 공격이 계속되는 동안 boot 선점·장애 은폐·표 점유가 지속)을 수용하는가? | **결정: 권장안대로 (2026-11-11, Human).** **수용하되 범위를 제한한다.** 조건: 사람 한 명이 쓰는 신뢰된 클러스터(현재 UTM 3노드)에서만, 수 분짜리 테스트로 실행한다(Namespace는 격리 수단이 아님). 이 Task 결과물은 `observer-dev` 테스트 Pod로만 실행하고, `observer-system` 배포와 E1\~E5 실험 전에 송신자 확인(인증·NetworkPolicy) Task를 둔다 | 인증 방식은 ADR-008(권한)·Playbook §8(NetworkPolicy)과 함께 정해야 하는 새 기술 결정이라 이 Task에서 정하지 않는다. 테스트 Pod는 수 분만 띄우고 지우므로 노출 시간이 짧다 |

부가 설계 판단(질문은 아니지만 검토 바람)

- `Version`은 `sha-<7자리>`로 `GIT_SHA`에서 만든다. 별도 `VERSION` build-arg를 두면 ADR-010 Verification "build-arg는 `GIT_SHA`뿐"과 어긋나기 때문이다. 대신 버전 값이 SHA와 겹친다. 이미지 태그와 같은 문자열이라 로그에서 이미지와 바로 맞춰 볼 수 있다는 장점이 있다.
- Agent readiness를 Hub 연결과 분리했다(위 "HTTP"). Hub 장애 시 Agent가 재시작되거나 NotReady가 되지 않게 하려는 것이다.
- ADR-001 D1 panic middleware는 이 Task에 넣지 않았다. 보호할 공유 상태 임계 구역이 아직 없어서, 지금 넣으면 형식만 있는 코드가 된다.
- buildx attestation은 기본값(provenance `mode=min`, SBOM 없음)을 쓴다(H2 메모). SBOM이 필요하면 `--sbom=true`를 더하면 되지만, 스캐너 이미지 Pull과 빌드 시간이 늘어 이 Task에는 넣지 않는다.

## 검토 반영 기록

2026-11-11 외부 리뷰(Codex) 지적을 검증한 결과다.

| 지적 | 판정 | 근거·조치 |
|---|---|---|
| Dockerfile에 `mkdir -p /out` 필요 | 반영 안 함 | `go build -o`는 없는 상위 디렉터리를 만든다. 작업 공간에서 `go build -o /tmp/obt/out/nested/agent .` 실행 결과 종료 코드 0, 파일 생성 확인 |
| H4 파일 목록이 `blobs/`만 가정 | 반영 | 블록 C: `docker export`로 최종 파일시스템을 베이스와 비교하고, `docker save` 레이어 목록은 archive 형식과 무관하게 모든 파일을 연다 |
| H2 `pipestatus`가 `grep` 상태를 읽음 | 반영 | `set -o pipefail` 후 파이프라인 직후 `$?` 저장 |
| H0 `head -5`가 플랫폼을 잘라냄 | 반영 | 출력 전체를 받는다 |
| 머지 전 검증 단계 필요, 공개 Push 승인 범위 명시 | 반영 | P1\~P3 추가, 구현 PR은 머지 승인을 따로 받음, Docker Hub Push는 사람이 실행 |
| Q1: `samples` 표현, `agent_time` 용도, boot 전환 규칙 | 반영 | `samples` 생략 규칙, `agent_time`은 진단용, `boot_started_at`과 현재 boot 판정 표 |
| Q3: index digest와 arm64 digest 구분 | 반영 | H0·H3·Expected Evidence |
| Q4: 1.27.4를 첫 공개 이미지 전에 반영, ADR 먼저 | 반영 | 권장안 변경(이전 권장: 1.27.3으로 진행 후 상향) |
| Q5: 머지 전 기본 검증 | 반영 | 위 P 단계 |
| `agent_version` 제한, 오류 원문 노출 | 반영 | 길이·문자 제한. 오류는 URL 뺀 내부 오류만(작업 공간에서 `*url.Error`가 query를 그대로 남기는 것을 확인) |
| Agent 요청 직렬화 조건 명시 | 반영 | "Agent 전송 순서" |
| ADR-010이 저장소에서 `Proposed`로 보임 | 사실 아님 | `main`(`02ce441`)과 이 브랜치의 ADR-010은 `Accepted (2026-11-10, Human)`(커밋 `48b4232`). 리뷰에 쓴 로컬 사본이 그 이전 상태로 보인다 |
| (추가) buildx attestation | 2차 리뷰로 되돌림 | 1차에서 `--provenance=false --sbom=false`를 넣었으나 아래 2차 지적이 맞아 제거 |

2026-11-11 2차 외부 리뷰

| 지적 | 판정 | 근거·조치 |
|---|---|---|
| 200이 "반영"인지 "수신"인지 모호. stale 응답에도 Agent가 `connected` | 반영 | 200 = 수락, 본문 `result`로 반영 여부. Agent `not_applied` 상태 추가, `last_success_at`은 `applied`만. 테스트 추가 |
| 미래 `boot_started_at`으로 현재 boot 선점 가능 | 반영 | `recv_time + 30초` 초과 400(`agent_time`도), `boot_started_at` ≤ `agent_time`. 선점 거부 테스트. 남는 위험(인증 없음)을 명시 |
| 메모리 항목 상한 | 반영 | `agent_id`당 현재 boot 한 항목(원래 설계), 전체 `max-agents` 16, 초과 503 |
| 현재 boot 판정 표 오타("같거나 이름") | 반영 | "같거나 이른"으로 수정 |
| Q2 A0 기록 항목 | 반영 | 부트스트랩 버전·소스 커밋 기록 |
| Q4 "보안 수정 12건" 숫자 | 반영 | 숫자는 보안 사전 공지(CVE 12개)에서 왔고 공식 릴리스 기록과 대조하지 못했다(작업 공간에서 go.dev 접근 불가). 숫자를 빼고 릴리스 기록 링크로 대체 |
| attestation을 끄지 말고 판정 기준을 "실행 가능한 플랫폼"으로 | 반영 | Docker 문서로 확인: provenance 기본 `mode=min`은 build-arg 값을 넣지 않음, attestation manifest는 `unknown/unknown`·`attestation-manifest` 주석으로 실행 대상 아님. 플래그 제거, AC8 판정 문구 명시, H3에 provenance 검사 추가. ADR-010 문구 정리는 Q4 개정에 포함. SBOM은 기본값(끔) 유지 |
| H6 `imageID`가 arm64 manifest digest일 수 있음 | 반영 | 두 Pod `imageID`끼리 비교, H3의 어느 digest와 같은지 따로 기록 |

2026-11-11 3차 외부 리뷰

| 지적 | 판정 | 근거·조치 |
|---|---|---|
| 미래 시각 제한이 선점을 30초 안에 끝내지 않음. `max-agents`도 점유 가능 | 반영(이전 문구가 틀림) | 허용 범위 안의 `recv_time + 30초`로 선점하면 항목이 만료되지 않아 계속 유지된다. "최대 30초" 문구를 바로잡고, 교체(15초)·만료(60초) 규칙으로 공격 중지 뒤 회복을 보장했다. 공격 중 지속되는 위험은 Q6에서 명시적으로 수용 여부를 정하고, 권장안은 `observer-dev` 테스트 Pod 한정 |
| Q4 선행 조건이 본문에 반영되지 않음 | 반영 | 본문 `1.27.3`은 Accepted ADR-010을 따른 의도된 값이다. Task만 먼저 바꾸면 ADR과 어긋나므로, 문서 머리에 "ADR-010·CLAUDE.md 개정 PR 머지 → 이 문서 버전 표기 정합화 → `APPROVED`" 순서를 선행 조건으로 명시했다. 개정 PR 자체는 이 Task 범위 밖이라 사람 지시를 받아 별도 브랜치로 진행한다 |
| 종료 중 수신 API 503 테스트 | 반영 | AC6, A3에 Hub `POST /v1/batches` 503 추가 |

2026-11-11 4차 외부 리뷰(Q 권고)

| 지적 | 판정 | 근거·조치 |
|---|---|---|
| Q2·H0·본문에 1.27.3이 남음 | 이미 반영됨 | 리뷰에 쓴 첨부본이 PR #17 이전 판이다. `main`(`298705b`)에서는 A0·H0·Dockerfile·AC8·Q2가 모두 1.27.4이고, 선행 ADR-010·CLAUDE.md 개정은 PR #16으로 머지됨 |
| Q6: Namespace만으로는 격리가 안 됨, 신뢰된 단일 사용자 클러스터에서만 | 반영 | "남는 위험"과 Q6 권장안에 조건 추가 |
| Q1·Q5·Q6 권장안 동의, Q2 공식 툴체인 우선, Q3 H0 결과 필요 | 참고 | 검토 의견이며 사람 결정은 아니다. 결정은 사람이 내리고, 그때 이 문서의 질문 표에 기록한다 |
