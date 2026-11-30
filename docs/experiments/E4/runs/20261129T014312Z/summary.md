# 실험 결과 — e4-block

- 시작: 2026-11-29T01:43:12Z UTC
- 회차 수: 2 (반복 2)
- 시각은 모두 UTC. 탐지 지연 = Hub `opened_at` − 주입 직전 시각(Mac 시계), 복구 지연 = `closed_at` − 복구 조치 직전 시각.
- 오탐 판정 창: 주입 − 60s \~ 복구 + 120s. 대상과 무관한 장애만 "오탐 후보", 대상 서비스·의존 구간 표시는 "연관 표시".
- 오탐 후보는 후보일 뿐이다. 판정은 사람이 한다.

## 결과 표

| 회차 | 변형 | 주입 시각 | 탐지 시각(opened_at) | 탐지 지연 | 심각도·원인·근거 | 복구 조치 시각 | 복구 탐지 시각 | 복구 지연 | 오탐 후보 | 미탐 여부 |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | block | 01:43:20.182Z | 01:43:32.542Z | 12.4s | warn · dependency_suspected · ADR-006 D3 의존 구간 장애 의심; 실측 business call failing at 2 points; 기준 health ok at 2+ points and business call failing 2 consecutive at 2+ points | 01:46:20.223Z | 01:46:27.542Z | 7.3s (독립 복구 신호 대비 6.2s) | 0 | 아니오 |
| 2 | block | 01:48:37.961Z | 01:48:52.542Z | 14.6s | warn · dependency_suspected · ADR-006 D3 의존 구간 장애 의심; 실측 business call failing at 3 points; 기준 health ok at 2+ points and business call failing 2 consecutive at 2+ points | 01:51:38.735Z | 01:51:43.542Z | 4.8s (독립 복구 신호 대비 3.8s) | 0 | 아니오 |

## 탐지 지연 집계 (회차 사이 최소·평균·최대)

| 변형 | 회차 | 탐지 지연 최소 | 평균 | 최대 | 확정 지연 평균 | 복구 지연 평균 | 미탐·미확정 | 오탐 후보 합계 |
|---|---|---|---|---|---|---|---|---|
| block | 2 | 12.4s | 13.5s | 14.6s | 13.5s | 6.1s | 0 | 0 |

## 회차별 상세

### 회차 1 — block

- 메모: iptables DROP in the frontend Pod namespace to productcatalogservice:3550; productcatalogservice must stay UP
- 기대: 탐지됨; 대상 종류 `dependency`, 대상 `frontend`
- Hub 시계 − Mac 시계: +51 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-29T01:43:20.182Z / 직후 2026-11-29T01:43:20.329Z (UTC)
- 복구 조치: 직전 2026-11-29T01:46:20.223Z / 직후 2026-11-29T01:46:21.030Z (UTC)
- 독립 복구 신호(frontend GET / answers 200): 2026-11-29T01:46:21.310Z
- 오탐 판정 창: 2026-11-29T01:42:20.182Z \~ 2026-11-29T01:48:28.305Z

**대상 장애 inc-a78207df-000020** (kind=dependency target=frontend)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-29T01:43:32.542Z |
| 엔진 판정 opened_at | 2026-11-29T01:43:32.542Z |
| 확정(down·warn·unreachable) | 2026-11-29T01:43:32.542Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-29T01:43:32.597Z |
| 첫 정상 recovered_at | 2026-11-29T01:46:26.542Z |
| 닫힘 closed_at | 2026-11-29T01:46:27.542Z |

상태 전이:

- 01:43:32.542Z `Hub` incident_opened  → warn dependency_suspected
- 01:43:32.597Z `script` seen severity=warn class=dependency_suspected open
- 01:46:27.542Z `Hub` incident_closed warn → closed dependency_suspected
- 01:46:27.563Z `script` seen severity=warn class=dependency_suspected closed

**Hub 로그의 전이 근거** (`incident transition`)

전이 근거 로그 없음 (이 회차의 Hub 로그를 저장하지 못했거나 이미지에 전이 로그가 없다)

**개시 근거(evidence)**

