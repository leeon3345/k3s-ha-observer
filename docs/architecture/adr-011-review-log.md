# ADR-011 설계 검토·트러블슈팅 기록

- 기간: 2026-11-10
- 대상: [ADR-011](../decisions/ADR-011-observed-communication.md) D1\~D5 검토
- 범위: conntrack 기반 Edge 관측의 전제 확인(실측), 초안 가정 교정
- 목적: 보너스 L1\~L3의 관측 원천이 실제 클러스터에서 동작하는지, 어떤 가정이 틀렸는지 기록한다. 보고서의 결과 분석·한계 서술 근거로 쓴다.
- 상태: ADR은 `Proposed`. 이 파일은 검토 기록이며 ADR 승인 상태를 변경하지 않는다.

## 1. 초안의 확인 필요 가정

| # | 가정 (초안) | 확인 방법 |
|---|---|---|
| A1 | 같은 노드 Pod 간 트래픽이 host conntrack에 보임(`bridge-nf-call-iptables=1`) | V1 |
| A2 | host netns에서 DNAT 전후 주소가 둘 다 보임 | V3 |
| A3 | `ESTABLISHED` 항목의 남은 timeout이 패킷마다 최대값(기본 432,000초)으로 다시 설정됨 | V5 |
| A4 | ctnetlink 덤프에 `CAP_NET_ADMIN`이 필요 | V8 |
| A5 | 출발지가 노드 IP인 항목만 걸러내면 인프라 연결이 빠짐 | (초안에서는 확인 항목 없음) |
| A6 | `CLOSE` 상태 수를 비정상 종료 신호로 쓸 수 있음 | (초안에서는 확인 항목 없음) |

## 2. 진행 경과

| 날짜 | 단계 | 내용 |
|---|---|---|
| 11-10 | 초안 (AI) | conntrack 주기 덤프안, 가정 A1\~A6 포함 |
| 11-10 | 실측 1차 시도 (사람) | `kubectl debug`가 `ServiceUnavailable`로 실패. 이어진 명령이 노드 셸에서 실행되어 `sysctl`만 결과가 나오고 `conntrack`은 노드에 설치돼 있지 않아 실패 |
| 11-10 | 원인 확인 (사람) | `/readyz` etcd ok, 노드 3/3 Ready, APIService 이상 없음 → 일시적 API 서버 응답 불가로 판단. 재시도 |
| 11-10 | 실측 2차 (사람) | master-1에서 `netadmin` 디버그 Pod로 conntrack 조회 성공. `general` 프로필로 권한 거부 확인 |
| 11-10 | 반영 (AI) | 실측 결과로 ADR-011 D1·D2·D3·D5·Verification 수정. 틀린 가정 3건 교정(§3) |
| 11-10 | 실측 3차 시도 (사람) | master-2 디버그 Pod 안에서 `kubectl`을 실행하고(`not found`), 조회 명령은 master-2 노드 셸에서 실행해(conntrack 미설치) 결과 없음. master-1 조회는 명령이 끝난 뒤 터미널이 붙어 출력이 안 보임 |
| 11-10 | 절차 변경 (AI) | 대화형 셸 대신 `kubectl debug … -- sh -c "…"`로 실행하고 `kubectl logs`로 결과를 읽게 바꿈. 모든 명령을 master-1 VM 셸 한 곳에서 실행 |
| 11-10 | 실측 4차 (사람) | master-2(호출 쪽)·master-1(받는 쪽)에서 앱 Edge 확인(§3.1). V2·V2b·V4 확인, `10.42.N.0` 출발지 발견 |
| 11-10 | 설계 교차 검토 (AI·사람) | 옵션 B의 복구 방식, `NET_ADMIN`의 위험과 격리 한계, D2\~D5의 타당성을 검토. 요구사항 우선·보안 차순위라는 우선순위에 맞춰 최종 선택은 미결로 유지(§6·§7) |
| 11-10 | 선택지 비교·ADR 반영 (AI) | 선택지 A·B를 L1\~L3 원문과 대조, 사실·가정 구분, D2\~D5 검토 의견을 ADR-011 본문에 반영(D0 추가, 흐름 키 교정 등). ADR은 `Proposed` 유지(§8) |
| 11-11 | 문서 불일치 보정 (사람 검토 → AI 반영) | V1·V2b·V8·D0 표기, 후보 키·연결 식별, KEP 인용, 덤프 누락 표현을 보정. 출발 노드 규칙 제안(§9) |
| 11-11 | 출발 노드 정책 보완 (사람 검토 → AI 검증·반영) | 분류 우선순위(Pod 출발 → 외부 NodePort), NodePort 판정, Pod의 NodePort 호출 예외, 남는 위험. "채택 권고, 전제 검증 대기"로 기록(§10) |
| 11-11 | 실측 5차: V14·V12·V1 (다른 AI 세션 실행, 사람 전달) | V14는 관찰만(root 필수 여부 미결), V12 시험한 NodePort 1건 확인, V1 미확인. 결과 반영과 검토 의견, 사람 결정(§11) |

## 3. 실측 결과와 쟁점

실측: 2026-11-10, master-1, `kubectl debug node/master-1 --profile=netadmin --image=nicolaka/netshoot`. 트래픽은 Mac에서 NodePort 30349로 `curl` 30회.

원본 출력 발췌 (정제)

```text
# V1 (노드 셸)
net.bridge.bridge-nf-call-iptables = 1

# V2 시도: conntrack -L -p tcp | grep 10.42 | head -20  (발췌)
tcp 6 86394 ESTABLISHED src=192.168.64.11 dst=10.42.1.27 dport=10250 ... [ASSURED]
tcp 6 13 TIME_WAIT src=10.42.0.1 dst=10.42.0.25 dport=8080 ... [ASSURED]
tcp 6 9 CLOSE src=10.42.0.1 dst=10.42.0.29 dport=50051 ... [ASSURED]
tcp 6 36 TIME_WAIT src=10.42.0.1 dst=10.42.0.28 dport=7070 ... [ASSURED]

# V3: conntrack -L -p tcp -d 10.43.0.0/16
tcp 6 86372 ESTABLISHED src=10.42.0.27 dst=10.43.0.1 sport=33556 dport=443 src=192.168.64.11 dst=10.42.0.27 sport=6443 dport=33556 [ASSURED]

# V5: --state ESTABLISHED, 20초 간격
1차: 86396 (…→192.168.64.13:2380) / 86399 (…:2380) / 86395 (127.0.0.1:2379)
2차: 86396                        / 86399          / 86375

# V8: --profile=general
conntrack v1.4.9 (conntrack-tools): Operation failed: sorry, you must be root or get CAP_NET_ADMIN capability to do this
```

