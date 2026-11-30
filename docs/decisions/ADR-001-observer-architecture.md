# ADR-001: Observer 전체 아키텍처 — 컴포넌트 분해, 실행 단위, 데이터 흐름, Hub 배치

- Status: Accepted (2026-11-10, Human)
- Date: 2026-11-10
- Deciders: Human (최종), AI (초안)
- Related: [requirements-analysis.md](../architecture/requirements-analysis.md), [cluster-baseline.md](../baseline/cluster-baseline.md), [adr-001-review-log.md](../architecture/adr-001-review-log.md), 후속 ADR-002\~010

## Context

과제는 노드별 Monitoring Agent → Central Metrics Collector → Detection Engine → One-Screen Dashboard 구성을 요구한다.
이 ADR은 그 구성의 실행 단위, 데이터 흐름 방향, 중앙 컴포넌트(Hub)의 배치와 장애 대응을 정한다. 이후 ADR(Probe, 수집 경로, 저장소, RBAC)은 이 결정을 전제로 한다.

제약

- VM 3대(vCPU 3, 메모리 2956Mi, swap 활성), ARM64. 3대 모두 `control-plane,etcd`, Taint 없음.
- 약 3주 일정, 1인 개발 + AI 보조.
- Playbook §2(직접 구현, 대상 무수정), §7.7(최소 권한).

기준선에서 확인한 사실 (2026-11-09, [cluster-baseline.md](../baseline/cluster-baseline.md))

- Online Boutique는 `default` Namespace에 있다.
- 관측 대상: 앱 서비스 10개(adservice, cartservice, checkoutservice, currencyservice, emailservice, frontend, paymentservice, productcatalogservice, recommendationservice, shippingservice)와 의존 구성요소 `redis-cart`. upstream 문서도 10/11 표현이 섞여 있으므로 개수 대신 이름과 분류로 관리한다.
- loadgenerator는 배포되어 있지 않다. 실제 사용자 트래픽이 없다.
- CoreDNS는 replica 1개이며 master-2에 있다.
- 메모리 여유: master-3(약 2.0Gi 가용, swap 0) > master-2 > master-1(swap 사용 증가). loadgenerator가 없는 상태의 스냅샷이다.

이 ADR이 결정하지 않는 것: Agent 권한(ADR-008), Probe 방식과 출발지(ADR-002), 메트릭 수집 경로(ADR-003), K8s API 사용 방식(ADR-004), Heartbeat 판정 규칙(ADR-005), 탐지 규칙(ADR-006), 저장소와 내구성(ADR-007), 이미지 배포(ADR-010).

## Options

| 결정 | 검토한 대안 | 채택하지 않은 이유 |
|---|---|---|
| D1 중앙 구성 | Collector·Engine·Dashboard 별도 Deployment | 통신·인증·NetworkPolicy 규칙과 메모리가 늘고, 3주 일정에 과함 |
| | 중앙 없이 Agent 간 분산 탐지(gossip) | 분산 합의·중복 억제 부담. 과제의 Central Collector 구성과 다름 |
| | Hub 2 replica Active-Standby | 상태 복제나 이중 수신 필요. 메모리 2배 |
| D2 실행 단위 | 단일 바이너리 + 서브커맨드 | 코드 경계가 흐려짐 |
| | 바이너리 2개, 이미지 2개 | 배포 대상이 2배 |
| D3 전송 | Hub가 Agent를 Pull | Hub가 Agent 위치를 알아야 하고, Hub→노드 방향 통신 허용 필요 |
| | gRPC 양방향 스트림 / WebSocket | 재연결·역압 구현 부담, protobuf 도구 체인 추가 |
| D4 배치 | 기본 스케줄링·기본 toleration(300초) | 노드 장애 시 약 5분 이상 관측 불능 |
| | `nodeSelector`로 고정 | 고정 노드 장애 시 재스케줄 불가 |

## Decision

결정 (Accepted, 2026-11-10)

