# ADR-001 설계 검토·트러블슈팅 기록

- 기간: 2026-11-08 \~ 2026-11-10
- 대상: [ADR-001](../decisions/ADR-001-observer-architecture.md) D1\~D4 (사람이 내린 초기 결정)
- 범위: 설계 결정의 변경과 근거만 기록한다. 인프라 확인 결과는 [cluster-baseline.md](../baseline/cluster-baseline.md)에 있다.
- 목적: 초기 결정이 무엇 때문에, 어떤 근거로 바뀌었는지 남긴다. 보고서의 결과 분석·한계 서술 근거로 쓴다.
- 표기: "AI 오류"는 AI 검토안에 있던 잘못된 주장이나 과장이다. 사람 검토와 공식 문서로 바로잡았다.

## 1. 초기 결정 (사람, 2026-11-09)

| | 초기 결정 |
|---|---|
| D1 | Hub 1 Deployment / 1 Pod / 1 프로세스. `collector`·`engine`·`api` 패키지 분리. 예상 가능한 실패는 `error`, 임의 `recover()` 금지, 복구 불가 오류는 종료 후 재시작에 맡김. `log/slog` |
| D2 | `cmd/agent`·`cmd/hub` 두 바이너리, 단일 이미지, Manifest `command`로 선택 |
| D3 | Agent → Hub 5초 HTTP POST(JSON). `agent_id`·`boot_id`·`seq`·`agent_time`. Ring Buffer 12개(약 60초), sender 1개 FIFO, Peek 후 200이면 Ack. `(agent_id, boot_id, seq)` 중복 판정 |
| D4 | Hub Guaranteed QoS, not-ready/unreachable NoExecute toleration 30초 |

## 2. 진행 경과

| 날짜 | 단계 | 내용 |
|---|---|---|
| 11-08 | Planning | 요구사항 분석, ADR-001 첫 초안(AI 권장안) |
| 11-09 | 결정 | 사람이 D1\~D4 확정 |
| 11-09 | 1차 검토 (AI) | 결정 간 모순 2, 빠진 전제 4, 운영 위험 3 제시 |
| 11-10 | 2차 검토 (사람) | 1차 검토의 오류·과장 4건 확인 (DR-2, 3, 4, 8) |
| 11-10 | 기준선 확인 (사람 실행) | 설계 전제 확보 ([cluster-baseline.md](../baseline/cluster-baseline.md)) |
| 11-10 | 3차 검토 (사람) | Namespace 정책, DNS·Hub 주소, `--server`, 트래픽 표현, panic 정책, 임시값 표기 (DR-11\~14) |
| 11-10 | 4차 검토 (사람) | panic 판별 기준, 200 응답 의미, 문서 간 정합 (DR-3, DR-1, DR-13) |

## 3. 설계 쟁점별 기록

