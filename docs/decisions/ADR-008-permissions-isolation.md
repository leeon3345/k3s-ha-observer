# ADR-008: 권한과 격리 — Namespace, PSA, RBAC, Hub 인증, NetworkPolicy, AI 계정

- Status: Accepted (2026-11-20, Human). D8(AI 계정)은 보류 — Proposed로 남는다
- Date: 2026-11-17
- Deciders: Human (최종), AI (초안)
- Related: [ADR-001](ADR-001-observer-architecture.md) Security (Accepted), [ADR-002](ADR-002-probe-strategy.md) (Accepted), [ADR-003](ADR-003-metrics-collection-path.md) D2 (Accepted), [ADR-004](ADR-004-k8s-api-access.md) D2·D3 (Accepted), [ADR-007](ADR-007-storage-durability.md) Security (Accepted), [ADR-011](ADR-011-observed-communication.md) D5 (Accepted), Playbook §2·§7·§8, [cluster-baseline.md](../baseline/cluster-baseline.md), [adr-008-review-log.md](../architecture/adr-008-review-log.md), 후속 ADR-009(Dashboard 노출)

## Context

앞선 ADR들이 넘긴 권한 문제를 한곳에서 정한다: 어느 Namespace에 무엇을 두는가, 각 워크로드의 Pod 보안 수준과 RBAC, Hub 수집 API를 누가 쓸 수 있는가, NetworkPolicy를 어디까지 거는가, AI 계정을 만드는가.

이 ADR의 결정은 과제 채점 항목에 직접 대응하지 않는다. Agent가 수집할 권한(기본 "Agent·메트릭 수집" 25점), conntrack 수집기의 실행(보너스 L1\~L3), 보고서의 한계·보안 서술을 받쳐 준다. 그래서 기준은 "실험을 깨뜨리지 않는 가장 싼 통제"다.

사실

- `default` Namespace에는 PSA가 강제되지 않는다: `hostNetwork` + `NET_ADMIN` + UID 0 Pod가 서버 dry-run과 실제 생성을 통과했다(ADR-011 review-log DR-52, 관찰 1건).
- Online Boutique는 `default`에 있었고 `kubectl apply`로 배포됐다(`last-applied-configuration` 주석 있음). 원본 매니페스트 파일은 master-1에서 찾지 못했다. 2026-11-17 사람이 `ob-migrate.sh`로 `online-boutique`에 옮겼다(V9).
- 주 Agent는 hostPath·hostPID·hostNetwork 없이 동작한다(ADR-003 D2, V2·V3 확인). conntrack 수집기는 `hostNetwork` + `NET_ADMIN`이 필요하다(ADR-011 D5).
- PSA `baseline`은 hostNetwork와 hostPath를 금지하고, 추가 Capability는 허용 목록 안에서만 받는다(목록에 `NET_ADMIN` 없음). PSA는 `privileged`·`baseline`·`restricted` 세 수준뿐이다.
- K3s 내장 NetworkPolicy 컨트롤러가 동작하는지는 실측하지 않았다(기준선: 비활성화 인자 없음 → 추정).
- hostNetwork Pod나 노드 프로세스가 Pod로 보낸 트래픽의 출발 주소는 이 클러스터에서 노드 IP가 아닐 수 있다. 실측: kubelet Probe는 `10.42.N.1`(`cni0`)에서 나왔고, 다른 노드로 가는 경우 `10.42.N.0`(flannel)이 보였다(ADR-011 DR-5·V12).

사람이 정한 것 (2026-11-17)

- Namespace: `observer-system` + `observer-net` 두 개.
- Online Boutique를 `default`에서 전용 Namespace로 옮긴다(재배포는 부담이 아님).
- Hub 수집 API 인증: Pod 토큰 검증(TokenReview) 방식.
- NetworkPolicy: Hub ingress만 제한.
- conntrack 수집기 추가 통제: 보류.
- AI 계정: 읽기 권한만. 이 항목은 Proposed로 유지.
- AI가 추가한 4개 항목에 동의: 비운 `default`에 PSA `baseline`(D3), 토큰 용도별 분리(D4), 인증 실패 처리(D5), NetworkPolicy 후퇴 조건(D6).