| | 결정 | 근거 | 트레이드오프 |
|---|---|---|---|
| D1 | Hub = Deployment 1 / Pod 1 / 프로세스 1. 내부 패키지 `collector`·`engine`·`api` 분리. `log/slog` 구조화 로그(`component` 필드) | 자원·일정 제약. 내부 호출로 컴포넌트 간 통신 실패 모드 제거 | 패키지 경계는 장애 격리가 아님. Hub = 단일 장애점 |
| D2 | `cmd/agent`·`cmd/hub` 두 바이너리, 공통 코드는 `internal/`, 단일 Dockerfile·단일 이미지, Manifest `command`로 선택 | 배포 대상 최소화. Agent DaemonSet이 모든 노드에 같은 이미지를 캐시하므로 Hub 재스케줄 시 Pull 시간이 줄어듦(같은 digest, `IfNotPresent` 조건) | 이미지에 미사용 바이너리 포함. 롤링 업데이트 중 Agent/Hub 버전 공존 |
| D3 | Agent → Hub HTTP POST(JSON) 5초 배치. Agent 메모리 Ring Buffer(용량은 설정값, 기본 12개 ≈ 60초), sender 1개 FIFO, Hub의 성공 응답 후에만 Ack | 전송 자체가 Heartbeat. Hub가 Agent를 탐색할 필요 없음. curl로 재현 가능 | 버퍼 시간을 넘는 Hub 장애, Agent 재시작, 꺼진 노드의 수집 공백은 유실 |
| D4 | Hub에 `node.kubernetes.io/not-ready`·`unreachable` NoExecute toleration 30초. master-3 soft node affinity(임시). 부하 측정 후 Guaranteed QoS. PriorityClass 미사용 | 기본 300초 대기 단축. master-3은 현재 기준선상 메모리 여유가 가장 큼 | 30초는 taint 적용 후 퇴거 대기일 뿐 장애 조치 시간 보장이 아님. 선호 노드와 자원 값은 부하 상태 측정 전 임시값 |

### D1. 오류·panic·종료 정책

원칙: **영구 거부는 원인을 아는 입력 오류에만 쓴다.** 원인을 모르는 panic을 입력 탓으로 돌려 배치를 폐기하지 않는다. 최상위 middleware는 panic 값을 보고 종류를 추측하지 않는다. 판별은 오류가 **어디서, 어떤 형태로** 나왔는지로 한다.

| 구분 | 판별 기준 | 처리 | 응답 |
|---|---|---|---|
| 알려진 입력 오류 | 디코딩·검증 코드가 `error`로 반환 (스키마 위반, 필수 필드 누락, 크기 초과, 미지원 버전) | 거부 사유·배치 키·카운터 기록 | 영구 거부(4xx). Agent는 폐기하고 카운트 |
| 일시적 실패 | `error`로 반환 (수신 큐 포화, 종료 진행 중) | 기록 | 재시도 가능(503) |
| 예상하지 못한 요청 panic | middleware에서 recover했고, 아래 fatal 표시가 없음 | 스택·배치 키·panic 카운터 기록. 대시보드에 관측자 오류로 표시. 프로세스 유지 | 500(재시도 가능). 배치를 폐기 처리하지 않음 |
| 공유 상태 임계 구역 panic | 임계 구역(저장소 commit, engine 상태 갱신) 자신의 defer guard가 fatal 표시를 남기고, 원인과 함께 root context를 취소한 뒤 panic을 다시 던짐. middleware는 fatal 표시만 확인 | 치명적 종료 절차 | 503 |
| 백그라운드 goroutine panic | recover 없음 | Go 기본 동작으로 프로세스 종료 → 컨테이너 재시작 | — |
| 감지된 치명적 오류 | 코드가 불변식 위반을 발견 | root context를 원인과 함께 취소 → 정상 종료와 같은 절차(제한 시간 있음) → 종료 코드 1 | 503 |
| 정상 종료 | SIGTERM | readiness 실패 → 수집 API 503 → `http.Server.Shutdown` → engine 정지 → 정리 → 종료 코드 0 | 503 |

경계에서 추가하는 동작

- `net/http`는 handler panic을 요청 단위로 복구하고, 서버 로그에 스택을 남긴 뒤 연결을 끊는다. 이때 Agent는 연결 오류로 보고 재시도한다.
- 우리 middleware는 복구 자체는 같게 두고, 다음을 더한다: (1) 배치 키를 포함한 구조화 로그, (2) panic 카운터, (3) 명시적 500 응답, (4) fatal 표시 확인.
- handler 안에서 `os.Exit`를 호출하지 않는다(defer 정리가 실행되지 않음).

