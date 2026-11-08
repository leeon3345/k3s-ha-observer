# Experiments Index

과제 필수 실험 E1~E5의 기록 목록이다. 기록 항목과 지표 정의는 [Playbook §9](../../ENGINEERING_PLAYBOOK.md#9-검증과-증거)를 따른다.
장애 주입과 복구 조치는 사람이 실행한다(Playbook §7 Level 3).

| ID | 실험 | 장애 주입 방법 | 상태 | 기록 |
|---|---|---|---|---|
| E1 | CPU Overload | 특정 서비스에 CPU 부하 | 미실행 | — |
| E2 | Service Failure | 컨테이너/Pod 또는 프로세스 중지 | 미실행 | — |
| E3 | Network Delay | `tc netem delay` | 미실행 | — |
| E4 | Network Failure | 특정 서비스 간 연결 차단 | 미실행 | — |
| E5 | Node Failure | 노드 중지 또는 격리 (한 번에 1노드) | 미실행 | — |

## 실험마다 남길 것

- 실험 전 기준선: [docs/baseline/cluster-baseline.md](../baseline/cluster-baseline.md) 기준 확인 결과
- 시각: 장애 주입, 장애 탐지, 복구 시작, 실제 복구, 복구 감지
- 지표: Detection Latency, Recovery Time, Recovery Detection Latency
- False Positive / False Negative
- 실행 명령과 원본 출력(정제 후), 필요 시 Dashboard 스크린샷
- 롤백 명령과 실제 복구 절차
