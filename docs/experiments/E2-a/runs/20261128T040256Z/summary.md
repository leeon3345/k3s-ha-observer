# 실험 결과 — e2-stop

- 시작: 2026-11-28T04:02:56Z UTC
- 회차 수: 2 (반복 1)
- 시각은 모두 UTC. 탐지 지연 = Hub `opened_at` − 주입 직전 시각(Mac 시계), 복구 지연 = `closed_at` − 복구 조치 직전 시각.
- 오탐 판정 창: 주입 − 60s \~ 복구 + 120s. 대상과 무관한 장애만 "오탐 후보", 대상 서비스·의존 구간 표시는 "연관 표시".
- 오탐 후보는 후보일 뿐이다. 판정은 사람이 한다.

## 결과 표

| 회차 | 변형 | 주입 시각 | 탐지 시각(opened_at) | 탐지 지연 | 심각도·원인·근거 | 복구 조치 시각 | 복구 탐지 시각 | 복구 지연 | 오탐 후보 | 미탐 여부 |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | scale | 04:03:02.576Z | 04:03:13.927Z | 11.4s (확정 +14.3s) | warn · short_restart · ADR-006 D2 Suspected; 실측 1 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% | 04:05:03.258Z | 04:06:19.927Z | 76.7s (독립 복구 신호 대비 53.9s) | 0 + 연관 1 | 아니오 |
| 2 | delete | 04:08:28.751Z | 04:08:36.927Z | 8.2s | down · short_restart · ADR-006 D2 단기 재시작; 실측 0 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% | (조치 없음: 자동 복구) | 04:08:48.927Z | 20.2s (독립 복구 신호 대비 8.9s) | 0 | 아니오 |

## 탐지 지연 집계 (회차 사이 최소·평균·최대)

| 변형 | 회차 | 탐지 지연 최소 | 평균 | 최대 | 확정 지연 평균 | 복구 지연 평균 | 미탐·미확정 | 오탐 후보 합계 |
|---|---|---|---|---|---|---|---|---|
| scale | 1 | 11.4s | 11.4s | 11.4s | 14.3s | 76.7s | 0 | 0 |
| delete | 1 | 8.2s | 8.2s | 8.2s | 8.2s | 20.2s | 0 | 0 |

## 회차별 상세

### 회차 1 — scale

- 메모: replicas 1 -> 0 for 120s, then back
- 기대: 탐지됨; 대상 종류 `availability`, 대상 `currencyservice`
- Hub 시계 − Mac 시계: -7 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-28T04:03:02.576Z / 직후 2026-11-28T04:03:02.748Z (UTC)
- 복구 조치: 직전 2026-11-28T04:05:03.258Z / 직후 2026-11-28T04:05:03.490Z (UTC)
- 독립 복구 신호(new Pod Ready): 2026-11-28T04:05:26.000Z
- 오탐 판정 창: 2026-11-28T04:02:02.576Z \~ 2026-11-28T04:08:21.495Z

**대상 장애 inc-d251222a-000005** (kind=availability target=currencyservice)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-28T04:03:13.927Z |
| 엔진 판정 opened_at | 2026-11-28T04:03:13.927Z |
| 확정(down·warn·unreachable) | 2026-11-28T04:03:16.926Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-28T04:03:14.396Z |
| 첫 정상 recovered_at | 2026-11-28T04:05:27.927Z |
| 닫힘 closed_at | 2026-11-28T04:06:19.927Z |

상태 전이:

- 04:03:13.927Z `Hub` incident_opened  → suspected path_suspected:process_stopped_or_no_backend
- 04:03:13.927Z `Hub` incident_updated  → suspected path_suspected:process_stopped_or_no_backend
- 04:03:14.396Z `script` seen severity=suspected class=path_suspected:process_stopped_or_no_backend open
- 04:03:16.926Z `Hub` incident_updated  → down process_stopped_or_no_backend
- 04:03:17.815Z `script` seen severity=down class=process_stopped_or_no_backend open
- 04:05:28.927Z `Hub` incident_updated  → suspected path_suspected:process_stopped_or_no_backend
- 04:05:29.709Z `script` seen severity=suspected class=path_suspected:process_stopped_or_no_backend open
- 04:05:31.926Z `Hub` incident_updated  → down short_restart
- 04:05:31.984Z `script` seen severity=down class=short_restart open
- 04:05:36.927Z `Hub` incident_updated  → warn short_restart
- 04:05:37.662Z `script` seen severity=warn class=short_restart open
- 04:06:19.927Z `Hub` incident_closed warn → closed short_restart
- 04:06:20.872Z `script` seen severity=warn class=short_restart closed

