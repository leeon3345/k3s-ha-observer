# TASK-012: 통합 — Agent·Hub `main` 연결, 리스너 분리, 인증 켜기, 배포 이미지

- Status: DONE (2026-11-22, Human)
- Related ADR: [ADR-001](../../decisions/ADR-001-observer-architecture.md) D1·D2·D3 (Accepted), [ADR-002](../../decisions/ADR-002-probe-strategy.md) D4·D5 (Accepted), [ADR-005](../../decisions/ADR-005-heartbeat-node-failure.md) D1 (Accepted), [ADR-006](../../decisions/ADR-006-detection-engine.md) D1 (Accepted), [ADR-007](../../decisions/ADR-007-storage-durability.md) D1·D4·U1 (Accepted), [ADR-008](../../decisions/ADR-008-permissions-isolation.md) D4·D5 (Accepted), [ADR-009](../../decisions/ADR-009-dashboard.md) D3·D5 (Accepted), [ADR-010](../../decisions/ADR-010-go-build-image.md) D3~D5 (Accepted)
- Date: 2026-11-22
- Branch: `task/012-integration`
- 선행: 묶음 2(TASK-002·005~010) 머지. 2026-11-22 모두 머지됨
- 후행: TASK-015(DB 저장·재시작 복구)는 이 Task가 만든 Hub 배선 위에 붙는다. E1~E4 실험(TASK-013 절차)은 이 Task 머지 뒤 시작할 수 있다
- 패키지: `cmd/agent`, `cmd/hub`, `internal/config`, 새 `internal/hub`(Q1), `internal/collector`(배치 전달 훅만, Q2), `internal/api`(노드 Network I/O 필드만, Scope 5), `internal/archtest`(경계 표 한 줄), `deploy/40`·`50`(이미지 digest만)
- 분할 (사람 결정 2026-11-22): 원래 예약한 TASK-012의 "Incident·K4 DB 저장·재시작 복구"는 TASK-015로 뗐다. 이 Task에서 Hub는 메모리 저장소만 쓰고 `storage degraded`로 보고한다(ADR-007 U1, "제공자를 고르지 못할 때"와 같은 동작)

> `APPROVED` 전에는 구현하지 않는다(Playbook §4).

## Objective

묶음 2에서 패키지별로 만든 부품을 두 바이너리에 연결해 클러스터에서 실제로 돌게 한다. 이 Task가 끝나면 Agent 3개가 Probe·메트릭을 Hub로 보내고, Hub가 인증·대상 목록·탐지·대시보드를 메모리만으로 제공한다. 그 상태에서 E1~E4 실험과 묶음 2가 미뤄 둔 사람 검증을 시작할 수 있다.

## Scope / Out of Scope

### Scope

1. **Agent 연결** (`cmd/agent/main.go`)
   - `metrics.New` → `Run(ctx)`, `probe.New` → `RunBusiness(ctx)`를 goroutine으로 띄우고, `agent.Options`에 `Round: prober.Round`, `Business: prober.TakeBusiness`, `Metrics: collector.Latest`를 넘긴다. 업무 호출 실행기의 대상은 `sender.Targets`로 준다(TASK-006 함수 계약).
   - 환경변수(`internal/config`에 추가): `OBSERVER_HUB_TOKEN_FILE`(→ `TokenPath`), `OBSERVER_HOST_IP`(kubelet 주소, TASK-005), `OBSERVER_BUFFER_CAPACITY`(기본 12). **`MaxBodyBytes`는 Hub와 같은 `OBSERVER_MAX_BODY_BYTES`에서 읽는다**(TASK-002 넘긴 조건). 이름은 deploy `50`에 이미 있는 것을 그대로 쓰고, 없는 것만 deploy에 더한다.
   - 종료: SIGTERM이면 ctx 취소 → 세 goroutine과 Sender가 끝난 뒤 반환.
