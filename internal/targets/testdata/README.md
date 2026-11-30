# internal/targets/testdata

These are **synthetic** fixtures, not captured Kubernetes API output.

TASK-007 AC1 asks for exactly that: a synthetic fixture holding the 11
observed targets of [cluster-baseline.md](../../../docs/baseline/cluster-baseline.md)
§2.3 — Online Boutique's 12 Services and the Pods of its 11 Deployments —
with **no `env` field**. Real API output is not used as a fixture because a
cluster-wide Pod list may carry plaintext `env` values (ADR-004 "Security &
Permission Impact"), and the files here are committed.

| Fixture | Follows |
|---|---|
| `services.json` | Baseline §2.3 "Service 포트": the 11 app and dependency Services plus `frontend-external`, whose selector and `targetPort` match `frontend`'s so ADR-002 D2 folds the two into one target. `frontend` is `10.43.193.37` and `frontend-external` is `10.43.218.152` with NodePort 30349, as the baseline recorded on 2026-11-20; the other ClusterIPs are made up, because the baseline records only that they are automatically assigned addresses outside `10.43.0.1`\~`10.43.1.0` |
| `services.json`, out of scope rows | `default/kubernetes` and `kube-system/kube-dns` (another Namespace), `redis-cart-headless` (ClusterIP `None`) and `observer-hub-external` (no selector). ADR-002 D2 leaves all four out of the list |
| `pods.json` | Baseline §2.3 `readinessProbe` and `requests`/`limits` columns, and §2.1's 2026-11-17 Pod placement and IPs (`10.42.0.49`\~`52`, `10.42.1.47`\~`48`, `10.42.2.33`\~`37`). Each Pod is owned by a ReplicaSet named `<service>-<pod-template-hash>`, so ADR-004 D3's workload name comes out as the Deployment name |
| `pods.json`, out of scope rows | A `kube-system` CoreDNS Pod, which the cluster-wide LIST of ADR-004 D3 returns and the Namespace filter drops, and a host-network `svclb-traefik` Pod whose IP is its node's |
| `nodes.json` | Three Ready control-plane nodes, `192.168.64.11`\~`13`, `podCIDR` `10.42.0.0/24`\~`10.42.2.0/24` (baseline §1 and §2.1) |

Values that the baseline does not record — UIDs, `resourceVersion`,
timestamps, ReplicaSet hashes, container image tags — are made up and are only
internally consistent.

The port numbers, probe kinds, probe ports, headers and resource quantities
are **not** made up: `targets_test.go` compares the target list it builds from
these files against the baseline §2.3 table written out by hand, so a wrong
number here fails that test rather than hiding in it.
