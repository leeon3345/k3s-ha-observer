package engine

import (
	"encoding/json"
	"time"
)

// Evidence is the judgment evidence ADR-006 D6 requires on every incident:
// the rule name, the threshold, the actual value, the per-point results and
// their times, and the related Kubernetes state. ADR-007 K3 bounds the stored
// row at 2KiB, so fit trims it rather than letting the store refuse it.
type Evidence struct {
	// Rule names the ADR rule that fired, for example "ADR-006 D2 DOWN".
	Rule string `json:"rule"`
	// Threshold is the configured value the rule compared against.
	Threshold string `json:"threshold"`
	// Actual is what was measured.
	Actual string `json:"actual"`
	// Points is the per-point result list ("지점별 결과"), one entry per Agent.
	Points []PointResult `json:"points,omitempty"`
	// ResultAt is the time of the newest result behind the judgment.
	ResultAt time.Time `json:"result_at,omitzero"`
	// K8s holds the related Kubernetes state lines (Pod Ready, restartCount,
	// Node Ready and when it changed).
	K8s []string `json:"k8s,omitempty"`
	// Note carries what the rule could not decide: "limit 없음",
	// "기준선 초기값", "캐시 낡음", the psi reading.
	Note string `json:"note,omitempty"`
	// Truncated says fit dropped something to stay inside the limit.
	Truncated bool `json:"truncated,omitempty"`
}

// PointResult is one Agent's contribution to a judgment.
type PointResult struct {
	Agent   string `json:"agent"`
	Outcome string `json:"outcome"`
	// Streak is how many consecutive results of that outcome this point has.
	Streak  int       `json:"streak"`
	ValueMS float64   `json:"value_ms,omitempty"`
	At      time.Time `json:"at,omitzero"`
}

// dedupePoints drops the entries that repeat an earlier (agent, outcome, at),
// keeping the first and the order. The input is not changed.
func dedupePoints(in []PointResult) []PointResult {
	if len(in) < 2 {
		return in
	}
	type key struct {
		agent, outcome string
		at             time.Time
	}
	seen := make(map[key]bool, len(in))
	out := make([]PointResult, 0, len(in))
	for _, p := range in {
		k := key{p.Agent, p.Outcome, p.At}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, p)
	}
	return out
}

func (e Evidence) clone() Evidence {
	e.Points = append([]PointResult(nil), e.Points...)
	e.K8s = append([]string(nil), e.K8s...)
	return e
}

// Size is the encoded length of the evidence, which is what ADR-007 K3's
// 2KiB bounds.
func (e Evidence) Size() int {
	b, err := json.Marshal(e)
	if err != nil {
		// Every field is a string, a number or a time: Marshal cannot fail.
		// Report something over any sane limit rather than claiming zero.
		return 1 << 20
	}
	return len(b)
}

// fit returns the evidence trimmed to max bytes. The per-point results go
// first, from the end, because they are the repeated part; then the note and
// the Kubernetes lines. Rule, threshold and actual value are the judgment
// itself and are only cut as a last resort.
func (e Evidence) fit(max int) Evidence {
	// The same result is not stored twice (TASK-017): the evidence of a node
	// lists the probes of every service on it, so one Agent's answer comes up
	// once per target.
	e.Points = dedupePoints(e.Points)
	if max <= 0 || e.Size() <= max {
		return e
	}
	out := e.clone()
	for len(out.Points) > 0 && out.Size() > max {
		out.Points = out.Points[:len(out.Points)-1]
		out.Truncated = true
	}
	for len(out.K8s) > 0 && out.Size() > max {
		out.K8s = out.K8s[:len(out.K8s)-1]
		out.Truncated = true
	}
	if out.Size() > max && out.Note != "" {
		out.Note = ""
		out.Truncated = true
	}
	// Still over: cut the free-form strings to the remaining room. The rule
	// name stays whole, since without it the row says nothing.
	if out.Size() > max {
		out.Actual = clip(out.Actual, 256)
		out.Threshold = clip(out.Threshold, 256)
		out.Truncated = true
	}
	for out.Size() > max && len(out.Actual) > 0 {
		out.Actual = clip(out.Actual, len(out.Actual)/2)
	}
	for out.Size() > max && len(out.Threshold) > 0 {
		out.Threshold = clip(out.Threshold, len(out.Threshold)/2)
	}
	if out.Size() > max {
		out.Rule = clip(out.Rule, max/2)
	}
	return out
}

func clip(s string, n int) string {
	if n < 0 {
		n = 0
	}
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func evidencePtr(e Evidence) *Evidence {
	c := e.clone()
	return &c
}

// evidencePtrOrNil copies the evidence behind p, or returns nil for nil.
func evidencePtrOrNil(p *Evidence) *Evidence {
	if p == nil {
		return nil
	}
	return evidencePtr(*p)
}
