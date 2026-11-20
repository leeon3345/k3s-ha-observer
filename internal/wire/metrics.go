package wire

import (
	"math"
	"time"
)

// Metric target kinds. A sample names what it measured, not which node sent
// it: the node is the batch's agent_id (ADR-003 D4).
const (
	MetricTargetNode      = "node"
	MetricTargetPod       = "pod"
	MetricTargetContainer = "container"
)

// Metric names. The vocabulary is fixed here rather than passed through as a
// free-form string: the Hub stores samples under (target, name) and the
// dashboard reads the same names, so a typo on the Agent side must be a 400
// rather than a silently empty chart (TASK-004 Scope 1).
//
// The list is the minimum from TASK-004 Scope 1, built from ADR-003 D1.
// Adding a metric means adding it here and to metricNames in the same change.
const (
	// Node, from /proc and the kubelet Summary.
	MetricCPUUsageRatio     = "cpu_usage_ratio"
	MetricMemTotalBytes     = "mem_total_bytes"
	MetricMemAvailableBytes = "mem_available_bytes"
	MetricSwapUsedBytes     = "swap_used_bytes"
	MetricFSUsedBytes       = "fs_used_bytes"
	MetricFSCapacityBytes   = "fs_capacity_bytes"

	// Node and Pod network, cumulative counters from the kubelet Summary.
	MetricNetRxBytesTotal = "net_rx_bytes_total"
	MetricNetTxBytesTotal = "net_tx_bytes_total"

	// Pod network errors.
	MetricNetRxErrorsTotal = "net_rx_errors_total"
	MetricNetTxErrorsTotal = "net_tx_errors_total"

	// Pressure stall information, 10 second average.
	MetricCPUPSISomeAvg10 = "cpu_psi_some_avg10"

	// Container, from the kubelet Summary. The CPU value is the Agent's own
	// difference of the cumulative CPU time, not a kubelet instant value
	// (ADR-003 D3).
	MetricCPUUsageCores      = "cpu_usage_cores"
	MetricMemWorkingSetBytes = "mem_working_set_bytes"
)

// metricNames is the allowed (target kind, metric name) vocabulary.
var metricNames = map[string]map[string]struct{}{
	MetricTargetNode: {
		MetricCPUUsageRatio:     {},
		MetricMemTotalBytes:     {},
		MetricMemAvailableBytes: {},
		MetricSwapUsedBytes:     {},
		MetricFSUsedBytes:       {},
		MetricFSCapacityBytes:   {},
		MetricNetRxBytesTotal:   {},
		MetricNetTxBytesTotal:   {},
		MetricCPUPSISomeAvg10:   {},
	},
	MetricTargetPod: {
		MetricNetRxBytesTotal:  {},
		MetricNetTxBytesTotal:  {},
		MetricNetRxErrorsTotal: {},
		MetricNetTxErrorsTotal: {},
		MetricCPUPSISomeAvg10:  {},
	},
	MetricTargetContainer: {
		MetricCPUUsageCores:      {},
		MetricMemWorkingSetBytes: {},
	},
}

// interfaceMetrics are the node metrics that may name a network interface.
// The node has no total, only a list of interfaces, and which one counts is a
// setting (ADR-003 D1 V1), so the sample carries the name it was read from.
var interfaceMetrics = map[string]struct{}{
	MetricNetRxBytesTotal: {},
	MetricNetTxBytesTotal: {},
}

// ValidMetricName reports whether name is defined for this target kind.
func ValidMetricName(kind, name string) bool {
	names, ok := metricNames[kind]
	if !ok {
		return false
	}
	_, ok = names[name]
	return ok
}

// MetricTarget says what a sample measured. Which fields are set depends on
// Kind; validate enforces that, so the Hub does not have to guess whether an
// empty pod_uid means "node" or "lost it on the way" (ADR-003 D4).
type MetricTarget struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Pod       string `json:"pod,omitempty"`
	PodUID    string `json:"pod_uid,omitempty"`
	Container string `json:"container,omitempty"`
	Interface string `json:"interface,omitempty"`
}

// MetricSample is one measured value. The shape is a name and a value rather
// than a struct per target kind, so adding a metric does not change the schema
// and the Hub can store it under a time-series key directly (TASK-004 Q2).
type MetricSample struct {
	Target MetricTarget `json:"target"`
	Name   string       `json:"name"`
	Value  float64      `json:"value"`
	// ObservedAt is when the value was measured, not when it was sent: the
	// kubelet Summary's own timestamp, or the read time for a /proc value
	// (ADR-003 D3). The Hub keys its time series on it (ADR-001 D3).
	ObservedAt time.Time `json:"observed_at"`
}

