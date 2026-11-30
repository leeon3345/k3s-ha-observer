# 실험 결과 — e2-hang

- 시작: 2026-11-28T04:34:50Z UTC
- 회차 수: 1 (반복 1)
- 시각은 모두 UTC. 탐지 지연 = Hub `opened_at` − 주입 직전 시각(Mac 시계), 복구 지연 = `closed_at` − 복구 조치 직전 시각.
- 오탐 판정 창: 주입 − 60s \~ 복구 + 120s. 대상과 무관한 장애만 "오탐 후보", 대상 서비스·의존 구간 표시는 "연관 표시".
- 오탐 후보는 후보일 뿐이다. 판정은 사람이 한다.

## 결과 표

| 회차 | 변형 | 주입 시각 | 탐지 시각(opened_at) | 탐지 지연 | 심각도·원인·근거 | 복구 조치 시각 | 복구 탐지 시각 | 복구 지연 | 오탐 후보 | 미탐 여부 |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | hang | 04:34:58.656Z | 04:35:08.927Z | 10.3s (확정 +11.3s) | warn · short_restart · ADR-006 D2 Suspected; 실측 1 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% | 04:36:59.572Z | 04:36:28.927Z | -30.6s (독립 복구 신호 대비 51.9s) | 0 | 아니오 |

## 탐지 지연 집계 (회차 사이 최소·평균·최대)

| 변형 | 회차 | 탐지 지연 최소 | 평균 | 최대 | 확정 지연 평균 | 복구 지연 평균 | 미탐·미확정 | 오탐 후보 합계 |
|---|---|---|---|---|---|---|---|---|
| hang | 1 | 10.3s | 10.3s | 10.3s | 11.3s | -30.6s | 0 | 0 |

## 회차별 상세

### 회차 1 — hang

- 메모: kill -STOP on the main process of currencyservice for 120s
- 기대: 탐지됨; 대상 종류 `availability`, 대상 `currencyservice`
- Hub 시계 − Mac 시계: -3 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-28T04:34:58.656Z / 직후 2026-11-28T04:34:58.801Z (UTC)
- 복구 조치: 직전 2026-11-28T04:36:59.572Z / 직후 2026-11-28T04:37:00.148Z (UTC)
- 독립 복구 신호(Pod Ready transition): 2026-11-28T04:35:37.000Z
- 오탐 판정 창: 2026-11-28T04:33:58.656Z \~ 2026-11-28T04:39:01.107Z

**대상 장애 inc-d251222a-000008** (kind=availability target=currencyservice)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-28T04:35:08.927Z |
| 엔진 판정 opened_at | 2026-11-28T04:35:08.927Z |
| 확정(down·warn·unreachable) | 2026-11-28T04:35:09.927Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-28T04:35:09.821Z |
| 첫 정상 recovered_at | 2026-11-28T04:35:37.926Z |
| 닫힘 closed_at | 2026-11-28T04:36:28.927Z |

상태 전이:

- 04:35:08.927Z `Hub` incident_opened  → suspected path_suspected:unresponsive
- 04:35:08.927Z `Hub` incident_updated  → suspected path_suspected:unresponsive
- 04:35:09.821Z `script` seen severity=suspected class=path_suspected:unresponsive open
- 04:35:09.927Z `Hub` incident_updated  → down unresponsive
- 04:35:10.962Z `script` seen severity=down class=unresponsive open
- 04:35:23.928Z `Hub` incident_updated  → down process_stopped_or_no_backend
- 04:35:24.601Z `script` seen severity=down class=process_stopped_or_no_backend open
- 04:35:38.927Z `Hub` incident_updated  → suspected path_suspected:process_stopped_or_no_backend
- 04:35:39.396Z `script` seen severity=suspected class=path_suspected:process_stopped_or_no_backend open
- 04:35:41.929Z `Hub` incident_updated  → down short_restart
- 04:35:42.823Z `script` seen severity=down class=short_restart open
- 04:35:47.928Z `Hub` incident_updated  → warn short_restart
- 04:35:48.523Z `script` seen severity=warn class=short_restart open
- 04:36:28.927Z `Hub` incident_closed warn → closed short_restart
- 04:36:29.463Z `script` seen severity=warn class=short_restart closed

**Hub 로그의 전이 근거** (`incident transition`)

| 시각(UTC) | from → to | 근거 |
|---|---|---|
| 04:35:09.927Z | suspected → down | ADR-006 D2 DOWN; 실측 2 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |
| 04:35:38.927Z | down → suspected | ADR-006 D2 Suspected; 실측 1 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |
| 04:35:41.929Z | suspected → down | ADR-006 D2 단기 재시작; 실측 0 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |
| 04:35:47.928Z | down → warn | ADR-006 D4-1 오류율 WARN; 실측 0 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |

