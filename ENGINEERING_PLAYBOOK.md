# ENGINEERING_PLAYBOOK

> Project: `k3s-ha-observer`  
> Version: 0.3  
> Status: Draft — human approval required  
> Owner: Project owner (Human, 최종 의사결정자)  
> Environment: UTM K3s 3-node HA (Embedded etcd), v1.36.4+k3s1, Online Boutique (ARM64, 10 services)

## 0. 이 문서의 위치와 로딩 정책

| 문서 / 설정 | 역할 |
|---|---|
| `ENGINEERING_PLAYBOOK.md` (이 문서) | 사람과 AI가 함께 따르는 개발 운영 정책. 상세 정책과 배경의 기준 문서 |
| `CLAUDE.md` | 프로젝트 개요, 항상 지켜야 할 핵심 규칙, 문서 위치 **[계획]** |
| `.claude/` 설정 | Permission, Hook, Sandbox 등 정책의 실제 강제 **[계획]** |

- 이 문서는 Claude Code 기본 컨텍스트에 자동으로 로드하지 않는다. CLAUDE.md에서는 일반 Markdown 링크로만 참조하고 `@ENGINEERING_PLAYBOOK.md` 방식의 Import는 사용하지 않는다.
- AI는 작업에 필요한 섹션만 읽는다. 전체를 읽는 경우는 이 문서를 개정할 때로 한정한다.
- 항상 지켜야 하는 핵심 규칙만 CLAUDE.md에 짧게 중복 작성하고, 각 규칙에 이 문서의 출처 섹션 번호를 붙인다. 두 문서가 다르면 이 문서가 기준이다. **[계획]**
- 섹션 번호는 참조 기준이므로 v0.3 이후에는 개정 시 번호 변경을 최소화한다.
- **[계획]** 표시는 아직 구현되지 않은 항목이다. 표시가 없는 항목은 이 문서 승인 시점부터 적용되는 운영 정책이다.
- 기술적 강제와 그 검증이 끝나기 전까지 확인된 통제는 사람의 검토뿐이다. 정책 문장이 있다고 해서 강제되고 있다고 간주하지 않는다.

## 1. 기본 원칙

- 사람은 아키텍처·기술 결정, Task 승인, 완료 판정의 최종 책임자다.
- AI(Claude Code)는 승인된 범위 안에서 조사, 문서화, 구현, 검증을 보조한다.
- 공식 기록은 Git으로 관리되는 문서와 코드다. 대화 기록은 공식 기록이 아니다.
- 자동화는 반복 작업과 검증 부담을 줄이는 수단이며 사람의 판단과 승인을 대체하지 않는다.
- 과제 요구사항(§2)을 하네스·자동화 작업보다 우선한다.

## 2. 과제 고유 제약

- 기존 애플리케이션(Online Boutique) 소스코드를 수정하지 않는다. 대상은 외부에서 관측한다.
- Prometheus·Grafana를 핵심 수집·저장·표시 기능으로 사용하지 않는다.
- Monitoring Agent, Metrics Collector, Detection Engine, Dashboard는 직접 구현한다.
- "무수정 관찰"의 경계가 불명확한 변경(예: 대상 manifest 수정, 사이드카 주입, 대상 네임스페이스 정책 변경)은 임의로 결정하지 않고 ADR로 먼저 확정한다.
- AI의 진단용 Metrics API 조회(§7 Level 1)와 별개로, 제품이 metrics-server 등 기존 수집 컴포넌트에 의존할지는 ADR로 확정한다.

## 3. 세션과 의사결정

| Session | 책임 | 하지 않는 것 |
|---|---|---|
| Planning | 아키텍처 대안·트레이드오프 비교, ADR 초안 작성 | 기술 결정 확정, 제품 코드 구현 |
| Design | 승인된 방향을 실행 가능한 Task로 구체화 | Task 승인, 범위 임의 확대 |
| Development | 승인된 Task 하나 구현, 검증 증거 제출 | 미승인 Task 착수, 범위 밖 변경 |

- 새로운 기술 결정이 없는 작은 작업은 Planning과 Design을 한 세션에서 수행할 수 있다. 결정이 포함되면 ADR을 먼저 작성한다.
- 개발 중 새로운 기술 결정이나 범위·인터페이스 변경이 필요하면 작업을 멈추고 Task를 `BLOCKED`로 표시한 뒤 사람에게 확인한다.
- 세션 간 맥락은 전체 대화가 아니라 승인된 ADR, 해당 Task, 현재 Git 상태로 전달한다.

