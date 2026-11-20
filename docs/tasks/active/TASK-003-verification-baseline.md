# TASK-003: 결정론적 검증 기반 — CI, 패키지 경계 테스트, `wire` 퍼징

- Status: APPROVED (2026-11-20, Human)
- Related ADR: [ADR-001](../../decisions/ADR-001-observer-architecture.md) D1·D2 (Accepted), [ADR-010](../../decisions/ADR-010-go-build-image.md) D1·D2 (Accepted)
- Date: 2026-11-20
- Branch: `task/003-verification-baseline`

> `APPROVED` 전에는 구현하지 않는다(Playbook §4). 이 문서는 설계 초안이다.
> 번호: `TASK-002`는 TASK-001·ADR-010에서 "Ring Buffer·재전송·Ack"로 예약돼 있어 이 Task는 003을 쓴다.
> 배경: 2026-11-20 대화에서 "결정론적 검증·런타임 검증·형식 검증·속성 기반 테스트·퍼징" 도입 여부를 검토했다. 결론은 맨 아래 "도입 검토 결과"에 있다. 이 Task는 그중 **지금 바로 할 수 있고 다른 Task에 묶이지 않는 부분**만 담는다.

## Background

`main`(`7564a5a`) 기준 현재 상태:

| 항목 | 상태 |
|---|---|
| `gofmt`·`go vet`·`go test -race` | CLAUDE.md·TASK-001 AC에 규칙으로만 있다. 수동 실행, CI 없음 |
| 정적 분석 | `go vet`만 있다. staticcheck 없음 |
| 패키지 경계 | ADR-001 D1·TASK-001 "패키지 구조와 이유"에 문서로만 있다. Go의 `internal/`은 모듈 바깥만 막으므로 모듈 안의 경계는 강제되지 않는다 |
| **알려진 경계 위반** | `internal/agent/agent.go`(140, 275, 316-317행)가 Hub 측 `internal/collector`에서 `collector.Path`·`collector.Result*` 상수를 가져다 쓴다. TASK-001은 "Agent↔Hub 전송 계약은 `wire`에 둔다"고 정했으므로 계약 상수가 `collector`에 있는 것은 그 원칙과 어긋난다. 결과적으로 Agent 바이너리가 Hub 수신 코드까지 링크한다. (`cmd/agent`는 `main_test.go`에서만 `collector`를 써서 테스트용 Hub를 띄운다. 테스트 파일은 경계 검사 대상이 아니므로 위반이 아니다) |
| 속성 기반 테스트·퍼징 | 없음. 표 기반 단위 테스트만 있다 |
| 클라우드 작업 공간 | Go가 go1.24.7이고 go1.27 툴체인 다운로드가 차단된다(2026-11-20 확인: `storage.googleapis.com` 403). 이 모듈의 테스트를 작업 공간에서 실행할 수 없다. CI가 이 공백을 메운다 |

현재 모듈 내부 import 관계(테스트 파일 제외):

```
cmd/agent   → agent, buildinfo, config, diag, wire   (main_test.go만 collector 추가 사용)
cmd/hub     → buildinfo, collector, config, diag, wire
agent       → collector(위반), wire
collector   → wire
config      → wire
diag        → buildinfo
wire, buildinfo → (없음)
```

## Objective

AI의 자체 보고와 무관하게 기계가 판정하는 검사를 저장소에 둔다.

1. 모든 PR에서 포맷·정적 분석·테스트·`linux/arm64` 교차 빌드를 GitHub Actions로 실행한다.
2. ADR-001의 Agent 측 / Hub 측 패키지 경계를 테스트로 강제하고, 알려진 위반 하나를 고친다.
3. 외부 입력을 받는 `wire` 디코드·검증 경로에 Go 기본 퍼징을 둔다.

## Scope / Out of Scope

### Scope

