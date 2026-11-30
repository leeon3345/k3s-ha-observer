# ADR-004: Kubernetes API 사용 — 조회 방식, 조회 주체, 조회 범위

- Status: Accepted (2026-11-17, Human)
- Date: 2026-11-14
- Deciders: Human (최종), AI (초안)
- Related: [ADR-001](ADR-001-observer-architecture.md) D1·D3 (Accepted), [ADR-007](ADR-007-storage-durability.md) D5 (Accepted), [ADR-010](ADR-010-go-build-image.md) 외부 라이브러리 정책 (Accepted), [ADR-011](ADR-011-observed-communication.md) D2 (Accepted), [cluster-baseline.md](../baseline/cluster-baseline.md), [adr-004-review-log.md](../architecture/adr-004-review-log.md), 후속 ADR-002(Probe 대상 전달)·ADR-005(Node Ready 보조 신호)·ADR-006(판정 규칙)·ADR-008(RBAC)

## Context

Observer는 Kubernetes API에서 다음을 알아야 한다.

- IP → Pod → workload·Service 매핑 (ADR-011 D2. 보너스 L1·L3)
- Probe 대상 목록 (ADR-002. 기본 "상태·통신 성능 측정" 20점, "Agent" 25점의 서비스 상태)
- 보조 신호: Pod phase·Ready·`restartCount`(E2), Node Ready(E5) (기본 "장애 탐지 엔진" 25점. 규칙은 ADR-005·006)
- 노드·서비스 식별 (기본 "Collector" 20점)

정해야 할 것은 (1) 조회 방식과 `client-go` 사용 여부(ADR-010이 넘김), (2) 누가 조회하는가, (3) 어디까지 조회하는가다.

사실 (기준선 2026-11-09)

- 규모: 노드 3, Online Boutique Pod 11, `kube-system` 포함 전체 Pod 약 30개, Service 약 15개.
- Hub는 Pod 1개, 메모리 예산 256Mi(제안값, ADR-001). Agent 예산 64Mi.
- CoreDNS는 replica 1개다(master-2).
- API 서버는 3노드 모두에 있고, Pod에서는 Service `kubernetes`(ClusterIP `10.43.0.1:443`)로 접근한다(ADR-011 실측: `10.43.0.1:443` → `192.168.64.11:6443`).

사람이 정한 것 (2026-11-14)

- 조회 방식은 D(표준 라이브러리 + 주기 LIST)로 시작한다. 과제 요건을 충족하지 못할 것으로 보이면 A(`client-go` Informer)로 바꾼다.
- 조회 범위는 클러스터 전체로 한다.

## Options

### 조회 방식

| Option | 장점 | 단점 / 위험 |
|---|---|---|
| A. `client-go` SharedInformer (LIST+WATCH) | 변경이 즉시 반영됨. 재연결·`410 Gone`·재LIST를 라이브러리가 처리 | 의존성 트리가 큼. 바이너리·메모리 증가(미측정). 버전 추적 필요. ADR-010 "표준 라이브러리 우선"과 거리가 있음 |
| B. `client-go` + 주기 LIST | 구현이 적음 | A와 같은 의존성을 지고 반영 지연만 늘어남 |
| C. 표준 라이브러리로 LIST/WATCH 직접 구현 | 즉시 반영, 의존성 없음 | resourceVersion·bookmark·`410`·재연결을 직접 구현·테스트해야 함. 일정 위험이 가장 큼 |
| **D. 표준 라이브러리 + 주기 LIST (채택)** | 의존성 없음. 매 주기가 전체 재동기화라 상태 관리가 단순함. 재시작·단절 복구 경로가 평상시 경로와 같음 | 반영이 최대 한 주기 늦음. 한 주기 안에 생겼다 사라진 객체는 보지 못함. 인증·TLS·디코딩을 직접 작성 |

### 조회 주체