**Hub 로그의 전이 근거** (`incident transition`)

| 시각(UTC) | from → to | 근거 |
|---|---|---|
| 04:03:16.926Z | suspected → down | ADR-006 D2 DOWN; 실측 2 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |
| 04:05:28.927Z | down → suspected | ADR-006 D2 Suspected; 실측 1 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |
| 04:05:31.926Z | suspected → down | ADR-006 D2 단기 재시작; 실측 0 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |
| 04:05:36.927Z | down → warn | ADR-006 D4-1 오류율 WARN; 실측 0 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |

**전이 근거 전문 suspected → down (04:03:16.926Z)**

- rule: ADR-006 D2 DOWN
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 2 of 3 points failing
- result_at: 2026-11-28T04:03:16.926695641Z
- point master-1: refused (error rate 15% of 13) streak=2 value_ms=None at=2026-11-28T04:03:16.926695641Z
- point master-2: refused (error rate 17% of 12) streak=2 value_ms=None at=2026-11-28T04:03:13.927992064Z
- point master-3: refused (error rate 8% of 12) streak=0 value_ms=None at=2026-11-28T04:03:12.926698647Z

```json
{
  "actual": "2 of 3 points failing",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:03:16.926695641Z",
      "outcome": "refused (error rate 15% of 13)",
      "streak": 2
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:03:13.927992064Z",
      "outcome": "refused (error rate 17% of 12)",
      "streak": 2
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:03:12.926698647Z",
      "outcome": "refused (error rate 8% of 12)",
      "streak": 0
    }
  ],
  "result_at": "2026-11-28T04:03:16.926695641Z",
  "rule": "ADR-006 D2 DOWN",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**전이 근거 전문 down → suspected (04:05:28.927Z)**

- rule: ADR-006 D2 Suspected
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 1 of 3 points failing
- result_at: 2026-11-28T04:05:28.927552244Z
- k8s: pod online-boutique/currencyservice-8c86f946c-qpzcv node=master-2 ready=true restarts=0 uid=8e37fa3e-b96d-4c70-9e3e-a759785e278d; ready backends 1 of 1
- point master-1: refused (error rate 100% of 12) streak=28 value_ms=None at=2026-11-28T04:05:26.92660565Z
- point master-2: ok (error rate 92% of 12) streak=1 value_ms=None at=2026-11-28T04:05:28.927552244Z
- point master-3: ok (error rate 92% of 12) streak=1 value_ms=None at=2026-11-28T04:05:27.927047676Z

```json
{
  "actual": "1 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-qpzcv node=master-2 ready=true restarts=0 uid=8e37fa3e-b96d-4c70-9e3e-a759785e278d",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:05:26.92660565Z",
      "outcome": "refused (error rate 100% of 12)",
      "streak": 28
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:05:28.927552244Z",
      "outcome": "ok (error rate 92% of 12)",
      "streak": 1
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:05:27.927047676Z",
      "outcome": "ok (error rate 92% of 12)",
      "streak": 1
    }
  ],
  "result_at": "2026-11-28T04:05:28.927552244Z",
  "rule": "ADR-006 D2 Suspected",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**전이 근거 전문 suspected → down (04:05:31.926Z)**