**전이 근거 전문 suspected → down (04:35:09.927Z)**

- rule: ADR-006 D2 DOWN
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 2 of 3 points failing
- result_at: 2026-11-28T04:35:09.927280164Z
- k8s: pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=0 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28; ready backends 1 of 1
- point master-1: timeout (error rate 17% of 12) streak=2 value_ms=None at=2026-11-28T04:35:08.927136912Z
- point master-2: timeout (error rate 9% of 11) streak=0 value_ms=None at=2026-11-28T04:35:05.927119652Z
- point master-3: timeout (error rate 17% of 12) streak=2 value_ms=None at=2026-11-28T04:35:09.927280164Z

```json
{
  "actual": "2 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=0 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:35:08.927136912Z",
      "outcome": "timeout (error rate 17% of 12)",
      "streak": 2
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:35:05.927119652Z",
      "outcome": "timeout (error rate 9% of 11)",
      "streak": 0
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:35:09.927280164Z",
      "outcome": "timeout (error rate 17% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-28T04:35:09.927280164Z",
  "rule": "ADR-006 D2 DOWN",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**전이 근거 전문 down → suspected (04:35:38.927Z)**

- rule: ADR-006 D2 Suspected
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 1 of 3 points failing
- result_at: 2026-11-28T04:35:38.927475967Z
- k8s: pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=1 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28; ready backends 1 of 1
- point master-1: refused (error rate 67% of 12) streak=8 value_ms=None at=2026-11-28T04:35:36.927478616Z
- point master-2: ok (error rate 58% of 12) streak=1 value_ms=None at=2026-11-28T04:35:38.927475967Z
- point master-3: ok (error rate 58% of 12) streak=1 value_ms=None at=2026-11-28T04:35:37.926989081Z

```json
{
  "actual": "1 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=1 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:35:36.927478616Z",
      "outcome": "refused (error rate 67% of 12)",
      "streak": 8
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:35:38.927475967Z",
      "outcome": "ok (error rate 58% of 12)",
      "streak": 1
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:35:37.926989081Z",
      "outcome": "ok (error rate 58% of 12)",
      "streak": 1
    }
  ],
  "result_at": "2026-11-28T04:35:38.927475967Z",
  "rule": "ADR-006 D2 Suspected",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**전이 근거 전문 suspected → down (04:35:41.929Z)**

- rule: ADR-006 D2 단기 재시작
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- note: ; k8s evidence: restart_count
- result_at: 2026-11-28T04:35:41.929891083Z
- k8s: pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=1 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28; ready backends 1 of 1
- point master-1: ok (error rate 67% of 12) streak=1 value_ms=None at=2026-11-28T04:35:41.929891083Z
- point master-2: ok (error rate 58% of 12) streak=1 value_ms=None at=2026-11-28T04:35:38.927475967Z
- point master-3: ok (error rate 58% of 12) streak=1 value_ms=None at=2026-11-28T04:35:37.926989081Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=1 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28",
    "ready backends 1 of 1"
  ],
  "note": "; k8s evidence: restart_count",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:35:41.929891083Z",
      "outcome": "ok (error rate 67% of 12)",
      "streak": 1
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:35:38.927475967Z",
      "outcome": "ok (error rate 58% of 12)",
      "streak": 1
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:35:37.926989081Z",
      "outcome": "ok (error rate 58% of 12)",
      "streak": 1
    }
  ],
  "result_at": "2026-11-28T04:35:41.929891083Z",
  "rule": "ADR-006 D2 단기 재시작",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**전이 근거 전문 down → warn (04:35:47.928Z)**

- rule: ADR-006 D4-1 오류율 WARN
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- result_at: 2026-11-28T04:35:47.928262413Z
- k8s: pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=1 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28; ready backends 1 of 1
- point master-1: ok (error rate 67% of 12) streak=2 value_ms=None at=2026-11-28T04:35:46.927222201Z
- point master-2: ok (error rate 58% of 12) streak=2 value_ms=None at=2026-11-28T04:35:43.927391117Z
- point master-3: ok (error rate 58% of 12) streak=3 value_ms=None at=2026-11-28T04:35:47.928262413Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=1 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:35:46.927222201Z",
      "outcome": "ok (error rate 67% of 12)",
      "streak": 2
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:35:43.927391117Z",
      "outcome": "ok (error rate 58% of 12)",
      "streak": 2
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:35:47.928262413Z",
      "outcome": "ok (error rate 58% of 12)",
      "streak": 3
    }
  ],
  "result_at": "2026-11-28T04:35:47.928262413Z",
  "rule": "ADR-006 D4-1 오류율 WARN",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**개시 근거(evidence)**

