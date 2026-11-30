# ADR-002: Probe 전략 — 종류, 대상, 출발지, 주기, E4 대응

- Status: Accepted (2026-11-17, Human)
- Date: 2026-11-17
- Deciders: Human (최종), AI (초안)
- Related: [ADR-001](ADR-001-observer-architecture.md) D3 (Accepted), [ADR-003](ADR-003-metrics-collection-path.md) D2 (Accepted), [ADR-004](ADR-004-k8s-api-access.md) D2·D3 (Accepted), [ADR-011](ADR-011-observed-communication.md) D3·D6 (Accepted), [cluster-baseline.md](../baseline/cluster-baseline.md) §2.3, [adr-002-review-log.md](../architecture/adr-002-review-log.md), 후속 ADR-005·006(판정 규칙)·ADR-008(권한)

## Context

과제 문서 §4는 "서비스 상태와 TCP/HTTP Probe 지연 또는 RTT, Timeout 등 통신 품질 측정"을 요구한다(기본 "서비스 상태 및 통신 성능 측정" 20점, "Agent" 25점의 서비스 상태). 구두 요구사항은 "프로세스는 살아 있지만 요청 처리 스레드가 무한루프에 빠져 먹통인 경우"의 판별을 요구한다. 실험 E2(서비스 중단)·E3(지연)·E4(서비스 간 차단)의 1차 신호가 Probe에서 나온다.

사실 (기준선 2026-11-09)

- 관측 대상은 앱 서비스 10개와 `redis-cart`다. replica는 모두 1개다.
- readinessProbe: gRPC 9개, frontend는 HTTP `/_healthz`(Cookie 헤더 포함), `redis-cart`는 TCP.
- Service 포트와 컨테이너 포트가 다른 것이 있다(emailservice 5000→8080, frontend 80→8080).
- CoreDNS는 replica 1개다. loadgenerator는 없다.

넘겨받은 것

- ADR-011 D3: Probe는 주 Agent가 보내고 결과를 "Agent 발 측정"으로 한정 표기한다. 호출자 netns가 아니므로 E4에서 실제 호출과 결과가 다를 수 있다.
- ADR-003 D2: 주 Agent는 hostNetwork·hostPID가 없다. Probe는 Agent Pod의 netns에서 나간다.
- ADR-004 D2: Probe 대상은 Hub가 Agent에 전달하고, 전달 형식과 대상 단위는 이 ADR에서 정한다.

사람이 정한 것 (2026-11-17)

- Probe 종류는 헬스 엔드포인트 + 업무 호출(frontend `GET /`)까지(C안). 조건: 부하가 작을 것 → 측정 후 허용으로 확정(V2).
- 출발지는 모든 Agent → 모든 대상(B안). 주기 5초·Timeout 2초(A안).
- E4는 읽기 업무 호출이 지나는 구간에서 차단 대상을 고른다(A안). 쓰기·결제 같은 중요 구간도 볼 방법을 검토했으나(D7), 과제 요구사항을 어길 소지가 있으면 채택하지 않는다.
- 읽기 업무 호출은 홈 화면만 한다(D8).

## Options

| 결정 | 검토한 대안 | 채택하지 않은 이유 |
|---|---|---|
| D1 종류 | TCP 연결만 | 앱이 멈춰도 커널이 연결을 받아 UP으로 보임. 무한루프 요구를 못 채움 |
| | 헬스 엔드포인트까지만 | 헬스 응답 경로가 살아 있으면 요청 처리 경로의 정지를 놓칠 수 있음 |
| | gRPC 업무 메서드 직접 호출 | 서비스마다 protobuf 정의가 필요. 일정에 과함 |
| D2 대상 | Pod IP마다 | Pod 목록이 조회·전달 지연(각 최대 5초)만큼 낡음. replica가 1개인 지금은 이득이 없음 |
| | 정적 대상 목록(설정 파일) | 서비스가 바뀌면 목록을 고쳐야 함. 보너스 L3의 "정적 목록 없이"와 방향이 어긋남 |
| D3 출발지 | Hub 한 곳 | 관측 지점이 하나라 대상 장애와 경로 문제를 구분 못 함 |
| | 같은 노드 Agent만 | 노드 간 경로를 못 봄 |
| D4 주기 | 1초 | 데이터 5배. 5초로 탐지 지연 목표(DOWN 15초)를 맞출 수 있음 |
| D5 E4 | 호출자 Pod netns에 들어가 Probe | hostPID와 노드 root에 준하는 권한 필요. ADR-003 D2(`restricted` 가능)를 뒤집음. 대상 네트워크 안에서 소켓을 여는 것이라 무수정 경계도 애매 |
| | 대상으로 들어오는 모든 연결 차단 | "특정 서비스 간 차단"이 아니라 서비스 장애와 같아짐 |

