# ADR-005: Heartbeat와 노드 장애 판정

- Status: Accepted (2026-11-20, Human)
- Date: 2026-11-18
- Deciders: Human (최종), AI (초안)
- Related: [ADR-001](ADR-001-observer-architecture.md) D3·D4 (Accepted), [ADR-002](ADR-002-probe-strategy.md) D3 (Accepted), [ADR-004](ADR-004-k8s-api-access.md) D3·D4 (Accepted), [ADR-007](ADR-007-storage-durability.md) D5 (Accepted), [ADR-008](ADR-008-permissions-isolation.md) D5 (Accepted), [requirements-analysis.md](../architecture/requirements-analysis.md) §2·§3, [cluster-baseline.md](../baseline/cluster-baseline.md), [adr-005-review-log.md](../architecture/adr-005-review-log.md), 후속 ADR-006(상태 전이·Incident 공통 규칙)·ADR-009(표시)

## Context

과제 문서 §4는 Agent가 Heartbeat를 수집하라고 하고, §10의 E5(노드 중지 또는 격리)는 "Heartbeat 미수신과 서비스 영향 확인"을 요구한다. 원인을 단정할 수 없으면 Unreachable / Suspected로 표현하라고 한다. 이 ADR은 기본 "장애 탐지 엔진" 25점(상태 전이, 복구, 근거 기록)과 "기능 검증" 25점(E5 탐지 지연·오탐)을 위한 결정이다.

사실

- Agent는 5초마다 Hub에 배치를 POST한다. 전송 자체가 Heartbeat다. Hub는 `recv_time`을 저장하고 Heartbeat 신선도는 `recv_time`으로 본다(ADR-001 D3).
- 노드 장애 탐지 지연 목표(제안): 20초 이내(requirements-analysis §2).
- Hub는 한 노드에만 있다. Hub가 있는 노드가 죽으면 Hub가 다른 노드로 옮겨질 때까지 탐지가 멈춘다. Hub의 toleration 30초는 노드에 장애 taint가 붙은 **뒤부터** 센다(ADR-001 D4 트레이드오프).
- 장애 taint는 kube-controller-manager가 노드 상태 갱신을 `node-monitor-grace-period` 동안 받지 못하면 붙는다. Kubernetes v1.36 문서의 기본값은 50초다(이전 판 문서는 40초로 적었고, 50초로 고친 커밋이 있다). K3s가 이 값을 바꾸는지는 확인하지 않았다(V4).
- Kubernetes Node Ready 조건도 같은 시간이 지나야 `Unknown`이 된다. Hub는 이를 5초마다 조회한다(ADR-004 D1).
- 기준선: 노드 간 NTP offset 값 미확인. VM 일시정지로 보이는 시계 점프 흔적이 있다(cluster-baseline §3 2·3).

사람이 정한 것 (2026-11-18)

- ① 2단계 판정: 10초 무수신 Suspected, 15초 Unreachable.
- ② Heartbeat + 교차 근거로 판정 근거를 남긴다.
- ③ Hub 노드 장애는 받아들이고 실험을 나눈다. 클러스터 설정은 바꾸지 않는다.
- ④ 연속 2회 수신 시 복구. 횟수는 실험 뒤 바뀔 수 있다.
- ⑤ 시계 오차는 기록하고 기준을 넘으면 경고. 기준은 측정으로 정한다.
- Hub는 단일로 간다. 대기 Hub(Active-Standby)는 핵심 기능이 끝난 뒤의 추가 과제로 보류한다. Online Boutique replica는 1개 그대로 둔다.

## Options

