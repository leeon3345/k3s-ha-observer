# TASK-016: 대시보드 가독성·정보 위계 개편 적용

- Status: APPROVED (2026-11-26, Human)
- Related ADR: [ADR-009](../../decisions/ADR-009-dashboard.md) D4·D6·D7 (Accepted — **D6은 이 Task가 개정을 요구한다, Q1**), [ADR-011](../../decisions/ADR-011-observed-communication.md) D6 (Accepted), [ADR-001](../../decisions/ADR-001-observer-architecture.md) D2 (Accepted), [ADR-010](../../decisions/ADR-010-go-build-image.md) 라이브러리 정책 (Accepted)
- Date: 2026-11-26
- Branch: `task/016-dashboard-redesign`
- 선행: TASK-010·014 머지(완료). 디자인 세션 산출물 `dashboard-redesign/`(아래 Background)
- 패키지: `internal/api/static`(`index.html`·`style.css`·`app.js`), `internal/api`(`TopologyEdge`에 `system` 필드 하나와 테스트), `internal/topology`(Q5, UI와 다른 커밋)
- 마감: 12/1 제출. **11/27 안에 머지**한다(Q3). 머지 직후 사람이 배포하고, 실험(E1~E5)은 개편 배포 뒤에 시작한다(Scope 5)

> `APPROVED` 전에는 구현하지 않는다(Playbook §4). 이미지 빌드·배포는 사람이 한다. Q3으로 개편을 실험보다 먼저 배포하므로 "배포해도 됨"을 기다리지 않는다. 다만 digest 갱신 Commit은 사람이 새 이미지의 digest를 알려 준 뒤에 한다.

## Background

디자인 세션이 배포된 Hub의 `index.html`·`style.css`·`app.js`를 받아 개편안을 만들고 1440×900에서 측정했다. 산출물은 레포 루트의 `dashboard-redesign/`(Git에 없음, `web/` 3개 파일·`diff/`·`evidence/`·`tools/`·`internal/api/assetver/`)이다. `mock.js`·`mock-data.js`는 바뀌지 않았다.

디자인 세션이 짚은 개편 전 문제(측정값은 `evidence/before-*.json`): 루트 글자 약 13px 때문에 본문 대부분이 9~10px, 11px 미만 텍스트 253~328개, 글자 크기 19~20종, 정상일 때도 카드·배지가 모두 초록, 복구된 장애와 "열린 장애 없음"이 함께 보임, `.stale` 클래스가 차트 음영과 헤더 갱신 표시에 겹쳐 Hub 연결이 끊기면 "N초 전 갱신"이 거의 투명, 보조 텍스트 대비 3.31:1(AA 미달).

개편 내용: 상단 KPI 4장(열린 장애·서비스 정상 n/11·노드 정상 n/3·가장 느린 응답), 글자 크기 12/14/16/20/28px와 KPI 48px만 사용, 색은 상태에만 쓰고 카드 왼쪽 막대로 표시, 이상 서비스 왼쪽 위 정렬, 종료된 장애 "복구됨" 표시, 영문 판정 근거의 한국어 표시(원문은 `title`), 단색 SVG 아이콘, 토폴로지를 마인드맵형 트리로 재배치(정상 Edge 가는 회색, RTT 라벨은 커서를 올릴 때 표시, "RTT 모두 표시" 체크), 1100px 미만 한 열, 파비콘 data URI, 캐시 버스터 Go 패키지(`assetver`).

### 개발 세션이 확인한 것 (2026-11-26)

- 디자인의 "개편 전" 파일은 `main`(a30529b)의 `internal/api/static`과 3개 파일 모두 차이 0이다(diff를 거꾸로 적용해 비교). 덮어써도 TASK-014 이후 변경이 사라지지 않는다.
- `app.js` 82,819바이트 — `static_test.go`의 상한(98,304바이트) 안이다.
- 스크래치 복사본에 3개 파일을 덮어 `go test ./internal/api/...`를 돌리면 `TestMockBar` 1개가 실패한다(`--mock` 색 토큰이 사라짐). `assetver` 자체 테스트는 통과한다.
- TASK-014 Scope 5의 표현 요소(실선·빨간/노란 점선·meta-only 상자·굵기 3단계·흐림·Observer 토글·검색·클릭 상세·수집 중단 띠·범례 상시)는 코드에 남아 있다.
- 디자인 측정 JSON에 말줄임(`ellipsized`) 항목이 live 3·incident 7·normal 1개 있다. "잘린 텍스트 0"은 `overflow:hidden`+`scrollHeight`만 본 값이다. 그중에는 판정 근거 문장이 있다.
- 목업 막대가 흰 12px 띠로 바뀌어 이전(마젠타)보다 눈에 안 띈다. 목업 스크린샷이 실데이터로 보이면 안 된다는 `TestMockBar`의 목적(ADR-009 V1)과 어긋난다.

