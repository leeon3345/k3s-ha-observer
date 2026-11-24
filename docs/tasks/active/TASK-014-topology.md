# TASK-014: conntrack 수집기와 서비스 토폴로지 (보너스 L1~L3)

- Status: APPROVED (2026-11-24, Human)
- Related ADR: [ADR-011](../../decisions/ADR-011-observed-communication.md) D0~D6 (Accepted, 조건부 — D2 개정 조건: V1·V12 (c)), [ADR-009](../../decisions/ADR-009-dashboard.md) D3·D6 (Accepted), [ADR-008](../../decisions/ADR-008-permissions-isolation.md) D1·D2·D4·D5·D6·D7 (Accepted), [ADR-007](../../decisions/ADR-007-storage-durability.md) K7 (Accepted), [ADR-001](../../decisions/ADR-001-observer-architecture.md) D2·D3 (Accepted), [ADR-010](../../decisions/ADR-010-go-build-image.md) 라이브러리 정책 (Accepted)
- Date: 2026-11-24
- Branch: `task/014-topology` (wire 변경은 먼저 `task/014-wire-flows`로 별도 PR, Scope 2)
- 선행: TASK-012·015 머지(2026-11-23). 사람이 할 사전 확인 S1~S4(아래)
- 패키지: 새 `internal/conntrack`(덤프·분류 전 요약), 새 `internal/topology`(Hub 쪽 Edge 집계), `internal/wire`(흐름 배치, 별도 PR), `internal/collector`(`/v1/flows` 수신·수집기 상태), `internal/hub`(연결), `internal/api`(`TopologyEdge` 필드 추가·화면 토폴로지 탭), `cmd/agent`(`--mode=conntrack`), `internal/config`, `internal/archtest`(경계 표 두 줄), `deploy/`(새 `60-collector-daemonset.yaml`, `00`·`10`·`30`), `go.mod`·`go.sum`(`ti-mo/conntrack`), `scripts/`(S1~S4·검증 스크립트)
- 마감: 12/1 제출. 실험(E1~E5)과 보고서 시간을 남기려면 이 Task는 **11/27까지 머지**가 목표다. 그래서 범위를 필수(L1·L3 + L2 최소)와 선택으로 나눴다(Scope 끝 "자르는 선")

> `APPROVED` 전에는 구현하지 않는다(Playbook §4). `observer-net` Namespace와 수집기 DaemonSet 적용은 사람이 한다(Playbook §7 Level 3).

## Objective

과제 보너스 L1~L3(최대 +75)를 실제 통신 관측으로 얻는다. 각 노드의 conntrack 수집기가 연결 흐름을 보내고, Hub가 Pod·Service 캐시로 `호출 workload → 백엔드 workload` 방향성 Edge를 만들어 갱신하며, 대시보드 토폴로지 탭이 Edge를 관측·Probe 출처로 구분해 그린다. 정적 목록 없이 트래픽(ADR-011 D6 `curl` 스크립트)에서 Edge가 생기고 사라지는 것을 E1~E5와 같은 기록 방식으로 증빙한다.

## 사람이 먼저 할 확인 (S1~S4, 구현 첫 단계)

ADR-011이 "TASK 첫 단계"로 남긴 검증이다. Claude가 스크립트(`scripts/task-014-precheck.sh`)를 주고 사람이 master 노드에서 돌린다. 결과에 따라 Scope 3·4의 세부가 바뀌므로 **S1~S3 결과를 받기 전에는 분류 규칙을 확정하지 않는다.**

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
   - `api.TopologyEdge`에 필드를 더한다: `via_service`, `observer`, `state`(`active`/`idle`/`gone`), `new_conns_1m`, `active_conns`, `failed_attempts_1m`, `probe_timeout`. 기존 필드(`from`·`to`·`source`·`rtt_ms`·`last_seen_at`)는 그대로. `TopologyNode`에 `meta_only`(메타데이터상 존재, 관측 Edge 없음)를 더한다.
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
8. **사람용 스크립트**: `scripts/task-014-precheck.sh`(S1~S4), `scripts/task-014-check.sh`(아래 AC8~AC10과 ADR-011 V2·V6·V7·V9·V15 기록). 클러스터를 바꾸는 명령은 보여 주기만 한다.

**자르는 선 (마감 대비, 사람 결정 대상 Q5)**

| 등급 | 항목 | 점수 |
|---|---|---|
| 필수 | Scope 1~4의 Edge 발견·방향·갱신, Scope 5의 실선·점선·색·라벨·범례, Scope 7 | L1 +20, L3 +30, L2 일부 |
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
- 사람: S1~S4, 이미지 빌드·배포·`observer-net` 적용, AC8~AC10, V9 부하(선택).

## Expected Evidence

- CI 링크(wire PR·본 PR), S1~S4 출력, `verify.sh` 출력, 토폴로지 탭 스크린샷(정상·E4·L3 갱신 전후), ADR-011 V2 재현율 표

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
