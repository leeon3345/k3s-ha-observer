# Cluster Baseline

실험과 탐지 판정의 기준이 되는 클러스터 정상 상태 기록이다.
값은 사람이 직접 확인한 결과만 적는다. 확인하지 않은 항목은 `미확인`으로 둔다.

- 기록일: 2026-11-09 (UTC 15:30\~16:00 사이 조회, KST 2026-11-10 새벽)
- 기록자: 사람(프로젝트 소유자)이 명령 실행·출력 제공, AI가 정리
- 조회 위치: `master-1` 셸 (kubectl 관리자 컨텍스트), 노드별 셸

## 1. 클러스터 구성

| 항목 | 값 | 확인 방법 |
|---|---|---|
| 노드 수 / 역할 | 3 / 모두 `control-plane,etcd`, Taint 없음 | `kubectl get nodes -o wide`, `kubectl describe nodes` |
| 노드 IP | master-1 192.168.64.11, master-2 192.168.64.12, master-3 192.168.64.13 | `kubectl get nodes -o wide` |
| K3s 버전 | v1.36.4+k3s1 (3노드 동일) | `kubectl get nodes -o wide` |
| 컨테이너 런타임 | containerd 2.3.4-k3s1.36 | `kubectl get nodes -o wide` |
| OS / 아키텍처 | Ubuntu 24.04.4 LTS / arm64 (UTM VM) | `kubectl get nodes -o wide` |
| 커널 | master-1·2: 6.8.0-138-generic, **master-3: 6.8.0-147-generic** | `uname -r` |
| 노드 자원 | vCPU 3, 메모리 2956Mi, swap 3901Mi(활성) — 3노드 동일 | `nproc`, `free -m` |
| cgroup | v2 (`cgroup2fs`) — 3노드 | `stat -fc %T /sys/fs/cgroup` |
| `sch_netem` | 사용 가능 — 3노드 | `modinfo sch_netem` |
| conntrack | `nf_conntrack`, `nf_conntrack_netlink` 로드됨. `/proc/net/nf_conntrack` 없음(master-1 확인) | `lsmod`, `ls /proc/net/nf_conntrack` |
| K3s 실행 인자 | master-1: `server --cluster-init --secrets-encryption` / master-2·3: `server --server https://192.168.64.11:6443 --secrets-encryption` | `systemctl cat k3s` (token 줄 제외) |
| `/etc/rancher/k3s/config.yaml` | 없음 — 3노드 | `sudo grep ... config.yaml` → No such file |
| CNI / NetworkPolicy Controller | 비활성화·변경 인자 없음 → K3s 기본값(flannel, 내장 NetworkPolicy Controller)으로 **추정**. `config.yaml.d/`와 실제 차단 동작은 미확인 | 위 두 항목 |
| 시간 동기화 | `System clock synchronized: yes`, NTP active — 3노드. 노드 간 초 단위 offset 미확인 | `timedatectl` |
| Online Boutique Namespace | `online-boutique` (2026-11-17 이전, ADR-008 D2). 2026-11-09 기록 당시는 `default` | `kubectl get deploy -A` |
| OB 이미지 | `docker.io/leeon3345/<service>:arm64-b0a1be9-r1`, redis는 `redis:alpine@sha256:47b0…` | `kubectl get deploy -A -o wide` |
| metrics-server | v0.9.0, APIService Available=True | `kubectl get apiservice v1beta1.metrics.k8s.io` |
| 기타 kube-system | coredns 1.14.6(replica 1), traefik 3.7.8, local-path-provisioner v0.0.37, svclb-traefik(3노드) | `kubectl get deploy,pods -A` |

## 2. 실험 전 확인 항목 (Playbook §10)

| 항목 | 기준 | 결과 (2026-11-09) |
|---|---|---|
| 노드 Ready | 3/3 Ready | 3/3 Ready |
| etcd 상태 | 3 members healthy | `/readyz` 기준 `etcd ok`, `etcd-readiness ok`. member별 상태는 미확인 (etcdctl 필요, Level 4) |
| 노드 간 시간 오차 | NTP offset 기록 | NTP 동기화 3/3. offset 값 미확인 (`timedatectl timesync-status`로 확인 예정) |
| Pod 배치 | 서비스별 노드 분포 기록 | 아래 2.1 |
| 정상 상태 지표 | 서비스별 CPU·메모리, 응답시간 범위 | 노드 단위만 확인(아래 2.2). 서비스별 값·응답시간 미확인 |
| 호스트 여유 자원 | UTM 호스트 CPU·메모리 사용률 | 미확인 |

### 2.1 Pod 배치

