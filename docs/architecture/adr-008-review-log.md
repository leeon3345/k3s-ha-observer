# ADR-008 설계 검토 기록

- 기간: 2026-11-17
- 대상: [ADR-008](../decisions/ADR-008-permissions-isolation.md) D1\~D9
- 범위: Namespace, PSA, 워크로드 RBAC, Hub 인증, NetworkPolicy, AI 계정, Online Boutique 이전
- 목적: 선택지 검토에서 바뀐 권고와 사람 결정의 근거를 남긴다.
- 표기: 이 파일은 검토 경과만 기록하며, ADR 결정이나 승인 상태를 변경하지 않는다.

## 1. 초기 검토 대상

| | 초기안 / 쟁점 |
|---|---|
| D1·D2 | Namespace를 몇 개 두는가. Online Boutique가 `default`에 있는 것을 그대로 두는가(Playbook §7.1은 `online-boutique` 가정) |
| D3 | PSA 수준. conntrack 수집기는 `baseline` 이상에서 거부됨. `default`에는 강제가 없음(ADR-011 DR-52) |
| D5 | Hub 수집 API를 무엇으로 보호하는가(ADR-001 Security가 넘김) |
| D6 | NetworkPolicy 범위. hostNetwork 출발지 문제 |
| D8 | AI 계정을 만드는가(Playbook §7.6) |

## 2. 진행 경과

| 날짜 | 단계 | 내용 |
|---|---|---|
| 11-17 | 선택지 제시 (AI) | 사람이 ADR-008로 먼저 넘어옴. 7개 결정의 선택지와 권고 제시. ②③은 ADR-003·002에 달려 있음을 표시 |
| 11-17 | 질문 (사람) | Secret 양쪽 관리 비용, AI 읽기 권한으로 적용·검증이 되는지, `default`를 남기는 게 맞는지, `privileged` 대응, kubelet 토큰 관리, 공유 토큰의 보안 문제와 만료, TokenReview의 API 장애 가능성, 실무 방식 |
| 11-17 | 결정 (사람) | ① A, ② Online Boutique 이전, ④ C(Pod 토큰 검증), ⑤ B, ⑥ 보류, ⑦ B(읽기만, Proposed 유지) |
| 11-17 | 선행 ADR 처리 | ADR-003·002 초안과 실측, ADR-011 D0·D6 결정, ADR-002·003·004 승인 |
| 11-17 | 초안 (AI) | ADR-008 작성 |
| 11-17 | 실행 (사람) | `ob-migrate.sh`로 Online Boutique를 `online-boutique`로 이전. 확인 단계 → 실제 이전, 성공(V9) |
| 11-17 | 동의 (사람) | AI가 추가한 4개 항목(`default` PSA, 토큰 분리, 인증 실패 처리, NetworkPolicy 후퇴 조건)에 동의. ADR은 Proposed 유지 |

## 3. 설계 쟁점별 기록

