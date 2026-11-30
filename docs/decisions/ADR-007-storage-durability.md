# ADR-007: Storage와 데이터 내구성

- Status: Accepted (2026-11-10, Human)
- Date: 2026-11-10
- Deciders: Human (최종), AI (초안)
- Related: [ADR-001](ADR-001-observer-architecture.md) D1·D3·D4 (Accepted), [adr-001-review-log.md](../architecture/adr-001-review-log.md) DR-2·DR-4, [adr-007-review-log.md](../architecture/adr-007-review-log.md), [ADR-010](ADR-010-go-build-image.md) (TLS·Secret 영향), 후속 ADR-005·006·008·009·011

## Context

Hub(ADR-001 D1)가 받는 데이터를 어디에, 얼마나 오래, 어떤 내구성으로 둘지 정한다. ADR-001이 정한 제약은 다음과 같다. 중복 키는 데이터와 같은 내구성 범위에 둔다. `local-path`는 Hub 재스케줄과 충돌할 수 있다. Hub 메모리 예산은 ≤ 256Mi(제안)다. ADR-001 D3는 메모리 저장소의 `200 OK`를 "현재 Hub 프로세스가 수락함"으로 정의하고, 보존 범위를 이 ADR에 맡겼다.

과제 요구사항에는 타임스탬프 기반 저장·조회·보존, Incident 이력, E1\~E5 실험 증거가 있다. 수업에서 Hub 노드 장애 뒤 다른 노드의 Hub가 기존 이력을 이어야 한다고 확인했다. 따라서 메모리만 쓰거나 Hub 노드에 묶인 `local-path` PVC만 쓰는 안은 이 요구를 만족하지 못한다.

사람은 외부 관리형 PostgreSQL을 Hub와 분리해 사용하고 무료 요금제 한도 안에서 운영하는 방향을 선택했다. 2026-11-10 재검토에서, 모든 메트릭 배치를 인터넷 너머 DB 커밋 뒤에 확인 응답하는 방식은 수집과 탐지를 DB·인터넷 상태에 묶는다고 판단했다. 그래서 **실시간 처리는 Hub 메모리, 이력 보존은 DB**로 나누는 계층형 내구성으로 바꿨다(review-log §10).

## Options

