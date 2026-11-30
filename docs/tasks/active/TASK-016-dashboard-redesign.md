# TASK-016: 대시보드 가독성·정보 위계 개편 적용

- Status: APPROVED (2026-11-26, Human)
- Related ADR: [ADR-009](../../decisions/ADR-009-dashboard.md) D4·D6·D7 (Accepted — **D6은 이 Task가 개정을 요구한다, Q1**), [ADR-011](../../decisions/ADR-011-observed-communication.md) D6 (Accepted), [ADR-001](../../decisions/ADR-001-observer-architecture.md) D2 (Accepted), [ADR-010](../../decisions/ADR-010-go-build-image.md) 라이브러리 정책 (Accepted)
- Date: 2026-11-26
- Branch: `task/016-dashboard-redesign`
- 선행: TASK-010·014 머지(완료). 디자인 세션 산출물 `dashboard-redesign/`(아래 Background)
- 패키지: `internal/api/static`(`index.html`·`style.css`·`app.js`), `internal/api`(`TopologyEdge`에 `system` 필드 하나와 테스트), `internal/topology`(Q5, UI와 다른 커밋)
- 마감: 12/1 제출. **11/27 안에 머지**한다(Q3). 머지 직후 사람이 배포하고, 실험(E1\~E5)은 개편 배포 뒤에 시작한다(Scope 5)

> `APPROVED` 전에는 구현하지 않는다(Playbook §4). 이미지 빌드·배포는 사람이 한다. Q3으로 개편을 실험보다 먼저 배포하므로 "배포해도 됨"을 기다리지 않는다. 다만 digest 갱신 Commit은 사람이 새 이미지의 digest를 알려 준 뒤에 한다.

## Background

디자인 세션이 배포된 Hub의 `index.html`·`style.css`·`app.js`를 받아 개편안을 만들고 1440×900에서 측정했다. 산출물은 레포 루트의 `dashboard-redesign/`(Git에 없음, `web/` 3개 파일·`diff/`·`evidence/`·`tools/`·`internal/api/assetver/`)이다. `mock.js`·`mock-data.js`는 바뀌지 않았다.

