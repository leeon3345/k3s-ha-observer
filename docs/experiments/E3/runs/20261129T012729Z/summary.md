# 실험 결과 — e3-delay

- 시작: 2026-11-29T01:27:29Z UTC
- 회차 수: 3 (반복 2)
- 시각은 모두 UTC. 탐지 지연 = Hub `opened_at` − 주입 직전 시각(Mac 시계), 복구 지연 = `closed_at` − 복구 조치 직전 시각.
- 오탐 판정 창: 주입 − 60s \~ 복구 + 120s. 대상과 무관한 장애만 "오탐 후보", 대상 서비스·의존 구간 표시는 "연관 표시".
- 오탐 후보는 후보일 뿐이다. 판정은 사람이 한다.

## 결과 표

| 회차 | 변형 | 주입 시각 | 탐지 시각(opened_at) | 탐지 지연 | 심각도·원인·근거 | 복구 조치 시각 | 복구 탐지 시각 | 복구 지연 | 오탐 후보 | 미탐 여부 |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | high | 01:27:36.928Z | 01:27:47.543Z | 10.6s | warn · latency · ADR-006 D4 지연 WARN; 실측 3 of 3 points slow; 기준 x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive | 01:30:37.449Z | 01:30:43.542Z | 6.1s | 0 + 연관 1 | 아니오 |
| 2 | control | 01:32:53.362Z | - | - | - | 01:35:53.515Z | - | - | 0 + 연관 1 | 해당 없음(대조: 탐지되면 오탐) |
| 3 | high | 01:38:03.284Z | 01:38:12.542Z | 9.3s | warn · latency · ADR-006 D4 지연 WARN; 실측 3 of 3 points slow; 기준 x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive | 01:41:03.714Z | 01:41:08.542Z | 4.8s | 0 + 연관 1 | 아니오 |

## 탐지 지연 집계 (회차 사이 최소·평균·최대)

| 변형 | 회차 | 탐지 지연 최소 | 평균 | 최대 | 확정 지연 평균 | 복구 지연 평균 | 미탐·미확정 | 오탐 후보 합계 |
|---|---|---|---|---|---|---|---|---|
| high | 2 | 9.3s | 9.9s | 10.6s | 9.9s | 5.5s | 0 | 0 |
| control | 1 | - | - | - | - | - | (탐지되지 않아야 함) | 0 |

## 회차별 상세

### 회차 1 — high

- 메모: netem delay = 3 x WARN line, must be detected
- 기대: 탐지됨; 대상 종류 `latency`, 대상 `currencyservice`
- Hub 시계 − Mac 시계: +31 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-29T01:27:36.928Z / 직후 2026-11-29T01:27:37.139Z (UTC)
- 복구 조치: 직전 2026-11-29T01:30:37.449Z / 직후 2026-11-29T01:30:38.265Z (UTC)
- 오탐 판정 창: 2026-11-29T01:26:36.928Z \~ 2026-11-29T01:32:44.399Z

**대상 장애 inc-a78207df-000015** (kind=latency target=currencyservice)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-29T01:27:47.543Z |
| 엔진 판정 opened_at | 2026-11-29T01:27:47.543Z |
| 확정(down·warn·unreachable) | 2026-11-29T01:27:47.543Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-29T01:27:47.877Z |
| 첫 정상 recovered_at | 2026-11-29T01:30:42.542Z |
| 닫힘 closed_at | 2026-11-29T01:30:43.542Z |

상태 전이:

- 01:27:47.543Z `Hub` incident_opened  → warn latency
- 01:27:47.877Z `script` seen severity=warn class=latency open
- 01:30:43.542Z `Hub` incident_closed warn → closed latency
- 01:30:43.634Z `script` seen severity=warn class=latency closed

**Hub 로그의 전이 근거** (`incident transition`)

전이 근거 로그 없음 (이 회차의 Hub 로그를 저장하지 못했거나 이미지에 전이 로그가 없다)

**개시 근거(evidence)**