| ID | 초기 결정 / 주장 | 발견한 문제 | 근거·검증 | 결론 | 반영 위치 |
|---|---|---|---|---|---|
| DR-1 | (세션 지시문) hostNetwork 출발지 = 노드 IP | 이 클러스터에서는 아닐 수 있다. kubelet Probe는 `10.42.N.1`에서 나왔고, 다른 노드로 가는 호스트 출발 트래픽은 `10.42.N.0`으로 보였다. K3s 사례 문서도 API 서버 출발 주소를 `10.42.0.0/32`로 관측 | ADR-011 DR-5·V12, SUSE 문서(K3s 사례) | 수집기 출발 주소는 실측(V5) 뒤 `ipBlock`에 넣는다. 그전에는 규칙을 두지 않음 | ADR-008 D6, V5 |
| DR-2 | (AI) Online Boutique는 `default`에 그대로 둔다 | 근거가 재배포 비용이었다. 사람이 "재배포는 걸림돌이 아니다", "구분이 안 가는 문제"라고 함 | 사람 의견 | 전용 Namespace로 이전. `default`는 지울 수 없지만(시스템 Namespace) 비울 수 있음 | ADR-008 D2 |
| DR-3 | "특권 Pod를 만들 수 있다"의 근거 (사람 질문) | 실측 1건(DR-52)과 라벨 없는 Namespace의 기본 동작이다. 만들 수 있는 주체는 Pod 생성 권한자(관리자)뿐 | ADR-011 DR-52 | 비운 `default`에 `baseline` 적용을 권장. 노드 디버그 Pod가 거부되므로 절차 변경 | ADR-008 D3 |
| DR-4 | `observer-net`은 `baseline` 이상에서 생성 거부 (사람 질문: 어떻게 대응하나, 테스트 후 정할 수 있나) | PSA는 세 수준뿐이라 "baseline + `NET_ADMIN` 예외"가 없다. 라벨은 언제든 바꿀 수 있어 테스트 뒤 정해도 되지만, hostNetwork는 정의상 위반이라 결과가 바뀌지 않는다 | Pod Security Standards | `privileged` + 생성 주체 한정 + securityContext 최소화 + warn·audit. 명세 고정(Admission)은 보류 | ADR-008 D3·D7 |
| DR-5 | (AI) Hub 인증은 공유 토큰(Secret), 나중에 2개로 분리 | 사람이 Pod 토큰 검증을 택함. AI가 든 반대 이유는 E5에서 Hub 재배치 직후 재검증이 API 불안정 시점과 겹친다는 것 | 사람 결정 | Pod 토큰 검증. 캐시와 `503` 재시도로 완화, 재시작 유예에 포함, V7로 측정 | ADR-008 D5 |
| DR-6 | 중요도에 따라 두 방식을 섞는다 (사람 질문) | 검증 방식은 한 번 만들면 Pod 종류가 늘어도 추가 비용이 없다. 섞으면 경로가 둘이 되고 약한 쪽이 수준을 정한다. "실패하면 공유 토큰으로" 식의 대체 경로는 우회로가 된다 | — | 혼용하지 않음. 경로별 계정 확인으로 Agent와 수집기를 구분 | ADR-008 D5, Options |
| DR-7 | Agent가 가진 토큰을 그대로 Hub에 보낸다 | 그 토큰은 kubelet `nodes/stats` 권한이 있다. Hub가 침해되면 재사용할 수 있다 | ADR-003 D2 | Hub 전용 audience의 projected 토큰을 따로 둔다 | ADR-008 D4 |
| DR-8 | AI에게 읽기 권한을 주면 `observer-dev` 보호 설정을 적용·검증할 수 있다 (사람 질문) | 읽기로는 설정이 있는지 확인만 된다. 적용은 쓰기 권한이고, 통신 테스트는 Pod 생성이 필요하다 | Playbook §7.2·§7.3 | `observer-dev`를 만들지 않음. 적용·동작 테스트는 사람이 스크립트로 | ADR-008 D1·D9 |
| DR-9 | 사람 작업이 많으면 AI 계정을 쓰기까지 넓힌다 (사람 조건) | 운영 Namespace 적용은 쓰기 계정이 있어도 사람 몫(Level 3)이고, `observer-dev` 전제 5개가 추가된다. 사람 작업이 줄지 않는다 | Playbook §7.3·§7.4 | 읽기 전용. 사람 작업은 매니페스트 1회 적용과 스크립트로 묶음 | ADR-008 D8 |
| DR-10 | `observer-system` Default Deny | Agent는 모든 대상에 Probe를 보내므로 egress 허용이 사실상 전체가 된다. 실수하면 전부 DOWN 오탐 | ADR-002 D3, Playbook §8.2 | Hub ingress만. 쌍 테스트 실패 시 인증만으로 후퇴 | ADR-008 D6 |
| DR-11 | Online Boutique 매니페스트 | master-1에 원본 파일이 없다. `kubectl apply`로 배포돼 `last-applied-configuration` 주석이 있다 | 사람 실행 결과(2026-11-17) | 주석에서 원본을 꺼내 `namespace`만 바꿔 적용 | ADR-008 D2 |
| DR-12 | (AI 표현) "무수정 관찰 경계에 걸린다" | Playbook상 "사람이 정할 사안"과 "과제 요구사항 위반"을 섞어 썼다(ADR-002 review-log DR-10) | 과제 문서 §7 | 이전은 소스·이미지·스펙을 바꾸지 않는 위치 변경이며 사람 결정임을 본문에 구분해 적음 | ADR-008 D2 |

## 4. 교훈과 프로세스 개선

- 권고의 근거가 비용 가정이면 그 가정을 사람에게 먼저 확인한다(DR-2).
- 지시문에 적힌 전제도 이 클러스터의 실측과 대조한다(DR-1).
- 한 자격 증명을 여러 상대에게 보내지 않는다. 상대별로 audience를 나눈다(DR-7).

## 5. 남은 불확실성

- K3s 내장 NetworkPolicy 컨트롤러의 실제 동작, kubelet Probe와의 관계(V4·V6).
- hostNetwork 수집기의 출발 주소(V5).
- TokenReview 응답에 노드 이름이 실리는지, Hub 전용 audience 토큰을 kubelet·API 서버가 거부하는지(V3).
- Hub 재배치 직후 재검증 지연(V7).
- ~~Online Boutique가 Namespace 이전 뒤 정상 동작하는지(V9)~~ → 이전 성공(2026-11-17). 장시간 동작과 E1\~E5는 실험에서 확인.
- conntrack 수집기 추가 통제(보류), 실행 UID(ADR-011 V14).
