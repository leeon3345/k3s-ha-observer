# TASK-014: conntrack 수집기와 서비스 토폴로지 (보너스 L1\~L3)

- Status: APPROVED (2026-11-24, Human)
- Related ADR: [ADR-011](../../decisions/ADR-011-observed-communication.md) D0\~D6 (Accepted, 조건부 — D2 개정 조건: V1·V12 (c)), [ADR-009](../../decisions/ADR-009-dashboard.md) D3·D6 (Accepted), [ADR-008](../../decisions/ADR-008-permissions-isolation.md) D1·D2·D4·D5·D6·D7 (Accepted), [ADR-007](../../decisions/ADR-007-storage-durability.md) K7 (Accepted), [ADR-001](../../decisions/ADR-001-observer-architecture.md) D2·D3 (Accepted), [ADR-010](../../decisions/ADR-010-go-build-image.md) 라이브러리 정책 (Accepted)
- Date: 2026-11-24
- Branch: `task/014-topology` (wire 변경은 먼저 `task/014-wire-flows`로 별도 PR, Scope 2)
- 선행: TASK-012·015 머지(2026-11-23). 사람이 할 사전 확인 S1\~S4(아래)
- 패키지: 새 `internal/conntrack`(덤프·분류 전 요약), 새 `internal/topology`(Hub 쪽 Edge 집계), `internal/wire`(흐름 배치, 별도 PR), `internal/collector`(`/v1/flows` 수신·수집기 상태), `internal/hub`(연결), `internal/api`(`TopologyEdge` 필드 추가·화면 토폴로지 탭), `cmd/agent`(`--mode=conntrack`), `internal/config`, `internal/archtest`(경계 표 두 줄), `deploy/`(새 `60-collector-daemonset.yaml`, `00`·`10`·`30`), `go.mod`·`go.sum`(`ti-mo/conntrack`), `scripts/`(S1\~S4·검증 스크립트)
- 마감: 12/1 제출. 실험(E1\~E5)과 보고서 시간을 남기려면 이 Task는 **11/27까지 머지**가 목표다. 그래서 범위를 필수(L1·L3 + L2 최소)와 선택으로 나눴다(Scope 끝 "자르는 선")

> `APPROVED` 전에는 구현하지 않는다(Playbook §4). `observer-net` Namespace와 수집기 DaemonSet 적용은 사람이 한다(Playbook §7 Level 3).

## Objective

과제 보너스 L1\~L3(최대 +75)를 실제 통신 관측으로 얻는다. 각 노드의 conntrack 수집기가 연결 흐름을 보내고, Hub가 Pod·Service 캐시로 `호출 workload → 백엔드 workload` 방향성 Edge를 만들어 갱신하며, 대시보드 토폴로지 탭이 Edge를 관측·Probe 출처로 구분해 그린다. 정적 목록 없이 트래픽(ADR-011 D6 `curl` 스크립트)에서 Edge가 생기고 사라지는 것을 E1\~E5와 같은 기록 방식으로 증빙한다.

## 사람이 먼저 할 확인 (S1\~S4, 구현 첫 단계)

ADR-011이 "TASK 첫 단계"로 남긴 검증이다. Claude가 스크립트(`scripts/task-014-precheck.sh`)를 주고 사람이 master 노드에서 돌린다. 결과에 따라 Scope 3·4의 세부가 바뀌므로 **S1\~S3 결과를 받기 전에는 분류 규칙을 확정하지 않는다.**

| # | ADR-011 | 확인 | 결과에 따라 바뀌는 것 |
|---|---|---|---|
| S1 | V16 | 실제 커널(6.8 arm64)에서 `ti-mo/conntrack` `Dump`로 timeout·TCP 상태·status 플래그(`SEEN_REPLY`·`SRC_NAT`·`DST_NAT`)·ID가 읽히는지. 수집기 이미지의 진단 모드(`--mode=conntrack --once`)로 한 번 덤프해 요약을 출력 | 안 되면 `vishvananda/netlink`로 바꿈(D4 대안) |
| S2 | V14 재시험 | 같은 노드에서 수집기 이미지로 (a) UID 0 + `drop:[ALL]`·`add:[NET_ADMIN]` (b) UID 65532 + 같은 설정. `CapEff`를 함께 기록 | 실행 UID 확정(D5 "미결") |
| S3 | V1, V12 (c) | 같은 노드 Pod 호출, Pod의 NodePort 호출에서 출발 노드 항목이 생기는지 | 생기지 않는 경로는 D2 개정 조건대로 후보 키 병합으로 바꾸는 개정안을 올리고 그 경로만 멈춤 |
| S4 | V5(ADR-008) | 수집기(hostNetwork)가 Hub로 보낼 때의 출발 주소 | Hub NetworkPolicy `ipBlock` 값(Scope 7) |

S1·S2는 수집기 바이너리가 있어야 하므로, Claude는 진단 모드만 먼저 넣은 이미지를 한 번 내도록 한다(Scope 1의 첫 커밋).

## Scope / Out of Scope

### Scope

1. **conntrack 수집기** (`internal/conntrack`, `cmd/agent --mode=conntrack`, ADR-011 D1·D4·D5)
   - 10초(`OBSERVER_CONNTRACK_INTERVAL`)마다 host netns conntrack 테이블을 덤프한다. TCP만, 출발지나 목적지가 Pod CIDR·Service CIDR·노드 IP인 항목만 남긴다.
   - 읽기 전용 래퍼: 패키지 밖에는 `Dump`(필요하면 `DumpFilter`)만 노출한다. `Flush`·`Delete`·`Update`·`Create` 호출이 저장소 어디에도 없음을 테스트로 고정한다(AC6).
   - 덤프마다 흐름 요약을 만든다: orig·reply tuple, TCP 상태, status 플래그, 남은 timeout, conntrack ID, "이번 덤프에서 처음 봄". 같은 수집기 실행 세대(`boot_id`)의 이전 덤프에 없던 연결만 새 연결로 센다. 재시작 뒤 첫 덤프는 기준선이라 새 연결로 세지 않는다(ADR-011 D3).
   - 응답 없는 시도: 같은 ID가 연속 두 덤프 동안 `SYN_SENT`·`SEEN_REPLY` 없음이거나 응답 없이 사라지면 센다(D3). `CLOSE`는 오류 지표로 쓰지 않는다.
   - 진단 모드 `--once`: 한 번 덤프하고 요약 통계만 출력한 뒤 끝난다(S1). 항목 내용(IP·포트)은 출력하지 않는다.