- rule: ADR-006 D2 단기 재시작
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- note: ; k8s evidence: pod_replaced
- result_at: 2026-11-28T04:05:31.926506572Z
- k8s: pod online-boutique/currencyservice-8c86f946c-qpzcv node=master-2 ready=true restarts=0 uid=8e37fa3e-b96d-4c70-9e3e-a759785e278d; ready backends 1 of 1
- point master-1: ok (error rate 92% of 13) streak=1 value_ms=None at=2026-11-28T04:05:31.926506572Z
- point master-2: ok (error rate 92% of 12) streak=1 value_ms=None at=2026-11-28T04:05:28.927552244Z
- point master-3: ok (error rate 92% of 12) streak=1 value_ms=None at=2026-11-28T04:05:27.927047676Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-qpzcv node=master-2 ready=true restarts=0 uid=8e37fa3e-b96d-4c70-9e3e-a759785e278d",
    "ready backends 1 of 1"
  ],
  "note": "; k8s evidence: pod_replaced",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:05:31.926506572Z",
      "outcome": "ok (error rate 92% of 13)",
      "streak": 1
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:05:28.927552244Z",
      "outcome": "ok (error rate 92% of 12)",
      "streak": 1
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:05:27.927047676Z",
      "outcome": "ok (error rate 92% of 12)",
      "streak": 1
    }
  ],
  "result_at": "2026-11-28T04:05:31.926506572Z",
  "rule": "ADR-006 D2 단기 재시작",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**전이 근거 전문 down → warn (04:05:36.927Z)**

- rule: ADR-006 D4-1 오류율 WARN
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- result_at: 2026-11-28T04:05:36.927033146Z
- k8s: pod online-boutique/currencyservice-8c86f946c-qpzcv node=master-2 ready=true restarts=0 uid=8e37fa3e-b96d-4c70-9e3e-a759785e278d; ready backends 1 of 1
- point master-1: ok (error rate 85% of 13) streak=2 value_ms=None at=2026-11-28T04:05:36.927033146Z
- point master-2: ok (error rate 83% of 12) streak=2 value_ms=None at=2026-11-28T04:05:33.927602468Z
- point master-3: ok (error rate 83% of 12) streak=2 value_ms=None at=2026-11-28T04:05:32.927430395Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-qpzcv node=master-2 ready=true restarts=0 uid=8e37fa3e-b96d-4c70-9e3e-a759785e278d",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:05:36.927033146Z",
      "outcome": "ok (error rate 85% of 13)",
      "streak": 2
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:05:33.927602468Z",
      "outcome": "ok (error rate 83% of 12)",
      "streak": 2
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:05:32.927430395Z",
      "outcome": "ok (error rate 83% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-28T04:05:36.927033146Z",
  "rule": "ADR-006 D4-1 오류율 WARN",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**개시 근거(evidence)**

- rule: ADR-006 D2 Suspected
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 1 of 3 points failing
- result_at: 2026-11-28T04:03:13.927992064Z
- point master-1: refused (error rate 8% of 12) streak=0 value_ms=None at=2026-11-28T04:03:11.927216737Z
- point master-2: refused (error rate 17% of 12) streak=2 value_ms=None at=2026-11-28T04:03:13.927992064Z
- point master-3: refused (error rate 8% of 12) streak=0 value_ms=None at=2026-11-28T04:03:12.926698647Z

