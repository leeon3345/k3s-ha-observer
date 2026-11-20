package metrics

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// newTestCollector builds a collector with the required options filled in, for
// tests that do not talk to a kubelet.
func newTestCollector(t *testing.T, opts Options) *Collector {
	t.Helper()
	if opts.KubeletHost == "" {
		opts.KubeletHost = "10.0.0.1"
	}
	c, err := New(opts)
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	return c
}

// assertValidDetail checks that a collection failure is one the Hub accepts:
// a known kind, and a detail within the length and character limits
// (TASK-004 Scope 2).
func assertValidDetail(t *testing.T, collErr *wire.MetricsError) {
	t.Helper()
	batch := &wire.Batch{
		SchemaVersion: wire.SchemaVersion,
		AgentID:       "master-2",
		BootID:        "0123456789abcdef0123456789abcdef",
		Seq:           1,
		BootStartedAt: time.Now().Add(-time.Hour),
		AgentTime:     time.Now(),
		MetricsError:  collErr,
	}
	if err := batch.Validate(time.Now(), time.Minute); err != nil {
		t.Errorf("the Hub would reject this metrics_error (%+v): %v", collErr, err)
	}
}

func TestNewDefaults(t *testing.T) {
	t.Parallel()

	c, err := New(Options{KubeletHost: "10.0.0.11"})
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	if want := "https://10.0.0.11:10250" + SummaryPath; c.summaryURL != want {
		t.Errorf("summaryURL = %q, want %q", c.summaryURL, want)
	}
	if c.opts.TokenPath != DefaultTokenPath || c.opts.CAPath != DefaultCAPath {
		t.Errorf("token/CA paths = %q/%q, want the ServiceAccount paths", c.opts.TokenPath, c.opts.CAPath)
	}
	if c.opts.Interface != DefaultInterface {
		t.Errorf("Interface = %q, want %q", c.opts.Interface, DefaultInterface)
	}
	if c.opts.Interval != DefaultInterval || c.opts.Timeout != DefaultTimeout {
		t.Errorf("Interval/Timeout = %s/%s, want %s/%s",
			c.opts.Interval, c.opts.Timeout, DefaultInterval, DefaultTimeout)
	}
	if c.opts.ProcRoot != DefaultProcRoot {
		t.Errorf("ProcRoot = %q, want %q", c.opts.ProcRoot, DefaultProcRoot)
	}
	if c.opts.Now == nil || c.opts.Logger == nil {
		t.Error("Now or Logger was left nil")
	}
	// New reads no file and opens no connection, so a Collector exists even
	// with no ServiceAccount mounted (ADR-003 D5).
	samples, collErr := c.Latest()
	if samples != nil || collErr != nil {
		t.Errorf("Latest() before the first collection = (%+v, %+v), want (nil, nil)", samples, collErr)
	}
}

func TestNewIPv6Host(t *testing.T) {
	t.Parallel()

	c, err := New(Options{KubeletHost: "fd00::1", KubeletPort: 10250})
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	if want := "https://[fd00::1]:10250" + SummaryPath; c.summaryURL != want {
		t.Errorf("summaryURL = %q, want %q", c.summaryURL, want)
	}
}

func TestNewRejects(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		opts Options
		want string
	}{
		{name: "no host", opts: Options{}, want: "KubeletHost is required"},
		{
			name: "host is a URL",
			opts: Options{KubeletHost: "https://10.0.0.1:10250"},
			want: "must be a host",
		},
		{
			name: "host has a space",
			opts: Options{KubeletHost: "10.0.0.1 "},
			want: "must be a host",
		},
		{
			name: "port out of range",
			opts: Options{KubeletHost: "10.0.0.1", KubeletPort: 70000},
			want: "KubeletPort",
		},
		{
			name: "negative port",
			opts: Options{KubeletHost: "10.0.0.1", KubeletPort: -1},
			want: "KubeletPort",
		},
		{
			name: "interface name is not valid",
			opts: Options{KubeletHost: "10.0.0.1", Interface: "this-name-is-far-too-long"},
			want: "Interface",
		},
		{
			name: "negative interval",
			opts: Options{KubeletHost: "10.0.0.1", Interval: -time.Second},
			want: "Interval must be positive",
		},
		{
			name: "negative timeout",
			opts: Options{KubeletHost: "10.0.0.1", Timeout: -time.Second},
			want: "Timeout must be positive",
		},
		{
			name: "timeout not below interval",
			opts: Options{KubeletHost: "10.0.0.1", Interval: time.Second, Timeout: time.Second},
			want: "Timeout must be below Interval",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, err := New(tc.opts)
			if err == nil {
				t.Fatalf("New() = %+v, want an error mentioning %q", c, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("New() error = %q, want it to mention %q", err, tc.want)
			}
		})
	}
}

