package hub

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/api"
	"github.com/leeon3345/k3s-ha-observer/internal/engine"
)

// transitionLines are the "incident transition" lines of the Hub's log.
func transitionLines(t *testing.T, f *fixture) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(f.logs.String(), "\n") {
		if !strings.Contains(line, `"incident transition"`) {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("a transition line is not JSON: %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

// TestSeverityStepIsLoggedWithItsEvidence is the TASK-017 follow-up: an
// incident that opens as Suspected and is then judged DOWN leaves one log line
// for the step, with the evidence the step was judged on. The incident itself
// keeps the evidence it opened with, and nothing else in the API or the
// database carries the step's evidence, so this line is what an experiment
// record can read.
func TestSeverityStepIsLoggedWithItsEvidence(t *testing.T) {
	f := startHub(t, nil)
	agents := threeAgents(f)
	f.warmUp(agents...)

	// One point fails: Suspected. No step yet, so no transition line.
	agents[0].failing["frontend"] = true
	f.round(agents...)
	f.round(agents...)
	f.round(agents...)
	inc, ok := f.frontendIncident()
	if !ok || inc.Severity != "suspected" {
		t.Fatalf("setup: frontend incident %+v (open %v), want suspected", inc, ok)
	}
	if got := transitionLines(t, f); len(got) != 0 {
		t.Fatalf("a transition line for the opening: %v", got)
	}
	openingRule := inc.Evidence.Rule

	// A second point fails: the same incident is judged DOWN.
	agents[1].failing["frontend"] = true
	for i := 0; i < 4; i++ {
		f.round(agents...)
	}
	down, _ := f.frontendIncident()
	if down.ID != inc.ID || down.Severity != "down" {
		t.Fatalf("setup: incident %s severity %s, want the same incident now down", down.ID, down.Severity)
	}
	// The incident keeps its opening evidence.
	if down.Evidence.Rule != openingRule {
		t.Errorf("the opening evidence changed: %q -> %q", openingRule, down.Evidence.Rule)
	}

	lines := transitionLines(t, f)
	if len(lines) != 1 {
		t.Fatalf("%d transition lines, want 1: %v", len(lines), lines)
	}
	l := lines[0]
	for key, want := range map[string]string{
		"incident_id": inc.ID, "target": "frontend", "kind": engine.KindAvailability,
		"from_severity": "suspected", "to_severity": "down", "level": "INFO", "component": "engine",
	} {
		if got, _ := l[key].(string); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	at, err := time.Parse(time.RFC3339Nano, l["at"].(string))
	if err != nil || at.Location() != time.UTC {
		t.Errorf("at = %v (%v), want an RFC 3339 time in UTC", l["at"], err)
	}
	ev, _ := l["evidence"].(map[string]any)
	if ev == nil {
		t.Fatalf("no evidence in the transition line: %v", l)
	}
	if rule, _ := ev["rule"].(string); !strings.Contains(rule, "DOWN") || rule == openingRule {
		t.Errorf("evidence rule = %q, want the rule that judged DOWN (not %q)", ev["rule"], openingRule)
	}
	if actual, _ := ev["actual"].(string); actual == "" {
		t.Errorf("evidence has no measured value: %v", ev)
	}
	if pts, _ := ev["points"].([]any); len(pts) == 0 {
		t.Errorf("evidence has no per-point results: %v", ev)
	}

	// The same structure as the incident's own evidence, inside the same bound.
	raw, _ := json.Marshal(ev)
	var back api.Evidence
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("the evidence is not an api.Evidence: %v", err)
	}
	if len(raw) > 2048 {
		t.Errorf("the evidence in the line is %d bytes, over the 2 KiB bound", len(raw))
	}

	// No address, port or token in the line.
	line := ""
	for _, s := range strings.Split(f.logs.String(), "\n") {
		if strings.Contains(s, `"incident transition"`) {
			line = s
		}
	}
	if m := regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`).FindString(line); m != "" {
		t.Errorf("an address in the transition line: %s", m)
	}
	if strings.Contains(strings.ToLower(line), "token") || strings.Contains(line, dashboardToken) {
		t.Errorf("a token in the transition line: %s", line)
	}
}