2. **wire: 흐름 배치** (`internal/wire`, **별도 PR 먼저**, INDEX 병렬 규칙 2)
   - `FlowBatch`(봉투는 Agent 배치와 같은 형식: `schema_version`·`agent_id`·`boot_id`·`seq`·시각)와 `Flow`(위 요약 필드). 크기 상한·필드 검증·퍼징 대상 추가(TASK-003 규칙).
   - 수신 경로 `POST /v1/flows`. 같은 스키마 버전 안에서 추가만 한다(ADR-001 D3).
3. **Hub 수신** (`internal/collector`, ADR-011 D1, ADR-008 D5 검사 2)
   - `/v1/flows`는 TokenReview 사용자 `system:serviceaccount:observer-net:collector`만 받는다. 주 Agent 토큰으로 흐름을, 수집기 토큰으로 배치를 보내면 403.
   - 수집기 상태(`boot_id`·`seq`·중복 키·마지막 수신·"수집 중단")는 주 Agent 상태와 **따로** 둔다. 흐름 배치는 Heartbeat가 아니다(ADR-005 D1). 같은 노드 이름을 쓰므로 섞으면 boot 교체가 서로를 밀어낸다.
   - 30초(3회) 동안 흐름 배치가 없으면 그 노드 수집기를 "수집 중단"으로 표시한다(Q3).
4. **Edge 집계** (`internal/topology`, ADR-011 D2·D3, 순수 함수 + 표 테스트)
   - 입력: 흐름 배치, K8s Snapshot(Pod·Service·Node). 출력: Edge 목록.
   - 분류 순서(D2): 0) 인프라 제외(노드 IP, 그 노드 `podCIDR`의 `.0`·`.1`) → 1) Pod 출발(그 노드에 배치된 실제 Pod IP, hostNetwork Pod 제외) → 2) 외부 진입(클러스터 밖 출발지, 목적지가 노드 IP이고 포트가 실제 NodePort) → 3) 그 밖은 버림. **출발 노드 항목만 인정**한다(S3 결과로 개정될 수 있음).
   - 매핑: Pod IP → 소유 workload. ReplicaSet은 조회하지 않으므로(ADR-004 D3) 소유자 ReplicaSet 이름에서 Pod 라벨 `pod-template-hash` 접미사를 떼어 Deployment 이름으로 쓴다. 소유자가 없거나 다른 종류면 Pod 이름. ClusterIP:port → Service, 백엔드는 reply 출발지. Edge 키는 `(호출 workload, 백엔드 workload)`, 거친 Service는 `via_service`. `노드 IP:NodePort`면 Service로 매핑하고 백엔드 미상 Edge로 둔다.
   - Observer 발 Edge(출발지가 Agent·수집기 Pod)는 `observer: true`로 표시한다(ADR-011 D6, 화면 기본 숨김).
   - 활성·갱신(L3): 덤프마다 갱신. 마지막 관측 10분 뒤 `idle`, 연결 항목이 사라지면 `gone`. 메모리 상한 1,000개, 넘치면 가장 오래 관측되지 않은 Edge부터 지우고 센다(ADR-007 K7).
   - 품질(L2): 관측 — 1분 새 연결 수, 현재 연결 수(게이지), 응답 없는 시도 수. 능동 Probe — **호출자 Pod가 있는 노드의 Agent → 대상 Service** 연결 RTT p95와 Timeout 여부(TASK-006 결과, 저장소에 이미 있음). 출처를 `observed`/`probe`로 나눠 싣는다(D3).
5. **조회 API와 화면** (`internal/api`, ADR-009 D6)
   - `api.TopologyEdge`에 필드를 더한다: `via_service`, `observer`, `state`(`active`/`idle`/`gone`), `new_conns_1m`, `active_conns`, `failed_attempts_1m`, `probe_timeout`, **`last_activity_at`**(2026-11-28 범위 보완, 아래 Evidence "범위 보완"). 기존 필드(`from`·`to`·`source`·`rtt_ms`·`last_seen_at`)는 그대로. `TopologyNode`에 `meta_only`(메타데이터상 존재, 관측 Edge 없음)를 더한다.
   - 토폴로지 탭: 라이브러리 없이 직접 그린 SVG(ADR-009 D1·D2). 배치는 **결정적 층 배치**(외부 진입 → frontend → 1단계 호출 대상 → 2단계 …, 같은 층은 이름순)로 한다. 힘 기반 배치는 쓰지 않는다(Q4).
   - 표현(D6): 관측 실선 / Probe만 연한 점선 / 실패 빨간 점선(응답 없는 시도가 관측된 Edge) / 의존 구간 의심(후보) 노란 점선, 색은 대상 상태와 Edge 실패 중 나쁜 쪽, 굵기 3단계, 라벨 Probe RTT p95 + "probe", 5분 무관측 흐리게, Observer 발 토글, 범례 상시 표시(라벨 RTT의 의미 포함).
   - 클릭: 노드 → 서비스 상태·근거, Edge → 마지막 관측 시각·새 연결 수·실패 시도. 클릭한 서비스의 들어오고 나가는 경로 강조. 서비스 이름 검색(과제 §9 권장).
   - 수집 중단 노드가 있으면 탭 위에 띠로 알린다(그 노드에서 나가는 Edge의 `idle`과 구분, D2 "남는 위험").
6. **증거 번들**: `Export`에 현재 Edge 목록(K7)을 싣는다(ADR-007 D4). DB 저장은 하지 않는다(Out of Scope).
7. **배포** (`deploy/`, 적용은 사람)
   - `00-namespace.yaml`: `observer-net`, PSA `enforce: privileged`, `warn`·`audit: baseline`(ADR-008 D2).
   - `10-rbac.yaml`: `observer-net:collector` ServiceAccount(RBAC 없음, 토큰 미마운트) + Hub audience projected 토큰(ADR-008 D4). Hub의 TokenReview 허용 사용자에 추가.
   - `60-collector-daemonset.yaml`: `hostNetwork: true`, `drop:[ALL]`·`add:[NET_ADMIN]`, `privileged: false`, `allowPrivilegeEscalation: false`, `readOnlyRootFilesystem: true`, seccomp `RuntimeDefault`, `automountServiceAccountToken: false`, UID는 S2 결과, 이미지는 Hub·Agent와 같은 digest, 인자 `--mode=conntrack`, Hub 주소 `10.43.0.50`. requests·limits는 Agent와 같은 수준으로 시작하고 V9로 조정.
   - `30-networkpolicy-hub.yaml`: Hub ingress에 수집기 출발 주소 `ipBlock`(S4). 값을 넓게 잡아야 하면 멈추고 보고한다(ADR-008 D6 후퇴 조건).
   - `verify.sh`에 수집기 항목(Ready 3/3, 권한·보안 필드, `/v1/flows` 토큰 구분)을 추가한다.