// TestCollectOnceCombinesBothPaths checks the mixed path end to end: node CPU
// and memory from /proc, everything else from the kubelet Summary
// (ADR-003 D1).
func TestCollectOnceCombinesBothPaths(t *testing.T) {
	t.Parallel()

	stub := newKubeletStub(t, serveFixture(t, "summary-t1.json"))
	c := collectorFor(t, stub, Options{
		ProcRoot:  filepath.Join("testdata", "proc-t1"),
		Interface: testIface,
		Now:       func() time.Time { return fixtureT1 },
	})

	c.collectOnce(context.Background())
	samples, collErr := c.Latest()
	if collErr != nil {
		t.Fatalf("Latest() error: %+v", collErr)
	}

	var fromProc, fromSummary int
	for _, s := range samples {
		switch s.Name {
		case wire.MetricMemTotalBytes, wire.MetricMemAvailableBytes, wire.MetricSwapUsedBytes, wire.MetricCPUUsageRatio:
			fromProc++
		default:
			fromSummary++
		}
	}
	// First round: /proc has no earlier CPU reading, so three memory values.
	if fromProc != 3 {
		t.Errorf("%d samples from /proc, want 3", fromProc)
	}
	if fromSummary == 0 {
		t.Error("no samples from the kubelet Summary")
	}
	assertBatchValid(t, samples)

	// Second round: the kubelet refreshed, and /proc has a baseline now.
	stub.setHandler(serveFixture(t, "summary-t2.json"))
	c.opts.ProcRoot = filepath.Join("testdata", "proc-t2")
	c.opts.Now = func() time.Time { return fixtureT2 }

	c.collectOnce(context.Background())
	samples, collErr = c.Latest()
	if collErr != nil {
		t.Fatalf("Latest() error on the second round: %+v", collErr)
	}
	var sawRatio, sawCores bool
	for _, s := range samples {
		switch s.Name {
		case wire.MetricCPUUsageRatio:
			sawRatio = true
			if !s.ObservedAt.Equal(fixtureT2) {
				t.Errorf("%s observed_at = %s, want the read time %s", s.Name, s.ObservedAt, fixtureT2)
			}
		case wire.MetricCPUUsageCores:
			sawCores = true
			if !s.ObservedAt.Equal(fixtureT2) {
				t.Errorf("%s observed_at = %s, want the Summary time %s", s.Name, s.ObservedAt, fixtureT2)
			}
		}
	}
	if !sawRatio {
		t.Errorf("no %s on the second round", wire.MetricCPUUsageRatio)
	}
	if !sawCores {
		t.Errorf("no %s on the second round", wire.MetricCPUUsageCores)
	}
	assertBatchValid(t, samples)
}

