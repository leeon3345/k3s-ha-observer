# TASK-013: E1\~E5·E5-H 실험 절차서와 기록 스크립트

- Status: DONE (2026-11-23, Human)
- Related ADR: [ADR-005](../../decisions/ADR-005-heartbeat-node-failure.md) D3·V1\~V8 (Accepted), [ADR-006](../../decisions/ADR-006-detection-engine.md) D1\~D6·V1\~V11 (Accepted), [ADR-003](../../decisions/ADR-003-metrics-collection-path.md) V6 (Accepted), [ADR-007](../../decisions/ADR-007-storage-durability.md) D5 증거 절차 (Accepted), [ADR-011](../../decisions/ADR-011-observed-communication.md) D6 트래픽 스크립트 (Accepted), [experiments/INDEX.md](../../experiments/INDEX.md) "절차서에 넣을 조건"(사람 결정 2026-11-20), [adr-review-2026-11-20.md](../../architecture/adr-review-2026-11-20.md) [6]·[7]·[8]
- Date: 2026-11-22
- Branch: `docs/task-013-experiment-procedures`
- 선행: 없음(문서·스크립트 Task라 TASK-012·015와 동시에 쓸 수 있다). **실행**은 TASK-012 머지 뒤, E5-H 실행은 TASK-015 머지 뒤
- 파일: `docs/experiments/PROCEDURES.md`(새), `docs/experiments/INDEX.md`(상태 열만), `scripts/exp.sh`(새), `scripts/ob-traffic.sh`(새, ADR-011 D6 스크립트를 저장소로), `scripts/exp-summary.py`(새, Mac에서 실행), `deploy/experiments/e4-deny-productcatalog.yaml`(새, 적용은 사람)
- Go 코드·`go.mod`·경계 표는 건드리지 않는다

> `APPROVED` 전에는 구현하지 않는다(Playbook §4). 장애 주입과 복구 조치는 사람이 실행한다(Playbook §7 Level 3). 스크립트는 클러스터를 바꾸는 명령을 **보여 주기만** 하고 실행하지 않는다.

## Objective

과제 문서 §10의 E1\~E5와 E5-H를 사람이 같은 절차로 반복할 수 있게 하고, 각 실험에서 주입·탐지·복구 시각과 오탐·미탐을 기록해 보고서의 "기능 검증 및 결과 분석"(25점)에 바로 쓸 수 있는 자료를 남긴다. 과제 문서가 "AI 검증 스크립트의 PASS만으로는 불충분"하다고 했으므로, 기록은 명령·원본 출력·화면을 근거로 한다.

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
6. **INDEX 갱신**: `docs/experiments/INDEX.md`의 표에 E1-b·E2-a\~c·E5-H 행을 더하고 절차서 링크를 단다. 상태는 "미실행" 그대로.

### Out of Scope

| 항목 | 담당 |
|---|---|
| 실험 실행, 장애 주입, 결과 판정 | 사람 |
| 탐지 규칙·임계값 조정 | 실험 뒤 사람 결정(ADR-006 D8 "실험 뒤 조정") |
| 보고서 본문 | 별도(제출물) |
| 토폴로지 증빙(L1\~L3) | TASK-014 |

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | E1\~E5·E1-b·E2-a\~c·E5-H 각 절에 목적·사전 확인·주입·기대 판정·복구·기록·롤백이 있다. INDEX "절차서에 넣을 조건"을 모두 반영했다 | 문서 검토(사람) |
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

## Evidence

Status는 `APPROVED`(2026-11-23, Human) 그대로다. DONE은 사람이 정한다(Playbook §4). PR·CI 링크와 head 커밋의 check run 결과는 구현 PR 본문에 있다.

### 로컬 실행 (darwin/arm64, go1.27.4, Python 3.15.2, shellcheck 0.11.0)

