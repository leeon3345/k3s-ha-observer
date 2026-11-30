# ADR-003: Node·Container 메트릭 수집 경로

- Status: Accepted (2026-11-17, Human)
- Date: 2026-11-17
- Deciders: Human (최종), AI (초안)
- Related: [ADR-001](ADR-001-observer-architecture.md) D3 (Accepted), [ADR-004](ADR-004-k8s-api-access.md) D2·D3 (Accepted), [ADR-010](ADR-010-go-build-image.md) TLS 메모 (Accepted), [ADR-011](ADR-011-observed-communication.md) D5 (Accepted), [cluster-baseline.md](../baseline/cluster-baseline.md), [adr-003-review-log.md](../architecture/adr-003-review-log.md), 후속 ADR-006(E1 규칙)·ADR-008(Agent RBAC·PSA)

## Context

과제 문서 §4는 Monitoring Agent가 "노드 및 컨테이너/Pod CPU·메모리·네트워크 I/O"를 수집하라고 하고(기본 "Agent·메트릭 수집" 25점), §3은 "수집·분석·UI 기능은 직접 구현"이라고 한다. 금지 대상으로 명시된 것은 Prometheus·Grafana다. E1(CPU Overload)의 1차 신호도 여기서 나온다.

정해야 할 것은 (1) 어디서 읽는가, (2) 그 때문에 주 Agent에 어떤 권한이 필요한가(ADR-011 D5가 넘김: hostPath·hostPID 필요 여부), (3) metrics-server에 의존하는가(Playbook §2)다.

사실 (기준선 2026-11-09)

- cgroup v2, containerd 2.3.4, K3s v1.36.4. metrics-server v0.9.0이 떠 있다.
- kubelet(10250)은 토큰 인증·권한 확인을 한다: metrics-server 토큰으로 `/stats/summary`는 3노드 모두 `403`, `/metrics/resource`는 `200`이었다. 즉 `/stats/summary`는 metrics-server가 가진 권한과 다른 권한(`nodes/stats`)을 요구한다.
- Summary의 측정 시각은 재조회 때 약 6초 간격으로 갱신됐다(관찰 1회).
- Summary 응답에 Pod별 네트워크 I/O가 들어 있는지는 기준선에 기록되지 않았다(V1).

사람이 정한 것 (2026-11-17): 혼합안(Pod·컨테이너는 kubelet, 노드 CPU·메모리는 `/proc` 직접).

## Options

| Option | 장점 | 단점 / 위험 |
|---|---|---|
| A. kubelet Summary만 | 구현이 가장 적음. Pod 이름·Namespace가 응답에 있음. hostPath·hostPID 불필요 | 전부 kubelet이 가공한 값이라 "직접 수집" 근거가 약함. 갱신 간격이 수 초 |
| **B. 혼합: Pod·컨테이너·네트워크는 kubelet Summary, 노드 CPU·메모리는 `/proc` 직접 (채택)** | 직접 수집을 보여 주면서 필수 지표를 채움. 권한은 A와 같음(가정, V2). 노드 값은 원하는 주기로 읽음 | 수집 경로가 둘. 노드 값의 두 출처가 어긋날 수 있음 |
| C. cgroup v2·`/proc` 직접 | 직접 수집 근거가 가장 강함. 1초 해상도, throttling 카운터 | cgroup 경로 해석, Pod netns별 네트워크 읽기(hostPID 가능성), hostPath → PSA `privileged`. Linux 전용 코드. 구현·테스트가 A의 2\~3배(추정) |
| D. metrics-server(`metrics.k8s.io`) | Agent 권한 없음 | 기존 수집 컴포넌트에 의존(Playbook §2). 네트워크 I/O 없음. Agent가 수집하지 않게 됨 |
| E. kubelet `/metrics/resource` | 권한이 좁음(`nodes/metrics`) | CPU·메모리뿐, 네트워크 없음. Prometheus 텍스트 형식 파싱 필요 |

## Decision

결정 (Accepted, 2026-11-17, Human)

### D1. 수집 경로