// TestCollectOncePrefersKubeletError checks which reason is reported when both
// paths fail: the kubelet one, because it loses every Pod and container
// sample.
func TestCollectOncePrefersKubeletError(t *testing.T) {
	t.Parallel()

	stub := newKubeletStub(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	c := collectorFor(t, stub, Options{ProcRoot: filepath.Join("testdata", "absent")})

	c.collectOnce(context.Background())
	samples, collErr := c.Latest()
	if collErr == nil {
		t.Fatal("Latest() reported no failure, want the kubelet one")
	}
	if collErr.Kind != wire.MetricsErrorKubeletForbidden {
		t.Errorf("kind = %q, want %q", collErr.Kind, wire.MetricsErrorKubeletForbidden)
	}
	if len(samples) != 0 {
		t.Errorf("got %d samples, want none: %+v", len(samples), samples)
	}
}

// TestCollectOnceProcErrorKeepsSummary checks the other half of ADR-003 D5: a
// /proc failure does not cost the kubelet samples, and the batch still carries
// a reason.
func TestCollectOnceProcErrorKeepsSummary(t *testing.T) {
	t.Parallel()

	stub := newKubeletStub(t, serveFixture(t, "summary-t1.json"))
	c := collectorFor(t, stub, Options{
		ProcRoot: filepath.Join("testdata", "absent"),
		Now:      func() time.Time { return fixtureT1 },
	})

	c.collectOnce(context.Background())
	samples, collErr := c.Latest()
	if collErr == nil || collErr.Kind != wire.MetricsErrorProc {
		t.Fatalf("Latest() error = %+v, want kind %q", collErr, wire.MetricsErrorProc)
	}
	if len(samples) == 0 {
		t.Fatal("a /proc failure dropped the kubelet samples too")
	}
	for _, s := range samples {
		if s.Name == wire.MetricMemTotalBytes {
			t.Errorf("unexpected /proc sample %s", s.Name)
		}
	}
	assertBatchValid(t, samples)
}

// TestCollectOnceKeepsLatestWhenStopping checks that the cancellation of a
// shutdown does not replace the published result with the failure it caused.
func TestCollectOnceKeepsLatestWhenStopping(t *testing.T) {
	t.Parallel()

	stub := newKubeletStub(t, serveFixture(t, "summary-t1.json"))
	c := collectorFor(t, stub, Options{
		ProcRoot: filepath.Join("testdata", "proc-t1"),
		Now:      func() time.Time { return fixtureT1 },
	})

	c.collectOnce(context.Background())
	before, beforeErr := c.Latest()
	if beforeErr != nil {
		t.Fatalf("Latest() error: %+v", beforeErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.collectOnce(ctx)

	after, afterErr := c.Latest()
	if afterErr != nil {
		t.Errorf("Latest() error after a cancelled round = %+v, want none", afterErr)
	}
	if len(after) != len(before) {
		t.Errorf("Latest() = %d samples after a cancelled round, want the earlier %d", len(after), len(before))
	}
}

// TestRunCollectsAndStops checks that Run collects before its first tick and
// returns when the context is done.
func TestRunCollectsAndStops(t *testing.T) {
	t.Parallel()

	stub := newKubeletStub(t, serveFixture(t, "summary-t1.json"))
	c := collectorFor(t, stub, Options{
		ProcRoot: filepath.Join("testdata", "proc-t1"),
		Interval: time.Hour, // long enough that only the first collection runs
		Timeout:  time.Second,
		Now:      func() time.Time { return fixtureT1 },
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()

	deadline := time.After(10 * time.Second)
	for {
		samples, collErr := c.Latest()
		if len(samples) > 0 {
			if collErr != nil {
				t.Errorf("Latest() error: %+v", collErr)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("Run did not collect within 10s")
		case <-time.After(10 * time.Millisecond):
		}
	}

	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the context was cancelled")
	}
}

// TestLatestReturnsCopies checks that a caller holding a result cannot change
// what the next caller sees.
func TestLatestReturnsCopies(t *testing.T) {
	t.Parallel()

	c := newTestCollector(t, Options{})
	c.publish(
		[]wire.MetricSample{{
			Target:     wire.MetricTarget{Kind: wire.MetricTargetNode},
			Name:       wire.MetricCPUUsageRatio,
			Value:      0.5,
			ObservedAt: fixtureT1,
		}},
		&wire.MetricsError{Kind: wire.MetricsErrorProc, Detail: "original"},
	)

	samples, collErr := c.Latest()
	samples[0].Value = 99
	collErr.Detail = "changed"

	samples2, collErr2 := c.Latest()
	if samples2[0].Value != 0.5 {
		t.Errorf("Latest() value = %v, want 0.5", samples2[0].Value)
	}
	if collErr2.Detail != "original" {
		t.Errorf("Latest() detail = %q, want %q", collErr2.Detail, "original")
	}
}

func TestSanitizeDetail(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain", in: "kubelet returned 403", want: "kubelet returned 403"},
		{name: "newline becomes a space", in: "a\nb", want: "a b"},
		{name: "tab becomes a space", in: "a\tb", want: "a b"},
		{name: "control bytes", in: "a\x00\x01b", want: "a  b"},
		{name: "non-ASCII", in: "aéb", want: "a  b"},
		{name: "trimmed", in: "  spaced  ", want: "spaced"},
		{name: "empty", in: "", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := sanitizeDetail(tc.in); got != tc.want {
				t.Errorf("sanitizeDetail(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	long := sanitizeDetail(strings.Repeat("x", wire.MaxMetricsErrorDetailLen*2))
	if len(long) != wire.MaxMetricsErrorDetailLen {
		t.Errorf("a long detail was cut to %d bytes, want %d", len(long), wire.MaxMetricsErrorDetailLen)
	}
	assertValidDetail(t, &wire.MetricsError{Kind: wire.MetricsErrorProc, Detail: long})
}
