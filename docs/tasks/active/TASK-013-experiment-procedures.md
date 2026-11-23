# TASK-013: E1~E5·E5-H 실험 절차서와 기록 스크립트

- Status: APPROVED (2026-11-23, Human)
- Related ADR: [ADR-005](../../decisions/ADR-005-heartbeat-node-failure.md) D3·V1~V8 (Accepted), [ADR-006](../../decisions/ADR-006-detection-engine.md) D1~D6·V1~V11 (Accepted), [ADR-003](../../decisions/ADR-003-metrics-collection-path.md) V6 (Accepted), [ADR-007](../../decisions/ADR-007-storage-durability.md) D5 증거 절차 (Accepted), [ADR-011](../../decisions/ADR-011-observed-communication.md) D6 트래픽 스크립트 (Accepted), [experiments/INDEX.md](../../experiments/INDEX.md) "절차서에 넣을 조건"(사람 결정 2026-11-20), [adr-review-2026-11-20.md](../../architecture/adr-review-2026-11-20.md) [6]·[7]·[8]
- Date: 2026-11-22
- Branch: `docs/task-013-experiment-procedures`
- 선행: 없음(문서·스크립트 Task라 TASK-012·015와 동시에 쓸 수 있다). **실행**은 TASK-012 머지 뒤, E5-H 실행은 TASK-015 머지 뒤
- 파일: `docs/experiments/PROCEDURES.md`(새), `docs/experiments/INDEX.md`(상태 열만), `scripts/exp.sh`(새), `scripts/ob-traffic.sh`(새, ADR-011 D6 스크립트를 저장소로), `scripts/exp-summary.py`(새, Mac에서 실행), `deploy/experiments/e4-deny-productcatalog.yaml`(새, 적용은 사람)
- Go 코드·`go.mod`·경계 표는 건드리지 않는다

> `APPROVED` 전에는 구현하지 않는다(Playbook §4). 장애 주입과 복구 조치는 사람이 실행한다(Playbook §7 Level 3). 스크립트는 클러스터를 바꾸는 명령을 **보여 주기만** 하고 실행하지 않는다.

## Objective

과제 문서 §10의 E1~E5와 E5-H를 사람이 같은 절차로 반복할 수 있게 하고, 각 실험에서 주입·탐지·복구 시각과 오탐·미탐을 기록해 보고서의 "기능 검증 및 결과 분석"(25점)에 바로 쓸 수 있는 자료를 남긴다. 과제 문서가 "AI 검증 스크립트의 PASS만으로는 불충분"하다고 했으므로, 기록은 명령·원본 출력·화면을 근거로 한다.

## Scope / Out of Scope

### Scope

1. **공통 절차** (`PROCEDURES.md` 앞부분, INDEX "공통" 조건)
   - 실험 전: Pod 배치 재기록(`kubectl get pods -A -o wide`), 노드·Hub·CoreDNS 위치 확인, 대시보드 정상 확인, 트래픽 스크립트 켠 시각, 번들 저장(ADR-007 D5 "실험 시작 직전").
   - 시각 5개: 장애 주입 / 첫 이상 신호 / 탐지 확정(DOWN·WARN·Unreachable) / 복구 조치 / 복구 감지. 탐지 지연은 "주입 → 확정"으로 재고, "주입 → 첫 이상 신호"도 함께 적는다(ADR-006 Context).
   - 오탐 측정 구간: 실험이 없는 정상 **1시간**을 따로 한 번 측정한다(Q1). 그 구간에 열린 Incident 수가 오탐이다. 각 실험의 미탐은 "주입했는데 정해진 시간 안에 확정이 없음"이다.
   - 실험 사이 간격: 앞 실험의 Incident가 모두 닫히고 재발 표시 창(60초, ADR-006 D6)이 지난 뒤 다음 실험을 시작한다.
   - 실험 후: 6시간 안에 실험 구간 번들을 `docs/experiments/E*/<날짜>/`에 저장(ADR-007 D5), 대시보드 스크린샷(장애 중·복구 후).