**ADR**

- 중요한 기술 결정은 `docs/decisions/ADR-*.md`에 기록한다. 상태는 `Proposed`, `Accepted`, `Superseded`를 사용한다.
- AI가 작성한 ADR은 초안이다. 사람이 `Accepted`로 승인하기 전에는 구현 근거로 쓰지 않는다.

## 4. Task 관리

필수 항목: **Objective, Scope / Out of Scope, Acceptance Criteria, Test Plan, Expected Evidence**.  
배경, 인터페이스, 보안 고려사항 등은 필요한 Task에만 추가한다.

| 상태 | 의미 | 전환 주체 |
|---|---|---|
| `DRAFT` | 작성 중 | AI 또는 사람 |
| `APPROVED` | 구현 승인 | **사람 결정** (기록은 Claude 가능, 아래) |
| `IN_PROGRESS` | 구현 중 | AI |
| `VERIFYING` | 검증·리뷰 중 | AI |
| `DONE` | 완료 판정 | **사람 결정** (기록은 Claude 가능, 아래) |
| `BLOCKED` | 결정·변경 승인 대기 | AI 또는 사람 |
| `CANCELLED` | 중단 | **사람 결정** (기록은 Claude 가능, 아래) |

- 기본 흐름: `DRAFT → APPROVED → IN_PROGRESS → VERIFYING → DONE`. 검증 실패 시 `VERIFYING → IN_PROGRESS`로 되돌린다.
- `APPROVED` 전에는 개발을 시작하지 않는다.
- `APPROVED`·`DONE`·`CANCELLED`는 사람이 결정한다. Claude는 사람이 그 Task와 상태를 지목해 명시적으로 결정한 경우에만 기록한다. Claude가 스스로 판단해 이 상태로 바꾸지 않는다.
- 결정 기록은 다른 변경과 분리된 Commit으로 남기고, 상태 옆에 `(날짜, Human)`을 적는다. `DONE`은 사람이 §9 증거를 검토한 뒤에만 결정한다.
- Task는 하나의 검토 가능한 기능 단위로 유지한다. 파일 생성이나 사소한 수정만으로 Task를 만들지 않는다.
- 완료 Task는 `docs/tasks/completed/`로 옮긴다.

## 5. Git Workflow

1. Claude가 `APPROVED` Task를 구현한다.
2. 테스트를 실행하고 실제 결과를 보고한다.
3. Claude가 관련 파일만 Stage하고 `git diff --cached`를 확인한 뒤 작업 브랜치에 Commit한다. Commit에는 별도 승인이 필요 없다(원격에 반영되지 않으므로).
4. 변경 파일 목록, Git Diff, Commit 결과와 `git status`를 보고한다.
5. 사람이 변경 사항을 검토하고 Push를 승인한다.
6. 승인 후 Claude가 Push, PR 생성, PR 머지를 차례로 실행하고 결과(PR 번호, 머지 커밋, `main` 상태)를 보고한다. Push 승인 한 번이 이 세 동작을 포함한다.

- `git add .` / `git add -A`로 전체를 Stage하지 않는다. 변경 목적과 관련된 파일만 경로를 지정해 Stage한다.
- Commit 전에 `git diff --cached`로 시크릿과 의도하지 않은 파일 포함 여부를 확인한다. (자동 Secret Scan **[계획]**)
- 강제 Push(`--force`, `--force-with-lease`, `+refspec`)와 공유된 이력의 재작성은 금지한다.
- 한 번의 Push 승인은 승인받은 브랜치의 Push·PR 생성·머지 한 번에만 유효하다. 승인 뒤 Commit을 추가하면 다시 승인받는다.
- PR이 충돌·검사 실패로 머지되지 않으면 멈추고 보고한다. 충돌 해결이나 재Push는 새 승인으로 한다.
- Claude는 클라우드 작업 공간의 저장소 복제본에서 Commit·Push한다. 사람의 로컬 저장소는 머지 뒤 `pull`로 맞춘다.
- Push용 자격 증명은 이 저장소 범위로 제한하고, 노드 접근용 SSH 키와 분리한다.

