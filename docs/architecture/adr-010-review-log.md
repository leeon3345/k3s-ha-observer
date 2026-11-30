# ADR-010 설계 검토·트러블슈팅 기록

- 기간: 2026-11-10
- 대상: [ADR-010](../decisions/ADR-010-go-build-image.md) D1·D4·D5 검토
- 범위: 컨테이너 이미지 진단, 임시 디버그 컨테이너 수명·권한, 실험 전후 정리 절차
- 목적: Distroless 운영 이미지 사용 시 예상되는 문제와 검토 근거를 기록한다. 장애 실험 절차와 결과 분석의 근거로 활용한다.
- 표기: 이 파일은 검토 경과만 기록하며, ADR 결정이나 승인 상태를 변경하지 않는다.

## 1. 초기 검토 대상

| | 초기안 / 쟁점 |
|---|---|
| D1 | Go 버전이 최신이라는 이유만으로 선택해도 되는가. 안정화된 지원 버전과 패치 버전을 기준으로 정할 필요가 있음 |
| D4 | 운영 이미지에 셸이 없는 Distroless를 쓰면서 어떤 경로로 진단할 것인가. Alpine과 Trivy 조합으로 대체할 수 있는가 |
| D5 | 공개 이미지에서 바이너리·비밀정보·내부 정보가 노출되지 않도록 어떻게 제한할 것인가 |

## 2. 진행 경과

| 날짜 | 단계 | 내용 |
|---|---|---|
| 11-10 | 검토 (사람·AI) | Go 안정 버전, Distroless 디버깅, Alpine·Trivy 대안, 공개 이미지의 정보 보호 검토 |
| 11-10 | 후속 검토 (사람) | 임시 컨테이너 권한·수명, nonroot Pod의 디버그 제약, 공개 디버그 이미지 Pull, TASK-001 진단 범위, Online Boutique 셸 확인 검토 |
| 11-10 | ADR-007 정합 (AI) | 외부 DB 채택(ADR-007)에 맞춰 Secret·TLS 문구 수정, CA 묶음 검증 추가(DR-8) |

## 3. 설계 쟁점별 기록

