# CLAUDE.md — k3s-ha-observer

K3s HA 클러스터(3-node, Embedded etcd) 위에서 동작하는 **분산 모니터링·장애 탐지 프레임워크**를 직접 구현하는 프로젝트다.
관측 대상은 Google Online Boutique(ARM64, 10개 서비스)다.

상세 운영 정책은 [ENGINEERING_PLAYBOOK.md](ENGINEERING_PLAYBOOK.md)가 기준이다(§0). 아래 규칙과 Playbook이 다르면 Playbook을 따른다.
Playbook 전체를 읽지 말고, 작업에 필요한 섹션만 읽는다(§0, §11).
현재 Playbook은 v0.3 `Draft — human approval required` 상태다.

## 핵심 제약 (Playbook §2)

- Online Boutique 소스코드를 수정하지 않는다. 외부에서 관측한다. (§2)
- Prometheus·Grafana를 핵심 수집·저장·표시 기능으로 쓰지 않는다. (§2)
- Monitoring Agent, Metrics Collector, Detection Engine, Dashboard는 직접 구현한다. (§2)
- "무수정 관찰"의 경계가 애매하면 결정하지 말고 ADR로 올린다. (§2)

## 역할과 승인 (Playbook §3, §4)

- Planning은 대안·트레이드오프 비교와 ADR 초안, Design은 승인된 방향의 Task화, Development는 `APPROVED` Task 하나의 구현을 맡는다. (§3)
- `APPROVED` Task만 구현한다. Task를 `APPROVED`, `DONE`, `CANCELLED`로 기록하지 않는다. (§4)
- 새로운 기술 결정이나 범위 변경이 필요하면 멈추고 Task를 `BLOCKED`로 표시한 뒤 사람에게 확인한다. (§3)
- AI가 작성한 ADR은 초안이며, 사람이 `Accepted`로 승인하기 전에는 구현 근거로 쓰지 않는다. (§3)
- 아키텍처와 기술 스택은 AI가 확정하지 않는다. 미결정 항목은 [docs/architecture/README.md](docs/architecture/README.md)에 있다. (§3)

## 테스트와 보고 (Playbook §9)

- 실행하지 않은 테스트를 통과했다고 보고하지 않는다. 명령, 종료 코드, 실제 결과를 근거로 보고한다. (§9)
- 완료 보고: 변경 파일, 주요 변경, 실행한 테스트와 결과, Acceptance Criteria별 충족 여부, Git Diff 요약, 제한사항. (§9)

## Git (Playbook §5)

- 구현 → 테스트 보고 → 관련 파일 Stage·Commit(승인 불필요) → 변경 파일·Diff·`git status` 보고 → 사람의 Push 승인 → Push·PR 생성·머지. Push 승인 한 번이 이 세 동작을 포함한다. (§5)
- `git add .` / `git add -A` 금지. 관련 파일만 경로를 지정해 Stage한다. (§5)
- 강제 Push와 공유된 이력 재작성 금지. Commit 전 `git diff --cached`로 시크릿을 확인한다. (§5)
- ADR은 `docs/adr-NNN-<slug>`, Task는 `task/NNN-<slug>`, 정책 문서는 `docs/<slug>` 브랜치에서 작업하고 PR로 `main`에 머지한다. 머지는 Push 승인 후 Claude가 한다. (§5.1)

## 보안 (Playbook §6, §7)

- `.env`, kubeconfig, 개인 키, Token을 저장소에 넣지 않는다. (§6.2)
- 클러스터·노드를 변경하지 않고 노드에 SSH하지 않는다. 장애 주입은 사람이 실행한다. (§7.4, §7.5)
- AI 전용 ServiceAccount가 준비되기 전에는 클러스터에 직접 접근하지 않는다. 사람이 정제해 준 출력만 사용한다. (§7)
- Playbook, `.claude/` 설정, Hook, Permission 규칙을 임의로 변경하지 않는다. (§6.4)

## 개발 언어

- Go 사용이 지시되었으나 ADR로 확정되지 않았다. 언어, Go 개발 기준, Module 경로, `go.mod` 생성 시점은 [docs/architecture/README.md](docs/architecture/README.md)의 미결정 항목이다. (§3)
- 확정 전에는 Go 코드, `go.mod`, 패키지 구조를 만들지 않는다. (§3, §4)

## 문서 위치

| 경로 | 내용 | Playbook |
|---|---|---|
| `docs/decisions/` | ADR (`ADR-TEMPLATE.md` 사용) | §3 |
| `docs/tasks/` | Task 목록(`INDEX.md`), `active/`, `completed/` | §4, §11 |
| `docs/experiments/` | 장애 실험 E1~E5 기록 | §9 |
| `docs/baseline/` | 클러스터 기준선 | §10 |
| `docs/architecture/` | 아키텍처 설계와 미결정 항목 | §3 |
