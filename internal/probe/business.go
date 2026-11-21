package probe

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// RunBusiness makes the read-only business call on its own goroutine until
// ctx is done: GET / on the target marked for it, with the fixed session
// cookie (ADR-002 D1·D8).
//
// It is separate from Round because of its limit. The business call gets four
// seconds (ADR-002 D4) while a lap gets two, and ADR-006 D1 전제 3 requires
// that the connect and health results go out as soon as the lap ends rather
// than waiting for it. Running it here keeps the two apart: Round never waits
// on a business call, and a batch carries whatever business results have
// finished since the last one.
//
// The rate is fixed, not "sleep after finishing": a tick that arrives while
// the previous call is still running is skipped, which is what ADR-002 D4
// asks for. Skipping rather than queueing keeps a slow target from building
// up calls it is already too slow to answer.
//
// RunBusiness must be called at most once per Prober. With no Targets
// function it returns at once, since there is nothing to call.
func (p *Prober) RunBusiness(ctx context.Context) {
	if p.opts.Targets == nil {
		return
	}
	ticker := time.NewTicker(p.opts.BusinessInterval)
	defer ticker.Stop()

	// inFlight is true while a round of calls is running. This loop is the
	// only writer of true and the only reader, so what it reads cannot go
	// stale between the test and the store; the call goroutine only ever
	// clears it.
	var inFlight atomic.Bool
	var wg sync.WaitGroup

	for {
		select {
		case <-ctx.Done():
			// The calls in flight are bounded by ctx, so waiting for them
			// cannot outlast the Agent's shutdown timeout, and waiting is
			// what keeps a call from writing results after this returns.
			wg.Wait()
			return
		case <-ticker.C:
			if inFlight.Load() {
				p.log.Debug("business call skipped, the previous one is still running")
				continue
			}
			_, targets := p.opts.Targets()
			business := businessTargets(targets)
			if len(business) == 0 {
				continue
			}
			inFlight.Store(true)
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer inFlight.Store(false)
				p.businessRound(ctx, business)
			}()
		}
	}
}

// businessRound calls every business target once, concurrently, and keeps the
// results for TakeBusiness. There is one such target today (frontend), and
// running them concurrently keeps the round within one call's limit if the
// Hub ever marks more.
func (p *Prober) businessRound(ctx context.Context, targets []wire.Target) {
	observedAt := p.opts.Now().UTC()
	results := make([]wire.ProbeResult, len(targets))

	var wg sync.WaitGroup
	for i := range targets {
		wg.Add(1)
		go func(i int, t wire.Target) {
			defer wg.Done()
			out := p.businessCall(ctx, t)
			if out.err != nil {
				p.log.Debug("business call failed",
					"target", t.ID, "outcome", out.outcome, "err", out.err)
			}
			results[i] = wire.ProbeResult{
				TargetID:   t.ID,
				Kind:       wire.ProbeKindBusiness,
				ObservedAt: observedAt,
				ResponseMS: out.responseMS,
				Outcome:    out.outcome,
				HTTPStatus: out.httpStatus,
			}
		}(i, targets[i])
	}
	wg.Wait()

	if ctx.Err() != nil {
		// Shutting down. A failure the cancellation caused is not the
		// target's and is not reported as one, the same rule Round follows.
		results = keepSucceeded(results)
		if len(results) == 0 {
			return
		}
	}
	p.keepBusiness(results)
}

// TakeBusiness returns the business call results finished since the last call
// and forgets them, which is the Business function TASK-002 puts on a batch.
// It is safe to call from any goroutine.
func (p *Prober) TakeBusiness() []wire.ProbeResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.business) == 0 {
		return nil
	}
	out := p.business
	p.business = nil
	return out
}

// keepBusiness adds results for the next TakeBusiness, dropping the oldest
// once maxBusinessPending is reached.
func (p *Prober) keepBusiness(results []wire.ProbeResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.business = append(p.business, results...)
	if excess := len(p.business) - maxBusinessPending; excess > 0 {
		p.business = append(p.business[:0], p.business[excess:]...)
		p.dropped += uint64(excess)
		p.log.Warn("dropped the oldest business results",
			"dropped", excess, "dropped_total", p.dropped, "held", len(p.business))
	}
}

// DroppedBusiness is how many business results have been dropped for want of
// room, for the diagnostic API. It is a counter, not a gauge: it never
// decreases.
func (p *Prober) DroppedBusiness() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dropped
}

// businessTargets picks the targets the Hub marked for the business call
// (ADR-002 D1). There is one today; the Hub decides, not this package.
func businessTargets(targets []wire.Target) []wire.Target {
	var out []wire.Target
	for _, t := range targets {
		if t.Business {
			out = append(out, t)
		}
	}
	return out
}
