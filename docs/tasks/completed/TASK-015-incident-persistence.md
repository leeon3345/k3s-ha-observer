# TASK-015: Incident·상태 전이·관측자 이벤트 DB 저장과 Hub 재시작 복구

- Status: DONE (2026-11-24, Human)
- Related ADR: [ADR-007](../../decisions/ADR-007-storage-durability.md) D1(K3·K4)·D2·D3-3·D3-4·D4·D5·U1·U6·Security (Accepted), [adr-007-review-log.md](../../architecture/adr-007-review-log.md) §12.1(Supabase 선정), [ADR-005](../../decisions/ADR-005-heartbeat-node-failure.md) D1 재시작 유예·D3 E5-H (Accepted), [ADR-010](../../decisions/ADR-010-go-build-image.md) 라이브러리 정책·TLS 메모 (Accepted)
- Date: 2026-11-22
- Branch: `task/015-incident-persistence`
- 선행: TASK-012 머지(Hub 배선과 `OnEvents`·`Restore` 자리). 구현과 로컬 PostgreSQL 테스트는 TASK-012와 겹쳐 시작해도 되고, `internal/hub` 연결 부분만 TASK-012 머지 뒤에 한다
- 후행: E5-H 실험(Hub 노드 장애 뒤 이력 연속), 15분보다 긴 증거 번들
- 패키지: 새 `internal/persist`(DB 접근·스키마·재시도), `internal/engine`(복구용 생성자와 Incident ID 접두사만, Q3), `internal/hub`(연결), `internal/config`(DSN 파일 경로), `internal/archtest`(경계 표 한 줄), `go.mod`·`go.sum`(`pgx`, Q1)
- 분할 (사람 결정 2026-11-22): 원래 TASK-012에 예약한 "Incident·K4 DB 저장·재시작 복구"를 이 Task로 뗐다

> `APPROVED` 전에는 구현하지 않는다(Playbook §4).

## Objective

Hub가 재시작·재배치돼도 Incident와 관측자 이벤트 이력이 이어지게 한다. 이 Task가 끝나면 E5-H에서 새 Hub가 DB에서 열린 Incident를 같은 ID로 이어 가고, 증거 번들이 메모리 15분을 넘는 구간의 Incident·K4를 담는다. 범위는 requirements-analysis §5.1의 1단계(K3·K4)다. 메트릭·Probe(K1·K2) DB 저장과 `PERSIST_GAP`은 3단계로 남긴다.

## Scope / Out of Scope

### Scope

1. **스키마와 마이그레이션** (ADR-007 D1·D2·U3)
   - 테이블: `targets_state`(대상별 현재 상태 행, 잠금 단위), `incidents`(K3 본체, 근거 ≤ 2KiB + `truncated`), `incident_transitions`(고유 키 `(incident_id, transition_seq)`), `observer_events`(K4), `hub_instances`(`hub_instance_id`, 시작·마지막 `committed_at`).
   - 모든 시각은 UTC `timestamptz`. `observed_at`(판정 근거 시각)·`received_at`(Hub 판정 시각)·`committed_at`(DB 기록 시각)을 따로 둔다.
   - 마이그레이션은 SQL 파일을 `embed`하고 시작할 때 버전 표로 한 번만 적용한다(마이그레이션 라이브러리 없음). 되돌리기 SQL은 두지 않는다.
   - 보존: K3·K4 최근 1,000건. 초과분은 저장 주기마다 오래된 닫힌 Incident부터 지우고 카운터를 올린다(ADR-007 D2).
2. **상태 전이 저장** (ADR-007 D3-3)
   - TASK-012의 `OnEvents`로 받은 이벤트 묶음을 트랜잭션 하나로 쓴다: 바뀌는 대상 행을 **대상 ID 정렬 순서로 `SELECT … FOR UPDATE`** → 상태 갱신 → Incident 열기·갱신·닫기 → 관련 K4. `ON CONFLICT DO NOTHING`으로 재시도 중복을 막는다.
   - 엔진 루프를 막지 않는다. 이벤트는 저장 대기 큐(상한 1,000건, 넘치면 가장 오래된 것부터 버리고 K4·로그)에 넣고 writer goroutine 하나가 순서대로 쓴다. 실패하면 backoff 재시도, 교착·`lock_timeout`이면 롤백 뒤 재시도. `lock_timeout` 초기값은 5초(Q4).
   - 저장되지 않은 Incident는 API에 `pending: true`로 내보내고 화면에 "저장 대기"로 표시한다.
