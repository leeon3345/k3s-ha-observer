package engine

import (
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Sample builders. Every sample carries its own measurement time, because
// ADR-006 D5 counts a sample only when that time is new (ADR-003 D3 drops the
// kubelet's repeated values).

func containerSample(name string, value float64, at time.Time) MetricSample {
	return MetricSample{
		Kind:       wire.MetricTargetContainer,
		Namespace:  "boutique",
		Pod:        "cartservice-aaa",
		Container:  "server",
		Name:       name,
		Value:      value,
		ObservedAt: at,
	}
}

func nodeSample(node, name string, value float64, at time.Time) MetricSample {
	return MetricSample{
		Kind:       wire.MetricTargetNode,
		Node:       node,
		Name:       name,
		Value:      value,
		ObservedAt: at,
	}
}

const (
	cartContainer = "boutique/cartservice-aaa/server"
	cpuLimitCores = 0.2
	memLimitBytes = 180 << 20
)

// feed delivers n samples from node-1, one per probe period, each with a new
// measurement time, and evaluates after each.
func (r *rig) feed(n int, f func(at time.Time) []MetricSample) {
	r.t.Helper()
	for range n {
		r.advance(5 * time.Second)
		r.step(r.batch(node1, nil, f(r.now)...))
	}
}

// TestResourceTable is the ADR-006 D5 table, every row, at the sample count
// that opens an incident and one below it.
func TestResourceTable(t *testing.T) {
	tests := []struct {
		name    string
		samples func(at time.Time) []MetricSample
		target  string
		kind    string
		class   string
		// wantAt is the number of samples after which the incident must be
		// open; before that it must not be.
		wantAt int
	}{
		{
			name: "container CPU at 80% of the limit",
			samples: func(at time.Time) []MetricSample {
				return []MetricSample{containerSample(wire.MetricCPUUsageCores, 0.8*cpuLimitCores, at)}
			},
			target: cartContainer, kind: KindResourceCPU, class: CauseContainerCPU, wantAt: 3,
		},
		{
			name: "container memory at 90% of the limit",
			samples: func(at time.Time) []MetricSample {
				return []MetricSample{containerSample(wire.MetricMemWorkingSetBytes, 0.9*memLimitBytes, at)}
			},
			target: cartContainer, kind: KindResourceMem, class: CauseContainerMemory, wantAt: 3,
		},
		{
			name: "node CPU at 90%",
			samples: func(at time.Time) []MetricSample {
				return []MetricSample{nodeSample(node1, wire.MetricCPUUsageRatio, 0.90, at)}
			},
			target: node1, kind: KindResourceCPU, class: CauseNodeCPU, wantAt: 3,
		},
		{
			name: "node available memory under 10%",
			samples: func(at time.Time) []MetricSample {
				return []MetricSample{
					nodeSample(node1, wire.MetricMemTotalBytes, 3<<30, at),
					nodeSample(node1, wire.MetricMemAvailableBytes, 0.09*(3<<30), at),
				}
			},
			target: node1, kind: KindResourceMem, class: CauseNodeMemory, wantAt: 3,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.feed(tc.wantAt-1, tc.samples)
			if _, ok := r.incident(tc.target, tc.kind); ok {
				t.Fatalf("incident opened after %d samples, want %d (ADR-006 D5)", tc.wantAt-1, tc.wantAt)
			}
			r.feed(1, tc.samples)
			inc := r.mustIncident(tc.target, tc.kind)
			if inc.Severity != SeverityWarn {
				t.Errorf("severity %s, want warn: overload is WARN, shown apart from availability (ADR-006 D5)", inc.Severity)
			}
			if inc.Class != tc.class {
				t.Errorf("classification %q, want %q", inc.Class, tc.class)
			}
		})
	}
}

// TestResourceBelowThreshold checks that values under the threshold open
// nothing, however many samples arrive.
func TestResourceBelowThreshold(t *testing.T) {
	r := newRig(t)
	r.feed(6, func(at time.Time) []MetricSample {
		return []MetricSample{
			containerSample(wire.MetricCPUUsageCores, 0.79*cpuLimitCores, at),
			containerSample(wire.MetricMemWorkingSetBytes, 0.89*memLimitBytes, at),
			nodeSample(node1, wire.MetricCPUUsageRatio, 0.89, at),
			nodeSample(node1, wire.MetricMemTotalBytes, 3<<30, at),
			nodeSample(node1, wire.MetricMemAvailableBytes, 0.11*(3<<30), at),
		}
	})
	if n := r.countOpen(KindResourceCPU) + r.countOpen(KindResourceMem); n != 0 {
		t.Errorf("%d resource incidents opened below the thresholds", n)
	}
}

