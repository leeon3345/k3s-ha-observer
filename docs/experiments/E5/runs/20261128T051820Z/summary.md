# 실험 결과 — e5-node

- 시작: 2026-11-28T05:18:20Z UTC
- 회차 수: 0 (반복 1)
- 시각은 모두 UTC. 탐지 지연 = Hub `opened_at` − 주입 직전 시각(Mac 시계), 복구 지연 = `closed_at` − 복구 조치 직전 시각.
- 오탐 판정 창: 주입 − 60s \~ 복구 + 120s. 대상과 무관한 장애만 "오탐 후보", 대상 서비스·의존 구간 표시는 "연관 표시".
- 오탐 후보는 후보일 뿐이다. 판정은 사람이 한다.

## 결과 표

| 회차 | 변형 | 주입 시각 | 탐지 시각(opened_at) | 탐지 지연 | 심각도·원인·근거 | 복구 조치 시각 | 복구 탐지 시각 | 복구 지연 | 오탐 후보 | 미탐 여부 |
|---|---|---|---|---|---|---|---|---|---|---|

## 탐지 지연 집계 (회차 사이 최소·평균·최대)

| 변형 | 회차 | 탐지 지연 최소 | 평균 | 최대 | 확정 지연 평균 | 복구 지연 평균 | 미탐·미확정 | 오탐 후보 합계 |
|---|---|---|---|---|---|---|---|---|

## 회차별 상세

## 사용한 명령어 (실제 실행 전문, IP는 `<ip>`, 노드는 이름으로 표기)

```text
2026-11-28T05:18:20.923Z $ kubectl --request-timeout=30s -n observer-system get pods -l app.kubernetes.io/component=hub -o 'jsonpath={.items[*].spec.nodeName}'
2026-11-28T05:18:21.207Z $ kubectl --request-timeout=30s -n kube-system get pods -l k8s-app=kube-dns -o 'jsonpath={.items[*].spec.nodeName}'
2026-11-28T05:18:21.328Z $ kubectl --request-timeout=30s config view --minify -o 'jsonpath={.clusters[0].cluster.server}'
2026-11-28T05:18:21.474Z $ kubectl --request-timeout=30s get ns online-boutique -o name
2026-11-28T05:18:21.582Z $ GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)
2026-11-28T05:18:21.784Z $ ssh master-1 -- 'date -u +%s.%N'
2026-11-28T05:18:21.886Z $ ssh master-2 -- 'date -u +%s.%N'
2026-11-28T05:18:21.987Z $ ssh master-3 -- 'date -u +%s.%N'
2026-11-28T05:18:22.283Z $ curl -s -o /dev/null -m 6 -w '%{http_code}' http://<ip>:30349/
2026-11-28T05:18:22.413Z $ ssh master-1 -- 'sudo -n true 2>/dev/null || { echo NO_SUDO; exit 0; }
ps -eo stat=,pid=,comm= | awk '\''$1 ~ /^T/ { print "STOPPED:" $3 "[" $2 "]" }'\''
for cid in $(sudo -n k3s crictl ps -q --label io.kubernetes.pod.namespace=online-boutique 2>/dev/null); do
  pid=$(sudo -n k3s crictl inspect --output go-template --template '\''{{.info.pid}}'\'' "$cid" 2>/dev/null)
  [ -n "$pid" ] || continue
  name=$(sudo -n k3s crictl inspect --output go-template --template '\''{{index .status.labels "io.kubernetes.pod.name"}}'\'' "$cid" 2>/dev/null)
  sudo -n nsenter -t "$pid" -n tc qdisc show dev eth0 2>/dev/null | grep -q netem && echo "NETEM:${name:-$cid}"
  sudo -n nsenter -t "$pid" -n iptables-save 2>/dev/null | grep -q k3s-exp && echo "IPTABLES:${name:-$cid}"
done
sudo -n iptables-save 2>/dev/null | grep -q k3s-exp && echo "IPTABLES:node"
echo DONE'
2026-11-28T05:18:23.936Z $ ssh master-2 -- <the same residue check script as above>
2026-11-28T05:18:24.761Z $ ssh master-3 -- <the same residue check script as above>
2026-11-28T05:18:26.477Z $ kubectl --request-timeout=30s -n online-boutique get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
2026-11-28T05:18:26.612Z $ kubectl --request-timeout=30s -n online-boutique get networkpolicy -o name
```

## 파일

- `events.jsonl`: 모든 이벤트(UTC ms)
- `incident-trace.jsonl`: 1초 간격 /incidents 관찰에서 변화가 있던 기록
- `snapshots/`: 0개 ()

