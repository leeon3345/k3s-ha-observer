package metrics

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Measurement times of the two fixtures. Six seconds apart, the Summary
// refresh interval the ADR-003 baseline observed.
var (
	fixtureT1 = time.Date(2026, 11, 17, 4, 35, 0, 0, time.UTC)
	fixtureT2 = fixtureT1.Add(6 * time.Second)
)

// Identities of the fixture Pods.
const (
	agentNS        = "observer-system"
	agentPod       = "observer-agent-abc12"
	agentUID       = "6f1b1f3e-2c4a-4b8d-9e0f-1a2b3c4d5e6f"
	frontendNS     = "boutique"
	frontendPod    = "frontend-77c9d4f8b-x2k9p"
	frontendUID    = "aaaabbbb-cccc-dddd-eeee-ffff00001111"
	testIface      = "enp0s1"
	otherInterface = "flannel.1"
)

// sampleID identifies one expected sample without its value.
type sampleID struct {
	kind      string
	namespace string
	pod       string
	container string
	iface     string
	name      string
}

func idOf(s wire.MetricSample) sampleID {
	return sampleID{
		kind:      s.Target.Kind,
		namespace: s.Target.Namespace,
		pod:       s.Target.Pod,
		container: s.Target.Container,
		iface:     s.Target.Interface,
		name:      s.Name,
	}
}

func nodeID(name string) sampleID {
	return sampleID{kind: wire.MetricTargetNode, name: name}
}

func nodeIfaceID(iface, name string) sampleID {
	return sampleID{kind: wire.MetricTargetNode, iface: iface, name: name}
}

func podID(ns, pod, name string) sampleID {
	return sampleID{kind: wire.MetricTargetPod, namespace: ns, pod: pod, name: name}
}

func containerID(ns, pod, container, name string) sampleID {
	return sampleID{
		kind:      wire.MetricTargetContainer,
		namespace: ns,
		pod:       pod,
		container: container,
		name:      name,
	}
}

func loadSummary(t *testing.T, path string) *summary {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", path))
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	var out summary
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("decode fixture %s: %v", path, err)
	}
	return &out
}