| Option | 장점 | 단점 / 위험 |
|---|---|---|
| **Hub만 (권장)** | 기준이 하나. Agent에 토큰·RBAC가 없음(Playbook §7.7, ADR-011 D2와 일치) | Probe 대상을 Hub가 Agent에 전달해야 함. Hub가 없는 동안 새로 시작한 Agent는 대상 목록이 없음 |
| Hub + 주 Agent(읽기) | 전달 프로토콜이 필요 없음. Hub 장애 중에도 Agent가 대상 목록을 갱신 | Agent 3개에 토큰과 클러스터 범위 읽기 RBAC가 생김. Hub와 Agent의 목록이 잠시 어긋날 수 있음. 과제 요건상 얻는 것이 없음 |

### 조회 범위

| Option | 장점 | 단점 / 위험 |
|---|---|---|
| **클러스터 전체 (채택)** | ADR-011 D2의 인프라 분류에 `kube-system` Pod IP가 필요. Node는 원래 클러스터 범위. Online Boutique Namespace가 바뀌어도(Playbook §7.1 미결) 그대로 동작 | Hub가 모든 Namespace의 Pod 정의를 읽음(평문 `env` 값 포함 가능) |
| `default` + Observer Namespace | 읽는 범위가 작음 | Namespace마다 Role 필요. `kube-system` IP를 분류하지 못함. Namespace 이전 시 깨짐 |

## Decision

결정 (Accepted, 2026-11-17, Human)

### D1. 조회 방식: 표준 라이브러리 `net/http`로 5초마다 LIST

- `client-go`를 쓰지 않는다. Watch를 쓰지 않는다.
- 근거: 이 클러스터에서 Pod·Service·Node 변경은 평상시 거의 없고, E2·E5·재배포 때만 몇 건 생긴다. 5초 주기면 반영 지연이 최대 5초 + 요청 시간이다. 서비스 DOWN 판정은 Probe 실패로 하므로(ADR-002) API 조회 지연이 1차 탐지 지연에 직접 더해지지 않는다(ADR-002·006 확정 전 가정).
- 주기는 설정값이고 기본 5초다. 요청 제한 시간은 기본 3초(제안)다.
- 접속: `KUBERNETES_SERVICE_HOST`·`KUBERNETES_SERVICE_PORT` 환경변수의 주소를 쓴다. DNS 이름을 쓰지 않으므로 CoreDNS 장애와 무관하다. 서버 인증서는 Pod에 마운트된 `ca.crt`로 검증한다(ADR-010 TLS 메모).
- 인증: ServiceAccount 토큰 파일을 **요청마다 다시 읽는다**. 토큰 파일은 kubelet이 만료 전에 교체하므로, 시작할 때 한 번만 읽으면 나중에 `401`이 난다.
- LIST는 `resourceVersion`을 지정하지 않는다(최신 상태를 일관되게 읽음). 이 규모에서는 API 서버 부하가 문제 되지 않을 것으로 본다(가정, V1).
- 응답은 필요한 필드만 가진 구조체로 디코딩한다. 원본 JSON을 보관하지 않는다.
- 한계: 한 주기 안에 생성되고 삭제된 Pod는 보이지 않는다. 같은 Pod의 컨테이너 재시작은 `restartCount`가 누적값이라 놓치지 않고, 최대 한 주기 늦게 본다.

### D2. 조회 주체: Hub만