## Decision

결정 (Accepted, 2026-11-17, Human)

### D1. Probe 종류

| 종류 | 대상 | 방법 | 기록 |
|---|---|---|---|
| 연결 | 모든 대상 | TCP 연결 | 연결 시간(RTT), 실패 종류(제한 시간·거부·재설정) |
| 헬스 | readinessProbe가 gRPC·HTTP인 대상 | gRPC Health Check / readinessProbe와 같은 HTTP 경로·헤더 | 응답 시간, 결과(`SERVING` 여부, HTTP 상태) |
| 업무(읽기) | frontend | `GET /` (고정 세션 쿠키) | 응답 시간, HTTP 상태 |

- 연결과 헬스는 **한 연결에서 함께 잰다.** 연결 시간과 응답 완료 시간을 따로 기록한다. 대상마다 연결을 두 번 열지 않는다.
- 매번 새 연결을 쓴다. 연결을 재사용하면 연결 시간(RTT)을 잴 수 없다.
- gRPC Health Check는 표준 라이브러리의 HTTP/2로 직접 구현한다(가능 여부는 가정, V1). 안 되면 gRPC 라이브러리 도입을 사람에게 묻는다.
- 헬스·업무 호출은 **읽기 전용**이다. 헬스는 kubelet이 이미 호출하는 엔드포인트이고, `GET /`는 사용자가 여는 홈 화면이다. 무수정 관찰 범위로 본다는 것은 사람 결정이다(2026-11-17).
- 세 종류의 결과를 합쳐 읽는 방법(예: 연결 성공 + 헬스 실패 = 응답 불능 후보)은 ADR-006에서 정한다.
- 한계: 요청 처리 경로의 정지는 업무 호출이 지나는 경로에서만 잡힌다. 그 밖의 서비스는 헬스까지만 본다.

### D2. 대상과 방식 결정

- 대상은 **Service 주소(ClusterIP:port)**다. DNS 이름을 쓰지 않는다(CoreDNS 장애와 분리).
- 대상 목록은 Hub가 만든다. 관측 대상 Namespace(설정값)의 Service 중 selector가 있고 ClusterIP가 있는 것. 서비스 이름을 설정에 나열하지 않는다.
- selector와 targetPort가 같은 Service가 여럿이면 **하나의 대상으로 묶고** type `ClusterIP`인 Service를 대표로 쓴다(예: `frontend`와 `frontend-external`). targetPort가 이름이면 Pod의 컨테이너 포트 번호로 바꿔 비교한다. 묶인 Service 이름은 대상 항목에 함께 남긴다. 같은 Pod 집합에 Incident가 두 번 열리지 않게 하기 위해서다(2026-11-20 개정).
- Probe 방식은 그 Service 뒤 Pod의 readinessProbe 정의에서 고른다(gRPC → gRPC Health, HTTP → 같은 경로·헤더, TCP 또는 정의 없음 → 연결만). Probe 포트는 readinessProbe 포트와 `targetPort`가 같은 Service 포트로 맞춘다.
- 이를 위해 ADR-004 D3의 `pods` 필드에 `readinessProbe`를 추가한다(같은 PR).
- 대상 목록 항목에는 Pod 목록(UID·IP) 자리를 둔다. **Pod별 Probe는 replica가 2개 이상인 Service에서만 보조로 쓴다**(지금은 해당 없음). 상태 판정은 Service 주소 결과로 한다.
  - Pod는 UID로 식별한다(IP는 재사용될 수 있음).
  - 목록에 넣는 기준은 "존재"(삭제 중이 아니고 IP가 있음)다. Ready 여부로 빼지 않는다. Ready가 아닌 Pod를 빼면 응답 불능 Pod의 실패 기록이 사라진다.
  - Hub 목록에 없는 Pod에 대한 결과는 버리지 않고 이력에만 저장하고, 상태 전이에 쓰지 않는다(ADR-001 D3의 늦은 배치와 같은 취급).

### D3. 출발지

