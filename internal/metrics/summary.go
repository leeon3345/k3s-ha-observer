package metrics

import (
	"math"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Statistics blocks of the kubelet Summary. Each block carries its own
// measurement time, so duplicate suppression and the CPU difference are kept
// per block rather than per response (ADR-003 D3, review-log §6.2).
const (
	groupCPU     = "cpu"
	groupMemory  = "memory"
	groupNetwork = "network"
	groupFS      = "fs"
)

// statKey names one statistics block of one target. It is a value type so it
// can be a map key.
type statKey struct {
	kind      string
	namespace string
	pod       string
	uid       string
	container string
	group     string
}

// cpuBaseline is the previous cumulative CPU reading of one target.
type cpuBaseline struct {
	at    time.Time
	nanos uint64
}

// summaryState is what the previous round saw: the measurement time of every
// statistics block, and the cumulative CPU reading of every target whose CPU
// is differenced.
//
// A round returns a fresh state holding only the targets the new response
// named, so a Pod that has gone away drops out instead of being kept forever.
type summaryState struct {
	lastSeen map[statKey]time.Time
	cpuBase  map[statKey]cpuBaseline
}

func newSummaryState() *summaryState {
	return &summaryState{
		lastSeen: make(map[statKey]time.Time),
		cpuBase:  make(map[statKey]cpuBaseline),
	}
}

// samples turns one kubelet Summary response into metric samples and returns
// the state the next round must be given. It performs no I/O and reads no
// clock, so the whole of ADR-003 D3 is testable from a fixture.
//
// iface names the node interface whose counters are sent: the node has no
// totals, only an interface list, so the choice is a setting (review-log DR-9).
//
// Pod-level `cpu_usage_cores` is not produced. ADR-003 D1 lists it, but the
// TASK-004 wire vocabulary defines `cpu_usage_cores` for the container target
// only, and a sample naming it on a Pod target would be rejected with
// `invalid_metric_name`, taking the whole batch with it. Adding it needs a
// wire change, which is a separate PR (INDEX "병렬 진행 규칙" 2).
func (s *summaryState) samples(sum *summary, iface string) ([]wire.MetricSample, *summaryState) {
	next := newSummaryState()
	var out []wire.MetricSample

	node := wire.MetricTarget{Kind: wire.MetricTargetNode}
	nodeKey := statKey{kind: wire.MetricTargetNode}

	// Node CPU pressure. The node's CPU usage itself comes from /proc, not
	// from here (ADR-003 D1).
	if cpu := sum.Node.CPU; cpu != nil {
		k := nodeKey
		k.group = groupCPU
		if s.advance(next, k, cpu.Time) {
			if v, ok := cpu.psiSomeAvg10(); ok {
				out = appendSample(out, node, wire.MetricCPUPSISomeAvg10, v, cpu.Time)
			}
		}
	}

	// Node network: the configured interface out of the list.
	if netw := sum.Node.Network; netw != nil {
		k := nodeKey
		k.group = groupNetwork
		if s.advance(next, k, netw.Time) {
			if in, ok := findInterface(netw.Interfaces, iface); ok {
				target := node
				target.Interface = iface
				out = appendCounter(out, target, wire.MetricNetRxBytesTotal, in.RxBytes, netw.Time)
				out = appendCounter(out, target, wire.MetricNetTxBytesTotal, in.TxBytes, netw.Time)
			}
		}
	}

	// Node filesystem use, the "disk" of the spoken requirement (ADR-003 D1).
	if fs := sum.Node.FS; fs != nil {
		k := nodeKey
		k.group = groupFS
		if s.advance(next, k, fs.Time) {
			out = appendCounter(out, node, wire.MetricFSUsedBytes, fs.UsedBytes, fs.Time)
			out = appendCounter(out, node, wire.MetricFSCapacityBytes, fs.CapacityBytes, fs.Time)
		}
	}

	for i := range sum.Pods {
		p := &sum.Pods[i]
		ns, name, uid := p.PodRef.Namespace, p.PodRef.Name, p.PodRef.UID
		// A target the Hub would reject is left out here. One invalid sample
		// fails validation for the whole batch (wire.Batch.Validate), which
		// would cost every other sample in it as well.
		if !validObjectName(ns, wire.MaxNamespaceLen) || !validObjectName(name, wire.MaxNameLen) ||
			!wire.ValidPodUID(uid) {
			continue
		}
		podTarget := wire.MetricTarget{
			Kind:      wire.MetricTargetPod,
			Namespace: ns,
			Pod:       name,
			PodUID:    uid,
		}
		podKey := statKey{kind: wire.MetricTargetPod, namespace: ns, pod: name, uid: uid}

		if cpu := p.CPU; cpu != nil {
			k := podKey
			k.group = groupCPU
			if s.advance(next, k, cpu.Time) {
				if v, ok := cpu.psiSomeAvg10(); ok {
					out = appendSample(out, podTarget, wire.MetricCPUPSISomeAvg10, v, cpu.Time)
				}
			}
		}
		// A Pod's counters are its whole network namespace, so no interface is
		// named on them (ADR-003 D1, TASK-004 target rules).
		if netw := p.Network; netw != nil {
			k := podKey
			k.group = groupNetwork
			if s.advance(next, k, netw.Time) {
				out = appendCounter(out, podTarget, wire.MetricNetRxBytesTotal, netw.RxBytes, netw.Time)
				out = appendCounter(out, podTarget, wire.MetricNetTxBytesTotal, netw.TxBytes, netw.Time)
				out = appendCounter(out, podTarget, wire.MetricNetRxErrorsTotal, netw.RxErrors, netw.Time)
				out = appendCounter(out, podTarget, wire.MetricNetTxErrorsTotal, netw.TxErrors, netw.Time)
			}
		}

		for j := range p.Containers {
			ct := &p.Containers[j]
			if !validObjectName(ct.Name, wire.MaxNameLen) {
				continue
			}
			target := wire.MetricTarget{
				Kind:      wire.MetricTargetContainer,
				Namespace: ns,
				Pod:       name,
				PodUID:    uid,
				Container: ct.Name,
			}
			key := statKey{
				kind:      wire.MetricTargetContainer,
				namespace: ns,
				pod:       name,
				uid:       uid,
				container: ct.Name,
			}
			if cpu := ct.CPU; cpu != nil {
				k := key
				k.group = groupCPU
				fresh := s.advance(next, k, cpu.Time)
				if cores, ok := s.cpuCores(next, k, cpu, fresh); ok {
					out = appendSample(out, target, wire.MetricCPUUsageCores, cores, cpu.Time)
				}
			}
			if mem := ct.Memory; mem != nil {
				k := key
				k.group = groupMemory
				if s.advance(next, k, mem.Time) {
					out = appendCounter(out, target, wire.MetricMemWorkingSetBytes, mem.WorkingSetBytes, mem.Time)
				}
			}
		}
	}
	return out, next
}

// advance records this block's measurement time in next and reports whether it
// is newer than the time the previous round saw.
//
// A block with the same measurement time as last round is not a new
// measurement: the kubelet refreshes the Summary every few seconds while the
// Agent collects every five, so sending it again would invent a sample
// (ADR-003 D3). A time that went backwards is treated the same way.
//
// A block with no measurement time is skipped: observed_at is the measurement
// time, and wire.Batch.Validate rejects a zero one.
func (s *summaryState) advance(next *summaryState, k statKey, t time.Time) bool {
	if t.IsZero() {
		return false
	}
	next.lastSeen[k] = t
	prev, ok := s.lastSeen[k]
	if ok && !t.After(prev) {
		return false
	}
	return true
}

// cpuCores differences the cumulative CPU time against the previous reading
// and divides by the difference of the measurement times (ADR-003 D3).
//
// It records the new baseline in next even when it produces no value, so the
// next round measures from the latest reading:
//
//   - first reading of this target: no difference exists yet, so no sample;
//   - the counter went backwards, which means the container restarted: the
//     interval is dropped and the new reading becomes the baseline;
//   - the block is not fresh: the baseline is carried over untouched.
func (s *summaryState) cpuCores(next *summaryState, k statKey, cpu *cpuStats, fresh bool) (float64, bool) {
	prev, hadPrev := s.cpuBase[k]
	if !fresh || cpu.UsageCoreNanoSeconds == nil {
		if hadPrev {
			next.cpuBase[k] = prev
		}
		return 0, false
	}
	cur := cpuBaseline{at: cpu.Time, nanos: *cpu.UsageCoreNanoSeconds}
	next.cpuBase[k] = cur
	if !hadPrev || cur.nanos < prev.nanos {
		return 0, false
	}
	elapsed := cur.at.Sub(prev.at)
	if elapsed <= 0 {
		return 0, false
	}
	return float64(cur.nanos-prev.nanos) / float64(elapsed.Nanoseconds()), true
}

// appendCounter appends a sample for a kubelet counter that the Agent passes
// through unchanged. A field the kubelet did not report is left out rather
// than sent as zero, which would read as "measured, and it was zero".
func appendCounter(out []wire.MetricSample, target wire.MetricTarget, name string, v *uint64, at time.Time) []wire.MetricSample {
	if v == nil {
		return out
	}
	return appendSample(out, target, name, float64(*v), at)
}

// appendSample appends one sample, dropping a value wire.Batch.Validate would
// reject. Every metric in the vocabulary is a ratio, a byte count, a core
// count or a cumulative counter, so a negative or non-finite value is a
// collection bug and must not cost the rest of the batch its validation.
func appendSample(out []wire.MetricSample, target wire.MetricTarget, name string, v float64, at time.Time) []wire.MetricSample {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || at.IsZero() {
		return out
	}
	return append(out, wire.MetricSample{
		Target:     target,
		Name:       name,
		Value:      v,
		ObservedAt: at.UTC(),
	})
}

// validObjectName applies the Kubernetes object name rule wire uses for a
// metric target's namespace, Pod and container: 1..max characters of
// lowercase letters, digits, '-' or '.'.
//
// wire keeps this rule unexported and TASK-005 may not change that package, so
// the check is repeated here. It exists to drop a target the Hub would reject,
// not to define the rule: wire.MetricTarget.validate remains the authority.
func validObjectName(s string, max int) bool {
	if s == "" || len(s) > max {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
		case c == '-' || c == '.':
		default:
			return false
		}
	}
	return true
}
