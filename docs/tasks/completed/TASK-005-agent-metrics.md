# TASK-005: Agent 메트릭 수집 — kubelet Summary, `/proc`, 디스크

- Status: DONE (2026-11-22, Human)
- Related ADR: [ADR-003](../../decisions/ADR-003-metrics-collection-path.md) D1\~D6 (Accepted), [ADR-010](../../decisions/ADR-010-go-build-image.md) TLS 메모 (Accepted)
- Date: 2026-11-20
- Branch: `task/005-agent-metrics`
- 선행: TASK-004 머지
- 패키지: 새 `internal/metrics`(Linux 전용 코드는 `_linux.go` 빌드 태그). 다른 패키지는 건드리지 않는다
- 병렬: 묶음 2의 다른 Task와 동시에 진행 가능

> `APPROVED` 전에는 구현하지 않는다(Playbook §4).

## Objective

ADR-003의 혼합 경로로 노드·Pod·컨테이너 지표를 모아 `[]wire.MetricSample`과 수집 오류를 돌려주는 함수를 만든다.

## Scope / Out of Scope

### Scope

1. **kubelet Summary 클라이언트**
   - `GET https://<hostIP>:10250/stats/summary`. `hostIP`는 설정값(매니페스트가 downward API `status.hostIP`로 넣음, TASK-011).
   - ServiceAccount 토큰 파일을 요청마다 읽는다. 서버 인증서는 Pod의 `ca.crt`로 검증한다. 검증을 끄는 옵션은 만들지 않는다(ADR-003 D2).
   - 제한 시간(제안 3초). 실패는 `metrics_error`(TASK-004 `kind`)로 돌려주고 Heartbeat를 막지 않는다(ADR-003 D5).
   - 응답은 필요한 필드만 디코딩한다.
2. **지표 계산** (ADR-003 D1·D3)
   - Pod·컨테이너 CPU: 누적 CPU 시간 차분 ÷ 측정 시각 차분(Pod 단위는 만들지 않는다 — 아래 결정 기록). 측정 시각이 직전과 같으면 보내지 않는다. 차분이 음수(재시작)면 그 구간을 버리고 새 기준으로 삼는다.
   - 컨테이너 메모리 working set, Pod 네트워크 누적(rx·tx 바이트·오류), Pod·노드 `psi` `some.avg10`.
   - 노드 네트워크: `node.network.interfaces[]` 중 설정한 인터페이스(기본 `enp0s1`).
   - 노드 디스크: `node.fs` 사용량·용량.
3. **`/proc` 직접 읽기** (Linux): `/proc/stat` 누적값 차분으로 노드 CPU 사용률, `/proc/meminfo`로 전체·가용 메모리와 swap 사용량. 파싱은 순수 함수로 분리한다.
4. 샘플의 `observed_at`은 Summary 측정 시각, `/proc` 값은 읽은 시각(ADR-003 D3).
5. **함수 계약**: `Run(ctx)`이 자체 5초 주기로 수집해 최신값을 보관하고, `Latest() ([]wire.MetricSample, *wire.MetricsError)`가 그것을 내준다(TASK-002의 `Metrics`). kubelet 호출(최대 3초)이 배치 tick을 막지 않게 하기 위해서다. 이 주기는 Probe 탐지 지연과 무관하다.

### Out of Scope

| 항목 | 담당 |
|---|---|
| 배치에 싣기·5초 주기 | TASK-002, TASK-012 |
| CPU limit 대비 비율 | Hub(TASK-007 Pod 캐시 + TASK-009 엔진) |
| cgroup 직접 읽기 | ADR-003 D6 조건이 생기면 개정안 |

## 결정 기록

