# ADR-010: 개발 언어·빌드·이미지 배포

- Status: Accepted (2026-11-10, Human)
- Date: 2026-11-10
- Deciders: Human (최종), AI (초안)
- Related: [ADR-001](ADR-001-observer-architecture.md) D2 (Accepted), [requirements-analysis.md](../architecture/requirements-analysis.md) §3 쟁점 5, [adr-010-review-log.md](../architecture/adr-010-review-log.md), [docs/architecture/README.md](../architecture/README.md) "Go 개발 기준 후보", 후속 ADR-004(client-go 여부)·ADR-008(Agent 권한)·ADR-011(netlink 라이브러리), [ADR-007](ADR-007-storage-durability.md)(외부 DB 자격 증명·TLS)

## Context

ADR-001 D2는 `cmd/agent`·`cmd/hub` 두 바이너리와 단일 이미지를 정했다. 언어 버전, 빌드 방법, 이미지 배포 경로가 정해지지 않으면 TASK-001(골격)을 시작할 수 없다.
실행 환경은 Linux ARM64(UTM VM 3대)이고 개발 환경은 Apple Silicon Mac이다. 소스 저장소는 비공개다.
사람이 정한 전제(2026-11-10): Go 사용, 이미지는 Docker Hub **공개** 저장소, Mac에서는 Docker Desktop(buildx)을 쓴다.

## Options

| 항목 | 대안 | 장점 | 단점·위험 |
|---|---|---|---|
| 베이스 이미지 | **distroless `static-debian12:nonroot`** | CA 번들·tzdata·nonroot 사용자(65532)·`/tmp` 포함. 셸·패키지 관리자가 없어 노출 면이 작음 | 컨테이너 안에서 셸로 진단할 수 없음 → D4의 진단 경로로 보완 |
| | `scratch` | 가장 작음 | passwd·`/tmp`·CA·tzdata를 직접 넣어야 함. 진단 수단 없음 |
| | `alpine` (+ Trivy 검사) | 셸이 있어 진단이 쉬움 | 운영 이미지에 셸·패키지가 상시 포함됨. Trivy는 알려진 취약점을 찾을 뿐 셸이 늘린 노출 면을 상쇄하지 않음(review-log DR-1) |
| 빌드 방식 | **Mac Docker Desktop buildx + Go 교차 컴파일** | QEMU 에뮬레이션 없음. Mac(arm64)에서 빠름 | Dockerfile에 플랫폼 인자 처리가 필요 |
| | 노드에서 직접 빌드 | 레지스트리 불필요 | 노드 SSH·도구 설치(Level 4). VM 메모리 소모 |
| 배포 경로 | **Docker Hub 공개 저장소** | imagePullSecret 없음. OB 이미지와 같은 경로 | 바이너리가 공개됨. 익명 Pull 제한 |
| | 비공개 저장소 + imagePullSecret | 바이너리 비공개 | `observer-system`에 Secret이 생김(사람 관리) |
| | 노드별 `ctr images import` | 외부 레지스트리 불필요 | 노드 3대 수동 작업(Level 4). 재스케줄 시 누락 위험 |
| 이미지 참조 | **git SHA 태그 + Manifest는 digest 고정 + `IfNotPresent`** | 재현 가능. 노드 캐시 재사용(ADR-001 D2) | 배포마다 digest를 Manifest에 반영해야 함 |
| | `latest` + `Always` | 간단 | 재현 불가. 매번 Pull해서 Pull 제한에 걸릴 수 있음 |

## Decision

결정 (Accepted, 2026-11-10, Human)

### D1. Go 버전: 안정 지원 버전 패치 1.27.4로 고정