| 결정 | 검토한 대안 | 채택하지 않은 이유 |
|---|---|---|
| D1 판정 시간 | 1단계 15초 | 중간 상태가 없어 대시보드가 갑자기 바뀜 |
| | 1단계 10초 | 전송 한 번만 늦어도 오탐 |
| D2 근거 | Heartbeat만 | 노드 장애와 Agent 장애를 구분 못 함. 판정 근거가 빈약 |
| | K8s Node Ready를 1차 신호로 | 기본 50초(V4) 뒤에야 바뀌어 목표 20초를 못 맞춤 |
| D3 Hub 노드 장애 | 클러스터 `node-monitor-grace-period` 단축 | 클러스터 전체 설정 변경. VM 일시정지 같은 상황에서 오탐 퇴거가 늘어남 |
| | Hub toleration을 0\~5초로 | 대부분이 grace period라 효과가 작음 |
| | Hub 2개, 둘 다 일함(Active-Active) | Heartbeat가 두 Hub로 쪼개져 오판정, Incident 중복, Agent별 순서 상태 경쟁. 풀려면 모든 판정 상태를 외부 DB에 두고 매초 조회해야 함 |
| | 대기 Hub 1개(Active-Standby, Lease 리더 선출) | 넘겨받기를 약 15\~25초로 줄일 수 있으나 리더 선출 직접 구현, 펜싱(옛 리더 쓰기 거부), `leases` 권한, 메모리 2배가 필요하고 ADR-001 D1·ADR-007·ADR-008을 다시 열어야 함. 과제 요건에 없음. 보류(사람 결정 2026-11-18) |
| D4 복구 | 1회 수신 즉시 복구 | 불안정한 노드가 장애↔복구를 반복 |
| D5 시계 | 기록만 | 시계 문제가 실험 결과를 흐려도 알 수 없음 |

## Decision

결정 (Accepted, 2026-11-20, Human)

### D1. Heartbeat와 2단계 판정

- Heartbeat로 치는 것: 인증을 통과하고(ADR-008 D5) Hub가 `200`을 반환한 배치. 중복 재전송도 지금 살아 있다는 증거이므로 친다. 메트릭 수집 실패가 실린 배치도 친다(ADR-003 D5).
- Heartbeat로 치지 않는 것: 인증 실패(`401`·`403`), 검증 불가(`503`), 영구 거부(4xx). Hub는 이 도착을 따로 세서 판정 근거에 보여 준다("요청은 오지만 인증 실패").
- Heartbeat는 **주 Agent 배치 경로(`/v1/batches`)**로 온 것만 친다. conntrack 수집기의 흐름 경로(예: `/v1/flows`)는 Heartbeat가 아니다. Hub는 수집기 상태(자체 `boot_id`·`seq`·마지막 수신·"수집 중단")를 주 Agent 상태와 따로 둔다. 둘 다 노드 이름을 `agent_id`로 쓰므로, 한 상태에 섞으면 주 Agent 장애가 가려지고 boot 교체가 서로를 밀어낸다(ADR-001 변경 이력, ADR-011 D1).
- Agent 단위 상태(키: `agent_id` = 노드 이름). Hub engine이 1초마다 `now − last_heartbeat_recv`를 평가한다.

| 상태 | 조건 (기본값, 설정 가능) |
|---|---|
| Healthy | 무수신 10초 미만 |
| Suspected | 무수신 10초 이상 |
| Unreachable | 무수신 15초 이상 |

- 탐지 지연: 노드가 멈추기 전 마지막 전송은 멈춘 시점보다 최대 5초 앞이다. 그래서 Unreachable은 장애 뒤 약 10\~16초에 나온다(평가 주기 1초 포함). 목표 20초 안이다(V1에서 측정).
- 한 노드에 boot가 둘 이상 보이면(ADR-001 D3) 어느 boot든 받은 마지막 시각으로 본다.
- Hub 재시작 유예(ADR-007 D5)의 "Heartbeat 판정 시간"은 Unreachable 기준(기본 15초)이다. 유예는 **Hub 가동 15초**와 **TokenReview 첫 성공 뒤 15초**(ADR-008 D5)가 모두 지나야 끝난다. 그전에는 무수신으로 Suspected·Unreachable을 판정하지 않는다.
- **인증 검증 불가 가드**: Hub가 TokenReview 실패 때문에 `503`(검증 불가)을 돌려주는 동안(마지막 503 뒤 15초까지) 관측자 상태를 "인증 검증 불가"로 표시하고, 무수신에 의한 새 Suspected·Unreachable 판정을 보류한다. 이미 열린 Incident는 그대로 둔다.
  - 종료 중(`shutting_down`)·테이블 포화(`agent_table_full`) 503은 이 조건에 들지 않는다.
  - 인증되지 않은 요청 본문의 `agent_id`로 Agent별 예외를 두지 않는다(DR-5). 가드는 Hub 전체에 건다.
  - 검증 캐시가 살아 있으면 TokenReview를 부르지 않으므로 평상시 E5에는 개입하지 않는다. Hub 재배치(E5-H)와 캐시가 빈 동안의 API 서버 장애에서만 작동한다.