1. **CI 워크플로** `.github/workflows/ci.yml`
   - 트리거: `pull_request`(대상 `main`), `push`(`main`). `pull_request_target`은 쓰지 않는다.
   - `permissions: contents: read`. Secret을 쓰지 않는다.
   - Go `1.27.4` 고정(ADR-010 D1), `GOTOOLCHAIN=local`.
   - 단계:
     1. `test -z "$(gofmt -l .)"` — 실패 시 파일 목록 출력
     2. `go vet ./...`
     3. `GOOS=linux GOARCH=arm64 go vet ./...` — Linux 전용 빌드 태그 코드도 검사
     4. staticcheck (버전 고정, Q2). go1.27을 지원하는 릴리스가 없으면 이 단계만 빼고 진행하고, 사유와 확인한 버전을 Evidence에 적는다. 이 단계 때문에 CI 전체를 막지 않는다
     5. `go test -race -count=1 ./...`
     6. `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./...` — ADR-010 D3 빌드 조건
   - Action은 GitHub 공식 `actions/checkout`·`actions/setup-go`만 쓰고 **커밋 SHA로 고정**한다. 태그는 주석으로 병기한다(Q3).
   - `paths` 필터를 쓰지 않는다. 나중에 필수 검사(Q4)를 켰을 때 docs만 바꾼 PR이 검사 대기에서 멈추지 않게 하기 위해서다.
1-1. **수동 실행 워크플로** `.github/workflows/fuzz.yml` (Q5)
   - 트리거: `workflow_dispatch`만. 입력: `target`(퍼징 대상 이름), `fuzztime`(기본 `60s`).
   - 단계: `go test ./internal/wire -run=^$ -fuzz=<target> -fuzztime=<fuzztime>`, `go list -deps ./cmd/agent`. crash가 나오면 `testdata/fuzz/` 아래 입력을 아티팩트로 올린다.
   - 권한·Go 버전·Action 고정은 `ci.yml`과 같다.
   - AI가 REST API(`POST /repos/{owner}/{repo}/actions/workflows/fuzz.yml/dispatches`)로 실행하고 로그를 읽는다. 클라우드 작업 공간은 go1.27을 받을 수 없어 이 경로가 AC2·AC3·AC5의 실행 환경이다.
2. **패키지 경계 테스트**
   - 위치 제안: `internal/archtest/boundary_test.go` (테스트 파일만 있는 패키지). 다른 위치를 쓰면 이유를 적는다.
   - 표준 라이브러리(`go/parser` `ImportsOnly`, `filepath.WalkDir`)만 사용. `_test.go`는 검사 대상에서 뺀다.
   - 규칙(허용 목록 방식):

     | 패키지 | 허용하는 모듈 내부 import |
     |---|---|
     | `internal/wire`, `internal/buildinfo`, `internal/auth` | 없음 |
     | `internal/config` | `wire` |
     | `internal/diag` | `buildinfo` |
     | `internal/agent`, `internal/metrics`, `internal/probe` (Agent 쪽) | `wire` |
     | `internal/k8s`, `internal/store`, `internal/engine`, `internal/api` (Hub 쪽) | `wire` |
     | `internal/targets` | `k8s`, `wire` |
     | `internal/collector` | `wire`, `store`, `auth` |
     | `cmd/agent` | `agent`, `metrics`, `probe`, `buildinfo`, `config`, `diag`, `wire` |
     | `cmd/hub` | `collector`, `store`, `auth`, `k8s`, `targets`, `engine`, `api`, `buildinfo`, `config`, `diag`, `wire` |

   - **묶음 2에서 만들 패키지까지 미리 적는다.** 디렉터리가 아직 없는 줄은 건너뛴다. 그래서 묶음 2 Task는 이 파일을 건드리지 않고, 병렬 브랜치끼리 충돌하지 않는다(2026-11-20 검토 반영).
   - 표에 없는 새 패키지가 생기면 테스트가 실패해 규칙 추가를 강제한다. TASK-012(DB 저장 패키지)·TASK-014(conntrack)는 자기 Task에서 한 줄씩 추가한다.
   - 실패 메시지에 위반 파일·import 경로·허용 목록을 출력한다.
3. **알려진 경계 위반 수정** (동작 변경 없음)
   - `collector.Path`와 `collector.Result`·`Result*` 상수를 `wire`로 옮기고 `agent`·`collector`와 이를 참조하는 테스트가 `wire`에서 참조한다.
   - JSON 값(`"/v1/batches"`, `result` 문자열)은 바이트 단위로 그대로 유지한다. 기존 테스트가 그대로 통과해야 한다.
   - 오류 코드 상수(`ErrShuttingDown` 등)도 Agent가 해석한다면 함께 옮긴다. 해석하지 않으면 `collector`에 둔다(구현 시 확인해 기록).