3. **저장소 상태** (ADR-007 U1): `storage: ok | degraded | disabled`를 `/diag`·`api.Observer`에 싣는다. DSN 파일이 없으면 `disabled`로 메모리만 쓰고(TASK-012 동작 그대로), 연결 실패·저장 실패가 이어지면 `degraded`. 수신·탐지·대시보드는 저장소 상태와 무관하게 계속된다.
4. **재시작 복구** (ADR-007 D5, TASK-012 `Restore`)
   - 시작 시 DB에서 열린 Incident, 대상별 마지막 상태, 이전 인스턴스의 마지막 `committed_at`을 읽어 엔진 상태를 만든다(`engine.Restore`, Scope 5). K4에 `OBSERVER_START`(이전 인스턴스 ID·마지막 `committed_at` 포함)를 기록한다.
   - 복구한 대상 상태는 "last known / 재확인 중"으로 내보낸다. 유예(Hub 가동 15초 + TokenReview 첫 성공 뒤 15초, ADR-005 D1)가 끝나기 전에는 무수신 판정을 하지 않는다 — 엔진이 이미 구현한 유예(`HubGrace`·`TokenReviewGrace`)를 그대로 쓴다.
   - 재시작 당시 열려 있던 Incident는 같은 ID로 열어 두고, 관측 공백을 `observer_restart` 전이로 기록한다.
   - DB에 닿지 못하면 빈 상태로 시작하고 `degraded`로 보고한다. 시작을 막지 않는다.
5. **엔진 보완** (Q3): Incident ID가 Hub 재시작 뒤 충돌하지 않게 `engine.Config`에 ID 접두사(Hub `boot_id` 앞 8자)를 두고 `inc-<접두사>-NNNNNN`으로 만든다. 지금 ID(`inc-000001`)는 프로세스마다 1부터 다시 세므로 DB 고유 키와 부딪힌다. 복구용 `engine.Restore(cfg, open []Incident, last map[대상]상태) State`를 추가한다. 둘 다 같은 입력이면 같은 출력이라는 TASK-009 AC2 (e)를 지킨다.
6. **증거 번들의 DB 구간** (ADR-007 D4): `api.Options.Export`가 요청 구간의 K3·K4를 DB에서 읽어 메모리 구간과 합친다. `hub_instance_id`, `exported_at`, 실제 보존 시작 시각, 저장 대기 항목을 넣는다. 메트릭 구간은 메모리 15분 그대로다.
7. **연결과 TLS** (ADR-007 Security, §12.1)
   - DSN은 `OBSERVER_DB_DSN_FILE`(deploy `40`에 이미 있음)의 파일에서 읽는다. 값은 로그·`/diag`에 남기지 않고 호스트 이름만 남긴다.
   - Supabase shared pooler **session mode** 5432(IPv4)로 접속한다. `sslmode=verify-full`. **첫 단계로 CA 제공 방식을 확인한다(V-P P9)**: distroless CA 묶음으로 검증되는지 사람이 스크립트로 확인하고, 안 되면 제공자 CA를 ConfigMap으로 마운트하는 안을 보고한다.
   - NetworkPolicy egress는 바꾸지 않는다(Hub egress는 이미 제한 없음, ADR-007 Security). 바꿔야 하면 멈추고 보고한다.
8. **사람용 스크립트**
   - `scripts/task-015-db-check.sh`: `tls`(CA 검증 확인), `latency`(V-L L1: `received_at`→`committed_at` 1시간 p50/p95/p99), `dump`(U6: 실험일 `pg_dump`로 K3·K4 테이블 저장, 파일은 저장소 밖 경로).
   - DB 자격 증명은 스크립트가 묻는다. 파일·인자·환경변수로 받지 않는다(TASK-011 `create-secrets.sh` 방식).

### Out of Scope

| 항목 | 담당 |
|---|---|
| 메트릭·Probe(K1·K2) DB 비동기 저장, `last_persisted_seq`, `PERSIST_GAP` | 3단계 |
| Edge(K7) 저장 | TASK-014(필요하면) |
| 기준선 DB 저장 | 3단계 |
| 대기 Hub, Hub 2개 동시 운영 | ADR-005 D3 보류 |

