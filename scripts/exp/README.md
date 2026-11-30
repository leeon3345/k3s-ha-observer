# 장애 실험 스크립트 (E0\~E5)

과제 §10 필수 실험을 **사람이 명령 한 줄로** 실행하고, 주입·탐지·복구 시각과 오탐/미탐을 자동으로 기록하는 스크립트다. 클러스터를 바꾸는 명령(`kubectl scale`, `crictl`·`kill`, `tc`, `iptables`, `utmctl`)을 포함하므로 **사람이 실행한다**(CLAUDE.md, Playbook §7.4·§7.5). AI 세션은 이 스크립트를 작성했을 뿐 실행하지 않았다.

- 모든 스크립트는 **Mac 터미널**에서 돈다. 클러스터는 `kubectl`, 노드는 `ssh`(+`sudo -n`), Hub는 읽기 전용 조회 API(`/api/v1/*`)로 만진다.
- 대상 애플리케이션 이미지·소스를 바꾸지 않고, Hub·Agent 코드와 기존 스크립트(`task-014-check.sh`, `clock-check.sh`, `exp.sh`)도 바꾸지 않는다.
- 이 스크립트들은 기존 `scripts/exp.sh`(기록 도우미, 사람이 주입)와 **별개**다. 결과 형식도 다르다(아래 3절).

## 1. 준비

| 무엇 | 확인 |
|---|---|
| `kubectl` | K3s kubeconfig. **E5는 정지할 노드가 아닌 노드를 가리키는** kubeconfig여야 한다(스크립트가 검사하고 거부한다) |
| 노드 SSH | `master-1~3`에 `ssh`가 되고 **암호 없는 `sudo`**(`sudo -n`)가 된다. 안 되면 preflight가 노드 이름과 함께 실패한다. 암호를 한 번만 치려면 `config.env`의 `ControlMaster` 설정이 연결을 4시간 재사용한다 |
| Hub 토큰 | **환경변수 `HUB_TOKEN`으로만** 준다. 파일·인자·로그·결과물에 남지 않는다 |
| 트래픽 | `scripts/ob-traffic.sh run`이 돌고 있으면 그것을 쓰고, 없으면 스크립트가 띄우고(종료 때 끈다) `TRAFFIC_AUTOSTART=0`이면 띄우지 않는다 |
| 도구 | `python3`, `perl`, `curl`(Mac 기본). E5는 `utmctl`(UTM). `--shots`는 Playwright(선택) |
| Mac 잠자기 | 실험 내내 켜 둔다: `caffeinate -dims` ([VM 시계 문제](../../docs/baseline/cluster-baseline.md)) |

```bash
read -rs HUB_TOKEN && export HUB_TOKEN     # 입력은 화면에 보이지 않는다
```

설정은 [`config.env`](config.env)에 있다(`NS`, `HUB_URL`, `FRONTEND_URL`, 노드 SSH 주소·사용자, UTM VM 이름, 유지 시간, 대상 서비스). 같은 이름의 환경변수가 우선하고, 개인 설정은 커밋하지 않는 `config.local.env`에 둔다.

## 2. 사용법

```bash
scripts/exp/e1-cpu.sh --dry-run          # 먼저: 실행할 명령만 출력한다
scripts/exp/e1-cpu.sh                    # 3회 (기본 --repeat 3)
scripts/exp/run-all.sh --dry-run         # 순서대로 전부 (E0 → E1 → E2-a → E2-b → E3 → E4 → E5)
```

| 옵션 | 뜻 |
|---|---|
| `--dry-run` | 명령만 출력, 아무것도 실행하지 않음 |
| `--repeat N` | 변형마다 N회(기본 3). 회차 사이에 preflight가 다시 통과할 때까지 기다린다 |
| `--variants a:3,b:1` | 변형과 횟수를 직접 정함(`R`은 `--repeat`) |
| `--hold S` | 장애 유지 시간을 바꿈 |
| `--shots` | 기준선·탐지·복구 시점 대시보드 스크린샷(1440×900). Playwright가 있을 때만. `POST /login`으로 만든 쿠키는 메모리에만 둔다 |
| `--no-traffic` | `ob-traffic.sh`를 띄우지 않음 |
| `--recover` | 그 실험의 복구 명령만 지금 실행하고 끝냄(스크립트가 죽었을 때). E5는 `--node master-N` 필요 |

### 처음 실행하는 순서 (TASK-018 사람 결정)

1. **실험마다 `--dry-run`을 먼저 본다.** 명령이 의도와 같은지 읽는다.
2. **`--repeat 1`로 1회만 실행**하고 결과(`summary.md`, `commands.log`, 5절의 "첫 실행 때 확인할 출력")를 확인한다. 변형이 둘인 실험(E2-a, E3)은 변형마다 1회가 돈다.
3. 이상이 없으면 **나머지 회차**를 돈다(`--repeat 3`, 이미 한 1회를 다시 해도 된다).
4. **`run-all.sh`는 모든 실험이 1회씩 통과한 뒤에만** 쓴다. 한 번도 안 돌려 본 실험이 중간에 실패하면 뒤의 실험이 막히고, 그 실험이 만든 상태를 사람이 정리해야 한다.

