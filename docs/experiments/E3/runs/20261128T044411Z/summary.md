# 실험 결과 — e3-delay

- 시작: 2026-11-28T04:44:11Z UTC
- 회차 수: 2 (반복 1)
- 시각은 모두 UTC. 탐지 지연 = Hub `opened_at` − 주입 직전 시각(Mac 시계), 복구 지연 = `closed_at` − 복구 조치 직전 시각.
- 오탐 판정 창: 주입 − 60s \~ 복구 + 120s. 대상과 무관한 장애만 "오탐 후보", 대상 서비스·의존 구간 표시는 "연관 표시".
- 오탐 후보는 후보일 뿐이다. 판정은 사람이 한다.

## 결과 표

| 회차 | 변형 | 주입 시각 | 탐지 시각(opened_at) | 탐지 지연 | 심각도·원인·근거 | 복구 조치 시각 | 복구 탐지 시각 | 복구 지연 | 오탐 후보 | 미탐 여부 |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | high | 04:44:19.620Z | 04:44:28.927Z | 9.3s | warn · latency · ADR-006 D4 지연 WARN; 실측 3 of 3 points slow; 기준 x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive | 04:47:20.153Z | 04:47:23.928Z | 3.8s | 0 + 연관 1 | 아니오 |
| 2 | control | 04:49:32.048Z | - | - | - | 04:52:32.731Z | - | - | 0 + 연관 1 | 해당 없음(대조: 탐지되면 오탐) |

## 탐지 지연 집계 (회차 사이 최소·평균·최대)

| 변형 | 회차 | 탐지 지연 최소 | 평균 | 최대 | 확정 지연 평균 | 복구 지연 평균 | 미탐·미확정 | 오탐 후보 합계 |
|---|---|---|---|---|---|---|---|---|
| high | 1 | 9.3s | 9.3s | 9.3s | 9.3s | 3.8s | 0 | 0 |
| control | 1 | - | - | - | - | - | (탐지되지 않아야 함) | 0 |

## 회차별 상세

### 회차 1 — high

- 메모: netem delay = 3 x WARN line, must be detected
- 기대: 탐지됨; 대상 종류 `latency`, 대상 `currencyservice`
- Hub 시계 − Mac 시계: -3 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-28T04:44:19.620Z / 직후 2026-11-28T04:44:19.788Z (UTC)
- 복구 조치: 직전 2026-11-28T04:47:20.153Z / 직후 2026-11-28T04:47:20.689Z (UTC)
- 오탐 판정 창: 2026-11-28T04:43:19.620Z \~ 2026-11-28T04:49:24.605Z

**대상 장애 inc-d251222a-000009** (kind=latency target=currencyservice)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-28T04:44:28.927Z |
| 엔진 판정 opened_at | 2026-11-28T04:44:28.927Z |
| 확정(down·warn·unreachable) | 2026-11-28T04:44:28.927Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-28T04:44:29.362Z |
| 첫 정상 recovered_at | 2026-11-28T04:47:22.927Z |
| 닫힘 closed_at | 2026-11-28T04:47:23.928Z |

상태 전이:

- 04:44:28.927Z `Hub` incident_opened  → warn latency
- 04:44:29.362Z `script` seen severity=warn class=latency open
- 04:47:23.928Z `Hub` incident_closed warn → closed latency
- 04:47:24.513Z `script` seen severity=warn class=latency closed

**Hub 로그의 전이 근거** (`incident transition`)

전이 근거 로그 없음 (이 회차의 Hub 로그를 저장하지 못했거나 이미지에 전이 로그가 없다)

**개시 근거(evidence)**

- rule: ADR-006 D4 지연 WARN
- threshold: x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
- actual: 3 of 3 points slow
- note: baseline source: configured initial value (기준선 초기값)
- result_at: 2026-11-28T04:44:28.927304789Z
- point master-1: slow (connect 182.3ms health 182.1ms business 0.0ms) streak=0 value_ms=182.306124 at=2026-11-28T04:44:26.927286902Z
- point master-2: slow (connect 182.6ms health 184.2ms business 0.0ms) streak=0 value_ms=184.193544 at=2026-11-28T04:44:28.927304789Z
- point master-3: slow (connect 180.4ms health 181.3ms business 0.0ms) streak=0 value_ms=181.265536 at=2026-11-28T04:44:28.927304789Z

