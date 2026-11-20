# Task Index

상태 정의와 전환 규칙은 [Playbook §4](../../ENGINEERING_PLAYBOOK.md#4-task-관리)를 따른다.
`APPROVED`, `DONE`, `CANCELLED`는 사람이 결정한다. 사람의 명시적 결정이 있으면 Claude가 별도 Commit으로 기록할 수 있다(`(날짜, Human)` 표기).

| ID | 제목 | 상태 | 관련 ADR | 파일 |
|---|---|---|---|---|
| TASK-001 | Go 모듈·바이너리 골격과 빌드·이미지 경로 1회 통과 | VERIFYING (APPROVED 2026-11-11, Human) | ADR-001, ADR-010 | [active/TASK-001-go-skeleton.md](active/TASK-001-go-skeleton.md) |
| TASK-002 | Ring Buffer·재전송·Ack (예약, 문서 미작성) | — | ADR-001, ADR-007 | — |
| TASK-003 | 결정론적 검증 기반 — CI, 패키지 경계 테스트, `wire` 퍼징 | DRAFT | ADR-001, ADR-010 | [active/TASK-003-verification-baseline.md](active/TASK-003-verification-baseline.md) |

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
