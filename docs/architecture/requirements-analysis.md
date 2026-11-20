# 요구사항 분석 및 설계 로드맵

- Status: Draft — Planning 세션 산출물, 사람 검토 필요
- Date: 2026-11-08
- 근거: 과제 요구사항 #1(교수 구두), #2(문서), CLAUDE.md, Playbook v0.3 §2·§3·§7·§8·§9
- 이 문서는 결정을 확정하지 않는다. 결정은 `docs/decisions/ADR-*.md`에서 사람이 승인한다.

## 1. 요구사항 정리

### 1.1 기본 과제 (125점)

| 평가 항목 | 점수 | 요구 내용 | 담당 컴포넌트 | 제출 증거 |
|---|---|---|---|---|
| Monitoring Agent·메트릭 수집 | 25 | 노드·컨테이너/Pod CPU·메모리·네트워크 I/O, 서비스 상태, Heartbeat | Agent (DaemonSet) | 수집 API 원본 출력, 수집 주기·누락률 |
| Collector·데이터 관리 | 20 | 다중 Agent 수신, 정규화, 노드·서비스 식별, 타임스탬프 저장·조회, 보존 | Collector | 조회 API 출력, 보존 정책 동작 |
| 상태·통신 성능 측정 | 20 | 가용 상태, 응답시간/RTT, 오류율/Timeout | Agent Probe | 서비스별 RTT·오류율 시계열 |
| 장애 탐지 엔진 | 25 | 임계값·규칙, **상태 전이, 중복 억제, 복구, 판정 근거** 기록 | Detection Engine | Incident 이력(발생·복구·근거) |
| One-Screen Dashboard | 10 | 전체 상태 요약, 핵심 메트릭 추이, 현재·최근 장애, 자동 갱신, 스크롤 없이 | Dashboard | 정상·장애 상황 스크린샷 |
| 검증·결과 분석 | 25 | E1~E5 재현, 탐지 지연, 오탐/미탐, 한계 | 실험 기록 | `docs/experiments/` |

### 1.2 보너스 (최대 75점, 실제 동작·증빙 시에만)

| Level | 내용 | 점수 | 기본 설계에 주는 제약 |
|---|---|---|---|
| L1 | 관찰된 호출 관계를 방향성 Edge로 그린 토폴로지 | +20 | **실제 서비스 간 트래픽**을 봐야 한다 (정적 목록 불가) |
| L2 | Edge별 RTT·Timeout·오류 시각화 | +25 | Edge 단위 성능 데이터 필요. Active Probe 결과와 실제 관측을 구분 표기 |
| L3 | 실제 트래픽 기반 자동 발견·동적 갱신 | +30 | 정적 서비스 목록 없이 관계 발견 |

기본 125점은 토폴로지 없이 받을 수 있다. 보너스는 기본 완료 후 착수하되, 기본 아키텍처가 보너스를 막지 않도록만 설계한다.

### 1.3 필수 실험 → 탐지 신호 매핑

| 실험 | 주입 (사람, Level 3) | 1차 신호 | 보조 신호 | 설계상 난점 |
|---|---|---|---|---|
| E1 CPU Overload | 특정 서비스에 CPU 부하 | 컨테이너 CPU 사용량 / limit 비율 | 응답시간 증가, CPU throttling | 수집 경로별 해상도 차이 (kubelet Summary 갱신 간격: 기준선 관찰 약 6초 1회, 분포는 ADR-003 V4) |
| E2 Service Failure | Pod 삭제 / 프로세스 kill | Probe 연속 실패 | restartCount 증가, Pod phase, Endpoint 제외 | 자동 재시작이 Probe 주기보다 빠르면 실패를 놓침 → restartCount 보조 필요 |
| E3 Network Delay | `tc netem delay` | Probe RTT 증가 | 업무 호출 응답시간 증가 | 주입 위치(노드 NIC / Pod veth)에 따라 영향 범위가 다름. `sch_netem` 커널 모듈 유무 확인 필요 |
| E4 Network Failure | 특정 서비스 간 연결 차단 | 프론트엔드 업무 호출 실패 + 헬스 정상 → 의존 구간 의심(ADR-002 D6, ADR-006 D3) | 실제 연결 관측의 "응답 없는 시도"로 끊긴 구간 특정(ADR-011 D3) | Agent의 Probe는 출발지가 달라 "A→B 차단"을 보지 못한다. 장기 gRPC 연결은 정책 적용 후에도 유지될 수 있다(§8.3) |
| E5 Node Failure | 노드 1대 중지·격리 | Heartbeat 미수신 | K8s Node Ready, 다른 노드에서 본 해당 노드 Pod Probe 실패 | 관측자(Collector)가 그 노드에 있으면 관측 불능. etcd Quorum 2/3 유지 |

