# Task Index

상태 정의와 전환 규칙은 [Playbook §4](../../ENGINEERING_PLAYBOOK.md#4-task-관리)를 따른다.
`APPROVED`, `DONE`, `CANCELLED`는 사람이 결정한다. 사람의 명시적 결정이 있으면 Claude가 별도 Commit으로 기록할 수 있다(`(날짜, Human)` 표기).

| ID | 제목 | 상태 | 관련 ADR | 파일 |
|---|---|---|---|---|
| TASK-001 | Go 모듈·바이너리 골격과 빌드·이미지 경로 1회 통과 | DONE (2026-11-20, Human) | ADR-001, ADR-010 | [completed/TASK-001-go-skeleton.md](completed/TASK-001-go-skeleton.md) |
| TASK-002 | Agent 전송 — Ring Buffer, 재전송, Ack, Hub 인증 헤더 | DONE (2026-11-21, Human) | ADR-001, ADR-006, ADR-008 | [completed/TASK-002-agent-buffer-retry-ack.md](completed/TASK-002-agent-buffer-retry-ack.md) |
| TASK-003 | 결정론적 검증 기반 — CI, 패키지 경계 테스트, `wire` 퍼징 | DONE (2026-11-20, Human) | ADR-001, ADR-010 | [completed/TASK-003-verification-baseline.md](completed/TASK-003-verification-baseline.md) |
| TASK-004 | wire v1 계약 — 메트릭·Probe 페이로드, 응답 통일, 시각 검증 완화 | DONE (2026-11-21, Human) | ADR-001, ADR-002, ADR-003, ADR-005, ADR-006, ADR-007 | [completed/TASK-004-wire-v1-contract.md](completed/TASK-004-wire-v1-contract.md) |
| TASK-005 | Agent 메트릭 수집 — kubelet Summary, `/proc`, 디스크 | DONE (2026-11-22, Human) | ADR-003 | [completed/TASK-005-agent-metrics.md](completed/TASK-005-agent-metrics.md) |
| TASK-006 | Agent Probe — 연결·헬스·업무 호출 (한 바퀴 함수, 타이머 없음) | DONE (2026-11-21, Human) | ADR-002, ADR-006 | [completed/TASK-006-agent-probe.md](completed/TASK-006-agent-probe.md) |
| TASK-007 | Hub K8s 조회와 Probe 대상 목록 | DONE (2026-11-22, Human) | ADR-004, ADR-002 | [completed/TASK-007-hub-k8s-targets.md](completed/TASK-007-hub-k8s-targets.md) |
| TASK-008 | Hub 수신 확장 — 메모리 저장소, Heartbeat 표, Pod 토큰 인증 | DONE (2026-11-22, Human) | ADR-001, ADR-005, ADR-006, ADR-007, ADR-008 | [completed/TASK-008-hub-ingest-store-auth.md](completed/TASK-008-hub-ingest-store-auth.md) |
| TASK-009 | 탐지 엔진 — Heartbeat·노드, 서비스·자원 판정, Incident | DONE (2026-11-22, Human) | ADR-005, ADR-006, ADR-007 | [completed/TASK-009-detection-engine.md](completed/TASK-009-detection-engine.md) |
| TASK-010 | Dashboard — 조회 API, 읽기 전용 토큰, 직접 그린 SVG 화면 | DONE (2026-11-22, Human) | ADR-009, ADR-007, ADR-001 | [completed/TASK-010-dashboard.md](completed/TASK-010-dashboard.md) |
| TASK-011 | 배포 매니페스트와 적용·검증 스크립트 | DONE (2026-11-21, Human) | ADR-008, ADR-001, ADR-005, ADR-009, ADR-010 | [completed/TASK-011-deploy-manifests.md](completed/TASK-011-deploy-manifests.md) |
| TASK-012 | 통합 — Agent·Hub `main` 연결, 리스너 분리(헬스 무인증·`/diag` 토큰), 인증 켜기, 노드 Network I/O, 배포 이미지. **Agent의 `MaxBodyBytes`는 Hub와 같은 `OBSERVER_MAX_BODY_BYTES`에서 읽는다**(어긋나면 Agent는 줄여 보냈다고 보는데 Hub가 `413`으로 버린다). **`cmd/hub/main.go`의 `AuthDisabled`를 끄고 `auth.Verifier`·K8s 캐시·`targets.Build`를 Collector에 연결한다**(TASK-008이 `AuthDisabled: true`로 두었다. 빠뜨리면 E1\~E5가 인증 없는 Hub로 돌아 ADR-008 D5를 어긴다). DB 저장·재시작 복구는 TASK-015로 뗐다(2026-11-22, Human) | DONE (2026-11-22, Human) | ADR-001, ADR-005, ADR-006, ADR-007, ADR-008, ADR-009, ADR-010 | [completed/TASK-012-integration.md](completed/TASK-012-integration.md) |
| TASK-013 | E1\~E5·E5-H 실험 절차서와 기록 스크립트 | DONE (2026-11-23, Human) | ADR-005, ADR-006, ADR-007, ADR-011 | [completed/TASK-013-experiment-procedures.md](completed/TASK-013-experiment-procedures.md) |
| TASK-014 | conntrack 수집기와 서비스 토폴로지 (보너스 L1\~L3). wire 흐름 배치는 별도 PR 먼저 | APPROVED (2026-11-24, Human) | ADR-011, ADR-009, ADR-008, ADR-007, ADR-001, ADR-010 | [active/TASK-014-topology.md](active/TASK-014-topology.md) |
| TASK-015 | Incident·상태 전이·관측자 이벤트 DB 저장과 Hub 재시작 복구 (TASK-012에서 분할, 2026-11-22, Human). 메트릭 DB 저장은 3단계 | DONE (2026-11-24, Human) | ADR-007, ADR-005, ADR-010 | [completed/TASK-015-incident-persistence.md](completed/TASK-015-incident-persistence.md) |
| TASK-016 | 대시보드 가독성·정보 위계 개편 적용 (디자인 세션 산출물 `dashboard-redesign/`). ADR-009 D6 개정 질문(Q1) 포함. 캐시 버스터 `assetver`는 제안상 제외 | APPROVED (2026-11-26, Human) | ADR-009, ADR-011, ADR-001, ADR-010 | [active/TASK-016-dashboard-redesign.md](active/TASK-016-dashboard-redesign.md) |
| TASK-017 | 장애 판정 근거 보존 — 개시 근거 고정, 복구 근거(`recovery_evidence`) 분리, points 중복 제거. 탐지 규칙·전이 로직은 바꾸지 않음 | APPROVED (2026-11-28, Human) | ADR-006, ADR-005, ADR-007 | [active/TASK-017-incident-evidence.md](active/TASK-017-incident-evidence.md) |
| TASK-018 | 장애 실험 스크립트(E0\~E5): `scripts/exp/`, 결과 위치와 E4 방식(iptables)·대상 서비스 절차서 반영 | APPROVED (2026-11-28, Human, 사후 승인) | ADR-002, ADR-005, ADR-006, ADR-007 | [active/TASK-018-experiment-scripts.md](active/TASK-018-experiment-scripts.md) |
| TASK-019 | 대시보드 외부 리뷰 반영 — 종료 장애 심각도, 판정 문구 한국어화, 토폴로지 글자 하한·RTT 겹침·구간 보기. 화면 표시만 바꾸고 API·저장 값은 그대로 | APPROVED (2026-11-28, Human, 사후 승인) | ADR-009 | [active/TASK-019-dashboard-external-review.md](active/TASK-019-dashboard-external-review.md) |

## 묶음과 병렬 진행 (2026-11-20, 묶음 3·4는 2026-11-22 갱신)

구현 순서는 [requirements-analysis.md](../architecture/requirements-analysis.md) §5.1을 따른다. 같은 묶음 안의 Task는 동시에 진행할 수 있다.

| 묶음 | Task | 시작 조건 |
|---|---|---|
| 0 | TASK-001 마무리(H1\~H5), TASK-003 | 지금 |
| 1 | TASK-004 | TASK-003 머지 |
| 2 | TASK-002·005·006·007·008·009·010·011 | TASK-004 머지(011은 불필요) |
| 3 | TASK-012, TASK-013, TASK-015 | 묶음 2의 코드 Task 머지. 013은 문서라 언제든. 015는 012와 겹쳐 시작하되 `internal/hub` 연결은 012 머지 뒤 |
| 4 | 실험 E1\~E5 실행(사람), TASK-014 | TASK-012 머지. E5-H는 TASK-015 머지 뒤 |

ADR 의존: 009 ← ADR-005·006, 008(인증)·011·002(인증 헤더) ← ADR-008, 010 ← ADR-009, 014 ← ADR-011. **2026-11-20 모두 승인됨**(ADR-008 D8 보류, ADR-011 조건부).

병렬 진행 규칙

1. **TASK-003을 먼저 머지한다.** 이후 모든 PR은 CI가 판정한다. 머지 전에 Claude가 REST API로 head 커밋의 check run이 모두 `success`인지 확인한다(TASK-003 Q4).
2. **TASK-004로 wire 계약을 고정한다.** 묶음 2에서 wire를 바꿔야 하면 그 Task 안에서 고치지 않고 wire만 바꾸는 별도 PR로 낸다.
3. **각 Task는 자기 패키지와 테스트만 바꾼다.** `cmd/agent`·`cmd/hub`의 `main.go`는 컴파일 유지를 위한 최소 수정만 하고, 기능 연결은 TASK-012에서 한다.
4. **경계 테스트 표는 TASK-003이 묶음 2 패키지까지 미리 적는다.** 묶음 2 Task는 `boundary_test.go`를 건드리지 않는다. 표에 없는 패키지가 필요하면 멈추고 보고한다. Agent 쪽(`agent`·`metrics`·`probe`)은 Hub 쪽을 import하지 않는다.
5. **배치·Probe 타이머는 TASK-002 하나뿐이다.** Probe(006)는 한 바퀴 함수(`Round`)와 업무 호출 최신값(`TakeBusiness`)을, 메트릭(005)은 최신값 함수(`Latest`)를 제공한다. 005·006 내부의 수집·업무 호출 주기는 배치 시점을 정하지 않는다. Task 사이의 함수 계약은 각 Task 문서의 "함수 계약" 항목에 있다.
6. 브랜치는 `main`에서 따고, 먼저 머지된 Task가 있으면 rebase한 뒤 PR을 낸다.

## 파일 규칙

- 진행 중 Task: `active/TASK-NNN-<slug>.md`
- `DONE` 또는 `CANCELLED`가 되면 `completed/`로 옮긴다.

## Task 형식

```markdown
# TASK-NNN: <제목>

- Status: DRAFT
- Related ADR: <없으면 "없음">

## Objective
## Scope / Out of Scope
## Acceptance Criteria
## Test Plan
## Expected Evidence
```

필요한 경우에만 Background, Interfaces, Security Considerations를 추가한다.
