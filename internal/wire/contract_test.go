package wire

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Times used by the testdata files. The examples are fixed documents, so they
// are validated against a fixed clock.
var (
	fileRecvTime = time.Date(2026, 11, 11, 3, 0, 5, 0, time.UTC)
	fileSkew     = time.Hour
)

// fullBatch is a batch carrying every TASK-004 field, used as the starting
// point of the rejection table below.
func fullBatch() Batch {
	b := validBatch()
	b.Attempt = 2
	b.QueueWaitMS = 5120
	b.TargetsVersion = "t-7"
	b.DroppedMetrics = 3
	b.ProbeStatus = ProbeStatusOK
	b.Metrics = []MetricSample{
		{
			Target:     MetricTarget{Kind: MetricTargetNode},
			Name:       MetricCPUUsageRatio,
			Value:      0.37,
			ObservedAt: recvTime,
		},
		{
			Target:     MetricTarget{Kind: MetricTargetNode, Interface: "enp0s1"},
			Name:       MetricNetRxBytesTotal,
			Value:      99812345,
			ObservedAt: recvTime,
		},
		{
			Target:     podTarget(),
			Name:       MetricNetTxBytesTotal,
			Value:      10240,
			ObservedAt: recvTime,
		},
		{
			Target:     containerTarget(),
			Name:       MetricCPUUsageCores,
			Value:      0.042,
			ObservedAt: recvTime,
		},
	}
	b.Probes = []ProbeResult{
		{
			TargetID:   "online-boutique/frontend:80",
			Kind:       ProbeKindConnect,
			ObservedAt: recvTime,
			ConnectMS:  1.8,
			Outcome:    ProbeOutcomeOK,
		},
		{
			TargetID:   "online-boutique/frontend:80",
			Kind:       ProbeKindHealth,
			ObservedAt: recvTime,
			ResponseMS: 12.5,
			Outcome:    ProbeOutcomeOK,
			HTTPStatus: 200,
		},
		{
			TargetID:   "online-boutique/frontend:80",
			Kind:       ProbeKindBusiness,
			ObservedAt: recvTime,
			ResponseMS: 184.25,
			Outcome:    ProbeOutcomeHTTPStatus,
			HTTPStatus: 500,
		},
	}
	return b
}

func podTarget() MetricTarget {
	return MetricTarget{
		Kind:      MetricTargetPod,
		Namespace: "online-boutique",
		Pod:       "frontend-5d9c6b7f4b-x2lkp",
		PodUID:    "1b4f0c2a-3d5e-4a6b-8c7d-9e0f1a2b3c4d",
	}
}

func containerTarget() MetricTarget {
	t := podTarget()
	t.Kind = MetricTargetContainer
	t.Container = "server"
	return t
}

// AC1: every example decodes, validates and re-encodes to the same document.
//
// The comparison is on the parsed JSON rather than on the bytes: the files are
// indented for reading, while encoding/json writes one line. Equality of the
// parsed documents is what the contract needs — no field is dropped, renamed
// or given a different value on the way through.
func TestTestdataRoundTrip(t *testing.T) {
	batches, err := filepath.Glob(filepath.Join("testdata", "batch-*.json"))
	if err != nil {
		t.Fatalf("Glob() = %v", err)
	}
	if len(batches) < 4 {
		t.Fatalf("found %d batch examples, want at least 4", len(batches))
	}
	for _, path := range batches {
		t.Run(filepath.Base(path), func(t *testing.T) {
			raw := readFile(t, path)
			var b Batch
			if err := json.Unmarshal(raw, &b); err != nil {
				t.Fatalf("Unmarshal() = %v", err)
			}
			if err := b.Validate(fileRecvTime, fileSkew); err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
			out, err := json.Marshal(b)
			if err != nil {
				t.Fatalf("Marshal() = %v", err)
			}
			assertSameJSON(t, raw, out)

			var again Batch
			if err := json.Unmarshal(out, &again); err != nil {
				t.Fatalf("Unmarshal(re-encoded) = %v", err)
			}
			if !reflect.DeepEqual(b, again) {
				t.Fatalf("round trip changed the batch:\n first = %+v\nsecond = %+v", b, again)
			}
		})
	}

	responses, err := filepath.Glob(filepath.Join("testdata", "response-*.json"))
	if err != nil {
		t.Fatalf("Glob() = %v", err)
	}
	if len(responses) == 0 {
		t.Fatal("found no response examples")
	}
	for _, path := range responses {
		t.Run(filepath.Base(path), func(t *testing.T) {
			raw := readFile(t, path)
			var r Response
			if err := json.Unmarshal(raw, &r); err != nil {
				t.Fatalf("Unmarshal() = %v", err)
			}
			if !r.Result.Known() {
				t.Fatalf("result = %q, not a known result", r.Result)
			}
			out, err := json.Marshal(r)
			if err != nil {
				t.Fatalf("Marshal() = %v", err)
			}
			assertSameJSON(t, raw, out)
		})
	}
}

