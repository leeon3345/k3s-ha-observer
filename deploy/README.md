# deploy/ — observer-system 배포 매니페스트

TASK-011 산출물이다. 근거는 [ADR-008](../docs/decisions/ADR-008-permissions-isolation.md) D1~D6·D9,
[ADR-001](../docs/decisions/ADR-001-observer-architecture.md) D2·D4,
[ADR-005](../docs/decisions/ADR-005-heartbeat-node-failure.md) D1,
[ADR-009](../docs/decisions/ADR-009-dashboard.md) D5,
[ADR-010](../docs/decisions/ADR-010-go-build-image.md) D3~D5,
[ADR-007](../docs/decisions/ADR-007-storage-durability.md) Security.

**적용은 사람이 한다**(ADR-008 D9, Playbook §7.4·§7.5). AI 세션은 클러스터에 접근하지 않는다.

## 파일과 적용 순서

| 순서 | 파일 | 내용 |
|---|---|---|
| 1 | `00-namespace.yaml` | `observer-system` + PSA `restricted`(enforce·warn·audit), `observer-net` + PSA `privileged`(enforce)·`baseline`(warn·audit) |
| 2 | `10-rbac.yaml` | SA `hub`·`agent`, ClusterRole 2개와 바인딩, SA `collector`(`observer-net`, 권한 없음) |
| 3 | `20-hub-service.yaml` | 수집 `observer-hub` ClusterIP `10.43.0.50`:8080, 조회 `observer-hub-query` NodePort 30080 → 8090 |
| 4 | `30-networkpolicy-hub.yaml` | Hub ingress 제한: 수집 포트는 `observer.k3s/hub-client: "true"` Pod와 수집기의 출발 주소 6개(`10.42.N.0/32`·`10.42.N.1/32`, TASK-014 S4)만, 조회 포트는 출발지 제한 없음 (egress 제한 없음) |
| 5 | `40-hub-deployment.yaml` | Hub replica 1 |
| 6 | `50-agent-daemonset.yaml` | Agent DaemonSet |
| 7 | `60-collector-daemonset.yaml` | conntrack 수집기 DaemonSet(`observer-net`, TASK-014) |

순서의 이유: PSA 라벨은 Pod 입장 전에 있어야 하고, Service가 먼저 고정 주소를 잡아야 하며,
NetworkPolicy는 Hub가 포트를 열기 전에 있어야 한다.

`observer-net`은 PSA `privileged`인 유일한 Namespace다. 수집기(hostNetwork, `NET_ADMIN`, UID 0)만 산다.
이 Namespace에 Pod를 만들 수 있는 주체는 관리자(사람)뿐이고, AI는 적용·수정하지 않는다.
수집기는 K8s API 권한이 없고(`10-rbac.yaml`의 SA에 Role 없음) Hub 인증용 projected 토큰만 마운트한다.
UID 0의 이유와 위험은 `60-collector-daemonset.yaml` 머리말과 TASK-014 Evidence(S2)에 있다.

## 실행 순서

```bash
# 1. Namespace (아래 2번이 Namespace를 필요로 한다)
kubectl apply -f deploy/00-namespace.yaml

# 2. Secret (둘 다 선택 사항. 없어도 Hub는 뜬다)
scripts/create-secrets.sh

# 3. 충돌 검사 → 서버 dry-run → 적용
scripts/apply.sh

# 4. 검증 (ADR-008 V1·V2·V4·V6·V10, 수집기 C: TASK-014)
scripts/verify.sh

# 5. 수집기 AC8~AC10과 ADR-011 V2·V6·V7 기록 (TASK-014)
scripts/task-014-check.sh apply-order   # 순서만 보여 준다
scripts/task-014-check.sh ac8
```

`kubectl`을 `sudo k3s kubectl`로 쓰는 노드에서는 `KUBECTL="sudo k3s kubectl"`를 앞에 붙인다.

`default` Namespace에 PSA `baseline`을 거는 일은 별도 스크립트다(적용 여부는 사람이 정한다):
`scripts/default-ns-psa.sh`. 걸면 `kubectl debug node/...`가 `default`에서 거부되므로
노드 디버그는 `-n observer-net`으로 한다(ADR-008 D3).

