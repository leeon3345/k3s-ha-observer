# ADR-003 설계 검토 기록

- 기간: 2026-11-17
- 대상: [ADR-003](../decisions/ADR-003-metrics-collection-path.md) D1~D6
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

- V1~V3(Summary 필드, `/proc` 전제, 토큰·TLS) 모두 미확인이다. 구현 전에 확인한다.
- kubelet 갱신 간격의 분포와 E1 탐지 지연(V4, V6).
- kubelet의 토큰 검증 캐시 시간과 API 서버 장애 중 동작.
- hostNetwork Pod의 network 통계가 무엇을 뜻하는지.
