# k3s-ha-observer — 보너스 구현 증빙 (서비스 통신 토폴로지 L1\~L3)

- **과목명**: 분산처리 (프로그래밍 과제 02 — 보너스 평가 기준 +75점)
- **소속**: 컴퓨터공학과 · 학번 `32203345` · 이름 `이온`
- **프로젝트**: `k3s-ha-observer` (커널 conntrack 기반 자동 토폴로지 · 순수 SVG 시각화)
- **작성일**: 2026. 12. 01

---

## 요약: 단계별 구현 판정

| 단계 | 보너스 항목 (배점) | 구현 여부 | 핵심 검증 근거 |
|---|---|---|---|
| **Level 1** | 서비스 통신 토폴로지 그래프 (+20점) | **구현함** | 12개 노드(`external` + 11 서비스) · 16개 방향성 Edge 순수 SVG 렌더링, 겹침 0 |
| **Level 2** | RTT / Timeout / 장애 Edge 시각화 (+25점) | **구현함** | 연결 수 굵기, Probe RTT p95 라벨, E3 지연 경로, E4 빨간 점선(`failed_attempts_1m: 8`) |
| **Level 3** | 실제 통신 기반 자동 서비스 발견 · 동적 갱신 (+30점) | **구현함** | 정적 목록 없이 conntrack 자동 발견 · 유휴 전환 검증(AC10): 마지막 활동 `03:00:50Z` → `idle` 전환 `03:11:14Z` (예상 +10분 대비 `+23s`) |

---

## Level 1 (+20점) — 서비스 통신 토폴로지 그래프

**구현함**

### 1.1 구현 방식 및 시각 구성
- **무라이브러리 자체 구현(Custom-built)**: 외부 그래프 라이브러리 없이 `internal/api/static/app.js`가 순수 SVG로 5단계 호출 깊이(BFS 계층 배치)를 계산해 결정적으로 배치한다.
- **관측 범위 제어**: 기본 화면은 업무 서비스 12개 노드(`external` + Online Boutique 11개)와 관찰된 Edge 16개를 표시하며, Observer 자체 Edge(13개)와 시스템(`kube-system`) Edge(5개)는 상단 토글(`Observer Edge 표시`, `시스템 Edge 표시`)로 분리해 가독성을 유지한다.
- **탐색 기능**: 서비스 검색 필터, 클릭 시 인접 호출/피호출 경로 강조 및 우측 `상세` 카드(접기/펼치기), 드래그 팬·핀치/버튼 줌(`40% ~ 200%`, `전체 맞춤`)을 제공한다.

### 1.2 화면 및 `/api/v1/topology` 발췌
![Level 1 활성 토폴로지 전체 화면](../experiments/AC10/screens/AC10-L1-active-topology.png)
*<small>[그림 1] Level 1 — 12개 서비스 노드와 16개 방향성 Edge (1440×900, 겹침·잘림 0)</small>*

```json
{
  "edges": [
    {
      "from": "cartservice",
      "to": "redis-cart",
      "via_service": "redis-cart",
      "source": "observed",
      "state": "active",
      "active_conns": 2,
      "new_conns_1m": 0,
      "failed_attempts_1m": 0,
      "rtt_ms": 3.786743,
      "last_activity_at": "2026-11-29T03:50:31.695536263Z",
      "last_seen_at": "2026-11-29T03:50:31.695536263Z"
    },
    {
      "from": "checkoutservice",
      "to": "emailservice",
      "via_service": "emailservice",
      "source": "observed",
      "state": "active",
      "active_conns": 1,
      "new_conns_1m": 1,
      "failed_attempts_1m": 0,
      "rtt_ms": 8.720148,
      "last_activity_at": "2026-11-29T03:50:30.54556143Z",
      "last_seen_at": "2026-11-29T03:50:30.54556143Z"
    }
  ]
}
```

---

## Level 2 (+25점) — RTT / Timeout / 장애 Edge 시각화

**구현함**