### 5.1 브랜치 전략

- `main`에는 사람이 검토하고 승인한 변경만 들어간다. PR 머지는 사람의 Push 승인(§5)을 받은 뒤 Claude가 실행한다.
- 검토 단위별로 브랜치를 만들고 PR로 `main`에 머지한다.

| 작업 | 브랜치 | 비고 |
|---|---|---|
| ADR 작성·수정 | `docs/adr-NNN-<slug>` | `Proposed` 상태로 머지할 수 있다. `Accepted` 전환은 사람이 결정하고, Claude는 그 결정을 내용 수정과 분리된 Commit으로 기록한다(`Accepted (날짜, Human)`) |
| Task 구현 | `task/NNN-<slug>` | 필수. PR에 테스트 결과와 Acceptance Criteria별 증거를 남긴다(§9) |
| 정책 문서 변경 (Playbook, CLAUDE.md 등) | `docs/<slug>` | §13에 따라 사람이 승인한다 |
| 오탈자 등 사소한 문서 수정 | `main` 직접 Commit 허용 | 의미가 바뀌는 수정은 제외한다 |

- 브랜치 하나에는 검토 단위 하나(ADR 하나, Task 하나, 정책 변경 하나)만 담는다.
- 브랜치는 짧게 유지하고 머지 후 삭제한다.
- PR 설명에는 관련 ADR·Task, 변경 요약, 검증 결과를 적는다. 외부 AI 리뷰(§6.3) 결과는 PR에 첨부할 수 있다.
- 위 Commit·Push 승인 규칙은 브랜치 Commit과 Push에도 똑같이 적용한다.

## 6. 보안 기본 원칙

### 6.1 통제 계층

| 계층 | 역할 | 상태 |
|---|---|---|
| 자격 증명 격리 | AI가 관리자 권한 자체를 갖지 못하게 함 | 사람이 관리하는 정책만 적용. 기술적 검증 전 **[계획]** |
| Kubernetes RBAC | Level별 실제 권한 경계 (§7) | **[계획]** |
| Namespace 보호 | Pod Security Admission, ResourceQuota, NetworkPolicy (§7, §8) | **[계획]** |
| OS Sandbox (Bash) | Shell과 하위 프로세스의 파일·네트워크 접근 제한 | **[계획]** |
| Permissions, Hooks | 실수 방지, 실행 전 사람 확인 (보조) | **[계획]** |

- 실제 보안 경계는 자격 증명 격리, RBAC, Namespace 보호, OS Sandbox다. Permission과 Hook은 명령 문자열 기준으로 동작해 우회될 수 있으므로 보조 통제로만 쓴다.
- Bash Sandbox는 Read/Edit/Write 도구, Hook, MCP 서버에 적용되지 않는다. 이들은 Permission 규칙으로 따로 제한한다.
- 기술적 강제가 적용되기 전까지, Claude Code 실행 환경에서 관리자 kubeconfig가 기본 경로(`~/.kube/config`)나 `KUBECONFIG` 환경변수로 노출되지 않게 한다.
- 자격 증명 격리는 검증 후에만 "적용"으로 표시한다. 검증 방법: Claude Code 실행 환경에서 관리자 kubeconfig와 노드 SSH 키를 읽거나 사용할 수 없고, 현재 kubectl 인증 주체가 AI 전용 ServiceAccount임을 확인한 뒤 결과를 기록한다. **[계획]**

### 6.2 저장소와 시크릿

- `.env`, kubeconfig, SSH·TLS 개인 키, API Token, 실제 개인정보를 Git에 포함하지 않는다. 예시 설정에는 가짜 값만 쓴다.
- `.gitignore`만을 보안 통제로 보지 않는다.
- 시크릿이 노출되면 파일 삭제로 끝내지 않고 해당 자격 증명을 폐기·교체한다.

### 6.3 외부 AI 리뷰 (Gemini Pro)

- 외부 서비스에 전달하는 코드·Diff·로그에서는 시크릿과 노드 접근 정보를 제거한다.
- 외부 리뷰 결과는 검토 의견이다. 완료 판정의 근거는 실행 증거와 사람의 검토다.

### 6.4 정책·설정 보호

