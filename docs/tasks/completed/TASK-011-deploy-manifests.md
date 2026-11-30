# TASK-011: 배포 매니페스트와 적용·검증 스크립트

- Status: DONE (2026-11-21, Human)
- Related ADR: [ADR-008](../../decisions/ADR-008-permissions-isolation.md) D1\~D6·D9 (Accepted), [ADR-001](../../decisions/ADR-001-observer-architecture.md) D2·D4 (Accepted), [ADR-005](../../decisions/ADR-005-heartbeat-node-failure.md) D1 (Accepted), [ADR-009](../../decisions/ADR-009-dashboard.md) D5 (Accepted), [ADR-010](../../decisions/ADR-010-go-build-image.md) D3\~D5 (Accepted), [ADR-007](../../decisions/ADR-007-storage-durability.md) Security (Accepted)
- Date: 2026-11-20
- Branch: `task/011-deploy-manifests`
- 선행: ADR-008 Accepted(2026-11-20 승인됨, D8 보류). 코드 Task와 독립이라 TASK-004 없이도 시작 가능
- 패키지: 새 `deploy/`(YAML), 새 `scripts/`(사람이 실행할 셸). Go 코드는 건드리지 않는다
- 병렬: 묶음 2의 다른 Task와 동시에 진행 가능

> `APPROVED` 전에는 구현하지 않는다(Playbook §4). 적용은 사람이 한다(Playbook §7.4, ADR-008 D9).

## Objective

`observer-system`에 Hub·Agent를 올리는 매니페스트와, 사람이 한 번에 적용·검증할 스크립트를 만든다.

## Scope / Out of Scope

### Scope

1. **Namespace·PSA** (ADR-008 D1·D3): `observer-system`(`enforce`·`warn`·`audit` = `restricted`). 비운 `default`에 `baseline` 라벨을 거는 명령은 스크립트에 따로 둔다(사람이 실행 여부 결정). `observer-net`은 TASK-014.
2. **ServiceAccount·RBAC** (ADR-008 D4): `hub`(ClusterRole `pods`·`services`·`nodes` `list`, `tokenreviews` `create`), `agent`(ClusterRole `nodes/stats` `get`). 그 밖의 권한 없음.
3. **Hub Deployment** (ADR-001 D2·D4)
   - replica 1, `not-ready`·`unreachable` toleration 30초, master-3 soft affinity, Burstable(limit 256Mi 초기값).
   - 이미지는 digest 고정·`IfNotPresent`(ADR-010), `command`로 `hub` 선택.
   - 컨테이너 포트: 수집 8080, 조회 8090(제안). readiness·liveness는 조회 포트의 `/readyz`·`/healthz`(ADR-008 D6).
   - Secret 마운트(파일): DB 연결 문자열(`observer-db`), 조회 토큰(`observer-dashboard-token`). 두 볼륨 모두 `optional: true`라 Secret이 없어도 Hub가 뜬다(DB 없음 → 메모리만, `storage degraded`. 토큰 없음 → 조회 전부 거부). API로 Secret을 읽지 않는다.
   - 조회 포트 Probe(8090)는 **TASK-012 이미지부터** 유효하다. TASK-001 이미지는 8080 하나만 연다.
   - securityContext: `runAsNonRoot`, `allowPrivilegeEscalation: false`, `capabilities.drop: [ALL]`, `seccompProfile: RuntimeDefault`, `readOnlyRootFilesystem: true`.
4. **Hub Service**: 수집 `observer-hub` ClusterIP **`10.43.0.50`**:8080(ADR-005 D1), 조회 `observer-hub-query` NodePort **30080** → 8090(ADR-009 D5).
5. **Agent DaemonSet**: 같은 이미지·`command: agent`, downward API(노드 이름, `status.hostIP`), `OBSERVER_HUB_URL=http://10.43.0.50:8080`, 기본 SA 토큰(kubelet용) + Hub 전용 projected 토큰(audience `observer-hub`, 만료 1시간), 메모리 64Mi 초기값, Hub와 같은 securityContext.
6. **NetworkPolicy** (ADR-008 D6): Hub ingress — 수집 포트는 Agent Pod 라벨만, 조회 포트는 `ports`만 지정(출발지 제한 없음). egress 제한 없음.
7. **스크립트** (사람이 master-1에서 실행)
   - `scripts/create-secrets.sh`: DB 연결 문자열을 `read -s`로 입력받아 Secret 생성(셸 기록·파일에 남기지 않음, 빈 입력이면 DB Secret은 건너뜀), 조회 토큰을 무작위 32바이트로 생성해 Secret에 넣고 한 번만 화면에 보여 줌. 교체는 재실행 + Hub 재시작.
   - `scripts/apply.sh`: 적용 전에 `10.43.0.50`·NodePort 30080을 쓰는 Service가 이미 있는지 확인하고 있으면 멈춘다. 그다음 서버 dry-run → 순서대로 적용.
   - `scripts/verify.sh`: ADR-008 V1(PSA dry-run), V2(`can-i --list` hub·agent), V4(NetworkPolicy 허용·차단 쌍), V6(Hub Ready 유지), V10(`default` PSA) 결과를 한 화면에 출력.
   - 지워야 할 리소스가 생기면 삭제 명령을 같이 보여 준다.