실행은 TASK-017 이미지가 적용된 뒤 E0부터 한다. AC10(트래픽 중단 → idle)은 이 실험들이 끝난 뒤 따로 한다.

### 실험 한눈에

| 스크립트 | 대상 | 주입 | 유지 | 복구 | 기대 | 변형(기본) |
|---|---|---|---|---|---|---|
| `e0-baseline.sh` | — | 없음. 트래픽만 | 30분 | — | 열린 장애는 전부 오탐 | idle×1 |
| `e1-cpu.sh` | recommendationservice | `kubectl exec python3`로 코어 수만큼 CPU 루프(대상 컨테이너 cgroup 안) | 3분 | 마커로 루프 종료(PID 기록 불필요, 자체 만료 장치 있음) | `resource_cpu` WARN, 근거에 CPU·기준 | load×R |
| `e2-stop.sh` | currencyservice | `scale --replicas=0` / `delete pod` | 2분 / 1분 | replicas 복원 / 없음(자동) | availability DOWN. delete는 잡히는지·너무 빨라 안 잡히는지 둘 다 기록 | scale×R, delete×R |
| `e2-hang.sh` | currencyservice | 노드에서 `crictl`로 주 프로세스 PID → `kill -STOP` | 2분 | `kill -CONT` | Pod는 Running인데 DOWN/의심. "프로세스 종료"와 분류가 다른지 | hang×R |
| `e3-delay.sh` | currencyservice | Pod netns에서 `tc qdisc add dev eth0 root netem delay D` | 3분 | `tc qdisc del dev eth0 root` | `latency` WARN. 대조 회차는 열리면 오탐 | high×R, control×1 |
| `e4-block.sh` | frontend → productcatalogservice:3550 | frontend Pod netns에서 `iptables -I OUTPUT ... DROP`(ClusterIP와 Pod IP) | 3분 | 주석(`k3s-exp-e4`)으로 규칙 삭제 | frontend `dependency` 표시. productcatalog는 UP 유지(DOWN이면 오탐) | block×R |
| `e5-node.sh` | Hub·CoreDNS가 없는 노드 | `utmctl stop --force` (`--isolate`: Hub 방향 DROP 1회 추가) | 3분 | `utmctl start` → 노드 Ready·Heartbeat 재수신 대기, 시계 재확인 | `node` 의심 → 도달 불가, 영향 서비스 표시 | vmstop×R |

E3의 지연 D는 엔진의 지연 WARN 기준(연결·헬스: 기준선×3, +50ms)의 **3배 이상**이다. Hub가 차트에 그리는 WARN 임계값을 읽어 `D = 3×기준(10ms 올림)`, 대조 = `기준/3`으로 정한다. 못 읽으면 `E3_WARN_LINE_MS`(60ms) → 180ms / 20ms. `E3_DELAY_HIGH_MS`·`E3_DELAY_CONTROL_MS`로 직접 정할 수 있다.

### preflight (하나라도 실패하면 중단하고 이유를 출력)

1. Hub: Online Boutique 서비스 전부 UP, 노드 3/3 healthy, **열린 장애 0건**, 재시작 유예 없음
2. 세 노드의 시계 차이 ≤ 1초(`date -u +%s.%N`을 ssh 왕복 시간으로 보정). 그리고 **Hub 시계 − Mac 시계** ≤ 1초(탐지 지연이 Hub `opened_at` − Mac 주입 시각이라서)
3. frontend가 200으로 응답하고 트래픽 생성기가 돈다
4. 이전 실험의 잔여물이 없다: 각 노드에서 **멈춘 프로세스**(`T` 상태), 대상 Pod netns의 **netem**, **iptables** `k3s-exp` 규칙; **replicas 0**인 Deployment, 남은 NetworkPolicy
5. E5는 추가로: etcd 정족수(`/readyz`), VM이 켜져 있음, 대상이 Hub 노드가 아님

### 안전장치

- `trap EXIT/INT/TERM`이 **어떤 경우에도** 복구 명령을 실행한다(주입을 시작한 뒤 복구가 끝나지 않은 상태에서). 복구 명령은 여러 번 실행해도 안전하다(없는 규칙·프로세스는 건너뜀).
- 복구가 실패하면 `--recover`로 다시 실행하라는 안내를 크게 출력한다.
- E1의 부하 루프는 유지 시간 + 60초 뒤 스스로 끝난다.

## 3. 결과물

`docs/experiments/<E#>/runs/<UTC시각>/` (한 번 실행에 폴더 하나, 회차는 안에서 구분. `<E#>`는 E0, E1, E2-a, E2-b, E3, E4, E5. `RESULTS_ROOT`로 루트를 바꿀 수 있다):