// TestResourceHysteresis is the ADR-006 D6 close row for resources: a lower
// threshold, held for two samples.
func TestResourceHysteresis(t *testing.T) {
	tests := []struct {
		name   string
		high   func(at time.Time) []MetricSample
		middle func(at time.Time) []MetricSample
		low    func(at time.Time) []MetricSample
		target string
		kind   string
	}{
		{
			name: "container CPU closes under 70%",
			high: func(at time.Time) []MetricSample {
				return []MetricSample{containerSample(wire.MetricCPUUsageCores, 0.85*cpuLimitCores, at)}
			},
			middle: func(at time.Time) []MetricSample {
				return []MetricSample{containerSample(wire.MetricCPUUsageCores, 0.75*cpuLimitCores, at)}
			},
			low: func(at time.Time) []MetricSample {
				return []MetricSample{containerSample(wire.MetricCPUUsageCores, 0.65*cpuLimitCores, at)}
			},
			target: cartContainer, kind: KindResourceCPU,
		},
		{
			name: "container memory closes under 80%",
			high: func(at time.Time) []MetricSample {
				return []MetricSample{containerSample(wire.MetricMemWorkingSetBytes, 0.95*memLimitBytes, at)}
			},
			middle: func(at time.Time) []MetricSample {
				return []MetricSample{containerSample(wire.MetricMemWorkingSetBytes, 0.85*memLimitBytes, at)}
			},
			low: func(at time.Time) []MetricSample {
				return []MetricSample{containerSample(wire.MetricMemWorkingSetBytes, 0.75*memLimitBytes, at)}
			},
			target: cartContainer, kind: KindResourceMem,
		},
		{
			name: "node CPU closes under 80%",
			high: func(at time.Time) []MetricSample {
				return []MetricSample{nodeSample(node1, wire.MetricCPUUsageRatio, 0.95, at)}
			},
			middle: func(at time.Time) []MetricSample {
				return []MetricSample{nodeSample(node1, wire.MetricCPUUsageRatio, 0.85, at)}
			},
			low: func(at time.Time) []MetricSample {
				return []MetricSample{nodeSample(node1, wire.MetricCPUUsageRatio, 0.75, at)}
			},
			target: node1, kind: KindResourceCPU,
		},
		{
			name: "node available memory closes at 20%",
			high: func(at time.Time) []MetricSample {
				return []MetricSample{
					nodeSample(node1, wire.MetricMemTotalBytes, 3<<30, at),
					nodeSample(node1, wire.MetricMemAvailableBytes, 0.05*(3<<30), at),
				}
			},
			middle: func(at time.Time) []MetricSample {
				return []MetricSample{
					nodeSample(node1, wire.MetricMemTotalBytes, 3<<30, at),
					nodeSample(node1, wire.MetricMemAvailableBytes, 0.15*(3<<30), at),
				}
			},
			low: func(at time.Time) []MetricSample {
				return []MetricSample{
					nodeSample(node1, wire.MetricMemTotalBytes, 3<<30, at),
					nodeSample(node1, wire.MetricMemAvailableBytes, 0.25*(3<<30), at),
				}
			},
			target: node1, kind: KindResourceMem,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.feed(3, tc.high)
			inc := r.mustIncident(tc.target, tc.kind)

			// Between the open and close thresholds: neither.
			r.feed(3, tc.middle)
			got := r.mustIncident(tc.target, tc.kind)
			if got.ID != inc.ID {
				t.Fatalf("incident %s replaced by %s between the thresholds", inc.ID, got.ID)
			}

			// One sample under the close threshold is not enough.
			r.feed(1, tc.low)
			if _, ok := r.incident(tc.target, tc.kind); !ok {
				t.Fatal("closed after one sample under the close threshold, want two")
			}
			r.feed(1, tc.low)
			if _, ok := r.incident(tc.target, tc.kind); ok {
				t.Error("still open after two samples under the close threshold")
			}
		})
	}
}

