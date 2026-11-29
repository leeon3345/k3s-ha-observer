# AC10 — 동적 토폴로지 `active → idle` 10분 전환 실측 요약

- **실험 시각**: `2026-11-29T02:57:50Z ~ 03:15:20Z` (UTC)
- **검증 스크립트**: `scripts/task-014-check.sh v6 watch checkoutservice emailservice 30 12` ([watch.log](watch.log))
- **최종 판정**: **`AGREE`** (`last_activity_at + 10 min` 대비 `+23 s` 만에 `idle` 최초 관측, 30초 폴링 1틱 이내 일치)

## 1. 단계별 `/api/v1/topology` 관측 기록 (`checkoutservice → emailservice`)

### Stage 1 — 트래픽 ON (활성, `02:57:50Z`)
```json
{
  "from": "checkoutservice",
  "to": "emailservice",
  "via_service": "emailservice",
  "source": "observed",
  "state": "active",
  "active_conns": 1,
  "new_conns_1m": 0,
  "failed_attempts_1m": 0,
  "rtt_ms": 10.758539,
  "last_activity_at": "2026-11-29T02:57:50.568221791Z",
  "last_seen_at": "2026-11-29T02:57:50.568221791Z"
}
```
- **전체 Edge 분포**: 총 34개 Edge(`active: 34`, `idle: 0`, `gone: 0`) 중 기본 Online Boutique 뷰 **16/16 `active`** ([AC10-L1-active-topology.png](../../screens/AC10-L1-active-topology.png)).

### Stage 2 — 트래픽 OFF 10분+ 경과 (`03:00:50Z → 03:15:20Z`)
```json
{
  "from": "checkoutservice",
  "to": "emailservice",
  "via_service": "emailservice",
  "source": "observed",
  "state": "idle",
  "active_conns": 1,
  "new_conns_1m": 0,
  "failed_attempts_1m": 0,
  "rtt_ms": 8.270488,
  "last_activity_at": "2026-11-29T03:00:50.561805684Z",
  "last_seen_at": "2026-11-29T03:15:20.574644978Z"
}
```
- **Online Boutique 16개 Edge 분포**: `active: 10`, `idle: 4`, `gone: 2` ([AC10-L3-idle-topology.png](../../screens/AC10-L3-idle-topology.png)).
  - `idle (4)`: `checkoutservice → currencyservice`, `checkoutservice → emailservice`, `checkoutservice → paymentservice`, `frontend → recommendationservice`
  - `gone (2)`: `checkoutservice → cartservice`, `external → frontend`
- **전체 34개 Edge(Observer·시스템 포함)**: `active: 28`, `idle: 4`, `gone: 2`.