## Options

| 결정 | 검토한 대안 | 채택하지 않은 이유 |
|---|---|---|
| D1 Namespace | `observer-system` 하나에 전부 | Namespace 전체를 PSA `privileged`로 열어야 해 Hub·Agent까지 제한이 풀림 |
| | `observer-dev` 추가(Playbook §7.1) | Level 2 전제 5개를 사람이 적용·검증해야 함. AI가 클러스터에 쓰지 않는 지금은 쓸 일이 없음 |
| D2 대상 위치 | Online Boutique를 `default`에 그대로 | 관측 대상과 그 밖의 구분이 흐림. 대상에만 정책을 걸 수 없음. Playbook §7.1과 불일치 |
| D4 인증 | NetworkPolicy만 | 인증이 아님. hostNetwork 출발 주소는 노드의 모든 프로세스가 공유 |
| | 공유 토큰(Secret) | 전원이 같은 토큰, 만료 없음, 노드 사칭 방지 불가. AI는 이 안(토큰 2개로 분리)을 권했으나 사람이 Pod 토큰 검증을 택함 |
| | 공유 토큰과 Pod 토큰 혼용 | 인증 경로가 둘이 되고, 약한 경로가 전체 수준을 정함 |
| | mTLS | 인증서 발급·교체 체계가 필요. 과함 |
| D5 NetworkPolicy | 적용 안 함 | Hub 포트가 클러스터 내 모든 Pod에 열림 |
| | `observer-system` Default Deny(ingress+egress) | Agent는 모든 대상에 Probe를 보내야 해 egress 허용이 사실상 전체. 외부 DB도 넓게 열어야 함. 실수 시 전부 DOWN 오탐 |
| D7 AI 계정 | 만들지 않음 | 확인이 느림. 사람이 읽기 계정을 택함 |
| | 읽기 + `observer-dev` 쓰기 | 운영 Namespace 적용은 어차피 사람(Level 3). 사람 작업이 줄지 않고 `observer-dev` 준비가 늘어남 |

## Decision

결정 (Accepted, 2026-11-20, Human). D8은 보류(Proposed 유지)

### D1. Namespace

| Namespace | 용도 | 만드는 시점 |
|---|---|---|
| `observer-system` | Hub(Deployment), 주 Agent(DaemonSet), DB 자격 증명 Secret(ADR-007) | 첫 배포 |
| `observer-net` | conntrack 수집기(DaemonSet)만 | 수집기 구현 Task |
| `online-boutique` | 관측 대상(D2) | 이전 시 |
| `default` | 비워 둠(`kubernetes` Service만 남음) | — |

- `observer-dev`는 만들지 않는다. Playbook §7.3 Level 2는 활성화하지 않는다.
- Hub Service는 `clusterIP`를 **`10.43.0.50`**으로 고정한다. 주 Agent와 conntrack 수집기가 DNS 없이 쓰는 Hub 주소다(값의 근거는 ADR-005 D1, ADR-001 변경 이력). Service 환경변수는 같은 Namespace에만 주입되므로 `observer-net`의 수집기에는 쓸 수 없다.
- Playbook §7.1 표(`observer-dev`, `kube-system` 조회 범위)와의 차이는 Playbook 개정 안건이다. 이 ADR은 Playbook을 바꾸지 않는다.

### D2. Online Boutique 이전

- `default` → `online-boutique`. 매니페스트는 `last-applied-configuration`에서 꺼내 `namespace`만 바꾼다. 이미지·스펙·환경변수는 바꾸지 않는다.
- frontend 외부 Service의 NodePort(30349)는 그대로 고정한다.
- 순서: 원본·변경본 매니페스트 저장 → `default`의 리소스 삭제 → 새 Namespace에 적용 → Ready·홈 화면 200 확인. 실패하면 저장한 원본으로 되돌린다. 사람이 스크립트(`ob-migrate.sh`, 세션에서 전달)로 실행한다.
- 이전 뒤 기준선(Pod 배치, 정상 상태 값)을 다시 기록한다. 이전 전의 실측(ADR-011 등)에 적힌 Pod IP는 과거 값이 된다.
- 이것은 대상의 소스·이미지·스펙을 바꾸지 않는 위치 변경이다. 과제 문서 §7이 금지하는 소스코드 수정이 아니며, Playbook §2에 따라 사람이 정했다.

