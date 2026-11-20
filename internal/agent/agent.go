// Package agent implements the Agent heartbeat sender and the Hub connection
// state shown on GET /diag.
//
// There is no retry in this build: a failed attempt only updates the state and
// the next interval sends a fresh seq. Buffering, retry and Ack belong to
// TASK-002, so the seq gaps this build produces are not a loss metric
// (TASK-001 "Agent 전송 순서").
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Connection states reported as hub.state on GET /diag.
const (
	StateUnknown      = "unknown"      // nothing sent yet
	StateConnected    = "connected"    // last response was 200 applied
	StateNotApplied   = "not_applied"  // 200, but the Hub did not apply it
	StateDisconnected = "disconnected" // retryable failure: connect, timeout, 5xx
	StateRejected     = "rejected"     // 4xx
)

// Error kinds reported as hub.last_error_kind. DNS gets its own kind because
// ADR-001 D3 requires DNS-caused send failures to be recorded separately.
const (
	ErrorKindDNS        = "dns"
	ErrorKindConnect    = "connect"
	ErrorKindTimeout    = "timeout"
	ErrorKindHTTPStatus = "http_status"
	ErrorKindOther      = "other"
)

// Options configures a Sender.
type Options struct {
	HubURL        string
	AgentID       string
	BootID        string
	BootStartedAt time.Time
	AgentVersion  string
	Interval      time.Duration
	Timeout       time.Duration
	Now           func() time.Time
	Logger        *slog.Logger
	// Client is optional. New takes ownership of it and installs its own
	// redirect policy, so do not share it with other callers.
	Client *http.Client
}

// Status is the Hub connection state.
type Status struct {
	State               string
	LastAttemptAt       time.Time
	LastSuccessAt       time.Time
	LastSeq             uint64
	LastResult          string
	NotAppliedTotal     uint64
	ConsecutiveFailures uint64
	LastErrorKind       string
	LastError           string
}

// StatusView is Status as rendered on GET /diag. Times are RFC 3339 strings
// and a time that has not happened yet renders as "".
type StatusView struct {
	State               string `json:"state"`
	LastAttemptAt       string `json:"last_attempt_at"`
	LastSuccessAt       string `json:"last_success_at"`
	LastSeq             uint64 `json:"last_seq"`
	LastResult          string `json:"last_result"`
	NotAppliedTotal     uint64 `json:"not_applied_total"`
	ConsecutiveFailures uint64 `json:"consecutive_failures"`
	LastErrorKind       string `json:"last_error_kind"`
	LastError           string `json:"last_error"`
}