- 모든 Agent가 모든 대상에 Probe를 보낸다(대상 11개 기준 주기당 33회 + 업무 호출 3회).
- Agent Pod의 netns에서 나간다. 결과에는 출발 Agent(노드)를 붙이고 "Agent 발 측정"으로 표기한다.
- 세 관측 지점의 결과를 합치는 규칙(전부 실패 = 대상 장애, 일부 실패 = 노드·경로 문제, Unreachable/Suspected)과 같은 시점으로 묶는 기준은 ADR-005·006에서 정한다.

### D4. 주기와 제한 시간

- 주기 5초, 연결·헬스 제한 시간 2초. 업무 호출 제한 시간은 4초(제안)이고, 직전 호출이 끝나지 않았으면 건너뛴다.
- Agent마다 시작 시점을 다르게 해 세 Agent의 Probe가 같은 순간에 몰리지 않게 한다.
- 시간은 Agent의 단조 시계로 잰다. 노드 간 시계 비교가 들어가지 않는다.

### D5. 대상 목록 전달

- Hub는 배치 수신의 성공 응답 본문에 대상 목록의 버전을 싣고, Agent가 가진 버전과 다를 때만 목록 전체를 싣는다. Hub가 Agent로 접속하지 않는다(ADR-004 D2).
- Agent는 마지막 목록을 계속 쓴다. 한 번도 받지 못했으면 Probe를 하지 않고 그 사실을 보고한다.

### D6. E4(서비스 간 차단)

- Agent 발 Probe는 "A→B만 차단"을 보지 못한다(ADR-011 D3). E4의 차단 구간은 **읽기 업무 호출이 실제로 지나는 구간**에서 고른다(예: frontend → productcatalogservice). 그 구간이 막히면 `GET /`가 실패한다.
- 어느 구간인지는 업무 호출 실패 + 각 서비스 헬스 정상 + 실제 연결 관측(ADR-011, 선택지 A로 결정)을 합쳐 "관련 서비스"로 표시한다. 원인을 단정하지 못하면 Suspected로 둔다(과제 문서 §10).
- 주문(checkout) 쪽 구간과 추천·배송(견적) 구간은 홈 화면 호출이 지나지 않는다. 이 구간의 차단은 탐지하지 못하며 한계로 보고한다(D7·D8).

### D7. 합성 주문(쓰기): 하지 않는다

사람 의견(2026-11-17): 쓰기·결제 같은 중요 구간도 봐야 하지 않나. 다만 과제 요구사항을 어기는 것이라면 채택할 수 없다.

요구사항과의 관계

- 과제 문서 §7이 금지하는 것은 "대상 애플리케이션의 소스코드 수정"이다. 합성 주문은 소스·매니페스트를 바꾸지 않으므로 **문서 문구상 위반은 아니다.**
- 구두 버전은 "서비스에 아무런 짓도 안 함", "제3자 관점"이라고 한다. 주문은 클라이언트 요청이지만 대상의 데이터(장바구니·주문 처리)를 바꾸므로, 이 문구에 어긋난다고 해석될 여지가 있다.
- 읽기 Probe(연결·헬스·`GET /`)는 과제가 직접 요구하는 "TCP/HTTP Probe"에 해당해 이 문제가 없다.
- 얻는 것(주문 쪽 구간의 탐지)에 비해 해석 위험이 크다고 보고 **a를 권장한다.** 교수자에게 확인해 허용된다면 b를 다시 검토한다.

| 안 | 내용 | 장점 | 단점 / 위험 |
|---|---|---|---|
| **a. 하지 않음 (권장)** | 주문 구간은 헬스 Probe만 | 대상 상태를 바꾸지 않음 | frontend → checkout, checkout → 결제·이메일·배송·장바구니·통화·상품 구간의 실패를 못 봄 |
| b. Agent가 낮은 빈도로 합성 주문 | 고정 합성 세션으로 장바구니 담기 → 주문. Agent당 60초 주기(제안), 설정으로 끌 수 있음 | Observer가 주문 성공·실패와 응답 시간을 직접 봄. 주문 구간 E4를 탐지. ADR-011의 Edge도 생김 | **대상의 상태를 바꾸는 호출**이다(합성 세션의 장바구니, 서비스 로그). 구두 요구사항에 어긋난다고 해석될 여지. 부하 추가 |
| c. 사람이 실험 중 주문 요청 스크립트 실행 | Observer는 주문하지 않음 | Observer는 읽기만 함 | Observer가 주문 결과를 보지 못함. 실제 연결 관측(ADR-011)에만 의존하고, 차단된 시도가 관측에 남는지는 미확인(ADR-011 V7) |