| ID | 초안 가정 | 실측 결과 | 해석·근거 | 결론 | 반영 위치 |
|---|---|---|---|---|---|
| DR-1 | A1 | `bridge-nf-call-iptables = 1` | 같은 노드 브리지 트래픽도 host netfilter를 지남 | 확인. 같은 노드 Edge도 host conntrack에서 볼 수 있음 | ADR-011 V1 |
| DR-2 | A2 | `10.42.0.27 → 10.43.0.1:443`, reply `192.168.64.11:6443` | 호출한 쪽 노드에서 ClusterIP(DNAT 전)와 실제 백엔드(DNAT 후)가 한 항목에 같이 보임 | 확인. 단, 받는 쪽 노드에서 어떻게 보이는지는 별도 확인 필요(V2b). 노드 사이 중복을 5-tuple로 합칠 수 없으므로 "(orig 출발지, reply 출발지)" 키로 변경 | ADR-011 D2, V2b |
| DR-3 | A3 "최대값 432,000초" | 최대값 약 86,400초. 활발한 연결은 20초 뒤에도 86,396·86,399 유지, 쉬는 연결은 86,395 → 86,375 | 갱신 동작은 가정대로. 최대값은 커널 기본값이 아니라 kube-proxy의 conntrack 설정(기본 24시간)에서 온 것으로 보임([kube-proxy](https://kubernetes.io/docs/reference/command-line-tools-reference/kube-proxy/)). 해석은 미확인 | **초안 교정**: 최대값을 고정하지 않고 Agent 시작 시 `/proc/sys/net/netfilter/nf_conntrack_tcp_timeout_established`에서 읽음 | ADR-011 D2 활성 판정, V5 |
| DR-4 | A4 | `general` 프로필에서 `must be root or get CAP_NET_ADMIN`, `netadmin`에서 성공 | 덤프에는 NET_ADMIN이 필요 | 확인. D5의 `add: [NET_ADMIN]` 근거가 실측으로 바뀜 | ADR-011 D5, V8 |
| DR-5 | A5 "노드 IP 출발만 걸러내면 됨" | kubelet Readiness Probe가 노드 IP가 아니라 `10.42.0.1`(master-1 Pod 대역 게이트웨이, `cni0` 주소)에서 나감 | kubelet이 노드의 `cni0` 주소로 Pod에 연결 | **초안 교정**: 인프라 출발지에 노드별 `10.42.N.1` 추가. 노드별 Pod CIDR은 Node `spec.podCIDR`에서 얻음 → Hub가 Node 조회 필요(ADR-004) | ADR-011 D2, V10, Security |
| DR-6 | A6 "`CLOSE` = 비정상 종료" | 정상 kubelet Probe 연결이 `CLOSE` 상태로 남음 | RST로 닫는 정상 연결과 구분 불가 | **초안 교정**: `CLOSE`는 오류 지표에서 빼고 참고로만. 실패 신호는 `SYN_SENT`·`SEEN_REPLY` 없음만 사용 | ADR-011 D3 |
| DR-7 | V2 (앱 Pod 간 Edge가 보임) | `grep 10.42 \| head -20` 결과 20줄이 모두 인프라(kubelet Probe, API 서버→metrics-server). 앱 간 연결은 이 범위에 없음 | 인프라 항목이 많아 앞부분을 다 차지함. master-1의 OB Pod(cart·currency·payment·recommendation)는 주로 호출을 받는 쪽이라, ClusterIP 항목은 호출하는 Pod가 있는 master-2(frontend)·master-3(checkout)에 생김 | 2차 실측에서는 미확인 → **§3.1 DR-8에서 확인** | ADR-011 V2, V2b |

### 3.1 실측 4차 (master-2·master-1, 2026-11-10)

실행: 모든 명령을 master-1 VM 셸에서 `kubectl debug node/<node> --profile=netadmin --image=nicolaka/netshoot -- sh -c "…"`로 실행하고 `kubectl logs`로 결과를 읽음. 트래픽은 Mac에서 NodePort로 홈·상품 화면을 1초 간격으로 요청. 노드 Pod 대역: master-1 `10.42.0.0/24`, master-2 `10.42.1.0/24`, master-3 `10.42.2.0/24`.

```text
# master-2 (호출 쪽, frontend = 10.42.1.26): conntrack -L -p tcp -d 10.43.0.0/16 | grep -v 'dport=443 '
ESTABLISHED src=10.42.1.26 dst=10.43.74.79   sport=55644 dport=7000 src=10.42.0.26 ... sport=7000
ESTABLISHED src=10.42.1.26 dst=10.43.73.220  sport=45870 dport=8080 src=10.42.0.25 ... sport=8080
ESTABLISHED src=10.42.1.26 dst=10.43.222.53  sport=57896 dport=3550 src=10.42.2.27 ... sport=3550
ESTABLISHED src=10.42.1.26 dst=10.43.217.237 sport=49936 dport=7070 src=10.42.0.28 ... sport=7070
ESTABLISHED src=10.42.1.26 dst=10.43.219.150 sport=57528 dport=9555 src=10.42.2.28 ... sport=9555
(모두 남은 timeout 86399)

# master-2: Pod 출발(.1 제외) 첫 20줄 중 19줄
TIME_WAIT src=10.42.0.0 dst=10.42.1.26 dport=8080 ... (남은 시간 19~114초)

# master-1 (받는 쪽): -d 10.42.0.0/24 --state ESTABLISHED, .1·노드 IP 출발 제외
ESTABLISHED src=10.42.1.26 dst=10.42.0.26 sport=55644 dport=7000 src=10.42.0.26 dst=10.42.1.26 sport=7000
ESTABLISHED src=10.42.1.26 dst=10.42.0.28 sport=49936 dport=7070 src=10.42.0.28 dst=10.42.1.26 sport=7070
ESTABLISHED src=10.42.1.26 dst=10.42.0.25 sport=45870 dport=8080 src=10.42.0.25 dst=10.42.1.26 sport=8080
```

| ID | 확인 대상 | 실측 결과 | 해석·근거 | 결론 | 반영 위치 |
|---|---|---|---|---|---|
| DR-8 | V2 앱 Pod 간 Edge | frontend가 연 장기 연결 5개가 ClusterIP 목적지와 실제 백엔드 Pod로 보임. 포트로 보면 currency(7000)·recommendation(8080)·productcatalog(3550)·cart(7070)·ad(9555). 백엔드는 세 노드에 걸쳐 있음 | 홈·상품 화면 요청에 쓰이는 호출 관계와 맞음. 남은 timeout이 모두 최대값이라 실제로 쓰이는 연결 | **확인(부분)**. 결제 흐름 Edge는 그 트래픽이 없어 미확인 | ADR-011 V2, D6 |
| DR-9 | V2b 받는 쪽 노드 | master-1에 같은 연결(sport 55644·49936·45870)이 orig 목적지 = Pod IP로 있음. reply 출발지는 호출 쪽 항목과 같음 | DNAT은 호출 쪽 노드에서 일어나고, 받는 쪽은 바뀐 뒤의 주소만 봄 | **확인**. (orig 출발지, reply 출발지) 키로 두 항목이 합쳐짐. Service 정보는 호출 쪽 항목에서 가져옴 | ADR-011 D2, V2b |
| DR-10 | (새로 발견) 출발지 `10.42.0.0` | master-2 frontend로 들어온 짧은 연결 다수가 출발지 `10.42.0.0`. 실제 요청은 Mac → master-1 NodePort | NodePort를 받은 master-1이 출발지를 자기 flannel VXLAN 주소(대역의 `.0`)로 바꿔 넘긴 것으로 봄. **해석, 미확인** | `10.42.N.0` 출발은 앱 Pod가 아니라 "외부 → 노드 N 경유" 진입 Edge로 분류(AI 제안). `flannel.1` 주소로 해석 확인(V11) | ADR-011 D2, V10, V11 |
| DR-11 | V4 짧은 연결 | 1초 간격 `curl` 연결이 `TIME_WAIT`로 다수 남음(남은 시간 19\~114초) | 120초 동안 테이블에 남으므로 10초 덤프가 잡을 시간이 충분 | **확인(부분)**. "빠짐없이"는 요청 수와 항목 수를 맞추는 TASK 테스트로 | ADR-011 D1, V4 |
| DR-12 | (절차) 대화형 디버그 셸 | 3차 시도에서 명령이 엉뚱한 곳(디버그 Pod 안 / 노드 셸)에서 실행되고, 짧은 명령은 터미널이 붙기 전에 끝나 출력이 안 보였음 | 셸이 세 종류(Mac·노드·디버그 Pod)라 헷갈리기 쉬움 | `-- sh -c "…"` + `kubectl logs` 방식으로 고정. 실험 Runbook에도 같은 방식을 씀 | 이 로그 §4 |

## 4. 교훈과 프로세스 개선

- `kubectl debug`가 실패하면 뒤따르는 명령이 노드 셸에서 실행된다. 디버그 셸에 들어갔는지 먼저 확인한다(`which conntrack`, 프롬프트).
- 커널 기본값 문서만 보고 숫자를 고정하지 않는다. kube-proxy처럼 다른 구성요소가 sysctl을 바꿀 수 있으므로 실행 중인 값을 읽는다.
- "인프라 연결은 노드 IP에서 나온다"처럼 당연해 보이는 가정도 실데이터로 확인한다. 이번에는 `cni0` 주소가 있었다.
- 상태 이름(`CLOSE`)을 의미(오류)로 바로 옮기지 않는다. 정상 트래픽에서 먼저 분포를 본다.
- 덤프 앞부분만 보면 많은 쪽(인프라)만 보인다. 확인할 대상을 걸러서 본다.
- 노드 확인 명령은 대화형 셸 대신 `kubectl debug … -- sh -c "…"`와 `kubectl logs`로 실행한다. 실행 위치를 한 곳(master-1 VM 셸)으로 고정한다.
- 호출 관계는 호출하는 Pod가 있는 노드에서 봐야 Service 정보까지 보인다. 확인할 노드를 Pod 배치에서 고른다.

## 5. 남은 불확실성·검증 항목

- 결제 흐름 Edge(frontend → checkout, checkout → payment·shipping·email·currency·cart·productcatalog): D6 트래픽 수단 결정 후 확인
- `10.42.N.0`이 flannel VXLAN 주소라는 해석(V11)
- V4: 짧은 앱 연결이 10초 덤프에 "빠짐없이" 잡히는지(요청 수 대조)
- 86,400초가 kube-proxy 설정에서 왔다는 해석 (동작에는 영향 없음. Agent가 실행 값을 읽음)
- master-2·master-3에서도 V1이 같은 값인지
- E4 ingress 차단 시 출발 노드의 `SYN_SENT` 잔존 여부(V7)
- nonroot 프로세스에 capability가 붙지 않는다는 가정(D5)

## 6. 권한·수집 방식 교차 검토

### 6.1 옵션 B(conntrack 이벤트 구독)의 보완

- 이벤트만 단독으로 구독하면 구독 이전에 열린 장기 연결을 놓칠 수 있다. 보완안은 시작 시 전체 덤프를 수행해 현재 상태를 채운 뒤 이벤트를 구독하고, 이후 주기적인 전체 덤프로 누락·유실을 조정하는 방식이다.
- 초기 덤프와 구독 시작 사이의 경합, 이벤트 중복·순서, netlink 수신 버퍼 초과 및 이벤트 유실을 처리해야 한다. 주기 덤프는 최종 상태를 복구하는 기준점 역할을 한다.
- 이벤트 구독도 conntrack 접근이 필요하므로 `NET_ADMIN` 우려를 해소하지 않는다. 실측에서 10초 주기 덤프가 장기 연결과 `TIME_WAIT` 연결을 포착했고, 짧은 연결 완전성은 아직 요청 수 대조 검증이 남았다. 따라서 우선 A를 구현·검증하고, 이벤트 지연 또는 누락 문제가 확인되면 B를 보완재로 추가하는 방안이 제시됐다.

### 6.2 `NET_ADMIN`의 위험과 격리 한계

- 실측은 conntrack 조회에 `CAP_NET_ADMIN`이 필요함을 확인했지만, 이 Capability는 조회 전용 권한이 아니며 네트워크 설정을 바꿀 수 있는 권한이다. `hostNetwork`와 함께 사용하면 노드 네트워크 공간에 대한 영향이 생길 수 있다.
- Pod Security Admission의 `baseline`·`restricted` 정책은 `hostNetwork` 및 `NET_ADMIN`을 허용하지 않는다. `privileged` 정책을 사용하는 전용 Namespace는 Pod 생성·수정 권한을 엄격히 제한해야 한다. Namespace의 `privileged` 정책은 Pod를 자동으로 privileged로 만드는 것과 같지는 않지만, Admission 제한이 크게 완화된다.
- 정책 준수는 허용되는 Pod 명세와 배포 주체를 통제해 위험을 줄인다. 실행 중인 수집기가 침해된 경우 `NET_ADMIN`으로 가능한 동작까지 읽기 전용으로 제한해 주지는 않는다. 따라서 위험 제거가 아니라 피해 범위 축소로 표현한다.
- 권고 격리안: 별도 Collector만 `hostNetwork`와 `NET_ADMIN`을 사용하고 일반 Agent·Hub에는 부여하지 않는다. 전용 Namespace, 제한된 배포 RBAC, 고정된 Pod 명세를 강제하는 Admission, `privileged: false`, `hostPID: false`, `hostPath` 미사용, 나머지 Capability 제거, 서비스 계정 토큰 미마운트, 읽기 전용 파일시스템 및 seccomp를 적용한다. 비루트 UID 실행은 현재 런타임에서 별도 검증한다. `hostNetwork`에는 통상적인 Pod NetworkPolicy가 적용되지 않으므로 Hub 통신 제한은 노드 방화벽 또는 지원되는 호스트 정책으로 검토한다.
- 위 통제는 `NET_ADMIN`의 공격 가능성을 완전히 없애지 않는다. 전용 Collector는 여전히 노드 네트워크 권한을 가진 신뢰 경계로 취급해야 한다.

## 7. 설계 검토 의견과 선택지

### 7.1 남은 두 선택지

| 선택지 | 설명 | 장점 | 비용·한계 |
|---|---|---|---|
| **A. 실제 관측 유지** | 전용 Collector에만 `NET_ADMIN`을 부여해 conntrack 수집을 수행하고, Hub·일반 Agent와 권한을 분리한다. 우선 주기 덤프를 검증하고 필요하면 이벤트 구독을 추가한다. | 실제 통신에서 L1·L3 Edge를 발견한다는 과제 요구에 가장 가깝다. 실측으로 장기 gRPC 연결과 노드 간 중복 관측의 가능성을 확인했다. | Collector 침해 시 노드 네트워크를 변경할 수 있는 잔여 위험이 있다. Admission·RBAC·코드 경계·런타임 통제가 필요하다. |
| **B. 노드 권한 제거** | conntrack/eBPF 수집을 사용하지 않고 Kubernetes 메타데이터와 능동 Probe만 사용한다. | 노드의 `NET_ADMIN` 및 host network 권한을 Observer에 주지 않는다. 구현·운영 경계가 단순해진다. | 실제 트래픽에서 Edge를 발견하는 요구를 충족하지 못할 수 있다. Probe 성공은 실제 애플리케이션 호출 관계의 증거가 아니다. 과제 채점 기준에서 허용되는지 확인이 필요하다. |

우선순위가 과제 요구사항, 그 다음이 보안이라는 점을 고려해 A를 우선 추천하되, A를 무위험으로 간주하지 않는다. 사용자는 최종 선택을 다른 세션에서 검토할 예정이며, 이 검토 시점에서는 ADR을 `Accepted`로 바꾸지 않았다.

### 7.2 D2\~D5 검토 요약

| 결정 | 검토 의견 | 반영·확인할 점 |
|---|---|---|
| **D2 Edge 방향·매핑·중복·상태** | 연결을 연 Pod에서 응답하는 쪽으로 향하는 방향과 Hub에서 K8s 메타데이터를 매핑하는 구조는 타당하다. 호출 쪽 노드에서 Service IP와 DNAT 후 백엔드를 함께 보는 실측도 유효하다. | 중복 제거 키 `(orig 출발지 IP:port, reply 출발지 IP:port)`만으로 모든 흐름이 안전하게 구별된다고 단정하지 않는다. 프로토콜, 전체 원본·응답 튜플, 노드, 관측 시각 등 식별 정보를 포함할지 정의한다. Service→백엔드 표현은 직접 관측과 파생 해석을 구별한다. `10.42.N.0` 외부 진입 분류는 V11 전까지 가설로 둔다. 최대 timeout 차이는 최근 활동의 근사치이지 성공한 앱 요청의 증거가 아니다. |
| **D3 관측·능동 Probe** | `observed`와 `probe` 출처 분리는 타당하고 유지한다. `CLOSE`를 오류로 세지 않는 것도 타당하다. | Probe는 출발 Pod의 netns가 아닌 노드 netns에서 나가므로 Pod의 호출 경로나 정책과 같지 않다. TCP connect RTT를 업무 요청 또는 gRPC RTT로 표현하지 않고 “노드 발 TCP 연결 RTT”처럼 한정한다. `TIME_WAIT` 항목은 여러 10초 덤프에서 중복되므로 새 연결 수는 최초 관측/중복 제거 기준을 정의한다. `SYN_SENT`·응답 미확인은 즉시 실패로 단정하지 말고 만료/시간 기준을 둔다. |
| **D4 Go 라이브러리** | `ti-mo/conntrack`은 순수 Go이고 덤프·이벤트 기능이 있어 ARM64/cgo 제약과 맞는 합리적인 선택이다. | 실제 커널에서 timeout·TCP 상태·응답 상태 필드 노출 여부를 TASK 검증한다. 변경·삭제 API에 연결되지 않는 읽기 전용 래퍼와 코드 리뷰 경계를 둔다. 라이브러리 선택은 Capability 위험을 낮추지 않는다. |
| **D5 권한** | `privileged: false`와 필요한 Capability만 추가하는 것은 전체 privileged 컨테이너보다 낫지만, `NET_ADMIN` 자체의 위험은 남는다. 전용 Collector 분리는 권한 경계를 좁히는 유효한 절충이다. | UID 0 필요성 및 비루트+Capability 실행을 검증한다. Namespace·Admission·RBAC·호스트 네트워크 egress 통제를 구체화하고 ADR-008에서 최종 결정한다. `privileged` PSA Namespace를 쓴다면 다른 워크로드가 들어오지 않도록 보호한다. |

### 7.3 후속 검토·검증

- [ ] 요구사항상 선택지 B(Probe+메타데이터)가 보너스 L1·L3를 충족하는지 채점 기준을 확인한다.
- [ ] A를 선택하면 전용 Collector의 PSA·Admission·RBAC·노드 egress 경계를 ADR-008과 배포 설계에 반영한다.
- [ ] conntrack 조회를 비루트 UID와 `NET_ADMIN`만으로 수행할 수 있는지 시험한다.
- [ ] 10초 덤프에서 짧은 연결 요청 수와 중복 제거 후 Flow 수를 비교한다.
- [ ] Flow 식별 키, Service 파생 Edge 표기, `SYN_SENT` 실패 판정, RTT 라벨을 구현 전에 명시한다.
- [ ] `10.42.N.0`의 flannel 주소 해석은 V11 확인 전까지 확정 규칙으로 적용하지 않는다.

## 8. 선택지 비교와 ADR 반영 (AI, 2026-11-10)

요청: 선택지 A(실제 통신 관측 유지)와 B(노드 권한 제거)를 과제 요구사항 우선·보안 차순위로 비교하고, D2\~D5 검토 의견을 ADR-011에 반영한다. ADR은 `Proposed`로 두고 구현·클러스터 변경은 하지 않는다.
용어: ADR의 "Options A\~F"는 관측 기술이고, "선택지 A·B"는 권한 방향이다. §6.1의 "옵션 B"는 Options B(이벤트 구독)다.

### 8.1 확인된 사실과 미확인 가정

| 항목 | 상태 | 근거 / 확인 방법 |
|---|---|---|
| 노드 사이 앱 Pod 간 장기 gRPC 연결이 방향대로 보임 | 실측 | DR-8 (frontend → 5개 서비스) |
| 받는 쪽 노드에도 같은 연결이 보이고, orig 목적지는 Pod IP | 실측 | DR-9 |
| 호출 쪽 항목에 ClusterIP(orig)와 실제 백엔드(reply)가 함께 보임 | 실측 | DR-2 |
| 덤프에 `CAP_NET_ADMIN`이 필요 | 실측(필요성만) | DR-4. 성공은 UID 0 + 런타임 기본 Capability + `NET_ADMIN`·`NET_RAW`(`netadmin` 프로필) 조합에서만 확인. 단독 충분성은 V14 |
| `ESTABLISHED` 최대 timeout 86,400초, 패킷이 오가면 갱신 | 실측 | DR-3 |
| 짧은 HTTP 연결이 `TIME_WAIT`로 남음 | 실측(부분) | DR-11 |
| kubelet Probe 출발지 `10.42.N.1`, 정상 연결의 `CLOSE` | 실측 | DR-5, DR-6 |
| `bridge-nf-call-iptables = 1` | 실측(master-1만) | DR-1 |
| 같은 노드 Pod 간 연결의 실제 항목 | **미관측** | sysctl로 추론만 함. V1 |
| `drop: [ALL]` + `NET_ADMIN` 하나로 덤프 | 미확인 | V14 |
| 비루트 UID + `NET_ADMIN` 조합의 동작 | 미확인. KEP-2763은 제안 문서라 증거가 아님(§9 DR-35) | V14 |
| reply tuple이 노드 사이에서 같음 | conntrack 의미로 추론. 받는 쪽만 확인. 후보 키로만 사용 | V12 |
| 출발 노드에 항목이 반드시 생김(출발 노드 규칙의 전제) | 노드 사이 호출은 실측(DR-8), 같은 노드·외부 진입은 미확인 | V1, V12 |
| conntrack ID가 재사용되지 않음 | 미확인(커널 구현 의존) | V16 |
| NodePort를 받은 노드에 외부 출발지 항목이 있음 | 미확인 | V12 |
| `10.42.N.0` = flannel VXLAN SNAT 주소 | 해석 | V11 |
| keepalive가 남은 timeout을 갱신하는지 | 미확인 | V13 |
| RST 종료 연결이 10초 덤프에서 빠지는 정도 | 미확인(`CLOSE` 기본 10초는 커널 문서) | V15 |
| ingress 차단 시 출발 노드에 `SYN_SENT` 잔존 | 가정 | V7 |
| 86,400초의 출처가 kube-proxy | 해석(동작에는 영향 없음) | — |
| RO rootfs에서 `/proc/sys/net/netfilter` 읽기 | 가정 | V14 |
| `ti-mo/conntrack`이 timeout·상태·NAT 플래그·ID를 노출 | 미확인 | V16 |
| NetworkPolicy 컨트롤러가 실제로 차단 | 추정(기준선) | V7 |

### 8.2 선택지 비교 요약

비교표는 ADR-011 D0에 있다. 요구사항 원문(과제 문서 §8): L1 "관찰된 호출 관계를 방향성 Edge로", L3 "정적 목록 없이 실제 트래픽에서 관계를 발견". §9는 "메타데이터상의 존재 관계와 실제 연결 관측 또는 Active Probe 결과를 구분"하라고 한다.

- B는 L3를 문구상 충족하지 못한다. 실제 트래픽을 보지 않기 때문이다. 따라서 이 부분은 "확인 필요"보다 "미충족"에 가깝다.
- L1은 B에서 근거가 약하다. Probe 성공은 "목적지가 응답한다"는 뜻이지 "누가 누구를 호출한다"는 증거가 아니다. Deployment 환경 변수로 만든 관계는 설정상 관계다.
- L2는 "Edge별"이라 L1 Edge가 먼저 있어야 한다. B의 Probe RTT는 Agent에서 목적지까지의 TCP 연결 RTT일 뿐, gRPC·업무 요청 RTT가 아니다.
- 보안: A는 수집기에 노드 네트워크 변경 권한이 남는다(ADR D5 잔여 위험). B는 Observer에 노드 네트워크 권한이 없어 그 위험만 없다. Hub API 노출·K8s 조회 권한 같은 일반 위험은 두 선택지에 똑같이 남는다.
- 권고: 요구사항이 우선이므로 A. B가 L1·L2로 인정되는지는 U-B로 남기되, B를 다시 검토할 때만 확인하면 된다.

### 8.3 쟁점별 기록

| ID | 초기 결정 / 주장 | 발견한 문제 | 근거·검증 | 결론 | 반영 위치 |
|---|---|---|---|---|---|
| DR-13 | (선택지 B) 메타데이터 + Probe로 토폴로지 | L3 "실제 트래픽에서 발견"을 문구상 충족 못 함. L1 "관찰된 호출 관계"도 근거가 약함 | 과제 문서 §8·§9 원문 | 선택지 A 권고. B의 L1·L2 인정 여부는 U-B(사람 확인) | ADR D0 |
| DR-14 | (§6.1) 초기 덤프 → 이벤트 구독 → 주기 덤프 혼합안 | 덤프가 놓치는 것은 RST로 닫혀 `CLOSE`로 약 10초만 남는 연결 정도다. Edge 발견은 연결당 한 번이면 되고 OB 서비스 간 gRPC는 장기 연결이다. 혼합안은 경합·중복·`ENOBUFS` 재동기화·병합 로직이 늘고, 권한은 같으며, egress 차단 사각지대도 그대로다 | [nf_conntrack sysctl](https://www.kernel.org/doc/Documentation/networking/nf_conntrack-sysctl.txt)(`timeout_close` 10초), Cloudflare 글(확정 안 된 항목) | 초기에는 덤프만. 누락이 V15에서 문제로 확인되면 ① 주기 단축 ② 혼합안 순서 | ADR D1, V15 |
| DR-15 | 노드 사이 중복 키 `(orig 출발지 IP:port, reply 출발지 IP:port)` | SNAT 경로(NodePort)에서는 NodePort를 받은 노드 항목의 orig 출발지가 외부 주소, 백엔드 노드 항목은 SNAT 뒤 주소(`10.42.0.0`)라 키가 달라 합쳐지지 않는다. 같은 tuple이 나중에 다시 쓰이면 다른 연결이 같은 키가 된다. 프로토콜도 빠져 있다 | DR-9·DR-10, conntrack tuple 의미(reply tuple = 응답하는 쪽이 보는 주소) | 흐름 키 `(프로토콜, reply 출발지, reply 목적지)`. 노드 안은 `(노드, conntrack ID)`, 노드 사이 병합은 시간이 겹칠 때만. 호출자·Service 정보는 NAT 플래그가 있는 첫 노드 항목에서. reply tuple 불변은 추론이라 V12로 확인 | ADR D2, D1(전송 필드), V12 |
| DR-16 | Service와 DNAT 후 백엔드를 한 항목에서 "함께 얻음" | `Service → 백엔드`는 패킷이 따로 오간 구간이 아니라 DNAT 해석이다. 관측과 파생이 섞임 | 실측 V3 | Edge는 `호출 workload → 백엔드 workload`(관측), Service는 `via_service` 속성. 따로 그리면 "파생" 표시 | ADR D2 |
| DR-17 | `10.42.N.0` 출발 = 외부 진입 | 해석이 미확인. NodePort를 받은 노드 항목을 쓰면 외부 출발지를 직접 볼 수 있을 가능성 | DR-10, V11 미확인 | V11 전까지 가설. V12에서 받은 노드 항목이 확인되면 그 항목을 주 규칙으로, `.0` 규칙은 보조로 | ADR D2, V11, V12 |
| DR-18 | "최대값 − 남은 timeout ≤ 60초"면 최근 활성 | 패킷이 오갔다는 뜻일 뿐 앱 요청 성공의 증거가 아니다. TCP keepalive·HTTP/2 PING도 갱신할 수 있다 | 실측 V5는 etcd 연결 기준. 앱 연결의 무트래픽 구간은 미측정 | "최근 활동"으로 표기. V13으로 keepalive 영향 확인 | ADR D2, V13 |
| DR-19 | (D3 초안) 새 연결 수를 `TIME_WAIT` 항목 수로 셈 | 한 `TIME_WAIT` 항목이 최대 120초 동안 여러 10초 덤프에 반복해 보여 최대 12배까지 과다 집계 | 실측 남은 시간 19\~114초 | conntrack ID로 처음 본 항목만 새 연결. 현재 항목 수는 게이지로 따로 | ADR D3, V15 |
| DR-20 | `SYN_SENT`·`SEEN_REPLY` 없음 = 실패 시도 | 덤프 시점에 우연히 수립 중인 연결이 걸릴 수 있음 | 연결 수립은 밀리초, 덤프는 10초 간격 | 같은 ID가 연속 두 덤프 동안 응답 없이 남거나 응답 없이 사라지면 실패로 셈 | ADR D3 |
| DR-21 | Probe는 노드 netns에서 나감 | 수집기를 분리하면 Probe는 주 Agent가 보내므로 출발 netns가 Agent 배치에 따라 다르다. 어느 쪽도 호출자 Pod netns가 아니다. E4에서 Pod 호출과 Probe 결과가 다를 수 있다 | 설계 분석 | Probe는 `NET_ADMIN`이 필요 없으므로 주 Agent에 둔다. "Agent 발 TCP 연결 RTT"로 한정 표기. 정밀화는 ADR-002 | ADR D3, D2 인프라 분리 |
| DR-22 | `ti-mo/conntrack` 채택 | 필드 노출이 미확인. 라이브러리가 위험을 줄이는 것처럼 읽힐 수 있음 | pkg.go.dev | 필드 확인(V16), 읽기 전용 래퍼와 변경 API 호출 금지 검사. 침해 시 netlink 직접 호출이 가능하므로 위험은 그대로라고 명시 | ADR D4, V16 |
| DR-23 | UID 0 필요 여부, 비루트 실행 | nonroot 컨테이너는 추가 Capability가 effective로 들어가지 않는다. 파일 Capability는 `allowPrivilegeEscalation: false`(no_new_privs)에서 무시된다. nonroot로 가려면 권한 상승을 허용해야 해 오히려 경로가 늘어남 | [KEP-2763](https://www.kubernetes.dev/resources/keps/2763/) | UID 0 + `drop: [ALL]` + `NET_ADMIN` 권장. containerd 2.3.4에서 V14 (a)(b)로 확인 | ADR D5, V14 |
| DR-24 | `drop: [ALL]` + `NET_ADMIN`이면 동작 | 실측 `netadmin` 프로필에는 `NET_RAW`와 런타임 기본 Capability도 있었음 | `kubectl debug` 프로필 정의 | `NET_ADMIN` 단독 동작은 미확인으로 표시. V14 | ADR D5, V14 |
| DR-25 | (§6.2) Hub egress를 노드 방화벽·호스트 정책으로 제한 | 침해된 수집기가 같은 host netns에서 `NET_ADMIN`으로 그 규칙을 지울 수 있다. 노드 변경(Level 4) 비용에 비해 실효가 낮음 | `NET_ADMIN` 권한 범위 | 기본 제외, 잔여 위험으로 기록 | ADR D5 |
| DR-26 | (§6.2) 정확한 Pod 명세를 강제하는 Admission | 이 클러스터에서 Pod를 만들 수 있는 주체는 관리자뿐이라 추가 효과가 작다. 관리자 실수 방지 용도 | Playbook §7(AI 계정 읽기 전용) | 선택 항목(ValidatingAdmissionPolicy). 채택은 ADR-008 | ADR D5 |
| DR-27 | (§6.2) 서비스 계정 토큰 미마운트 | ADR-001 Security는 Agent 토큰 검증을 수집 API 인증 후보로 둠. 토큰을 아예 안 주면 충돌할 수 있음 | ADR-001 Security | API 토큰은 미마운트, Hub 인증 토큰은 Hub 전용 audience의 projected 토큰이나 Secret으로 따로. SA에는 RBAC 없음 | ADR D5 |
| DR-28 | user namespace로 root 영향 축소 | `hostUsers: false`는 hostNetwork와 함께 쓸 수 없다(알파 게이트 제외). 써도 host netns의 `NET_ADMIN`은 얻지 못함 | [User Namespaces](https://kubernetes.io/docs/concepts/workloads/pods/user-namespaces/) | 적용 불가로 기록 | ADR D5 |
| DR-29 | seccomp로 위험 축소 | netlink 메시지 내용(읽기·쓰기)을 syscall 수준에서 구분하지 못함 | — | `RuntimeDefault`는 일반 공격 면 축소용. 읽기 전용화가 아니라고 명시 | ADR D5 |
| DR-30 | "전용 Collector" 명칭 | 과제 용어 Metrics Collector(Hub)와 이름이 겹침 | 과제 문서 §2 | "conntrack 수집기"로 부름 | ADR D5 |

### 8.4 과도 설계 점검

지금 하지 않는 것과 이유

- 이벤트 구독 혼합안: 덤프 누락이 실제 문제인지 모름(V15 전). 주기 단축이 먼저다.
- 노드 방화벽으로 수집기 egress 제한: 침해된 수집기가 지울 수 있어 실효가 낮다.
- 사용자 정의 seccomp 프로필: netlink 쓰기를 막지 못해 들인 노력에 비해 효과가 작다.
- Admission으로 Pod 명세 고정: 관리자 한 명 환경이라 필수는 아니다. ADR-008에서 선택.

반드시 하는 것(비용이 낮음): 전용 Namespace와 PSA 분리, securityContext 필드, 토큰 미마운트, 읽기 전용 래퍼와 검사, 보고서의 잔여 위험 서술.

### 8.5 사람이 정할 것

- [ ] 선택지 A / B (AI 권고: A)
- [ ] U-B: B를 다시 검토할 때만, B 방식이 L1·L2로 인정되는지 채점 기준 확인
- [ ] D6 트래픽 수단 (기존 미결)
- [ ] ADR-008로 넘길 항목: 수집기 전용 Namespace 이름·PSA, Admission 채택 여부, Hub 인증 토큰 방식, 운영 시간 제한 여부
- [ ] 사람 실행 확인(Level 3·4): V11, V12, V13, V14

## 9. 사람 검토에 따른 보정 (2026-11-11)

사람이 §8 반영본에서 문서 불일치와 과한 표현을 지적했다. 아래처럼 보정했고, ADR은 `Proposed`를 유지한다.

| ID | 지적 / 기존 문구 | 판단 | 보정 | 반영 위치 |
|---|---|---|---|---|
| DR-31 | V2b 통과 기준이 예전 키 `(orig src, reply src)`로 남음 | 맞음. D2와 V12 기준이 어긋남 | V2b를 출발 노드 규칙과 후보 키 기준으로 바꾸고, 결과를 ✅(부분)으로 낮춤. 후보 키 확인은 V12 | ADR V2b |
| DR-32 | V8이 `NET_ADMIN`만으로 성공한 것처럼 읽힘 | 맞음. 성공한 것은 `netadmin` 프로필 조합. 다만 `NET_ADMIN`이 없는 `general` 프로필의 실패와 오류 문구로 **필요성**은 확인됨 | V8을 "general 실패, netadmin 조합 성공"으로 한정. 단독 충분성은 V14. Options A·§8.1 표기도 맞춤 | ADR V8, Options A, §8.1 |
| DR-33 | V1이 ✅로 표시되어 같은 노드 흐름을 확인한 것처럼 보임 | 맞음. sysctl은 전제일 뿐 | V1을 ⏳(전제만 확인)로 바꿈. §8.1 "미관측"과 일치 | ADR V1 |
| DR-34 | D0 L1 "충족", L3 "충족 가능(V6 미확인)", B "위험 없음" | 맞음. 결제 흐름 미관측, V6 미확인. B는 노드 네트워크 권한 위험만 없음 | L1 "핵심 경로 일부 확인, 전체 경로 검증 전", L3 "충족 가능, V6 검증 대기", B 보안은 범위를 한정 | ADR D0, §8.2 |
| DR-35 | D5 "Kubernetes는 nonroot에 Capability를 주지 않는다(KEP-2763)" | 맞음. KEP는 제안 문서이고 런타임별 동작은 다름 | "이 클러스터에서 V14로 확인"으로 바꾸고 KEP는 참고로만. 파일 Capability와 no_new_privs의 관계는 커널 문서로 근거를 바꿈 | ADR D5 실행 UID, References |
| DR-36 | 덤프 누락을 "RST 종료 연결 정도"로 한정 | 맞음. V15 전에는 추정 | "덤프 간격보다 짧게 남는 항목은 모두 빠질 수 있음. 현재 가장 우려되는 사례는 RST 종료" + 테이블 포화 시 조기 삭제 추가 | ADR D1 |
| DR-37 | reply tuple 키를 확정 규칙처럼 씀 | 맞음. 양쪽 노드 전체 tuple 비교 전 | 후보 키로 낮춤. V12 통과 기준에 양쪽 전체 tuple 기록·비교를 명시 | ADR D2, V12 |
| DR-38 | 노드 안 새 연결 판정을 conntrack ID만으로 | 맞음. ID 재사용, 수집기 재시작 시 "처음 본 항목" 기록이 사라져 전부 새 연결로 셀 위험 | 식별을 `(노드, 수집기 실행 세대, ID, tuple 전체)` + 처음·마지막 관측 시각으로. 재시작 뒤 첫 덤프는 기준선으로만 쓰고 재시작 구간 표시 | ADR D2, D3 |
| DR-39 | (AI 추가 제안) 노드 사이 병합 자체 | 중복 제거 키를 아무리 다듬어도 "노드 사이 tuple이 같다"는 미확인 전제에 기대게 됨 | **출발 노드 항목만 Edge 원천으로 쓰는 규칙**을 기본으로 제안. Pod 출발은 orig 출발지가 그 노드 Pod 대역인 항목, 외부 진입은 orig 목적지가 그 노드 IP인 항목. 노드 사이 병합이 필요 없어지고, 전제는 "출발 노드에 항목이 생긴다"로 줄어듦(노드 사이는 DR-8로 확인, 같은 노드·외부는 V1·V12). 후보 키는 교차 확인용으로 남김. 사람 확정 필요 | ADR D2, V2b, 승인할 항목 2 |

교훈

- 검증 표의 ✅는 "통과 기준을 실제로 만족함"에만 쓴다. 전제나 일부 확인은 ⏳ 또는 (부분)으로 적는다.
- 제안 문서(KEP)는 동작의 증거로 쓰지 않는다. 런타임 동작은 이 클러스터에서 확인한다.
- 미확인 전제에 기대는 규칙은 보정보다 전제를 줄이는 쪽(출발 노드 규칙)을 먼저 찾는다.

## 10. 출발 노드 정책 보완 검증 (2026-11-11)

사람이 DR-39의 출발 노드 규칙을 기본 중복 제거 정책으로 채택할 것을 권고하고, 분류 조건 3개와 남는 위험을 제시했다. AI가 각 항목의 타당성을 확인하고 ADR D2에 반영했다. 기록 상태는 "채택 권고, 전제 검증 대기(V1·V12)"이며 ADR은 `Proposed`다.

| ID | 사람 제안 | 검증 | 결과 | 반영 위치 |
|---|---|---|---|---|
| DR-40 | Pod 출발 연결은 출발지 Pod IP가 그 노드 Pod 대역인 항목만 사용 | 실측 DR-8·DR-9와 맞음: master-2의 frontend 항목은 남고 master-1의 같은 연결 항목은 버려짐. 노드 사이 tuple 일치에 기대지 않음 | 타당. 분류 1순위로 둠 | ADR D2 1번 |
| DR-41 | 외부 진입은 실제 NodePort 서비스 포트로 들어온 항목만. Hub가 NodePort·노드 주소 대조 | 타당. "목적지 = 노드 IP"만으로는 API 서버 6443, kubelet 10250, hostPort(traefik 80/443) 같은 노드 포트와 구분이 안 됨. 보완: 출발지가 클러스터 밖이어야 함을 함께 조건으로 둠. `externalTrafficPolicy`는 전달 방식(SNAT 여부)을 바꾸지만, 받은 노드 항목의 orig tuple에는 두 경우 모두 원래 클라이언트가 남을 것으로 봄(추론). 이 클러스터는 `frontend-external`의 ServiceLB가 Pending이라 NodePort 30349만 쓰임(기준선 #4) | 타당 + 출발지 조건 추가. LoadBalancer·Ingress 경로는 범위 밖으로 명시. 정책 값은 V12 (a) | ADR D2 2번, V12 |
| DR-42 | Pod의 NodePort 호출은 Pod 출발로 분류하고 외부 규칙은 외부 출발지에만 | 타당. 우선순위가 없으면 같은 연결이 Pod 출발·외부 진입 양쪽에 걸려 이중 Edge가 됨. 보완 1: 다른 노드 IP:NodePort를 부르면 출발 노드에서는 DNAT 전이라 백엔드가 안 보일 것으로 봄(추론) → `Pod → Service`(백엔드 미상)로 표시. 보완 2: 기존 D2의 `10.42.N.0` 출발 = 외부 진입 규칙은 받은 노드 항목과 같은 연결을 한 번 더 세게 되므로 Edge 생성에서 뺌 | 타당 + 두 가지 보완 | ADR D2 1번·3번, 외부 진입 표시, V12 (c) |
| DR-43 | 남는 위험: 출발 노드 항목이 없으면 누락. 보고서에 명시 | 타당. 추가로 출발 노드의 수집기가 멈춘 경우도 같은 누락이 생김. 이를 Edge `IDLE`(트래픽 없음)과 구분하지 않으면 화면이 "통신 없음"으로 오해됨 | 타당 + "수집 중단" 표시 추가 | ADR D2 남는 위험, Consequences |
| DR-44 | "채택 권고, 전제 검증 대기"로 기록 | 타당. 전제(출발 노드에 항목이 생김)는 노드 사이 Pod 호출만 실측됨 | 그대로 기록. V1·V12 통과 후 사람이 확정 | ADR D2, 승인할 항목 2 |

## 11. 실측 5차 반영과 검토 (2026-11-11)

다른 AI 세션이 실행하고 사람이 전달한 결과다. 이 세션은 결과를 반영·검토만 했고 클러스터에 접근하지 않았다.

### 11.1 결과 (관찰)

```text
# V14: 공통 hostNetwork, drop ALL + add NET_ADMIN, allowPrivilegeEscalation false,
#      readOnlyRootFilesystem, seccomp RuntimeDefault, 토큰 미마운트, netshoot, conntrack -L -p tcp
adr011-v14-root     (runAsUser 0)                       Completed  master-3  "203 flow entries have been shown."
adr011-v14-nonroot  (runAsUser 65532, runAsNonRoot)     Error      master-2  "must be root or get CAP_NET_ADMIN capability"

# V12: Mac → master-1 NodePort 30349, HTTP 200
master-1  orig 192.168.64.1:49001 -> 192.168.64.11:30349   reply 10.42.1.26:8080 -> 10.42.0.0:49272
master-2  orig 10.42.0.0:49272   -> 10.42.1.26:8080       reply 10.42.1.26:8080 -> 10.42.0.0:49272

# V1: master-3에서 checkoutservice의 같은 노드 호출 흐름 확인 안 됨(주문 트래픽 없이 조회)
```

### 11.2 해석과 상태

| 항목 | 상태 | 해석 | 확대 해석 금지 |
|---|---|---|---|
| V14 | ⏳ 관찰만 | 사실: UID 0 + `NET_ADMIN`(나머지 제거) Pod는 덤프 성공, 시험한 비루트 Pod는 conntrack 명령 실패. `CapEff`를 기록하지 않아 비루트 Pod에서 `NET_ADMIN`이 유효 권한으로 적용됐는지 모름 | root 필수라고 결론 내리지 않음. 다른 Kubernetes·런타임에 일반화하지 않음 |
| V12 | ✅ (부분) 시험한 NodePort 사례 1건 | 받은 노드 orig tuple에 외부 클라이언트 주소가 남음(출발 노드 정책의 외부 진입 규칙 근거). 두 노드 reply tuple이 같음. SNAT로 출발지 포트도 바뀜 | 모든 경로에서 reply tuple이 같다는 뜻이 아님. (a)·(c) 미시험 |
| V1 | ⏳ 미확인 | 조회 시점에 같은 노드 호출 트래픽이 없었음 | 통과로 처리하지 않음 |

### 11.3 쟁점별 기록

| ID | 대상 | 발견 | 근거 | 결론 | 반영 위치 |
|---|---|---|---|---|---|
| DR-45 | D5 실행 UID | 시험한 비루트 Pod 실패, UID 0 Pod 성공. 처음 반영본(이 세션)은 "UID 0 확정"으로 적었으나 사람이 과하다고 지적: `CapEff` 미기록이라 비루트에서 권한이 실제로 적용됐는지 모름 | V14, 사람 검토 | **실행 UID는 미결**(잠정 후보 0). UID 0 조건에서 `NET_ADMIN` 외 Capability가 필요 없다는 점만 관찰로 기록. 같은 노드·실제 이미지·`CapEff`·RO rootfs 재시험 후 결정 | ADR D0 보안, D5, Security, V14 |
| DR-46 | 잔여 위험 표현 | 전달 보고서는 위험을 "노드 conntrack 흐름을 읽을 수 있음"으로 적었으나, `NET_ADMIN`은 읽기 권한이 아님 | D5 잔여 위험, 사람 검토(강화 요청) | 서술 강화: `NET_ADMIN`은 노드 네트워크 설정 변경 권한(규칙·라우팅·인터페이스·conntrack), 결과는 노드 전체 네트워크 장애·경로 변경·정책 우회. UID 0을 쓰게 되면 user namespace를 못 쓰므로 컨테이너 root = 노드 root UID이고, 탈출 시 노드 root로 이어질 수 있음을 추가 | ADR D5 잔여 위험 |
| DR-47 | V14 시험 설계 | 두 Pod가 다른 노드(master-3·master-2)에서 실행됨. 노드 커널 패치 버전이 다름(`6.8.0-147` / `6.8.0-138`, 기준선). `CapEff`와 RO rootfs의 sysctl 읽기는 기록되지 않음 | 전달 결과, 기준선 | 현재 결과는 관찰 사실로만 남김. 재시험(사람 실행): 수집기 실제 이미지, 같은 노드(`nodeName` 고정), UID 0·비루트 각각 `id`·`CapEff`·`CapPrm`·`CapBnd`·덤프·RO rootfs sysctl 읽기 기록 | ADR V14 |
| DR-48 | D2 출발 노드 정책 1번 규칙 (사람 동의) | **규칙 결함 발견**: Pod 대역 소속으로 판정하면 `.0`(flannel)·`.1`(`cni0`) 주소가 Pod 대역 안에 있어 kubelet Probe·노드 프로세스 연결이 "Pod 출발"로 잘못 분류됨. 기존 3번 "그 밖" 제외는 1번보다 뒤라 효과가 없음 | V12의 `10.42.0.0` 출발지, DR-5의 `10.42.0.1` | 0번 "먼저 제외" 단계를 추가하고, 1번은 Hub Pod 캐시의 실제 Pod IP(hostNetwork 제외)로 판정. 예외·주소 변경 테스트를 V10에 추가(같은 서브넷 외부 클라이언트, hostNetwork Pod, Pod IP 재사용, 노드 주소 변경, Pod의 NodePort 호출) | ADR D2, V10 |
| DR-49 | D2 외부 진입 판정 (사람 동의) | 외부 클라이언트(Mac `192.168.64.1`)가 노드와 같은 서브넷에 있음. "노드 대역 밖"을 서브넷으로 판정하면 외부 진입을 놓침 | V12 | 노드 IP는 Node 객체 주소 목록으로 판정 | ADR D2 2번 |
| DR-50 | V1 확인 방법 | 기준선 배치상 같은 노드 호출은 checkout(master-3) → productcatalog·shipping·email뿐. 주문 트래픽이 있어야 생김 | 기준선 Pod 배치 | V1은 D6 트래픽 결정과 묶어 재시도 | ADR V1, D6 |
| DR-51 | **절차 (Playbook 준수)** | 전달 보고에 따르면 시험한 AI 세션이 노드 SSH(일회용 공개키를 원격 `authorized_keys`에 추가·제거)와 Pod 생성·삭제를 직접 했다. CLAUDE.md·Playbook은 AI의 노드 SSH, 클러스터·노드 변경, AI 전용 ServiceAccount 준비 전 직접 접근을 금지한다(§7, §7.4, §7.5) | 전달 보고 "정리 상태" | 결과는 기록하되 절차 위반으로 남긴다. **사람 결정(2026-11-11)**: 클러스터 시험은 사람이 실행하고 출력을 전달한다. AI의 노드 SSH를 허용하는 Playbook 개정은 하지 않는다 | 이 로그 |
| DR-52 | (새 발견) `default` Namespace의 PSA | `hostNetwork` + `NET_ADMIN` + `runAsUser: 0` Pod가 `default`에서 서버 측 dry-run과 실제 생성을 통과함. `default`(Online Boutique 위치)에 PSA `baseline` 이상이 강제되지 않는다는 뜻 | V14 생성 결과 | ADR-008(권한)과 Playbook §7.1 Namespace 정책 검토 항목으로 넘김(사람 동의). 주의: 수집기는 hostNetwork·`NET_ADMIN` 때문에 `restricted`·`baseline`과 충돌하므로 전용 Namespace에 격리하고 필요한 예외만 허용하는 정책을 따로 설계한다. `default`에 정책을 바로 적용할지는 Online Boutique 영향과 함께 ADR-008에서 정한다 | ADR-008 입력 |

## 12. D0·D6 사람 결정 (2026-11-17)

ADR-002·003·008 선택지 검토 중에 정해졌다. ADR 상태는 `Proposed` 그대로다.

| ID | 대상 | 내용 | 근거 | 결론 | 반영 위치 |
|---|---|---|---|---|---|
| DR-53 | D0 | 사람이 선택지 A를 택함 | 보너스 L1\~L3 방침, ADR-002 D7 보완(주문 구간 관측)에 실제 연결 관측이 필요 | 선택지 A. U-B는 확인하지 않음 | ADR D0, 승인 항목 0 |
| DR-54 | D6 | 사람이 `curl` 스크립트를 택함 | 이미지 빌드가 없고 실험·시연 때만 켤 수 있음. 홈 화면 구간은 Agent의 읽기 업무 호출(ADR-002 D1)이 계속 만듦 | `curl` 스크립트(둘러보기 + 장바구니 + 주문). 사람이 실행하는 실험 절차 | ADR D6, 승인 항목 5 |
| DR-55 | D2·D6 | (새 쟁점) Agent의 읽기 업무 호출이 만든 연결이 토폴로지에 섞임 | ADR-002 D1 | Observer Pod 출발 Edge는 "Observer 발"로 분리 표기. frontend 뒤쪽 연결은 사용자 트래픽과 구분되지 않음을 한계로 기록 | ADR D6 |

남은 것: 실행 UID(V14 재시험 — 수집기 실제 이미지가 생긴 뒤), V1(같은 노드 호출 — 주문 트래픽 스크립트로 재시도), V12 (a)(c), 수집기 추가 통제(ADR-008, 사람이 보류).

