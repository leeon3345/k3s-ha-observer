# ADR-011: 실제 통신 관측 — 토폴로지 Edge 발견과 Edge 품질 (보너스 L1\~L3)

- Status: Accepted (2026-11-20, Human, 조건부 — D2 개정 조건: V1·V12 (c)에서 출발 노드 항목이 없는 경로가 확인되면 그 경로만 후보 키 병합으로 개정)
- Date: 2026-11-10
- Deciders: Human (최종), AI (초안)
- Related: [ADR-001](ADR-001-observer-architecture.md) D3 (Accepted), [ADR-007](ADR-007-storage-durability.md) K7·D3 (Accepted), [ADR-010](ADR-010-go-build-image.md) (Accepted), [cluster-baseline.md](../baseline/cluster-baseline.md) §1, [adr-011-review-log.md](../architecture/adr-011-review-log.md), [ADR-002](ADR-002-probe-strategy.md) D1\~D3 (Accepted), [ADR-004](ADR-004-k8s-api-access.md) D2·D3 (Accepted), [ADR-005](ADR-005-heartbeat-node-failure.md) D1 (Accepted), [ADR-008](ADR-008-permissions-isolation.md) D4\~D6 (Accepted), [ADR-009](ADR-009-dashboard.md) D6 (Accepted)

## Context