- **Hub 주소**: 주 Agent와 conntrack 수집기는 고정한 Hub Service `clusterIP`(설정값)로 보내고 DNS 이름을 쓰지 않는다. CoreDNS(단일 Pod) 장애가 전 노드 Unreachable 오탐으로 번지지 않게 한다(ADR-001 D3 후보 (b), ADR-001 변경 이력). 주소는 **`10.43.0.50`**(설정값)이다. Service 대역 `10.43.0.0/16`의 정적 할당 구간(앞 256개, `10.43.0.1`\~`10.43.1.0`) 안이라 자동 배정과 충돌할 위험이 낮다(KEP-3070: 자동 배정은 위쪽 구간부터 쓴다). 2026-11-20 `kubectl get svc -A` 기준 미사용이고, 같은 구간에서 쓰는 주소는 `10.43.0.1`(kubernetes)·`10.43.0.10`(kube-dns)뿐이다(cluster-baseline §2.1). 배포 Task에서 README에도 적는다.

### D2. 교차 근거와 분류

Heartbeat 상태가 Suspected 이상이 되면 아래 근거를 함께 모아 Incident의 판정 근거로 남긴다.

| 근거 | 출처 | 의미 |
|---|---|---|
| H. 무수신 시간, 마지막 수신 시각, 인증 실패 도착 수 | Hub 수신 기록 | 1차 신호 |
| P. 그 노드에 있는 서비스의 Probe 결과 (다른 Agent 기준) | ADR-002 D3 (3지점 Probe) | 노드 위 서비스가 밖에서 안 보이는지 |
| K. Kubernetes Node Ready 조건과 바뀐 시각 | ADR-004 (5초 LIST) | 확정에 가까운 근거. 기본 50초(V4) 늦게 옴 |
| B. 새 `boot_id` 등장 | Hub 수신 기록 | Agent 프로세스가 다시 시작됨 |

분류 (Heartbeat 상태는 D1 그대로 두고, Incident에 분류와 근거를 붙인다)

| 분류 | 조건 | 표시 |
|---|---|---|
| 노드 장애 의심 | H가 Unreachable이고, P에서 그 노드 서비스의 Probe가 다른 Agent 2곳 모두에서 실패 | Unreachable, "노드 장애 의심". K가 `Unknown`·`False`가 되면 근거에 추가 |
| Agent 이상 | H가 Unreachable인데, P에서 그 노드 서비스가 다른 Agent 기준 정상, K는 `True` | Unreachable, "Agent 이상(노드는 정상으로 보임)" |
| 판단 보류 | 그 노드에 관측 대상 서비스가 없거나 P가 엇갈림 | Unreachable, "원인 미상" |
| Agent 재시작 | Unreachable이 되기 전에 새 `boot_id`가 들어옴 | Incident 없음. 관측자 이벤트 "Agent 재시작" |

- P의 "그 노드 서비스"는 Hub의 Pod 캐시(ADR-004)에서 정한다. 캐시가 낡았으면(ADR-004 D4) 분류를 "판단 보류"로 둔다.
- 정지(E5-a)와 격리(E5-b)는 밖에서 같아 보이므로 구분하지 않는다. 둘 다 Unreachable이다.
- 격리가 풀리면 Agent가 버퍼에 쌓아 둔 데이터(최대 약 60초)가 늦게 들어온다. 이력에만 저장하고 현재 상태 전이에는 쓰지 않는다(ADR-001 D3).
- 노드 장애가 그 노드의 서비스 상태(UP/WARN/DOWN)에 미치는 영향은 서비스 판정 규칙(ADR-006)이 Probe 결과로 따로 정한다. 이 ADR은 Incident에 "영향받는 서비스 목록"(P에서 실패한 서비스)을 붙이는 데까지 한다.

### D3. Hub가 있는 노드의 장애: 받아들이고 실험을 나눈다

- 클러스터 설정(`node-monitor-grace-period` 등)은 바꾸지 않는다. Hub toleration은 ADR-001 D4의 30초 그대로 둔다.
- Hub가 있는 노드가 죽으면 탐지 지연은 대략 `grace period(문서 기본 50초, V4) + toleration 30초 + 새 Hub 시작 + 유예(D1)`다. 이 경우 20초 목표는 성립하지 않는다.
- 실험 분할
  - **E5 본 실험**: Hub가 **없는** 노드를 정지·격리한다. 20초 목표의 측정 대상이다.
  - **E5-H 추가 실험**: Hub가 있는 노드를 정지한다. "관측자 자체의 장애와 복구"로 따로 측정한다: 노드 정지 → taint → 새 Hub Ready → 첫 Unreachable 판정까지의 시각, `PERSIST_GAP`(ADR-007 D5).