2. **실험별 절차** — 각 절마다 목적, 사전 확인, 주입 명령, 기대 판정(규칙·예상 지연), 복구 명령, 기록 항목, 롤백을 적는다.

   | 실험 | 주입 (사람) | 기대 판정 | 예상 지연 상한 |
   |---|---|---|---|
   | E1 CPU 과부하 | 인터프리터가 있는 서비스(currency·recommendation·email 후보) 컨테이너 안에서 `kubectl exec`로 CPU 부하. 실험 전 `node -v`·`python3 --version`을 직접 실행해 확인. 임시 디버그 컨테이너는 쓰지 않는다 | 컨테이너 CPU/limit 80% × 3샘플 → 자원 WARN, 근거에 `psi` | 30초(ADR-003 V6, ADR-006 V3) |
   | E1-b 요청 폭주·드롭 (구두 요구) | Mac에서 frontend NodePort로 동시 요청(`ob-traffic.sh burst`) | 오류율 20% × 2곳 → 드롭 WARN, 또는 지연 WARN | 측정 |
   | E2-a Pod 삭제 | `kubectl delete pod` (대상 1개) | 단기 재시작 규칙 또는 DOWN, 원인 "연결 거부" | 연결 거부 11초 |
   | E2-b 지속 중단 | `kubectl scale deploy/<대상> --replicas=0` → 2분 뒤 1 | DOWN(연결 거부), 복구 후 2회 정상이면 닫힘 | 11초 |
   | E2-c 먹통(구두 요구: 무한루프) | 노드에서 대상 프로세스에 `SIGSTOP` → 1분 뒤 `SIGCONT` (TASK-006 AC5와 같은 방법) | 연결 성공 + 헬스 timeout → DOWN, 원인 "응답 없음" | timeout 13초 |
   | E3 지연 | 대상 Pod netns에서 `tc qdisc add dev eth0 root netem delay 200ms`(Q2). 사전에 `sch_netem` 모듈 확인 | 지연 WARN(기준선 ×3 + 50ms, 2곳 × 2회) | 측정(ADR-006 V2: 15초 넘으면 조정) |
   | E4 통신 실패 | productcatalogservice **Ingress** 차단 NetworkPolicy 적용 → `kubectl rollout restart deploy/frontend` → 새 Pod Ready 뒤 측정. frontend와 대상이 다른 노드인지 확인 | 업무 호출 실패 + 헬스 정상 → 의존 구간 의심, 관련 서비스 표시 | 측정 |
   | E5 노드 장애 | Hub·CoreDNS가 없는 노드 하나 정지(2026-11-20 기준 master-1, 실험 직전 재확인) | Suspected 10초 → Unreachable 15초, 그 노드 서비스 Incident가 노드 Incident 아래 묶임 | Unreachable 16초 |
   | E5-H Hub 노드 장애 (TASK-015 뒤) | Hub가 있는 노드 정지 | 통과 기준 없음. taint·새 Hub Ready·첫 Unreachable 시각, 열린 Incident가 같은 ID로 이어지는지 | 측정만 |

3. **기록 스크립트** `scripts/exp.sh` (master-1에서 실행)
   - `exp.sh begin <E#>`: 기록 폴더 생성, Pod 배치·노드 상태·Hub 위치 저장, 실험 전 번들 저장, 시작 시각 기록.
   - `exp.sh mark <E#> <inject|recover|note> [메모]`: UTC 시각 한 줄 기록. 주입 명령은 이 스크립트가 실행하지 않는다 — 사람은 주입 명령을 친 직후 `mark inject`를 친다(Q3).
   - `exp.sh end <E#>`: 실험 구간 번들 저장, 끝 시각 기록, 남은 열린 Incident 출력.
   - 대시보드 토큰은 실행할 때 묻고 파일에 쓰지 않는다. 번들은 조회 포트(NodePort 30080)의 `/api/v1/export`로 받는다.
