# 실험 결과 — e2-hang

- 시작: 2026-11-29T01:19:06Z UTC
- 회차 수: 2 (반복 2)
- 시각은 모두 UTC. 탐지 지연 = Hub `opened_at` − 주입 직전 시각(Mac 시계), 복구 지연 = `closed_at` − 복구 조치 직전 시각.
- 오탐 판정 창: 주입 − 60s \~ 복구 + 120s. 대상과 무관한 장애만 "오탐 후보", 대상 서비스·의존 구간 표시는 "연관 표시".
- 오탐 후보는 후보일 뿐이다. 판정은 사람이 한다.

## 결과 표

| 회차 | 변형 | 주입 시각 | 탐지 시각(opened_at) | 탐지 지연 | 심각도·원인·근거 | 복구 조치 시각 | 복구 탐지 시각 | 복구 지연 | 오탐 후보 | 미탐 여부 |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | hang | 01:19:13.760Z | 01:19:23.542Z | 9.8s (확정 +10.8s) | warn · short_restart · ADR-006 D2 Suspected; 실측 1 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% | 01:21:14.085Z | 01:20:48.542Z | -25.5s (독립 복구 신호 대비 55.5s) | 0 + 연관 1 | 아니오 |
| 2 | hang | 01:23:24.734Z | 01:23:33.543Z | 8.8s (확정 +9.8s) | warn · process_stopped_or_no_backend · ADR-006 D2 Suspected; 실측 1 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% | 01:25:25.726Z | 01:25:09.542Z | -16.2s (독립 복구 신호 대비 57.5s) | 0 + 연관 2 | 아니오 |

## 탐지 지연 집계 (회차 사이 최소·평균·최대)

| 변형 | 회차 | 탐지 지연 최소 | 평균 | 최대 | 확정 지연 평균 | 복구 지연 평균 | 미탐·미확정 | 오탐 후보 합계 |
|---|---|---|---|---|---|---|---|---|
| hang | 2 | 8.8s | 9.3s | 9.8s | 10.3s | -20.9s | 0 | 0 |

## 회차별 상세

### 회차 1 — hang

- 메모: kill -STOP on the main process of currencyservice for 120s
- 기대: 탐지됨; 대상 종류 `availability`, 대상 `currencyservice`
- Hub 시계 − Mac 시계: +27 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-29T01:19:13.760Z / 직후 2026-11-29T01:19:13.915Z (UTC)
- 복구 조치: 직전 2026-11-29T01:21:14.085Z / 직후 2026-11-29T01:21:14.887Z (UTC)
- 독립 복구 신호(Pod Ready transition): 2026-11-29T01:19:53.000Z
- 오탐 판정 창: 2026-11-29T01:18:13.760Z \~ 2026-11-29T01:23:15.954Z

**대상 장애 inc-a78207df-000010** (kind=availability target=currencyservice)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-29T01:19:23.542Z |
| 엔진 판정 opened_at | 2026-11-29T01:19:23.542Z |
| 확정(down·warn·unreachable) | 2026-11-29T01:19:24.542Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-29T01:19:23.932Z |
| 첫 정상 recovered_at | 2026-11-29T01:19:56.542Z |
| 닫힘 closed_at | 2026-11-29T01:20:48.542Z |

상태 전이:

- 01:19:23.542Z `Hub` incident_opened  → suspected path_suspected:unresponsive
- 01:19:23.542Z `Hub` incident_updated  → suspected path_suspected:unresponsive
- 01:19:23.932Z `script` seen severity=suspected class=path_suspected:unresponsive open
- 01:19:24.542Z `Hub` incident_updated  → down unresponsive
- 01:19:25.086Z `script` seen severity=down class=unresponsive open
- 01:19:37.543Z `Hub` incident_updated  → down process_stopped_or_no_backend
- 01:19:37.602Z `script` seen severity=down class=process_stopped_or_no_backend open
- 01:19:57.542Z `Hub` incident_updated  → down short_restart
- 01:19:58.125Z `script` seen severity=down class=short_restart open
- 01:20:02.542Z `Hub` incident_updated  → warn short_restart
- 01:20:02.689Z `script` seen severity=warn class=short_restart open
- 01:20:48.542Z `Hub` incident_closed warn → closed short_restart
- 01:20:49.458Z `script` seen severity=warn class=short_restart closed

