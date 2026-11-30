# 실험 결과 — e4-block

- 시작: 2026-11-28T05:09:29Z UTC
- 회차 수: 1 (반복 1)
- 시각은 모두 UTC. 탐지 지연 = Hub `opened_at` − 주입 직전 시각(Mac 시계), 복구 지연 = `closed_at` − 복구 조치 직전 시각.
- 오탐 판정 창: 주입 − 60s \~ 복구 + 120s. 대상과 무관한 장애만 "오탐 후보", 대상 서비스·의존 구간 표시는 "연관 표시".
- 오탐 후보는 후보일 뿐이다. 판정은 사람이 한다.

## 결과 표

| 회차 | 변형 | 주입 시각 | 탐지 시각(opened_at) | 탐지 지연 | 심각도·원인·근거 | 복구 조치 시각 | 복구 탐지 시각 | 복구 지연 | 오탐 후보 | 미탐 여부 |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | block | 05:09:36.234Z | 05:09:48.927Z | 12.7s | warn · dependency_suspected · ADR-006 D3 의존 구간 장애 의심; 실측 business call failing at 2 points; 기준 health ok at 2+ points and business call failing 2 consecutive at 2+ points | 05:12:36.799Z | 05:12:44.926Z | 8.1s (독립 복구 신호 대비 7.4s) | 0 | 아니오 |

## 탐지 지연 집계 (회차 사이 최소·평균·최대)

| 변형 | 회차 | 탐지 지연 최소 | 평균 | 최대 | 확정 지연 평균 | 복구 지연 평균 | 미탐·미확정 | 오탐 후보 합계 |
|---|---|---|---|---|---|---|---|---|
| block | 1 | 12.7s | 12.7s | 12.7s | 12.7s | 8.1s | 0 | 0 |

## 회차별 상세

### 회차 1 — block

- 메모: iptables DROP in the frontend Pod namespace to productcatalogservice:3550; productcatalogservice must stay UP
- 기대: 탐지됨; 대상 종류 `dependency`, 대상 `frontend`
- Hub 시계 − Mac 시계: +10 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-28T05:09:36.234Z / 직후 2026-11-28T05:09:36.359Z (UTC)
- 복구 조치: 직전 2026-11-28T05:12:36.799Z / 직후 2026-11-28T05:12:37.302Z (UTC)
- 독립 복구 신호(frontend GET / answers 200): 2026-11-28T05:12:37.550Z
- 오탐 판정 창: 2026-11-28T05:08:36.234Z \~ 2026-11-28T05:14:46.732Z

**대상 장애 inc-d251222a-000012** (kind=dependency target=frontend)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-28T05:09:48.927Z |
| 엔진 판정 opened_at | 2026-11-28T05:09:48.927Z |
| 확정(down·warn·unreachable) | 2026-11-28T05:09:48.927Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-28T05:09:49.791Z |
| 첫 정상 recovered_at | 2026-11-28T05:12:43.926Z |
| 닫힘 closed_at | 2026-11-28T05:12:44.926Z |

상태 전이:

- 05:09:48.927Z `Hub` incident_opened  → warn dependency_suspected
- 05:09:49.791Z `script` seen severity=warn class=dependency_suspected open
- 05:12:44.926Z `Hub` incident_closed warn → closed dependency_suspected
- 05:12:46.061Z `script` seen severity=warn class=dependency_suspected closed

**Hub 로그의 전이 근거** (`incident transition`)

전이 근거 로그 없음 (이 회차의 Hub 로그를 저장하지 못했거나 이미지에 전이 로그가 없다)

**개시 근거(evidence)**

- rule: ADR-006 D3 의존 구간 장애 의심
- threshold: health ok at 2+ points and business call failing 2 consecutive at 2+ points
- actual: business call failing at 2 points
- note: related services (candidates): adservice, cartservice, currencyservice, productcatalogservice, redis-cart
- result_at: 2026-11-28T05:09:48.927165884Z
- k8s: pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b; ready backends 1 of 1; pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b469f87-baee-4594-959f-e44229139f0a; ready backends 1 of 1; pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=1 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28; ready backends 1 of 1; pod online-boutique/productcatalogservice-68666c695-k2m42 node=master-3 ready=true restarts=0 uid=053420d8-8c9a-45a1-a945-9aaf62d7009d; ready backends 1 of 1; pod online-boutique/redis-cart-7986bc78df-8gpj4 node=master-2 ready=true restarts=0 uid=d0c5272b-f0eb-4d61-ab45-dc7478e9b07e; ready backends 1 of 1
- point master-1: business timeout streak=0 value_ms=27.660025 at=2026-11-28T05:09:46.927196485Z
- point master-2: business timeout streak=0 value_ms=34.997067 at=2026-11-28T05:09:48.927165884Z
- point master-3: business timeout streak=0 value_ms=28.597739 at=2026-11-28T05:09:47.926943871Z