- rule: ADR-006 D2 Suspected
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 1 of 3 points failing
- result_at: 2026-11-28T04:35:08.927136912Z
- k8s: pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=0 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28; ready backends 1 of 1
- point master-1: timeout (error rate 17% of 12) streak=2 value_ms=None at=2026-11-28T04:35:08.927136912Z
- point master-2: timeout (error rate 8% of 12) streak=0 value_ms=None at=2026-11-28T04:35:05.927119652Z
- point master-3: timeout (error rate 9% of 11) streak=0 value_ms=None at=2026-11-28T04:35:04.926667935Z

```json
{
  "actual": "1 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=0 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:35:08.927136912Z",
      "outcome": "timeout (error rate 17% of 12)",
      "streak": 2
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:35:05.927119652Z",
      "outcome": "timeout (error rate 8% of 12)",
      "streak": 0
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:35:04.926667935Z",
      "outcome": "timeout (error rate 9% of 11)",
      "streak": 0
    }
  ],
  "result_at": "2026-11-28T04:35:08.927136912Z",
  "rule": "ADR-006 D2 Suspected",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D6 close
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- result_at: 2026-11-28T04:36:28.927439936Z
- k8s: pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=1 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28; ready backends 1 of 1
- point master-1: ok (error rate 17% of 12) streak=10 value_ms=None at=2026-11-28T04:36:26.927424486Z
- point master-2: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-28T04:36:28.927439936Z
- point master-3: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-28T04:36:27.92669152Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=1 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:36:26.927424486Z",
      "outcome": "ok (error rate 17% of 12)",
      "streak": 10
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:36:28.927439936Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:36:27.92669152Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    }
  ],
  "result_at": "2026-11-28T04:36:28.927439936Z",
  "rule": "ADR-006 D6 close",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 없음

**금지 항목 위반(오탐)**: 없음

## 사용한 명령어 (실제 실행 전문, IP는 `<ip>`, 노드는 이름으로 표기)

```text
2026-11-28T04:34:51.011Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-28T04:34:51.307Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-28T04:34:51.495Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-28T04:34:51.601Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-28T04:34:51.704Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-28T04:34:52.069Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-28T04:34:52.222Z $ ssh master-1 -- 'sudo -n true 2>/dev/null || { echo NO_SUDO; exit 0; }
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
2026-11-28T04:34:53.770Z $ ssh master-2 -- <the same residue check script as above>
2026-11-28T04:34:54.784Z $ ssh master-3 -- <the same residue check script as above>
2026-11-28T04:34:56.845Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-28T04:34:57.034Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-28T04:34:57.352Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-hang-baseline-*.json
2026-11-28T04:34:57.644Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-hang-baseline-pods.txt
2026-11-28T04:34:57.774Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-28T04:34:57.889Z $ ssh master-3 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-cnmp2 --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-28T04:34:58.395Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-cnmp2 -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-28T04:34:58.725Z $ ssh master-3 -- 'sudo -n kill -STOP 297742'
2026-11-28T04:35:11.976Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-hang-detect-*.json
2026-11-28T04:35:12.369Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-cnmp2 -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-28T04:35:42.455Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-cnmp2 -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-28T04:36:12.555Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-cnmp2 -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-28T04:36:41.795Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-cnmp2 -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-28T04:36:59.631Z $ ssh master-3 -- 'sudo -n kill -CONT 297742 2>/dev/null; true'
2026-11-28T04:36:59.724Z $ ssh master-3 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-cnmp2 --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-28T04:37:00.080Z $ ssh master-3 -- 'sudo -n kill -CONT 299125 2>/dev/null; true'
2026-11-28T04:37:00.364Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-cnmp2 -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-28T04:37:00.635Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-cnmp2 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-28T04:37:01.214Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-hang-recovered-*.json
2026-11-28T04:37:01.455Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-hang-recovered-pods.txt
2026-11-28T04:39:02.380Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-28T04:33:58.656Z | python3 exp_tool.py transitions --out snapshots/r1-hang-hub-transitions.jsonl
```

## 파일

- `events.jsonl`: 모든 이벤트(UTC ms)
- `incident-trace.jsonl`: 1초 간격 /incidents 관찰에서 변화가 있던 기록
- `snapshots/`: 19개 (r1-hang-baseline-incidents.json, r1-hang-baseline-nodes.json, r1-hang-baseline-pods.txt, r1-hang-baseline-services.json, r1-hang-baseline-summary.json, r1-hang-baseline-topology.json ...)