// The heartbeat-only example is the TASK-001 format: a batch from before these
// fields existed must still validate and must not grow any of them on
// re-encoding (ADR-001 D3 "스키마", TASK-004 Q1).
func TestHeartbeatOnlyExampleStaysUnchanged(t *testing.T) {
	raw := readFile(t, filepath.Join("testdata", "batch-heartbeat-only.json"))
	var b Batch
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatalf("Unmarshal() = %v", err)
	}
	if err := b.Validate(fileRecvTime, fileSkew); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
	out, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	for _, key := range []string{
		"attempt", "queue_wait_ms", "targets_version", "dropped_metrics",
		"metrics", "metrics_error", "probes", "probe_status",
	} {
		if strings.Contains(string(out), key) {
			t.Errorf("re-encoded heartbeat contains %q: %s", key, out)
		}
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() = %v", err)
	}
	return raw
}

func assertSameJSON(t *testing.T, want, got []byte) {
	t.Helper()
	var wantAny, gotAny any
	if err := json.Unmarshal(want, &wantAny); err != nil {
		t.Fatalf("Unmarshal(want) = %v", err)
	}
	if err := json.Unmarshal(got, &gotAny); err != nil {
		t.Fatalf("Unmarshal(got) = %v", err)
	}
	if !reflect.DeepEqual(wantAny, gotAny) {
		t.Fatalf("documents differ\nwant = %s\n got = %s", want, got)
	}
}

