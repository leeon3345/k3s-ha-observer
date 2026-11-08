# Cluster Baseline

실험과 탐지 판정의 기준이 되는 클러스터 정상 상태 기록이다.
값은 사람이 직접 확인한 결과만 적는다. 확인하지 않은 항목은 `미확인`으로 둔다.

- 기록일: 미확인
- 기록자: 미확인

## 1. 클러스터 구성 (사용자 진술 기준, 명령 출력으로 미검증)

| 항목 | 값 | 확인 방법 |
|---|---|---|
| 노드 수 / 역할 | 3 (Embedded etcd HA) | `kubectl get nodes -o wide` |
| K3s 버전 | v1.36.4+k3s1 | `kubectl version`, `k3s --version` |
| 아키텍처 | ARM64 (UTM VM) | `kubectl get nodes -o wide` |
| 관측 대상 | Online Boutique, 10개 핵심 서비스 | `kubectl get deploy -A` |
| Online Boutique Namespace | 미확인 | `kubectl get deploy -A` |
| CNI / NetworkPolicy Controller | 미확인 | 서버 설정 확인 (Level 4, 사람) |
| metrics-server 사용 가능 여부 | 미확인 | `kubectl top nodes` |

## 2. 실험 전 확인 항목 (Playbook §10)

| 항목 | 기준 | 결과 |
|---|---|---|
| 노드 Ready | 3/3 Ready | 미확인 |
| etcd member 상태 | 3 members healthy | 미확인 |
| 노드 간 시간 오차 | NTP offset 기록 | 미확인 |
| Pod 배치 | 서비스별 노드 분포 기록 | 미확인 |
| 정상 상태 지표 | 서비스별 CPU·메모리, 응답시간 범위 | 미확인 |
| 호스트 여유 자원 | UTM 호스트 CPU·메모리 사용률 | 미확인 |

## 3. 원본 출력

정제한 명령 출력을 아래에 붙인다. 노드 IP·호스트명 외 민감정보는 제거한다.