| 노드 | Online Boutique | kube-system |
|---|---|---|
| master-1 | cartservice, currencyservice, paymentservice, recommendationservice | local-path-provisioner, svclb-traefik |
| master-2 | frontend, redis-cart | **coredns(유일 replica)**, metrics-server, traefik, svclb-traefik |
| master-3 | adservice, checkoutservice, emailservice, productcatalogservice, shippingservice | svclb-traefik |

배치는 재스케줄 시 바뀐다. 실험 직전에 `kubectl get pods -A -o wide`로 다시 기록한다.

**갱신 (2026-11-17 15:24 UTC, Namespace 이전 직후)**: Online Boutique를 `default`에서 `online-boutique`로 옮겼다(ADR-008 D2, 사람 실행). 위 표는 이전 전 값이다.

| 노드 | Online Boutique (`online-boutique`) | Pod IP |
|---|---|---|
| master-1 | checkoutservice, emailservice, frontend, recommendationservice | 10.42.0.49\~52 |
| master-2 | paymentservice, redis-cart | 10.42.1.47\~48 |
| master-3 | adservice, cartservice, currencyservice, productcatalogservice, shippingservice | 10.42.2.33\~37 |

- kube-system 배치는 이번에 다시 조회하지 않았다.
- Service ClusterIP는 모두 새 값이다(예: frontend `10.43.193.37`, frontend-external `10.43.218.152`, NodePort 30349 유지). 이전 전 실측(ADR-011 등)에 적힌 Pod IP·ClusterIP는 과거 값이다.
- 이전 직전(2026-11-17 04:35 UTC)에는 master-3이 한동안 꺼져 있던 영향으로 Online Boutique Pod가 master-1·2에만 있었다(ADR-003 review-log DR-13).

**Service ClusterIP (2026-11-20, `kubectl get svc -A`, 사람 실행)**

- 정적 할당 구간(`10.43.0.1`\~`10.43.1.0`)에서 쓰는 주소: `10.43.0.1`(default/kubernetes), `10.43.0.10`(kube-system/kube-dns). 나머지 Service(metrics-server, traefik, Online Boutique 12개)는 모두 이 구간 밖의 자동 배정 주소다.
- `10.43.0.50`은 Hub Service용으로 예약한다(ADR-005 D1, ADR-008 D1).
- NodePort 30080은 대시보드 조회 포트용으로 예약한다(ADR-009 D5). NodePort 정적 구간(30000\~30085)에서 쓰는 번호는 아직 없다.
- `frontend-external`은 `LoadBalancer`, ClusterIP `10.43.218.152`, NodePort 30349, EXTERNAL-IP `<pending>`. traefik은 `LoadBalancer`, EXTERNAL-IP는 세 노드 IP, NodePort 31500·30375.

### 2.2 노드 자원 (2026-11-09 15:5x UTC)

| 노드 | `kubectl top` CPU / MEM | `free -m` available | swap 사용 |
|---|---|---|---|
| master-1 | 71m(2%) / 1849Mi(62%) | 1158Mi | 469MB (같은 날 132MB → 469MB 증가) |
| master-2 | 70m(2%) / 1603Mi(54%) | 1295Mi | 0 |
| master-3 | 53m(1%) / 1181Mi(39%) | 2076Mi | 0 |

loadgenerator가 없어 사용자 트래픽이 없는 상태의 값이다.

### 2.3 관측 대상

| 분류 | 이름 | Service 포트 | readinessProbe | requests / limits |
|---|---|---|---|---|
| 앱 | adservice | 9555 | gRPC 9555 | 200m·180Mi / 300m·300Mi |
| 앱 | cartservice | 7070 | gRPC 7070 | 200m·64Mi / 300m·128Mi |
| 앱 | checkoutservice | 5050 | gRPC 5050 | 100m·64Mi / 200m·128Mi |
| 앱 | currencyservice | 7000 | gRPC 7000 | 100m·64Mi / 200m·128Mi |
| 앱 | emailservice | 5000 (컨테이너 8080) | gRPC 8080 | 100m·64Mi / 200m·128Mi |
| 앱 | frontend | 80 (컨테이너 8080), NodePort 30349 | HTTP `/_healthz` 8080 (Cookie 헤더) | 100m·64Mi / 200m·128Mi |
| 앱 | paymentservice | 50051 | gRPC 50051 | 100m·64Mi / 200m·128Mi |
| 앱 | productcatalogservice | 3550 | gRPC 3550 | 100m·64Mi / 200m·128Mi |
| 앱 | recommendationservice | 8080 | gRPC 8080 | 100m·220Mi / 200m·450Mi |
| 앱 | shippingservice | 50051 | gRPC 50051 | 100m·64Mi / 200m·128Mi |
| 의존 구성요소 | redis-cart | 6379 | TCP 6379 | 70m·200Mi / 125m·256Mi |
| 없음 | loadgenerator | — | — | `kubectl get deploy -A`에 없음. 반복 가능한 트래픽 발생 수단은 별도 결정 |

