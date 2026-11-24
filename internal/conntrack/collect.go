package conntrack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// maxTokenBytes bounds the token file read, as the Agent's does: a projected
// ServiceAccount token is a few hundred bytes.
const maxTokenBytes = 8192

// Options configures a Collector, the conntrack collector of ADR-011 D5.
type Options struct {
	// NodeName is this node's name, sent as agent_id (the same name the main
	// Agent uses, which is why the Hub keeps the two states apart).
	NodeName      string
	BootID        string
	BootStartedAt time.Time
	Version       string

	// HubURL is the Hub base URL (a clusterIP, no DNS, ADR-005 D1). The flow
	// path is added to it.
	HubURL string
	// TokenPath is the projected Hub-audience token, read again for every
	// request because kubelet rotates it in place (ADR-008 D5). Empty sends no
	// Authorization header, which a Hub with authentication on refuses.
	TokenPath string

	// Interval is the dump period (OBSERVER_CONNTRACK_INTERVAL, ADR-011 D1);
	// Timeout is the per-request limit towards the Hub and is below it.
	Interval time.Duration
	Timeout  time.Duration

	Filter Filter
	// MaxFlows and MaxBodyBytes default to the wire limits. MaxBodyBytes is
	// the Hub's flow body limit, read from the same setting as the Hub.
	MaxFlows     int
	MaxBodyBytes int64
	// EstablishedTimeoutS is nf_conntrack_tcp_timeout_established as read at
	// start, 0 if it could not be read.
	EstablishedTimeoutS uint32

	// Dump reads the table. It defaults to Dump.
	Dump   func(context.Context) ([]Entry, error)
	Client *http.Client
	Now    func() time.Time
	Logger *slog.Logger
}

// CollectorStatus is the collector's own state, for tests and the periodic log line.
type CollectorStatus struct {
	Dumps        uint64
	DumpFailures uint64
	Sent         uint64
	Applied      uint64
	SendFailures uint64
	LastSeq      uint64
	LastFlows    int
	LastDropped  int
	LastError    string
}

// Collector dumps the node's conntrack table every Interval, summarises it and
// sends the summary to the Hub. It keeps no queue: a flow batch is the whole
// table, so the next one replaces a lost one. What a lost batch takes with it
// is the New and Unanswered marks of that one dump; that is a known limit
// (TASK-014 Evidence "제한사항").
type Collector struct {
	o        Options
	log      *slog.Logger
	endpoint string

	mu     sync.Mutex
	mem    Memory
	seq    uint64
	status CollectorStatus
}