## Objective

개편안을 레포에 들여, 운영자가 정상·장애 상태를 숫자와 위치만으로 읽을 수 있게 한다(과제 §5 "스크롤 없이 핵심 정보 확인"). 기존 기능(ADR-009 D1·D2·D3, TASK-010·014의 화면 요건)과 정적 파일 정책(라이브러리·외부 참조·마크업 생성 금지)은 그대로 지키고, Accepted ADR과 달라지는 부분은 사람의 개정 결정을 거친다.

## Scope / Out of Scope

### Scope

1. **개편 파일 적용** — `dashboard-redesign/web/`의 `index.html`·`style.css`·`app.js`로 `internal/api/static/`의 같은 파일을 교체한다. 그 외 파일(`mock.js`·`mock-data.js`·`login.html`)은 바꾸지 않는다. `login.html`은 `<link>` 없이 스스로 완결되어야 한다는 기존 규칙을 유지한다.
2. **적용 전 수정 (개편안에서 고칠 것)**
   - `--mock` 색 토큰을 복구하고 상태 색과 겹치지 않게 한다. 목업 막대는 개편 전처럼 한눈에 구분되게 한다.
   - `TestMockBar`가 새 토큰 이름(`--status-ok`·`--status-caution`·`--status-warning`·`--status-critical`)과 비교하도록 갱신한다. 이름만 바뀌고 비교가 공허해지지 않게 한다. 이 밖의 기존 테스트 기대는 바꾸지 않는다.
   - 말줄임으로 잘리는 판정 근거·장애 사유 문장의 전문을 클릭 상세 또는 툴팁에서 읽을 수 있게 한다(목록은 AC6).
3. **ADR-009 개정 반영** — Q1 결정에 따라 D6(색·라벨 표현)과 D4 개정 기록을 남긴다. 개정은 사람이 `Accepted`로 승인하기 전에는 구현 근거로 쓰지 않는다(CLAUDE.md).
4. **측정 재현** — `dashboard-redesign/tools/measure.py`로 Chromium에서 live(스냅샷)·incident·normal·토폴로지를 다시 측정해 기준값과 비교한다(Q4 — 도구 설치 승인).
5. **토폴로지 잡음 Edge 분류** (`internal/topology`, `internal/api`, Q5, UI와 다른 커밋)
   - 규칙 1: 목적지가 observer workload(`observer-system`·`observer-net`)이면 `observer: true`. 기본 숨김, 기존 토글로 표시.
   - 규칙 2: 출발지가 인프라 Namespace(`kube-system`)이거나 목적지가 `default/kubernetes`인 Edge에 `system: true`(새 `omitempty` 필드). 기본 숨김, 별도 토글로 표시.
   - 분류 표 테스트에 두 규칙을 추가한다. 기존 TASK-014 테스트는 바꾸지 않고, Online Boutique 사이 Edge의 분류·매핑 결과는 바뀌지 않는다.
6. **Q1 표현 규칙** — 노드 상태색, Edge 선 종류·색, 유휴·gone·5분 미관측(연한 회색 + 짧은 점선), 비색 구분(DOWN·WARN 글자), 라벨 `p95 …ms·probe`(정상 Edge는 기본 숨김), `--mock` 보라 계열.
7. **배포 (사람)** — 머지 직후 이미지 빌드·적용은 사람이 한다. AI는 `build-push.sh` 명령과 적용 순서를 정리해 주고, digest 갱신 Commit은 digest를 받은 뒤 한다. 실험은 이 배포 뒤에 시작한다.

### Out of Scope

| 항목 | 담당 |
|---|---|
| 캐시 버스터 `assetver` 연결 | **제안: 이 Task에서 뺀다**(Q2). 필요하면 후속 PR |
| Hub 쪽 문제 4건(아래 "범위 밖으로 올리는 것") | 별도 Task 또는 ADR |
| `internal/engine`, `internal/hub`, API 응답 형식 | 범위 밖. API는 `TopologyEdge.system` 하나만 더한다(Q5). 그 밖의 필드는 그대로 |
| 새 라이브러리·폰트·이미지 파일 | `knownStatic`에 없는 파일은 테스트가 막는다 |
| `mock.js`·`mock-data.js` 변경 | 범위 밖 |
| `dashboard-redesign/`의 `evidence/`·`tools/` 커밋 | 커밋하지 않는다(PNG 약 4.7MB). 측정 요약만 Task Evidence에 적는다 |