### 2.1 시각 인코딩 정의
| 시각 채널 | 데이터 출처 및 계산 규칙 | 화면 표시 |
|---|---|---|
| **Edge 색 · 점선** | 커널 conntrack 연결 실패(`failed_attempts_1m > 0`) 및 대상 서비스 상태 | **빨간 점선(`실패`)**: 무응답 SYN 2회+ 덤프 관측 / **진한 회색 실선**: 정상 / **노란 실선**: 대상 지연·WARN / **빨간 실선**: 대상 DOWN / **연한 회색 점선**: 유휴(`idle`)·사라짐(`gone`) |
| **Edge 굵기** | conntrack 연결 수(`active_conns` · `new_conns_1m`) | 얇음: 유휴 · 중간: 연결 1\~2개 · 굵음: 연결 3개+ 또는 새 연결 다수 |
| **Edge 라벨** | 대상 Service로의 **Agent Probe TCP 연결 RTT p95** | `p95 …ms·probe` 또는 `시간 초과` 표시. **무수정 원칙상 같은 대상 Service를 향한 Edge들은 호출자 노드 Agent의 Probe 값을 공유한다.** Probe 무응답 시 `시간 초과`를 표출하도록 구현(`app.js`)되어 있으며, 본 증빙은 E3(지연) 및 E4(실패) 실측 화면을 수록함 (실제 앱 요청 RTT 아님) |

### 2.2 증빙 1 — 전체 Edge RTT 라벨 및 연결 수 굵기 (`RTT 모두 표시` ON)
![RTT 모두 표시 토폴로지](../experiments/AC10/screens/AC10-L2-rtt-all-on.png)
*<small>[그림 2] Level 2 — <code>RTT 모두 표시</code> ON: 16개 활성 Edge의 연결 수 굵기와 대상 Service Probe TCP RTT p95 라벨 표출 (`checkoutservice` 부채꼴 밀집 구간의 인접 라벨은 호버·검색으로 개별 식별)</small>*

### 2.3 증빙 2 — E3 통신 지연 경로 시각화 (`tc netem 180ms`)
- `currencyservice` 지연 시(`E3`), `external → frontend → currencyservice` 경로가 노란 실선으로 전환되고 `WARN / p95 191ms·probe` 라벨이 부착된다.

![E3 지연 토폴로지](../experiments/E3/screens/E3-r1-topology.png)
*<small>[그림 3a] Level 2 (E3) — 지연 주입 대상 <code>currencyservice</code>로 향하는 Edge의 노란색 · <code>WARN / p95 191ms·probe</code> 표시</small>*

### 2.4 증빙 3 — E4 Edge별 장애 구분 (`frontend → productcatalogservice`만 실패 분리)
- 원본 스냅샷 기록: [E4 보너스 L2 교차 검증 summary.md](../experiments/E4/runs/20261129T035400Z-netpol/summary.md)
- `deploy/experiments/e4-deny-productcatalog.yaml`(대상 Ingress 차단) 적용 후 `GET /api/v1/topology` 실측 결과:
  - **`frontend → productcatalogservice`**: `state: "active"`, **`failed_attempts_1m: 8`**, `active_conns: 8`, `rtt_ms: 5.735439` → **빨간 점선(`실패 / p95 5.7ms·probe`)**
  - **동일 대상 정상 Edge**: `checkoutservice → productcatalogservice`(`failed_attempts_1m: 0`, `rtt_ms: 7.72661`), `recommendationservice → productcatalogservice`(`failed_attempts_1m: 0`, `rtt_ms: 7.72661`) → **정상 회색 실선 유지**, `productcatalogservice`는 **`✓ UP`** 유지.
  - *(참고: E4 본 실험의 호출자 Pod 내부 `OUTPUT DROP`은 패킷이 호스트 netns에 닿기 전 버려져 `gone` 회색 점선으로 표시되나, 대상 Ingress 차단 시 호스트 conntrack에 `SYN_SENT`가 기록되어 위와 같이 Edge 단위 실패 구분이 완벽히 동작한다.)*

![E4 빨간 점선 Edge 분리 증빙](../experiments/E4/screens/E4-bonus-l2-red-dashed.png)
*<small>[그림 3b] Level 2 (E4) — <code>frontend → productcatalogservice</code>만 빨간 점선(<code>실패 / p95 5.7ms·probe</code>)으로 분리, 동일 대상의 다른 Edge는 정상 실선 유지</small>*

---

## Level 3 (+30점) — 실제 통신 기반 자동 서비스 발견 및 동적 갱신

**구현함** *(유휴 전환 검증(AC10): 마지막 활동 `03:00:50Z` → `idle` 전환 `03:11:14Z`, 예상 +10분 대비 `+23s`)*