| 파일 | 내용 |
|---|---|
| `events.jsonl` | 모든 이벤트(UTC ms): 주입 직전·직후, 복구 직전·직후, 탐지, 복구 탐지, 독립 복구 신호, 메모 |
| `incident-trace.jsonl` | 1초 간격으로 `/incidents`를 본 기록 중 **변화가 있던** 것(처음 본 시각, 상태 전이, `evidence`·`recovery_evidence` 전문) |
| `snapshots/*.json` | 기준선·탐지 시점·복구 후의 `/api/v1/{summary,services,nodes,incidents,topology}`, 회차 끝의 `export`, Pod 표(`*-pods.txt`) |
| `snapshots/r<N>-<변형>-hub-transitions.jsonl` | 실험 창(주입 −60초 \~ 회차 끝)의 Hub 로그에서 뽑은 `incident transition` 줄(TASK-017: `incident_id`, `target`, `kind`, `from_severity`, `to_severity`, `at`, `evidence`). `kubectl logs deploy/observer-hub --since-time=...`로 회차가 끝난 직후 저장하고 IP는 가린다. 로그에 없으면 파일이 생기지 않는다 |
| `commands.log` | **실행한 실제 명령 전문**(보고서의 "사용한 명령어" 증빙). ssh는 노드 이름으로 적는다 |
| `summary.md` | 아래 표와 회차별 상세(상태 전이, 근거 전문) |
| `results.json` | 회차별 수치(집계·재가공용) |
| `screenshots/` | `--shots` 때만 |

**토큰과 IP는 저장하지 않는다.** 모든 파일은 쓰기 직전에 IPv4 주소를 `<ip>`로 바꾸고, 토큰은 환경변수로만 다룬다. (`test-e2e.sh`가 확인한다.)

`summary.md` 표: **주입 시각 | 탐지 시각(opened_at) | 탐지 지연 | 심각도·원인·근거 | 복구 조치 시각 | 복구 탐지 시각 | 복구 지연 | 오탐 후보 | 미탐 여부**. 끝에 변형별 **탐지 지연 최소/평균/최대** 표가 붙는다.

- 탐지 지연 = Hub `opened_at` − **주입 직전** 시각. 괄호의 "확정 +x초"는 심각도가 DOWN·WARN·Unreachable이 된 시각(Hub 이벤트가 있으면 그 시각, 없으면 스크립트가 처음 본 시각)까지다. Suspected로 먼저 열리는 장애에서 둘이 다르다.
- 복구 지연 = `closed_at` − 복구 조치 직전 시각. "독립 복구 신호"(Pod Ready, 노드 Ready, frontend 첫 200)가 있으면 그것 대비 값도 적는다.
- **오탐 판정 창**은 주입 −60초 \~ 복구 +120초. 창 안에서 열린 장애 중 대상과 무관한 것이 "오탐 후보", 대상 서비스의 다른 종류 장애와 의존 구간 표시(예: E4의 frontend)는 **"연관 표시"**, E4의 productcatalog DOWN처럼 있으면 안 되는 것은 **"금지 항목 위반(오탐)"**이다. 판정은 후보일 뿐이고 사람이 한다.
- **미탐 여부**: 확정 장애가 없으면 "예(미탐)", Suspected만이면 "Suspected만". 대조 회차(E3)와 E0은 탐지되면 오탐이다.
- **전이 행**: 대상 장애마다 "Hub 로그의 전이 근거" 표(시각, from → to, 근거)와 근거 전문이 개시 근거·복구 근거와 함께 들어간다. 로그에서 그 장애의 전이를 못 찾으면 **"전이 근거 로그 없음"**으로 적는다. 전이 로그가 없는 이미지(TASK-017 전)에서는 항상 그렇게 나온다. Pod 로그는 Pod가 교체되면 사라지므로 Hub가 재시작되기 전에 회차가 끝난 직후 저장한다. 확정 시각은 Hub 이벤트 → Hub 로그 → 스크립트 관찰 순으로 구한다.
- **`recovery_evidence`**: 있으면 개시 근거(`evidence`)와 복구 근거를 둘 다 적고, 없으면(이전 형식) 그렇다고 적는다. 두 형식을 모두 처리한다.

## 로컬 검증 (클러스터 없이)

```bash
shellcheck -x scripts/exp/*.sh        # 통과해야 한다
scripts/exp/test-report.sh            # 저장된 JSON 샘플(testdata/)로 summary.md 생성을 검증
scripts/exp/test-e2e.sh               # 가짜 Hub·kubectl·ssh로 실제 실행 경로(약 1분): 탐지, 복구, TERM 트랩, 토큰·IP 미저장
```

클러스터를 건드리는 부분은 **사람이 실행해서** 확인한다(5절의 "처음 실행할 때 확인").


## 4. `--dry-run` 출력 예시