```json
{
  "actual": "business call failing at 2 points",
  "k8s": [
    "pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b",
    "ready backends 1 of 1",
    "pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b469f87-baee-4594-959f-e44229139f0a",
    "ready backends 1 of 1",
    "pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=1 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28",
    "ready backends 1 of 1",
    "pod online-boutique/productcatalogservice-68666c695-k2m42 node=master-3 ready=true restarts=0 uid=053420d8-8c9a-45a1-a945-9aaf62d7009d",
    "ready backends 1 of 1",
    "pod online-boutique/redis-cart-7986bc78df-8gpj4 node=master-2 ready=true restarts=0 uid=d0c5272b-f0eb-4d61-ab45-dc7478e9b07e",
    "ready backends 1 of 1"
  ],
  "note": "related services (candidates): adservice, cartservice, currencyservice, productcatalogservice, redis-cart",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T05:09:46.927196485Z",
      "outcome": "business timeout",
      "streak": 0,
      "value_ms": 27.660025
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T05:09:48.927165884Z",
      "outcome": "business timeout",
      "streak": 0,
      "value_ms": 34.997067
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T05:09:47.926943871Z",
      "outcome": "business timeout",
      "streak": 0,
      "value_ms": 28.597739
    }
  ],
  "result_at": "2026-11-28T05:09:48.927165884Z",
  "rule": "ADR-006 D3 의존 구간 장애 의심",
  "threshold": "health ok at 2+ points and business call failing 2 consecutive at 2+ points"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D3 의존 구간 장애 의심
- threshold: health ok at 2+ points and business call failing 2 consecutive at 2+ points
- actual: business call failing at 1 points
- note: related services (candidates): adservice, cartservice, currencyservice, productcatalogservice, redis-cart
- result_at: 2026-11-28T05:12:43.926549726Z
- k8s: pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b; ready backends 1 of 1; pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b469f87-baee-4594-959f-e44229139f0a; ready backends 1 of 1; pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=1 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28; ready backends 1 of 1; pod online-boutique/productcatalogservice-68666c695-k2m42 node=master-3 ready=true restarts=0 uid=053420d8-8c9a-45a1-a945-9aaf62d7009d; ready backends 1 of 1; pod online-boutique/redis-cart-7986bc78df-8gpj4 node=master-2 ready=true restarts=0 uid=d0c5272b-f0eb-4d61-ab45-dc7478e9b07e; ready backends 1 of 1
- point master-1: business http_status streak=0 value_ms=27.660025 at=2026-11-28T05:12:41.929518231Z
- point master-2: business ok streak=0 value_ms=24.006503 at=2026-11-28T05:12:43.926549726Z
- point master-3: business ok streak=0 value_ms=20.991002 at=2026-11-28T05:12:42.927918228Z

```json
{
  "actual": "business call failing at 1 points",
  "k8s": [
    "pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b",
    "ready backends 1 of 1",
    "pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b469f87-baee-4594-959f-e44229139f0a",
    "ready backends 1 of 1",
    "pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=1 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28",
    "ready backends 1 of 1",
    "pod online-boutique/productcatalogservice-68666c695-k2m42 node=master-3 ready=true restarts=0 uid=053420d8-8c9a-45a1-a945-9aaf62d7009d",
    "ready backends 1 of 1",
    "pod online-boutique/redis-cart-7986bc78df-8gpj4 node=master-2 ready=true restarts=0 uid=d0c5272b-f0eb-4d61-ab45-dc7478e9b07e",
    "ready backends 1 of 1"
  ],
  "note": "related services (candidates): adservice, cartservice, currencyservice, productcatalogservice, redis-cart",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T05:12:41.929518231Z",
      "outcome": "business http_status",
      "streak": 0,
      "value_ms": 27.660025
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T05:12:43.926549726Z",
      "outcome": "business ok",
      "streak": 0,
      "value_ms": 24.006503
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T05:12:42.927918228Z",
      "outcome": "business ok",
      "streak": 0,
      "value_ms": 20.991002
    }
  ],
  "result_at": "2026-11-28T05:12:43.926549726Z",
  "rule": "ADR-006 D3 의존 구간 장애 의심",
  "threshold": "health ok at 2+ points and business call failing 2 consecutive at 2+ points"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 없음

**금지 항목 위반(오탐)**: 없음