| | 대안 | 장점 | 단점·위험 |
|---|---|---|---|
| A | 전부 메모리 + 크기 상한 + 내보내기 API + 구조화 로그 | 구현이 가장 적음. RBAC·볼륨·외부 의존 없음 | Hub 재시작·재스케줄 시 이력이 모두 사라짐. 수업에서 확인한 "Hub 노드 장애 후 이력 연속" 요구를 만족하지 못함 |
| B | A + Incident만 ConfigMap 묶음에 영속 | 재스케줄 후에도 이력 유지(etcd 3노드 복제) | ConfigMap 1MiB 제한([ConfigMap](https://kubernetes.io/docs/concepts/configuration/configmap/)), RBAC·사전 생성, 이중 Hub 쓰기 충돌 처리가 추가됨. 시계열은 유실 |
| C | SQLite + `local-path` PV | SQL 조회 | PV가 노드에 묶여 Hub 노드 장애 시 재스케줄이 막힘(ADR-001 Consequences) |
| D | 노드 독립 파일 저장소(NFS) | 재스케줄 견딤 | NFS에서 SQLite 잠금이 깨질 수 있음([How To Corrupt](https://sqlite.org/howtocorrupt.html) §2.1). NFS 서버라는 새 단일 장애점 |
| E | Kubernetes Event / CRD | `kubectl`로 조회 가능 | Event는 기본 1시간 뒤 삭제([kube-apiserver `--event-ttl`](https://kubernetes.io/docs/reference/command-line-tools-reference/kube-apiserver/)). CRD는 클러스터 범위 설치(Level 4) |
| F-1 | 외부 관리형 PostgreSQL, **모든 배치를 DB 커밋 뒤 확인 응답** | 확인 응답한 데이터는 Hub가 죽어도 남음 | 인터넷·DB 장애가 수집과 탐지를 함께 멈춤. 탐지 지연에 커밋 지연이 더해짐. DB 장애 중 Heartbeat 판정 보정 등 보완 규칙이 늘어남 |
| **F-2** | **외부 관리형 PostgreSQL, 계층형 내구성**: 메트릭은 Hub 메모리에 접수 후 비동기 묶음 저장, Incident·관측자 이벤트는 DB 트랜잭션으로 기록 | DB·인터넷이 나빠도 수집·탐지가 계속됨. 이력은 DB에 남아 Hub 재배치 후 복구됨. 잠금이 필요한 쓰기가 상태 전이로 줄어듦 | Hub가 갑자기 죽으면 마지막 저장 이후 메트릭 몇십 초가 빠짐(공백으로 기록). DB 장애 중 Hub까지 재시작하면 저장 대기 중인 Incident가 사라질 수 있음 |
| G | `emptyDir` 스냅샷 | 컨테이너 재시작은 견딤 | Pod가 노드에서 제거되면 삭제됨([emptyDir](https://kubernetes.io/docs/concepts/storage/volumes/#emptydir)). 스냅샷 코드 필요 |

선택: **F-2**. SQLite/PVC는 Hub 노드 장애 후 다른 노드에서 파일을 이어 쓰기 어렵다. F-1은 같은 DB를 쓰면서 메트릭 샘플 하나하나의 내구성을 위해 탐지 연속성을 희생한다. 과제가 평가하는 것은 탐지 품질과 이력 보존이므로 F-2가 맞다.

§2 경계 문제(결정하지 않음): Prometheus TSDB 라이브러리를 Hub에 내장하는 안은 "Prometheus를 핵심 저장 기능으로 사용 금지"(Playbook §2)에 걸리는지 애매하다. 채택하지 않고, 허용 여부도 판단하지 않는다.

## Decision

결정 (Accepted, 2026-11-10, Human): **F-2 — 외부 관리형 PostgreSQL, 계층형 내구성**

### D1. 데이터 분류, 저장 계층, 보존

- **1차(실시간)**: Hub 메모리 저장소. 수집·탐지·대시보드가 여기서 동작한다. 최근 15분.
- **2차(이력)**: 외부 PostgreSQL. 메트릭은 비동기 묶음 저장, 상태 전이·Incident·관측자 이벤트는 트랜잭션 저장. Hub 재시작·재배치 후 복구의 기준이다.
- 보존값은 **초기 추정**이다. 실측(V-M) 뒤 사람이 확정한다.

| # | 종류 | 1차 (Hub 메모리) | 2차 (DB) | 보존 (초기 추정) |
|---|---|---|---|---|
| K1 | 메트릭 시계열 (노드·Pod CPU·메모리·네트워크) | 최근 15분 | 비동기 묶음 저장(D3-2) | 상세 원본 6시간. 1분 요약은 두지 않음(필요해지면 별도 결정) |
| K2 | Probe 결과 (RTT·성공/실패·오류 원인) | 최근 15분 | K1과 같음 | 상세 원본 6시간 |
| K3 | Incident·상태 전이·판정 근거 | 열린 Incident와 최근 이력 | 전이마다 트랜잭션 저장(D3-3) | 최근 1,000건 |
| K4 | 관측자 이벤트 (Hub 시작, 유예, 저장소 상태, `PERSIST_GAP`, 수집 정체, panic) | 최근 이력 | K3와 같은 트랜잭션 경로 | 최근 1,000건 (K3에 맞춘 AI 제안) |
| K5 | 중복 키 `(agent_id, boot_id, seq)`, `lastAppliedSeq`, Agent별 `last_persisted_seq` | 15분 캐시와 같은 범위 | 저장된 배치의 고유 키 | 상세 원본 6시간과 같게 |
| K6 | Agent 목록·Heartbeat (`received_at`, 현재 boot) | 현재 값 | 저장하지 않음(상태가 바뀌면 K3로 기록) | 현재 값만 |
| K7 | (보너스) Edge 관측 (출발·목적 workload, 포트, `first_seen`·`last_seen`, 출처 `observed`/`probe`) | 최대 1,000개 | 주기적으로 갱신 저장(K1과 같은 flusher) | 비활성 Edge 정리 기간은 AI 제안 60일, 사람 미확정. K7 형식은 ADR-011 |

- **시각 필드**: 모든 시각은 UTC로 기록하고 셋을 구분한다. `observed_at`은 Agent가 측정한 시각(Agent 시계), `received_at`은 Hub가 배치를 받은 시각(ADR-001 D3의 `recv_time`과 같은 값), `committed_at`은 DB에 저장된 시각이다. Heartbeat 신선도는 `received_at`, 시계열 정렬은 `observed_at`, 저장 지연은 `received_at`→`committed_at`으로 본다.
- **자동 증거 스냅샷은 두지 않는다**(이전 K8 제외). 데이터가 DB에 6시간 남으므로, 실험이 끝난 뒤 그 범위로 번들을 만들면 된다(D5).
- 실험 증거 파일은 DB 보존기간과 별도로 채점 종료까지 `docs/experiments/E*/`에 보관한다.

### D2. 크기 상한 (초기 추정값 — V-M 측정 후 사람이 확정)

| 항목 | 초기 상한 | 초과 시 |
|---|---|---|
| 시계열 개수 | 2,000 | 새로 유입된 시계열의 샘플만 제외한다. 기존 시계열과 탐지는 계속하고, 응답에 제외 개수·사유를 넣고 경고·카운터를 기록한다 |
| Hub 메모리 캐시 | 최근 15분, 전체 ≤ 64Mi (Hub 256Mi 중, 가정). **이 캐시가 DB 저장 버퍼도 겸한다** | 시간이 지난 데이터부터 뺀다. 아직 DB에 쓰지 않은 데이터가 빠지면 그 구간을 `PERSIST_GAP`으로 기록한다(D3-2) |
| 메모리 절대 상한 | 캐시·대기 Incident를 합쳐 정한 값 (측정 후) | 새 배치를 넣을 수 없을 때만 503을 준다. Agent는 ADR-001 D3대로 재시도한다 |
| DB 저장 주기 | 10초 (설정값) | — |
| 저장 대기 Incident | 1,000건 | 가장 오래된 대기 항목부터 버리고 K4·구조화 로그에 기록 |
| K3 레코드 | 최근 1,000건, 근거 필드 최대 2KiB | 근거를 자르면 `truncated` 표시. 건수 초과 시 오래된 Incident 제거와 카운터 기록 |
| K7 Edge | 1,000 | 가장 오래 관측되지 않은 Edge 제거, 카운터 증가 |
| 외부 DB 용량 | 선택한 제공자 무료 한도의 80% 운영, 70% 경고 (초기 제안) | 만료가 가까운(가장 오래된) 상세 원본부터 정리하고 실효 보존 시작 시각을 표시한다. 그래도 공간이 없으면 저장 실패로 처리하고 `storage degraded`를 표시한다(수집·탐지는 계속) |
| Go 런타임 | `GOMEMLIMIT`를 컨테이너 limit 아래로 (값은 측정 후) | GC가 먼저 압박받음([GC Guide](https://go.dev/doc/gc-guide)) |

### D3. 수집·저장 경로

#### D3-1. 접수 (`Append`, 1차 메모리)

- 입력 디코딩·검증은 저장 전에 한다. 잘못된 배치는 `Rejected(사유)`로 영구 거부하고, Agent는 재시도하지 않고 거부 카운터를 남긴다.
- 메모리 저장소의 임계 구역 하나에서 차례로 한다: 중복 키 확인·등록 → 수용 가능한 샘플 추가 → `lastAppliedSeq` 단조 갱신 → `received_at` 갱신 → "DB 미저장" 표시. 임계 구역 안에서는 외부 호출을 하지 않는다(ADR-001 D1).
- 응답(ADR-001 D3를 그대로 따름): 메모리 저장소에 넣었거나 이미 있는 키임을 확인한 뒤에만 `200 OK`. 응답 본문은 `AcceptedVolatile`(메모리 접수, DB 미저장), `AcceptedVolatile`+제외 개수·사유(시계열 상한), `Duplicate` 중 하나다. Agent는 200이면 Ack하고 종류는 구분하지 않는다.
- **`200 OK`는 DB 저장 완료가 아니다.** 접수 뒤 DB에 쓰기 전에 Hub가 죽으면 그 데이터는 사라진다. Agent는 Ack한 배치를 다시 보내지 않으므로 복원되지 않는다. 이 의미를 API 문서와 README에 적는다.
- `lastAppliedSeq`보다 늦게 도착한 배치는 K1·K2에만 넣고 현재 상태 전이에 쓰지 않는다.
- 탐지 엔진은 메모리 데이터로 동작한다. DB 상태와 무관하다.

#### D3-2. 메트릭 비동기 저장 (2차 DB)

- flusher가 저장 주기(기본 10초)마다 "DB 미저장" 구간을 짧은 잠금으로 복사한 뒤, 잠금을 놓고 DB에 한 트랜잭션으로 묶어 쓴다. DB 호출 중에는 메모리 잠금을 잡지 않는다.
- **중복은 두 단계로 막는다.** 접수 때는 메모리 키로, 저장 때는 DB 고유 키 `(agent_id, boot_id, seq)`로 막는다(`INSERT … ON CONFLICT DO NOTHING`). Hub가 저장 직후, Agent에 응답하기 전에 죽으면 Agent는 같은 배치를 새 Hub에 다시 보낸다. 이때 DB 고유 키가 두 번째 저장을 막는다.
- 저장에 성공하면 Agent·boot별 `last_persisted_seq`와 `committed_at`을 갱신하고 "DB 미저장" 표시를 지운다.
- 실패하면 backoff로 다시 시도하고, 저장소 상태를 `storage degraded`로 표시한다.
- **DB 장애가 15분 캐시보다 길어지면**, 아직 쓰지 않은 가장 오래된 구간이 캐시에서 빠진다. 그 구간을 `PERSIST_GAP`(Agent·boot별 seq 범위와 시간 범위)으로 메모리·구조화 로그에 남기고, DB가 돌아오면 K4에 기록한다. 손실을 숨기지 않는다.
- 메트릭 저장에는 대상 행 잠금을 쓰지 않는다. 삽입만 하고 고유 키로 보호한다.

#### D3-3. 상태 전이·Incident 저장 (2차 DB)

- 판정은 메모리에서 먼저 한다. 전이가 생기면 DB 트랜잭션 하나로 기록한다: 바뀌는 대상 상태 행을 **대상 ID 정렬 순서로 `SELECT … FOR UPDATE`** → 상태 갱신 → Incident 열기·갱신·닫기 → 관련 K4 이벤트.
- 같은 기록을 다시 시도해도 두 번 들어가지 않도록 `(incident_id, 전이 순번)`을 고유 키로 둔다.
- 배치 없이 생기는 전이(Heartbeat 만료, Probe 결과 부재, 시간 경과 복구)도 engine 주기 평가가 같은 방식으로 기록한다. 단일 writer 큐는 두지 않는다.
- DB 저장이 실패하면 그 Incident는 화면에 **`저장 대기`**로 보이고 순서대로 다시 시도한다. 판정과 화면 표시는 메모리 기준으로 계속된다.
- 교착·잠금 대기 초과로 DB가 트랜잭션을 중단하면 롤백하고 다시 시도한다. PostgreSQL은 교착을 감지하면 관련 트랜잭션 하나를 중단한다([Explicit Locking](https://www.postgresql.org/docs/current/explicit-locking.html)). 잠금 대기 상한(`lock_timeout`)을 두고 값은 V-L 측정 후 Task에서 정한다.
- 행 잠금은 같은 DB에 Hub가 둘 붙는 E5-b 상황에서도 같은 대상의 동시 변경을 막는다.
- **한계**: `저장 대기` 상태에서 Hub까지 재시작되면 DB에 커밋되지 않은 Incident는 사라질 수 있다. 막으려면 별도 영속 큐가 필요하므로 과제 범위에서는 넣지 않는다. 판정 시점에 남긴 구조화 로그가 진단 보조 자료가 된다(컨테이너 재시작이면 `kubectl logs --previous`, 노드 장애면 함께 사라짐).

#### D3-4. 순서와 권위

- **실시간 상태의 기준은 Hub 메모리**, **이력과 재시작 복구의 기준은 DB**다.
- 순서는 Agent별 `(agent_id, boot_id, seq)`와, 상태 전이 저장 때의 DB 행 잠금으로 정한다. NTP/chrony 동기화는 타임스탬프 오차를 줄일 뿐 순서 판단에 쓰지 않는다.

### D4. 내보내기 API와 구조화 로그

- **증거 번들 API** (경로는 ADR-009·Task에서 확정. 예: `GET /api/v1/export?since=<RFC3339>&until=<RFC3339>`): K3·K4, 현재 상태, K7 Edge, Incident 관련 대상의 K1·K2 구간(Incident 시작 −5분 \~ 종료 +5분)을 JSON으로 돌려준다. DB와 메모리 캐시를 합쳐 만든다. 보존기간 때문에 일부 구간이 없으면 실제 보존 시작·종료 시각과 누락을 표시한다. `PERSIST_GAP`, `저장 대기` 항목, `hub_instance_id`, `exported_at`도 넣는다.
- 조회 API는 읽기 전용이며 시간 범위·페이지 크기로 응답량을 제한한다. 대시보드는 Hub 메모리 캐시를 먼저 읽어 DB 조회량(무료 요금제 egress)을 줄인다.
- **구조화 로그**: 상태 전이, Incident 열림·닫힘, K4 이벤트, 저장소 상태 변화, `PERSIST_GAP`을 `log/slog` JSON 한 줄로 남긴다. DB가 장기 이력의 기준이며 로그는 진단 보조 자료다. `kubectl logs --previous`는 직전 컨테이너 로그 확인 수단이지 장기 보존 보장은 아니다([Logging Architecture](https://kubernetes.io/docs/concepts/cluster-administration/logging/)).
- Incident ID는 Hub 재시작·재배치 후에도 충돌하지 않는 식별자를 쓴다. `hub_instance_id`는 발생 Hub 정보로 함께 넣는다.

### D5. 재시작 직후 동작과 증거 절차

- 시작하면 DB에서 마지막 상태, 열린 Incident, Agent별 `last_persisted_seq`를 읽고 K4에 `OBSERVER_START`를 기록한다. 이전 인스턴스의 마지막 `committed_at`도 함께 남겨, 그 뒤로 빠진 구간을 알 수 있게 한다.
- 마지막 상태는 먼저 `last known / 재확인 중`으로 보여주고 새 수신으로 갱신한다. 복구는 DB 주 읽기 경로에서 하고 읽기 복제본은 쓰지 않는다.
- 유예 기간: Hub 가동 시간이 Heartbeat 판정 시간(ADR-005) 이상이 되기 전에는 Heartbeat 부재로 DOWN·Unreachable을 판정하지 않는다. 값 기반 판정은 대상별 샘플이 규칙의 연속 N회(ADR-006)만큼 모인 뒤에 한다. 대시보드에 "관측자 재시작 후 유예 중"을 표시한다.
- 재시작 당시 열려 있던 Incident는 같은 ID로 계속 열어 두고 관측 공백을 `observer_restart`로 기록한다. 유예 후 같은 장애면 기존 Incident를 갱신하고, 복구를 확인하면 닫는다.
- **증거 절차** (2026-11-10 재결정, 이전 "자동화 범위 2"를 대체):
  - 실험 시작 직전: 사람이 번들을 저장한다(필수).
  - 실험 종료 후 **6시간 안에**(상세 원본이 만료되기 전): 사람이 실험 구간 번들을 내려받아 `docs/experiments/E*/`에 저장하고 내용을 확인한다.
  - E5-a: 장애 주입 전과 새 Hub Ready 후 모두 저장한다. Hub 노드를 끄면 마지막 저장 이후 메트릭이 빠지며, 이는 `PERSIST_GAP`·seq 공백으로 증거에 드러난다. 보고서 한계로 적는다.
  - 외부 DB 이력은 제출용 파일을 대체하지 않는다.

### 결정 기록 (U1\~U6)

U1\~U3는 2026-11-10에 처음 결정한 뒤, 같은 날 계층형 내구성으로 바꾸면서 다시 정했다(review-log §10). U4는 자동 스냅샷 제외로 해소됐다. U5·U6은 2026-11-10에 사람이 결정했다(review-log §11).

| ID | 쟁점 | 결정 또는 AI 제안 |
|---|---|---|
| U1 | DB·인터넷 장애와 대상 장애 구분 | **결정(재결정):** 저장소 상태(`storage ok / degraded`)와 대상 상태를 따로 표시한다. Heartbeat는 메모리 수신 시각(`received_at`)이라 DB 장애와 무관하므로, 대상 판정은 기존 Heartbeat·Probe 규칙으로 계속한다. 이전 결정의 "DB 장애 중 Heartbeat 부재만으로 확정 DOWN하지 않음" 규칙은 없앤다. DB 장애 구간은 복구 뒤 K4에 기록한다 |
| U2 | 상태 전이의 동시 저장 | **결정:** 대상 행 `SELECT … FOR UPDATE`는 상태 전이·Incident 저장(D3-3)에만 쓴다. 여러 대상은 ID 정렬 순서로 잠근다. 메트릭 저장(D3-2)은 삽입만 하고 고유 키로 보호한다. 단일 writer 큐는 두지 않는다 |
| U3 | 메모리와 DB 중 무엇이 기준인가 | **결정(재결정):** 실시간 상태는 Hub 메모리, 이력·재시작 복구는 DB가 기준이다. 판정은 메모리에서 먼저 하고 DB 기록이 뒤따른다. 순서는 seq와 행 잠금으로 정하고, NTP/chrony는 시각 오차 완화용이다. UTC `observed_at`·`received_at`·`committed_at`을 구분한다 |
| U4 | 자동 스냅샷 크기 | **해소:** 자동 스냅샷을 두지 않는다(D1·D5) |
| U5 | 클러스터 데이터(Pod·노드 이름, IP, 판정 수치)가 외부 제공자로 나감 | **결정: 허용.** 대상은 과제용 클러스터이고, 나가는 값은 Pod·노드 이름, Pod IP, 판정 수치뿐이다. 요청 본문·헤더 값(Cookie 등)을 저장하지 않는 원칙(D4)을 유지한다. IP 마스킹 같은 추가 처리는 하지 않는다 |
| U6 | 무료 요금제에 백업이 없을 때 | **결정(조건부 규칙):** 선정한 제공자에 자동 백업이 없으면(V-P P4) 실험일마다 사람이 `pg_dump`로 Incident·K4 테이블을 내려받는다. 백업이 있으면 실험 증거 번들(D5)로 충분하다. 어느 쪽을 적용하는지는 제공자 선정 때 review-log에 기록한다. 덤프 파일은 저장소에 커밋하지 않는다 |

## Consequences

- **수집·탐지가 DB와 인터넷 상태에 묶이지 않는다.** DB가 끊겨도 Agent 수신, 탐지, 대시보드는 계속된다. 저장만 밀리고 `storage degraded`로 드러난다.
- Hub 재시작·재배치 뒤에도 DB에서 K1\~K4·K7의 보존 범위 내 이력을 조회하고, 열린 Incident를 이어 간다.
- **손실 범위(보고서에 명시)**
  - Hub가 갑자기 죽으면 마지막 DB 저장 이후 메트릭(정상 시 최대 저장 주기 + 처리 시간, 기본 약 10초 이상)이 빠진다. Agent는 Ack한 배치를 다시 보내지 않는다. 빠진 범위는 seq 공백으로 보인다.
  - DB 장애가 15분 캐시보다 길면 가장 오래된 미저장 구간이 `PERSIST_GAP`으로 빠진다.
  - DB 장애 중 Hub까지 재시작되면 `저장 대기` Incident와, 메모리에만 있던 장애 구간 기록이 사라질 수 있다.
  - Hub가 내려가 있는 동안의 수집 공백은 어떤 방식으로도 메울 수 없다(Agent 버퍼 ≈ 60초만 보완).
- 탐지 지연에는 DB 지연이 들어가지 않는다. DB 지연은 저장 지연(`received_at`→`committed_at`)과 Incident 기록 지연으로만 나타난다.
- 수집 경로 중 Hub → 외부 DB 구간은 UTM NAT → Mac → 인터넷을 지난다. Mac 잠자기·네트워크 끊김·제공자 장애는 저장 공백이 되며, E1\~E5 밖의 관측자 장애로 결과 분석에 적는다.
- **ADR-001은 고치지 않는다.** ADR-001 D3의 "메모리 저장소의 200 = 현재 Hub 프로세스가 수락함" 정의를 그대로 따르고, DB는 그 뒤의 2차 영속으로 이 ADR에서 정한다.
- 무료 DB 요금제는 용량·컴퓨팅·일시중지·백업 조건이 제공자별로 다르다(V-P). 저장을 10초 단위로 묶어도 DB는 계속 깨어 있으므로, 월 컴퓨팅 시간에 한도가 있는 요금제는 과제 기간 중 멈출 수 있다(P2).
- 1분 요약과 자동 스냅샷을 빼서 집계 작업과 스냅샷 크기 관리가 없어졌다. 대신 실험 후 6시간 안에 번들을 내려받는 절차를 지켜야 한다.
- **ADR-010에 영향이 있다(2026-11-10 반영).** ADR-010의 "Secret 없음"을 이미지 Pull 범위로 좁히고, TLS 메모에 외부 DB TLS 연결(시스템 CA 사용)과 CA 묶음 확인 항목을 추가했다. PostgreSQL 드라이버(예: 순수 Go `pgx`) 추가는 ADR-010 라이브러리 정책에 따라 Task에 이유를 적는다.
- **README**: (필수) 외부 DB 연결 문자열 Secret 설정 절차, `200 OK`의 의미와 손실 범위. (선택) 기능 확인용으로 클러스터 밖 Docker Compose PostgreSQL에 붙이는 경로. 클러스터 안에 DB를 추가하면 3GB VM 자원을 더 쓰고 Hub 노드 장애 요구도 보여주지 못하므로 쓰지 않는다.
- **제공자를 고르지 못할 때**: V-P에서 모든 후보가 탈락하면 DB 관련 Task를 `BLOCKED`로 두고 사람에게 저장 방식 재결정을 요청한다(Playbook §3). 결정이 바뀌면 새 ADR로 이 ADR을 대체한다. DB는 2차 저장이므로 그동안에도 수집·탐지·대시보드는 메모리만으로 동작한다(`storage degraded`).
- 되돌리기 비용: 중간. Hub 저장소 계층, flusher, SQL 스키마, 외부 자격 증명·네트워크 설정이 필요하다.

## Security & Permission Impact

- Kubernetes 저장소 접근 RBAC는 추가하지 않는다.
- **DB 자격 증명**: `observer-system`의 Secret에 둔다. 사람이 만들고 관리한다(Playbook §6.2, Level 3). 실제 값은 저장소에 넣지 않는다. AI 계정은 Secret을 읽지 않는다(Playbook §7.2).
- **TLS**: 외부 DB 연결은 서버 인증서를 검증하는 모드(PostgreSQL `sslmode=verify-full`)로 연다. distroless static 이미지의 CA 번들을 쓰거나, 제공자 CA를 ConfigMap으로 마운트한다(TASK에서 확인).
- **NetworkPolicy**: 표준 NetworkPolicy는 IP(`ipBlock`)로만 egress를 허용하고 도메인 이름으로는 허용할 수 없다([Network Policies](https://kubernetes.io/docs/concepts/services-networking/network-policies/)). 제공자 IP가 바뀌거나 고정 IP가 없으면 "Hub → 0.0.0.0/0, DB 포트"처럼 넓게 열어야 한다. 최종 정책은 ADR-008.
- **외부로 나가는 데이터**: Pod·노드 이름, Pod IP, 판정 수치. 요청 본문·헤더 값(Cookie 등)은 저장하지 않는다(U5: 허용).
- 내보내기 API의 노출 범위(port-forward / NodePort)는 ADR-009에서 정한다.

## Verification

### 기능 검증

| 검증 | 방법 | 통과 기준 |
|---|---|---|
| 접수 원자성·중복 | 같은 키 배치 동시 `Append`, 잘못된 입력, 시계열 상한 주입, `go test -race` | 중복은 한 번만 반영, 잘못된 입력은 영구 거부, 상한 초과분은 제외 개수·사유가 응답에 있음, race 없음 |
| 응답 의미 | 정상 접수 응답 확인 | 200 본문이 `AcceptedVolatile` 또는 `Duplicate`. DB 저장 완료를 뜻하는 표현이 없음 |
| 늦은 배치 | `lastAppliedSeq`보다 작은 seq 주입 | 이력에만 저장, 현재 상태 불변 |
| 비동기 저장·2단계 중복 | 저장 직후·응답 전 Hub 종료를 주입하고 Agent 재전송(테스트 빌드) | DB에 같은 배치가 한 번만 있음, `last_persisted_seq` 정확 |
| DB 장애 중 탐지 (U1) | DB 차단(egress 차단 등) 중 Agent 하나를 중지(사람) | `storage degraded` 표시, 대상 판정은 정상 규칙대로 DOWN/Unreachable 탐지, DB 복구 후 밀린 데이터와 전이가 저장됨 |
| 긴 DB 장애 | DB 차단 20분(15분 캐시보다 길게) | 가장 오래된 미저장 구간이 `PERSIST_GAP`(seq·시간 범위)으로 K4에 기록됨, 수집·탐지는 계속 |
| Hub 크래시 손실 | 정상 상태에서 Hub 프로세스 강제 종료(사람) | 재시작 후 DB의 마지막 `committed_at` 이후 구간이 seq 공백으로 보임, 손실 범위가 저장 주기 수준 |
| Incident 저장 대기 | DB 차단 중 Incident 발생 → DB 복구 | 화면에 `저장 대기` 표시, 복구 후 순서대로 저장, `(incident_id, 전이 순번)` 중복 없음 |
| DB 장애 중 Hub 재시작 (한계) | DB 차단 상태에서 Hub Pod 삭제 → DB 복구(사람) | 새 Hub가 DB의 마지막 상태로 복구. 사라진 `저장 대기` Incident와 공백 범위를 기록하고 한계로 보고 |
| 동시 상태 저장 (U2) | 같은 대상을 바꾸는 전이 여러 개와 주기 평가를 동시에 실행(테스트 DB). Hub 두 개를 같은 DB에 붙인 경우도 포함 | 같은 대상 Incident 중복 없음, ID 정렬 순서로 잠금, 교착·잠금 시간 초과 시 롤백 후 재시도되고 손실 없음 |
| 시각 필드 (U3) | 저장된 배치·샘플·전이 조회 | `observed_at`·`received_at`·`committed_at`이 UTC로 따로 저장됨 |
| 상한·보존 | 시계열·Edge 상한 및 DB 용량 근접 상태 부하 | 만료가 가까운 원본부터 정리, 실효 보존 시작 시각 표시, Incident 보존, Hub 메모리 상한·`OOMKilled` 확인 |
| Hub 재배치 | Hub 노드 장애 뒤 다른 노드에서 새 Hub 실행 | `last known / 재확인 중` 표시, DB에서 이력·`last_persisted_seq` 복구, 기존 Incident ID 유지, 유예 후 갱신·복구 |
| 번들 | Incident를 만든 뒤 `curl …/export > e.json` | K3·K4·관련 K1/K2 구간·`PERSIST_GAP`·`hub_instance_id`·보존 시작 시각 포함 |
| 구조화 로그 | 전이 발생 후 `kubectl logs`, 컨테이너 재시작 후 `kubectl logs --previous` | 전이·저장소 상태 변화마다 JSON 한 줄 |
| 증거 절차 | 실험 전 번들, 실험 종료 후 6시간 안에 실험 구간 번들 저장 | 파일에서 주입·탐지·복구 시각을 읽어 Playbook §9 지표 계산 가능 |

### V-P. 제공자 선정 전 확인 (사람, 공식 페이지 기준, 확인 날짜를 함께 기록)

"2026-11-10 공개 정보"는 AI가 공식 페이지와 비교 글에서 확인한 값이다. 요금제는 자주 바뀌므로 선정 직전에 공식 페이지로 다시 확인한다. 저장량과 백업·복구 조건을 함께 보고 고른다.

| # | 확인 항목 | 왜 중요한가 | 2026-11-10 공개 정보 (재확인 필요) |
|---|---|---|---|
| P1 | DB 용량 한도와 초과 시 동작(쓰기 거부 / 읽기 전용 / 정지) | D2 상한과 정리 규칙의 기준 | Supabase 500MB, Neon 1GB(공식 FAQ 기준. 일부 요금 안내는 0.5GB로 표기되어 선정 시 재확인), Aiven 1GB |
| P2 | 컴퓨팅 시간 한도와 소진 시 동작 | 10초 단위로 묶어 써도 DB가 계속 깨어 있음. 월 한도를 넘으면 저장이 멈춤 | Neon: 프로젝트당 월 100 CU-hours, 한도에 닿으면 다음 달까지 compute 정지. 5분 동안 요청이 없어야 잠들므로 상시 쓰기 중에는 계속 소모. 0.25 CU 상시 실행 시 약 400시간(≈ 16.7일)에 소진(계산). Hub를 상시 켜 두면 **탈락 조건** |
| P3 | 비활성 일시중지·전원 끄기 조건 | 실험 사이에 Hub를 끄면 DB가 멈출 수 있음 | Supabase: 활동이 부족하면 일주일 뒤 일시중지, 수동 재개([free project pausing](https://supabase.com/docs/guides/platform/free-project-pausing)). Neon: 5분 비활성 시 scale-to-zero, 다음 요청에 자동 재개. Aiven: 비활성 시 전원 꺼짐(사전 알림) |
| P4 | 자동 백업·복원 기간 | U6 결정 근거 | Supabase Free: 백업 없음. Neon Free: 6시간 복원 창(1GB 변경 이력 한도). Aiven Free: 백업 포함, 단일 노드·SLA 없음, Free의 실제 복원 기간은 별도 확인([pg-backups](https://aiven.io/docs/products/postgresql/concepts/pg-backups)) |
| P5 | egress(읽기 전송량) 한도 | 번들 조회가 DB에서 읽음 | Supabase 5GB/월, Neon 5GB/월 |
| P6 | 리전 선택 여부와 서울 기준 RTT | 저장 지연(V-L)에 영향 | Aiven 일부 요금제는 리전 선택 불가로 안내됨. 나머지는 확인 필요 |
| P7 | 동시 연결 수 한도·연결 풀러 | Hub 1개 + 조회 API 동시 연결 | 확인 필요 |
| P8 | 고정 IP 여부 | NetworkPolicy `ipBlock` 범위 | Aiven Free: 고정 IP 없음 |
| P9 | TLS 필수 여부와 CA 제공 방식 | `sslmode=verify-full` 설정 | 확인 필요 |
| P10 | 가입 조건(카드 필요 여부), 학습·과제 용도 허용 | 과제 기간 중 갑작스러운 정지 위험 | 확인 필요 |

### V-M. 실측 기반 보존 재산정 (구현 후, 승인된 Task에서)

| # | 측정 | 방법 | 판단 |
|---|---|---|---|
| M1 | 실제 시계열 수와 초당 샘플 수 | 24시간 수집 후 시계열별 개수 집계(트래픽 발생 상태 포함) | 170개 추정과 비교 |
| M2 | 상세 원본 1시간당 DB 증가량 | `pg_total_relation_size`를 1시간 간격으로 기록(테이블·인덱스 따로) | 6시간치 = 증가량 × 6 |
| M3 | 정리(삭제) 후 공간 회수 | 만료 정리 전후 크기·dead tuple 수, 제공자 콘솔의 사용량 | 삭제가 제공자 사용량을 실제로 줄이는지 확인(파티션 삭제 / DELETE+vacuum 비교는 Task) |
| M4 | 합계 vs 운영 목표(한도의 80%) | M2×6 + K3·K4·K7 | 넘으면 상세 원본 기간을 줄이는 안을 사람에게 제안 |

### V-L. 지연·장애 측정

| # | 측정 | 방법 | 판단 |
|---|---|---|---|
| L1 | 저장 지연 p50/p95/p99 | `received_at`→`committed_at`, 1시간 | 저장 주기 설정과 Hub 크래시 손실 범위 추정 |
| L2 | Incident 기록 지연 | 판정 시각 → Incident 커밋 시각 | 정상 시 `저장 대기`가 거의 없는지 |
| L3 | 종단 탐지 지연 | `observed_at` → 판정 → UI 표시 (DB와 무관해야 함) | ADR-001 Verification(p95 10초 이내), 탐지 목표 |
| L4 | DB 단절 시간별 동작 | DB 차단 30초 / 5분 / 20분 (사람) | 탐지 지속, 저장 재개, 20분일 때 `PERSIST_GAP` 기록 |
| L5 | 대상 행 잠금 대기·교착 횟수 | 상태 전이 트랜잭션의 잠금 대기, 교착·`lock_timeout` 중단 횟수 | `lock_timeout` 값 결정 |
| L6 | 컴퓨팅·egress 사용량 추세 | 제공자 콘솔에서 하루 단위 기록 | 12/1 채점까지 한도 안인지(P2·P5) |

## 승인할 항목

1. F-2 채택: 외부 관리형 PostgreSQL, 계층형 내구성(실시간 메모리, 이력 DB). 제공자 선정은 V-P 확인 후 (D1·D3)
2. 데이터 분류 K1\~K7, 보존 초기 추정값(원본 6시간, Incident 최근 1,000건, 1분 요약·자동 스냅샷 제외), 상한 (D1·D2)
3. 접수 응답 의미(`AcceptedVolatile`, 200 ≠ DB 저장), 비동기 메트릭 저장과 `PERSIST_GAP`, 상태 전이 트랜잭션과 `저장 대기` (D3)
4. 증거 번들 API와 구조화 로그 (D4)
5. 재시작 동작, 실험 전 번들 + 실험 후 6시간 안 번들 저장 절차 (D5)
6. U1\~U3 재결정, U4 해소, U5 허용, U6 조건부 규칙
7. 제공자 전원 탈락 시 처리(Consequences): Task `BLOCKED` 후 사람 재결정

## 교차 검증 질문

1. 과제 요구사항이나 E1\~E5 중 이 결정이 만족시키지 못하는 것은? (예: "Hub 노드 장애 뒤 이력 연속"을 Incident 이력 + 6시간 원본으로 충분히 보여주는가? E5-a에서 생기는 `PERSIST_GAP`이 감점 요인이 되는가?)
2. 3GB VM 3대·ARM64 환경에서 실제로 실패할 지점은? (예: DB 장애가 길어질 때 15분 캐시와 저장 대기 Incident가 Hub 메모리 상한을 넘는 경우, 무료 컴퓨팅 한도 소진, Mac 잠자기)
3. 권장안보다 더 단순한 대안은? (예: 메트릭은 DB에 저장하지 않고 Incident·K4만 저장하는 안)
4. 확인되지 않았는데 사실처럼 쓴 주장은? (예: 시계열 170개, 64Mi 예산, 저장 주기 10초의 손실 범위, V-P의 요금제 값)

## 변경 이력

| 날짜 | 변경 | 근거 |
|---|---|---|
| 2026-11-20 | Decision 첫 줄의 "권장안 (Proposed — …)" 표기를 승인 상태에 맞춤 | 표기 정리. 결정 내용은 바뀌지 않음(검토 [16]) |

- 검토 기록: [adr-review-2026-11-20.md](../architecture/adr-review-2026-11-20.md). 사람이 권고를 일괄 채택했다(2026-11-20).

## References

- Kubernetes ConfigMap (1MiB): https://kubernetes.io/docs/concepts/configuration/configmap/
- Kubernetes Volumes — emptyDir: https://kubernetes.io/docs/concepts/storage/volumes/#emptydir
- Kubernetes Network Policies: https://kubernetes.io/docs/concepts/services-networking/network-policies/
- kube-apiserver (`--event-ttl` 기본 1h): https://kubernetes.io/docs/reference/command-line-tools-reference/kube-apiserver/
- Kubernetes Logging Architecture: https://kubernetes.io/docs/concepts/cluster-administration/logging/
- SQLite How To Corrupt (§2.1): https://sqlite.org/howtocorrupt.html
- Go GC Guide (`GOMEMLIMIT`): https://go.dev/doc/gc-guide
- PostgreSQL Explicit Locking (행 잠금, 교착 감지): https://www.postgresql.org/docs/current/explicit-locking.html
- PostgreSQL SELECT — The Locking Clause (`FOR UPDATE`): https://www.postgresql.org/docs/current/sql-select.html#SQL-FOR-UPDATE-SHARE
- PostgreSQL INSERT — ON CONFLICT: https://www.postgresql.org/docs/current/sql-insert.html
- Supabase pricing: https://supabase.com/pricing
- Supabase free project pausing: https://supabase.com/docs/guides/platform/free-project-pausing
- Neon pricing: https://neon.com/pricing
- Neon Free plan limits FAQ: https://neon.com/faqs/free-plan-limits-and-quotas
- Aiven for PostgreSQL free tier: https://aiven.io/docs/products/postgresql/concepts/pg-free-tier
- Aiven PostgreSQL backups: https://aiven.io/docs/products/postgresql/concepts/pg-backups
- Vercel Marketplace storage integrations (provider selection pending): https://vercel.com/docs/marketplace-storage