- Hub만 Kubernetes API 서버를 조회한다. 주 Agent와 conntrack 수집기(ADR-011)는 **API 서버 리소스(`pods`·`services`·`nodes` 등) 조회 권한이 없다.**
- conntrack 수집기는 ServiceAccount 토큰을 마운트하지 않는다(`automountServiceAccountToken: false`). 주 Agent의 토큰은 kubelet 인증용으로만 쓰며, 필요 여부와 권한(`nodes/stats`)은 ADR-003·008에서 정한다.
- Probe 대상은 Hub가 Agent에 전달한다. 방향은 ADR-001 D3을 지킨다: **Agent가 연 연결 위에서만 전달하고, Hub가 Agent로 접속하지 않는다.** 전달 형식(배치 응답 본문에 싣기 / 별도 GET)과 대상 단위(Service / Pod)는 ADR-002에서 정한다.
- Hub와 연결되지 않은 동안 Agent는 마지막으로 받은 대상 목록을 계속 쓴다. 한 번도 받지 못한 Agent는 Probe를 하지 않고 그 사실을 보고한다.

### D3. 조회 범위와 리소스

| 리소스 | 범위 | 동사 | 쓰는 필드 | 용도 |
|---|---|---|---|---|
| `pods` | 클러스터 전체 | `list` | 이름, Namespace, UID, 라벨, ownerReferences, `spec.nodeName`, `spec.hostNetwork`, `status.podIP(s)`, phase, Ready 조건, 컨테이너별 `restartCount`·상태·`resources.requests`·`limits`·`readinessProbe`·`ports`(`name`·`containerPort`·`protocol`), `deletionTimestamp` | IP→Pod 매핑, workload 이름, E2 보조 신호, E1의 limit 대비 비율(ADR-003 D4), Probe 방식 결정과 이름으로 적힌 `targetPort`·Probe 포트의 번호 해석(ADR-002 D2) |
| `services` | 클러스터 전체 | `list` | 이름, Namespace, `clusterIP(s)`, 포트(`port`·`targetPort`·`nodePort`), selector, type, `externalTrafficPolicy` | ClusterIP·NodePort→Service 매핑, Probe 대상 |
| `nodes` | 클러스터 | `list` | 이름, 주소 목록, `spec.podCIDR(s)`, Ready 조건 | 인프라 주소 분류, E5 보조 신호 |

- **EndpointSlice는 조회하지 않는다.** ADR-011 D2의 매핑은 Service(ClusterIP·NodePort)와 Pod(IP)로 된다. "Service 백엔드에서 빠짐"은 Pod Ready 조건과 Service selector로 구한다. selector 없는 Service는 백엔드 미상으로 둔다(Online Boutique에는 없음 — 기준선의 Deployment·Service 구성에서 추정, V5).
- **Deployment·ReplicaSet은 조회하지 않는다.** workload 이름은 Pod의 ownerReference(ReplicaSet 이름)에서 `pod-template-hash` 라벨 값을 떼어 구한다. DaemonSet·StatefulSet 소유 Pod는 소유자 이름을 그대로 쓴다.
- Secret·ConfigMap은 조회하지 않는다.
- 최종 RBAC 문서(ClusterRole 이름, 바인딩)는 ADR-008에서 정한다.

### D4. 캐시, 재시작, 단절

- 리소스별 스냅샷을 메모리에 두고, LIST가 성공하면 통째로 교체한다. 세 리소스는 따로 조회하므로 서로 최대 한 주기 어긋날 수 있다. 매핑에 실패한 IP는 추측하지 않고 `미상`으로 둔다.
- 캐시는 저장소에 넣지 않는다. Hub가 재시작하면 첫 LIST로 다시 만든다.
- 재시작 직후: 세 리소스의 첫 LIST가 모두 성공하기 전에는 매핑과 API 기반 보조 신호를 쓰지 않는다. ADR-007 D5의 "관측자 재시작 후 유예 중" 표시에 포함한다. **readiness와 묶지 않는다** — 수집 API는 먼저 연다(ADR-001 D1).
- 조회 실패: 마지막 스냅샷을 유지하고 리소스별 마지막 성공 시각을 기록한다. 나이가 3주기(15초, 제안)를 넘으면 관측자 이벤트 "K8s 조회 지연"을 남기고 대시보드에 표시한다. 그동안의 매핑 결과에는 낡은 캐시 기준임을 표시한다.
- 낡은 스냅샷으로 "Pod 없음"을 판정하지 않는다. 조회 실패는 대상의 장애가 아니라 관측자의 문제로 기록한다.