// TestSummarySamples walks the state over the two fixtures.
//
// The first round carries no CPU at all: a cumulative counter needs an earlier
// reading to be differenced against (ADR-003 D3, AC2). The second round
// carries the differences, except for the restarted container.
func TestSummarySamples(t *testing.T) {
	t.Parallel()

	t1 := loadSummary(t, "summary-t1.json")
	t2 := loadSummary(t, "summary-t2.json")

	wantFirst := map[sampleID]float64{
		// Node. Its CPU usage is not here: that comes from /proc (ADR-003 D1).
		nodeID(wire.MetricCPUPSISomeAvg10):                 0.73,
		nodeIfaceID(testIface, wire.MetricNetRxBytesTotal): 5000000,
		nodeIfaceID(testIface, wire.MetricNetTxBytesTotal): 4000000,
		nodeID(wire.MetricFSUsedBytes):                     3500000000,
		nodeID(wire.MetricFSCapacityBytes):                 20000000000,

		// Agent Pod.
		podID(agentNS, agentPod, wire.MetricCPUPSISomeAvg10):                   0.11,
		podID(agentNS, agentPod, wire.MetricNetRxBytesTotal):                   1000000,
		podID(agentNS, agentPod, wire.MetricNetTxBytesTotal):                   900000,
		podID(agentNS, agentPod, wire.MetricNetRxErrorsTotal):                  1,
		podID(agentNS, agentPod, wire.MetricNetTxErrorsTotal):                  2,
		containerID(agentNS, agentPod, "agent", wire.MetricMemWorkingSetBytes): 20000000,

		// Frontend Pod.
		podID(frontendNS, frontendPod, wire.MetricCPUPSISomeAvg10):                     1.25,
		podID(frontendNS, frontendPod, wire.MetricNetRxBytesTotal):                     7000000,
		podID(frontendNS, frontendPod, wire.MetricNetTxBytesTotal):                     8000000,
		podID(frontendNS, frontendPod, wire.MetricNetRxErrorsTotal):                    0,
		podID(frontendNS, frontendPod, wire.MetricNetTxErrorsTotal):                    0,
		containerID(frontendNS, frontendPod, "server", wire.MetricMemWorkingSetBytes):  90000000,
		containerID(frontendNS, frontendPod, "sidecar", wire.MetricMemWorkingSetBytes): 28000000,
	}

	wantSecond := map[sampleID]float64{
		nodeID(wire.MetricCPUPSISomeAvg10):                 0.95,
		nodeIfaceID(testIface, wire.MetricNetRxBytesTotal): 5600000,
		nodeIfaceID(testIface, wire.MetricNetTxBytesTotal): 4400000,
		nodeID(wire.MetricFSUsedBytes):                     3510000000,
		nodeID(wire.MetricFSCapacityBytes):                 20000000000,

		podID(agentNS, agentPod, wire.MetricCPUPSISomeAvg10):  0.14,
		podID(agentNS, agentPod, wire.MetricNetRxBytesTotal):  1060000,
		podID(agentNS, agentPod, wire.MetricNetTxBytesTotal):  960000,
		podID(agentNS, agentPod, wire.MetricNetRxErrorsTotal): 1,
		podID(agentNS, agentPod, wire.MetricNetTxErrorsTotal): 3,
		// (11800000000 - 11500000000) ns over 6 s.
		containerID(agentNS, agentPod, "agent", wire.MetricCPUUsageCores):      0.05,
		containerID(agentNS, agentPod, "agent", wire.MetricMemWorkingSetBytes): 21000000,

		podID(frontendNS, frontendPod, wire.MetricCPUPSISomeAvg10):  1.31,
		podID(frontendNS, frontendPod, wire.MetricNetRxBytesTotal):  7400000,
		podID(frontendNS, frontendPod, wire.MetricNetTxBytesTotal):  8600000,
		podID(frontendNS, frontendPod, wire.MetricNetRxErrorsTotal): 0,
		podID(frontendNS, frontendPod, wire.MetricNetTxErrorsTotal): 0,
		// 3 CPU-seconds over 6 s.
		containerID(frontendNS, frontendPod, "server", wire.MetricCPUUsageCores):      0.5,
		containerID(frontendNS, frontendPod, "server", wire.MetricMemWorkingSetBytes): 94000000,
		// sidecar restarted: its counter fell, so the interval is dropped and
		// no cpu_usage_cores sample is produced (ADR-003 D3, AC2).
		containerID(frontendNS, frontendPod, "sidecar", wire.MetricMemWorkingSetBytes): 9000000,
	}

	state := newSummaryState()

	first, state := state.samples(t1, testIface)
	assertSamples(t, "first round", first, wantFirst, fixtureT1)

	second, state := state.samples(t2, testIface)
	assertSamples(t, "second round", second, wantSecond, fixtureT2)

	// AC2: the same measurement times again are not a new measurement, so the
	// round produces nothing at all (ADR-003 D3).
	repeat, state := state.samples(t2, testIface)
	if len(repeat) != 0 {
		t.Errorf("repeating the same measurement times produced %d samples, want none: %+v", len(repeat), repeat)
	}

	// The state still holds the baselines, so a later snapshot is differenced
	// against t2 rather than treated as a first reading.
	third, _ := state.samples(t1, testIface)
	for _, s := range third {
		if s.Name == wire.MetricCPUUsageCores {
			t.Errorf("an older snapshot produced %s for %s/%s, want none",
				s.Name, s.Target.Pod, s.Target.Container)
		}
	}
}

// TestSummarySamplesFirstRoundHasNoCPU states AC2's third case on its own: the
// very first reading of a cumulative counter yields no CPU sample.
func TestSummarySamplesFirstRoundHasNoCPU(t *testing.T) {
	t.Parallel()

	samples, _ := newSummaryState().samples(loadSummary(t, "summary-t1.json"), testIface)
	for _, s := range samples {
		if s.Name == wire.MetricCPUUsageCores {
			t.Errorf("first round produced %s for %s/%s, want none",
				s.Name, s.Target.Pod, s.Target.Container)
		}
	}
}