### D3. Pod Security Admission

| Namespace | `enforce` | `warn`·`audit` | 근거 |
|---|---|---|---|
| `observer-system` | `restricted` | `restricted` | Hub와 주 Agent는 비루트·Capability 없음·hostPath 없음(ADR-003, ADR-010) |
| `observer-net` | `privileged` | `baseline` | 수집기의 hostNetwork·`NET_ADMIN`은 `baseline`에서 거부됨. 위반 내용은 warn·audit으로 남김 |
| `online-boutique` | 없음 | 없음 | 대상에 정책을 걸지 않는다. 대상 Pod가 재생성될 때 우리 정책 때문에 거부되는 일을 만들지 않는다 |
| `default` | `baseline` | `baseline` | 비운 뒤 적용. 특권 Pod를 `default`에 만들 수 없게 한다(DR-52 해소) |

- `observer-net`은 세 수준 중 `privileged`밖에 쓸 수 없다. 좁히는 수단은 (1) 그 Namespace에 Pod를 만들 수 있는 주체를 관리자로 한정, (2) 수집기 자체의 securityContext 최소화(ADR-011 D5), (3) warn·audit 기록이다.
- `default`에 `baseline`을 걸면 `kubectl debug node/…`가 만드는 디버그 Pod가 `default`에서 거부된다. 노드 디버그는 `-n observer-net`으로 실행한다(절차 변경).
- `default` 적용은 AI가 제안하고 사람이 동의했다(2026-11-17).

### D4. 워크로드 RBAC와 토큰

| ServiceAccount | Namespace | 권한 | 근거 |
|---|---|---|---|
| `hub` | `observer-system` | ClusterRole: `pods`·`services`·`nodes` `list` / `tokenreviews` `create` | ADR-004 D3 / D5 |
| `agent` | `observer-system` | ClusterRole: `nodes/stats` `get` | ADR-003 D2 |
| `collector` | `observer-net` | 없음 | ADR-011 D5 |

- `nodes/proxy`, Secret 조회 권한, 쓰기 동사(위 `tokenreviews` `create` 제외)는 어느 계정에도 주지 않는다.
- Hub는 DB 자격 증명을 Secret의 볼륨·환경변수 마운트로 받는다. API로 Secret을 읽지 않는다.
- 토큰은 용도별로 나눈다.
  - API 서버·kubelet용: 기본 ServiceAccount 토큰. `hub`와 `agent`만 마운트한다. `collector`는 `automountServiceAccountToken: false`.
  - Hub 인증용: audience가 Hub 전용 값(예: `observer-hub`)인 projected 토큰. `agent`와 `collector`가 마운트한다.
- audience를 나누는 이유: Agent가 API용 토큰을 Hub에 보내면, Hub가 침해됐을 때 그 토큰으로 kubelet을 호출할 수 있다. Hub 전용 audience의 토큰은 API 서버·kubelet이 받지 않는다.

### D5. Hub 수집 API 인증 (Pod 토큰 검증)

- Agent·수집기는 요청마다 Hub 인증용 토큰을 `Authorization: Bearer`로 보낸다. 토큰 파일은 kubelet이 교체하므로 요청마다 다시 읽는다.
- Hub는 TokenReview API로 검증하고 아래를 모두 확인한다.
  1. 인증 성공, audience가 Hub 전용 값.
  2. 사용자가 `system:serviceaccount:observer-system:agent`(메트릭·Probe·Heartbeat 경로 `/v1/batches`) 또는 `system:serviceaccount:observer-net:collector`(흐름 데이터 경로, 예: `/v1/flows`). 경로와 계정이 맞지 않으면 거부.
  3. 검증 응답의 노드 이름이 배치의 `agent_id`와 같음. 응답에 노드 이름이 없으면 이 확인은 건너뛰고 그 사실을 기록한다(V3에서 유무 확인).