8. **사람용 스크립트**: `scripts/task-014-precheck.sh`(S1\~S4), `scripts/task-014-check.sh`(아래 AC8\~AC10과 ADR-011 V2·V6·V7·V9·V15 기록). 클러스터를 바꾸는 명령은 보여 주기만 한다.

**자르는 선 (마감 대비, 사람 결정 대상 Q5)**

| 등급 | 항목 | 점수 |
|---|---|---|
| 필수 | Scope 1\~4의 Edge 발견·방향·갱신, Scope 5의 실선·점선·색·라벨·범례, Scope 7 | L1 +20, L3 +30, L2 일부 |
| 필수 | 응답 없는 시도 → 빨간 점선, Probe Timeout 표시 | L2 +25의 "장애 Edge" |
| 선택 | 굵기 3단계, 클릭 상세, 경로 강조, 검색, Observer 발 토글 | 권장 항목 |
| 선택 | V9 부하 1시간 측정, V13·V15 | 보고서 한계 절 |

### Out of Scope

| 항목 | 담당 |
|---|---|
| Edge DB 저장(K7 2차) | 3단계 |
| conntrack 이벤트 구독(혼합안) | V15에서 누락이 문제로 확인되면 별도 결정 |
| 수집기 추가 통제(Admission 등) | ADR-008 D7 보류 |
| LoadBalancer·Ingress 진입 경로 | ADR-011 D2 범위 밖 |
| 탐지 엔진이 Edge를 판정 입력으로 쓰는 것 | 범위 밖(엔진 규칙 변경 없음) |

## 함수 계약

- `conntrack.Dump(ctx) ([]Entry, error)` — 읽기 전용 래퍼. `conntrack.Summarize(prev, cur, gen) []wire.Flow` — 순수 함수.
- `topology.Build(prev State, batches []FlowBatchFromNode, snap k8s.Snapshot, probes ProbeView, now time.Time) (State, api.Topology)` — 순수 함수. Hub 엔진 루프와 같은 1초 루프 또는 흐름 수신 때 부른다(Q2).

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | 분류 표 테스트(ADR-011 V10): 노드 IP·`10.42.N.1`·`10.42.N.0` 출발, Agent Probe 출발, 같은 서브넷 외부 클라이언트(`192.168.64.1`), hostNetwork Pod 출발, Pod IP 재사용, 노드 사이 중복 항목(실측 DR-8 값), NodePort 진입·SNAT(V12 값) | 테스트 로그 |
| AC2 | 새 연결 세기: `TIME_WAIT` 항목이 여러 덤프에 보여도 1로, 수집기 재시작 뒤 첫 덤프는 0, 응답 없는 시도는 연속 두 덤프부터 | 테스트 로그 |
| AC3 | L3 갱신: 합성 흐름에서 새 Edge가 다음 덤프에 생기고, 10분 무관측이면 `idle`, 항목이 사라지면 `gone`. 상한 1,000 초과 시 가장 오래된 것부터 제거 | 테스트 로그(가짜 시계) |
| AC4 | 인증 구분: 수집기 토큰으로 `/v1/batches`, Agent 토큰으로 `/v1/flows`는 403. 수집기 상태와 Agent Heartbeat가 섞이지 않는다(같은 노드 이름) | 테스트 로그 |
| AC5 | `wire` 흐름 배치 검증·크기 상한 테스트와 퍼징 대상 추가, 별도 PR로 먼저 머지 | CI 링크 |
| AC6 | 읽기 전용: 저장소에 conntrack 변경 API(`Flush`·`Delete`·`Update`·`Create`) 호출이 없다(테스트로 검사). 진단 모드 출력에 IP·포트가 없다 | 테스트 로그 |
| AC7 | 경계 표에 `internal/conntrack`(→ wire만)·`internal/topology` 두 줄, Agent 쪽 패키지가 Hub 쪽을 import하지 않음, `go.sum` 커밋, CI 통과 | CI 링크 |
| AC8 | (사람) 수집기 3/3 Ready, `verify.sh` 수집기 항목 통과, 수집기 Pod의 보안 필드가 Scope 7과 같음 | 실행 출력 |
| AC9 | (사람, L1·L2) `ob-traffic.sh run` 중 토폴로지 탭에 frontend → 백엔드 Edge가 방향대로 보이고(ADR-011 V2 재현율 표), 라벨에 Probe RTT, E4 차단 중 해당 Edge 표시 변화가 기록된다(V7) | 스크린샷·기록 |
| AC10 | (사람, L3) 트래픽 경로를 새로 만들면(주문 흐름 시작 또는 Deployment 축소·복구) 새 Edge가 20초 안에 생기고, 멈추면 10분 뒤 `idle`(V6) | 스크린샷·기록 |

## Test Plan

- AI: 분류·매핑·세기·갱신 표 테스트(실측 값 fixture), 인증 구분 통합 테스트, wire 퍼징, 읽기 전용 검사, CI.
- 사람: S1\~S4, 이미지 빌드·배포·`observer-net` 적용, AC8\~AC10, V9 부하(선택).

## Expected Evidence

- CI 링크(wire PR·본 PR), S1\~S4 출력, `verify.sh` 출력, 토폴로지 탭 스크린샷(정상·E4·L3 갱신 전후), ADR-011 V2 재현율 표

## Security Considerations

- 수집기는 노드 네트워크 설정을 바꿀 수 있는 신뢰 경계다(ADR-011 D5 잔여 위험). 읽기 전용 래퍼와 테스트는 우리 코드의 실수만 막는다. 보고서 한계 절에 그대로 적는다.
- `observer-net`에 Pod를 만들 수 있는 주체는 관리자(사람)뿐이다. AI는 이 Namespace를 적용·수정하지 않는다.
- 수집기에는 K8s API 권한이 없다. Hub 인증용 projected 토큰만 마운트한다.
- 흐름 데이터에는 IP·포트·연결 상태만 있다. 패킷 내용·헤더는 보지 않는다(`NET_RAW` 없음).
- Hub는 흐름 배치를 검증할 입력으로 다룬다(ADR-001 Security). 침해된 수집기는 가짜 Edge를 보낼 수 있다 — 보고서에 적는다.

## 승인 전 확인할 질문