- rule: ADR-006 D3 의존 구간 장애 의심
- threshold: health ok at 2+ points and business call failing 2 consecutive at 2+ points
- actual: business call failing at 2 points
- note: related services (candidates): adservice, cartservice, currencyservice, productcatalogservice, redis-cart
- result_at: 2026-11-29T01:43:32.542657267Z
- k8s: pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b; ready backends 1 of 1; pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b469f87-baee-4594-959f-e44229139f0a; ready backends 1 of 1; pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=2 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd; ready backends 1 of 1; pod online-boutique/productcatalogservice-68666c695-k2m42 node=master-3 ready=true restarts=0 uid=053420d8-8c9a-45a1-a945-9aaf62d7009d; ready backends 1 of 1; pod online-boutique/redis-cart-7986bc78df-8gpj4 node=master-2 ready=true restarts=0 uid=d0c5272b-f0eb-4d61-ab45-dc7478e9b07e; ready backends 1 of 1
- point master-1: business timeout streak=0 value_ms=21.383457 at=2026-11-29T01:43:32.542657267Z
- point master-2: business timeout streak=0 value_ms=28.436141 at=2026-11-29T01:43:32.542657267Z
- point master-3: business timeout streak=0 value_ms=76.210053 at=2026-11-29T01:43:31.542412648Z

```json
{
  "actual": "business call failing at 2 points",
  "k8s": [
    "pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b",
    "ready backends 1 of 1",
    "pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b469f87-baee-4594-959f-e44229139f0a",
    "ready backends 1 of 1",
    "pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=2 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd",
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
      "at": "2026-11-29T01:43:32.542657267Z",
      "outcome": "business timeout",
      "streak": 0,
      "value_ms": 21.383457
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:43:32.542657267Z",
      "outcome": "business timeout",
      "streak": 0,
      "value_ms": 28.436141
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:43:31.542412648Z",
      "outcome": "business timeout",
      "streak": 0,
      "value_ms": 76.210053
    }
  ],
  "result_at": "2026-11-29T01:43:32.542657267Z",
  "rule": "ADR-006 D3 의존 구간 장애 의심",
  "threshold": "health ok at 2+ points and business call failing 2 consecutive at 2+ points"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D3 의존 구간 장애 의심
- threshold: health ok at 2+ points and business call failing 2 consecutive at 2+ points
- actual: business call failing at 0 points
- note: related services (candidates): adservice, cartservice, currencyservice, productcatalogservice, redis-cart
- result_at: 2026-11-29T01:46:27.542564755Z
- k8s: pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b; ready backends 1 of 1; pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b469f87-baee-4594-959f-e44229139f0a; ready backends 1 of 1; pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=2 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd; ready backends 1 of 1; pod online-boutique/productcatalogservice-68666c695-k2m42 node=master-3 ready=true restarts=0 uid=053420d8-8c9a-45a1-a945-9aaf62d7009d; ready backends 1 of 1; pod online-boutique/redis-cart-7986bc78df-8gpj4 node=master-2 ready=true restarts=0 uid=d0c5272b-f0eb-4d61-ab45-dc7478e9b07e; ready backends 1 of 1
- point master-1: business ok streak=0 value_ms=28.851711 at=2026-11-29T01:46:27.542564755Z
- point master-2: business ok streak=0 value_ms=27.182017 at=2026-11-29T01:46:27.542564755Z
- point master-3: business ok streak=0 value_ms=22.912333 at=2026-11-29T01:46:26.542785027Z

```json
{
  "actual": "business call failing at 0 points",
  "k8s": [
    "pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b",
    "ready backends 1 of 1",
    "pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b469f87-baee-4594-959f-e44229139f0a",
    "ready backends 1 of 1",
    "pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=2 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd",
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
      "at": "2026-11-29T01:46:27.542564755Z",
      "outcome": "business ok",
      "streak": 0,
      "value_ms": 28.851711
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:46:27.542564755Z",
      "outcome": "business ok",
      "streak": 0,
      "value_ms": 27.182017
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:46:26.542785027Z",
      "outcome": "business ok",
      "streak": 0,
      "value_ms": 22.912333
    }
  ],
  "result_at": "2026-11-29T01:46:27.542564755Z",
  "rule": "ADR-006 D3 의존 구간 장애 의심",
  "threshold": "health ok at 2+ points and business call failing 2 consecutive at 2+ points"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 없음

**금지 항목 위반(오탐)**: 없음

### 회차 2 — block

- 메모: iptables DROP in the frontend Pod namespace to productcatalogservice:3550; productcatalogservice must stay UP
- 기대: 탐지됨; 대상 종류 `dependency`, 대상 `frontend`
- Hub 시계 − Mac 시계: +55 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-29T01:48:37.961Z / 직후 2026-11-29T01:48:38.097Z (UTC)
- 복구 조치: 직전 2026-11-29T01:51:38.735Z / 직후 2026-11-29T01:51:39.436Z (UTC)
- 독립 복구 신호(frontend GET / answers 200): 2026-11-29T01:51:39.725Z
- 오탐 판정 창: 2026-11-29T01:47:37.961Z \~ 2026-11-29T01:53:44.548Z

