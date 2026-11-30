# TASK-010: Dashboard — 조회 API, 읽기 전용 토큰, 직접 그린 SVG 화면

- Status: DONE (2026-11-22, Human)
- Related ADR: [ADR-009](../../decisions/ADR-009-dashboard.md) D1\~D8 (Accepted), [ADR-007](../../decisions/ADR-007-storage-durability.md) D4 (Accepted), [ADR-001](../../decisions/ADR-001-observer-architecture.md) D1 (Accepted)
- Date: 2026-11-20
- Branch: `task/010-dashboard`
- 선행: TASK-004 머지, ADR-009 Accepted(2026-11-20 승인됨). 화면 시안(Scope 1)을 먼저 만든다
- 패키지: 새 `internal/api`(조회 API·토큰·정적 파일 `embed`). 다른 패키지는 건드리지 않는다. 데이터는 함수로 받고 개발 중에는 목업 데이터를 쓴다. 실제 데이터 연결은 TASK-012
- 병렬: 묶음 2의 다른 Task와 동시에 진행 가능

> `APPROVED` 전에는 구현하지 않는다(Playbook §4).

## Objective

ADR-009의 기본 한 화면과 조회 API를 만든다. 라이브러리 없이 순수 JS·SVG로 그린다.

## Scope / Out of Scope

### Scope

1. **화면 시안 먼저** (ADR-009 V2): 목업 JSON으로 열리는 정적 HTML을 만들고, 사람이 Mac 브라우저에서 1440×900·1920×1080으로 확인·승인한 뒤 본 구현으로 옮긴다.
2. **기본 화면** (ADR-009 D4): 상단 요약(노드·서비스 상태 수, 관측자 상태, "N초 전 갱신"), 노드 띠(Heartbeat 상태, CPU·메모리·디스크), 서비스 카드(상태, 원인 분류, 응답 시간, 1분 오류율, CPU·메모리 비율), 차트(CPU·메모리, 응답 시간 최근 15분, 임계값 선), 장애 목록(열린·최근 Incident, 근거 펼치기, 노드 Incident 아래 연결된 서비스 Incident 묶음).
3. **UX 기준** (ADR-009 D1): 어두운 배경, 상태 색 고정(UP 초록, WARN 노랑, DOWN 빨강, Suspected·Unreachable 회보라, 관측자 문제 파랑), 색 + 글자·아이콘, 고정폭 숫자·단위, 스크롤 없음, 새 Incident 몇 초 강조(깜빡임 없음), 시각은 KST.
4. **갱신** (ADR-009 D3): 5초 폴링, 실패 시 마지막 화면 유지 + "Hub 연결 끊김, 마지막 갱신 N초 전" 띠, 재시작 유예 띠.
5. **조회 API** (ADR-009 D8): `/api/v1/summary`, `/nodes`, `/services`, `/incidents?since=`, `/metrics?target=&since=`, `/topology`(TASK-014 전에는 빈 목록), `/export?since=&until=`(시간 범위 필수·최대 범위 제한). 응답에 생성 시각. 응답 크기 제한.
6. **읽기 전용 토큰** (ADR-009 D5): Secret 파일에서 읽음. 브라우저는 토큰 입력 → **상태 없는 HMAC 쿠키**(`HttpOnly`·`SameSite=Strict`, `Secure` 없음), `curl`은 `Authorization: Bearer`. 상수 시간 비교, 실패는 횟수만 기록. 토큰 파일이 없으면 모든 요청을 거부한다(fail closed).
   - **토큰을 요구하는 경로: 화면(`/`)·`/api/v1/*`·`/diag`.** `/healthz`·`/readyz`는 kubelet Probe가 쓰므로 인증하지 않는다(2026-11-20 확정). 지금 `diag.Register`는 셋을 한꺼번에 등록하므로, TASK-012가 조회 포트에 헬스(무인증)와 `/diag`(이 Task의 토큰 미들웨어로 감쌈)를 나눠 붙인다. 이 Task는 토큰 미들웨어를 따로 내보낸다.