4. **요약 스크립트** `scripts/exp-summary.py` (Mac, 표준 라이브러리만): 기록 폴더의 `timeline`과 번들을 읽어 실험별 탐지 지연·첫 신호 지연·복구 감지 지연·Incident 수·분류를 표로 만든다. 이 표가 보고서 결과 절의 원자료다.
5. **트래픽 스크립트** `scripts/ob-traffic.sh`: ADR-011 D6의 홈·상품 화면 `curl` 루프(`run`)와 E1-b용 동시 요청(`burst <동시 수> <초>`). 켠 시각·끈 시각을 `exp.sh mark`로 남기라고 출력한다.
6. **INDEX 갱신**: `docs/experiments/INDEX.md`의 표에 E1-b·E2-a~c·E5-H 행을 더하고 절차서 링크를 단다. 상태는 "미실행" 그대로.

### Out of Scope

| 항목 | 담당 |
|---|---|
| 실험 실행, 장애 주입, 결과 판정 | 사람 |
| 탐지 규칙·임계값 조정 | 실험 뒤 사람 결정(ADR-006 D8 "실험 뒤 조정") |
| 보고서 본문 | 별도(제출물) |
| 토폴로지 증빙(L1~L3) | TASK-014 |

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | E1~E5·E1-b·E2-a~c·E5-H 각 절에 목적·사전 확인·주입·기대 판정·복구·기록·롤백이 있다. INDEX "절차서에 넣을 조건"을 모두 반영했다 | 문서 검토(사람) |
| AC2 | `exp.sh`·`ob-traffic.sh`는 `bash -n`·`shellcheck` 통과, 클러스터를 바꾸는 명령(`delete`·`scale`·`apply`·`kill`·`tc`)을 실행하지 않는다(grep 검사) | CI 또는 실행 로그 |
| AC3 | `exp-summary.py`가 합성 기록 폴더(테스트 fixture)에서 기대한 지연 표를 낸다 | 테스트 로그 |
| AC4 | (사람) TASK-012 배포 뒤 E2-a 한 번을 절차서대로 돌려 기록 폴더·요약 표가 만들어진다(드라이런) | 실행 출력 |

## Test Plan

- AI: 스크립트 정적 검사, 요약 스크립트 fixture 테스트, 문서 링크 확인.
- 사람: AC1 검토, AC4 드라이런. 실제 실험은 이 Task의 DONE 조건이 아니다.

## Expected Evidence

- 절차서, 스크립트 검사 출력, 요약 스크립트 테스트 출력, 드라이런 기록 폴더

## 승인 전 확인할 질문

| ID | 질문 | 제안 |
|---|---|---|
| Q1 | 오탐 측정 구간 | 정상 1시간 1회(INDEX의 예시값). 마감을 고려하면 실험마다 앞뒤 5분 정상 구간도 함께 본다 |
| Q2 | E3 지연 주입 위치 | 대상 Pod netns(노드에서 `nsenter`). 그 Pod로 들어오고 나가는 모든 통신에 걸려 연결·헬스·업무 호출이 함께 늘고, 다른 서비스에 영향이 없다. 노드 NIC는 그 노드의 모든 Pod·Agent 전송까지 늦춰 E3 단독 분석이 섞인다 |
| Q3 | 주입 명령을 스크립트가 실행할까 | 아니다. 스크립트는 명령을 보여 주고 사람이 친 뒤 `mark inject`로 시각만 남긴다(Playbook §7.4). 대신 주입 직후 몇 초 차이가 기록 오차로 남는다는 점을 절차서에 적는다 |
| Q4 | E2를 셋으로 나눌까 | 나눈다. 과제 문서 E2(중지)와 구두 요구(먹통)가 다르고, 탐지 원인 분류(연결 거부 / 응답 없음)와 단기 재시작 규칙을 각각 보여 줄 수 있다 |
| Q5 | 실험마다 반복 횟수 | 각 3회. 탐지 지연을 평균·최대로 낼 수 있는 최소 횟수. 시간이 부족하면 E1·E2-a·E5만 3회, 나머지 1회 |