- AI는 이 문서, `.claude/settings*.json`, Permission 규칙, Hook 스크립트를 임의로 변경하지 않는다. (강제: Permission deny **[계획]**)
- Hook 스크립트는 사용자 권한으로 실행되는 코드다. 사람이 내용을 검토한 뒤 활성화한다.

## 7. Kubernetes 권한 모델 [계획]

AI의 클러스터 접근은 4단계로 나눈다. **RBAC**는 무엇을 할 수 있는지를 정하는 실제 경계이고, **Claude Code Permission**은 실행 전에 사람이 확인하는 절차다. 전용 ServiceAccount가 준비되기 전에는 AI가 클러스터에 직접 접근하지 않고, 사람이 정제한 명령 출력만 제공한다.

### 7.1 Namespace

| Namespace | 용도 | AI 권한 |
|---|---|---|
| `observer-dev` | 개발·테스트 | Level 1 조회 + Level 2 쓰기 |
| `observer-system` | 운영용 Agent·Collector·Dashboard | Level 1 조회. 배포·변경은 Level 3 |
| `online-boutique` | 기존 관측 대상 | Level 1 조회. 변경은 Level 3 |
| `kube-system` | Kubernetes 핵심 시스템 | 조회 범위는 ADR로 확정. 변경 없음 |

Online Boutique가 현재 다른 Namespace에 배포돼 있다면, 이전 여부는 Level 3 작업으로 사람이 결정한다.

### 7.2 Level 1 — Diagnose (조회·진단)

AI가 전용 ServiceAccount로 클러스터 상태를 직접 조회하고 분석한다.

- 허용: Node·Pod 상태, Deployment·ReplicaSet·Service, Events, Metrics API(`metrics.k8s.io`), 필요한 Namespace의 Pod Logs, 리소스 설정과 상태
- 금지: Secret `get/list/watch`, `nodes/proxy`, `pods/exec`·`pods/attach`·`pods/portforward`, `serviceaccounts/token`, 모든 쓰기 동사
- Cluster-wide 권한은 Node, Node Metrics 같은 cluster-scoped 리소스 조회로 한정한다. Namespace 리소스는 Namespace별 RoleBinding으로 부여한다.
- 토큰은 단기 발급(`kubectl create token --duration`)하고 사람이 관리한다. 부여한 권한은 `kubectl auth can-i --list`로 확인해 기록한다.
- 조회 결과(로그·이벤트·ConfigMap)도 운영 정보이므로 외부 공유 전에 정제한다.

### 7.3 Level 2 — Develop (`observer-dev` 제한적 변경)

AI가 `observer-dev`에서 필요한 리소스를 생성·수정하고 배포한다.

- 쓰기 권한은 `observer-dev`의 RoleBinding으로만 부여한다. 대상은 Deployment, Service, ConfigMap 등 필요한 리소스로 한정하며, 최종 리소스·동사 목록은 ADR로 확정한다.
- 부여하지 않는 권한: Secret, ServiceAccount, Role/RoleBinding, NetworkPolicy, ResourceQuota/LimitRange, Namespace 및 그 라벨(PSA 라벨 포함), CRD·Admission Webhook
- 민감한 Secret을 `observer-dev`에 저장하지 않는다.
- Deployment 변경과 배포 명령(`kubectl apply/delete/rollout` 등)은 실행 전에 Claude Code Permission(`ask`)으로 사람의 확인을 받는다. Namespace 한정은 RBAC가 보장하며, 명령 문자열 패턴으로 판단하지 않는다.

**Level 2 활성화 전제 조건** — 아래가 모두 적용되고 검증되기 전에는 Level 2 권한을 부여하지 않는다. 적용은 사람이 한다(Level 3).

1. **Pod Security Admission `restricted` enforce**: Pod 생성 권한이 있으면 privileged·hostPath·hostNetwork Pod로 노드 권한을 얻을 수 있다.
2. **Secret 없음**: Pod 생성 권한만 있으면 Secret 조회 권한 없이도 같은 Namespace의 Secret을 볼륨·환경변수로 마운트해 읽을 수 있다.
3. **ResourceQuota와 LimitRange 적용**: UTM 단일 호스트에서 개발 워크로드가 자원을 잠식하면 Online Boutique 실험에서 오탐이 생긴다.
4. **NetworkPolicy Default Deny 적용과 검증**: AI가 만든 워크로드가 관측 대상과 클러스터 내부로 임의로 통신하지 못하게 한다.
   - `podSelector: {}`로 Namespace의 모든 Pod를 선택하고, `policyTypes`에 Ingress와 Egress를 모두 지정한 Default Deny 정책을 적용한다.
   - DNS(`kube-system` CoreDNS, UDP/TCP 53)와 실제 필요한 서비스 통신만 별도 정책으로 허용한다.
   - 허용 경로 성공과 차단 경로 실패(Namespace 내부 Pod 간, `online-boutique` 방향, 외부 방향 등)를 테스트하고, Readiness Probe가 계속 통과하는지 확인해 증거로 남긴다(§9).