7. 토폴로지 탭은 자리만 둔다(그리기는 TASK-014).
8. **함수 계약**: `api.New(api.Options{...})`가 `http.Handler`(화면·API)와 토큰 미들웨어를 내보낸다. 데이터는 `Options`의 함수가 api 패키지의 응답 구조체로 돌려준다(TASK-012가 저장소·엔진에서 변환). 조회 포트는 컨테이너 포트 8090(제안, NodePort 30080은 TASK-011), 리스너 연결은 TASK-012.

### Out of Scope

| 항목 | 담당 |
|---|---|
| 토폴로지 배치·Edge 표현 | TASK-014 |
| 실제 데이터 연결, 리스너 분리 | TASK-012 |
| 번들의 Incident·K4 DB 구간 | TASK-012. 메트릭 구간은 Hub 15분 메모리만(메트릭 DB 저장은 3단계) |

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | 시안을 사람이 승인했다(V2) | 사람 확인 기록 |
| AC2 | 목업 데이터(정상·장애 2종)로 1440×900·1920×1080에서 스크롤 없이 요약·서비스·차트·장애 목록이 보인다(V1) | 스크린샷(사람 Mac) |
| AC3 | 토큰 없음·틀림 → 401, 맞음 → 200. 쿠키가 Hub 재생성(같은 Secret) 뒤에도 유효하다. 토큰 파일이 없으면 전부 거부. 로그에 토큰 값이 없다(V5) | 테스트 로그 |
| AC4 | 정적 파일에 외부 스크립트·CDN 참조가 없다(V9) | 테스트(파일 검사) |
| AC5 | API 응답 스키마 테스트, CI 통과 | CI 링크 |

## Test Plan

- AI: API·토큰 테스트, 정적 파일 검사, CI. 화면 확인용 정적 HTML 제공.
- 사람: 시안 승인, 해상도별 스크린샷(클라우드 브라우저는 클러스터 NodePort에 닿지 않음).

## Expected Evidence

- 시안 승인 기록, 스크린샷, CI 링크, 변경 파일과 Diff

## 다음 Task로 넘기는 개선 (2026-11-22, 사용자 검토 요청)

대시보드 개선 요청 중 이 Task의 Scope 안에서 끝나는 것(서비스 이름 잘림·카드 구조, 차트 범례의 현재 값, 임계값 초과 구간 강조, 수집 중단 구간 표시, 장애 목록의 지속·복구 열 분리와 "최근 종료" 구분, 도달 불가 노드의 "측정값 없음" 표시)만 반영했다. 아래는 새 데이터·수집·wire 변경이 필요해 이 Task의 범위(Scope·Out of Scope)를 넘으므로 해당 Task에서 다룬다. 값은 Hub가 채우지 않으면 화면에도 비워 둔다(임의 생성 금지).

| 항목 | 이유 | 넘길 곳 |
|---|---|---|
| 노드 Network I/O(노드 띠·차트), 마지막 메트릭 수신 시각 | ADR-009 D4 노드 띠는 CPU·메모리·디스크다. 응답 타입 필드 추가와 값 공급이 필요하다 | TASK-012 (데이터 함수 연결 때 `internal/api` 타입에 필드 추가) |
| p95 응답 시간·오류율·Timeout 시계열, 차트의 장애 시작 시점 표시 | 새 시계열과 Incident 연결이 필요하다 | TASK-012 |
| 요약의 Collector·Agent 상태 개수 | `Observer` 필드 확장과 Hub 값 공급이 필요하다 | TASK-012 |
| 서비스 카드 상세 보기(추가 메트릭) | 추가 메트릭 공급이 먼저다. 화면 배치는 실험 뒤 조정(ADR-009 D4) | TASK-012 이후 |
| 토폴로지 L1\~L3: 방향성 Edge, Edge별 RTT·Timeout·실패 표시, 실제 통신 기반 자동 발견·동적 갱신, 검색·필터·경로 강조 | conntrack 수집, wire 변경(별도 PR), 경계 테스트 행 추가가 필요하다(ADR-011, ADR-009 D6) | TASK-014 (문서 초안 작성 필요) |

