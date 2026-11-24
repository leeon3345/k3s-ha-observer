//go:build !linux

package conntrack

import (
	"context"
	"errors"
)

// ErrUnsupported is returned by Dump on a platform without netlink conntrack.
var ErrUnsupported = errors.New("conntrack: reading the conntrack table needs Linux")

// Dump always fails here. The real implementation is in dump_linux.go; this
// file only lets the rest of the module build and test on a developer's Mac
// (ADR-010 Consequences).
func Dump(ctx context.Context) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, ErrUnsupported
}