// View renders the status for the diagnostic API.
func (s Status) View() StatusView {
	return StatusView{
		State:               s.State,
		LastAttemptAt:       formatTime(s.LastAttemptAt),
		LastSuccessAt:       formatTime(s.LastSuccessAt),
		LastSeq:             s.LastSeq,
		LastResult:          s.LastResult,
		NotAppliedTotal:     s.NotAppliedTotal,
		ConsecutiveFailures: s.ConsecutiveFailures,
		LastErrorKind:       s.LastErrorKind,
		LastError:           s.LastError,
	}
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// Sender sends one heartbeat per interval from a single goroutine. Requests
// never overlap: the next attempt starts only after the previous one finished
// or timed out, and Timeout is validated to be below Interval.
type Sender struct {
	endpoint      string
	agentID       string
	bootID        string
	bootStartedAt time.Time
	agentVersion  string
	interval      time.Duration
	timeout       time.Duration
	now           func() time.Time
	log           *slog.Logger
	client        *http.Client

	// secrets are substrings that must never reach the diagnostic API or the
	// log: the raw Hub URL, its query and its userinfo (AC4).
	secrets []string

	mu     sync.Mutex
	seq    uint64
	status Status
}

// New returns a Sender. It fails only if the Hub URL cannot be joined with the
// receive path.
func New(opts Options) (*Sender, error) {
	endpoint, err := url.JoinPath(opts.HubURL, wire.Path)
	if err != nil {
		// The message must not contain the URL.
		return nil, errors.New("hub url cannot be joined with the batch path")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{}
	}
	// A heartbeat must never be redirected to another address. Go follows
	// redirects by default, and 307/308 preserve the POST body, so a
	// misconfigured or hostile Hub could steer batches elsewhere.
	// ErrUseLastResponse hands the 3xx response back instead of following it;
	// sendOnce then records it as an http_status failure.
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &Sender{
		endpoint:      endpoint,
		agentID:       opts.AgentID,
		bootID:        opts.BootID,
		bootStartedAt: opts.BootStartedAt,
		agentVersion:  opts.AgentVersion,
		interval:      opts.Interval,
		timeout:       opts.Timeout,
		now:           now,
		log:           log,
		client:        client,
		secrets:       secretsOf(opts.HubURL),
		status:        Status{State: StateUnknown},
	}, nil
}

// secretsOf lists the parts of the Hub URL that must not be printed.
func secretsOf(raw string) []string {
	var out []string
	u, err := url.Parse(raw)
	if err != nil {
		if raw != "" {
			out = append(out, raw)
		}
		return out
	}
	if u.RawQuery != "" {
		out = append(out, u.RawQuery)
	}
	if u.User != nil {
		out = append(out, u.User.String())
		if pw, ok := u.User.Password(); ok && pw != "" {
			out = append(out, pw)
		}
	}
	return out
}

// Status returns a copy of the current connection state.
func (s *Sender) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// Run sends a heartbeat immediately and then once per interval until ctx is
// cancelled.
func (s *Sender) Run(ctx context.Context) {
	t := time.NewTicker(s.interval)
	defer t.Stop()
	s.sendOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sendOnce(ctx)
		}
	}
}

func (s *Sender) sendOnce(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	attemptAt := s.now()

	s.mu.Lock()
	s.seq++
	seq := s.seq
	s.mu.Unlock()

	batch := wire.Batch{
		SchemaVersion: wire.SchemaVersion,
		AgentID:       s.agentID,
		BootID:        s.bootID,
		Seq:           seq,
		BootStartedAt: s.bootStartedAt,
		AgentTime:     attemptAt,
		AgentVersion:  s.agentVersion,
	}
	body, err := json.Marshal(batch)
	if err != nil {
		s.record(attemptAt, seq, StateDisconnected, "", ErrorKindOther, "encode batch", false)
		return
	}

	reqCtx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		s.record(attemptAt, seq, StateDisconnected, "", ErrorKindOther, "build request", false)
		return
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		kind, msg := s.classify(err)
		s.record(attemptAt, seq, StateDisconnected, "", kind, msg, false)
		// The URL is deliberately absent from this log line: *url.Error keeps
		// the request URL, and its query survives redaction of the password.
		s.log.Warn("heartbeat failed", "seq", seq, "error_kind", kind, "error", msg)
		return
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusOK:
		result := s.readResult(resp.Body)
		if result == string(wire.ResultApplied) {
			s.record(attemptAt, seq, StateConnected, result, "", "", true)
			s.log.Debug("heartbeat applied", "seq", seq)
			return
		}
		// Accepted but not reflected in the current state. last_success_at is
		// left alone so /diag cannot look healthy while the Hub is ignoring
		// this Agent (TASK-001 "응답 의미").
		s.record(attemptAt, seq, StateNotApplied, result, "", "", false)
		s.log.Warn("heartbeat not applied", "seq", seq, "result", result)
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		// Not followed, by the redirect policy set in New. A Hub that answers
		// with a redirect is misconfigured, so this is reported as a failure
		// rather than silently retried against the new location.
		drain(resp.Body)
		msg := fmt.Sprintf("status %d", resp.StatusCode)
		s.record(attemptAt, seq, StateDisconnected, "", ErrorKindHTTPStatus, msg, false)
		s.log.Warn("heartbeat redirected, not following",
			"seq", seq, "error_kind", ErrorKindHTTPStatus, "status", resp.StatusCode)
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		drain(resp.Body)
		msg := fmt.Sprintf("status %d", resp.StatusCode)
		s.record(attemptAt, seq, StateRejected, "", ErrorKindHTTPStatus, msg, false)
		s.log.Warn("heartbeat rejected", "seq", seq, "status", resp.StatusCode)
	default:
		drain(resp.Body)
		msg := fmt.Sprintf("status %d", resp.StatusCode)
		s.record(attemptAt, seq, StateDisconnected, "", ErrorKindHTTPStatus, msg, false)
		s.log.Warn("heartbeat failed", "seq", seq, "error_kind", ErrorKindHTTPStatus, "status", resp.StatusCode)
	}
}