- rule: ADR-006 D4 지연 WARN
- threshold: x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
- actual: 3 of 3 points slow
- note: baseline source: configured initial value (기준선 초기값)
- result_at: 2026-11-29T01:27:47.543145881Z
- point master-1: slow (connect 182.1ms health 181.0ms business 0.0ms) streak=0 value_ms=182.122604 at=2026-11-29T01:27:47.543145881Z
- point master-2: slow (connect 184.0ms health 215.0ms business 0.0ms) streak=0 value_ms=215.017274 at=2026-11-29T01:27:47.543145881Z
- point master-3: slow (connect 195.0ms health 203.9ms business 0.0ms) streak=0 value_ms=203.918922 at=2026-11-29T01:27:46.542015119Z

```json
{
  "actual": "3 of 3 points slow",
  "note": "baseline source: configured initial value (기준선 초기값)",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:27:47.543145881Z",
      "outcome": "slow (connect 182.1ms health 181.0ms business 0.0ms)",
      "streak": 0,
      "value_ms": 182.122604
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:27:47.543145881Z",
      "outcome": "slow (connect 184.0ms health 215.0ms business 0.0ms)",
      "streak": 0,
      "value_ms": 215.017274
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:27:46.542015119Z",
      "outcome": "slow (connect 195.0ms health 203.9ms business 0.0ms)",
      "streak": 0,
      "value_ms": 203.918922
    }
  ],
  "result_at": "2026-11-29T01:27:47.543145881Z",
  "rule": "ADR-006 D4 지연 WARN",
  "threshold": "x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D4 지연 WARN
- threshold: x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
- actual: 0 of 3 points slow
- note: baseline source: configured initial value (기준선 초기값)
- result_at: 2026-11-29T01:30:42.542284617Z
- point master-1: within baseline (connect 0.5ms health 7.0ms business 0.0ms) streak=0 value_ms=7.017372 at=2026-11-29T01:30:42.542284617Z
- point master-2: within baseline (connect 2.0ms health 7.9ms business 0.0ms) streak=0 value_ms=7.881894 at=2026-11-29T01:30:42.542284617Z
- point master-3: within baseline (connect 2.2ms health 6.3ms business 0.0ms) streak=0 value_ms=6.256766 at=2026-11-29T01:30:41.54282657Z

```json
{
  "actual": "0 of 3 points slow",
  "note": "baseline source: configured initial value (기준선 초기값)",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:30:42.542284617Z",
      "outcome": "within baseline (connect 0.5ms health 7.0ms business 0.0ms)",
      "streak": 0,
      "value_ms": 7.017372
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:30:42.542284617Z",
      "outcome": "within baseline (connect 2.0ms health 7.9ms business 0.0ms)",
      "streak": 0,
      "value_ms": 7.881894
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:30:41.54282657Z",
      "outcome": "within baseline (connect 2.2ms health 6.3ms business 0.0ms)",
      "streak": 0,
      "value_ms": 6.256766
    }
  ],
  "result_at": "2026-11-29T01:30:42.542284617Z",
  "rule": "ADR-006 D4 지연 WARN",
  "threshold": "x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 