## 사용한 명령어 (실제 실행 전문, IP는 `<ip>`, 노드는 이름으로 표기)

```text
2026-11-28T05:09:29.613Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-28T05:09:29.866Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-28T05:09:30.045Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-28T05:09:30.147Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-28T05:09:30.240Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-28T05:09:30.553Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-28T05:09:30.716Z $ ssh master-1 -- 'sudo -n true 2>/dev/null || { echo NO_SUDO; exit 0; }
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
2026-11-28T05:09:32.210Z $ ssh master-2 -- <the same residue check script as above>
2026-11-28T05:09:33.018Z $ ssh master-3 -- <the same residue check script as above>
2026-11-28T05:09:34.604Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-28T05:09:34.722Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-28T05:09:35.040Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-block-baseline-*.json
2026-11-28T05:09:35.331Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-block-baseline-pods.txt
2026-11-28T05:09:35.449Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=frontend --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-28T05:09:35.561Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=frontend-64779c878-6zgrw --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-28T05:09:35.858Z $ kubectl --request-timeout=30s -n online-boutique get svc productcatalogservice -o 'jsonpath={.spec.clusterIP}'
2026-11-28T05:09:35.963Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=productcatalogservice -o 'jsonpath={.items[*].status.podIP}'
2026-11-28T05:09:36.066Z $ ssh master-1 -- 'sudo -n nsenter -t 8074 -n iptables -S OUTPUT >/dev/null && echo iptables-ok'
2026-11-28T05:09:36.291Z $ ssh master-1 -- 'for ip in <ip> <ip>; do sudo -n nsenter -t 8074 -n iptables -I OUTPUT 1 -d $ip -p tcp --dport 3550 -m comment --comment k3s-exp-e4 -j DROP || exit 1; done'
2026-11-28T05:09:50.292Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-block-detect-*.json
2026-11-28T05:09:50.665Z $ ssh master-1 -- 'sudo -n nsenter -t 8074 -n iptables -S OUTPUT | grep -c k3s-exp-e4'
2026-11-28T05:09:50.751Z $ curl -s -o /dev/null -m 8 -w '%{http_code}' http://<ip>:30349/
2026-11-28T05:10:51.179Z $ ssh master-1 -- 'sudo -n nsenter -t 8074 -n iptables -S OUTPUT | grep -c k3s-exp-e4'
2026-11-28T05:10:51.290Z $ curl -s -o /dev/null -m 8 -w '%{http_code}' http://<ip>:30349/
2026-11-28T05:11:21.184Z $ ssh master-1 -- 'sudo -n nsenter -t 8074 -n iptables -S OUTPUT | grep -c k3s-exp-e4'
2026-11-28T05:11:21.280Z $ curl -s -o /dev/null -m 8 -w '%{http_code}' http://<ip>:30349/
2026-11-28T05:11:51.168Z $ ssh master-1 -- 'sudo -n nsenter -t 8074 -n iptables -S OUTPUT | grep -c k3s-exp-e4'
2026-11-28T05:11:51.256Z $ curl -s -o /dev/null -m 8 -w '%{http_code}' http://<ip>:30349/
2026-11-28T05:12:21.156Z $ ssh master-1 -- 'sudo -n nsenter -t 8074 -n iptables -S OUTPUT | grep -c k3s-exp-e4'
2026-11-28T05:12:21.245Z $ curl -s -o /dev/null -m 8 -w '%{http_code}' http://<ip>:30349/
2026-11-28T05:12:36.864Z $ ssh master-1 -- 'sudo -n nsenter -t 8074 -n iptables -S OUTPUT </dev/null | grep -- '\''k3s-exp-e4'\'' | sed '\''s/^-A /-D /'\'' | while read -r r; do sudo -n nsenter -t 8074 -n iptables $r </dev/null; done; true'
2026-11-28T05:12:36.975Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=frontend-64779c878-6zgrw --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-28T05:12:46.841Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-block-recovered-*.json
2026-11-28T05:12:47.106Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-block-recovered-pods.txt
2026-11-28T05:14:48.138Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-28T05:08:36.234Z | python3 exp_tool.py transitions --out snapshots/r1-block-hub-transitions.jsonl
```

## 파일

- `events.jsonl`: 모든 이벤트(UTC ms)
- `incident-trace.jsonl`: 1초 간격 /incidents 관찰에서 변화가 있던 기록
- `snapshots/`: 18개 (r1-block-baseline-incidents.json, r1-block-baseline-nodes.json, r1-block-baseline-pods.txt, r1-block-baseline-services.json, r1-block-baseline-summary.json, r1-block-baseline-topology.json ...)