실제 출력이다(시각 접두어는 뺐다). `--dry-run`은 명령을 **출력만 하고 실행하지 않는다**. 값이 필요한 조회(Pod 이름, PID 등)는 자리표시 값(`currencyservice-pod`, `node-x`, `4242`)으로 대신한다. IP는 `<ip>`로 가려진다. 첫 회차만 보여 준다(`--repeat`는 같은 흐름을 되풀이한다). 스냅샷 줄(`GET /api/v1/{summary,...}`)과 Pod 표 줄은 E1 예시에만 남겼다.

### E0 기준선 — `scripts/exp/e0-baseline.sh --dry-run`

```text
================ round 1: E0 baseline: traffic only, no fault [idle] ================
no fault in this experiment: watching for 1800s
[dry-run] would watch for 1800s and record every open incident as a false positive
[dry-run] $ GET /api/v1/export?since=...&until=... -> snapshots/r1-idle-export.json
[dry-run] $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub '--since-time=<injection minus 60s as RFC 3339>' | python3 exp_tool.py transitions --out snapshots/r1-idle-hub-transitions.jsonl
[dry-run] $ python3 exp_tool.py report <run dir>   # -> summary.md, results.json
[dry-run] done. Nothing was run.
```

### E1 CPU 과부하 (preflight 포함 전체) — `scripts/exp/e1-cpu.sh --dry-run`

```text
E1 CPU overload on recommendationservice
[dry-run] $ pgrep -f ob-traffic.sh || OB_BASE=$FRONTEND_URL scripts/ob-traffic.sh run &   # starts traffic when none runs
preflight
  [dry-run] the checks below are printed, not run
  ok    tool kubectl
  ok    tool ssh
  ok    tool python3
  ok    tool perl
  ok    tool curl
[dry-run] $ kubectl --request-timeout=30s get ns online-boutique -o name
  ok    kubectl reaches the cluster (ok)
[dry-run] $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
[dry-run] $ ssh master-1 -- 'date -u +%s.%N'
[dry-run] $ ssh master-2 -- 'date -u +%s.%N'
[dry-run] $ ssh master-3 -- 'date -u +%s.%N'
[dry-run] $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
  ok    frontend answers 200
[dry-run] $ ssh master-1 -- 'sudo -n true 2>/dev/null || { echo NO_SUDO; exit 0; }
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
[dry-run] $ ssh master-2 -- <the same residue check script as above>
[dry-run] $ ssh master-3 -- <the same residue check script as above>
[dry-run] $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
[dry-run] $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
preflight: dry-run, the checks were printed and not run
[dry-run] $ hub watch: GET /api/v1/incidents every 1 s -> incident-trace.jsonl (python3 exp_tool.py watch)
[dry-run] 3 round(s) would run: load load load 
[dry-run] only the first round of each variant is printed below
================ round 1: E1 CPU overload on recommendationservice [load] ================
[dry-run] $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-load-baseline-*.json
[dry-run] $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-load-baseline-pods.txt
[dry-run] $ kubectl --request-timeout=30s -n online-boutique get pods -l app=recommendationservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
[dry-run] $ kubectl --request-timeout=30s -n online-boutique get deploy recommendationservice -o 'jsonpath={.spec.template.spec.containers[0].resources.limits.cpu}'
[dry-run] $ kubectl --request-timeout=30s -n online-boutique exec recommendationservice-pod -- python3 -c 'import os; print(os.cpu_count())'
note: target recommendationservice-pod on node-x. CPU rule check ok: limit 200m, rule 80% = 160m, load = 3 loop(s) (up to 3000m, capped by the quota at the limit)
INJECT at <time>
[dry-run] $ kubectl --request-timeout=30s -n online-boutique exec recommendationservice-pod -- python3 -c '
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
[dry-run] would poll the incident trace every 1 s for up to 90s: kinds=resource_cpu targets=recommendationservice
[dry-run] $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-load-detect-*.json
[dry-run] would keep the fault until 180s after the injection (tick every 30s)
RECOVER at <time>
[dry-run] $ kubectl --request-timeout=30s -n online-boutique exec recommendationservice-pod -- python3 -c '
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
note: load stopped: killed: 101 102 103
[dry-run] would poll until the target incident(s) are closed (up to 240s)
[dry-run] $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-load-recovered-*.json
[dry-run] $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-load-recovered-pods.txt
[dry-run] would watch 120s more for false positives
[dry-run] $ GET /api/v1/export?since=...&until=... -> snapshots/r1-load-export.json
[dry-run] $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub '--since-time=<injection minus 60s as RFC 3339>' | python3 exp_tool.py transitions --out snapshots/r1-load-hub-transitions.jsonl
[dry-run] $ python3 exp_tool.py report <run dir>   # -> summary.md, results.json
[dry-run] done. Nothing was run.
```

### E2-a 서비스 중지 (scale, delete 두 변형) — `scripts/exp/e2-stop.sh --dry-run`

