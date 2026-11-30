# 실험 결과 — e5-node

- 시작: 2026-11-29T02:02:39Z UTC
- 회차 수: 1 (반복 1)
- 시각은 모두 UTC. 탐지 지연 = Hub `opened_at` − 주입 직전 시각(Mac 시계), 복구 지연 = `closed_at` − 복구 조치 직전 시각.
- 오탐 판정 창: 주입 − 60s \~ 복구 + 120s. 대상과 무관한 장애만 "오탐 후보", 대상 서비스·의존 구간 표시는 "연관 표시".
- 오탐 후보는 후보일 뿐이다. 판정은 사람이 한다.

## 결과 표

| 회차 | 변형 | 주입 시각 | 탐지 시각(opened_at) | 탐지 지연 | 심각도·원인·근거 | 복구 조치 시각 | 복구 탐지 시각 | 복구 지연 | 오탐 후보 | 미탐 여부 |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | vmstop | 02:02:46.921Z | 02:03:03.542Z | 16.6s | unreachable · agent_fault · ADR-005 D1 Unreachable; 실측 no receipt for 16s (threshold 15s); 기준 suspected 10s, unreachable 15s, recovery 2 receipts | 02:05:47.010Z | 02:06:33.543Z | 46.5s (독립 복구 신호 대비 23.5s) | 1 (dependency/frontend) + 연관 5 | 아니오 |

## 탐지 지연 집계 (회차 사이 최소·평균·최대)

| 변형 | 회차 | 탐지 지연 최소 | 평균 | 최대 | 확정 지연 평균 | 복구 지연 평균 | 미탐·미확정 | 오탐 후보 합계 |
|---|---|---|---|---|---|---|---|---|
| vmstop | 1 | 16.6s | 16.6s | 16.6s | 16.6s | 46.5s | 0 | 1 |

## 회차별 상세

### 회차 1 — vmstop

- 메모: utmctl stop of the VM of master-1
- 기대: 탐지됨; 대상 종류 `node`, 대상 `master-1`
- Hub 시계 − Mac 시계: +1 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-29T02:02:46.921Z / 직후 2026-11-29T02:02:47.335Z (UTC)
- 복구 조치: 직전 2026-11-29T02:05:47.010Z / 직후 2026-11-29T02:05:48.661Z (UTC)
- 독립 복구 신호(node Ready): 2026-11-29T02:06:10.000Z
- 오탐 판정 창: 2026-11-29T02:01:46.921Z \~ 2026-11-29T02:08:51.462Z

**대상 장애 inc-a78207df-000027** (kind=node target=master-1)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-29T02:02:57.542Z |
| 엔진 판정 opened_at | 2026-11-29T02:03:03.542Z |
| 확정(down·warn·unreachable) | 2026-11-29T02:03:03.542Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-29T02:03:04.549Z |
| 첫 정상 recovered_at | 2026-11-29T02:06:28.541Z |
| 닫힘 closed_at | 2026-11-29T02:06:33.543Z |

상태 전이:

- 02:03:03.542Z `Hub` incident_opened  → unreachable node_failure_suspected
- 02:03:04.549Z `script` seen severity=unreachable class=node_failure_suspected open
- 02:06:12.542Z `Hub` incident_updated  → unreachable unknown
- 02:06:13.674Z `script` seen severity=unreachable class=unknown open
- 02:06:17.543Z `Hub` incident_updated  → unreachable node_failure_suspected
- 02:06:18.230Z `script` seen severity=unreachable class=node_failure_suspected open
- 02:06:21.542Z `Hub` incident_updated  → unreachable agent_fault
- 02:06:21.655Z `script` seen severity=unreachable class=agent_fault open
- 02:06:22.542Z `Hub` incident_updated  → unreachable node_failure_suspected
- 02:06:22.791Z `script` seen severity=unreachable class=node_failure_suspected open
- 02:06:32.542Z `Hub` incident_updated  → unreachable agent_fault
- 02:06:33.019Z `script` seen severity=unreachable class=agent_fault open
- 02:06:33.543Z `Hub` incident_closed unreachable → closed agent_fault
- 02:06:34.164Z `script` seen severity=unreachable class=agent_fault closed