2. **Hub 연결** (`cmd/hub/main.go` → `internal/hub`, Q1)
   - **인증 켜기**: `AuthDisabled`를 지우고 `auth.New`로 만든 검증기를 Collector에 넘긴다. 검증기가 만들어지지 않으면(설정 오류) 시작하지 않는다. `/diag`의 `auth.enabled`가 `true`가 된다(TASK-008 남는 일, ADR-008 D5).
   - **대상 목록**: `k8s.New` → `Run(ctx)`, Collector `Targets`에 `targets.Build(cache.Snapshot(), namespace)`를 넘긴다. 대상 namespace는 `OBSERVER_TARGET_NAMESPACE`(기본 `online-boutique`). 같은 Snapshot에 대해 `Build`를 매 요청 다시 하지 않도록 캐시 갱신 때만 다시 만든다.
   - **탐지 엔진 루프**: 1초 주기 goroutine 하나가 `engine.Step(state, input, now)`를 부른다(ADR-006 D1). 입력은 (a) 직전 Step 뒤 Collector가 넘긴 배치(Scope 3), (b) 인증 실패 수·검증 불가 상태(Collector `DiagExtra`가 이미 가진 값), (c) Hub 가동 시각·TokenReview 첫 성공 시각, (d) K8s Snapshot → `engine.K8sSnapshot`, (e) 대상 목록 → `engine.TargetInfo`. Step은 순수 함수이므로 변환 함수를 표 기반으로 테스트한다.
   - **이벤트 보관(메모리)**: Step이 낸 이벤트로 Incident 목록을 메모리에 유지한다. 열린 Incident 전부 + 닫힌 것 최근 1,000건(ADR-007 K3 상한). 구조화 로그로도 한 줄씩 남긴다(ADR-007 D4). DB 기록은 TASK-015가 같은 이벤트를 받아 한다 — 이 Task는 이벤트를 넘길 함수 자리(`OnEvents`)만 둔다.
   - **대시보드 데이터**: `api.New(api.Options{...})`의 함수들(Observer·Nodes·Services·Incidents·Metrics·Topology·Export)을 저장소·엔진 상태·K8s Snapshot에서 채운다. `Topology`는 빈 목록(TASK-014 전), `Export`는 메모리 15분 범위만(DB 구간은 TASK-015). `Observer`에 `storage: degraded`를 싣는다(ADR-007 U1).
3. **Collector 배치 전달 훅** (Q2): `collector.Options`에 배치 전달 함수를 하나 더한다. 인증·검증을 통과한 모든 배치(`applied`·`duplicate`·`stale_seq`·`stale_boot`, 늦은 배치 포함)를 결과·`recv_time`·`current` 표시와 함께 넘긴다. 엔진이 중복·늦은 배치도 Heartbeat로 센다(TASK-009 `TestDuplicateAndLateBatchesStillCountAsHeartbeats`). 잠금 밖에서 부르고, 받는 쪽은 상한 있는 채널에 넣고 넘치면 버리며 카운터를 올린다(수신 경로가 엔진에 막히지 않게, ADR-001 D1).
4. **리스너 분리** (ADR-009 D5, TASK-010 Scope 6)
   - 수집 포트 `OBSERVER_LISTEN_ADDR`(8080): `POST` 배치 경로와 `/healthz`·`/readyz`만.
   - 조회 포트 `OBSERVER_QUERY_LISTEN_ADDR`(8090): `api` Handler(화면·`/api/v1/*`), `/diag`(api 토큰 미들웨어로 감쌈), `/healthz`·`/readyz`(무인증). 대시보드 토큰은 `OBSERVER_DASHBOARD_TOKEN_FILE`.
   - `diag.Register`가 셋을 한꺼번에 등록하므로, 헬스와 `/diag`를 나눠 등록할 수 있게 고친다(`internal/diag`, 동작은 그대로).
   - 종료 순서: readiness false → Collector `SetShuttingDown` → 두 서버 `Shutdown` → 엔진 루프·K8s 캐시 종료.
5. **노드 Network I/O 표시** (과제 문서 §4 "네트워크 I/O", TASK-010 이월 표의 첫 행): `api.Node`에 수신·송신 바이트율 필드를 더하고, Hub가 `net_rx_bytes_total`·`net_tx_bytes_total` 누적값의 차분으로 채운다. 화면 노드 띠에 두 값을 표시한다. 감소(카운터 리셋)는 그 구간을 비운다. 이월 표의 나머지(p95·오류율·Timeout 시계열, 관측자 개수, 메트릭 수신 시각, 상세 보기)는 범위 밖이다(Q4).
6. **배포 이미지**: 사람이 TASK-001 "이미지 빌드" 절차(Mac `buildx`, `linux/arm64`)로 이미지를 만들어 Docker Hub에 올리고, 그 index digest로 deploy `40`·`50`의 `image:`를 바꾼다. Claude는 빌드·push·digest 교체를 한 번에 하는 스크립트(`scripts/build-push.sh`)를 주고, digest 교체 커밋을 이 Task 브랜치에 더한다.
7. **머지 뒤 사람 검증 묶음 스크립트** (`scripts/task-012-check.sh`): 아래 "머지 뒤 사람 검증" 표의 항목을 하위 명령으로 나눠 한 파일에 둔다. 각 하위 명령은 실행 위치(Mac / master-1)와 기대값을 출력하고, 클러스터를 바꾸는 단계(Pod 삭제 등)는 명령을 보여 주기만 한다(Playbook §7.4).

### Out of Scope

| 항목 | 담당 |
|---|---|
| Incident·상태 전이·K4 DB 저장, 재시작 복구, 번들의 DB 구간 | TASK-015 |
| 메트릭·Probe DB 비동기 저장(K1·K2), `PERSIST_GAP` | 3단계(requirements-analysis §5.1) |
| p95·오류율·Timeout 시계열, 관측자 개수, 메트릭 수신 시각, 서비스 카드 상세 | 실험 뒤 여유가 있으면(Q4) |
| 토폴로지 수집·그리기 | TASK-014 |
| 실험 절차 | TASK-013 |
| 기준선 학습 | 3단계 |

