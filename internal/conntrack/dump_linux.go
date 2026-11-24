//go:build linux

package conntrack

import (
	"context"
	"fmt"

	ct "github.com/ti-mo/conntrack"
)

// Dump reads the TCP entries of the conntrack table of the network namespace
// the process runs in. It sends one read-only netlink dump request and
// changes nothing: the options are nil, so the counters are not zeroed either
// (ZeroCounters would be a write).
//
// It needs CAP_NET_ADMIN and, on a Pod, hostNetwork to see the node's table
// (ADR-011 D5).
func Dump(ctx context.Context) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := ct.Dial(nil)
	if err != nil {
		return nil, fmt.Errorf("conntrack: open netlink: %w", err)
	}

	type result struct {
		flows []ct.Flow
		err   error
	}
	// Buffered, so the reader goroutine can finish after a cancelled Dump
	// returned.
	done := make(chan result, 1)
	go func() {
		flows, err := conn.Dump(nil)
		done <- result{flows, err}
	}()

	select {
	case r := <-done:
		closeErr := conn.Close()
		if r.err != nil {
			return nil, fmt.Errorf("conntrack: dump: %w", r.err)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("conntrack: close: %w", closeErr)
		}
		return fromFlows(r.flows), nil
	case <-ctx.Done():
		// Closing the socket ends the pending read; its error is the
		// cancellation already being reported.
		_ = conn.Close()
		return nil, ctx.Err()
	}
}