### D5. A로 바꾸는 조건 (사람 사전 지시, 2026-11-14)

아래 중 하나가 실험이나 구현에서 확인되면 AI가 A(`client-go` Informer) 전환 개정안을 올린다. 전환도 ADR 개정과 사람 승인을 거친다.

1. E2에서 Pod 교체가 Hub 캐시에 반영되는 지연 때문에 탐지·복구 지연 목표(requirements-analysis §2)를 맞추지 못한다.
2. 한 주기 안에 생겼다 사라진 Pod 때문에 채점 증거(E2 이력, L1·L3 Edge 매핑)에 구멍이 생긴다.
3. 직접 작성한 조회 코드(토큰 교체, 제한 시간, 디코딩)의 결함이 반복되어 수정 비용이 `client-go` 도입 비용을 넘는다.

D2·D3·D4는 A로 바꿔도 그대로 둔다(동사에 `watch`가 추가될 뿐이다).

## Consequences

- 외부 의존성이 늘지 않는다. `internal/`에 작은 Kubernetes 조회 패키지가 생긴다(인증, LIST, 디코딩).
- IP→Pod 매핑이 최대 한 주기 낡을 수 있다. 새 Pod의 첫 연결이 잠시 `미상`으로 보일 수 있고, 삭제된 Pod의 IP가 다른 Pod에 재사용되면 잘못 매핑될 수 있다. 삭제된 Pod의 IP 이력을 얼마나 보관할지는 ADR-011 구현 Task에서 정한다.
- API 서버 한 대가 꺼지면(E5) 그 서버로 가던 요청은 제한 시간까지 기다린 뒤 실패한다. 다음 주기에 다른 서버로 연결될 것으로 본다(가정, V4). 유지 중인 연결이 죽은 서버에 묶이지 않도록 제한 시간과 연결 재생성을 구현 Task에서 다룬다.
- Hub 단일 조회이므로 Hub가 없는 동안에는 매핑도 대상 목록 갱신도 멈춘다. ADR-001 D1이 받아들인 단일 장애점에 포함된다.
- ADR-011 D2·Security의 "EndpointSlice", "`list`·`watch`" 표기는 이 ADR이 Accepted가 된 뒤 ADR-011 마무리 때 맞춘다.
- 되돌리기 비용: 낮음\~중간. 조회 패키지 뒤의 스냅샷 인터페이스를 유지하면 A 전환은 그 패키지 교체와 RBAC `watch` 추가다.

## Security & Permission Impact

- 이 ADR이 Hub ServiceAccount에 주는 권한: `pods`·`services`·`nodes`에 `list`(클러스터 범위). 이 리소스들의 `get`·`watch`·쓰기 동사, Secret·ConfigMap, `nodes/proxy`는 없다. Hub 수집 API 인증에 필요한 권한(`tokenreviews`)은 ADR-008에서 따로 정한다.
- 클러스터 전체 Pod 정의에는 평문 `env` 값이 들어 있을 수 있다. Hub는 D3 표의 필드만 디코딩하고, 응답 원문을 로그·저장소·API에 내보내지 않는다.
- conntrack 수집기에는 토큰이 없다. 특권을 가진 수집기가 침해돼도 API 자격 증명은 얻지 못한다. 주 Agent의 토큰은 API 서버 리소스 권한이 없다(kubelet `nodes/stats`는 ADR-003).
- AI 계정 권한(Playbook §7)은 바뀌지 않는다.

## Verification

상태: ⏳ = 아직 확인하지 않음. 구현 전이라 모두 ⏳다.

