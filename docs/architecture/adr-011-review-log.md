# ADR-011 설계 검토·트러블슈팅 기록

- 기간: 2026-11-10
- 대상: [ADR-011](../decisions/ADR-011-observed-communication.md) D1~D5 검토
- 범위: conntrack 기반 Edge 관측의 전제 확인(실측), 초안 가정 교정
- 목적: 보너스 L1~L3의 관측 원천이 실제 클러스터에서 동작하는지, 어떤 가정이 틀렸는지 기록한다. 보고서의 결과 분석·한계 서술 근거로 쓴다.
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
| 11-10 | 초안 (AI) | conntrack 주기 덤프안, 가정 A1~A6 포함 |
| 11-10 | 실측 1차 시도 (사람) | `kubectl debug`가 `ServiceUnavailable`로 실패. 이어진 명령이 노드 셸에서 실행되어 `sysctl`만 결과가 나오고 `conntrack`은 노드에 설치돼 있지 않아 실패 |
| 11-10 | 원인 확인 (사람) | `/readyz` etcd ok, 노드 3/3 Ready, APIService 이상 없음 → 일시적 API 서버 응답 불가로 판단. 재시도 |
| 11-10 | 실측 2차 (사람) | master-1에서 `netadmin` 디버그 Pod로 conntrack 조회 성공. `general` 프로필로 권한 거부 확인 |
| 11-10 | 반영 (AI) | 실측 결과로 ADR-011 D1·D2·D3·D5·Verification 수정. 틀린 가정 3건 교정(§3) |
| 11-10 | 실측 3차 시도 (사람) | master-2 디버그 Pod 안에서 `kubectl`을 실행하고(`not found`), 조회 명령은 master-2 노드 셸에서 실행해(conntrack 미설치) 결과 없음. master-1 조회는 명령이 끝난 뒤 터미널이 붙어 출력이 안 보임 |
| 11-10 | 절차 변경 (AI) | 대화형 셸 대신 `kubectl debug … -- sh -c "…"`로 실행하고 `kubectl logs`로 결과를 읽게 바꿈. 모든 명령을 master-1 VM 셸 한 곳에서 실행 |
| 11-10 | 실측 4차 (사람) | master-2(호출 쪽)·master-1(받는 쪽)에서 앱 Edge 확인(§3.1). V2·V2b·V4 확인, `10.42.N.0` 출발지 발견 |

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
| DR-11 | V4 짧은 연결 | 1초 간격 `curl` 연결이 `TIME_WAIT`로 다수 남음(남은 시간 19~114초) | 120초 동안 테이블에 남으므로 10초 덤프가 잡을 시간이 충분 | **확인(부분)**. "빠짐없이"는 요청 수와 항목 수를 맞추는 TASK 테스트로 | ADR-011 D1, V4 |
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
