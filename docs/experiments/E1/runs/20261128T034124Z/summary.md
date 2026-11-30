# 실험 결과 — e1-cpu

- 시작: 2026-11-28T03:41:24Z UTC
- 회차 수: 2 (반복 2)
- 시각은 모두 UTC. 탐지 지연 = Hub `opened_at` − 주입 직전 시각(Mac 시계), 복구 지연 = `closed_at` − 복구 조치 직전 시각.
- 오탐 판정 창: 주입 − 60s \~ 복구 + 120s. 대상과 무관한 장애만 "오탐 후보", 대상 서비스·의존 구간 표시는 "연관 표시".
- 오탐 후보는 후보일 뿐이다. 판정은 사람이 한다.

## 결과 표

| 회차 | 변형 | 주입 시각 | 탐지 시각(opened_at) | 탐지 지연 | 심각도·원인·근거 | 복구 조치 시각 | 복구 탐지 시각 | 복구 지연 | 오탐 후보 | 미탐 여부 |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | load | 03:41:30.382Z | 03:42:31.926Z | 61.5s | warn · container_cpu · ADR-006 D5 container_cpu; 실측 101.3% over 3 consecutive samples; 기준 usage/limit >= 80% for 3 samples (close below 70%) | 03:44:31.275Z | 03:45:11.928Z | 40.7s | 0 | 아니오 |
| 2 | load | 03:47:20.078Z | 03:48:16.928Z | 56.9s | warn · container_cpu · ADR-006 D5 container_cpu; 실측 98.6% over 3 consecutive samples; 기준 usage/limit >= 80% for 3 samples (close below 70%) | 03:50:20.611Z | 03:50:56.928Z | 36.3s | 0 | 아니오 |

## 탐지 지연 집계 (회차 사이 최소·평균·최대)

| 변형 | 회차 | 탐지 지연 최소 | 평균 | 최대 | 확정 지연 평균 | 복구 지연 평균 | 미탐·미확정 | 오탐 후보 합계 |
|---|---|---|---|---|---|---|---|---|
| load | 2 | 56.9s | 59.2s | 61.5s | 59.2s | 38.5s | 0 | 0 |

## 회차별 상세

### 회차 1 — load

- 메모: busy loops in the container of recommendationservice for 180s
- 기대: 탐지됨; 대상 종류 `resource_cpu`, 대상 `recommendationservice`
- Hub 시계 − Mac 시계: -3 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-28T03:41:30.382Z / 직후 2026-11-28T03:41:30.694Z (UTC)
- 복구 조치: 직전 2026-11-28T03:44:31.275Z / 직후 2026-11-28T03:44:33.901Z (UTC)
- 오탐 판정 창: 2026-11-28T03:40:30.382Z \~ 2026-11-28T03:47:13.287Z

**대상 장애 inc-d251222a-000003** (kind=resource_cpu target=online-boutique/recommendationservice-59569bdbd5-wdw7w/server)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-28T03:42:31.926Z |
| 엔진 판정 opened_at | 2026-11-28T03:42:31.926Z |
| 확정(down·warn·unreachable) | 2026-11-28T03:42:31.926Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-28T03:42:32.154Z |
| 첫 정상 recovered_at | 2026-11-28T03:45:03.000Z |
| 닫힘 closed_at | 2026-11-28T03:45:11.928Z |

상태 전이:

- 03:42:31.926Z `Hub` incident_opened  → warn container_cpu
- 03:42:32.154Z `script` seen severity=warn class=container_cpu open
- 03:45:11.928Z `Hub` incident_closed warn → closed container_cpu
- 03:45:12.622Z `script` seen severity=warn class=container_cpu closed

**Hub 로그의 전이 근거** (`incident transition`)

전이 근거 로그 없음 (이 회차의 Hub 로그를 저장하지 못했거나 이미지에 전이 로그가 없다)

**개시 근거(evidence)**

- rule: ADR-006 D5 container_cpu
- threshold: usage/limit >= 80% for 3 samples (close below 70%)
- actual: 101.3% over 3 consecutive samples
- note: limits: cpu 0.200 cores, memory 471859200 bytes; pod cpu psi some.avg10 92.58
- result_at: 2026-11-28T03:42:22Z
- k8s: pod online-boutique/recommendationservice-59569bdbd5-wdw7w node=master-1 ready=true restarts=0 uid=eae599d3-b894-4ff2-8d54-479afb776f85