| # | 검증 | 방법 | 통과 기준 | 상태 |
|---|---|---|---|---|
| V1 | LIST 크기·시간 | 사람, Mac 터미널: `for r in pods services nodes; do kubectl get --raw "/api/v1/$r" \| wc -c; done`, `time kubectl get --raw /api/v1/pods > /dev/null` | 크기와 시간을 기록. 5초 주기에 무리가 없는지 판단 | ⏳ |
| V2 | 권한 | Hub ServiceAccount로 `kubectl auth can-i --list --as=system:serviceaccount:<ns>:<sa>` | `pods`·`services`·`nodes`의 `list`와 `tokenreviews` `create`(ADR-008 D4)만 있음 | ⏳ |
| V3 | 토큰 교체 | Hub를 1시간 넘게 실행 | 조회 `401` 0건 | ⏳ |
| V4 | API 서버 1대 중단 | E5-a에서 Hub가 없는 노드를 정지(사람) | 조회 실패 구간과 회복 시각을 기록. "K8s 조회 지연" 이벤트가 남고, 회복 후 사라짐 | ⏳ |
| V5 | 매핑 완전성 | Hub 진단 API의 Service·Pod 목록을 `kubectl get pods,svc -A -o wide`와 대조 | 불일치 0. selector 없는 Service 목록 기록 | ✅ 관측 Namespace 기준 2026-11-22(TASK-012 `targets`, 사람 실행): Hub `/diag`의 Service·Pod 목록이 `kubectl get svc,pods -n online-boutique`와 일치(Service 12개, Pod 11개, 불일치 0). selector 없는 Service는 없음. `-A` 전체 대조는 하지 않았다(`/diag`가 관측 Namespace만 싣는다) |
| V6 | E2 반영 지연 | Pod 삭제(사람) 후 Hub 캐시에 새 Pod가 보일 때까지의 시간 | 주기 + 요청 시간 이내. D5 조건 1 판단 자료 | ⏳ |
| V7 | 재시작 유예 | Hub Pod 삭제(사람) | 첫 LIST 전에는 매핑·보조 신호를 쓰지 않고 유예 표시. 수집 API는 그 전에 200 | ⏳ |
| V8 | 자원 | 부하 상태에서 Hub 메모리 | ADR-001 Hub 예산 이내 | ⏳ |
| V9 | Agent·수집기 API 권한 없음 | `kubectl auth can-i --list --as=system:serviceaccount:<ns>:<agent-sa>`, 수집기 Pod의 `automountServiceAccountToken` | Agent는 `pods`·`services`·`nodes` 권한 없음(`nodes/stats`만, ADR-003). 수집기는 `false` | ⏳ |

## 승인할 항목

1. D1: 표준 라이브러리 5초 LIST, `client-go`·Watch 미사용 (사람 결정 2026-11-14)
2. D2: Hub만 조회, Agent·수집기는 API 서버 조회 권한 없음, Probe 대상은 Agent가 연 연결 위에서 Hub가 전달 (AI 권장 — 사람 확인 필요)
3. D3: 클러스터 전체 `pods`·`services`·`nodes`의 `list` (범위는 사람 결정 2026-11-14). EndpointSlice·Deployment·ReplicaSet 미조회 (AI 권장)
4. D4: 스냅샷 교체, 재시작 유예, 조회 지연 표시(3주기 제안)
5. D5: A 전환 조건 3가지

## 교차 검증 질문

1. 5초 폴링으로 E2·E5의 과제 요건(탐지 지연, 복구 기록, 판정 근거) 중 만족하지 못하는 것은? Pod 삭제 직후 새 Pod가 5초 안에 Ready가 되는 경우 무엇을 놓치는가?
2. 3GB VM 3대, API 서버 3대 환경에서 실제로 실패할 지점은? (예: 죽은 API 서버로 향한 keep-alive 연결, E5-b에서 격리된 Hub의 조회)
3. 더 단순한 대안은? (예: Probe 대상을 ConfigMap 정적 목록으로 두기 — L3 "정적 목록 없이 발견"과 충돌하는가? EndpointSlice 없이 Service 백엔드를 구하는 방식이 틀리는 경우는?)
4. 확인되지 않았는데 사실처럼 쓴 주장은? (예: 이 규모에서 LIST 부하가 무시할 수준이라는 가정, 다음 주기에 다른 API 서버로 연결된다는 가정)