- **Pod 단위 `cpu_usage_cores`는 만들지 않는다** (2026-11-21, Human). TASK-004가 고정한 `wire` 어휘는 이 이름을 컨테이너 대상에만 정의하고, 과제 요구("노드 및 컨테이너/Pod CPU")와 [ADR-006](../../decisions/ADR-006-detection-engine.md) 자원 규칙은 컨테이너 CPU로 충족된다. 대시보드에 Pod 단위 값이 필요하면 Hub가 컨테이너 값을 합친다. 따라서 ADR-003 D1의 "Pod·컨테이너 CPU" 문구는 이 범위에서 컨테이너만 뜻하고, `wire` 어휘를 바꾸지 않는다.
- **`DONE` 전환은 TASK-012 뒤로 미룬다** (2026-11-21, Human). 구현은 PR [#46](https://github.com/leeon3345/k3s-ha-observer/pull/46)으로 머지되고 AC1\~AC4는 CI로 충족됐지만, 남은 AC5는 실클러스터에서 Agent 값과 `kubectl top`을 대조하는 사람 검증이고 Agent가 실제로 kubelet을 호출하는 것은 TASK-012가 배선을 끝낸 뒤다. 그때까지 `active/`에 둔다.

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | [adr-003-review-log §6.2](../../architecture/adr-003-review-log.md) 실측 구조(필드 키, `node.network.interfaces[]`, `psi`, `MemTotal` 3027488kB, CPU 3개)로 만든 **합성 fixture**로 표 기반 테스트가 통과한다. 실제 출력 fixture는 있으면 추가하되 머지 조건이 아니다. amd64 CI에서 돈다 | 테스트 로그 |
| AC2 | 같은 측정 시각 반복 → 샘플 없음, 누적값 감소 → 그 구간 버림, 첫 샘플 → CPU 없음 | 테스트 로그 |
| AC3 | `httptest` TLS 서버로 `401`·`403`·timeout·잘못된 인증서가 각각 `metrics_error.kind`로 분류된다. 토큰 파일 교체 뒤 새 토큰이 쓰인다 | 테스트 로그 |
| AC4 | `GOOS=linux GOARCH=arm64 go vet`·빌드 통과(TASK-003 CI) | CI 링크 |
| AC5 | (TASK-012 뒤, 사람) 클러스터에서 Agent 값과 `kubectl top`을 같은 시각에 비교해 차이를 기록(ADR-003 V5) | 실행 출력 |

## Test Plan

- AI: fixture 기반 테스트, CI.
- 사람: 구현·머지에는 필요 없다. 실클러스터 대조는 AC5(TASK-012 뒤).

## Expected Evidence

- fixture 파일과 출처(날짜·노드), 테스트·CI 링크, 변경 파일과 Diff

## Evidence

Status는 `APPROVED`(2026-11-21, Human)에서 `DONE`(2026-11-22, Human)으로 사람이 정했다. TASK-012가 Agent를 배선했고 AC5의 실클러스터 대조를 기록했다. ADR-003 V5의 허용 범위는 사람이 따로 정한다.

### AC5 — 실클러스터 대조 (사람 실행, 2026-11-22, master-1)

TASK-012가 Agent를 배선한 뒤 `scripts/task-012-check.sh metrics`로 같은 시각의 `kubectl top`과 Hub가 보여 주는 Agent 값을 비교했다(이미지 `sha256:e31b6042…c9a1`, 2회 측정). 허용 범위는 측정 후 정한다는 ADR-003 V5에 따라 판정 없이 차이를 기록한다.

| 측정 (UTC) | 서비스 CPU 차이 | 서비스 메모리 차이 | 노드 CPU 차이 (Agent − top) | 노드 메모리 차이 |
|---|---|---|---|---|
| 03:32:16 | −2.5 \~ +0.9 %p | 0.0 \~ +0.7 %p | master-1 −12.5, master-2 −1.8, master-3 −0.4 | −2.8, −6.1, −3.7 %p |
| 03:45:14 | −1.3 \~ 0.0 %p | 0.0 \~ +0.7 %p | master-1 +4.9, master-2 −1.1, master-3 +1.2 | −3.4, −6.1, −2.9 %p |

- 서비스 값은 컨테이너 limit 대비 비율(서비스의 컨테이너 중 최댓값)로 양쪽 정의가 같다. 11개 서비스 모두 CPU 2.5%p, 메모리 0.7%p 이내였다.
- 노드 메모리는 정의가 다르다(top은 allocatable 대비, Agent는 `(MemTotal−MemAvailable)/MemTotal`).
- master-1 노드 CPU는 부호가 바뀌었다(top 24% 대 Agent 11.5%, 다음 측정에서 top 4% 대 Agent 8.9%). metrics-server의 평균 창과 Agent의 5초 읽기 시차로 보이나 원인은 확인하지 않았다.
- AC5는 기록으로 충족한다. 허용 범위는 사람이 정한다(ADR-003 V5).
