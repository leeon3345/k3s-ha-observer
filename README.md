# k3s-ha-observer

**애플리케이션 코드를 고치지 않고 밖에서 관측하는 분산 모니터링 · 장애 판정 프레임워크**
3노드 K3s HA 클러스터(embedded etcd) 위의 Online Boutique 11개 서비스를 대상으로, 수집 · 판정 · 저장 · 표시를 Go로 직접 구현했다. Prometheus · Grafana는 쓰지 않았다.

> 분산처리 프로그래밍 과제 02 · 단국대학교 컴퓨터공학과 32203345 이온

| 항목 | 내용 |
|---|---|
| 대상 | K3s HA 3노드(master-1\~3, ARM64 · UTM VM) 위 Online Boutique 11개 서비스 (애플리케이션 소스코드 무수정) |
| 검증 | 총 25회 실측: E0 기준선 1 · E1\~E5 21 · E1-b 1 · E3 대조군 2 — **E1\~E5 미탐 0건** |
| 탐지 지연 | Probe · Heartbeat 기반 장애 8.1\~16.6초, kubelet 기반 CPU 과부하 평균 58.0초 |
| 보너스 | 서비스 토폴로지 Level 1 · 2 · 3 모두 구현 (10분 무활동 → idle 전환, 예상 대비 +23초) |

## 산출물 바로가기