- 검증 결과는 토큰 해시를 키로 캐시한다. 유효 시간은 5분(제안)과 토큰 만료 중 짧은 쪽이다.
- 실패 처리
  - 토큰 없음·검증 실패·계정 불일치: `401`·`403`. ADR-001 D1의 "알려진 입력 오류"가 아니라 인증 실패로 따로 센다. Agent는 배치를 버리지 않고, 토큰 파일을 다시 읽은 뒤 제한된 backoff로 재시도한다(토큰 교체 직후의 일시 실패일 수 있음). `400`·`413`·`415` 등 입력 오류는 ADR-001 D1대로 버린다. 이 예외는 ADR-001 변경 이력에 적었다. TASK-001 Agent 코드는 4xx를 모두 버리므로 다음 Task에서 고친다(검토 [23]).
  - TokenReview 호출 자체가 실패(API 서버 응답 없음): 캐시에 유효한 항목이 있으면 그것으로 통과, 없으면 `503`(재시도 가능). **검증 없이 받아들이지 않는다.**
- Hub가 재시작·재배치되면 캐시가 비어 모든 Agent를 다시 검증한다. Hub 노드를 끄는 E5에서는 API 서버 한 대도 함께 꺼지므로 첫 수신이 늦어질 수 있다. 이 지연은 재시작 유예의 종료 조건(TokenReview 첫 성공 뒤 15초)과 인증 검증 불가 가드로 다룬다(ADR-005 D1, V7).
- 전송은 클러스터 내부 HTTP다. 노드 트래픽을 볼 수 있는 주체는 토큰을 볼 수 있다. 토큰은 Hub 전용 audience이고 기본 1시간 안에 만료된다. TLS는 넣지 않는다(한계).
- 조회 API·대시보드의 접근 제어는 ADR-009에서 정한다.

### D6. NetworkPolicy

- `observer-system`에 Hub Pod를 선택하는 ingress 정책 하나를 둔다. egress는 제한하지 않는다.
- 수집 포트 허용 출발지
  - 주 Agent: 같은 Namespace의 Agent Pod(라벨 선택).
  - conntrack 수집기: hostNetwork라서 Pod 선택으로 잡히지 않는다. 출발 주소를 실측(V5)한 뒤 `ipBlock`으로 넣는다. 수집기 구현 전에는 규칙을 두지 않는다.
- kubelet의 Readiness·Liveness Probe(노드에서 출발)가 정책에 막히는지는 구현에 따라 다르다(Playbook §8.3). 적용 뒤 Hub가 Ready를 유지하는지 확인한다(V6).
- **조회 포트**(대시보드·조회 API·증거 번들, ADR-009 D5): `from` 없이 `ports`만 지정한 허용 규칙을 둔다. 출발지는 제한하지 않고 읽기 전용 토큰으로 보호한다. NodePort를 거친 트래픽은 출발 주소가 바뀔 수 있어(Playbook §8.3) `ipBlock`으로 좁히지 않는다.
- `/healthz`·`/readyz`(kubelet Probe 대상)는 조회 포트에 둔다. 모든 출발지에 열린 포트라서 kubelet Probe가 정책에 막히지 않는다(V6 위험 축소).
- `online-boutique`·`default`·`kube-system`에는 상시 정책을 두지 않는다. E4 주입 정책은 사람이 실험 중에만 적용한다.
- **후퇴 조건**: 허용·차단 쌍 테스트(V4)에서 내장 컨트롤러가 동작하지 않거나, kubelet Probe가 막혀 해결이 번거로우면 정책을 빼고 D5 인증만으로 간다. 이 경우 Hub 포트가 클러스터 내부에 열려 있음을 한계로 적는다.

### D7. conntrack 수집기 추가 통제: 보류 (사람 결정)