**대상 장애 inc-a78207df-000021** (kind=dependency target=frontend)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-29T01:48:52.542Z |
| 엔진 판정 opened_at | 2026-11-29T01:48:52.542Z |
| 확정(down·warn·unreachable) | 2026-11-29T01:48:52.542Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-29T01:48:52.497Z |
| 첫 정상 recovered_at | 2026-11-29T01:51:42.543Z |
| 닫힘 closed_at | 2026-11-29T01:51:43.542Z |

상태 전이:

- 01:48:52.497Z `script` seen severity=warn class=dependency_suspected open
- 01:48:52.542Z `Hub` incident_opened  → warn dependency_suspected
- 01:51:43.542Z `Hub` incident_closed warn → closed dependency_suspected
- 01:51:44.112Z `script` seen severity=warn class=dependency_suspected closed

**Hub 로그의 전이 근거** (`incident transition`)

전이 근거 로그 없음 (이 회차의 Hub 로그를 저장하지 못했거나 이미지에 전이 로그가 없다)

**개시 근거(evidence)**

- rule: ADR-006 D3 의존 구간 장애 의심
- threshold: health ok at 2+ points and business call failing 2 consecutive at 2+ points
- actual: business call failing at 3 points
- note: related services (candidates): adservice, cartservice, currencyservice, productcatalogservice, redis-cart
- result_at: 2026-11-29T01:48:52.542688633Z
- k8s: pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b; ready backends 1 of 1; pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b469f87-baee-4594-959f-e44229139f0a; ready backends 1 of 1; pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=2 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd; ready backends 1 of 1; pod online-boutique/productcatalogservice-68666c695-k2m42 node=master-3 ready=true restarts=0 uid=053420d8-8c9a-45a1-a945-9aaf62d7009d; ready backends 1 of 1; pod online-boutique/redis-cart-7986bc78df-8gpj4 node=master-2 ready=true restarts=0 uid=d0c5272b-f0eb-4d61-ab45-dc7478e9b07e; ready backends 1 of 1
- point master-1: business timeout streak=0 value_ms=24.622538 at=2026-11-29T01:48:52.542688633Z
- point master-2: business timeout streak=0 value_ms=17.38433 at=2026-11-29T01:48:52.542688633Z
- point master-3: business timeout streak=0 value_ms=79.701968 at=2026-11-29T01:48:51.542166592Z

```json
{
  "actual": "business call failing at 3 points",
  "k8s": [
    "pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b",
    "ready backends 1 of 1",
    "pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b469f87-baee-4594-959f-e44229139f0a",
    "ready backends 1 of 1",
    "pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=2 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd",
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
      "at": "2026-11-29T01:48:52.542688633Z",
      "outcome": "business timeout",
      "streak": 0,
      "value_ms": 24.622538
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:48:52.542688633Z",
      "outcome": "business timeout",
      "streak": 0,
      "value_ms": 17.38433
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:48:51.542166592Z",
      "outcome": "business timeout",
      "streak": 0,
      "value_ms": 79.701968
    }
  ],
  "result_at": "2026-11-29T01:48:52.542688633Z",
  "rule": "ADR-006 D3 의존 구간 장애 의심",
  "threshold": "health ok at 2+ points and business call failing 2 consecutive at 2+ points"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D3 의존 구간 장애 의심
- threshold: health ok at 2+ points and business call failing 2 consecutive at 2+ points
- actual: business call failing at 1 points
- note: related services (candidates): adservice, cartservice, currencyservice, productcatalogservice, redis-cart
- result_at: 2026-11-29T01:51:42.543016034Z
- k8s: pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b; ready backends 1 of 1; pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b469f87-baee-4594-959f-e44229139f0a; ready backends 1 of 1; pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=2 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd; ready backends 1 of 1; pod online-boutique/productcatalogservice-68666c695-k2m42 node=master-3 ready=true restarts=0 uid=053420d8-8c9a-45a1-a945-9aaf62d7009d; ready backends 1 of 1; pod online-boutique/redis-cart-7986bc78df-8gpj4 node=master-2 ready=true restarts=0 uid=d0c5272b-f0eb-4d61-ab45-dc7478e9b07e; ready backends 1 of 1
- point master-1: business http_status streak=0 value_ms=24.622538 at=2026-11-29T01:51:42.543016034Z
- point master-2: business ok streak=0 value_ms=25.186689 at=2026-11-29T01:51:42.543016034Z
- point master-3: business ok streak=0 value_ms=80.029312 at=2026-11-29T01:51:41.542525398Z

```json
{
  "actual": "business call failing at 1 points",
  "k8s": [
    "pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b",
    "ready backends 1 of 1",
    "pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b469f87-baee-4594-959f-e44229139f0a",
    "ready backends 1 of 1",
    "pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=2 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd",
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
      "at": "2026-11-29T01:51:42.543016034Z",
      "outcome": "business http_status",
      "streak": 0,
      "value_ms": 24.622538
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:51:42.543016034Z",
      "outcome": "business ok",
      "streak": 0,
      "value_ms": 25.186689
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:51:41.542525398Z",
      "outcome": "business ok",
      "streak": 0,
      "value_ms": 80.029312
    }
  ],
  "result_at": "2026-11-29T01:51:42.543016034Z",
  "rule": "ADR-006 D3 의존 구간 장애 의심",
  "threshold": "health ok at 2+ points and business call failing 2 consecutive at 2+ points"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 없음