## 함수 계약

- `internal/hub`: `hub.Run(ctx, cfg config.Hub, logger) error` 하나를 내보내고, `cmd/hub/main.go`는 설정을 읽어 이것만 부른다. 변환 함수(`toEngineInput`, `toAPINodes` 등)는 패키지 안에 두고 표 기반으로 테스트한다.
- TASK-015가 붙을 자리: `hub.Options.OnEvents func([]engine.Event)`(기본 nil), `hub.Options.Restore func(ctx) (engine.State, []Incident, error)`(기본 nil = 빈 상태로 시작), `api.Options.Export`의 DB 구간. 이 Task는 nil일 때의 동작만 구현하고 테스트한다.

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | `httptest`로 Hub를 띄우고 가짜 Agent 3개가 배치를 보내면, 수집 포트는 인증된 배치만 받고(토큰 없음 401), 조회 포트 `/api/v1/services`·`/incidents`가 엔진 판정을 반영한다. 검증기 없이 시작하면 실패한다 | 테스트 로그 |
| AC2 | 가짜 시계로 한 Agent의 배치를 멈추면 15초 안에 `/api/v1/nodes`에서 Unreachable, 다시 2회 받으면 Healthy가 된다(ADR-005 D1, 통합 경로) | 테스트 로그 |
| AC3 | 리스너 분리: 수집 포트에 `/api/v1/*`·`/diag`가 없고, 조회 포트 `/healthz`는 토큰 없이 200, `/diag`·`/`·`/api/v1/*`는 토큰 없이 401 | 테스트 로그 |
| AC4 | 배치 전달 훅이 막혀도 수신 응답 지연이 늘지 않고 버림 카운터가 오른다(`-race`) | 테스트 로그 |
| AC5 | 환경변수 표 테스트: Agent·Hub의 새 변수 기본값·범위 검사, Agent `MaxBodyBytes`가 `OBSERVER_MAX_BODY_BYTES`에서 온다 | 테스트 로그 |
| AC6 | 경계 테스트 표에 `internal/hub` 한 줄 추가, CI 통과 | CI 링크 |
| AC7 | (사람) 새 이미지 배포 뒤 `verify.sh` V4·V6 통과, Agent 3/3·Hub 1/1 Ready(TASK-011 AC2·AC5) | 실행 출력 |

## 머지 뒤 사람 검증 (`scripts/task-012-check.sh`)

DONE 조건은 AC1~AC7이다. 아래는 다른 Task·ADR이 이 Task 뒤로 미뤄 둔 검증으로, 결과는 각 문서의 Evidence·Verification에 적는다. 실험(TASK-013)보다 먼저 한다.

| 하위 명령 | 출처 | 내용 |
|---|---|---|
| `metrics` | TASK-005 AC5, ADR-003 V5 | Agent 값과 `kubectl top`을 같은 시각에 비교 |
| `targets` | TASK-007 AC4, ADR-002 V3, ADR-004 V5 | `/diag`의 대상 목록과 `kubectl get svc,pods -n online-boutique -o wide` 대조 |
| `tokens` | ADR-008 V3 | 토큰 4종(정상·다른 audience·다른 계정·노드 불일치) curl 결과 |
| `hub-restart` | TASK-002 Test Plan, ADR-001 Verification, ADR-008 V7 | Hub Pod 삭제 → 재배치 직후 Agent 재전송·버퍼 길이·인증 회복 |
| `dashboard` | ADR-009 V3·V5 | 5초 자동 갱신 실측, 토큰 curl |
| `business` | ADR-002 V2 재측정, TASK-006 남은 일 | Agent 출발 업무 호출 응답 시간 분포 |

## Test Plan

- AI: 통합 테스트(httptest Hub + 가짜 Agent·TokenReview·K8s API), 변환 함수 표 테스트, 환경변수 표 테스트, `go test -race`, CI.
- 사람: 이미지 빌드·push(Scope 6), 배포, AC7, 위 검증 묶음.

## Expected Evidence

- CI 링크, 통합 테스트 로그, 이미지 digest, `verify.sh` 출력, 검증 묶음 출력(정제 후)

## Security Considerations

- 인증이 켜진 이미지만 `observer-system`에 배포한다. AC1의 "검증기 없이 시작 실패"가 이 조건을 코드로 막는다.
- 토큰 파일 경로만 환경변수로 받고 토큰 값은 환경변수·로그·`/diag`에 두지 않는다(ADR-008 D5, ADR-009 D5).
- 이미지와 build-arg에 자격 증명을 넣지 않는다(ADR-010 D3~D5). 스크립트는 Docker Hub 로그인을 사람이 미리 해 둔 상태를 전제로 하고 자격 증명을 읽지 않는다.

## 승인 전 확인할 질문