전제

- 공유 상태 변경은 디코딩·검증이 끝난 뒤 **하나의 임계 구역에서만** 한다. 임계 구역 안에서는 디코딩이나 외부 호출을 하지 않고, Unlock은 `defer`로 둔다.
- 이 전제 덕분에 임계 구역 **밖**에서 난 요청 panic은 공유 상태를 바꾸지 않았다고 볼 수 있고, 프로세스를 유지해도 된다.
- 임계 구역 guard는 panic을 삼키지 않는다. fatal 표시 후 다시 던진다.

알려진 위험

- 같은 배치가 매번 panic을 일으키면 Agent FIFO가 그 배치에서 멈춘다. 유실을 숨기지 않는 대신 수집 정체가 생긴다. 정체는 관측자 오류(배치 키, 반복 횟수)로 드러나며, 사람이 원인을 고친다.
- 자동 격리(같은 키가 N회 panic하면 거부하고 유실로 기록)는 이번 범위에 넣지 않는다. 필요하면 별도로 결정한다.

헬스 판정

- readiness: 수집 요청을 받을 수 있는가. engine 준비 상태와 묶지 않는다. 묶으면 Agent가 Push하지 못해 유실이 커진다.
- liveness: engine 마지막 평가 시각 기준. 오탐 재시작은 메모리 상태 유실로 이어지므로 임계값은 넉넉하게 둔다. engine 지연은 재시작 전에 대시보드에 관측자 경고로 먼저 표시한다.

### D3. 전송·식별·순서 조건

- 식별자: `agent_id` = 노드 이름(downward API), `boot_id` = Agent 프로세스 시작마다 생성, `seq` = boot 안에서 증가.
- 시각: 샘플별 `observed_at`(원본 측정 시각, Agent 시계), 배치 `agent_time`, Hub `recv_time`을 모두 저장한다. 시계열은 `observed_at` 기준, Heartbeat 신선도는 `recv_time` 기준이다.
- 중복 판정과 상태 전이 순서를 분리한다.
  - 중복: `(agent_id, boot_id, seq)` 고유 키를 저장소 계층에서 원자적으로 판정한다. 키는 데이터와 같은 내구성 범위에 둔다.
  - 순서: `(agent_id, boot_id)`별 `lastAppliedSeq`. 그보다 늦게 도착한 배치는 이력에만 저장하고 현재 상태 전이에 쓰지 않는다.
  - 이유: 단일 sender여도 클라이언트 timeout 뒤 이전 요청이 Hub에서 늦게 처리되면 seq가 역순으로 도착할 수 있다. "마지막 seq 이하는 중복"이라는 워터마크만으로는 저장된 적 없는 배치를 버릴 수 있다.
- 응답 의미
  - `200 OK`: 저장소 `Append`가 새 배치를 저장했거나, 이미 있는 키(중복)임을 확인한 **뒤에만** 반환한다. 수신 큐에 넣은 것만으로는 반환하지 않는다. Agent는 200을 받았을 때만 Ack한다.
  - 메모리 저장소에서 200은 "현재 Hub 프로세스가 수락함"을 뜻한다. Hub 재시작 후에도 보존된다는 뜻이 아니다. 보존 범위는 ADR-007에서 정한다.
  - 영구 거부(4xx): D1 표의 알려진 입력 오류일 때만 쓴다. Agent는 폐기하고 카운터와 seq를 기록해 FIFO가 막히지 않게 한다.
  - 재시도 가능: 503, 500, timeout, 연결 실패. 항목을 남기고 제한된 backoff로 재시도한다.
  - 배치 분할 재전송은 하지 않는다. 대신 Agent가 큐에 넣기 전에 크기를 검사한다.