**Hub 로그의 전이 근거** (`incident transition`)

| 시각(UTC) | from → to | 근거 |
|---|---|---|
| 01:19:24.542Z | suspected → down | ADR-006 D2 DOWN; 실측 3 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |
| 01:20:02.542Z | down → warn | ADR-006 D4-1 오류율 WARN; 실측 0 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |

**전이 근거 전문 suspected → down (01:19:24.542Z)**

- rule: ADR-006 D2 DOWN
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 3 of 3 points failing
- result_at: 2026-11-29T01:19:24.542787468Z
- k8s: pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=0 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd; ready backends 1 of 1
- point master-1: timeout (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:19:24.542787468Z
- point master-2: timeout (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:19:24.542787468Z
- point master-3: timeout (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:19:23.542421851Z

```json
{
  "actual": "3 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=0 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:19:24.542787468Z",
      "outcome": "timeout (error rate 17% of 12)",
      "streak": 2
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:19:24.542787468Z",
      "outcome": "timeout (error rate 17% of 12)",
      "streak": 2
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:19:23.542421851Z",
      "outcome": "timeout (error rate 17% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-29T01:19:24.542787468Z",
  "rule": "ADR-006 D2 DOWN",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**전이 근거 전문 down → warn (01:20:02.542Z)**

- rule: ADR-006 D4-1 오류율 WARN
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- result_at: 2026-11-29T01:20:02.542835032Z
- k8s: pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=1 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd; ready backends 1 of 1
- point master-1: ok (error rate 67% of 12) streak=2 value_ms=None at=2026-11-29T01:20:02.542835032Z
- point master-2: ok (error rate 67% of 12) streak=2 value_ms=None at=2026-11-29T01:20:02.542835032Z
- point master-3: ok (error rate 67% of 12) streak=2 value_ms=None at=2026-11-29T01:20:01.542238206Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=1 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:20:02.542835032Z",
      "outcome": "ok (error rate 67% of 12)",
      "streak": 2
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:20:02.542835032Z",
      "outcome": "ok (error rate 67% of 12)",
      "streak": 2
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:20:01.542238206Z",
      "outcome": "ok (error rate 67% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-29T01:20:02.542835032Z",
  "rule": "ADR-006 D4-1 오류율 WARN",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**개시 근거(evidence)**

- rule: ADR-006 D2 Suspected
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 1 of 3 points failing
- result_at: 2026-11-29T01:19:23.542421851Z
- k8s: pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=0 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd; ready backends 1 of 1
- point master-1: timeout (error rate 9% of 11) streak=0 value_ms=None at=2026-11-29T01:19:19.543014914Z
- point master-2: timeout (error rate 9% of 11) streak=0 value_ms=None at=2026-11-29T01:19:19.543014914Z
- point master-3: timeout (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:19:23.542421851Z

```json
{
  "actual": "1 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=0 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:19:19.543014914Z",
      "outcome": "timeout (error rate 9% of 11)",
      "streak": 0
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:19:19.543014914Z",
      "outcome": "timeout (error rate 9% of 11)",
      "streak": 0
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:19:23.542421851Z",
      "outcome": "timeout (error rate 17% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-29T01:19:23.542421851Z",
  "rule": "ADR-006 D2 Suspected",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D6 close
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- result_at: 2026-11-29T01:20:47.542306499Z
- k8s: pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=1 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd; ready backends 1 of 1
- point master-1: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-29T01:20:47.542306499Z
- point master-2: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-29T01:20:47.542306499Z
- point master-3: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-29T01:20:46.542658444Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=1 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:20:47.542306499Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:20:47.542306499Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:20:46.542658444Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    }
  ],
  "result_at": "2026-11-29T01:20:47.542306499Z",
  "rule": "ADR-006 D6 close",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 
- inc-a78207df-000011 `latency/frontend` warn opened 01:20:07.543Z — ADR-006 D4 지연 WARN; 실측 2 of 3 points slow; 기준 x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
  - 복구 근거: {"actual": "0 of 3 points slow", "note": "baseline source: configured initial value (기준선 초기값)", "points": [{"agent": "master-1", "at": "2026-11-29T01:20:37.542569582Z", "outcome": "within baseline (connect 8.8ms health 5.6ms business 23.4ms)", "streak": 0, "value_ms": 23.382128}, {"agent": "master-2

**금지 항목 위반(오탐)**: 없음

### 회차 2 — hang

- 메모: kill -STOP on the main process of currencyservice for 120s
- 기대: 탐지됨; 대상 종류 `availability`, 대상 `currencyservice`
- Hub 시계 − Mac 시계: +28 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-29T01:23:24.734Z / 직후 2026-11-29T01:23:24.854Z (UTC)
- 복구 조치: 직전 2026-11-29T01:25:25.726Z / 직후 2026-11-29T01:25:26.519Z (UTC)
- 독립 복구 신호(Pod Ready transition): 2026-11-29T01:24:12.000Z
- 오탐 판정 창: 2026-11-29T01:22:24.734Z \~ 2026-11-29T01:27:27.602Z

**대상 장애 inc-a78207df-000012** (kind=availability target=currencyservice)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-29T01:23:33.543Z |
| 엔진 판정 opened_at | 2026-11-29T01:23:33.543Z |
| 확정(down·warn·unreachable) | 2026-11-29T01:23:34.542Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-29T01:23:33.677Z |
| 첫 정상 recovered_at | 2026-11-29T01:24:16.542Z |
| 닫힘 closed_at | 2026-11-29T01:25:09.542Z |

상태 전이:

- 01:23:33.543Z `Hub` incident_opened  → suspected path_suspected:unresponsive
- 01:23:33.543Z `Hub` incident_updated  → suspected path_suspected:unresponsive
- 01:23:33.677Z `script` seen severity=suspected class=path_suspected:unresponsive open
- 01:23:34.542Z `Hub` incident_updated  → down unresponsive
- 01:23:34.825Z `script` seen severity=down class=unresponsive open
- 01:23:57.542Z `Hub` incident_updated  → down process_stopped_or_no_backend
- 01:23:57.654Z `script` seen severity=down class=process_stopped_or_no_backend open
- 01:24:17.542Z `Hub` incident_updated  → warn process_stopped_or_no_backend
- 01:24:18.203Z `script` seen severity=warn class=process_stopped_or_no_backend open
- 01:25:09.542Z `Hub` incident_closed warn → closed process_stopped_or_no_backend
- 01:25:10.646Z `script` seen severity=warn class=process_stopped_or_no_backend closed

**Hub 로그의 전이 근거** (`incident transition`)

| 시각(UTC) | from → to | 근거 |
|---|---|---|
| 01:23:34.542Z | suspected → down | ADR-006 D2 DOWN; 실측 3 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |
| 01:24:17.542Z | down → warn | ADR-006 D4-1 오류율 WARN; 실측 0 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |

**전이 근거 전문 suspected → down (01:23:34.542Z)**

- rule: ADR-006 D2 DOWN
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 3 of 3 points failing
- result_at: 2026-11-29T01:23:34.542481309Z
- k8s: pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=1 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd; ready backends 1 of 1
- point master-1: timeout (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:23:34.542481309Z
- point master-2: timeout (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:23:34.542481309Z
- point master-3: timeout (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:23:33.543036371Z

```json
{
  "actual": "3 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=1 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:23:34.542481309Z",
      "outcome": "timeout (error rate 17% of 12)",
      "streak": 2
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:23:34.542481309Z",
      "outcome": "timeout (error rate 17% of 12)",
      "streak": 2
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:23:33.543036371Z",
      "outcome": "timeout (error rate 17% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-29T01:23:34.542481309Z",
  "rule": "ADR-006 D2 DOWN",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**전이 근거 전문 down → warn (01:24:17.542Z)**

- rule: ADR-006 D4-1 오류율 WARN
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- result_at: 2026-11-29T01:24:17.542130098Z
- k8s: pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=2 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd; ready backends 1 of 1
- point master-1: ok (error rate 77% of 13) streak=1 value_ms=None at=2026-11-29T01:24:17.542130098Z
- point master-2: ok (error rate 77% of 13) streak=1 value_ms=None at=2026-11-29T01:24:17.542130098Z
- point master-3: ok (error rate 83% of 12) streak=1 value_ms=None at=2026-11-29T01:24:16.542707848Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=2 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:24:17.542130098Z",
      "outcome": "ok (error rate 77% of 13)",
      "streak": 1
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:24:17.542130098Z",
      "outcome": "ok (error rate 77% of 13)",
      "streak": 1
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:24:16.542707848Z",
      "outcome": "ok (error rate 83% of 12)",
      "streak": 1
    }
  ],
  "result_at": "2026-11-29T01:24:17.542130098Z",
  "rule": "ADR-006 D4-1 오류율 WARN",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**개시 근거(evidence)**

- rule: ADR-006 D2 Suspected
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 1 of 3 points failing
- result_at: 2026-11-29T01:23:33.543036371Z
- k8s: pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=1 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd; ready backends 1 of 1
- point master-1: timeout (error rate 9% of 11) streak=0 value_ms=None at=2026-11-29T01:23:29.542905564Z
- point master-2: timeout (error rate 9% of 11) streak=0 value_ms=None at=2026-11-29T01:23:29.542905564Z
- point master-3: timeout (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:23:33.543036371Z

```json
{
  "actual": "1 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=1 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:23:29.542905564Z",
      "outcome": "timeout (error rate 9% of 11)",
      "streak": 0
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:23:29.542905564Z",
      "outcome": "timeout (error rate 9% of 11)",
      "streak": 0
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:23:33.543036371Z",
      "outcome": "timeout (error rate 17% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-29T01:23:33.543036371Z",
  "rule": "ADR-006 D2 Suspected",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D6 close
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- result_at: 2026-11-29T01:25:07.542902062Z
- k8s: pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=2 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd; ready backends 1 of 1
- point master-1: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-29T01:25:07.542902062Z
- point master-2: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-29T01:25:07.542902062Z
- point master-3: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-29T01:25:06.542517103Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=2 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:25:07.542902062Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:25:07.542902062Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:25:06.542517103Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    }
  ],
  "result_at": "2026-11-29T01:25:07.542902062Z",
  "rule": "ADR-006 D6 close",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 
- inc-a78207df-000013 `dependency/frontend` warn opened 01:24:17.542Z — ADR-006 D3 의존 구간 장애 의심; 실측 business call failing at 3 points; 기준 health ok at 2+ points and business call failing 2 consecutive at 2+ points
  - 복구 근거: {"actual": "business call failing at 0 points", "k8s": ["pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b", "ready backends 1 of 1", "pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b
- inc-a78207df-000014 `latency/frontend` warn opened 01:24:27.542Z — ADR-006 D4 지연 WARN; 실측 2 of 3 points slow; 기준 x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
  - 복구 근거: {"actual": "0 of 3 points slow", "note": "baseline source: configured initial value (기준선 초기값)", "points": [{"agent": "master-1", "at": "2026-11-29T01:24:37.543055342Z", "outcome": "within baseline (connect 0.3ms health 9.9ms business 43.6ms)", "streak": 0, "value_ms": 43.621277}, {"agent": "master-2

**금지 항목 위반(오탐)**: 없음

## 사용한 명령어 (실제 실행 전문, IP는 `<ip>`, 노드는 이름으로 표기)

```text
2026-11-29T01:19:06.390Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-29T01:19:06.488Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-29T01:19:06.653Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-29T01:19:06.750Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-29T01:19:06.833Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-29T01:19:07.138Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:19:07.678Z $ ssh master-1 -- 'sudo -n true 2>/dev/null || { echo NO_SUDO; exit 0; }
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
2026-11-29T01:19:10.182Z $ ssh master-2 -- <the same residue check script as above>
2026-11-29T01:19:10.962Z $ ssh master-3 -- <the same residue check script as above>
2026-11-29T01:19:12.166Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-29T01:19:12.272Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-29T01:19:12.542Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-hang-baseline-*.json
2026-11-29T01:19:12.774Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-hang-baseline-pods.txt
2026-11-29T01:19:12.880Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-29T01:19:12.968Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-jx48v --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-29T01:19:13.593Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-jx48v -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-29T01:19:13.812Z $ ssh master-1 -- 'sudo -n kill -STOP 9193'
2026-11-29T01:19:25.509Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-hang-detect-*.json
2026-11-29T01:19:25.821Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-jx48v -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-29T01:19:55.867Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-jx48v -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-29T01:20:26.008Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-jx48v -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-29T01:20:56.135Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-jx48v -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-29T01:21:14.142Z $ ssh master-1 -- 'sudo -n kill -CONT 9193 2>/dev/null; true'
2026-11-29T01:21:14.253Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-jx48v --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-29T01:21:14.817Z $ ssh master-1 -- 'sudo -n kill -CONT 9751 2>/dev/null; true'
2026-11-29T01:21:15.098Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-jx48v -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-29T01:21:15.522Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-jx48v -o 'jsonpath={.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T01:21:16.054Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-hang-recovered-*.json
2026-11-29T01:21:16.297Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-hang-recovered-pods.txt
2026-11-29T01:23:17.227Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-29T01:18:13.760Z | python3 exp_tool.py transitions --out snapshots/r1-hang-hub-transitions.jsonl
2026-11-29T01:23:17.811Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-29T01:23:17.902Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-29T01:23:18.070Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-29T01:23:18.170Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-29T01:23:18.260Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-29T01:23:18.536Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:23:18.662Z $ ssh master-1 -- <the same residue check script as above>
2026-11-29T01:23:21.194Z $ ssh master-2 -- <the same residue check script as above>
2026-11-29T01:23:21.918Z $ ssh master-3 -- <the same residue check script as above>
2026-11-29T01:23:23.067Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-29T01:23:23.181Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-29T01:23:23.470Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-hang-baseline-*.json
2026-11-29T01:23:23.722Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r2-hang-baseline-pods.txt
2026-11-29T01:23:23.822Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-29T01:23:23.907Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-jx48v --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-29T01:23:24.554Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-jx48v -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-29T01:23:24.783Z $ ssh master-1 -- 'sudo -n kill -STOP 9751'
2026-11-29T01:23:35.249Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-hang-detect-*.json
2026-11-29T01:23:35.555Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-jx48v -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-29T01:24:05.626Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-jx48v -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-29T01:24:34.774Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-jx48v -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-29T01:25:04.860Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-jx48v -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-29T01:25:25.784Z $ ssh master-1 -- 'sudo -n kill -CONT 9751 2>/dev/null; true'
2026-11-29T01:25:25.871Z $ ssh master-1 -- 'cid=$(sudo -n k3s crictl ps -q --state running --label io.kubernetes.pod.name=currencyservice-8c86f946c-jx48v --label io.kubernetes.pod.namespace=online-boutique | head -n 1); [ -n "$cid" ] && sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid"'
2026-11-29T01:25:26.395Z $ ssh master-1 -- 'sudo -n kill -CONT 10225 2>/dev/null; true'
2026-11-29T01:25:26.730Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-jx48v -o 'jsonpath={.status.phase} ready={.status.containerStatuses[0].ready} restarts={.status.containerStatuses[0].restartCount}'
2026-11-29T01:25:27.177Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-jx48v -o 'jsonpath={.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T01:25:27.700Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-hang-recovered-*.json
2026-11-29T01:25:27.935Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r2-hang-recovered-pods.txt
2026-11-29T01:27:28.823Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-29T01:22:24.734Z | python3 exp_tool.py transitions --out snapshots/r2-hang-hub-transitions.jsonl
```

## 파일

- `events.jsonl`: 모든 이벤트(UTC ms)
- `incident-trace.jsonl`: 1초 간격 /incidents 관찰에서 변화가 있던 기록
- `snapshots/`: 38개 (r1-hang-baseline-incidents.json, r1-hang-baseline-nodes.json, r1-hang-baseline-pods.txt, r1-hang-baseline-services.json, r1-hang-baseline-summary.json, r1-hang-baseline-topology.json ...)