| 명령 | 결과 |
|---|---|
| `bash -n scripts/exp.sh`, `bash -n scripts/ob-traffic.sh` | 종료 코드 0 |
| `shellcheck -x scripts/exp.sh scripts/ob-traffic.sh` | 출력 없음, 종료 코드 0 (사람 승인 2026-11-23으로 Homebrew 설치) |
| 금지 명령 검사: heredoc 본문(출력 문구)을 뺀 실행 줄에서 `delete`·`scale`·`apply`·`kill`·`tc`·`nsenter`·`crictl`·`rollout`·`exec`·`patch`·`drain`·`cordon` 검색 | 일치 0건. `exp.sh`가 쓰는 kubectl 동사는 `get`, `top`뿐 |
| `python3 -I scripts/exp-summary.py --self-test` | 10개 테스트 `OK` |
| 문서 링크·앵커 검사 (`PROCEDURES.md`, `INDEX.md`) | 문제 0건 |
| `ruby -ryaml`로 `deploy/experiments/e4-deny-productcatalog.yaml` 구문 파싱 | 성공. `namespaceSelector`와 `podSelector`가 같은 `from` 항목 안(AND) |
| `gofmt -l .` / `go vet ./...` / `go test -race -count=1 ./...` | 출력 없음 / 0 / 전 패키지 `ok` (Go 코드는 바꾸지 않았다. 변경 전과 같음을 확인한 것) |

가짜 Hub API(Bearer 토큰 확인, `/summary`·`/incidents`·`/export`)와 가짜 `kubectl`로 `exp.sh`를 실제 실행해 확인한 것: `begin`(미실행 런·열린 Incident·60초 창·E4 같은 노드·E5 Hub/CoreDNS/로컬 노드·E5-H 비Hub·E2-c 원격 대상 거부, 토큰 오류 401), `mark`(`--at`, 잘못된 종류·시각 거부, 런 없음 거부, 종료 뒤 거부), `end`·`bundle`(열린 Incident 출력, 번들 저장), 기록 폴더 전체에 토큰 문자열이 없음. 그 폴더를 `exp-summary.py`가 읽어 표를 냄. `ob-traffic.sh`는 로컬 HTTP 서버로 `run`(UTC 줄, 주문 주기, SIGTERM 종료 시 끈 시각 출력)과 `burst`(요청 수·오류율·p50·p95)를 실행. 이 실행은 클러스터에 접근하지 않았다.

실행 중 찾아 고친 결함: (1) 런이 없을 때 `die`가 명령 치환 안에서만 종료돼 `/timeline`에 쓰려 함 → 치환마다 `|| exit 2`. (2) `burst`의 임시 폴더 정리 trap이 지역 변수를 참조 → 전역 변수.

### AC별 판정

| ID | 판정 | 근거 |
|---|---|---|
| AC1 | 구현 완료, **사람 검토 대기** | `PROCEDURES.md` 2\~10절이 E1·E1-b·E2-a·E2-b·E2-c·E3·E4·E5·E5-H 각각 목적·사전 확인·주입·기대 판정·복구·기록·롤백을 갖는다. 13절의 표가 INDEX "절차서에 넣을 조건"과 Q1\~Q5를 절 번호에 대응시킨다. 검토는 사람이 한다 |
| AC2 | 충족 (로컬 실행 로그) | 위 `bash -n`·`shellcheck`·금지 명령 검사. **CI(`ci.yml`)에는 shell 검사 단계가 없어 CI 판정은 없다** (`ci.yml`은 이 Task의 파일이 아니다) |
| AC3 | 충족 | `exp-summary.py --self-test`: 합성 기록 폴더(E2-a·E5·E1·E2-c·NORMAL·E5-H)에서 탐지 지연 10.0초(Suspected 7초가 아니라 DOWN 10초), 첫 신호 5.0초, 복구 시간 30.0초, 복구 감지 15.0초, Hub 시계 오프셋 보정(E5 17초→15초, 보정 끔이면 "초과"), 노드 Incident 아래 묶인 서비스, 미탐·초과·정상 1시간 오탐, E5-H 열린 Incident 이어짐·`hub_instance_id`·`PERSIST_GAP` 이벤트를 표 행 문자열까지 검사 |
| AC4 | 충족 (사람 실행 2026-11-23) | master-1에서 E2-a 1회를 절차서대로 실행. 기록 폴더와 요약 표가 만들어졌고, 요약 스크립트가 실제 `/api/v1/export` 번들을 오류 없이 읽었다. 아래 "AC4 드라이런 결과" |

### AC4 드라이런 결과 (사람 실행, 2026-11-23, master-1)

