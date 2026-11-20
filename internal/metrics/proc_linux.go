//go:build linux

package metrics

// DefaultProcRoot is where the kernel mounts procfs. ADR-003 D2 reads it from
// inside an ordinary container with no hostPath and no extra capability: V2
// confirmed on this cluster that MemTotal and the per-CPU line count there are
// the node's values, not the container's limits (review-log §6.2).
const DefaultProcRoot = "/proc"