- 새 Hub는 DB에서 마지막 상태를 읽어 "last known / 재확인 중"으로 표시하고(ADR-007 D5), 유예 15초 뒤 죽은 노드를 Unreachable로 판정한다.
- 보고서에 단일 Hub의 한계로 적는다.
- **대기 Hub는 보류한다(사람 결정 2026-11-18).** 과제 요건은 노드 장애의 Heartbeat 미수신과 서비스 영향이고, Hub 노드 장애 뒤 이력을 잇는 것은 외부 DB(ADR-007)로 충족한다. 핵심 기능이 끝나고 여유가 있으면 추가 과제로 다시 올린다. 그때 바뀌는 것은 리더 선출(Lease), 리더만 Ready, DB 쓰기 펜싱이며, ADR-001 D1을 개정한다.

### D4. 복구 판정

- Unreachable·Suspected 상태의 노드에서 Heartbeat를 **연속 2회**(기본값, 설정 가능) 받으면 Healthy로 돌아간다. 연속은 "두 수신 사이 간격이 Suspected 기준(10초) 미만"을 뜻한다.
- 2회인 이유: 한 번 수신은 노드가 잠깐 살아났다가 다시 끊기는 경우와 구분되지 않는다. 2회면 최소 한 주기(5초) 동안 연속으로 살아 있었다는 뜻이다. 대신 복구 표시가 약 5\~10초 늦어진다.
- 기록: 복구 시각은 **첫 수신 시각**으로 적고, 확정 시각(2회째)을 따로 적는다. 실험의 "복구 시점"은 첫 수신 시각을 쓴다.
- 같은 Incident를 닫는다. 새 Incident를 만들지 않는다. Incident ID·중복 억제의 공통 규칙은 ADR-006에서 정한다.
- 조정 규칙(실험 뒤): 실험 중 복구 직후 60초 안에 다시 Suspected가 되는 일이 2번 이상 나오면 3회로 올리는 안을 올린다. 그런 일이 없고 복구 표시 지연이 문제가 되면 1회로 낮추는 안을 올린다. 바꾸면 이 ADR을 개정한다.

### D5. 시계 오차

- 배치마다 `skew = agent_time − recv_time`을 저장한다. 네트워크 지연(밀리초 단위)이 섞이지만 초 단위 오차를 보는 데는 충분하다.
- Agent별 최근 12개(약 1분) 중앙값을 대시보드에 보여 준다. 중앙값의 절댓값이 **2초**(초기값, 설정 가능)를 넘으면 관측자 경고 "시계 오차"를 남긴다.
- 직전 배치와 비교해 skew가 갑자기 크게 바뀌면(초기값 5초 이상) "시계 점프"로 기록한다. VM 일시정지 흔적을 찾는 용도다.
- 시계 오차는 어떤 판정에도 쓰지 않는다. 판정은 `recv_time`(Hub 시계)으로만 한다.
- 기준값 정하기(V5): 정상 상태에서 1시간 동안의 skew 분포와 노드별 NTP offset을 잰다. 경고 기준은 "관측된 최대 |skew|의 3배"와 1초 중 큰 값으로 정하고, 이 ADR을 개정해 기록한다.
- **입력 거부 상한**: Hub 입력 검증의 미래 시각 상한(`OBSERVER_MAX_CLOCK_SKEW`, TASK-001 기본 30초)은 쓰레기 값 방어용으로만 두고 1시간(제안)으로 올린다. 그 안의 오차는 거부하지 않고 위 경고·점프 기록으로만 다룬다. 거부된 배치는 Heartbeat가 아니어서, 시계 문제만으로 살아 있는 노드가 Unreachable이 되기 때문이다. 별도의 30초 경고는 두지 않는다.
- 같은 이유로 `boot_started_at`이 `agent_time`보다 늦은 배치(실행 중 시계가 뒤로 감. TASK-001은 `400`으로 거부)도 거부 대신 "시계 점프"로 기록하도록 다음 Task에서 고친다.

### D6. 설정값 요약