- Online Boutique의 결제·이메일은 데모용 모의 구현이라 외부로 나가는 효과가 없는 것으로 알고 있다(upstream 설명 기준, 이 클러스터에서 미확인 — V6).
- 실험 중 사람이 주문 요청을 보내는 것(c)은 Observer의 동작이 아니라 실험 절차다. 필요하면 ADR-011 D6(트래픽 수단)에서 정한다.

보완 (Observer는 쓰지 않고 주문 구간을 보는 방법, 사람 요청 2026-11-17)

- **사용자 트래픽 + 실제 연결 관측**: 주문을 포함한 트래픽을 Observer가 아닌 쪽(사람이 실행하는 스크립트, 또는 upstream loadgenerator)이 만들고, Observer는 그 연결을 conntrack으로 관측만 한다(ADR-011 선택지 A, D6). 주문 구간의 Edge 존재와 마지막 관측 시각을 볼 수 있다.
- 한계: 주문의 성공·실패와 응답 시간은 Observer가 알 수 없다. 차단된 시도가 관측에 남는지는 차단 위치에 달려 있고 미확인이다(ADR-011 V7). 차단 전에 열린 장기 연결은 유지될 수 있다(Playbook §8.3).
- **헬스 Probe 3지점**: 결제·이메일 서비스 자체의 중단·응답 불능은 헬스 Probe로 잡는다. 못 잡는 것은 "서비스는 정상인데 그 구간만 막힌 경우"다.
- ADR-011 D0(선택지 A)·D6(`curl` 스크립트)이 2026-11-17 사람 결정으로 정해져 이 보완을 쓸 수 있다. 주문 구간 Edge는 스크립트가 켜져 있는 동안에만 새로 관측된다.

### D8. 읽기 업무 호출의 범위: 홈만 (사람 결정 2026-11-17)

| 안 | 지나는 구간(upstream 구조 기준, 이 클러스터 미실측) | 부하 |
|---|---|---|
| **홈만 (채택)** | frontend → 상품·통화·장바구니·광고, 장바구니 → redis | 기준 |
| 홈 + 상품 화면 + 장바구니 화면 | 위 + frontend → 추천·배송(견적), 추천 → 상품 | 약 3배 |

## Consequences

- 서비스가 추가·삭제되면 대상이 자동으로 바뀐다. 설정에는 관측 대상 Namespace만 있다.
- 업무 호출은 대상에 실제 부하를 준다. 초당 0.6회로 2분간 측정한 결과 서비스별 CPU 증가는 최대 약 7m(limit의 2\~4%), 응답 시간 중앙값 23ms였다(V2, 1회 측정). 눈에 띄게 늘면 주기를 늘린다.
- 업무 호출이 만드는 트래픽은 ADR-011의 Edge 관측에도 쓰인다. 다만 Observer가 만든 트래픽이므로 "합성"임을 구분해 표기해야 한다(ADR-011 D6에서 다룸).
- E3에서 지연이 Agent와 대상 사이 경로에 걸리면 연결 시간이 늘어난다. 지연이 서비스 사이에만 걸리면 업무 호출 응답 시간으로만 보인다.
- 대상 Namespace에 NetworkPolicy가 걸리면(E4 주입) Agent의 Probe도 그 정책의 영향을 받을 수 있다. 주입 정책을 설계할 때 Agent 출발지를 허용할지 정한다(실험 절차).
- 되돌리기 비용: 낮음\~중간. 종류·주기는 설정, 대상 단위 변경은 대상 목록 형식에 자리를 둬서 낮음.

## Security & Permission Impact

- 주 Agent의 권한은 늘지 않는다(ADR-003 D2 그대로). Probe는 인증 정보 없이 보낸다.
- Hub가 읽는 Pod 필드에 `readinessProbe`가 추가된다(ADR-004 D3).
- 헬스·`GET /`는 읽기 호출이다. 대상의 상태를 바꾸는 호출(합성 주문)은 하지 않는다(D7).
- 호출자 netns 진입(hostPID 등)은 쓰지 않는다.

## Verification

상태: ⏳ = 아직 확인하지 않음. V1·V4는 Agent 발이 아니라 임시 Pod 발 측정이다(Agent 배선은 TASK-012).

