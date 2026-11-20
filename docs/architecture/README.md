# Architecture

아키텍처 설계 문서를 두는 곳이다. 아래 "미결정 항목"은 결정되면 결정한 ADR을 함께 적는다.
각 항목은 Planning·Design에서 대안을 비교하고 ADR로 기록한 뒤 사람이 승인해 확정한다. AI가 임의로 확정하지 않는다.

## 설계 문서

- [requirements-analysis.md](requirements-analysis.md) — 요구사항 분석, 인프라 확인 항목, ADR 로드맵 (Draft)
- [ADR-001](../decisions/ADR-001-observer-architecture.md) — Observer 전체 아키텍처 (Accepted)
- [adr-001-review-log.md](adr-001-review-log.md) — ADR-001 설계 검토·트러블슈팅 기록
- [ADR-007](../decisions/ADR-007-storage-durability.md) — 저장소 내구성과 보존 (Accepted)
- [adr-007-review-log.md](adr-007-review-log.md) — ADR-007 설계 검토·트러블슈팅 기록
- [ADR-010](../decisions/ADR-010-go-build-image.md) — 개발 언어·빌드·이미지 배포 (Accepted)
- [adr-010-review-log.md](adr-010-review-log.md) — ADR-010 설계 검토·트러블슈팅 기록
- [ADR-011](../decisions/ADR-011-observed-communication.md) — 실제 통신 관측 (Accepted, 조건부)
- [adr-011-review-log.md](adr-011-review-log.md) — ADR-011 설계 검토·실측 기록
- [ADR-004](../decisions/ADR-004-k8s-api-access.md) — Kubernetes API 사용 (Accepted)
- [adr-004-review-log.md](adr-004-review-log.md) — ADR-004 설계 검토 기록
- [ADR-003](../decisions/ADR-003-metrics-collection-path.md) — Node·Container 메트릭 수집 경로 (Accepted)
- [adr-003-review-log.md](adr-003-review-log.md) — ADR-003 설계 검토 기록
- [ADR-002](../decisions/ADR-002-probe-strategy.md) — Probe 전략 (Accepted)
- [adr-002-review-log.md](adr-002-review-log.md) — ADR-002 설계 검토 기록
- [ADR-008](../decisions/ADR-008-permissions-isolation.md) — 권한과 격리 (Accepted, D8 보류)
- [adr-008-review-log.md](adr-008-review-log.md) — ADR-008 설계 검토 기록
- [ADR-005](../decisions/ADR-005-heartbeat-node-failure.md) — Heartbeat와 노드 장애 판정 (Accepted)
- [adr-005-review-log.md](adr-005-review-log.md) — ADR-005 설계 검토 기록
- [ADR-006](../decisions/ADR-006-detection-engine.md) — Detection Engine (Accepted)
- [adr-006-review-log.md](adr-006-review-log.md) — ADR-006 설계 검토 기록
- [ADR-009](../decisions/ADR-009-dashboard.md) — Dashboard (Accepted)
- [adr-009-review-log.md](adr-009-review-log.md) — ADR-009 설계 검토 기록
- [adr-review-2026-11-20.md](adr-review-2026-11-20.md) — ADR 정합성·과제 요건 교차 검토(2026-11-20, 권고 일괄 채택)

## 미결정 항목