```json
{
  "actual": "101.3% over 3 consecutive samples",
  "k8s": [
    "pod online-boutique/recommendationservice-59569bdbd5-wdw7w node=master-1 ready=true restarts=0 uid=eae599d3-b894-4ff2-8d54-479afb776f85"
  ],
  "note": "limits: cpu 0.200 cores, memory 471859200 bytes; pod cpu psi some.avg10 92.58",
  "result_at": "2026-11-28T03:42:22Z",
  "rule": "ADR-006 D5 container_cpu",
  "threshold": "usage/limit >= 80% for 3 samples (close below 70%)"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D5 container_cpu
- threshold: usage/limit >= 80% for 3 samples (close below 70%)
- actual: 2.4% over 0 consecutive samples
- note: limits: cpu 0.200 cores, memory 471859200 bytes; pod cpu psi some.avg10 7.59
- result_at: 2026-11-28T03:45:03Z
- k8s: pod online-boutique/recommendationservice-59569bdbd5-wdw7w node=master-1 ready=true restarts=0 uid=eae599d3-b894-4ff2-8d54-479afb776f85

```json
{
  "actual": "2.4% over 0 consecutive samples",
  "k8s": [
    "pod online-boutique/recommendationservice-59569bdbd5-wdw7w node=master-1 ready=true restarts=0 uid=eae599d3-b894-4ff2-8d54-479afb776f85"
  ],
  "note": "limits: cpu 0.200 cores, memory 471859200 bytes; pod cpu psi some.avg10 7.59",
  "result_at": "2026-11-28T03:45:03Z",
  "rule": "ADR-006 D5 container_cpu",
  "threshold": "usage/limit >= 80% for 3 samples (close below 70%)"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 없음

**금지 항목 위반(오탐)**: 없음

### 회차 2 — load

- 메모: busy loops in the container of recommendationservice for 180s
- 기대: 탐지됨; 대상 종류 `resource_cpu`, 대상 `recommendationservice`
- Hub 시계 − Mac 시계: -6 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-28T03:47:20.078Z / 직후 2026-11-28T03:47:20.398Z (UTC)
- 복구 조치: 직전 2026-11-28T03:50:20.611Z / 직후 2026-11-28T03:50:23.091Z (UTC)
- 오탐 판정 창: 2026-11-28T03:46:20.078Z \~ 2026-11-28T03:52:58.037Z

**대상 장애 inc-d251222a-000004** (kind=resource_cpu target=online-boutique/recommendationservice-59569bdbd5-wdw7w/server)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-28T03:48:16.928Z |
| 엔진 판정 opened_at | 2026-11-28T03:48:16.928Z |
| 확정(down·warn·unreachable) | 2026-11-28T03:48:16.928Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-28T03:48:17.072Z |
| 첫 정상 recovered_at | 2026-11-28T03:50:46.000Z |
| 닫힘 closed_at | 2026-11-28T03:50:56.928Z |

상태 전이:

- 03:48:16.928Z `Hub` incident_opened  → warn container_cpu
- 03:48:17.072Z `script` seen severity=warn class=container_cpu open
- 03:50:56.928Z `Hub` incident_closed warn → closed container_cpu
- 03:50:57.237Z `script` seen severity=warn class=container_cpu closed

**Hub 로그의 전이 근거** (`incident transition`)

전이 근거 로그 없음 (이 회차의 Hub 로그를 저장하지 못했거나 이미지에 전이 로그가 없다)

**개시 근거(evidence)**

- rule: ADR-006 D5 container_cpu
- threshold: usage/limit >= 80% for 3 samples (close below 70%)
- actual: 98.6% over 3 consecutive samples
- note: limits: cpu 0.200 cores, memory 471859200 bytes; pod cpu psi some.avg10 91.41
- result_at: 2026-11-28T03:48:09Z
- k8s: pod online-boutique/recommendationservice-59569bdbd5-wdw7w node=master-1 ready=true restarts=0 uid=eae599d3-b894-4ff2-8d54-479afb776f85

```json
{
  "actual": "98.6% over 3 consecutive samples",
  "k8s": [
    "pod online-boutique/recommendationservice-59569bdbd5-wdw7w node=master-1 ready=true restarts=0 uid=eae599d3-b894-4ff2-8d54-479afb776f85"
  ],
  "note": "limits: cpu 0.200 cores, memory 471859200 bytes; pod cpu psi some.avg10 91.41",
  "result_at": "2026-11-28T03:48:09Z",
  "rule": "ADR-006 D5 container_cpu",
  "threshold": "usage/limit >= 80% for 3 samples (close below 70%)"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D5 container_cpu
- threshold: usage/limit >= 80% for 3 samples (close below 70%)
- actual: 2.3% over 0 consecutive samples
- note: limits: cpu 0.200 cores, memory 471859200 bytes; pod cpu psi some.avg10 34.10
- result_at: 2026-11-28T03:50:46Z
- k8s: pod online-boutique/recommendationservice-59569bdbd5-wdw7w node=master-1 ready=true restarts=0 uid=eae599d3-b894-4ff2-8d54-479afb776f85

```json
{
  "actual": "2.3% over 0 consecutive samples",
  "k8s": [
    "pod online-boutique/recommendationservice-59569bdbd5-wdw7w node=master-1 ready=true restarts=0 uid=eae599d3-b894-4ff2-8d54-479afb776f85"
  ],
  "note": "limits: cpu 0.200 cores, memory 471859200 bytes; pod cpu psi some.avg10 34.10",
  "result_at": "2026-11-28T03:50:46Z",
  "rule": "ADR-006 D5 container_cpu",
  "threshold": "usage/limit >= 80% for 3 samples (close below 70%)"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 없음

**금지 항목 위반(오탐)**: 없음

## 사용한 명령어 (실제 실행 전문, IP는 `<ip>`, 노드는 이름으로 표기)

```text
2026-11-28T03:41:25.013Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-28T03:41:25.196Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-28T03:41:25.365Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-28T03:41:25.448Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-28T03:41:25.532Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-28T03:41:25.799Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-28T03:41:25.913Z $ ssh master-1 -- 'sudo -n true 2>/dev/null || { echo NO_SUDO; exit 0; }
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
2026-11-28T03:41:27.068Z $ ssh master-2 -- <the same residue check script as above>
2026-11-28T03:41:27.744Z $ ssh master-3 -- <the same residue check script as above>
2026-11-28T03:41:29.172Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-28T03:41:29.278Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-28T03:41:29.554Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-load-baseline-*.json
2026-11-28T03:41:29.817Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-load-baseline-pods.txt
2026-11-28T03:41:29.935Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=recommendationservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-28T03:41:30.033Z $ kubectl --request-timeout=30s -n online-boutique get deploy recommendationservice -o 'jsonpath={.spec.template.spec.containers[0].resources.limits.cpu}'
2026-11-28T03:41:30.122Z $ kubectl --request-timeout=30s -n online-boutique exec recommendationservice-59569bdbd5-wdw7w -- python3 -c 'import os; print(os.cpu_count())'
2026-11-28T03:41:30.432Z $ kubectl --request-timeout=30s -n online-boutique exec recommendationservice-59569bdbd5-wdw7w -- python3 -c '
import os, sys, time
EXP_CPU_LOAD = 1
n = os.cpu_count() or 1
dur = int(sys.argv[1])
pids = []
for _ in range(n):
    pid = os.fork()
    if pid == 0:
        fd = os.open(os.devnull, os.O_RDWR)
        for k in (0, 1, 2):
            os.dup2(fd, k)
        end = time.time() + dur + 60
        while time.time() < end:
            pass
        os._exit(0)
    pids.append(pid)
print(" ".join(str(p) for p in pids))
' 180
2026-11-28T03:42:32.831Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-load-detect-*.json
2026-11-28T03:42:33.222Z $ kubectl --request-timeout=30s -n online-boutique top pod recommendationservice-59569bdbd5-wdw7w --no-headers
2026-11-28T03:43:03.238Z $ kubectl --request-timeout=30s -n online-boutique top pod recommendationservice-59569bdbd5-wdw7w --no-headers
2026-11-28T03:43:33.360Z $ kubectl --request-timeout=30s -n online-boutique top pod recommendationservice-59569bdbd5-wdw7w --no-headers
2026-11-28T03:44:03.297Z $ kubectl --request-timeout=30s -n online-boutique top pod recommendationservice-59569bdbd5-wdw7w --no-headers
2026-11-28T03:44:31.336Z $ kubectl --request-timeout=30s -n online-boutique exec recommendationservice-59569bdbd5-wdw7w -- python3 -c '
import os, signal
me = os.getpid()
killed = []
for d in os.listdir("/proc"):
    if not d.isdigit() or int(d) == me:
        continue
    try:
        cmd = open("/proc/%s/cmdline" % d, "rb").read()
    except OSError:
        continue
    if b"EXP_CPU_" + b"LOAD" in cmd:
        try:
            os.kill(int(d), signal.SIGKILL)
            killed.append(d)
        except OSError:
            pass
print("killed:", " ".join(killed) or "none")
'
2026-11-28T03:45:13.394Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-load-recovered-*.json
2026-11-28T03:45:13.642Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-load-recovered-pods.txt
2026-11-28T03:47:14.637Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-28T03:40:30.382Z | python3 exp_tool.py transitions --out snapshots/r1-load-hub-transitions.jsonl
2026-11-28T03:47:15.115Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-28T03:47:15.203Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-28T03:47:15.363Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-28T03:47:15.445Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-28T03:47:15.526Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-28T03:47:15.791Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-28T03:47:15.908Z $ ssh master-1 -- <the same residue check script as above>
2026-11-28T03:47:17.000Z $ ssh master-2 -- <the same residue check script as above>
2026-11-28T03:47:17.657Z $ ssh master-3 -- <the same residue check script as above>
2026-11-28T03:47:18.953Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-28T03:47:19.062Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-28T03:47:19.316Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-load-baseline-*.json
2026-11-28T03:47:19.548Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r2-load-baseline-pods.txt
2026-11-28T03:47:19.642Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=recommendationservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-28T03:47:19.728Z $ kubectl --request-timeout=30s -n online-boutique get deploy recommendationservice -o 'jsonpath={.spec.template.spec.containers[0].resources.limits.cpu}'
2026-11-28T03:47:19.812Z $ kubectl --request-timeout=30s -n online-boutique exec recommendationservice-59569bdbd5-wdw7w -- python3 -c 'import os; print(os.cpu_count())'
2026-11-28T03:47:20.126Z $ kubectl --request-timeout=30s -n online-boutique exec recommendationservice-59569bdbd5-wdw7w -- python3 -c '
import os, sys, time
EXP_CPU_LOAD = 1
n = os.cpu_count() or 1
dur = int(sys.argv[1])
pids = []
for _ in range(n):
    pid = os.fork()
    if pid == 0:
        fd = os.open(os.devnull, os.O_RDWR)
        for k in (0, 1, 2):
            os.dup2(fd, k)
        end = time.time() + dur + 60
        while time.time() < end:
            pass
        os._exit(0)
    pids.append(pid)
print(" ".join(str(p) for p in pids))
' 180
2026-11-28T03:48:17.822Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-load-detect-*.json
2026-11-28T03:48:18.197Z $ kubectl --request-timeout=30s -n online-boutique top pod recommendationservice-59569bdbd5-wdw7w --no-headers
2026-11-28T03:48:48.299Z $ kubectl --request-timeout=30s -n online-boutique top pod recommendationservice-59569bdbd5-wdw7w --no-headers
2026-11-28T03:49:18.258Z $ kubectl --request-timeout=30s -n online-boutique top pod recommendationservice-59569bdbd5-wdw7w --no-headers
2026-11-28T03:49:48.384Z $ kubectl --request-timeout=30s -n online-boutique top pod recommendationservice-59569bdbd5-wdw7w --no-headers
2026-11-28T03:50:18.370Z $ kubectl --request-timeout=30s -n online-boutique top pod recommendationservice-59569bdbd5-wdw7w --no-headers
2026-11-28T03:50:20.665Z $ kubectl --request-timeout=30s -n online-boutique exec recommendationservice-59569bdbd5-wdw7w -- python3 -c '
import os, signal
me = os.getpid()
killed = []
for d in os.listdir("/proc"):
    if not d.isdigit() or int(d) == me:
        continue
    try:
        cmd = open("/proc/%s/cmdline" % d, "rb").read()
    except OSError:
        continue
    if b"EXP_CPU_" + b"LOAD" in cmd:
        try:
            os.kill(int(d), signal.SIGKILL)
            killed.append(d)
        except OSError:
            pass
print("killed:", " ".join(killed) or "none")
'
2026-11-28T03:50:58.147Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-load-recovered-*.json
2026-11-28T03:50:58.391Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r2-load-recovered-pods.txt
2026-11-28T03:52:59.413Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-28T03:46:20.078Z | python3 exp_tool.py transitions --out snapshots/r2-load-hub-transitions.jsonl
```

## 파일

- `events.jsonl`: 모든 이벤트(UTC ms)
- `incident-trace.jsonl`: 1초 간격 /incidents 관찰에서 변화가 있던 기록
- `snapshots/`: 36개 (r1-load-baseline-incidents.json, r1-load-baseline-nodes.json, r1-load-baseline-pods.txt, r1-load-baseline-services.json, r1-load-baseline-summary.json, r1-load-baseline-topology.json ...)