## 범위 밖으로 올리는 것 (Hub 쪽, 디자인 세션 보고 + 개발 세션 검증)

| # | 디자인 세션 주장 | 개발 세션 확인 | 처리 |
|---|---|---|---|
| H1 | 종료된 노드 장애의 판정 근거가 복구 근거로 덮인다 | **맞다.** `closing()`이 `inc.Evidence`를 복구 근거로 교체한다(`internal/engine/incident.go`). 개시 시점 근거는 `EventIncidentOpened` 이벤트에만 남는다 | 별도 Task 제안: 개시 근거 보존. 과제 "판정 근거 기록"과 관련 |
| H2 | 같은 Agent 결과가 근거에 수십 번 저장된다 | **원인이 다르다.** `nodeEvidence`가 서비스×target×agent로 Point를 쌓는데 `PointResult`에 service·target이 없어 같은 결과처럼 보인다. 스냅샷의 master-3 Point 10개 중 서로 다른 것은 2개 | 같은 별도 Task에 포함. 2KiB 한도(`fit`) 낭비 |
| H3 | 18:35~21:21 노드 3개 도달 불가는 Agent 인증 실패 | **근거 부족.** `auth failures seen hub-wide`는 "이 Hub가 시작한 뒤" 누적값(`engine.go:191`)이라 그 구간의 값이 아니다. 세 노드가 몇 초 간격으로 함께 복구됐고 복구 때 카운터가 0이 아니었으므로 Hub 재시작은 아니다. 원인은 로그가 있어야 한다 | 사람이 Agent·Hub 로그와 그 시각의 작업을 확인한 뒤 실험 기록에서 분류. AI는 클러스터에 접근하지 않는다 |
| H4 | 실데이터 토폴로지에 external→frontend, 결제 경로가 없다 | 데이터로는 맞다(스냅샷에 `frontend → adservice·cartservice·currencyservice·productcatalogservice`뿐). 트래픽이 있어야 생긴다 | AC9·AC10의 트래픽 실행에서 해소. 별도 Task 불필요 |

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | `go test ./internal/api/...` 전체 통과. 기존 테스트의 변경은 `TestMockBar`의 토큰 이름 갱신뿐이고, `git diff`로 확인한다 | 테스트 로그, diff |
| AC2 | 정적 파일 정책 유지: 파일당 96KiB 이하, 외부 참조 없음(`data:` 파비콘의 SVG 네임스페이스 제외), `innerHTML` 등 마크업 생성 API 없음, 인라인 `<script>`·`style` 없음, `knownStatic` 외 파일 없음 | AC1의 기존 테스트 |
| AC3 | TASK-014 Scope 5·ADR-009 D6의 요소가 모두 남는다: 실선, 빨간 점선, 노란 점선, 연한 점선 상자(meta-only), 굵기 3단계, 흐림, Observer 발 토글(기본 숨김), 서비스 검색, 노드·Edge 클릭 상세와 경로 강조, 수집 중단 띠, 범례 상시(라벨 RTT의 의미 포함). 개정된 항목은 Q1 결정대로 | 요소별 확인 표(목업 incident 스크린샷) |
| AC4 | 목업 막대: `--mock` 토큰이 있고 상태 색 4개와 다르며, 목업 화면 스크린샷에서 막대가 한눈에 구분된다 | 테스트 로그, 스크린샷 |
| AC5 | 측정(Chromium, 1440×900, live·incident·normal·토폴로지): 글자 크기 종류 5 이하(토폴로지 3), 11px 미만 텍스트 0, 콘솔 에러 0, 페이지 스크롤 없음, 회색 보조 텍스트 대비 AA 이상 | `measure.py` 출력 JSON 요약 |
| AC6 | 말줄임: 측정의 `ellipsized` 목록 전체를 표로 적고, 판정 근거·장애 사유 문장은 전문을 상세·툴팁에서 읽을 수 있다. 잘리는 것이 남으면 이유를 적는다 | 표, 스크린샷 |
| AC7 | 과제 §4·§5 요건 보존: 전체 상태 요약, 서비스별 UP/WARN/DOWN, 15분 추이 차트, 장애의 발생·복구 시각과 판정 근거, 5초 갱신, Suspected·Unreachable 표현, 1440×900 무스크롤 | 요건 표(목업 + 사람의 실데이터 확인) |
| AC8 | 한국어 근거 변환이 안전하게 떨어진다: 알려진 패턴이 아니면 원문을 그대로 보이고, 원문은 어느 경우에나 `title`에 남는다. 엔진 문구(`heartbeat.go`·`service.go`)가 바뀌면 깨지는 패턴 목록을 Task 문서에 적는다 | 테스트 또는 코드 근거, 목록 |
| AC9 | (사람) 배포 뒤 실제 Hub에서 정상·장애(E 실험 중) 화면, 토폴로지(트래픽 실행 중, "RTT 모두 표시" 켠 것 포함) 스크린샷. 좁은 창(634px) 확인 | 스크린샷 |
| AC10 | (사람) Q1 결정이 ADR-009에 `Accepted`로 반영됨 | ADR diff |
| AC11 | CI(`verify`)가 head 커밋에서 success | CI 링크 |
| AC12 | (Q5) 분류 표 테스트에 규칙 1·2가 추가되고 기존 TASK-014 테스트는 바뀌지 않는다(`git diff`로 확인). Online Boutique 사이 Edge(예: `frontend → cartservice`, `external → frontend`)의 `from`·`to`·`via_service`·`observer`가 이전과 같다. 라이브 스냅샷의 `external → observer-hub`는 `observer: true`, `kube-system/* → default/kubernetes`는 `system: true`가 된다 | 테스트 로그, diff |
| AC13 | (Q1) 표현 규칙 확인 표: 노드 정상 초록·지연 노랑·장애 빨강, Edge 정상 진한 회색 실선·지연 노랑 실선·실패 빨강 점선·의심 후보 노랑 점선, 유휴·gone·5분 미관측은 연한 회색 짧은 점선, 상태가 글자(DOWN·WARN)와 선 모양으로도 드러남, 라벨 `p95 …ms·probe`, 정상 Edge 라벨 기본 숨김과 "RTT 모두 표시", `--mock` 보라 계열 | 목업 incident·normal 스크린샷, 확인 표 |