| 값 | 기본 | 근거 | 조정 시점 |
|---|---|---|---|
| Heartbeat 주기 | 5초 | ADR-001 D3 | — |
| 평가 주기 | 1초 | 탐지 지연 오차 줄이기 | — |
| Suspected | 10초 | 사람 결정(①) | E5 결과 |
| Unreachable | 15초 | 사람 결정(①). 목표 20초 | E5 결과 |
| 재시작 유예 | Unreachable 값 | ADR-007 D5 | — |
| 복구 연속 수신 | 2회 | 사람 결정(④) | E5 뒤(D4 조정 규칙) |
| 시계 경고 | 2초 | 초기값 | V5 측정 뒤 |
| 시계 점프 | 5초 | 초기값 | V5 측정 뒤 |
| 입력 시각 상한 | 1시간 | 쓰레기 값 방어(D5) | — |
| 인증 검증 불가 가드 | 마지막 503 뒤 15초 | D1 | V8 |

## Consequences

- Hub가 없는 노드의 장애는 10\~16초 안에 Unreachable로 탐지될 것으로 본다(계산값, V1 측정 전).
- Hub가 있는 노드의 장애는 수십 초 이상 탐지되지 않는다. 실험을 나눠 따로 보고한다.
- Agent만 죽은 경우와 노드가 죽은 경우를 근거로 구분해 보여 줄 수 있다. 단, 그 노드에 관측 대상 서비스가 없으면 구분하지 못한다.
- 토큰 문제로 인증이 실패(`401`·`403`)하는 동안에는 살아 있는 노드도 Unreachable이 될 수 있다. "요청은 오지만 인증 실패" 근거로 드러난다. API 서버 장애로 검증 자체가 안 되는 동안(`503`)은 D1 가드로 새 판정을 보류하고 관측자 문제로 표시한다.
- 시계 오차는 경고만 하므로, 시계가 틀려도 판정은 흔들리지 않는다. 대신 시계열 그래프(`observed_at` 기준)는 어긋나 보일 수 있다.
- 되돌리기 비용: 낮음. 값은 설정이고, 분류는 Incident 근거 필드다.

## Security & Permission Impact

- 새 권한 없음. Node Ready는 ADR-004의 `nodes` `list`로 얻는다.
- 인증 실패 도착 수를 기록하는 것은 공격 흔적을 드러내는 효과도 있다. 요청 본문은 저장하지 않는다.

## Verification

상태: ⏳ = 아직 확인하지 않음.

| # | 검증 | 방법 | 통과 기준 | 상태 |
|---|---|---|---|---|
| V1 | E5 본 실험 탐지 지연 | Hub가 없는 노드를 정지(사람). 주입 시각과 Suspected·Unreachable 시각 | Unreachable 20초 이내. 분류가 "노드 장애 의심" | ⏳ |
| V2 | Agent만 정지 | 한 노드의 Agent Pod 삭제(사람) | 새 boot가 15초 안에 오면 Incident 없이 "Agent 재시작" 이벤트. 늦으면 "Agent 이상"으로 분류 | ⏳ |
| V3 | E5-H Hub 노드 정지 | Hub가 있는 노드를 정지(사람) | 단계별 시각 기록(taint, 새 Hub Ready, 첫 Unreachable). 통과 기준 없음(측정) | ⏳ |
| V4 | K3s grace period 실제 값 | 사람: K3s 서버 인자와 kube-controller-manager 설정 확인 스크립트 | 값 기록. D3 계산 갱신 | ⏳ |
| V5 | 시계 오차 기준 | 정상 상태 1시간 skew 분포, 노드별 `timedatectl timesync-status` | D5 기준값 확정 | ⏳ |
| V6 | E5-b 격리 | 노드 네트워크 차단(사람) 후 해제 | Unreachable 20초 이내. 해제 뒤 늦은 데이터가 이력에만 들어가고 복구 판정 | ⏳ |
| V7 | 복구 | V1·V6 복구 구간 | 첫 수신 시각과 확정 시각이 기록됨. 복구 직후 재발 횟수 기록(D4 조정 규칙) | ⏳ |
| V8 | 인증 검증 불가 가드 | E5-H 또는 Hub 재시작 직후 API 서버 접근을 막은 상태(사람) | 503 동안 새 Unreachable 없음, "인증 검증 불가" 표시, 회복 뒤 15초 지나 판정 재개 | ⏳ |
| V9 | 시계 입력 | 테스트에서 `agent_time` +60초 배치, `boot_started_at` 역전 배치 전송 | 거부되지 않고 Heartbeat로 침. 시계 경고·점프가 기록됨 | ⏳ |
| V10 | 수집기 분리 | 주 Agent를 멈추고 수집기는 둔 상태(사람) | 노드가 Suspected·Unreachable로 감. 수집기 상태는 따로 "정상" | ⏳ |