// TestSummarySamplesInterfaceChoice checks DR-9: the node has no totals, only
// an interface list, so only the configured interface is sent and an interface
// that is not in the list produces nothing.
func TestSummarySamplesInterfaceChoice(t *testing.T) {
	t.Parallel()

	sum := loadSummary(t, "summary-t1.json")

	tests := []struct {
		name      string
		iface     string
		wantRx    float64
		wantFound bool
	}{
		{name: "node NIC", iface: testIface, wantRx: 5000000, wantFound: true},
		{name: "overlay", iface: otherInterface, wantRx: 1200000, wantFound: true},
		{name: "not present", iface: "eth9"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			samples, _ := newSummaryState().samples(sum, tc.iface)
			var found bool
			for _, s := range samples {
				if s.Target.Kind != wire.MetricTargetNode || s.Name != wire.MetricNetRxBytesTotal {
					continue
				}
				found = true
				if s.Target.Interface != tc.iface {
					t.Errorf("interface = %q, want %q", s.Target.Interface, tc.iface)
				}
				if s.Value != tc.wantRx {
					t.Errorf("%s = %v, want %v", s.Name, s.Value, tc.wantRx)
				}
			}
			if found != tc.wantFound {
				t.Errorf("node %s present = %v, want %v", wire.MetricNetRxBytesTotal, found, tc.wantFound)
			}
		})
	}
}

// TestSummarySamplesSkipsInvalidTarget checks that a Pod the TASK-004 target
// rules reject is left out. One invalid sample fails validation for the whole
// batch, so dropping the Pod here keeps the node's own samples.
func TestSummarySamplesSkipsInvalidTarget(t *testing.T) {
	t.Parallel()

	samples, _ := newSummaryState().samples(loadSummary(t, "summary-invalid-target.json"), testIface)
	for _, s := range samples {
		if s.Target.Kind != wire.MetricTargetNode {
			t.Errorf("sample for rejected target: %+v", s)
		}
	}
	if len(samples) == 0 {
		t.Error("no samples at all, want the node's own")
	}
	assertBatchValid(t, samples)
}

// TestSummarySamplesMissingBlocks checks that a response without the blocks
// ADR-003 D1 reads produces no samples rather than zeroes, and does not panic.
func TestSummarySamplesMissingBlocks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   *summary
	}{
		{name: "empty", in: &summary{}},
		{
			name: "no measurement times",
			in: &summary{
				Node: summaryNode{
					CPU:     &cpuStats{PSI: &psiStats{Some: psiData{Avg10: ptr(1.0)}}},
					Network: &networkStats{Interfaces: []interfaceStats{{Name: testIface, RxBytes: ptr(uint64(1))}}},
					FS:      &fsStats{UsedBytes: ptr(uint64(1))},
				},
			},
		},
		{
			name: "blocks present but every value missing",
			in: &summary{
				Node: summaryNode{
					CPU: &cpuStats{Time: fixtureT1},
					FS:  &fsStats{Time: fixtureT1},
				},
				Pods: []summaryPod{{
					PodRef:     podRef{Name: agentPod, Namespace: agentNS, UID: agentUID},
					CPU:        &cpuStats{Time: fixtureT1},
					Network:    &networkStats{Time: fixtureT1},
					Containers: []summaryContainer{{Name: "agent", CPU: &cpuStats{Time: fixtureT1}, Memory: &memoryStats{Time: fixtureT1}}},
				}},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			samples, next := newSummaryState().samples(tc.in, testIface)
			if len(samples) != 0 {
				t.Errorf("got %d samples, want none: %+v", len(samples), samples)
			}
			if next == nil {
				t.Error("next state is nil")
			}
		})
	}
}