```text
================ round 1: E2-a service stop: currencyservice [scale] ================
[dry-run] $ kubectl --request-timeout=30s -n online-boutique get deploy currencyservice -o 'jsonpath={.spec.replicas}'
[dry-run] $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
note: target currencyservice, pod currencyservice-pod on node-x, original replicas 1
INJECT at <time>
[dry-run] $ kubectl --request-timeout=30s -n online-boutique scale deploy/currencyservice --replicas=0
[dry-run] would poll the incident trace every 1 s for up to 90s: kinds=availability targets=currencyservice
[dry-run] would keep the fault until 120s after the injection (tick every 30s)
RECOVER at <time>
[dry-run] $ kubectl --request-timeout=30s -n online-boutique scale deploy/currencyservice --replicas=1
[dry-run] would poll for a Ready Pod other than currencyservice-pod (up to 120 s) and record its Ready time
[dry-run] would poll until the target incident(s) are closed (up to 240s)
[dry-run] would watch 120s more for false positives
[dry-run] $ GET /api/v1/export?since=...&until=... -> snapshots/r1-scale-export.json
[dry-run] $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub '--since-time=<injection minus 60s as RFC 3339>' | python3 exp_tool.py transitions --out snapshots/r1-scale-hub-transitions.jsonl
[dry-run] $ python3 exp_tool.py report <run dir>   # -> summary.md, results.json
================ round 2: E2-a service stop: currencyservice [delete] ================
[dry-run] $ kubectl --request-timeout=30s -n online-boutique get deploy currencyservice -o 'jsonpath={.spec.replicas}'
[dry-run] $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
note: target currencyservice, pod currencyservice-pod on node-x, original replicas 1
INJECT at <time>
[dry-run] $ kubectl --request-timeout=30s -n online-boutique delete pod currencyservice-pod --wait=false
[dry-run] would poll the incident trace every 1 s for up to 90s: kinds=availability targets=currencyservice
[dry-run] would keep the fault until 60s after the injection (tick every 30s)
no recovery action in this variant: the system repairs itself
[dry-run] would poll for a Ready Pod other than currencyservice-pod (up to 120 s) and record its Ready time
[dry-run] would poll until the target incident(s) are closed (up to 240s)
[dry-run] would watch 120s more for false positives
[dry-run] $ GET /api/v1/export?since=...&until=... -> snapshots/r2-delete-export.json
[dry-run] $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub '--since-time=<injection minus 60s as RFC 3339>' | python3 exp_tool.py transitions --out snapshots/r2-delete-hub-transitions.jsonl
[dry-run] $ python3 exp_tool.py report <run dir>   # -> summary.md, results.json
[dry-run] done. Nothing was run.
```

### E2-b 응답 없음 — `scripts/exp/e2-hang.sh --dry-run`

```text
================ round 1: E2-b no answer (SIGSTOP): currencyservice [hang] ================
[dry-run] $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
[dry-run] $ ssh node-x -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-pod --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
note: target currencyservice-pod on node-x, container main PID 4242
[dry-run] $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-pod -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
note: pod currencyservice-pod before: Running ready=true restarts=0
INJECT at <time>
[dry-run] $ ssh node-x -- 'sudo -n kill -STOP 4242'
[dry-run] would poll the incident trace every 1 s for up to 90s: kinds=availability targets=currencyservice
[dry-run] would keep the fault until 120s after the injection (tick every 30s)
RECOVER at <time>
[dry-run] $ ssh node-x -- 'sudo -n kill -CONT 4242 2>/dev/null; true'
[dry-run] $ ssh node-x -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-pod --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
[dry-run] would record the Pod's Ready transition time if it left Ready
[dry-run] would poll until the target incident(s) are closed (up to 240s)
[dry-run] would watch 120s more for false positives
[dry-run] $ GET /api/v1/export?since=...&until=... -> snapshots/r1-hang-export.json
[dry-run] $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub '--since-time=<injection minus 60s as RFC 3339>' | python3 exp_tool.py transitions --out snapshots/r1-hang-hub-transitions.jsonl
[dry-run] $ python3 exp_tool.py report <run dir>   # -> summary.md, results.json
[dry-run] done. Nothing was run.
```

### E3 네트워크 지연 (high, control 두 변형) — `scripts/exp/e3-delay.sh --dry-run`

