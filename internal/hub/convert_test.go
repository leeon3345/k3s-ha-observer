package hub

import (
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
	"github.com/leeon3345/k3s-ha-observer/internal/collector"
	"github.com/leeon3345/k3s-ha-observer/internal/engine"
	"github.com/leeon3345/k3s-ha-observer/internal/k8s"
	"github.com/leeon3345/k3s-ha-observer/internal/store"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

func TestParseQuantity(t *testing.T) {
	tests := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"300m", 0.3, true},
		{"1", 1, true},
		{"0.5", 0.5, true},
		{"2", 2, true},
		{"180Mi", 180 << 20, true},
		{"128Mi", 128 << 20, true},
		{"1Gi", 1 << 30, true},
		{"64Ki", 64 << 10, true},
		{"1G", 1e9, true},
		{"500M", 5e8, true},
		{"1k", 1000, true},
		{"1e3", 1000, true},
		{"  250m ", 0.25, true},
		{"", 0, false},
		{"   ", 0, false},
		{"abc", 0, false},
		{"Mi", 0, false},
		{"-1", 0, false},
		{"12Qi", 0, false},
	}
	for _, tc := range tests {
		got, ok := parseQuantity(tc.in)
		if ok != tc.ok || (ok && !floatEq(got, tc.want)) {
			t.Errorf("parseQuantity(%q) = %v, %v; want %v, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func floatEq(a, b float64) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d <= 1e-9*max(1, abs(b))
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func TestAuthDelta(t *testing.T) {
	tests := []struct {
		name     string
		prev     collector.Counters
		cur      collector.Counters
		failures int
		unverif  bool
	}{
		{"no change", collector.Counters{}, collector.Counters{}, 0, false},
		{"401s and 403s add up",
			collector.Counters{UnauthenticatedTotal: 2, ForbiddenTotal: 1},
			collector.Counters{UnauthenticatedTotal: 5, ForbiddenTotal: 4}, 6, false},
		{"unavailable arms the guard",
			collector.Counters{AuthUnavailableTotal: 1},
			collector.Counters{AuthUnavailableTotal: 2}, 0, true},
		{"unavailable earlier does not",
			collector.Counters{AuthUnavailableTotal: 3},
			collector.Counters{AuthUnavailableTotal: 3}, 0, false},
		// Shutdown and table-full answers have counters of their own and must
		// not reach the engine as a verification problem (ADR-005 D1).
		{"shutting down and table full are not auth",
			collector.Counters{},
			collector.Counters{ShuttingDownTotal: 9, TableFullTotal: 9, StoreFullTotal: 9}, 0, false},
		{"a counter that went down is no change",
			collector.Counters{UnauthenticatedTotal: 9},
			collector.Counters{UnauthenticatedTotal: 2}, 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, u := authDelta(tc.prev, tc.cur)
			if f != tc.failures || u != tc.unverif {
				t.Errorf("authDelta = %d, %v; want %d, %v", f, u, tc.failures, tc.unverif)
			}
		})
	}
}

func TestToEngineProbe(t *testing.T) {
	at := time.Date(2026, 11, 22, 1, 2, 3, 0, time.UTC)
	tests := []struct {
		name string
		in   wire.ProbeResult
		want engine.ProbeResult
	}{
		{"connect reads connect_ms",
			wire.ProbeResult{TargetID: "ns/a:80", Kind: wire.ProbeKindConnect, ObservedAt: at, ConnectMS: 1.5, Outcome: wire.ProbeOutcomeOK},
			engine.ProbeResult{TargetID: "ns/a:80", Kind: wire.ProbeKindConnect, ObservedAt: at, DurationMS: 1.5, Outcome: wire.ProbeOutcomeOK}},
		{"health reads response_ms",
			wire.ProbeResult{TargetID: "ns/a:80", Kind: wire.ProbeKindHealth, ObservedAt: at, ResponseMS: 7, Outcome: wire.ProbeOutcomeHTTPStatus, HTTPStatus: 503},
			engine.ProbeResult{TargetID: "ns/a:80", Kind: wire.ProbeKindHealth, ObservedAt: at, DurationMS: 7, Outcome: wire.ProbeOutcomeHTTPStatus, HTTPStatus: 503}},
		{"business reads response_ms",
			wire.ProbeResult{TargetID: "ns/a:80", Kind: wire.ProbeKindBusiness, ObservedAt: at, ResponseMS: 23, Outcome: wire.ProbeOutcomeOK},
			engine.ProbeResult{TargetID: "ns/a:80", Kind: wire.ProbeKindBusiness, ObservedAt: at, DurationMS: 23, Outcome: wire.ProbeOutcomeOK}},
		{"failed connect keeps its outcome",
			wire.ProbeResult{TargetID: "ns/a:80", Kind: wire.ProbeKindConnect, ObservedAt: at, Outcome: wire.ProbeOutcomeRefused},
			engine.ProbeResult{TargetID: "ns/a:80", Kind: wire.ProbeKindConnect, ObservedAt: at, Outcome: wire.ProbeOutcomeRefused}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := toEngineProbe(tc.in); got != tc.want {
				t.Errorf("toEngineProbe = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestToEngineSampleNamesTheNodeByTheBatch(t *testing.T) {
	at := time.Date(2026, 11, 22, 1, 2, 3, 0, time.UTC)
	tests := []struct {
		name string
		in   wire.MetricSample
		want engine.MetricSample
	}{
		{"node sample",
			wire.MetricSample{Target: wire.MetricTarget{Kind: wire.MetricTargetNode}, Name: wire.MetricCPUUsageRatio, Value: 0.4, ObservedAt: at},
			engine.MetricSample{Kind: wire.MetricTargetNode, Node: "master-2", Name: wire.MetricCPUUsageRatio, Value: 0.4, ObservedAt: at}},
		{"node network sample keeps its interface",
			wire.MetricSample{Target: wire.MetricTarget{Kind: wire.MetricTargetNode, Interface: "enp0s1"}, Name: wire.MetricNetRxBytesTotal, Value: 9, ObservedAt: at},
			engine.MetricSample{Kind: wire.MetricTargetNode, Node: "master-2", Interface: "enp0s1", Name: wire.MetricNetRxBytesTotal, Value: 9, ObservedAt: at}},
		{"container sample",
			wire.MetricSample{Target: wire.MetricTarget{Kind: wire.MetricTargetContainer, Namespace: "ns", Pod: "p", PodUID: "u", Container: "c"}, Name: wire.MetricMemWorkingSetBytes, Value: 5, ObservedAt: at},
			engine.MetricSample{Kind: wire.MetricTargetContainer, Node: "master-2", Namespace: "ns", Pod: "p", Container: "c", Name: wire.MetricMemWorkingSetBytes, Value: 5, ObservedAt: at}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := toEngineSample("master-2", tc.in); got != tc.want {
				t.Errorf("toEngineSample = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestToEngineBatch(t *testing.T) {
	at := time.Date(2026, 11, 22, 1, 2, 3, 0, time.UTC)
	b := &wire.Batch{
		AgentID: "master-1", BootID: "b", Seq: 7, Attempt: 3, QueueWaitMS: 5200,
		Probes:  []wire.ProbeResult{{TargetID: "t", Kind: wire.ProbeKindHealth, ResponseMS: 4, Outcome: wire.ProbeOutcomeOK, ObservedAt: at}},
		Metrics: []wire.MetricSample{{Target: wire.MetricTarget{Kind: wire.MetricTargetNode}, Name: wire.MetricCPUUsageRatio, Value: 0.1, ObservedAt: at}},
	}
	tests := []struct {
		name  string
		event collector.BatchEvent
		check func(*testing.T, engine.Batch)
	}{
		{"applied", collector.BatchEvent{Batch: b, Result: wire.ResultApplied, Current: true}, func(t *testing.T, g engine.Batch) {
			if g.AgentID != "master-1" || g.BootID != "b" || g.Seq != 7 || g.Attempt != 3 || g.QueueWaitMS != 5200 {
				t.Errorf("envelope = %+v", g)
			}
			if len(g.Probes) != 1 || len(g.Samples) != 1 || g.MetricsError {
				t.Errorf("content = %+v", g)
			}
		}},
		// A duplicate, a stale batch and a late burst all reach the engine: it
		// counts every one as a heartbeat and judges "current" itself.
		{"duplicate", collector.BatchEvent{Batch: b, Result: wire.ResultDuplicate}, func(t *testing.T, g engine.Batch) {
			if g.AgentID != "master-1" || g.Seq != 7 {
				t.Errorf("duplicate dropped or changed: %+v", g)
			}
		}},
		{"stale boot", collector.BatchEvent{Batch: b, Result: wire.ResultStaleBoot}, func(t *testing.T, g engine.Batch) {
			if g.BootID != "b" {
				t.Errorf("stale boot changed: %+v", g)
			}
		}},
		{"metrics error", collector.BatchEvent{Batch: &wire.Batch{AgentID: "master-1", MetricsError: &wire.MetricsError{Kind: wire.MetricsErrorProc}}}, func(t *testing.T, g engine.Batch) {
			if !g.MetricsError || len(g.Samples) != 0 {
				t.Errorf("metrics error = %+v", g)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { tc.check(t, toEngineBatch(tc.event)) })
	}

	// toEngineInput keeps arrival order and skips an event with no batch.
	in := toEngineInput(inputSources{Batches: []collector.BatchEvent{
		{Batch: &wire.Batch{AgentID: "a", Seq: 1}}, {}, {Batch: &wire.Batch{AgentID: "b", Seq: 2}},
	}})
	if len(in.Batches) != 2 || in.Batches[0].AgentID != "a" || in.Batches[1].AgentID != "b" {
		t.Errorf("batches = %+v", in.Batches)
	}
}

func TestToEngineTargets(t *testing.T) {
	list := []wire.Target{
		{ID: "ns/adservice:9555", Service: "adservice"},
		{ID: "ns/cartservice:7070", Service: "cartservice"},
		{ID: "ns/frontend:80", Service: "frontend", Business: true},
		{ID: "ns/shippingservice:50051", Service: "shippingservice"},
	}
	got := toEngineTargets(list)
	if len(got) != 4 {
		t.Fatalf("len = %d, want 4", len(got))
	}
	byID := map[string]engine.TargetInfo{}
	for _, g := range got {
		byID[g.TargetID] = g
	}
	// Related is attached to the business target only, and only names that are
	// observed targets (productcatalogservice and the others are not here).
	if want := []string{"adservice", "cartservice"}; !reflect.DeepEqual(byID["ns/frontend:80"].Related, want) {
		t.Errorf("frontend Related = %v, want %v", byID["ns/frontend:80"].Related, want)
	}
	if !byID["ns/frontend:80"].Business || byID["ns/cartservice:7070"].Business {
		t.Errorf("Business flag wrong: %+v", got)
	}
	for _, id := range []string{"ns/adservice:9555", "ns/cartservice:7070", "ns/shippingservice:50051"} {
		if byID[id].Related != nil {
			t.Errorf("%s has Related %v, want none", id, byID[id].Related)
		}
		if byID[id].Service == "" {
			t.Errorf("%s lost its service name", id)
		}
	}
	if got := toEngineTargets(nil); got == nil || len(got) != 0 {
		t.Errorf("toEngineTargets(nil) = %v, want an empty non-nil list", got)
	}
}

func TestToEngineK8s(t *testing.T) {
	changed := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	owner := true
	_ = owner
	snap := k8s.Snapshot{
		Ready: true,
		Resources: []k8s.ResourceStatus{
			{Resource: "pods", Age: 2 * time.Second},
			{Resource: "services", Age: 4 * time.Second},
			{Resource: "nodes", Age: 1 * time.Second, Stale: true},
		},
		Nodes: []k8s.Node{
			{Metadata: k8s.ObjectMeta{Name: "master-1"}, Status: k8s.NodeStatus{Conditions: []k8s.Condition{
				{Type: "MemoryPressure", Status: "False"},
				{Type: "Ready", Status: "True", LastTransitionTime: &changed},
			}}},
			{Metadata: k8s.ObjectMeta{Name: "master-2"}, Status: k8s.NodeStatus{Conditions: []k8s.Condition{{Type: "Ready", Status: "Unknown"}}}},
			{Metadata: k8s.ObjectMeta{Name: "master-3"}},
		},
		Pods: []k8s.Pod{
			{
				Metadata: k8s.ObjectMeta{Name: "frontend-x", Namespace: "ns", UID: "u1"},
				Spec: k8s.PodSpec{NodeName: "master-3", Containers: []k8s.Container{
					{Name: "server", Resources: k8s.ResourceRequirements{Limits: map[string]string{"cpu": "200m", "memory": "128Mi"}}},
					{Name: "sidecar"},
					{Name: "garbled", Resources: k8s.ResourceRequirements{Limits: map[string]string{"cpu": "lots", "memory": ""}}},
				}},
				Status: k8s.PodStatus{
					Conditions:        []k8s.Condition{{Type: "Ready", Status: "False"}},
					ContainerStatuses: []k8s.ContainerStatus{{Name: "server", RestartCount: 2}, {Name: "sidecar", RestartCount: 1}},
				},
			},
			{Metadata: k8s.ObjectMeta{Name: "dns", Namespace: "kube-system", UID: "u2"}},
			{Metadata: k8s.ObjectMeta{Name: "loadgen", Namespace: "ns", UID: "u3"}, Spec: k8s.PodSpec{NodeName: "master-1"}},
		},
	}
	targets := []wire.Target{{Service: "frontend", Pods: []wire.TargetPod{{UID: "u1"}}}}
	got := toEngineK8s(snap, "ns", targets)

	if !got.Ready || !got.Stale || got.Age != 4*time.Second {
		t.Errorf("freshness = ready %v stale %v age %v, want true true 4s", got.Ready, got.Stale, got.Age)
	}
	wantNodes := []engine.NodeInfo{
		{Name: "master-1", Ready: "True", ChangedAt: changed},
		{Name: "master-2", Ready: "Unknown"},
		{Name: "master-3", Ready: ""},
	}
	if !reflect.DeepEqual(got.Nodes, wantNodes) {
		t.Errorf("nodes = %+v, want %+v", got.Nodes, wantNodes)
	}
	if len(got.Pods) != 2 {
		t.Fatalf("pods = %+v, want the two in the observed Namespace", got.Pods)
	}
	fe := got.Pods[0]
	if fe.Name != "frontend-x" || fe.Service != "frontend" || fe.Node != "master-3" || fe.Ready || fe.RestartCount != 3 {
		t.Errorf("frontend pod = %+v", fe)
	}
	wantContainers := []engine.ContainerInfo{
		{Name: "server", CPULimitCores: 0.2, MemLimitBytes: 128 << 20},
		{Name: "sidecar"},
		{Name: "garbled"},
	}
	if !reflect.DeepEqual(fe.Containers, wantContainers) {
		t.Errorf("containers = %+v, want %+v", fe.Containers, wantContainers)
	}
	if got.Pods[1].Name != "loadgen" || got.Pods[1].Service != "" {
		t.Errorf("a Pod no target lists must have no service: %+v", got.Pods[1])
	}
}

func TestRateOf(t *testing.T) {
	at := time.Date(2026, 11, 22, 1, 0, 0, 0, time.UTC)
	s := func(sec int, v float64) store.Sample {
		return store.Sample{ObservedAt: at.Add(time.Duration(sec) * time.Second), Value: v}
	}
	tests := []struct {
		name    string
		samples []store.Sample
		want    *float64
	}{
		{"none", nil, nil},
		{"one", []store.Sample{s(0, 10)}, nil},
		{"two", []store.Sample{s(0, 1000), s(5, 6000)}, ptr(1000)},
		{"only the last two count", []store.Sample{s(0, 0), s(5, 100000), s(10, 100500)}, ptr(100)},
		{"flat counter is a zero rate", []store.Sample{s(0, 7), s(5, 7)}, ptr(0)},
		// A counter that went down was reset: that interval is empty, not a
		// negative rate and not a made-up zero.
		{"reset", []store.Sample{s(0, 9000), s(5, 100)}, nil},
		{"same instant", []store.Sample{s(5, 1), s(5, 2)}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := rateOf(tc.samples)
			switch {
			case tc.want == nil && got != nil:
				t.Errorf("rateOf = %v, want nil", *got)
			case tc.want != nil && (got == nil || *got != *tc.want):
				t.Errorf("rateOf = %v, want %v", got, *tc.want)
			}
		})
	}
}

func TestPercentile(t *testing.T) {
	tests := []struct {
		in   []float64
		q    float64
		want float64
	}{
		{[]float64{5}, 0.95, 5},
		{[]float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 0.95, 10},
		{[]float64{10, 1, 5}, 0.5, 5},
		{[]float64{1, 2, 3, 4}, 0.95, 4},
	}
	for _, tc := range tests {
		if got := percentile(tc.in, tc.q); got != tc.want {
			t.Errorf("percentile(%v, %v) = %v, want %v", tc.in, tc.q, got, tc.want)
		}
	}
}

func TestTrimFloat(t *testing.T) {
	for in, want := range map[float64]string{90: "90", 87.5: "87.5", 0: "0", 60: "60", 33.333: "33.3", 100: "100"} {
		if got := trimFloat(in); got != want {
			t.Errorf("trimFloat(%v) = %q, want %q", in, got, want)
		}
	}
}

// --- feed ---

func TestFeedNeverBlocksAndCountsWhatItDrops(t *testing.T) {
	f := newFeed(8)
	var wg sync.WaitGroup
	done := make(chan struct{})
	go func() {
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 2000; i++ {
					f.offer(collector.BatchEvent{})
				}
			}()
		}
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("offer blocked with nobody draining the queue")
	}
	st := f.stats()
	if st.Queued != 8 || st.Capacity != 8 {
		t.Errorf("stats = %+v, want a full queue of 8", st)
	}
	if st.OfferedTotal+st.DroppedTotal != 16000 {
		t.Errorf("offered %d + dropped %d != 16000", st.OfferedTotal, st.DroppedTotal)
	}
	if st.OfferedTotal != 8 || st.DroppedTotal != 15992 {
		t.Errorf("offered %d dropped %d, want 8 and 15992", st.OfferedTotal, st.DroppedTotal)
	}
	if got := len(f.drain()); got != 8 {
		t.Errorf("drain = %d, want 8", got)
	}
	if got := f.drain(); got != nil {
		t.Errorf("a second drain = %v, want nothing", got)
	}
}

func TestFeedKeepsArrivalOrder(t *testing.T) {
	f := newFeed(0)
	if f.stats().Capacity != DefaultFeedCapacity {
		t.Errorf("capacity = %d, want the default", f.stats().Capacity)
	}
	for i := uint64(1); i <= 5; i++ {
		f.offer(collector.BatchEvent{Batch: &wire.Batch{Seq: i}})
	}
	for i, e := range f.drain() {
		if e.Batch.Seq != uint64(i+1) {
			t.Errorf("event %d has seq %d", i, e.Batch.Seq)
		}
	}
}

// --- incident book ---

func TestBookKeepsClosedIncidentsWithinTheCap(t *testing.T) {
	b := &book{}
	var list []Incident
	for i := 0; i < maxClosedIncidents+50; i++ {
		list = append(list, Incident{ID: strconv.Itoa(i), Open: false, ClosedAt: time.Unix(int64(1000+i), 0)})
	}
	b.restoreClosed(list)
	_, closed := b.counts()
	if closed != maxClosedIncidents {
		t.Fatalf("closed = %d, want the cap %d", closed, maxClosedIncidents)
	}
	// The oldest 50 were dropped.
	got := b.since(time.Unix(0, 0))
	if len(got) != maxClosedIncidents || got[0].ID != "50" {
		t.Errorf("oldest kept = %q (n=%d), want 50", got[0].ID, len(got))
	}
	// since filters on the close time.
	if n := len(b.since(time.Unix(int64(1000+maxClosedIncidents+40), 0))); n != 10 {
		t.Errorf("since(...) = %d, want the last 10", n)
	}
}

func TestToAPIIncidentAndClosedFromState(t *testing.T) {
	opened := time.Date(2026, 11, 22, 3, 0, 0, 0, time.UTC)
	recovered := opened.Add(40 * time.Second)
	closedAt := opened.Add(50 * time.Second)

	inc := engine.Incident{
		ID: "inc-000001", Key: engine.IncidentKey{Target: "frontend", Kind: engine.KindAvailability},
		Severity: engine.SeverityDown, MaxSeverity: engine.SeverityDown, Class: "process_stopped_or_no_backend",
		OpenedAt: opened, FirstSignalAt: opened.Add(-5 * time.Second), RecoveredAt: recovered,
		NodeIncidentID: "inc-000009", DependencyOf: []string{"checkout"}, AffectedServices: []string{"x"},
		Evidence: engine.Evidence{Rule: "ADR-006 D2 DOWN", Threshold: "2 points", Actual: "3 points",
			Points: []engine.PointResult{{Agent: "master-1", Outcome: "refused", Streak: 2, At: opened}}},
	}
	open := toAPIIncident(inc)
	if !open.Open || open.Kind != "availability" || open.Target != "frontend" || open.Severity != "down" ||
		open.ID != "inc-000001" || open.NodeIncidentID != "inc-000009" || !open.ClosedAt.IsZero() {
		t.Errorf("open incident = %+v", open)
	}
	if len(open.Evidence.Points) != 1 || open.Evidence.Points[0].Agent != "master-1" || open.Evidence.Rule != "ADR-006 D2 DOWN" {
		t.Errorf("evidence = %+v", open.Evidence)
	}

	// A close event (TASK-017): its Evidence is the incident's opening evidence,
	// unchanged, and the recovery judgment comes apart as RecoveryEvidence.
	ev := engine.Event{At: closedAt, Type: engine.EventIncidentClosed, Kind: "availability", Target: "frontend",
		IncidentID: "inc-000001", Evidence: &inc.Evidence,
		RecoveryEvidence: &engine.Evidence{Rule: "ADR-006 D6 close", Actual: "recovered"}}
	closed := closedFromState(inc, ev)
	if closed.Open || !closed.ClosedAt.Equal(closedAt) || !closed.RecoveredAt.Equal(recovered) || !closed.OpenedAt.Equal(opened) {
		t.Errorf("closed incident = %+v", closed)
	}
	if closed.Evidence.Rule != "ADR-006 D2 DOWN" {
		t.Errorf("the closed incident's evidence is no longer what it opened on: %+v", closed.Evidence)
	}
	if closed.RecoveryEvidence == nil || closed.RecoveryEvidence.Rule != "ADR-006 D6 close" || closed.RecoveryEvidence.Actual != "recovered" {
		t.Errorf("recovery evidence = %+v", closed.RecoveryEvidence)
	}

	// An incident the previous state did not know falls back to the event.
	bare := closedFromEvent(ev)
	if bare.Open || bare.ID != "inc-000001" || !bare.ClosedAt.Equal(closedAt) {
		t.Errorf("event-only incident = %+v", bare)
	}
	if bare.Evidence.Rule != "ADR-006 D2 DOWN" || bare.RecoveryEvidence == nil || bare.RecoveryEvidence.Rule != "ADR-006 D6 close" {
		t.Errorf("event-only evidence = %+v, recovery %+v", bare.Evidence, bare.RecoveryEvidence)
	}

	// (d) A close with no recovery evidence (the close rule gave none, or the
	// record is from before TASK-017) is an incident without that member, not
	// an error.
	plain := closedFromState(inc, engine.Event{At: closedAt, Type: engine.EventIncidentClosed, IncidentID: "inc-000001"})
	if plain.RecoveryEvidence != nil || plain.Evidence.Rule != "ADR-006 D2 DOWN" {
		t.Errorf("close without recovery evidence = %+v", plain)
	}
	if open.RecoveryEvidence != nil {
		t.Errorf("an open incident has recovery evidence: %+v", open.RecoveryEvidence)
	}
	// A previous incident with no recovery time yet (a node incident closes
	// in the evaluation that sees the second receipt) borrows the close time.
	inc.RecoveredAt = time.Time{}
	if got := closedFromState(inc, ev); !got.RecoveredAt.Equal(closedAt) {
		t.Errorf("RecoveredAt = %v, want the close time %v", got.RecoveredAt, closedAt)
	}
}

func TestBookCapsTheEventLog(t *testing.T) {
	b := &book{}
	var events []engine.Event
	for i := 0; i < maxEventLog+30; i++ {
		events = append(events, engine.Event{At: time.Unix(int64(i), 0), Type: engine.EventObserver})
	}
	st := engine.New(engine.Config{})
	b.update(st, st, events)
	got, oldest := b.eventsBetween(time.Unix(0, 0), time.Unix(1<<40, 0))
	if len(got) != maxEventLog {
		t.Fatalf("events = %d, want the cap %d", len(got), maxEventLog)
	}
	if !oldest.Equal(time.Unix(30, 0)) {
		t.Errorf("oldest = %v, want the 31st event", oldest)
	}
}

// The node and service views need no cluster: they are built from the engine
// state, the store and the heartbeat table.
func TestServiceStateWarnAndSince(t *testing.T) {
	now := time.Date(2026, 11, 22, 5, 0, 0, 0, time.UTC)
	st := engine.New(engine.Config{})
	in := viewInputs{
		Now: now, State: st, Store: store.New(store.Options{}),
		Targets: []wire.Target{{ID: "ns/frontend:80", Service: "frontend"}, {ID: "ns/cart:7070", Service: "cart"}},
		Open: []Incident{
			{ID: "inc-1", Kind: engine.KindLatency, Target: "frontend", Severity: api.SeverityWarn, Class: "latency"},
			{ID: "inc-2", Kind: engine.KindNode, Target: "master-1"},
		},
		PrevSince: map[string]sinceEntry{"cart": {State: api.StateUnknown, At: now.Add(-time.Hour)}},
	}
	svcs, since := buildServices(in, nil)
	if len(svcs) != 2 {
		t.Fatalf("services = %+v", svcs)
	}
	// Neither service has a verdict from the engine yet: unknown, and the node
	// incident belongs to no service.
	byName := map[string]api.Service{}
	for _, s := range svcs {
		byName[s.Name] = s
	}
	if byName["cart"].State != api.StateUnknown || byName["frontend"].State != api.StateUnknown {
		t.Errorf("states = %+v", byName)
	}
	if !reflect.DeepEqual(byName["frontend"].IncidentIDs, []string{"inc-1"}) || byName["cart"].IncidentIDs != nil {
		t.Errorf("incident ids: frontend %v, cart %v", byName["frontend"].IncidentIDs, byName["cart"].IncidentIDs)
	}
	// "since" survives a Step in which the state did not change and restarts
	// when it did.
	if !byName["cart"].Since.Equal(now.Add(-time.Hour)) {
		t.Errorf("cart since = %v, want the carried one", byName["cart"].Since)
	}
	if !since["frontend"].At.Equal(now) {
		t.Errorf("frontend since = %v, want now", since["frontend"].At)
	}
}