## 함수 계약

- `persist.Open(ctx, persist.Options{DSNFile, LockTimeout, QueueLimit, Logger}) (*Store, error)` — 연결·마이그레이션. 실패해도 `*Store`를 돌려주고 상태는 `degraded`(재연결은 writer가 한다). DSN 파일이 없으면 `disabled`.
- `(*Store).Enqueue([]engine.Event)` — TASK-012 `OnEvents`에 그대로 연결. 막히지 않는다.
- `(*Store).Restore(ctx) (engine.State, []api.Incident, error)` — TASK-012 `Restore`에 연결.
- `(*Store).Export(ctx, since, until)` — 번들의 DB 구간.
- `(*Store).Status() Status` — `storage` 값과 카운터.

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | 로컬 PostgreSQL(CI는 `services: postgres`, Q2)에서 같은 이벤트 묶음을 두 번 써도 전이가 한 번만 있고, 같은 대상을 바꾸는 묶음 둘을 동시에 써도 교착 없이 끝난다(`-race`) | 테스트 로그 |
| AC2 | DB를 끊은 동안 엔진·수신이 계속되고 `storage: degraded`, Incident는 `pending`. DB가 돌아오면 순서대로 저장되고 `pending`이 풀린다 | 테스트 로그 |
| AC3 | 재시작 복구: Hub A가 Incident를 열고 종료 → 같은 DB로 Hub B 시작 → 같은 ID의 Incident가 열려 있고, `OBSERVER_START`에 A의 ID·마지막 `committed_at`이 있으며, 유예 동안 새 Unreachable이 없다 | 테스트 로그(가짜 시계) |
| AC4 | Incident ID가 두 Hub 인스턴스 사이에 겹치지 않는다. TASK-009 AC2 (e) 결정성 테스트가 그대로 통과한다 | 테스트 로그 |
| AC5 | DSN·비밀번호가 로그·`/diag`·오류 메시지에 없다(호스트만) | 테스트 |
| AC6 | 보존: K3·K4가 1,000건을 넘으면 오래된 닫힌 것부터 지워지고 열린 Incident는 남는다 | 테스트 로그 |
| AC7 | 경계 표에 `internal/persist` 한 줄, `go.sum` 커밋, CI 통과 | CI 링크 |
| AC8 | (사람) Supabase에서 `task-015-db-check.sh tls` 통과, Hub Pod 삭제 뒤 새 Hub가 열린 Incident를 같은 ID로 이어 감(ADR-007 Verification "Hub 재배치") | 실행 출력 |

## Test Plan

- AI: 로컬 PostgreSQL 통합 테스트(스키마·전이·동시성·복구·보존), 엔진 복구 표 테스트, CI(`services: postgres`).
- 사람: AC8, V-L L1(저장 지연), E5-H(TASK-013 절차), 실험일 `pg_dump`.

## Expected Evidence

- CI 링크, 통합 테스트 로그, `task-015-db-check.sh` 출력(정제 후), E5-H 전후 번들

## Security Considerations

- DB 자격 증명은 `observer-system`의 `observer-db` Secret에만 둔다(사람이 `create-secrets.sh`로 생성). AI는 Secret을 읽지 않는다(Playbook §7.2).
- `sslmode=verify-full`로 서버 인증서를 검증한다. 검증을 끄는 설정(`sslmode=require` 이하)은 받지 않고 시작 시 거부한다.
- DB에 나가는 데이터는 Pod·노드 이름, Pod IP, 판정 수치, 근거 문자열뿐이다. 토큰·요청 본문·헤더 값은 넣지 않는다(ADR-007 U5).
- Supabase Data API는 꺼 둔 상태를 유지한다(§12.1). 테이블에 RLS를 켜지 않으므로 Data API를 켜면 안 된다는 점을 README에 적는다.

## 승인 전 확인할 질문

