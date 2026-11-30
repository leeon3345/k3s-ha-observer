# 실험 절차서 (E1\~E5, E1-b, E2-a·E2-b, E5-H)

- 근거: [TASK-013](../tasks/completed/TASK-013-experiment-procedures.md), [experiments/INDEX.md](INDEX.md) "절차서에 넣을 조건", [ADR-005](../decisions/ADR-005-heartbeat-node-failure.md) D3, [ADR-006](../decisions/ADR-006-detection-engine.md) D1\~D8, [ADR-003](../decisions/ADR-003-metrics-collection-path.md) V6, [ADR-007](../decisions/ADR-007-storage-durability.md) D5, [ADR-011](../decisions/ADR-011-observed-communication.md) D6, [Playbook §9](../../ENGINEERING_PLAYBOOK.md#9-검증과-증거)
- 장애 주입과 복구 조치는 **사람이 실행**한다(Playbook §7 Level 3, §7.4, §7.5). 이 문서의 스크립트는 클러스터를 바꾸지 않는다. 명령을 보여 주고, 사람이 친 시각을 기록하고, Hub에서 증거 번들을 내려받는다.
- 실험 실행은 TASK-012 머지·배포 뒤, E5-H 실행은 TASK-015 머지 뒤다(TASK-013 선행 항목).

## 0. 준비물

| 무엇 | 어디서 | 비고 |
|---|---|---|
| `scripts/exp.sh` | **정지되지 않는 노드**의 쉘 | 저장소가 그 노드에 체크아웃돼 있어야 한다. `KUBECTL="sudo k3s kubectl"`을 쓰는 노드면 앞에 붙인다 |
| `scripts/ob-traffic.sh` | Mac | `curl`만 쓴다. `OB_BASE=http://<노드 IP>:30349`(필수) |
| `scripts/exp-summary.py` | Mac | `python3`만 쓴다 |
| 대시보드 토큰 | 사람이 보관 중인 값 | `exp.sh`가 실행할 때마다 묻는다. 파일·인자·환경 변수에 두지 않는다 |
| `python3`, `curl` | 위 쉘 노드 | `exp.sh`가 JSON과 시각 계산에 쓴다 |

**어느 노드에서 실행하나.** E5는 master-1(2026-11-20 기준 Hub·CoreDNS가 없는 노드)을, E5-H는 Hub 노드(master-3 선호)를 정지한다. 정지 대상 노드에서 `exp.sh`를 돌리면 기록과 `kubectl`이 함께 죽는다. 그래서 **E5·E5-H는 정지 대상이 아닌 노드에서 쉘을 연다**(`exp.sh begin`이 거부한다). **E2-c·E3는 반대로 대상 Pod가 있는 노드**에서 쉘을 연다. `crictl`과 `nsenter`를 그 노드에서 쳐야 하고, 주입 명령과 `mark`를 한 줄로 묶어 기록 오차를 줄이려면 `exp.sh`도 같은 노드에 있어야 한다(`begin`이 점검한다. 대상 노드는 이 실험에서 정지하지 않는다). E1·E1-b·E2-a·E2-b·E4는 어느 노드든 된다. **한 실험의 begin\~end는 같은 노드에서 끝낸다.**

**조회 주소.** 기본은 `http://127.0.0.1:30080`(NodePort 30080, ADR-009 D5). 응답이 없으면 `OBSERVER_QUERY_URL=http://<노드 IP>:30080`으로 바꾼다. 정지될 노드의 주소는 쓰지 않는다.

**기록 폴더.** `docs/experiments/<E#>/<UTC 날짜>-r<N>/`. `exp.sh begin`이 만든다. 한 실험을 여러 번 하면 `-r1`, `-r2`, `-r3`이 된다.

**자동 실행 스크립트(TASK-018).** `scripts/exp/e0-baseline.sh`\~`e5-node.sh`가 이 절차(주입·탐지 대기·복구·오탐/미탐 기록)를 Mac에서 한 줄로 실행한다. 결과는 `docs/experiments/<E#>/runs/<UTC시각>/`에 쌓인다(`<E#>`는 E0, E1, E2-a, E2-b, E3, E4, E5). 사용법과 처음 실행 순서는 [scripts/exp/README.md](../../scripts/exp/README.md)다. 실험 번호는 스크립트 기준이다(2026-11-28 사람 결정): **E2-a 서비스 중지**(Pod 삭제·scale 0 두 변형, `e2-stop.sh`), **E2-b 응답 없음**(SIGSTOP, `e2-hang.sh`). 이전 번호는 E2-a Pod 삭제, E2-b 지속 중단, E2-c 먹통이다. 수동 기록기 `scripts/exp.sh`·`scripts/exp-summary.py`는 이 번호 정리에서 바꾸지 않았으므로 **`exp.sh mark`에는 이전 번호를 쓴다**(4\~6절의 명령이 그렇다: Pod 삭제 E2-a, scale 0 E2-b, SIGSTOP E2-c). 아래 절은 수동 절차이고 대상·방식은 스크립트와 같다.

## 1. 공통 절차

### 1.1 시각 5개와 `mark`

Playbook §9의 5개 시각을 한 시계(UTC)로 남긴다. 탐지 지연은 **확정 시각**(DOWN·WARN·Unreachable)으로 재고, 첫 이상 신호 시각도 함께 적는다(ADR-006 Context).

| 시각 | 누가 남기나 | 어떻게 |
|---|---|---|
| 장애 주입 | 사람 | `exp.sh mark <E#> inject` |
| 첫 이상 신호 | Hub | Incident의 `first_signal_at` (번들) |
| 탐지 확정 | Hub | `incident_opened`·`incident_updated` 이벤트의 `to`가 `down`·`warn`·`unreachable`이 된 시각 (번들). Suspected로 열린 시각이 아니다 |
| 복구 시작 | 사람 | `exp.sh mark <E#> recover` (복구 조치를 친 시각). 조치가 없으면(Pod 삭제 뒤 자동 재시작 등) 표시하지 않는다. 요약이 주입 시각을 쓴다 |
| 실제 복구 | 사람 | `exp.sh mark <E#> restored [--at <시각>]`. **탐지 엔진과 독립된 기준**이다: Pod Ready 전환 시각, 노드 Ready 전환 시각, `ob-traffic.sh run`의 첫 `200`. 즉시 되돌려지는 주입(E1·E3)은 독립 신호가 없어 `recover`와 같다고 보고 표시하지 않는다(한계, 12절) |
| 복구 감지 | Hub | Incident의 `closed_at` (번들) |

`mark`의 `note`는 메모다. `--at <UTC>`로 이미 지난 시각을 넣을 수 있다(Pod Ready 전환 시각, `ob-traffic.sh burst`가 출력한 시작 시각). `--at`을 쓰면 `timeline`의 두 번째 열(기록한 시각)과 첫 번째 열(사건 시각)이 달라진다.

**주입 시각의 기록 오차 (Q3).** 스크립트는 주입 명령을 실행하지 않는다. 주입 시각은 사람이 `mark`를 친 시각이라 오차가 생긴다.

- 권장: 한 줄로 `scripts/exp.sh mark <E#> inject && <주입 명령>`. `mark`가 먼저 끝나므로 기록 시각이 실제 주입보다 **이르다**(수백 ms\~1초). 탐지 지연이 그만큼 길게 나온다(보수적 쪽).
- UTM 버튼처럼 한 줄로 못 묶는 주입(E5)은 `mark`를 먼저 치고 곧바로 누른다. 1\~3초 이르다.
- 주입 명령을 친 뒤에 `mark`를 치면 수 초 늦어 탐지 지연이 **짧게** 나온다. 하지 않는다.
- E1-b는 Mac에서 주입하므로 `ob-traffic.sh burst`가 출력하는 시작 시각을 `--at`으로 넣는다. 두 컴퓨터의 시계 차이가 오차에 더해진다(1.4).

### 1.2 실험 전 (모든 실험)

1. **VM 3대가 모두 켜져 있는지**, UTM 호스트(Mac)가 **잠자기에 들어가지 않게** 했는지 확인한다. 일시정지된 VM은 시계와 Heartbeat를 함께 왜곡한다([baseline §3-9, §4](../baseline/cluster-baseline.md)).
2. 대시보드가 정상인지 본다: 노드 3/3 Healthy, 서비스 모두 UP, 열린 Incident 0, "관측자 재시작 후 유예 중" 없음. 정상 화면을 스크린샷으로 남긴다(`screenshot-before.png`).
3. Hub가 가동한 지 **10분 이상**이어야 한다. 지연 기준선은 최근 10분의 정상 값으로 학습한다(ADR-006 D4 기준선). 그 전에는 초기값(연결·헬스 10ms, 업무 호출 25ms)이 쓰인다.
4. **트래픽을 켠다**(Mac): `OB_BASE=http://<노드 IP>:30349 scripts/ob-traffic.sh run`. 홈·상품 화면과 가끔 장바구니·주문을 보낸다(ADR-011 D6). 출력되는 켠 시각을 `exp.sh mark <E#> note --at <시각> "traffic on"`으로 남긴다. 이 로그(`OB_LOG=<파일>`)는 "실제 복구"의 독립 증거로도 쓴다.
5. 노드 시계 오차를 각 노드에서 `timedatectl timesync-status`로 읽고 `exp.sh mark <E#> note "clock master-2 offset +0.3ms"`처럼 남긴다. 쉘 노드의 값은 `begin`이 저장한다. Hub와 쉘 노드의 차이는 `begin`이 재서 `meta.txt`에 넣는다(`hub_clock_offset_ms`). 2초를 넘으면 경고한다. 노드 시계가 Hub와 2초 넘게 다르면 대시보드에 "시계 오차"가 뜬다(ADR-005 D5).
6. `scripts/exp.sh begin <E#> [대상]`을 실행한다.
   - Hub·`kubectl`에 닿는지, **앞 실험의 Incident가 모두 닫혔고 재발 표시 창 60초(ADR-006 D6)가 지났는지** 확인한다. 아니면 멈춘다.
   - `kubectl get pods -A -o wide`(Pod 배치 재기록), 노드 상태, `top`, Hub·CoreDNS 위치, 시계를 저장한다.
   - **실험 시작 직전 번들**을 저장한다(`bundle-before.json`, ADR-007 D5 필수). 시작 전 10분을 담는다(`EXP_BEFORE_MIN`). Hub는 DB 연결 전에는 메트릭을 메모리 15분만 갖는다(1.8).
   - E4는 frontend와 대상이 **다른 노드**인지, E5는 대상 노드에 Hub·CoreDNS가 **없는지**, E5-H는 대상이 Hub 노드인지 점검한다.
   - 끝에 그 실험의 명령을 출력한다(`exp.sh commands <E#>`와 같다).

### 1.3 실험 중

- 주입 → 대시보드를 보며 탐지를 기다린다 → 정해진 시간 뒤 복구. 복구 전·후 **대시보드 스크린샷**(`screenshot-during.png`, `screenshot-after.png`)을 남긴다.
- 중간에 눈에 띈 것은 `exp.sh mark <E#> note "..."`로 남긴다(예: 분류가 바뀐 시각, 재시작 횟수).
- 실험 중 다른 변경을 하지 않는다. 클러스터 설정·정책·배포 변경 금지.

### 1.4 실험 후

1. 복구 감지를 기다린다. 대시보드에서 모든 Incident가 닫혔는지 본다(WARN으로 강등돼 최대 약 1분 더 열려 있을 수 있다, ADR-006 D4-1).
2. 트래픽을 끄고(Ctrl-C) 출력된 끈 시각을 `mark note --at <시각> "traffic off"`로 남긴다. `end` 뒤에는 `mark`가 거부되므로 `end` 전에 한다.
3. `scripts/exp.sh end <E#>`: 열린 Incident를 출력하고, 실험 구간 번들(`bundle-run.json`, 시작 5분 전부터 지금까지 — 앞뒤 정상 구간 포함, Q1)과 배치 사후 기록을 저장한다.
4. **6시간 안에** 번들을 저장해야 한다(ADR-007 D5). 상세 원본은 6시간 뒤 만료된다. 단 **Hub에 DB가 연결되기 전(TASK-015 전)에는 메모리 15분뿐이다**(1.8). 그동안에는 `end`를 마지막 사건 뒤 바로 한다. Incident가 `end` 뒤에 닫혔다면 `exp.sh bundle <E#> after`로 다시 받는다(`end` 뒤에도 쓸 수 있다. 가장 최근 런의 기록 폴더에 `bundle-after.json`으로 저장하고 `timeline`에 메모를 더한다).
5. 기록 폴더를 실험한 노드에서 Mac 저장소로 가져온다. Mac에서 `scp -r <사용자>@<노드 IP>:<노드의 저장소 경로>/docs/experiments/<E#>/<폴더> docs/experiments/<E#>/` (노드 IP는 baseline §2.1: master-1 `192.168.64.11`, master-2 `.12`, master-3 `.13`). E5·E5-H는 정지하지 않은 노드, E2-c·E3는 대상 Pod가 있던 노드에 폴더가 있다.
6. Mac에서 `python3 -I scripts/exp-summary.py docs/experiments/<E#>/<폴더>`로 표를 만든다.
7. 기록 폴더를 검토하고 커밋한다. 토큰·자격 증명이 파일에 없는지 확인한다. `kubectl` 출력은 정제한다(Playbook §9 "원본 출력(정제 후)").

### 1.5 오탐·미탐 측정

- **오탐 (Q1)**: 실험이 없는 정상 **1시간**을 따로 한 번 측정한다: `exp.sh begin NORMAL` → 트래픽을 켠 채 1시간 아무것도 하지 않음 → `exp.sh end NORMAL`. DB 연결 전에는 1시간 동안 메트릭 그래프 구간이 메모리 15분을 넘어 사라지므로 10분마다 `exp.sh bundle NORMAL m10`, `m20`, … 으로 중간 번들을 저장한다(1.8). 그 구간에 열린 Incident 수가 오탐 후보다(`exp-summary.py`가 센다). 1시간에 1건 이상이면 ADR-006 D4 조정 규칙(지연 연속 3회)을 실험 뒤 사람이 검토한다.
- **실험마다 앞뒤 5분**의 정상 구간도 본다. `begin` 이후 첫 5분은 주입하지 않고 기다리고, `end` 번들은 시작 5분 전부터 담는다. 주입 전에 열린 Incident와 대상이 아닌 Incident는 "오탐 후보"로 표에 센다. 판정은 사람이 한다.
- **미탐**: 주입했는데 `end`까지 대상의 확정(DOWN·WARN·Unreachable)이 없음. "예상 지연 상한"을 넘겨 확정된 것은 미탐이 아니라 **초과**로 따로 센다. Suspected만 열리고 확정이 없으면 "Suspected만"으로 센다.

### 1.6 실험 사이

앞 실험의 Incident가 **모두 닫히고 60초**가 지난 뒤 다음 실험을 시작한다(`exp.sh begin`이 점검). 정지·삭제·스케일로 바꾼 것을 되돌렸는지 확인한다: 모든 Pod Ready, 노드 3/3 Ready. 배치가 바뀌었으면 `begin`이 새로 기록한다.

### 1.7 반복과 순서 (Q5)

각 실험 3회. 탐지 지연의 평균·최대를 낼 수 있는 최소 횟수다. 시간이 부족하면 E1·E2-a·E5만 3회, 나머지는 1회. 권장 순서:

NORMAL(1시간) → E1 → E1-b → E2-a → E2-b → E2-c → E3 → E4 → E5 → E5-H

E5·E5-H는 노드를 정지하므로 맨 뒤에 둔다.

### 1.8 DB 연결 전 Hub의 보존 범위

TASK-015 전의 Hub는 DB가 없다(번들 `notes`: "memory only ... storage degraded", 대시보드 "저장 지연" 표시). 번들은 Hub 메모리만 담는다.

- **메트릭 시계열은 최근 15분**이다. 더 오래된 구간은 번들 `gaps`에 `older than the memory retention (15m0s)`로 나온다. 실험이 짧으면(E1·E2·E3·E4·E5, 약 5분) 문제없다. 시작 전 번들을 15분으로 요청하면 경계가 조금 모자라 gap이 하나 남는다. 그래서 `EXP_BEFORE_MIN` 기본값이 10분이다.
- Incident와 이벤트는 메모리에 닫힌 Incident 1000개, 이벤트 2000개까지 남는다(`internal/hub/incidents.go`). 정상 1시간의 오탐 수는 이 범위에서 세지만, 그래프 증거는 중간 번들이 없으면 마지막 15분뿐이다.
- Hub가 재시작하면 메모리는 사라진다. ADR-007 D5의 "6시간 안에 번들"은 DB가 연결된 뒤의 이야기다. 그때까지는 `end`를 바로 한다.
- 이 상태는 `exp.sh begin`이 `note: storage is lagging (observer, not a target)`로 보여 준다. 대상 장애가 아니라 관측자 상태다.

### 1.9 대상 서비스

| 실험 | 기본 대상 | 이유·대안 |
|---|---|---|
| E2·E3 | `currencyservice` | 홈 화면이 지나는 서비스(product·currency·cart·ad, redis; ADR-002 D8)다. 홈 업무 호출로 frontend까지 영향이 전파돼 frontend 의존 구간 표시(ADR-006 D7)를 함께 검증할 수 있다. 그 의존 구간 Incident는 "연관 표시"로 분류하고 오탐으로 세지 않는다(사람 결정 2026-11-28, TASK-018) |
| E1 | `recommendationservice` | python3가 있고 CPU limit이 있다(200m). 대안: `currencyservice`(Node) |
| E4 | `productcatalogservice` (frontend 홈이 지남) | |
| E5 | master-1 | 2026-11-20 기준. 실험 직전 `begin`이 재확인한다 |
| E5-H | Hub 노드 (master-3 선호) | |

Namespace는 `online-boutique`, 서비스 한도·포트는 [baseline §2.3](../baseline/cluster-baseline.md)이다.

---

## 2. E1 — CPU 과부하

**목적.** 컨테이너 CPU가 한도의 80%에 연속 3샘플 닿으면 자원 WARN이 열리는지, 근거에 `psi`와 CPU limit이 남는지 본다(ADR-006 D5, ADR-003 V6).

**사전 확인.**
1. 인터프리터가 있는 대상 컨테이너인지 **직접 실행해서** 확인한다. 최소 이미지에는 `which`가 없을 수 있다.
   ```bash
   kubectl -n online-boutique exec deploy/recommendationservice -- python3 --version
   ```
   결과를 `mark E1 note "python3 3.x 확인"`으로 남긴다. 실행되지 않으면 다른 후보를 쓴다.
2. 임시 디버그 컨테이너(`kubectl debug`)는 쓰지 않는다. 대상 컨테이너의 CPU를 올리지 않는다.
3. 대시보드에서 대상의 CPU가 퍼센트로 보이는지 본다(limit 있음: recommendationservice 200m).

**주입.** 대상 컨테이너 안에서 120초 뒤 스스로 끝나는 부하를 돈다. 뒤의 `mark`는 부하가 끝난 시각이다.
```bash
scripts/exp.sh mark E1 inject && kubectl -n online-boutique exec deploy/recommendationservice -- python3 -c "import time; e=time.time()+120; exec('while time.time()<e: pass')" ; scripts/exp.sh mark E1 recover "load ended"
```

**기대 판정.**

| 항목 | 값 |
|---|---|
| Incident | 종류 `resource_cpu`, 대상 컨테이너, WARN |
| 규칙 | 컨테이너 CPU / limit ≥ 80%, 연속 3샘플 |
| 근거 | `psi`(`some.avg10`)와 CPU limit 값 |
| 예상 지연 상한 | **30초**(ADR-003 V6, ADR-006 V3). kubelet 갱신이 약 6초라 샘플 간격이 벌어진다 |
| 30초 초과 | 실험 뒤 사람이 ADR-006 D5 조정 규칙(연속 2샘플)을 검토한다 |

**복구.** 부하는 120초 뒤 끝난다. 닫기: 컨테이너 CPU 70% 미만 연속 2회(ADR-006 D6). `restored`는 따로 표시하지 않는다(독립 신호 없음).

**기록.** 시각 5개(복구 시작=부하 종료), 대시보드 CPU %, `psi`·limit 근거 화면, 같은 시각 `kubectl top pod`(참고), 스크린샷.

**롤백.** 필요 없다. `exec`를 도중에 끊어 프로세스가 남았다고 의심되면 `kubectl -n online-boutique delete pod <pod>`가 마지막 수단이다(실험은 중단하고 이유를 note로 남긴다).

## 3. E1-b — 요청 폭주·드롭 (구두 요구)

**목적.** 구두 요구 "요청 폭주로 드롭 발생"을 오류율(ADR-006 D4-1) 또는 지연 WARN으로 보일 수 있는지 측정한다.

**사전 확인.** Mac에서 `OB_BASE`의 NodePort가 응답하는지(`curl -s -o /dev/null -w '%{http_code}\n' $OB_BASE/`). `OB_BASE`는 실험 내내 켜져 있는 노드여야 한다. `ob-traffic.sh run`은 끄고 돌려도, 켜 둬도 된다(켜 두면 기록에 적는다).

**주입.** Mac에서 동시 요청을 보낸다.
```bash
OB_BASE=http://192.168.64.12:30349 scripts/ob-traffic.sh burst 30 60     # 동시 30, 60초
```
출력되는 시작·종료 시각을 쓰는 노드의 쉘에서 기록한다.
```bash
scripts/exp.sh mark E1-b inject  --at <burst start>
scripts/exp.sh mark E1-b recover --at <burst end>
```

**기대 판정.** 통과 기준은 없다. 측정한다.

| 항목 | 값 |
|---|---|
| 오류율 WARN | 서비스 × 지점의 최근 1분 Probe 실패율 20% 이상인 곳이 2곳 이상 → 가용성 Incident의 WARN(오류율) |
| 지연 WARN | 기준선 × 3 이상이면서 +50ms 이상, 2곳 이상 연속 2회 |
| 예상 지연 상한 | 측정 |

주의: 동시 30으로 **아무 Incident도 안 열릴 수 있다**. 그 경우 "탐지 규칙의 조건에 부하가 닿지 않았다"인지 "탐지가 놓쳤다"인지 가르려면 대시보드의 서비스별 오류율·응답 시간 값을 스크린샷으로 남긴다. 값이 규칙 기준(20%, 기준선×3+50ms)에 못 미치면 동시 수를 올려(예: 30 → 60 → 100) 같은 방식으로 다시 하고 각 시도를 별도 런으로 기록한다. frontend의 CPU limit이 200m이라 동시 요청이 frontend 자체를 먼저 포화시킬 수 있다. 그 사실도 기록한다.

**복구.** 부하는 `<초>` 뒤 스스로 끝난다. 닫기: 2곳 이상에서 1분 오류율 10% 미만이면서 최근 연속 2회 실패 없음(ADR-006 D4-1). WARN(오류율)이 복구 뒤 최대 약 1분 더 열려 있을 수 있다.

**기록.** `burst` 출력(요청 수, 비-2xx 수, 무응답 수, p50·p95), 시각, 대시보드 오류율·응답 시간, 스크린샷.

**롤백.** 없다. 중단은 Ctrl-C.

## 4. E2-a — 서비스 중지 (Pod 삭제 변형)

`exp.sh` ID: E2-a.

**목적.** 단일 Pod를 지웠을 때 서비스 중단을 탐지하고 원인을 "연결 거부"로 분류하는지, 단기 재시작 규칙이 동작하는지 본다(ADR-006 D2·D3).

**사전 확인.** 대상 Pod 1개의 이름과 노드: `kubectl -n online-boutique get pods -o wide | grep currencyservice`. 대상 Deployment의 replica가 1인지 확인한다.

**주입.**
```bash
scripts/exp.sh mark E2-a inject && kubectl -n online-boutique delete pod <pod>
```

**기대 판정.**

| 항목 | 값 |
|---|---|
| Incident | 가용성 DOWN. 분류 `process_stopped_or_no_backend`("연결 거부") **또는** `short_restart`(단기 재시작) |
| 규칙 | 2곳 이상이 각각 연속 2회 실패. 또는 실패 Probe 1회 이상 + 앞뒤 10초 안 Pod 교체(UID 변경)·`restartCount`·Ready False (보조 규칙) |
| 예상 지연 상한 | **11초**(연결 거부처럼 바로 실패). 단기 재시작 규칙은 첫 실패 직후에 열 수 있다 |
| 닫기 | UP이 되면 바로(단기 재시작) 또는 연속 2회 정상 |

**첫 실측 (2026-11-23, master-1에서 1회, AC4 드라이런).** 이 값들로 규칙을 조정하지 않는다. 실험 뒤 사람이 정한다(ADR-006 D8).

| 시각 (주입 표시 기준) | 값 |
|---|---|
| 첫 실패 지점 / Suspected | +14.2초 |
| DOWN 확정 (2곳 실패) | +15.2초 (첫 실패 1초 뒤) |
| 새 Pod Ready (`restored`) | +19.0초 |
| 첫 정상 결과 (이벤트의 `recovered at`) | +20초 (Ready 1초 뒤) |
| Incident 닫힘 | +71.2초 (Ready 52초 뒤) |

- **첫 신호가 상한(11초)보다 늦다.** 실패가 시작된 것은 주입 표시 14초 뒤다. 삭제 직후 약 14초 동안은 Probe가 모두 성공했다. 원인은 확인하지 못했다. 가설: 삭제된 Pod가 종료 유예 동안 계속 응답했다. 다음 런에서 `kubectl get pods -w`를 다른 터미널에 띄워 옛 Pod의 `Terminating` 구간을 같이 기록하면 가를 수 있다. 가설이 맞다면 "주입 → 확정"에는 종료 유예가 섞인다. 유예 없이 지우는 `--grace-period=0 --force`는 주입 방식이 달라지므로 쓸지는 사람이 정한다.
- **엔진은 첫 실패 뒤 1초에 DOWN을 확정했다.** 지연의 대부분은 실패가 시작되기 전이다.
- **닫힘이 Pod Ready 52초 뒤다.** 서비스는 +24초에 UP이 됐지만 Incident는 `short_restart`로 열린 채 남았고, 1분 오류율이 10% 아래로 내려가는 +71초에 닫혔다(master-1 17%, master-2·3 8%). ADR-006 D6·D4-1의 닫기 규칙(2곳 이상 오류율 10% 미만)대로다. 다만 ADR-006 D2는 단기 재시작 Incident가 "UP이 되면 바로 복구로 닫힌다"고 쓴다. 이 둘이 어긋난다. 구현은 D6을 따랐다. 어느 쪽으로 맞출지는 사람이 정한다.
- **번들의 `recovered_at`은 닫힌 시각과 같게 나온다.** Hub가 닫히기 직전 상태에 복구 시각이 없으면 닫힌 시각으로 대신하기 때문이다(`internal/hub/incidents.go`). 엔진의 첫 정상 시각은 `incident_closed` 이벤트의 `detail`("recovered at …")에 남는다. `exp-summary.py`는 그 값을 쓴다. Hub 쪽 수정은 이 Task의 범위가 아니다.

**복구.** 조치 없음(Deployment가 새 Pod를 만든다). `recover`는 표시하지 않는다(요약이 복구 시작=주입으로 본다). 실제 복구는 새 Pod의 Ready 전환 시각이다.
```bash
kubectl -n online-boutique get pods | grep currencyservice
kubectl -n online-boutique get pod <새 pod> -o jsonpath='{.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
scripts/exp.sh mark E2-a restored --at <그 시각>
```

**기록.** 시각 5개, 분류, Pod UID·`restartCount` 변화, 스크린샷(장애 중·복구 후).

**롤백.** 필요 없다. 새 Pod가 Ready가 되지 않으면(이미지 풀 실패 등) 실험을 중단하고 원인을 note로 남긴다.

## 5. E2-a — 서비스 중지 (scale 0 변형)

`exp.sh` ID: E2-b (이전 번호).

**목적.** 서비스가 일정 시간 없을 때 DOWN을 유지하고, 복구 뒤 2회 정상이면 닫히는지 본다.

**주입.**
```bash
scripts/exp.sh mark E2-b inject && kubectl -n online-boutique scale deploy/currencyservice --replicas=0
```
약 **2분** 기다린다.

**기대 판정.**

| 항목 | 값 |
|---|---|
| Incident | 가용성 DOWN. 분류 `process_stopped_or_no_backend` |
| 규칙 | 2곳 이상 × 연속 2회 연결 거부. Ready Pod 없음이 K8s 근거로 함께 남는다 |
| 예상 지연 상한 | **11초** |
| 닫기 | 복구 뒤 연속 2회 정상 |

원인 분류 "연결 거부"는 프로세스 중단과 받을 백엔드 없음을 구분하지 못한다(ADR-006 Consequences). 이 실험이 그 한계를 보여 준다. 보고서에 쓴다.

**복구.**
```bash
scripts/exp.sh mark E2-b recover && kubectl -n online-boutique scale deploy/currencyservice --replicas=1
kubectl -n online-boutique rollout status deploy/currencyservice
kubectl -n online-boutique get pod <새 pod> -o jsonpath='{.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
scripts/exp.sh mark E2-b restored --at <그 시각>
```

**기록.** 시각 5개, 분류와 K8s 근거(Ready Pod 수), 스크린샷.

**롤백.** 중단하려면 `scale ... --replicas=1`(복구 명령과 같다).

## 6. E2-b — 응답 없음 (SIGSTOP, 구두 요구: 무한루프)

`exp.sh` ID: E2-c (이전 번호).

**목적.** 프로세스는 살아 있고 연결은 받지만 응답하지 않는 상태를 "응답 없음"으로 분류하는지 본다(ADR-002 V4, ADR-006 D3).

**사전 확인.** 대상 이미지가 distroless라 `kubectl exec`로 들어갈 수 없다(TASK-006 AC5가 같은 이유로 `crictl`을 썼다). **대상 Pod가 뜬 노드**의 쉘에서 `exp.sh begin E2-c <서비스>`부터 한다(0절). Pod 이름과 노드는 `get pods -o wide`로 본다.

**주입.** (대상 노드에서)
```bash
cid=$(sudo k3s crictl ps | awk '/<pod 이름>/ {print $1; exit}')
pid=$(sudo k3s crictl inspect --output go-template --template '{{.info.pid}}' "$cid")
echo "$pid"                       # 비어 있지 않은지 본다
scripts/exp.sh mark E2-c inject && sudo kill -STOP "$pid"
```
약 **1분** 기다린다.

**기대 판정.**

| 항목 | 값 |
|---|---|
| Incident | 가용성 DOWN. 분류 `unresponsive`("응답 없음") |
| 규칙 | 연결 성공 + 헬스 제한 시간 초과(2초)가 2곳 이상 × 연속 2회 |
| 예상 지연 상한 | **13초** |

**주의 — 분류가 바뀔 수 있다.** 정지 뒤 약 30초(readiness `failureThreshold 3 × periodSeconds 10`)가 지나면 Pod가 NotReady가 되어 endpoint에서 빠지고, Probe 결과가 `연결 거부`로 바뀐다. 그러면 서비스 장애(E2-a·b)와 구분되지 않는다(ADR-002 V4 기록). 분류가 `unresponsive`에서 `process_stopped_or_no_backend`로 바뀌는 시각을 `note`로 남긴다. 컨테이너가 liveness 실패로 재시작되면(`restartCount` 증가) 그것도 남긴다. 1분 유지 동안 이 변화를 관찰하는 것이 이 실험의 일부다.

**복구.**
```bash
scripts/exp.sh mark E2-c recover && sudo kill -CONT "$pid"
```
`restored`는 `recover`와 같다(`SIGCONT`로 즉시 응답한다). Pod가 NotReady가 됐었다면 Ready 전환 시각을 `restored --at`으로 남긴다.

**기록.** 시각 5개, 분류와 분류가 바뀐 시각, `restartCount`, 스크린샷.

**롤백.** `sudo kill -CONT "$pid"`. 잊었다면 `kubectl -n online-boutique delete pod <pod>`(실험 중단).

## 7. E3 — 통신 지연

**목적.** 대상으로 가는 통신에 지연이 생겼을 때 지연 WARN이 열리는지, 어느 값(연결·헬스·업무 호출)이 늘어나는지 본다(ADR-006 D4, ADR-002 Consequences).

**주입 위치 (Q2).** **대상 Pod의 netns**(노드에서 `nsenter`). 이유: 그 Pod의 통신에만 걸리고 다른 서비스·Agent 전송에 영향이 없다. 노드 NIC에 걸면 그 노드의 모든 Pod와 Agent 전송까지 늦어져 E3 단독 분석이 섞인다. `tc netem`을 Pod의 `eth0` root에 걸면 **Pod에서 나가는 패킷**(SYN-ACK, 헬스 응답, 그 Pod가 보내는 요청)이 200ms 늦어진다. 들어오는 패킷은 늦추지 않으므로 Probe의 연결 시간과 헬스 응답 시간이 각각 약 200ms 늘어난다. 대상이 홈 경로 밖이면 업무 호출 응답은 변하지 않는다.

**사전 확인.**
1. 쉘은 **대상 Pod가 뜬 노드**에서 연다(0절). 그 노드에서 `modinfo sch_netem`이 되는지(baseline: 3노드 모두 사용 가능).
2. Hub가 가동한 지 10분 이상(기준선 학습, 1.2).
3. Pod netns의 인터페이스 이름: `sudo nsenter -t "$pid" -n ip -br link` (보통 `eth0`).

**주입.** (대상 노드에서; `pid` 구하기는 E2-c와 같다)
```bash
modinfo sch_netem > /dev/null && echo netem-available
sudo nsenter -t "$pid" -n ip -br link
scripts/exp.sh mark E3 inject && sudo nsenter -t "$pid" -n tc qdisc add dev eth0 root netem delay 200ms
```
약 **2분** 기다린다.

**기대 판정.**

| 항목 | 값 |
|---|---|
| Incident | 종류 `latency`, 대상 서비스, WARN. DOWN은 열리지 않아야 한다(연결 제한 시간 2초 미만) |
| 규칙 | 연결·헬스 응답 시간 중 어느 하나가 기준선 × 3 이상이면서 기준선 + 50ms 이상, 2곳 이상이 각각 연속 2회 |
| 예상 지연 상한 | 측정. 15초를 넘으면 ADR-006 V2 조정 규칙을 실험 뒤 검토한다 |

**복구.**
```bash
scripts/exp.sh mark E3 recover && sudo nsenter -t "$pid" -n tc qdisc del dev eth0 root
sudo nsenter -t "$pid" -n tc qdisc show dev eth0        # netem 줄이 없어야 한다
```
닫기: 2곳 이상이 기준선 × 2 미만 또는 기준선 + 25ms 미만, 연속 2회(ADR-006 D6). `restored`는 따로 표시하지 않는다(독립 신호 없음).

**기록.** 시각 5개, 대시보드의 연결·헬스 응답 시간 그래프(주입 전·중·후), 어느 지표가 기준을 넘었는지, 스크린샷. 선택: 대상 Pod IP로 `curl -s -o /dev/null -w '%{time_connect}\n' telnet://<podIP>:<port>`를 2초 간격으로 돌려 엔진과 독립된 지연 값을 함께 남긴다.

**롤백.** 위 `tc qdisc del` 한 줄. Pod를 지워도 netns와 함께 사라진다.

## 8. E4 — 통신 실패

**목적.** 서비스 간 호출만 막히고 각 서비스의 헬스는 정상인 상태를 "의존 구간 의심"으로 잡고, 관련 서비스를 표시하는지 본다(ADR-006 D3, ADR-009 D6, ADR-011).

**방식: 호출자 Pod netns의 iptables DROP** (사람 결정 2026-11-28, TASK-018. 자동 실행은 `scripts/exp/e4-block.sh`). 막는 구간은 읽기 업무 호출이 지나는 frontend → productcatalogservice:3550이다(ADR-002 D6, A안).

**왜 NetworkPolicy가 아닌가.** NetworkPolicy는 새 연결만 막는다. 이미 맺어진(ESTABLISHED) frontend → 대상 gRPC 연결은 그대로라서 frontend를 `rollout restart`해야 하고, 그 재시작이 별도 장애(단기 재시작·DOWN)로 섞여 탐지 지연과 오탐 측정을 오염시킨다. iptables DROP은 호출자 Pod에서 나가는 **모든 패킷**을 막으므로 기존 연결까지 즉시 끊고 재시작이 필요 없다. Agent의 Probe는 Agent netns에서 출발하므로 영향이 없고, 그래서 대상의 헬스는 정상으로 남는다(E4 모양).

**대체 방법.** 노드에서 `iptables`나 `nsenter`가 동작하지 않으면(스크립트는 주입 전에 점검하고 `iptables does not work inside the Pod namespace`로 멈춘다) 기존 NetworkPolicy 방식을 쓴다: [deploy/experiments/e4-deny-productcatalog.yaml](../../deploy/experiments/e4-deny-productcatalog.yaml)을 사람이 적용하고 `kubectl -n online-boutique rollout restart deploy/frontend`로 연결을 새로 맺게 한 뒤, **새 Pod가 Ready가 된 시각부터** 측정한다(`exp.sh mark E4 inject --at <Ready 시각>`). 적용 전 선택자 라벨(`app=productcatalogservice`)과 frontend·대상이 다른 노드인지 확인하고, frontend 이미지가 기동 때 하위 서비스 연결을 기다리지 않는지 리허설 1회(기록하지 않음)로 본다. 복구는 `kubectl delete -f ...`다.

**사전 확인.**
1. frontend Pod의 노드와 이름: `kubectl -n online-boutique get pods -l app=frontend -o wide`.
2. 노드에서 컨테이너 PID: 
   ```bash
   cid=$(sudo k3s crictl ps -q --state running --label io.kubernetes.pod.name=<frontend pod> --label io.kubernetes.pod.namespace=online-boutique | head -n 1)
   pid=$(sudo k3s crictl inspect --output go-template --template '{{.info.pid}}' "$cid"); echo "$pid"
   sudo nsenter -t "$pid" -n iptables -S OUTPUT        # 동작하는지
   ```
3. 막을 주소: productcatalogservice의 ClusterIP와 Pod IP(`kubectl -n online-boutique get svc,pods -l app=productcatalogservice -o wide`).
4. 트래픽 스크립트(`ob-traffic.sh run`)를 켠다. 홈이 200이었는지 로그로 확인한다.

**주입.** (frontend가 있는 노드에서; 주소마다 한 줄. 규칙에 주석 `k3s-exp-e4`를 달아 복구가 주소 없이 지울 수 있게 한다)
```bash
scripts/exp.sh mark E4 inject && sudo nsenter -t "$pid" -n iptables -I OUTPUT 1 -d <ClusterIP> -p tcp --dport 3550 -m comment --comment k3s-exp-e4 -j DROP
sudo nsenter -t "$pid" -n iptables -I OUTPUT 1 -d <Pod IP> -p tcp --dport 3550 -m comment --comment k3s-exp-e4 -j DROP
```

**기대 판정.**

| 항목 | 값 |
|---|---|
| Incident | frontend에 의존 구간 WARN(종류 `dependency`, 분류 `dependency_suspected`). 관련 서비스(홈 경로: product·currency·cart·ad, redis)가 표시된다 |
| 규칙 | 헬스 정상 2곳 이상 + frontend 업무 호출(`GET /`) 5xx 또는 제한 시간 초과가 지점별 연속 2회, 2곳 이상 |
| 대상 서비스 | **가용성 Incident가 열리지 않아야 한다**(Agent는 막히지 않아 헬스가 정상). 열리면 오탐(금지 항목 위반)으로 기록한다 |
| 끊긴 구간 | 관측 Edge의 "응답 없는 시도"(`SYN_SENT`)로 특정된다면 `path_suspected:<구간>`. 없으면 "관련 서비스(후보)"로만 표시한다. 한계로 적는다 |
| 예상 지연 상한 | 측정 |

Probe는 Agent netns 출발이라 호출자(frontend)의 경로와 같지 않다. 화면·보고서에서 "Agent 발 TCP 연결 RTT"로 한정해 쓴다(ADR-011). 호출자 Pod 안의 `OUTPUT` DROP은 conntrack에 `SYN_SENT`를 남기지 않을 수 있다(패킷이 노드 netns에 닿기 전에 버려진다). 그러면 끊긴 구간 특정은 기대하지 않고 "관련 서비스(후보)" 표시만 본다. 스크립트 실행에서 이 점을 측정한다.

**복구.**
```bash
scripts/exp.sh mark E4 recover && sudo nsenter -t "$pid" -n iptables -S OUTPUT | grep -- k3s-exp-e4 | sed 's/^-A /-D /' | while read -r r; do sudo nsenter -t "$pid" -n iptables $r; done
sudo nsenter -t "$pid" -n iptables -S OUTPUT | grep -c k3s-exp-e4      # 0이어야 한다
```
`ob-traffic.sh run` 로그에서 `recover` 이후 **홈이 처음 200**이 된 줄의 시각이 실제 복구다(`restored --at`). gRPC 재연결 백오프 때문에 규칙을 지운 뒤에도 한동안 실패가 이어질 수 있다. 그 시간이 측정값이다. 닫기: 업무 호출 성공이 2곳 이상(ADR-006 D6).

**기록.** 시각 5개, 관련 서비스 표시, 끊긴 구간이 특정됐는지와 `SYN_SENT` 관측 여부, 대상의 가용성 상태가 UP이었는지, `ob-traffic` 로그(규칙 적용·삭제 전후), 스크린샷.

**롤백.** 위 복구 한 줄. frontend Pod를 지우면 netns와 함께 규칙도 사라진다(실험은 중단하고 이유를 note로 남긴다). 규칙이 남았는지는 `scripts/exp/*.sh`의 preflight가 `IPTABLES:` 줄로 알려 준다.

## 9. E5 — 노드 장애

**목적.** 노드가 죽었을 때 Heartbeat 미수신으로 Suspected → Unreachable을 판정하고, 그 노드의 서비스 Incident가 노드 Incident 아래에 묶이는지 본다(ADR-005 D1·D4, ADR-006 D7).

**사전 확인.**
1. **Hub와 CoreDNS가 없는 노드**를 대상으로 한다. 2026-11-20 기준 master-1이다(Hub 선호 master-3, CoreDNS master-2). 실험 직전 `exp.sh begin E5 <노드>`가 다시 확인한다.
2. **쉘은 대상이 아닌 노드에서 연다**(0절). 대상 노드의 VM 전원은 UTM으로 끈다.
3. 대상 노드에 있는 Pod 목록(`pods-wide-before.txt`)을 확인한다. 영향받을 서비스를 미리 안다.
4. etcd는 3노드 중 1노드를 잃어도 정족수가 유지된다. 한 번에 1노드만 정지한다.

**주입.** UTM에서 대상 VM을 **강제 종료**한다(Force Stop). **일시정지(Pause)는 쓰지 않는다**. 시계와 Heartbeat를 함께 왜곡한다(baseline §4). `systemctl stop k3s`도 쓰지 않는다. 컨테이너와 Agent가 계속 살아 있어 노드 장애가 아니다.
```bash
scripts/exp.sh mark E5 inject            # 곧바로 UTM에서 Force Stop
```

**기대 판정.**

| 항목 | 값 |
|---|---|
| 노드 Incident | 종류 `node`, 대상 대상 노드. Suspected(10초) → Unreachable(15초). 분류 `node_failure_suspected` |
| 서비스 Incident | 그 노드의 서비스 가용성 Incident에 "원인 후보: 노드 장애"가 붙고 대시보드가 노드 Incident 아래에 묶는다(연결·표시용이며 각자 규칙으로 열고 닫는다) |
| 예상 지연 상한 | Unreachable **16초** (ADR-005 D1, 판정 15초 + 평가) |
| 같이 기록 | K8s가 노드를 NotReady로 보는 시각(ADR-005 V4: grace 기본 50초) |

**복구.** UTM에서 VM을 시작한다.
```bash
scripts/exp.sh mark E5 recover           # 곧바로 UTM에서 Start
kubectl get node <노드> -o jsonpath='{.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
scripts/exp.sh mark E5 restored --at <그 시각>
```
닫기: Unreachable·Suspected 노드에서 Heartbeat를 **연속 2회** 받으면 Healthy(ADR-005 D4). 복구 시점은 첫 수신 시각이다.

**기록.** 시각 5개, 노드 Incident·서비스 Incident의 묶임, K8s NotReady 시각, 영향받은 서비스 목록, 스크린샷. 복구 뒤 `kubectl get pods -A -o wide`로 배치를 다시 기록한다(Pod가 다른 노드로 옮겨졌을 수 있다).

**롤백.** VM 시작. 노드가 Ready가 되고 모든 Pod가 Ready가 될 때까지 다음 실험을 하지 않는다.

## 10. E5-H — Hub 노드 장애 (TASK-015 머지 뒤)

**목적.** 관측자 자체의 장애와 복구를 잰다. **통과 기준은 없다.** 단계별 시각만 기록한다(ADR-005 D3). 보고서에 단일 Hub의 한계로 적는다.

**사전 확인.**
1. TASK-015가 머지돼 Incident·상태가 외부 DB에 저장된다(ADR-007).
2. 대상은 **Hub가 있는 노드**(master-3 선호). 쉘은 **다른 노드**에서 연다.
3. 선택: 열린 Incident가 같은 ID로 이어지는지 보려면 정지 전에 서비스 하나를 0으로 스케일해 Incident를 열어 둔다(E2-b 방식, 대상은 Hub 노드에 없는 서비스). `begin` 때는 Incident가 없어야 하므로 `begin` **뒤**에 만든다. Incident가 열린 것을 대시보드에서 확인하고 **정지 직전에** 번들을 저장한다: `scripts/exp.sh bundle E5-H pre-stop`. 이 번들의 열린 Incident가 이어짐의 기준이다. 이 선택을 하지 않으면 "열린 Incident 이어짐"은 기록하지 않는다.
4. 새 Hub가 다른 노드에서 뜰 수 있어야 한다(DB 접속 정보·토큰 Secret이 있고, 이미지를 받을 수 있음).

**주입.** UTM에서 Hub 노드 VM을 Force Stop(일시정지 금지).
```bash
scripts/exp.sh mark E5-H inject          # 곧바로 UTM에서 Force Stop
```

**기대 판정.** 통과 기준 없음. 아래를 시각으로 남긴다. 예상 구성은 `K8s grace(문서 기본 50초) + toleration 30초 + 새 Hub 시작 + 유예 15초`다(ADR-005 D3). 20초 목표는 성립하지 않는다.

| 시각 | 어디서 |
|---|---|
| 노드 정지 | `inject` |
| 노드 NotReady·taint | `kubectl get node <노드> -o jsonpath='{range .spec.taints[*]}{.key}{" "}{.timeAdded}{"\n"}{end}'` → `mark E5-H note --at <timeAdded> "taint"` |
| 새 Hub Pod Ready | `kubectl -n observer-system get pod <새 hub pod> -o jsonpath='{.status.conditions[?(@.type=="Ready")].lastTransitionTime}'` → `mark E5-H note --at <시각> "hub-ready"` |
| 첫 Unreachable 판정 | 번들의 노드 Incident (`first_signal_at`, 확정 시각) |

새 Hub가 Ready가 된 뒤 번들을 **한 번 더** 저장한다(ADR-007 D5):
```bash
scripts/exp.sh bundle E5-H hub-ready
```
Hub가 죽어 있는 동안 조회 포트는 응답하지 않는다. 연결 거부는 정상이다. 새 Hub가 Ready가 된 뒤에 다시 시도한다.

**같이 기록.** 열린 Incident가 **같은 ID로 이어지는지**(`exp-summary.py`가 `bundle-before`·`bundle-pre-stop`의 열린 Incident가 `bundle-hub-ready`에 같은 ID로 있는지 비교), `hub_instance_id` 변화, `PERSIST_GAP`·`observer_restart` 관측자 이벤트와 seq 공백(마지막 저장 이후 메트릭이 빠진다, ADR-007 D5), 대시보드의 "last known / 재확인 중" 표시, 유예 시간.

**복구.** UTM에서 VM 시작: `scripts/exp.sh mark E5-H recover`. 노드 Ready 전환 시각은 E5와 같다.

**롤백.** VM 시작. 모든 Pod Ready, Hub 1개 Ready, 노드 3/3 Ready를 확인한 뒤 끝낸다.

---

## 11. 결과 정리

```bash
python3 -I scripts/exp-summary.py docs/experiments            # 모든 런
python3 -I scripts/exp-summary.py docs/experiments/E2-a/2026-11-24-r1
```

| 표 | 내용 |
|---|---|
| 오탐 측정 | NORMAL 런의 열린 Incident 수와 목록 |
| 실험별 결과 | 첫 신호 지연, 탐지 지연, 상한, 판정(상한 내/초과/미탐/Suspected만/측정), 복구 시간, 첫 정상 지연(엔진이 정상을 처음 본 시각), 복구 확정 지연(Incident가 닫힌 시각), Incident 수, 주입 전 열림, 대상 불일치, 분류 |
| 실험별 집계 | 런 수, 탐지 지연 평균·최대, 상한 내·초과·미탐 수, 오탐 후보 수 |
| Incident 상세 | 단계별 시각(주입 기준 초), 분류, 노드 Incident 아래 묶임 |

이 표가 보고서 "기능 검증 및 결과 분석"의 원자료다. 지표 정의는 Playbook §9, 계산 방식은 스크립트 머리 주석에 있다. AI 검증 스크립트의 통과만으로는 불충분하다. 증거는 명령·원본 출력·화면이다.

탐지 규칙·임계값 조정은 실험 뒤 사람이 결정한다(ADR-006 D8 "실험 뒤 조정"). 이 문서는 조정하지 않는다.

## 12. 한계

- 주입 시각은 사람이 친 `mark`의 시각이다. 이르게 기록해 탐지 지연이 길게 나오는 쪽으로 치우치게 했고(1.1), 오차 크기는 `begin` 결과의 Hub 시계 차이와 기록 방식에 달려 있다. 보고서에 적는다.
- E1·E3·E2-c는 "실제 복구"를 엔진과 독립된 신호로 잴 수 없다(주입을 즉시 되돌린다). 복구 시작=실제 복구로 보고 첫 정상 지연과 복구 확정 지연만 의미가 있다.
- 노드 시계 오차는 쉘 노드와 Hub 사이만 자동으로 잰다. 다른 노드의 오프셋은 사람이 `timesync-status`로 읽어 note로 남긴다.
- `exp.sh`는 `kubectl exec`·`delete`·`scale`·`apply`를 실행하지 않으므로 대상 인터프리터 확인(E1)과 정책 라벨 확인(E4)은 사람이 직접 한다.
- 오탐 후보는 후보일 뿐이다. 대상이 아닌 Incident가 정말 오탐인지(실험이 일으킨 연쇄인지)는 사람이 판정한다.
- Hub 노드가 죽는 E5-H 동안 마지막 저장 이후 메트릭이 빠진다. 증거에 `PERSIST_GAP`으로 드러난다.
- DB 연결 전 Hub는 메트릭을 메모리 15분만 갖는다(1.8). 이 동안의 번들은 ADR-007 D5가 말하는 6시간 보존을 대신하지 못한다.
- 복구 확정 지연은 오류율 창(1분)이 비는 시간을 포함한다. 복구 감지 시점을 보려면 첫 정상 지연을 본다.

## 13. "절차서에 넣을 조건" 반영표 (AC1)

| INDEX 조건 | 이 문서 |
|---|---|
| 공통: 확정 시각으로 재고 첫 이상 신호도 기록 | 1.1 |
| 공통: 오탐 측정 구간(정상 1시간) | 1.5 |
| 공통: `curl` 트래픽 스크립트를 켜고 끈 시각 | 1.2(4), 1.4(4) |
| 공통: 실험 직전 Pod 배치 재기록 | 1.2(6) |
| E1: 대상 컨테이너 안 `kubectl exec` 부하, 인터프리터 후보 | 2절 |
| E1: 인터프리터를 직접 실행해 확인, 임시 디버그 컨테이너 쓰지 않음 | 2절 사전 확인 1·2 |
| E1: 요청 폭주는 따로 | 3절(E1-b) |
| E3: 지연 주입 위치를 정한다 | 7절(Pod netns, Q2) |
| E4: 대상 Ingress 차단 | 8절. 2026-11-28부터 기본은 호출자 Pod netns iptables DROP이고 Ingress 차단은 대체 방법이다 |
| E4: frontend와 대상이 다른 노드인지 확인 | 대체 방법(NetworkPolicy)일 때만, `exp.sh begin E4` |
| E4: 정책 → `rollout restart` → 새 Pod Ready 뒤 측정 | 8절 대체 방법 |
| E4: frontend 이미지가 하위 서비스 연결을 기다리는지 1회 확인 | 8절 대체 방법(리허설) |
| E5: Hub·CoreDNS가 없는 노드 | 9절 |
| E5-H: Hub 노드는 따로, 통과 기준 없이 단계별 시각 | 10절 |
| ADR-007 D5: 실험 전 번들, 종료 후 6시간 안 번들, E5-a는 주입 전과 새 Hub Ready 후 | 1.2(6), 1.4(2·3), 10절 |
| Q1 정상 1시간 + 실험 앞뒤 5분 | 1.5 |
| Q2 E3 주입 위치 | 7절 |
| Q3 스크립트는 명령을 보여 주기만, 기록 오차 명시 | 머리말, 1.1 |
| Q4 E2를 셋으로 | 4\~6절 |
| Q5 반복 횟수 | 1.7 |