| 문서 | 경로 |
|---|---|
| 최종 보고서 | [docs/report/k3s-ha-observer-report.pdf](docs/report/k3s-ha-observer-report.pdf) |
| 보너스 증빙 | [docs/report/k3s-ha-observer-bonus.pdf](docs/report/k3s-ha-observer-bonus.pdf) |
| 실험 기록 색인 | [docs/experiments/INDEX.md](docs/experiments/INDEX.md) |
| 시연 영상 | [YouTube](https://youtu.be/IWsuXQBAf6I) · 구간별 실험 회차는 [아래 표](#시연-영상-구간별-실험-회차) |

---

## 1. 화면

| 장애 탐지 (E5 노드 정지) | 호출 실패 구간 표시 (E4, 보너스 L2) |
|---|---|
| ![E5 탐지](docs/experiments/E5/screens/E5-r1-detected.png) | ![E4 L2](docs/experiments/E4/screens/E4-bonus-l2-red-dashed.png) |
| **정상 기준선 (E0, 30분 · 장애 0건)** | **장애 상세 · 판정 근거 (E1 복구)** |
| ![E0](docs/experiments/E0/screens/E0-baseline-dashboard.png) | ![E1 복구](docs/experiments/E1/screens/E1-r1-recovered-drawer.png) |

### 시연 영상 구간별 실험 회차

영상 자막에는 회차를 넣지 않았다. 각 구간이 어느 실험 기록에서 나온 화면인지는 아래와 같다. 시각은 UTC이고 구간 경계는 대략값이다.

| 영상 구간 | 내용 | 회차 (주입 시각) | 기록 |
|---|---|---|---|
| 0:00\~0:06 | 소개 · 노드 3개 · Pod 목록 | — | — |
| 0:07\~0:58 | E2-a 서비스 중지 (currencyservice) | scale 0 1회차 (11-28 04:03:02Z), Pod 삭제 1회차 (11-28 04:08:28Z) | [E2-a/runs/20261128T040256Z](docs/experiments/E2-a/runs/20261128T040256Z/summary.md) |
| 1:01\~1:17 | E2-b 프로세스 먹통 (SIGSTOP) | 1회차 (11-28 04:34:58Z) | [E2-b/runs/20261128T043450Z](docs/experiments/E2-b/runs/20261128T043450Z/summary.md) |
| 1:19\~2:22 | E3 통신 지연 180ms + 대조군 20ms | 180ms 1회차 (11-28 04:44:19Z), 대조군 1회차 (11-28 04:49:32Z) | [E3/runs/20261128T044411Z](docs/experiments/E3/runs/20261128T044411Z/summary.md) |
| 2:23\~2:47 | E4 통신 차단 (iptables) | 1회차 (11-28 05:09:36Z) | [E4/runs/20261128T050929Z](docs/experiments/E4/runs/20261128T050929Z/summary.md) |
| 2:48\~3:29 | E5 노드 정지 (master-1) | **시연용으로 다시 촬영한 별도 회차.** 보고서의 3회 통계에는 넣지 않았다 | — |
| 3:30\~3:57 | E1 CPU 과부하 (recommendationservice) | 1회차 기록 (11-28 03:32:11Z), 대시보드는 2회차 (11-28 03:41:30Z) | [E1/runs](docs/experiments/E1/runs/) |
| 3:58\~4:33 | 보너스 L2 · E4 NetworkPolicy 교차 검증 (빨간 점선 Edge) | 11-29 03:52\~03:54Z | [E4/runs/20261129T035400Z-netpol](docs/experiments/E4/runs/20261129T035400Z-netpol/summary.md) |
| 4:34\~4:38 | 보너스 L1 · L3 (트래픽 on/off 토폴로지, idle 전환 감시) | 마지막 활동 03:00:50Z → idle 03:11:14Z (11-29) | [AC10/runs/20261129T030012Z](docs/experiments/AC10/runs/20261129T030012Z/summary.md) |

## 2. 무엇을 하는가

**① 수집** — 노드마다 DaemonSet 2종이 자동으로 배치된다. 대상 Pod에는 아무것도 넣지 않는다(사이드카 · 라이브러리 없음).

| 수집기 | 방식 | 얻는 것 |
|---|---|---|
| Agent | 노드 `/proc` 읽기 | 노드 CPU · 메모리 |
| Agent | kubelet 통계 API | Pod · 컨테이너 CPU · 메모리, CPU 압력(PSI), 노드 디스크 · 네트워크 |
| Agent | TCP · HTTP · gRPC 직접 호출, 5초 주기 | 서비스 가용성 · 응답 시간 (헬스 + frontend 홈 업무 호출) |
| Agent | Heartbeat, 5초 주기 | 노드 생존 |
| conntrack 수집기 | 커널 연결 추적 테이블, 10초 주기 | 서비스 간 실제 호출 관계(Edge) |

**② 전송** — 5초 배치를 HTTP/JSON으로 Hub에 보낸다. Pod 토큰으로 인증하고, Hub는 고정 ClusterIP라 CoreDNS를 거치지 않는다.

**③ 판정** — Hub의 탐지 엔진이 1초마다 판정한다.
- 서비스 장애: 노드 3곳의 Probe 중 **2곳 이상**이 실패해야 장애로 본다. 한 노드의 문제를 서비스 장애로 오판하지 않기 위해서다.
- 노드 장애: Heartbeat가 10초 끊기면 의심, 15초면 도달 불가.
- 같은 장애는 한 번만 열고, 발생 근거와 복구 근거 값을 따로 기록한다.

**④ 저장** — 메트릭 · Probe 결과는 Hub 메모리에 최근 15분만 둔다. 장애 · 상태 전이 · 관측자 이벤트는 외부 PostgreSQL(Supabase, TLS 검증)에 비동기로 저장해서, Hub가 재시작돼도 이력이 남는다(최근 1,000건). **메트릭은 DB에 저장하지 않는다.** 즉 최근 15분 메트릭의 보관 · 조회는 되지만, Hub 재시작 후 메트릭 이력 복원은 구현하지 않았다.

**⑤ 표시** — 원스크린 대시보드(NodePort 30080, 읽기 토큰). 5초마다 갱신되고, 서비스 · 노드 상태, 장애 목록과 판정 근거, 서비스 토폴로지를 보여 준다.

## 3. 아키텍처

![기술 아키텍처](docs/architecture/architecture-tech.png)

| 구성요소 | 배치 | 권한 |
|---|---|---|
| Hub (수신 · 메모리 저장 · 탐지 · 조회 API/UI) | Deployment 1개, master-3 선호, 노드 장애 시 30초 후 재배치 | `observer-system` · PSA `restricted` · Pod · Service · Node 목록 조회 + 토큰 검증만 |
| Agent | DaemonSet (노드마다 1개) | `observer-system` · PSA `restricted` · kubelet 통계 조회만 |
| conntrack 수집기 | DaemonSet (노드마다 1개) | `observer-net` · PSA `privileged` · hostNetwork + `NET_ADMIN`, K8s API 권한 없음 |
| PostgreSQL | 클러스터 밖 (Supabase) | Hub만 접속, TLS verify-full |

특권이 필요한 수집기만 별도 Namespace로 떼어 내서, 나머지 관측 구성요소는 일반 권한으로 돈다. Hub 수신 포트는 NetworkPolicy로 Agent · 수집기만 들어오게 막았다.

## 4. 설계에서 부딪힌 문제와 해결

구현과 실험 중에 실제로 겪은 문제들이다. 결정 과정 전체는 [docs/decisions/](docs/decisions/)의 ADR과 [docs/tasks/](docs/tasks/)에 있다.

### 판정

| 문제 | 해결 | 결과 |
|---|---|---|
| 한 노드에서 Probe가 실패했다고 장애로 단정하면, 그 노드 자체의 네트워크 · 부하 문제를 서비스 장애로 오판한다 | 3노드 Agent가 각자 Probe하고 **2곳 이상 실패**해야 장애로 판정 | E1\~E5 21회 미탐 0, E0 30분 오탐 0 |
| 프로세스가 멈춰도(SIGSTOP) PID는 살아 있고 Pod도 Running이라, 프로세스 · Pod 상태로는 장애가 안 보인다 | 헬스 · 업무 호출의 **응답 시간 초과**로 판정하고, 연결 거부(서비스 중지)와 다른 원인으로 구분 | 평균 9.6초 탐지, kubelet liveness 재시작(\~38초)보다 3.5배 이상 빠름 |
| kubelet 통계는 15\~20초마다만 갱신돼서, 같은 값이 여러 번 들어오면 "연속 3샘플" 조건이 금방 채워진다 | 새로 갱신된 샘플만 인정한 뒤 연속 3샘플 적용 | 오탐 없이 탐지. 대신 CPU 과부하 탐지가 평균 58.0초로 느림 (정확도를 위해 지연 감수) |
| 첫 정상 응답에 바로 복구로 닫으면, 불안정한 서비스에서 장애가 열렸다 닫혔다를 반복한다 | 1분 오류율이 10% 아래로 내려갈 때까지 WARN으로 유지 | 재발 진동 없음. 대신 서비스 중지 복구 확정이 45\~77초 |
| 장애가 복구되면 판정 근거가 복구 근거로 덮여서, 종료된 장애에서 "처음에 왜 장애로 봤는지"가 사라졌다 (API 응답에서 발견) | 장애가 열릴 때의 근거는 고정하고, 복구 근거는 별도 필드로 분리. 같은 지점 결과 중복도 제거 | 장애 상세에 발생 근거 · 복구 근거를 나눠 표시 |

### 수집 · 전송 · 시각

| 문제 | 해결 | 결과 |
|---|---|---|
| Hub나 네트워크가 잠깐 끊기면 Agent가 버퍼에 쌓았다가 다시 보내는데, 같은 배치가 두 번 들어오거나 늦게 온 옛 값이 현재 상태를 뒤집을 수 있다 | (Agent, 부팅, 순번) 키로 중복 배치 차단. 5초 넘게 늦게 온 배치는 기록만 하고 실시간 판정에서는 제외 | 재전송해도 중복 계산 · 상태 역행 없음 |
| Mac 슬립 · VM 재시작 때 노드 시계가 어긋나서, 노드 시각으로 판단하면 Heartbeat · 지연이 틀어진다 | Heartbeat는 **Hub 수신 시각**, Probe 지연은 단조 시계(monotonic)로 측정 | E5 재기동 직후 노드 시계가 +8.3\~53.7초 튀었지만, Heartbeat 판정은 Hub 시계를 따름 |
| Agent와 Hub의 전송 크기 한도가 따로 설정돼서, Agent는 줄여 보냈다고 보는데 Hub는 너무 크다며 버렸다 (통합 단계에서 발견) | 두 쪽이 같은 설정값을 읽도록 통일 | 크기 초과로 버려지는 배치 없음 |
| 서비스 호출 관계를 정적 목록으로 적으면 바뀔 때마다 손으로 고쳐야 한다 | 커널 conntrack으로 실제 연결을 관찰해서 Edge를 자동 발견, 10분 무활동이면 idle | 정적 목록 0, idle 전환 예상 대비 +23초 |

### 저장 · 권한 · 실험

| 문제 | 해결 | 결과 |
|---|---|---|
| Hub는 1개라 재시작하면 메모리의 장애 이력이 사라진다 | 장애 · 상태 전이 · 이벤트만 외부 DB에 비동기 저장, 재시작 시 복원 | 이력 유지. 메트릭 영속화는 범위 밖 (한계 참고) |
| conntrack을 읽으려면 특권(hostNetwork · `NET_ADMIN`)이 필요한데, 관측기 전체를 특권으로 돌리면 위험하다 | 수집기만 별도 Namespace(`privileged`)로 분리하고 K8s API 권한은 주지 않음. 나머지는 `restricted` | 특권 범위를 수집기 하나로 한정 |
| 수집기는 hostNetwork라 NetworkPolicy의 Pod 선택이 안 먹어서, Hub 수신 포트를 열어 줄 방법이 없었다 | 노드별 출발 주소 6개만 IP 대역 규칙으로 허용. Agent 토큰으로 수집기 경로를 부르면 403이 나는지까지 검증 | 수신 포트는 Agent · 수집기만 접근 |
| 통신 차단(E4)을 NetworkPolicy로 걸면 이미 맺어진 gRPC 연결이 안 끊겨서 Pod 재시작이 필요하고, 그 재시작이 별도 장애로 섞인다 | frontend Pod 네트워크 안에서 `iptables DROP`으로 기존 연결까지 즉시 차단 | 대상은 UP, 호출자만 WARN으로 분리 판정 (평균 13.2초). NetworkPolicy 방식으로 교차 검증 |
| CPU 부하를 디버그 컨테이너에서 주면 대상 컨테이너의 CPU가 오르지 않는다 | 대상 컨테이너 안에서 직접 부하 실행 (`kubectl exec`) | 컨테이너 CPU 한도(200m) 포화 재현 |

## 5. 장애 실험 결과

장애 주입과 복구는 사람이 스크립트로 실행했다. 시각과 판정은 Hub 조회 API와 실험 로그(`commands.log`, `events.jsonl`)에서 뽑았다.

| 실험 | 시나리오 (횟수) | 탐지 평균 (최소\~최대) | 복구 평균 | 오탐 / 미탐 |
|---|---|---|---|---|
| E0 | 정상 트래픽 30분 기준선 (1) | — | — | 0건/h / — |
| E1 | CPU 과부하 · recommendationservice (3) | 58.0s (55.5\~61.5) | 35.6s | 0 / 0 |
| E1-b | 요청 폭주 · 동시 60개 × 60초 (1) | 지연 15s · CPU 60s | — | — / 0 |
| E2-a | 서비스 중지 · scale 0 (3) | 12.8s (11.4\~13.6) | 68.9s | 0 / 0 |
| E2-a | 서비스 중지 · Pod 삭제 (3) | 8.1s (7.9\~8.2) | 36.7s | 0 / 0 |
| E2-b | 프로세스 먹통 · SIGSTOP (3) | 9.6s (8.8\~10.3) | 자동 55s | 0 / 0 |
| E3 | 통신 지연 180ms (3) + 대조군 20ms (2) | 9.7s (9.3\~10.6) | 4.9s | 0 / 0 |
| E4 | 통신 차단 frontend → productcatalog (3) | 13.2s (12.4\~14.6) | 6.7s | 0 / 0 |
| E5 | 노드 정지 · master-1 VM (3) | 14.1s (12.7\~16.6) | 44.9s | 실질 0 / 0 |

- 탐지 지연은 장애가 처음 열린 시각(`opened_at`) 기준이다. 확정 시각 기준으로는 E2-a scale 0이 14.4초, E2-b가 10.6초다. E5는 열린 시각이 곧 도달 불가 확정이다.
- Probe 계열 탐지(8.1\~14.6초)는 5초 주기 × 2회 연속 실패 + 1초 판정(이론 최악 13\~14초)과 맞는다.
- E5 동안 etcd는 2/3 쿼럼을 유지했다.
- E1-b는 응답 지연(15초)과 CPU 과부하(60초) 탐지까지 확인한 실험이다. 요청 1,601건이 모두 성공(2xx)해서 **요청 드롭은 재현되지 않았고**, 별도 오탐 측정 창도 두지 않았다. 요청 실패 탐지는 E2-a(연결 거부 · 오류율)와 E4(호출 실패)로 검증했다.
- 오탐은 E0 정상 30분 1회와 E3 대조군 2회로 측정했다. 장시간 오탐률을 말하기에는 측정 범위가 좁다.
- 회차별 시각, 원본 로그, 스크린샷은 [docs/experiments/INDEX.md](docs/experiments/INDEX.md)에서 실험별 폴더로 이어진다. 분석 전체는 보고서 6\~7장에 있다.

## 6. 보너스: 서비스 토폴로지

| 단계 | 구현 | 근거 |
|---|---|---|
| L1 서비스 통신 그래프 | 구현함 | conntrack으로 발견한 Edge로 서비스 그래프 자동 생성 |
| L2 Edge 품질 · 장애 표시 | 구현함 | 연결 수에 따른 굵기, 실패 · 차단 구간은 빨간 점선 (E4). Edge 라벨의 RTT는 실제 호출별 RTT가 아니라 **호출자 노드 Agent의 Probe RTT(p95)**다 (앱 무수정 원칙상 요청 단위 측정 불가) |
| L3 자동 발견 · 동적 갱신 | 구현함 | 트래픽을 끄고 12분 감시 → 마지막 활동 10분 뒤 `active → idle` 전환, 예상 대비 +23초 |

토폴로지(L1\~L3)를 만드는 코드에는 서비스 이름 목록이나 호출 그래프가 없다. conntrack 연결과 K8s Pod·Service 주소만으로 Edge를 만든다. 서비스 이름이 코드에 들어간 곳은 기본 탐지 쪽뿐이다. 업무 호출 대상 `frontend`, 홈 화면 의존 서비스 5개(장애 원인 후보 안내용), 토폴로지 화면의 루트 배치 힌트가 그것이다.

자세한 내용은 [보너스 증빙 PDF](docs/report/k3s-ha-observer-bonus.pdf)와 [AC10 기록](docs/experiments/AC10/runs/20261129T030012Z/summary.md)에 있다.

## 7. 실행 방법

실행 환경은 Mac(Apple Silicon) 위 UTM VM 3대다. 클러스터는 아래 명령으로 손으로 만들었고, IaC 도구(Terraform 등)는 쓰지 않았다.

### 0. 실행 환경

| 항목 | 값 |
|---|---|
| VM | UTM VM 3대 (master-1\~3), Ubuntu 24.04 LTS arm64, vCPU 3 · 메모리 약 3GB |
| 커널 기능 | cgroup v2, `nf_conntrack` · `nf_conntrack_netlink`, `sch_netem`(E3용) |
| K3s | v1.36.4+k3s1, 3노드 모두 control-plane + etcd (embedded etcd) |
| 빌드 머신 | Mac: Docker(`docker login`), Go 1.27, `kubectl` |
| 외부 DB | PostgreSQL (Supabase). 선택 사항: 없으면 Hub는 뜨지만 장애 이력이 재시작 후 남지 않는다 |

### 1. K3s HA 클러스터 만들기

```bash
# master-1: 첫 서버 (etcd 클러스터 시작)
curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION=v1.36.4+k3s1 sh -s - server --cluster-init --secrets-encryption
sudo cat /var/lib/rancher/k3s/server/token        # 조인 토큰 (저장소에 넣지 않는다)

# master-2, master-3: 같은 클러스터에 서버로 참여
curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION=v1.36.4+k3s1 K3S_TOKEN=<join-token> \
  sh -s - server --server https://<master-1-ip>:6443 --secrets-encryption

sudo k3s kubectl get nodes                        # 3개 모두 Ready, control-plane,etcd
```

노드에서 `kubectl`을 `sudo k3s kubectl`로 쓰면 아래 스크립트 앞에 `KUBECTL="sudo k3s kubectl"`을 붙인다.

### 2. 관측 대상 배포 (Online Boutique, 애플리케이션 소스코드 무수정)

노드가 ARM64라서 Arm이 공개한 멀티 아키텍처 포크를 **그대로** arm64로 빌드해 썼다. 이 레포에서는 Online Boutique 코드를 하나도 고치지 않았다.

```bash
# 소스: Arm 포크의 arm-multiarch-baseline 브랜치, 커밋 b0a1be9
git clone -b arm-multiarch-baseline https://github.com/ArmDeveloperEcosystem/microservices-demo.git
cd microservices-demo && git checkout b0a1be9
skaffold build --platform=linux/arm64 --default-repo=docker.io/<user>   # 빌드 · 레지스트리 업로드

# 배포: 실제 클러스터에서 추출한 매니페스트 (이미 빌드된 이미지를 쓰면 위 빌드는 건너뛴다)
kubectl create namespace online-boutique
kubectl -n online-boutique apply -f deploy/online-boutique/online-boutique-arm64-b0a1be9-r1.yaml
kubectl -n online-boutique get pods               # 11개 서비스 Running
```

| 확인 항목 | 결과 |
|---|---|
| 배포 매니페스트 | [deploy/online-boutique/online-boutique-arm64-b0a1be9-r1.yaml](deploy/online-boutique/online-boutique-arm64-b0a1be9-r1.yaml): 2026-12-01 클러스터에서 추출, 클러스터가 붙인 값(uid · status · clusterIP 등)만 제거. frontend는 NodePort 30349로 노출 |
| 배포된 이미지 | `docker.io/leeon3345/<service>:arm64-b0a1be9-r1` 10개 + `redis:alpine`(digest 고정) |
| 이미지 빌드 출처 | 이미지 provenance의 `vcs.source` = `ArmDeveloperEcosystem/microservices-demo`, `vcs.revision` = `b0a1be98cd47…` |
| 포크와 Google upstream의 차이 | 포크는 upstream 커밋 `c9857ee` 위에 Arm이 멀티 아키텍처용 Dockerfile(6개 서비스) · 매니페스트 이미지 경로 · 배포하지 않는 shoppingassistantservice · 워크숍 스크립트를 바꾼 것이다. **배포한 10개 서비스의 애플리케이션 소스는 upstream과 같다** (`git diff c9857ee b0a1be9 -- src/`) |

확인 명령: `docker buildx imagetools inspect docker.io/leeon3345/frontend:arm64-b0a1be9-r1 --format '{{json .Provenance}}'`

### 3. 관측기 테스트 · 빌드 · 배포

```bash
go test ./... && go vet ./...              # 단위 테스트 · 정적 검사

scripts/build-push.sh --write-manifests    # (코드를 바꿨을 때만) 이미지 빌드 → Docker Hub → deploy/ digest 갱신

kubectl apply -f deploy/00-namespace.yaml  # Namespace · PSA
scripts/create-secrets.sh                  # DB 접속 정보 · 대시보드 읽기 토큰 (값은 화면 입력, 파일에 안 남음)
scripts/apply.sh                           # 충돌 검사 → 서버 dry-run → 적용 (--dry-run 가능)
scripts/verify.sh                          # PSA · RBAC · NetworkPolicy · 수집기 경로 확인
```

`deploy/` 매니페스트에는 이미 게시된 이미지(linux/arm64, distroless)가 digest로 고정돼 있어서, 코드를 그대로 쓰면 빌드 없이 바로 적용하면 된다.

대시보드: `http://<node-ip>:30080` → 읽기 토큰으로 로그인. 아무 노드 IP로나 열린다.
되돌리기와 매니페스트 적용 순서는 [deploy/README.md](deploy/README.md)에 있다.

### 4. 장애 실험 재현

```bash
read -rs HUB_TOKEN && export HUB_TOKEN     # 토큰은 환경변수로만
scripts/exp/e1-cpu.sh --dry-run            # 실행할 명령만 출력
scripts/exp/e1-cpu.sh                      # 3회 실행, 결과는 docs/experiments/E1/runs/<UTC>/
scripts/exp/run-all.sh --dry-run           # E0 → E1 → E2-a → E2-b → E3 → E4 → E5
```

노드 SSH · `sudo -n` · UTM 설정 등 준비 사항은 [scripts/exp/README.md](scripts/exp/README.md)에 있다.

## 8. 한계

- **Hub가 1개**라 Hub 노드가 죽으면 재배치될 때까지 수집 공백이 생긴다 (Hub 노드 정지 실험 E5-H는 측정하지 않음).
- 메트릭 · Probe 결과는 DB에 저장하지 않는다. 최근 15분 보관 · 조회는 되지만 Hub 재시작 후 메트릭 이력은 복원되지 않는다. 지연 기준선도 학습이 아니라 고정값이다.
- 토폴로지 Edge의 RTT는 Probe 값을 공유한다. 서비스 간 실제 요청 RTT는 재지 않는다.
- 요청 폭주(E1-b)에서 요청 드롭은 재현하지 못했다(1,601건 모두 성공). 정상 기준선(E0)도 30분 1회뿐이다.
- CPU 과부하 탐지가 kubelet 갱신 주기 때문에 1분 가까이 걸린다.
- 클러스터 내부 Agent → Hub 전송은 평문 HTTP다 (NetworkPolicy + Pod 토큰만 적용).
- Hub는 시작할 때 한 번만 DB에서 이력을 복원한다. 그 순간 DB가 닿지 않으면 빈 상태로 시작한다(데이터는 DB에 남음). 실측 중 Supabase pooler 연결이 가끔 끊겼지만 1\~2초 안에 재연결됐고, 실패한 쓰기는 재시도돼서 버려진 이벤트는 없었다.

전체 목록과 개선 방향은 보고서 8장에 있다.

## 9. 디렉터리

```text
cmd/
  agent/            Agent 진입점 (`--mode=conntrack`이면 conntrack 수집기로 동작)
  hub/              Hub 진입점
internal/           수집(metrics, probe, conntrack) · 수신 · 저장(store, persist) · 탐지(engine) · 조회(api) · 토폴로지
deploy/             관측기 배포 매니페스트 00~60, 실험용(experiments/), 관측 대상(online-boutique/)
scripts/            빌드 · 배포 · 검증 스크립트, 장애 실험(exp/)
docs/
  report/           최종 보고서 · 보너스 증빙 (PDF · HTML · MD)
  experiments/      E0~E5 · AC10 실험 기록 · 스크린샷 · 절차서
  decisions/        ADR-001~011 설계 결정
  architecture/     아키텍처 그림 · 요구사항 분석 · ADR 검토 기록
  baseline/         클러스터 기준선
```

## 10. 설계 문서

| ADR | 주제 |
|---|---|
| [001](docs/decisions/ADR-001-observer-architecture.md) | 전체 구조 (Hub + Agent, 단일 이미지) |
| [002](docs/decisions/ADR-002-probe-strategy.md) | Probe 전략 |
| [003](docs/decisions/ADR-003-metrics-collection-path.md) | 메트릭 수집 경로 |
| [004](docs/decisions/ADR-004-k8s-api-access.md) | Kubernetes API 접근 |
| [005](docs/decisions/ADR-005-heartbeat-node-failure.md) | Heartbeat · 노드 장애 |
| [006](docs/decisions/ADR-006-detection-engine.md) | 탐지 엔진 |
| [007](docs/decisions/ADR-007-storage-durability.md) | 저장 · 영속성 |
| [008](docs/decisions/ADR-008-permissions-isolation.md) | 권한 · 격리 |
| [009](docs/decisions/ADR-009-dashboard.md) | 대시보드 |
| [010](docs/decisions/ADR-010-go-build-image.md) | Go 빌드 · 이미지 |
| [011](docs/decisions/ADR-011-observed-communication.md) | 실제 통신 관측 (conntrack) |

라이선스: [LICENSE](LICENSE)