## Test Plan

- AI: 개편 파일 적용 후 `go vet ./...`, `go test ./internal/api/...`, 전체 `go test -race ./...`(CI와 같은 조건), `measure.py` Chromium 측정, 개발 서버(`TestDevServer`)로 목업 시나리오 화면 확인. 확인하지 못한 항목(Safari 실기·WebKit)은 보고서에 그대로 적는다.
- 사람: 이미지 빌드·배포, AC9 스크린샷, Q1·Q2 결정, H3 로그 확인.

## Expected Evidence

- CI 링크, `go test` 출력, `measure.py` 결과 요약(전·후 표), `ellipsized` 표, 목업 막대·토폴로지 스크린샷, 실제 Hub 스크린샷(AC9), ADR-009 개정 diff

## Security Considerations

- 화면은 서버 데이터를 `textContent`와 텍스트 노드로만 쓴다. 한국어 변환 함수도 마크업을 만들지 않는다(`TestScriptsDoNotBuildMarkup`).
- CSP(`default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:`)는 바꾸지 않는다. 파비콘 data URI는 `img-src data:`로 허용된다. `app.js`의 `el.style.x = …`는 CSSOM이라 `style-src`에 막히지 않는다.
- 새 외부 요청·폰트·CDN을 넣지 않는다(ADR-009 D1).
- 읽기 전용 토큰으로 접근하는 화면이므로 쓰기 동작을 넣지 않는다.

## 승인 전 확인할 질문