| ID | 초기 결정 / 주장 | 발견한 문제 | 근거·검증 | 결론 | 반영 위치 |
|---|---|---|---|---|---|
| DR-1 | Distroless는 셸이 없어 컨테이너 내부 진단이 불편함 | 운영 이미지에 셸을 상시 포함하면 불필요한 도구와 노출 면이 늘어남. 모든 장애가 셸 접속으로 해결되는 것도 아님 | Distroless debug 변형과 Kubernetes 임시 디버그 컨테이너 기능 검토 | 로그·최소 진단 정보부터 확인하고, 필요할 때 사람의 kubectl debug --target, 마지막으로 개발 전용 debug 이미지 순으로 사용한다 | ADR-010 D4 검토 |
| DR-2 | AI 계정으로 임시 디버그 컨테이너를 붙일 수 있음 | Playbook §7.2의 AI Diagnose 계정은 실행 계열 권한을 갖지 않음. 임시 컨테이너 추가에는 pods/ephemeralcontainers 하위 리소스 권한도 별도로 필요함 | Kubernetes [Debug Running Pods](https://kubernetes.io/docs/tasks/debug/debug-application/debug-running-pod/) 및 Playbook §7.2 | 이 작업은 사람이 승인된 권한으로 실행한다. AI 계정 권한을 늘리지 않는다 | Playbook §7.2, ADR-010 D4 검토 |
| DR-3 | 임시 디버그 컨테이너 사용 후 제거하면 원래 Pod 상태로 돌아감 | 한 번 추가한 임시 컨테이너는 Pod 정의에서 수정·삭제할 수 없고 Pod와 함께 남음 | Kubernetes [Ephemeral Containers](https://kubernetes.io/docs/concepts/workloads/pods/ephemeral-containers/) | 디버그 작업 뒤 실험을 시작하기 전에 Hub Pod를 교체한다. 교체 전 API 증거·로그를 저장하고 재기동 후 Ready와 Agent 재연결을 확인한다 | ADR-010 D4 검토, 실험 절차 |
| DR-4 | kubectl debug --target은 필요한 디버그 권한을 모두 제공함 | --target은 프로세스 네임스페이스를 겨냥하지만 추가 권한을 자동 부여하지 않음. 전체 Pod가 nonroot이면 디버그 프로필의 일부 capability가 동작하지 않을 수 있고, 런타임 지원도 필요함 | Kubernetes [kubectl debug 참고](https://kubernetes.io/docs/reference/kubectl/generated/kubectl_debug/), Debug Running Pods | 기본은 낮은 권한으로 시도하고, 프로세스가 보이지 않거나 기능이 막히면 권한·런타임 원인을 구분한다. 이를 해결하려고 무조건 더 강한 프로필을 적용하지 않는다 | ADR-010 D4 검토 |
| DR-5 | 공개 저장소의 디버그 이미지를 observer-dev에서만 쓰면 외부에서 가져갈 수 없음 | Namespace는 클러스터 내부 배포 위치를 제한할 뿐 공개 레지스트리 이미지 다운로드를 제한하지 않음. 별도 디버그 이미지도 공개 이미지 Pull 제한에 포함됨 | Docker Hub 공개 저장소 특성과 ADR-010 D5 검토 | 디버그 이미지에도 비밀정보를 넣지 않는다. SHA 태그·digest·캐시로 반복 Pull을 줄이며, observer-dev 전용은 운영상 사용 제한으로 기록한다 | ADR-010 D4·D5 검토 |
| DR-6 | TASK-001 진단 API에 마지막 conntrack 덤프 요약까지 포함 | conntrack 수집 방식과 Agent 권한이 아직 확정되지 않아 구현 시점에 인터페이스를 다시 바꿀 수 있음 | ADR-011의 conntrack 안과 후속 ADR-008 권한 결정이 미승인 | TASK-001에는 버전·Git SHA, 비밀값을 제거한 설정 요약, Hub 연결 상태·마지막 성공 시각, readiness/health 등 기본 정보만 검토한다. conntrack 요약은 관련 ADR 승인 후 별도 Task에서 정한다 | TASK-001 초안, ADR-008·011 후속 |
| DR-7 | Online Boutique 컨테이너 셸은 당연히 사용할 수 있음 | 이미지에 셸이 없거나 사람의 exec 권한이 없으면 sh 기반 E1/E2 절차가 실패할 수 있음. 실패 원인은 구분해야 함 | 기준선에서 사람이 실행할 확인: kubectl exec -n default deploy/frontend -- sh -c 'echo ok' | 결과와 실패 원인을 baseline에 기록하고 E1·E2 주입 방법 선택에 참고한다. 셸이 없어도 Pod 삭제 등 대체 방법이 가능하므로 실험 불가로 단정하지 않는다 | cluster-baseline.md 갱신 권고 |
| DR-8 | 이미지·배포에 Secret이 없고, Kubernetes API 외에는 시스템 CA가 필요 없음 | ADR-007이 외부 관리형 PostgreSQL을 채택해 DB 자격 증명 Secret과 `sslmode=verify-full` TLS(시스템 CA)가 생김. 두 ADR을 함께 승인하면 문구가 서로 모순 | ADR-007 Security, distroless base README(`static`에 `ca-certificates` 포함) | Secret 문구를 이미지 Pull 범위로 좁히고 DB Secret은 ADR-007을 따름. TLS 메모에 외부 DB 항목 추가. Verification에 `/etc/ssl/certs/ca-certificates.crt` 확인 추가 | ADR-010 TLS 메모, Security, Verification |

## 4. 교훈과 프로세스 개선

- 셸 유무와 임시 컨테이너 기능은 실제 실행 환경에서 사람의 권한으로 확인한다. 권한 오류와 이미지에 셸이 없는 상황을 구별한다.
- 운영 진단, 개발 디버깅, 장애 주입을 구분한다. 디버그 컨테이너는 E1\~E5 주입이나 증거 수집 경로로 쓰지 않는다.
- Hub Pod 교체는 메모리 상태 유실과 수집 중단을 일으킬 수 있으므로, 증거 저장·재기동·Ready 확인 순서를 지킨다.
- Trivy는 알려진 취약점과 탐지 가능한 시크릿을 찾는 보조 도구다. 이미지에 비밀정보가 없다는 보증이나 셸을 포함한 이미지의 위험 상쇄 수단으로 취급하지 않는다.

## 5. 남은 불확실성

- 클러스터 컨테이너 런타임이 kubectl debug --target 프로세스 타기팅을 지원하는지
- 전체 Pod nonroot 제약 아래 실제로 필요한 프로세스·파일 정보를 어느 범위까지 볼 수 있는지
- Online Boutique 각 이미지의 셸 사용 가능 여부와 E1·E2에서 선택할 구체적인 주입 절차
- ADR-008·011 승인 후 conntrack 요약을 Agent 진단 데이터에 어떤 형태로 노출할지