## 되돌리기

```bash
kubectl delete -f deploy/60-collector-daemonset.yaml
kubectl delete -f deploy/50-agent-daemonset.yaml
kubectl delete -f deploy/40-hub-deployment.yaml
kubectl delete -f deploy/30-networkpolicy-hub.yaml
kubectl delete -f deploy/20-hub-service.yaml
kubectl delete -f deploy/10-rbac.yaml
kubectl -n observer-system delete secret observer-db observer-dashboard-token
kubectl delete -f deploy/00-namespace.yaml
```

`scripts/apply.sh`도 끝에 같은 명령을 출력한다.

## 이미지

세 매니페스트(40·50·60) 모두 digest로 고정하고 `imagePullPolicy: IfNotPresent`를 쓴다(ADR-010 D5).

현재 값은 TASK-001이 게시·검증한 이미지다(커밋 `775323f`, TASK-001 H3~H5):

```
docker.io/leeon3345/k3s-ha-observer@sha256:4a19d3fc3e562f45787852388caafb56d6dec8b39a7282f123b2dd8caae40574
```

**이 이미지는 수집 포트(8080) 하나만 연다.** `40-hub-deployment.yaml`의 readiness·liveness Probe는
조회 포트(8090)를 보므로 이 이미지로는 Hub가 Ready가 되지 않는다. TASK-012 이미지를 올릴 때
`40-hub-deployment.yaml`과 `50-agent-daemonset.yaml`의 digest를 같이 바꾼다. 수집기(`60`)는
`--mode=conntrack`이 있는 TASK-014 이후 이미지부터 뜨므로 셋을 항상 같이 바꾼다
(`scripts/build-push.sh --write-manifests`가 셋을 한 번에 고친다).

TASK-001 이미지 상태에서 나머지를 먼저 올리고 검증하려면 `scripts/apply.sh --no-workloads`를 쓴다.
매니페스트 6개를 모두 서버 dry-run(AC1)하고, 실제 적용은 Namespace·RBAC·Service·NetworkPolicy까지만
한다. Hub·Agent는 적용하지 않으므로 `verify.sh`는 V1·V2·V10을 판정하고 V4·V6은 SKIP이 된다.
TASK-012 이미지에서 digest를 바꾼 뒤 옵션 없이 다시 실행하면 나머지가 올라간다.

## TASK-012가 맞춰야 하는 것

이 매니페스트가 정해 둔 계약이다. 코드가 다른 이름을 쓰면 **코드가 아니라 이 파일을 고치거나**
양쪽을 같이 고친다.

| 항목 | 값 |
|---|---|
| 바이너리 선택 | `command: ["hub"]` / `command: ["agent"]` |
| Hub 수집 리스너 | `OBSERVER_LISTEN_ADDR=:8080` (컨테이너 포트 이름 `ingest`) |
| Hub 조회 리스너 | `OBSERVER_QUERY_LISTEN_ADDR=:8090` (포트 이름 `query`) |
| Hub 헬스 경로 | 조회 포트의 `/readyz`·`/healthz` (무인증, ADR-008 D6) |
| DB 연결 문자열 | 파일 `/etc/observer/db/dsn`, 경로는 `OBSERVER_DB_DSN_FILE` |
| 조회 토큰 | 파일 `/etc/observer/dashboard/token`, 경로는 `OBSERVER_DASHBOARD_TOKEN_FILE` |
| Agent 진단 리스너 | `OBSERVER_LISTEN_ADDR=:8081` |
| Agent 노드 이름 | `OBSERVER_NODE_NAME` (downward API `spec.nodeName`) |
| Agent 노드 주소 | `OBSERVER_HOST_IP` (downward API `status.hostIP`) |
| Agent → Hub 주소 | `OBSERVER_HUB_URL=http://10.43.0.50:8080` |
| 수집 포트로 보내는 Pod | `observer.k3s/hub-client: "true"` 라벨이 있어야 NetworkPolicy를 통과한다 |
| Hub 인증 토큰 | 파일 `/var/run/secrets/observer/hub-token/token`, 경로는 `OBSERVER_HUB_TOKEN_FILE`, audience `observer-hub`, 만료 1시간 |