| # | 검증 | 방법 | 통과 기준 | 상태 |
|---|---|---|---|---|
| V1 | gRPC Health 직접 구현 | 개발 Task에서 표준 라이브러리 HTTP/2로 Online Boutique gRPC 서비스 1개 호출 | `SERVING` 응답 수신. 실패 시 사람에게 라이브러리 도입을 물음 | ✅ 2026-11-21(TASK-006 AC4, 사람 실행): `online-boutique/productcatalogservice` `10.43.221.117:3550`에서 `connect ok 1.839ms`, `health ok 2.479ms`. `net/http`의 cleartext HTTP/2만으로 `SERVING` 수신. 대상 readinessProbe가 `service: ""`(전체 서버 헬스)인 것도 확인. **`google.golang.org/grpc` 도입 불필요**(TASK-006 Q1 종결) |
| V2 | 업무 호출 부하 | 사람, 스크립트(`adr-002-load-check.sh`): 초당 0.6회 `GET /`를 2분간 보내고 전·중·후 `kubectl top pods` 비교 | 증가량을 기록. 허용 여부는 사람이 판단 | ✅ 측정(2026-11-17, review-log §6): 서비스별 CPU 증가 최대 약 7m. **사람 판단: 허용, 5초 주기 유지**(2026-11-17). 구현 뒤 Agent 출발로 다시 잰다. **재측정(2026-11-22, TASK-012 `business`)**: Agent 3개가 5초마다 호출해 초당 0.6회(이전 측정과 같은 호출률). 117건 전부 성공, p50 / p95 / max는 master-1 29.5 / 142.9 / 325.8 ms, master-2 30.3 / 129.1 / 159.7 ms, master-3 41.5 / 244.4 / 1394.7 ms(1건). `kubectl top`의 frontend 9m(limit 200m의 4.5%)으로 이전 최대 증가량 약 7m과 같은 수준. p50이 이전(23ms, 워크스테이션 출발)보다 높은 것은 Agent 출발이 노드 간 경로를 지나기 때문으로 본다. **허용, 5초 주기 유지**(2026-11-22, 사람 지시 "과제 요건에 맞춰 진행"에 따라 이전 판단의 조건 충족으로 정리). master-3의 1394.7ms는 원인 미확인이며 E1\~E3에서 반복되면 다시 본다 |
| V3 | 방식 자동 결정 | Hub 진단 API의 대상 목록을 기준선 §2.3 표와 대조 | 11개 대상의 방식·포트가 일치. `frontend-external`은 `frontend`에 묶여 따로 나오지 않음 | ✅ 2026-11-22(TASK-012 `targets`, 사람 실행): Hub `/diag` 대상 11개(앱 10 + redis-cart)의 방식·ClusterIP·포트가 기준선 §2.3과 일치. gRPC 9개, HTTP 1개(frontend), TCP 1개(redis-cart). `frontend-external`은 `frontend`에 묶여 따로 나오지 않음. 대상별 Pod 목록도 selector가 고르는 Pod와 일치 |
| V4 | 응답 불능 구분 | 사람: 대상 컨테이너의 프로세스를 정지(SIGSTOP) | 연결은 성공, 헬스는 제한 시간 초과로 기록 | ✅ 2026-11-21(TASK-006 AC5, 사람 실행): 대상이 뜬 노드에서 `crictl`로 찾은 호스트 PID에 `SIGSTOP`. 40바퀴 중 6바퀴가 `connect ok`(≤1.65ms) + `health timeout`(1998.5\~2001.2ms), `SIGCONT` 뒤 `health ok 660.5ms`로 회복. `connect/refused` 0건 — endpoint 제거 창(`failureThreshold 3 × periodSeconds 10` = 30초) 안이었다. 그 창을 넘기면 결과가 `connect/refused`가 되어 서비스 장애와 구분되지 않는다 |
| V5 | E2·E3·E4 | 실험(사람) | 탐지 지연 목표 이내. E4는 차단 구간이 "관련 서비스"로 표시 | ⏳ |
| V6 | 합성 호출의 부작용 | 사람: 합성 호출 전후 `redis-cart` 키 수, 결제·이메일 서비스 로그 | 읽기 호출은 키 수 증가 없음 | ⏳ |
| V7 | 자원 | 부하 상태에서 Agent 메모리 | 64Mi 이내 | ⏳ |