디자인 세션이 짚은 개편 전 문제(측정값은 `evidence/before-*.json`): 루트 글자 약 13px 때문에 본문 대부분이 9\~10px, 11px 미만 텍스트 253\~328개, 글자 크기 19\~20종, 정상일 때도 카드·배지가 모두 초록, 복구된 장애와 "열린 장애 없음"이 함께 보임, `.stale` 클래스가 차트 음영과 헤더 갱신 표시에 겹쳐 Hub 연결이 끊기면 "N초 전 갱신"이 거의 투명, 보조 텍스트 대비 3.31:1(AA 미달).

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
| H3 | 18:35\~21:21 노드 3개 도달 불가는 Agent 인증 실패 | **근거 부족.** `auth failures seen hub-wide`는 "이 Hub가 시작한 뒤" 누적값(`engine.go:191`)이라 그 구간의 값이 아니다. 세 노드가 몇 초 간격으로 함께 복구됐고 복구 때 카운터가 0이 아니었으므로 Hub 재시작은 아니다. 원인은 로그가 있어야 한다 | 사람이 Agent·Hub 로그와 그 시각의 작업을 확인한 뒤 실험 기록에서 분류. AI는 클러스터에 접근하지 않는다 |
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
| Q3 | 개편 적용 시점 | 11/28까지 머지하되 배포는 E1\~E5 실험이 끝난 뒤. 머지는 배포가 아니다(digest 갱신은 "배포해도 됨" 뒤). 실험 중 화면이 바뀌면 스크린샷 비교가 어긋난다 | **바꾼다.** 개편을 먼저 배포하고 그다음 E1\~E5 실험을 돌린다(실험 중 장애 화면 스크린샷이 최종 UI와 같아야 한다). 11/27 안에 머지하고, 머지 뒤 "배포해도 됨"을 기다리지 않고 바로 `build-push.sh` 명령과 적용 순서를 정리해 준다. 실험은 개편 배포 뒤에 시작한다 (2026-11-26, Human) |
| Q4 | `measure.py` 실행에 `pip install playwright`와 Chromium 다운로드가 필요하다 | 사람이 허용하면 AI가 설치하고 측정한다. 허용하지 않으면 디자인 세션 측정값을 그대로 쓰고 "재현하지 못함"을 Evidence에 적는다 | 허용한다. 설치나 측정이 막히면 30분 넘게 붙잡지 않고 디자인 세션 측정값을 쓰고 Evidence에 "재현하지 못함"을 적은 뒤 넘어간다 (2026-11-26, Human) |
| Q5 | 라이브 토폴로지 노이즈: `external → observer-system/observer-hub`(`observer`가 false라 기본 표시)와 `kube-system/* → default/kubernetes` 4개 Edge가 기본 화면의 대부분이다. 보너스 증빙 캡처에 불리하다 | 이 Task 밖. TASK-014 후속 소규모 Task로 `internal/topology` 분류 개정(목적지가 observer workload면 `observer: true`, 인프라 Namespace 처리)을 올린다. 사람 결정 필요 | **이 Task 범위에 넣는다.** "패키지"에 `internal/topology` 추가, UI와 다른 커밋으로 나눈다. 규칙 1: 목적지가 observer workload(observer-system·observer-net)면 `observer: true`(기본 숨김, 기존 토글). 규칙 2: 출발지가 인프라 Namespace(kube-system)인 Edge와 목적지가 `default/kubernetes`인 Edge는 기본 숨김, 토글로 표시. 분류 표 테스트에 두 규칙을 추가하고 기존 TASK-014 테스트는 바꾸지 않는다. Online Boutique 사이 Edge의 분류·매핑 결과는 바뀌면 안 된다 (2026-11-26, Human) |
| Q6 | 디자인 산출물 전달 | `dashboard-redesign/`는 레포 루트에 Git 없이 있고 개발 세션의 worktree에서는 보이지 않는다. 적용 시 사람이 `web/` 3개를 worktree의 `internal/api/static/`에 복사해 주거나, 경로를 알려준다. `evidence/`·`tools/`는 커밋하지 않는다 | 원본은 `/Users/leeon/Desktop/분산시스템/k3s-ha-observer/dashboard-redesign/web/`. 거기서 3개 파일을 worktree의 `internal/api/static/`로 직접 복사한다. `evidence/`·`tools/`는 커밋하지 않는다 (2026-11-26, Human) |

## Evidence

2026-11-26, 개발 세션. 사람이 한 확인(AC9·AC10)과 CI 링크는 아직 없다.

### 변경 커밋 (`task/016-dashboard-apply`)

| 커밋 | 내용 |
|---|---|
| c9b943a | TASK-016 APPROVED와 Q1\~Q6 결정 기록(Status·Q 열·INDEX만) |
| 9a8fc1b | Task 본문에 결정 반영(패키지·마감·Scope·AC12·AC13) |
| 3f37e82 | `internal/topology` 잡음 Edge 분류(Q5), `api.TopologyEdge.System`, 새 테스트 파일 |
| 6b02ec6 | 개편 파일 3개 적용, `--mock` 복구, `TestMockBar` 갱신 |
| c474339 | Q1 색·선·라벨 규칙, 시스템 Edge 토글, 말줄임 툴팁 |
| 6972b20 | ADR-009 D4·D6 개정 1 초안(`Accepted` 승인 대기) |
| 7a77591 | 원인 분류 열 툴팁 |

### 실행한 검증

| 명령 | 결과 |
|---|---|
| `gofmt -l .` | 출력 없음 |
| `go vet ./...` / `GOOS=linux GOARCH=arm64 go vet ./...` | 오류 없음 |
| `staticcheck ./...` | 오류 없음 |
| `go test -race ./...` | 전 패키지 ok (로컬에는 Postgres 서비스가 없다. 그 테스트는 CI가 판정한다) |
| `node --check internal/api/static/app.js` | 구문 오류 없음 |
| Chromium 측정 `dashboard-redesign/tools/measure.py` (Playwright, venv에 설치, 약 6초) | 아래 표 |