// readResult reads the result out of the 200 body and keeps only the known
// values, so an unexpected body cannot put an arbitrary string into the
// diagnostic API. The rest of the response (exclusion counts, the probe
// target list) is ignored here: TASK-002 and TASK-006 read those.
//
// All four results are acked, which for this build means the attempt counts
// as a completed send with a known outcome (ADR-007 D3-1). Only "applied"
// means connected: "duplicate", "stale_seq" and "stale_boot" leave the Agent
// in not_applied, keeping the TASK-001 meaning of the two states intact.
func (s *Sender) readResult(r io.Reader) string {
	var decoded struct {
		Result string `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(r, 4096)).Decode(&decoded); err != nil {
		return "unknown"
	}
	if wire.Result(decoded.Result).Known() {
		return decoded.Result
	}
	return "unknown"
}

func drain(r io.Reader) { _, _ = io.Copy(io.Discard, io.LimitReader(r, 4096)) }

// record applies one attempt's outcome. applied resets the failure counter and
// advances last_success_at; every other outcome counts as a consecutive
// failure to reach an applied state.
func (s *Sender) record(attemptAt time.Time, seq uint64, state, result, errorKind, errorMsg string, applied bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.State = state
	s.status.LastAttemptAt = attemptAt
	s.status.LastSeq = seq
	s.status.LastResult = result
	s.status.LastErrorKind = errorKind
	s.status.LastError = errorMsg
	if applied {
		s.status.LastSuccessAt = attemptAt
		s.status.ConsecutiveFailures = 0
		return
	}
	if state == StateNotApplied {
		s.status.NotAppliedTotal++
	}
	s.status.ConsecutiveFailures++
}

// classify maps a transport error to a kind and a message with the URL
// stripped. http.Client wraps errors in *url.Error, whose text contains the
// request URL; the password is masked there but the query is not, so only the
// unwrapped inner error is reported (TASK-001 "/diag" notes, AC4).
func (s *Sender) classify(err error) (kind, msg string) {
	inner := err
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		inner = urlErr.Err
	}

	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr):
		// Checked first: a DNS failure may also be a timeout, and ADR-001 D3
		// wants it recorded as DNS.
		kind, msg = ErrorKindDNS, dnsErr.Error()
	default:
		var netErr net.Error
		var opErr *net.OpError
		switch {
		case errors.As(err, &netErr) && netErr.Timeout():
			kind, msg = ErrorKindTimeout, inner.Error()
		case errors.As(err, &opErr):
			kind, msg = ErrorKindConnect, opErr.Error()
		default:
			kind, msg = ErrorKindOther, inner.Error()
		}
	}
	return kind, s.scrub(msg)
}

// scrub is the last line of defence: if any secret part of the Hub URL still
// appears in a message, it is replaced before the message is stored or logged.
func (s *Sender) scrub(msg string) string {
	for _, secret := range s.secrets {
		if secret == "" {
			continue
		}
		msg = strings.ReplaceAll(msg, secret, "REDACTED")
	}
	return msg
}