5. **ServiceAccount 무권한 확인**: AI는 ServiceAccount를 만들 수 없지만, Pod spec에서 Namespace의 어떤 ServiceAccount든 지정할 수 있다. 따라서 `observer-dev`의 **모든** ServiceAccount가 AI 권한 범위 밖의 권한을 갖지 않아야 한다.
   - 각 ServiceAccount에 대해 `kubectl auth can-i --list --as=system:serviceaccount:observer-dev:<name>` 결과를 기록하고, 이를 참조하는 RoleBinding·ClusterRoleBinding이 없는지 확인한다.
   - 이후 사람이 `observer-dev`에 ServiceAccount나 바인딩을 추가하면 이 확인을 다시 수행한다.
   - 가능하면 `default` ServiceAccount의 Token 자동 Mount를 비활성화한다(`automountServiceAccountToken: false`). Pod spec 설정이 이를 덮어쓸 수 있으므로, 보안 경계는 Token 미노출이 아니라 ServiceAccount 무권한이다.

Monitoring Agent처럼 hostPath·hostNetwork·hostPID가 필요한 워크로드는 `restricted`에서 실행할 수 없다. 이런 워크로드를 어디서 개발·검증하고 배포할지는 ADR로 확정한다.

### 7.4 Level 3 — Operate (AI 제안, 사람 승인·실행)

AI는 명령과 실행 절차, 롤백 방법을 제안할 수 있다. 실행은 사람이 승인하고 직접 한다. AI 계정에는 이 작업들의 RBAC 권한이 없다.

- `observer-system` 배포·변경, `online-boutique` 리소스 변경
- `observer-dev` 보호 설정(PSA 라벨, ResourceQuota, LimitRange) 적용
- NetworkPolicy 적용·변경과 이를 이용한 장애 실험
- Pod 강제 삭제, Node Drain
- tc netem 네트워크 장애 주입, Node Failure 실험
- K3s 서비스 재시작
- Agent·Collector용 Namespace 범위 RBAC 적용

### 7.5 Level 4 — Infrastructure Admin (사람만)

- etcd 멤버 및 Quorum 변경, K3s Server 설정 변경
- Cluster-wide RBAC 변경, AI 계정 권한 부여·변경
- 노드 SSH 및 root 접근, VM 정지·삭제
- 관리자 인증 정보 및 Secret 관리

AI 세션은 이 레벨의 자격 증명(관리자 kubeconfig, 노드 SSH 키)에 접근할 수 없어야 한다.

### 7.6 Level별 통제 대응

| Level | RBAC | Claude Code Permission |
|---|---|---|
| 1 | Diagnose ServiceAccount | `kubectl get/describe/logs/top` 허용 |
| 2 | `observer-dev` RoleBinding | 변경 명령 `ask` |
| 3 | AI 계정에 권한 없음 | 실행 `deny`. AI는 명령·절차를 제안만 함 |
| 4 | AI 계정에 권한 없음 | `deny` (`ssh`, `scp`, `utmctl`, `k3s`, `etcdctl`, `systemctl` 등) |

ServiceAccount 구성(Level 1·2 단일 계정 또는 분리)은 ADR로 확정한다.

### 7.7 프로젝트 워크로드 권한

- Monitoring Agent 등 직접 구현하는 워크로드도 최소 권한 RBAC를 사용한다.
- `nodes/proxy`는 GET만으로도 kubelet을 통한 Pod 내 명령 실행이 가능하므로 기본적으로 부여하지 않는다. 노드 지표는 `nodes/stats`, `nodes/metrics` 등 세분 권한을 우선 검토하고, 수집 경로와 권한은 ADR로 확정한다.