- ADR-011 D5의 최소화안(전용 Namespace, `drop: ALL` + `NET_ADMIN`, `privileged: false`, 토큰 없음)은 그대로 전제한다.
- Pod 명세 고정(ValidatingAdmissionPolicy)과 운영 기간 제한은 정하지 않았다. 수집기 구현 Task 전에 다시 묻는다.
- 실행 UID는 ADR-011 V14 재시험 결과로 정한다.

### D8. AI 계정: 읽기 전용 (사람 결정, Proposed 유지)

**보류**: 이 ADR을 승인해도 D8은 Proposed로 남는다. 계정 생성은 D8을 따로 승인한 뒤에 한다(검토 [21]).


- ServiceAccount `ai-diagnose`(`observer-system`). Playbook §7.2 Level 1 범위.

| 범위 | 리소스 | 동사 |
|---|---|---|
| 클러스터 | `nodes`, `metrics.k8s.io`의 `nodes` | `get`·`list` |
| `observer-system`·`observer-net`·`online-boutique` | `pods`·`pods/log`·`services`·`events`·`configmaps`, `apps`의 `deployments`·`replicasets`·`daemonsets`, `networking.k8s.io`의 `networkpolicies`, `metrics.k8s.io`의 `pods` | `get`·`list` |
| `kube-system` | `pods`·`events` | `get`·`list` |

- 주지 않는 것: Secret, `nodes/proxy`, `pods/exec`·`attach`·`portforward`, `serviceaccounts/token`, 모든 쓰기 동사, `watch`.
- 토큰은 사람이 단기로 발급한다(`kubectl create token ai-diagnose -n observer-system --duration=<시간>`). kubeconfig는 사람 Mac의 저장소 밖에 두고 저장소에 넣지 않는다.
- 이 항목이 Accepted가 되고 계정이 준비되기 전에는 AI 세션은 클러스터에 접근하지 않는다(2026-11-11 결정 유지).
- Level 2(쓰기)는 만들지 않는다.

### D9. 적용 주체

- Namespace·PSA 라벨·ClusterRole·바인딩·NetworkPolicy·Secret의 적용과 Online Boutique 이전은 모두 사람이 한다(Playbook §7.4·§7.5). AI는 매니페스트와 스크립트를 준다.
- `observer-system`에 Pod를 만들 수 있는 주체는 DB Secret을 마운트해 읽을 수 있다. 그 권한은 관리자만 가진다.

## Consequences

- 주 Agent와 Hub는 `restricted`에서 실행된다. 이후 Agent에 hostPath 등이 필요해지면(ADR-003 D6) 이 ADR을 고쳐야 한다.
- Secret이 줄어든다. Hub 인증용 Secret은 없고, 남는 것은 DB 자격 증명 하나다.
- Hub의 수신 경로가 API 서버에 의존한다(캐시로 완화). API 서버가 오래 응답하지 않는 동안 새 토큰은 검증되지 않아 `503`이 난다.
- Namespace 이전으로 기준선과 이전 실측의 Pod IP가 과거 값이 된다. 실험 데이터 수집 전에 끝내야 한다.
- `default`에 `baseline`을 걸면 노드 디버그 절차가 바뀐다(`-n observer-net`).
- 되돌리기 비용: PSA 라벨·NetworkPolicy는 낮음. 인증 방식 변경은 중간(Hub 인증 함수와 매니페스트). Namespace 이전은 중간(재배포와 기준선 재기록).

## Security & Permission Impact

- 새로 생기는 클러스터 범위 권한: `hub`(`pods`·`services`·`nodes` `list`, `tokenreviews` `create`), `agent`(`nodes/stats` `get`), `ai-diagnose`(`nodes` 조회).
- `tokenreviews` `create`는 "이 토큰이 누구 것인가"를 묻는 권한이다. 토큰을 발급하거나 다른 리소스를 바꾸지 못한다.
- 남는 위험
  - conntrack 수집기의 `NET_ADMIN`(ADR-011 D5 잔여 위험). 추가 통제는 보류 상태다.
  - 클러스터 내부 평문 HTTP.
  - `online-boutique`에는 PSA·NetworkPolicy가 없다(의도한 것).
  - Hub는 단일 Pod이고 모든 Pod 정의를 읽는다(ADR-004).