| 대상 | 지표 | 출처 | 비고 |
|---|---|---|---|
| 노드 | CPU 사용률 | `/proc/stat` 누적값의 차분 | Agent가 직접 계산 |
| 노드 | 메모리(전체·가용), swap 사용 | `/proc/meminfo` | 기준선 #7(master-1 swap 증가) 추적용으로 swap 포함 |
| 노드 | 네트워크 I/O | kubelet Summary `node.network.interfaces[]` | 컨테이너의 `/proc/net/dev`는 Pod 자신의 netns 값이라 쓸 수 없음. 노드 쪽에는 합계 값이 없고 인터페이스 목록(`enp0s1`·`flannel.1`·`cni0`)만 있다(V1). 노드 NIC는 `enp0s1`이며, 어느 인터페이스를 쓸지는 설정값으로 둔다 |
| 노드 | 디스크 사용량 | kubelet Summary `node.fs` | 구두 요구사항의 "디스크". 문서 버전에는 없음. 포함한다(사람 결정 2026-11-17) |
| Pod·컨테이너 | CPU | kubelet Summary의 누적 CPU 시간 차분 | D3 |
| Pod·컨테이너 | 메모리(working set) | kubelet Summary | |
| Pod | 네트워크 I/O(rx·tx 바이트 누적) | kubelet Summary `pods[].network` | 컨테이너 단위는 없음. hostNetwork Pod의 값은 의미가 다를 수 있음(V1) |

- Agent는 자기 노드의 kubelet만 호출한다: `https://<status.hostIP>:10250/stats/summary`(주소는 downward API).
- metrics-server에 의존하지 않는다. `metrics.k8s.io`를 제품 코드에서 호출하지 않는다.
- cAdvisor의 throttling 지표(`/metrics/cadvisor`)는 쓰지 않는다. E1은 "CPU 사용량 / limit" 비율로 판정한다(규칙은 ADR-006).

### D2. 권한 (ADR-011 D5의 질문에 대한 답)

- 주 Agent는 **hostPath·hostPID·hostNetwork가 필요 없다.** `/proc/stat`·`/proc/meminfo`는 일반 컨테이너 안에서도 노드 전체 값을 보여 준다는 전제다(V2에서 확인). 전제가 틀리면 노드 CPU·메모리도 kubelet Summary `node`에서 얻고(Option A로 후퇴), hostPath는 쓰지 않는다.
- 주 Agent ServiceAccount에 `nodes/stats` `get`(ClusterRole)을 준다. `nodes/proxy`는 주지 않는다(Playbook §7.7).
- kubelet 인증에 ServiceAccount 토큰이 필요하다. 토큰은 kubelet이 Pod에 파일로 주고 자동 교체하므로 사람이 관리하지 않는다. Agent는 요청마다 파일을 다시 읽는다.
- 이에 따라 ADR-004 D2의 "주 Agent는 토큰을 마운트하지 않는다"를 "Kubernetes API 서버 조회 권한이 없다"로 고친다(같은 PR).
- kubelet 서버 인증서는 Pod의 `ca.crt`로 검증한다(ADR-010 TLS 메모의 가정, V3에서 확인). 검증되지 않으면 사람에게 묻고, 인증서 검증을 끄는 것으로 넘어가지 않는다.

### D3. 주기와 계산

- Agent는 5초마다 수집한다(ADR-001 D3 배치 주기).
- Summary의 각 통계에는 측정 시각이 있다. 직전과 측정 시각이 같으면 새 샘플로 보내지 않는다(kubelet 갱신 간격이 5초보다 길 수 있음).
- CPU 사용량은 누적 CPU 시간의 차분을 측정 시각의 차분으로 나눠 구한다. kubelet이 계산해 둔 순간값에 기대지 않는다.
- 컨테이너가 재시작하면 누적값이 줄어든다. 차분이 음수면 그 구간은 버리고 새 기준으로 삼는다.
- `observed_at`은 Summary의 측정 시각을 쓴다(ADR-001 D3). `/proc` 값은 읽은 시각이다.

### D4. limit와 식별

- CPU·메모리 limit은 Summary에 없다. Hub가 Pod 캐시에서 붙인다. 이를 위해 ADR-004 D3의 `pods` 필드에 컨테이너별 `resources.requests`·`limits`를 추가한다(같은 PR).
- Agent는 Pod UID·이름·Namespace·컨테이너 이름을 Summary에서 그대로 보낸다. Hub에서 받아야 하는 정보는 없다.