| ID | 질문 | 제안 | 결정 |
|---|---|---|---|
| Q1 | ADR-009 D6(Accepted, 사람 결정)과 다른 점: ① 색 — D6은 "정상 초록, 지연 노랑, 실패 빨강", 개편안은 정상 Edge를 회색으로 하고 문제만 색 ② 라벨 — D6·TASK-014는 "p95 … ms + 출처 probe", 개편안은 선 위 "1.4ms"로 줄이고 "probe"는 범례·툴팁에만 둠 ③ 정상 Edge 라벨 기본 숨김(커서를 올리거나 "RTT 모두 표시"). L2의 "Edge별 RTT" 증빙은 체크를 켠 캡처가 된다 | ADR-009 D4("실험에서 한눈에 안 보이면 고치고 개정한다")를 근거로 D6을 한 번 개정한다. ①은 채택. ②는 선 위 라벨에 `·probe`를 붙여 출처를 선 위에 남긴다. ③은 채택하되 증빙 캡처는 "RTT 모두 표시"를 켠 화면으로 한다. 개정문은 AI가 초안만 쓰고 승인은 사람 | 색은 "상태 3색 + 중립 1색 + 목업 1색" 원칙. 서비스 노드: 정상 초록·지연 노랑·장애 빨강. Edge: 정상 진한 회색 실선, 지연 노랑 실선, 실패 빨강 점선, 의존 구간 의심(후보) 노랑 점선. 유휴·gone·5분 미관측은 연한 회색 + 짧은 점선(투명도만으로 구분하지 않음). meta-only 상자는 연한 점선 테두리. 색만으로 구분하지 않고 선 모양·글자(DOWN/WARN)로도 드러낸다. 라벨은 선 위 "p95 1.4ms·probe". 정상 Edge 라벨은 기본 숨김, hover와 "RTT 모두 표시"로 표시하고 L2 증빙 캡처는 체크를 켠 화면. `--mock`은 상태 3색과 겹치지 않는 보라 계열. ADR-009 D6·D4 개정문 초안은 AI가 쓰고(근거: D4 "실험에서 한눈에 안 보이면 고치고 개정"), Accepted 승인은 사람이 diff를 보고 한다 (2026-11-26, Human) |
| Q2 | `assetver` 캐시 버스터를 이 Task에 넣나 | 뺀다. 지금도 `no-cache`로 서빙해 낡은 파일이 남는 문제가 없고, 넣으면 `api.go`·`TestAssetsAreServed`(`src="app.js"` 문자열·`no-cache` 검사)·경계 표 한 줄이 같이 바뀐다. 필요해지면 별도 PR | 제안대로 — `assetver`를 뺀다 (2026-11-26, Human) |
| Q3 | 개편 적용 시점 | 11/28까지 머지하되 배포는 E1~E5 실험이 끝난 뒤. 머지는 배포가 아니다(digest 갱신은 "배포해도 됨" 뒤). 실험 중 화면이 바뀌면 스크린샷 비교가 어긋난다 | **바꾼다.** 개편을 먼저 배포하고 그다음 E1~E5 실험을 돌린다(실험 중 장애 화면 스크린샷이 최종 UI와 같아야 한다). 11/27 안에 머지하고, 머지 뒤 "배포해도 됨"을 기다리지 않고 바로 `build-push.sh` 명령과 적용 순서를 정리해 준다. 실험은 개편 배포 뒤에 시작한다 (2026-11-26, Human) |
| Q4 | `measure.py` 실행에 `pip install playwright`와 Chromium 다운로드가 필요하다 | 사람이 허용하면 AI가 설치하고 측정한다. 허용하지 않으면 디자인 세션 측정값을 그대로 쓰고 "재현하지 못함"을 Evidence에 적는다 | 허용한다. 설치나 측정이 막히면 30분 넘게 붙잡지 않고 디자인 세션 측정값을 쓰고 Evidence에 "재현하지 못함"을 적은 뒤 넘어간다 (2026-11-26, Human) |
| Q5 | 라이브 토폴로지 노이즈: `external → observer-system/observer-hub`(`observer`가 false라 기본 표시)와 `kube-system/* → default/kubernetes` 4개 Edge가 기본 화면의 대부분이다. 보너스 증빙 캡처에 불리하다 | 이 Task 밖. TASK-014 후속 소규모 Task로 `internal/topology` 분류 개정(목적지가 observer workload면 `observer: true`, 인프라 Namespace 처리)을 올린다. 사람 결정 필요 | **이 Task 범위에 넣는다.** "패키지"에 `internal/topology` 추가, UI와 다른 커밋으로 나눈다. 규칙 1: 목적지가 observer workload(observer-system·observer-net)면 `observer: true`(기본 숨김, 기존 토글). 규칙 2: 출발지가 인프라 Namespace(kube-system)인 Edge와 목적지가 `default/kubernetes`인 Edge는 기본 숨김, 토글로 표시. 분류 표 테스트에 두 규칙을 추가하고 기존 TASK-014 테스트는 바꾸지 않는다. Online Boutique 사이 Edge의 분류·매핑 결과는 바뀌면 안 된다 (2026-11-26, Human) |
| Q6 | 디자인 산출물 전달 | `dashboard-redesign/`는 레포 루트에 Git 없이 있고 개발 세션의 worktree에서는 보이지 않는다. 적용 시 사람이 `web/` 3개를 worktree의 `internal/api/static/`에 복사해 주거나, 경로를 알려준다. `evidence/`·`tools/`는 커밋하지 않는다 | 원본은 `/Users/leeon/Desktop/분산시스템/k3s-ha-observer/dashboard-redesign/web/`. 거기서 3개 파일을 worktree의 `internal/api/static/`로 직접 복사한다. `evidence/`·`tools/`는 커밋하지 않는다 (2026-11-26, Human) |