| ID | 초기 결정 / 주장 | 발견한 문제 | 근거·검증 | 결론 | 반영 위치 |
|---|---|---|---|---|---|
| DR-1 | 200일 때만 Ack | 영구 거부 응답을 받은 배치가 FIFO 맨 앞을 막음 | 동작 분석 | 알려진 입력 오류만 영구 거부. 200은 저장소 Append(신규 또는 중복 확인) 후에만 반환. 413은 분할하지 않고 사전 크기 검사 | ADR-001 D3 |
| DR-2 | (AI 오류) "메모리 저장이면 재전송이 데이터를 복원한다" | Ack된 데이터는 Agent가 지웠으므로 재전송되지 않음 | 사람 검토 | 메모리 저장소의 200은 "현재 프로세스가 수락함"을 뜻함. 내구성은 ADR-007에서 결정하고, ADR-007을 ADR-002보다 먼저 진행 | ADR-001 D3·Consequences, requirements-analysis §5 |
| DR-3 | 임의 `recover()` 금지 | `net/http`가 handler panic을 요청 단위로 복구함 → 정책이 실제 동작과 다름 | Go `net/http` 문서 | 아래 3.1 | ADR-001 D1 |
| DR-4 | (AI 오류) "단일 sender FIFO면 마지막 seq 워터마크로 중복 제거 충분" | 반례: seq 5 전송 timeout → 버퍼 덮어쓰기 → seq 6 성공 → 늦게 처리된 seq 5가 중복으로 버려짐. 저장된 적 없는 배치가 사라짐 | 시나리오 분석 | 중복 판정 = 고유 키 원자적 판정. 상태 전이 순서 = `lastAppliedSeq`. 둘을 분리 | ADR-001 D3 |
| DR-5 | 덮어쓰기 카운터로 유실 집계 | 전송 중 덮어써졌지만 실제로는 성공한 항목 때문에 과대 계산됨 | 동작 분석 | 확정 유실 = Hub가 확인한 seq 공백. 카운터는 원인 추정용 | ADR-001 D3 |
| DR-6 | (AI 제안) liveness 30초 기준 | readiness와 역할이 섞임. 오탐 재시작은 메모리 상태 유실로 이어짐 | 사람 검토 | readiness = 수집 수락 가능 여부. liveness = engine 진행 시각, 넉넉한 임계값 | ADR-001 D1 |
| DR-7 | `agent_time`은 표시용 | 원본 측정 시각을 잃음 | 사람 검토 | `observed_at` / `agent_time` / `recv_time` 모두 저장 | ADR-001 D3 |
| DR-8 | (AI 과장) 분할 시 stale kube-proxy 경로를 확정 사실로 서술 | 격리 방법과 kube-proxy 모드에 따라 동작이 다름 | 사람 검토 | E5-a 전원 정지 / E5-b 네트워크 격리로 분리. 이중 Hub 동작은 실험으로 확인 | ADR-001 Consequences |
| DR-9 | toleration 30초 | 30초는 taint 적용 후 퇴거 대기일 뿐. 장애 조치 시간 90\~120초는 추정값 | 사람 검토 | 실측 전까지 가정으로 표기. 버퍼 용량은 설정값(기본 12)으로 두고 실측 후 재검토. 꺼진 노드의 수집 공백은 버퍼로 메울 수 없음 | ADR-001 D3·D4·Consequences |
| DR-10 | Guaranteed QoS | 측정 근거 없음. 퇴거 면제가 아님. CPU throttling 위험. 대상 Pod 실험 결과에 영향 | 사람 검토 | Burstable로 부하 측정 후 requests = limits. throttling 영향은 실험 항목. PriorityClass 미사용 | ADR-001 D4 |
| DR-11 | (AI 제안) Hub ClusterIP를 환경변수로 고정 | Service가 Pod보다 먼저 있어야 하고, Service 재생성 시 주소가 바뀜 | Kubernetes Service 문서, 사람 검토 | Service DNS 기본 + 대체 경로 후보(환경변수 / `clusterIP` 명시)를 조건과 함께 기록. DNS 원인 실패는 구분해서 기록 | ADR-001 D3 |
| DR-12 | (AI 과장) "master-1 중단 중 다른 노드의 k3s 재시작 금지" | K3s는 디스크에 etcd 데이터가 있으면 `--server` 등 데이터스토어 인자를 무시 | K3s HA 문서 | 재가입·데이터 복구 상황만 별도 확인 | baseline §3, ADR-001 Consequences |
| DR-13 | (AI 과장) "loadgenerator가 없으면 L1/L3 불가" | 다른 트래픽 발생기나 테스트 요청으로도 가능. 능동 Probe 측정에는 필요 없음 | 사람 검토 | "반복 가능한 실제 트래픽 수단 필요"로 표현 | ADR-001, requirements-analysis §4, architecture README |
| DR-14 | (AI 제안) Playbook §7.1을 `default` 기준으로 수정 | 보안·권한 정책 변경을 설계 결정의 부산물로 처리하게 됨 | 사람 검토 | 현황만 기록. 정책 변경은 별도 승인 | architecture README 미결정 항목 |
| DR-15 | "10개 서비스" / "11개 서비스" 혼재 | upstream 문서도 표현이 섞여 있음 | 기준선, upstream README | 앱 10개 + 의존 구성요소 `redis-cart`를 이름과 분류로 관리 | ADR-001 Context, baseline §2.3 |
| DR-16 | 스키마 버전 정책 없음 | 롤링 업데이트 중 Agent/Hub 버전이 공존 | 동작 분석 | 같은 버전 안에서는 필드 추가만 허용. 깨지는 변경은 Hub가 직전 버전을 함께 수용. 배포 순서 Hub → Agent | ADR-001 D3 |
| DR-17 | 수집 실패와 노드 장애를 구분하는 기준 없음 | 기준선 확인 중 metrics-server가 master-1 kubelet에서 일시적으로 401을 받음(이후 해소). 같은 kubelet 경로를 쓰는 Agent도 이런 실패를 겪을 수 있음 | 기준선 기록 | kubelet 조회 실패는 노드 장애가 아니라 수집 실패로 구분한다 | ADR-003·006에서 반영 예정 |

### 3.1 DR-3 panic 정책 변경 과정

| 단계 | 안 | 문제 |
|---|---|---|
| 초기 | 임의 `recover()` 금지 | `net/http`가 이미 요청 단위로 복구함. HTTP 경로에서는 "recover 금지"가 성립하지 않음 |
| 1차 (AI) | middleware에서 recover 후 `os.Exit(2)` | `os.Exit`는 defer를 실행하지 않음. 문제 배치가 미Ack로 재전송되면 Hub 재시작이 반복됨 |
| 2차 (AI) | 요청 panic은 재시도 불가 거부, 임계 구역 panic은 종료 | middleware가 panic 값만 보고 두 경우를 구분할 방법이 없음. 코드 버그를 입력 오류처럼 다뤄 유실을 숨길 수 있음 |
| 최종 (현재 ADR) | 판별을 오류가 나온 위치와 형태로 함. 알려진 입력 오류는 `error` → 영구 거부. 예상하지 못한 요청 panic → 500(재시도), 프로세스 유지, 관측자 오류 표시. 임계 구역 panic → 그 구역의 guard가 fatal 표시 → 종료 절차. 백그라운드 goroutine panic → 프로세스 종료 | 남은 위험: 같은 배치가 반복해서 panic하면 해당 Agent 전송이 정체됨. 유실을 숨기지 않는 대신 정체를 드러내는 쪽을 택함. 자동 격리는 범위 밖 |

## 4. 교훈과 프로세스 개선

- AI 검토안도 검토 대상이다. 1차 검토에 오류·과장이 4건 있었고(DR-2, 3, 4, 8), 이후에도 3건(DR-11, 12, 13)이 사람 검토와 공식 문서로 교정됐다. 주장에는 근거(문서·실측)를 붙이고, 확인하지 않은 내용은 가정으로 표기한다.
- 개수·시간 같은 숫자는 이름 목록과 실측값으로 관리한다.
- 보안·권한 정책 변경은 설계 결정의 부산물로 넣지 않고 따로 승인받는다.

## 5. 남은 불확실성

- 장애 조치 시간, 배치 크기 (버퍼 용량 결정 근거)
- E5-b(네트워크 격리)에서 이중 Hub 동작과 트래픽 경로
- Hub 재시작 후 보존해야 할 데이터 범위 (ADR-007)
- 반복 panic으로 인한 Agent 전송 정체의 실제 빈도와 자동 격리 필요성