```text
================ round 1: E3 network delay: currencyservice [high] ================
[dry-run] $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
[dry-run] $ ssh node-x -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-pod --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
[dry-run] $ ssh node-x -- 'sudo -n modinfo sch_netem >/dev/null && echo netem-available'
[dry-run] $ GET /api/v1/metrics?target=service:currencyservice&since=15m  -> the WARN threshold of the response chart (python3 exp_tool.py warn-line)
the Hub gave no WARN line; using E3_WARN_LINE_MS=60 ms
note: WARN line 60 ms: high delay 180 ms (>= 3x), control delay 20 ms (~1/3)
note: target currencyservice-pod on node-x, container main PID 4242
INJECT at <time>
[dry-run] $ ssh node-x -- 'sudo -n nsenter -t 4242 -n tc qdisc add dev eth0 root netem delay 180ms'
[dry-run] would poll the incident trace every 1 s for up to 90s: kinds=latency targets=currencyservice
[dry-run] would keep the fault until 180s after the injection (tick every 30s)
RECOVER at <time>
[dry-run] $ ssh node-x -- 'sudo -n nsenter -t 4242 -n tc qdisc del dev eth0 root 2>/dev/null; true'
[dry-run] $ ssh node-x -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-pod --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
[dry-run] $ ssh node-x -- 'sudo -n nsenter -t 4242 -n tc qdisc show dev eth0'
note: qdisc after recovery: qdisc noqueue 0: root refcnt 2
[dry-run] would poll until the target incident(s) are closed (up to 240s)
[dry-run] would watch 120s more for false positives
[dry-run] $ GET /api/v1/export?since=...&until=... -> snapshots/r1-high-export.json
[dry-run] $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub '--since-time=<injection minus 60s as RFC 3339>' | python3 exp_tool.py transitions --out snapshots/r1-high-hub-transitions.jsonl
[dry-run] $ python3 exp_tool.py report <run dir>   # -> summary.md, results.json
================ round 2: E3 network delay: currencyservice [control] ================
[dry-run] $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
[dry-run] $ ssh node-x -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-pod --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
[dry-run] $ ssh node-x -- 'sudo -n modinfo sch_netem >/dev/null && echo netem-available'
note: target currencyservice-pod on node-x, container main PID 4242
INJECT at <time>
[dry-run] $ ssh node-x -- 'sudo -n nsenter -t 4242 -n tc qdisc add dev eth0 root netem delay 20ms'
[dry-run] would poll the incident trace every 1 s for up to 90s: kinds=latency targets=currencyservice
[dry-run] would keep the fault until 180s after the injection (tick every 30s)
RECOVER at <time>
[dry-run] $ ssh node-x -- 'sudo -n nsenter -t 4242 -n tc qdisc del dev eth0 root 2>/dev/null; true'
[dry-run] $ ssh node-x -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-pod --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
[dry-run] $ ssh node-x -- 'sudo -n nsenter -t 4242 -n tc qdisc show dev eth0'
note: qdisc after recovery: qdisc noqueue 0: root refcnt 2
[dry-run] would poll until the target incident(s) are closed (up to 240s)
[dry-run] would watch 120s more for false positives
[dry-run] $ GET /api/v1/export?since=...&until=... -> snapshots/r2-control-export.json
[dry-run] $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub '--since-time=<injection minus 60s as RFC 3339>' | python3 exp_tool.py transitions --out snapshots/r2-control-hub-transitions.jsonl
[dry-run] $ python3 exp_tool.py report <run dir>   # -> summary.md, results.json
[dry-run] done. Nothing was run.
```

### E4 네트워크 차단 — `scripts/exp/e4-block.sh --dry-run`

```text
================ round 1: E4 network block: frontend -> productcatalogservice:3550 [block] ================
[dry-run] $ kubectl --request-timeout=30s -n online-boutique get pods -l app=frontend --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
[dry-run] $ ssh node-x -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=frontend-pod --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
[dry-run] $ kubectl --request-timeout=30s -n online-boutique get svc productcatalogservice -o 'jsonpath={.spec.clusterIP}'
[dry-run] $ kubectl --request-timeout=30s -n online-boutique get pods -l app=productcatalogservice -o 'jsonpath={.items[*].status.podIP}'
[dry-run] $ ssh node-x -- 'sudo -n nsenter -t 4242 -n iptables -S OUTPUT >/dev/null && echo iptables-ok'
note: caller frontend-pod on node-x (PID 4242); blocking 2 address(es) of productcatalogservice on port 3550
INJECT at <time>
[dry-run] $ ssh node-x -- 'for ip in <ip> <ip>; do sudo -n nsenter -t 4242 -n iptables -I OUTPUT 1 -d $ip -p tcp --dport 3550 -m comment --comment k3s-exp-e4 -j DROP || exit 1; done'
[dry-run] would poll the incident trace every 1 s for up to 90s: kinds=dependency targets=frontend
[dry-run] would keep the fault until 180s after the injection (tick every 30s)
RECOVER at <time>
[dry-run] $ ssh node-x -- 'sudo -n nsenter -t 4242 -n iptables -S OUTPUT </dev/null | grep -- '\''k3s-exp-e4'\'' | sed '\''s/^-A /-D /'\'' | while read -r r; do sudo -n nsenter -t 4242 -n iptables $r </dev/null; done; true'
[dry-run] $ ssh node-x -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=frontend-pod --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
[dry-run] would curl the frontend every 1 s until it answers 200 (up to 120 s) and record that time
[dry-run] would poll until the target incident(s) are closed (up to 240s)
[dry-run] would watch 120s more for false positives
[dry-run] $ GET /api/v1/export?since=...&until=... -> snapshots/r1-block-export.json
[dry-run] $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub '--since-time=<injection minus 60s as RFC 3339>' | python3 exp_tool.py transitions --out snapshots/r1-block-hub-transitions.jsonl
[dry-run] $ python3 exp_tool.py report <run dir>   # -> summary.md, results.json
[dry-run] done. Nothing was run.
```