| 항목 | 메모 |
|---|---|
| ~~개발 언어~~ | **결정됨**: Go, 빌드 툴체인 go1.27.4 ([ADR-010](../decisions/ADR-010-go-build-image.md) D1). Go 기준은 CLAUDE.md로 이동 |
| ~~Go Module 경로와 `go.mod` 생성 시점~~ | **결정됨**: `github.com/leeon3345/k3s-ha-observer`, `go.mod`는 TASK-001 (ADR-010 D2) |
| 구성 요소의 실행 단위와 배포 구조 | **일부 결정**: `cmd/agent`·`cmd/hub` 두 바이너리, 단일 이미지(ADR-001 D2, ADR-010 D2). `internal/` 세부 구조는 TASK-001, Agent 권한·배포 위치는 ADR-008 |
| ~~Agent ↔ Collector 데이터 전송 방식~~ | **결정됨**: Agent → Hub HTTP POST 배치 ([ADR-001](../decisions/ADR-001-observer-architecture.md) D3) |
| ~~Kubernetes API 사용 방식~~ | **결정됨**: 표준 라이브러리 5초 LIST, Hub만 조회, 클러스터 전체 `pods`·`services`·`nodes` ([ADR-004](../decisions/ADR-004-k8s-api-access.md)) |
| ~~Probe 조합~~ | **결정됨**: 연결 + 헬스(gRPC·HTTP) + 읽기 업무 호출(홈), 모든 Agent → 모든 Service, 5초. 합성 주문은 하지 않음 ([ADR-002](../decisions/ADR-002-probe-strategy.md)) |
| Heartbeat 처리 방식 | **결정됨(2026-11-20, Human)**: 10초 Suspected·15초 Unreachable, 교차 근거로 분류, Hub 노드 장애는 별도 실험 ([ADR-005](../decisions/ADR-005-heartbeat-node-failure.md)) |
| Storage 기술과 데이터 구조 | **대부분 결정**: 메모리 1차 + 외부 관리형 PostgreSQL 2차, 보존 초기 추정값([ADR-007](../decisions/ADR-007-storage-durability.md)). **제공자 선정됨(사람, 2026-11-20)**: Supabase Free, 도쿄(ap-northeast-1), shared pooler session mode로 접속. 백업이 없어 실험일마다 `pg_dump`(U6). 기록은 [adr-007-review-log.md](adr-007-review-log.md) §12.1 |
| Detection Engine 상태 판정 로직 | **결정됨(2026-11-20, Human)**: 지점별 연속 2회 실패 × 3곳 중 2곳(1초 평가), 원인 분류, 기준선 대비 지연, limit 대비 자원, (대상, 종류)별 Incident 1개·히스테리시스, 노드-서비스 연결 ([ADR-006](../decisions/ADR-006-detection-engine.md)) |
| Dashboard 구현 방식 | **결정됨(2026-11-20, Human)**: Hub 내장 정적 화면 + JSON API, 전부 직접 SVG, 5초 폴링, 기본 화면 + 토폴로지 탭, NodePort + 읽기 전용 토큰 ([ADR-009](../decisions/ADR-009-dashboard.md)) |
| Agent 수집 경로와 RBAC | **수집 경로 결정됨**: Pod·컨테이너는 kubelet Summary(`nodes/stats`), 노드 CPU·메모리는 `/proc` 직접 ([ADR-003](../decisions/ADR-003-metrics-collection-path.md)). RBAC 확정은 ADR-008 |
| Agent 개발·배포 위치 | **결정됨(2026-11-20, Human)**: `observer-system`(PSA `restricted`)에 Hub·주 Agent, `observer-net`(`privileged`)에 conntrack 수집기. `observer-dev`는 만들지 않음 ([ADR-008](../decisions/ADR-008-permissions-isolation.md)) |
| AI ServiceAccount 구성 | **결정됨(2026-11-20, Human)**: Level 1 읽기 전용 계정만 (ADR-008 D8, 보류) |
| ~~metrics-server 의존 여부~~ | **결정됨**: 의존하지 않음 (ADR-003 D1) |
| Playbook §7.1 Namespace 정책 | **이전 실행됨(사람, 2026-11-17)**: Online Boutique를 `online-boutique`로 옮김(ADR-008 D2·V9). ADR-008 승인됨(2026-11-20). Playbook 표의 `observer-dev` 등 차이는 Playbook 개정 안건 |
| ~~반복 가능한 트래픽 발생 수단~~ | **결정됨(사람, 2026-11-17)**: `curl` 스크립트를 사람이 실험·시연 동안 실행 ([ADR-011](../decisions/ADR-011-observed-communication.md) D6). 홈 화면 구간은 Agent의 읽기 업무 호출이 만듦(ADR-002 D1) |

## Go 개발 기준

ADR-010이 `Accepted`(2026-11-10)가 되어 Go 개발 기준은 [CLAUDE.md](../../CLAUDE.md) "개발 언어와 Go 기준"으로 옮겼다(2026-11-11).
