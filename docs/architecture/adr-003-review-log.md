# ADR-003 설계 검토 기록

- 기간: 2026-11-17
- 대상: [ADR-003](../decisions/ADR-003-metrics-collection-path.md) D1\~D6
- 범위: 메트릭 수집 경로, 주 Agent 권한, metrics-server 의존 여부
- 목적: ADR-008(권한) 논의 중에 나온 수집 경로 검토와 정정 내용을 남긴다.
- 표기: 이 파일은 검토 경과만 기록하며, ADR 결정이나 승인 상태를 변경하지 않는다.

## 1. 초기 검토 대상

| | 초기안 / 쟁점 |
|---|---|
| D1 | kubelet Summary / cgroup 직접 / metrics-server 중 무엇을 쓰는가 |
| D2 | 주 Agent에 hostPath·hostPID가 필요한가(ADR-011 D5가 넘김). PSA `restricted`와 양립하는가 |
| D4 | CPU limit 대비 비율(E1)에 필요한 limit을 어디서 얻는가 |

## 2. 진행 경과

| 날짜 | 단계 | 내용 |
|---|---|---|
| 11-17 | ADR-008 선택지 검토 (사람·AI) | 사람이 ADR-008로 먼저 넘어감. PSA·Agent 권한이 수집 경로에 달려 있어 003을 분기로 제시 |
| 11-17 | 질문 (사람) | kubelet 토큰 관리 방식, cgroup 경로의 비용, Hub 장애 영향, "과제 조건 우선이면 어느 쪽인가" |
| 11-17 | 결정 (사람) | 혼합안 선택 |
| 11-17 | 초안 (AI) | ADR-003 작성, ADR-004 D2·D3 정합 수정 |
| 11-17 | 실측 1차 (사람 실행) | `adr-003-check.sh`. master-3 VM이 꺼져 있어 V1·V3은 2노드만 확인(§6.1) |
| 11-17 | 실측 2차 (사람 실행) | master-3을 켠 뒤 재실행. V1\~V3 통과(§6.2) |
| 11-17 | 승인 (사람) | ADR-003 `Accepted` ("이상 없으면 승인"). AI가 승인 전 정리 후 별도 Commit으로 기록 |

## 3. 설계 쟁점별 기록

| ID | 초기 결정 / 주장 | 발견한 문제 | 근거·검증 | 결론 | 반영 위치 |
|---|---|---|---|---|---|
| DR-1 | (AI, ADR-004 D2) 주 Agent는 ServiceAccount 토큰을 마운트하지 않는다 | kubelet 경로는 토큰 인증이 필요하다. ADR-003보다 먼저 권한을 좁혀 적은 것 | 기준선: metrics-server 토큰으로 `/stats/summary` 403, `/metrics/resource` 200 | ADR-004 D2를 "API 서버 조회 권한 없음"으로 수정. 토큰은 kubelet 인증용 | ADR-004 D2·변경 이력, ADR-003 D2 |
| DR-2 | (AI) cgroup 직접 읽기는 Pod UID→이름 매핑을 Hub에서 받아야 한다 | 틀림. Agent가 UID를 키로 보내고 Hub가 Pod 캐시와 합치면 된다. Hub 장애·지연은 수집에 영향이 없다 | 사람 질문("Hub 장애나 딜레이가 큰 영향을 끼치는지") | cgroup 경로의 실제 비용은 hostPath→PSA `privileged`, Pod netns별 네트워크 읽기 | ADR-003 Options C |
| DR-3 | kubelet만 쓰면 충분하다 | 과제 문서 §3 "수집·분석·UI 기능은 직접 구현". 금지 명시는 Prometheus·Grafana뿐이라 kubelet은 허용 범위로 읽히지만, 전부 kubelet 값이면 직접 수집 근거가 약하다 | 과제 문서 §3·§4·§7 | 혼합안: 노드 CPU·메모리는 `/proc` 직접. 사람 결정 | ADR-003 D1 |
| DR-4 | 혼합안은 권한이 늘지 않는다 | 컨테이너의 `/proc/stat`·`/proc/meminfo`가 노드 전체 값이라는 전제에 달려 있다. 이 클러스터에서 확인하지 않았다 | 없음(일반적인 Linux 동작에 근거한 가정) | V2로 확인. 틀리면 A안으로 후퇴하고 hostPath는 쓰지 않음 | ADR-003 D2, V2 |
| DR-5 | 노드 네트워크도 `/proc`에서 읽는다 | 컨테이너의 `/proc/net/dev`는 Pod 자신의 netns 값이다. 노드 NIC 값을 읽으려면 hostNetwork가 필요 | Linux netns 동작 | 노드 네트워크는 Summary `node.network` | ADR-003 D1 |
| DR-6 | E1은 "CPU 사용량 / limit" | Summary에 limit이 없다. ADR-004 D3 필드 목록에도 없었다 | ADR-004 D3 표 | Hub Pod 캐시에 `resources` 필드 추가 | ADR-004 D3, ADR-003 D4 |
| DR-7 | kubelet이 준 CPU 순간값을 그대로 쓴다 | kubelet 갱신 간격이 5초보다 길면 같은 값을 반복 전송하게 된다. 순간값의 계산 구간도 kubelet 쪽 사정이다 | 기준선: 측정 시각 약 6초 간격(1회) | 측정 시각으로 중복 제거, 누적값 차분으로 계산 | ADR-003 D3 |
| DR-8 | 자원 지표는 CPU·메모리·네트워크 | 교수 구두 버전에는 디스크도 있다. 문서 버전에는 없다 | 과제 요구사항 #1·#2 | 노드 디스크 사용량을 승인 항목으로 올림(AI 권장: 포함) | ADR-003 D1, 승인 항목 4 |