- 유실 집계: 확정 유실은 같은 boot 안에서 Hub가 확인한 seq 공백이다. Agent의 덮어쓰기·거부 카운터는 원인 추정용이다. 전송 중 덮어써진 뒤 성공한 항목 때문에 카운터는 실제 유실보다 클 수 있다.
- 공존: DaemonSet 업데이트 설정에 따라 한 노드에 boot가 잠시 둘 이상 있을 수 있다(기본 `maxSurge: 0`에서는 생기지 않는다). Hub는 이를 허용하고, 현재 상태는 가장 최근 boot 기준으로 판정한다.
- 스키마: 같은 버전 안에서는 필드 추가만 허용하고, 모르는 필드는 무시한다. 호환이 깨지는 변경은 버전을 올리고, Hub가 직전 버전을 함께 받는 기간을 둔다. 배포 순서는 Hub → Agent.
- Hub 주소와 DNS: CoreDNS가 단일 Pod라 DNS 장애가 Agent→Hub 전송을 끊을 수 있다. 기본은 Service DNS 이름과 keep-alive 연결 재사용이다. DNS 실패 시의 대체 경로는 구현 Task에서 고르되, 다음 후보와 조건을 따른다.
  - (a) Kubernetes가 주입하는 Service 환경변수: 같은 Namespace의 Service가 Pod보다 먼저 있어야 하고, Service를 다시 만들면 Pod 재시작 전까지 옛 주소가 남는다.
  - (b) Service의 `clusterIP` 명시 지정: 재생성해도 주소가 같지만 주소 충돌을 사람이 관리해야 한다.
  - 어떤 방식이든 DNS 원인의 전송 실패는 별도 원인으로 기록한다. CoreDNS 증설은 `kube-system` 변경이라 이 ADR 범위 밖이다.

### D4. 배치·QoS 조건

- master-3 선호는 현재 기준선(트래픽 없음)에 근거한 임시 선택이다. 트래픽 발생 수단을 갖춘 뒤 다시 측정해 확정한다.
- QoS: 1단계 Burstable로 배포해 부하 상태 사용량을 측정 → 2단계 측정값으로 requests = limits(Guaranteed). Guaranteed는 퇴거 면제가 아니며, CPU limit으로 throttling이 생길 수 있다. throttling이 탐지 지연에 미치는 영향은 실험 항목으로 측정한다.
- PriorityClass는 대상 Pod를 선점할 수 있어 쓰지 않는다. 필요하면 별도 결정한다.

```mermaid
flowchart LR
  subgraph N1[master-1]
    A1[Agent]
  end
  subgraph N2[master-2]
    A2[Agent]
    DNS[(CoreDNS x1)]
  end
  subgraph N3[master-3 · Hub 선호 · 임시]
    A3[Agent]
    subgraph HUB[Hub 프로세스]
      C[collector] --> E[engine] --> API[api / UI]
    end
  end
  A1 -- "POST 5s" --> C
  A2 -- "POST 5s" --> C
  A3 -- "POST 5s" --> C
  A1 & A2 & A3 -. "Hub 주소 해석" .-> DNS
  U[운영자 브라우저] --> API
```

## Consequences

- Hub 재시작: 메모리 저장소라면 Ack된 데이터는 Hub 재시작 뒤 복원되지 않는다. 살아남는 것은 Agent에 남아 있던 미Ack 데이터(버퍼 용량 이내)뿐이다. Incident 이력처럼 무엇이 재시작을 견뎌야 하는지는 ADR-007에서 정하며, ADR-007을 ADR-002보다 먼저 진행한다.
- 저장소 제약: 노드에 묶이는 볼륨(`local-path`)은 D4 재스케줄과 충돌한다. ADR-007은 메모리 저장 또는 노드 독립 저장소 중에서 고른다.
- 장애 조치 시간: 노드 상태 판정 + taint 적용 후 30초 + 재스케줄 + 기동·Ready + Agent backoff. 실측 전까지는 가정이다. 버퍼 용량(12 / 36 등)은 배치 크기와 실측 장애 조치 시간을 근거로 다시 정한다. Hub 노드가 꺼진 동안 그 노드의 Agent는 수집 자체를 못 하므로, 버퍼로 메울 수 없는 공백이 생긴다.
- E5 실험은 두 종류로 나눈다.
  - E5-a 전원 정지: 이전 Hub가 남지 않는다.
  - E5-b 네트워크 격리: 격리된 노드는 etcd Quorum을 잃지만 kubelet이 실행 중인 컨테이너를 유지할 수 있어, 이전 Hub와 대체 Hub가 동시에 실행될 가능성이 있다. 어느 Agent·접속이 어느 Hub로 가는지는 kube-proxy 모드와 격리 방법에 따라 달라지므로 실험으로 확인한다.
