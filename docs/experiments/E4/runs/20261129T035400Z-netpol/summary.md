# E4 보너스 L2 교차 검증 (`deploy/experiments/e4-deny-productcatalog.yaml`)

- **관측 시각**: `2026-11-29T03:53:50Z ~ 03:54:24Z` (UTC)
- **목적**: 본 실험(`OUTPUT DROP`)이 Pod netns 내부 차단으로 호스트 conntrack에 `SYN_SENT`를 남기지 않는 점을 보완하기 위해, 대상 Ingress 차단 매니페스트(`deploy/experiments/e4-deny-productcatalog.yaml`) + `frontend` 재기동으로 호스트 conntrack 무응답 시도(`failed_attempts_1m`) 및 토폴로지 빨간 점선(`실패`) 전환을 교차 검증함.

## `/api/v1/topology` · `/api/v1/services` 실측 스냅샷 발췌

### 대상 `productcatalogservice`를 향한 Edge별 분리 관측
1. **`frontend → productcatalogservice` (차단 경로)**
   - `state`: `"active"`, **`failed_attempts_1m`: `8`**, `active_conns`: `8`, `new_conns_1m`: `4`
   - `rtt_ms`: `5.735439`, `last_activity_at`: `"2026-11-29T03:53:50.756186519Z"`
   - UI SVG: `edge c-down aux dotted fail` — 빨간 점선 + 라벨 `실패` / `p95 5.7ms·probe`
2. **`checkoutservice → productcatalogservice` (정상 경로)**
   - `state`: `"active"`, `failed_attempts_1m`: `0`, `active_conns`: `1`, `new_conns_1m`: `0`, `rtt_ms`: `7.72661`
3. **`recommendationservice → productcatalogservice` (정상 경로)**
   - `state`: `"active"`, `failed_attempts_1m`: `0`, `active_conns`: `1`, `new_conns_1m`: `0`, `rtt_ms`: `7.72661`

### 서비스 상태 분리
- **`frontend`**: `status: "warn"`, `cause: "dependency_suspected"`, `incident_ids: ["inc-a78207df-000041"]`, `response_ms: 13.77`, `error_rate_1m_pct: 0`
- **`productcatalogservice`**: `status: "up"`, `response_ms: 12.82`, `error_rate_1m_pct: 0`

- **검증 스크린샷**: [E4-bonus-l2-red-dashed.png](../../screens/E4-bonus-l2-red-dashed.png) (1440×900, 빨간 점선 Edge와 정상 회색 실선 Edge 분리 표출, 라벨-노드 겹침 0).