4. **`wire` 퍼징** (Go 기본 `testing.F`, 외부 의존성 없음)
   - `FuzzBatchDecodeValidate`: 임의 바이트 → `json.Unmarshal` → `Validate(고정 시각, 고정 skew)`.
     - 성질: panic 없음. `Validate`가 nil이면 `ValidAgentID`·`ValidBootID`·`ValidAgentVersion`이 모두 true.
   - `FuzzCollectorPost`(선택): `httptest`로 `POST /v1/batches`에 임의 본문 → panic 없음, 상태 코드가 {200, 400, 413, 415, 503} 안.
   - seed는 기존 표 기반 테스트의 입력을 사용한다. seed는 평소 `go test`에서 실행되고, 실제 퍼징은 수동으로만 실행한다.

### Out of Scope

| 항목 | 담당 |
|---|---|
| Ring Buffer 속성 테스트 | TASK-002 (아래 "후속 Task에 넣을 테스트") |
| 탐지 엔진 속성 테스트 | ADR-006 승인 후 엔진 Task |
| 실험 증거 자동 기록·스크린샷 | E1~E5 실험 Task |
| Playbook §12 Hook(PostToolUse gofmt 등)·`.claude/` 설정 | 별도 정책 변경. 이 Task에서 `.claude/`를 만들지 않는다 |
| GitHub Branch protection(CI 통과 필수) 설정 | 비공개 저장소·Free 플랜이라 지금은 쓸 수 없다(Q4). 머지 절차로 대체 |
| golangci-lint, TLA+, Lean, UI 퍼징, 자동 수정 PR | 도입하지 않음 (아래 "도입 검토 결과") |

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | 이 Task의 PR에서 CI 워크플로가 실행되고 6단계가 모두 성공한다 | Actions 실행 링크·로그 |
| AC2 | 경계 테스트가 현재 규칙을 통과한다. 금지 import(예: `internal/agent`에 `internal/collector`)를 임시로 넣으면 실패하고 위반 위치를 출력한다 | 통과 로그 + 임시 위반 시 실패 로그(임시 변경은 Commit하지 않음) |
| AC3 | `go list -deps ./cmd/agent`에 `internal/collector`가 없다 | 명령 출력 |
| AC4 | 경로·`result` JSON 값이 바뀌지 않았다. 기존 `agent`·`collector` 테스트가 수정 없이(import 경로 변경 제외) 통과한다 | `git diff`(테스트 파일), 테스트 로그 |
| AC5 | 퍼징 대상의 seed가 `go test`에서 실행된다. 대상별로 `go test -run=^$ -fuzz=<대상> -fuzztime=60s`를 1회 실행해 결과를 기록한다. crash가 나오면 고치고 해당 입력을 seed로 남긴다 | 퍼징 출력 |
| AC6 | 워크플로(`ci.yml`·`fuzz.yml`)에 `permissions: contents: read`가 있고 Secret 참조·`pull_request_target`이 없다. Action이 커밋 SHA로 고정돼 있다 | 워크플로 파일 |
| AC7 | `fuzz.yml`을 REST API로 실행해 퍼징 대상별 결과와 `go list -deps ./cmd/agent` 출력을 얻는다 | 실행 링크·로그 |

## Test Plan

- **CI가 1차 실행 환경이다.** 클라우드 작업 공간은 go1.27을 실행할 수 없다(Background).
- AI: 워크플로·테스트 작성 → PR에서 CI 결과 확인 → 실패 시 수정.
- AC2 임시 위반, AC3 `go list`, AC5 퍼징은 go1.27이 필요하다. 실행 환경은 둘 중 하나다.
  - 사람의 Mac(Go 1.27.4 설치 시). 실행할 명령은 스크립트로 제공한다.
  - CI의 수동 실행 워크플로(`workflow_dispatch`, Scope 1-1). **기본 경로**다(Q5 결정).

## Expected Evidence

- CI 실행 링크와 단계별 결과
- 경계 테스트 통과·임시 위반 실패 출력
- `go list -deps ./cmd/agent` 출력
- 퍼징 대상별 실행 명령·소요 시간·결과
- 변경 파일 목록과 Diff

## Evidence

구현 PR #37 (`a30ee30`, 2026-11-20 머지 커밋 `775323f`) 기준 검증 기록이다.

### 1. CI 실행 결과 (AC1)