- E5 대상 선정: master-2를 중단하면 클러스터 DNS가 함께 중단된다. 이 영향을 분리하려면 기본 대상은 다른 노드가 낫다.
- K3s 가입 주소: master-2·3은 `--server https://192.168.64.11:6443`로 가입했다. K3s 문서상 디스크에 etcd 데이터가 있으면 데이터스토어 인자(`--server` 등)는 무시되므로, 일반 재시작에서 master-1 주소 의존은 없다. 재가입이나 데이터 복구 상황에서 master-1 주소에 의존할 수 있는지는 별도로 확인한다.
- 트래픽: 능동 Probe로 RTT를 재는 기본 기능에는 트래픽 발생기가 필요 없다. 보너스 L1/L3(관측 기반 토폴로지 발견)를 증명하려면 **반복 가능한 실제 트래픽을 만드는 수단**(loadgenerator 또는 다른 발생기, 테스트 요청)이 필요하다.
- Namespace: 관측 대상이 `default`에 있다는 사실만 기록한다. Playbook §7.1(`online-boutique` 가정)을 바꾸거나 앱을 옮기는 것은 이 ADR의 결과가 아니며, 보안·권한 정책 변경으로 따로 승인받는다.
- 위험: 예상하지 못한 요청 panic은 500으로 끝나 재시도되므로, 같은 배치가 반복해서 panic을 일으키면 해당 Agent의 전송이 정체된다. 유실을 숨기거나 Hub 재시작을 반복하는 대신, 정체를 관측자 오류로 드러낸다. 디코딩·검증 경로는 fuzz 테스트 대상으로 둔다.
- 되돌리기 비용: D1·D2 중간(패키지 경계 유지 시), D3 Pull 전환 중간, D4 낮음(Manifest 수정).

## Security & Permission Impact

- `observer-system` Namespace 필요 (생성·배포는 Playbook §7 Level 3, 사람).
- 인증 없는 수집 API는 클러스터 내부 아무 Pod가 가짜 메트릭을 넣을 수 있다. NetworkPolicy 제한 또는 Agent 토큰 검증 중 선택은 ADR-008에서 한다. Agent가 hostNetwork이면 출발지가 노드 IP가 된다는 점을 고려한다(Playbook §8.3).
- Dashboard 노출 범위는 ADR-009에서 정한다. 그전까지는 `kubectl port-forward` 또는 NodePort 내부 접근을 전제로 한다.
- 이 ADR 자체는 RBAC 동사·리소스를 추가하지 않는다.

## Verification