- 빌드에 쓰는 정확한 버전은 **`go1.27.4`**이다. 현재 지원되는 메이저는 1.27과 1.26이고, 1.27 계열 최신 패치는 go1.27.4(2026-11-10, 표준 라이브러리·툴체인 보안 수정)다([Release History](https://go.dev/doc/devel/release)). 승인 당시(2026-11-10) 값은 go1.27.3이었고, 아래 "보안 패치" 규칙에 따라 올렸다(아래 "변경 이력").
- 버전 표기는 아래처럼 나눈다.

| 위치 | 표기 | 의미 |
|---|---|---|
| `go.mod`의 `go` 지시어 | `go 1.27` | 이 모듈이 요구하는 최소 언어 버전. 패치 번호는 쓰지 않는다 |
| 빌더 이미지 | `golang:1.27.4-<배포판>` + digest 고정 | 실제 빌드에 쓰는 정확한 툴체인. 태그 이름은 TASK-001에서 확인한다(**가정**: Docker Hub 공식 `golang` 이미지에 이 태그가 있음) |
| Mac 로컬 | `go1.27.4` | 단위 테스트용. 빌더와 같은 버전 |

- 보안 패치가 나오면 빌더 이미지와 로컬 버전만 올린다. `go.mod`의 `go 1.27`은 바꾸지 않는다.

### D2. 모듈과 큰 디렉터리 경계

- Module 경로: `github.com/leeon3345/k3s-ha-observer` (Git remote와 일치).
- 이 ADR이 정하는 것은 큰 경계뿐이다: `cmd/agent`(Agent 진입점), `cmd/hub`(Hub 진입점), `internal/`(공통 코드, 외부 비공개).
- `internal/` 아래 세부 패키지 구조와 `go.mod` 생성은 **TASK-001에서 다룬다**.

### D3. 빌드: Mac Docker Desktop buildx로 `linux/arm64` 빌드 (채택된 선택)

- 사람이 정했다(2026-11-10): Mac의 Docker Desktop buildx를 쓴다.
- 멀티스테이지 Dockerfile 하나로 두 바이너리를 같은 이미지에 넣는다. 빌더 스테이지는 `FROM --platform=$BUILDPLATFORM`으로 Mac 아키텍처에서 돌고, `GOOS=linux GOARCH=$TARGETARCH`로 교차 컴파일한다. QEMU 에뮬레이션이 필요 없다.
- 빌드 옵션: `CGO_ENABLED=0`, `-trimpath`, `-ldflags "-s -w -X …version=<git SHA>"`.
- 명령: `docker buildx build --platform linux/arm64 --build-arg GIT_SHA=<SHA> -t docker.io/leeon3345/k3s-ha-observer:sha-<SHA> --push .`
- 대상 플랫폼은 `linux/arm64` 하나다. 클러스터가 ARM64뿐이라 amd64는 만들지 않는다.

### D4. 운영 이미지와 진단 경로

- 운영 이미지는 **`gcr.io/distroless/static-debian12:nonroot`**(digest 고정)를 유지한다. 셸을 넣지 않는다.
- 진단은 아래 순서로 한다. 앞 단계로 해결되지 않을 때만 다음 단계로 간다.

| 순서 | 방법 | 누가 | 메모 |
|---|---|---|---|
| 1 | 로그(`kubectl logs`, `--previous`)와 기본 진단 API | 사람·AI(조회) | TASK-001 범위의 기본 정보만 둔다: 버전·Git SHA, 비밀값을 뺀 설정 요약, Hub 연결 상태와 마지막 성공 시각, readiness/health. conntrack 요약은 ADR-008·011 승인 후 별도 Task에서 정한다(review-log DR-6) |
| 2 | `kubectl debug -it <pod> --image=<도구 이미지> --target=<container>` | **사람** | AI 계정에는 이 권한을 주지 않는다(Playbook §7.2, `pods/ephemeralcontainers`). `--target`은 권한을 더 주지 않으며, Pod 전체가 nonroot면 debug 프로필의 일부 capability가 동작하지 않을 수 있다([kubectl debug](https://kubernetes.io/docs/reference/kubectl/generated/kubectl_debug/)). 낮은 권한부터 시도한다(review-log DR-4) |
| 3 | `debug-nonroot` 변형 이미지(`sha-<SHA>-debug`) | 사람 | **`observer-dev`에서만** 쓴다. 공개 저장소라 Pull 자체는 막을 수 없으므로, 이것은 운영상 사용 제한이다. 비밀정보를 넣지 않는 것은 운영 이미지와 같다(review-log DR-5) |

- **디버그 이미지는 E1\~E5 실험에 쓰지 않는다.** 실험 기록에 사용한 이미지 digest를 남겨 확인한다.
- **실험 전 Hub Pod 교체**: 임시 디버그 컨테이너는 한 번 붙이면 Pod에서 제거할 수 없다([Ephemeral Containers](https://kubernetes.io/docs/concepts/workloads/pods/ephemeral-containers/)). 디버그 작업 뒤 실험을 시작하기 전에는 이 순서를 지킨다: ① 증거 번들·로그 저장(ADR-007 D5) → ② Hub Pod 교체 → ③ Ready 확인 → ④ Agent 3개 재연결 확인(최근 수신 2주기 이내, ADR-001 Verification).

### D5. 공개 저장소와 이미지 내용 제한

- 레지스트리는 **`docker.io/leeon3345/k3s-ha-observer`(공개)**를 유지한다. 태그는 `sha-<git short SHA>`이고 `latest`는 쓰지 않는다. Manifest는 `image@sha256:<digest>`와 `imagePullPolicy: IfNotPresent`를 쓴다.
- 익명 Pull은 IPv4 주소당 6시간에 100회로 제한된다([Docker Hub limits](https://docs.docker.com/docker-hub/usage/pulls/)). digest 고정과 `IfNotPresent`이면 노드당 digest마다 한 번만 Pull한다.
- **이미지에 넣는 것은 두 바이너리뿐이다.**
  - 멀티스테이지 빌드: 최종 스테이지에는 빌더 스테이지의 바이너리만 복사한다. 소스, `go.mod`, 빌드 캐시는 넣지 않는다.
  - `.dockerignore`: `.git`, `docs/`, `.env*`, `*.key`, `*.pem`, kubeconfig, 로컬 산출물을 빌드 컨텍스트에서 뺀다.
- **자격 증명은 `--build-arg`나 `ENV`로 넣지 않는다.** build-arg와 환경 변수 값은 이미지 메타데이터·이력에 남을 수 있다([Docker build secrets](https://docs.docker.com/build/building/secrets/)). 빌드 중 자격 증명이 필요해지면 BuildKit secret mount를 쓴다(현재 계획에는 없음). `GIT_SHA`처럼 비밀이 아닌 값만 build-arg로 쓴다.
- Docker Hub Push 자격 증명은 사람의 Mac(`docker login`)에만 있다. 저장소에는 넣지 않는다(Playbook §6.2).
- **Trivy는 보조 검사로만 쓴다.** 알려진 취약점과 탐지 가능한 형태의 시크릿을 찾는 도구일 뿐, 비밀정보가 없다는 보증이 아니다. 판단 근거는 위의 빌드 구조와 아래 검증 결과다(review-log §4).

### 외부 라이브러리 정책

- 표준 라이브러리를 우선한다. 추가할 때는 ADR이나 Task에 이유와 대안을 적는다.
- `client-go` 사용 여부는 ADR-004, conntrack·netlink 라이브러리는 ADR-011에서 정한다. 여기서는 정하지 않는다.
- `go.sum`을 커밋하고, 사람이 빌드 전에 `go mod verify`를 실행한다.

### TLS 메모 (CA가 필요한 곳)

- Kubernetes API는 Pod에 마운트되는 `/var/run/secrets/kubernetes.io/serviceaccount/ca.crt`로 검증한다. 이 연결에는 시스템 CA가 필요 없다.
- K3s의 kubelet 서빙 인증서는 `k3s-server-ca`가 서명한다([K3s certificate](https://docs.k3s.io/cli/certificate)). SA `ca.crt`가 같은 server CA인지는 **미확인(가정)**이다. ADR-003에서 kubelet을 직접 호출하기로 하면 TASK에서 확인한다.
- 외부 관리형 PostgreSQL(ADR-007)은 서버 인증서를 검증하며(`sslmode=verify-full`) 연결하므로 **시스템 CA 묶음이 필요하다**. distroless `static` 이미지에는 `ca-certificates`가 들어 있다([distroless base README](https://github.com/GoogleContainerTools/distroless/blob/main/base/README.md)). 실제 포함 여부는 Verification "CA 묶음"에서 확인한다. 제공자 CA를 따로 써야 하면 ADR-007의 방식(ConfigMap 마운트)을 따르고, 이미지에 넣지 않는다.

## Consequences

- 이 ADR이 승인되면 TASK-001(골격)·TASK-002(Ring Buffer)를 바로 시작할 수 있다.
- 단위 테스트는 Mac에서 `go test`로 돌린다. Linux에서만 동작하는 코드(netlink, `/proc`)는 빌드 태그로 분리하고, 그 테스트는 `linux/arm64` 컨테이너에서 실행한다.
- 컨테이너 안에서 셸로 바로 볼 수 없다. 대신 D4의 진단 경로와 실험 전 Hub 교체 절차를 지켜야 한다. Hub를 교체하면 메모리 상태가 사라진다(ADR-007).
- 배포할 때마다 digest를 Manifest에 반영하는 단계가 생긴다. TASK에서 스크립트나 Makefile 타깃으로 만든다.
- Accepted가 되면 [docs/architecture/README.md](../architecture/README.md)의 "Go 개발 기준 후보"를 CLAUDE.md로 옮겨야 한다. 사람 승인 후 `docs/<slug>` 브랜치에서 따로 한다(Playbook §13).
- 되돌리기 비용: 낮음(Dockerfile·Manifest 수정).

## Security & Permission Impact

- 이미지 Pull용 Secret(imagePullSecret)은 없다. 외부 DB 자격 증명 Secret은 이미지와 무관하며 ADR-007을 따른다(사람이 생성·관리). 이미지와 build-arg·ENV에는 자격 증명을 넣지 않는다(D5).
- 이미지 기본 사용자는 nonroot(65532)다. Agent의 추가 권한은 Pod `securityContext`에서 정하고 ADR-008·011에서 결정한다. 이미지 쪽에서 권한을 올리지 않는다.
- 임시 디버그 컨테이너는 사람만 붙인다. AI 계정 권한은 늘리지 않는다.
- 공개 이미지에는 바이너리 외의 소스·설정·비밀정보가 없어야 한다(D5, Verification).

## Verification

| 검증 | 방법 | 통과 기준 |
|---|---|---|
| Go 버전 | 빌더 스테이지 `go version`, `go.mod` 확인 | 빌더는 `go1.27.4`, `go.mod`는 `go 1.27` |
| 바이너리 속성 | `go version -m <binary>` | `CGO_ENABLED=0`, `GOARCH=arm64`, `-trimpath` |
| 이미지 플랫폼 | `docker buildx imagetools inspect docker.io/leeon3345/k3s-ha-observer:sha-<SHA>` | 실행 가능한 플랫폼 manifest가 `linux/arm64` 하나뿐. buildx attestation manifest(`unknown/unknown`, 주석 `vnd.docker.reference.type=attestation-manifest`)는 실행 대상이 아니므로 세지 않는다([attestation storage](https://docs.docker.com/build/metadata/attestations/attestation-storage/)). provenance는 기본 `mode=min`(build-arg 값 미포함)을 쓰고 `mode=max`는 쓰지 않는다 |
| 이미지 내용 | `docker save` 결과의 파일 목록 | 바이너리 2개와 distroless 기본 파일뿐. `.go`·`.git`·`.env`·`*.key` 없음 |
| CA 묶음 | `docker save` 결과의 파일 목록 | `/etc/ssl/certs/ca-certificates.crt`가 있음(외부 DB TLS 검증용, ADR-007) |
| 이미지 메타데이터 | `docker history --no-trunc`, `docker image inspect`(Env·build-arg) | 자격 증명·토큰 값 없음. build-arg는 `GIT_SHA`뿐 |
| 보조 검사 | `trivy image …@sha256:<digest>` | 결과를 기록. 통과 판정의 근거로 쓰지 않음 |
| 익명 Pull | 로그아웃 상태에서 `docker pull --platform linux/arm64 …@sha256:<digest>` | 성공 |
| 실행 | 테스트 Pod 2개(`command: [agent]`, `[hub]`), 같은 digest | 둘 다 기동해서 버전(SHA)을 로그와 진단 API에 출력 |
| 노드 캐시 | 사람이 노드에서 `crictl images --digests` | 세 노드의 digest가 Manifest와 같음 |
| 진단 경로 | 사람이 Hub Pod에 `kubectl debug --target`을 1회 시도 | 성공 여부와 실패 원인(권한 / 런타임 / nonroot)을 review-log에 기록 |
| 실험 전 교체 | 디버그 후 Hub Pod 교체 | Ready, Agent 3개 재연결(최근 수신 10초 이내). 실험 기록의 이미지가 `-debug` 태그가 아님 |

## 승인할 항목

1. D1: 빌드 툴체인 `go1.27.3` 고정, `go.mod`는 `go 1.27`
2. D2: Module 경로와 `cmd/agent`·`cmd/hub`·`internal/` 큰 경계. 세부 구조와 `go.mod` 생성은 TASK-001
3. D3: Mac Docker Desktop buildx로 `linux/arm64` 단일 플랫폼 빌드
4. D4: distroless 운영 이미지, 진단 3단계 순서, 디버그 이미지 실험 사용 금지, 실험 전 Hub 교체 절차
5. D5: 공개 저장소, 이미지에는 바이너리만, 자격 증명 build-arg·ENV 금지, Trivy는 보조

## 교차 검증 질문

1. 과제 요구사항이나 E1\~E5 중 이 결정이 만족시키지 못하는 것은? (예: 교수자가 digest 고정 Manifest만으로 재현할 수 있는가? 실험 전 Hub 교체가 E5 측정값에 영향을 주는가?)
2. 3GB VM 3대·ARM64 환경에서 실제로 실패할 지점은? (예: E5 재스케줄 시 새 노드에 이미지 캐시가 없는 경우, Docker Hub 익명 Pull 제한, 런타임이 `--target`을 지원하지 않는 경우)
3. 권장안보다 더 단순한 대안은? (예: scratch, 노드별 `ctr import`, 디버그 변형 이미지 없이 2단계까지만 운영)
4. 확인되지 않았는데 사실처럼 쓴 주장은? (예: `golang:1.27.3` 태그가 있다는 가정, SA `ca.crt`로 kubelet 인증서를 검증할 수 있다는 가정)

## 변경 이력

| 날짜 | 변경 | 근거 |
|---|---|---|
| 2026-11-11 | D1 빌드 툴체인 go1.27.3 → **go1.27.4** (빌더 이미지·Mac 로컬·Verification "Go 버전"). `go.mod`의 `go 1.27`은 그대로 | D1 "보안 패치가 나오면 빌더 이미지와 로컬 버전만 올린다". go1.27.4는 2026-11-10 보안 릴리스(Go 보안 사전 공지, `golang/go` 태그 `go1.27.4` = `7b2881024c95a11ddb86663a616340aa3a88b67f`). 첫 공개 이미지를 알려진 보안 수정이 빠진 툴체인으로 만들지 않기 위함(TASK-001 Q4) |
| 2026-11-11 | Verification "이미지 플랫폼" 통과 기준을 "실행 가능한 플랫폼은 `linux/arm64` 하나, attestation manifest 제외"로 명확히 함 | buildx는 Push 시 기본으로 provenance attestation을 index에 붙인다. 원래 문구("`linux/arm64`만 있음")를 문자 그대로 읽으면 attestation을 끄라는 뜻이 되지만, 이 ADR의 의도는 amd64 등 다른 실행 플랫폼을 만들지 않는 것이다(D3) |
| 2026-11-20 | Decision 첫 줄의 "권장안 (Proposed — …)" 표기를 승인 상태에 맞춤 | 표기 정리. 결정 내용은 바뀌지 않음(검토 [16], [adr-review-2026-11-20.md](../architecture/adr-review-2026-11-20.md)) |

- 상태(`Accepted (2026-11-10, Human)`)는 바꾸지 않는다. 결정(D1\~D5)의 내용은 그대로이고, D1이 정한 갱신 규칙을 적용한 것과 검증 문구 정리다.
- "승인할 항목"과 "교차 검증 질문"의 `1.27.3`은 승인 당시 기록이므로 고치지 않는다.

## References

- Go Release History: https://go.dev/doc/devel/release
- distroless: https://github.com/GoogleContainerTools/distroless
- Docker Hub pull usage and limits: https://docs.docker.com/docker-hub/usage/pulls/
- Docker build secrets (build-arg·ENV에 비밀을 넣지 않음): https://docs.docker.com/build/building/secrets/
- kubectl debug: https://kubernetes.io/docs/reference/kubectl/generated/kubectl_debug/
- Kubernetes Ephemeral Containers: https://kubernetes.io/docs/concepts/workloads/pods/ephemeral-containers/
- K3s certificate (kubelet 서빙 인증서 서명 CA): https://docs.k3s.io/cli/certificate
- Kubernetes: Access the API from a Pod: https://kubernetes.io/docs/tasks/run-application/access-api-from-pod/
