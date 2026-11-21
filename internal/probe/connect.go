package probe

import (
	"context"
	"errors"
	"net"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// dialTCP opens a fresh TCP connection to addr and reports how long it took.
// Every probe uses a new connection: a reused one has no connect time to
// measure (ADR-002 D1).
//
// The duration comes from the monotonic clock, so no wall-clock step enters a
// measurement (ADR-002 D4). On failure it is the time spent until the failure,
// which is what makes a two second timeout visible as a two second connect.
func dialTCP(ctx context.Context, addr string) (net.Conn, float64, error) {
	start := time.Now()
	// Not DialTimeout: the deadline is the caller's context, which also
	// carries the lap deadline TASK-002 sets.
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	elapsed := millis(time.Since(start))
	if err != nil {
		return nil, elapsed, err
	}
	return conn, elapsed, nil
}

// classifyConnect maps a dial error to a wire connect outcome
// (ADR-002 D1 "실패 종류", classified by ADR-006 D3).
//
// The distinction that matters is refused against timeout: a refusal means
// the kernel answered and nothing is listening, while a timeout means nothing
// answered at all, and ADR-006 D3 reads those as different causes.
func classifyConnect(err error) string {
	switch {
	case err == nil:
		return wire.ProbeOutcomeOK
	case isTimeout(err):
		return wire.ProbeOutcomeTimeout
	case errors.Is(err, syscall.ECONNREFUSED):
		return wire.ProbeOutcomeRefused
	case errors.Is(err, syscall.ECONNRESET):
		return wire.ProbeOutcomeReset
	default:
		return wire.ProbeOutcomeError
	}
}

// classifyResponse maps an error from a health or business call to a wire
// outcome. A refusal cannot happen here: the connection is already up, so the
// kinds that run on it do not have that outcome (wire probeOutcomes).
func classifyResponse(err error) string {
	switch {
	case err == nil:
		return wire.ProbeOutcomeOK
	case isTimeout(err):
		return wire.ProbeOutcomeTimeout
	case errors.Is(err, syscall.ECONNRESET), errors.Is(err, net.ErrClosed):
		return wire.ProbeOutcomeReset
	default:
		return wire.ProbeOutcomeError
	}
}

// isTimeout reports whether err is the probe limit expiring rather than the
// target answering with a failure. The three forms all reach here: the
// context deadline on its own, a net.Error that timed out, and the socket
// deadline the transport sets from the context.
func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// singleConn hands one already-opened connection to an http.Transport and
// refuses to open a second. The connect time is measured before the transport
// is built (ADR-002 D1 "한 연결에서 함께 잰다"), so the transport must use that
// connection and must not dial one of its own: a second connection would be
// a second, unmeasured connect and would leave a socket behind.
type singleConn struct {
	mu   sync.Mutex
	conn net.Conn
}

// errNoSpareConn is returned to the transport if it asks for another
// connection. It surfaces as the call's error, where classifyResponse reports
// it as an error outcome rather than as a target failure.
var errNoSpareConn = errors.New("probe: the probe connection is already in use")

// dial gives out the connection once.
func (s *singleConn) dial(_ context.Context, _, _ string) (net.Conn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return nil, errNoSpareConn
	}
	conn := s.conn
	s.conn = nil
	return conn, nil
}