// TestSummaryStatePrunesGoneTargets checks that a Pod missing from the new
// response drops out of the state instead of being kept for the process's
// lifetime.
func TestSummaryStatePrunesGoneTargets(t *testing.T) {
	t.Parallel()

	full := loadSummary(t, "summary-t1.json")
	_, state := newSummaryState().samples(full, testIface)
	if len(state.cpuBase) == 0 {
		t.Fatal("no CPU baselines after the first round")
	}

	oneLess := loadSummary(t, "summary-t2.json")
	oneLess.Pods = oneLess.Pods[:1]
	_, state = state.samples(oneLess, testIface)

	for k := range state.lastSeen {
		if k.pod == frontendPod {
			t.Errorf("state still holds %s after it left the response", frontendPod)
		}
	}
	for k := range state.cpuBase {
		if k.pod == frontendPod {
			t.Errorf("state still holds a CPU baseline for %s", frontendPod)
		}
	}
}

// TestCPUCoresRules covers the ADR-003 D3 difference rules directly, including
// the cases the fixtures cannot show.
func TestCPUCoresRules(t *testing.T) {
	t.Parallel()

	key := statKey{kind: wire.MetricTargetContainer, container: "c", group: groupCPU}

	tests := []struct {
		name  string
		base  map[statKey]cpuBaseline
		cpu   *cpuStats
		fresh bool
		want  float64
		ok    bool
	}{
		{
			name:  "first reading",
			cpu:   &cpuStats{Time: fixtureT2, UsageCoreNanoSeconds: ptr(uint64(1e9))},
			fresh: true,
		},
		{
			name:  "one core for one second",
			base:  map[statKey]cpuBaseline{key: {at: fixtureT1, nanos: 1e9}},
			cpu:   &cpuStats{Time: fixtureT1.Add(time.Second), UsageCoreNanoSeconds: ptr(uint64(2e9))},
			fresh: true,
			want:  1,
			ok:    true,
		},
		{
			name:  "counter fell: container restarted",
			base:  map[statKey]cpuBaseline{key: {at: fixtureT1, nanos: 5e9}},
			cpu:   &cpuStats{Time: fixtureT2, UsageCoreNanoSeconds: ptr(uint64(1e9))},
			fresh: true,
		},
		{
			name:  "no cumulative value reported",
			base:  map[statKey]cpuBaseline{key: {at: fixtureT1, nanos: 1e9}},
			cpu:   &cpuStats{Time: fixtureT2},
			fresh: true,
		},
		{
			name:  "not fresh",
			base:  map[statKey]cpuBaseline{key: {at: fixtureT1, nanos: 1e9}},
			cpu:   &cpuStats{Time: fixtureT1, UsageCoreNanoSeconds: ptr(uint64(9e9))},
			fresh: false,
		},
		{
			name:  "no time passed",
			base:  map[statKey]cpuBaseline{key: {at: fixtureT2, nanos: 1e9}},
			cpu:   &cpuStats{Time: fixtureT2, UsageCoreNanoSeconds: ptr(uint64(2e9))},
			fresh: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			state := newSummaryState()
			for k, v := range tc.base {
				state.cpuBase[k] = v
			}
			next := newSummaryState()
			got, ok := state.cpuCores(next, key, tc.cpu, tc.fresh)
			if ok != tc.ok {
				t.Fatalf("cpuCores() ok = %v, want %v (value %v)", ok, tc.ok, got)
			}
			if ok && math.Abs(got-tc.want) > 1e-9 {
				t.Errorf("cpuCores() = %v, want %v", got, tc.want)
			}
			// A baseline is always carried or replaced, never lost, so the
			// next round has something to difference against.
			if _, had := tc.base[key]; had || (tc.fresh && tc.cpu.UsageCoreNanoSeconds != nil) {
				if _, kept := next.cpuBase[key]; !kept {
					t.Error("next state lost the CPU baseline")
				}
			}
		})
	}
}

