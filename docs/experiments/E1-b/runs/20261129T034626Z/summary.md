# E1-b — 요청 폭주 · 리소스 과다 · 응답 지연 검증 (구두 요구)

- **실행 시각**: `2026-11-29T03:46:26Z ~ 03:47:27Z` UTC (`12:46:26 ~ 12:47:27 KST`)
- **주입 명령 및 부하 출력**: `OB_BASE=http://<ip>:30349 scripts/ob-traffic.sh burst 60 60` ([burst.log](burst.log))
  - `requests 1601 | 2xx 1601 | non-2xx 0 | no-answer 0 | error-rate 0.0%`
  - `time_total: avg 2.249s | p50 2.172s | p95 3.367s | max 4.398s`
- **오탐 측정 창**: 별도 고정 창으로 **측정하지 않음** (폭주 중 `frontend` · `currencyservice` 외 9개 서비스 `UP` / `0.0%` 오류 유지).

## Hub API · 대시보드 관측 결과 (`GET /api/v1/incidents` · `/api/v1/services`)

1. **`inc-a78207df-000037` (`frontend` · `latency` `WARN`)**: `12:46:41 ~ 12:46:57 KST` (폭주 시작 `+15s` 최초 탐지).
2. **`inc-a78207df-000039` (`currencyservice` · `latency` `WARN`)**: `12:47:11 ~ 12:47:16 KST` (`p95 823 ms` 피크, CPU `85%`).
3. **`inc-a78207df-000038` (`frontend` · `latency` `WARN`, `recurrence: true`)**: `12:47:06 ~ 12:47:32 KST` (`2 of 3 points slow`, `ADR-006 D4 지연 WARN`, `master-1` business `2269.2ms`, `master-3` health `148.1ms` / business `1865.8ms`, `master-2` business `3098.2ms`).
4. **`inc-a78207df-000040` (`online-boutique/frontend-64779c878-6zgrw/server` · `resource_cpu` `WARN`)**: `12:47:26 KST`(+60s) 개시 (`91.2% over 3 consecutive samples`, `limits: cpu 0.200 cores, memory 134217728 bytes`, `pod cpu psi some.avg10 52.93`).

- **검증 스크린샷**: [E1b-burst-detected.png](../../../E1/screens/E1b-burst-detected.png) (`12:47:43 KST` 캡처, `frontend` CPU `91.2% WARN`, 응답 차트 `250ms+` 스파이크, 노드 네트워크 `1.6 MB/s`).