`exp.sh begin E2-a emailservice` → 트래픽 켠 채 `emailservice` Pod 삭제 → 새 Pod Ready를 `restored`로 기록 → `exp.sh end E2-a` → `exp-summary.py`. 기록 폴더는 master-1의 `docs/experiments/E2-a/2026-11-23-r1/`(14개 파일). 요약 표의 값:

| 첫 신호 | 탐지 확정 | 상한 | 판정 | 복구 시간 | 첫 정상 | 복구 확정 | 분류 | Incident / 주입 전 / 불일치 |
|---|---|---|---|---|---|---|---|---|
| 14.1초 | 15.1초 | 11초 | 초과 | 19.0초 | 복구 후 1초 | 52.1초 | `short_restart` | 1 / 0 / 0 |

이 결과는 E2-a 1회의 측정이다. 규칙·임계값 조정과 "초과"의 해석은 실험 뒤 사람이 정한다(ADR-006 D8). 해석 후보(종료 유예, 오류율 창, ADR-006 D2와 D6의 어긋남)는 `PROCEDURES.md` E2-a 절에 있다.

드라이런이 드러낸 것과 이 PR이 고친 것:

- 번들의 `recovered_at`이 `closed_at`과 같게 나온다. Hub의 `closedFromState`가 닫히기 직전 상태에 복구 시각이 없으면 닫힌 시각으로 대신하기 때문이다. 엔진의 첫 정상 시각은 `incident_closed` 이벤트의 `detail`에 있다. `exp-summary.py`가 그 값을 쓰고, 표에 "첫 정상 지연"과 "복구 확정 지연"을 나눠 보인다. **Hub 쪽 수정은 이 Task의 범위 밖이다(별도 Task 후보).**
- DB 연결 전 Hub는 메트릭을 메모리 15분만 갖는다. 시작 전 번들 기본값을 15분에서 10분으로 줄였고(`EXP_BEFORE_MIN`), 1시간 NORMAL에는 10분마다 중간 번들을 저장하라고 절차에 적었다(`PROCEDURES.md` 1.8).
- 삭제 직후 약 14초 동안 Probe가 실패하지 않았다. 원인은 미확인이다.

### 드라이런 절차 (참고, 완료)

1. 쉘 노드에 저장소를 최신으로 받는다. `python3`·`curl`이 있는지 `command -v`로 본다.
2. `KUBECTL="sudo k3s kubectl" scripts/exp.sh begin E2-a emailservice`를 실행해 `docs/experiments/E2-a/<날짜>-r1/`가 만들어지는지 본다(대시보드 토큰은 묻는 대로 입력).
3. `PROCEDURES.md` 4절대로 Pod를 지우고 `mark restored --at <새 Pod Ready 시각>`, `exp.sh end E2-a`.
4. Mac에서 `python3 -I scripts/exp-summary.py docs/experiments/E2-a/<폴더>` 출력이 AC4의 증거다.

### 남는 일·한계

- 요약 스크립트는 실제 `/api/v1/export` 응답을 AC4 드라이런에서 처음 읽었고 필드는 맞았다(`*` 없이 이벤트에서 확정 시각을 찾음). 다른 Incident 종류(노드·지연·의존 구간)와 E5-H 번들은 아직 실제 응답으로 읽어 보지 않았다.
- 오탐 후보는 후보다. 대상이 아닌 Incident가 실험의 연쇄인지 오탐인지는 사람이 판정한다.
- E1·E3·E2-c의 "실제 복구"는 엔진과 독립된 신호가 없어 복구 시작과 같다고 본다(`PROCEDURES.md` 12절).
- E4 정책의 Pod 선택자 `app: productcatalogservice`는 upstream 라벨 가정이다. 실험 직전 `--show-labels`로 확인하는 단계가 절차에 있다.
- E4 리허설(frontend가 차단 중 Ready가 되는지)과 E1 인터프리터 확인은 사람이 직접 해야 하는 단계다. 스크립트는 `exec`를 실행하지 않는다.
- 실행하지 않은 것: 클러스터 동작(Task가 금지), 실제 `/api/v1/export` 응답, CI(Push 전).

### Task 표와 다르게 한 곳 (검토 요청)