## 4. 교훈과 프로세스 개선

- 후속 ADR이 정할 권한을 선행 ADR에서 미리 좁혀 적지 않는다(DR-1).
- "권한이 늘지 않는다"는 주장은 전제를 Verification 항목으로 묶어 둔다(DR-4).

## 5. 남은 불확실성

- ~~V1\~V3 미확인~~ → 2026-11-17 확인(§6).
- 실행 중인 hostNetwork Pod의 network 통계(§6.2).
- kubelet 갱신 간격의 분포와 E1 탐지 지연(V4, V6).
- kubelet의 토큰 검증 캐시 시간과 API 서버 장애 중 동작.
- hostNetwork Pod의 network 통계가 무엇을 뜻하는지.

## 6. 실측 (2026-11-17, 사람 실행, master-1 셸)

스크립트 `adr-003-check.sh`는 임시 Namespace·ServiceAccount·ClusterRole(`nodes/stats` `get`)·Pod 1개를 만들고 끝나면 지운다. 토큰 값은 출력하지 않는다.

### 6.1 1차 (04:26 UTC) — master-3 VM이 꺼진 상태

- master-3: API 서버 경유 Summary 조회가 `502`(kubelet 10250 연결 실패), 직접 호출도 연결 실패. 원인은 VM이 꺼져 있었기 때문(사람 확인).
- master-1·2: V1·V3 통과. V2는 master-2에서 통과.
- 이 결과만으로는 "3노드" 기준을 채우지 못해 (부분)으로 두고 재실행했다.

### 6.2 2차 (04:35 UTC) — 3노드 Ready

| 검증 | 관찰 | 판정 |
|---|---|---|
| V1 Summary | 3노드 모두 `node`에 `cpu`·`memory`·`network`·`fs`·`runtime`. `node.cpu`·Pod `cpu`에 `usageCoreNanoSeconds`·`usageNanoCores`·`time`·`psi`. Pod `network`에 `rxBytes`·`txBytes`·`rxErrors`·`txErrors`·`interfaces`. Summary의 Pod 수 9/8/1, 전부 network 있음. 컨테이너 키: `cpu`·`io`·`logs`·`memory`·`rootfs`·`startTime`·`swap` | ✅ |
| V1 노드 네트워크 | `node.network`의 최상위에는 `name`(빈 문자열)·`time`·`interfaces`만 있고 합계 값이 없다. `interfaces`는 `enp0s1`·`flannel.1`·`cni0`이며 각각 `rxBytes`·`txBytes`·`rxErrors`·`txErrors` | 초안 보정(DR-9) |
| V1 hostNetwork Pod | hostNetwork Pod는 `default`의 `node-debugger-*` 8개뿐이고 모두 종료 상태(Succeeded 7, Failed 1)라 Summary에 없다 | 미확인 |
| V2 `/proc` | 메모리 limit 64Mi·비루트·Capability 전부 제거한 Pod에서 `MemTotal` = 노드 capacity와 같음(master-2: 3027488kB, master-3: 3027496kB), `/proc/stat`의 CPU 줄 수 3 = 노드 CPU 3 | ✅ (master-2·3) |
| V3 토큰·권한·TLS | `nodes/stats`만 가진 토큰: 3노드 `200`. 권한 없는 토큰: 3노드 `403`. `kube-root-ca.crt`(`CN=k3s-server-ca@1788513697`)로 kubelet 인증서 검증 성공 | ✅ (master-1 호스트에서 호출) |

### 6.3 쟁점별 기록

| ID | 대상 | 발견 | 근거 | 결론 | 반영 위치 |
|---|---|---|---|---|---|
| DR-9 | D1 노드 네트워크 | Pod와 달리 노드에는 합계 값이 없고 인터페이스 목록만 있다 | §6.2 | 출처를 `node.network.interfaces[]`로 구체화. 노드 NIC는 `enp0s1`, 선택은 설정값 | ADR-003 D1 |
| DR-10 | D2 `/proc` 전제 | 전제 성립(2노드) | §6.2 V2 | 혼합안 유지. hostPath 불필요 | ADR-003 D2, V2 |
| DR-11 | ADR-010 TLS 메모 | "SA `ca.crt`가 kubelet 인증서를 서명한 CA와 같은지 미확인"이 이 실측으로 확인됨 | §6.2 V3 | ADR-010(Accepted) 본문은 고치지 않고 여기와 ADR-003 변경 이력에 기록 | ADR-003 변경 이력 |
| DR-12 | (새 발견) CPU 압력 지표 | Summary에 `psi`(`some`·`full`의 `avg10`·`avg60`·`avg300`·`total`)가 노드·Pod 단위로 있다. 평상시 노드 `some.avg10` 약 0.5\~1.3 | §6.2 | E1의 보조 신호 후보로 ADR-006에 넘김. 이 ADR의 결정은 바꾸지 않음 | ADR-006 입력 |
| DR-13 | (새 발견) Pod 배치 변화 | master-3이 꺼져 있던 동안 그 노드의 Online Boutique Pod가 다른 노드로 옮겨졌다. 2차 실측 시 Summary의 Pod 수가 master-1 9, master-2 8, master-3 1 | §6.1·§6.2 | 기준선의 Pod 배치(§2.1)는 더 이상 맞지 않는다. Namespace 이전 뒤 다시 기록 | cluster-baseline 갱신 예정 |
| DR-14 | (정리) 남은 디버그 Pod | `default`에 `node-debugger-*` 8개가 종료 상태로 남아 있다 | §6.2 | 사람이 삭제(명령 전달함) | — |

