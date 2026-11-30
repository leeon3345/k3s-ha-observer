# 실험 결과 — e2-stop

- 시작: 2026-11-29T01:02:06Z UTC
- 회차 수: 4 (반복 2)
- 시각은 모두 UTC. 탐지 지연 = Hub `opened_at` − 주입 직전 시각(Mac 시계), 복구 지연 = `closed_at` − 복구 조치 직전 시각.
- 오탐 판정 창: 주입 − 60s \~ 복구 + 120s. 대상과 무관한 장애만 "오탐 후보", 대상 서비스·의존 구간 표시는 "연관 표시".
- 오탐 후보는 후보일 뿐이다. 판정은 사람이 한다.

## 결과 표

| 회차 | 변형 | 주입 시각 | 탐지 시각(opened_at) | 탐지 지연 | 심각도·원인·근거 | 복구 조치 시각 | 복구 탐지 시각 | 복구 지연 | 오탐 후보 | 미탐 여부 |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | scale | 01:02:13.282Z | 01:02:26.542Z | 13.3s (확정 +14.3s) | warn · short_restart · ADR-006 D2 Suspected; 실측 1 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% | 01:04:13.295Z | 01:05:18.542Z | 65.2s (독립 복구 신호 대비 53.5s) | 0 + 연관 1 | 아니오 |
| 2 | delete | 01:07:28.597Z | 01:07:36.542Z | 7.9s | down · process_stopped_or_no_backend · ADR-006 D2 단기 재시작; 실측 0 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% | (조치 없음: 자동 복구) | 01:08:38.542Z | 69.9s (독립 복구 신호 대비 56.5s) | 0 + 연관 1 | 아니오 |
| 3 | scale | 01:10:47.904Z | 01:11:01.542Z | 13.6s (확정 +14.6s) | warn · short_restart · ADR-006 D2 Suspected; 실측 1 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% | 01:12:48.852Z | 01:13:53.542Z | 64.7s (독립 복구 신호 대비 53.5s) | 0 + 연관 1 | 아니오 |
| 4 | delete | 01:16:03.399Z | 01:16:11.542Z | 8.1s | down · short_restart · ADR-006 D2 단기 재시작; 실측 0 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% | (조치 없음: 자동 복구) | 01:16:23.542Z | 20.1s (독립 복구 신호 대비 8.5s) | 0 + 연관 2 | 아니오 |

## 탐지 지연 집계 (회차 사이 최소·평균·최대)

| 변형 | 회차 | 탐지 지연 최소 | 평균 | 최대 | 확정 지연 평균 | 복구 지연 평균 | 미탐·미확정 | 오탐 후보 합계 |
|---|---|---|---|---|---|---|---|---|
| scale | 2 | 13.3s | 13.4s | 13.6s | 14.4s | 65.0s | 0 | 0 |
| delete | 2 | 7.9s | 8.0s | 8.1s | 8.0s | 45.0s | 0 | 0 |

## 회차별 상세

### 회차 1 — scale

- 메모: replicas 1 -> 0 for 120s, then back
- 기대: 탐지됨; 대상 종류 `availability`, 대상 `currencyservice`
- Hub 시계 − Mac 시계: +21 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-29T01:02:13.282Z / 직후 2026-11-29T01:02:13.423Z (UTC)
- 복구 조치: 직전 2026-11-29T01:04:13.295Z / 직후 2026-11-29T01:04:13.618Z (UTC)
- 독립 복구 신호(new Pod Ready): 2026-11-29T01:04:25.000Z
- 오탐 판정 창: 2026-11-29T01:01:13.282Z \~ 2026-11-29T01:07:19.898Z

**대상 장애 inc-a78207df-000001** (kind=availability target=currencyservice)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-29T01:02:26.542Z |
| 엔진 판정 opened_at | 2026-11-29T01:02:26.542Z |
| 확정(down·warn·unreachable) | 2026-11-29T01:02:27.542Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-29T01:02:27.487Z |
| 첫 정상 recovered_at | 2026-11-29T01:04:26.542Z |
| 닫힘 closed_at | 2026-11-29T01:05:18.542Z |

상태 전이:

- 01:02:26.542Z `Hub` incident_opened  → suspected path_suspected:process_stopped_or_no_backend
- 01:02:26.542Z `Hub` incident_updated  → suspected path_suspected:process_stopped_or_no_backend
- 01:02:27.487Z `script` seen severity=suspected class=path_suspected:process_stopped_or_no_backend open
- 01:02:27.542Z `Hub` incident_updated  → down process_stopped_or_no_backend
- 01:02:28.623Z `script` seen severity=down class=process_stopped_or_no_backend open
- 01:04:27.542Z `Hub` incident_updated  → down short_restart
- 01:04:28.251Z `script` seen severity=down class=short_restart open
- 01:04:32.542Z `Hub` incident_updated  → warn short_restart
- 01:04:32.770Z `script` seen severity=warn class=short_restart open
- 01:05:18.542Z `Hub` incident_closed warn → closed short_restart
- 01:05:19.398Z `script` seen severity=warn class=short_restart closed

**Hub 로그의 전이 근거** (`incident transition`)