// MetricsError says why this batch carries no metrics. ADR-003 D5 keeps the
// batch flowing when collection fails so the heartbeat survives, and the Hub
// records an observer error rather than reading a missing value as healthy.
type MetricsError struct {
	Kind   string `json:"kind"`
	Detail string `json:"detail,omitempty"`
}

// Metric collection failure kinds (ADR-003 D5). The kubelet ones keep the
// cause visible: an authorization failure is a deployment problem, a timeout
// may be the node itself.
const (
	MetricsErrorKubeletUnauthorized = "kubelet_unauthorized"
	MetricsErrorKubeletForbidden    = "kubelet_forbidden"
	MetricsErrorKubeletTimeout      = "kubelet_timeout"
	MetricsErrorKubeletTLS          = "kubelet_tls"
	MetricsErrorKubeletOther        = "kubelet_other"
	MetricsErrorProc                = "proc"
)

// MaxMetricsErrorDetailLen bounds the free-form detail. The Hub shows it on
// /diag and in logs, so it is length-bounded and printable-only.
const MaxMetricsErrorDetailLen = 256

var metricsErrorKinds = map[string]struct{}{
	MetricsErrorKubeletUnauthorized: {},
	MetricsErrorKubeletForbidden:    {},
	MetricsErrorKubeletTimeout:      {},
	MetricsErrorKubeletTLS:          {},
	MetricsErrorKubeletOther:        {},
	MetricsErrorProc:                {},
}

func (e *MetricsError) validate() error {
	if _, ok := metricsErrorKinds[e.Kind]; !ok {
		return invalid(ReasonInvalidMetricsErrorKind)
	}
	if len(e.Detail) > MaxMetricsErrorDetailLen || !printableASCII(e.Detail) {
		return invalid(ReasonInvalidMetricsErrorDetail)
	}
	return nil
}

// validate checks one sample. limit is the latest observed_at this build
// accepts, the same future bound the batch times get.
func (s *MetricSample) validate(limit time.Time) error {
	if _, ok := metricNames[s.Target.Kind]; !ok {
		return invalid(ReasonInvalidMetricTargetKind)
	}
	if !ValidMetricName(s.Target.Kind, s.Name) {
		return invalid(ReasonInvalidMetricName)
	}
	if err := s.Target.validate(s.Name); err != nil {
		return err
	}
	// Every metric in the current vocabulary is a ratio, a byte count, a core
	// count or a cumulative counter, so a negative value is a collection bug,
	// not a measurement: ADR-003 D3 has the Agent discard a negative CPU
	// difference instead of sending it. A non-finite value would also break
	// re-encoding, since JSON has no NaN.
	if math.IsNaN(s.Value) || math.IsInf(s.Value, 0) || s.Value < 0 {
		return invalid(ReasonInvalidMetricValue)
	}
	if s.ObservedAt.IsZero() {
		return invalid(ReasonMissingMetricObservedAt)
	}
	if s.ObservedAt.After(limit) {
		return invalid(ReasonMetricObservedAtInFuture)
	}
	return nil
}

// validate checks that exactly the identity fields this kind needs are set.
func (t *MetricTarget) validate(name string) error {
	switch t.Kind {
	case MetricTargetNode:
		if t.Namespace != "" || t.Pod != "" || t.PodUID != "" || t.Container != "" {
			return invalid(ReasonInvalidMetricTarget)
		}
	case MetricTargetPod:
		if !validName(t.Namespace, MaxNamespaceLen) || !validName(t.Pod, MaxNameLen) ||
			!ValidPodUID(t.PodUID) || t.Container != "" {
			return invalid(ReasonInvalidMetricTarget)
		}
	case MetricTargetContainer:
		if !validName(t.Namespace, MaxNamespaceLen) || !validName(t.Pod, MaxNameLen) ||
			!ValidPodUID(t.PodUID) || !validName(t.Container, MaxNameLen) {
			return invalid(ReasonInvalidMetricTarget)
		}
	default:
		return invalid(ReasonInvalidMetricTargetKind)
	}
	if t.Interface == "" {
		return nil
	}
	// An interface name belongs to a node network counter only. A Pod's
	// counters are the whole netns (ADR-003 D1), so naming an interface there
	// would claim a measurement the Agent cannot make.
	if t.Kind != MetricTargetNode {
		return invalid(ReasonInvalidMetricInterface)
	}
	if _, ok := interfaceMetrics[name]; !ok {
		return invalid(ReasonInvalidMetricInterface)
	}
	if !ValidInterfaceName(t.Interface) {
		return invalid(ReasonInvalidMetricInterface)
	}
	return nil
}