- 두 Secret은 `optional: true`로 마운트된다. 없으면 Hub는 **뜬다**: DB 없음 → 메모리 저장소만,
  `storage disabled`(ADR-007, TASK-015). 조회 토큰 없음 → 조회 전부 거부(ADR-009 D5).
- Hub 인증 토큰 파일은 kubelet이 교체하므로 요청마다 다시 읽는다(ADR-008 D5).
- `readOnlyRootFilesystem: true`다. 쓰기 가능한 경로가 필요해지면(증거 번들 임시 파일 등)
  `emptyDir`를 추가해야 하고, 그건 이 파일을 고치는 일이다.
- TASK-001 바이너리는 모르는 `OBSERVER_*` 변수를 무시하므로, 위 변수들이 먼저 들어가 있어도
  지금 이미지에서 문제가 되지 않는다.

## DB 저장소 (TASK-015, ADR-007)

Incident·상태 전이·관측자 이벤트(K3·K4)를 외부 PostgreSQL(Supabase)에 쓰고, Hub가 다시 떠도
열린 Incident를 같은 ID로 이어 간다. 메트릭·Probe(K1·K2)는 여전히 메모리 15분뿐이다(DB 저장은 3단계).

| 항목 | 값 |
|---|---|
| 연결 | Supabase shared pooler **session mode** `5432`(IPv4). 연결 문자열은 `observer-db` Secret의 `dsn` 키 |
| TLS | `sslmode=verify-full` **필수**. 그보다 약한 문자열(`require` 이하)이거나 해석할 수 없으면 Hub는 **시작을 거부**한다(종료 코드 2). **Supabase 루트 CA는 distroless 번들에 없어서**(2026-11-24 `tls` 확인, ADR-007 P9) 제공자 CA를 ConfigMap `observer-db-ca`로 마운트하고 DSN에 `sslrootcert=/etc/observer/db-ca/ca.crt`를 붙인다. 아래 절차 |
| 상태 | `/api/v1/summary`의 `observer.storage`와 `/diag`의 `storage`: `ok`·`degraded`(연결·저장 실패, 큐가 밀림)·`disabled`(Secret 없음) |
| 자격 증명 | 로그·`/diag`·오류에 남지 않는다(호스트 이름만). 이미지·build-arg·ENV에도 넣지 않는다 |

**제공자 CA 마운트 절차 (Supabase의 경우).** 클러스터를 바꾸는 명령이라 사람이 master-1에서 실행한다.

1. Supabase 대시보드(Database 설정의 SSL 항목)에서 루트 CA 인증서를 받아 master-1로 보낸다. 받은 파일이 공식 루트인지는
   `scripts/task-015-db-check.sh tls`에 그 경로를 주어 확인한다(번들은 FAIL, 제공자 CA는 PASS여야 한다).
2. ConfigMap을 만든다. 인증서는 공개 정보라 Secret이 아니고, 저장소에도 커밋하지 않는다.
   ```bash
   kubectl -n observer-system create configmap observer-db-ca --from-file=ca.crt=<받은 파일>
   ```
3. `observer-db` Secret의 연결 문자열 끝에 `&sslrootcert=/etc/observer/db-ca/ca.crt`를 붙여 `scripts/create-secrets.sh`로 만든다.
4. Hub를 (다시) 시작한다. ConfigMap이 없는데 DSN이 그 경로를 가리키면 Hub는 `invalid configuration`으로 시작을 거부한다
   (검증 없이 연결하지 않는다).

`Supabase Root 2021 CA`는 2031-04-26에 만료된다. 그 전에 ConfigMap의 인증서를 바꾸고 Hub를 다시 시작한다.

- **Supabase의 Data API는 꺼 둔 채로 둔다**(생성 때 껐다, adr-007-review-log §12.1). Hub는 Postgres 프로토콜로만
  접속한다. 이 스키마의 테이블에는 RLS를 켜지 않았으므로, Data API를 켜면 접근 제어 없는 테이블이 REST로 노출될 수
  있다. 켜지 않는다.