- **PR #37 (`a30ee30`)**: [run 44748362567 / job 136329458440](https://github.com/leeon3345/k3s-ha-observer/actions/runs/44748362567/job/136329458440) — `verify` `success`
  - 단계별 결과: `gofmt` `success`, `go vet` `success`, `go vet (linux/arm64)` `success`, `staticcheck` `success`, `go test -race` `success`, `Cross build (linux/arm64)` `success`
- **`main` 머지 후 (`775323f`)**: [run 44748759658 / job 136330822977](https://github.com/leeon3345/k3s-ha-observer/actions/runs/44748759658/job/136330822977) — `verify` `success`
- **staticcheck 고정 버전 (Q2)**: `honnef.co/go/tools/cmd/staticcheck@2026.2.2` (`staticcheck 2026.2.2 (0.8.2)`). 릴리스 노트의 Go 1.27 export data 지원을 확인하고 로컬 Mac(`go1.27.4`)과 CI 양쪽에서 `exit 0`으로 통과해 단계 제외 없이 포함했다.
- **로컬 Mac 검증 (`go1.27.4 darwin/arm64`, `GOTOOLCHAIN=local`)**: `gofmt -l .`, `go vet ./...`, `GOOS=linux GOARCH=arm64 go vet ./...`, `staticcheck ./...`, `go test -race -count=1 ./...` (테스트 있는 8개 패키지 모두 `ok`, `internal/buildinfo`는 `[no test files]`), `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./...` 모두 종료 코드 0.

### 2. 패키지 경계 테스트 통과 및 임시 위반 실패 출력 (AC2)

- **통과**: CI `go test -race` 및 로컬 Mac에서 `ok  github.com/leeon3345/k3s-ha-observer/internal/archtest` 통과.
- **임시 위반 실패 출력**: 로컬 Mac에서 `internal/agent/zz_ac2_violation.go`에 `import _ "github.com/leeon3345/k3s-ha-observer/internal/collector"`를 임시 추가해 `go test -count=1 ./internal/archtest` 실행 후 파일 삭제(커밋하지 않음):

```text
--- FAIL: TestPackageBoundaries (0.00s)
    boundary_test.go:114: forbidden import: internal/agent imports internal/collector
          file: internal/agent/zz_ac2_violation.go:3
          allowed module-internal imports for internal/agent: internal/wire
FAIL
FAIL	github.com/leeon3345/k3s-ha-observer/internal/archtest	0.259s
FAIL
```

(종료 코드 1)

### 3. `go list -deps ./cmd/agent` 출력 (AC3)

로컬 Mac 및 `fuzz.yml` CI 로그 양쪽에서 `cmd/agent`의 모듈 내부 의존 패키지는 아래 6개뿐이며 `internal/collector`가 없음을 확인했다.

```text
github.com/leeon3345/k3s-ha-observer/internal/wire
github.com/leeon3345/k3s-ha-observer/internal/agent
github.com/leeon3345/k3s-ha-observer/internal/buildinfo
github.com/leeon3345/k3s-ha-observer/internal/config
github.com/leeon3345/k3s-ha-observer/internal/diag
github.com/leeon3345/k3s-ha-observer/cmd/agent
```

### 4. 경로·`result` JSON 불변 및 기존 테스트 통과 (AC4)

- `wire.Path`(`"/v1/batches"`), `wire.Result`, `wire.ResultApplied` (`"applied"`), `wire.ResultStaleSeq` (`"stale_seq"`), `wire.ResultStaleBoot` (`"stale_boot"`)는 값 변경 없이 `collector`에서 `wire`로 이동했다.
- 오류 코드 상수(`collector.ErrShuttingDown` 등)는 `cmd`·`internal` 검색 결과 Agent가 해석하지 않음을 확인해 `collector`에 유지했다.
- `agent`·`collector`·`cmd/*` 테스트는 import 경로와 `wire.*` 참조만 바꾸고 `-race`로 통과했다.

### 5. 퍼징 및 `fuzz.yml` REST dispatch 결과 (AC5·AC7)

PR 브랜치(`task/003-verification-baseline`) ref로 `workflow_dispatch`를 시도했을 때 기본 브랜치에 워크플로 파일이 없어 HTTP 404가 반환됐고, PR #37 머지 직후 `ref=main`으로 REST dispatch 2회를 실행해 통과했다.

| 대상 | 환경 | 명령 / 실행 링크 | 결과 |
|---|---|---|---|
| `FuzzBatchDecodeValidate` (`./internal/wire`) | 로컬 Mac | `go test ./internal/wire -run='^$' -fuzz=FuzzBatchDecodeValidate -fuzztime=60s` | `execs: 8274759 (138208/sec), new interesting: 545 (total: 561)`, `PASS`, `60.401s` (exit 0) |
| `FuzzBatchDecodeValidate` (`./internal/wire`) | CI `fuzz.yml` | [run 44748782346 / job 136330909409](https://github.com/leeon3345/k3s-ha-observer/actions/runs/44748782346/job/136330909409) | `execs: 1345728 (19927/sec), new interesting: 376 (total: 392)`, `PASS`, `60.788s` (`success`) |
| `FuzzCollectorPost` (`./internal/collector`) | 로컬 Mac | `go test ./internal/collector -run='^$' -fuzz=FuzzCollectorPost -fuzztime=60s` | `execs: 1717978 (10072/sec), new interesting: 302 (total: 309)`, `PASS`, `61.485s` (exit 0) |
| `FuzzCollectorPost` (`./internal/collector`) | CI `fuzz.yml` | [run 44748786392 / job 136330922846](https://github.com/leeon3345/k3s-ha-observer/actions/runs/44748786392/job/136330922846) | `execs: 680312 (7428/sec), new interesting: 205 (total: 212)`, `PASS`, `61.018s` (`success`) |

### 6. 변경 파일과 구현 시 세부 조정

- 변경 파일(13개, `+733 / -84`, 커밋 `a30ee30`): `.github/workflows/ci.yml`, `.github/workflows/fuzz.yml`, `internal/archtest/boundary_test.go`, `internal/wire/wire.go`, `internal/wire/fuzz_test.go`, `internal/collector/collector.go`, `internal/collector/collector_test.go`, `internal/collector/fuzz_test.go`, `internal/agent/agent.go`, `internal/agent/agent_test.go`, `cmd/agent/main_test.go`, `cmd/hub/main.go`, `cmd/hub/main_test.go` (Diff 보관: `Claude outputs/task-003-ci-boundary-fuzz-wire-move.diff`).
- 세부 조정 2건:
  1. Q3("공식 Action 2개만")을 우선해 `fuzz.yml`에서 `actions/upload-artifact`를 쓰지 않고 `if: failure()` 단계에서 `testdata/fuzz/` 입력을 로그로 출력하도록 구현했다.
  2. 선택 대상인 `FuzzCollectorPost`(`./internal/collector`)도 실행할 수 있도록 `fuzz.yml`에 `package` 입력(기본값 `./internal/wire`)을 추가했다.

## Security Considerations

- 워크플로는 읽기 권한만 갖고 Secret을 쓰지 않는다. 포크 PR에 권한이 넘어가는 `pull_request_target`을 쓰지 않는다.
- 서드파티 Action과 staticcheck는 공급망 위험이 있다. 버전을 고정한다(Q2·Q3).
- 비공개 저장소의 Actions 사용 시간은 무료 한도에서 소비된다.

## 승인 전 확인할 질문

| ID | 질문 | 제안 | 결정 (2026-11-20, Human) |
|---|---|---|---|
| Q1 | 번호를 TASK-003으로 쓰는가 (002는 Ring Buffer 예약) | 003 | 003 |
| Q2 | staticcheck를 개발 도구로 허용하는가. `go.mod`에 넣지 않고 CI에서 `go install honnef.co/go/tools/cmd/staticcheck@<버전>`으로 실행 | 허용. go1.27을 지원하는 릴리스를 구현 시 확인해 고정하고 Evidence에 기록 | 허용. 지원 릴리스가 없으면 그 단계만 빼고 사유 기록 |
| Q3 | Action 고정 방식: 커밋 SHA 고정 / 메이저 태그(`@v5`) | SHA 고정(태그는 주석으로 병기) | SHA 고정. 공식 Action 2개만 |
| Q4 | `main` Branch protection에서 CI 통과를 필수로 할 것인가 | 권장. 사람이 GitHub 설정에서 결정 | **지금은 불가**: 비공개 저장소에서 API가 "Upgrade to GitHub Pro or make this repository public"(403)을 돌려줌(2026-11-20 확인). 대신 **머지 절차**: Claude는 PR 머지 전에 REST API로 head 커밋의 check run이 모두 `success`인지 확인하고, 아니면 머지하지 않는다. Pro를 받으면 다시 검토 |
| Q5 | 퍼징·`go list` 실행용 `workflow_dispatch` 워크플로를 추가할 것인가 | 사람 Mac에 Go 1.27이 없으면 추가 | 추가(Scope 1-1). AI가 사람 없이 실행 |
| Q6 | 경계 위반 수정(Scope 3)을 이 Task에 포함하는가 | 포함. 빼면 경계 테스트에 예외를 두어야 한다 | 포함. TASK-004(응답 스키마 통일)보다 먼저 머지 |

## 후속 Task에 넣을 테스트

다른 Task를 작성할 때 해당 Test Plan에 아래 항목을 넣는다. 이 Task에서는 구현하지 않는다.

### TASK-002 (Ring Buffer·재전송·Ack)

- **속성 기반 테스트**(`testing/quick` 또는 `testing.F`, 외부 의존성 없음). 임의의 push·ack·재전송·용량 초과 순서에 대해:
  - 보관 중인 항목의 `seq`는 단조 증가하고 중복이 없다.
  - 보관 개수와 바이트는 상한을 넘지 않는다. 버린 개수는 유실 카운터와 일치한다.
  - ack한 `seq` 이하 항목은 다시 보내지 않는다.
- Hub 중복 판정: 같은 `(agent_id, boot_id, seq)`를 여러 번·뒤섞인 순서로 보내도 한 번만 반영된다(`-race` 포함).

### 탐지 엔진 Task (ADR-006 승인 후)

- **엔진 판정을 순수 함수로 설계한다**: `next(현재 상태, 관측값, 현재 시각) → (다음 상태, 이벤트)`. 시계·I/O를 함수 밖으로 뺀다. 이 설계가 아래 테스트의 전제다.
- 표 기반 테스트: ADR-005·006의 상태 전이 표 전 행.
- 속성 기반 테스트(ADR 승인 시 확정된 값으로 작성):
  - 근거가 3곳 중 2곳 미만이면 DOWN으로 판정하지 않는다.
  - Suspected를 거치지 않고 Unreachable로 가지 않는다(10초 Suspected·15초 Unreachable, ADR-005).
  - 연속 2회 정상 수신 전에는 복구 이벤트를 내지 않는다(ADR-005).
  - 같은 장애에 대해 중복 이벤트를 내지 않는다(중복 억제).

### E1~E5 실험 Task

- 실험 스크립트(사람이 실행)가 장애 주입 시각과 Hub API 응답을 자동으로 기록해, Playbook §9의 시각·지표를 증거 파일로 남긴다.
- Dashboard 스크린샷은 사람의 Mac 브라우저(UTM 네트워크 접근 가능)에서 찍는다. 클라우드 브라우저는 NodePort에 닿지 않는다.
- AI 검증 스크립트의 PASS만으로 판정하지 않는다(과제 요구사항, Playbook §9).

### 선행 확인 (Task 아님)

- TASK-001의 H1~H5(Docker Hub Push → 클러스터 실행)가 미실행이다. 빌드·이미지·실행 경로가 실제로 통과하는지 먼저 확인한다.

## 도입 검토 결과 (2026-11-20)

| 방법 | 결정 | 이유 |
|---|---|---|
| 코드베이스 제약 | 도입 (Scope 2·3) | ADR-001 경계를 테스트로 강제 |
| 린트 규칙 | 도입 (Scope 1: gofmt·vet·staticcheck) | 비용 낮음. golangci-lint는 설정 범위가 넓어 보류 |
| 런타임 검증 | 실험 Task에서 도입 | 과제 채점과 직결. 장애 주입은 사람(Playbook §7 Level 3) |
| 속성 기반 테스트 | TASK-002·엔진 Task에서 도입 | 불변 조건이 분명한 곳만 |
| 퍼징 | `wire`만 도입 (Scope 4) | 외부 입력 경로. 앱 전체 UI 퍼징과 자동 수정 PR은 도입하지 않음 — 범위 과다, "승인된 Task만 구현"(Playbook §4)과 충돌 |
| 형식 검증 (TLA+, Lean) | 도입하지 않음 | 학습 비용 대비 마감이 짧고, 모델이 Go 코드와 연결되지 않으며, 과제는 실험으로 측정한 오탐·미탐을 채점한다. 엔진 순수 함수 + 표·속성 테스트로 대신한다 |
