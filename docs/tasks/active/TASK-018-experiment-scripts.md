# TASK-018: 장애 실험 스크립트 (E0\~E5)

- Status: APPROVED (2026-11-28, Human. 사후 승인: 구현(dc6122e)이 Design 지시문으로 먼저 이뤄졌고, 검토 뒤 Task로 등록하며 승인함)
- Related ADR: [ADR-002](../../decisions/ADR-002-probe-strategy.md) D6(E4), [ADR-005](../../decisions/ADR-005-heartbeat-node-failure.md)(E5), [ADR-006](../../decisions/ADR-006-detection-engine.md), [ADR-007](../../decisions/ADR-007-storage-durability.md)
- Date: 2026-11-28
- Branch: `claude/chaos-experiment-scripts-2b28a6` (사람 결정: 이 이름 유지)
- 명세: 2026-11-28 Design 지시문 "장애 실험 스크립트 (E0\~E5) 작성"과 병렬 작업 주의(recovery_evidence 두 형식)
- 선행: TASK-013(절차서)·015(Incident 저장) 완료. **실행은 TASK-017 이미지가 적용된 뒤 E0부터 사람이 한다.** 머지는 그 전이어도 된다

## Objective

과제 §10 필수 실험(E1\~E5)과 기준선(E0)을 사람이 명령 한 줄로 실행하고, 주입·탐지·복구 시각, 판정 근거, 오탐/미탐을 자동으로 기록하는 스크립트를 둔다. 스크립트는 클러스터를 바꾸므로 **사람이 실행한다**(Playbook §7.4·§7.5). Development는 작성만 한다.

## Scope / Out of Scope

### Scope

- `scripts/exp/`: `lib.sh`(preflight, 시각·스냅샷 기록, 탐지·복구 대기, 오탐 판정, trap 복구, `--dry-run`·`--repeat`·`--shots`), `exp_tool.py`(Hub 조회, 장애 매칭, `summary.md`·`results.json`), `config.env`, `e0-baseline.sh`\~`e5-node.sh`, `run-all.sh`, `shot.py`, `README.md`
- 결과 기본 위치: `docs/experiments/<E#>/runs/<UTC시각>/` (2026-11-28 결정, 이 Task의 변경)
- `docs/experiments/PROCEDURES.md`: 8절 E4를 iptables 방식으로, E1·E2·E3 기본 대상을 currencyservice(E1은 recommendationservice)로, 기록 폴더 경로를 위 위치로 고친다
- 로컬 검증: `test-report.sh`(저장 JSON 샘플), `test-e2e.sh`(가짜 Hub·kubectl·ssh)

### Out of Scope

- 대상 애플리케이션 이미지·소스 수정(무수정 관찰), Hub·Agent 코드 변경
- 기존 `scripts/exp.sh`, `exp-summary.py`, `task-014-check.sh`, `clock-check.sh` 변경
- 결과물에 토큰·IP 목록 저장

## 사람 결정 (2026-11-28, dc6122e 검토)

1. **E4는 frontend Pod netns의 iptables DROP을 쓴다.** NetworkPolicy는 이미 맺어진 gRPC(ESTABLISHED) 연결을 끊지 못해 `rollout restart`가 필요하고, 그 재시작이 별도 장애로 섞여 탐지 지연·오탐 측정을 오염시킨다. iptables는 기존 연결까지 즉시 끊는다. 노드에서 `iptables`/`nsenter`가 안 되면 기존 NetworkPolicy 방식(`deploy/experiments/e4-deny-productcatalog.yaml`)으로 대체한다.
2. E2·E3 대상은 `currencyservice`다. 홈 화면 업무 호출로 frontend까지 영향이 전파돼 장애 구간 표시를 검증할 수 있다.
3. 결과 위치는 절차서 구조에 맞춰 `docs/experiments/<E#>/runs/<UTC시각>/`다.
4. 실험 번호: `e2-stop.sh`=E2-a(scale·delete), `e2-hang.sh`=E2-b. 절차서·INDEX의 기존 E2-b(지속 중단)·E2-c(먹통) 표기와 다르다. 이 Task는 INDEX의 표를 바꾸지 않는다(사람이 정한다).

## Acceptance Criteria

1. 각 스크립트 `--dry-run`이 실행할 명령을 출력하고 아무것도 실행하지 않는다(README에 출력 예시).
2. preflight: 서비스 전부 UP·열린 장애 0·노드/Hub 시계 차이 ≤1초·트래픽·잔여물(tc, iptables, 멈춘 프로세스, replicas 0)을 확인하고, 실패하면 이유와 함께 중단한다.
3. 주입 직전·직후, 복구 직전·직후 시각을 UTC ms로 기록한다. 탐지(opened_at, 처음 본 시각, 심각도, 분류, 근거 전문)와 복구(recovered_at, closed_at) 상태 전이를 남긴다. `recovery_evidence`가 있는 형식과 없는 형식을 모두 처리한다.
4. 오탐 후보·연관 표시·금지 항목 위반·미탐을 구분해 `summary.md` 표로 만든다. `--repeat`는 탐지 지연 최소/평균/최대를 낸다.
5. trap EXIT/INT/TERM이 복구 명령을 실행하고, 복구 명령은 반복 실행해도 안전하다.
6. 토큰(`HUB_TOKEN` 환경변수만)과 IPv4 주소는 결과 파일에 남지 않는다.
7. `shellcheck`, `test-report.sh`, `test-e2e.sh`가 통과한다.
8. (사람) TASK-017 이미지 적용 뒤 실험마다 `--dry-run` → `--repeat 1` → 나머지 회차 순으로 실행하고, README의 "첫 실행 때 확인할 출력"과 대조한다.

## Test Plan

- 로컬: AC1\~7(`shellcheck -x scripts/exp/*.sh`, `scripts/exp/test-report.sh`, `scripts/exp/test-e2e.sh`, 각 `--dry-run`).
- 사람: AC8. 클러스터를 건드리는 명령(`crictl`·`nsenter`·`iptables`·`tc`·`utmctl`)은 이 환경에서 검증하지 못했다.

## Expected Evidence

실행 기록 폴더(`events.jsonl`, `snapshots/`, `commands.log`, `summary.md`)와 위 로컬 검증의 출력.