**Hub 로그의 전이 근거** (`incident transition`)

전이 근거 로그 없음

**개시 근거(evidence)**

- rule: ADR-005 D1 Unreachable
- threshold: suspected 10s, unreachable 15s, recovery 2 receipts
- actual: no receipt for 16s (threshold 15s)
- note: last receipt 2026-11-29T02:02:47Z
- result_at: 2026-11-29T02:02:47.54287891Z
- k8s: node master-1 Ready=True changed_at=2026-11-28T05:44:37Z; service checkoutservice on node master-1; service currencyservice on node master-1; service emailservice on node master-1; service frontend on node master-1; service recommendationservice on node master-1
- point master-2: timeout streak=2 value_ms=None at=2026-11-29T02:02:59.542287389Z
- point master-3: timeout streak=3 value_ms=None at=2026-11-29T02:03:03.54251428Z

```json
{
  "actual": "no receipt for 16s (threshold 15s)",
  "k8s": [
    "node master-1 Ready=True changed_at=2026-11-28T05:44:37Z",
    "service checkoutservice on node master-1",
    "service currencyservice on node master-1",
    "service emailservice on node master-1",
    "service frontend on node master-1",
    "service recommendationservice on node master-1"
  ],
  "note": "last receipt 2026-11-29T02:02:47Z",
  "points": [
    {
      "agent": "master-2",
      "at": "2026-11-29T02:02:59.542287389Z",
      "outcome": "timeout",
      "streak": 2
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T02:03:03.54251428Z",
      "outcome": "timeout",
      "streak": 3
    }
  ],
  "result_at": "2026-11-29T02:02:47.54287891Z",
  "rule": "ADR-005 D1 Unreachable",
  "threshold": "suspected 10s, unreachable 15s, recovery 2 receipts"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-005 D4 recovery
- threshold: suspected 10s, unreachable 15s, recovery 2 receipts
- actual: 2 consecutive receipts under 10s apart
- note: last receipt 2026-11-29T02:06:33Z
- result_at: 2026-11-29T02:06:33.543538977Z
- k8s: node master-1 Ready=True changed_at=2026-11-29T02:06:10Z; service checkoutservice on node master-1; service currencyservice on node master-1; service emailservice on node master-1; service frontend on node master-1; service recommendationservice on node master-1
- point master-2: ok streak=0 value_ms=None at=2026-11-29T02:06:32.542508729Z
- point master-3: ok streak=0 value_ms=None at=2026-11-29T02:06:31.542183628Z
- point master-3: refused streak=45 value_ms=None at=2026-11-29T02:06:31.542183628Z

```json
{
  "actual": "2 consecutive receipts under 10s apart",
  "k8s": [
    "node master-1 Ready=True changed_at=2026-11-29T02:06:10Z",
    "service checkoutservice on node master-1",
    "service currencyservice on node master-1",
    "service emailservice on node master-1",
    "service frontend on node master-1",
    "service recommendationservice on node master-1"
  ],
  "note": "last receipt 2026-11-29T02:06:33Z",
  "points": [
    {
      "agent": "master-2",
      "at": "2026-11-29T02:06:32.542508729Z",
      "outcome": "ok",
      "streak": 0
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T02:06:31.542183628Z",
      "outcome": "ok",
      "streak": 0
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T02:06:31.542183628Z",
      "outcome": "refused",
      "streak": 45
    }
  ],
  "result_at": "2026-11-29T02:06:33.543538977Z",
  "rule": "ADR-005 D4 recovery",
  "threshold": "suspected 10s, unreachable 15s, recovery 2 receipts"
}
```

**오탐 후보**: 
- inc-a78207df-000028 `dependency/frontend` warn opened 02:06:33.543Z — ADR-006 D3 의존 구간 장애 의심; 실측 business call failing at 2 points; 기준 health ok at 2+ points and business call failing 2 consecutive at 2+ points
  - 복구 근거: {"actual": "business call failing at 0 points", "k8s": ["pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b", "ready backends 1 of 1", "pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b

**연관 표시(오탐 아님)**: 
- inc-a78207df-000022 `availability/checkoutservice` warn opened 02:02:58.542Z — ADR-006 D2 Suspected; 실측 1 of 2 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
  - 복구 근거: {"actual": "0 of 3 points failing", "k8s": ["pod online-boutique/checkoutservice-d5799b6c5-zkj2p node=master-1 ready=true restarts=2 uid=fe10edf6-0fdd-4c3d-9433-6a75ec6366ce", "ready backends 1 of 1"], "points": [{"agent": "master-1", "at": "2026-11-29T02:07:08.543004957Z", "outcome": "ok (error rat
- inc-a78207df-000023 `availability/currencyservice` warn opened 02:02:58.542Z — ADR-006 D2 Suspected; 실측 1 of 2 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
  - 복구 근거: {"actual": "0 of 3 points failing", "k8s": ["pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=3 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd", "ready backends 1 of 1"], "points": [{"agent": "master-1", "at": "2026-11-29T02:07:13.542422794Z", "outcome": "ok (error rat
- inc-a78207df-000024 `availability/emailservice` warn opened 02:02:58.542Z — ADR-006 D2 Suspected; 실측 1 of 2 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
  - 복구 근거: {"actual": "0 of 3 points failing", "k8s": ["pod online-boutique/emailservice-55fffb58b5-5cd5h node=master-1 ready=true restarts=2 uid=4c3d0330-5eba-4b0f-9121-623082fbaf0d", "ready backends 1 of 1"], "points": [{"agent": "master-1", "at": "2026-11-29T02:07:08.543004957Z", "outcome": "ok (error rate 
- inc-a78207df-000025 `availability/frontend` warn opened 02:02:58.542Z — ADR-006 D2 Suspected; 실측 1 of 2 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
  - 복구 근거: {"actual": "0 of 3 points failing", "k8s": ["pod online-boutique/frontend-64779c878-6zgrw node=master-1 ready=true restarts=2 uid=7a512a15-df80-4c58-919e-03adf41bbbcc", "ready backends 1 of 1"], "points": [{"agent": "master-1", "at": "2026-11-29T02:07:23.542374123Z", "outcome": "ok (error rate 0% of
- inc-a78207df-000026 `availability/recommendationservice` warn opened 02:02:58.542Z — ADR-006 D2 Suspected; 실측 1 of 2 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
  - 복구 근거: {"actual": "0 of 3 points failing", "k8s": ["pod online-boutique/recommendationservice-59569bdbd5-wdw7w node=master-1 ready=true restarts=2 uid=eae599d3-b894-4ff2-8d54-479afb776f85", "ready backends 1 of 1"], "points": [{"agent": "master-1", "at": "2026-11-29T02:07:13.542422794Z", "outcome": "ok (er

**금지 항목 위반(오탐)**: 없음

## 사용한 명령어 (실제 실행 전문, IP는 `<ip>`, 노드는 이름으로 표기)

```text
2026-11-29T02:02:39.375Z $ kubectl --request-timeout=30s -n observer-system get pods -l app.kubernetes.io/component=hub -o 'jsonpath={.items[*].spec.nodeName}'
2026-11-29T02:02:39.584Z $ kubectl --request-timeout=30s -n kube-system get pods -l k8s-app=kube-dns -o 'jsonpath={.items[*].spec.nodeName}'
2026-11-29T02:02:39.691Z $ kubectl --request-timeout=30s config view --minify -o 'jsonpath={.clusters[0].cluster.server}'
2026-11-29T02:02:39.822Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-29T02:02:39.915Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-29T02:02:40.087Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-29T02:02:40.182Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-29T02:02:40.268Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-29T02:02:40.549Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-29T02:02:40.671Z $ ssh master-1 -- 'sudo -n true 2>/dev/null || { echo NO_SUDO; exit 0; }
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
2026-11-29T02:02:43.358Z $ ssh master-2 -- <the same residue check script as above>
2026-11-29T02:02:44.037Z $ ssh master-3 -- <the same residue check script as above>
2026-11-29T02:02:45.352Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-29T02:02:45.473Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-29T02:02:45.566Z $ /Users/leeon/Desktop/UTM.app/Contents/MacOS/utmctl status Linux
2026-11-29T02:02:45.772Z $ kubectl --request-timeout=30s get nodes --no-headers
2026-11-29T02:02:45.893Z $ kubectl --request-timeout=30s get --raw '/readyz?verbose'
2026-11-29T02:02:46.340Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-vmstop-baseline-*.json
2026-11-29T02:02:46.607Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-vmstop-baseline-pods.txt
2026-11-29T02:02:46.719Z $ kubectl --request-timeout=30s get pods -A --field-selector spec.nodeName=master-1 -o 'custom-columns=NS:.metadata.namespace,NAME:.metadata.name,READY:.status.containerStatuses[0].ready' --no-headers
2026-11-29T02:02:46.983Z $ /Users/leeon/Desktop/UTM.app/Contents/MacOS/utmctl stop --force Linux
2026-11-29T02:03:05.622Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-vmstop-detect-*.json
2026-11-29T02:04:05.289Z $ kubectl --request-timeout=30s get nodes --no-headers
2026-11-29T02:04:05.382Z $ kubectl --request-timeout=30s get --raw '/readyz?verbose'
2026-11-29T02:05:47.064Z $ /Users/leeon/Desktop/UTM.app/Contents/MacOS/utmctl status Linux
2026-11-29T02:05:47.243Z $ /Users/leeon/Desktop/UTM.app/Contents/MacOS/utmctl start Linux
2026-11-29T02:05:48.906Z $ kubectl --request-timeout=30s get node master-1 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].status} {.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T02:05:54.019Z $ kubectl --request-timeout=30s get node master-1 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].status} {.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T02:05:59.123Z $ kubectl --request-timeout=30s get node master-1 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].status} {.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T02:06:04.252Z $ kubectl --request-timeout=30s get node master-1 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].status} {.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T02:06:09.355Z $ kubectl --request-timeout=30s get node master-1 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].status} {.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T02:06:14.478Z $ kubectl --request-timeout=30s get node master-1 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].status} {.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T02:06:33.789Z $ kubectl --request-timeout=30s get nodes --no-headers
2026-11-29T02:06:34.033Z $ kubectl --request-timeout=30s get --raw '/readyz?verbose'
2026-11-29T02:06:50.880Z $ ssh master-1 -- date -u +%s.%N
2026-11-29T02:06:50.971Z $ ssh master-2 -- date -u +%s.%N
2026-11-29T02:06:51.053Z $ ssh master-3 -- date -u +%s.%N
2026-11-29T02:06:51.563Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-vmstop-recovered-*.json
2026-11-29T02:06:51.827Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-vmstop-recovered-pods.txt
2026-11-29T02:08:52.879Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-29T02:01:46.921Z | python3 exp_tool.py transitions --out snapshots/r1-vmstop-hub-transitions.jsonl
```

## 파일

- `events.jsonl`: 모든 이벤트(UTC ms)
- `incident-trace.jsonl`: 1초 간격 /incidents 관찰에서 변화가 있던 기록
- `snapshots/`: 19개 (r1-vmstop-baseline-incidents.json, r1-vmstop-baseline-nodes.json, r1-vmstop-baseline-pods.txt, r1-vmstop-baseline-services.json, r1-vmstop-baseline-summary.json, r1-vmstop-baseline-topology.json ...)