- AI 계정은 Secret·exec·쓰기 권한이 없다. 조회 결과도 운영 정보이므로 외부 공유 전에 정제한다(Playbook §7.2).

## Verification

상태: ⏳ = 아직 확인하지 않음. 사람이 실행하는 항목은 구현·적용 시점에 스크립트로 준다.

| # | 검증 | 방법 | 통과 기준 | 상태 |
|---|---|---|---|---|
| V1 | PSA | `observer-system`에 Agent·Hub 매니페스트 서버 dry-run. 같은 Namespace에 hostNetwork Pod dry-run | 앞은 통과, 뒤는 거부 | ⏳ |
| V2 | RBAC | `kubectl auth can-i --list --as=system:serviceaccount:<ns>:<sa>` (hub·agent·collector) | D4 표와 같음 | ⏳ |
| V3 | 토큰 검증 | 올바른 토큰 / audience가 다른 토큰 / 다른 계정 토큰 / 다른 노드 이름으로 전송 | 200 / 401 / 403 / 403. 검증 응답에 노드 이름이 있는지 기록 | ✅ 2026-11-22(TASK-012 `tokens`, 사람 실행): 정상(Pod에 묶인 Agent 토큰, audience `observer-hub`) 200, API 서버 audience 401, 다른 계정(hub) 403, 다른 노드 이름으로 전송 403. 토큰 없음도 401. **검증 응답에 노드 이름이 있다**: `node_check_skipped_total` 0→0이고 다른 노드 전송이 403이었다(Pod에 묶이지 않은 hub 계정 토큰의 응답에는 노드 이름이 없었다)  |
| V4 | NetworkPolicy 쌍 테스트 | 허용 출발지(Agent Pod)와 차단 출발지(다른 Namespace의 임시 Pod)에서 Hub 수집 포트 접속. 같은 두 출발지에서 조회 포트 접속 | 수집 포트는 허용 성공·차단 실패, 조회 포트는 둘 다 성공. 정책을 지우면 모두 성공 | ✅ 2026-11-22(정책을 지우는 시험은 제외): 쌍은 `task-012-check.sh netpol`로 확인했다(허용 출발지 수집 포트 REACHED(Ready 직후·15초 뒤 모두), 조회 포트 REACHED, 차단 출발지(`default`) 수집 포트 BLOCKED·조회 포트 REACHED). `verify.sh`의 같은 쌍은 허용 출발지의 수집 포트가 BLOCKED로 FAIL이었고, 같은 날 PSA 적용 전후 여러 번 매번 재현됐다. **원인 확인(`task-012-check.sh netpol-timing`, 사람 실행)**: 허용 라벨 Pod의 컨테이너가 뜬 직후 `t=0`에는 수집 포트 BLOCKED·조회 포트 REACHED, `t=1`부터 30초 내내 수집 포트도 REACHED(다시 막히지 않음). 수집 포트 규칙은 출발지를 Pod 라벨로 허용하므로 정책 컨트롤러가 새 Pod의 라벨을 알기까지 약 1초가 걸리고, 조회 포트 규칙은 출발지 조건이 없어 바로 열린다. `verify.sh`는 Pod가 뜨자마자 확인해 그 구간을 실패로 읽는다. 규칙 자체는 허용·차단 양쪽이 맞다. `verify.sh`는 프로브가 `PROBE_SETTLE`초(기본 5) 기다린 뒤 확인하도록 고쳤고(2026-11-22) **재실행 결과(사람, master-1)**: 고친 `verify.sh`가 PASS 22, FAIL 0, SKIP 0. V4는 허용 출발지(`observer.k3s/hub-client` 라벨, observer-system)가 수집 포트 REACHED·조회 포트 REACHED, 차단 출발지(`default`)가 수집 포트 BLOCKED·조회 포트 REACHED로 기대와 같다. 정책을 지우면 모두 성공하는지는 하지 않았다 |
| V5 | 수집기 출발 주소 | hostNetwork 임시 Pod에서 Hub로 접속하고 Hub 쪽에서 본 출발 주소 기록(같은 노드·다른 노드) | 주소를 기록해 `ipBlock`에 반영 | ⏳ |
| V6 | kubelet Probe | 정책 적용 뒤 Hub Pod 상태 | Ready 유지, 재시작 없음 | ✅ 2026-11-22(TASK-012 `verify.sh` V6, 사람 실행): Hub Ready 1/1, 재시작 없음 |
| V7 | Hub 재배치 직후 | E5-a(Hub 노드 정지) | 새 Hub의 첫 수신까지 걸린 시간과 그동안의 `503` 수를 기록 | ⏳ 일부 확인 2026-11-22(Hub Pod 삭제 기준, E5-a 아님): 새 Hub 시작 03:33:24.6Z, 첫 TokenReview 성공 03:33:29.9Z(5.3초 뒤), 그동안 `503` 0건. Hub 노드 정지(E5-a)에서의 값은 아직  |
| V8 | AI 계정 | `kubectl auth can-i --list --as=system:serviceaccount:observer-system:ai-diagnose`, Secret 조회 시도 | D8 표와 같음. Secret은 거부 | ⏳ |
| V9 | Online Boutique 이전 | `ob-migrate.sh` 실행 뒤 | 11개 Deployment Available, 홈 화면 200, NodePort 30349 유지, `default`에 대상 리소스 없음 | ✅ 2026-11-17 15:24 UTC(사람 실행). 11/11 Available, 200, 30349, `default`에는 `kubernetes` Service와 `default` ServiceAccount만 남음. 서비스 중단은 삭제부터 홈 화면 200까지 1분 안쪽(스크립트 출력의 AGE 41s 기준 추정) |
| V10 | `default` PSA | `default`에 hostNetwork Pod 서버 dry-run | 거부 | ✅ 2026-11-22(사람 실행): `scripts/default-ns-psa.sh --apply`(라벨 `enforce`·`warn`·`audit`=`baseline`) 뒤 `scripts/verify.sh`의 V10이 PASS. `default`의 hostNetwork Pod이 `violates PodSecurity "baseline:latest": host namespaces (hostNetwork=true)`로 거부됐다. 적용 전 `default`에는 `kubernetes` Service만 있었다. 확인 뒤 사람이 `--remove`로 라벨을 한 번 뗐다가 같은 날 `--apply`를 다시 실행해(`namespace/default labeled`) 현재 `default`에 PSA `baseline`이 적용되어 있다. 재적용 뒤 `verify.sh`를 다시 돌려 V10이 PASS(`enforce 라벨: baseline`, hostNetwork Pod이 `baseline:latest`로 거부)임을 확인했다 |