- **`200 OK`는 DB 저장 완료가 아니다.** Agent 배치의 `200`은 Hub 메모리 접수다(ADR-007 D3-1). Incident는 판정한 뒤
  큐를 거쳐 쓰이고, 쓰기 전에는 대시보드에 `저장 대기`로 보인다. DB가 끊긴 채 Hub가 다시 시작되면 그
  Incident와 메모리에만 있던 기록은 사라질 수 있다(ADR-007 D3-3 한계).
- 큐(1,000건)가 넘치면 가장 오래된 것부터 버리고 K4와 로그에 남긴다. K3·K4는 최근 1,000건만 보존하고
  오래된 닫힌 Incident부터 지운다.
- **이 코드를 담은 이미지를 새로 빌드·푸시해야 한다.** `40`·`50`의 digest는 이전 이미지다. `scripts/build-push.sh`를
  사람이 실행하고 두 파일의 digest를 함께 바꾼다. Secret을 만들고 Hub를 다시 시작하면(`create-secrets.sh`가
  명령을 보여 준다) 그때부터 DB를 쓴다.
- 확인 스크립트: `scripts/task-015-db-check.sh` (`tls`, `latency`, `dump`). 실행 위치와 전달 방법은 스크립트 머리말과 `transfer`가 안내한다.

## 매니페스트에서 정한 것 (ADR에 없던 선택)

Task 범위 안의 배포 세부값이다. 바꾸는 비용은 매니페스트 수정뿐이다.

| 항목 | 값 | 이유 |
|---|---|---|
| Hub 업데이트 전략 | `Recreate` | replica 1에서 RollingUpdate면 같은 Service 뒤에 Hub 두 개가 잠깐 함께 떠 둘 다 배치를 받는다. 짧은 공백이 더 싸다(Agent가 버퍼·재전송, ADR-001 D3) |
| Hub requests | cpu 50m, memory 64Mi / limit memory 256Mi, CPU limit 없음 | 1단계 Burstable(ADR-001 D4). CPU limit은 throttling으로 탐지를 늦출 수 있어 두지 않았다 |
| Agent requests | cpu 10m, memory 32Mi / limit memory 64Mi | Task의 "메모리 64Mi 초기값" |
| `runAsUser`/`runAsGroup` 65532 | 명시 | 이미지의 `User`가 비숫자 문자열 `nonroot:nonroot`여서 `runAsNonRoot`만으로는 kubelet이 `CreateContainerConfigError`로 거부한다(TASK-001 H6) |
| Secret 파일 모드 | `0444` | Secret 볼륨 파일 소유자는 root다. `fsGroup` 없이 비루트 UID가 읽으려면 other 읽기 권한이 필요하다 |
| Probe 주기 | readiness 5초/3회, liveness 10초/3회 | 기본값(10초)보다 짧게. 탐지 실험의 판정값이 아니다 |
| 식별 라벨 | `app.kubernetes.io/name=observer`, `component=hub\|agent`, `part-of=k3s-ha-observer` | Deployment·DaemonSet selector와 Service selector가 쓴다. 바꾸면 세 파일을 같이 바꿔야 한다 |
| 수집 포트 허용 라벨 | `observer.k3s/hub-client: "true"` (Agent template에만, selector 아님) | NetworkPolicy의 수집 포트 규칙이 고르는 라벨을 식별 라벨과 분리했다. 그래야 `verify.sh` V4의 임시 Pod에 허용 라벨만 달 수 있고, DaemonSet 컨트롤러가 그 Pod을 자기 Pod으로 가져가지 않는다 |

## 한계

- 클러스터 내부 통신은 평문 HTTP다(ADR-008 D5).
- K3s 내장 NetworkPolicy 컨트롤러가 실제로 차단하는지는 아직 실측하지 않았다.
  `scripts/verify.sh`의 V4가 그 확인이고, 차단되지 않으면 ADR-008 D6의 후퇴 조건에 따라
  정책을 빼고 토큰 인증만으로 간다.
- `online-boutique`·`kube-system`에는 상시 정책을 두지 않는다(의도).
- `observer-system`에 Pod를 만들 수 있는 주체는 DB Secret을 마운트해 읽을 수 있다(ADR-008 D9).