## 승인할 항목

1. D1: Heartbeat 정의와 2단계 판정 10초·15초 (사람 결정 2026-11-18). 인증 실패는 Heartbeat 아님(AI 제안)
2. D2: 교차 근거 4가지와 분류 표 (방향은 사람 결정, 분류 조건은 AI 제안)
3. D3: Hub 노드 장애 수용, E5 / E5-H 실험 분할, 대기 Hub 보류 (사람 결정 2026-11-18)
4. D4: 연속 2회 복구, 첫 수신 시각 기록, 조정 규칙 (횟수는 사람 결정, 조정 규칙은 AI 제안)
5. D5: 시계 오차 기록·경고, 기준값은 V5로 확정 (사람 결정 2026-11-18)
6. D6: 설정값 표
7. D1 보완: Heartbeat는 주 Agent 경로만, 유예 종료 조건과 인증 검증 불가 가드, Hub 주소 `clusterIP` 고정 (검토 권고 채택 2026-11-20)
8. D5 보완: 입력 시각 상한 1시간, 시계 역전 배치는 거부 대신 기록 (검토 권고 채택 2026-11-20)

## 교차 검증 질문

1. E5의 "Heartbeat 미수신과 서비스 영향 확인" 중 이 설계가 못 보여 주는 것은? Hub가 있는 노드를 고른 채점자가 있다면 어떻게 설명하는가?
2. 3노드에서 실제로 실패할 지점은? (Hub 노드와 CoreDNS 노드가 같을 때, Agent가 DNS 실패로 전송을 못 해 살아 있는 노드가 Unreachable이 되는 경우)
3. 더 단순한 대안은? (분류 없이 Unreachable만, 시계 경고 없이 기록만)
4. 확인되지 않았는데 사실처럼 쓴 주장은? (K3s의 grace period가 문서 기본 50초와 같다는 것, 탐지 10\~16초 계산, P 근거가 노드 장애를 가려낸다는 가정)

## References

- Node status·`node-monitor-grace-period`: https://kubernetes.io/docs/reference/node/node-status/
- Node status v1.36(기본값 50초): https://v1-36.docs.kubernetes.io/docs/reference/node/node-status/
- 기본값 표기 변경(40초 → 50초) 커밋: https://gitea.cncfstack.com/kubernetes/website/commit/3ba842d4363c774fadc53d16e2950e318c92836c
- Taint 기반 퇴거: https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/#taint-based-evictions

출처 확인 범위: kubernetes.io 문서 본문은 이 세션에서 직접 열지 못했다. 기본값은 위 커밋과 2차 자료(40초 표기)로만 확인했고, 이 클러스터의 실제 값은 V4로 확인한다. 2026-11-20 검토에서 v1.36 문서의 50초 표기를 검색 결과로 확인했다.

## 변경 이력

| 날짜 | 변경 | 근거 |
|---|---|---|
| 2026-11-20 | D1: Heartbeat는 주 Agent 경로만, 수집기 상태 분리 | 수집기도 노드 이름을 `agent_id`로 써서 주 Agent 장애가 가려짐(검토 [1]) |
| 2026-11-20 | D1: 유예 종료에 "TokenReview 첫 성공 뒤 15초" 추가, 인증 검증 불가 가드 | ADR-008 D5의 "재시작 유예에 포함"이 정의되지 않았음. Agent별 예외는 미인증 입력을 믿게 되어 기각(검토 [2]) |
| 2026-11-20 | D1: Hub 주소는 고정 `clusterIP`, 값 `10.43.0.50`(사람 결정: AI 제안값 채택) | CoreDNS 장애 시 전 노드 Unreachable 오탐(검토 [9]) |
| 2026-11-20 | D5: 입력 시각 상한 1시간, 시계 역전 배치 기록 | TASK-001 입력 검증(30초 상한, 역전 거부)이 "시계 오차를 판정에 쓰지 않는다"와 충돌(검토 [24]) |
| 2026-11-20 | Context·D2·D3·교차 검증 질문: grace period를 v1.36 문서 기본 50초로 정리 | 검토 [14] |

- 위 변경은 승인 전(`Proposed`)에 한 것이다. 2026-11-20 사람이 `Accepted`로 승인했다. 검토 기록: [adr-review-2026-11-20.md](../architecture/adr-review-2026-11-20.md). 사람이 권고를 일괄 채택했다(2026-11-20).