### 3.1 자동 발견 및 `active → idle` 동적 갱신 원리
1. **정적 호출 목록 없음**: Hub·Agent 설정 어디에도 Online Boutique의 서비스 간 호출 그래프를 하드코딩하지 않았다. `observer-collector`가 `nf_conntrack_netlink`로 10초마다 덤프한 커널 연결의 `(출발 Pod → ClusterIP → 응답 백엔드 Pod)` 매핑만으로 서비스 노드와 방향성 Edge를 자동 생성한다.
2. **메타데이터 존재 관계 vs 실제 관측 구분 (과제 §9)**: Kubernetes API로 조회한 서비스·타깃 메타데이터는 존재하더라도 실제 통신이 관측되지 않은 노드는 화면 범례(`연한 점선 상자 = 관측된 연결 없음(메타데이터·Probe만)`)로 구분해 정적 토폴로지 오인을 방지한다.
3. **Keep-Alive 연결 하에서의 동적 유휴 판정**: gRPC/HTTP2 연결(`open=1`)은 트래픽이 끊겨도 커널 테이블에 `ESTABLISHED`로 남아 있다. 본 클러스터의 `/proc/sys/net/netfilter/nf_conntrack_tcp_timeout_established` 실측값(`86,400초`)에서 잔여 timeout이 줄어드는지 감시해 실제 패킷 왕복이 멈춘 `last_activity_at`을 추출하고, 무활동 10분 경과 시 `active → idle`로, 엔트리 소멸 시 `gone`으로 자동 갱신한다.

토폴로지(L1\~L3)를 만드는 코드에는 서비스 이름 목록이나 호출 그래프가 없다. 서비스 이름이 들어간 곳은 기본 탐지 쪽뿐으로, 업무 호출 대상 `frontend`와 홈 화면 의존 서비스 5개(E4 원인 후보 안내용 힌트), 토폴로지 화면 루트 배치 힌트다.

### 3.2 유휴 전환 검증(AC10) 실측 결과 (`scripts/task-014-check.sh v6`)
- 원본 로그 및 스냅샷: [watch.log](../experiments/AC10/runs/20261129T030012Z/watch.log) · [summary.md](../experiments/AC10/runs/20261129T030012Z/summary.md)
```bash
$ TOKEN="$HUB_TOKEN" HUB_QUERY_URL=http://<ip>:30080 scripts/task-014-check.sh v6 watch checkoutservice emailservice 30 12
```
- **관측 대상 Edge**: `checkoutservice → emailservice` (`open = 1` keep-alive 연결 유지 상태에서 트래픽 생성기 중지)
- **기록된 시각 (UTC, 2026-11-29)**:
  - 마지막 패킷 활동 (`last_activity_at`): `2026-11-29T03:00:50.561805684Z`
  - 예상 유휴 전환 시각 (`+10분`): `2026-11-29T03:10:50Z`
  - 실제 `idle` 최초 관측 (`03:11:14Z`): **예상 시각 대비 `+23s`** (30초 간격 폴링 기준 1주기 이내 전환 확인)

### 3.3 트래픽 ON (`active`) vs OFF 10분 경과 (`idle`) 1:1 화면 대조
| 상태 | `checkoutservice → emailservice` API 값 | 16개 서비스 Edge 분포 |
|---|---|---|
| **트래픽 ON (활성)** | `state: "active"`, `active_conns: 1`, `last_activity_at: 02:57:50Z` | `active 16` · `idle 0` · `gone 0` |
| **트래픽 OFF 10분+ (유휴)** | `state: "idle"`, `active_conns: 1`, `last_activity_at: 03:00:50Z`, `last_seen_at: 03:15:20Z` | `active 10` · `idle 4` · `gone 2` |

![AC10 트래픽 ON 활성 상태](../experiments/AC10/screens/AC10-L1-active-topology.png)
*<small>[그림 4a] Level 3 (트래픽 ON) — 16/16 Edge <code>active</code> 실선</small>*

![AC10 트래픽 OFF 유휴 전환](../experiments/AC10/screens/AC10-L3-idle-topology.png)
*<small>[그림 4b] Level 3 (트래픽 OFF 10분+) — 동일 배율에서 무활동 Edge 6개(<code>idle 4 · gone 2</code>)가 연한 회색 점선으로 자동 전환됨</small>*