```json
{
  "actual": "1 of 3 points failing",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:03:11.927216737Z",
      "outcome": "refused (error rate 8% of 12)",
      "streak": 0
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:03:13.927992064Z",
      "outcome": "refused (error rate 17% of 12)",
      "streak": 2
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:03:12.926698647Z",
      "outcome": "refused (error rate 8% of 12)",
      "streak": 0
    }
  ],
  "result_at": "2026-11-28T04:03:13.927992064Z",
  "rule": "ADR-006 D2 Suspected",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D6 close
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- result_at: 2026-11-28T04:06:18.926602265Z
- k8s: pod online-boutique/currencyservice-8c86f946c-qpzcv node=master-2 ready=true restarts=0 uid=8e37fa3e-b96d-4c70-9e3e-a759785e278d; ready backends 1 of 1
- point master-1: ok (error rate 17% of 12) streak=10 value_ms=None at=2026-11-28T04:06:16.927273081Z
- point master-2: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-28T04:06:18.926602265Z
- point master-3: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-28T04:06:17.929775201Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-qpzcv node=master-2 ready=true restarts=0 uid=8e37fa3e-b96d-4c70-9e3e-a759785e278d",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:06:16.927273081Z",
      "outcome": "ok (error rate 17% of 12)",
      "streak": 10
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:06:18.926602265Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:06:17.929775201Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    }
  ],
  "result_at": "2026-11-28T04:06:18.926602265Z",
  "rule": "ADR-006 D6 close",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 
- inc-d251222a-000006 `dependency/frontend` warn opened 04:05:36.927Z — ADR-006 D3 의존 구간 장애 의심; 실측 business call failing at 3 points; 기준 health ok at 2+ points and business call failing 2 consecutive at 2+ points
  - 복구 근거: {"actual": "business call failing at 1 points", "k8s": ["pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b", "ready backends 1 of 1", "pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b

**금지 항목 위반(오탐)**: 없음

### 회차 2 — delete

- 메모: kubectl delete pod; the Deployment recreates it (no recovery action)
- 기대: 탐지됨; 대상 종류 `availability`, 대상 `currencyservice`
- Hub 시계 − Mac 시계: -8 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-28T04:08:28.751Z / 직후 2026-11-28T04:08:28.889Z (UTC)
- 복구 조치: 직전 - / 직후 - (UTC)
- 독립 복구 신호(new Pod Ready): 2026-11-28T04:08:40.000Z
- 오탐 판정 창: 2026-11-28T04:07:28.751Z \~ 2026-11-28T04:11:30.580Z

**대상 장애 inc-d251222a-000007** (kind=availability target=currencyservice)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-28T04:08:36.927Z |
| 엔진 판정 opened_at | 2026-11-28T04:08:36.927Z |
| 확정(down·warn·unreachable) | 2026-11-28T04:08:36.927Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-28T04:08:37.343Z |
| 첫 정상 recovered_at | 2026-11-28T04:08:41.926Z |
| 닫힘 closed_at | 2026-11-28T04:08:48.927Z |

상태 전이:

- 04:08:36.927Z `Hub` incident_opened  → down short_restart
- 04:08:36.927Z `Hub` incident_updated  → down short_restart
- 04:08:37.343Z `script` seen severity=down class=short_restart open
- 04:08:48.927Z `Hub` incident_closed down → closed short_restart
- 04:08:49.849Z `script` seen severity=down class=short_restart closed

**Hub 로그의 전이 근거** (`incident transition`)

전이 근거 로그 없음 (이 회차의 Hub 로그를 저장하지 못했거나 이미지에 전이 로그가 없다)

**개시 근거(evidence)**

- rule: ADR-006 D2 단기 재시작
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- note: ; k8s evidence: pod_replaced
- result_at: 2026-11-28T04:08:36.927389098Z
- k8s: pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=false restarts=0 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28; ready backends 0 of 1
- point master-1: refused (error rate 8% of 13) streak=0 value_ms=None at=2026-11-28T04:08:36.927389098Z
- point master-2: ok (error rate 0% of 12) streak=38 value_ms=None at=2026-11-28T04:08:33.927868849Z
- point master-3: ok (error rate 0% of 12) streak=38 value_ms=None at=2026-11-28T04:08:32.927104626Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=false restarts=0 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28",
    "ready backends 0 of 1"
  ],
  "note": "; k8s evidence: pod_replaced",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:08:36.927389098Z",
      "outcome": "refused (error rate 8% of 13)",
      "streak": 0
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:08:33.927868849Z",
      "outcome": "ok (error rate 0% of 12)",
      "streak": 38
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:08:32.927104626Z",
      "outcome": "ok (error rate 0% of 12)",
      "streak": 38
    }
  ],
  "result_at": "2026-11-28T04:08:36.927389098Z",
  "rule": "ADR-006 D2 단기 재시작",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D6 close
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- result_at: 2026-11-28T04:08:48.927500246Z
- k8s: pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=0 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28; ready backends 1 of 1
- point master-1: ok (error rate 8% of 12) streak=2 value_ms=None at=2026-11-28T04:08:46.927244534Z
- point master-2: ok (error rate 8% of 13) streak=2 value_ms=None at=2026-11-28T04:08:48.927500246Z
- point master-3: ok (error rate 8% of 12) streak=2 value_ms=None at=2026-11-28T04:08:47.927002722Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-cnmp2 node=master-3 ready=true restarts=0 uid=2d19d37d-3c0d-4e80-bddb-ef7f85dddb28",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-28T04:08:46.927244534Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 2
    },
    {
      "agent": "master-2",
      "at": "2026-11-28T04:08:48.927500246Z",
      "outcome": "ok (error rate 8% of 13)",
      "streak": 2
    },
    {
      "agent": "master-3",
      "at": "2026-11-28T04:08:47.927002722Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-28T04:08:48.927500246Z",
  "rule": "ADR-006 D6 close",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 없음

**금지 항목 위반(오탐)**: 없음

## 사용한 명령어 (실제 실행 전문, IP는 `<ip>`, 노드는 이름으로 표기)

```text
2026-11-28T04:02:56.938Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-28T04:02:57.180Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-28T04:02:57.357Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-28T04:02:57.447Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-28T04:02:57.537Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-28T04:02:57.822Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-28T04:02:57.938Z $ ssh master-1 -- 'sudo -n true 2>/dev/null || { echo NO_SUDO; exit 0; }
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
2026-11-28T04:02:59.124Z $ ssh master-2 -- <the same residue check script as above>
2026-11-28T04:02:59.995Z $ ssh master-3 -- <the same residue check script as above>
2026-11-28T04:03:01.460Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-28T04:03:01.581Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-28T04:03:01.887Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-scale-baseline-*.json
2026-11-28T04:03:02.165Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-scale-baseline-pods.txt
2026-11-28T04:03:02.273Z $ kubectl --request-timeout=30s -n online-boutique get deploy currencyservice -o 'jsonpath={.spec.replicas}'
2026-11-28T04:03:02.378Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-28T04:03:02.635Z $ kubectl --request-timeout=30s -n online-boutique scale deploy/currencyservice --replicas=0
2026-11-28T04:03:18.842Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-scale-detect-*.json
2026-11-28T04:05:03.312Z $ kubectl --request-timeout=30s -n online-boutique scale deploy/currencyservice --replicas=1
2026-11-28T04:05:03.701Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-28T04:05:05.801Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-28T04:05:07.908Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-28T04:05:10.017Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-28T04:05:12.126Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-28T04:05:14.232Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-28T04:05:16.338Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-28T04:05:18.445Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-28T04:05:20.554Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-28T04:05:22.652Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-28T04:05:24.759Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-28T04:05:26.860Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-28T04:05:26.951Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-qpzcv -o 'jsonpath={.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-28T04:06:21.597Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-scale-recovered-*.json
2026-11-28T04:06:21.825Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-scale-recovered-pods.txt
2026-11-28T04:08:22.857Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-28T04:02:02.576Z | python3 exp_tool.py transitions --out snapshots/r1-scale-hub-transitions.jsonl
2026-11-28T04:08:23.436Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-28T04:08:23.544Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-28T04:08:23.716Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-28T04:08:23.809Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-28T04:08:23.896Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-28T04:08:24.175Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-28T04:08:24.297Z $ ssh master-1 -- <the same residue check script as above>
2026-11-28T04:08:25.518Z $ ssh master-2 -- <the same residue check script as above>
2026-11-28T04:08:26.574Z $ ssh master-3 -- <the same residue check script as above>
2026-11-28T04:08:27.775Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-28T04:08:27.885Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-28T04:08:28.147Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-delete-baseline-*.json
2026-11-28T04:08:28.385Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r2-delete-baseline-pods.txt
2026-11-28T04:08:28.489Z $ kubectl --request-timeout=30s -n online-boutique get deploy currencyservice -o 'jsonpath={.spec.replicas}'
2026-11-28T04:08:28.579Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-28T04:08:28.800Z $ kubectl --request-timeout=30s -n online-boutique delete pod currencyservice-8c86f946c-qpzcv --wait=false
2026-11-28T04:08:38.233Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-delete-detect-*.json
2026-11-28T04:09:29.833Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-28T04:09:30.113Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-cnmp2 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-28T04:09:30.688Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-delete-recovered-*.json
2026-11-28T04:09:30.956Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r2-delete-recovered-pods.txt
2026-11-28T04:11:31.840Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-28T04:07:28.751Z | python3 exp_tool.py transitions --out snapshots/r2-delete-hub-transitions.jsonl
```

## 파일

- `events.jsonl`: 모든 이벤트(UTC ms)
- `incident-trace.jsonl`: 1초 간격 /incidents 관찰에서 변화가 있던 기록
- `snapshots/`: 37개 (r1-scale-baseline-incidents.json, r1-scale-baseline-nodes.json, r1-scale-baseline-pods.txt, r1-scale-baseline-services.json, r1-scale-baseline-summary.json, r1-scale-baseline-topology.json ...)

