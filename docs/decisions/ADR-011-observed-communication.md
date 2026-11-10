# ADR-011: 실제 통신 관측 — 토폴로지 Edge 발견과 Edge 품질 (보너스 L1~L3)

- Status: Proposed
- Date: 2026-11-10
- Deciders: Human (최종), AI (초안)
- Related: [ADR-001](ADR-001-observer-architecture.md) D3 (Accepted), [ADR-007](ADR-007-storage-durability.md) K7·D3 (Proposed), [ADR-010](ADR-010-go-build-image.md), [cluster-baseline.md](../baseline/cluster-baseline.md) §1, [adr-011-review-log.md](../architecture/adr-011-review-log.md), 후속 ADR-002(Probe)·ADR-004(K8s API)·ADR-008(Agent 권한)·ADR-009(Dashboard)

## Context

보너스 L1~L3(+75)은 필수 목표다. L1은 관찰된 호출 관계를 방향이 있는 Edge로, L2는 Edge별 RTT·Timeout·오류를, L3는 정적 목록 없이 실제 트래픽에서 발견하고 동적으로 갱신하는 것이다. 과제는 메타데이터상의 존재 관계와, 실제 연결 관측이나 능동 Probe 결과를 구분하라고 요구한다.
대상 앱은 수정할 수 없고 사이드카 주입은 §2 경계 문제다(Playbook §2). Online Boutique는 서비스 간 gRPC를 쓰며, 오래 유지되는 연결이 많다(Playbook §8.3).
기준선(2026-11-09): 3노드 모두 `nf_conntrack`·`nf_conntrack_netlink`이 로드돼 있고 `/proc/net/nf_conntrack`는 없다. CNI는 K3s 기본(flannel)이고 NetworkPolicy는 내장 컨트롤러로 **추정**한다. Pod·Service CIDR은 K3s 기본값(`10.42.0.0/16`, `10.43.0.0/16`, [k3s server](https://docs.k3s.io/cli/server))으로 추정했고, 아래 실측에서 두 대역 모두 실제로 쓰이는 것을 확인했다.
**실측(2026-11-10, master-1·master-2, 사람 실행)**: `kubectl debug node/<node> --profile=netadmin --image=nicolaka/netshoot`로 호스트 네트워크에서 conntrack을 조회했다. Mac에서 NodePort로 홈·상품 화면 요청을 보내는 동안, frontend가 연 장기 gRPC 연결 5개(currency, recommendation, productcatalog, cart, ad)를 호출 쪽·받는 쪽 노드 양쪽에서 확인했다. 결과와 해석은 [adr-011-review-log.md](../architecture/adr-011-review-log.md) §3·§3.1에 있다.

## Options

| | 대안 | 장점 | 단점·위험 |
|---|---|---|---|
| **A** | **conntrack netlink 주기 덤프 (노드 host netns)** | 대상 무수정. 이미 열려 있던 장기 gRPC 연결도 첫 덤프에서 보임. 종료된 TCP도 `TIME_WAIT` 동안 남음(실측: 최대 약 120초, [nf_conntrack sysctl](https://www.kernel.org/doc/Documentation/networking/nf_conntrack-sysctl.txt)). 순수 Go 라이브러리 있음 | RTT 없음. 바이트 카운터는 `nf_conntrack_acct`(기본 0)를 켜야 함(노드 sysctl, Level 4). `hostNetwork`와 `NET_ADMIN`이 필요(실측 확인) |
| B | conntrack 이벤트 구독 (NEW/DESTROY) | 짧은 연결을 놓치지 않음 | 구독 전에 열린 연결은 안 보임(장기 gRPC). 부하 시 이벤트 유실(버퍼 넘침) 처리가 필요 |
| C | `sock_diag`(inet_diag) + `tcp_info` RTT | 실제 연결의 커널 RTT를 얻음 | 소켓이 Pod netns마다 있어 각 netns에 들어가야 함 → `hostPID` + `CAP_SYS_ADMIN`(setns). 구현량 큼 |
| D | eBPF (kprobe·sockops) | 호출 단위 지연까지 가능 | BTF·`CAP_BPF`/`CAP_PERFMON`/`CAP_SYS_ADMIN`, 커널별 검증. 2주 일정에 위험 |
| E | `/proc/<pid>/net/tcp` 파싱 | 라이브러리 없음 | `hostPID` 필요, netns별 순회, RTT 없음. 주소→Pod 매핑을 따로 해야 함 |
| F | 사이드카·서비스 메시 | L7 단위 정밀 관측 | 대상 Manifest 변경 = §2 경계 문제. 제외 |

## Decision

권장안 (Proposed — 사람이 `Accepted`로 바꾸기 전에는 구현 근거로 쓰지 않는다)

### D1. 관측 원천: conntrack 주기 덤프 (대안 A)

- 각 노드의 Agent가 host netns의 conntrack 테이블을 **10초마다(설정값)** 덤프한다. 대상은 TCP뿐이고, 출발지나 목적지가 Pod CIDR·Service CIDR·노드 IP인 항목만 남긴다.
- 이벤트 구독(B)은 쓰지 않는다. 실측에서 1초 간격 `curl` 요청의 짧은 HTTP 연결과 kubelet Probe 연결이 `TIME_WAIT`·`CLOSE` 상태로 남아 덤프에 잡혔다(V4). 이미 열려 있던 장기 gRPC 연결도 첫 조회에서 보였다(V2).
- Agent는 원시 항목을 Hub로 보내지 않는다. 덤프 주기마다 `(orig src IP, orig dst IP:port, reply src IP:port)` 단위로 묶어 상태별 개수와 남은 timeout을 보낸다. ADR-001 D3 배치에 필드를 추가하는 방식이다(같은 스키마 버전 안에서 추가만 허용). Hub의 접수·저장 의미는 ADR-007 D3를 따른다(메모리 접수 `AcceptedVolatile`, DB는 비동기 저장).

### D2. Edge 생성 규칙 (L1·L3)

- **방향**: conntrack orig tuple의 출발지(연결을 연 쪽) → 목적지. 이것이 호출 방향이다.
- **매핑은 Hub가 한다**: Hub가 K8s API의 Pod·Service·EndpointSlice 캐시로 IP를 workload(Deployment)·Service로 바꾼다(조회 방식은 ADR-004). Agent에는 K8s API 권한을 주지 않는다.
- **Service 경유 (실측 확인)**: 호출한 Pod가 있는 노드에서는 orig 목적지가 Service ClusterIP(10.43.x)로, reply 출발지가 DNAT 뒤 실제 백엔드로 보인다(실측: `10.42.0.27 → 10.43.0.1:443`, reply `192.168.64.11:6443`). 그래서 `client → Service`와 `Service → 백엔드 Pod` 해석을 한 항목에서 함께 얻는다.
- **노드 사이 중복 (실측 확인)**: 다른 노드의 Pod를 호출하면 받는 쪽 노드에도 항목이 생기고, 거기서는 orig 목적지가 이미 DNAT된 Pod IP로 보인다(실측: 호출 쪽 master-2 `10.42.1.26:55644 → 10.43.74.79:7000`, 받는 쪽 master-1 `10.42.1.26:55644 → 10.42.0.26:7000`, 둘 다 reply 출발지 `10.42.0.26:7000`). 두 항목의 orig tuple이 다르므로, Hub는 **(orig 출발지 IP:port, reply 출발지 IP:port)**, 즉 "연결을 연 쪽 → 실제로 응답한 쪽"을 키로 써서 하나로 합친다. 실측의 두 항목은 이 키가 같았다. Service 정보는 호출 쪽 노드 항목에만 있으므로, 합칠 때 호출 쪽 항목의 ClusterIP를 남긴다.
- **인프라 분리 (실측 반영)**: 다음 출발지는 "인프라"로 분리하고 기본 화면에서 숨긴다.
  - 노드 IP(예: `192.168.64.11`): API 서버, etcd 피어(2379·2380), kubelet(10250), hostNetwork Pod.
  - **각 노드 Pod 대역의 게이트웨이 주소(`10.42.N.1`, 노드 `cni0` 주소)**: 실측에서 kubelet Readiness Probe가 노드 IP가 아니라 이 주소로 나타났다(`10.42.0.1 → 10.42.0.25:8080` 등). 노드별 Pod CIDR은 Node 객체의 `spec.podCIDR`에서 얻는다.
  - Agent 자신의 Probe: Agent가 연 로컬 포트 목록으로 걸러낸다. Agent가 같은 노드의 Pod를 Probe하면 출발지가 `10.42.N.1`로 보일 수 있으므로 이 규칙과 함께 쓴다.
- **외부 진입 표시 (실측 발견)**: Mac에서 master-1 NodePort로 보낸 요청이 master-2의 frontend에 출발지 `10.42.0.0`으로 나타났다. NodePort 트래픽을 받은 노드가 출발지를 자기 flannel VXLAN 주소(Pod 대역의 `.0`)로 바꿔 보낸 것으로 본다(**해석, 미확인**: `ip -4 addr show flannel.1`로 확인). 그래서 출발지 `10.42.N.0`은 앱 Pod가 아니라 "외부 → (노드 N 경유) → 대상" 진입 Edge로 분류한다. 숨기지 않고 토폴로지의 진입점으로 보여 주는 것을 제안한다(AI 제안, 사람 미확정).
- **활성 판정 (실측 반영)**: `ESTABLISHED` 항목의 남은 timeout은 패킷이 오갈 때마다 최대값으로 다시 설정된다(실측: 20초 사이 활발한 연결은 86,396 → 86,396으로 유지, 쉬는 연결은 86,395 → 86,375로 감소). 이 클러스터의 최대값은 커널 기본값(432,000초)이 아니라 **86,400초**였다. kube-proxy가 이 sysctl을 기본 24시간으로 설정하기 때문으로 보인다([kube-proxy `--conntrack-tcp-timeout-established`](https://kubernetes.io/docs/reference/command-line-tools-reference/kube-proxy/)). 그래서 Agent는 최대값을 고정하지 않고 시작할 때 `/proc/sys/net/netfilter/nf_conntrack_tcp_timeout_established`에서 읽는다. "최대값 − 남은 timeout ≤ 60초"이면 최근 활성으로 본다.
- **동적 갱신 (L3)**: 정적 목록 없이 덤프마다 Edge를 만들고 갱신한다. 마지막 관측 후 10분이 지나면 `IDLE`, 연결 항목이 사라지면 `GONE`이다. 보존·상한은 ADR-007 K7(1차 메모리 최대 1,000개, 2차 DB 주기 저장)을 따른다. 화면의 노드(서비스)는 관측된 Edge에서 나온다. K8s 메타데이터에만 있는 서비스는 "메타데이터상 존재"로 구분해서 표시한다.

### D3. Edge 품질 (L2): 관측 신호와 능동 Probe를 구분

| 출처 | 지표 | 표기 |
|---|---|---|
| 관측 (conntrack) | 주기별 새 연결 수(짧은 연결은 `TIME_WAIT` 항목 수로 셈), 응답 없는 연결 시도 수(`SEEN_REPLY` 없음, `SYN_SENT`) | **"관측"** |
| 능동 Probe | Edge 목적지(Service ClusterIP:port)로 TCP connect RTT, Timeout. gRPC Health·업무 호출은 ADR-002에서 정함 | **"능동 Probe"** (점선 등으로 구분) |

- **`CLOSE` 상태는 오류 지표로 쓰지 않는다(실측 반영).** 정상적인 kubelet Probe 연결도 `CLOSE`로 끝났다(`10.42.0.1 → 10.42.0.29:50051 CLOSE` 등). 연결을 RST로 닫는 정상 클라이언트와 구분할 수 없으므로 참고 지표로만 남긴다.
- 능동 Probe는 **출발 Pod가 있는 노드의 Agent**가 보낸다. 출발 Pod의 netns가 아니라 노드 netns에서 나가므로 호출자 관점과 같지 않다(ADR-002에서 정밀화).
- Probe 대상은 발견된 Edge의 목적지 중 상위 50개(설정값)로 제한한다.
- 화면 표현(색·굵기·라벨)은 ADR-009에서 정한다. 이 ADR은 데이터에 출처 필드(`observed` / `probe`)를 반드시 둔다는 것만 정한다.

### D4. Go 라이브러리

- **`github.com/ti-mo/conntrack`**: 순수 Go(cgo 없음), `Dump`·`DumpFilter`·`Listen` 지원, MIT, 최신 v0.6.0(2025-10-20 게시, [pkg.go.dev](https://pkg.go.dev/github.com/ti-mo/conntrack)). cgo가 없어 `CGO_ENABLED=0` `linux/arm64` 빌드(ADR-010)와 맞는다.
- 대안: `github.com/vishvananda/netlink`의 `ConntrackTableList`. 사용처가 매우 많지만 netlink 전반을 다루는 큰 라이브러리다.
- 필요한 필드(timeout, status `SEEN_REPLY`, TCP state)가 실제로 노출되는지는 TASK 첫 단계에서 확인한다. 안 되면 대안으로 바꾼다. 실측에서 conntrack-tools(같은 netlink 인터페이스)가 timeout·상태·`ASSURED`를 모두 돌려줬으므로 커널 쪽 정보는 있다.

### D5. 권한 (최소화안, 최종 결정은 ADR-008)

| 항목 | 값 | 이유 |
|---|---|---|
| `hostNetwork` | `true` | host netns의 conntrack 테이블을 봐야 함 |
| capabilities | `drop: [ALL]`, `add: [NET_ADMIN]` | **실측 확인**: `NET_ADMIN`이 없는 debug 프로필(`general`)에서는 `must be root or get CAP_NET_ADMIN capability`로 실패했고, `netadmin` 프로필에서는 성공했다 |
| 실행 UID | 0 (권한 상승 없음, `privileged: false`) | Kubernetes는 nonroot 프로세스에 추가 capability를 ambient로 주지 않음(**가정**). 대안: 빌드 단계에서 바이너리에 file capability 부여 |
| `hostPID`·`hostPath`·`privileged` | 사용 안 함 | 대안 C·D·E를 쓰지 않으므로 필요 없음 |
| 파일시스템 | `readOnlyRootFilesystem: true` | 쓰기 불필요. `/proc/sys/net/netfilter/…` 읽기는 hostNetwork에서 가능할 것으로 봄(**가정**, TASK에서 확인) |
| 코드 경계 | 덤프(읽기)만 호출. Flush·Delete·Update API는 쓰지 않음 | `NET_ADMIN`은 iptables·라우팅도 바꿀 수 있는 권한이므로 코드 리뷰 체크 항목으로 둠 |

부수 효과(ADR-002·008에 넘김)

- Agent가 hostNetwork이면 Probe와 Hub 전송의 출발지가 노드 IP다. hostNetwork Pod에는 NetworkPolicy가 적용되지 않는다(Playbook §8.3).
- `observer-system`은 PSA `baseline`·`restricted`를 만족하지 못한다(hostNetwork, NET_ADMIN). `privileged` 레벨이 필요하다(사람, Level 3).
- 대안: Edge 수집만 별도 DaemonSet으로 분리하고, 주 Agent는 권한을 낮게 둔다. 권한 분리는 깔끔하지만 DaemonSet과 이미지 command가 하나씩 늘어난다. ADR-008에서 정한다.

### D6. 의존성: 반복 가능한 실제 트래픽 (사람 결정)

Edge는 실제 호출이 있어야 생긴다. 실측 때 Mac에서 NodePort(30349)로 홈·상품 화면을 `curl`로 요청하자 frontend → currency·recommendation·productcatalog·cart·ad 5개 Edge가 보였다. 결제 흐름의 Edge(frontend → checkout, checkout → payment·shipping·email 등)는 장바구니·주문 요청이 있어야 생긴다. 다음 중 하나를 사람이 정한다(이 ADR은 결정하지 않음).

| 후보 | 장점 | 단점 |
|---|---|---|
| upstream loadgenerator를 ARM64로 빌드해 배포 | upstream 시나리오 그대로, 클러스터 안에서 계속 동작 | 이미지 빌드·배포 작업. VM 자원 사용 |
| Mac에서 upstream Locust 스크립트를 NodePort(30349)로 실행 | 이미지 빌드가 없음. 장바구니·결제 흐름 포함 | Mac 상태(잠자기)에 의존. 외부→frontend 구간은 NodePort NAT를 거침 |
| `curl` 루프 스크립트 | 가장 단순. 실측에서 5개 Edge 생성 확인 | 홈·상품 화면만으로는 checkout·payment·shipping·email 경로가 생기지 않음. 장바구니 추가·주문 POST를 직접 만들어야 함 |

## Consequences

- L1·L3: 덤프와 매핑만으로 Edge 그래프를 만들 수 있다. 앱 무수정 조건을 지킨다.
- L2: RTT는 능동 Probe에서만 나온다. 관측 출처의 지표는 연결 수와 실패 시도 신호뿐이다. 보고서에 이 구분을 명시한다.
- 인프라 연결(kubelet Probe, etcd, API 서버)과 외부 진입 연결이 conntrack 항목의 대부분을 차지한다(실측: master-1 첫 20줄이 모두 인프라, master-2 첫 20줄 중 19줄이 외부 진입 `TIME_WAIT`). 필터가 틀리면 그래프가 인프라 Edge로 채워지므로 D2 분류 규칙(`.1` 게이트웨이, `.0` VXLAN, 노드 IP)을 테스트로 고정한다.
- E4(연결 차단)
  - 출발 노드의 egress에서 막히면 conntrack 항목이 확정되지 않아 테이블에 남지 않는다([Cloudflare: conntrack turns a blind eye to dropped SYNs](https://blog.cloudflare.com/conntrack-turns-a-blind-eye-to-dropped-syns/)). 실패 시도가 "관측"으로 잡히지 않는다.
  - 목적지 노드의 ingress에서 막히면, 출발 노드에는 응답 없는 `SYN_SENT` 항목이 남을 것으로 본다(**가정**). kube-router가 어느 쪽에서 막는지는 V7로 확인한다.
  - 이미 열린 장기 연결은 정책 적용 뒤에도 유지될 수 있다(Playbook §8.3).
- Agent 권한이 올라간다(D5). ADR-008의 전제가 된다.
- Hub가 K8s API의 Pod·Service·EndpointSlice·Node(`spec.podCIDR`)를 읽어야 한다. ADR-004의 전제가 된다.
- 되돌리기 비용: 중간(Agent 권한·DaemonSet 구성 변경).

## Security & Permission Impact

- Agent: `hostNetwork: true`, `NET_ADMIN`, UID 0. Online Boutique가 아닌 Observer에 생기는 권한이다. 노드 네트워크 설정을 바꿀 수 있는 권한이므로 코드 경계(D5)와 리뷰로 통제한다.
- Hub: Pod·Service·EndpointSlice·Node `list`·`watch`. 최종 범위는 ADR-004·008에서 정한다.
- `observer-system` PSA `privileged` 레벨 설정(사람, Level 3).
- conntrack 데이터에는 IP·포트·상태만 있고 페이로드는 없다.
- 실측에 쓴 `kubectl debug node`는 사람이 관리자 권한으로 실행했고, 세션 입력이 컨테이너 로그에 남는다. 확인이 끝나면 디버그 Pod를 지운다.

## Verification

사람이 실행하는 확인은 Level 3·4로 표시했다. 상태: ✅ 실측 확인(2026-11-10, master-1) / ⏳ 미확인.

| # | 검증 | 방법 | 통과 기준 | 상태 |
|---|---|---|---|---|
| V1 | 같은 노드 Pod 간 트래픽이 host conntrack에 보임 | `sysctl net.bridge.bridge-nf-call-iptables` | `1` | ✅ `1` (master-1) |
| V2 | 앱 Pod 간 Edge가 보임 | 트래픽 발생(D6) 중 Pod 출발 항목 조회(인프라 출발지 제외). upstream 아키텍처([microservices-demo](https://github.com/GoogleCloudPlatform/microservices-demo))와 비교 | frontend → 백엔드 등 예상 Edge가 방향대로 보임. 재현율·정밀도 표 기록 | ✅ (부분) master-2에서 frontend(`10.42.1.26`) → currency·recommendation·productcatalog·cart·ad 5개, 방향 맞음. 결제 흐름 Edge는 트래픽이 없어 미확인. 재현율 표는 D6 트래픽 결정 후 |
| V2b | 받는 쪽 노드의 표시 | 다른 노드 Pod를 부르는 연결을 양쪽 노드에서 조회 | 받는 쪽 orig dst가 Pod IP로 보이고, D2 키로 하나로 합쳐짐 | ✅ master-1에서 같은 연결(sport 55644·49936·45870)이 orig dst = Pod IP로 보이고, (orig src, reply src) 키가 호출 쪽 항목과 같음 |
| V3 | DNAT 전후 주소 | 호출 노드에서 `-d 10.43.0.0/16` 조회 | orig dst = ClusterIP, reply src = 실제 백엔드 | ✅ `10.42.0.27→10.43.0.1:443`, reply `192.168.64.11:6443` |
| V4 | 짧은 연결 | 1초짜리 연결을 반복 | 10초 덤프에서 빠짐없이 잡힘 | ✅ (부분) 1초 간격 `curl` 연결이 `TIME_WAIT`(남은 시간 19~114초)로 다수 보임. "빠짐없이"는 요청 수와 항목 수를 맞춰 보는 TASK 테스트에서 확인 |
| V5 | 활성 판정 | 20초 간격 두 번 조회 | 활발한 연결은 최대값 근처 유지, 쉬는 연결은 감소 | ✅ 최대값 86,400, 활발 86,396→86,396 / 쉼 86,395→86,375 |
| V6 | L3 동적 갱신 | 트래픽 경로를 새로 만들거나 deployment 축소 | 새 Edge가 2회 덤프(20초) 안에 생김. 10분 뒤 `IDLE` | ⏳ |
| V7 | L2·E3·E4 | E3 netem 지연 → 해당 Edge Probe RTT 증가. E4 NetworkPolicy 차단(Level 3) → 관측 신호 변화 기록 | RTT 변화가 "능동 Probe"로 표시. 차단 시 결과를 가정과 비교해 기록 | ⏳ |
| V8 | 권한 필요성 | `NET_ADMIN` 없이 덤프 시도 | 권한 오류. 있을 때만 성공 | ✅ `general` 프로필 실패, `netadmin` 성공 |
| V9 | 부하 | 10초 덤프 중 Agent `kubectl top pod` 1시간 | Agent ≤ 64Mi(ADR-001 제안), CPU 기록 | ⏳ |
| V10 | 인프라·진입 분류 | 노드 IP·`10.42.N.1`·`10.42.N.0`·Agent Probe 출발 항목을 넣은 단위 테스트 + 실데이터 | 기본 화면에 인프라 Edge 0개, 외부 진입은 진입 Edge로 표시 | ⏳ |
| V11 | `10.42.N.0` 해석 | 노드에서 `ip -4 addr show flannel.1` (Level 4) | 주소가 `10.42.N.0`이면 VXLAN 주소로 확정 | ⏳ |

## 승인할 항목

1. D1: conntrack netlink 10초 주기 덤프를 L1·L3 원천으로 사용
2. D2: Edge 방향, Hub 매핑, 노드 사이 중복 키, 인프라 분리(노드 IP·`10.42.N.1`), 외부 진입 분류(`10.42.N.0`, AI 제안), 활성 판정(최대 timeout을 sysctl에서 읽음)
3. D3: L2는 "관측"과 "능동 Probe"를 출처 필드로 구분. `CLOSE`는 오류 지표로 쓰지 않음
4. D4: `ti-mo/conntrack` 사용(대안 `vishvananda/netlink`)
5. D5: Agent `hostNetwork` + `NET_ADMIN` 최소화안을 ADR-008의 전제로 넘김 (트래픽 수단 D6은 별도로 사람이 결정)

## 교차 검증 질문

1. 과제 요구사항이나 E1~E5 중 이 결정이 만족시키지 못하는 것은? (예: L2의 "Edge별 RTT"를 능동 Probe만으로 인정받을 수 있는가? E4에서 차단 Edge를 빨간 점선으로 보여 줄 근거 데이터가 실제로 생기는가?)
2. 3GB VM 3대·ARM64 환경에서 실제로 실패할 지점은? (예: kubelet Probe 연결이 테이블 대부분을 차지해 덤프 비용이 커지는 경우, 받는 쪽 노드 항목이 합쳐지지 않아 Edge가 두 개로 보이는 경우)
3. 권장안보다 더 단순한 대안은? (예: K8s 메타데이터 + 능동 Probe만으로 L1·L2를 만들고 L3만 conntrack으로 하는 안)
4. 확인되지 않았는데 사실처럼 쓴 주장은? (예: `10.42.N.0`이 flannel VXLAN 주소라는 해석, E4 ingress 차단 시 `SYN_SENT` 잔존, nonroot에 capability가 안 붙는다는 것, 86,400초가 kube-proxy 설정에서 왔다는 해석)

## References

- ti-mo/conntrack: https://pkg.go.dev/github.com/ti-mo/conntrack
- vishvananda/netlink: https://pkg.go.dev/github.com/vishvananda/netlink
- Netfilter conntrack sysctl (timeout, acct 기본값): https://www.kernel.org/doc/Documentation/networking/nf_conntrack-sysctl.txt
- kube-proxy (`--conntrack-tcp-timeout-established` 기본 24h): https://kubernetes.io/docs/reference/command-line-tools-reference/kube-proxy/
- Cloudflare, Conntrack turns a blind eye to dropped SYNs: https://blog.cloudflare.com/conntrack-turns-a-blind-eye-to-dropped-syns/
- K3s server 옵션 (cluster-cidr, service-cidr 기본값): https://docs.k3s.io/cli/server
- kubectl debug (node, profile): https://kubernetes.io/docs/reference/kubectl/generated/kubectl_debug/
- Online Boutique: https://github.com/GoogleCloudPlatform/microservices-demo