// TestNoLimitIsNotJudged is the ADR-006 D5 rule for a container without a
// limit: no ratio judgment, and the fact is reported rather than assumed away.
func TestNoLimitIsNotJudged(t *testing.T) {
	r := newRig(t)
	r.k8s.Pods[0].Containers[0].CPULimitCores = 0
	r.feed(4, func(at time.Time) []MetricSample {
		return []MetricSample{containerSample(wire.MetricCPUUsageCores, 10, at)}
	})
	if _, ok := r.incident(cartContainer, KindResourceCPU); ok {
		t.Error("a ratio incident opened for a container with no CPU limit")
	}
	if !r.hasObserver(ObserverNoLimit, cartContainer) {
		t.Error("no no_limit observer event")
	}
	n := 0
	for _, e := range r.all {
		if e.Reason == ObserverNoLimit {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d no_limit events, want 1", n)
	}
	var found bool
	for _, v := range r.st.Resources() {
		if v.Target == cartContainer && v.Metric == resourceCPU {
			found = true
			if !v.NoLimit {
				t.Error("resource view does not report the missing limit")
			}
		}
	}
	if !found {
		t.Error("no resource view for the container")
	}
}

// TestRepeatedSampleTimeIsOneSample is the ADR-006 D5 definition of a sample:
// the kubelet repeats a value until it refreshes (about every 6s, ADR-003 D3),
// and the same measurement time twice is one sample, not two.
func TestRepeatedSampleTimeIsOneSample(t *testing.T) {
	r := newRig(t)
	at := base.Add(time.Second)
	// Three batches, all carrying the same measured value and time.
	for range 3 {
		r.advance(5 * time.Second)
		r.step(r.batch(node1, nil, containerSample(wire.MetricCPUUsageCores, 0.9*cpuLimitCores, at)))
	}
	if _, ok := r.incident(cartContainer, KindResourceCPU); ok {
		t.Fatal("one repeated sample opened an incident that needs three")
	}
	// Two more with new measurement times finish the streak.
	r.feed(2, func(now time.Time) []MetricSample {
		return []MetricSample{containerSample(wire.MetricCPUUsageCores, 0.9*cpuLimitCores, now)}
	})
	if _, ok := r.incident(cartContainer, KindResourceCPU); !ok {
		t.Error("no incident after three samples with distinct measurement times")
	}
}

// TestResourceEvidenceCarriesPSI checks ADR-006 D5: psi and the limit are
// recorded next to the judgment and are never thresholds.
func TestResourceEvidenceCarriesPSI(t *testing.T) {
	r := newRig(t)
	r.feed(3, func(at time.Time) []MetricSample {
		return []MetricSample{
			containerSample(wire.MetricCPUUsageCores, 0.95*cpuLimitCores, at),
			{
				Kind:       wire.MetricTargetPod,
				Namespace:  "boutique",
				Pod:        "cartservice-aaa",
				Name:       wire.MetricCPUPSISomeAvg10,
				Value:      42.5,
				ObservedAt: at,
			},
		}
	})
	inc := r.mustIncident(cartContainer, KindResourceCPU)
	if !containsSubstring(inc.Evidence.Note, "psi some.avg10 42.50") {
		t.Errorf("evidence note %q does not carry the psi reading", inc.Evidence.Note)
	}
	if !containsSubstring(inc.Evidence.Note, "cpu 0.200 cores") {
		t.Errorf("evidence note %q does not carry the limit", inc.Evidence.Note)
	}
	if len(inc.Evidence.K8s) == 0 {
		t.Error("evidence carries no related Kubernetes state")
	}
}

// TestCPUAndMemoryAreSeparateIncidents is the ADR-006 D6 decision to key
// resource incidents on CPU and memory separately, because their open and
// close thresholds differ.
func TestCPUAndMemoryAreSeparateIncidents(t *testing.T) {
	r := newRig(t)
	r.feed(3, func(at time.Time) []MetricSample {
		return []MetricSample{
			containerSample(wire.MetricCPUUsageCores, 0.85*cpuLimitCores, at),
			containerSample(wire.MetricMemWorkingSetBytes, 0.95*memLimitBytes, at),
		}
	})
	cpu := r.mustIncident(cartContainer, KindResourceCPU)
	mem := r.mustIncident(cartContainer, KindResourceMem)
	if cpu.ID == mem.ID {
		t.Fatal("CPU and memory share one incident")
	}
	// Memory recovers while CPU stays high: only the memory incident closes.
	r.feed(2, func(at time.Time) []MetricSample {
		return []MetricSample{
			containerSample(wire.MetricCPUUsageCores, 0.85*cpuLimitCores, at),
			containerSample(wire.MetricMemWorkingSetBytes, 0.5*memLimitBytes, at),
		}
	})
	if _, ok := r.incident(cartContainer, KindResourceMem); ok {
		t.Error("memory incident still open after it recovered")
	}
	if _, ok := r.incident(cartContainer, KindResourceCPU); !ok {
		t.Error("CPU incident closed with the memory one")
	}
}