### Acceptance Criteria

| ID | 판정 | 근거 |
|---|---|---|
| AC1 | 충족 | `go test ./internal/api/...` 통과. 기존 테스트의 변경은 `mock_test.go`의 `TestMockBar`뿐이다: 비교 목록을 새 토큰 이름으로 바꾸고, 토큰이 없으면 실패하는 가드를 더했다(비교가 공허해지지 않게) |
| AC2 | 충족 | 기존 정적 파일 테스트가 모두 통과(`TestStaticFileSet`, `TestNoExternalReferences`, `TestHTMLUsesOnlyThisOrigin`, `TestScriptsDoNotBuildMarkup`). `app.js` 85,926바이트로 상한 98,304바이트 안 |
| AC3 | 충족 | 아래 "AC13 확인 표"와 같은 화면(`task-016-after-incident-topology.png`)에서 실선·점선·상자·굵기·흐림·토글·검색·상세·수집 중단 띠·범례를 확인. 코드 변경은 개정된 항목(색·선·라벨)과 시스템 토글뿐 |
| AC4 | 충족 | `--mock: #d946ef`. `TestMockBar` 통과(상태 색·accent와 다름). 목업 화면 상단의 보라 막대(스크린샷) |
| AC5 | 충족 | 아래 측정 표. WebKit은 이번에 측정하지 않았다(디자인 세션 WebKitGTK 값은 `dashboard-redesign/evidence/after-webkit.json`) |
| AC6 | 충족 | 아래 말줄임 표. 잘리는 문장은 모두 `title` 툴팁에 전문이 있고, 장애 행을 누르면 서랍에 전문이 있다 |
| AC7 | 목업 충족, 실데이터는 사람(AC9) | 전체 상태 요약(KPI 4장), UP/WARN/DOWN 카드, 15분 차트 2개, 장애 발생·복구 시각과 판정 근거, 5초 갱신, 의심·도달 불가, 1440×900 무스크롤(`pageScroll` sh=ih=900) |
| AC8 | 충족 | 한국어 변환은 `LOCAL` 패턴 4개에만 걸리고 나머지는 원문 그대로이며 원문은 `title`에 남는다(`ltext`·`whyRaw`). 엔진 문구가 바뀌면 깨지는 패턴: `suspected Ns, unreachable Ns, recovery N receipts`(`heartbeat.go`), `N consecutive receipts under Ns apart`(`heartbeat.go`), `ADR-NNN DN recovery`(`heartbeat.go`), `last receipt …; auth failures seen hub-wide: N (…)`(`heartbeat.go`). 패턴이 깨지면 영문이 그대로 보일 뿐 화면은 깨지지 않는다 |
| AC9 | **충족(2026-11-28), 좁은 창·E 실험 중 장애 화면 제외** | 배포한 이미지(`686189fc…`)의 실제 Hub 화면: 정상 대시보드, 토폴로지(트래픽·주문 중) 기본 상태와 모든 Edge 켠 상태, "RTT 모두 표시" 켠 화면 두 가지(아래 "AC9 진행 기록"·"L2 증빙 화면"). 좁은 창(634px)과 실험 중 장애 화면은 아직 없다 |
| AC10 | 대기(사람) | ADR-009 개정 1 초안을 `Accepted`로 승인 |
| AC11 | PR 뒤 | CI 링크는 머지 뒤 기록 |
| AC12 | 충족 | `go test ./internal/topology`: 새 `classify_quiet_test.go`에 규칙 1 사례 5개·규칙 2 사례 4개와 Online Boutique 사이 Edge 불변 사례 6개. 기존 `classify_test.go`·`topology_test.go`·`fixture_test.go`는 바뀌지 않았다(`git diff origin/main -- internal/topology`는 `classify.go`·`topology.go`·새 테스트 파일뿐). 라이브 스냅샷에 규칙을 적용하면 `observer` 14개(Agent·Hub 출발 13 + `external → observer-hub`), `system` 5개(`kube-system/*` 4개와 `observer-hub → default/kubernetes` 1개 — 마지막은 observer이기도 하다) |
| AC13 | 충족 | 아래 확인 표 |

