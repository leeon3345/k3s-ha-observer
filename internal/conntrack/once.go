package conntrack

import (
	"context"
	"fmt"
	"io"
	"time"
)

// DiagOptions are the inputs of RunOnce. The zero value of every field but
// Dump has a usable default, so a test replaces only what it needs.
type DiagOptions struct {
	// Dump reads the table. Defaults to Dump.
	Dump func(context.Context) ([]Entry, error)
	// StatusPath is the process status file. Defaults to /proc/self/status.
	StatusPath string
	// TimeoutPath is the established-timeout sysctl. Defaults to
	// EstablishedTimeoutPath.
	TimeoutPath string
	// Now measures the dump's duration. Defaults to time.Now.
	Now func() time.Time
}

// RunOnce is the diagnostic mode: it dumps the table once and prints counts
// and the facts S1 and S2 record (ADR-011 V14·V16, TASK-014 Scope 1). It
// prints no address and no port. A failed dump is printed too, then returned,
// so the caller exits non-zero and the failure is on record either way.
func RunOnce(ctx context.Context, w io.Writer, o DiagOptions) error {
	if o.Dump == nil {
		o.Dump = Dump
	}
	if o.StatusPath == "" {
		o.StatusPath = "/proc/self/status"
	}
	if o.TimeoutPath == "" {
		o.TimeoutPath = EstablishedTimeoutPath
	}
	if o.Now == nil {
		o.Now = time.Now
	}

	if _, err := fmt.Fprintln(w, "conntrack-diagnostic (counts only: no address, no port)"); err != nil {
		return err
	}

	if p, err := ReadProcStatus(o.StatusPath); err != nil {
		if _, werr := fmt.Fprintf(w, "process_status_error=%v\n", err); werr != nil {
			return werr
		}
	} else if err := WriteProcStatus(w, p); err != nil {
		return err
	}

	if secs, err := ReadEstablishedTimeout(o.TimeoutPath); err != nil {
		if _, werr := fmt.Fprintf(w, "sysctl_established_timeout_error=%v\n", err); werr != nil {
			return werr
		}
	} else if _, err := fmt.Fprintf(w, "sysctl_established_timeout_seconds=%d\n", secs); err != nil {
		return err
	}

	start := o.Now()
	entries, dumpErr := o.Dump(ctx)
	elapsed := o.Now().Sub(start)
	if dumpErr != nil {
		if _, err := fmt.Fprintf(w, "dump_ok=false\ndump_error=%v\n", dumpErr); err != nil {
			return err
		}
		return dumpErr
	}
	if _, err := fmt.Fprintf(w, "dump_ok=true\ndump_ms=%d\n", elapsed.Milliseconds()); err != nil {
		return err
	}
	return WriteStats(w, Tally(entries))
}