| ID | 질문 | 제안 |
|---|---|---|
| Q1 | PostgreSQL 드라이버 | `github.com/jackc/pgx/v5`(순수 Go, `CGO_ENABLED=0` 빌드 유지, ADR-007이 예로 든 것). 대안 `lib/pq`는 유지보수 모드이고 `database/sql`만 지원한다. 표준 라이브러리에는 PostgreSQL 프로토콜 구현이 없다 |
| Q2 | CI에서 DB 테스트 | `ci.yml`에 `services: postgres`(공식 이미지, digest 고정)를 더한다. DB 테스트는 `OBSERVER_TEST_DSN`이 있을 때만 돌고, 없으면 건너뛴다고 출력한다(로컬 편의) |
| Q3 | 엔진 패키지 수정 | ID 접두사와 `Restore` 두 가지만 이 Task에서 고친다. TASK-009는 DONE이지만 기능 추가이고 기존 테스트를 바꾸지 않는다 |
| Q4 | `lock_timeout` 초기값 | 5초. 저장 주기(10초) 안에 재시도가 한 번 들어가는 값이다. V-L 측정 뒤 조정 |
| Q5 | 메트릭 DB 저장(K1·K2)을 이 Task에 넣을까 | 넣지 않는다. 1단계 범위(K3·K4)로 E5-H와 번들 요구를 충족한다. 넣으면 `PERSIST_GAP`·`last_persisted_seq`까지 따라와 범위가 두 배가 된다 |

## Evidence

작성: 구현 세션(2026-11-24). `DONE`은 사람이 정했다(아래 "DONE 판정").

