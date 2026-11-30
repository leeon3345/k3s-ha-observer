# Observer Self-Overhead & Throughput Measurement (E0 Steady State)

- **측정 시각**: `2026-11-30T16:56:46Z ~ 17:01Z` (`2026-12-01 01:56 ~ 02:01 KST`)
- **운전 상태**: 상시 트래픽(`scripts/ob-traffic.sh`) 유지, `master-2`/`master-3` 약 40시간 연속 가동 (`boot_started_at: 2026-11-29T00:59Z`), `master-1` 재투입 후 약 88분 경과 (`boot_started_at: 2026-11-30T15:29Z`)

---

## 1. 노드 및 관측기 Pod 자원 사용량 (`kubectl top`)

```text
$ kubectl top nodes
NAME       CPU(cores)   CPU(%)   MEMORY(bytes)   MEMORY(%)
master-1   64m          2%       1286Mi          43%
master-2   53m          1%       1159Mi          39%
master-3   67m          2%       1338Mi          45%

$ kubectl top pods -n observer-system --containers
POD                            NAME    CPU(cores)   MEMORY(bytes)
observer-agent-l659x           agent   2m           8Mi
observer-agent-s67zp           agent   2m           7Mi
observer-agent-vdwxf           agent   2m           8Mi
observer-hub-5ff458bb4-5xhg2   hub     28m          19Mi

$ kubectl top pods -n observer-net --containers
POD                        NAME        CPU(cores)   MEMORY(bytes)
observer-collector-d57v8   collector   3m           15Mi
observer-collector-h7rhl   collector   1m           7Mi
observer-collector-rwn58   collector   2m           9Mi
```

| 컴포넌트 (Namespace) | Pod 수 | Requests / Limits (Pod당) | 실측 CPU (합계) | 실측 메모리 (합계) | 3노드 총 용량 대비 (9,000m · 8,868 MiB) |
|---|---:|---|---:|---:|---:|
| `observer-hub` (`observer-system`) | 1 | `50m / —` CPU · `64Mi / 256Mi` MEM | **28m** | **19 MiB** | 0.31% · 0.21% |
| `observer-agent` (`observer-system`) | 3 | `10m / —` CPU · `32Mi / 64Mi` MEM | 2m × 3 = **6m** | 7\~8 MiB (**23 MiB**) | 0.07% · 0.26% |
| `observer-collector` (`observer-net`) | 3 | `10m / —` CPU · `32Mi / 64Mi` MEM | 1\~3m (**6m**) | 7\~15 MiB (**31 MiB**) | 0.07% · 0.35% |
| **관측기 전체 합계** | **7** | — | **40m** | **73 MiB** | **CPU 0.44% · 메모리 0.82%** |

> 참고: 동일 시점 3노드 전체 사용량 합계는 `184m` CPU / `3,783 MiB` 메모리이며, 관측기 전체(7 Pod)는 노드 전체 사용량 기준으로도 CPU의 약 21.7%(`40m / 184m`), 메모리의 약 1.9%(`73Mi / 3,783Mi`)만을 점유했다.

---

## 2. Hub 내부 처리량 및 메모리 스냅샷 (`GET /diag`)

> 원본 응답에서 외부 DB 호스트명 등 환경 식별자만 `<db-host>`로 치환하여 발췌.

```json
{
  "counters": {
    "received_total": 26350,
    "applied_total": 25795,
    "duplicate_total": 0,
    "too_large_total": 0,
    "store_full_total": 0,
    "evicted_total": 0,
    "late_total": 43,
    "resent_total": 4
  },
  "store": {
    "series": 196,
    "samples": 13215,
    "probe_keys": 66,
    "probe_results": 11879,
    "batch_keys": 540,
    "estimated_bytes": 2927071,
    "max_bytes": 67108864,
    "max_series": 2000,
    "retention": "15m0s",
    "counters": {
      "excluded_total": 0,
      "dropped_old_total": 1175390,
      "duplicate_batch_total": 0,
      "batch_keys_full_total": 0
    }
  },
  "flows": {
    "collectors": [
      { "node": "master-1", "last_seq": 526, "last_flows": 1933, "last_dropped": 0, "established_timeout_s": 86400 },
      { "node": "master-2", "last_seq": 4352, "last_flows": 992, "last_dropped": 0, "established_timeout_s": 86400 },
      { "node": "master-3", "last_seq": 4352, "last_flows": 2000, "last_dropped": 216, "established_timeout_s": 86400 }
    ],
    "counters": {
      "received_total": 13001,
      "applied_total": 12844,
      "too_large_total": 0,
      "flows_total": 20102057,
      "dropped_flows_total": 467868
    }
  },
  "topology": {
    "edges": 34,
    "entries_total": 20102057,
    "evicted_total": 0,
    "feed": { "dropped_total": 0, "offered_total": 12844, "queued": 0 }
  },
  "storage": {
    "storage": "ok",
    "degraded": false,
    "host": "<db-host>",
    "committed": 427,
    "pruned": 350,
    "pending_incidents": 0,
    "queued_events": 0,
    "dropped": 0
  },
  "feed": {
    "capacity": 1024,
    "queued": 2,
    "offered_total": 25795,
    "dropped_total": 0
  }
}
```
