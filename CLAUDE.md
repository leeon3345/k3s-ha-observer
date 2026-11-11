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
- `APPROVED` Task만 구현한다. `APPROVED`·`DONE`·`CANCELLED`는 사람이 결정하고, Claude는 사람의 명시적 결정이 있을 때만 별도 Commit으로 기록한다(`(날짜, Human)`). 스스로 판단해 바꾸지 않는다. (§4)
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

## 개발 언어와 Go 기준 (ADR-010 Accepted)

- 언어는 Go다. 빌드 툴체인 `go1.27.4`, `go.mod`는 `go 1.27`, Module 경로 `github.com/leeon3345/k3s-ha-observer`. ([ADR-010](docs/decisions/ADR-010-go-build-image.md) D1·D2)
- 실행 단위는 `cmd/agent`·`cmd/hub` 두 바이너리와 공통 `internal/`, 단일 이미지다. 이 밖으로 나누려면 ADR로 올린다. ([ADR-001](docs/decisions/ADR-001-observer-architecture.md) D2)
- 빌드는 `CGO_ENABLED=0`, `linux/arm64`, distroless `static-debian12:nonroot`. 이미지와 build-arg·ENV에 자격 증명을 넣지 않는다. (ADR-010 D3~D5)
- Go 코드, `go.mod`, 패키지 구조는 `APPROVED` Task 안에서만 만든다. `go.mod`는 TASK-001에서 생성한다. (§4)
- `gofmt`와 Go 공식 관례를 따른다.
- 오류를 무시하지 않고 명시적으로 처리한다.
- 장기 실행 프로세스는 `context`로 취소와 종료를 처리한다.
- 인터페이스는 필요한 범위에서 작게 정의하고, 불필요한 추상화와 디자인 패턴을 피한다.
- 외부 라이브러리는 표준 라이브러리를 우선하고, 추가할 때는 도입 이유와 대안을 ADR이나 Task에 적는다. `go.sum`을 커밋한다. (ADR-010)
- 동시성 코드는 공유 상태와 Race Condition에 주의한다. `go test`, 필요시 `go test -race`, `go vet`을 실행한다.
- Linux에서만 동작하는 코드(netlink, `/proc`)는 빌드 태그로 분리하고 `linux/arm64`에서 테스트한다. (ADR-010 Consequences)

## 문서 위치

| 경로 | 내용 | Playbook |
|---|---|---|
| `docs/decisions/` | ADR (`ADR-TEMPLATE.md` 사용) | §3 |
| `docs/tasks/` | Task 목록(`INDEX.md`), `active/`, `completed/` | §4, §11 |
| `docs/experiments/` | 장애 실험 E1~E5 기록 | §9 |
| `docs/baseline/` | 클러스터 기준선 | §10 |
| `docs/architecture/` | 아키텍처 설계와 미결정 항목 | §3 |