## 8. NetworkPolicy [계획]

### 8.1 목적

- Pod 간 통신 허용 범위 제한, Namespace 간 네트워크 격리
- 불필요한 Ingress / Egress 차단, 서비스별 최소 통신 권한 적용
- 장애나 침해 발생 시 영향 범위 제한(Blast Radius Reduction)

### 8.2 초기 설계 방향

1. `observer-dev`에는 Ingress·Egress Default Deny를 적용한다. Level 2 활성화 전제 조건이다(§7.3).
2. DNS는 `kube-system`의 CoreDNS(`k8s-app: kube-dns`)로 가는 UDP/TCP 53 Egress를 명시적으로 허용한다.
3. Agent ↔ Collector ↔ Dashboard 간 필요한 통신만 허용한다.
4. Online Boutique 서비스 간 통신 관계를 먼저 파악한다. Agent의 Probe 경로도 포함한다. 정책이 Probe를 막으면 대상 서비스가 DOWN으로 오탐된다.
5. 기존 Online Boutique에 Default Deny를 무작정 적용하지 않는다.
6. `kube-system`에는 정책을 임의로 추가하거나 수정하지 않는다.
7. 실제 적용 전에 서비스 통신과 Health Check 영향도를 검증한다.

- Default Deny Egress는 DNS와 외부 API 연결도 막으므로 필요한 통신을 먼저 식별한다. 이미지 Pull은 노드의 containerd가 수행하므로 Pod Egress 정책과 무관하다.
- Kubernetes API 접근이 필요한 Pod(예: Collector의 Pod 목록 조회)는 API Server(노드 IP:6443)로 가는 Egress를 별도로 허용해야 한다.
- Namespace 간 규칙은 자동 부여되는 `kubernetes.io/metadata.name` 라벨로 지정한다. `observer-dev`에서는 AI가 Pod 라벨을 정할 수 있으므로, Namespace 내부의 라벨 기반 규칙은 AI가 만든 워크로드 사이의 경계가 되지 않는다.

### 8.3 K3s 환경 고려사항

- K3s 내장 NetworkPolicy Controller(kube-router 기반)를 우선 활용한다. 별도 CNI나 컨트롤러를 추가하기 전에, 내장 컨트롤러가 비활성화(`--disable-network-policy`)되거나 다른 CNI로 대체돼 있지 않은지 먼저 확인한다. 서버 설정 확인은 Level 4 작업이다.
- NetworkPolicy가 API 객체로 생성됐다는 사실만으로 차단이 적용됐다고 판단하지 않는다. 허용 테스트와 차단 테스트를 쌍으로 수행하고 결과를 증거로 남긴다.
- 주의사항:
  - hostNetwork Pod에는 정책이 적용되지 않으며, 이 Pod에서 나간 트래픽은 노드 IP로 보인다.
  - NodePort·LoadBalancer(ServiceLB) 경유 트래픽은 노드 경유 NAT로 출발지 IP가 바뀔 수 있어 `ipBlock` 규칙이 기대대로 동작하지 않을 수 있다.
  - 노드에서 출발하는 kubelet Health Check의 허용 여부는 구현에 따라 다르므로, 적용 후 Readiness 변화를 확인한다.
  - 정책 적용 시 이미 맺어진 연결은 구현에 따라 유지될 수 있다. Online Boutique는 장기 gRPC 연결을 사용하므로 E4 실험에서 차단 효과가 즉시 나타나지 않을 수 있다.

### 8.4 DDoS 방어와의 구분

- NetworkPolicy는 클러스터 내부 트래픽의 허용 목록이다. 트래픽이 노드에 도달한 뒤 평가되므로, 외부 인터넷의 대규모 Volumetric DDoS로 인한 대역폭·노드 포화를 막는 해결책이 아니다.
- 외부 공격 방어는 별도 계층으로 정의한다: CDN, WAF, Cloud DDoS Protection, Load Balancer, Rate Limiting, Connection·Request 제한.
- 현재 UTM 로컬 환경에서는 이 외부 방어 계층을 구축하지 않는다. 이 프로젝트는 NetworkPolicy를 통한 내부 트래픽 통제와 세그먼테이션을 우선한다.
- 이 프로젝트에서 과부하와 요청 폭주는 방어 대상이 아니라 탐지 대상이다(E1 등). 대상 앱 수정 금지(§2)에 따라 앱 수준 Rate Limiting도 범위 밖이다.
- 향후 AWS 등 Public Cloud로 이전하면 Edge DDoS Protection을 별도 아키텍처로 검토한다.