| ID | 질문 | 제안 |
|---|---|---|
| Q1 | Hub 배선 코드를 어디에 두는가 | 새 `internal/hub`. `cmd/hub/main.go`에 두면 `package main` 테스트밖에 안 되고 변환 함수가 수백 줄이 된다. 경계 표에 `internal/hub` → collector·store·auth·k8s·targets·engine·api·config·diag·wire·buildinfo를 더한다(새 패키지는 자기 Task에서 한 줄 추가, TASK-003 규칙) |
| Q2 | 엔진에 배치를 넘기는 방법 | Collector에 전달 함수 훅(Scope 3). 저장소를 1초마다 훑는 방식은 저장소에 "직전 Step 뒤 새 배치" 조회를 새로 만들어야 하고, 중복·늦은 배치(저장소에 안 남는 것)를 놓친다 |
| Q3 | Agent 쪽 배선도 패키지로 뺄까 | 아니다. 연결할 것이 셋뿐이라 `cmd/agent/main.go`에 둔다 |
| Q4 | TASK-010 이월 표 중 이 Task에 넣을 범위 | 노드 Network I/O만(과제 §4 필수). 나머지는 실험이 끝나고 시간이 남으면 별도 Task로 |
| Q5 | 이미지 빌드 주체 | 사람(Mac `buildx`). Claude 작업 공간에는 Docker Hub 자격 증명이 없고 두지 않는다 |

## Evidence

Status는 `APPROVED`(2026-11-22, Human)에서 `DONE`(2026-11-22, Human)으로 사람이 정했다. 사람은 아래 "남는 일"(V10 적용 결과, `verify.sh` V4 원인)을 남긴 채 DONE으로 정했다.