// AC1: a batch holding every field validates.
func TestValidateAcceptsFullBatch(t *testing.T) {
	b := fullBatch()
	if err := b.Validate(recvTime, maxSkew); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

// AC2: every range, enum and count rule rejects with its own reason.
func TestValidateRejectsNewFields(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Batch)
		reason string
	}{
		{"attempt negative", func(b *Batch) { b.Attempt = -1 }, ReasonInvalidAttempt},
		{"queue wait negative", func(b *Batch) { b.QueueWaitMS = -1 }, ReasonInvalidQueueWait},
		{
			"targets version too long",
			func(b *Batch) { b.TargetsVersion = strings.Repeat("v", MaxTargetsVersionLen+1) },
			ReasonInvalidTargetsVersion,
		},
		{"targets version bad char", func(b *Batch) { b.TargetsVersion = "t 7" }, ReasonInvalidTargetsVersion},
		{"dropped metrics negative", func(b *Batch) { b.DroppedMetrics = -1 }, ReasonInvalidDroppedMetrics},

		{"too many metrics", func(b *Batch) { b.Metrics = repeatSample(b.Metrics[0], MaxMetricsPerBatch+1) }, ReasonTooManyMetrics},
		{"metric kind empty", func(b *Batch) { b.Metrics[0].Target.Kind = "" }, ReasonInvalidMetricTargetKind},
		{"metric kind unknown", func(b *Batch) { b.Metrics[0].Target.Kind = "cluster" }, ReasonInvalidMetricTargetKind},
		{"metric name unknown", func(b *Batch) { b.Metrics[0].Name = "cpu_usage" }, ReasonInvalidMetricName},
		{
			"metric name of another kind",
			func(b *Batch) { b.Metrics[0].Name = MetricCPUUsageCores },
			ReasonInvalidMetricName,
		},
		{
			"node sample names a pod",
			func(b *Batch) { b.Metrics[0].Target.Pod = "frontend-5d9c6b7f4b-x2lkp" },
			ReasonInvalidMetricTarget,
		},
		{
			"pod sample without pod uid",
			func(b *Batch) { b.Metrics[2].Target.PodUID = "" },
			ReasonInvalidMetricTarget,
		},
		{
			"pod sample with uppercase uid",
			func(b *Batch) { b.Metrics[2].Target.PodUID = "1B4F0C2A" },
			ReasonInvalidMetricTarget,
		},
		{
			"pod sample names a container",
			func(b *Batch) { b.Metrics[2].Target.Container = "server" },
			ReasonInvalidMetricTarget,
		},
		{
			"container sample without container",
			func(b *Batch) { b.Metrics[3].Target.Container = "" },
			ReasonInvalidMetricTarget,
		},
		{
			"namespace too long",
			func(b *Batch) { b.Metrics[2].Target.Namespace = strings.Repeat("n", MaxNamespaceLen+1) },
			ReasonInvalidMetricTarget,
		},
		{
			"interface on a pod sample",
			func(b *Batch) { b.Metrics[2].Target.Interface = "eth0" },
			ReasonInvalidMetricInterface,
		},
		{
			"interface on a non-network metric",
			func(b *Batch) { b.Metrics[0].Target.Interface = "enp0s1" },
			ReasonInvalidMetricInterface,
		},
		{
			"interface name too long",
			func(b *Batch) { b.Metrics[1].Target.Interface = strings.Repeat("e", MaxInterfaceNameLen+1) },
			ReasonInvalidMetricInterface,
		},
		{"metric value negative", func(b *Batch) { b.Metrics[0].Value = -0.1 }, ReasonInvalidMetricValue},
		{"metric value NaN", func(b *Batch) { b.Metrics[0].Value = math.NaN() }, ReasonInvalidMetricValue},
		{"metric value infinite", func(b *Batch) { b.Metrics[0].Value = math.Inf(1) }, ReasonInvalidMetricValue},
		{
			"metric observed_at missing",
			func(b *Batch) { b.Metrics[0].ObservedAt = time.Time{} },
			ReasonMissingMetricObservedAt,
		},
		{
			"metric observed_at beyond skew",
			func(b *Batch) { b.Metrics[0].ObservedAt = recvTime.Add(maxSkew + time.Second) },
			ReasonMetricObservedAtInFuture,
		},

		{
			"metrics error kind unknown",
			func(b *Batch) { b.MetricsError = &MetricsError{Kind: "kubelet_busy"} },
			ReasonInvalidMetricsErrorKind,
		},
		{
			"metrics error kind empty",
			func(b *Batch) { b.MetricsError = &MetricsError{} },
			ReasonInvalidMetricsErrorKind,
		},
		{
			"metrics error detail too long",
			func(b *Batch) {
				b.MetricsError = &MetricsError{
					Kind:   MetricsErrorKubeletTimeout,
					Detail: strings.Repeat("d", MaxMetricsErrorDetailLen+1),
				}
			},
			ReasonInvalidMetricsErrorDetail,
		},
		{
			"metrics error detail with a newline",
			func(b *Batch) {
				b.MetricsError = &MetricsError{Kind: MetricsErrorKubeletTLS, Detail: "bad\ncert"}
			},
			ReasonInvalidMetricsErrorDetail,
		},

		{"too many probes", func(b *Batch) { b.Probes = repeatProbe(b.Probes[0], MaxProbesPerBatch+1) }, ReasonTooManyProbes},
		{"probe target id empty", func(b *Batch) { b.Probes[0].TargetID = "" }, ReasonInvalidProbeTargetID},
		{"probe target id uppercase", func(b *Batch) { b.Probes[0].TargetID = "Online/Frontend:80" }, ReasonInvalidProbeTargetID},
		{
			"probe target id too long",
			func(b *Batch) { b.Probes[0].TargetID = strings.Repeat("t", MaxTargetIDLen+1) },
			ReasonInvalidProbeTargetID,
		},
		{"probe kind unknown", func(b *Batch) { b.Probes[0].Kind = "tcp" }, ReasonInvalidProbeKind},
		{"probe kind empty", func(b *Batch) { b.Probes[0].Kind = "" }, ReasonInvalidProbeKind},
		{"probe outcome unknown", func(b *Batch) { b.Probes[0].Outcome = "down" }, ReasonInvalidProbeOutcome},
		{
			"not_serving on a connect probe",
			func(b *Batch) { b.Probes[0].Outcome = ProbeOutcomeNotServing },
			ReasonInvalidProbeOutcome,
		},
		{
			"refused on a health probe",
			func(b *Batch) { b.Probes[1].Outcome = ProbeOutcomeRefused },
			ReasonInvalidProbeOutcome,
		},
		{
			"not_serving on a business probe",
			func(b *Batch) { b.Probes[2].Outcome = ProbeOutcomeNotServing },
			ReasonInvalidProbeOutcome,
		},
		{
			"probe observed_at missing",
			func(b *Batch) { b.Probes[0].ObservedAt = time.Time{} },
			ReasonMissingProbeObservedAt,
		},
		{
			"probe observed_at beyond skew",
			func(b *Batch) { b.Probes[0].ObservedAt = recvTime.Add(maxSkew + time.Second) },
			ReasonProbeObservedAtInFuture,
		},
		{"connect_ms negative", func(b *Batch) { b.Probes[0].ConnectMS = -1 }, ReasonInvalidProbeTiming},
		{"connect_ms NaN", func(b *Batch) { b.Probes[0].ConnectMS = math.NaN() }, ReasonInvalidProbeTiming},
		{"connect_ms above the bound", func(b *Batch) { b.Probes[0].ConnectMS = MaxProbeMS + 1 }, ReasonInvalidProbeTiming},
		{"response_ms on a connect probe", func(b *Batch) { b.Probes[0].ResponseMS = 5 }, ReasonInvalidProbeTiming},
		{"connect_ms on a health probe", func(b *Batch) { b.Probes[1].ConnectMS = 5 }, ReasonInvalidProbeTiming},
		{"http_status below 100", func(b *Batch) { b.Probes[1].HTTPStatus = 99 }, ReasonInvalidProbeHTTPStatus},
		{"http_status above 599", func(b *Batch) { b.Probes[1].HTTPStatus = 600 }, ReasonInvalidProbeHTTPStatus},
		{"http_status on a connect probe", func(b *Batch) { b.Probes[0].HTTPStatus = 200 }, ReasonInvalidProbeHTTPStatus},
		{
			"http_status outcome without a status",
			func(b *Batch) { b.Probes[2].HTTPStatus = 0 },
			ReasonInvalidProbeHTTPStatus,
		},
		{"probe status unknown", func(b *Batch) { b.ProbeStatus = "none" }, ReasonInvalidProbeStatus},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := fullBatch()
			tc.mutate(&b)
			err := b.Validate(recvTime, maxSkew)
			if err == nil {
				t.Fatalf("Validate() = nil, want reason %q", tc.reason)
			}
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("Validate() error type = %T, want *ValidationError", err)
			}
			if ve.Reason != tc.reason {
				t.Fatalf("reason = %q, want %q", ve.Reason, tc.reason)
			}
		})
	}
}

