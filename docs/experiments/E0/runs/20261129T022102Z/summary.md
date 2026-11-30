# 실험 결과 — e0-baseline

- 시작: 2026-11-29T02:21:02Z UTC
- 회차 수: 1 (반복 3)
- 시각은 모두 UTC. 탐지 지연 = Hub `opened_at` − 주입 직전 시각(Mac 시계), 복구 지연 = `closed_at` − 복구 조치 직전 시각.
- 오탐 판정 창: 주입 − 60s \~ 복구 + 120s. 대상과 무관한 장애만 "오탐 후보", 대상 서비스·의존 구간 표시는 "연관 표시".
- 오탐 후보는 후보일 뿐이다. 판정은 사람이 한다.

## 결과 표

| 회차 | 변형 | 주입 시각 | 탐지 시각(opened_at) | 탐지 지연 | 심각도·원인·근거 | 복구 조치 시각 | 복구 탐지 시각 | 복구 지연 | 오탐 후보 | 미탐 여부 |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | idle | (주입 없음) | - | - | - | - | - | - | 0 | 해당 없음(기준선) |

## 탐지 지연 집계 (회차 사이 최소·평균·최대)

| 변형 | 회차 | 탐지 지연 최소 | 평균 | 최대 | 확정 지연 평균 | 복구 지연 평균 | 미탐·미확정 | 오탐 후보 합계 |
|---|---|---|---|---|---|---|---|---|
| idle | 1 | - | - | - | - | - | (탐지되지 않아야 함) | 0 |

기준선(E0): 열린 장애 0건 / 0.50시간 = 시간당 0.00건. 모두 오탐으로 센다.

## 회차별 상세

### 회차 1 — idle

- 메모: no fault; every incident opened in the window is a false positive
- 기대: 탐지되지 않음(대조·기준선); 대상 종류 `*`, 대상 `*`
- Hub 시계 − Mac 시계: +9 ms (회차 시작 시점 측정)
- 오탐 판정 창: 2026-11-29T02:21:09.127Z \~ 2026-11-29T02:51:13.561Z

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 없음

**금지 항목 위반(오탐)**: 없음

## 사용한 명령어 (실제 실행 전문, IP는 `<ip>`, 노드는 이름으로 표기)

```text
2026-11-29T02:21:03.111Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-29T02:21:03.365Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-29T02:21:03.550Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-29T02:21:03.639Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-29T02:21:03.726Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-29T02:21:04.054Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-29T02:21:04.182Z $ ssh master-1 -- 'sudo -n true 2>/dev/null || { echo NO_SUDO; exit 0; }
ps -eo stat=,pid=,comm= | awk '\''$1 ~ /^T/ { print "STOPPED:" $3 "[" $2 "]" }'\''
for cid in $(sudo -n k3s crictl ps -q --label io.kubernetes.pod.namespace=online-boutique 2>/dev/null); do
  pid=$(sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid" 2>/dev/null)
  [ -n "$pid" ] || continue
  name=$(sudo -n k3s crictl inspect --output go-template --template '\''{{index .status.labels "io.kubernetes.pod.name"}}'\'' "$cid" 2>/dev/null)
  sudo -n nsenter -t "$pid" -n tc qdisc show dev eth0 2>/dev/null | grep -q netem && echo "NETEM:${name:-$cid}"
  sudo -n nsenter -t "$pid" -n iptables-save 2>/dev/null | grep -q k3s-exp && echo "IPTABLES:${name:-$cid}"
done
sudo -n iptables-save 2>/dev/null | grep -q k3s-exp && echo "IPTABLES:node"
echo DONE'
2026-11-29T02:21:06.931Z $ ssh master-2 -- <the same residue check script as above>
2026-11-29T02:21:07.617Z $ ssh master-3 -- <the same residue check script as above>
2026-11-29T02:21:08.764Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-29T02:21:08.882Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-29T02:21:09.154Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-idle-baseline-*.json
2026-11-29T02:21:09.394Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-idle-baseline-pods.txt
2026-11-29T02:51:13.292Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-idle-final-*.json
2026-11-29T02:51:14.394Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-29T02:20:09.493Z | python3 exp_tool.py transitions --out snapshots/r1-idle-hub-transitions.jsonl
```

## 파일

- `events.jsonl`: 모든 이벤트(UTC ms)
- `incident-trace.jsonl`: 1초 간격 /incidents 관찰에서 변화가 있던 기록
- `snapshots/`: 12개 (r1-idle-baseline-incidents.json, r1-idle-baseline-nodes.json, r1-idle-baseline-pods.txt, r1-idle-baseline-services.json, r1-idle-baseline-summary.json, r1-idle-baseline-topology.json ...)