### E5 노드 장애 (`--isolate`로 격리 회차 추가) — `scripts/exp/e5-node.sh --dry-run`

```text
================ round 1: E5 node failure [vmstop] ================
note: Pods on master-1: 
INJECT at <time>
[dry-run] $ utmctl stop --force master-1
[dry-run] would poll the incident trace every 1 s for up to 90s: kinds=node targets=master-1
[dry-run] would keep the fault until 180s after the injection (tick every 30s)
RECOVER at <time>
[dry-run] $ utmctl status master-1
[dry-run] $ utmctl start master-1
[dry-run] would wait for node Ready and for the Agent's heartbeat to be received again, then re-check etcd and the clocks
[dry-run] would poll until the target incident(s) are closed (up to 420s)
[dry-run] would watch 120s more for false positives
[dry-run] $ GET /api/v1/export?since=...&until=... -> snapshots/r1-vmstop-export.json
[dry-run] $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub '--since-time=<injection minus 60s as RFC 3339>' | python3 exp_tool.py transitions --out snapshots/r1-vmstop-hub-transitions.jsonl
[dry-run] $ python3 exp_tool.py report <run dir>   # -> summary.md, results.json
================ round 2: E5 node failure [isolate] ================
note: Pods on master-1: 
[dry-run] $ kubectl --request-timeout=30s -n observer-system get pods -l app.kubernetes.io/component=hub -o 'jsonpath={.items[0].status.podIP}'
INJECT at <time>
[dry-run] $ ssh master-1 -- 'for ch in FORWARD OUTPUT; do sudo -n iptables -I $ch 1 -d <ip> -j DROP -m comment --comment k3s-exp-e5 || exit 1; done'
[dry-run] would poll the incident trace every 1 s for up to 90s: kinds=node targets=master-1
[dry-run] would keep the fault until 180s after the injection (tick every 30s)
RECOVER at <time>
[dry-run] $ ssh master-1 -- 'for ch in FORWARD OUTPUT; do sudo -n iptables -S $ch </dev/null | grep -- '\''k3s-exp-e5'\'' | sed '\''s/^-A /-D /'\'' | while read -r r; do sudo -n iptables $r </dev/null; done; done; true'
[dry-run] would wait for node Ready and for the Agent's heartbeat to be received again, then re-check etcd and the clocks
[dry-run] would poll until the target incident(s) are closed (up to 420s)
[dry-run] would watch 120s more for false positives
[dry-run] $ GET /api/v1/export?since=...&until=... -> snapshots/r2-isolate-export.json
[dry-run] $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub '--since-time=<injection minus 60s as RFC 3339>' | python3 exp_tool.py transitions --out snapshots/r2-isolate-hub-transitions.jsonl
[dry-run] $ python3 exp_tool.py report <run dir>   # -> summary.md, results.json
[dry-run] done. Nothing was run.
```

## 5. 사람 결정과 처음 실행할 때 확인할 것

### 사람이 정한 것 (TASK-018, 2026-11-28)

1. **E4는 frontend Pod netns의 iptables DROP**이다. NetworkPolicy는 기존 ESTABLISHED gRPC 연결을 끊지 못해 `rollout restart`가 필요하고, 그 재시작이 별도 장애로 섞여 측정을 오염시킨다. 노드에서 `iptables`/`nsenter`가 안 되면 `PROCEDURES.md` 8절의 기존 NetworkPolicy 방식으로 대체한다.
2. E2·E3 대상은 `currencyservice`(홈 화면 업무 호출로 frontend까지 영향이 전파된다), E1은 `recommendationservice`다. frontend 의존 구간 장애는 "연관 표시"로 분류한다.
3. 결과 위치는 `docs/experiments/<E#>/runs/<UTC시각>/`다.
4. 실험 번호: `e2-stop.sh`=E2-a(scale·delete), `e2-hang.sh`=E2-b다. `PROCEDURES.md`·INDEX의 옛 표기(E2-b 지속 중단, E2-c 먹통)와 다르다. 표는 사람이 정리한다.

### 스크립트가 해석한 것 (다르면 알려 달라)

- **E1 CPU 기준 점검.** 엔진 규칙은 "컨테이너 CPU / limit ≥ 80%, 연속 3샘플"(ADR-006 D5)이다. 스크립트는 주입 전에 limit이 있는지, 보이는 코어 수로 80%를 채울 수 있는지 확인하고 안 맞으면 **아무것도 주입하지 않고** 멈춘다. recommendationservice의 limit은 200m(baseline §2.3)이라 코어 3개 루프는 cgroup 쿼터에 막혀 100%에 가깝게 나온다고 예상한다. 실측으로 확인한다.
- **E3의 "응답 시간 WARN 기준"**을 지연 WARN 판정선(기준선×3이면서 +50ms)으로 읽었다. 다른 값이면 `E3_DELAY_HIGH_MS`로 지정한다.