### 1.4 해석이 필요한 항목 (사람 판단)

| 항목 | 쟁점 | 처리 |
|---|---|---|
| "Collector와 Detection Engine" | 별도 배포 단위가 필요한가, 논리 구성이면 되는가 | 문서 문맥상 논리 구성으로 읽힘. ADR-001 |
| kubelet/cAdvisor·metrics-server 사용 | 명시 금지는 Prometheus·Grafana뿐. 그러나 Agent 25점은 "직접 수집"을 보여야 함 | ADR-003 |
| 무한루프(프로세스 생존·무응답) | 구두 요구. 문서 E1~E5에는 없음 | Probe 설계에 포함 권장. ADR-002 |
| 최소 10개 서비스 | Online Boutique 핵심 서비스는 정확히 10개. `redis-cart`를 포함하면 11개. `loadgenerator`는 트래픽 발생기라 관측 대상에서 제외 | 관측 대상 목록을 baseline에 확정 |

## 2. 제약과 비기능 요구

| 구분 | 내용 |
|---|---|
| 자원 | VM 3대 × 약 3GB, ARM64. 3대 모두 etcd server 노드로 추정(확인 필요). 관측 컴포넌트 예산 제안: Agent ≤ 64Mi/노드, 중앙 컴포넌트 ≤ 256Mi |
| 일정 | 12/1 수업 전 마감, 약 3주. 시험·캡스톤과 겹침 → 기본 125점 우선, 보너스는 선택 |
| 탐지 지연 목표 (사람 결정 2026-11-20) | 서비스 DOWN ≤ 15s, 노드 Unreachable ≤ 20s, 통신 지연 WARN ≤ 15s, CPU 과부하 ≤ 30s. 확정 시각 기준, 첫 이상 신호 시각 병기(ADR-006 Context) |
| 오탐 억제 | 단발성 실패로 상태를 바꾸지 않는다 (연속 N회 규칙, 히스테리시스) |
| 시간 | Agent 시각과 수신 시각을 함께 저장해 노드 간 시계 오차를 기록 (§9) |
| 정책 | 대상 무수정(§2), 최소 권한(§7.7), `nodes/proxy` 금지, 장애 주입은 사람 |

## 3. 아키텍처에 영향을 주는 핵심 쟁점

1. **관측자 자신의 장애 (E5)** — 중앙 컴포넌트가 장애 노드에 있으면 탐지 자체가 멈춘다. 배치와 재스케줄 전략이 필요하다. → ADR-001 D4
2. **Probe 출발지 문제 (E4)** — "checkout→payment 차단"은 Agent에서 payment로 보내는 Probe로는 보이지 않는다. 호출자 관점 관측(호출자 Pod의 네트워크 네임스페이스에서 Probe, 실제 연결 상태 관측, 프론트엔드 경유 업무 호출) 중 하나가 필요하다. → ADR-002
3. **무한루프 탐지의 한계** — L4 TCP 연결은 앱 스레드가 멈춰도 커널이 핸드셰이크를 완료하므로 UP으로 보인다. gRPC Health도 별도 스레드/고루틴에서 응답하면 SERVING을 유지할 수 있다. 실제 업무 메서드 호출 + Deadline이 필요하다. → ADR-002
4. **Agent 권한 수준 ↔ PSA `restricted` 충돌 (§7.3)** — 2·3의 해법과 수집 경로(ADR-003)에 따라 Agent가 hostNetwork/hostPID/hostPath를 필요로 할 수 있다. 가장 낮은 권한으로 요구사항을 충족하는 조합을 고른다. → ADR-008
5. **이미지 배포 경로** — 저장소가 비공개이므로 비공개 레지스트리를 쓰면 imagePullSecret(Secret)이 필요하다. 대안: 공개 이미지 패키지, 노드별 `ctr images import`(Level 4). → ADR-010
6. **자원 예산** — 관측 컴포넌트가 VM 메모리를 압박하면 그 자체가 E1류 오탐 원인이 된다.