보너스 L1\~L3(+75)은 필수 목표다. L1은 관찰된 호출 관계를 방향이 있는 Edge로, L2는 Edge별 RTT·Timeout·오류를, L3는 정적 목록 없이 실제 트래픽에서 발견하고 동적으로 갱신하는 것이다. 과제는 메타데이터상의 존재 관계와, 실제 연결 관측이나 능동 Probe 결과를 구분하라고 요구한다.
대상 앱은 수정할 수 없고 사이드카 주입은 §2 경계 문제다(Playbook §2). Online Boutique는 서비스 간 gRPC를 쓰며, 오래 유지되는 연결이 많다(Playbook §8.3).
기준선(2026-11-09): 3노드 모두 `nf_conntrack`·`nf_conntrack_netlink`이 로드돼 있고 `/proc/net/nf_conntrack`는 없다. CNI는 K3s 기본(flannel)이고 NetworkPolicy는 내장 컨트롤러로 **추정**한다. Pod·Service CIDR은 K3s 기본값(`10.42.0.0/16`, `10.43.0.0/16`, [k3s server](https://docs.k3s.io/cli/server))으로 추정했고, 아래 실측에서 두 대역 모두 실제로 쓰이는 것을 확인했다.
**실측(2026-11-10, master-1·master-2, 사람 실행)**: `kubectl debug node/<node> --profile=netadmin --image=nicolaka/netshoot`로 호스트 네트워크에서 conntrack을 조회했다. Mac에서 NodePort로 홈·상품 화면 요청을 보내는 동안, frontend가 연 장기 gRPC 연결 5개(currency, recommendation, productcatalog, cart, ad)를 호출 쪽·받는 쪽 노드 양쪽에서 확인했다. 결과와 해석은 [adr-011-review-log.md](../architecture/adr-011-review-log.md) §3·§3.1에 있다.
**교차 검토(2026-11-10)**: 사람이 "실제 통신 관측 유지(선택지 A)"와 "노드 권한 제거(선택지 B)"를 과제 요구사항 우선·보안 차순위로 비교하도록 요청했다(review-log §6\~§8). 아래 Options 표의 A\~F는 관측 기술이고, 선택지 A·B는 권한 방향이다. 둘은 다른 분류다.

## Options

| | 대안 | 장점 | 단점·위험 |
|---|---|---|---|
| **A** | **conntrack netlink 주기 덤프 (노드 host netns)** | 대상 무수정. 이미 열려 있던 장기 gRPC 연결도 첫 덤프에서 보임. 종료된 TCP도 `TIME_WAIT` 동안 남음(실측: 최대 약 120초, [nf_conntrack sysctl](https://www.kernel.org/doc/Documentation/networking/nf_conntrack-sysctl.txt)). 순수 Go 라이브러리 있음 | RTT 없음. 바이트 카운터는 `nf_conntrack_acct`(기본 0)를 켜야 함(노드 sysctl, Level 4). `hostNetwork`와 `NET_ADMIN`이 필요(필요성은 실측 확인, `NET_ADMIN` 단독으로 충분한지는 V14) |
| B | conntrack 이벤트 구독 (NEW/DESTROY) | 짧은 연결을 놓치지 않음 | 구독 전에 열린 연결은 안 보임(장기 gRPC). 시작 시 전체 덤프와 함께 써야 함. 부하 시 이벤트 유실(버퍼 넘침) 처리가 필요. 권한은 A와 같음(`NET_ADMIN`) |
| C | `sock_diag`(inet_diag) + `tcp_info` RTT | 실제 연결의 커널 RTT를 얻음 | 소켓이 Pod netns마다 있어 각 netns에 들어가야 함 → `hostPID` + `CAP_SYS_ADMIN`(setns). 구현량 큼 |
| D | eBPF (kprobe·sockops) | 호출 단위 지연까지 가능 | BTF·`CAP_BPF`/`CAP_PERFMON`/`CAP_SYS_ADMIN`, 커널별 검증. 2주 일정에 위험 |
| E | `/proc/<pid>/net/tcp` 파싱 | 라이브러리 없음 | `hostPID` 필요, netns별 순회, RTT 없음. 주소→Pod 매핑을 따로 해야 함 |
| F | 사이드카·서비스 메시 | L7 단위 정밀 관측 | 대상 Manifest 변경 = §2 경계 문제. 제외 |

## Decision

결정 (Accepted, 2026-11-20, Human, 조건부 — D2 개정 조건)

### D0. 관측 방향: 실제 통신 관측 유지(선택지 A) — 사람 결정 (2026-11-17)

| | 선택지 A — 실제 통신 관측 유지 | 선택지 B — 노드 권한 제거 |
|---|---|---|
| 방식 | 전용 conntrack 수집기만 `hostNetwork`·`NET_ADMIN`으로 덤프(D5). Hub·주 Agent에는 노드 네트워크 권한 없음 | conntrack·eBPF 없이 K8s 메타데이터와 능동 Probe만 사용 |
| L1 (+20) 관찰된 호출 관계를 방향성 Edge로 | 핵심 경로 일부 확인, 전체 경로 검증 전. 실측으로 frontend → 5개 서비스를 방향까지 확인(V2). 결제 흐름은 미관측(D6 트래픽 필요) | 불확실. 메타데이터에는 호출 관계가 없다. Deployment 환경 변수(`*_SERVICE_ADDR`)에서 뽑으면 "설정상 관계"이지 관찰이 아니다. Probe 성공은 실제 앱 호출 관계의 증거가 아니다 |
| L2 (+25) Edge별 RTT·Timeout·장애 | 관측 신호(새 연결 수, 응답 없는 시도) + 능동 Probe | Probe RTT·Timeout은 만들 수 있으나 Edge가 없으면 "Edge별"로 붙일 대상이 없다. Probe RTT는 실제 gRPC·업무 요청 RTT가 아니다 |
| L3 (+30) 정적 목록 없이 실제 트래픽에서 발견 | 충족 가능, V6 검증 대기 | 문구상 충족하지 못한다. 실제 트래픽을 보지 않는다 |
| 점수 위험 | V6·V7 등 미검증분 | L3 30점은 사실상 잃고, L1·L2 45점은 채점자 해석에 달림 |
| 보안 | 수집기에 `hostNetwork` + `NET_ADMIN`이 필요하고, **UID 0이 필요할 수 있다**(V14: 시험한 비루트 Pod는 실패했으나 원인 미확인, root 필수 여부 미결). 노드 네트워크 설정을 바꿀 수 있는 권한이 남는다(D5 잔여 위험). 통제는 위험 축소이지 제거가 아니다 | Observer에 노드 네트워크 권한이 없다. 이 권한에서 오는 위험만 없어질 뿐, Hub API 노출·K8s 조회 권한·Agent 침해 같은 일반 위험은 A와 같이 남는다 |
| 구현·운영 | DaemonSet·Namespace 1개 추가, 덤프·매핑·필터 | 적음 |

- **권고: 선택지 A.** 과제 요구 우선 기준에서 B는 L3를 문구상 충족하지 못한다. A의 잔여 위험은 보고서에 적는다.
- **미결 U-B (사람 확인)**: B 방식(메타데이터 + Probe)이 L1·L2 Edge로 인정되는지 채점 기준 확인. B를 고려할 때만 필요하다.
- **사람 결정(2026-11-17): 선택지 A.** D1\~D5는 선택지 A를 전제로 한다. U-B(선택지 B의 채점 인정 여부)는 확인하지 않는다.
- 이 결정으로 ADR-002 D7의 보완(사용자 트래픽이 만든 주문 구간 연결을 관측)이 가능해진다.

### D1. 관측 원천: conntrack 주기 덤프 (대안 A)

- 각 노드의 conntrack 수집기(D5)가 host netns의 conntrack 테이블을 **10초마다(설정값)** 덤프한다. 대상은 TCP뿐이고, 출발지나 목적지가 Pod CIDR·Service CIDR·노드 IP인 항목만 남긴다.
- **이벤트 구독(Options B)은 초기 구현에 넣지 않는다.** 실측에서 1초 간격 `curl` 요청의 짧은 HTTP 연결과 kubelet Probe 연결이 `TIME_WAIT`·`CLOSE` 상태로 남아 덤프에 잡혔다(V4). 이미 열려 있던 장기 gRPC 연결도 첫 조회에서 보였다(V2).
  - 덤프가 놓칠 수 있는 것(V15 전 추정): 원칙적으로 테이블에 덤프 간격(10초)보다 짧게 남는 항목은 모두 빠질 수 있다. 현재 가장 우려되는 사례는 RST로 닫혀 `CLOSE` 상태로 약 10초(`nf_conntrack_tcp_timeout_close` 기본값)만 남는 연결(연결 거부 포함)이다. 테이블이 가득 차 커널이 항목을 일찍 지우는 경우도 있다. 정상 종료는 `TIME_WAIT`로 최대 120초 남는다. 누락 범위는 V15에서 정한다.
  - 영향 범위: Edge 발견(L1·L3)은 연결당 한 번만 보이면 되고, OB의 서비스 간 gRPC는 장기 연결이다. 영향은 "새 연결 수"(L2 관측 지표)와 짧은 HTTP 클라이언트(외부 진입)에 있다.
  - 보완 순서: 누락이 V15에서 실제 문제로 확인되면 ① 덤프 주기를 줄이고(예: 5초), ② 그래도 부족하면 "시작 시 전체 덤프 → 이벤트 구독 → 주기적 전체 덤프로 보정" 혼합안을 검토한다. 혼합안은 덤프와 구독 시작 사이의 경합, 이벤트 중복·순서, 수신 버퍼 초과(`ENOBUFS`) 뒤 재동기화, 덤프·이벤트 병합 로직이 추가된다.
  - 이벤트 구독도 `NET_ADMIN`이 필요하므로 권한 위험은 줄지 않는다. 출발 노드 egress에서 막혀 확정되지 않은 연결은 이벤트도 생기지 않으므로 E4 사각지대도 그대로다.
- 수집기는 원시 덤프를 그대로 보내지 않는다. 덤프마다 흐름 요약을 보낸다: 프로토콜, orig·reply tuple 전체, TCP 상태, status 플래그(`SEEN_REPLY`·`ASSURED`·`SRC_NAT`·`DST_NAT`), 남은 timeout, conntrack ID, 이번 덤프에서 처음 본 항목인지. Edge 집계와 노드 사이 병합은 Hub가 한다(D2). 노드에서 먼저 거를 범위(루프백·etcd 포트 등)는 V9 부하를 보고 TASK에서 정한다. ADR-001 D3 배치에 필드를 추가하는 방식이다(같은 스키마 버전 안에서 추가만 허용). Hub의 접수·저장 의미는 ADR-007 D3를 따른다(메모리 접수 `AcceptedVolatile`, DB는 비동기 저장).
- **송신 경로와 상태는 주 Agent와 분리한다**(ADR-001 변경 이력). 수집기는 흐름 경로(예: `/v1/flows`)로 보내고, Hub는 수집기 상태(자체 `boot_id`·`seq`·중복 키·마지막 수신·"수집 중단")를 주 Agent 상태와 따로 둔다. 수집기 배치는 Heartbeat가 아니다(ADR-005 D1). 둘 다 노드 이름을 `agent_id`로 쓰므로 한 상태에 섞으면 boot 교체 규칙이 서로를 밀어낸다. 수집기 `boot_id`는 D2의 "수집기 실행 세대"로도 쓴다.
- Hub 주소는 고정한 Hub Service `clusterIP`다(ADR-005 D1). Service 환경변수는 같은 Namespace에만 주입되어 `observer-net`에서는 쓸 수 없다.

### D2. Edge 생성 규칙 (L1·L3)

- **방향**: conntrack orig tuple의 출발지(연결을 연 쪽) → 목적지. 이것이 호출 방향이다.
- **매핑은 Hub가 한다**: Hub가 K8s API의 Pod·Service·Node 캐시(ADR-004 D3, 5초 LIST. EndpointSlice는 조회하지 않음)로 IP를 workload(Deployment)·Service로 바꾼다. 주 Agent와 수집기에는 API 서버 조회 권한이 없다(ADR-004 D2).
- **Service 경유 (실측 확인)**: 호출한 Pod가 있는 노드에서는 orig 목적지가 Service ClusterIP(10.43.x)로, reply 출발지가 DNAT 뒤 실제 백엔드로 보인다(실측: `10.42.0.27 → 10.43.0.1:443`, reply `192.168.64.11:6443`). 그래서 한 항목에서 `client → Service ClusterIP`(orig, 관측)와 실제 응답한 백엔드(reply, 관측)를 함께 얻는다. 화면의 Edge는 `호출 workload → 백엔드 workload`로 두고, 거친 Service는 Edge 속성(`via_service`)으로 붙인다. `Service → 백엔드`는 패킷이 따로 오간 구간이 아니라 DNAT 해석이므로, 따로 그리면 **파생**으로 표시한다.
- **노드 사이 중복 (실측 확인)**: 다른 노드의 Pod를 호출하면 받는 쪽 노드에도 항목이 생기고, 거기서는 orig 목적지가 이미 DNAT된 Pod IP로 보인다(실측: 호출 쪽 master-2 `10.42.1.26:55644 → 10.43.74.79:7000`, 받는 쪽 master-1 `10.42.1.26:55644 → 10.42.0.26:7000`, 둘 다 reply 출발지 `10.42.0.26:7000`). 두 항목의 orig tuple이 다르므로 5-tuple로는 합칠 수 없다.
  - **기본 중복 제거 정책: 출발 노드 항목만 인정한다 (채택 권고, 전제 검증 대기 — V1·V12).** 연결마다 첫 번째로 지나는 노드의 항목 하나만 Edge 원천으로 쓰고, 다른 노드의 같은 연결 항목은 버린다. 노드 사이 tuple 일치에 기대는 병합이 필요 없어진다. 분류는 아래 순서로 하고, 앞 규칙에 걸리면 뒤 규칙은 보지 않는다.
    0. **먼저 제외**: orig 출발지가 노드 IP, 그 노드 Pod 대역의 `.0`(flannel 주소)·`.1`(`cni0`, kubelet Probe)인 항목은 인프라로 분리한다. 이 두 주소는 Pod 대역 안에 있으므로 1번보다 먼저 걸러야 한다. 그렇지 않으면 kubelet Probe와 노드 프로세스의 연결이 Pod 출발로 잘못 분류된다.
    1. **Pod 출발 (우선)**: orig 출발지 IP가 그 노드에 배치된 **실제 Pod IP**(Hub의 Pod 캐시, hostNetwork Pod 제외)인 항목. Pod 대역(`spec.podCIDR`) 소속만으로 판정하지 않는다. 목적지가 ClusterIP·Pod IP·NodePort 중 무엇이든 이 규칙으로 분류한다. 실측에서 frontend(`10.42.1.26`, master-2)의 연결은 master-2 항목이 해당하고, master-1의 같은 연결 항목(orig 출발지가 다른 노드 Pod)은 버린다(DR-8·DR-9와 일치).
       - Pod가 NodePort를 부를 때도 이 규칙이 우선이라 외부 진입으로 이중 집계되지 않는다. 자기 노드 IP:NodePort면 그 노드에서 DNAT되어 백엔드가 보인다. 다른 노드 IP:NodePort면 출발 노드에서는 아직 DNAT 전이라 reply 출발지가 그 노드 IP:NodePort로 보일 것으로 본다(**추론**, V12 (c)). 이때 Hub는 `노드 IP:NodePort → Service`로 매핑해 `Pod → Service`(백엔드 미상) Edge로 표시하고, 실제 DNAT가 일어난 노드의 항목은 버린다.
    2. **외부 진입**: 1에 걸리지 않고, orig 출발지가 클러스터 밖(Pod CIDR·Service CIDR·노드 IP 목록에 없음)이며, orig 목적지가 그 노드 IP이고 목적지 포트가 실제 Service NodePort인 항목. Hub가 Service의 `spec.ports[].nodePort`와 Node 주소를 대조해 판정한다. 노드 IP는 Node 객체의 주소 **목록**으로 판정하고, 노드가 속한 서브넷(`192.168.64.0/24`)으로 판정하지 않는다. V12 실측의 외부 클라이언트(Mac `192.168.64.1`)가 같은 서브넷에 있다. "목적지가 노드 IP"만으로는 API 서버(6443)·kubelet(10250)·hostPort 같은 노드 포트와 구분되지 않는다.
       - `externalTrafficPolicy`에 따라 전달 방식이 다르다([Source IP](https://kubernetes.io/docs/tutorials/services/source-ip/)). `Cluster`(기본)는 다른 노드 백엔드로 보낼 때 출발지를 바꾸고(SNAT), `Local`은 받은 노드의 백엔드로만 보낸다. 받은 노드 항목의 orig tuple에는 두 경우 모두 원래 클라이언트 주소가 남을 것으로 본다(conntrack 의미에서 추론). 실제 정책 값과 항목은 V12로 확인한다.
       - LoadBalancer(ServiceLB)·Ingress(traefik) 경로는 이번 범위 밖이다. 이 클러스터는 `svclb-frontend-external`이 Pending이라 NodePort 30349만 쓴다(기준선 #4). 그 경로를 쓰면 진입이 svclb·traefik Pod 출발 연결로 보여 1번 규칙에 걸릴 것으로 본다(추론).
    3. **그 밖**: 노드 IP·`10.42.N.1` 출발(인프라), 다른 노드 Pod 출발, `10.42.N.0` 출발 항목은 Edge 원천으로 쓰지 않는다.
  - **남는 위험**: 출발 노드에 항목이 없거나 그 노드의 수집기가 보고하지 않으면, 그 연결은 백엔드 노드 항목으로 대신 만들지 않으므로 **누락된다**. 오합산·중복을 줄이는 대신 일부 관측을 포기하는 선택이다. 보고서 한계에 적는다. Hub는 보고가 끊긴 노드의 수집기를 "수집 중단"으로 표시해, 그 노드에서 나가는 Edge의 `IDLE`(트래픽 없음)과 구분한다.
  - 이 정책의 전제는 "출발 노드에 항목이 반드시 생긴다"이다. 노드 사이 Pod 호출은 실측(DR-8)으로 확인했고, 같은 노드 Pod 호출은 V1, 외부 NodePort 진입과 Pod의 NodePort 호출은 V12로 확인한다.
  - **개정 조건**: 수집기 구현 Task 첫 단계의 V1(같은 노드 호출)·V12 (c)(Pod의 NodePort 호출)에서 출발 노드에 항목이 생기지 않는 경로가 확인되면, 그 경로에 한해 후보 키(reply tuple) 병합으로 바꾸는 개정안을 올린다(ADR-003 D6·ADR-004 D5와 같은 방식).
  - **후보 키: `(프로토콜, reply 출발지 IP:port, reply 목적지 IP:port)`**. 출발 노드 규칙을 교차 확인하거나, 그 규칙이 실패할 때 노드 사이 병합에 쓴다. V12(2026-11-11)에서 **시험한 NodePort 사례 1건**은 두 노드의 reply tuple이 같았다(SNAT 때문에 출발지 포트도 `49001 → 49272`로 바뀌어, orig 쪽 값으로는 합칠 수 없음을 함께 보여 줌). Pod 간 경로는 호출 쪽 reply 목적지가 발췌에서 생략돼 아직 비교하지 못했다. 그래서 모든 경로에 대한 규칙으로는 확정하지 않고 후보로 둔다.
  - 이전 초안의 `(orig 출발지, reply 출발지)` 키는 SNAT이 있으면 깨진다. NodePort 진입은 받은 노드 항목의 orig 출발지가 외부 주소이고, 백엔드 노드 항목은 SNAT 뒤 주소(`10.42.0.0`)다.
  - **노드 안 연결 식별**: conntrack ID는 그 노드 커널 안에서만 의미가 있고, 항목이 사라진 뒤 다시 쓰일 수 있다(커널 구현 의존, V16에서 확인). 장기 전역 식별자로 쓰지 않는다. 연결 식별은 `(노드, 수집기 실행 세대, conntrack ID, orig·reply tuple 전체)`로 하고, 관측 시각(처음·마지막)을 함께 둔다. 수집기 실행 세대는 수집기가 시작할 때마다 바뀌는 값(시작 시각 등)이다.
  - 병합할 때 호출자·Service 정보는 NAT 플래그(`DST_NAT`, NodePort면 `SRC_NAT`도)가 있는 항목, 즉 첫 노드의 항목에서 가져온다.
- **인프라 분리 (실측 반영)**: 다음 출발지는 "인프라"로 분리하고 기본 화면에서 숨긴다.
  - 노드 IP(예: `192.168.64.11`): API 서버, etcd 피어(2379·2380), kubelet(10250), hostNetwork Pod.
  - **각 노드 Pod 대역의 게이트웨이 주소(`10.42.N.1`, 노드 `cni0` 주소)**: 실측에서 kubelet Readiness Probe가 노드 IP가 아니라 이 주소로 나타났다(`10.42.0.1 → 10.42.0.25:8080` 등). 노드별 Pod CIDR은 Node 객체의 `spec.podCIDR`에서 얻는다.
  - 주 Agent의 Probe·업무 호출(D3, ADR-002): 주 Agent는 일반 Pod라서(ADR-003 D2) Hub가 Agent Pod IP로 걸러 "Observer 발"로 분리한다(D6).
- **외부 진입 표시 (실측 발견)**: Mac에서 master-1 NodePort로 보낸 요청이 master-2의 frontend에 출발지 `10.42.0.0`으로 나타났다. NodePort 트래픽을 받은 노드가 출발지를 자기 flannel VXLAN 주소(Pod 대역의 `.0`)로 바꿔 보낸 것으로 본다(**해석, 미확인**: `ip -4 addr show flannel.1`로 확인). 출발 노드 정책에서는 외부 진입 Edge를 NodePort를 받은 노드의 항목(위 2번)으로 만들고, 백엔드 노드의 `10.42.N.0` 출발 항목은 그 연결의 중복이므로 **Edge로 만들지 않는다.** 이 해석(**V11 확인 전까지 가설**)은 인프라·진단 표시에만 쓴다. 외부 진입은 숨기지 않고 토폴로지의 진입점으로 보여 주는 것을 제안한다(AI 제안, 사람 미확정).
- **활성 판정 (실측 반영)**: `ESTABLISHED` 항목의 남은 timeout은 패킷이 오갈 때마다 최대값으로 다시 설정된다(실측: 20초 사이 활발한 연결은 86,396 → 86,396으로 유지, 쉬는 연결은 86,395 → 86,375로 감소). 이 클러스터의 최대값은 커널 기본값(432,000초)이 아니라 **86,400초**였다. kube-proxy가 이 sysctl을 기본 24시간으로 설정하기 때문으로 보인다([kube-proxy `--conntrack-tcp-timeout-established`](https://kubernetes.io/docs/reference/command-line-tools-reference/kube-proxy/)). 그래서 수집기는 최대값을 고정하지 않고 시작할 때 `/proc/sys/net/netfilter/nf_conntrack_tcp_timeout_established`에서 읽는다. "최대값 − 남은 timeout ≤ 60초"이면 최근 활성으로 본다. 이 값은 "그 연결에서 최근 패킷이 오갔다"는 근사치일 뿐, 성공한 앱 요청의 증거가 아니다. TCP keepalive나 HTTP/2 PING도 timeout을 갱신할 수 있다(V13). 화면에는 "최근 활동"으로 표기하고 "요청 성공"으로 쓰지 않는다.
- **동적 갱신 (L3)**: 정적 목록 없이 덤프마다 Edge를 만들고 갱신한다. 마지막 관측 후 10분이 지나면 `IDLE`, 연결 항목이 사라지면 `GONE`이다. 보존·상한은 ADR-007 K7(1차 메모리 최대 1,000개, 2차 DB 주기 저장)을 따른다. 화면의 노드(서비스)는 관측된 Edge에서 나온다. K8s 메타데이터에만 있는 서비스는 "메타데이터상 존재"로 구분해서 표시한다.

### D3. Edge 품질 (L2): 관측 신호와 능동 Probe를 구분

| 출처 | 지표 | 표기 |
|---|---|---|
| 관측 (conntrack) | 주기별 **새 연결 수**(D2 노드 안 연결 식별 기준 처음 본 항목), **현재 연결 항목 수**(게이지, 따로 표시), **응답 없는 시도 수**(아래 규칙) | **"관측"** |
| 능동 Probe | 대상 Service(ClusterIP:port)로 TCP connect RTT, Timeout(ADR-002 D1). Edge에는 호출자 노드 Agent의 값을 붙임. gRPC·업무 요청 RTT가 아니다 | **"능동 Probe"** (점선 등으로 구분) |

- **`CLOSE` 상태는 오류 지표로 쓰지 않는다(실측 반영).** 정상적인 kubelet Probe 연결도 `CLOSE`로 끝났다(`10.42.0.1 → 10.42.0.29:50051 CLOSE` 등). 연결을 RST로 닫는 정상 클라이언트와 구분할 수 없으므로 참고 지표로만 남긴다.
- **새 연결 수는 항목 수를 그대로 세지 않는다.** `TIME_WAIT` 항목은 최대 120초 동안 여러 10초 덤프에 반복해 나타난다. 같은 수집기 실행 세대에서 이전 덤프에 없던 연결 식별값(D2)만 새 연결로 센다. 수집기가 다시 시작한 뒤 첫 덤프는 기준선으로만 쓰고 새 연결로 세지 않으며, 재시작 구간을 데이터에 표시한다.
- **응답 없는 시도는 한 번 보고 실패로 세지 않는다.** 같은 conntrack ID가 연속 두 덤프(10초 이상) 동안 `SYN_SENT`·`SEEN_REPLY` 없음으로 남거나, 응답 없이 사라지면 센다. 정상 연결 수립은 밀리초 단위다.
- 능동 Probe는 ADR-002 D3대로 **모든 주 Agent가 모든 대상 Service에** 보낸다(수집기는 Probe를 하지 않는다). Edge에는 그중 **호출자 Pod가 있는 노드의 Agent 값**을 붙인다(ADR-009 D6). 출발지는 호출자 Pod의 netns가 아니라 Agent Pod의 netns다(ADR-003 D2). 그래서 호출자의 경로·NetworkPolicy와 같지 않다. E4에서 Pod 간 호출은 막혔는데 Probe는 성공할 수 있다(또는 반대). 화면·보고서에서는 "Agent 발 TCP 연결 RTT"로 한정해 표기한다(ADR-002에서 정밀화).
- Probe 대상은 Edge가 아니라 ADR-002 D2의 대상 목록(Service)이다. Edge가 늘어도 Probe 수는 늘지 않는다.
- 화면 표현(색·굵기·라벨)은 ADR-009 D6에서 정했다. 이 ADR은 데이터에 출처 필드(`observed` / `probe`)를 반드시 둔다는 것만 정한다.

### D4. Go 라이브러리

- **`github.com/ti-mo/conntrack`**: 순수 Go(cgo 없음), `Dump`·`DumpFilter`·`Listen` 지원, MIT, 최신 v0.6.0(2025-10-20 게시, [pkg.go.dev](https://pkg.go.dev/github.com/ti-mo/conntrack)). cgo가 없어 `CGO_ENABLED=0` `linux/arm64` 빌드(ADR-010)와 맞는다.
- 대안: `github.com/vishvananda/netlink`의 `ConntrackTableList`. 사용처가 매우 많지만 netlink 전반을 다루는 큰 라이브러리다.
- 필요한 필드(timeout, status `SEEN_REPLY`, TCP state)가 실제로 노출되는지는 TASK 첫 단계에서 확인한다. 안 되면 대안으로 바꾼다. 실측에서 conntrack-tools(같은 netlink 인터페이스)가 timeout·상태·`ASSURED`를 모두 돌려줬으므로 커널 쪽 정보는 있다.
- TASK 첫 단계 확인 항목(V16): 실제 커널(6.8, arm64)에서 timeout, TCP 상태, status 플래그(`SEEN_REPLY`·`SRC_NAT`·`DST_NAT`), conntrack ID가 라이브러리로 읽히는지.
- **읽기 전용 래퍼**: conntrack 접근은 내부 패키지 하나로 모으고 `Dump`·`DumpFilter`(혼합안을 택하면 `Listen`)만 노출한다. `Flush`·`Delete`·`Update`·`Create` 호출이 코드에 없음을 간단한 검사(grep 또는 테스트)로 고정한다.
- 라이브러리 선택과 래퍼는 버그로 인한 실수를 막을 뿐이다. 침해된 프로세스는 netlink를 직접 호출할 수 있으므로 `NET_ADMIN` 위험을 낮추지 않는다.

### D5. 권한 (선택지 A 기준 최소화안, 최종 결정은 ADR-008)

- **전용 conntrack 수집기 분리**: conntrack 수집만 별도 DaemonSet(전용 Namespace)으로 둔다. 주 Agent와 Hub에는 `hostNetwork`·`NET_ADMIN`을 주지 않는다. 과제 용어 Metrics Collector(Hub)와 헷갈리지 않도록 이 문서에서는 "conntrack 수집기"라고 부른다.
- `hostNetwork`는 Pod 단위 설정이라 같은 Pod의 컨테이너 분리로는 나눌 수 없다. 주 Agent는 hostPath·hostPID·hostNetwork가 필요 없다(ADR-003 D2).

| 항목 | 값 | 이유·상태 |
|---|---|---|
| Namespace | 전용(예: `observer-net`), PSA `enforce: privileged` | baseline·restricted는 hostNetwork·`NET_ADMIN`을 허용하지 않는다. 다른 Observer Namespace는 baseline 이상을 유지한다 |
| `hostNetwork` | `true` | host netns의 conntrack 테이블을 봐야 함 |
| capabilities | `drop: [ALL]`, `add: [NET_ADMIN]` | **V14 관찰(이 클러스터, `netshoot`)**: UID 0에서 이 조합으로 덤프 성공(203개 항목). 즉 UID 0 조건에서는 `NET_ADMIN` 외 Capability가 필요 없었다. `NET_RAW`는 주지 않으므로 raw socket 패킷 캡처는 막힌다 |
| `privileged` / `allowPrivilegeEscalation` | `false` / `false` | |
| 실행 UID | **미결** (잠정 후보 0) | **V14 관찰(2026-11-11, 이 클러스터·`netshoot` 이미지·containerd 2.3.4)**: 시험한 UID 65532 Pod에서 conntrack 명령이 `must be root or get CAP_NET_ADMIN`으로 실패했고, UID 0 Pod는 성공했다. `CapEff`를 기록하지 않아 `NET_ADMIN`이 실제 유효 권한으로 적용됐는지 확인되지 않았으므로, **이 결과만으로 root가 필수라고 결론 내리지 않는다**. 두 Pod는 다른 노드에서 실행됐다. 수집기 실제 이미지로 같은 노드에서 재시험(V14 재시험)한 뒤 정한다. 다른 Kubernetes·런타임 환경으로 일반화하지 않는다. 참고로 [KEP-2763](https://github.com/kubernetes/enhancements/blob/master/keps/sig-security/2763-ambient-capabilities/README.md)은 비루트 컨테이너에 추가한 Capability가 쓰이지 않는 문제를 다루는 제안 문서이고, 현재 런타임 동작의 증거는 아니다(런타임별로 다름). 파일 Capability(`setcap`) 방식은 커널 규칙상 no_new_privs가 켜지면(`allowPrivilegeEscalation: false`) 효과가 없으므로([no_new_privs](https://docs.kernel.org/userspace-api/no_new_privs.html)) `allowPrivilegeEscalation: true`가 필요하다. 재시험에서 비루트의 `CapEff`에 `NET_ADMIN`이 없고 덤프가 실패하면 UID 0 + 나머지 Capability 제거를 쓴다. 비루트에서 유효 권한이 적용되고 덤프가 되면 비루트를 쓴다 |
| `hostPID`·`hostIPC`·`hostPath` | 사용 안 함 | 대안 C·D·E를 쓰지 않음 |
| user namespace(`hostUsers: false`) | 적용 불가 | hostNetwork와 함께 쓰면 API 서버가 거부한다(알파 기능 게이트 제외). 써도 host netns에 대한 `NET_ADMIN`은 얻지 못한다 |
| `readOnlyRootFilesystem` | `true` | `/proc/sys/net/netfilter/…` 읽기 가능 여부는 가정(V14) |
| seccomp | `RuntimeDefault` | 일반 공격 면을 줄인다. netlink 메시지 내용은 구분하지 못하므로 conntrack을 읽기 전용으로 만들지는 못한다 |
| 서비스 계정 토큰 | `automountServiceAccountToken: false`, RBAC 없음 | 수집기는 K8s API를 쓰지 않는다. Hub 인증에는 Hub 전용 audience의 projected 토큰을 따로 주고(ADR-008 D4·D5), SA에는 API 권한을 주지 않는다 |
| 배포 RBAC | 전용 Namespace의 Pod·DaemonSet 생성·수정은 관리자(사람)만. AI 계정은 읽기만 | 이 Namespace에 Pod를 만들 수 있으면 노드 네트워크 권한을 얻는 것과 같다(Playbook §6) |
| Admission(Pod 명세 고정) | 선택. ValidatingAdmissionPolicy(K3s v1.36에서 사용 가능)로 이 Namespace의 허용 이미지·보안 필드를 고정 | 이 클러스터에서 Pod를 만들 수 있는 주체는 관리자뿐이라 추가 효과가 작다. 관리자 실수 방지용. ADR-008 D7에서 보류 |
| Hub로의 egress 제한 | 효과 낮음, 기본 제외 | hostNetwork Pod에는 NetworkPolicy가 적용되지 않는다. 노드 방화벽 규칙은 노드 변경(Level 4)이고, 침해된 수집기가 같은 host netns에서 `NET_ADMIN`으로 그 규칙을 지울 수 있다 |
| 운영 시간 제한 | 선택 | 개발·실험·시연 동안만 배포하면 노출 시간이 준다. 꺼진 동안 토폴로지 Edge는 `IDLE`이 된다 |
| 코드 경계 | 읽기 전용 래퍼(D4) | 실수 방지용 |

**잔여 위험 (위 통제로 제거되지 않음)**

- 위 통제는 피해 범위를 줄일 뿐이다. `NET_ADMIN`은 흐름을 읽는 권한이 아니라 **노드 네트워크 설정을 바꾸는 권한**이다. 수집기가 침해되면 host netns에서 iptables·nftables 규칙(kube-proxy Service 규칙 포함), 라우팅 표, 인터페이스 설정, conntrack 항목을 바꾸거나 지울 수 있다. 결과는 노드 전체 네트워크 장애, 트래픽 경로 변경(가로채기 경로 구성), NetworkPolicy 우회다. 읽기 전용 래퍼(D4)는 우리 코드의 실수만 막는다.
- **UID 0을 쓰게 되면** 위험이 하나 더 붙는다. 이 클러스터에는 user namespace를 쓸 수 없으므로(hostNetwork와 병용 불가), 컨테이너 안 root는 노드의 root와 같은 UID다. 컨테이너 탈출 취약점이 생기면 노드 root 권한으로 이어질 수 있고, 다른 Capability를 모두 제거해도 이 연결은 끊기지 않는다.
- `hostNetwork`라서 노드에서만 열린 포트(localhost 바인딩 서비스 등)에 접근할 수 있다.
- 침해된 수집기는 Hub에 가짜 Edge를 보낼 수 있다. Hub는 수집기 데이터를 검증할 입력으로 다룬다(ADR-001 Security, ADR-008 인증).
- 정책 준수(PSA·RBAC·Admission)는 "누가 어떤 Pod를 만들 수 있는가"를 통제할 뿐, 실행 중인 수집기의 `NET_ADMIN` 사용을 읽기로 제한하지 않는다.
- 그래서 수집기는 노드 네트워크 권한을 가진 신뢰 경계로 취급하고, 위험과 통제를 보고서에 적는다.

부수 효과(ADR-002·008에 넘김)

- 수집기는 hostNetwork라서 Hub로 보내는 출발 주소가 노드 IP가 아닐 수 있다(이 클러스터의 호스트 출발 트래픽은 `10.42.N.1`·`10.42.N.0`으로 보였다, ADR-008 DR-1·V5). hostNetwork Pod에는 NetworkPolicy가 적용되지 않는다(Playbook §8.3). Hub ingress 규칙은 V5 실측 뒤 `ipBlock`으로 넣는다(ADR-008 D6).
- DaemonSet과 Namespace가 하나씩 늘어난다. 실행 방식은 `cmd/agent`의 모드(`--mode=conntrack`)로 한다. 이미지·Dockerfile·바이너리 수(ADR-001 D2, ADR-010)는 그대로다. conntrack 코드는 `internal/conntrack` 패키지로 분리해, ADR-001이 서브커맨드 방식을 기각한 이유(코드 경계가 흐려짐)를 지킨다.

### D6. 의존성: 반복 가능한 실제 트래픽 — `curl` 스크립트 (사람 결정 2026-11-17)

Edge는 실제 호출이 있어야 생긴다. 실측 때 Mac에서 NodePort(30349)로 홈·상품 화면을 `curl`로 요청하자 frontend → currency·recommendation·productcatalog·cart·ad 5개 Edge가 보였다. 결제 흐름의 Edge(frontend → checkout, checkout → payment·shipping·email 등)는 장바구니·주문 요청이 있어야 생긴다. 아래 후보 중 사람이 `curl` 스크립트를 골랐다(2026-11-17).

| 후보 | 장점 | 단점 |
|---|---|---|
| upstream loadgenerator를 ARM64로 빌드해 배포 | upstream 시나리오 그대로, 클러스터 안에서 계속 동작 | 이미지 빌드·배포 작업. VM 자원 사용 |
| Mac에서 upstream Locust 스크립트를 NodePort(30349)로 실행 | 이미지 빌드가 없음. 장바구니·결제 흐름 포함 | Mac 상태(잠자기)에 의존. 외부→frontend 구간은 NodePort NAT를 거침 |
| **`curl` 루프 스크립트 (채택)** | 가장 단순. 실측에서 5개 Edge 생성 확인 | 홈·상품 화면만으로는 checkout·payment·shipping·email 경로가 생기지 않음. 장바구니 추가·주문 POST를 직접 만들어야 함 |

- **사람 결정(2026-11-17): `curl` 스크립트.** 둘러보기(홈·상품) + 장바구니 담기 + 주문을 낮은 빈도로 반복하는 스크립트를 사람이 실험·시연 동안 실행한다. Observer의 동작이 아니라 실험 절차다(사용자 역할 트래픽).
- 스크립트가 꺼져 있는 동안 주문 구간의 Edge는 새로 관측되지 않는다. 실험 기록에 스크립트를 켜고 끈 시각을 적는다.
- ADR-002 D1의 읽기 업무 호출(Agent의 `GET /`)도 홈 화면 구간의 연결을 만든다. 이 연결은 출발지가 Agent Pod이므로 `Agent → frontend` Edge로 보이고, frontend에서 뒤쪽 서비스로 가는 연결은 사용자 트래픽이 만든 것과 구분되지 않는다. Agent·수집기 등 Observer Pod가 출발지인 Edge는 "Observer 발"로 표기하고 서비스 토폴로지에서 분리한다(구현 Task에서 필터를 정한다).

## Consequences

- L1·L3: 덤프와 매핑만으로 Edge 그래프를 만들 수 있다. 앱 무수정 조건을 지킨다.
- 출발 노드 정책 때문에 출발 노드에 항목이 없거나 그 노드 수집기가 멈춘 연결은 누락된다(D2 남는 위험). 보고서 한계에 적는다.
- L2: RTT는 능동 Probe에서만 나온다. 관측 출처의 지표는 연결 수와 실패 시도 신호뿐이다. 보고서에 이 구분을 명시한다.
- 인프라 연결(kubelet Probe, etcd, API 서버)과 외부 진입 연결이 conntrack 항목의 대부분을 차지한다(실측: master-1 첫 20줄이 모두 인프라, master-2 첫 20줄 중 19줄이 외부 진입 `TIME_WAIT`). 필터가 틀리면 그래프가 인프라 Edge로 채워지므로 D2 분류 규칙(`.1` 게이트웨이, `.0` VXLAN, 노드 IP)을 테스트로 고정한다.
- E4(연결 차단)
  - 출발 노드의 egress에서 막히면 conntrack 항목이 확정되지 않아 테이블에 남지 않는다([Cloudflare: conntrack turns a blind eye to dropped SYNs](https://blog.cloudflare.com/conntrack-turns-a-blind-eye-to-dropped-syns/)). 실패 시도가 "관측"으로 잡히지 않는다.
  - 목적지 노드의 ingress에서 막히면, 출발 노드에는 응답 없는 `SYN_SENT` 항목이 남을 것으로 본다(**가정**). kube-router가 어느 쪽에서 막는지는 V7로 확인한다.
  - 이미 열린 장기 연결은 정책 적용 뒤에도 유지될 수 있다(Playbook §8.3).
- 전용 conntrack 수집기에 노드 네트워크 권한이 생긴다(D5 잔여 위험). 주 Agent·Hub에는 생기지 않는다. ADR-008의 전제가 된다.
- 선택지 B를 택하면 이 권한은 없어지지만, L3는 문구상 충족하지 못하고 L1·L2는 채점자 해석에 달린다(D0).
- Hub가 K8s API의 Pod·Service·Node(`spec.podCIDR`)를 읽는다(ADR-004 D3. EndpointSlice는 조회하지 않음).
- 되돌리기 비용: 중간(수집기 권한·DaemonSet·Namespace 구성 변경).

## Security & Permission Impact

- conntrack 수집기(전용 DaemonSet): `hostNetwork: true`, `NET_ADMIN`, 실행 UID는 **미결**(V14 재시험 후 결정, 잠정 후보 0). Online Boutique가 아닌 Observer에 생기는 권한이다. 노드 네트워크 설정을 바꿀 수 있는 권한이므로 D5 통제로 피해 범위를 줄이되, 제거되지 않는 위험은 D5 "잔여 위험"에 적는다.
- 주 Agent·Hub: 노드 네트워크 권한 없음.
- Hub: `pods`·`services`·`nodes`의 `list`(ADR-004 D3, `watch` 없음). 최종 RBAC는 ADR-008 D4.
- 수집기 전용 Namespace만 PSA `privileged` 레벨(사람, Level 3). 다른 Observer Namespace는 baseline 이상.
- conntrack 데이터에는 IP·포트·상태만 있고 페이로드는 없다.
- 실측에 쓴 `kubectl debug node`는 사람이 관리자 권한으로 실행했고, 세션 입력이 컨테이너 로그에 남는다. 확인이 끝나면 디버그 Pod를 지운다.

## Verification

사람이 실행하는 확인은 Level 3·4로 표시했다. 상태: ✅ 실측 확인(2026-11-10, master-1) / ⏳ 미확인.

| # | 검증 | 방법 | 통과 기준 | 상태 |
|---|---|---|---|---|
| V1 | 같은 노드 Pod 간 트래픽이 host conntrack에 보임 | `sysctl net.bridge.bridge-nf-call-iptables`, 같은 노드 Pod 간 항목 조회 | `1`, 같은 노드 연결 항목이 보임 | ⏳ **미확인**. 전제만 확인: `1` (master-1). 2026-11-11 master-3 조회에서도 checkoutservice의 같은 노드 호출 흐름은 보이지 않음(주문 트래픽 없이 조회). 이전 전 배치에서는 같은 노드 호출이 checkout(master-3) → productcatalog·shipping·email뿐이었다. 2026-11-17 이전 뒤 배치(cluster-baseline §2.1 갱신)에서는 master-1의 frontend → recommendation(상품 화면), checkout → email(주문)로 확인할 수 있다. 재조회: 주문 요청 중 checkout Pod IP를 출발지로 필터링 |
| V2 | 앱 Pod 간 Edge가 보임 | 트래픽 발생(D6) 중 Pod 출발 항목 조회(인프라 출발지 제외). upstream 아키텍처([microservices-demo](https://github.com/GoogleCloudPlatform/microservices-demo))와 비교 | frontend → 백엔드 등 예상 Edge가 방향대로 보임. 재현율·정밀도 표 기록 | ✅ (부분) master-2에서 frontend(`10.42.1.26`) → currency·recommendation·productcatalog·cart·ad 5개, 방향 맞음. 결제 흐름 Edge는 트래픽이 없어 미확인. 재현율 표는 D6 트래픽 결정 후 |
| V2b | 받는 쪽 노드의 표시 | 다른 노드 Pod를 부르는 연결을 양쪽 노드에서 조회 | 받는 쪽 orig dst가 Pod IP로 보임. D2 출발 노드 규칙으로 한 항목만 남음. 후보 키(reply tuple)로도 같은 연결로 판정됨(V12 기준) | ✅ (부분) master-1에서 같은 연결(sport 55644·49936·45870)이 orig dst = Pod IP로 보임. 출발 노드 규칙(orig 출발지 `10.42.1.26`은 master-2 대역)으로 master-1 항목은 제외됨. reply 출발지는 양쪽이 같았고, 호출 쪽 reply 목적지는 발췌에서 생략돼 후보 키 확인은 V12로 |
| V3 | DNAT 전후 주소 | 호출 노드에서 `-d 10.43.0.0/16` 조회 | orig dst = ClusterIP, reply src = 실제 백엔드 | ✅ `10.42.0.27→10.43.0.1:443`, reply `192.168.64.11:6443` |
| V4 | 짧은 연결 | 1초짜리 연결을 반복 | 10초 덤프에서 빠짐없이 잡힘 | ✅ (부분) 1초 간격 `curl` 연결이 `TIME_WAIT`(남은 시간 19\~114초)로 다수 보임. "빠짐없이"는 요청 수와 항목 수를 맞춰 보는 TASK 테스트에서 확인 |
| V5 | 활성 판정 | 20초 간격 두 번 조회 | 활발한 연결은 최대값 근처 유지, 쉬는 연결은 감소 | ✅ 최대값 86,400, 활발 86,396→86,396 / 쉼 86,395→86,375 |
| V6 | L3 동적 갱신 | 트래픽 경로를 새로 만들거나 deployment 축소 | 새 Edge가 2회 덤프(20초) 안에 생김. 10분 뒤 `IDLE` | ⏳ |
| V7 | L2·E3·E4 | E3 netem 지연 → 해당 Edge Probe RTT 증가. E4 NetworkPolicy 차단(Level 3) → 관측 신호 변화 기록 | RTT 변화가 "능동 Probe"로 표시. 차단 시 결과를 가정과 비교해 기록 | ⏳ |
| V8 | 권한 필요성 | `NET_ADMIN` 없이 덤프 시도 | 권한 오류 | ✅ `general` 프로필(`NET_ADMIN` 없음) 실패(`must be root or get CAP_NET_ADMIN`), `netadmin` 프로필 조합(`NET_ADMIN`·`NET_RAW` + 런타임 기본 Capability, UID 0) 성공. `NET_ADMIN` 단독 충분성은 V14에서 확인(UID 0 조건) |
| V9 | 부하 | 10초 덤프 중 수집기 `kubectl top pod` 1시간 | 메모리·CPU 기록. 예산은 ADR-001의 Agent 64Mi 제안을 기준으로 ADR-008에서 정함 | ⏳ |
| V10 | 인프라·진입 분류 | 노드 IP·`10.42.N.1`·`10.42.N.0`·주 Agent Probe 출발 항목을 넣은 단위 테스트 + 실데이터. 예외 사례: 노드와 같은 서브넷의 외부 클라이언트(`192.168.64.1`), hostNetwork Pod 출발, Pod IP 재사용(삭제된 Pod의 IP가 다른 Pod에 배정), 노드 주소 변경, Pod의 NodePort 호출 | 기본 화면에 인프라 Edge 0개, 외부 진입은 진입 Edge로 표시. 예외 사례마다 기대 분류와 일치. Pod·Node 캐시가 바뀐 뒤의 항목은 바뀐 캐시로 분류 | ⏳ |
| V11 | `10.42.N.0` 해석 | 노드에서 `ip -4 addr show flannel.1` (Level 4) | 주소가 `10.42.N.0`이면 VXLAN 주소로 확정 | ⏳ |
| V12 | 외부 진입·NodePort·후보 키 | (a) `kubectl get svc frontend-external -o jsonpath='{.spec.type} {.spec.externalTrafficPolicy} {.spec.ports[*].nodePort}'` (b) Mac에서 NodePort 요청 중, 받은 노드에서 `conntrack -L -p tcp --dport 30349`, 백엔드 노드에서 같은 연결 조회(전체 tuple) (c) 테스트 Pod에서 자기 노드 IP:30349와 다른 노드 IP:30349로 요청하고 출발 노드·DNAT 노드 항목 조회 | (a) 정책 값 기록 (b) 받은 노드에 orig 출발지 = 외부 주소, 목적지 = 노드 IP:30349인 항목이 있음. 양쪽 전체 tuple을 나란히 기록하고 reply tuple이 같으면 후보 키 확정 (c) 출발 노드 항목의 orig 출발지가 Pod IP라 1번 규칙으로 분류되고, 외부 진입으로 이중 집계되지 않음. 다른 노드 NodePort일 때 reply 출발지 값 기록 | ✅ (부분) **(b)만 시험한 NodePort 사례에서 확인**(2026-11-11): Mac → master-1:30349 HTTP 200. master-1 orig `192.168.64.1:49001 → 192.168.64.11:30349`, reply `10.42.1.26:8080 → 10.42.0.0:49272`. master-2 orig `10.42.0.0:49272 → 10.42.1.26:8080`, reply 같음. 받은 노드 orig에 외부 클라이언트 주소가 남고, 두 노드 reply tuple이 같음(이 1건). (a) 정책 값, (c) Pod의 NodePort 호출은 미시험 |
| V13 | 활성 판정 과대 | 트래픽을 멈추고 5분 동안 30초 간격으로 frontend 연결의 남은 timeout 조회 | 줄어들면 keepalive 영향 없음. 최대값으로 유지되면 "최근 활동"이 keepalive로 갱신됨 → 새 연결 수 등으로 기준 보완 | ⏳ |
| V14 | 수집기 권한 | 테스트 Pod(사람, Level 3, `netshoot` 이미지)에 D5와 같은 보안 설정: (a) UID 0, `drop: [ALL]` + `NET_ADMIN`, `allowPrivilegeEscalation: false`, RO rootfs, seccomp `RuntimeDefault`, 토큰 미마운트 (b) (a)와 같되 UID 65532 | (a) 덤프·sysctl 읽기 성공 (b) 권한 오류(예상). `/proc/self/status`의 `CapEff` 기록. (b)가 성공하면 nonroot로 바꿈 | ⏳ **관찰만, root 필수 여부 미결**(2026-11-11, `netshoot`): (a) UID 0 덤프 성공(`203 flow entries`, Completed) (b) UID 65532 명령 실패(`must be root or get CAP_NET_ADMIN`, Error). `CapEff` 미기록이라 (b)에서 `NET_ADMIN`이 실제로 적용됐는지 모름. (a)는 master-3, (b)는 master-2에서 실행(노드 커널 패치 버전이 다름). **재시험(사람 실행)**: 수집기 실제 이미지, 같은 노드(`nodeName` 고정), UID 0과 비루트 각각에서 `id`, `/proc/self/status`의 `CapEff`·`CapPrm`·`CapBnd`, conntrack 덤프, RO rootfs에서 `/proc/sys/net/netfilter/nf_conntrack_tcp_timeout_established` 읽기 기록 |
| V15 | 짧은 연결 누락·중복 세기 | 정상 종료와 RST 종료를 섞어 N회 요청, conntrack ID 기준 새 연결 수와 비교(V4 확장) | 정상 종료는 N과 일치. RST 종료 누락률 기록. 같은 `TIME_WAIT` 항목이 여러 덤프에 보여도 1로 셈 | ⏳ |
| V16 | 라이브러리 필드·읽기 전용 | TASK 첫 단계 | timeout·TCP 상태·status 플래그·ID가 읽힘. 변경 API 호출 없음 검사 통과 | ⏳ |

## 승인할 항목

0. D0: 선택지 A(실제 통신 관측 유지) — **사람 결정 2026-11-17**
1. D1: conntrack netlink 10초 주기 덤프를 L1·L3 원천으로 사용. 이벤트 구독은 조건부 보완(주기 단축 → 혼합안)
2. D2: Edge 방향, Hub 매핑, 기본 중복 제거 정책 = 출발 노드 항목만 인정(Pod 출발 우선 → 외부 진입은 실제 NodePort·외부 출발지만, 채택 권고·V1·V12 전제 검증 대기), 누락 위험과 "수집 중단" 구분, 후보 키 `(프로토콜, reply tuple)`(V12 전 미확정), 노드 안 연결 식별 `(노드, 실행 세대, ID, tuple)`, Service는 `via_service` 속성(파생 표시), 인프라 분리(노드 IP·`10.42.N.1`), 외부 진입 분류(`10.42.N.0`, V11 전까지 가설), 활성 판정은 "최근 활동" 근사. 조건부 승인 시 D2 개정 조건 적용
3. D3: L2는 "관측"과 "능동 Probe"를 출처 필드로 구분. `CLOSE`는 오류 지표로 쓰지 않음. 새 연결 수는 conntrack ID 기준, 응답 없는 시도는 연속 두 덤프 기준, Probe RTT는 "Agent 발 TCP 연결 RTT"로 한정, Edge에는 호출자 노드 Agent 값
4. D4: `ti-mo/conntrack` 사용(대안 `vishvananda/netlink`) + 읽기 전용 래퍼
5. D5: 전용 conntrack 수집기 분리, 최소화안과 잔여 위험을 ADR-008의 전제로 넘김. 송신 경로·상태 분리, 실행은 `cmd/agent --mode=conntrack`, Hub 주소 `clusterIP` (트래픽 수단 D6은 `curl` 스크립트 — **사람 결정 2026-11-17**)

## 교차 검증 질문

1. 과제 요구사항이나 E1\~E5 중 이 결정이 만족시키지 못하는 것은? (예: L2의 "Edge별 RTT"를 능동 Probe만으로 인정받을 수 있는가? E4에서 차단 Edge를 빨간 점선으로 보여 줄 근거 데이터가 실제로 생기는가?)
2. 3GB VM 3대·ARM64 환경에서 실제로 실패할 지점은? (예: kubelet Probe 연결이 테이블 대부분을 차지해 덤프 비용이 커지는 경우, 받는 쪽 노드 항목이 합쳐지지 않아 Edge가 두 개로 보이는 경우)
3. 권장안보다 더 단순한 대안은? (예: K8s 메타데이터 + 능동 Probe만으로 L1·L2를 만들고 L3만 conntrack으로 하는 안)
4. 확인되지 않았는데 사실처럼 쓴 주장은? (예: `10.42.N.0`이 flannel VXLAN 주소라는 해석, reply tuple이 노드 사이에서 같다는 추론, `NET_ADMIN` 하나로 덤프된다는 것, E4 ingress 차단 시 `SYN_SENT` 잔존, keepalive가 timeout을 갱신하지 않는다는 것, 86,400초가 kube-proxy 설정에서 왔다는 해석)

## References

- ti-mo/conntrack: https://pkg.go.dev/github.com/ti-mo/conntrack
- vishvananda/netlink: https://pkg.go.dev/github.com/vishvananda/netlink
- Netfilter conntrack sysctl (timeout, acct 기본값): https://www.kernel.org/doc/Documentation/networking/nf_conntrack-sysctl.txt
- kube-proxy (`--conntrack-tcp-timeout-established` 기본 24h): https://kubernetes.io/docs/reference/command-line-tools-reference/kube-proxy/
- Cloudflare, Conntrack turns a blind eye to dropped SYNs: https://blog.cloudflare.com/conntrack-turns-a-blind-eye-to-dropped-syns/
- K3s server 옵션 (cluster-cidr, service-cidr 기본값): https://docs.k3s.io/cli/server
- KEP-2763 Ambient Capabilities (제안 문서. 런타임 동작의 증거 아님): https://github.com/kubernetes/enhancements/blob/master/keps/sig-security/2763-ambient-capabilities/README.md
- Linux no_new_privs: https://docs.kernel.org/userspace-api/no_new_privs.html
- Kubernetes User Namespaces (hostNetwork와 함께 쓸 수 없음): https://kubernetes.io/docs/concepts/workloads/pods/user-namespaces/
- Pod Security Standards: https://kubernetes.io/docs/concepts/security/pod-security-standards/
- kubectl debug (node, profile): https://kubernetes.io/docs/reference/kubectl/generated/kubectl_debug/
- Online Boutique: https://github.com/GoogleCloudPlatform/microservices-demo

## 변경 이력

| 날짜 | 변경 | 근거 |
|---|---|---|
| 2026-11-20 | D1: 수집기 송신 경로·상태를 주 Agent와 분리, Hub 주소 `clusterIP` | 같은 `agent_id`로 섞이면 Heartbeat와 boot 교체가 꼬임(검토 [1]·[9]) |
| 2026-11-20 | D2: V1·V12 실패 시 개정 조건 | 조건부 승인 방식(검토 [22]) |
| 2026-11-20 | D3: Probe 출발지·대상을 ADR-002 D3에 맞춤(상위 50개 규칙 삭제), Edge에는 호출자 노드 Agent 값 | ADR-002 D3(모든 Agent → 모든 대상)와 불일치(검토 [10]·[15]) |
| 2026-11-20 | D5: 실행 방식 `cmd/agent --mode=conntrack`, 수집기 출발 주소 표기 정정 | "ADR-010 범위에서 검토"의 결론이 없었음(검토 [25]). ADR-008 DR-1과 불일치(검토 [15]) |
| 2026-11-20 | Related·D2·D6·Consequences·Security·V1: ADR-004(EndpointSlice 미조회, `list`만)·ADR-003·ADR-007 상태와 사람 결정(D6)에 맞춰 표기 정리 | 검토 [15] |

- 위 변경은 승인 전(`Proposed`)에 한 것이다. 2026-11-20 사람이 `Accepted`로 승인했다(조건부). 검토 기록: [adr-review-2026-11-20.md](../architecture/adr-review-2026-11-20.md). 사람이 권고를 일괄 채택했다(2026-11-20).