- 구현 PR: [#65](https://github.com/leeon3345/k3s-ha-observer/pull/65), 머지 커밋 `a4aefc744305a81fa32ba18d7b9331cf83615fad`. head `264375a9f908163b0a7f7fd4e969d1bae1ee1b77`의 check run `verify` success — [CI](https://github.com/leeon3345/k3s-ha-observer/actions/runs/44978867816/job/137074743335) (AC6)
- 후속 PR: [#66](https://github.com/leeon3345/k3s-ha-observer/pull/66)(검증 스크립트 수정, 머지 `c37d038e0f0907c0e505575c087c33fbda485562`, head `18c4825406cbc9f1f04d6c2fe2f609733813734b` `verify` success — [CI](https://github.com/leeon3345/k3s-ha-observer/actions/runs/44982751497/job/137086635051)), [#67](https://github.com/leeon3345/k3s-ha-observer/pull/67)(검증 결과를 ADR·Task에 옮김, 머지 `5956ef36c5f2d1014fcec0d6047f14146b85d8de`, head `69392008e2b0c3551f393031134b79c630ccfdcb` `verify` success — [CI](https://github.com/leeon3345/k3s-ha-observer/actions/runs/44988946442/job/137105570424))
- 이미지: 커밋 `f7f4612487ed0d0a2b1f3af00a150c7f8d0ab930`, index digest `sha256:e31b6042024a0503275174b0bf02e091e422a42fd25ff49c08605b4702c2c9a1`

### 로컬 실행 (go1.27.4, darwin/arm64)

| 명령 | 결과 |
|---|---|
| `gofmt -l .` | 출력 없음 |
| `go vet ./...`, `GOOS=linux GOARCH=arm64 go vet ./...` | 종료 코드 0 |
| `staticcheck ./...` (2026.2.2) | 출력 없음 |
| `go test -race -count=1 ./...` | 전 패키지 `ok`, 종료 코드 0 |
| `go test -race -count=8 ./internal/hub` | `ok` (통합 테스트 8회 반복, 불안정 없음) |
| `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./...` | 종료 코드 0 |

판정은 CI(`ci.yml`)가 한다. 위는 푸시 전 로컬 확인이다.

### AC별 판정

| ID | 판정 | 근거 |
|---|---|---|
| AC1 | 충족 | `internal/hub` `TestAC1_AuthenticatedBatchesReachTheEngine`: 가짜 TokenReview·K8s API(TLS)와 가짜 Agent 3개로 실제 Hub를 띄워, 토큰 없음·모르는 토큰·다른 audience → 401, 다른 계정·다른 노드 → 403, 정상 → 200을 확인하고, 노드 3개 healthy·서비스 2개 up·frontend 프로브 실패 → DOWN과 열린 Incident(근거 포함)가 `/api/v1/services`·`/incidents`에 반영됨을 확인. `TestAC1_NoVerifierNoStart`: API 서버 주소가 없거나 잘못되면 `config.ErrInvalid`로 시작 실패(`AuthDisabled` 옵션은 삭제, 검증을 끄는 옵션 자체가 없음). `cmd/hub` `TestRunRefusesToStartWithoutTheAPIServerAddress`(종료 코드 2), `TestStartupLogAndDiagCarryBuildIdentity`(`/diag` `auth.enabled=true`) |
| AC2 | 충족 | `TestAC2_SilentAgentBecomesUnreachableThenRecovers`: 가짜 시계로 master-2 배치를 멈추면 침묵 9초 healthy, 10초 suspected, 15초 unreachable(`/api/v1/nodes`), 노드 Incident 열림. 1회 수신은 회복 아님, 2회 수신 뒤 healthy, Incident가 닫힘 목록으로 이동(ID·근거·시각 유지) |
| AC3 | 충족 | `TestAC3_ListenersAreSplit`: 수집 포트는 `/`·`/api/v1/*`·`/diag`·`/login` 404(대시보드 토큰이 있어도), `/healthz`·`/readyz` 200. 조회 포트 `/healthz`·`/readyz` 토큰 없이 200, `/diag`·`/`·`/api/v1/*` 토큰 없음·틀린 토큰 401, 맞는 토큰 200. `TestDashboardTokenIsNeverEchoed`: 토큰이 `/diag`·로그에 없음 |
| AC4 | 충족 | `TestAC4_StalledEngineDoesNotSlowTheReceivePath`: 엔진을 멈추는 두 방법(틱이 다시 오지 않는 루프, `OnEvents`에 갇힌 루프)에서 60건 전송이 모두 200, 가장 느린 요청 1초 미만, 큐 길이가 상한(4) 이내, 버림 카운터 증가, `/diag`에 `dropped_total` 표시. `TestFeedNeverBlocksAndCountsWhatItDrops`(8 goroutine × 2000건, `-race`). `collector` `TestOnBatchSeesEveryAcceptedResult`·`TestOnBatchRunsOutsideTheLock` |
| AC5 | 충족 | `internal/config` `TestAgentTask012Defaults`·`TestAgentMaxBodyBytesComesFromTheHubVariable`(Agent `MaxBodyBytes`가 `OBSERVER_MAX_BODY_BYTES`에서 옴)·`TestAgentTask012Overrides`·`TestAgentTask012Invalid`·`TestHubTask012Defaults`·`TestHubTask012Overrides`·`TestHubTask012Invalid`. `cmd/agent` `TestAgentRunRejectsBadConfig`(host ip·버퍼·본문 상한) |
| AC6 | 충족 | `internal/archtest`에 `internal/hub` 행을 더했고 PR #65 head의 CI `verify` success(위 링크) |
| AC7 | 사람 단계, 결과는 아래 "사람 검증 결과" | Agent 3/3·Hub 1/1 Ready와 `verify.sh` V6은 통과했다. V4는 `verify.sh`에서 허용 출발지의 수집 포트가 BLOCKED로 FAIL이었고, 같은 판정을 `task-012-check.sh netpol`로 다시 재서 통과했다. 인정 여부는 사람이 정한다 |

### 테스트가 실제로 잡는지 (뮤테이션 확인)

| 일부러 넣은 결함 | 결과 |
|---|---|
| `feed.offer`를 막는 전송으로 바꿈 | AC4 테스트가 끝나지 않음(수신 경로가 엔진을 기다림). 원복 |
| 엔진에 배치를 넘기지 않음 | `TestAC1_Authenticated…`, `TestAC2_…` 실패. 원복 |
| 조회 포트 `/diag`의 토큰 문지기 제거 | `TestAC3_ListenersAreSplit` 실패(`/diag` 200). 원복 |

### 변경 요약

- `cmd/hub/main.go`: 설정을 읽어 `hub.Run`만 부른다. `AuthDisabled` 삭제.
- `cmd/agent/main.go`: `metrics.Run`·`probe.RunBusiness`·`Sender.Run`을 goroutine 셋으로 띄우고 `Round`·`Business`·`Metrics`·`TokenPath`·`BufferCapacity`·`MaxBodyBytes`를 넘긴다. 종료는 셋이 끝난 뒤 반환.
- 새 `internal/hub`: `Run`·`RunWith`, 엔진 루프(1초), 엔진 입력 변환(표 기반 테스트), 배치 전달 큐, 메모리 Incident·이벤트 보관(닫힌 것 1,000건), 노드·서비스·옵저버 화면 데이터, 시계열, 메모리 범위 증거 번들. `OnEvents`·`Restore`·`StorageDegraded`는 nil일 때의 동작만 구현·테스트.
- `internal/collector`: `Options.OnBatch` 훅(잠금 밖, 모든 200 응답 배치).
- `internal/diag`: `RegisterHealth`·`DiagHandler`로 분리(동작 그대로).
- `internal/config`: `OBSERVER_QUERY_LISTEN_ADDR`·`OBSERVER_DASHBOARD_TOKEN_FILE`·`OBSERVER_TARGET_NAMESPACE`·`OBSERVER_HUB_TOKEN_FILE`·`OBSERVER_HOST_IP`·`OBSERVER_BUFFER_CAPACITY`, Agent의 `OBSERVER_MAX_BODY_BYTES`, Hub의 `KUBERNETES_SERVICE_HOST/PORT`(요약에는 안 나옴).
- `internal/api`: `Node.net_rx_bytes_per_s`·`net_tx_bytes_per_s`와 화면 노드 띠 표시.
- `internal/archtest`: `internal/hub` 행. `cmd/hub` 행에 `internal/hub` 한 줄(`main.go`가 `hub.Run`을 부르려면 필요).
- `scripts/build-push.sh`, `scripts/task-012-check.sh`.

### 제한사항·남는 일

- **이미지**: 사람이 Mac에서 `scripts/build-push.sh`로 커밋 `f7f4612487ed0d0a2b1f3af00a150c7f8d0ab930`을 빌드·push했고(2026-11-22), index digest `sha256:e31b6042024a0503275174b0bf02e091e422a42fd25ff49c08605b4702c2c9a1`로 `deploy/40`·`50`의 `image:`를 바꿨다. 이 커밋 뒤의 변경은 문서와 `deploy/` digest뿐이라 바이너리는 구현 커밋 `0062a27`과 같다. `deploy/40` 머리 주석은 아직 "TASK-001 이미지"라고 적혀 있다(범위가 "digest만"이라 손대지 않았다. 고칠지는 사람이 정한다).
- Hub 재시작 직후 K8s 첫 LIST가 끝나기 전에 온 배치의 응답은 빈 대상 목록(`[]`)을 싣는다. 응답 계약상 "아직 모름"을 나타낼 방법이 없다(wire 변경은 별도 PR). 첫 LIST는 시작 즉시 하므로 보통 수 초 안이고 재시작 유예(15초)가 그동안의 판정을 보류한다.
- `Node.clock_warning`·`Observer.clock_warnings`는 채우지 않는다. 엔진이 시계 차이를 내보내지 않는다.
- 노드 Incident가 두 번째 수신으로 한 번에 닫히면 `recovered_at`을 닫힌 시각으로 둔다(이전 상태에 회복 시각이 아직 없다). 서비스 Incident는 엔진이 기록한 회복 시각을 쓴다.
- 서비스 카드의 응답 시간(p95)·오류율은 저장소의 최근 결과를 같은 시리즈의 최신 시각 기준 15초·1분 창으로 요약한 표시용 값이다. 판정은 엔진이 한다.
- 탐지 엔진 큐가 넘치면 그 배치는 판정에서 빠진다(하트비트 하나). `/diag` `feed.dropped_total`과 화면 관측자 알림으로 보인다. 정상 부하에서는 일어나지 않는 상한이다.
- 토폴로지는 빈 목록(TASK-014), 증거 번들은 메모리 범위만이며 빠진 구간은 `gaps`로 표시한다(TASK-015).
- 노드 값(CPU·메모리·디스크·Network I/O)은 마지막 Heartbeat가 30초보다 오래되면 비운다.
- `scripts/task-012-check.sh`는 가짜 `kubectl`·`curl`로 파싱과 흐름만 로컬에서 확인했다. 실클러스터 실행은 사람 단계다(특히 `tokens`의 busybox `wget` 상태 코드 읽기와 `hub-restart`).

### 사람 검증 결과 (2026-11-22, master-1, 사람 실행)

이미지 `sha256:e31b6042024a0503275174b0bf02e091e422a42fd25ff49c08605b4702c2c9a1`(커밋 `f7f4612`)를 `scripts/apply.sh`로 적용한 뒤. 출력은 사람이 전달했다.

| 하위 명령 | 결과 | 핵심 값 |
|---|---|---|
| `preflight` | PASS 7, FAIL 0 | Hub 1/1, Agent 3/3, Hub와 Agent가 같은 이미지, `/healthz` 200, 토큰 없는 `/diag` 401, `/diag` `auth.enabled=true`, `storage.degraded=true`, Heartbeat 3개(last_seq 13~14) |
| `verify.sh` (AC7) | PASS 20, **FAIL 1**, SKIP 1 | V1(PSA)·V2(RBAC)·V6(Hub Ready 1/1, 재시작 없음) 통과. **V4: 허용 출발지(`observer.k3s/hub-client` 라벨, observer-system)의 수집 포트 8080 = BLOCKED(기대 REACHED)**, 조회 포트와 차단 출발지(`default`: 8080 BLOCKED, 8090 REACHED)는 통과. V10은 `default`에 PSA 라벨이 없어 SKIP(적용 여부는 사람이 정한다) |
| `netpol` | PASS 4, FAIL 0 | 허용 출발지가 수집 포트에 닿음(Ready 직후 REACHED, 15초 뒤 REACHED), 조회 포트 REACHED, 차단 출발지(`default`)는 수집 포트 BLOCKED·조회 포트 REACHED |
| `targets` | PASS 6, FAIL 0 | `/diag` 대상 11개(앱 10 + redis-cart)가 `kubectl get svc,pods -n online-boutique`와 일치. Service 12개 중 `frontend-external`은 `frontend`에 묶임. Pod 목록 11개 일치. ClusterIP·포트 일치 |
| `tokens` | PASS 5, FAIL 0 | 토큰 없음 401, 정상 200, API 서버 audience 401, 다른 계정(hub) 403, 다른 노드 403. 카운터 `unauthenticated` 0→2, `forbidden` 0→2, `stale_boot` 0→1, **`node_check_skipped` 0→0**(Pod에 묶인 Agent 토큰은 노드 이름을 실었다. 다른 노드 전송이 403) |
| `dashboard` | PASS 5, FAIL 0(재실행) | `/`·`/api/v1/summary`·`/api/v1/export`가 토큰 없음 401, 틀린 토큰 401, 맞는 토큰 200. Hub 로그에 토큰 값 없음, 인증 실패 로그 1줄(횟수만). `app.js`에 `POLL_MS = 5000`. 첫 실행의 FAIL은 스크립트 결함(`curl \| grep -q`와 `pipefail`)이었고 고쳤다 |
| `business` | 기록 | Agent 출발 업무 호출 117건 전부 성공. p50 / p95 / max: master-1 29.5 / 142.9 / 325.8 ms, master-2 30.3 / 129.1 / 159.7 ms, master-3 41.5 / 244.4 / 1394.7 ms. `kubectl top`의 frontend는 9m |
| `hub-restart` | 기록 | Hub Pod 삭제 뒤 새 Hub가 03:33:24.6Z에 시작, TokenReview 첫 성공 03:33:29.9Z(5.3초 뒤), `auth_unavailable`(503) 0건, `late=3 resent=3`(Agent마다 한 건 재전송), 관측 시점에 Agent 3개 connected·`buffer_len` 0, 3개 Heartbeat 수신. `after`를 삭제 몇 초 뒤에 실행해 재연결 시간은 직접 재지 못했다 |

`metrics` (ADR-003 V5, 허용 범위는 측정 후 정함이라 판정 없이 차이만 기록. 두 번 측정):

| 측정 (UTC) | 노드 CPU 차이 (Agent − top, %p) | 노드 메모리 차이 | 서비스 CPU 차이 | 서비스 메모리 차이 |
|---|---|---|---|---|
| 03:32:16 | master-1 −12.5, master-2 −1.8, master-3 −0.4 | −2.8, −6.1, −3.7 | −2.5 ~ +0.9 | 0.0 ~ +0.7 |
| 03:45:14 | master-1 +4.9, master-2 −1.1, master-3 +1.2 | −3.4, −6.1, −2.9 | −1.3 ~ 0.0 | 0.0 ~ +0.7 |

- 노드 메모리는 두 값의 정의가 다르다(top은 allocatable 대비, Agent는 `(MemTotal−MemAvailable)/MemTotal`). 서비스 값은 같은 정의(컨테이너 limit 대비 최댓값)라 차이가 CPU 2.5%p 이내, 메모리 0.7%p 이내였다.
- 첫 측정의 master-1 CPU −12.5%p는 두 번째에서 +4.9%p로 부호가 바뀌었다. `kubectl top`의 평균 창과 Agent의 5초 읽기 시차로 보이지만 원인은 확인하지 않았다.

### 사람 확인과 결정 (2026-11-22)

사람이 "과제 요건에 맞춰 진행"하라고 지시한 항목은 기준이 되는 기존 결정을 근거로 정리했다. 틀린 곳이 있으면 사람이 고친다.

| 항목 | 결과 | 근거 |
|---|---|---|
| ADR-009 V3 (5초 갱신) | **확인함**. 사람이 브라우저에서 직접 확인했다(2026-11-22). 측정값(요청 간격 숫자)은 전달받지 못했다 | 화면 스크린샷에서도 "3초 전 갱신", 노드별 Heartbeat 1~5초 전이 보였다. `app.js`의 `POLL_MS = 5000` |
| 업무 호출 부하 (ADR-002 V2 재측정) | **허용, 5초 주기 유지** | 2026-11-17 판단("허용, 5초 주기 유지")의 조건이 "구현 뒤 Agent 출발로 다시 잰다"였고 이번이 그 재측정이다. Agent 3개 × 5초 = 초당 0.6회로 이전 측정(초당 0.6회)과 같은 호출률이다. frontend의 `kubectl top`은 9m(limit 200m의 4.5%)로 이전 최대 증가량 약 7m과 같은 수준이고 서비스별 CPU는 limit의 5.5% 이하였다. 호출은 홈 화면 읽기뿐이라 대상을 수정하지 않는다(ADR-002 D8, 과제 문서 §7의 "소스코드 수정 금지"와 충돌 없음). 117건 전부 성공 |
| 업무 호출 지연 | 기록: p50 30~42ms(2026-11-17 워크스테이션 출발은 23ms), p95 129~244ms, master-3의 최대 1394.7ms 1건 | Agent 출발은 노드 간 경로를 지나므로 p50이 높은 것은 예상 범위다. 1394.7ms는 117건 중 1건이고 원인은 확인하지 않았다. 엔진은 업무 호출 지연에 2회 연속 느린 라운드를 요구해 단발 값으로는 WARN이 열리지 않는다(대시보드에 열린 장애 0). E1~E3 실험 중 같은 현상이 반복되면 다시 본다 |
| `default` PSA (V10) | **적용한다**. 이미 ADR-008 D3에서 `baseline` 적용을 정했다(사람 동의 2026-11-17). 클러스터 적용은 사람이 한다 | 적용: master-1에서 `scripts/default-ns-psa.sh`, 확인: `scripts/verify.sh`의 V10(PASS 기대). 적용 뒤 `kubectl debug node/…`는 `default`에서 거부되므로 `-n observer-net`으로 실행한다(ADR-008 D3). `observer-net` Namespace는 TASK-014가 만든다 |
| `deploy/40` 머리 주석 | **고쳤다** | "TASK-001 이미지"라는 설명을 이 이미지(커밋 `f7f4612`)로 바꿨다. 같은 이유로 `deploy/40`의 환경변수 주석과 `deploy/50`의 토큰 주석("TASK-012가 맞춰야 하는 계약")도 사실에 맞췄다. `image:` 줄과 스펙은 바꾸지 않았다. `deploy/README.md`는 이 Task의 범위 밖이라 그대로다 |

남은 일:

- **V4 허용 출발지 FAIL의 원인**: `verify.sh`의 프로브 Pod는 컨테이너 시작 순간에 `nc`를 실행한다. NetworkPolicy가 새 Pod의 라벨을 알기 전의 거절이라는 가설은 `netpol`의 Ready 직후 첫 확인이 REACHED여서 확인되지 않았다. 규칙은 허용·차단 양쪽이 맞게 동작한다(`netpol`, `tokens`, 실제 Agent 연결). `verify.sh`를 고치거나 다시 돌릴지는 사람이 정한다(`scripts/verify.sh`는 이 Task 범위 밖). V10 적용 뒤 `verify.sh`를 한 번 더 돌리면 V4가 다시 나오는지 볼 수 있다.
- **응답 시간 차트의 "p95" 라벨**: 차트 시리즈는 Agent들의 헬스 결과 원값을 시간순으로 합친 선이고 헤더 숫자는 그 마지막 점이다. 서비스 카드의 값은 15초 창의 p95라 서로 다르다(예: 카드 34ms, 헤더 3ms). 화면 문구는 TASK-010 범위이므로 이 Task에서는 고치지 않았다. 후속 작업 후보.
- **다른 문서 반영**: 했다(PR #67). TASK-005 AC5, TASK-007 AC4, TASK-002·006, ADR-001~004·008·009에 옮겼다. ADR-008 V10은 적용 전이라 ⏳로 남아 있다.
- **`default` PSA 적용(V10)**: 사람이 master-1에서 적용하고 확인했다(2026-11-22). `scripts/default-ns-psa.sh --apply` 뒤 `scripts/verify.sh`가 PASS 21, FAIL 1(V4), SKIP 0이고 V10은 PASS(`baseline:latest`가 hostNetwork Pod을 거부)였다. 적용 전 `default`에는 `kubernetes` Service만 있었다. **확인 뒤 사람이 `--remove`로 라벨을 다시 뗐으므로 현재 `default`에는 PSA가 없다.** ADR-008 D3대로 유지하려면 다시 `scripts/default-ns-psa.sh --apply`를 실행한다(인자 없이는 현재 상태만 보여 준다). 적용하면 `kubectl debug node/…`는 `default`에서 거부되므로 `-n observer-net`으로 실행한다(`observer-net`은 TASK-014가 만든다).
- **`verify.sh` V4 원인 조사**: 허용 출발지 FAIL은 PSA 적용 전후 여러 번 실행에서 매번 같은 결과로 재현됐다. 원인은 `task-012-check.sh netpol-timing`으로 본다(컨테이너가 뜬 순간부터 1초 간격으로 수집·조회 포트를 확인해 수집 포트가 처음 REACHED가 되는 시각을 찍는다). 처음 몇 초가 BLOCKED였다가 REACHED로 바뀌고 조회 포트는 처음부터 REACHED이면 NetworkPolicy가 새 Pod의 라벨을 아는 데 걸리는 지연이고, `verify.sh`가 Pod가 뜨자마자 확인하는 것이 원인이다. 계속 BLOCKED이면 `verify.sh` 프로브 Pod의 정의를 다시 본다. 아직 실행하지 않았다(이 스크립트는 `docs/task-012-done` PR이 머지되어야 `main`에 들어가며, 그 전에는 작업 트리에서 master-1로 보내 실행한다).
- 스크립트의 `netpol` 정리 trap 결함(`allow: unbound variable`, 수정함)으로 테스트 Pod `observer-task012-netpol-allow`(observer-system)와 `observer-task012-netpol-deny`(default)가 남았을 수 있다. 사람이 지운다.