| ID | 질문 | 제안 | 결정 |
|---|---|---|---|
| Q1 | conntrack 라이브러리 | `github.com/ti-mo/conntrack`(ADR-011 D4, 순수 Go·MIT). S1에서 필드가 안 읽히면 `vishvananda/netlink`로 바꾸고 보고 | 제안대로 (2026-11-24, Human) |
| Q2 | Edge 집계를 언제 부르나 | 흐름 배치를 받을 때마다 그 노드 분만 반영하고, `idle` 판정은 엔진과 같은 1초 루프에서 한다. 집계를 엔진 Step 안에 넣지 않는다(엔진 규칙·결정성 테스트를 건드리지 않게) | 제안대로 (2026-11-24, Human) |
| Q3 | "수집 중단" 기준 | 흐름 배치 3회(30초) 무수신. 주 Agent Heartbeat(15초 Unreachable)와 섞지 않는다 | 제안대로 (2026-11-24, Human) |
| Q4 | 토폴로지 배치 | 결정적 층 배치. 서비스 11개 규모에서 충분하고, 새로고침마다 위치가 바뀌지 않아 스크린샷 비교가 쉽다. 힘 기반 배치는 직접 구현 부담에 비해 이득이 적다 | 제안대로 (2026-11-24, Human) |
| Q5 | 마감 대비 자르는 선 | 위 표의 "필수"만 11/27까지. "선택"은 실험과 보고서가 끝난 뒤 시간이 남으면 같은 Task에서 추가 커밋 | 제안대로 (2026-11-24, Human) |
| Q6 | 수집기 실행 UID | S2 결과로 정한다. UID 0이 필요하면 보고서에 "컨테이너 root = 노드 root"(user namespace 불가) 위험을 적는다 | 제안대로 (2026-11-24, Human) |

## Evidence

작성: 구현 세션(2026-11-25). Status는 `APPROVED`로 둔다. `DONE`은 사람이 정한다. 아래는 AC8\~AC10(사람 실행)을 제외하고 2026-11-25까지 한 일이다. deploy 매니페스트와 사람용 스크립트는 이 문서와 같은 PR에 들어간다.

### PR과 CI