### 측정 (Chromium, 1440×900)

| 항목 | 개편 전 | 개편 후(이번 재측정) |
|---|---|---|
| 글자 크기 종류 (live / incident / normal) | 19 / 20 / 20 | 5 / 5 / 5 |
| 글자 크기 종류 (토폴로지 live / incident) | 13 / 15 | 3 / 3 |
| 11px 미만 텍스트 (live / incident / normal) | 272 / 328 / 253 | 0 / 0 / 0 |
| 잘린 텍스트(`overflow:hidden` + `scrollHeight`) | 0 | 0 |
| SVG 실제 렌더 최소 글자 | 8.6px | 11.04px(incident 토폴로지), 11.99px(나머지) |
| 페이지 스크롤 | 없음 | 없음(634px 좁은 창은 한 열로 스크롤, 의도) |
| 콘솔 에러·요청 실패·HTTP 4xx | — | 없음(live·incident·normal) |
| Hub 무응답 12초 | — | "데이터 없음(Hub 응답 없음)" + 원인 툴팁, 페이지 오류 없음 |

`live` 시나리오는 `dashboard-redesign/tools/api-snapshot.json`(11/26 21:30 Hub 응답)에 Q5 규칙을 적용한 변형을 응답한다. 실제 Hub 응답이 아니다.

### 말줄임 (측정의 `ellipsized` 전체)

| 시나리오 | 문장 | 전문을 읽는 곳 |
|---|---|---|
| live | 10초 이내 간격으로 2회 연속 수신 · 기준 의심 10초 · 도달 불가 (3행) | 행 `title`, 서랍 "판정 근거" |
| incident | 경로 차단 또는 호스트 무응답 (2행, 원인 분류 열) | 열 `title`(7a77591), 서랍 |
| incident | 마지막 Heartbeat 47초 전, 두 지점 모두 Probe 시간 초과 | 행·열 `title`, 서랍 |
| incident | 2개 지점 모두 연결 시간 초과 (연속 10회) · 기준 연속 3회 실패 (2행) | 행·열 `title`, 서랍 |
| incident | 1분 오류율 6.2%, 응답 p95 684 ms · 기준 오류율 5% 이… | 행·열 `title`, 서랍 |
| incident | master-3 · 최근 15분 (차트 제목) | 제목 `title`(c474339) |
| normal | 2개 지점에서 연결 거부 2회, 14초 뒤 정상 · 기준 연속 2회 실패 | 행·열 `title`, 서랍 |

툴팁은 마우스를 올려야 보인다. 터치 환경에서는 장애 행을 눌러 서랍을 쓴다.

### AC13 확인 표 (목업 incident 토폴로지, `task-016-after-incident-topology.png`)

| 규칙 | 결과 |
|---|---|
| 노드 정상 초록 / 지연·의심 노랑 / DOWN 빨강 | 확인(currencyservice 등 초록, checkoutservice·recommendationservice 노랑, cartservice·redis-cart 빨강). 라이브 스냅샷은 정상 노드 전부 초록 |
| Edge 정상 = 진한 회색 실선 | 확인(`external → frontend` 외 정상 호출 선) |
| Edge 지연 = 노랑 실선 | 확인(`WARN` 글자가 붙은 `external → frontend`·`recommendationservice → productcatalogservice`) |
| Edge 실패 = 빨강 점선 | 확인(`실패` 글자가 붙은 `frontend → cartservice`·`checkoutservice → cartservice`) |
| 의존 구간 의심 = 노랑 점선 | 확인(`의심` 글자가 붙은 `frontend → checkoutservice` 등) |
| 유휴·gone·5분 미관측 = 연한 회색 짧은 점선 | 확인(`emailservice` 선, 마커도 회색). 투명도만이 아니라 모양이 다름 |
| 색만으로 구분하지 않음 | 확인: 문제 있는 선에 `DOWN`·`WARN`·`실패`·`의심` 글자, 약한 선은 점선 모양, 노드는 아이콘(✓·△·✕) |
| 라벨 `p95 …ms·probe`, 정상 라벨 기본 숨김, hover·"RTT 모두 표시" | 확인(`task-016-after-topology-all-labels.png`는 체크를 켠 화면) |
| 도달 불가 | 빨강(마지막 해석, ADR 초안 해석 1) |
| `--mock` 보라 계열 | `#d946ef`, 상태 색과 다름 |

