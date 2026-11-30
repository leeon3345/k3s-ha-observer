# 실험 결과 — e5-node

- 시작: 2026-11-29T02:10:50Z UTC
- 회차 수: 1 (반복 1)
- 시각은 모두 UTC. 탐지 지연 = Hub `opened_at` − 주입 직전 시각(Mac 시계), 복구 지연 = `closed_at` − 복구 조치 직전 시각.
- 오탐 판정 창: 주입 − 60s \~ 복구 + 120s. 대상과 무관한 장애만 "오탐 후보", 대상 서비스·의존 구간 표시는 "연관 표시".
- 오탐 후보는 후보일 뿐이다. 판정은 사람이 한다.

## 결과 표

| 회차 | 변형 | 주입 시각 | 탐지 시각(opened_at) | 탐지 지연 | 심각도·원인·근거 | 복구 조치 시각 | 복구 탐지 시각 | 복구 지연 | 오탐 후보 | 미탐 여부 |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | vmstop | 02:10:56.853Z | 02:11:09.542Z | 12.7s | unreachable · node_failure_suspected · ADR-005 D1 Unreachable; 실측 no receipt for 15.999s (threshold 15s); 기준 suspected 10s, unreachable 15s, recovery 2 receipts | 02:13:57.360Z | 02:14:41.542Z | 44.2s (독립 복구 신호 대비 13.5s) | 1 (latency/frontend) + 연관 5 | 아니오 |

## 탐지 지연 집계 (회차 사이 최소·평균·최대)

| 변형 | 회차 | 탐지 지연 최소 | 평균 | 최대 | 확정 지연 평균 | 복구 지연 평균 | 미탐·미확정 | 오탐 후보 합계 |
|---|---|---|---|---|---|---|---|---|
| vmstop | 1 | 12.7s | 12.7s | 12.7s | 12.7s | 44.2s | 0 | 1 |

## 회차별 상세

### 회차 1 — vmstop

- 메모: utmctl stop of the VM of master-1
- 기대: 탐지됨; 대상 종류 `node`, 대상 `master-1`
- Hub 시계 − Mac 시계: +5 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-29T02:10:56.853Z / 직후 2026-11-29T02:10:57.153Z (UTC)
- 복구 조치: 직전 2026-11-29T02:13:57.360Z / 직후 2026-11-29T02:13:59.139Z (UTC)
- 독립 복구 신호(node Ready): 2026-11-29T02:14:28.000Z
- 오탐 판정 창: 2026-11-29T02:09:56.853Z \~ 2026-11-29T02:18:31.684Z

**대상 장애 inc-a78207df-000034** (kind=node target=master-1)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-29T02:11:04.544Z |
| 엔진 판정 opened_at | 2026-11-29T02:11:09.542Z |
| 확정(down·warn·unreachable) | 2026-11-29T02:11:09.542Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-29T02:11:10.064Z |
| 첫 정상 recovered_at | 2026-11-29T02:14:36.542Z |
| 닫힘 closed_at | 2026-11-29T02:14:41.542Z |

상태 전이:

- 02:11:09.542Z `Hub` incident_opened  → unreachable node_failure_suspected
- 02:11:10.064Z `script` seen severity=unreachable class=node_failure_suspected open
- 02:14:41.542Z `Hub` incident_closed unreachable → closed node_failure_suspected
- 02:14:41.989Z `script` seen severity=unreachable class=node_failure_suspected closed

**Hub 로그의 전이 근거** (`incident transition`)

전이 근거 로그 없음

**개시 근거(evidence)**

- rule: ADR-005 D1 Unreachable
- threshold: suspected 10s, unreachable 15s, recovery 2 receipts
- actual: no receipt for 15.999s (threshold 15s)
- note: last receipt 2026-11-29T02:10:53Z
- result_at: 2026-11-29T02:10:53.543020298Z
- k8s: node master-1 Ready=True changed_at=2026-11-29T02:06:10Z; service checkoutservice on node master-1; service currencyservice on node master-1; service emailservice on node master-1; service frontend on node master-1; service recommendationservice on node master-1
- point master-2: timeout streak=3 value_ms=None at=2026-11-29T02:11:09.542165487Z
- point master-3: timeout streak=2 value_ms=None at=2026-11-29T02:11:08.542683925Z