```json
{
  "actual": "3 of 3 points slow",
  "note": "baseline source: configured initial value (기준선 초기값)",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:44:26.927286902Z",
      "outcome": "slow (connect 182.3ms health 182.1ms business 0.0ms)",
      "streak": 0,
      "value_ms": 182.306124
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:44:28.927304789Z",
      "outcome": "slow (connect 182.6ms health 184.2ms business 0.0ms)",
      "streak": 0,
      "value_ms": 184.193544
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:44:28.927304789Z",
      "outcome": "slow (connect 180.4ms health 181.3ms business 0.0ms)",
      "streak": 0,
      "value_ms": 181.265536
    }
  ],
  "result_at": "2026-11-28T04:44:28.927304789Z",
  "rule": "ADR-006 D4 지연 WARN",
  "threshold": "x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D4 지연 WARN
- threshold: x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
- actual: 0 of 3 points slow
- note: baseline source: configured initial value (기준선 초기값)
- result_at: 2026-11-28T04:47:23.92836832Z
- point master-1: within baseline (connect 2.0ms health 5.6ms business 0.0ms) streak=0 value_ms=5.592624 at=2026-11-28T04:47:21.926764425Z
- point master-2: within baseline (connect 0.9ms health 4.8ms business 0.0ms) streak=0 value_ms=4.760674 at=2026-11-28T04:47:23.92836832Z
- point master-3: within baseline (connect 0.7ms health 1.8ms business 0.0ms) streak=0 value_ms=1.755496 at=2026-11-28T04:47:22.927142565Z

```json
{
  "actual": "0 of 3 points slow",
  "note": "baseline source: configured initial value (기준선 초기값)",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:47:21.926764425Z",
      "outcome": "within baseline (connect 2.0ms health 5.6ms business 0.0ms)",
      "streak": 0,
      "value_ms": 5.592624
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:47:23.92836832Z",
      "outcome": "within baseline (connect 0.9ms health 4.8ms business 0.0ms)",
      "streak": 0,
      "value_ms": 4.760674
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:47:22.927142565Z",
      "outcome": "within baseline (connect 0.7ms health 1.8ms business 0.0ms)",
      "streak": 0,
      "value_ms": 1.755496
    }
  ],
  "result_at": "2026-11-28T04:47:23.92836832Z",
  "rule": "ADR-006 D4 지연 WARN",
  "threshold": "x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 