| PR | 내용 | 머지 | CI |
|---|---|---|---|
| [#79](https://github.com/leeon3345/k3s-ha-observer/pull/79) | 승인 기록, 읽기 전용 `internal/conntrack`, 진단 모드 `--mode=conntrack --once`, `task-014-precheck.sh` | `685ae7c` | `verify` success [run 45331569594](https://github.com/leeon3345/k3s-ha-observer/actions/runs/45331569594/job/138233763547) |
| [#80](https://github.com/leeon3345/k3s-ha-observer/pull/80) | wire 흐름 배치 `FlowBatch`·`Flow`·`/v1/flows` (별도 PR, AC5) | `b7929b2` | `verify` success [run 45379058749](https://github.com/leeon3345/k3s-ha-observer/actions/runs/45379058749/job/138392981919), `fuzz` success [run 45379070475](https://github.com/leeon3345/k3s-ha-observer/actions/runs/45379070475/job/138393028885)(`FuzzFlowBatchDecodeValidate` 60초) |
| [#81](https://github.com/leeon3345/k3s-ha-observer/pull/81) | 수집기 본체, Hub `/v1/flows` 수신과 수집기 상태 분리 | `de26c07` | `verify` success [run 45383144472](https://github.com/leeon3345/k3s-ha-observer/actions/runs/45383144472/job/138407087061) |
| [#82](https://github.com/leeon3345/k3s-ha-observer/pull/82) | `internal/topology` 집계, api 필드, Hub 연결 | `cf4f16f` | `verify` success [run 45385923555](https://github.com/leeon3345/k3s-ha-observer/actions/runs/45385923555/job/138416664274). 첫 CI(`4a5656d`)가 `go test -race`에서 `/diag`의 topology 절이 루프 소유 표를 직접 읽는 경쟁을 잡았고, 복사본을 게시하도록 고쳐(`f1793e3`) 재통과 |
| [#83](https://github.com/leeon3345/k3s-ha-observer/pull/83) | 토폴로지 탭(직접 그린 SVG) | `c6d1494` | `verify` success [run 45397164548](https://github.com/leeon3345/k3s-ha-observer/actions/runs/45397164548/job/138455893831) |
| [#84](https://github.com/leeon3345/k3s-ha-observer/pull/84) | 이 Evidence 절, deploy 00·10·30·60, `verify.sh` 수집기 절, `task-014-check.sh` | `a5fe2d6` | `verify` success [run 45641213247](https://github.com/leeon3345/k3s-ha-observer/actions/runs/45641213247/job/139300042026) |

로컬 실행(Mac, go1.27.4): 각 PR마다 `gofmt -l .` 출력 없음, `go vet ./...`(linux/arm64 포함)·`staticcheck ./...`·`go test -race -count=1 ./...` 종료 코드 0. Linux 전용 테스트(`internal/conntrack`의 `convert_linux_test.go`)는 `golang:1.27.4-bookworm`(linux/arm64) 컨테이너에서 실행했다. 판정은 CI다.

### 사람 결정과 변경 범위

| 결정 | 근거 |
|---|---|
| TASK-014 APPROVED, Q1\~Q6 제안대로 | 2026-11-24, Human |
| 경계 표: 새 두 행(`internal/conntrack`→wire만, `internal/topology`) 외에 기존 행 `cmd/agent`에 `internal/conntrack`, `internal/hub`에 `internal/topology` 허용을 한 항목씩 더함 | 2026-11-24, Human. 두 줄만이면 `cmd/agent`가 conntrack을 부를 수 없어 멈추고 물어 승인받았다 |
| 외부 라이브러리는 `ti-mo/conntrack v0.6.0`만 직접 추가. `go.mod`의 전이 의존 `ti-mo/netfilter`, `mdlayher/netlink`·`socket`, `josharian/native`, `golang.org/x/{net,sys,sync}`, `pkg/errors`, `go-cmp`는 그 라이브러리가 끌고 온 것 | Q1 |

### 사람 사전 확인 S1\~S4 (2026-11-24, 사람 실행, master-1, 이미지 `sha256:6f983162…`)

수집기 이미지의 진단 모드(`--mode=conntrack --once`, 개수만 출력)와 `scripts/task-014-precheck.sh`로 했다. Namespace는 임시 `observer-net-precheck`(PSA `privileged`)다.

**S1 (V16) — 필드가 읽힌다. `ti-mo/conntrack`을 그대로 쓴다.** 노드 master-1, UID 0.

| 항목 | 첫 덤프 | NodePort 트래픽 뒤 두 번째 덤프 |
|---|---|---|
| TCP 항목 | 723 | 738 |
| 상태 | ESTABLISHED 122, TIME_WAIT 586, CLOSE 15 (알 수 없음·누락 0) | ESTABLISHED 119, TIME_WAIT 602, CLOSE 17 |
| `SEEN_REPLY`·`ASSURED`·`CONFIRMED` | 723·723·723 | 738·738·738 |
| `DST_NAT` | 288 | 313 |
| `SRC_NAT` | 0 (그때 masquerade 트래픽 없음) | 20 |
| timeout | 722개가 0 초과, 최대 86399 s | 735개, 최대 86400 s |
| ID | 723개 모두 0이 아니고 서로 다름 | 738개 |

`nf_conntrack_tcp_timeout_established`는 읽기 전용 rootfs에서 86400으로 읽혔다(ADR-011 D2 "활성 판정").

**S2 (V14 재시험) — 수집기 실행 UID는 0이다(Q6).** 같은 노드(master-1)에서 같은 이미지, `drop:[ALL]`·`add:[NET_ADMIN]`·`allowPrivilegeEscalation:false`·RO rootfs·seccomp `RuntimeDefault`·토큰 미마운트.

| Pod | 덤프 | UID | CapEff | CapPrm | CapBnd |
|---|---|---|---|---|---|
| ct-diag-root | 성공(723개) | 0 | `0000000000001000` | `0000000000001000` | `0000000000001000` |
| ct-diag-nonroot | `netlink receive: operation not permitted` | 65532 | `0000000000000000` | `0000000000000000` | `0000000000001000` |

비루트에서는 `NET_ADMIN`(비트 12)이 bounding set에는 있지만 effective에는 올라오지 않았다(`CapAmb` 0). 파일 capability(`setcap`)는 `allowPrivilegeEscalation: false`와 맞지 않는다(ADR-011 D5). 그래서 `deploy/60`은 `runAsUser: 0`이고, 보고서 한계 절에 "컨테이너 root = 노드 root(user namespace는 hostNetwork와 병용 불가)" 위험을 적는다. ADR-011 V14의 미결("`CapEff` 미기록")이 이것으로 닫힌다.

**S3 (V1, V12 c) — 출발 노드 항목이 모든 경로에서 생긴다. D2 개정은 필요 없다.** `kubectl debug node`(netshoot의 `conntrack`)로 봤다. 처음에는 `default`의 PSA baseline이 디버그 Pod를 거부했고, `observer-net-precheck`에서 실행하도록 스크립트를 고쳤다(`7929b29`).

- 같은 노드 Pod 호출(V1): master-1의 frontend(`10.42.0.51`) → recommendationservice ClusterIP `10.43.216.131:8080`, reply 출발지 `10.42.0.52`(같은 노드 Pod). 출발 노드(master-1)에 항목이 있다. 같은 시험에서 frontend → cart·ad·currency·productcatalog(master-3 백엔드, 다른 노드 호출)도 출발 노드에 항목이 있고 reply 출발지가 백엔드 Pod IP였다(DR-8과 같다). checkoutservice 출발 항목은 주문이 없어 0개였다(V1 통과에는 쌍 하나면 충분하다).
- Pod의 NodePort 호출(V12 c): 클라이언트 Pod `10.42.0.68`(master-1)이 자기 노드 `192.168.64.11:30349`와 다른 노드 `192.168.64.12:30349`를 호출. 둘 다 master-1에 항목이 있다.
  - 자기 노드 NodePort: reply 출발지 `10.42.0.51`(frontend Pod), reply 목적지 `10.42.0.1`. **백엔드가 보인다.**
  - 다른 노드 NodePort: reply 출발지 `192.168.64.12:30349`(`노드 IP:NodePort` 그대로), reply 목적지 `192.168.64.11`. **아직 변환 전이라 백엔드가 안 보인다.** ADR-011 D2의 추론이 맞았다. `internal/topology`는 이 경우 Service 이름을 목적지로 하는 "백엔드 미상" Edge를 만든다.
- 받는 노드 쪽 항목(master-2 `--dport 30349`)은 디버그 Pod 이미지를 받는 중이라 조회하지 못했다. D2가 버리는 쪽이라 결정에는 필요 없다.
- `frontend-external`은 `LoadBalancer`, `externalTrafficPolicy=Cluster`, NodePort 30349(V12 a). `net.bridge.bridge-nf-call-iptables = 1`(V1 전제).

**S4 (ADR-008 V5) — Hub가 보는 수집기 출발 주소는 노드 Pod 대역의 `.0`·`.1`이다.** Hub는 master-3. hostNetwork 시험(`curl http://10.43.0.50:8080/` 뒤 `conntrack -L -d 10.43.0.50`).

| 보낸 노드 | 출발 항목 | Hub가 본 출발지(reply 목적지) | 관측 |
|---|---|---|---|
| master-3(Hub와 같은 노드) | `src=192.168.64.13 dst=10.43.0.50` | `10.42.2.1`(cni0) | `TIME_WAIT [ASSURED]`: 연결이 끝까지 됨 |
| master-1(다른 노드) | `src=192.168.64.11 dst=10.43.0.50` | `10.42.0.0`(master-1의 flannel) | `SYN_SENT [UNREPLIED]`: 정책에 막힘 |

같은 노드에서 통과한 것은 노드가 자기 노드의 Pod로 보내는 트래픽을 NetworkPolicy가 막지 않기 때문으로 **추정**한다(미확인). `30-networkpolicy-hub.yaml`에는 노드별 `10.42.N.0/32`·`10.42.N.1/32` 6개(N=0,1,2)를 넣는다. Hub가 다른 노드로 옮겨도 같은 노드 경로가 `.1`로 바뀔 뿐이라 이 6개로 덮인다. `/16` 같은 넓은 값은 필요 없어 ADR-008 D6의 후퇴 조건에 걸리지 않는다. **이 값이 K3s 정책 엔진에서 실제로 먹는지는 `verify.sh`의 수집기 항목(수집기 → Hub `/v1/flows` 200)이 판정한다.**

### AC별 판정 (2026-11-25 현재)

| ID | 판정 | 근거 |
|---|---|---|
| AC1 | 충족 | `internal/topology` `TestClassify`(표): DR-8(호출 노드 항목은 Edge, 받는 노드 사본은 버림), V12(외부 → NodePort 진입, `10.42.N.0` 사본, 자기·다른 노드 NodePort), `10.42.N.0`·`.1`·노드 IP 출발, Agent Probe 출발(Observer 발), 같은 서브넷 외부 클라이언트 `192.168.64.1`(API 포트는 진입 아님), hostNetwork Pod 출발, Pod IP 재사용(두 Pod가 보고한 주소는 미상), 캐시 변경 `TestClassifyFollowsTheCache`, 워크로드 이름 `TestWorkloadNames` |
| AC2 | 충족 | `internal/conntrack` `track_test.go`: `TestTimeWaitEntryIsCountedOnce`(12번 덤프에 1), `TestFirstDumpIsABaseline`(첫 덤프·재시작 뒤 첫 덤프 0), `TestUnansweredFromTheSecondDump`, `TestUnansweredThatVanishes`, `TestAnsweredBetweenDumpsIsNotUnanswered`, `TestCloseIsNotAnErrorSignal`, `TestReusedIDWithOtherTuplesIsNew` |
| AC3 | 충족 | `topology_test.go`(가짜 시계): `TestNewEdgeAppearsAtTheNextDump`, `TestIdleAfterTenMinutesAndGoneWhenTheEntryLeaves`, `TestActivityRestartsTheIdleClock`, `TestSilenceDoesNotMakeAnEdgeGone`, `TestTheEdgeLimitDropsTheLeastRecentlyObserved`(상한 3으로 줄여 제거와 카운터), `TestNewConnectionsAndFailuresAreOverTheLastMinute` |
| AC4 | 충족 | `collector/flows_test.go`: `TestEachPathTakesOnlyItsOwnAccount`(수집기 토큰 `/v1/batches` 403, Agent 토큰 `/v1/flows` 403), `TestCollectorStateAndAgentHeartbeatDoNotMix`(같은 노드 이름, boot 교체 독립). `hub_test.go`: 실제 검증기 + 가짜 API 서버의 `TestFlowPathTakesOnlyTheCollectorAccount`, `TestFlowBatchBecomesAnEdge` |
| AC5 | 충족 | `wire/flows_test.go`(검증 표, 개수 경계, 최악 크기 × 2000이 1 MiB 안에 들어감, 라운드트립), `FuzzFlowBatchDecodeValidate`, #80 머지 전에 CI `fuzz` 60초 success |
| AC6 | 충족 | `conntrack/readonly_test.go`: 변경 API 호출이 없음을 소스 검사(`TestWrapperCallsNoMutatingMember`, `TestOnlyTheWrapperImportsNetlink`, `TestNoExportedMutatingName`, 검사기 자체의 변이 테스트). `diag_test.go` `TestOnceOutputHasNoAddressOrPort`: 진단 모드 출력에 IP·포트 없음. 실제 클러스터 출력(S1)에서도 개수만 나왔다 |
| AC7 | 충족 | 경계 표에 `internal/conntrack`·`internal/topology` 두 행, Agent 쪽 패키지가 Hub 쪽을 import하지 않음(`TestPackageBoundaries`), `go.sum` 커밋, CI `verify` success(위 표) |
| AC8 | 충족 | 사람 실행 2026-11-25, master-1. 새 이미지 적용 뒤 `verify.sh` PASS 51 / FAIL 0, `task-014-check.sh ac8` Ready 3/3. 아래 "새 이미지 적용 기록" |
| AC9 | **부분(2026-11-28)**: V2 재현율 16/16 = 100%·정밀도 16/16 = 100%와 "RTT 모두 표시" 토폴로지 스크린샷은 있다(아래 "V2 재실행"). `v7`(E4 중 화면 변화)은 미실행 | `task-014-check.sh v2`와 토폴로지 탭 스크린샷을 받았다. E4는 실험 단계에서 한다 |
| AC10 | 미실행(사람) | `task-014-check.sh v6 appear|idle` |

### 남는 일과 제한

- **사람**: 새 이미지 빌드(`scripts/build-push.sh`)와 digest 커밋, `observer-net` 등 적용, AC8\~AC10, V9 부하(선택), V13·V15(선택). 이미지가 바뀌면 Hub·Agent가 재시작되므로 실험 기록 시점에 맞춘다.
- **제한 1 — 전송 실패한 배치의 세기 누락**: 수집기는 재시도하지 않는다(배치가 전체 표라서 다음 것이 대신한다). 전송이 실패한 그 한 번의 `new`·`unanswered` 표시는 다음 배치로 넘어가지 않아 새 연결 수·응답 없는 시도 수가 그만큼 빠진다.
- **제한 2 — Probe만 대상은 선이 아니라 상자**: Probe는 호출자가 누군지 알려 주지 않아 "Probe만 알려진" Edge를 만들 수 없다. 그래서 모든 Edge는 `source: observed`이고, ADR-009 D6의 "Probe로만 알려진 대상은 연한 점선"은 관측된 연결이 없는 서비스를 연한 점선 상자로 그리는 것으로 구현했다.
- **제한 3 — DaemonSet 소유자 이름**: Task 본문은 소유자가 없거나 ReplicaSet이 아니면 Pod 이름을 쓰라고 했지만, 기존 `k8s.WorkloadName`과 같게 DaemonSet·StatefulSet Pod는 소유자 이름을 쓴다. 재시작마다 Edge가 새로 생기지 않게 하려는 것이다(사람 확인 대기).
- **제한 4 — 활동이 있는데 idle로 나온 일시적 관찰**: 2026-11-28 08:32·08:42 KST에 `frontend → productcatalogservice`가 연결이 살아 있는데(conntrack 확인) `idle`이었고, 09:02 이후 재현되지 않았다. 노드 시계 조정(08:03)과 시간이 겹치나 인과는 검증하지 않았고 원인은 미확정이다. ADR-011 V13(keepalive로 active가 오래 남는 경우)과 반대 방향이다. 결함이 아니라 미해결 관찰로 두고 Edge별 `last_activity_at`으로 추적한다("idle 관찰의 후속").
- Pod IP 재사용은 호출 시점의 캐시로 분류해 재사용 직후 한 번 오분류할 수 있다. 출발 노드 항목이 없는 연결은 백엔드 노드 항목으로 대신 만들지 않으므로 누락된다(ADR-011 D2 "남는 위험").
- Edge는 메모리에만 있다(ADR-007 K7 1차). 증거 번들에는 현재 Edge 목록이 실린다. DB 저장은 3단계.
- 수집기는 노드 네트워크 설정을 바꿀 수 있는 신뢰 경계이고 UID 0이다. 읽기 전용 래퍼와 테스트는 우리 코드의 실수만 막는다. 침해된 수집기는 가짜 Edge를 보낼 수 있다. 보고서 한계 절에 적는다.

### 첫 적용 기록 (2026-11-25, 사람 실행, master-1, 이미지 digest 갱신 전)

`deploy/60`을 이전 digest(`sha256:eb1bb353…`, TASK-015 이미지)로 적용했을 때의 결과다. 새 이미지를 올리기 전이라 실패가 예상된 것이고, **ipBlock은 아직 판정하지 못했다.**

- `apply.sh --dry-run`과 `apply.sh`: `observer-net`·`collector` SA 생성, `observer-hub-ingress` configured(ipBlock 6개). 60의 서버 dry-run은 `observer-net`의 PSA `warn: baseline`이 "NET_ADMIN, hostNetwork"를 경고했고(의도한 경고) 통과했다.
- 수집기 3개 모두 CrashLoop: 로그 `agent: invalid configuration: flag provided but not defined: -mode`. 이전 이미지에 `--mode=conntrack`이 없어서다.
- `verify.sh`: PASS 44, FAIL 7. V1·V2·V4·V6·V10과 수집기 절의 PSA 라벨, 서버 dry-run, 보안 필드 14개, RBAC 없음은 PASS. V4의 허용·차단 쌍(수집 포트 8080: 허용 출발지 REACHED, `default`의 Pod BLOCKED)도 ipBlock 추가 뒤에 그대로 PASS. FAIL 7개는 모두 이전 이미지의 결과다: 수집기 Ready 0/3과 재시작 5회, Hub가 `/v1/flows`에 404(Agent 토큰 403과 무토큰 401을 판정하지 못함), Hub `/diag`에 수집기 행 없음 3개.
- 새 이미지(`sha256:aa416350…`)로 40·50·60을 같이 올린 뒤 같은 스크립트를 다시 실행해 판정한다. 그 결과는 이 절 아래에 이어 적는다.

### 새 이미지 적용 기록 (2026-11-25, 사람 실행, master-1, 이미지 `sha256:aa416350…`, 커밋 `a5fe2d6`)

PR #85로 `deploy/40·50·60`의 digest를 같이 바꾼 뒤 `apply.sh`. Hub(Recreate)와 Agent가 재시작됐고, 수집기는 새 Pod로 교체됐다. `rollout status` 세 개 모두 성공.

- `verify.sh`: **PASS 51, FAIL 0, SKIP 0.** 이전 적용의 FAIL 7개가 모두 사라졌다.
  - 수집기 Ready 3/3, 재시작 없음. 보안 필드 14개, collector RBAC 없음(list pods·get secrets·create tokenreviews 모두 no).
  - `/v1/flows`: Agent 토큰 **403**, 토큰 없음 **401**. `/v1/batches`: 수집기 토큰 **403**.
  - Hub `/diag`의 수집기 표: master-1·2·3 모두 `OK`(적용됨, 중단 아님). 마지막 배치 `seq=9`, 항목 수 606·557·620, `dropped=0`, 나이 3초. 카운터 `applied=24 duplicate=0 forbidden=1 unauthenticated=1 rejected=0 too_large=0`(`forbidden`·`unauthenticated` 각 1은 이 스크립트가 보낸 시험 요청).
  - V4 허용·차단 쌍은 ipBlock이 들어간 뒤에도 그대로: 허용 출발지 8080 REACHED, `default`의 Pod BLOCKED.
- **ipBlock 판정: 이 K3s 정책 엔진에서 먹는다.** 세 노드(Hub는 master-3)의 수집기가 모두 Hub 수집 포트에 닿았다. 다른 노드(master-1·2)는 flannel `.0`, Hub와 같은 노드(master-3)는 cni0 `.1`로 오는데 `10.42.N.0/32`·`10.42.N.1/32` 6개만으로 통과했고 넓은 값은 필요 없었다. S4에서 "추정"으로 남긴 같은 노드 경로도 이 6개 안에서 통과한 것으로 확인됐다(`.1` 항목이 정책에서 필요했는지, 같은 노드가 정책을 건너뛰는지는 이 결과만으로는 가르지 못한다).
- 수집기 로그: 각 수집기는 시작 직후 첫 배치 한 번이 `flow batch not delivered (request failed)`였다. Hub가 같은 시각에 교체되는 중이었기 때문으로 보며(Recreate), 재시도 없이 다음 덤프(10초 뒤)부터 전부 적용됐다(1분 시점 `dumps=7 sent=6 applied=6 send_failures=1`). 제한 1(전송 실패 배치의 세기 누락)의 실제 사례다. 첫 배치는 기준선이라 새 연결 세기에는 영향이 없었다.
- 수집기 버전 `sha-a5fe2d6`. 수집기·Hub·Agent가 같은 이미지다.

### V2 첫 실행 (2026-11-28 08:32 KST, 사람 실행, master-1, 이미지 `sha256:686189fc…`, 주문 트래픽 중)

`ob-traffic.sh run`을 주문 포함(`OB_ORDER_EVERY=3`)으로 켠 뒤 `KUBECTL="sudo k3s kubectl" scripts/task-014-check.sh v2` 출력. 앞서 11/27에는 주문이 카드 번호 형식 때문에 `422`로 거부돼 결제 경로 Edge가 한 번도 관측되지 않았다(TASK-016 Evidence, PR #96).

| 기대 Edge | 상태 | via | new1m | open | fail |
|---|---|---|---|---|---|
| external → frontend | active | yes | 50 | 0 | 0 |
| frontend → adservice | active | yes | 0 | 1 | 0 |
| frontend → cartservice | active | yes | 0 | 1 | 0 |
| frontend → checkoutservice | active | yes | 0 | 1 | 0 |
| frontend → currencyservice | active | yes | 0 | 1 | 0 |
| frontend → productcatalogservice | **idle** | yes | 0 | 1 | 0 |
| frontend → recommendationservice | active | yes | 0 | 1 | 0 |
| frontend → shippingservice | **MISSING** | | | | |
| checkoutservice → cartservice·currencyservice·emailservice·paymentservice·productcatalogservice·shippingservice | 6개 모두 active | yes | 0 | 1 | 0 |
| recommendationservice → productcatalogservice | active | yes | 0 | 1 | 0 |
| cartservice → redis-cart | active | yes | 0 | 2 | 0 |

- **재현율 15/16 = 94%**, **정밀도 15/19 = 79%**. 기대 목록에 없는 4개는 `kube-system/{coredns, local-path-provisioner, metrics-server, traefik} → default/kubernetes`(`via=default/kubernetes`)다. 실제 호출이고 오분류가 아니다. 이 Edge들은 Q5로 `system` 처리돼 화면 기본에서 숨겨지므로 앱 Edge만 보면 정밀도는 15/15다. `v2`가 이를 정밀도 분모에 넣었기 때문에 스크립트를 고쳤다(`system` Edge는 "left out"으로 따로 센다).
- **MISSING `frontend → shippingservice`의 원인(추정)**: 이 호출은 프런트엔드가 **장바구니 화면을 볼 때** 배송 견적을 물을 때 생긴다. `ob-traffic.sh`는 장바구니에 담기(`POST /cart`)만 하고 화면(`GET /cart`)은 보지 않아서 주문의 `checkoutservice → shippingservice`만 있었다. `ob-traffic.sh`가 담은 뒤 `GET /cart`를 한 번 하도록 고쳤다(로그 열 형식은 그대로). 다시 `v2`를 돌려 15/16이 16/16이 되는지 확인해야 한다.
- **미해결 관찰 `frontend → productcatalogservice`가 `idle`**: 마지막 관측은 최신이고 열린 연결도 1개이며, 트래픽은 상품 화면마다 이 서비스를 부른다. 그런데 상태는 `idle`이다. 다른 Edge(예: `frontend → adservice`)는 같은 조건에서 `active`다. 원인은 모른다. "활성 판정"(ESTABLISHED 항목의 남은 timeout이 최대값에서 60초 이내)이 이 연결에서 안 맞는 경우일 수 있다. 다음 실행에서 계속 `idle`이면 그 Edge의 conntrack 항목(남은 timeout)을 확인한다.
- 수집기 중단 노드 없음.

### V2 재실행 (2026-11-28 08:42:51 KST, 사람 실행, master-1, 이미지 `sha256:686189fc…`, `GET /cart` 포함 트래픽)

PR #97의 `ob-traffic.sh`(주문마다 `GET /cart`)와 `task-014-check.sh v2`(system Edge를 정밀도에서 뺌)로 다시 실행했다.

| 기대 Edge | 상태 | new1m | open | fail |
|---|---|---|---|---|
| external → frontend | active | 49 | 0 | 0 |
| frontend → adservice·cartservice·checkoutservice·currencyservice·recommendationservice | 5개 모두 active | 0 | 1 | 0 |
| frontend → productcatalogservice | **idle** | 0 | 1 | 0 |
| frontend → shippingservice | **active (새로 관측)** | 1 | 1 | 0 |
| checkoutservice → cartservice·currencyservice·emailservice·paymentservice·productcatalogservice·shippingservice | 6개 모두 active | 0 | 1 | 0 |
| recommendationservice → productcatalogservice | active | 0 | 1 | 0 |
| cartservice → redis-cart | active | 0 | 2 | 0 |

- **재현율 16/16 = 100%, 정밀도 16/16 = 100%.** 숨긴 Edge: observer 14, system 4. 수집기 중단 노드 없음.
- **원인 확인**: 첫 실행의 MISSING `frontend → shippingservice`는 `ob-traffic.sh`가 장바구니 화면(`GET /cart`)을 보지 않아서였고, 화면을 보게 한 뒤 바로 생겼다(`new1m` 1).
- **미해결(2026-11-28 후속은 아래 "idle 관찰의 후속")**: `frontend → productcatalogservice`는 이번에도 `idle`이다(마지막 관측은 최신, 열린 연결 1, 트래픽은 매 라운드 이 서비스를 부른다). 두 번 연속 같은 결과라 일시적 현상이 아니다. 원인은 모른다. **이 Edge가 "활성 판정" 기준에서 계속 비활성으로 나오는 이유**를 확인해야 한다(그 연결의 conntrack 남은 timeout이 packet마다 최대값으로 돌아가는지). 이것이 `idle` 판정 오류라면 AC10의 `v6 idle`(트래픽을 멈추면 10분 뒤 idle) 해석에도 영향이 있다.

### 범위 보완: Edge에 last_activity_at (2026-11-28, Design 결정, Human 승인)

- **결정**: Design 세션이 `frontend → productcatalogservice`의 idle 관찰(아래)을 결함이 아니라 "미해결 관찰"로 기록하고, 원인을 따라갈 수 있게 보조 수단 **하나만** 승인했다. `/api/v1/topology`의 Edge에 `last_activity_at`(마지막 활동으로 판정된 시각, RFC3339 UTC)을 더한다. 승인: Human, 2026-11-28. TASK-014 Status는 APPROVED를 유지한다.
- **범위**: 서비스 이름 단위 값이다. IP·포트는 없고 AC6과 충돌하지 않는다. 흐름별 상태·남은 timeout 노출, `/diag` 확장, ADR-011 D2 개정, `nf_conntrack_acct` 도입은 승인되지 않았다(새 기능, 마감 12/1).
- **구현**: `api.TopologyEdge.LastActivityAt`(`json:"last_activity_at,omitzero"`). 값은 idle·active 판정에 쓰는 `lastActivity`와 같은 값이다(별도 계산 없음). 대시보드는 Edge 상세에 "마지막 활동 HH:MM:SS KST (N 전)"을 보이고 값이 없으면 줄을 숨긴다.
- **테스트**: (a) 활동 있는 덤프가 값을 갱신한다, (b) 활동 없는 덤프는 값을 바꾸지 않고 `last_seen_at`만 움직인다, (c) 마지막 활동 + 10분을 넘기면 `idle`이고 값은 그대로다. 구현을 `last_seen`으로 바꾸면 (b)(c)가 실패하는 것을 확인했다. UI는 Chromium에서 값이 있는 Edge와 없는 Edge를 눌러 확인했다.
- **사람이 쓰는 수단**: `scripts/clock-check.sh`(Mac에서 세 노드와 시계 비교, 고치는 명령은 보여 주기만 함), `task-014-check.sh v6 check FROM TO`(트래픽을 멈추기 전에 Edge가 active이고 `last_activity_at`이 최근인지), `v6 watch FROM TO`(30초 간격 12분, 상태·`last_activity_at`·새 연결을 기록하고 idle이 된 시각을 `last_activity_at + 10분`과 대조). 토큰은 환경변수 `TOKEN`이나 Secret에서 읽고 파일에 남기지 않는다. 스크립트는 가짜 Hub·가짜 ssh로 확인했다(구버전 Hub는 NOT READY로 알린다).

### idle 관찰의 후속 (2026-11-28)

- **관찰**: 08:32·08:42 KST의 `v2`에서 `frontend → productcatalogservice`만 `idle`(새 연결 0, 열린 연결 1, `last_seen_at` 최신).
- **Development의 확인**: ① master-1에서 `conntrack -L -d <productcatalog ClusterIP>`를 10초 간격으로 두 번: frontend Pod의 ESTABLISHED 항목의 남은 timeout이 86399 → 86398로, 패킷이 오가며 최대값으로 돌아온다. ② `nf_conntrack_tcp_timeout_established`와 세 수집기 로그의 `established_timeout_s`가 모두 86400이다. ③ 같은 입력(남은 timeout 86399, 최대 86400, 새 연결 없음)을 15분 동안 `topology.Build`에 넣는 임시 테스트는 Edge를 `active`로 둔다. 즉 판정 규칙·최대값 읽기는 원인이 아니다.
- **Design의 확인**(09:02\~09:04 KST, `/api/v1/topology` 8회 조회): 이 Edge는 매번 `active`였고 Edge 34개가 모두 `active`였다. 08:32·08:42의 idle은 지속되지 않았고 09:02 이전에 저절로 풀렸다. `last_seen_at`은 모든 Edge에서 같은 값(배치 수신 시각)이라 Edge별 활동 근거로 쓸 수 없다.
- **유력하지만 검증하지 않은 원인**: 08:03 KST의 노드 시계 조정(맥북 슬립 뒤 UTM VM 시계 보정). idle 관찰이 조정 뒤 30\~40분 안에만 있었다. 인과는 검증하지 않았고, 이 Edge 하나만 idle이었던 이유는 설명되지 않는다.
- **제한 4로 기록**(위 "남는 일과 제한").