## 9. 검증과 증거

- AI의 자체 보고만으로 Task 완료를 인정하지 않는다. 실행하지 않은 테스트를 통과했다고 보고하지 않는다.
- 테스트는 요구사항 또는 회귀 위험과 연결한다. 정적 검사, 단위 테스트, 통합 테스트, 실제 클러스터 실험을 구분해 보고한다.

**완료 보고 필수 항목**

- 변경 파일 목록, 주요 코드 변경 내용, Git Diff 요약
- 실제 실행한 테스트 명령, 종료 코드, 결과(실패 포함)
- Acceptance Criteria별 충족 여부와 증거
- 보안 영향 및 권한 변경 여부
- 알려진 제한사항과 후속 작업

**장애 실험(E1~E5) 기록 항목**

- 기록 시각: 장애 주입, 장애 탐지, 복구 시작, 실제 복구, 복구 감지
  - 복구 시작: 사람이 복구 조치를 한 시각. Kubernetes 자동 재시작처럼 조치가 없으면 장애 주입 시각
  - 실제 복구: 탐지 엔진과 독립된 기준으로 서비스가 정상화된 시각(예: 외부 요청 루프의 성공 재개, Pod Ready 전환)
  - 복구 감지: 탐지 엔진이 RECOVERED 이벤트를 기록한 시각
- 지표
  - Detection Latency = 장애 탐지 − 장애 주입
  - Recovery Time = 실제 복구 − 복구 시작 (시스템이 회복하는 데 걸린 시간)
  - Recovery Detection Latency = 복구 감지 − 실제 복구 (탐지 엔진이 회복을 알아채는 데 걸린 시간)
- False Positive / False Negative
- 실행 명령과 원본 출력, 필요 시 Dashboard 스크린샷
- 시각은 한 기준 시계로 기록하고, 노드 간 시간 오차를 함께 남긴다.

**권한·정책 검증 증거**

- RBAC: AI 계정과 `observer-dev`의 모든 ServiceAccount에 대한 `kubectl auth can-i --list` 결과, 금지 동작이 실제로 거부되는 결과
- 자격 증명 격리: Claude Code 실행 환경에서 관리자 kubeconfig·SSH 키 접근이 실패하는 결과와 현재 kubectl 인증 주체
- NetworkPolicy: 허용 경로 성공과 차단 경로 실패를 함께 보여 주는 명령과 원본 출력

AI가 작성한 검증 스크립트의 PASS만으로 실험 성공을 판정하지 않는다. 사람이 재현할 수 있는 명령과 원본 증거를 남긴다.

## 10. 트러블슈팅

사람이 주도하고, AI는 증거 분석과 가설 검증을 보조한다.

1. **STOP** — 추가 변경을 멈추고 현재 Git 상태를 기록한다.
2. **REPRODUCE** — 가능한 한 변경 없이 재현한다. 장애 주입이 필요하면 사람이 실행한다(§7 Level 3).
3. **OBSERVE** — 기대 결과와 실제 결과를 구분하고 로그·이벤트·메트릭·설정·시각을 수집한다. 민감정보는 정제한다.
4. **HYPOTHESIS** — 사람이 가설을 세우고 AI에게 반론과 대안을 요청한다. 사람이 가설을 세우기 어려우면 AI가 복수의 가설을 먼저 제안할 수 있다.
5. **EXPERIMENT** — 한 번에 하나의 변수만 바꾸고 변경 전 상태와 결과를 기록한다. Level 3 이상의 시스템 변경은 사람이 승인·실행한다.
6. **ROOT CAUSE** — 원인, 근거, 해결, 재발 방지, 남은 불확실성을 기록한다.

- 동일한 가설로 두 차례 수정에 실패하면 중단하고 재분석한다.
- 세션을 바꿀 때는 전체 대화 대신 Incident Handoff(재현 절차, 증거, 배제한 가설, 현재 Git 상태)를 전달한다.

**분산 시스템 점검 항목**