### 한계와 사람이 확인할 것

1. **"RTT 모두 표시"에서 라벨이 겹친다.** 목업 incident처럼 한 서비스로 여러 선이 모이는 곳에서 겹친다(`task-016-after-topology-all-labels.png`). 열 사이 간격이 라벨 너비(약 96px)보다 좁을 때 노드 가장자리와도 몇 px 겹친다. 증빙 캡처는 선이 적은 상태(라이브)에서 찍거나, 서비스를 눌러 경로를 강조한 화면을 쓴다.
2. **구 Hub 응답에는 `system`이 없다.** 이 이미지를 배포하기 전 Hub가 보낸 응답이면 `kube-system` Edge가 숨겨지지 않는다. 화면과 Hub가 한 이미지라 배포하면 같이 바뀐다.
3. **AI가 해석한 점 다섯 가지**(ADR-009 개정 1 초안 끝): 도달 불가를 빨강으로 합친 것, accent 보라를 3+1+1 밖에 둔 것, 대상 DOWN Edge를 빨강 실선+`DOWN`으로 둔 것, `system`을 `observer`와 별도 필드·토글로 만든 것, `--mock` 값 유지. 아니면 알려 주면 고친다.
4. **측정은 Chromium만** 다시 돌렸다. WebKit·Safari 실기는 측정하지 않았다.
5. 디자인 세션이 `assetver`(캐시 버스터)를 만들어 두었으나 Q2에 따라 이 Task에 넣지 않았다.
6. **Hub 쪽 문제 H1\~H4는 이 Task 밖이다.** 개시 근거 보존(H1)과 Point 중복 구조(H2)는 별도 Task 후보, 18:35\~21:21 도달 불가의 원인(H3)은 로그 확인이 필요하다.

### 배포 기록 (2026-11-26, 사람이 master-1에서 실행)