### D5. 수집 실패

- kubelet 호출이 실패해도(`401`·`403`·제한 시간) 배치 전송은 계속한다. Heartbeat는 유지되고, 배치에 "메트릭 수집 실패"와 원인을 싣는다.
- Hub는 이를 대상의 장애가 아니라 관측자 오류로 기록한다. "값 없음"으로 CPU 정상이라고 판정하지 않는다.

### D6. cgroup 직접 읽기로 내리는 조건

E1에서 kubelet 갱신 간격 때문에 CPU 과부하 탐지 지연 목표(30초, requirements-analysis §2)를 맞추지 못하면, 해당 지표만 cgroup 직접 읽기로 바꾸는 개정안을 올린다. 그 경우 PSA·hostPath 영향은 ADR-008과 함께 다시 정한다.

## Consequences

- 주 Agent는 `observer-system`에서 PSA `restricted`로 실행할 수 있다(ADR-008에서 확정).
- Pod CPU의 해상도는 kubelet 갱신 간격에 묶인다. 짧은 CPU 급등은 평균에 묻힌다.
- kubelet은 토큰 검증을 API 서버에 위임한다. API 서버가 오래 응답하지 않으면 수집이 `401`·`403`으로 막힐 수 있다(캐시 시간 미확인). 이때도 D5에 따라 Heartbeat는 유지된다.
- 노드 CPU·메모리는 두 출처(`/proc`, Summary `node`)가 있어 서로 대조할 수 있다(V2).
- 되돌리기 비용: 낮음. 수집 모듈 안의 변경이고 전송 형식은 필드 추가다.

## Security & Permission Impact

- 주 Agent ServiceAccount: `nodes/stats` `get`(클러스터 범위 ClusterRole). 자기 노드뿐 아니라 모든 노드의 통계를 읽을 수 있는 권한이다(RBAC는 노드별로 좁히지 못함).
- Summary에는 모든 Namespace의 Pod 이름과 자원 사용량이 들어 있다. Secret·환경변수 값은 없다.
- hostPath·hostPID·hostNetwork·추가 Capability 없음.
- conntrack 수집기에는 이 권한을 주지 않는다.

## Verification

상태: ✅ = 통과 기준 충족, ⏳ = 아직 확인하지 않음. V1\~V3은 사람이 확인 스크립트(`adr-003-check.sh`, 세션에서 전달)로 2026-11-17에 실행했다. 결과는 [adr-003-review-log.md](../architecture/adr-003-review-log.md) §6에 있다.

| # | 검증 | 방법 | 통과 기준 | 상태 |
|---|---|---|---|---|
| V1 | Summary 내용 | 스크립트: 관리자 권한으로 노드별 Summary 1회 조회, 필드 유무 요약 | `pods[].network`, `node.network`, `node.fs`, 통계별 측정 시각이 있음. hostNetwork Pod의 network 유무 기록 | ✅ 3노드. 단, 실행 중인 hostNetwork Pod가 없어 그 경우의 network 통계는 확인하지 못함 |
| V2 | `/proc` 전제 | 스크립트: 메모리 limit 64Mi인 일반 Pod에서 `/proc/meminfo` MemTotal·`/proc/stat` CPU 수를 읽어 노드 값과 비교 | 노드 전체 값과 같음(limit 값이 아님) | ✅ master-2·master-3에서 확인(master-1은 시험하지 않음) |
| V3 | 토큰·권한·TLS | 스크립트: 임시 ServiceAccount에 `nodes/stats`만 주고 단기 토큰으로 3노드 kubelet 호출. CA는 `kube-root-ca.crt` | 3노드 `200`, 인증서 검증 성공. 권한 없는 토큰은 `403` | ✅ 3노드. 호출은 master-1 호스트에서 했다(Pod 안에서의 호출은 구현 Task에서 확인) |
| V4 | 갱신 간격 | Agent 로그에서 Summary 측정 시각의 간격 분포 | 간격을 기록. D3 중복 제거가 동작 | ⏳ |
| V5 | 값 대조 | 같은 시각의 Agent 값과 `kubectl top pods`·`kubectl top nodes` | 차이를 기록(허용 범위는 측정 후 정함) | ✅ 측정 2026-11-22(TASK-012 `metrics`, 사람 실행, 2회: 03:32:16Z, 03:45:14Z). 서비스(컨테이너 limit 대비 최댓값, 같은 정의): CPU 차이 −2.5\~+0.9%p, 메모리 차이 0.0\~+0.7%p. 노드(정의가 다름: top은 allocatable 대비, Agent는 (MemTotal−MemAvailable)/MemTotal): CPU 차이 master-1 −12.5 → +4.9, master-2 −1.8 → −1.1, master-3 −0.4 → +1.2%p, 메모리 −2.8\~−6.1%p. master-1 CPU는 두 측정에서 부호가 바뀌었고(metrics-server 평균 창과 5초 읽기의 시차로 보이나 원인은 확인하지 않음) **허용 범위는 사람이 정한다** |
| V6 | E1 탐지 지연 | CPU 부하 주입(사람) | 30초 이내. D6 판단 자료 | ⏳ |
| V7 | 수집 실패 구분 | 테스트에서 kubelet 주소를 틀리게 설정 | Heartbeat 유지, 관측자 오류로 기록 | ⏳ |
| V8 | 자원 | 부하 상태에서 Agent 메모리 | 64Mi 이내(ADR-001 예산) | ⏳ |

