package hub

import (
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/engine"
)

// TestClosedIncidentRecoveredAt is the TASK-013 E2-a dry-run case: the
// previous state has no recovery time, the close event has one, and the
// record must carry the event's — not the close time, which was 51 seconds
// later in the dry run.
func TestClosedIncidentRecoveredAt(t *testing.T) {
	opened := time.Date(2026, 11, 23, 13, 45, 29, 0, time.UTC)
	recovered := time.Date(2026, 11, 23, 13, 45, 35, 0, time.UTC)
	closedAt := time.Date(2026, 11, 23, 13, 46, 26, 0, time.UTC)
	earlier := time.Date(2026, 11, 23, 13, 45, 33, 0, time.UTC)

	prev := engine.Incident{
		ID:       "inc-000024",
		Key:      engine.IncidentKey{Target: "emailservice", Kind: engine.KindAvailability},
		Severity: engine.SeverityDown,
		OpenedAt: opened,
	}
	ev := func(rec time.Time) engine.Event {
		return engine.Event{
			At: closedAt, Type: engine.EventIncidentClosed,
			Kind: engine.KindAvailability, Target: "emailservice",
			IncidentID: "inc-000024", From: "down", To: "closed",
			RecoveredAt: rec,
		}
	}
	withState := prev
	withState.RecoveredAt = earlier

	tests := []struct {
		name string
		got  time.Time
		want time.Time
	}{
		{"state without, event with", closedFromState(prev, ev(recovered)).RecoveredAt, recovered},
		{"event wins over state", closedFromState(withState, ev(recovered)).RecoveredAt, recovered},
		{"state only", closedFromState(withState, ev(time.Time{})).RecoveredAt, earlier},
		{"neither: close time", closedFromState(prev, ev(time.Time{})).RecoveredAt, closedAt},
		{"event only record", closedFromEvent(ev(recovered)).RecoveredAt, recovered},
		{"event only record, no time", closedFromEvent(ev(time.Time{})).RecoveredAt, closedAt},
	}
	for _, tt := range tests {
		if !tt.got.Equal(tt.want) {
			t.Errorf("%s: recovered_at %s, want %s", tt.name, tt.got, tt.want)
		}
	}
	if got := closedFromState(prev, ev(recovered)).ClosedAt; !got.Equal(closedAt) {
		t.Errorf("closed_at %s, want %s", got, closedAt)
	}
}
