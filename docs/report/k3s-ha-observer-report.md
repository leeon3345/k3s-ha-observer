# k3s-ha-observer — 장애 실험 및 결과 분석 보고서

- **과목명**: 분산처리
- **소속**: 컴퓨터공학과 · 학번 `32203345` · 이름 `이온`
- **프로젝트**: `k3s-ha-observer` (애플리케이션 무수정 기반 K3s HA 분산 시스템 모니터링 및 장애 탐지 프레임워크)
- **작성일**: 2026. 12. 01

---

## 목차

1. [개요](#1-개요)
2. [시스템 아키텍처](#2-시스템-아키텍처)
3. [수집 (Metrics · Probe · conntrack · Collector)](#3-수집)
4. [탐지 알고리즘](#4-탐지-알고리즘)
5. [기본 대시보드 (One-Screen Dashboard)](#5-기본-대시보드)
6. [장애 실험 E0 · E1\~E5 (+ E1-b 요청 폭주 · E2-b 먹통)](#6-장애-실험-e0--e1e5)
7. [결과 분석 종합](#7-결과-분석-종합) (오버헤드 측정 7.3 포함)
8. [한계와 개선](#8-한계와-개선)
9. [개발 방식](#9-개발-방식)
10. [부록. 설계 결정 문서 목록](#부록-설계-결정-문서-목록-docsdecisions)

---

## 1. 개요

### 1.1 목표와 무수정 관찰 원칙
`k3s-ha-observer`는 3노드 Kubernetes(K3s HA) 클러스터에서 운영 중인 마이크로서비스 애플리케이션의 **소스코드를 전혀 수정하지 않고** 제3자 관점에서 노드·컨테이너 자원, 서비스 가용성, 응답 지연·오류율, 노드 생사(Heartbeat), 실제 서비스 간 TCP 통신을 수집·분석하여 **장애를 자동 탐지하고 한 화면에 시각화**하는 독립 모니터링 프레임워크다. Prometheus나 Grafana 같은 완성형 플랫폼에 의존하지 않고 **수집기(Agent·conntrack Collector), 중앙 수집·탐지 엔진(Hub), 저장소 스키마, Web UI**를 Go와 표준 웹 기술(HTML/CSS/SVG/JS)로 자체 구현(Custom-built)했다.

> **제1원칙 — 무수정 관찰(Zero Code Modification) & 자체 구현(Custom-built)**
> - 애플리케이션 소스코드는 수정하지 않았다. ARM64 노드에서 돌리기 위해 Arm이 공개한 멀티 아키텍처 포크(`ArmDeveloperEcosystem/microservices-demo`, `arm-multiarch-baseline`, 커밋 `b0a1be9`)를 그대로 arm64로 빌드해 썼다. 이 포크는 Google upstream(`c9857ee`)에서 Dockerfile 등 빌드 설정만 바뀌었고, 배포한 10개 서비스의 애플리케이션 소스는 upstream과 같다.
> - 완성형 모니터링 스택(Prometheus, Grafana, Istio, metrics-server)을 핵심 수집·저장·표시 경로에 사용하지 않는다.

### 1.2 실험 환경 및 관측 대상
| 항목 | 구성 사양 |
|---|---|
| 클러스터 | K3s `v1.36.4+k3s1` 3노드 HA (`master-1`, `master-2`, `master-3` 모두 `control-plane,etcd`) |
| 가상화 · OS | Apple Silicon Mac 상 UTM ARM64 VM 3대 · Ubuntu 24.04.4 LTS (`cgroup v2`) |
| 노드 자원 | 각 노드 vCPU 3 · 메모리 2,956 MiB (`sch_netem`, `nf_conntrack_netlink` 활성) |
| 관측 대상 이미지 | Arm이 공개한 멀티 아키텍처 포크(`ArmDeveloperEcosystem/microservices-demo`, `arm-multiarch-baseline`, 커밋 `b0a1be9`) arm64 빌드 (Google upstream `c9857ee`와 앱 소스 동일) |
| 관측 대상 배포 매니페스트 | `deploy/online-boutique/online-boutique-arm64-b0a1be9-r1.yaml` (실제 클러스터에서 추출) |
| 관측 대상 (11개) | Online Boutique 마이크로서비스 10개(`frontend`, `adservice`, `cartservice`, `checkoutservice`, `currencyservice`, `emailservice`, `paymentservice`, `productcatalogservice`, `recommendationservice`, `shippingservice`) + `redis-cart` |
| 트래픽 생성 | 외부 부하 스크립트 `scripts/ob-traffic.sh` (`frontend` NodePort 대상 지속 호출 및 버스트) |

### 1.3 자체 구현(Custom-built) 범위
- **수집 에이전트 (`cmd/agent`)**: 노드·컨테이너 메트릭 수집 + 능동 Probe 수행 모드, `conntrack` 통신 흐름 수집 모드(`--mode=conntrack`)를 단일 Go 바이너리로 제공.
- **중앙 Hub (`cmd/hub`)**: Batch/Flow 수신기(`collector`), 15분 인메모리 링 저장소(`store`) + 외부 관리형 PostgreSQL 비동기/트랜잭션 영속화(`persist`), K8s 5초 주기 LIST 캐시(`k8s`), 1초 평가 탐지 엔진(`engine`), 동적 토폴로지 집계(`topology`), 인증 미들웨어(`auth`), 정적 대시보드 서빙(`api`).
- **원스크린 대시보드 (`internal/api/static/`)**: 외부 CDN·차트 라이브러리 없이 순수 SVG로 시계열 차트·임계선·수집 중단 음영·토폴로지 그래프를 직접 렌더링.
- **시연 영상**: https://youtu.be/IWsuXQBAf6I (구간별 실험 회차는 README 참고)

---

## 2. 시스템 아키텍처

```text
                       [외부 부하 생성기: scripts/ob-traffic.sh] --> NodePort :30349
                                              |
+---------------------------------------------v-----------------------------------------------------+
| K3s HA Cluster (v1.36.4+k3s1 · 3노드 모두 control-plane, etcd, worker 겸용)                       |
|  ======= etcd 3-Member Raft Quorum (1노드 장애 시에도 2/3 생존 · E5 실측 검증) =======             |
|                                                                                                   |
|  [master-1: E5 정지 대상]        [master-2: CoreDNS(관측시점)]   [master-3: Hub 선호(w=100)]     |
|   · OB 무수정 Pod 분산 배치       · CoreDNS + OB Pod 분산         · Hub 기본 호스트 + OB Pod      |
|   · observer-agent (5s)           · observer-agent (5s)           · observer-agent (5s)           |
|   · observer-collector (10s)      · observer-collector (10s)      · observer-collector (10s)      |
|        |                               |                               |                          |
|        +-------------------------------+-------------------------------+                          |
|                                        |  POST /v1/batches · /v1/flows                            |
|                                        v  고정 ClusterIP (<hub-cluster-ip>:8080, CoreDNS 우회)     |
|  [observer-system Deployment]  observer-hub (Go 단일 바이너리 · UID 65532 · Query NodePort 30080) |
|   +--------------------+   +--------------------+   +--------------------+   +-----------------+  |
|   | ① Ingest & Auth    |-->| ② 1차 메모리 저장소 |-->| ③ 1초 탐지·토폴로지|-->| ④ Query API·UI  |  |
|   | TokenReview · 멱등 |   | K1·K2 15m Ring     |   | 유한큐(≤1,000) TX  |   | /api/v1/*·SVG   |  |
|   +---------+----------+   +--------------------+   +---------+----------+   +--------+--------+  |
+-------------|-------------------------------------------------|-----------------------|-----------+
              | 5s LIST · TokenReview                           | 비동기 큐 TX (K3·K4)  | NodePort :30080
              v                                                 v                       v
   [K8s Control Plane API]         [외부 PostgreSQL (5테이블 · 최근 1,000건 · verify-full)]  [운영자 브라우저]
```
*<small>[그림 1] `k3s-ha-observer` 전체 시스템 아키텍처 (상세 벡터 다이어그램은 HTML/PDF 본문 `[그림 1]` 참조)</small>*

### 2.1 컴포넌트 역할 및 HA · 격리 설계
| 컴포넌트 | 배치 단위 · Namespace | 핵심 역할 | 권한 · HA 및 장애 분리 |
|---|---|---|---|
| `observer-agent` | 노드당 1 Pod (`observer-system`) | `/proc` 기반 노드 CPU·메모리, kubelet 통계 기반 Pod·디스크·네트워크 수집, 11개 대상 Probe 실행, 5초 배치 전송 (Heartbeat 겸용) | PSA `restricted`, `nodes/stats get`만 보유, K8s API 목록 권한 없음 |
| `observer-collector` | 노드당 1 Pod (`observer-net`) | 호스트 netns에서 `nf_conntrack_netlink` 10초 주기 덤프 및 흐름 요약 전송 | 유일 특권 Namespace `observer-net`(`enforce: privileged`), `hostNetwork: true`, `runAsUser: 0`, `privileged: false` + `NET_ADMIN`만 부여, API 토큰 미마운트 |
| `observer-hub` | 단일 Pod (`observer-system`, `master-3` 선호 배치) | 인증·정규화, 메모리 1차 캐시 + PostgreSQL 2차 저장, 1초 주기 탐지 엔진, REST API & UI | `pods/services/nodes list` + `tokenreviews create`, 30초 toleration 후 생존 노드로 재스케줄링 가능 |
| 3노드 HA · etcd | `master-1 · 2 · 3` (전원 server/etcd) | `etcd 3-member Raft` 합의, 관측 시점 `master-2` CoreDNS, 3지점 다수결 교차 관측 | `master-1` 정지(E5) 시에도 `etcd 2/3` 쿼럼 및 생존 2지점 다수결 유지 |
| 외부 PostgreSQL | 클러스터 외부 관리형 DB | `hub_instances`, `targets_state`, `incidents`, `incident_transitions`, `observer_events` 5테이블 영속화 | 유한 큐(1,000건) 비동기 순차 TX + 최근 1,000건 개수 기준 정리(`prune`), `sslmode=verify-full` 고정. 메트릭·Probe DB 저장은 향후 3단계 확장 범위(미구현) |

- **DNS 장애 격리**: Agent와 Collector는 CoreDNS 질의 대신 고정 Hub ClusterIP(`<hub-cluster-ip>:8080`)로 직접 전송하여 CoreDNS(단일 Pod) 장애가 전체 노드 오탐으로 번지는 것을 차단한다.
- **토큰 분리**: Agent가 kubelet 호출에 쓰는 기본 SA 토큰과 Hub 인증에 쓰는 projected 토큰(`audience: observer-hub`)을 분리하여 권한 오남용을 차단한다.

---

## 3. 수집

### 3.1 3개 독립 수집 경로
1. **노드·컨테이너 자원 (5초 주기)**:
   - 노드 CPU(`/proc/stat` 누적 tick 차분)와 메모리·스왑(`/proc/meminfo`)은 일반 Pod에서도 호스트 전체 값을 노출하므로 `hostPath` 없이 수집한다.
   - Pod/컨테이너 CPU(나노초 누적 차분), working set 메모리, 노드 디스크(`node.fs`), 노드 네트워크 I/O(`enp0s1`)는 각 노드의 kubelet(`:10250/stats/summary`)에서 수집한다. Summary의 측정 시각이 이전과 같으면 중복 샘플을 버리고, 컨테이너 재시작으로 누적값이 감소하면 해당 차분 구간을 폐기한다.
2. **능동 Probe (5초 고정 주기 · 2초 제한 시간)**:
   - 3개 노드의 Agent가 모두 **11개 대상 ClusterIP:port**로 매번 새 TCP 연결을 열어 TCP 연결 RTT를 재고, 동일 연결 위에서 서비스의 `readinessProbe` 형식에 맞춰 **gRPC Health Check(HTTP/2)** 또는 **HTTP `GET`**을 연속 수행한다.
   - `frontend`에 한해 4초 제한 시간의 **읽기 전용 업무 호출(`GET /`)**을 별도 비동기 고루틴으로 수행하여, 헬스는 정상이나 내부 의존 호출이 막히는 E4 상황을 포착한다.
3. **커널 `conntrack` 통신 관측 (10초 덤프)**:
   - `observer-collector`가 `nf_conntrack_netlink`로 현재 연결 엔트리를 덤프해 호출자 측 노드에서 `client → Service ClusterIP`의 DNAT 전후 5-tuple을 읽는다.
   - 클러스터의 `nf_conntrack_tcp_timeout_established` 실측값(`86,400초`) 감소량으로 연결의 최근 패킷 활동(`last_activity_at`)을 추적한다.

> *(HTML/PDF 전용 그림: [그림 2] 3개 독립 수집 경로 및 Hub Collector 합류 구조)*

### 3.2 Collector 수신 · 정규화 · 저장 · 식별자
- **전송·중복 제거·지연 배치 배제**:
  - Agent는 Ring Buffer를 유지해 일시 전송 실패 시 재시도하며, 모든 배치에 `(agent_id, boot_id, seq)` 3종 키와 Agent 단조 시계 기준 대기 시간 `queue_wait_ms`를 싣는다. Hub 메모리 캐시(최대 5만 키)가 배치 중복을 차단하며, DB(`persist`)는 `hub_instance_id`, `(incident_id, transition_seq)`, `(hub_instance_id, event_seq)` 고유 키와 `INSERT ... ON CONFLICT DO NOTHING`으로 Incident·전이·관측자 이벤트 재시도 중복을 막는다.
  - Hub Collector는 Hub 전용 TokenReview 검증 후 메모리(`15분 캐시`)에 적재하고 즉시 `200 OK`를 반환한다. 단, `queue_wait_ms >= 5000ms`인 지연 재전송 배치나 `lastAppliedSeq` 역전 배치는 **메모리 시계열 이력에는 남기되 실시간 탐지 상태 전이 평가에서만 배제**(`LateQueueWait`)해 과거 장애가 현재를 덮어쓰는 것을 막는다.
- **2계층 저장 및 타임스탬프 구분**:
  - **1차 (메모리)**: 메트릭·Probe(`K1·K2`) 최근 15분 시계열, 실시간 Agent Heartbeat 표, 열린 Incident, 최대 1,000개 Edge가 상주해 1초 평가와 5초 대시보드 폴링을 DB 조회 없이 처리한다.
  - **2차 (PostgreSQL)**: 5개 테이블(`hub_instances`, `targets_state`, `incidents`, `incident_transitions`, `observer_events`)에 Incident·전이(`K3`), 관측자 이벤트(`K4`), 대상 상태만 유한 큐(상한 1,000건) 기반 비동기 순차 트랜잭션(`ON CONFLICT DO NOTHING` + `SELECT ... FOR UPDATE`)으로 저장하며 최근 1,000건 개수 기준으로 정리(`prune`)한다. 메트릭·Probe DB 저장은 향후 3단계 확장 계획(미구현)이다.
  - **3종 UTC 타임스탬프**: `observed_at`(Agent 측정 시각) · `received_at`(Hub 수신 시각, Heartbeat 판단 기준) · `committed_at`(DB 커밋 시각)을 엄격히 분리해 노드 간 미세 시계 편차와 저장 지연을 구분한다.

정리하면, 최근 15분 메트릭·Probe 시계열의 메모리 보관과 조회는 구현했고, Hub 재시작 후 메트릭 이력 복원(DB 시계열 적재)은 구현하지 않았다. DB에는 장애·상태 전이·관측자 이벤트만 저장한다.

---

## 4. 탐지 알고리즘

### 4.1 판정 단위와 다수결 원칙
탐지 엔진은 **1초마다** 메모리 상태를 평가한다. 시간 창(window) 경계에 의한 오차(최악 17\~22초)를 피하기 위해 **지점(Agent)별 연속 결과 카운터** 방식을 채택했다. 특정 지점의 결과가 15초 이상 만료되거나 해당 Agent가 `Suspected`/`Unreachable`이면 그 지점은 평가 모수에서 제외한다.

> *(HTML/PDF 전용 그림: [그림 3] 탐지 엔진 상태 전이 및 노드 Heartbeat 2단계·교차 근거 판정)*

### 4.2 장애 유형별 규칙 및 임계값
| 장애 종류 | 열기(Open) 조건 | 닫기(Close / 히스테리시스) | 분류(Cause) 및 설계 이유 |
|---|---|---|---|
| **가용성 DOWN** | 결과 유효 지점 중 **2곳 이상 × 지점별 연속 2회 실패** (또는 1회 실패 + 앞뒤 10초 K8s 재시작·Pod 교체·NotReady 시 `short_restart`) | `UP`이면서 **2곳 이상 1분 오류율 < 10%** + 연속 2회 정상 | `연결 거부`(프로세스 중단/백엔드 없음), `연결 시간 초과`(경로 차단), `헬스 시간 초과`(응답 불능), `NOT_SERVING` |
| **가용성 WARN (오류율)** | **2곳 이상**에서 최근 1분(12회) Probe 실패율 **≥ 20%** | `UP` + 2곳 이상 1분 오류율 **< 10%** | 간헐적 패킷 손실·부분 실패 포착 |
| **통신 지연 WARN** | 연결·헬스·업무 호출 중 하나라도 **`기준선 × 3` AND `기준선 + 50ms`** 이상이 **2곳 × 연속 2회** | 2곳 이상 `기준선 × 2` 미만 OR `기준선 + 25ms` 미만 (연속 2회) | 현재 구현은 설정 초기 기준선(연결·헬스 10ms → 60ms, 업무 25ms → 75ms) 사용; 동적 중앙값 학습은 향후 3단계 확장 계획 |
| **의존 구간 WARN** | 2곳+ 헬스 정상 AND `frontend` 업무 호출 5xx/timeout **2곳 × 연속 2회** | 2곳 이상 업무 호출 연속 2회 성공 | `dependency_suspected`. 하위 서비스 DOWN과 겹치면 흡수 연결 |
| **자원 과부하 WARN** | 컨테이너 CPU ≥ 80%, 메모리 ≥ 90% / 노드 CPU ≥ 90%, 가용 메모리 < 10% (**연속 3샘플**) | 컨테이너 CPU < 70%, 메모리 < 80% / 노드 CPU < 80%, 가용 ≥ 20% | `container_cpu` 등. `psi(some.avg10)`와 limit을 근거로 병기 |
| **노드 장애 (Heartbeat)** | `/v1/batches` 무수신 **10초 → `Suspected`**, **15초 → `Unreachable`** | **10초 미만 간격으로 연속 2회** 정상 배치 수신 | K8s `Ready`(\~40\~50초)보다 선제 탐지. Probe·K8s·Heartbeat 교차 근거로 노드/Agent 장애 분류 |

### 4.3 중복 억제 · 상태 전이 · 판정 근거 기록
- **중복 억제**: Incident 키를 `(대상, 종류)`로 정의해 동일 키에서는 동시에 최대 1개의 열린 Incident만 유지한다. `Suspected → DOWN → WARN(오류율)` 전환은 새 Incident가 아니라 기존 Incident의 상태 전이로 기록된다.
- **노드-서비스 연결**: 노드가 `Unreachable`이 되면 해당 노드에 배치돼 있던 서비스의 가용성 Incident를 억제하지 않고, 대시보드·응답에서 **노드 Incident 아래 자식 행**으로 묶어 파급 범위를 보여준다.
- **판정 근거 고정·분리**: Incident 개시 시점의 `evidence`(규칙·기준값·실측값·지점별 결과·K8s 상태)는 닫힐 때까지 불변으로 보존하고, 복구 시점의 판단 근거는 별도 `recovery_evidence` 필드와 Hub 구조화 로그(`incident transition`)에 분리 기록한다.

---

## 5. 기본 대시보드

`internal/api/static/`에 구현한 기본 대시보드(`대시보드` 탭)는 토폴로지 그래프 없이도 `1440×900` 단일 뷰포트 안에서 스크롤 없이 전체 클러스터 상태를 파악할 수 있도록 설계했다.

| 과제 요구사항 (기본 10점) | 구현 방식 (Pure SVG · 무스크롤) |
|---|---|
| **전체 서비스/노드 상태** | 상단 4 KPI 카드(`열린 장애`, `서비스 정상 11/11`, `노드 정상 3/3`, `가장 느린 응답 p95`) + 서비스 11개·노드 3개 상태 카드(이상 항목 최상단 자동 정렬) |
| **핵심 시계열 추이** | 순수 SVG 15분 시계열 2종(`노드 자원` CPU/메모리/디스크, 선택 서비스 `응답 시간 p95`), `WARN` 임계선, 샘플 공백 시 **`수집 중단`** 음영·단일 라벨 표시 (PR #112/#113에서 다중 시계열 라벨 겹침 해소) |
| **현재·최근 장애 & 시각** | 하단 `장애` 표에 `진행 중`과 `최근 1시간 복구` 분리 표시, 시작/지속/복구 시각(KST)·심각도·원인 분류 노출, 노드 장애 하위 서비스 들여쓰기(`└`) 그룹핑 |
| **심각도·상태 색상 일관성** | 초록(`UP/정상`) · 노랑(`WARN/의심`) · 빨강(`DOWN/도달 불가`) + 텍스트·아이콘 병기(색각 보호), 목업 데이터 배너 색상(`#d946ef`) 분리 |
| **판정 근거·자동 갱신** | 행 클릭 시 우측 드로어에서 `판정 근거 (개시)`, `복구 근거`, `지점별 결과`, `Kubernetes 상태` 확인; 5초 주기 자동 갱신 및 `N초 전 갱신` 표시 |

![수집 중단 음영과 라벨 개선이 반영된 원스크린 대시보드](../experiments/E0/screens/dashboard-stale-gap-clean.png)
*<small>[그림 4] 원스크린 대시보드(1440×900) 및 E5 노드 복구 후 차트 — PR #112/#113 패치 적용 후 `수집 중단` 영역·라벨 단일 정렬 상태</small>*

---

## 6. 장애 실험 E0 · E1\~E5

모든 실험은 Mac에서 `scripts/exp/*.sh`를 통해 수행되었으며, 사전 조건(`kubectl` 클러스터 도달, 노드 간 시계 편차 1초 이내, 잔류 `tc`/`iptables`/`SIGSTOP` 없음)을 매 라운드 검증했다.

> **공통 검증 방법 및 시각·수치 출처 (`scripts/exp/exp_tool.py` · `lib.sh`)**
> - **주입 · 복구 조치 시각**: 실험 스크립트가 주입/복구 명령 직전에 기록한 UTC 시각(`events.jsonl`의 `inject_before`/`recover_before`, 실행 전문 `commands.log`).
> - **탐지(`opened_at`) · 첫 정상(`recovered_at`) · 닫힘(`closed_at`) 시각**: `GET /api/v1/incidents?since=<UTC>` 1초 폴링(`incident-trace.jsonl`) 및 `GET /api/v1/export?since=<UTC>&until=<UTC>` 번들.
> - **상태 전이 · 확정(`confirmed_at`) 시각**: `kubectl -n observer-system logs deploy/observer-hub --since-time=<UTC>`에서 추출한 Hub `incident transition` 구조화 로그.
> - **구간 스냅샷 & 독립 복구 시각**: `GET /api/v1/{summary,services,nodes,incidents,topology}` 전후 스냅샷, E2·E5는 K8s `Ready=True`의 `lastTransitionTime`, E4는 `curl` HTTP 200 응답 시각.

### 6.0 기준선 — E0 (무장애 30분 정상 운전 및 조회 명령)
- **목적**: 외부 트래픽(`scripts/ob-traffic.sh`)만 유지한 30분 정상 운전 상태에서 오탐(False Positive) 발생률 측정.
- **실측 구간**: `2026-11-29T02:21:09.127Z ~ 02:51:13.561Z` (0.50시간, Hub−Mac 시계 차 `+9 ms`).
- **검증 조회 명령**:
```bash
curl -sS -H "Authorization: Bearer $HUB_TOKEN" "http://<ip>:30080/api/v1/summary"
curl -sS -H "Authorization: Bearer $HUB_TOKEN" "http://<ip>:30080/api/v1/incidents?since=2026-11-29T02:21:09Z"
kubectl -n observer-system logs deploy/observer-hub --since-time=2026-11-29T02:20:09Z | grep 'incident transition'  # 출력 0줄
```
- **결과**: 열린 장애 **0건 / 0.50시간 = 시간당 0.00건**, Hub 전이 로그 0줄. ([E0 summary.md](../experiments/E0/runs/20261129T022102Z/summary.md))

![E0 정상 상태 기준선 대시보드](../experiments/E0/screens/E0-baseline-dashboard.png)
*<small>[그림 5] E0 정상 상태(무장애 30분 기준선) 대시보드 — 열린 장애 0 · 서비스 정상 11/11 · 노드 정상 3/3 · 가장 느린 응답 11 ms</small>*

---

### 6.1 E1 — CPU 과부하 (`recommendationservice`)
- **목적**: 애플리케이션 CPU 한계 포화 시 컨테이너 CPU 과부하(`≥ 80%`, 연속 3샘플) 탐지 지연·PSI 근거 기록 및 복구 판정 검증.
- **주입/복구 명령 (`commands.log` 요약)**:
```bash
kubectl --request-timeout=30s -n online-boutique exec <recommendationservice-pod> -- python3 -c '<cpu_busy_loop x n_cpus>' 180
# 복구: /proc 스캔 후 EXP_CPU_LOAD 워커 os.kill(pid, signal.SIGKILL) 종료
```
- **기대 판정**: `kind=resource_cpu`, `target=recommendationservice`, `WARN (container_cpu)`.
- **결과 표 (3회 반복)**:

| 회차 | 주입 시각 (UTC) | 탐지 시각 (`opened_at`) | 탐지 지연 | 실측 근거 (3샘플 평균 · PSI) | 복구 조치 시각 | 닫힘 시각 (`closed_at`) | 복구 지연 | 오탐 / 미탐 |
|---|---|---|---|---|---:|---:|---:|---|
| 1 | `2026-11-28 03:32:11.389Z` | `03:33:06.929Z` | **55.5s** | `106.4%` (`PSI 91.72`) | `03:35:12.272Z` | `03:35:41.927Z` | **29.7s** | 0 / 아니오 |
| 2 | `2026-11-28 03:41:30.382Z` | `03:42:31.926Z` | **61.5s** | `101.3%` (`PSI 92.58`) | `03:44:31.275Z` | `03:45:11.928Z` | **40.7s** | 0 / 아니오 |
| 3 | `2026-11-28 03:47:20.078Z` | `03:48:16.928Z` | **56.9s** | `98.6%` (`PSI 91.41`) | `03:50:20.611Z` | `03:50:56.928Z` | **36.3s** | 0 / 아니오 |

- **분석**: 탐지 지연 평균 **58.0s**(최소 `55.5s`, 최대 `61.5s`)는 kubelet Summary 측정 시각 중복 제거 규칙(실제 kubelet 갱신 간격 약 15\~20초) × **연속 3샘플** 조건에서 기인한다. 부하 중 `kubectl top` 상 한계치(`200m`)에 도달해 CPU 스로틀링(`PSI 91+`)이 발생했음을 근거에 정확히 남겼다.

![E1 CPU 과부하 탐지 대시보드](../experiments/E1/screens/E1-r2-detected.png)
*<small>[그림 6] E1 탐지 화면 — `recommendationservice` `컨테이너 CPU 높음 (WARN)`과 `개시 근거` 상세</small>*

---

### 6.1b E1-b — 요청 폭주 · 리소스 과다 · 지연 검증
- **목적**: 동시 요청 폭주로 인한 응답 지연·리소스 과다 탐지를 검증하고, 요청 드롭이 생기면 함께 포착하는지 본다. (원본: [burst.log](../experiments/E1-b/runs/20261129T034626Z/burst.log) · [summary.md](../experiments/E1-b/runs/20261129T034626Z/summary.md))
- **주입 실제 명령 및 부하 출력**:
```bash
OB_BASE=http://<ip>:30349 scripts/ob-traffic.sh burst 60 60
# 결과(03:46:26Z~03:47:27Z): requests 1601 | 2xx 1601 | non-2xx 0 | error-rate 0.0%
# time_total avg 2.249s | p50 2.172s | p95 3.367s | max 4.398s
```
- **관측 결과**: HTTP 요청 자체는 100% 성공(`2xx`)했으나 클라이언트 기준 p95가 `3.367s`까지 치솟았다. Observer는 폭주 시작 후 **+15s**(`12:46:41 KST`) `frontend` `latency WARN` 최초 탐지(`inc-000037`), **+40s**(`12:47:06 KST`) `frontend` `latency WARN` 재발(`inc-000038`, 업무 호출 `1,865~3,098 ms`, 차트 p95 `246 ms`), **+45s**(`12:47:11 KST`) `currencyservice` `latency WARN`(`inc-000039`, `p95 823 ms` 피크, CPU `85%`), **+60s**(`12:47:26 KST`) `frontend` `container_cpu WARN`(`inc-000040`, `91.2% over 3 consecutive samples`, `PSI 52.93`) 순으로 단계적 포착에 성공했다.

다만 요청 1,601건이 모두 2xx로 처리되어 요청 드롭은 재현되지 않았고, 별도 오탐 측정 창도 두지 않았다. 따라서 이 실험은 지연·자원 과부하 탐지의 근거이며, 요청 실패 탐지는 E2-a(연결 거부·오류율 ≥ 20% 규칙)와 E4(호출 실패)에서 검증했다.

![E1-b 요청 폭주 대시보드](../experiments/E1/screens/E1b-burst-detected.png)
*<small>[그림 7] E1-b 요청 폭주 중 대시보드 — `frontend` `컨테이너 CPU 높음 WARN` · 250ms+ 지연 스파이크 · 네트워크 I/O 급증</small>*

---

### 6.2 E2-a — 서비스 중지 (`currencyservice`: `scale=0` 및 `delete pod`)
- **목적**: 서비스 중단 시 2곳 이상 × 2회 연속 실패 다수결(`DOWN`) 및 짧은 Pod 재시작(`short_restart`) 탐지·분류 검증.
- **주입/복구 실제 명령 (`summary.md` 기록)**:
```bash
# scale=0 변형 (120초 유지 후 복구)
kubectl --request-timeout=30s -n online-boutique scale deploy/currencyservice --replicas=0
kubectl --request-timeout=30s -n online-boutique scale deploy/currencyservice --replicas=1
# delete 변형 (Deployment 자동 재생성)
kubectl --request-timeout=30s -n online-boutique delete pod <currencyservice-pod> --wait=false
```
- **기대 판정**: `kind=availability`, `target=currencyservice`, `DOWN (process_stopped_or_no_backend / short_restart)`.
- **결과 표 (각 3회 반복)**:

| 변형 | 회차 | 주입 시각 (UTC) | 탐지 시각 (`opened_at`) | 탐지 지연 (확정) | 확정 분류 · 전이 | 복구 조치 | 닫힘 시각 (`closed_at`) | 복구 지연 (Ready 대비*) | 오탐 / 미탐 |
|---|---|---|---|---|---|---|---|---|---|
| `scale` | 1 | `11-28 04:03:02.576Z` | `04:03:13.927Z` | **11.4s** (`+14.3s`) | `down · 연결 거부` → (복구 중) `short_restart` | `04:05:03.258Z` | `04:06:19.927Z` | **76.7s** (`53.9s`) | 0 (+연관 1) / 아니오 |
| `scale` | 2 | `11-29 01:02:13.282Z` | `01:02:26.542Z` | **13.3s** (`+14.3s`) | `down · 연결 거부` → (복구 중) `short_restart` | `01:04:13.295Z` | `01:05:18.542Z` | **65.2s** (`53.5s`) | 0 (+연관 1) / 아니오 |
| `scale` | 3 | `11-29 01:10:47.904Z` | `01:11:01.542Z` | **13.6s** (`+14.6s`) | `down · 연결 거부` → (복구 중) `short_restart` | `01:12:48.852Z` | `01:13:53.542Z` | **64.7s** (`53.5s`) | 0 (+연관 1) / 아니오 |
| `delete` | 1 | `11-28 04:08:28.751Z` | `04:08:36.927Z` | **8.2s** | `down` · `short_restart` | (자동 복구) | `04:08:48.927Z` | **20.2s** (`8.9s`) | 0 / 아니오 |
| `delete` | 2 | `11-29 01:07:28.597Z` | `01:07:36.542Z` | **7.9s** | `down` · `process_stopped` | (자동 복구) | `01:08:38.542Z` | **69.9s** (`56.5s`) | 0 (+연관 1) / 아니오 |
| `delete` | 3 | `11-29 01:16:03.399Z` | `01:16:11.542Z` | **8.1s** | `down` · `short_restart` | (자동 복구) | `01:16:23.542Z` | **20.1s** (`8.5s`) | 0 (+연관 2) / 아니오 |

*\* `Ready 대비` = 독립 복구 신호(K8s Pod `Ready` 전이 시각) 대비 복구 탐지 지연.*

- **분석**: `scale`은 Probe `5초 × 2회 + 1초 평가` 이론치(11\~14초)와 일치하는 평균 **12.8s**(확정 **14.4s**)를 기록했다. `delete`는 1회 Probe 실패 직후 K8s Pod 교체가 감지되어 단기 재시작 규칙으로 **평균 8.1s** 만에 즉시 `DOWN`을 열었다. 복구 확정까지 약 54초가 걸린 라운드는 1분 오류율 창이 `10%` 미만으로 내려갈 때까지 `WARN(오류율)` 상태로 유지된 히스테리시스 동작 때문이다.

![E2-a DOWN 대시보드](../experiments/E2-a/screens/E2a-r1-detected.png)
*<small>[그림 8] E2-a (`scale=0`) 탐지 대시보드 — `currencyservice` `DOWN (연결 거부)` 및 `응답 시간` 수집 중단 표시</small>*

---

### 6.3 E2-b — 프로세스 먹통 (`currencyservice` `SIGSTOP` · 응답 정지)
- **목적**: 무수정 원칙상 애플리케이션 코드에 무한루프를 삽입하는 대신 커널 `SIGSTOP`으로 프로세스는 살아있지만 요청을 처리하지 못하는 행(hang) 상태를 재현해, E2-a(`연결 거부`)와 구분하여 `응답 불능(unresponsive)`으로 탐지하는지 검증.
- **주입/복구 실제 명령 (`summary.md` 기록)**:
```bash
ssh <target-node> -- 'sudo -n kill -STOP <container-main-pid>'
# 120초 후 복구 안전망:
ssh <target-node> -- 'sudo -n kill -CONT <container-main-pid> 2>/dev/null; true'
```
- **기대 판정**: `kind=availability`, `target=currencyservice`, `DOWN (unresponsive)`.
- **결과 표 (3회 반복)**:

| 회차 | 주입 시각 (UTC) | 탐지 시각 (`opened_at`) | 탐지 지연 (확정) | 초기 확정 분류 | Kubelet Pod 재시작 Ready | 닫힘 시각 (`closed_at`) | Ready 대비 복구 지연 | 오탐 / 미탐 |
|---|---|---|---|---|---|---|---|---|
| 1 | `11-28 04:34:58.656Z` | `04:35:08.927Z` | **10.3s** (`+11.3s`) | `down` · `unresponsive` (`시간 초과`) | `04:35:37.000Z` (\~38s) | `04:36:28.927Z` | `51.9s` | 0 / 아니오 |
| 2 | `11-29 01:19:13.760Z` | `01:19:23.542Z` | **9.8s** (`+10.8s`) | `down` · `unresponsive` (`시간 초과`) | `01:19:53.000Z` (\~39s) | `01:20:48.542Z` | `55.5s` | 0 (+연관 1) / 아니오 |
| 3 | `11-29 01:23:24.734Z` | `01:23:33.543Z` | **8.8s** (`+9.8s`) | `down` · `unresponsive` (`시간 초과`) | `01:24:12.000Z` (\~47s) | `01:25:09.542Z` | `57.5s` | 0 (+연관 2) / 아니오 |

- **분석**: Observer는 **평균 9.6s(확정 10.6s)** 만에 모든 지점에서 `시간 초과(timeout)` 기반 `응답 없음(unresponsive)`으로 탐지해 **Kubelet `livenessProbe` 컨테이너 재시작(\~38초)보다 3.5배 이상 빠르게 선제 포착**했다. 이후 Kubelet이 컨테이너를 강제 재시작하자 동일 Incident 안에서 `unresponsive → process_stopped_or_no_backend → short_restart → warn → closed`로 전이하며 전체 수명주기를 단절 없이 추적했다.

![E2-b 먹통 탐지 대시보드](../experiments/E2-b/screens/E2b-r1-detected.png)
*<small>[그림 9] E2-b (`SIGSTOP`) 탐지 대시보드 — `응답 없음 · DOWN` 표시 (E2-a `연결 거부`와 명확히 구분)</small>*

---

### 6.4 E3 — 통신 지연 (`currencyservice` `tc netem` 180ms + 대조군 20ms)
- **목적**: 임계선(`60ms`)의 3배인 `180ms` 지연은 15초 내 탐지하고, 임계선의 1/3인 `20ms` 대조군에서는 `currencyservice` 오탐이 발생하지 않는지 검증.
- **주입/복구 실제 명령 (`summary.md` 기록)**:
```bash
# high (180ms) / control (20ms)
ssh <target-node> -- 'sudo -n nsenter -t <pid> -n tc qdisc add dev eth0 root netem delay 180ms'
ssh <target-node> -- 'sudo -n nsenter -t <pid> -n tc qdisc del dev eth0 root 2>/dev/null; true'
```
- **결과 표 (`high` 3회 + `control` 2회)**:

| 변형 | 회차 | 주입 시각 (UTC) | 탐지 시각 (`opened_at`) | 탐지 지연 | 실측 지연 (`3/3 slow`) | 복구 조치 | 닫힘 시각 (`closed_at`) | 복구 지연 | 오탐 / 미탐 |
|---|---|---|---|---|---|---|---|---|---|
| `high 180ms` | 1 | `11-28 04:44:19.620Z` | `04:44:28.927Z` | **9.3s** | `181.3 ~ 184.2 ms` | `04:47:20.153Z` | `04:47:23.928Z` | **3.8s** | 0 (+연관 1) / 아니오 |
| `high 180ms` | 2 | `11-29 01:27:36.928Z` | `01:27:47.543Z` | **10.6s** | `182.1 ~ 215.0 ms` | `01:30:37.449Z` | `01:30:43.542Z` | **6.1s** | 0 (+연관 1) / 아니오 |
| `high 180ms` | 3 | `11-29 01:38:03.284Z` | `01:38:12.542Z` | **9.3s** | — (`3/3 slow`) | `01:41:03.714Z` | `01:41:08.542Z` | **4.8s** | 0 (+연관 1) / 아니오 |
| `control 20ms` | 1 | `11-28 04:49:32.048Z` | `-` (미탐지) | `-` | `currencyservice` 정상 | `04:52:32.731Z` | `-` | `-` | 0 (+연관 1) / 해당없음 |
| `control 20ms` | 2 | `11-29 01:32:53.362Z` | `-` (미탐지) | `-` | `currencyservice` 정상 | `01:35:53.515Z` | `-` | `-` | 0 (+연관 1) / 해당없음 |

- **분석**: `high`는 **평균 9.7s(복구 4.9s)**로 목표(15초)를 여유 있게 통과했다. `control 20ms`에서도 `currencyservice` 자체 오탐은 0회였다. 흥미롭게도 `frontend` 홈 화면이 한 요청당 `currencyservice.Convert()`를 다수 순차 호출(추정)하기 때문에, 단일 홉 `20ms` 지연이 `frontend` 업무 호출에서는 **`158~230 ms`**(`> 75ms`)로 증폭되어 연관 `latency/frontend` 경고가 함께 관측되었다.

![E3 지연 대시보드](../experiments/E3/screens/E3-r1-detected.png)
*<small>[그림 10] E3 (`180ms` 지연) 대시보드 — `currencyservice` `184 ms (응답 지연 WARN)` 및 시계열 임계선 돌파</small>*

---

### 6.5 E4 — 통신 실패 (`frontend → productcatalogservice:3550` 차단)
- **목적**: 개별 서비스 헬스 Probe는 정상이지만 특정 서비스 간 통신만 차단됐을 때 `productcatalogservice`는 `UP`으로 두고 `frontend`의 `의존 구간 장애 의심(dependency_suspected)`으로 분리 탐지하는지 검증. (보너스 교차 검증 원본: [summary.md](../experiments/E4/runs/20261129T035400Z-netpol/summary.md))
- **주입/복구 실제 명령 (`summary.md` 기록)**:
```bash
# 본 실험: frontend Pod netns OUTPUT DROP (ESTABLISHED 연결까지 즉시 차단)
ssh master-1 -- 'for ip in <ip> <ip>; do sudo -n nsenter -t <frontend-pid> -n iptables -I OUTPUT 1 -d $ip -p tcp --dport 3550 -m comment --comment k3s-exp-e4 -j DROP || exit 1; done'
# 보너스 L2 교차 검증: 대상 Ingress NetworkPolicy 차단
kubectl -n online-boutique apply -f deploy/experiments/e4-deny-productcatalog.yaml
```
- **결과 표 (3회 반복)**:

| 회차 | 주입 시각 (UTC) | 탐지 시각 (`opened_at`) | 탐지 지연 | 대상 상태 (`productcatalog`) | 복구 조치 시각 | 닫힘 시각 (`closed_at`) | 복구 지연 (200 대비*) | 오탐 / 미탐 |
|---|---|---|---|---|---|---|---|---|
| 1 | `11-28 05:09:36.234Z` | `05:09:48.927Z` | **12.7s** | **`UP`** (`frontend`만 `WARN`) | `05:12:36.799Z` | `05:12:44.926Z` | **8.1s** (`7.4s`) | 0 / 아니오 |
| 2 | `11-29 01:43:20.182Z` | `01:43:32.542Z` | **12.4s** | **`UP`** (`frontend`만 `WARN`) | `01:46:20.223Z` | `01:46:27.542Z` | **7.3s** (`6.2s`) | 0 / 아니오 |
| 3 | `11-29 01:48:37.961Z` | `01:48:52.542Z` | **14.6s** | **`UP`** (`frontend`만 `WARN`) | `01:51:38.735Z` | `01:51:43.542Z` | **4.8s** (`3.8s`) | 0 / 아니오 |

*\* `200 대비` = 독립 복구 신호(`frontend GET /` HTTP 200 복구 시각) 대비 복구 탐지 지연.*

- **분석**: 탐지 지연 **평균 13.2s**, 복구 **평균 6.7s**로 3회 모두 `productcatalogservice` 오탐 없이 의존 구간 장애만 정밀 격리했다. 추가 NetworkPolicy 검증에서는 `failed_attempts_1m = 8`이 호스트 conntrack에 잡혀 토폴로지 `frontend → productcatalogservice` 선만 빨간 점선(`실패`)으로 분리 표시되었다.

![E4 대시보드](../experiments/E4/screens/E4-r1-detected.png)
*<small>[그림 11] E4 탐지 대시보드 — `frontend`만 `의존 구간 장애 의심 (WARN)`이고 `productcatalogservice`는 `UP` 유지</small>*

---

### 6.6 E5 — 노드 장애 (`master-1` VM 강제 종료 · etcd quorum 확인)
- **목적**: Hub가 없는 워커 겸 컨트롤플레인 노드(`master-1`)를 강제 전원 차단(`vmstop`)했을 때 20초 이내 Heartbeat 미수신 탐지, 영향 서비스 연결 표시, 장애 중 K3s etcd quorum(2/3) 유지 및 복구 검증.
- **주입/복구 실제 명령 (`summary.md` 기록)**:
```bash
<UTM>/utmctl stop --force Linux
<UTM>/utmctl start Linux
```
- **결과 표 (3회 반복)**:

| 회차 | 주입 시각 (UTC) | 탐지 시각 (`opened_at`) | 탐지 지연 | etcd (장애 중) | 복구 조치 (`utmctl start`) | 닫힘 시각 (`closed_at`) | 복구 지연 (Ready 대비*) | 오탐 후보 · 사람 판정 / 미탐 |
|---|---|---|---|---|---|---|---|---|
| 1 | `11-28 05:41:05.040Z` | `05:41:17.927Z` | **12.9s** | **`2/3 ok`** | `05:44:06.037Z` | `05:44:49.926Z` | **43.9s** (`12.9s`) | 0 (+연관 4) / 아니오 |
| 2 | `11-29 02:02:46.921Z` | `02:03:03.542Z` | **16.6s** | **`2/3 ok`** | `02:05:47.010Z` | `02:06:33.543Z` | **46.5s** (`23.5s`) | 1: 연관(과도기 추정) + 연관 5 / 아니오 |
| 3 | `11-29 02:10:56.853Z` | `02:11:09.542Z` | **12.7s** | **`2/3 ok`** | `02:13:57.360Z` | `02:14:41.542Z` | **44.2s** (`13.5s`) | 1: 연관(과도기 추정 · 시계 +53.7s) + 연관 5 / 아니오 |

- **분석**: 탐지 지연 **평균 14.1s**(`12.7~16.6s`)로, 20초 목표뿐 아니라 K8s 자체의 `Ready` 상태 전환(\~40\~50초)보다 훨씬 앞서 노드 장애를 감지했다. 2·3회차 종료 직전에 열린 `frontend` 후보 각 1건은 Pod 재수렴 과도기 또는 재기동 직후 `master-1` 시계 편차(3회차 `events.jsonl` 실측 `+53.7s FAIL`) 영향으로 사람 판정상 연관 항목으로 분류했다. (`E5-H` Hub 노드 정지 실험은 **측정하지 않음**.)

![E5 노드 도달 불가 대시보드](../experiments/E5/screens/E5-r1-detected.png)
*<small>[그림 12] E5 탐지 화면 — `master-1` `도달 불가`, 영향 서비스 4개 하위 들여쓰기(`└`), `노드 자원` 수집 중단 음영</small>*

---

## 7. 결과 분석 종합

### 7.1 실험별 탐지 · 복구 지연 집계

> *(HTML/PDF 전용 그림: [그림 13] 실험별 탐지 지연 범위 및 평균 비교 차트)*

| 실험 | 변형 · 대상 | 반복 | 탐지 최소 | 탐지 평균 | 탐지 최대 | 복구 평균 | 오탐(실질) | 미탐 |
|---|---|---:|---:|---:|---:|---:|---:|---:|
| **E0** | `idle` 무장애 30분 기준선 | 1 | — | — | — | — | **0.00건/h** | — |
| **E1** | `recommendationservice` CPU 부하 | 3 | **55.5s** | **58.0s** | **61.5s** | **35.6s** | 0 | 0 |
| **E1-b** | `burst 60 60` 요청 폭주 (보조) | 1 | — | **15s / 60s** | — | — | 측정하지 않음 | 0 |
| **E2-a** | `currencyservice` `scale=0` | 3 | **11.4s** | **12.8s** *(확정 14.4s)* | **13.6s** | **68.9s** | 0 | 0 |
| **E2-a** | `currencyservice` `delete pod` | 3 | **7.9s** | **8.1s** | **8.2s** | **36.7s** | 0 | 0 |
| **E2-b** | `currencyservice` `SIGSTOP` (먹통) | 3 | **8.8s** | **9.6s** *(확정 10.6s)* | **10.3s** | *(Kubelet 55s)* | 0 | 0 |
| **E3** | `currencyservice` `netem 180ms` | 3 | **9.3s** | **9.7s** | **10.6s** | **4.9s** | 0 | 0 |
| **E3** | `currencyservice` `netem 20ms` (대조) | 2 | — | 알림 없음(정상) | — | — | 0 | — |
| **E4** | `frontend → productcatalog` 차단 | 3 | **12.4s** | **13.2s** | **14.6s** | **6.7s** | 0 | 0 |
| **E5** | `master-1` VM 강제 종료 | 3 | **12.7s** | **14.1s** | **16.6s** | **44.9s** *(Ready +16.6s)* | 0 *(과도기 후보 2)* | 0 |
| **E5-H** | Hub 노드 정지 | — | — | 측정하지 않음 | — | — | — | — |

탐지 지연은 장애가 처음 열린 시각(`opened_at`) 기준이다. 확정 시각(`confirmed_at`) 기준으로는 E2-a `scale=0` 평균 14.4s, E2-b 평균 10.6s이며, E5는 열린 시각이 곧 `Unreachable` 확정이다.

### 7.2 탐지 · 복구 지연 요인 분해
1. **Probe 기반 장애 (E2-a `scale`, E2-b, E3, E4 → 평균 9.6s \~ 13.2s)**: `Probe 주기(5s) × 2회 연속 다수결 + Timeout(최대 2~4s) + 1초 평가` 구조로 인해 일관되게 15초 이내에 수렴했다. E2-a `delete`는 K8s Pod 교체 이벤트와 단기 재시작 규칙 결합으로 **8.1s**까지 단축됐다.
2. **Heartbeat 기반 장애 (E5 → 평균 14.1s)**: 마지막 수신(최대 5초 전) 이후 `Unreachable 15s + 1초 평가` 합산 이론 범위(10\~16초)와 실측이 정확히 일치했다.
3. **리소스 기반 장애 (E1 → 평균 58.0s)**: kubelet `/stats/summary`의 실제 갱신 주기(약 15\~20초)마다 새 샘플을 인정하는 중복 제거 규칙과 `연속 3샘플`이 곱해져 약 58초가 소요되었다.
4. **E2 계열 복구 확정 지연(45\~77s) vs E5 노드 복구 지연(43.9\~46.5s)**: E2 계열은 첫 정상 시각(`recovered_at`) 이후에도 1분 오류율 창이 10% 미만으로 비워질 때까지 `WARN(오류율)`를 유지하고, E5는 OS 부팅·Agent 재기동 후 10초 내 연속 2회 수신까지 걸린 시간(K8s `Ready` 전이 대비 평균 **16.6s**)이다.
5. **오탐/미탐 해석**: E0 30분 기준선 오탐 **0건**, E3 `20ms` 대조군 오탐 **0건**, E1\~E5 장애 주입 **21회**(E1-b 1회 · E0 1회 · 대조 2회 포함 총 **25회** 실측)에서 미탐 **0건**을 달성했다.

오탐은 E0 정상 30분 1회와 E3 대조군 20ms 2회로 측정했다. 장시간 운전 오탐률을 말하기에는 측정 범위가 제한적이다.

### 7.3 관측기 자체 오버헤드 및 처리량 측정
상시 트래픽 유지 · 약 40시간 연속 운전 시점(`2026-11-30T16:56~17:01Z`)에서 Hub `GET /diag` 응답과 `kubectl top nodes/pods --containers`(핵심 수집 경로가 아닌 일회성 오버헤드 측정용으로만 `metrics-server` 활용)로 관측기 자체 자원 소모와 처리량을 실측했다([원본 측정 기록](../experiments/E0/observer-overhead.md)).

| 컴포넌트 (Namespace) | Pod 수 | 요청 / 상한 (Pod당) | 실측 CPU 합계 | 실측 메모리 합계 | 클러스터 총 용량 대비 (9,000m · 8,868 MiB) |
|---|---:|---|---:|---:|---:|
| `observer-hub` (`observer-system`) | 1 | `50m / —` CPU · `64Mi / 256Mi` | **28m** | **19 MiB** | 0.31% · 0.21% |
| `observer-agent` (`observer-system`) | 3 | `10m / —` CPU · `32Mi / 64Mi` | 2m × 3 = **6m** | 7\~8 MiB (**23 MiB**) | 0.07% · 0.26% |
| `observer-collector` (`observer-net`) | 3 | `10m / —` CPU · `32Mi / 64Mi` | 1\~3m (**6m**) | 7\~15 MiB (**31 MiB**) | 0.07% · 0.35% |
| **관측기 전체 합계** | **7** | — | **40m** | **73 MiB** | **CPU 0.44% · 메모리 0.82%** |

- **클러스터 용량 및 실사용량 대비 비율**: 클러스터 전체 용량 대비 **CPU 0.44% · 메모리 0.82%**(유휴에 가까운 동일 시점 3노드 실사용량 `184m` · `3,783 MiB` 대비 CPU `21.7%` · 메모리 `1.9%`)를 점유하며 상시 안정 운전했다.
- **메모리 · 전송량 · 큐 안정성(`GET /diag`)**: 1차 링 저장소는 시계열 `196 / 2,000`개(`9.8%`)·추정 메모리 **`2.79 MiB / 64 MiB (4.4%)`**만 점유했고, 누적 배치 `25,795`건(상한 64 KiB, 초과 0건) 및 conntrack 덤프 `12,844`건(`2,010만` 엔트리, 덤프당 노드별 `992~2,000`건)을 처리하면서 탐지 엔진 큐 · 토폴로지 큐 · PostgreSQL 큐 드롭은 모두 **0건**을 유지했다.
- **conntrack 덤프 상한 정책**: conntrack 수집기는 덤프당 2,000 flow 상한이 있어, 연결이 많은 `master-3`에서 `TIME_WAIT`·`CLOSE` 항목을 먼저 버린다(누적 467,868건, 전체 약 2,010만 엔트리의 약 2.3%). 신규·실패·활성 연결은 우선 유지하므로 Edge 발견과 실패 표시에는 영향이 없도록 설계했다.

![3노드 K3s HA 및 전체 Pod 배치 실측](../experiments/E0/screens/cluster-pods-wide.jpg)
*<small>[그림 14] 3노드 K3s HA 및 전체 Pod 배치 실측 — `online-boutique` 11 · `observer-system` 4 · `observer-net` 3 (IP 마스킹 · 40시간 연속 운전)</small>*

---

## 8. 한계와 개선

| 구분 | 한계 항목 | 원인 | 개선 방향 |
|---|---|---|---|
| **설계 한계** | 메트릭·Probe DB 저장 및 동적 기준선 미구현 | 현재 PostgreSQL은 Incident·전이·이벤트(최근 1,000건)만 영속화하며, 메트릭 적재 및 기준선 학습은 3단계 확장 범위로 남겨둠 | 시계열 테이블 적재 파이프라인 및 정상 구간 p95 동적 기준선 학습 추가 |
| **설계 한계** | 단일 Hub 배치 (SPOF) & `E5-H` 미측정 | Active-Standby 리더 선출 및 쓰기 펜싱 미구현 | `leases` 기반 리더 선출 + DB 펜싱 도입으로 Hub 노드 장애 무중단 승계 |
| **실험 실측** | E1 탐지 지연 55.5\~61.5s | kubelet Summary 갱신 간격(15\~20s) × 연속 3샘플 조건 | `cgroup v2` CPU stat 직접 읽기 경로 전환 또는 연속 2샘플로 조정 |
| **실험 실측** | E4 `OUTPUT DROP` 시 conntrack 빨간 점선 미표시 | 호출자 Pod netns 내부에서 `SYN`이 버려져 호스트 conntrack 미기록 | 대상 Ingress/호스트 `FORWARD` 차단 또는 eBPF 소켓 훅으로 호출자 내부 실패 관측 |
| **설계 한계** | L2 동일 대상 Edge 간 Probe TCP RTT 공유 | 무수정 원칙상 실제 앱 요청 RTT 대신 호출자 노드 Agent Probe RTT 사용 | 향후 eBPF `tcp_probe`/HTTP 파싱으로 실제 요청별 RTT 분리 |
| **실험 실측** | E3 대조군(`20ms`) 시 `frontend` 지연 연쇄 경고 | `frontend` 홈 1회가 `currencyservice.Convert()`를 다수 순차 호출(추정)해 지연 증폭 | 초기값(`25ms`) 대신 정상 구간 p95 기반 동적 기준선과 호출 깊이 반영 |
| **실험 실측** | E2-a `scale=0` 시 토폴로지 `gone` Edge 회색 덮임 | `edgeFaded` 스타일이 대상의 `DOWN` 빨간색을 덮어 회색 점선으로 표시 | `DOWN`·`Unreachable` 대상 Edge는 `faded`보다 상태 색 우선 적용 |
| **실험 실측** | E5 VM 재기동 후 노드 시계 편차 (`+8.3~53.7s`) | UTM VM 일시정지/재부팅 후 호스트-게스트 간 시간 점프 | 게스트 `chrony` `makestep` 설정으로 부팅 직후 즉시 동기화 |
| **설계 한계** | 클러스터 내부 Agent↔Hub 평문 HTTP | 내부 NetworkPolicy + projected Pod 토큰(1시간)만 적용, mTLS 미구현 | 자동 인증서 회전 기반 내부 mTLS 적용으로 전송 구간 암호화 |
| **실험 실측** | 요청 폭주에서 드롭 미재현 | `burst 60×60s`에서 1,601건 모두 2xx (지연으로 흡수) | 동시성·지속 시간을 늘리거나 리소스 한도를 낮춰 non-2xx 조건에서 오류율 탐지 재검증 |
| **실험 수정 완료** | 다중 시계열 `수집 중단` 라벨 겹침 *(해결)* | CPU·메모리·디스크 샘플 시각 미세 차이로 3회 중복 렌더링됨 | **PR #112/#113에서 gap 구간 병합 및 라벨 위치 수정·배포 검증 완료** |

---

## 9. 개발 방식

본 프로젝트는 **인간 승인 게이트 기반 설계(11개 아키텍처 결정 문서) → 19개 단위 작업 명세 분할 → 자동 검증(CI/verify) → 실클러스터 실험(E1\~E5 21회 + E1-b 1회 + E0 1회 + E3 대조 2회 = 총 25회 실측)** 흐름으로 수행했다.

- **아키텍처·품질 통제**: 모든 패키지 경계 규칙(`internal/archtest`)과 `wire` 퍼징, static 파일 용량·무외부참조 검증을 GitHub Actions `CI/verify` 게이트로 강제해 회귀를 차단했다.
- **실행 권한 분리**: 클러스터 변경·장애 주입·비밀값(`HUB_TOKEN`, DB DSN) 관리는 사람이 직접 수행하고, AI 세션은 설계·코드 작성·실험 관찰·문서화를 담당하여 실험 무결성과 보안을 동시에 확보했다.

---

## 부록. 설계 결정 문서 목록 (`docs/decisions/`)

| 문서 | 설계 주제 |
|---|---|
| `ADR-001` | Observer 전체 아키텍처 — 컴포넌트 분해, 실행 단위, 데이터 흐름, Hub 배치 |
| `ADR-002` | Probe 전략 — 종류, 대상, 출발지, 주기, E4 대응 |
| `ADR-003` | Node·Container 메트릭 수집 경로 |
| `ADR-004` | Kubernetes API 사용 — 조회 방식, 조회 주체, 조회 범위 |
| `ADR-005` | Heartbeat와 노드 장애 판정 |
| `ADR-006` | Detection Engine — 판정 규칙, 원인 구분, 상태 전이, Incident |
| `ADR-007` | Storage와 데이터 내구성 |
| `ADR-008` | 권한과 격리 — Namespace, PSA, RBAC, Hub 인증, NetworkPolicy, AI 계정 |
| `ADR-009` | Dashboard — 구현 방식, 화면, 갱신, 노출, Edge 표현 |
| `ADR-010` | 개발 언어·빌드·이미지 배포 |
| `ADR-011` | 실제 통신 관측 — 토폴로지 Edge 발견과 Edge 품질 (보너스 L1\~L3) |