## 승인할 항목

1. D1: 혼합 경로(사람 결정 2026-11-17), metrics-server 미의존
2. D2: 주 Agent에 `nodes/stats` `get`과 토큰, hostPath·hostPID·hostNetwork 없음. ADR-004 D2 문구 수정
3. D3·D5: 5초 수집, 측정 시각 기준 중복 제거, 누적값 차분, 수집 실패는 관측자 오류
4. 노드 디스크 사용량 포함 (사람 결정 2026-11-17)
5. D4: ADR-004 D3에 `resources.requests`·`limits` 필드 추가
6. D6: cgroup으로 내리는 조건

## 교차 검증 질문

1. "노드 및 컨테이너/Pod CPU·메모리·네트워크 I/O" 중 이 경로로 얻지 못하는 것은? 컨테이너 단위 네트워크가 없다는 점이 감점 사유가 되는가?
2. kubelet 갱신 간격이 6\~15초일 때 E1 탐지 지연 30초가 가능한가? 연속 N회 규칙(ADR-006)과 합치면 얼마인가?
3. 더 단순한 대안은? (kubelet만 쓰는 A안으로 충분한가? `/proc` 직접 읽기가 채점에 실제로 도움이 되는가?)
4. 확인되지 않았는데 사실처럼 쓴 주장은? (컨테이너의 `/proc/stat`이 노드 값이라는 전제, `ca.crt`로 kubelet 인증서가 검증된다는 가정, hostNetwork Pod의 network 통계)

## References

- kubelet 인증·권한(`nodes/stats` 등 하위 리소스): https://kubernetes.io/docs/reference/access-authn-authz/kubelet-authn-authz/
- Node metrics data(Summary API): https://kubernetes.io/docs/reference/instrumentation/node-metrics/
- Linux `/proc`(`/proc/stat`, `/proc/meminfo`): https://man7.org/linux/man-pages/man5/proc.5.html
- K3s certificate: https://docs.k3s.io/cli/certificate

출처 확인 범위: 위 문서 본문은 이 세션에서 직접 열지 못했다. `/stats/summary`가 `nodes/stats`를 요구한다는 점, 필드 구성, `/proc` 전제는 V1\~V3 실측(2026-11-17)으로 이 클러스터에서 확인했다.

## 변경 이력

| 날짜 | 변경 | 근거 |
|---|---|---|
| 2026-11-17 | Verification V1\~V3 상태를 ✅로 갱신. D1 노드 네트워크 출처를 `node.network.interfaces[]`로 구체화 | 사람이 실행한 `adr-003-check.sh` 결과(review-log §6). ADR-010 TLS 메모의 미확인 가정(Pod의 `ca.crt`로 kubelet 인증서 검증)도 이 결과로 확인됨 |
| 2026-11-17 | 노드 디스크 사용량 포함을 사람 결정으로 기록 | 사람 지시("포함하라") |

위 변경은 승인 전(`Proposed`)에 한 것이다. 2026-11-17 사람이 `Accepted`로 승인했다.