## 승인할 항목

1. D1: Namespace 구성 (사람 결정 2026-11-17). `observer-dev` 미생성
2. D2: Online Boutique를 `online-boutique`로 이전 (사람 결정 2026-11-17). 절차와 NodePort 고정
3. D3: PSA 수준. `default`에 `baseline` 적용과 노드 디버그 절차 변경 (AI 제안, 사람 동의 2026-11-17)
4. D4: 워크로드 RBAC와 토큰 audience 분리 (분리는 AI 제안, 사람 동의 2026-11-17)
5. D5: Pod 토큰 검증 (방식은 사람 결정 2026-11-17). 확인 항목, 캐시 5분, 실패 처리 (AI 제안, 사람 동의 2026-11-17)
6. D6: Hub ingress만 제한 (사람 결정 2026-11-17). 후퇴 조건 (AI 제안, 사람 동의 2026-11-17)
7. D7: 수집기 추가 통제 보류 (사람 결정 2026-11-17)
8. D8: AI 읽기 계정 (사람 결정 2026-11-17, Proposed 유지). 조회 범위 표 — **이번 승인 대상에서 제외(보류)**
9. D9: 적용 주체
10. D1·D5·D6 보완: Hub Service `clusterIP` 고정, 401·403 재시도 예외, 조회 포트 개방 규칙과 헬스 엔드포인트 위치 (검토 권고 채택 2026-11-20)

