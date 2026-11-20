# Experiments Index

과제 필수 실험 E1~E5의 기록 목록이다. 기록 항목과 지표 정의는 [Playbook §9](../../ENGINEERING_PLAYBOOK.md#9-검증과-증거)를 따른다.
장애 주입과 복구 조치는 사람이 실행한다(Playbook §7 Level 3).

| ID | 실험 | 장애 주입 방법 | 상태 | 기록 |
|---|---|---|---|---|
| E1 | CPU Overload | 대상 컨테이너 안에서 `exec` 부하 (아래 조건) | 미실행 | — |
| E2 | Service Failure | 컨테이너/Pod 또는 프로세스 중지 | 미실행 | — |
| E3 | Network Delay | `tc netem delay` | 미실행 | — |
| E4 | Network Failure | 대상 서비스 Ingress 차단 정책 + frontend `rollout restart` (아래 조건) | 미실행 | — |
| E5 | Node Failure | 노드 중지 또는 격리 (한 번에 1노드, Hub·CoreDNS가 없는 노드). Hub 노드는 E5-H로 따로 | 미실행 | — |

## 실험마다 남길 것

- 실험 전 기준선: [docs/baseline/cluster-baseline.md](../baseline/cluster-baseline.md) 기준 확인 결과
- 시각: 장애 주입, 장애 탐지, 복구 시작, 실제 복구, 복구 감지
- 지표: Detection Latency, Recovery Time, Recovery Detection Latency
- False Positive / False Negative
- 실행 명령과 원본 출력(정제 후), 필요 시 Dashboard 스크린샷
- 롤백 명령과 실제 복구 절차

## 절차서에 넣을 조건 (사람 결정 2026-11-20, [검토](../architecture/adr-review-2026-11-20.md) [6]·[7]·[8])

절차서 본문(명령, 롤백, 기록 양식)은 별도 Task로 쓴다. 아래는 그 절차서가 지켜야 할 조건이다.

- 공통: 탐지 시각은 확정 시각(DOWN·WARN·Unreachable)으로 재고 첫 이상 신호 시각도 기록한다(ADR-006 Context). 오탐 측정 구간(예: 정상 1시간)을 정한다. `curl` 트래픽 스크립트(ADR-011 D6)를 켜고 끈 시각을 적는다. 실험 직전 Pod 배치를 다시 기록한다.
- E1: 대상 컨테이너 안에서 `kubectl exec`로 부하를 준다(인터프리터가 있는 currencyservice·recommendationservice·emailservice 후보). 실험 전 `kubectl exec <pod> -n online-boutique -- node -v` 또는 `python3 --version`으로 인터프리터를 직접 실행해 확인한다(최소 이미지에는 `which`가 없을 수 있음). 임시 디버그 컨테이너는 대상 컨테이너 CPU를 올리지 않으므로 쓰지 않는다. 요청 폭주(NodePort 동시 요청)는 구두 요구 "요청 폭주·드롭" 검증용으로 따로 한다.
- E3: 지연 주입 위치(대상 Pod netns / 노드 NIC)를 절차서에서 정한다. 위치에 따라 연결 시간과 업무 호출 응답 시간 중 무엇이 늘어나는지가 다르다(ADR-002 Consequences).
- E4: 대상 서비스(예: productcatalogservice)의 **Ingress**를 막는 정책을 쓴다(출발 노드 egress 차단이면 conntrack에 `SYN_SENT`가 남지 않음, ADR-011 Consequences). frontend와 대상이 다른 노드인지 실험 직전에 확인한다. 정책 적용 → `kubectl rollout restart deploy/frontend -n online-boutique`(새 Pod가 Ready가 된 뒤 옛 Pod가 내려가므로 단기 재시작 DOWN이 섞이지 않음) → 새 Pod Ready 뒤부터 측정한다. 사전에 쓰는 frontend 이미지가 기동할 때 하위 서비스 연결을 기다리지 않는지 1회 확인한다(기다리면 차단 중 Ready가 되지 않음).
- E5: Hub와 CoreDNS가 없는 노드를 대상으로 한다(2026-11-20 기준 master-1. Hub 선호 노드 master-3, CoreDNS master-2). Hub 노드 정지는 E5-H로 따로 재고 통과 기준 없이 단계별 시각만 기록한다(ADR-005 D3).