| 검증 | 방법 | 통과 기준 (제안) |
|---|---|---|
| 배치 | `kubectl get ds,deploy,pods -n observer-system -o wide` | Agent 3/3, Hub 1/1 Ready, Hub는 선호 노드 |
| 수신 | Hub 조회 API를 `curl` | Agent 3개, 최근 수신 2주기(10초) 이내 |
| 종단 지연 | `observed_at` → `recv_time` → UI 표시 | p95 10초 이내 |
| 자원 | 부하 상태에서 `kubectl top pod -n observer-system` 1시간 | Agent ≤ 64Mi, Hub ≤ 256Mi(제안). 측정값으로 QoS 값 결정 |
| 중복·순서 | 같은 배치 재전송, 늦은 배치 주입(테스트) | 중복은 성공 응답 + 1회 저장, 늦은 배치는 이력만 저장 |
| 입력 오류 | 스키마 위반·크기 초과 배치 전송(테스트) | 4xx 거부, Agent가 폐기·카운트, 이후 배치 정상 전송 |
| 요청 panic | 테스트 빌드에서 임계 구역 밖 handler panic 유도 | 500 응답, 프로세스 유지, 배치 키·카운터 기록, 배치는 폐기되지 않고 재시도됨 |
| 임계 구역 panic | 테스트 빌드에서 저장소 commit 중 panic 유도 | fatal 표시 → 종료 절차 → 종료 코드 1 → 재시작 |
| 백그라운드 panic | 테스트 빌드에서 engine 루프 panic 유도 | 프로세스 종료 → 재시작, 재시작 사유 기록 |
| Hub 재시작 | Hub Pod 삭제(사람) | 재시도 로그, 복귀 후 수신 재개, 유실 구간이 seq 공백으로 확인됨. **일부 확인(2026-11-22, TASK-012 사람 검증)**: 수신 재개와 Agent 재전송은 확인했다(새 Hub 시작 03:33:24Z, 첫 TokenReview 성공 5.3초 뒤, 그동안 `503` 0건, `late=3 resent=3`, Agent 3개 connected·`buffer_len` 0). 유실 구간의 seq 공백은 확인하지 못했다: 복귀 구간을 직접 재지 못했다(`after`를 삭제 몇 초 뒤에 실행) |
| 장애 조치 | E5-a Hub 노드 전원 정지(사람) | 노드 판정·퇴거·재스케줄·Ready·수신 재개 시각을 구간별로 기록 |
| DNS 영향 | CoreDNS 장애 상황(사람, 별도 실험) | Agent→Hub 전송이 대체 경로로 유지되거나, DNS 원인으로 구분 기록됨 |

## 승인 필요 항목

1. D1\~D4와 위 조건 전체.
2. 관측 대상: 앱 10개 + `redis-cart`(의존 구성요소).
3. Ring Buffer 용량을 설정값으로 두고 기본 12에서 시작, 실측 후 재검토.
4. 별도 결정으로 남기는 것: Playbook §7.1 Namespace 정책, 반복 가능한 트래픽 발생 수단.

## 변경 이력

| 날짜 | 변경 | 근거 |
|---|---|---|
| 2026-11-20 | D1·D3 영구 거부(4xx)의 예외: 인증 실패 `401`·`403`은 입력 오류가 아니므로 Agent가 폐기하지 않고, 토큰 파일을 다시 읽은 뒤 제한된 backoff로 재시도한다. `400`·`413`·`415` 등 알려진 입력 오류는 그대로 폐기한다 | ADR-008 D5(Hub 인증)와 맞춤. 토큰 교체 순간의 배치 유실을 막는다(검토 [23]) |
| 2026-11-20 | D3 DNS 대체 경로를 후보 (b) **Hub Service `clusterIP` 고정**으로 정한다. 주 Agent와 conntrack 수집기 모두 이 주소를 쓴다 | 후보 (a) Service 환경변수는 같은 Namespace에만 주입되어 `observer-net`의 수집기에 쓸 수 없다(검토 [9]). 값(`10.43.0.50`)과 세부는 ADR-005 D1 |
| 2026-11-20 | D3의 식별·중복·순서·boot 공존 규칙은 **송신 경로별**(주 Agent 배치 / conntrack 수집기 흐름)로 따로 적용한다 | 수집기도 노드 이름을 `agent_id`로 쓰므로, 한 상태에 섞이면 Heartbeat와 boot 교체가 꼬인다(검토 [1]). 세부는 ADR-005 D1·ADR-011 D1 |

- 상태(`Accepted (2026-11-10, Human)`)는 바꾸지 않는다. D1\~D4의 방향은 그대로이고, 후속 ADR이 정한 예외와 이 ADR이 넘긴 선택을 기록한 것이다.
- 검토 기록: [adr-review-2026-11-20.md](../architecture/adr-review-2026-11-20.md). 사람이 권고를 일괄 채택했다(2026-11-20).

## References

- K3s HA Embedded etcd: https://docs.k3s.io/datastore/ha-embedded
- Kubernetes Service 검색(환경변수, DNS): https://kubernetes.io/docs/concepts/services-networking/service/
- Go `net/http` (handler panic 처리): https://pkg.go.dev/net/http
- Go `os.Exit` (defer 미실행): https://pkg.go.dev/os#Exit
- Online Boutique: https://github.com/GoogleCloudPlatform/microservices-demo/blob/main/README.md