- PR·CI: [PR #74](https://github.com/leeon3345/k3s-ha-observer/pull/74)(구현, 머지 `c7a5fe9`)와 [PR #77](https://github.com/leeon3345/k3s-ha-observer/pull/77)(AC8 확인용 변경: 새 이미지 digest, 제공자 CA 마운트, `continuity` 스크립트, 파싱 오류 가림 수정, 머지 `629df2f`, CI `verify` success [run 45327319211](https://github.com/leeon3345/k3s-ha-observer/actions/runs/45327319211)). CI `verify` success: [run 45207999656](https://github.com/leeon3345/k3s-ha-observer/actions/runs/45207999656) (head `39bf270`, `services: postgres`가 healthy, `internal/persist` 테스트 3.7초로 DB 테스트가 건너뛰어지지 않고 실행됨). 이 문서만 바꾸는 마지막 Commit 뒤의 CI 결과는 머지 전에 다시 확인한다.
- 로컬 실행(Mac, go1.27.4, PostgreSQL 16.15): `gofmt -l .` 출력 없음, `go vet ./...`(linux/arm64 포함)·`staticcheck ./...`·`CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./...` 통과, `OBSERVER_TEST_DSN=… go test -race -count=1 ./...` 종료 코드 0. `internal/persist`는 `-count=5 -race`로 5회 연속 통과. 판정은 CI(`ci.yml`, `services: postgres`)가 한다.

### 사람 결정과 변경 범위

| 결정 | 근거 |
|---|---|
| Q1\~Q5 제안대로 승인, K1·K2 DB 저장 제외 | 2026-11-23, Human |
| `internal/api`(`Incident.Pending`, `Observer.Storage`, 대시보드 표시)와 경계 표 `internal/hub` 행의 `internal/persist` 추가 허용 | 2026-11-24, Human. Task의 패키지 줄에 없던 변경이라 멈추고 물어 승인받았다 |
| 이벤트만으로는 최초 신호 시각·노드 연결을 복구할 수 없어 `Store.Enqueue(events, snapshots...)`가 Incident 스냅샷을 선택 인자로 받는다 | 함수 계약의 `Enqueue([]engine.Event)` 호출은 그대로 동작한다 |
| `ci.yml`·`deploy/README.md`·`deploy/40` 주석·`scripts/`·`go.mod`·`go.sum` | Task 본문(Q2, Scope 7·8, Security)이 요구한 파일 |

### AC별 판정

| ID | 판정 | 근거 테스트 |
|---|---|---|
| AC1 | 충족 | `persist`: `TestWriteTwiceChangesNothing`(같은 묶음 두 번), `TestConcurrentWritersDoNotDeadlock`(반대 순서 두 writer, `-race`), `TestLockTimeoutRollsBackAndRetries`(`lock_timeout` 롤백 뒤 재시도). 락 순서 정렬을 끄면 교착 테스트가 실패함을 확인 |
| AC2 | 충족 | `persist`: `TestOutageThenRecovery`(TCP 프록시로 DB 차단·복구). `hub`: `TestDatabaseAwayKeepsTheHubGoing`(`/readyz` 200, 서비스 DOWN 판정 유지, `observer.storage=degraded`, `incident.pending=true`) |
| AC3 | 충족 | `persist`: `TestRestartRecovery`(엔진 시각을 직접 넘기는 방식). `hub`: `TestHubStoresIncidentsAndAnotherHubContinuesThem`(Hub A 종료 → Hub B가 같은 ID로 열린 Incident를 보여 줌, 유예 중, 번들에 `OBSERVER_START`(A의 ID)·`observer_restart`). 가짜 시계는 Hub 쪽이 쓰는 `Options.Now` |
| AC4 | 충족 | `engine`: `TestIncidentIDPrefix`, `TestRestoreIsDeterministic`, 기존 TASK-009 AC2 (e) 테스트 무변경 통과. `persist`: `TestIncidentIDsDoNotMeet` |
| AC5 | 충족 | `persist`: `TestNoSecretAnywhere`, `TestDSNRefusesWhatDoesNotVerify`. `hub`: `TestDatabaseAwayKeepsTheHubGoing`(`/diag`·summary·incidents·번들·로그에 비밀번호·사용자·DSN 없음, 호스트만), `TestInsecureDatabaseStringStopsTheHub` |
| AC6 | 충족 | `persist`: `TestRetention`(오래된 닫힌 Incident부터 삭제, 열린 것·최근 이벤트 유지, 삭제한 행 수 카운터) |
| AC7 | 충족 | 경계 표 `internal/persist`·`internal/hub` 행, `go.sum` 커밋, CI `verify` success(위 링크) |
| AC8 | 충족 | 사람 실행 2026-11-24, master-1. `tls`(제공자 CA PASS, 아래 P9)와 `continuity before|after`(5 PASS, 0 FAIL). 아래 "AC8 실행 기록" |

### P9 확인 결과 (TLS CA 제공 방식, 2026-11-24, 사람 실행, master-1)

`scripts/task-015-db-check.sh tls`, 호스트 `aws-1-ap-northeast-1.pooler.supabase.com:5432`, OpenSSL 3.0.13.

- IPv4 도달: PASS(`13.114.6.6`, `18.176.230.146`, `57.182.231.186`).
- 서버 체인: `*.pooler.supabase.com`(\~2030-03-11) ← `Supabase Intermediate 2021 CA`(\~2033-10-21) ← `Supabase Root 2021 CA`(자체 서명, \~2031-04-26).
- distroless 번들(150개): **FAIL**, `Verify return code: 19 (self-signed certificate in certificate chain)`.
- 제공자 CA 파일(Supabase에서 받은 루트): **PASS**, `Verify return code: 0 (ok)`.
- 결정: ADR-007 Security가 정해 둔 예비안으로 간다. 제공자 CA를 ConfigMap `observer-db-ca`로 `/etc/observer/db-ca`에 마운트하고 DSN에 `sslrootcert=/etc/observer/db-ca/ca.crt`를 붙인다. 코드 변경은 없다. 로컬 TLS PostgreSQL에서 `verify-full` + `sslrootcert`는 `storage ok`, `sslrootcert` 없이는 x509 실패로 `degraded`임을 확인했고, `persist`의 단위 테스트(`TestDSNWithProviderRootCert`, `TestDSNRootCertMissingFileRefusesToStart`, `TestRootCertDoesNotWeakenTheMode`)가 파싱 규칙을 고정한다. 파일이 없으면 Hub는 시작을 거부한다.

### AC8 실행 기록 (2026-11-24, 사람 실행, master-1, 이미지 `sha256:eb1bb353…` = 커밋 `5712a7e`)

순서: ConfigMap `observer-db-ca` 생성 → `create-secrets.sh`로 `observer-db`(session pooler, `sslmode=verify-full&sslrootcert=/etc/observer/db-ca/ca.crt`) → `apply.sh` → Hub 로그 `state restored`(DB 연결·TLS 검증·스키마 적용·읽기 성공) → `emailservice` 0 스케일로 Incident를 열어 둠 → `continuity before` → Hub Pod 삭제 → `continuity after`.

- 첫 기동은 실패했다. Secret의 DSN 앞에 `$ `(셸 프롬프트)가 붙어 `invalid configuration`으로 CrashLoop. Secret을 다시 만들자 정상. 이 사고에서 파싱 실패 오류가 사용자 이름(프로젝트 ref)을 로그에 찍는 결함을 찾아 고쳤다(`d34a8d5`, `TestParseFailureQuotesNothing`). 비밀번호는 드라이버가 가려 노출되지 않았다.
- `before`: Hub `observer-hub-5b77f47697-gdcgw`(master-3, boot_id `d164bacc…`), `observer.storage=ok`, `/diag storage: committed=9 retries=0 dropped=0`, 열린 Incident `inc-d164bacc-000001`(availability/emailservice, down) `[stored]`.
- `after`: 새 Pod `observer-hub-5b77f47697-qblzd`(master-3, boot_id `99a47692…`)가 Pod 출현 0초 뒤 Ready. 같은 Incident ID가 열려 있음(PASS), `observer.storage=ok`, `restart_grace=true`(PASS). 번들에 `OBSERVER_START previous_instance=d164bacc… previous_last_committed_at=2026-11-24T04:29:25.92156Z open_incidents_restored=1`(PASS), 열린 Incident마다 `observer_restart`(PASS). 시작 직후라 `queued_events=16 pending_incidents=1`로 그 Incident가 `pending`이었고 번들 `notes`에 `pending, not yet stored`가 실렸다.
- 1\~2분 뒤: `queued_events=0 pending_incidents=0 committed=10 retries=0 dropped=0 consecutive_failures=0`, `storage=ok`. 큐가 비워지고 `pending`이 풀림.
- 한계: 이번 확인은 Pod 삭제(같은 노드 master-3에 재생성)다. 다른 노드로의 재배치와 노드 정지는 E5-H에서 본다. `latency`(V-L L1)와 `dump`는 아직 실행하지 않았다.

### 남는 일

- **사람**: 루트 CA 만료(2031-04-26) 전 ConfigMap `observer-db-ca` 교체.
- **사람**: `latency`(V-L L1, 1시간 이상 쌓인 뒤), E5-H(노드 정지), 실험일 `dump`. 이 PR 머지 뒤 `d34a8d5`(파싱 오류 가림 수정)를 담은 이미지를 다음에 빌드할 때 `deploy/40`·`50` digest를 다시 갱신한다.
- 엔진은 서비스 상태를 복구하지 않는다(복구하면 첫 Step에서 가짜 복구 전이가 나온다). 열린 Incident와 Agent 마지막 상태를 복구하고, 서비스 상태는 새 Probe 결과로 다시 구한다.
- 큐 넘침·DB 장애 중 Hub 재시작에서는 저장 대기 기록이 사라질 수 있다(ADR-007 D3-3). 메트릭(K1·K2) DB 저장과 `PERSIST_GAP`은 3단계.
- 실제 Supabase pooler(session mode)에서 `QueryExecModeExec`·`SET LOCAL`·`pg_advisory_xact_lock`이 그대로 동작하는지는 AC8 전에 확인되지 않았다. 로컬 PostgreSQL 16에서만 실행했다.

### DONE 판정 (2026-11-24, Human)

- AC1\~AC7: 구현 PR #74의 CI `verify` success와 위 근거 테스트. AC8: 사람이 master-1에서 `tls`와 `continuity before|after`를 실행했고(5 PASS, 0 FAIL), 결과를 위 "AC8 실행 기록"에 적었다.
- 이 Task 밖으로 넘긴 것(위 "남는 일"과 같다):
  - `latency`(V-L L1), E5-H(노드 정지와 다른 노드 재배치), 실험일 `dump`: 사람, TASK-013 절차와 실험 일정.
  - 파싱 오류 가림 수정(`d34a8d5`)을 담은 이미지 빌드와 `deploy/40`·`50` digest 갱신: 사람, 다음 이미지 빌드 때.
  - 루트 CA 만료(2031-04-26) 전 ConfigMap `observer-db-ca` 교체: 사람.
  - 메트릭·Probe(K1·K2) DB 저장과 `PERSIST_GAP`: 3단계.