## 4. 설계 전에 확인할 인프라 사실 (사람이 실행 후 정제 출력 제공)

확인 결과(2026-11-09)는 [cluster-baseline.md](../baseline/cluster-baseline.md)에 기록했다.

| # | 항목 | 필요한 이유 | 명령 (조회 전용) |
|---|---|---|---|
| 1 | 노드 역할·IP·OS·커널·Taint | DaemonSet 배치, 커널 기능 | `kubectl get nodes -o wide`, `kubectl describe nodes \| grep -A3 Taints` |
| 2 | OB Namespace·서비스·포트 | 관측 대상 목록, Probe 포트 | `kubectl get deploy,svc -A -o wide` |
| 3 | OB Probe 형식 | gRPC Health 지원 여부 | `kubectl get deploy -n <ns> -o jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.spec.template.spec.containers[0].readinessProbe}{"\n"}{end}'` |
| 4 | OB resource requests/limits | CPU 과부하 기준(사용량/limit) | `kubectl get deploy -n <ns> -o jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.spec.template.spec.containers[0].resources}{"\n"}{end}'` |
| 5 | loadgenerator 동작 여부 | 반복 가능한 실제 트래픽 수단이 있는지. 보너스 L1/L3(관측 기반 토폴로지) 증빙과 부하 상태 측정에 필요. 능동 Probe의 RTT·지연 측정에는 필수가 아님 | `kubectl get deploy -n <ns> loadgenerator` |
| 6 | metrics-server | 의존 여부 결정(ADR-003) | `kubectl get apiservice v1beta1.metrics.k8s.io`, `kubectl top nodes` |
| 7 | kubelet Summary API 내용 | Pod별 네트워크 I/O 제공 여부 | `kubectl get --raw /api/v1/nodes/<node>/proxy/stats/summary \| head -c 3000` (관리자 진단용 1회) |
| 8 | cgroup 버전 | 직접 cgroup 수집 가능성 | 노드에서 `stat -fc %T /sys/fs/cgroup` (Level 4) |
| 9 | netem 모듈 | E3 가능 여부 | 노드에서 `modinfo sch_netem` (Level 4) |
| 10 | NetworkPolicy Controller·CNI | E4·NetworkPolicy 설계 | `/etc/rancher/k3s/config.yaml`의 `disable-network-policy`, `flannel-backend` 확인 (Level 4) |
| 11 | conntrack | 보너스 L1/L3 후보 | 노드에서 `ls /proc/net/nf_conntrack; lsmod \| grep nf_conntrack` (Level 4) |
| 12 | 노드 여유 메모리 | 자원 예산 | `kubectl top nodes`, 노드에서 `free -m` |
| 13 | 시간 동기화 | 실험 시각 기록 | 노드에서 `timedatectl; chronyc tracking` (Level 4) |
| 14 | OB ARM64 이미지 출처 | 이미지 배포 경로 결정 | 사람이 기억/기록 |

## 5. ADR 로드맵

한 번에 하나씩 논의·승인한다. 선행 ADR이 `Accepted`가 되기 전에는 후속 ADR을 확정하지 않는다.

진행 순서 조정(2026-11-10): ADR-001 검토 결과 Ack 의미·Hub 재배치·채점 증거가 저장소 내구성에 걸려 있어 **ADR-007을 ADR-002보다 먼저** 진행한다.