관측 대상 목록(앱 10 + redis-cart)은 ADR에서 확정한다.

## 3. 관찰된 이상·주의사항

| # | 내용 | 상태 |
|---|---|---|
| 1 | metrics-server가 master-1 kubelet 스크랩에서 `401 Unauthorized` (15:37\~15:42 UTC 로그). 이후 `/metrics/resource` 토큰 요청 3노드 200, `kubectl top` 정상, 최근 5분 401 0건 | 해소. 원인 미확인 (VM 일시정지 관련 추정, 미검증) |
| 2 | master-3 Pod 다수와 svclb-traefik의 재시작 시각이 `<invalid> ago`로 표시 (kubectl 실행 노드 기준 미래 시각) | 현재 노드 시각은 일치. 과거 시계 점프 의심, 미검증 |
| 3 | 첫 조회의 master-1 Summary 측정 시각이 2026-10-28로 표시. 재조회 시 정상 갱신(약 6초 간격) | 해소. 원인 미확인 |
| 4 | `svclb-frontend-external` 3개 Pending, `frontend-external` EXTERNAL-IP `<pending>` | traefik의 hostPort 80 점유로 추정, 미검증. 접속은 NodePort 30349 사용 가능. 이전 뒤(2026-11-17)에도 EXTERNAL-IP `<pending>` 그대로 |
| 5 | CoreDNS replica 1개가 master-2에만 있음 | master-2 장애 시 클러스터 DNS 중단. E5 대상 선정 시 고려 |
| 6 | master-2·3이 `--server https://192.168.64.11:6443`(master-1)로 가입 | K3s 문서상 디스크에 etcd 데이터가 있으면 `--server` 등 데이터스토어 인자는 무시됨. 재가입·데이터 복구 시 master-1 주소 의존 여부는 별도 확인 |
| 7 | master-1에서만 swap 사용·증가 | 지연 측정 잡음 가능. 추이 관찰 |
| 8 | 노드 간 hostname 해석 안 됨(`master-2` 이름 해석 실패), SSH 키 미설정 | 운영 편의 문제. 설계 영향 없음 |
| 9 | 2026-11-17 04:26 UTC 무렵 master-3 VM이 꺼져 있었고, 그동안 master-3의 Online Boutique Pod가 다른 노드로 옮겨졌다 | 사람이 VM을 켜지 않은 것. VM 전원 상태를 실험 전 점검 항목에 포함 |
| 10 | `default`에 종료된 `node-debugger-*` Pod 8개가 남아 있었다 | 2026-11-17 사람이 삭제 |

## 4. 실험 절차에 반영할 사항

- 실험 중 UTM 호스트(Mac)가 잠자기에 들어가지 않게 한다. VM 일시정지는 시계와 Heartbeat를 함께 왜곡할 수 있다(3-1\~3 참고).
- 실험 직전 Pod 배치와 노드 자원을 다시 기록한다.

## 5. 원본 출력 (발췌, 정제)

```text
$ kubectl get nodes -o wide
master-1 Ready control-plane,etcd 54d v1.36.4+k3s1 192.168.64.11 Ubuntu 24.04.4 LTS 6.8.0-138-generic (arm64) containerd://2.3.4-k3s1.36
master-2 Ready control-plane,etcd 54d v1.36.4+k3s1 192.168.64.12 Ubuntu 24.04.4 LTS 6.8.0-138-generic (arm64) containerd://2.3.4-k3s1.36
master-3 Ready control-plane,etcd 54d v1.36.4+k3s1 192.168.64.13 Ubuntu 24.04.4 LTS 6.8.0-147-generic (arm64) containerd://2.3.4-k3s1.36

$ kubectl get --raw='/readyz?verbose' | grep etcd
[+]etcd ok
[+]etcd-readiness ok

$ kubectl logs -n kube-system deploy/metrics-server --tail=20   (발췌)
E1109 15:37:17 scraper.go:149] "Failed to scrape node" err="request failed, status: \"401 Unauthorized\"" node="master-1"
...
E1109 15:42:02 scraper.go:149] "Failed to scrape node" err="request failed, status: \"401 Unauthorized\"" node="master-1"

$ curl -sk -H "Authorization: Bearer <metrics-server token>" https://<node>:10250/stats/summary   → 403 / 403 / 403
$ curl -sk -H "Authorization: Bearer <metrics-server token>" https://<node>:10250/metrics/resource → 200 / 200 / 200

$ kubectl top nodes
master-1 71m 2% 1849Mi 62%
master-2 70m 2% 1603Mi 54%
master-3 53m 1% 1181Mi 39%

$ date -u (노드별, 순차 실행)
master-1 15:45:33 / .11 15:45:45 / .12 15:45:52 / .13 15:45:59   (간격은 SSH 비밀번호 입력 시간)
```