### Out of Scope

| 항목 | 담당 |
|---|---|
| AI 읽기 계정(ADR-008 D8) | 보류 |
| conntrack 수집기 DaemonSet·`observer-net` | TASK-014 |
| 이미지 빌드·Push | TASK-001 경로(H1\~H5) |
| E4 주입용 NetworkPolicy | TASK-013 |

## Acceptance Criteria

| ID | 기준 | 판정 |
|---|---|---|
| AC1 | 모든 매니페스트가 `kubectl apply --dry-run=server`를 통과한다(사람 실행) | 실행 출력 |
| AC2 | `verify.sh`의 V1·V2·V10이 기대값과 같다. V4(NetworkPolicy 쌍)·V6(Hub Ready)은 TASK-012 이미지 배포 뒤 같은 스크립트로 확인한다 | 실행 출력 |
| AC3 | 저장소에 Secret 값·토큰·연결 문자열이 없다(`git grep` 검사) | 검사 출력 |
| AC4 | Hub Service ClusterIP가 `10.43.0.50`, NodePort가 30080으로 만들어진다 | `kubectl get svc -n observer-system` |
| AC5 | (TASK-012 이미지 뒤) Agent 3/3, Hub 1/1 Ready | 실행 출력 |

## Test Plan

- AI: YAML 작성, 정적 검사(필수 필드·securityContext·Secret 미포함), 스크립트 `bash -n`·`shellcheck`(가능하면).
- 사람: dry-run → 적용 → `verify.sh`.

## Expected Evidence

- `verify.sh` 출력, `kubectl get` 출력, 변경 파일과 Diff

## Evidence