- inc-d251222a-000010 `latency/frontend` warn opened 04:44:33.927Z — ADR-006 D4 지연 WARN; 실측 3 of 3 points slow; 기준 x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
  - 복구 근거: {"actual": "1 of 3 points slow", "note": "baseline source: configured initial value (기준선 초기값)", "points": [{"agent": "master-1", "at": "2026-11-28T04:47:21.926764425Z", "outcome": "slow (connect 0.2ms health 2.5ms business 1836.3ms)", "streak": 0, "value_ms": 1836.317598}, {"agent": "master-2", "at"

**금지 항목 위반(오탐)**: 없음

### 회차 2 — control

- 메모: netem delay = WARN line / 3, must NOT be detected (a latency incident is a false positive)
- 기대: 탐지되지 않음(대조·기준선); 대상 종류 `latency`, 대상 `currencyservice`
- Hub 시계 − Mac 시계: +1 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-28T04:49:32.048Z / 직후 2026-11-28T04:49:32.167Z (UTC)
- 복구 조치: 직전 2026-11-28T04:52:32.731Z / 직후 2026-11-28T04:52:33.191Z (UTC)
- 오탐 판정 창: 2026-11-28T04:48:32.048Z \~ 2026-11-28T04:54:33.191Z

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 
- inc-d251222a-000011 `latency/frontend` warn opened 04:49:43.927Z — ADR-006 D4 지연 WARN; 실측 2 of 3 points slow; 기준 x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
  - 복구 근거: {"actual": "1 of 3 points slow", "note": "baseline source: configured initial value (기준선 초기값)", "points": [{"agent": "master-1", "at": "2026-11-28T04:52:36.927485113Z", "outcome": "slow (connect 0.6ms health 2.8ms business 230.2ms)", "streak": 0, "value_ms": 230.220142}, {"agent": "master-2", "at": 

**금지 항목 위반(오탐)**: 없음

## 사용한 명령어 (실제 실행 전문, IP는 `<ip>`, 노드는 이름으로 표기)

```text
2026-11-28T04:44:11.722Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-28T04:44:11.930Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-28T04:44:12.125Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-28T04:44:12.220Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-28T04:44:12.320Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-28T04:44:12.680Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-28T04:44:12.864Z $ ssh master-1 -- 'sudo -n true 2>/dev/null || { echo NO_SUDO; exit 0; }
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
2026-11-28T04:44:14.369Z $ ssh master-2 -- <the same residue check script as above>
2026-11-28T04:44:15.348Z $ ssh master-3 -- <the same residue check script as above>
2026-11-28T04:44:17.453Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-28T04:44:17.597Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-28T04:44:18.022Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-high-baseline-*.json
2026-11-28T04:44:18.377Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-high-baseline-pods.txt
2026-11-28T04:44:18.535Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-28T04:44:18.661Z $ ssh master-3 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-cnmp2 --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-28T04:44:19.075Z $ ssh master-3 -- 'sudo -n modinfo sch_netem >/dev/null && echo netem-available'
2026-11-28T04:44:19.178Z $ GET /api/v1/metrics?target=service:currencyservice&since=15m  -> the WARN threshold of the response chart (python3 exp_tool.py warn-line)
2026-11-28T04:44:19.689Z $ ssh master-3 -- 'sudo -n nsenter -t 299125 -n tc qdisc add dev eth0 root netem delay 180ms'
2026-11-28T04:44:30.569Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-high-detect-*.json
2026-11-28T04:44:30.916Z $ ssh master-3 -- 'sudo -n nsenter -t 299125 -n tc qdisc show dev eth0'
2026-11-28T04:47:20.218Z $ ssh master-3 -- 'sudo -n nsenter -t 299125 -n tc qdisc del dev eth0 root 2>/dev/null; true'
2026-11-28T04:47:20.304Z $ ssh master-3 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-cnmp2 --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-28T04:47:20.919Z $ ssh master-3 -- 'sudo -n nsenter -t 299125 -n tc qdisc show dev eth0'
2026-11-28T04:47:24.716Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-high-recovered-*.json
2026-11-28T04:47:24.978Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-high-recovered-pods.txt
2026-11-28T04:49:26.049Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-28T04:43:19.620Z | python3 exp_tool.py transitions --out snapshots/r1-high-hub-transitions.jsonl
2026-11-28T04:49:26.619Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-28T04:49:26.714Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-28T04:49:26.880Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-28T04:49:26.971Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-28T04:49:27.061Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-28T04:49:27.329Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-28T04:49:27.445Z $ ssh master-1 -- <the same residue check script as above>
2026-11-28T04:49:28.673Z $ ssh master-2 -- <the same residue check script as above>
2026-11-28T04:49:29.437Z $ ssh master-3 -- <the same residue check script as above>
2026-11-28T04:49:30.805Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-28T04:49:30.924Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-28T04:49:31.199Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-control-baseline-*.json
2026-11-28T04:49:31.434Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r2-control-baseline-pods.txt
2026-11-28T04:49:31.539Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-28T04:49:31.630Z $ ssh master-3 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-cnmp2 --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-28T04:49:31.902Z $ ssh master-3 -- 'sudo -n modinfo sch_netem >/dev/null && echo netem-available'
2026-11-28T04:49:32.101Z $ ssh master-3 -- 'sudo -n nsenter -t 299125 -n tc qdisc add dev eth0 root netem delay 20ms'
2026-11-28T04:51:02.188Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-control-detect-*.json
2026-11-28T04:51:02.461Z $ ssh master-3 -- 'sudo -n nsenter -t 299125 -n tc qdisc show dev eth0'
2026-11-28T04:52:32.797Z $ ssh master-3 -- 'sudo -n nsenter -t 299125 -n tc qdisc del dev eth0 root 2>/dev/null; true'
2026-11-28T04:52:32.881Z $ ssh master-3 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-cnmp2 --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-28T04:52:33.404Z $ ssh master-3 -- 'sudo -n nsenter -t 299125 -n tc qdisc show dev eth0'
2026-11-28T04:52:33.741Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-control-recovered-*.json
2026-11-28T04:52:33.979Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r2-control-recovered-pods.txt
2026-11-28T04:54:34.973Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-28T04:48:32.048Z | python3 exp_tool.py transitions --out snapshots/r2-control-hub-transitions.jsonl
```

## 파일

- `events.jsonl`: 모든 이벤트(UTC ms)
- `incident-trace.jsonl`: 1초 간격 /incidents 관찰에서 변화가 있던 기록
- `snapshots/`: 36개 (r1-high-baseline-incidents.json, r1-high-baseline-nodes.json, r1-high-baseline-pods.txt, r1-high-baseline-services.json, r1-high-baseline-summary.json, r1-high-baseline-topology.json ...)