이 Task가 남긴 연결점: `/api/v1/topology`와 `Topology`·`TopologyEdge` 응답 타입(`source`는 `observed`/`probe`), 화면의 토폴로지 탭 자리.

## Evidence

구현 PR: [#62](https://github.com/leeon3345/k3s-ha-observer/pull/62) (머지 `ce8b97a`). head 커밋 `e3e7b10`의 CI check run `verify`는 `success`였다.

### AC별 판정

| AC | 판정 | 근거 (`internal/api`) |
|---|---|---|
| AC1 | 사람 결정으로 갈음 | 2026-11-22 사람이 시안을 본 뒤 수정 1건(목업 화면에 "목업 데이터" 띠)을 요청했고 그 수정(`e3e7b10`)을 반영한 뒤 머지·DONE을 지시했다. 별도 승인 문구는 없으며 이 결정을 AC1의 사람 확인으로 본다 |
| AC2 | AI 환경 충족, 사람 스크린샷 없음 | 헤드리스 Chrome 캡처와 DOM 측정으로 정상·장애 목업의 1440×900·1920×1080 스크롤 0을 확인했다. 사람 Mac 스크린샷(`Claude outputs/task-010-screenshots.sh`)은 이 Task에 첨부되지 않았고, 보고서용 스크린샷은 실제 데이터 연결(TASK-012) 뒤 다시 찍는다 |
| AC3 | 충족 | `TestTokenRequired`(없음·틀림 401, 맞음 200), `TestLoginCookie`(HMAC 값, HttpOnly, SameSite=Strict, Secure 없음), `TestCookieSurvivesHubRecreation`, `TestFailClosed`(파일 없음·빈 파일·16자 미만 등), `TestTokenFileReload`, `TestNoTokenInLogsOrResponses`, `TestTokenNotAcceptedInURL`, `TestFailureLogIsRateLimited` |
| AC4 | 충족 | `TestNoExternalReferences`, `TestHTMLUsesOnlyThisOrigin`, `TestStaticFileSet`, `TestScriptsDoNotBuildMarkup`, 응답 헤더 CSP `TestResponseHeaders` |
| AC5 | 충족 | 응답 스키마 `TestSummary`·`TestNodesAndServices`·`TestIncidents`·`TestMetrics`·`TestTopology`·`TestExport*`, 목업↔타입 `TestMockMatchesAPITypes`, 목업 띠 `TestMockBar`, PR #62 CI `verify` success |

경계 테스트(`internal/archtest`)는 수정하지 않았고 `internal/api`는 `internal/wire`만 허용된 채 통과했다. `cmd/*`·wire·`go.mod`는 바꾸지 않았다.

### 남는 일 (2026-11-22, Human)

- 실제 Hub·저장소·엔진 연결, 리스너 분리, `/diag` 토큰 연결은 TASK-012다. ADR-009 V3\~V8(자동 갱신 실측, E5-H 화면, 토큰 curl, 번들, 토폴로지, 실패 Edge)은 그 뒤 사람 검증이다.
- 이 Task에서 범위 밖이라 넘긴 개선(노드 Network I/O·마지막 메트릭 수신 시각, p95·오류율·Timeout 시계열, 차트의 장애 시작 시점, Collector·Agent 상태 개수)은 위 "다음 Task로 넘기는 개선" 표대로 TASK-012가 데이터와 함께 맡는다. 토폴로지 L1\~L3는 TASK-014다.
- 기본값으로 정한 것: 쿠키는 세션 쿠키(Max-Age 없음), 토큰은 16자 미만이면 거부(스크립트가 만드는 64자 hex는 통과).
- 목업(`mock.js`·`mock-data.js`)은 배포된 Hub에서도 `?mock=…`로 열린다. 구분은 화면 최상단 "목업 데이터" 띠이며, 보고서용 스크린샷에는 이 띠가 없는 실제 데이터 화면만 쓴다.