- inc-a78207df-000016 `latency/frontend` warn opened 01:27:52.541Z — ADR-006 D4 지연 WARN; 실측 3 of 3 points slow; 기준 x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
  - 복구 근거: {"actual": "1 of 3 points slow", "note": "baseline source: configured initial value (기준선 초기값)", "points": [{"agent": "master-1", "at": "2026-11-29T01:30:42.542284617Z", "outcome": "slow (connect 1.5ms health 1.2ms business 1064.2ms)", "streak": 0, "value_ms": 1064.190542}, {"agent": "master-2", "at"

**금지 항목 위반(오탐)**: 없음

### 회차 2 — control

- 메모: netem delay = WARN line / 3, must NOT be detected (a latency incident is a false positive)
- 기대: 탐지되지 않음(대조·기준선); 대상 종류 `latency`, 대상 `currencyservice`
- Hub 시계 − Mac 시계: +37 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-29T01:32:53.362Z / 직후 2026-11-29T01:32:53.527Z (UTC)
- 복구 조치: 직전 2026-11-29T01:35:53.515Z / 직후 2026-11-29T01:35:54.228Z (UTC)
- 오탐 판정 창: 2026-11-29T01:31:53.362Z \~ 2026-11-29T01:37:54.228Z

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 
- inc-a78207df-000017 `latency/frontend` warn opened 01:33:01.542Z — ADR-006 D4 지연 WARN; 실측 2 of 3 points slow; 기준 x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
  - 복구 근거: {"actual": "1 of 3 points slow", "note": "baseline source: configured initial value (기준선 초기값)", "points": [{"agent": "master-1", "at": "2026-11-29T01:35:57.542989957Z", "outcome": "slow (connect 34.4ms health 132.6ms business 158.1ms)", "streak": 0, "value_ms": 158.055494}, {"agent": "master-2", "at

**금지 항목 위반(오탐)**: 없음

### 회차 3 — high

- 메모: netem delay = 3 x WARN line, must be detected
- 기대: 탐지됨; 대상 종류 `latency`, 대상 `currencyservice`
- Hub 시계 − Mac 시계: +45 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-29T01:38:03.284Z / 직후 2026-11-29T01:38:03.403Z (UTC)
- 복구 조치: 직전 2026-11-29T01:41:03.714Z / 직후 2026-11-29T01:41:04.343Z (UTC)
- 오탐 판정 창: 2026-11-29T01:37:03.284Z \~ 2026-11-29T01:43:10.575Z

**대상 장애 inc-a78207df-000018** (kind=latency target=currencyservice)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-29T01:38:12.542Z |
| 엔진 판정 opened_at | 2026-11-29T01:38:12.542Z |
| 확정(down·warn·unreachable) | 2026-11-29T01:38:12.542Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-29T01:38:13.493Z |
| 첫 정상 recovered_at | 2026-11-29T01:41:07.542Z |
| 닫힘 closed_at | 2026-11-29T01:41:08.542Z |

상태 전이:

- 01:38:12.542Z `Hub` incident_opened  → warn latency
- 01:38:13.493Z `script` seen severity=warn class=latency open
- 01:41:08.542Z `Hub` incident_closed warn → closed latency
- 01:41:09.481Z `script` seen severity=warn class=latency closed

**Hub 로그의 전이 근거** (`incident transition`)

전이 근거 로그 없음 (이 회차의 Hub 로그를 저장하지 못했거나 이미지에 전이 로그가 없다)

**개시 근거(evidence)**

- rule: ADR-006 D4 지연 WARN
- threshold: x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
- actual: 3 of 3 points slow
- note: baseline source: configured initial value (기준선 초기값)
- result_at: 2026-11-29T01:38:12.542672849Z
- point master-1: slow (connect 194.3ms health 217.9ms business 0.0ms) streak=0 value_ms=217.875735 at=2026-11-29T01:38:12.542672849Z
- point master-2: slow (connect 244.4ms health 182.4ms business 0.0ms) streak=0 value_ms=244.369359 at=2026-11-29T01:38:12.542672849Z
- point master-3: slow (connect 221.5ms health 201.3ms business 0.0ms) streak=0 value_ms=221.49788 at=2026-11-29T01:38:11.542712812Z

```json
{
  "actual": "3 of 3 points slow",
  "note": "baseline source: configured initial value (기준선 초기값)",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:38:12.542672849Z",
      "outcome": "slow (connect 194.3ms health 217.9ms business 0.0ms)",
      "streak": 0,
      "value_ms": 217.875735
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:38:12.542672849Z",
      "outcome": "slow (connect 244.4ms health 182.4ms business 0.0ms)",
      "streak": 0,
      "value_ms": 244.369359
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:38:11.542712812Z",
      "outcome": "slow (connect 221.5ms health 201.3ms business 0.0ms)",
      "streak": 0,
      "value_ms": 221.49788
    }
  ],
  "result_at": "2026-11-29T01:38:12.542672849Z",
  "rule": "ADR-006 D4 지연 WARN",
  "threshold": "x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D4 지연 WARN
- threshold: x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
- actual: 0 of 3 points slow
- note: baseline source: configured initial value (기준선 초기값)
- result_at: 2026-11-29T01:41:07.542390258Z
- point master-1: within baseline (connect 0.1ms health 8.8ms business 0.0ms) streak=0 value_ms=8.804852 at=2026-11-29T01:41:07.542390258Z
- point master-2: within baseline (connect 1.1ms health 5.8ms business 0.0ms) streak=0 value_ms=5.777215 at=2026-11-29T01:41:07.542390258Z
- point master-3: within baseline (connect 1.2ms health 7.7ms business 0.0ms) streak=0 value_ms=7.738217 at=2026-11-29T01:41:06.543012683Z

```json
{
  "actual": "0 of 3 points slow",
  "note": "baseline source: configured initial value (기준선 초기값)",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:41:07.542390258Z",
      "outcome": "within baseline (connect 0.1ms health 8.8ms business 0.0ms)",
      "streak": 0,
      "value_ms": 8.804852
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:41:07.542390258Z",
      "outcome": "within baseline (connect 1.1ms health 5.8ms business 0.0ms)",
      "streak": 0,
      "value_ms": 5.777215
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:41:06.543012683Z",
      "outcome": "within baseline (connect 1.2ms health 7.7ms business 0.0ms)",
      "streak": 0,
      "value_ms": 7.738217
    }
  ],
  "result_at": "2026-11-29T01:41:07.542390258Z",
  "rule": "ADR-006 D4 지연 WARN",
  "threshold": "x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 
- inc-a78207df-000019 `latency/frontend` warn opened 01:38:17.542Z — ADR-006 D4 지연 WARN; 실측 3 of 3 points slow; 기준 x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
  - 복구 근거: {"actual": "1 of 3 points slow", "note": "baseline source: configured initial value (기준선 초기값)", "points": [{"agent": "master-1", "at": "2026-11-29T01:41:07.542390258Z", "outcome": "slow (connect 0.5ms health 7.5ms business 2356.2ms)", "streak": 0, "value_ms": 2356.217979}, {"agent": "master-2", "at"

**금지 항목 위반(오탐)**: 없음

## 사용한 명령어 (실제 실행 전문, IP는 `<ip>`, 노드는 이름으로 표기)

```text
2026-11-29T01:27:29.692Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-29T01:27:29.789Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-29T01:27:29.951Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-29T01:27:30.047Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-29T01:27:30.138Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-29T01:27:30.413Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:27:30.546Z $ ssh master-1 -- 'sudo -n true 2>/dev/null || { echo NO_SUDO; exit 0; }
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
2026-11-29T01:27:32.988Z $ ssh master-2 -- <the same residue check script as above>
2026-11-29T01:27:33.817Z $ ssh master-3 -- <the same residue check script as above>
2026-11-29T01:27:34.946Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-29T01:27:35.063Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-29T01:27:35.339Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-high-baseline-*.json
2026-11-29T01:27:35.582Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-high-baseline-pods.txt
2026-11-29T01:27:35.680Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-29T01:27:35.767Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-jx48v --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-29T01:27:36.484Z $ ssh master-1 -- 'sudo -n modinfo sch_netem >/dev/null && echo netem-available'
2026-11-29T01:27:36.592Z $ GET /api/v1/metrics?target=service:currencyservice&since=15m  -> the WARN threshold of the response chart (python3 exp_tool.py warn-line)
2026-11-29T01:27:36.981Z $ ssh master-1 -- 'sudo -n nsenter -t 10225 -n tc qdisc add dev eth0 root netem delay 180ms'
2026-11-29T01:27:48.703Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-high-detect-*.json
2026-11-29T01:27:48.969Z $ ssh master-1 -- 'sudo -n nsenter -t 10225 -n tc qdisc show dev eth0'
2026-11-29T01:30:37.509Z $ ssh master-1 -- 'sudo -n nsenter -t 10225 -n tc qdisc del dev eth0 root 2>/dev/null; true'
2026-11-29T01:30:37.617Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-jx48v --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-29T01:30:38.474Z $ ssh master-1 -- 'sudo -n nsenter -t 10225 -n tc qdisc show dev eth0'
2026-11-29T01:30:44.506Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-high-recovered-*.json
2026-11-29T01:30:44.746Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-high-recovered-pods.txt
2026-11-29T01:32:45.811Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-29T01:26:36.928Z | python3 exp_tool.py transitions --out snapshots/r1-high-hub-transitions.jsonl
2026-11-29T01:32:46.302Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-29T01:32:46.408Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-29T01:32:46.567Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-29T01:32:46.653Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-29T01:32:46.734Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-29T01:32:47.004Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:32:47.139Z $ ssh master-1 -- <the same residue check script as above>
2026-11-29T01:32:50.031Z $ ssh master-2 -- <the same residue check script as above>
2026-11-29T01:32:50.735Z $ ssh master-3 -- <the same residue check script as above>
2026-11-29T01:32:51.809Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-29T01:32:51.921Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-29T01:32:52.168Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-control-baseline-*.json
2026-11-29T01:32:52.417Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r2-control-baseline-pods.txt
2026-11-29T01:32:52.517Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-29T01:32:52.605Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-jx48v --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-29T01:32:53.194Z $ ssh master-1 -- 'sudo -n modinfo sch_netem >/dev/null && echo netem-available'
2026-11-29T01:32:53.416Z $ ssh master-1 -- 'sudo -n nsenter -t 10225 -n tc qdisc add dev eth0 root netem delay 20ms'
2026-11-29T01:34:23.946Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-control-detect-*.json
2026-11-29T01:34:24.209Z $ ssh master-1 -- 'sudo -n nsenter -t 10225 -n tc qdisc show dev eth0'
2026-11-29T01:35:53.576Z $ ssh master-1 -- 'sudo -n nsenter -t 10225 -n tc qdisc del dev eth0 root 2>/dev/null; true'
2026-11-29T01:35:53.671Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-jx48v --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-29T01:35:54.423Z $ ssh master-1 -- 'sudo -n nsenter -t 10225 -n tc qdisc show dev eth0'
2026-11-29T01:35:54.748Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-control-recovered-*.json
2026-11-29T01:35:54.983Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r2-control-recovered-pods.txt
2026-11-29T01:37:56.025Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-29T01:31:53.362Z | python3 exp_tool.py transitions --out snapshots/r2-control-hub-transitions.jsonl
2026-11-29T01:37:56.550Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-29T01:37:56.637Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-29T01:37:56.808Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-29T01:37:56.930Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-29T01:37:57.021Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-29T01:37:57.284Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:37:57.497Z $ ssh master-1 -- <the same residue check script as above>
2026-11-29T01:38:00.162Z $ ssh master-2 -- <the same residue check script as above>
2026-11-29T01:38:00.827Z $ ssh master-3 -- <the same residue check script as above>
2026-11-29T01:38:01.885Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-29T01:38:01.990Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-29T01:38:02.233Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r3-high-baseline-*.json
2026-11-29T01:38:02.469Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r3-high-baseline-pods.txt
2026-11-29T01:38:02.567Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-29T01:38:02.657Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-jx48v --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-29T01:38:03.137Z $ ssh master-1 -- 'sudo -n modinfo sch_netem >/dev/null && echo netem-available'
2026-11-29T01:38:03.331Z $ ssh master-1 -- 'sudo -n nsenter -t 10225 -n tc qdisc add dev eth0 root netem delay 180ms'
2026-11-29T01:38:13.813Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r3-high-detect-*.json
2026-11-29T01:38:14.091Z $ ssh master-1 -- 'sudo -n nsenter -t 10225 -n tc qdisc show dev eth0'
2026-11-29T01:41:03.780Z $ ssh master-1 -- 'sudo -n nsenter -t 10225 -n tc qdisc del dev eth0 root 2>/dev/null; true'
2026-11-29T01:41:03.869Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-jx48v --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-29T01:41:04.612Z $ ssh master-1 -- 'sudo -n nsenter -t 10225 -n tc qdisc show dev eth0'
2026-11-29T01:41:10.683Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r3-high-recovered-*.json
2026-11-29T01:41:10.924Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r3-high-recovered-pods.txt
2026-11-29T01:43:11.961Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-29T01:37:03.284Z | python3 exp_tool.py transitions --out snapshots/r3-high-hub-transitions.jsonl
```

## 파일

- `events.jsonl`: 모든 이벤트(UTC ms)
- `incident-trace.jsonl`: 1초 간격 /incidents 관찰에서 변화가 있던 기록
- `snapshots/`: 54개 (r1-high-baseline-incidents.json, r1-high-baseline-nodes.json, r1-high-baseline-pods.txt, r1-high-baseline-services.json, r1-high-baseline-summary.json, r1-high-baseline-topology.json ...)