// TestAdvance covers the duplicate-suppression rule on its own.
func TestAdvance(t *testing.T) {
	t.Parallel()

	key := statKey{kind: wire.MetricTargetNode, group: groupCPU}

	tests := []struct {
		name string
		prev *time.Time
		now  time.Time
		want bool
	}{
		{name: "no measurement time", now: time.Time{}},
		{name: "first time seen", now: fixtureT1, want: true},
		{name: "newer", prev: &fixtureT1, now: fixtureT2, want: true},
		{name: "same", prev: &fixtureT1, now: fixtureT1},
		{name: "older", prev: &fixtureT2, now: fixtureT1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			state := newSummaryState()
			if tc.prev != nil {
				state.lastSeen[key] = *tc.prev
			}
			next := newSummaryState()
			if got := state.advance(next, key, tc.now); got != tc.want {
				t.Errorf("advance() = %v, want %v", got, tc.want)
			}
			if tc.now.IsZero() {
				return
			}
			if got, ok := next.lastSeen[key]; !ok || !got.Equal(tc.now) {
				t.Errorf("next.lastSeen = %v (present %v), want %v", got, ok, tc.now)
			}
		})
	}
}

func TestValidObjectName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		max  int
		want bool
	}{
		{in: "boutique", max: wire.MaxNamespaceLen, want: true},
		{in: "frontend-77c9d4f8b-x2k9p", max: wire.MaxNameLen, want: true},
		{in: "flannel.1", max: wire.MaxNameLen, want: true},
		{in: "", max: wire.MaxNameLen},
		{in: "Boutique", max: wire.MaxNamespaceLen},
		{in: "under_score", max: wire.MaxNameLen},
		{in: "default", max: 3},
	}
	for _, tc := range tests {
		t.Run(tc.in+"/"+strconv.Itoa(tc.max), func(t *testing.T) {
			t.Parallel()
			if got := validObjectName(tc.in, tc.max); got != tc.want {
				t.Errorf("validObjectName(%q, %d) = %v, want %v", tc.in, tc.max, got, tc.want)
			}
		})
	}
}

// assertSamples checks that samples hold exactly the expected set, with the
// expected values and the expected measurement time, and that the Hub would
// accept all of them.
func assertSamples(t *testing.T, what string, samples []wire.MetricSample, want map[sampleID]float64, at time.Time) {
	t.Helper()

	seen := make(map[sampleID]bool, len(samples))
	for _, s := range samples {
		id := idOf(s)
		if seen[id] {
			t.Errorf("%s: %+v appears twice", what, id)
		}
		seen[id] = true
		wantValue, ok := want[id]
		if !ok {
			t.Errorf("%s: unexpected sample %+v = %v", what, id, s.Value)
			continue
		}
		if math.Abs(s.Value-wantValue) > 1e-9 {
			t.Errorf("%s: %+v = %v, want %v", what, id, s.Value, wantValue)
		}
		if !s.ObservedAt.Equal(at) {
			t.Errorf("%s: %+v observed_at = %s, want %s", what, id, s.ObservedAt, at)
		}
	}
	for id := range want {
		if !seen[id] {
			t.Errorf("%s: missing sample %+v", what, id)
		}
	}
	assertBatchValid(t, samples)
}

// assertBatchValid puts the samples in a batch and validates it, so the test
// fails here rather than with a 400 from the Hub (TASK-004 Scope 2).
func assertBatchValid(t *testing.T, samples []wire.MetricSample) {
	t.Helper()

	recv := fixtureT2.Add(time.Minute)
	batch := &wire.Batch{
		SchemaVersion: wire.SchemaVersion,
		AgentID:       "master-2",
		BootID:        "0123456789abcdef0123456789abcdef",
		Seq:           1,
		BootStartedAt: fixtureT1.Add(-time.Hour),
		AgentTime:     fixtureT2,
		Metrics:       samples,
	}
	if err := batch.Validate(recv, time.Minute); err != nil {
		t.Fatalf("the Hub would reject these samples: %v", err)
	}
}

func ptr[T any](v T) *T { return &v }