## 변경 이력

| 날짜 | 변경 | 근거 |
|---|---|---|
| 2026-11-17 | D2: "주 Agent는 토큰을 마운트하지 않는다"를 "API 서버 조회 권한이 없다"로 수정. Security·V9·승인 항목 2 문구를 맞춤 | kubelet 경로(ADR-003)는 토큰 인증이 필요하다. ADR-003보다 먼저 좁혀 적은 것을 바로잡음(adr-003-review-log DR-1) |
| 2026-11-17 | D3: `pods` 필드에 컨테이너별 `resources.requests`·`limits` 추가 | E1의 limit 대비 비율 계산(ADR-003 D4) |
| 2026-11-17 | D3: `pods` 필드에 컨테이너별 `readinessProbe` 추가 | Probe 방식(gRPC·HTTP·TCP) 자동 결정(ADR-002 D2) |
| 2026-11-17 | Security: "Hub ServiceAccount 권한"을 "이 ADR이 주는 권한"으로 한정 | Hub 수집 API 인증(ADR-008)에서 `tokenreviews` 권한이 추가될 수 있어, 이 문장이 Hub 권한 전체로 읽히지 않게 함 |
| 2026-11-20 | V2 통과 기준에 `tokenreviews` `create` 추가 | ADR-008 D4가 Hub에 주는 권한과 맞춤(검토 [16]). 결정 내용은 바뀌지 않음 |
| 2026-11-21 | D3: `pods` 필드에 컨테이너별 `ports`(`name`·`containerPort`·`protocol`) 추가 (2026-11-21, Human) | ADR-002 D2는 이름으로 적힌 `targetPort`를 Pod의 컨테이너 포트 번호로 바꿔 비교하게 한다. 그 번호가 이 필드에만 있어, 없으면 ADR-002 D2와 TASK-007 Scope 3을 구현할 수 없다. 포트 번호·이름·프로토콜뿐이므로 Security의 평문 `env` 노출 범위는 넓어지지 않는다(TASK-007 구현 중 확인) |

2026-11-17 행은 승인 전(`Proposed`)에 한 것이고, 2026-11-17 사람이 `Accepted`로 승인했다. 2026-11-20 행은 승인 뒤의 검증 문구 정리다. 2026-11-21 행은 승인 뒤에 사람이 결정한 조회 필드 추가로, D1\~D5의 결정 내용은 바뀌지 않았다. 검토 기록: [adr-review-2026-11-20.md](../architecture/adr-review-2026-11-20.md). 사람이 권고를 일괄 채택했다(2026-11-20).

## References

- Kubernetes API Concepts (LIST·`resourceVersion` 의미): https://kubernetes.io/docs/reference/using-api/api-concepts/
- Access the API from a Pod (환경변수, `ca.crt`, 토큰 경로): https://kubernetes.io/docs/tasks/run-application/access-api-from-pod/
- Configure Service Accounts (토큰 교체): https://kubernetes.io/docs/tasks/configure-pod-container/configure-service-account/
- RBAC: https://kubernetes.io/docs/reference/access-authn-authz/rbac/
- `client-go`(대안 A, v0.36.x): https://pkg.go.dev/k8s.io/client-go@v0.36.3

출처 확인 범위: 위 kubernetes.io 문서 본문은 이 세션에서 직접 열지 못했다(접근 제한). `resourceVersion` 미지정이 일관 읽기라는 점은 API 참조 검색 결과로, 토큰 교체는 2차 자료로 확인했다. 구현 Task에서 공식 문서 본문을 다시 확인한다.