## 승인할 항목

1. D1: 연결 + 헬스 + 읽기 업무 호출 (사람 결정 2026-11-17. 부하 조건은 V2 측정 뒤 허용으로 확정)
2. D2: Service 주소 기준, readinessProbe로 방식 자동 결정, Pod 목록 자리와 취급 규칙 (AI 권장 — 사람 확인 필요)
3. D3·D4: 모든 Agent → 모든 대상, 5초·2초 (사람 결정 2026-11-17). 업무 호출 4초는 제안값
4. D5: 대상 목록을 배치 응답에 실어 전달
5. D6: E4 차단 구간 선택 방식 (사람 결정 2026-11-17)
6. D7: 합성 주문을 하지 않음 (AI 권장. 사람 조건: 요구사항 위반 소지가 있으면 채택 불가. 교수자 확인 시 재검토)
7. D8: 읽기 업무 호출은 홈만 (사람 결정 2026-11-17)

## 교차 검증 질문

1. 과제의 "TCP/HTTP Probe 지연 또는 RTT, Timeout"과 구두 요구(무한루프) 중 이 설계가 못 채우는 것은? 결제·이메일 서비스 내부가 멈추면 무엇으로 보이는가?
2. 3노드에서 Agent 3개가 5초마다 보내는 Probe와 업무 호출이 E1(CPU 과부하) 기준선을 흐리지 않는가?
3. 더 단순한 대안은? (업무 호출 없이 헬스만으로 충분한가? Pod 목록 자리는 지금 필요한가?)
4. 확인되지 않았는데 사실처럼 쓴 주장은? (홈 화면이 호출하는 서비스 목록, 표준 라이브러리로 gRPC 호출이 된다는 가정, 결제·이메일이 모의 구현이라는 점)

## 변경 이력

| 날짜 | 변경 | 근거 |
|---|---|---|
| 2026-11-20 | D2: selector·targetPort가 같은 Service는 하나의 대상으로 묶고 ClusterIP 타입을 대표로 씀. V3 통과 기준에 반영 | 원래 규칙이면 `frontend-external`도 대상이 되어 12개가 되고, frontend 장애 1건에 가용성 Incident가 2건 열린다(검토 [3]) |
| 2026-11-20 | D6·D7: ADR-011 결정 전 조건문("선택지 A라면", "결정 전에는")을 결정 후 표현으로 정리 | ADR-011 D0·D6 사람 결정(2026-11-17). 결정 내용은 바뀌지 않음(검토 [16]) |
| 2026-11-20 | (내용 변경 없음) D4 주기를 구현할 때의 조건(고정 주기, 대상 동시 Probe, 업무 호출이 연결·헬스 결과 전송을 막지 않음)은 ADR-006 D1이 판정 전제로 정한다 | 탐지 지연 목표를 규칙상 맞추기 위함(검토 [4]) |
| 2026-11-21 | (결정 변경 없음) V1·V4를 ⏳ → ✅로 기입하고 측정값을 적었다. 검증 결과 기입이며 D1\~D8은 바꾸지 않았다 | TASK-006 AC4·AC5를 사람이 실행해 통과([PR #55](https://github.com/leeon3345/k3s-ha-observer/pull/55)의 Task 문서 Evidence 절에 전체 출력) |

- 상태(`Accepted (2026-11-17, Human)`)는 바꾸지 않는다. D2 개정은 내용 변경이고, 나머지는 표기 정리다.
- 검토 기록: [adr-review-2026-11-20.md](../architecture/adr-review-2026-11-20.md). 사람이 권고를 일괄 채택했다(2026-11-20).

## References

- gRPC Health Checking Protocol: https://github.com/grpc/grpc/blob/master/doc/health-checking.md
- Kubernetes Probe 정의(gRPC·HTTP·TCP): https://kubernetes.io/docs/concepts/configuration/liveness-readiness-startup-probes/
- Online Boutique 구조: https://github.com/GoogleCloudPlatform/microservices-demo/blob/main/README.md

출처 확인 범위: 위 문서 본문은 이 세션에서 직접 열지 못했다. Online Boutique의 호출 관계와 홈 화면의 뒤쪽 호출 수는 upstream 구조에 대한 기억과 ADR-011 실측(홈·상품 화면 요청 시 Edge 5개)에 근거한 것이며, V2·V3으로 확인하기 전까지 가정이다.