### 처음 실행할 때 확인할 것 (이 환경에서 검증하지 못한 가정 5개)

각 줄: **무엇을 보면 되는가**(첫 실행 때 확인할 출력) / **실패하면 무엇이 보이는가**.

| # | 가정 | 첫 실행 때 확인할 출력 | 실패하면 보일 메시지 |
|---|---|---|---|
| 1 | `crictl ps --label io.kubernetes.pod.name=...`로 컨테이너를 찾고 `crictl inspect --template '{{.info.pid}}'`가 PID를 준다 (E2-b·E3·E4) | `note: target <pod> on <node>, container main PID <숫자>` (E3·E4는 `caller ... (PID <숫자>)`). 같은 숫자를 노드에서 `ps -p <숫자>`로 볼 수 있다 | `ERROR: could not read the container PID of <pod> on <node> (got: '')`. 잔여물 점검의 Pod 이름 템플릿(`index .status.labels`)이 안 되면 preflight의 `leftover NETEM:`·`IPTABLES:` 뒤에 Pod 이름 대신 컨테이너 ID가 나온다(점검 자체는 계속된다) |
| 2 | 노드에 `iptables`가 있고 `nsenter -t <PID> -n`으로 Pod netns에서 동작한다 (E4) | 로그에 `ssh <node> -- '... iptables -S OUTPUT >/dev/null && echo iptables-ok'`가 있고 `note: caller ... blocking 2 address(es) ...`가 이어진다 | `ERROR: iptables does not work inside the Pod namespace on <node>. Report to Design; nothing was injected.` → 8절의 NetworkPolicy 방식으로 대체 |
| 3 | recommendationservice 이미지에서 `kubectl exec ... python3`이 되고 CPU 규칙을 채울 수 있다 (E1) | `note: target <pod> on <node>. CPU rule check ok: limit 200m, rule 80% = 160m, load = 3 loop(s) ...` 그리고 첫 tick의 `note: load processes started inside <pod> ...: <PID들>`, 30초 뒤 `note: kubectl top at 30s: ...` | `ERROR: python3 is not usable in <pod> (got ''). Pick another E1_TARGET ...` 또는 `ERROR: <svc> has no CPU limit ...` 또는 `ERROR: limit ... needs ...m to reach the 80% rule ...`(모두 주입 전에 멈춘다) |
| 4 | `utmctl stop --force`가 VM을 끄고 `utmctl status <VM>`이 `started`/`stopped`를 출력한다 (E5) | preflight의 `ok    VM <vm> is started`, 복구 단계의 `utmctl start`와 `note: etcd check after recovery: nodes Ready=3/3 ...` | `FAIL  utmctl is not on PATH (set UTMCTL)` 또는 `FAIL  VM <vm> is not started ('<출력>')`(출력 형식이 다르면 여기서 드러난다). 정지 실패는 `WARNING: the injection command failed (rc=N); recovering` + `ERROR: injection failed`. `UTM_STOP_FLAGS`를 바꾼다 |
| 5 | Hub 이벤트의 `to` 값이 `down`·`warn`·`unreachable`이다 | `snapshots/r1-*-export.json`의 `events[]`에 `incident_id`와 `to`가 있고, `summary.md`의 "확정(down·warn·unreachable)" 행이 `(Hub event)`로 끝난다 | 행이 `(script first seen)`으로 끝난다(이벤트에서 확정 시각을 못 찾아 스크립트가 처음 본 시각으로 대신한 것. 확정 지연이 최대 1초 늦다). `recovery_evidence`의 모양은 가정하지 않고 JSON을 그대로 적는다 |

그 밖의 확인: E4는 Pod에서 나가는 패킷만 막으므로 Agent의 Probe(Agent netns 출발)는 영향이 없고 productcatalogservice는 UP으로 남아야 한다(DOWN이면 "금지 항목 위반(오탐)"으로 표에 나온다). 노드 VM이 꺼지면 ssh ControlMaster 소켓이 남을 수 있는데, 다음 회차 전에 노드가 응답하는지는 preflight가 본다.

### 알려진 한계

- 탐지 시각은 Hub 시계, 주입 시각은 Mac 시계다. preflight가 둘의 차이(≤1초)를 확인하고 회차 시작 때의 값을 `summary.md`에 적는다. 그래도 최대 그만큼의 오차가 지연에 들어간다.
- "스크립트가 처음 본 시각"은 1초 간격 폴링이라 최대 1초 늦다. 엔진의 판정 시각은 `opened_at`이다.
- 노드 정지(E5)는 `kubectl`·SSH 연결이 대상 노드에 의존하면 복구할 수 없다. 그래서 대상 노드를 거치지 않는 kubeconfig를 요구한다.
- `exp_tool.py watch`는 `/incidents?since=` 응답이 한도(`MaxIncidents`)에서 잘리면 일부를 놓칠 수 있다. 실험 중 열리는 장애 수는 그보다 훨씬 적다.
