# TASK-001: Go 모듈·바이너리 골격과 빌드·이미지 경로 1회 통과

- Status: DRAFT
- Related ADR: [ADR-001](../../decisions/ADR-001-observer-architecture.md) D1·D2·D3 (Accepted), [ADR-010](../../decisions/ADR-010-go-build-image.md) 전체 (Accepted), [adr-010-review-log.md](../../architecture/adr-010-review-log.md) DR-6
- Date: 2026-11-11
- Branch: `task/001-go-skeleton`

> `APPROVED` 전에는 Go 코드, `go.mod`, 패키지 구조를 만들지 않는다(Playbook §4). 이 문서는 설계 초안이다.
> 맨 아래 **"승인 전 확인할 질문"**(Q1~Q5)에 답이 나와야 `APPROVED`로 넘길 수 있다.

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
  "go_version": "go1.27.3",
  "started_at": "2026-11-11T03:00:00Z",
  "boot_id": "4f0c…(32 hex)",
  "config": {"node_name": "master-1", "hub_url": "http://hub:8080", "interval": "5s", "hub_timeout": "3s",
             "listen_addr": ":8081", "log_level": "info", "shutdown_timeout": "10s"},
  "hub": {"state": "connected", "last_attempt_at": "…", "last_success_at": "…", "last_seq": 42,
          "consecutive_failures": 0, "last_error_kind": "", "last_error": ""}
}
```

- `hub.state`: `unknown`(아직 시도 전) / `connected`(마지막 시도 성공) / `disconnected`(재시도 가능 실패) / `rejected`(4xx).
- `last_error_kind`: `dns` / `connect` / `timeout` / `http_status` / `other`. DNS 실패를 따로 분류한다(ADR-001 D3 "DNS 원인의 전송 실패는 별도 원인으로 기록").
- Hub `/diag`는 같은 공통 필드에 `agents`(Agent별 `agent_id`, `boot_id`, `last_seq`, `agent_version`, `last_recv_time`, `age_seconds`)와 수신·거부 카운터를 더한다.

### Heartbeat (Q1에서 확인)

`POST /v1/batches`, `Content-Type: application/json`

```json
{
  "schema_version": 1,
  "agent_id": "master-1",
  "boot_id": "4f0c2a…(32 hex)",
  "seq": 42,
  "agent_time": "2026-11-11T03:00:05.123456789Z",
  "agent_version": "sha-02ce441"
}
```

| 필드 | 근거 | 규칙 |
|---|---|---|
| `schema_version` | ADR-001 D3 "스키마" | `1`만 받는다. 다르면 400(미지원 버전) |
| `agent_id` | ADR-001 D3 | 빈 값 400 |
| `boot_id` | ADR-001 D3 | 프로세스 시작마다 `crypto/rand` 16바이트 → 32자 hex. 형식 위반 400 |
| `seq` | ADR-001 D3 | boot 안에서 1부터 증가. 0이면 400 |
| `agent_time` | ADR-001 D3 | RFC 3339. 빈 값 400 |
| `agent_version` | ADR-001 D2 트레이드오프(롤링 중 버전 공존) | 선택 필드. Hub `/diag`에서 노드별 버전 확인용 |

- **별도 Heartbeat 경로를 만들지 않고 배치 경로를 그대로 쓴다.** ADR-001 D3이 "전송 자체가 Heartbeat"로 정했으므로, 샘플 없는 배치가 곧 Heartbeat다. TASK-002는 같은 경로·같은 버전에 `samples` 필드를 **추가**한다(같은 버전 안 필드 추가 허용, ADR-001 D3). 경로를 둘로 만들면 나중에 Heartbeat 판정 기준이 둘이 된다.
- 모르는 필드는 무시한다(`DisallowUnknownFields`를 쓰지 않음, ADR-001 D3).
- 응답: 200 `{"status":"ok"}` — Hub 메모리 표에 반영한 뒤 반환. 의미는 "현재 Hub 프로세스가 수락함"뿐이다(ADR-001 D3 메모리 저장소 문구와 같음). 400 검증 실패, 413 크기 초과, 415 Content-Type 오류, 503 종료 중.
- 같은 `(agent_id, boot_id)`에서 `seq`가 마지막 값 이하면 200을 주되 현재 상태를 바꾸지 않는다(ADR-001 D3 `lastAppliedSeq`의 최소 형태). 중복 판정·이력 저장은 하지 않는다(TASK-002/ADR-007).
- Agent는 이 Task에서 **재시도하지 않는다**. 실패하면 상태만 갱신하고 다음 주기에 새 `seq`로 보낸다. 그래서 이 Task의 seq 공백은 유실 지표로 쓰지 않는다(유실 집계는 TASK-002).

## 이미지 빌드

`Dockerfile` (요지, digest는 Q3에서 사람이 준 값으로 채운다)

```dockerfile
# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.27.3-<배포판>@sha256:<digest> AS build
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