| 항목 | Task 문서 | 구현 | 이유 |
|---|---|---|---|
| 실행 노드 | `exp.sh`는 master-1에서 실행 | E5·E5-H는 **정지 대상이 아닌 노드**, E2-c·E3는 **대상 Pod가 있는 노드**에서 쉘을 연다. `begin`이 점검 | E5는 master-1을 정지하는데 거기서 돌리면 기록과 `kubectl`이 함께 죽는다. E2-c·E3는 `crictl`·`nsenter`를 대상 노드에서 쳐야 해서 `mark`를 같은 줄에 묶으려면 `exp.sh`도 거기 있어야 한다 |
| `mark` 종류 | `inject`·`recover`·`note` | `restored` 추가, `--at <UTC>` 추가 | Playbook §9의 "실제 복구"(엔진과 독립)와 "복구 시작"을 따로 적어야 지표 3개를 계산한다. `--at`은 Pod Ready 시각·Mac의 `burst` 시작 시각을 넣기 위해서다. 기록 시각(둘째 열)은 따로 남는다 |
| 서브커맨드 | `begin`·`mark`·`end` | `bundle`(번들 추가 저장, E5-H `hub-ready`·`pre-stop`), `commands`(명령 출력) 추가 | ADR-007 D5는 E5-a에서 새 Hub Ready 후 번들을 한 번 더 저장하라고 한다. 명령 출력은 Task의 "명령을 보여 준다" |
| `begin` 인자 | `begin <E#>` | `begin <E#> [대상]`, 실험 `NORMAL` 추가 | E4·E5·E5-H·E2-c·E3의 배치 점검과 요약 스크립트의 오탐 후보 판정에 대상이 필요하다. 정상 1시간(Q1) 런을 같은 도구로 기록한다 |
| 테스트 fixture | "테스트 fixture" | 별도 파일 없이 `exp-summary.py --self-test`가 합성 폴더를 임시 디렉터리에 만든다 | 파일 목록에 없는 fixture 파일을 추가하지 않으려고 |
| E4 정책 | "productcatalogservice Ingress 차단" | Agent(`observer-system`의 `component: agent`)는 허용 | 막으면 Probe가 연결 시간 초과가 되어 E4가 아니라 가용성 DOWN이 된다(ADR-006 D3 E4 모양: 헬스 정상 + 업무 호출 실패) |
| E2-c 정지 시간 | 1분 | 1분. 30초쯤에 분류가 "연결 거부"로 바뀔 수 있음을 절차에 적음 | ADR-002 V4: readiness `failureThreshold 3 × periodSeconds 10`이 지나면 endpoint에서 빠진다 |

### DONE 판정 (2026-11-23, Human)

- AC1: 사람 검토 완료. 위 "Task 표와 다르게 한 곳" 7건(실행 노드, `restored`·`--at`, `bundle`·`commands`, `begin` 대상 인자와 `NORMAL`, 내장 self-test, E4 정책의 Agent 허용, E2-c 분류 변화 메모)을 모두 받아들인다.
- AC2·AC3: 로컬 실행 로그와 `--self-test`. AC4: master-1 드라이런([#70](https://github.com/leeon3345/k3s-ha-observer/pull/70), 머지 `15e8f5b`, CI `verify` success).
- 1.4절에 기록 폴더를 노드에서 Mac으로 가져오는 단계를 더했다(이 DONE 커밋과 같은 PR).
- 이 Task 밖으로 넘긴 것:
  - 드라이런 기록 폴더 `docs/experiments/E2-a/2026-11-23-r1/`의 저장소 반영(사람, 1.4절 5\~7번).
  - Hub 번들의 `recovered_at`이 `closed_at`으로 대신 채워지는 문제(`internal/hub/incidents.go` `closedFromState`). 주석의 "두 번 수신 이상 늦지 않다" 전제가 오류율 창(ADR-006 D4-1·D6) 때문에 깨진다. → 2026-11-23 수정(`fix/hub-recovered-at`): 엔진 닫힘 이벤트에 `RecoveredAt` 필드를 싣고 Hub가 그 값을 쓴다. 클러스터 반영은 이미지 재빌드·배포 뒤.
  - ADR-006 D2("UP이 되면 바로 닫힌다")와 D6(구현)의 어긋남. → 2026-11-23 사람 결정: D6를 따른다. ADR-006 D2 문구와 변경 이력 수정.
