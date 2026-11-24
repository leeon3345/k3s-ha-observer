// Mock data for the dashboard design mock-up (TASK-010 Scope 1, ADR-009 V2).
// The members have the shape of the /api/v1 responses; internal/api/mock_test.go
// decodes this file into the api types to keep them in step. Times are fixed
// around "base" and mock.js shifts them to the present.
window.OBSERVER_MOCK_DATA = {
 "base": "2026-11-22T05:07:30Z",
 "normal": {
  "cluster": "k3s-ha-observer",
  "topology": {
   "nodes": [
    {
     "name": "adservice",
     "state": "up"
    },
    {
     "name": "cartservice",
     "state": "up"
    },
    {
     "name": "checkoutservice",
     "state": "up"
    },
    {
     "name": "currencyservice",
     "state": "up"
    },
    {
     "name": "emailservice",
     "state": "up"
    },
    {
     "name": "external",
     "state": ""
    },
    {
     "name": "frontend",
     "state": "up"
    },
    {
     "name": "observer-system/observer-agent",
     "state": ""
    },
    {
     "name": "paymentservice",
     "state": "up"
    },
    {
     "name": "productcatalogservice",
     "state": "up"
    },
    {
     "name": "recommendationservice",
     "state": "up"
    },
    {
     "name": "redis-cart",
     "state": "up"
    },
    {
     "name": "shippingservice",
     "state": "up"
    }
   ],
   "edges": [
    {
     "from": "external",
     "to": "frontend",
     "source": "observed",
     "rtt_ms": 1.4,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "frontend-external",
     "state": "active",
     "new_conns_1m": 12,
     "active_conns": 3,
     "failed_attempts_1m": 0
    },
    {
     "from": "frontend",
     "to": "adservice",
     "source": "observed",
     "rtt_ms": 1.1,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "adservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "frontend",
     "to": "cartservice",
     "source": "observed",
     "rtt_ms": 1.3,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "cartservice",
     "state": "active",
     "new_conns_1m": 3,
     "active_conns": 2,
     "failed_attempts_1m": 0
    },
    {
     "from": "frontend",
     "to": "checkoutservice",
     "source": "observed",
     "rtt_ms": 1.2,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "checkoutservice",
     "state": "active",
     "new_conns_1m": 1,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "frontend",
     "to": "currencyservice",
     "source": "observed",
     "rtt_ms": 1.0,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "currencyservice",
     "state": "active",
     "new_conns_1m": 4,
     "active_conns": 3,
     "failed_attempts_1m": 0
    },
    {
     "from": "frontend",
     "to": "productcatalogservice",
     "source": "observed",
     "rtt_ms": 1.5,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "productcatalogservice",
     "state": "active",
     "new_conns_1m": 6,
     "active_conns": 3,
     "failed_attempts_1m": 0
    },
    {
     "from": "frontend",
     "to": "recommendationservice",
     "source": "observed",
     "rtt_ms": 1.2,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "recommendationservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "frontend",
     "to": "shippingservice",
     "source": "observed",
     "rtt_ms": 1.6,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "shippingservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "checkoutservice",
     "to": "cartservice",
     "source": "observed",
     "rtt_ms": 1.3,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "cartservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "checkoutservice",
     "to": "currencyservice",
     "source": "observed",
     "rtt_ms": 1.1,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "currencyservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "checkoutservice",
     "to": "emailservice",
     "source": "observed",
     "rtt_ms": 1.2,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "emailservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "checkoutservice",
     "to": "paymentservice",
     "source": "observed",
     "rtt_ms": 2.4,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "paymentservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "checkoutservice",
     "to": "productcatalogservice",
     "source": "observed",
     "rtt_ms": 1.4,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "productcatalogservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "checkoutservice",
     "to": "shippingservice",
     "source": "observed",
     "rtt_ms": 1.7,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "shippingservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "recommendationservice",
     "to": "productcatalogservice",
     "source": "observed",
     "rtt_ms": 1.4,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "productcatalogservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "cartservice",
     "to": "redis-cart",
     "source": "observed",
     "rtt_ms": 0.9,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "redis-cart",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 2,
     "failed_attempts_1m": 0
    },
    {
     "from": "observer-system/observer-agent",
     "to": "frontend",
     "source": "observed",
     "rtt_ms": 1.3,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "frontend",
     "observer": true,
     "state": "active",
     "new_conns_1m": 2,
     "active_conns": 1,
     "failed_attempts_1m": 0
    }
   ]
  },
  "observer": {
   "restart_grace": false,
   "store_lagging": false,
   "k8s_lagging": false
  },
  "nodes": [
   {
    "name": "master-1",
    "state": "healthy",
    "last_heartbeat_at": "2026-11-22T05:07:28Z",
    "cpu_pct": 34,
    "mem_pct": 58,
    "disk_pct": 41,
    "net_rx_bytes_per_s": 182000,
    "net_tx_bytes_per_s": 96000
   },
   {
    "name": "master-2",
    "state": "healthy",
    "last_heartbeat_at": "2026-11-22T05:07:28Z",
    "cpu_pct": 27,
    "mem_pct": 52,
    "disk_pct": 39,
    "net_rx_bytes_per_s": 141000,
    "net_tx_bytes_per_s": 88000
   },
   {
    "name": "master-3",
    "state": "healthy",
    "last_heartbeat_at": "2026-11-22T05:07:28Z",
    "cpu_pct": 31,
    "mem_pct": 55,
    "disk_pct": 44,
    "net_rx_bytes_per_s": 230000,
    "net_tx_bytes_per_s": 120000
   }
  ],
  "services": [
   {
    "name": "adservice",
    "state": "up",
    "response_ms": 38,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 22,
    "mem_pct": 47,
    "since": "2026-11-22T00:07:30Z"
   },
   {
    "name": "cartservice",
    "state": "up",
    "response_ms": 24,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 18,
    "mem_pct": 41,
    "since": "2026-11-22T00:07:30Z"
   },
   {
    "name": "checkoutservice",
    "state": "up",
    "response_ms": 96,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 29,
    "mem_pct": 38,
    "since": "2026-11-22T00:07:30Z"
   },
   {
    "name": "currencyservice",
    "state": "up",
    "response_ms": 9,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 41,
    "mem_pct": 33,
    "since": "2026-11-22T00:07:30Z"
   },
   {
    "name": "emailservice",
    "state": "up",
    "response_ms": 15,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 6,
    "mem_pct": 29,
    "since": "2026-11-22T00:07:30Z"
   },
   {
    "name": "frontend",
    "state": "up",
    "response_ms": 118,
    "error_rate_1m_pct": 0.1,
    "cpu_pct": 37,
    "mem_pct": 52,
    "since": "2026-11-22T00:07:30Z"
   },
   {
    "name": "paymentservice",
    "state": "up",
    "response_ms": 31,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 9,
    "mem_pct": 27,
    "since": "2026-11-22T00:07:30Z"
   },
   {
    "name": "productcatalogservice",
    "state": "up",
    "response_ms": 42,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 33,
    "mem_pct": 44,
    "since": "2026-11-22T00:07:30Z"
   },
   {
    "name": "recommendationservice",
    "state": "up",
    "response_ms": 63,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 35,
    "mem_pct": 58,
    "since": "2026-11-22T00:07:30Z"
   },
   {
    "name": "redis-cart",
    "state": "up",
    "response_ms": 3,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 12,
    "mem_pct": 36,
    "since": "2026-11-22T00:07:30Z"
   },
   {
    "name": "shippingservice",
    "state": "up",
    "response_ms": 28,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 14,
    "mem_pct": 31,
    "since": "2026-11-22T00:07:30Z"
   }
  ],
  "incidents": [
   {
    "id": "inc-000024",
    "kind": "availability",
    "target": "emailservice",
    "open": false,
    "severity": "warn",
    "max_severity": "suspected",
    "class": "short_restart",
    "opened_at": "2026-11-22T04:42:50Z",
    "first_signal_at": "2026-11-22T04:42:44Z",
    "recovered_at": "2026-11-22T04:43:39Z",
    "closed_at": "2026-11-22T04:43:49Z",
    "evidence": {
     "rule": "ADR-006 D2 · 연속 실패 의심",
     "threshold": "연속 2회 실패",
     "actual": "2개 지점에서 연결 거부 2회, 14초 뒤 정상",
     "points": [
      {
       "agent": "master-1",
       "outcome": "conn_refused",
       "streak": 2,
       "at": "2026-11-22T04:42:44Z"
      },
      {
       "agent": "master-2",
       "outcome": "conn_refused",
       "streak": 2,
       "at": "2026-11-22T04:42:44Z"
      },
      {
       "agent": "master-3",
       "outcome": "ok",
       "streak": 3,
       "at": "2026-11-22T04:42:50Z"
      }
     ],
     "result_at": "2026-11-22T04:42:50Z",
     "k8s": [
      "Pod emailservice-6f7c: restartCount 0 → 1",
      "Node master-2: Ready"
     ],
     "note": "짧은 재시작: 가용성 영향 낮음"
    }
   }
  ]
 },
 "incident": {
  "cluster": "k3s-ha-observer",
  "topology": {
   "nodes": [
    {
     "name": "adservice",
     "state": "up",
     "meta_only": true
    },
    {
     "name": "cartservice",
     "state": "down"
    },
    {
     "name": "checkoutservice",
     "state": "warn"
    },
    {
     "name": "currencyservice",
     "state": "up"
    },
    {
     "name": "emailservice",
     "state": "up"
    },
    {
     "name": "external",
     "state": ""
    },
    {
     "name": "frontend",
     "state": "warn"
    },
    {
     "name": "observer-system/observer-agent",
     "state": ""
    },
    {
     "name": "paymentservice",
     "state": "up"
    },
    {
     "name": "productcatalogservice",
     "state": "warn"
    },
    {
     "name": "recommendationservice",
     "state": "warn"
    },
    {
     "name": "redis-cart",
     "state": "down"
    },
    {
     "name": "shippingservice",
     "state": "up"
    }
   ],
   "edges": [
    {
     "from": "external",
     "to": "frontend",
     "source": "observed",
     "rtt_ms": 1.4,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "frontend-external",
     "state": "active",
     "new_conns_1m": 12,
     "active_conns": 3,
     "failed_attempts_1m": 0
    },
    {
     "from": "frontend",
     "to": "cartservice",
     "source": "observed",
     "rtt_ms": null,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "cartservice",
     "state": "active",
     "new_conns_1m": 3,
     "active_conns": 0,
     "failed_attempts_1m": 4,
     "probe_timeout": true
    },
    {
     "from": "frontend",
     "to": "checkoutservice",
     "source": "observed",
     "rtt_ms": 1.2,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "checkoutservice",
     "state": "active",
     "new_conns_1m": 1,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "frontend",
     "to": "currencyservice",
     "source": "observed",
     "rtt_ms": 1.0,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "currencyservice",
     "state": "active",
     "new_conns_1m": 4,
     "active_conns": 3,
     "failed_attempts_1m": 0
    },
    {
     "from": "frontend",
     "to": "productcatalogservice",
     "source": "observed",
     "rtt_ms": 342.0,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "productcatalogservice",
     "state": "active",
     "new_conns_1m": 6,
     "active_conns": 3,
     "failed_attempts_1m": 0
    },
    {
     "from": "frontend",
     "to": "recommendationservice",
     "source": "observed",
     "rtt_ms": 1.2,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "recommendationservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "frontend",
     "to": "shippingservice",
     "source": "observed",
     "rtt_ms": 1.6,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "shippingservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "checkoutservice",
     "to": "cartservice",
     "source": "observed",
     "rtt_ms": null,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "cartservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 0,
     "failed_attempts_1m": 4,
     "probe_timeout": true
    },
    {
     "from": "checkoutservice",
     "to": "currencyservice",
     "source": "observed",
     "rtt_ms": 1.1,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "currencyservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "checkoutservice",
     "to": "emailservice",
     "source": "observed",
     "rtt_ms": 1.2,
     "last_seen_at": "2026-11-22T04:52:10Z",
     "via_service": "emailservice",
     "state": "idle",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "checkoutservice",
     "to": "paymentservice",
     "source": "observed",
     "rtt_ms": 2.4,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "paymentservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "checkoutservice",
     "to": "productcatalogservice",
     "source": "observed",
     "rtt_ms": 61.0,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "productcatalogservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "checkoutservice",
     "to": "shippingservice",
     "source": "observed",
     "rtt_ms": 1.7,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "shippingservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "recommendationservice",
     "to": "productcatalogservice",
     "source": "observed",
     "rtt_ms": 61.0,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "productcatalogservice",
     "state": "active",
     "new_conns_1m": 0,
     "active_conns": 1,
     "failed_attempts_1m": 0
    },
    {
     "from": "cartservice",
     "to": "redis-cart",
     "source": "observed",
     "rtt_ms": null,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "redis-cart",
     "state": "gone",
     "new_conns_1m": 0,
     "active_conns": 0,
     "failed_attempts_1m": 2,
     "probe_timeout": true
    },
    {
     "from": "observer-system/observer-agent",
     "to": "frontend",
     "source": "observed",
     "rtt_ms": 1.3,
     "last_seen_at": "2026-11-22T05:07:27Z",
     "via_service": "frontend",
     "observer": true,
     "state": "active",
     "new_conns_1m": 2,
     "active_conns": 1,
     "failed_attempts_1m": 0
    }
   ],
   "collectors_stopped": [
    "master-3"
   ]
  },
  "observer": {
   "restart_grace": false,
   "store_lagging": false,
   "k8s_lagging": false
  },
  "nodes": [
   {
    "name": "master-1",
    "state": "healthy",
    "last_heartbeat_at": "2026-11-22T05:07:28Z",
    "cpu_pct": 44,
    "mem_pct": 63,
    "disk_pct": 41
   },
   {
    "name": "master-2",
    "state": "healthy",
    "last_heartbeat_at": "2026-11-22T05:07:28Z",
    "cpu_pct": 78,
    "mem_pct": 71,
    "disk_pct": 39
   },
   {
    "name": "master-3",
    "state": "unreachable",
    "cause": "node_failure_suspected",
    "last_heartbeat_at": "2026-11-22T05:06:43Z",
    "cpu_pct": null,
    "mem_pct": null,
    "disk_pct": null,
    "incident_id": "inc-000031"
   }
  ],
  "services": [
   {
    "name": "adservice",
    "state": "up",
    "response_ms": 41,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 24,
    "mem_pct": 48,
    "since": "2026-11-22T00:07:30Z"
   },
   {
    "name": "cartservice",
    "state": "down",
    "cause": "path_blocked_or_host_unresponsive",
    "since": "2026-11-22T05:05:46Z",
    "incident_ids": [
     "inc-000032"
    ],
    "response_ms": null,
    "error_rate_1m_pct": 100.0,
    "cpu_pct": null,
    "mem_pct": null
   },
   {
    "name": "checkoutservice",
    "state": "warn",
    "cause": "dependency_suspected",
    "since": "2026-11-22T05:06:19Z",
    "incident_ids": [
     "inc-000035"
    ],
    "response_ms": 412,
    "error_rate_1m_pct": 3.8,
    "cpu_pct": 31,
    "mem_pct": 40
   },
   {
    "name": "currencyservice",
    "state": "up",
    "response_ms": 10,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 43,
    "mem_pct": 33,
    "since": "2026-11-22T00:07:30Z"
   },
   {
    "name": "emailservice",
    "state": "up",
    "response_ms": 16,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 6,
    "mem_pct": 29,
    "since": "2026-11-22T00:07:30Z"
   },
   {
    "name": "frontend",
    "state": "warn",
    "cause": "dependency_suspected",
    "since": "2026-11-22T05:05:58Z",
    "incident_ids": [
     "inc-000034"
    ],
    "response_ms": 684,
    "error_rate_1m_pct": 6.2,
    "cpu_pct": 52,
    "mem_pct": 57
   },
   {
    "name": "paymentservice",
    "state": "up",
    "response_ms": 33,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 9,
    "mem_pct": 27,
    "since": "2026-11-22T00:07:30Z"
   },
   {
    "name": "productcatalogservice",
    "state": "warn",
    "cause": "latency",
    "since": "2026-11-22T05:04:22Z",
    "incident_ids": [
     "inc-000036"
    ],
    "response_ms": 318,
    "error_rate_1m_pct": 0.4,
    "cpu_pct": 44,
    "mem_pct": 46
   },
   {
    "name": "recommendationservice",
    "state": "warn",
    "cause": "container_cpu",
    "since": "2026-11-22T05:07:16Z",
    "incident_ids": [
     "inc-000037"
    ],
    "response_ms": 71,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 91,
    "mem_pct": 62
   },
   {
    "name": "redis-cart",
    "state": "down",
    "cause": "unresponsive",
    "since": "2026-11-22T05:05:46Z",
    "incident_ids": [
     "inc-000033"
    ],
    "response_ms": null,
    "error_rate_1m_pct": 100.0,
    "cpu_pct": null,
    "mem_pct": null
   },
   {
    "name": "shippingservice",
    "state": "up",
    "response_ms": 29,
    "error_rate_1m_pct": 0.0,
    "cpu_pct": 15,
    "mem_pct": 31,
    "since": "2026-11-22T00:07:30Z"
   }
  ],
  "incidents": [
   {
    "id": "inc-000031",
    "kind": "node",
    "target": "master-3",
    "open": true,
    "severity": "unreachable",
    "max_severity": "unreachable",
    "class": "node_failure_suspected",
    "opened_at": "2026-11-22T05:05:32Z",
    "first_signal_at": "2026-11-22T05:05:17Z",
    "affected_services": [
     "cartservice",
     "redis-cart"
    ],
    "evidence": {
     "rule": "ADR-005 D2 · Heartbeat 부재 Unreachable",
     "threshold": "Heartbeat 15초 이상 부재 + 다른 지점 Probe 실패",
     "actual": "마지막 Heartbeat 47초 전, 두 지점 모두 Probe 시간 초과",
     "points": [
      {
       "agent": "master-1",
       "outcome": "timeout",
       "streak": 12,
       "at": "2026-11-22T05:07:27Z"
      },
      {
       "agent": "master-2",
       "outcome": "timeout",
       "streak": 12,
       "at": "2026-11-22T05:07:26Z"
      }
     ],
     "result_at": "2026-11-22T05:07:27Z",
     "k8s": [
      "Node master-3: Ready=Unknown (47초 전부터)",
      "Pod 4개가 이 노드에서 Running으로 마지막 보고"
     ],
     "note": "Agent 장애와 노드 장애를 구분할 수 없어 노드 장애 의심으로 분류"
    }
   },
   {
    "id": "inc-000032",
    "kind": "availability",
    "target": "cartservice",
    "open": true,
    "severity": "down",
    "max_severity": "down",
    "class": "path_blocked_or_host_unresponsive",
    "opened_at": "2026-11-22T05:05:46Z",
    "first_signal_at": "2026-11-22T05:05:29Z",
    "node_incident_id": "inc-000031",
    "evidence": {
     "rule": "ADR-006 D2 · 연속 실패 DOWN",
     "threshold": "연속 3회 실패, 2개 이상 지점",
     "actual": "2개 지점 모두 연결 시간 초과 (연속 10회)",
     "points": [
      {
       "agent": "master-1",
       "outcome": "timeout",
       "streak": 10,
       "at": "2026-11-22T05:07:27Z"
      },
      {
       "agent": "master-2",
       "outcome": "timeout",
       "streak": 10,
       "at": "2026-11-22T05:07:26Z"
      }
     ],
     "result_at": "2026-11-22T05:07:27Z",
     "k8s": [
      "Pod cartservice-7d9f: Node master-3 (Ready=Unknown)"
     ]
    }
   },
   {
    "id": "inc-000033",
    "kind": "availability",
    "target": "redis-cart",
    "open": true,
    "severity": "down",
    "max_severity": "down",
    "class": "unresponsive",
    "opened_at": "2026-11-22T05:05:46Z",
    "first_signal_at": "2026-11-22T05:05:30Z",
    "node_incident_id": "inc-000031",
    "evidence": {
     "rule": "ADR-006 D2 · 연속 실패 DOWN",
     "threshold": "연속 3회 실패, 2개 이상 지점",
     "actual": "2개 지점 모두 연결 시간 초과 (연속 10회)",
     "points": [
      {
       "agent": "master-1",
       "outcome": "timeout",
       "streak": 10,
       "at": "2026-11-22T05:07:27Z"
      },
      {
       "agent": "master-2",
       "outcome": "timeout",
       "streak": 10,
       "at": "2026-11-22T05:07:26Z"
      }
     ],
     "result_at": "2026-11-22T05:07:27Z",
     "k8s": [
      "Pod redis-cart-5b6c: Node master-3 (Ready=Unknown)"
     ]
    }
   },
   {
    "id": "inc-000034",
    "kind": "dependency",
    "target": "frontend",
    "open": true,
    "severity": "warn",
    "max_severity": "warn",
    "class": "dependency_suspected",
    "opened_at": "2026-11-22T05:05:58Z",
    "first_signal_at": "2026-11-22T05:05:53Z",
    "evidence": {
     "rule": "ADR-006 D3 · 의존 구간 장애 의심",
     "threshold": "오류율 5% 이상 30초 지속",
     "actual": "1분 오류율 6.2%, 응답 p95 684 ms",
     "points": [
      {
       "agent": "master-1",
       "outcome": "unhealthy",
       "streak": 5,
       "at": "2026-11-22T05:07:24Z",
       "value_ms": 702
      },
      {
       "agent": "master-2",
       "outcome": "unhealthy",
       "streak": 5,
       "at": "2026-11-22T05:07:25Z",
       "value_ms": 668
      }
     ],
     "result_at": "2026-11-22T05:07:25Z",
     "k8s": [
      "Pod frontend-6c8d: Ready, restartCount 0"
     ],
     "note": "cartservice가 DOWN이라 의존 구간 의심으로 표시. 이 서비스 자체의 이상은 확인되지 않음"
    }
   },
   {
    "id": "inc-000035",
    "kind": "dependency",
    "target": "checkoutservice",
    "open": true,
    "severity": "warn",
    "max_severity": "warn",
    "class": "dependency_suspected",
    "opened_at": "2026-11-22T05:06:19Z",
    "first_signal_at": "2026-11-22T05:06:10Z",
    "evidence": {
     "rule": "ADR-006 D3 · 의존 구간 장애 의심",
     "threshold": "오류율 3% 이상 30초 지속",
     "actual": "1분 오류율 3.8%, 응답 p95 412 ms",
     "points": [
      {
       "agent": "master-1",
       "outcome": "unhealthy",
       "streak": 4,
       "at": "2026-11-22T05:07:24Z",
       "value_ms": 430
      },
      {
       "agent": "master-2",
       "outcome": "ok",
       "streak": 1,
       "at": "2026-11-22T05:07:25Z",
       "value_ms": 118
      }
     ],
     "result_at": "2026-11-22T05:07:25Z",
     "k8s": [
      "Pod checkoutservice-85f4: Ready"
     ]
    }
   },
   {
    "id": "inc-000036",
    "kind": "latency",
    "target": "productcatalogservice",
    "open": true,
    "severity": "warn",
    "max_severity": "warn",
    "class": "latency",
    "opened_at": "2026-11-22T05:04:22Z",
    "first_signal_at": "2026-11-22T05:03:58Z",
    "evidence": {
     "rule": "ADR-006 D4 · 응답 지연",
     "threshold": "기준선 대비 3배 또는 300 ms 이상, 6회 연속",
     "actual": "응답 p95 318 ms (기준선 42 ms)",
     "points": [
      {
       "agent": "master-1",
       "outcome": "ok",
       "streak": 9,
       "at": "2026-11-22T05:07:24Z",
       "value_ms": 331
      },
      {
       "agent": "master-2",
       "outcome": "ok",
       "streak": 9,
       "at": "2026-11-22T05:07:25Z",
       "value_ms": 305
      }
     ],
     "result_at": "2026-11-22T05:07:25Z",
     "k8s": [
      "Pod productcatalogservice-9c2e: Ready, restartCount 0"
     ],
     "note": "기준선 초기값 사용"
    }
   },
   {
    "id": "inc-000037",
    "kind": "resource_cpu",
    "target": "recommendationservice",
    "open": true,
    "severity": "warn",
    "max_severity": "warn",
    "class": "container_cpu",
    "opened_at": "2026-11-22T05:07:16Z",
    "first_signal_at": "2026-11-22T05:06:56Z",
    "evidence": {
     "rule": "ADR-006 D5 · 컨테이너 CPU",
     "threshold": "limit 대비 85% 이상, 연속 6회",
     "actual": "CPU 91% (limit 대비)",
     "points": [
      {
       "agent": "master-2",
       "outcome": "ok",
       "streak": 6,
       "at": "2026-11-22T05:07:25Z"
      }
     ],
     "result_at": "2026-11-22T05:07:25Z",
     "k8s": [
      "Pod recommendationservice-4a7b: Node master-2, restartCount 0"
     ]
    }
   },
   {
    "id": "inc-000030",
    "kind": "availability",
    "target": "emailservice",
    "open": false,
    "severity": "warn",
    "max_severity": "suspected",
    "class": "short_restart",
    "opened_at": "2026-11-22T04:58:10Z",
    "first_signal_at": "2026-11-22T04:58:04Z",
    "recovered_at": "2026-11-22T04:58:59Z",
    "closed_at": "2026-11-22T04:59:09Z",
    "evidence": {
     "rule": "ADR-006 D2 · 연속 실패 의심",
     "threshold": "연속 2회 실패",
     "actual": "2개 지점에서 연결 거부 2회, 14초 뒤 정상",
     "points": [
      {
       "agent": "master-1",
       "outcome": "conn_refused",
       "streak": 2,
       "at": "2026-11-22T04:58:04Z"
      },
      {
       "agent": "master-2",
       "outcome": "conn_refused",
       "streak": 2,
       "at": "2026-11-22T04:58:04Z"
      },
      {
       "agent": "master-3",
       "outcome": "ok",
       "streak": 3,
       "at": "2026-11-22T04:58:10Z"
      }
     ],
     "result_at": "2026-11-22T04:58:10Z",
     "k8s": [
      "Pod emailservice-6f7c: restartCount 0 → 1"
     ],
     "note": "짧은 재시작: 가용성 영향 낮음"
    }
   },
   {
    "id": "inc-000028",
    "kind": "latency",
    "target": "adservice",
    "open": false,
    "severity": "warn",
    "max_severity": "warn",
    "class": "latency",
    "opened_at": "2026-11-22T04:46:30Z",
    "first_signal_at": "2026-11-22T04:46:00Z",
    "recovered_at": "2026-11-22T04:53:20Z",
    "closed_at": "2026-11-22T04:53:30Z",
    "evidence": {
     "rule": "ADR-006 D4 · 응답 지연",
     "threshold": "기준선 대비 3배 또는 300 ms 이상, 6회 연속",
     "actual": "응답 p95 342 ms (기준선 38 ms)",
     "points": [
      {
       "agent": "master-1",
       "outcome": "ok",
       "streak": 8,
       "at": "2026-11-22T04:46:00Z",
       "value_ms": 351
      },
      {
       "agent": "master-2",
       "outcome": "ok",
       "streak": 8,
       "at": "2026-11-22T04:46:00Z",
       "value_ms": 333
      }
     ],
     "result_at": "2026-11-22T04:46:30Z"
    }
   }
  ]
 }
};