구현 PR: [#42](https://github.com/leeon3345/k3s-ha-observer/pull/42) (머지 `b32e0f6`), 후속 수정 PR: [#43](https://github.com/leeon3345/k3s-ha-observer/pull/43) (머지 `ceaa104`).
CI(`verify`)는 두 PR의 head 커밋에서 모두 `success`였다.

### 변경 파일

`deploy/` 6개 + `README.md`, `scripts/` 4개 (11파일, +1231). Go 코드·`go.mod`·`ci.yml`·`internal/archtest/boundary_test.go`·`internal/wire`는 바꾸지 않았다.

### AI 단계 (2026-11-21)

| 검사 | 결과 |
|---|---|
| 매니페스트 정적 검사 (PyYAML 파싱 + 필드 단정) | 221건 통과 |
| `shellcheck --severity=style scripts/*.sh` (0.11.0) | exit 0 |
| `bash -n` × 4 | 4/4 exit 0 |
| `verify.sh`가 만드는 Pod YAML 3종 + 인-Pod 스크립트 `sh -n` | 통과 |
| 스텁 `kubectl`로 네 스크립트 제어흐름 | 기대 종료 코드·판정 일치 |
| `gofmt -l .` / `go vet ./...` / `go test -count=1 ./...` | 변경 없음 / exit 0 / 8패키지 ok |

`kubeconform` 스키마 검증은 세션 권한 정책이 `docker run`을 거부해 실행하지 못했다. 서버 dry-run이 그 역할을 대신했다.

### 사람 단계 — master-1, 2026-11-21 (출력 제출)

Namespace 적용 → `scripts/create-secrets.sh`(DSN 빈 입력 → `observer-db` 건너뜀, 조회 토큰 생성) → `scripts/apply.sh --no-workloads` → `scripts/verify.sh`.

**AC1 · 서버 dry-run** — 매니페스트 6개 전부 통과. `40-hub-deployment.yaml`·`50-agent-daemonset.yaml`도 `restricted` Namespace에서 `created (server dry run)`이었다(= ADR-008 **V1** 전반부).

**AC4 · 고정 주소**

```
service/observer-hub         ClusterIP   10.43.0.50      8080/TCP         app.kubernetes.io/component=hub,app.kubernetes.io/name=observer
service/observer-hub-query   NodePort    10.43.242.229   8090:30080/TCP   app.kubernetes.io/component=hub,app.kubernetes.io/name=observer
```

`--no-workloads`라 실제 적용은 `00`·`10`·`20`·`30`까지였고 `40`·`50`은 dry-run만 했다.

**ADR-008 V1 후반부** — 같은 Namespace의 hostNetwork Pod은 거부됐다.

```
Error from server (Forbidden): ... pods "psa-probe" is forbidden:
violates PodSecurity "restricted:latest": host namespaces (hostNetwork=true),
allowPrivilegeEscalation != false, unrestricted capabilities,
runAsNonRoot != true, seccompProfile ...
```

**ADR-008 V2 · RBAC** — `can-i --list` 결과가 D4 표와 일치했다. `hub`는 `pods`·`services`·`nodes` `[list]`와 `tokenreviews.authentication.k8s.io` `[create]`, `agent`는 `nodes/stats` `[get]`뿐이었다(그 밖의 행은 모든 인증 주체가 받는 `selfsubject*`와 디스커버리 URL). 개별 검사 12건도 기대값과 같다.

**ADR-008 V10 · `default` PSA** — `default`에 PSA 라벨이 없어 SKIP이다. 적용 여부는 사람이 정한다(`scripts/default-ns-psa.sh`). `baseline`을 걸면 노드 디버그를 `-n observer-net`으로 해야 한다(ADR-008 D3).

**최종 `verify.sh`** — `PASS 15 · FAIL 0 · SKIP 3`. SKIP 3은 V6·V4(Hub 미배포)와 V10(라벨 없음)이다.

첫 실행에서는 V2가 `agent: get nodes/stats = no (기대 yes)`로 FAIL이었다. 원인은 RBAC이 아니라 검사 도구였다: `kubectl auth can-i VERB TYPE/NAME`은 슬래시 뒤를 리소스 **이름**으로 읽으므로 서브리소스는 `--subresource`로 넘겨야 한다. PR #43에서 고친 뒤 FAIL 0이 됐다. 같은 실행의 `can-i --list`가 처음부터 `nodes/stats [get]`을 보여 주고 있었다.

### AC 판정

| AC | 결과 |
|---|---|
| AC1 모든 매니페스트가 서버 dry-run 통과 | **충족** |
| AC2 `verify.sh` V1·V2·V10 기대값 일치 | **V1·V2 충족.** V10은 `default`에 라벨을 걸지 않아 SKIP(사람 결정 대기). V4·V6은 TASK-012 이미지 뒤 |
| AC3 저장소에 시크릿 없음 | **충족** (`git grep` 8패턴 none) |
| AC4 ClusterIP `10.43.0.50`, NodePort 30080 | **충족** |
| AC5 Agent 3/3·Hub 1/1 Ready | **미실행.** TASK-012 이미지 뒤 |

### 남는 일 (이 Task 범위 밖)

- TASK-012 이미지에서 `40`·`50`의 digest를 바꿔 적용하면 V4·V6·AC5가 같은 `verify.sh`로 판정된다. 조회 포트(8090) Probe는 그 이미지부터 유효하다.
- `default` PSA `baseline` 적용 여부(ADR-008 V10).
- K3s 내장 NetworkPolicy 컨트롤러의 실제 차단은 아직 미실측이다(V4). 차단되지 않으면 ADR-008 D6 후퇴 조건으로 간다.
- **(2026-11-22 추가) V4 허용 출발지 FAIL과 수정**: TASK-012 이미지 배포 뒤 첫 실행에서 `verify.sh`의 V4가 허용 출발지의 수집 포트 8080 BLOCKED로 FAIL이었고(PSA 적용 전후 여러 번 재현), `task-012-check.sh netpol-timing`으로 원인이 확인됐다. 허용 라벨 Pod가 뜬 직후 `t=0`에는 BLOCKED, `t=1`부터 REACHED였다(조회 포트는 `t=0`부터 REACHED). NetworkPolicy 컨트롤러가 새 Pod의 라벨을 아는 데 약 1초가 걸리는데, 프로브 Pod가 컨테이너 시작 즉시 확인했기 때문이다. 규칙은 올바르다. `scripts/verify.sh`의 프로브 Pod가 `PROBE_SETTLE`초(기본 5) 기다린 뒤 확인하도록 고쳤다(2026-11-22, 사람 지시). 사람의 재실행(2026-11-22)에서 `verify.sh`가 PASS 22, FAIL 0, SKIP 0으로 V4(허용·차단 쌍)와 V10이 통과했다(ADR-008 Verification V4·V10). 1차 판정(V4 쌍)은 AC2 당시 SKIP이었으므로 이 Task의 AC 판정은 바꾸지 않는다.
