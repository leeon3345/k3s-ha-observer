package wire

import (
	"math"
	"time"
)

// Probe kinds (ADR-002 D1).
//
// Connect and health are measured on one connection but reported as two
// results, not one (TASK-004 Scope 1, 2026-11-20 decision). A single combined
// result cannot tell "connect timed out, so the path is blocked" from
// "connected, then health timed out, so the service is stuck": ADR-006 D3
// maps those to different causes. A failed connection yields the connect
// result alone; a successful one yields connect plus health.
const (
	ProbeKindConnect  = "connect"
	ProbeKindHealth   = "health"
	ProbeKindBusiness = "business"
)

// Probe outcomes (ADR-002 D1, classified by ADR-006 D3).
const (
	ProbeOutcomeOK         = "ok"
	ProbeOutcomeRefused    = "refused"
	ProbeOutcomeTimeout    = "timeout"
	ProbeOutcomeReset      = "reset"
	ProbeOutcomeNotServing = "not_serving"
	ProbeOutcomeHTTPStatus = "http_status"
	ProbeOutcomeError      = "error"
)

// Batch-level probe status (ADR-002 D5). Empty means the Agent did not report
// one, which is how an older Agent's batch reads.
const (
	ProbeStatusOK        = "ok"
	ProbeStatusNoTargets = "no_targets"
)

// MaxProbeMS bounds a reported duration. Probe timeouts are seconds
// (ADR-002 D4), so ten minutes is a garbage-value defence, not a deadline.
const MaxProbeMS = 600000

// probeOutcomes lists the outcomes each kind may report. The sets differ
// because the kinds observe different layers: there is no HTTP status at
// connect time, and a refusal cannot happen once the connection is up.
var probeOutcomes = map[string]map[string]struct{}{
	ProbeKindConnect: {
		ProbeOutcomeOK:      {},
		ProbeOutcomeRefused: {},
		ProbeOutcomeTimeout: {},
		ProbeOutcomeReset:   {},
		ProbeOutcomeError:   {},
	},
	ProbeKindHealth: {
		ProbeOutcomeOK:         {},
		ProbeOutcomeTimeout:    {},
		ProbeOutcomeReset:      {},
		ProbeOutcomeNotServing: {},
		ProbeOutcomeHTTPStatus: {},
		ProbeOutcomeError:      {},
	},
	ProbeKindBusiness: {
		ProbeOutcomeOK:         {},
		ProbeOutcomeTimeout:    {},
		ProbeOutcomeReset:      {},
		ProbeOutcomeHTTPStatus: {},
		ProbeOutcomeError:      {},
	},
}

// ProbeResult is one probe of one target from one Agent. TASK-008 stores it
// under (agent_id, target_id, kind) and TASK-009 judges on it.
type ProbeResult struct {
	// TargetID is the ID of the entry in the target list the Hub sent
	// (ADR-002 D5). The Agent copies it back rather than naming an address,
	// so the Hub does not have to match addresses to targets.
	TargetID string `json:"target_id"`
	Kind     string `json:"kind"`
	// ObservedAt is when this probe finished, on the Agent clock.
	ObservedAt time.Time `json:"observed_at"`
	// ConnectMS is the TCP connect time, on ProbeKindConnect only.
	// ResponseMS is the response time, on health and business only. Both are
	// measured with the Agent monotonic clock, so no cross-node clock
	// comparison enters them (ADR-002 D4).
	ConnectMS  float64 `json:"connect_ms,omitempty"`
	ResponseMS float64 `json:"response_ms,omitempty"`
	Outcome    string  `json:"outcome"`
	// HTTPStatus is the response status for an HTTP health or business call.
	// Zero means there was none.
	HTTPStatus int `json:"http_status,omitempty"`
}

func validProbeStatus(s string) bool {
	switch s {
	case "", ProbeStatusOK, ProbeStatusNoTargets:
		return true
	default:
		return false
	}
}

// validate checks one probe result. limit is the latest observed_at this
// build accepts, the same future bound the batch times get.
func (p *ProbeResult) validate(limit time.Time) error {
	if !ValidTargetID(p.TargetID) {
		return invalid(ReasonInvalidProbeTargetID)
	}
	outcomes, ok := probeOutcomes[p.Kind]
	if !ok {
		return invalid(ReasonInvalidProbeKind)
	}
	if _, ok := outcomes[p.Outcome]; !ok {
		return invalid(ReasonInvalidProbeOutcome)
	}
	if p.ObservedAt.IsZero() {
		return invalid(ReasonMissingProbeObservedAt)
	}
	if p.ObservedAt.After(limit) {
		return invalid(ReasonProbeObservedAtInFuture)
	}
	if !validDurationMS(p.ConnectMS) || !validDurationMS(p.ResponseMS) {
		return invalid(ReasonInvalidProbeTiming)
	}
	// Each kind reports its own duration field and leaves the other at zero.
	// Keeping them apart is what lets ADR-006 D3 read a connect time and a
	// response time as different measurements rather than one number whose
	// meaning depends on the kind.
	if p.Kind == ProbeKindConnect {
		if p.ResponseMS != 0 {
			return invalid(ReasonInvalidProbeTiming)
		}
	} else if p.ConnectMS != 0 {
		return invalid(ReasonInvalidProbeTiming)
	}
	if p.HTTPStatus != 0 && (p.HTTPStatus < 100 || p.HTTPStatus > 599) {
		return invalid(ReasonInvalidProbeHTTPStatus)
	}
	// A connect result never sees an HTTP response, and an outcome of
	// http_status has to say which status it means.
	if p.Kind == ProbeKindConnect && p.HTTPStatus != 0 {
		return invalid(ReasonInvalidProbeHTTPStatus)
	}
	if p.Outcome == ProbeOutcomeHTTPStatus && p.HTTPStatus == 0 {
		return invalid(ReasonInvalidProbeHTTPStatus)
	}
	return nil
}

func validDurationMS(ms float64) bool {
	if math.IsNaN(ms) || math.IsInf(ms, 0) {
		return false
	}
	return ms >= 0 && ms <= MaxProbeMS
}