- 노드 간 시간 동기화 상태(NTP offset)
- 실험 전 기준선: 노드 Ready, etcd member 상태, Pod 배치, 정상 상태 지표
- 관측자 자체의 장애: Agent·Collector가 장애 노드에 있었는지 확인한다. 원인을 단정할 수 없으면 `Unreachable` / `Suspected`로 표현한다.
- 노드 장애 실험은 나머지 두 노드가 정상임을 확인한 뒤 한 번에 한 노드만 중단한다(Embedded etcd Quorum 유지). 실험마다 롤백 명령을 미리 적어 둔다.

## 11. 컨텍스트와 기록

- 세션 시작 시 전체 문서를 읽지 않는다. 지정된 Task, 직접 참조하는 ADR, 이 문서의 관련 섹션만 읽는다.
- 완료 Task는 기본 컨텍스트에 자동으로 로드하지 않는다.
- 중요한 결정, 장애 실험 결과, 운영 절차는 대화가 끝나기 전에 저장소 문서로 남긴다.
- 코드 동작과 문서가 다르면 코드와 검증 결과를 기준으로 문서를 갱신한다.

## 12. Claude Code 하네스 [계획]

하네스는 필요해질 때 하나씩 도입한다. 아래 항목은 모두 아직 구현되지 않았다.

| 구성 | 초기 범위 | 원칙 |
|---|---|---|
| CLAUDE.md | 프로젝트 개요, 핵심 규칙(§2, §3, §5, §6, §7 요약), 문서 위치 | 이 문서는 일반 링크로만 참조하고 Import하지 않는다 (§0) |
| Skills | `create-task`, `implement-task`, `verify-task` | 구현·배포 등 부작용이 있는 Skill은 사용자가 명시적으로 호출할 때만 실행한다. Skill 문구는 권한 통제를 대체하지 않는다 |
| Hooks | `PreToolUse`: Level 3·4 명령, 강제 Git, 파괴적 Shell 명령 차단 및 Level 2 변경 명령 승인 요청 / `PostToolUse`: 포맷, YAML 파싱 등 가벼운 검사 | PostToolUse는 이미 실행된 작업 뒤에 동작하므로 사전 차단 수단이 아니다. 파일 수정마다 전체 테스트를 실행하지 않는다 |
| Sub-agent | Read-only `independent-reviewer` | 도구는 Read/Grep/Glob로 제한하고 Diff는 파일로 전달받는다. 별도 컨텍스트일 뿐 OS Sandbox가 아니다 |
| Rules | 만들지 않음 | 같은 위반이나 리뷰 지적이 반복되면 해당 규칙만 `.claude/rules/`로 분리한다 |

추가 도입 시점:

- `log-investigator` Sub-agent: 장애 실험(E1~E5)을 시작할 때
- `troubleshoot` Skill: 반복되는 장애 분석 절차가 생겼을 때
- manifest 사전 검사는 클러스터에 접근하지 않는 오프라인 도구로 한다. `kubectl --dry-run=server`는 Level 2 범위(`observer-dev`) 밖에서 사용하지 않는다.

## 13. 변경 관리

- 이 문서와 보안 설정의 변경은 사람이 검토·승인하고 Git Diff로 관리한다.
- 개발 세션은 정책, Hook, Permission, RBAC를 완화하지 않는다. 변경이 필요하면 이유, 영향 범위, 보안 영향, 검증 방법을 제안한다.
- 일정이나 범위가 바뀌어도 보안 원칙과 사람의 최종 승인 원칙은 유지한다.

---

## References

- [Claude Code settings and permissions](https://code.claude.com/docs/en/settings)
- [Claude Code hooks](https://code.claude.com/docs/en/hooks)
- [Claude Code skills](https://code.claude.com/docs/en/skills)
- [Claude Code sub-agents](https://code.claude.com/docs/en/sub-agents)
- [Claude Code sandboxing](https://code.claude.com/docs/en/sandboxing)
- [Kubernetes v1.36: Fine-Grained Kubelet API Authorization GA](https://kubernetes.io/blog/2026/04/24/kubernetes-v1-36-fine-grained-kubelet-authorization-ga)
- [Kubernetes Network Policies](https://kubernetes.io/docs/concepts/services-networking/network-policies/)
- [Kubernetes Pod Security Admission](https://kubernetes.io/docs/concepts/security/pod-security-admission/)