| 시각(UTC) | from → to | 근거 |
|---|---|---|
| 01:02:27.542Z | suspected → down | ADR-006 D2 DOWN; 실측 3 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |
| 01:04:32.542Z | down → warn | ADR-006 D4-1 오류율 WARN; 실측 0 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |

**전이 근거 전문 suspected → down (01:02:27.542Z)**

- rule: ADR-006 D2 DOWN
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 3 of 3 points failing
- result_at: 2026-11-29T01:02:27.542241185Z
- point master-1: refused (error rate 15% of 13) streak=2 value_ms=None at=2026-11-29T01:02:27.542241185Z
- point master-2: refused (error rate 15% of 13) streak=2 value_ms=None at=2026-11-29T01:02:27.542241185Z
- point master-3: refused (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:02:26.542537787Z

```json
{
  "actual": "3 of 3 points failing",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:02:27.542241185Z",
      "outcome": "refused (error rate 15% of 13)",
      "streak": 2
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:02:27.542241185Z",
      "outcome": "refused (error rate 15% of 13)",
      "streak": 2
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:02:26.542537787Z",
      "outcome": "refused (error rate 17% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-29T01:02:27.542241185Z",
  "rule": "ADR-006 D2 DOWN",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**전이 근거 전문 down → warn (01:04:32.542Z)**

- rule: ADR-006 D4-1 오류율 WARN
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- result_at: 2026-11-29T01:04:32.542884188Z
- k8s: pod online-boutique/currencyservice-8c86f946c-8xjv5 node=master-2 ready=true restarts=0 uid=3b22d325-2ca9-4029-988c-86da23a08d51; ready backends 1 of 1
- point master-1: ok (error rate 85% of 13) streak=2 value_ms=None at=2026-11-29T01:04:32.542884188Z
- point master-2: ok (error rate 85% of 13) streak=2 value_ms=None at=2026-11-29T01:04:32.542884188Z
- point master-3: ok (error rate 83% of 12) streak=2 value_ms=None at=2026-11-29T01:04:31.542781002Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-8xjv5 node=master-2 ready=true restarts=0 uid=3b22d325-2ca9-4029-988c-86da23a08d51",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:04:32.542884188Z",
      "outcome": "ok (error rate 85% of 13)",
      "streak": 2
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:04:32.542884188Z",
      "outcome": "ok (error rate 85% of 13)",
      "streak": 2
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:04:31.542781002Z",
      "outcome": "ok (error rate 83% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-29T01:04:32.542884188Z",
  "rule": "ADR-006 D4-1 오류율 WARN",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**개시 근거(evidence)**

- rule: ADR-006 D2 Suspected
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 1 of 3 points failing
- result_at: 2026-11-29T01:02:26.542537787Z
- point master-1: refused (error rate 8% of 12) streak=0 value_ms=None at=2026-11-29T01:02:22.541971428Z
- point master-2: refused (error rate 8% of 12) streak=0 value_ms=None at=2026-11-29T01:02:22.541971428Z
- point master-3: refused (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:02:26.542537787Z

```json
{
  "actual": "1 of 3 points failing",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:02:22.541971428Z",
      "outcome": "refused (error rate 8% of 12)",
      "streak": 0
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:02:22.541971428Z",
      "outcome": "refused (error rate 8% of 12)",
      "streak": 0
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:02:26.542537787Z",
      "outcome": "refused (error rate 17% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-29T01:02:26.542537787Z",
  "rule": "ADR-006 D2 Suspected",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D6 close
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- result_at: 2026-11-29T01:05:17.542105611Z
- k8s: pod online-boutique/currencyservice-8c86f946c-8xjv5 node=master-2 ready=true restarts=0 uid=3b22d325-2ca9-4029-988c-86da23a08d51; ready backends 1 of 1
- point master-1: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-29T01:05:17.542105611Z
- point master-2: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-29T01:05:17.542105611Z
- point master-3: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-29T01:05:16.542152139Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-8xjv5 node=master-2 ready=true restarts=0 uid=3b22d325-2ca9-4029-988c-86da23a08d51",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:05:17.542105611Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:05:17.542105611Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:05:16.542152139Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    }
  ],
  "result_at": "2026-11-29T01:05:17.542105611Z",
  "rule": "ADR-006 D6 close",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 
- inc-a78207df-000002 `dependency/frontend` warn opened 01:04:32.542Z — ADR-006 D3 의존 구간 장애 의심; 실측 business call failing at 3 points; 기준 health ok at 2+ points and business call failing 2 consecutive at 2+ points
  - 복구 근거: {"actual": "business call failing at 1 points", "k8s": ["pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b", "ready backends 1 of 1", "pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b

**금지 항목 위반(오탐)**: 없음

### 회차 2 — delete

- 메모: kubectl delete pod; the Deployment recreates it (no recovery action)
- 기대: 탐지됨; 대상 종류 `availability`, 대상 `currencyservice`
- Hub 시계 − Mac 시계: +20 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-29T01:07:28.597Z / 직후 2026-11-29T01:07:28.738Z (UTC)
- 복구 조치: 직전 - / 직후 - (UTC)
- 독립 복구 신호(new Pod Ready): 2026-11-29T01:07:42.000Z
- 오탐 판정 창: 2026-11-29T01:06:28.597Z \~ 2026-11-29T01:10:39.534Z

**대상 장애 inc-a78207df-000003** (kind=availability target=currencyservice)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-29T01:07:36.542Z |
| 엔진 판정 opened_at | 2026-11-29T01:07:36.542Z |
| 확정(down·warn·unreachable) | 2026-11-29T01:07:36.542Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-29T01:07:37.266Z |
| 첫 정상 recovered_at | 2026-11-29T01:07:46.542Z |
| 닫힘 closed_at | 2026-11-29T01:08:38.542Z |

상태 전이:

- 01:07:36.542Z `Hub` incident_opened  → down short_restart
- 01:07:36.542Z `Hub` incident_updated  → down short_restart
- 01:07:37.266Z `script` seen severity=down class=short_restart open
- 01:07:41.542Z `Hub` incident_updated  → suspected path_suspected:process_stopped_or_no_backend
- 01:07:41.844Z `script` seen severity=suspected class=path_suspected:process_stopped_or_no_backend open
- 01:07:42.542Z `Hub` incident_updated  → down process_stopped_or_no_backend
- 01:07:42.973Z `script` seen severity=down class=process_stopped_or_no_backend open
- 01:08:38.542Z `Hub` incident_closed down → closed process_stopped_or_no_backend
- 01:08:38.836Z `script` seen severity=down class=process_stopped_or_no_backend closed

**Hub 로그의 전이 근거** (`incident transition`)

| 시각(UTC) | from → to | 근거 |
|---|---|---|
| 01:07:41.542Z | down → suspected | ADR-006 D2 Suspected; 실측 1 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |
| 01:07:42.542Z | suspected → down | ADR-006 D2 DOWN; 실측 2 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |

**전이 근거 전문 down → suspected (01:07:41.542Z)**

- rule: ADR-006 D2 Suspected
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 1 of 3 points failing
- result_at: 2026-11-29T01:07:41.542051025Z
- k8s: pod online-boutique/currencyservice-8c86f946c-dsvdf node=master-1 ready=false restarts=0 uid=99bdeb0f-822b-43c6-9da8-25147ef6b520; ready backends 0 of 1
- point master-1: refused (error rate 8% of 12) streak=0 value_ms=None at=2026-11-29T01:07:37.542832018Z
- point master-2: refused (error rate 8% of 12) streak=0 value_ms=None at=2026-11-29T01:07:37.542832018Z
- point master-3: refused (error rate 15% of 13) streak=2 value_ms=None at=2026-11-29T01:07:41.542051025Z

```json
{
  "actual": "1 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-dsvdf node=master-1 ready=false restarts=0 uid=99bdeb0f-822b-43c6-9da8-25147ef6b520",
    "ready backends 0 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:07:37.542832018Z",
      "outcome": "refused (error rate 8% of 12)",
      "streak": 0
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:07:37.542832018Z",
      "outcome": "refused (error rate 8% of 12)",
      "streak": 0
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:07:41.542051025Z",
      "outcome": "refused (error rate 15% of 13)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-29T01:07:41.542051025Z",
  "rule": "ADR-006 D2 Suspected",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**전이 근거 전문 suspected → down (01:07:42.542Z)**

- rule: ADR-006 D2 DOWN
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 2 of 3 points failing
- result_at: 2026-11-29T01:07:42.542697995Z
- k8s: pod online-boutique/currencyservice-8c86f946c-dsvdf node=master-1 ready=false restarts=0 uid=99bdeb0f-822b-43c6-9da8-25147ef6b520; ready backends 0 of 1
- point master-1: refused (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:07:42.542697995Z
- point master-2: refused (error rate 9% of 11) streak=0 value_ms=None at=2026-11-29T01:07:37.542832018Z
- point master-3: refused (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:07:41.542051025Z

```json
{
  "actual": "2 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-dsvdf node=master-1 ready=false restarts=0 uid=99bdeb0f-822b-43c6-9da8-25147ef6b520",
    "ready backends 0 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:07:42.542697995Z",
      "outcome": "refused (error rate 17% of 12)",
      "streak": 2
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:07:37.542832018Z",
      "outcome": "refused (error rate 9% of 11)",
      "streak": 0
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:07:41.542051025Z",
      "outcome": "refused (error rate 17% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-29T01:07:42.542697995Z",
  "rule": "ADR-006 D2 DOWN",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**개시 근거(evidence)**

- rule: ADR-006 D2 단기 재시작
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- note: ; k8s evidence: pod_replaced
- result_at: 2026-11-29T01:07:36.54212927Z
- k8s: pod online-boutique/currencyservice-8c86f946c-dsvdf node=master-1 ready=false restarts=0 uid=99bdeb0f-822b-43c6-9da8-25147ef6b520; ready backends 0 of 1
- point master-1: ok (error rate 0% of 12) streak=38 value_ms=None at=2026-11-29T01:07:32.542987499Z
- point master-2: ok (error rate 0% of 12) streak=38 value_ms=None at=2026-11-29T01:07:32.542987499Z
- point master-3: refused (error rate 8% of 13) streak=0 value_ms=None at=2026-11-29T01:07:36.54212927Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-dsvdf node=master-1 ready=false restarts=0 uid=99bdeb0f-822b-43c6-9da8-25147ef6b520",
    "ready backends 0 of 1"
  ],
  "note": "; k8s evidence: pod_replaced",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:07:32.542987499Z",
      "outcome": "ok (error rate 0% of 12)",
      "streak": 38
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:07:32.542987499Z",
      "outcome": "ok (error rate 0% of 12)",
      "streak": 38
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:07:36.54212927Z",
      "outcome": "refused (error rate 8% of 13)",
      "streak": 0
    }
  ],
  "result_at": "2026-11-29T01:07:36.54212927Z",
  "rule": "ADR-006 D2 단기 재시작",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D6 close
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- result_at: 2026-11-29T01:08:37.543036573Z
- k8s: pod online-boutique/currencyservice-8c86f946c-dsvdf node=master-1 ready=true restarts=0 uid=99bdeb0f-822b-43c6-9da8-25147ef6b520; ready backends 1 of 1
- point master-1: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-29T01:08:37.543036573Z
- point master-2: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-29T01:08:37.543036573Z
- point master-3: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-29T01:08:36.542762Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-dsvdf node=master-1 ready=true restarts=0 uid=99bdeb0f-822b-43c6-9da8-25147ef6b520",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:08:37.543036573Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:08:37.543036573Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:08:36.542762Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    }
  ],
  "result_at": "2026-11-29T01:08:37.543036573Z",
  "rule": "ADR-006 D6 close",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 
