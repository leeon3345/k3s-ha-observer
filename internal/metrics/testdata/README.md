# internal/metrics/testdata

These are **synthetic** fixtures, not captured kubelet or kernel output.

They are written to the structure measured on this cluster and recorded in
[adr-003-review-log.md](../../../docs/architecture/adr-003-review-log.md) §6.2
(2026-11-17 04:35 UTC, `adr-003-check.sh`, run by the human on the master-1
shell against all three nodes). TASK-005 AC1 asks for exactly that: a
synthetic fixture built from the measured structure. A real captured response
may be added later, and AC1 does not make it a merge condition.

What the structure comes from:

| Fixture | Follows |
|---|---|
| `summary-t1.json`, `summary-t2.json` | §6.2 V1: `node` holds `cpu`·`memory`·`network`·`fs`·`runtime`; `node.cpu` and Pod `cpu` hold `usageCoreNanoSeconds`·`usageNanoCores`·`time`·`psi`; Pod `network` holds `rxBytes`·`txBytes`·`rxErrors`·`txErrors`·`interfaces`; container keys are `cpu`·`io`·`logs`·`memory`·`rootfs`·`startTime`·`swap` |
| `node.network` in both | §6.2 DR-9: no totals at the top level, only `name` (empty), `time` and an `interfaces` list of `enp0s1`·`flannel.1`·`cni0` |
| `psi` values | §6.2 DR-13: node `some.avg10` sits around 0.5\~1.3 when nothing is wrong |
| `proc-t1/`, `proc-t2/` | §6.2 V2: `MemTotal` 3027488 kB (master-2) and three per-CPU lines in `/proc/stat` |
| `summary-invalid-target.json` | Not measured. A `podRef` the TASK-004 target rules reject, to check that such a Pod is left out instead of costing the batch its validation |

The two snapshots are six seconds apart, the Summary refresh interval observed
once in the ADR-003 baseline. Values are made up but internally consistent:
the cumulative counters only rise between `t1` and `t2`, except
`boutique/frontend` container `sidecar`, whose CPU counter falls to stand for a
restarted container (ADR-003 D3).