// New validates the options and returns a Collector.
func New(o Options) (*Collector, error) {
	if !wire.ValidAgentID(o.NodeName) {
		return nil, errors.New("conntrack: node name is not a valid agent_id")
	}
	if !wire.ValidBootID(o.BootID) {
		return nil, errors.New("conntrack: boot id is not valid")
	}
	if o.Interval <= 0 {
		return nil, errors.New("conntrack: interval must be positive")
	}
	if o.Timeout <= 0 || o.Timeout >= o.Interval {
		return nil, errors.New("conntrack: timeout must be positive and below the interval")
	}
	base := strings.TrimRight(o.HubURL, "/")
	if base == "" {
		return nil, errors.New("conntrack: hub url is required")
	}
	if o.MaxFlows <= 0 {
		o.MaxFlows = wire.MaxFlowsPerBatch
	}
	if o.MaxFlows > wire.MaxFlowsPerBatch {
		return nil, fmt.Errorf("conntrack: max flows %d is above the contract limit %d", o.MaxFlows, wire.MaxFlowsPerBatch)
	}
	if o.MaxBodyBytes <= 0 {
		o.MaxBodyBytes = wire.MaxFlowBodyBytes
	}
	if o.Dump == nil {
		o.Dump = Dump
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Client == nil {
		o.Client = &http.Client{
			Timeout: o.Timeout,
			// A redirect from the Hub is a misconfiguration; following it
			// would send the token to wherever it points.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	log := o.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Collector{o: o, log: log, endpoint: base + wire.FlowsPath}, nil
}

// Status returns a copy of the collector's state.
func (c *Collector) Status() CollectorStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

// Run dumps once at once and then every Interval until ctx is cancelled.
func (c *Collector) Run(ctx context.Context) {
	t := time.NewTicker(c.o.Interval)
	defer t.Stop()
	lastReport := c.o.Now()
	for {
		c.Step(ctx)
		if now := c.o.Now(); now.Sub(lastReport) >= time.Minute {
			lastReport = now
			s := c.Status()
			c.log.Info("conntrack collector",
				"dumps", s.Dumps, "dump_failures", s.DumpFailures,
				"sent", s.Sent, "applied", s.Applied, "send_failures", s.SendFailures,
				"last_seq", s.LastSeq, "last_flows", s.LastFlows, "last_dropped", s.LastDropped,
				"last_error", s.LastError)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Step makes one dump and one send. A failed dump sends nothing, so the Hub's
// silence timer runs and shows the node as "수집 중단" rather than a stale
// table looking current (ADR-011 D2).
func (c *Collector) Step(ctx context.Context) {
	entries, err := c.o.Dump(ctx)
	c.mu.Lock()
	c.status.Dumps++
	if err != nil {
		c.status.DumpFailures++
		c.status.LastError = "dump: " + err.Error()
		c.mu.Unlock()
		if ctx.Err() == nil {
			c.log.Warn("conntrack dump failed", "error", err.Error())
		}
		return
	}
	kept := c.o.Filter.Apply(entries)
	sum, next := Summarize(c.mem, kept, c.o.MaxFlows)
	c.mem = next
	c.seq++
	seq := c.seq
	c.mu.Unlock()

	batch := wire.FlowBatch{
		SchemaVersion:       wire.SchemaVersion,
		AgentID:             c.o.NodeName,
		BootID:              c.o.BootID,
		Seq:                 seq,
		BootStartedAt:       c.o.BootStartedAt,
		AgentTime:           c.o.Now(),
		AgentVersion:        c.o.Version,
		Baseline:            sum.Baseline,
		EstablishedTimeoutS: c.o.EstablishedTimeoutS,
		DroppedFlows:        sum.Dropped + sum.Skipped,
		Flows:               sum.Flows,
	}
	body, err := c.encode(&batch)
	c.mu.Lock()
	c.status.LastSeq = seq
	c.status.LastFlows = len(batch.Flows)
	c.status.LastDropped = batch.DroppedFlows
	c.mu.Unlock()
	if err != nil {
		c.fail("encode: " + err.Error())
		return
	}
	c.log.Debug("conntrack dump", "seq", seq, "entries", len(entries), "kept", len(kept),
		"flows", len(batch.Flows), "new", sum.New, "unanswered", sum.Unanswered, "baseline", sum.Baseline)
	c.send(ctx, body, seq)
}

// encode marshals the batch and, if the body is over the Hub's limit, drops
// the flows that matter least until it fits, counting them. A body over the
// limit would be answered 413 and cost the whole batch.
func (c *Collector) encode(b *wire.FlowBatch) ([]byte, error) {
	body, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	for int64(len(body)) > c.o.MaxBodyBytes && len(b.Flows) > 0 {
		prioritize(b.Flows)
		cut := len(b.Flows) / 10
		if cut < 1 {
			cut = 1
		}
		b.Flows = b.Flows[:len(b.Flows)-cut]
		b.DroppedFlows += cut
		if body, err = json.Marshal(b); err != nil {
			return nil, err
		}
	}
	if int64(len(body)) > c.o.MaxBodyBytes {
		return nil, errors.New("an empty batch is over the body limit")
	}
	return body, nil
}

func (c *Collector) fail(msg string) {
	c.mu.Lock()
	c.status.SendFailures++
	c.status.LastError = msg
	c.mu.Unlock()
	c.log.Warn("flow batch not delivered", "error", msg)
}

// send makes one attempt. There is no retry: the next dump carries a fresh
// table. The token is read for every request, and a token that cannot be read
// stops the request rather than sending it unauthenticated (ADR-008 D5).
func (c *Collector) send(ctx context.Context, body []byte, seq uint64) {
	token, err := c.readToken()
	if err != nil && c.o.TokenPath != "" {
		c.fail(err.Error())
		return
	}
	reqCtx, cancel := context.WithTimeout(ctx, c.o.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		c.fail("build request")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.o.Client.Do(req)
	if err != nil {
		// *url.Error keeps the request URL, so only the failure kind is kept.
		c.fail(classify(err))
		return
	}
	defer resp.Body.Close()

	c.mu.Lock()
	c.status.Sent++
	c.mu.Unlock()
	switch {
	case resp.StatusCode == http.StatusOK:
		var r wire.FlowResponse
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&r); err != nil || !r.Result.Known() {
			c.fail("hub answered 200 with an unreadable body")
			return
		}
		c.mu.Lock()
		if r.Result == wire.ResultApplied {
			c.status.Applied++
			c.status.LastError = ""
		}
		c.mu.Unlock()
		if r.Result != wire.ResultApplied {
			c.log.Warn("flow batch not applied", "seq", seq, "result", string(r.Result))
		}
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		c.fail(fmt.Sprintf("hub refused the credentials (status %d)", resp.StatusCode))
	default:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		c.fail(fmt.Sprintf("hub answered status %d", resp.StatusCode))
	}
}

// classify names a transport failure without the URL.
func classify(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "request timed out"
	case errors.Is(err, context.Canceled):
		return "request cancelled"
	default:
		return "request failed"
	}
}

// readToken reads the token file. The error names only the failure kind, so a
// log line cannot carry the token.
func (c *Collector) readToken() (string, error) {
	if c.o.TokenPath == "" {
		return "", errors.New("no token path configured")
	}
	f, err := os.Open(c.o.TokenPath)
	if err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			return "", errors.New("token file does not exist")
		case errors.Is(err, os.ErrPermission):
			return "", errors.New("token file is not readable")
		default:
			return "", errors.New("token file cannot be opened")
		}
	}
	defer f.Close()
	buf := make([]byte, maxTokenBytes)
	n, err := f.Read(buf)
	if err != nil && n == 0 {
		return "", errors.New("token file cannot be read")
	}
	token := strings.TrimSpace(string(buf[:n]))
	switch {
	case token == "":
		return "", errors.New("token file is empty")
	case strings.ContainsAny(token, "\r\n"):
		return "", errors.New("token file holds more than one line")
	}
	return token, nil
}
