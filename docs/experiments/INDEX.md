# Experiments Index

과제 필수 실험 E1\~E5의 기록 목록이다. 기록 항목과 지표 정의는 [Playbook §9](../../ENGINEERING_PLAYBOOK.md#9-검증과-증거)를 따른다.
장애 주입과 복구 조치는 사람이 실행한다(Playbook §7 Level 3).

| ID | 실험 | 장애 주입 방법 | 상태 | 기록 |
|---|---|---|---|---|
| NORMAL | 오탐 측정 (E0 정상 30분 기준선) | 없음. 트래픽만 켜고 30분 (`02:21:09Z~02:51:13Z`, 0건/h) ([절차](PROCEDURES.md#15-오탐미탐-측정)) | 완료 | [20261129T022102Z](E0/runs/20261129T022102Z/summary.md) · [오버헤드 실측](E0/observer-overhead.md) |
| E1 | CPU Overload | 대상 컨테이너 안에서 `exec` 부하 (`3회`, `SIGKILL` 정리) ([절차](PROCEDURES.md#2-e1--cpu-과부하)) | 완료 | [r1](E1/runs/20261128T033205Z/summary.md), [r2·r3](E1/runs/20261128T034124Z/summary.md) |
| E1-b | 요청 폭주·드롭 (구두 요구) | Mac에서 frontend NodePort로 동시 요청 `ob-traffic.sh burst 60 60` ([절차](PROCEDURES.md#3-e1-b--요청-폭주드롭-구두-요구)) | 완료 | [20261129T034626Z](E1-b/runs/20261129T034626Z/summary.md) |
| E2 | Service Failure | 컨테이너/Pod 또는 프로세스 중지. 아래 E2-a·E2-b로 나눈다 | 완료 | 아래 E2-a · E2-b |
| E2-a | 서비스 중지 (scale 0·Pod 삭제 각 3회, 대상 currencyservice) | `kubectl scale --replicas=0` 약 2분 뒤 복원, `kubectl delete pod` ([절차](PROCEDURES.md#5-e2-a--서비스-중지-scale-0-변형), [Pod 삭제](PROCEDURES.md#4-e2-a--서비스-중지-pod-삭제-변형)) | 완료 | [040256Z](E2-a/runs/20261128T040256Z/summary.md), [010206Z](E2-a/runs/20261129T010206Z/summary.md) |
| E2-b | 응답 없음 (3회, 구두 요구: 무한루프/먹통, 대상 currencyservice) | 노드에서 `crictl`로 찾은 주 프로세스에 `SIGSTOP` 약 2분 뒤 `SIGCONT` ([절차](PROCEDURES.md#6-e2-b--응답-없음-sigstop-구두-요구-무한루프)) | 완료 | [043450Z](E2-b/runs/20261128T043450Z/summary.md), [011906Z](E2-b/runs/20261129T011906Z/summary.md) |
| E3 | Network Delay (180ms 3회 · 대조군 20ms 2회) | `tc netem delay`, 대상 Pod netns ([절차](PROCEDURES.md#7-e3--통신-지연)) | 완료 | [044411Z](E3/runs/20261128T044411Z/summary.md), [012729Z](E3/runs/20261129T012729Z/summary.md) |
| E4 | Network Failure (3회 + NetworkPolicy L2 교차 검증) | frontend Pod netns에서 productcatalogservice:3550으로 `iptables DROP` ([절차](PROCEDURES.md#8-e4--통신-실패)) | 완료 | [050929Z](E4/runs/20261128T050929Z/summary.md), [014312Z](E4/runs/20261129T014312Z/summary.md), [L2 netpol](E4/runs/20261129T035400Z-netpol/summary.md) |
| E5 | Node Failure (3회, master-1) | VM 강제 정지 180초 유지 후 재시작 (Hub·CoreDNS 없는 노드) ([절차](PROCEDURES.md#9-e5--노드-장애)) | 완료 | [054101Z](E5/runs/20261128T054101Z/summary.md), [020239Z](E5/runs/20261129T020239Z/summary.md), [021050Z](E5/runs/20261129T021050Z/summary.md) |
| E5-H | Hub 노드 장애 (통과 기준 없음, TASK-015 머지 뒤) | Hub가 있는 노드 정지 ([절차](PROCEDURES.md#10-e5-h--hub-노드-장애-task-015-머지-뒤)) | 측정하지 않음 | — |
| AC10 | 보너스 L3 동적 발견 · 10분 유휴 전환 | 트래픽 OFF 후 `task-014-check.sh v6 watch` 12분 감시 | 완료 (`AGREE`) | [20261129T030012Z](AC10/runs/20261129T030012Z/summary.md) |

이전 번호: E2-a Pod 삭제, E2-b 지속 중단, E2-c 먹통(2026-11-28에 위 번호로 바뀜. 수동 기록기 `exp.sh`는 이전 번호를 그대로 쓴다).

절차서: [PROCEDURES.md](PROCEDURES.md) (TASK-013). 자동 실행은 [scripts/exp/README.md](../../scripts/exp/README.md)(TASK-018)이고 그 기록 폴더는 `docs/experiments/<E#>/runs/<UTC시각>/`다. 수동 기록 폴더는 `docs/experiments/<ID>/<UTC 날짜>-r<N>/`이고 `scripts/exp.sh`가 만든다. 결과 표는 `scripts/exp-summary.py`가 만든다.

## 실험마다 남길 것

- 실험 전 기준선: [docs/baseline/cluster-baseline.md](../baseline/cluster-baseline.md) 기준 확인 결과
- 시각: 장애 주입, 장애 탐지, 복구 시작, 실제 복구, 복구 감지
- 지표: Detection Latency, Recovery Time, Recovery Detection Latency
- False Positive / False Negative
- 실행 명령과 원본 출력(정제 후), 필요 시 Dashboard 스크린샷
- 롤백 명령과 실제 복구 절차

## 절차서에 넣을 조건 (사람 결정 2026-11-20, [검토](../architecture/adr-review-2026-11-20.md) [6]·[7]·[8])

절차서 본문(명령, 롤백, 기록 양식)은 [PROCEDURES.md](PROCEDURES.md)(TASK-013)에 있다. 아래는 그 절차서가 지켜야 할 조건이고, 반영 위치는 PROCEDURES.md 13절의 표에 있다.

- 공통: 탐지 시각은 확정 시각(DOWN·WARN·Unreachable)으로 재고 첫 이상 신호 시각도 기록한다(ADR-006 Context). 오탐 측정 구간(예: 정상 1시간)을 정한다. `curl` 트래픽 스크립트(ADR-011 D6)를 켜고 끈 시각을 적는다. 실험 직전 Pod 배치를 다시 기록한다.
- E1: 대상 컨테이너 안에서 `kubectl exec`로 부하를 준다. 기본 대상은 python3와 CPU limit(200m)이 있는 `recommendationservice`다(2026-11-28). 실험 전 `kubectl exec <pod> -n online-boutique -- python3 --version`으로 인터프리터를 직접 실행해 확인한다(최소 이미지에는 `which`가 없을 수 있음). 임시 디버그 컨테이너는 대상 컨테이너 CPU를 올리지 않으므로 쓰지 않는다. 요청 폭주(NodePort 동시 요청)는 구두 요구 "요청 폭주·드롭" 검증용으로 따로 한다.
- E3: 지연 주입 위치(대상 Pod netns / 노드 NIC)를 절차서에서 정한다. 위치에 따라 연결 시간과 업무 호출 응답 시간 중 무엇이 늘어나는지가 다르다(ADR-002 Consequences).
- E4 (2026-11-28 변경, TASK-018): 구간은 frontend → productcatalogservice:3550(읽기 업무 호출, ADR-002 D6 A안)이고, 주입은 **frontend Pod netns의 `iptables DROP`**(노드에서 `nsenter`)이다. 이유: NetworkPolicy는 이미 맺어진(ESTABLISHED) gRPC 연결을 끊지 못해 `rollout restart`가 필요하고 그 재시작이 별도 장애로 섞여 탐지 지연·오탐 측정을 오염시킨다. iptables는 기존 연결까지 즉시 끊는다. Agent의 Probe는 Agent netns 출발이라 막히지 않아 대상의 헬스는 정상으로 남는다. 노드에서 `iptables`/`nsenter`가 안 되면 기존 NetworkPolicy 방식(대상 Ingress 차단 + frontend `rollout restart`, 새 Pod Ready부터 측정, [deploy/experiments/e4-deny-productcatalog.yaml](../../deploy/experiments/e4-deny-productcatalog.yaml))으로 대체한다. 절차는 PROCEDURES.md 8절이다.
- E5: Hub와 CoreDNS가 없는 노드를 대상으로 한다(2026-11-20 기준 master-1. Hub 선호 노드 master-3, CoreDNS master-2). Hub 노드 정지는 E5-H로 따로 재고 통과 기준 없이 단계별 시각만 기록한다(ADR-005 D3).
