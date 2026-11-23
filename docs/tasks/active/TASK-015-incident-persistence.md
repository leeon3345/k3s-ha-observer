# TASK-015: Incident·상태 전이·관측자 이벤트 DB 저장과 Hub 재시작 복구

- Status: APPROVED (2026-11-23, Human)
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
