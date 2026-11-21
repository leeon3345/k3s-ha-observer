package engine

import (
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// The engine's own view of a probe result and a metric sample. These are not
// the transport structs: the Hub-side fields the rules read are a small subset
// of wire.ProbeResult and wire.MetricSample, and TASK-009 keeps the engine's
// input in the engine's own types so a transport field added later does not
// reach into the rules (Task "패키지" note).
//
// The vocabularies, though, are the transport's: the outcome strings that
// ADR-006 D3 classifies on and the metric names that ADR-006 D5 judges are
// the wire contract (TASK-004), so the constants come from there rather than
// being spelled again here, where the two copies could drift apart.

// ProbeResult is one probe of one target from one Agent.
type ProbeResult struct {
	// TargetID names an entry of the target list (ADR-002 D5).
	TargetID string
	// Kind is wire.ProbeKindConnect, ProbeKindHealth or ProbeKindBusiness.
	Kind string
	// Outcome is one of the wire.ProbeOutcome* values.
	Outcome string
	// DurationMS is the connect time for a connect result and the response
	// time for a health or business result: wire reports them in two fields
	// because a result carries only one of them, and the engine reads
	// whichever this kind measured.
	DurationMS float64
	// HTTPStatus is the response status of an HTTP health or business call,
	// zero if there was none.
	HTTPStatus int
	// ObservedAt is the Agent's own clock. It is evidence only. No rule
	// compares it with the Hub clock (ADR-006 D1, ADR-005 D5).
	ObservedAt time.Time
}

// ok reports whether this result is a success.
func (p ProbeResult) ok() bool { return p.Outcome == wire.ProbeOutcomeOK }

// MetricSample is one measured value from one Agent.
type MetricSample struct {
	// Kind is wire.MetricTargetNode, MetricTargetPod or MetricTargetContainer.
	Kind string
	// Node is the node the sample was measured on: the batch's agent_id
	// (ADR-003 D4). It names the resource target of a node metric.
	Node      string
	Namespace string
	Pod       string
	Container string
	// Interface is the network interface a node counter was read from
	// (ADR-003 D1). It keeps two interfaces of one node in two series.
	Interface string
	// Name is one of the wire.Metric* names.
	Name  string
	Value float64
	// ObservedAt is the measurement time: the kubelet Summary's own timestamp
	// or the /proc read time (ADR-003 D3). It is the sample's identity —
	// ADR-006 D5 counts a sample only when its measurement time is new —
	// so a kubelet value repeated across two batches is one sample.
	ObservedAt time.Time
}

// seriesKey identifies one time series for the latest-value table. The target
// string is prefixed by kind so a node and a Pod of the same name cannot
// collide.
type seriesKey struct {
	Target string
	Name   string
}

func nodeSeries(node string) string { return "node:" + node }

func nodeInterfaceSeries(node, iface string) string {
	if iface == "" {
		return nodeSeries(node)
	}
	return "node:" + node + "/if:" + iface
}

func podSeries(namespace, pod string) string { return "pod:" + namespace + "/" + pod }

func containerSeries(namespace, pod, container string) string {
	return "container:" + namespace + "/" + pod + "/" + container
}

// sampleValue is the newest value of one series.
type sampleValue struct {
	Value      float64
	ObservedAt time.Time
}