```json
{
  "actual": "no receipt for 15.999s (threshold 15s)",
  "k8s": [
    "node master-1 Ready=True changed_at=2026-11-29T02:06:10Z",
    "service checkoutservice on node master-1",
    "service currencyservice on node master-1",
    "service emailservice on node master-1",
    "service frontend on node master-1",
    "service recommendationservice on node master-1"
  ],
  "note": "last receipt 2026-11-29T02:10:53Z",
  "points": [
    {
      "agent": "master-2",
      "at": "2026-11-29T02:11:09.542165487Z",
      "outcome": "timeout",
      "streak": 3
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T02:11:08.542683925Z",
      "outcome": "timeout",
      "streak": 2
    }
  ],
  "result_at": "2026-11-29T02:10:53.543020298Z",
  "rule": "ADR-005 D1 Unreachable",
  "threshold": "suspected 10s, unreachable 15s, recovery 2 receipts"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-005 D4 recovery
- threshold: suspected 10s, unreachable 15s, recovery 2 receipts
- actual: 2 consecutive receipts under 10s apart
- note: last receipt 2026-11-29T02:14:41Z
- result_at: 2026-11-29T02:14:41.542742727Z
- k8s: node master-1 Ready=True changed_at=2026-11-29T02:14:28Z; service checkoutservice on node master-1; service emailservice on node master-1; service frontend on node master-1; service recommendationservice on node master-1
- point master-2: ok streak=0 value_ms=None at=2026-11-29T02:14:38.542770746Z
- point master-3: ok streak=0 value_ms=None at=2026-11-29T02:14:41.542742727Z
- point master-2: refused streak=45 value_ms=None at=2026-11-29T02:14:38.542770746Z
- point master-3: refused streak=45 value_ms=None at=2026-11-29T02:14:41.542742727Z

```json
{
  "actual": "2 consecutive receipts under 10s apart",
  "k8s": [
    "node master-1 Ready=True changed_at=2026-11-29T02:14:28Z",
    "service checkoutservice on node master-1",
    "service emailservice on node master-1",
    "service frontend on node master-1",
    "service recommendationservice on node master-1"
  ],
  "note": "last receipt 2026-11-29T02:14:41Z",
  "points": [
    {
      "agent": "master-2",
      "at": "2026-11-29T02:14:38.542770746Z",
      "outcome": "ok",
      "streak": 0
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T02:14:41.542742727Z",
      "outcome": "ok",
      "streak": 0
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T02:14:38.542770746Z",
      "outcome": "refused",
      "streak": 45
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T02:14:41.542742727Z",
      "outcome": "refused",
      "streak": 45
    }
  ],
  "result_at": "2026-11-29T02:14:41.542742727Z",
  "rule": "ADR-005 D4 recovery",
  "threshold": "suspected 10s, unreachable 15s, recovery 2 receipts"
}
```

**오탐 후보**: 
- inc-a78207df-000035 `latency/frontend` warn opened 02:17:36.542Z — ADR-006 D4 지연 WARN; 실측 2 of 3 points slow; 기준 x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
  - 복구 근거: {"actual": "1 of 3 points slow", "note": "baseline source: configured initial value (기준선 초기값)", "points": [{"agent": "master-1", "at": "2026-11-29T02:17:36.54297339Z", "outcome": "slow (connect 8.1ms health 1.2ms business 354.7ms)", "streak": 0, "value_ms": 354.749725}, {"agent": "master-2", "at": "

**연관 표시(오탐 아님)**: 
- inc-a78207df-000029 `availability/checkoutservice` warn opened 02:11:04.544Z — ADR-006 D2 Suspected; 실측 1 of 2 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
  - 복구 근거: {"actual": "0 of 3 points failing", "k8s": ["pod online-boutique/checkoutservice-d5799b6c5-zkj2p node=master-1 ready=true restarts=3 uid=fe10edf6-0fdd-4c3d-9433-6a75ec6366ce", "ready backends 1 of 1"], "points": [{"agent": "master-1", "at": "2026-11-29T02:15:21.542711124Z", "outcome": "ok (error rat
- inc-a78207df-000030 `availability/currencyservice` warn opened 02:11:04.544Z — ADR-006 D2 Suspected; 실측 1 of 2 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
  - 복구 근거: {"actual": "0 of 3 points failing", "k8s": ["pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=4 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd", "ready backends 1 of 1"], "points": [{"agent": "master-1", "at": "2026-11-29T02:15:41.542271163Z", "outcome": "ok (error rat
- inc-a78207df-000031 `availability/emailservice` warn opened 02:11:04.544Z — ADR-006 D2 Suspected; 실측 1 of 2 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
  - 복구 근거: {"actual": "0 of 3 points failing", "k8s": ["pod online-boutique/emailservice-55fffb58b5-5cd5h node=master-1 ready=true restarts=3 uid=4c3d0330-5eba-4b0f-9121-623082fbaf0d", "ready backends 1 of 1"], "points": [{"agent": "master-1", "at": "2026-11-29T02:15:31.541987545Z", "outcome": "ok (error rate 
- inc-a78207df-000032 `availability/frontend` warn opened 02:11:04.544Z — ADR-006 D2 Suspected; 실측 1 of 2 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
  - 복구 근거: {"actual": "0 of 3 points failing", "k8s": ["pod online-boutique/frontend-64779c878-6zgrw node=master-1 ready=true restarts=3 uid=7a512a15-df80-4c58-919e-03adf41bbbcc", "ready backends 1 of 1"], "points": [{"agent": "master-1", "at": "2026-11-29T02:15:41.542271163Z", "outcome": "ok (error rate 8% of
- inc-a78207df-000033 `availability/recommendationservice` warn opened 02:11:04.544Z — ADR-006 D2 Suspected; 실측 1 of 2 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
  - 복구 근거: {"actual": "0 of 3 points failing", "k8s": ["pod online-boutique/recommendationservice-59569bdbd5-wdw7w node=master-1 ready=true restarts=4 uid=eae599d3-b894-4ff2-8d54-479afb776f85", "ready backends 1 of 1"], "points": [{"agent": "master-1", "at": "2026-11-29T02:15:51.542155896Z", "outcome": "ok (er

**금지 항목 위반(오탐)**: 없음

## 사용한 명령어 (실제 실행 전문, IP는 `<ip>`, 노드는 이름으로 표기)

```text
2026-11-29T02:10:51.126Z $ kubectl --request-timeout=30s -n observer-system get pods -l app.kubernetes.io/component=hub -o 'jsonpath={.items[*].spec.nodeName}'
2026-11-29T02:10:51.329Z $ kubectl --request-timeout=30s -n kube-system get pods -l k8s-app=kube-dns -o 'jsonpath={.items[*].spec.nodeName}'
2026-11-29T02:10:51.429Z $ kubectl --request-timeout=30s config view --minify -o 'jsonpath={.clusters[0].cluster.server}'
2026-11-29T02:10:51.553Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-29T02:10:51.640Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-29T02:10:51.808Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-29T02:10:51.889Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-29T02:10:51.974Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-29T02:10:52.244Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-29T02:10:52.349Z $ ssh master-1 -- 'sudo -n true 2>/dev/null || { echo NO_SUDO; exit 0; }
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
2026-11-29T02:10:53.685Z $ ssh master-2 -- <the same residue check script as above>
2026-11-29T02:10:54.360Z $ ssh master-3 -- <the same residue check script as above>
2026-11-29T02:10:55.485Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-29T02:10:55.592Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-29T02:10:55.685Z $ /Users/leeon/Desktop/UTM.app/Contents/MacOS/utmctl status Linux
2026-11-29T02:10:55.881Z $ kubectl --request-timeout=30s get nodes --no-headers
2026-11-29T02:10:55.976Z $ kubectl --request-timeout=30s get --raw '/readyz?verbose'
2026-11-29T02:10:56.342Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-vmstop-baseline-*.json
2026-11-29T02:10:56.580Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-vmstop-baseline-pods.txt
2026-11-29T02:10:56.675Z $ kubectl --request-timeout=30s get pods -A --field-selector spec.nodeName=master-1 -o 'custom-columns=NS:.metadata.namespace,NAME:.metadata.name,READY:.status.containerStatuses[0].ready' --no-headers
2026-11-29T02:10:56.904Z $ /Users/leeon/Desktop/UTM.app/Contents/MacOS/utmctl stop --force Linux
2026-11-29T02:11:10.907Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-vmstop-detect-*.json
2026-11-29T02:12:12.574Z $ kubectl --request-timeout=30s get nodes --no-headers
2026-11-29T02:12:12.654Z $ kubectl --request-timeout=30s get --raw '/readyz?verbose'
2026-11-29T02:13:57.415Z $ /Users/leeon/Desktop/UTM.app/Contents/MacOS/utmctl status Linux
2026-11-29T02:13:57.624Z $ /Users/leeon/Desktop/UTM.app/Contents/MacOS/utmctl start Linux
2026-11-29T02:13:59.346Z $ kubectl --request-timeout=30s get node master-1 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].status} {.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T02:14:04.597Z $ kubectl --request-timeout=30s get node master-1 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].status} {.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T02:14:09.708Z $ kubectl --request-timeout=30s get node master-1 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].status} {.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T02:14:14.831Z $ kubectl --request-timeout=30s get node master-1 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].status} {.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T02:14:19.941Z $ kubectl --request-timeout=30s get node master-1 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].status} {.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T02:14:25.054Z $ kubectl --request-timeout=30s get node master-1 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].status} {.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T02:14:30.171Z $ kubectl --request-timeout=30s get node master-1 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].status} {.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T02:14:43.146Z $ kubectl --request-timeout=30s get nodes --no-headers
2026-11-29T02:14:43.354Z $ kubectl --request-timeout=30s get --raw '/readyz?verbose'
2026-11-29T02:16:31.038Z $ ssh master-1 -- date -u +%s.%N
2026-11-29T02:16:31.140Z $ ssh master-2 -- date -u +%s.%N
2026-11-29T02:16:31.230Z $ ssh master-3 -- date -u +%s.%N
2026-11-29T02:16:31.789Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-vmstop-recovered-*.json
2026-11-29T02:16:32.028Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-vmstop-recovered-pods.txt
2026-11-29T02:18:33.048Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-29T02:09:56.853Z | python3 exp_tool.py transitions --out snapshots/r1-vmstop-hub-transitions.jsonl
```

## 파일

- `events.jsonl`: 모든 이벤트(UTC ms)
- `incident-trace.jsonl`: 1초 간격 /incidents 관찰에서 변화가 있던 기록
- `snapshots/`: 19개 (r1-vmstop-baseline-incidents.json, r1-vmstop-baseline-nodes.json, r1-vmstop-baseline-pods.txt, r1-vmstop-baseline-services.json, r1-vmstop-baseline-summary.json, r1-vmstop-baseline-topology.json ...)

