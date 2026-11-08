# Task Index

상태 정의와 전환 규칙은 [Playbook §4](../../ENGINEERING_PLAYBOOK.md#4-task-관리)를 따른다.
`APPROVED`, `DONE`, `CANCELLED`는 사람만 기록한다.

| ID | 제목 | 상태 | 관련 ADR | 파일 |
|---|---|---|---|---|
| — | (등록된 Task 없음) | | | |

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