| 항목 | 결과 |
|---|---|
| 이미지 | `scripts/build-push.sh`를 `main` 2a9667e(PR #88)에서 실행, digest `sha256:3fffba725b10ba0301610b9a3a624217f6fb38a45a8c9437b7737fbf519f6c82`. 반영 PR #89(`691abe0`) |
| 첫 `apply.sh` | 새 digest가 `deploy/`에 반영되기 전 파일로 실행해 전부 `unchanged`(옛 이미지 `aa416350…`). 클러스터는 바뀌지 않았다 |
| 재적용 | PR #89 반영 파일로 `apply.sh`: Hub(Recreate)·Agent·수집기가 `3fffba72…`로 교체. `rollout status` 세 개 모두 성공 |
| `verify.sh` | **PASS 51 / FAIL 0 / SKIP 0.** Hub 1/1 재시작 0, 수집기 3/3(`flows=611/553/621`, `dropped=0`), Agent 토큰 `/v1/flows`=403, 토큰 없이 401, 수집기 토큰 `/v1/batches`=403. `forbidden=1`·`unauthenticated=1`은 `verify.sh`가 보낸 요청이다 |
| 화면(AC9, 사람 스크린샷, 23:52 KST, Safari) | 정상 상태: 열린 장애 0, 서비스 정상 11/11, 노드 정상 3/3, 가장 느린 응답 10ms(recommendationservice). 상태 막대는 초록. 최근 1시간 복구 1건(frontend 응답 지연 WARN)은 "복구됨"으로 표시되고 서랍에 판정 근거가 열린다 |

AC9의 나머지(트래픽 중 토폴로지, "RTT 모두 표시", 좁은 창)는 아직 스크린샷을 받지 못했다.

### 배포 뒤 발견한 결함과 수정 (c790bbb)

- **차트 호버 툴팁이 깨졌다**(사람 스크린샷): 커서를 올리면 뜨는 툴팁에서 범례 견본이 차트만큼 커져 흰 막대와 회색 막대가 툴팁을 채우고, 값과 "메모리"·"응답 시간 p95" 글자가 겹치거나 세로로 쪼개졌다.
- **원인**: `.chart-host svg { width: 100%; height: 100% }`가 툴팁 안의 견본(`svg.swatch`)에도 적용돼 `.swatch`의 20×8을 덮어썼다(선택자 우선순위). 디자인 세션의 개편 파일에 있던 규칙이고, 목업 측정에서는 호버를 켜지 않아 잡히지 않았다.
- **수정**: `.chart-host > svg`로 좁히고 툴팁 줄은 줄바꿈하지 않는다. Chromium으로 로컬 개발 서버(`TestDevServer`)에서 두 차트의 호버를 확인했다: 견본 20×8, 툴팁 폭 132\~167px, 글자 겹침 없음. 같은 규칙이 다시 생기지 않도록 `TestChartHostRuleReachesOnlyTheChart`를 더했다.
- **한계**: 이 수정은 로컬 개발 서버에서 확인했다. 배포된 Hub에서의 확인은 새 이미지를 빌드·배포한 뒤 사람이 한다.

### 남은 영어 판정 근거 (한계 추가)

서비스 장애(`ADR-006 D4 지연 WARN`)의 판정 근거 서랍에는 규칙·기준·실제 값·지점별 결과가 영어로 보인다(예: `1 of 3 points slow`, `x3 and +50ms over baseline …`, `slow (connect 2.8ms …)`). 한국어 변환은 노드 Heartbeat 문구 4개 패턴에만 걸려 있다(AC8). 원문은 그대로 보이므로 근거 자체는 읽힌다.

### 토폴로지 범례 접기와 확대·축소 (사람 요청 2026-11-27)

- **요청 배경**: Observer·시스템 Edge를 모두 켜면(19\~21개 서비스) 그래프가 패널보다 커서 아래가 잘리고, 범례가 그 위를 가려 스크린샷이 어색했다.
- **구현**: "범례 표시" 체크박스(기본 켬), 모든 Edge를 켜면 패널에 맞는 자동 배율(최소 40%), `−`·`+`·`전체 맞춤` 버튼과 배율 표시.
- **확인**(Chromium 1440×900, 라이브 스냅샷에 Q5 규칙을 적용한 응답, 서비스 19개): 기본 화면 115% 스크롤 없음 → Observer·시스템 Edge 모두 켬 61%로 전체가 보임(스크롤 없음) → `+` 77%(세로 스크롤 생김) → `−` `−` 49% → `전체 맞춤` 61% → 범례 끔 80%로 전체가 보임 → 5초 갱신 뒤에도 배율 유지. 페이지 오류 없음.
- **회귀 측정**: `measure.py` 기본 시나리오(live·incident·normal·토폴로지)는 이전과 같다(11px 미만 0, 글자 크기 5종·토폴로지 3종, SVG 최소 글자 11.04px 이상, 콘솔 에러 없음).
- **ADR-009 개정 1 초안**에 "범례 접기"와 "확대·축소"를 더했다(D6 "범례 항상 표시"에서 달라지는 점이라 승인 때 확인).
- **한계**: 61%에서는 글자가 약 7px로 작다. 캡처에는 범례를 끄고(80%) 쓰거나 `+`로 키운다. 직접 조절한 배율은 새로고침하면 사라진다(localStorage를 쓰지 않는 정책).

### 토폴로지 상세창 너비 조절 (사람 요청 2026-11-27)

- **요청 배경**: 상세창이 224px 고정이라 서비스 이름이 말줄임으로 잘리고(`recommendationserv…`, `observer-s…`), 정보가 많으면 보기 불편했다. AI 아티팩트 창처럼 가로만 화면 절반까지 늘리길 원했다.
- **구현**: 상세창 왼쪽 경계에 손잡이. 끌면 너비가 바뀌고 최대는 토폴로지 영역의 절반이다. 좌우 방향키(±24px)·`Home`·더블클릭(처음 크기)도 된다. 너비는 그리드의 CSS 변수(`--side-w`)라 5초 갱신에도 유지되고, 새로고침하면 처음 크기로 돌아간다(localStorage를 쓰지 않는 정책). 1100px 미만의 한 열 화면에서는 손잡이가 없다.
- **확인**(Chromium 1440×900, 영역 폭 1392px): 기본 224px → 왼쪽으로 200px 끌면 424px → 더 끌면 696px(절반)에서 멈춤 → 5초 갱신 뒤 696px 유지 → `→` 키 672px → 더블클릭 224px → 뷰포트 1000px에서 손잡이 숨김. 페이지 오류 없음. 424px에서 `recommendationservice`·`productcatalogservice` 같은 이름이 말줄임 없이 보이고 닫기 버튼이 제목 줄에 남는다.
- **회귀 측정**: `measure.py` 기본 시나리오 변화 없음(11px 미만 0, 글자 크기 5종·토폴로지 3종, SVG 최소 글자 11.04px 이상, 콘솔 에러 없음).
- **한계**: 상세창을 넓히면 그래프 영역이 좁아져 헤더의 체크박스가 두 줄로 접힌다. 그래프는 새 너비에 맞춰 자동 배율이 다시 계산된다. 터치 화면에서는 끌기만 되고 키보드·더블클릭은 쓸 수 없다.

### 주문 트래픽이 통과하지 못하던 문제 (2026-11-27, AC9 준비 중 발견)

- **증상**: `ob-traffic.sh run`의 주문 열이 계속 `422`였다. 장바구니 담기(`302`)는 정상(프런트엔드가 `/cart`로 리다이렉트하는 응답이고 스크립트는 따라가지 않는다).
- **원인**: 같은 주문을 수동 `curl`로 보내 응답 본문을 확인했다: `HTTP Status: 422 Unprocessable Entity`, `Field 'CcNumber' is invalid: credit_card`. 업스트림 부하 생성기 값을 그대로 쓴 기본 카드 번호 `4432-8015-6152-0454`(하이픈 있음)를 이 클러스터의 프런트엔드가 거부한다.
- **확인**: 같은 번호를 하이픈 없이(`4432801561520454`) 보내자 `HTTP 200`과 "Your order is complete!"가 나왔다. 이 값으로 주문이 통과한다.
- **영향**: 03:52Z부터의 `run` 로그에서 주문은 한 건도 통과하지 못했다. 그 전까지(ADR-011 V2) 주문 트래픽을 실제 클러스터에서 성공시킨 기록이 없어서 결제 경로 Edge(`frontend → checkoutservice`, `checkoutservice → payment·shipping·email`)가 한 번도 관측되지 않았다.
- **수정**: `scripts/ob-traffic.sh`의 기본 `OB_CARD`를 하이픈 없는 값으로 바꾸고, 주문 응답이 `200`이 아니면 실패가 이어지는 동안 한 번 stderr로 경고한다. 가짜 프런트엔드(하이픈 카드를 422로 거부)에 대한 로컬 확인: 기본값은 주문 `200`·경고 없음, 옛 하이픈 값은 `422`·경고 1회. 실제 프런트엔드에서의 확인은 위 수동 `curl`이다. `shellcheck`·`bash -n` 오류 없음.
- **사람이 할 일**: 머지 뒤 Mac에서 `git pull`하고 `ob-traffic.sh run`을 다시 켠다. 주문 열이 `200`이면 15분쯤 뒤 토폴로지에서 결제 경로 Edge를 확인한다. 새 이미지는 필요 없다.

### AC9 진행 기록 (2026-11-28, 사람 스크린샷)

- **정상 대시보드(08:26 KST)**: 열린 장애 0, 서비스 정상 11/11, 노드 정상 3/3, 가장 느린 응답 productcatalogservice 100ms, 차트 08:11\~08:26 연속. 장애 목록의 "복구됨" 3건은 아래 "시계 조정 오탐"이다.
- **토폴로지 — 모든 Edge 켬, 범례 끔(81%)**: 19개 서비스·Edge 33개가 한 화면에 들어오고, 결제 경로(`frontend → checkoutservice → payment·shipping·email·currency·cart·productcatalog`)가 처음으로 보인다.
- **토폴로지 — 모든 Edge 켬 + "RTT 모두 표시"(08:31·08:33 KST)**: 선 위에 `p95 …ms·probe` 라벨이 모두 뜬다. 결제 경로가 모이는 곳에서는 라벨이 서로 겹쳐 일부 읽기 어렵다(한계 1과 같다).
- **아직 없는 것**: 기본 상태(체크박스 모두 끔)에서 "RTT 모두 표시"만 켠 화면. 선이 적어 라벨이 겹치지 않는 L2 증빙 화면이다. 좁은 창(634px) 확인도 아직이다.
- **TASK-014 V2**: 재현율 15/16 = 94%, 정밀도 15/19 = 79%(앱 Edge만 15/15). 자세한 표는 TASK-014 Evidence.

### 시계 조정 오탐 (2026-11-27\~28)

- 11/27 낮 master-2가 "도달 불가"(Agent 이상, `auth failures` 506건)로 1시간 넘게 열려 있었다. 원인은 노드 시계 차이였다: `date -u`가 Mac 05:28:36, master-2 05:28:46, master-1 04:17:06, master-3 04:16:51로 master-1·3이 약 1시간 12분 느렸고, master-2의 etcd 로그가 두 피어에 `clock-drift 1h11m57s`를 찍었다. Hub(master-3)의 시계가 느려서 대시보드 시각이 브라우저보다 1시간 12분 뒤였다.
- 사람이 `systemctl restart systemd-timesyncd`로 맞추자 11/28 08:03에 master-1·2·3의 노드 장애 3건이 6\~10초 만에 복구로 기록됐다. 시계가 한꺼번에 건너뛴 효과다. **실험 기록에서는 장애가 아니라 시계 조정의 관측 오탐으로 분류한다.**
- 11/26 18:35\~21:21의 노드 3개 도달 불가(`auth failures` 1210건)도 같은 원인(Mac 잠자기로 VM 시계가 어긋남)일 가능성이 있다. 그때의 시계 값이 없어 확정하지는 못한다. 위 "범위 밖으로 올리는 것" H3의 원인 후보로 적는다.
- **운영 규칙**: 실험·스크린샷 전에 Mac과 세 노드의 `date -u`를 비교한다. Mac은 `caffeinate -dims`로 잠들지 않게 한다. 깨어난 뒤에는 각 노드에서 `sudo systemctl restart systemd-timesyncd`.

### L2 증빙 화면과 V2 재실행 (2026-11-28 08:42\~08:43 KST, 사람 실행)

- **기본 상태 + "RTT 모두 표시"(08:43:51)**: 12개 서비스·Edge 16개(Observer 13개·시스템 5개 숨김), 배율 92%. 정상 Edge마다 `p95 …ms·probe` 라벨이 선 위에 뜨고(예: `external → frontend` 2.1ms, `frontend → checkoutservice` 3.5ms, `cartservice → redis-cart` 29ms), 노드는 모두 초록, 선은 진한 회색 실선이다. 결제 경로가 모이는 `checkoutservice` 오른쪽에서는 라벨 몇 개가 조금 겹치지만 읽을 수 있다. 이 화면이 L2 "Edge별 RTT" 증빙으로 쓸 수 있는 화면이다.
- **V2 재실행**: `ob-traffic.sh`가 주문마다 `GET /cart`를 하도록 고친 뒤 재현율 **16/16 = 100%**, 정밀도 **16/16 = 100%**. 앞서 MISSING이던 `frontend → shippingservice`가 `active`(새 연결 1)로 나타났다. 원인이 장바구니 화면 요청이 없던 것이라는 추정이 맞았다. 자세한 표는 TASK-014 Evidence.