// The count limits are inclusive: exactly the limit passes, one more does not.
func TestValidateCountLimitsAreInclusive(t *testing.T) {
	b := fullBatch()
	b.Metrics = repeatSample(b.Metrics[0], MaxMetricsPerBatch)
	b.Probes = repeatProbe(b.Probes[0], MaxProbesPerBatch)
	if err := b.Validate(recvTime, maxSkew); err != nil {
		t.Fatalf("Validate() = %v, want nil at exactly the limits", err)
	}
}

// Both optional reports are accepted: no metrics with a reason (ADR-003 D5)
// and no probes because no target list ever arrived (ADR-002 D5).
func TestValidateAcceptsCollectionFailureReports(t *testing.T) {
	b := validBatch()
	b.MetricsError = &MetricsError{Kind: MetricsErrorKubeletUnauthorized, Detail: "401"}
	b.ProbeStatus = ProbeStatusNoTargets
	if err := b.Validate(recvTime, maxSkew); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

// AC3 at the contract level: a clock that stepped backwards while the Agent
// was running is reported, not rejected (ADR-005 D5). TASK-001 answered this
// batch with 400, which cost the node its heartbeat.
func TestClockWentBackwardIsAcceptedAndReported(t *testing.T) {
	b := validBatch()
	b.BootStartedAt = b.AgentTime.Add(time.Second)
	if err := b.Validate(recvTime, maxSkew); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
	if !b.ClockWentBackward() {
		t.Fatal("ClockWentBackward() = false, want true")
	}

	ok := validBatch()
	if ok.ClockWentBackward() {
		t.Fatal("ClockWentBackward() = true for boot_started_at before agent_time")
	}
}

// An Agent clock two minutes ahead is inside the ADR-005 D5 bound and is not
// a rejection any more.
func TestValidateAcceptsTwoMinutesOfSkew(t *testing.T) {
	b := validBatch()
	b.AgentTime = recvTime.Add(2 * time.Minute)
	if err := b.Validate(recvTime, time.Hour); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

func TestResultKnown(t *testing.T) {
	for _, r := range []Result{ResultApplied, ResultDuplicate, ResultStaleSeq, ResultStaleBoot} {
		if !r.Known() {
			t.Errorf("Known() = false for %q", r)
		}
	}
	for _, r := range []Result{"", "unknown", "APPLIED", "accepted_volatile"} {
		if r.Known() {
			t.Errorf("Known() = true for %q", r)
		}
	}
}

func TestValidMetricNameIsPerTargetKind(t *testing.T) {
	cases := []struct {
		kind, name string
		want       bool
	}{
		{MetricTargetNode, MetricCPUUsageRatio, true},
		{MetricTargetNode, MetricNetRxBytesTotal, true},
		{MetricTargetNode, MetricCPUUsageCores, false},
		{MetricTargetPod, MetricNetRxErrorsTotal, true},
		{MetricTargetPod, MetricMemWorkingSetBytes, false},
		{MetricTargetContainer, MetricMemWorkingSetBytes, true},
		{MetricTargetContainer, MetricCPUPSISomeAvg10, false},
		{"cluster", MetricCPUUsageRatio, false},
	}
	for _, c := range cases {
		if got := ValidMetricName(c.kind, c.name); got != c.want {
			t.Errorf("ValidMetricName(%q, %q) = %v, want %v", c.kind, c.name, got, c.want)
		}
	}
}

func repeatSample(s MetricSample, n int) []MetricSample {
	out := make([]MetricSample, n)
	for i := range out {
		out[i] = s
	}
	return out
}

func repeatProbe(p ProbeResult, n int) []ProbeResult {
	out := make([]ProbeResult, n)
	for i := range out {
		out[i] = p
	}
	return out
}
