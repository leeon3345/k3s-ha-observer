package agent

import (
	"sync"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// targetStore holds the probe target list the Hub last sent. The Hub never
// connects to an Agent (ADR-004 D2), so the list arrives on the 200 response
// of a batch and the Agent keeps using the last one it got, with or without a
// live Hub connection (ADR-002 D5).
//
// It is read by the batch loop and by the business call runner (TASK-006) and
// written by the sender, so every access takes the lock.
type targetStore struct {
	mu      sync.RWMutex
	version string
	list    []wire.Target
}

// apply records what a 200 response said about the target list. The Hub puts
// the list itself in the body only when its version differs from the one the
// batch reported, so a response with a version and a nil list means "you
// already have the current one" and must not clear what is held
// (ADR-002 D5).
//
// A nil list leaves the version alone as well, not just the list. Taking the
// version without the list would be unrecoverable: the Agent would report the
// new version on its next batch, the Hub would see its own version echoed
// back and never send the list again, and the Agent would keep probing the
// old one forever. The normal flow sends back the version the Agent already
// reported, so nothing is lost by ignoring it; a single Hub-side bug is what
// this guards against.
func (t *targetStore) apply(version string, list []wire.Target) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if list == nil {
		return
	}
	t.version = version
	t.list = list
}

// get returns the held version and a copy of the list. The copy keeps a
// caller from handing the slice to a prober that outlives the next update.
func (t *targetStore) get() (string, []wire.Target) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if len(t.list) == 0 {
		return t.version, nil
	}
	out := make([]wire.Target, len(t.list))
	copy(out, t.list)
	return t.version, out
}

// Targets returns the probe target list version and the list itself, for the
// business call runner of TASK-006. It is safe to call from any goroutine
// (Scope 5).
func (s *Sender) Targets() (version string, list []wire.Target) {
	return s.targets.get()
}