FROM gcr.io/distroless/static-debian12:nonroot@sha256:<digest>
COPY --from=build /out/agent /out/hub /usr/local/bin/
USER nonroot:nonroot
```

- `GIT_SHA`는 40자 hex만 받는다. 비어 있거나 다른 값이면 빌드가 실패한다. "SHA 없는 이미지"와 "build-arg에 다른 값이 섞이는 것"을 함께 막는다.
- `GOTOOLCHAIN=local`: 빌더가 다른 툴체인을 내려받지 않게 해서, 빌드 버전이 빌더 이미지의 `go1.27.3`과 같음을 보장한다.
- `ENTRYPOINT`는 두지 않는다. Manifest `command: [agent]`/`[hub]`로 고른다(ADR-001 D2). distroless의 `PATH`에 `/usr/local/bin`이 있다.
- 최종 스테이지에는 `RUN`이 없으므로 arm64 대상이라도 QEMU가 필요 없다.
- 빌더 배포판은 Q3에서 실제로 있는 태그로 정한다. 둘 다 있으면 `-bookworm`(최종 이미지 debian12와 표기 일치. 정적 바이너리라 동작 차이는 없음).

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
| AC4 | 설정 요약에 비밀값이 없음: URL userinfo·query 가림, 표에 없는 비밀 환경 변수 미출력(테스트) | AI |
| AC5 | Agent가 Hub에 Heartbeat를 보내고 Agent `/diag`의 `hub.state=connected`, `last_success_at` 갱신. Hub 중단 시 `disconnected`와 오류 원인이 보임(테스트) | AI |
| AC6 | SIGTERM 시 readiness 503 → 종료 코드 0, 제한 시간 안 종료(테스트) | AI |
| AC7 | Heartbeat 검증: 400·413·415·503과 오래된 seq 미반영(테스트) | AI |
| AC8 | ADR-010 Verification 행별 결과 (아래 표) | 행마다 다름 |

AC8 — ADR-010 Verification 대응

| 행 | 통과 기준 (ADR-010) | 판정 주체 | 근거 단계 |
|---|---|---|---|
| Go 버전 | 빌더 `go1.27.3`, `go.mod` `go 1.27` | 사람(빌더 로그), AI(`go.mod`) | H2, A1 |
| 바이너리 속성 | `CGO_ENABLED=0`, `GOARCH=arm64`, `-trimpath` | AI(작업 공간), 사람(이미지에서 꺼낸 바이너리) | A4, H4 |
| 이미지 플랫폼 | `linux/arm64`만 있음 | 사람 | H3 |
| 이미지 내용 | 바이너리 2개와 distroless 기본 파일뿐. `.go`·`.git`·`.env`·`*.key` 없음 | 사람 | H4 |
| CA 묶음 | `/etc/ssl/certs/ca-certificates.crt` 있음 | 사람 | H4 |
| 이미지 메타데이터 | 자격 증명·토큰 없음. build-arg는 `GIT_SHA`뿐 | 사람 | H5 |
| 익명 Pull | 로그아웃 상태 `docker pull --platform linux/arm64 …@sha256:<digest>` 성공 | 사람 | H6 |
| 실행 | 테스트 Pod 2개(`[agent]`, `[hub]`), 같은 digest, 둘 다 기동해 버전(SHA)을 로그와 진단 API에 출력 | 사람 | H7 |

사람이 실행하는 행은 사람이 준 출력으로만 판정한다. 받지 못한 행은 "미실행"으로 남긴다.

## Test Plan

### A. AI가 실행 (클라우드 작업 공간, linux/amd64)

| 단계 | 내용 |
|---|---|
| A0 | **툴체인 확보**: `go version`이 `go1.27.3`인지 확인. 현재 작업 공간은 go1.24.7이고 `proxy.golang.org`가 막혀 있다(2026-11-11 확인, egress 403). 확보 방법은 Q2 |
| A1 | `go mod edit -json`으로 `Module.Path`·`Go: "1.27"`·`Toolchain` 없음 확인 |
| A2 | `gofmt -l .`, `go vet ./...`, `go test ./...`, `go test -race ./...` (race는 작업 공간 기본 CGO·gcc로 실행) |
| A3 | 단위 테스트 범위: `config`(기본값·env·플래그 우선순위·검증 실패·Summary 가림), `wire`(검증 표 테스트), `collector`(200/400/413/415/503, 오래된 seq 미반영, 병렬 POST를 `-race`로), `agent`(httptest 서버로 성공·500·연결 실패, `*net.DNSError` 분류, seq 증가, boot_id 형식), `diag`(healthz/readyz 전환, diag JSON), `cmd/*`의 `run`(context 취소 → 제한 시간 안 nil 반환, 종료 중 readyz 503) |
| A4 | `GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X …Version=sha-test123 -X …GitSHA=<40 hex>"` 후 `go version -m`으로 속성 확인 |
| A5 | 작업 공간용(amd64) 바이너리로 Hub·Agent를 실제로 띄워 `curl /diag`, `/readyz`, SIGTERM 후 종료 코드 확인(AC3·AC5·AC6 실행 증거) |

작업 공간에는 Docker 데몬이 없고 Docker Hub·gcr.io에 접근할 수 없다(2026-11-11 확인). Dockerfile은 사람 빌드(H2)로만 검증된다.
Linux 전용 코드가 없으므로 arm64에서 따로 테스트하지 않는다(CLAUDE.md "빌드 태그" 규칙 해당 없음).

### H. 사람이 실행

빌드는 **머지 후 `main`의 머지 커밋**에서 한다(Q5). 작업 트리가 깨끗해야 SHA가 이미지 내용을 뜻한다.

**H0 · Mac 터미널 — digest 확보 (구현 전, Q3)**

```bash
docker buildx imagetools inspect golang:1.27.3-bookworm | head -5
docker buildx imagetools inspect golang:1.27.3-trixie   | head -5
docker buildx imagetools inspect gcr.io/distroless/static-debian12:nonroot | head -5
```

- 각 출력의 `Name`과 `Digest`(index digest) 줄, 그리고 `linux/arm64`·`linux/amd64` 플랫폼이 있는지를 알려 준다. 태그가 없으면 오류 메시지 그대로.

**H1 · Mac 터미널 — 준비**

```bash
cd ~/Desktop/분산시스템/k3s-ha-observer
git checkout main && git pull --ff-only && git status --short   # 출력이 비어 있어야 함
go version                                                       # go1.27.3
go mod verify                                                    # ADR-010 라이브러리 정책
```

**H2 · Mac 터미널 — 빌드·Push**

```bash
SHA=$(git rev-parse HEAD); TAG=sha-${SHA:0:7}; IMG=docker.io/leeon3345/k3s-ha-observer
docker buildx build --platform linux/arm64 --build-arg GIT_SHA=$SHA \
  -t $IMG:$TAG --push --progress=plain . 2>&1 | tee /tmp/t001-build.log
grep -E 'go version go|naming to|pushing manifest|writing image' /tmp/t001-build.log
echo "exit=${pipestatus[1]}"
```

**H3 · Mac 터미널 — 플랫폼·digest**

```bash
docker buildx imagetools inspect $IMG:$TAG
```

**H4 · Mac 터미널 — 이미지 내용·CA·바이너리 속성**

```bash
DIGEST=<H3의 Digest>
docker pull --platform linux/arm64 $IMG@$DIGEST
mkdir -p /tmp/t001 && docker save $IMG:$TAG -o /tmp/t001/img.tar      # digest 참조 save는 Docker 버전에 따라 실패할 수 있어 tag 사용
cd /tmp/t001 && tar -xf img.tar && for l in $(find blobs -type f); do tar -tf "$l" 2>/dev/null; done | sort -u > files.txt
grep -E 'usr/local/bin/(agent|hub)$|etc/ssl/certs/ca-certificates.crt' files.txt
grep -Ec '\.go$|\.git/|\.env|\.key$|\.pem$|kubeconfig' files.txt     # 0이어야 함
CID=$(docker create --platform linux/arm64 $IMG@$DIGEST agent) && docker cp $CID:/usr/local/bin/agent ./agent && docker rm $CID
go version -m ./agent | grep -E 'go1|CGO_ENABLED|GOARCH|trimpath'
```

**H5 · Mac 터미널 — 메타데이터**

```bash
docker history --no-trunc $IMG@$DIGEST
docker image inspect $IMG@$DIGEST --format '{{json .Config.Env}} {{json .Config.User}}'
```

- 비밀값이 보이면 출력 대신 "비밀값 보임 — 어느 줄"만 알려 준다.

**H6 · Mac 터미널 — 익명 Pull**

```bash
docker logout
docker rmi $IMG:$TAG; docker rmi $IMG@$DIGEST 2>/dev/null; docker images --digests | grep k3s-ha-observer   # 남은 것 없어야 함
docker pull --platform linux/arm64 $IMG@$DIGEST; echo "exit=$?"
docker login    # 끝나고 다시 로그인
```

**H7 · master-1 VM 셸 — 실행 (테스트 Pod 2개, `observer-dev`)**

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
  securityContext: {runAsNonRoot: true, seccompProfile: {type: RuntimeDefault}}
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

- 통과: 두 Pod 모두 Ready, 두 로그의 시작 줄에 `version`·`git_sha`, 두 `/diag`에 같은 SHA, Agent `hub.state=connected`, Hub `agents`에 해당 노드, `imageID`가 같은 digest.

## Expected Evidence

- AI 단계: 명령, 종료 코드, 실제 출력 발췌(A0~A5). `go version -m` 출력. `/diag` 응답 원문.
- 사람 단계: H0~H7에서 사람이 준 출력 그대로. 이미지 tag와 index digest. 받지 못한 단계는 "미실행".
- 사람 결과는 머지 후 이 문서의 "Evidence" 절에 별도 Commit으로 기록한다(새 Push 승인 필요, Playbook §5).
- `DONE`은 사람이 이 증거를 검토한 뒤 결정한다(Playbook §4).

## Security Considerations

- 이미지·build-arg·ENV에 자격 증명 없음. build-arg는 `GIT_SHA` 하나이고 40자 hex로 검증한다(ADR-010 D5).
- 진단 API는 허용 목록 요약만 출력한다. 진단 포트에 인증이 없으므로 비밀값을 절대 내보내지 않는 것을 테스트로 고정한다.
- 테스트 Pod는 nonroot, 권한 상승 금지, capability 전부 제거, 읽기 전용 루트, SA 토큰 미마운트. 클러스터 권한 변경 없음.
- AI는 클러스터·노드에 접근하지 않는다. H7은 사람이 실행한다(Playbook §7).

## 승인 전 확인할 질문

| # | 질문 | 권장안 | 이유 |
|---|---|---|---|
| Q1 | Heartbeat 스키마(위 "Heartbeat")와 경로 `POST /v1/batches`를 이대로 정해도 되는가? | 이대로 | ADR-001 D3 필드만 쓰고 `agent_version` 하나만 더했다. 배치 경로를 Heartbeat로 같이 써서 TASK-002가 필드 추가만 하면 된다 |
| Q2 | 클라우드 작업 공간에서 go1.27.3을 어떻게 확보하는가? `proxy.golang.org`가 막혀 있다 | (a) 사람이 claude.ai 설정(Capabilities)에서 `proxy.golang.org` 허용 → `GOTOOLCHAIN=go1.27.3`로 공식 배포본 사용. 안 되면 (b) GitHub의 `go1.27.3` 태그 소스를 작업 공간의 go1.24.7로 부트스트랩 빌드(`go version`은 go1.27.3이지만 공식 배포 바이너리와 같은 파일은 아님. 부트스트랩 버전 요건은 **가정**이라 A0에서 확인) | (c) go1.24.7로 테스트하는 방법은 `go 1.27` 지시어 때문에 쓸 수 없다. 어느 쪽이든 "Go 버전" 행의 최종 증거는 빌더 이미지 로그(H2)다 |
| Q3 | 빌더 태그와 digest: H0 출력을 줄 수 있는가? | H0 실행 후 digest 전달 | 작업 공간에서 Docker Hub·gcr.io에 접근할 수 없어 AI가 태그 존재(ADR-010 가정)와 digest를 확인할 수 없다 |
| Q4 | **go1.27.4**(2026-11-10, 표준 라이브러리·툴체인 보안 수정 12건 사전 공지)를 반영하는가? | TASK-001은 Accepted된 go1.27.3으로 진행하고, 상향은 별도 `docs/` 브랜치에서 ADR-010 D1·Verification과 CLAUDE.md 값을 고친 뒤 빌더 태그·digest만 바꾼다 | `go.mod`는 `go 1.27` 그대로라 코드에는 영향이 없다. 지금 바꾸면 Accepted ADR과 정책 문서가 같이 바뀌어야 해서 이 Task 범위를 넘는다. 다만 공개 이미지라 상향을 오래 미루지 않는 것이 좋다 |
| Q5 | 사람 검증(H2~H7)을 머지 후 `main`에서 하는가? | 머지 후 `main` 머지 커밋에서 빌드 | Push 승인 한 번이 Push·PR·머지를 포함하므로(Playbook §5) 머지 전 빌드 단계가 없다. 결과는 별도 Commit으로 이 문서에 기록하고, 실패하면 같은 Task 브랜치 이름으로 고친다 |

부가 설계 판단(질문은 아니지만 검토 바람)

- `Version`은 `sha-<7자리>`로 `GIT_SHA`에서 만든다. 별도 `VERSION` build-arg를 두면 ADR-010 Verification "build-arg는 `GIT_SHA`뿐"과 어긋나기 때문이다. 대신 버전 값이 SHA와 겹친다. 이미지 태그와 같은 문자열이라 로그에서 이미지와 바로 맞춰 볼 수 있다는 장점이 있다.
- Agent readiness를 Hub 연결과 분리했다(위 "HTTP"). Hub 장애 시 Agent가 재시작되거나 NotReady가 되지 않게 하려는 것이다.
- ADR-001 D1 panic middleware는 이 Task에 넣지 않았다. 보호할 공유 상태 임계 구역이 아직 없어서, 지금 넣으면 형식만 있는 코드가 된다.