**금지 항목 위반(오탐)**: 없음

## 사용한 명령어 (실제 실행 전문, IP는 `<ip>`, 노드는 이름으로 표기)

```text
2026-11-29T01:43:12.861Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-29T01:43:12.959Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-29T01:43:13.120Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-29T01:43:13.218Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-29T01:43:13.303Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-29T01:43:13.588Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:43:13.713Z $ ssh master-1 -- 'sudo -n true 2>/dev/null || { echo NO_SUDO; exit 0; }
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
2026-11-29T01:43:16.825Z $ ssh master-2 -- <the same residue check script as above>
2026-11-29T01:43:17.511Z $ ssh master-3 -- <the same residue check script as above>
2026-11-29T01:43:18.557Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-29T01:43:18.661Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-29T01:43:18.913Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-block-baseline-*.json
2026-11-29T01:43:19.152Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-block-baseline-pods.txt
2026-11-29T01:43:19.250Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=frontend --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-29T01:43:19.337Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=frontend-64779c878-6zgrw --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-29T01:43:19.847Z $ kubectl --request-timeout=30s -n online-boutique get svc productcatalogservice -o 'jsonpath={.spec.clusterIP}'
2026-11-29T01:43:19.936Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=productcatalogservice -o 'jsonpath={.items[*].status.podIP}'
2026-11-29T01:43:20.027Z $ ssh master-1 -- 'sudo -n nsenter -t 2243 -n iptables -S OUTPUT >/dev/null && echo iptables-ok'
2026-11-29T01:43:20.230Z $ ssh master-1 -- 'for ip in <ip> <ip>; do sudo -n nsenter -t 2243 -n iptables -I OUTPUT 1 -d $ip -p tcp --dport 3550 -m comment --comment k3s-exp-e4 -j DROP || exit 1; done'
2026-11-29T01:43:33.074Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-block-detect-*.json
2026-11-29T01:43:33.336Z $ ssh master-1 -- 'sudo -n nsenter -t 2243 -n iptables -S OUTPUT | grep -c k3s-exp-e4'
2026-11-29T01:43:33.447Z $ curl -s -o /dev/null -m 8 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:44:34.103Z $ ssh master-1 -- 'sudo -n nsenter -t 2243 -n iptables -S OUTPUT | grep -c k3s-exp-e4'
2026-11-29T01:44:34.239Z $ curl -s -o /dev/null -m 8 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:45:03.215Z $ ssh master-1 -- 'sudo -n nsenter -t 2243 -n iptables -S OUTPUT | grep -c k3s-exp-e4'
2026-11-29T01:45:03.306Z $ curl -s -o /dev/null -m 8 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:45:33.316Z $ ssh master-1 -- 'sudo -n nsenter -t 2243 -n iptables -S OUTPUT | grep -c k3s-exp-e4'
2026-11-29T01:45:33.457Z $ curl -s -o /dev/null -m 8 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:46:03.512Z $ ssh master-1 -- 'sudo -n nsenter -t 2243 -n iptables -S OUTPUT | grep -c k3s-exp-e4'
2026-11-29T01:46:03.603Z $ curl -s -o /dev/null -m 8 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:46:20.277Z $ ssh master-1 -- 'sudo -n nsenter -t 2243 -n iptables -S OUTPUT </dev/null | grep -- '\''k3s-exp-e4'\'' | sed '\''s/^-A /-D /'\'' | while read -r r; do sudo -n nsenter -t 2243 -n iptables $r </dev/null; done; true'
2026-11-29T01:46:20.425Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=frontend-64779c878-6zgrw --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-29T01:46:28.410Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-block-recovered-*.json
2026-11-29T01:46:28.659Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-block-recovered-pods.txt
2026-11-29T01:48:29.686Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-29T01:42:20.182Z | python3 exp_tool.py transitions --out snapshots/r1-block-hub-transitions.jsonl
2026-11-29T01:48:30.234Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-29T01:48:30.327Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-29T01:48:30.499Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-29T01:48:30.599Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-29T01:48:30.682Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-29T01:48:30.943Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:48:31.131Z $ ssh master-1 -- <the same residue check script as above>
2026-11-29T01:48:34.437Z $ ssh master-2 -- <the same residue check script as above>
2026-11-29T01:48:35.107Z $ ssh master-3 -- <the same residue check script as above>
2026-11-29T01:48:36.160Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-29T01:48:36.269Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-29T01:48:36.526Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-block-baseline-*.json
2026-11-29T01:48:36.762Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r2-block-baseline-pods.txt
2026-11-29T01:48:36.859Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=frontend --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-29T01:48:36.943Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=frontend-64779c878-6zgrw --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-29T01:48:37.601Z $ kubectl --request-timeout=30s -n online-boutique get svc productcatalogservice -o 'jsonpath={.spec.clusterIP}'
2026-11-29T01:48:37.698Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=productcatalogservice -o 'jsonpath={.items[*].status.podIP}'
2026-11-29T01:48:37.799Z $ ssh master-1 -- 'sudo -n nsenter -t 2243 -n iptables -S OUTPUT >/dev/null && echo iptables-ok'
2026-11-29T01:48:38.012Z $ ssh master-1 -- 'for ip in <ip> <ip>; do sudo -n nsenter -t 2243 -n iptables -I OUTPUT 1 -d $ip -p tcp --dport 3550 -m comment --comment k3s-exp-e4 -j DROP || exit 1; done'
2026-11-29T01:48:53.030Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-block-detect-*.json
2026-11-29T01:48:53.312Z $ ssh master-1 -- 'sudo -n nsenter -t 2243 -n iptables -S OUTPUT | grep -c k3s-exp-e4'
2026-11-29T01:48:53.402Z $ curl -s -o /dev/null -m 8 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:49:53.107Z $ ssh master-1 -- 'sudo -n nsenter -t 2243 -n iptables -S OUTPUT | grep -c k3s-exp-e4'
2026-11-29T01:49:53.228Z $ curl -s -o /dev/null -m 8 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:50:23.138Z $ ssh master-1 -- 'sudo -n nsenter -t 2243 -n iptables -S OUTPUT | grep -c k3s-exp-e4'
2026-11-29T01:50:23.241Z $ curl -s -o /dev/null -m 8 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:50:53.106Z $ ssh master-1 -- 'sudo -n nsenter -t 2243 -n iptables -S OUTPUT | grep -c k3s-exp-e4'
2026-11-29T01:50:53.197Z $ curl -s -o /dev/null -m 8 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:51:23.062Z $ ssh master-1 -- 'sudo -n nsenter -t 2243 -n iptables -S OUTPUT | grep -c k3s-exp-e4'
2026-11-29T01:51:23.163Z $ curl -s -o /dev/null -m 8 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:51:38.792Z $ ssh master-1 -- 'sudo -n nsenter -t 2243 -n iptables -S OUTPUT </dev/null | grep -- '\''k3s-exp-e4'\'' | sed '\''s/^-A /-D /'\'' | while read -r r; do sudo -n nsenter -t 2243 -n iptables $r </dev/null; done; true'
2026-11-29T01:51:38.963Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=frontend-64779c878-6zgrw --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-29T01:51:44.654Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-block-recovered-*.json
2026-11-29T01:51:44.891Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r2-block-recovered-pods.txt
2026-11-29T01:53:46.036Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-29T01:47:37.961Z | python3 exp_tool.py transitions --out snapshots/r2-block-hub-transitions.jsonl
```

## 파일

- `events.jsonl`: 모든 이벤트(UTC ms)
- `incident-trace.jsonl`: 1초 간격 /incidents 관찰에서 변화가 있던 기록
- `snapshots/`: 36개 (r1-block-baseline-incidents.json, r1-block-baseline-nodes.json, r1-block-baseline-pods.txt, r1-block-baseline-services.json, r1-block-baseline-summary.json, r1-block-baseline-topology.json ...)