| ADR | 주제 | 선행 | 상태 |
|---|---|---|---|
| 001 | Observer 전체 아키텍처 — 컴포넌트 분해, 실행 단위, 전송 방향, 중앙 컴포넌트 배치 | — | Accepted |
| 002 | Probe 전략 — L4 TCP / L7 HTTP·gRPC Health / 업무 호출, Probe 출발지(E4), 주기·Timeout | 001 | Accepted |
| 003 | Node·Container 메트릭 수집 경로 — kubelet Summary(`nodes/stats`) / cgroup 직접 / metrics-server | 001 | Accepted |
| 004 | Kubernetes API 사용 — LIST/WATCH(Informer) vs Polling, Watch 주체 | 001 | Accepted |
| 005 | Heartbeat와 노드 장애 판정 — Unreachable/Suspected 규칙 | 001, 004 | Proposed (초안 작성됨. 10초·15초 2단계, 교차 근거 분류, E5/E5-H 실험 분할) |
| 006 | Detection Engine — 상태 전이, 임계값, 중복 억제, 복구, 근거 | 002, 003, 005 | Proposed (초안 작성됨. 다수결 판정, 원인 분류, 기준선, Incident 승격·연결) |
| 007 | Storage와 보존 | 001 | Accepted |
| 008 | Agent 권한 — RBAC, PSA, NetworkPolicy, 개발·배포 Namespace | 002, 003, 004 | Proposed (초안 작성됨. Namespace 3개, Pod 토큰 검증, Hub ingress 제한, AI 읽기 계정) |
| 009 | Dashboard 구현 방식 | 006, 007 | Proposed (초안 작성됨. 직접 SVG, 5초 폴링, NodePort + 읽기 전용 토큰) |
| 010 | 개발 언어(Go)·빌드·이미지 배포 | — | Accepted |
| 011 | (보너스, 필수) 실제 통신 관측 — conntrack / socket diag 등 | 001 | Proposed (초안 작성됨. conntrack 주기 덤프, 실측 반영. D0 선택지 A·D6 `curl` 스크립트는 사람 결정 2026-11-17) |

### 5.1 구현 순서 (사람 결정 2026-11-20, [검토](adr-review-2026-11-20.md) [19])

결정을 바꾸지 않고 구현 순서만 정한다.

1. 기본 125점 경로: 수집 → 핵심 판정 규칙(오류율 히스테리시스 포함) → 기본 대시보드 → Incident·K4 DB 저장 → E1~E5 실험
2. 보너스 핵심: conntrack 수집기(ADR-011 D2 분류 규칙 0·1번, `cmd/agent --mode=conntrack`) + 토폴로지 SVG 탭. ADR-011 Context상 L1~L3는 필수 목표다
3. 여유가 있으면: 메트릭 DB 비동기 저장(ADR-007 K1·K2), 기준선 학습·DB 저장(ADR-006 D4), 시계 점프 기록(ADR-005 D5), 외부 진입·NodePort Edge·후보 키(ADR-011 D2), AI 계정(ADR-008 D8), Admission(ADR-008 D7)

다음 Task에 넣을 TASK-001 코드 수정 (검토에서 확인)

- Agent: `401`·`403`은 버리지 않고 토큰 재읽기 후 재시도(ADR-001 변경 이력, ADR-008 D5, 검토 [23])
- Hub 입력 검증: 미래 시각 상한 30초 → 1시간, `boot_started_at` 역전은 거부 대신 기록(ADR-005 D5, 검토 [24])
- Hub 응답: `applied`/`stale_seq`/`stale_boot`, ADR-007 `AcceptedVolatile`/`Duplicate`, ADR-002 D5 대상 목록을 한 스키마로(검토 [27])
- Agent 루프: 고정 주기, 대상 동시 Probe, 업무 호출이 배치 전송을 막지 않음(ADR-006 D1 전제, 검토 [4])
- Hub 상태: 주 Agent와 수집기를 경로·상태로 분리할 자리(ADR-005 D1, 검토 [1])

외부 DB 제공자는 Supabase Free(도쿄)로 정했다(2026-11-20, adr-007-review-log §12.1). 사람이 할 일: DB Task에서 Secret 생성(스크립트로 제공), 실험일마다 `pg_dump`(ADR-007 U6). Hub Service `clusterIP`는 `10.43.0.50`으로 정했다(ADR-005 D1).