## 교차 검증 질문

1. 이 권한 구성으로 과제 요구(Agent 수집, Probe, Heartbeat, 보너스 관측)와 E1\~E5 중 막히는 것은? E5에서 Hub 재배치 직후 토큰 재검증 때문에 노드 장애 탐지 지연 목표(20초)를 넘기지 않는가?
2. 3노드·K3s·flannel 환경에서 실제로 실패할 지점은? (내장 NetworkPolicy 컨트롤러가 kubelet Probe를 막는 경우, hostNetwork 수집기의 출발 주소가 노드마다 다른 경우, `restricted`에서 distroless nonroot 이미지가 거부되는 필드)
3. 더 단순한 대안은? (NetworkPolicy 없이 인증만, AI 계정 없이 사람이 출력 전달, `default` PSA 미적용)
4. 확인되지 않았는데 사실처럼 쓴 주장은? (검증 응답에 노드 이름이 들어 있다는 점, Hub 전용 audience 토큰을 kubelet이 거부한다는 점, Online Boutique 서비스가 Namespace가 바뀌어도 서로를 찾는다는 점)

## References

- Pod Security Standards: https://kubernetes.io/docs/concepts/security/pod-security-standards/
- Pod Security Admission(Namespace 라벨): https://kubernetes.io/docs/concepts/security/pod-security-admission/
- TokenReview API: https://kubernetes.io/docs/reference/kubernetes-api/authentication-resources/token-review-v1/
- ServiceAccount 토큰 projection(audience): https://kubernetes.io/docs/tasks/configure-pod-container/configure-service-account/
- Network Policies: https://kubernetes.io/docs/concepts/services-networking/network-policies/
- ServiceAccountTokenPodNodeInfo GA(검증 응답의 노드 이름): https://github.com/kubernetes/kubernetes/pull/128169
- K3s에서 호스트 출발 트래픽의 출발 주소 사례: https://documentation.suse.com/en-us/cloudnative/storage/1.13/en/longhorn-system/networking/network-policy.html
- 공유 토큰 방식의 실무 사례(Datadog Cluster Agent): https://docs.datadoghq.com/agent/cluster_agent/setup

출처 확인 범위: kubernetes.io 문서 본문은 이 세션에서 직접 열지 못했고 검색 결과로 확인했다. PSA `baseline`의 금지 항목은 검색된 공식 문서 발췌로 확인했다. 노드 이름이 검증 응답에 실린다는 점은 PR 설명에 근거하며 이 클러스터에서 확인하지 않았다(V3).

## 변경 이력

| 날짜 | 변경 | 근거 |
|---|---|---|
| 2026-11-20 | D6: 조회 포트는 `ports`만 지정해 출발지 제한 없이 허용, `/healthz`·`/readyz`는 조회 포트. V4에 조회 포트 확인 추가 | Hub ingress 정책이 생기면 규칙 없는 조회 포트가 막힘(검토 [12]) |
| 2026-11-20 | D5: 401·403은 토큰 재읽기 후 재시도, 입력 오류 4xx는 폐기. 재시작 지연은 ADR-005 D1 유예·가드로 | ADR-001 D1·TASK-001 코드는 4xx를 모두 폐기(검토 [23]). "재시작 유예에 포함"이 정의되지 않았음(검토 [2]) |
| 2026-11-20 | D1: Hub Service `clusterIP` 고정 | CoreDNS 장애 시 전 노드 Unreachable 오탐, 환경변수는 다른 Namespace에 주입 안 됨(검토 [9]) |
| 2026-11-20 | D8: 보류 표기 | 나머지 결정의 승인을 막지 않게 함(검토 [21]) |

- 위 변경은 승인 전(`Proposed`)에 한 것이다. 2026-11-20 사람이 `Accepted`로 승인했다(D8 보류). 검토 기록: [adr-review-2026-11-20.md](../architecture/adr-review-2026-11-20.md). 사람이 권고를 일괄 채택했다(2026-11-20).