- inc-a78207df-000004 `latency/frontend` warn opened 01:07:52.541Z — ADR-006 D4 지연 WARN; 실측 2 of 3 points slow; 기준 x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
  - 복구 근거: {"actual": "1 of 3 points slow", "note": "baseline source: configured initial value (기준선 초기값)", "points": [{"agent": "master-1", "at": "2026-11-29T01:08:17.542010394Z", "outcome": "within baseline (connect 1.1ms health 2.2ms business 24.0ms)", "streak": 0, "value_ms": 24.026189}, {"agent": "master-2

**금지 항목 위반(오탐)**: 없음

### 회차 3 — scale

- 메모: replicas 1 -> 0 for 120s, then back
- 기대: 탐지됨; 대상 종류 `availability`, 대상 `currencyservice`
- Hub 시계 − Mac 시계: +26 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-29T01:10:47.904Z / 직후 2026-11-29T01:10:48.051Z (UTC)
- 복구 조치: 직전 2026-11-29T01:12:48.852Z / 직후 2026-11-29T01:12:49.162Z (UTC)
- 독립 복구 신호(new Pod Ready): 2026-11-29T01:13:00.000Z
- 오탐 판정 창: 2026-11-29T01:09:47.904Z \~ 2026-11-29T01:15:54.973Z

**대상 장애 inc-a78207df-000005** (kind=availability target=currencyservice)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-29T01:11:01.542Z |
| 엔진 판정 opened_at | 2026-11-29T01:11:01.542Z |
| 확정(down·warn·unreachable) | 2026-11-29T01:11:02.542Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-29T01:11:02.432Z |
| 첫 정상 recovered_at | 2026-11-29T01:13:02.542Z |
| 닫힘 closed_at | 2026-11-29T01:13:53.542Z |

상태 전이:

- 01:11:01.542Z `Hub` incident_opened  → suspected path_suspected:process_stopped_or_no_backend
- 01:11:01.542Z `Hub` incident_updated  → suspected path_suspected:process_stopped_or_no_backend
- 01:11:02.432Z `script` seen severity=suspected class=path_suspected:process_stopped_or_no_backend open
- 01:11:02.542Z `Hub` incident_updated  → down process_stopped_or_no_backend
- 01:11:03.570Z `script` seen severity=down class=process_stopped_or_no_backend open
- 01:13:02.542Z `Hub` incident_updated  → suspected path_suspected:process_stopped_or_no_backend
- 01:13:03.061Z `script` seen severity=suspected class=path_suspected:process_stopped_or_no_backend open
- 01:13:06.542Z `Hub` incident_updated  → down short_restart
- 01:13:07.618Z `script` seen severity=down class=short_restart open
- 01:13:12.542Z `Hub` incident_updated  → warn short_restart
- 01:13:13.312Z `script` seen severity=warn class=short_restart open
- 01:13:53.542Z `Hub` incident_closed warn → closed short_restart
- 01:13:54.363Z `script` seen severity=warn class=short_restart closed

**Hub 로그의 전이 근거** (`incident transition`)

| 시각(UTC) | from → to | 근거 |
|---|---|---|
| 01:11:02.542Z | suspected → down | ADR-006 D2 DOWN; 실측 3 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |
| 01:13:02.542Z | down → suspected | ADR-006 D2 Suspected; 실측 1 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |
| 01:13:06.542Z | suspected → down | ADR-006 D2 단기 재시작; 실측 0 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |
| 01:13:12.542Z | down → warn | ADR-006 D4-1 오류율 WARN; 실측 0 of 3 points failing; 기준 DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10% |

**전이 근거 전문 suspected → down (01:11:02.542Z)**

- rule: ADR-006 D2 DOWN
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 3 of 3 points failing
- result_at: 2026-11-29T01:11:02.542089453Z
- point master-1: refused (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:11:02.542089453Z
- point master-2: refused (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:11:02.542089453Z
- point master-3: refused (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:11:01.542385689Z

```json
{
  "actual": "3 of 3 points failing",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:11:02.542089453Z",
      "outcome": "refused (error rate 17% of 12)",
      "streak": 2
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:11:02.542089453Z",
      "outcome": "refused (error rate 17% of 12)",
      "streak": 2
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:11:01.542385689Z",
      "outcome": "refused (error rate 17% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-29T01:11:02.542089453Z",
  "rule": "ADR-006 D2 DOWN",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**전이 근거 전문 down → suspected (01:13:02.542Z)**

- rule: ADR-006 D2 Suspected
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 1 of 3 points failing
- result_at: 2026-11-29T01:13:02.542726211Z
- k8s: pod online-boutique/currencyservice-8c86f946c-f8gt7 node=master-2 ready=true restarts=0 uid=6d5917e4-e7b6-4eaf-9c09-e0e92eb7010a; ready backends 1 of 1
- point master-1: ok (error rate 92% of 13) streak=1 value_ms=None at=2026-11-29T01:13:02.542726211Z
- point master-2: ok (error rate 92% of 13) streak=1 value_ms=None at=2026-11-29T01:13:02.542726211Z
- point master-3: refused (error rate 100% of 12) streak=26 value_ms=None at=2026-11-29T01:13:01.542705862Z

```json
{
  "actual": "1 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-f8gt7 node=master-2 ready=true restarts=0 uid=6d5917e4-e7b6-4eaf-9c09-e0e92eb7010a",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:13:02.542726211Z",
      "outcome": "ok (error rate 92% of 13)",
      "streak": 1
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:13:02.542726211Z",
      "outcome": "ok (error rate 92% of 13)",
      "streak": 1
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:13:01.542705862Z",
      "outcome": "refused (error rate 100% of 12)",
      "streak": 26
    }
  ],
  "result_at": "2026-11-29T01:13:02.542726211Z",
  "rule": "ADR-006 D2 Suspected",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**전이 근거 전문 suspected → down (01:13:06.542Z)**

- rule: ADR-006 D2 단기 재시작
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- note: ; k8s evidence: pod_replaced
- result_at: 2026-11-29T01:13:06.542357447Z
- k8s: pod online-boutique/currencyservice-8c86f946c-f8gt7 node=master-2 ready=true restarts=0 uid=6d5917e4-e7b6-4eaf-9c09-e0e92eb7010a; ready backends 1 of 1
- point master-1: ok (error rate 92% of 12) streak=1 value_ms=None at=2026-11-29T01:13:02.542726211Z
- point master-2: ok (error rate 92% of 12) streak=1 value_ms=None at=2026-11-29T01:13:02.542726211Z
- point master-3: ok (error rate 92% of 13) streak=1 value_ms=None at=2026-11-29T01:13:06.542357447Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-f8gt7 node=master-2 ready=true restarts=0 uid=6d5917e4-e7b6-4eaf-9c09-e0e92eb7010a",
    "ready backends 1 of 1"
  ],
  "note": "; k8s evidence: pod_replaced",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:13:02.542726211Z",
      "outcome": "ok (error rate 92% of 12)",
      "streak": 1
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:13:02.542726211Z",
      "outcome": "ok (error rate 92% of 12)",
      "streak": 1
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:13:06.542357447Z",
      "outcome": "ok (error rate 92% of 13)",
      "streak": 1
    }
  ],
  "result_at": "2026-11-29T01:13:06.542357447Z",
  "rule": "ADR-006 D2 단기 재시작",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**전이 근거 전문 down → warn (01:13:12.542Z)**

- rule: ADR-006 D4-1 오류율 WARN
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- result_at: 2026-11-29T01:13:12.54200661Z
- k8s: pod online-boutique/currencyservice-8c86f946c-f8gt7 node=master-2 ready=true restarts=0 uid=6d5917e4-e7b6-4eaf-9c09-e0e92eb7010a; ready backends 1 of 1
- point master-1: ok (error rate 77% of 13) streak=3 value_ms=None at=2026-11-29T01:13:12.54200661Z
- point master-2: ok (error rate 77% of 13) streak=3 value_ms=None at=2026-11-29T01:13:12.54200661Z
- point master-3: ok (error rate 83% of 12) streak=2 value_ms=None at=2026-11-29T01:13:11.542027453Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-f8gt7 node=master-2 ready=true restarts=0 uid=6d5917e4-e7b6-4eaf-9c09-e0e92eb7010a",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:13:12.54200661Z",
      "outcome": "ok (error rate 77% of 13)",
      "streak": 3
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:13:12.54200661Z",
      "outcome": "ok (error rate 77% of 13)",
      "streak": 3
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:13:11.542027453Z",
      "outcome": "ok (error rate 83% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-29T01:13:12.54200661Z",
  "rule": "ADR-006 D4-1 오류율 WARN",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**개시 근거(evidence)**

- rule: ADR-006 D2 Suspected
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 1 of 3 points failing
- result_at: 2026-11-29T01:11:01.542385689Z
- point master-1: refused (error rate 8% of 12) streak=0 value_ms=None at=2026-11-29T01:10:57.542174082Z
- point master-2: refused (error rate 8% of 12) streak=0 value_ms=None at=2026-11-29T01:10:57.542174082Z
- point master-3: refused (error rate 17% of 12) streak=2 value_ms=None at=2026-11-29T01:11:01.542385689Z

```json
{
  "actual": "1 of 3 points failing",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:10:57.542174082Z",
      "outcome": "refused (error rate 8% of 12)",
      "streak": 0
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:10:57.542174082Z",
      "outcome": "refused (error rate 8% of 12)",
      "streak": 0
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:11:01.542385689Z",
      "outcome": "refused (error rate 17% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-29T01:11:01.542385689Z",
  "rule": "ADR-006 D2 Suspected",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D6 close
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- result_at: 2026-11-29T01:13:52.542068721Z
- k8s: pod online-boutique/currencyservice-8c86f946c-f8gt7 node=master-2 ready=true restarts=0 uid=6d5917e4-e7b6-4eaf-9c09-e0e92eb7010a; ready backends 1 of 1
- point master-1: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-29T01:13:52.542068721Z
- point master-2: ok (error rate 8% of 12) streak=11 value_ms=None at=2026-11-29T01:13:52.542068721Z
- point master-3: ok (error rate 17% of 12) streak=10 value_ms=None at=2026-11-29T01:13:51.542720595Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-f8gt7 node=master-2 ready=true restarts=0 uid=6d5917e4-e7b6-4eaf-9c09-e0e92eb7010a",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:13:52.542068721Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:13:52.542068721Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 11
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:13:51.542720595Z",
      "outcome": "ok (error rate 17% of 12)",
      "streak": 10
    }
  ],
  "result_at": "2026-11-29T01:13:52.542068721Z",
  "rule": "ADR-006 D6 close",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 
- inc-a78207df-000006 `dependency/frontend` warn opened 01:13:12.542Z — ADR-006 D3 의존 구간 장애 의심; 실측 business call failing at 3 points; 기준 health ok at 2+ points and business call failing 2 consecutive at 2+ points
  - 복구 근거: {"actual": "business call failing at 0 points", "k8s": ["pod online-boutique/adservice-7d9cd64b69-djzzt node=master-3 ready=true restarts=0 uid=86af24aa-ffd1-473e-ad8c-cc8854181f2b", "ready backends 1 of 1", "pod online-boutique/cartservice-77ff979b64-hml84 node=master-3 ready=true restarts=0 uid=1b

**금지 항목 위반(오탐)**: 없음

### 회차 4 — delete

- 메모: kubectl delete pod; the Deployment recreates it (no recovery action)
- 기대: 탐지됨; 대상 종류 `availability`, 대상 `currencyservice`
- Hub 시계 − Mac 시계: +29 ms (회차 시작 시점 측정)
- 주입: 직전 2026-11-29T01:16:03.399Z / 직후 2026-11-29T01:16:03.544Z (UTC)
- 복구 조치: 직전 - / 직후 - (UTC)
- 독립 복구 신호(new Pod Ready): 2026-11-29T01:16:15.000Z
- 오탐 판정 창: 2026-11-29T01:15:03.399Z \~ 2026-11-29T01:19:04.295Z

**대상 장애 inc-a78207df-000008** (kind=availability target=currencyservice)

| 항목 | 시각(UTC) |
|---|---|
| 첫 이상 신호 first_signal_at | 2026-11-29T01:16:11.542Z |
| 엔진 판정 opened_at | 2026-11-29T01:16:11.542Z |
| 확정(down·warn·unreachable) | 2026-11-29T01:16:11.542Z (Hub event) |
| 스크립트가 처음 본 시각 | 2026-11-29T01:16:12.359Z |
| 첫 정상 recovered_at | 2026-11-29T01:16:16.542Z |
| 닫힘 closed_at | 2026-11-29T01:16:23.542Z |

상태 전이:

- 01:16:11.542Z `Hub` incident_opened  → down short_restart
- 01:16:11.542Z `Hub` incident_updated  → down short_restart
- 01:16:12.359Z `script` seen severity=down class=short_restart open
- 01:16:23.542Z `Hub` incident_closed down → closed short_restart
- 01:16:23.734Z `script` seen severity=down class=short_restart closed

**Hub 로그의 전이 근거** (`incident transition`)

전이 근거 로그 없음 (이 회차의 Hub 로그를 저장하지 못했거나 이미지에 전이 로그가 없다)

**개시 근거(evidence)**

- rule: ADR-006 D2 단기 재시작
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- note: ; k8s evidence: pod_replaced
- result_at: 2026-11-29T01:16:11.542638338Z
- k8s: pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=false restarts=0 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd; ready backends 0 of 1
- point master-1: ok (error rate 0% of 12) streak=38 value_ms=None at=2026-11-29T01:16:07.542739159Z
- point master-2: ok (error rate 0% of 12) streak=38 value_ms=None at=2026-11-29T01:16:07.542739159Z
- point master-3: refused (error rate 8% of 13) streak=0 value_ms=None at=2026-11-29T01:16:11.542638338Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=false restarts=0 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd",
    "ready backends 0 of 1"
  ],
  "note": "; k8s evidence: pod_replaced",
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:16:07.542739159Z",
      "outcome": "ok (error rate 0% of 12)",
      "streak": 38
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:16:07.542739159Z",
      "outcome": "ok (error rate 0% of 12)",
      "streak": 38
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:16:11.542638338Z",
      "outcome": "refused (error rate 8% of 13)",
      "streak": 0
    }
  ],
  "result_at": "2026-11-29T01:16:11.542638338Z",
  "rule": "ADR-006 D2 단기 재시작",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**복구 근거(recovery_evidence)**

- rule: ADR-006 D6 close
- threshold: DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%
- actual: 0 of 3 points failing
- result_at: 2026-11-29T01:16:22.542316395Z
- k8s: pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=0 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd; ready backends 1 of 1
- point master-1: ok (error rate 8% of 12) streak=2 value_ms=None at=2026-11-29T01:16:22.542316395Z
- point master-2: ok (error rate 8% of 12) streak=2 value_ms=None at=2026-11-29T01:16:22.542316395Z
- point master-3: ok (error rate 8% of 12) streak=2 value_ms=None at=2026-11-29T01:16:21.542894452Z

```json
{
  "actual": "0 of 3 points failing",
  "k8s": [
    "pod online-boutique/currencyservice-8c86f946c-jx48v node=master-1 ready=true restarts=0 uid=7aa64dea-eb46-4b1b-b79d-c7af457b28dd",
    "ready backends 1 of 1"
  ],
  "points": [
    {
      "agent": "master-1",
      "at": "2026-11-29T01:16:22.542316395Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 2
    },
    {
      "agent": "master-2",
      "at": "2026-11-29T01:16:22.542316395Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 2
    },
    {
      "agent": "master-3",
      "at": "2026-11-29T01:16:21.542894452Z",
      "outcome": "ok (error rate 8% of 12)",
      "streak": 2
    }
  ],
  "result_at": "2026-11-29T01:16:22.542316395Z",
  "rule": "ADR-006 D6 close",
  "threshold": "DOWN: 2 points x 2 consecutive failures; error rate open 20% close 10%"
}
```

**오탐 후보**: 없음

**연관 표시(오탐 아님)**: 
- inc-a78207df-000007 `latency/frontend` warn opened 01:16:06.542Z — ADR-006 D4 지연 WARN; 실측 2 of 3 points slow; 기준 x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
  - 복구 근거: {"actual": "1 of 3 points slow", "note": "baseline source: configured initial value (기준선 초기값)", "points": [{"agent": "master-1", "at": "2026-11-29T01:16:07.542739159Z", "outcome": "within baseline (connect 6.4ms health 4.0ms business 33.2ms)", "streak": 0, "value_ms": 33.226797}, {"agent": "master-2
- inc-a78207df-000009 `latency/frontend` warn opened 01:16:41.542Z — ADR-006 D4 지연 WARN; 실측 2 of 3 points slow; 기준 x3 and +50ms over baseline (connect 10ms, health 10ms, business 25ms); 2 points x 2 consecutive
  - 복구 근거: {"actual": "0 of 3 points slow", "note": "baseline source: configured initial value (기준선 초기값)", "points": [{"agent": "master-1", "at": "2026-11-29T01:16:47.542512078Z", "outcome": "within baseline (connect 0.5ms health 3.7ms business 31.9ms)", "streak": 0, "value_ms": 31.917078}, {"agent": "master-2

**금지 항목 위반(오탐)**: 없음

## 사용한 명령어 (실제 실행 전문, IP는 `<ip>`, 노드는 이름으로 표기)

```text
2026-11-29T01:02:07.012Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-29T01:02:07.253Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-29T01:02:07.428Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-29T01:02:07.530Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-29T01:02:07.619Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-29T01:02:07.906Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:02:08.028Z $ ssh master-1 -- 'sudo -n true 2>/dev/null || { echo NO_SUDO; exit 0; }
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
2026-11-29T01:02:10.136Z $ ssh master-2 -- <the same residue check script as above>
2026-11-29T01:02:10.973Z $ ssh master-3 -- <the same residue check script as above>
2026-11-29T01:02:12.311Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-29T01:02:12.417Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-29T01:02:12.678Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-scale-baseline-*.json
2026-11-29T01:02:12.921Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-scale-baseline-pods.txt
2026-11-29T01:02:13.035Z $ kubectl --request-timeout=30s -n online-boutique get deploy currencyservice -o 'jsonpath={.spec.replicas}'
2026-11-29T01:02:13.118Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-29T01:02:13.330Z $ kubectl --request-timeout=30s -n online-boutique scale deploy/currencyservice --replicas=0
2026-11-29T01:02:29.422Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-scale-detect-*.json
2026-11-29T01:04:13.363Z $ kubectl --request-timeout=30s -n online-boutique scale deploy/currencyservice --replicas=1
2026-11-29T01:04:13.896Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:04:16.026Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:04:18.146Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:04:20.265Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:04:22.383Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:04:24.504Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:04:26.622Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:04:26.720Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-8xjv5 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T01:05:20.009Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r1-scale-recovered-*.json
2026-11-29T01:05:20.262Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r1-scale-recovered-pods.txt
2026-11-29T01:07:21.344Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-29T01:01:13.282Z | python3 exp_tool.py transitions --out snapshots/r1-scale-hub-transitions.jsonl
2026-11-29T01:07:22.014Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-29T01:07:22.117Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-29T01:07:22.307Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-29T01:07:22.425Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-29T01:07:22.548Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-29T01:07:22.892Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:07:23.146Z $ ssh master-1 -- <the same residue check script as above>
2026-11-29T01:07:25.259Z $ ssh master-2 -- <the same residue check script as above>
2026-11-29T01:07:26.217Z $ ssh master-3 -- <the same residue check script as above>
2026-11-29T01:07:27.541Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-29T01:07:27.696Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-29T01:07:27.981Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-delete-baseline-*.json
2026-11-29T01:07:28.219Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r2-delete-baseline-pods.txt
2026-11-29T01:07:28.324Z $ kubectl --request-timeout=30s -n online-boutique get deploy currencyservice -o 'jsonpath={.spec.replicas}'
2026-11-29T01:07:28.413Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-29T01:07:28.647Z $ kubectl --request-timeout=30s -n online-boutique delete pod currencyservice-8c86f946c-8xjv5 --wait=false
2026-11-29T01:07:38.089Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-delete-detect-*.json
2026-11-29T01:08:28.798Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:08:29.017Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-dsvdf -o 'jsonpath={.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T01:08:39.662Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r2-delete-recovered-*.json
2026-11-29T01:08:39.941Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r2-delete-recovered-pods.txt
2026-11-29T01:10:40.922Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-29T01:06:28.597Z | python3 exp_tool.py transitions --out snapshots/r2-delete-hub-transitions.jsonl
2026-11-29T01:10:41.466Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-29T01:10:41.565Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-29T01:10:41.730Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-29T01:10:41.837Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-29T01:10:41.929Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-29T01:10:42.215Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:10:42.338Z $ ssh master-1 -- <the same residue check script as above>
2026-11-29T01:10:44.991Z $ ssh master-2 -- <the same residue check script as above>
2026-11-29T01:10:45.769Z $ ssh master-3 -- <the same residue check script as above>
2026-11-29T01:10:46.957Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-29T01:10:47.068Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-29T01:10:47.318Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r3-scale-baseline-*.json
2026-11-29T01:10:47.553Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r3-scale-baseline-pods.txt
2026-11-29T01:10:47.657Z $ kubectl --request-timeout=30s -n online-boutique get deploy currencyservice -o 'jsonpath={.spec.replicas}'
2026-11-29T01:10:47.741Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-29T01:10:47.953Z $ kubectl --request-timeout=30s -n online-boutique scale deploy/currencyservice --replicas=0
2026-11-29T01:11:04.007Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r3-scale-detect-*.json
2026-11-29T01:12:48.915Z $ kubectl --request-timeout=30s -n online-boutique scale deploy/currencyservice --replicas=1
2026-11-29T01:12:49.406Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:12:51.526Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:12:53.649Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:12:55.772Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:12:57.883Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:12:59.999Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:13:02.113Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:13:02.207Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-f8gt7 -o 'jsonpath={.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T01:13:55.081Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r3-scale-recovered-*.json
2026-11-29T01:13:55.378Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r3-scale-recovered-pods.txt
2026-11-29T01:15:56.466Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-29T01:09:47.904Z | python3 exp_tool.py transitions --out snapshots/r3-scale-hub-transitions.jsonl
2026-11-29T01:15:57.116Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-29T01:15:57.204Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-29T01:15:57.368Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-29T01:15:57.465Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-29T01:15:57.555Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-29T01:15:57.823Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-29T01:15:57.946Z $ ssh master-1 -- <the same residue check script as above>
2026-11-29T01:16:00.103Z $ ssh master-2 -- <the same residue check script as above>
2026-11-29T01:16:01.205Z $ ssh master-3 -- <the same residue check script as above>
2026-11-29T01:16:02.397Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-29T01:16:02.503Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
2026-11-29T01:16:02.750Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r4-delete-baseline-*.json
2026-11-29T01:16:02.988Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r4-delete-baseline-pods.txt
2026-11-29T01:16:03.097Z $ kubectl --request-timeout=30s -n online-boutique get deploy currencyservice -o 'jsonpath={.spec.replicas}'
2026-11-29T01:16:03.230Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice --field-selector=status.phase=Running -o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
2026-11-29T01:16:03.448Z $ kubectl --request-timeout=30s -n online-boutique delete pod currencyservice-8c86f946c-f8gt7 --wait=false
2026-11-29T01:16:12.890Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r4-delete-detect-*.json
2026-11-29T01:17:03.565Z $ kubectl --request-timeout=30s -n online-boutique get pods -l app=currencyservice -o 'jsonpath={range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}'
2026-11-29T01:17:03.826Z $ kubectl --request-timeout=30s -n online-boutique get pod currencyservice-8c86f946c-jx48v -o 'jsonpath={.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
2026-11-29T01:17:04.396Z $ GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/r4-delete-recovered-*.json
2026-11-29T01:17:04.633Z $ kubectl -n online-boutique get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r4-delete-recovered-pods.txt
2026-11-29T01:19:05.505Z $ kubectl --request-timeout=60s -n observer-system logs deploy/observer-hub --since-time=2026-11-29T01:15:03.399Z | python3 exp_tool.py transitions --out snapshots/r4-delete-hub-transitions.jsonl
```

## 파일

- `events.jsonl`: 모든 이벤트(UTC ms)
- `incident-trace.jsonl`: 1초 간격 /incidents 관찰에서 변화가 있던 기록
- `snapshots/`: 75개 (r1-scale-baseline-incidents.json, r1-scale-baseline-nodes.json, r1-scale-baseline-pods.txt, r1-scale-baseline-services.json, r1-scale-baseline-summary.json, r1-scale-baseline-topology.json ...)

