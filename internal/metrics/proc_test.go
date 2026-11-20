package metrics

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// readFixture reads a testdata file. The /proc fixtures follow the structure
// review-log §6.2 V2 measured: MemTotal 3027488 kB and three per-CPU lines.
func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", path))
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	return data
}

func TestParseProcStat(t *testing.T) {
	t.Parallel()

	// The aggregate line of proc-t1/stat:
	// user 100000, nice 2000, system 30000, idle 900000, iowait 5000,
	// irq 0, softirq 1000, steal 0. The guest columns are not counted.
	const (
		wantTotal = 100000 + 2000 + 30000 + 900000 + 5000 + 0 + 1000 + 0
		wantIdle  = 900000 + 5000
	)

	tests := []struct {
		name      string
		in        string
		wantTotal uint64
		wantIdle  uint64
		wantCPUs  int
		wantErr   bool
	}{
		{
			name:      "fixture t1",
			in:        string(readFixture(t, "proc-t1/stat")),
			wantTotal: wantTotal,
			wantIdle:  wantIdle,
			wantCPUs:  3,
		},
		{
			name:      "aggregate line only",
			in:        "cpu  1 2 3 4 5 6 7 8\n",
			wantTotal: 36,
			wantIdle:  9,
			wantCPUs:  0,
		},
		{
			name:      "guest columns are ignored",
			in:        "cpu  1 2 3 4 5 6 7 8 1000 2000\n",
			wantTotal: 36,
			wantIdle:  9,
		},
		{
			name:      "four columns is enough",
			in:        "cpu 10 0 10 80\ncpu0 10 0 10 80\n",
			wantTotal: 100,
			wantIdle:  80,
			wantCPUs:  1,
		},
		{
			name:    "three columns is not",
			in:      "cpu 10 0 10\n",
			wantErr: true,
		},
		{
			name:    "no aggregate line",
			in:      "cpu0 1 2 3 4\nintr 9\n",
			wantErr: true,
		},
		{
			name:    "two aggregate lines",
			in:      "cpu 1 2 3 4\ncpu 1 2 3 4\n",
			wantErr: true,
		},
		{
			name:    "column is not a number",
			in:      "cpu 1 2 three 4\n",
			wantErr: true,
		},
		{
			name:    "empty file",
			in:      "",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseProcStat([]byte(tc.in))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseProcStat() = %+v, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseProcStat() error: %v", err)
			}
			if got.Total != tc.wantTotal || got.Idle != tc.wantIdle || got.CPUs != tc.wantCPUs {
				t.Errorf("parseProcStat() = {Total:%d Idle:%d CPUs:%d}, want {Total:%d Idle:%d CPUs:%d}",
					got.Total, got.Idle, got.CPUs, tc.wantTotal, tc.wantIdle, tc.wantCPUs)
			}
		})
	}
}

func TestParseMeminfo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		in       string
		want     procMem
		wantErr  bool
		errSubst string
	}{
		{
			name: "fixture t1",
			in:   string(readFixture(t, "proc-t1/meminfo")),
			want: procMem{
				TotalBytes:     3027488 * 1024,
				AvailableBytes: 2100000 * 1024,
				SwapUsedBytes:  (1048572 - 1040000) * 1024,
			},
		},
		{
			name: "fixture t2",
			in:   string(readFixture(t, "proc-t2/meminfo")),
			want: procMem{
				TotalBytes:     3027488 * 1024,
				AvailableBytes: 2050000 * 1024,
				SwapUsedBytes:  (1048572 - 1030000) * 1024,
			},
		},
		{
			name: "swap off",
			in:   "MemTotal: 1024 kB\nMemAvailable: 512 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\n",
			want: procMem{TotalBytes: 1024 * 1024, AvailableBytes: 512 * 1024},
		},
		{
			name: "no swap lines at all",
			in:   "MemTotal: 1024 kB\nMemAvailable: 512 kB\n",
			want: procMem{TotalBytes: 1024 * 1024, AvailableBytes: 512 * 1024},
		},
		{
			name: "SwapFree above SwapTotal reads as none used",
			in:   "MemTotal: 1024 kB\nMemAvailable: 512 kB\nSwapTotal: 10 kB\nSwapFree: 20 kB\n",
			want: procMem{TotalBytes: 1024 * 1024, AvailableBytes: 512 * 1024},
		},
		{
			name:     "MemAvailable missing",
			in:       "MemTotal: 1024 kB\nMemFree: 10 kB\n",
			wantErr:  true,
			errSubst: "MemAvailable",
		},
		{
			name:     "no kB unit",
			in:       "MemTotal: 1024\nMemAvailable: 512 kB\n",
			wantErr:  true,
			errSubst: "MemTotal",
		},
		{
			name:    "value is not a number",
			in:      "MemTotal: lots kB\nMemAvailable: 512 kB\n",
			wantErr: true,
		},
		{
			name:    "empty file",
			in:      "",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseMeminfo([]byte(tc.in))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseMeminfo() = %+v, want an error", got)
				}
				if tc.errSubst != "" && !strings.Contains(err.Error(), tc.errSubst) {
					t.Errorf("parseMeminfo() error = %q, want it to mention %q", err, tc.errSubst)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseMeminfo() error: %v", err)
			}
			if got != tc.want {
				t.Errorf("parseMeminfo() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestCPURatio(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		prev *procCPU
		cur  procCPU
		want float64
		ok   bool
	}{
		{
			name: "no previous reading means no sample",
			prev: nil,
			cur:  procCPU{Total: 100, Idle: 50},
		},
		{
			name: "half idle",
			prev: &procCPU{Total: 100, Idle: 50},
			cur:  procCPU{Total: 200, Idle: 100},
			want: 0.5,
			ok:   true,
		},
		{
			name: "fully busy",
			prev: &procCPU{Total: 100, Idle: 50},
			cur:  procCPU{Total: 200, Idle: 50},
			want: 1,
			ok:   true,
		},
		{
			name: "fully idle",
			prev: &procCPU{Total: 100, Idle: 50},
			cur:  procCPU{Total: 200, Idle: 150},
			want: 0,
			ok:   true,
		},
		{
			name: "no ticks passed",
			prev: &procCPU{Total: 100, Idle: 50},
			cur:  procCPU{Total: 100, Idle: 50},
		},
		{
			name: "total went backwards",
			prev: &procCPU{Total: 200, Idle: 100},
			cur:  procCPU{Total: 100, Idle: 100},
		},
		{
			name: "idle went backwards",
			prev: &procCPU{Total: 100, Idle: 100},
			cur:  procCPU{Total: 200, Idle: 50},
		},
		{
			name: "idle grew more than total",
			prev: &procCPU{Total: 100, Idle: 10},
			cur:  procCPU{Total: 110, Idle: 30},
		},
		{
			name: "the two fixtures",
			prev: &procCPU{Total: 1038000, Idle: 905000},
			cur:  procCPU{Total: 1041900, Idle: 908050},
			want: 1 - 3050.0/3900.0,
			ok:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := cpuRatio(tc.prev, tc.cur)
			if ok != tc.ok {
				t.Fatalf("cpuRatio() ok = %v, want %v (value %v)", ok, tc.ok, got)
			}
			if !ok {
				return
			}
			if math.Abs(got-tc.want) > 1e-9 {
				t.Errorf("cpuRatio() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestCollectProcFixtures walks the collector over the two /proc snapshots.
// The first round has no earlier reading to difference, so it carries memory
// but no CPU ratio (ADR-003 D3, AC2); the second carries both.
func TestCollectProcFixtures(t *testing.T) {
	t.Parallel()

	c := newTestCollector(t, Options{ProcRoot: filepath.Join("testdata", "proc-t1")})
	at1 := time.Date(2026, 11, 17, 4, 35, 0, 0, time.UTC)

	samples, collErr := c.collectProc(at1)
	if collErr != nil {
		t.Fatalf("collectProc(t1) error: %+v", collErr)
	}
	want1 := map[string]float64{
		wire.MetricMemTotalBytes:     3027488 * 1024,
		wire.MetricMemAvailableBytes: 2100000 * 1024,
		wire.MetricSwapUsedBytes:     (1048572 - 1040000) * 1024,
	}
	assertNodeSamples(t, "first round", samples, want1, at1)

	c.opts.ProcRoot = filepath.Join("testdata", "proc-t2")
	at2 := at1.Add(6 * time.Second)
	samples, collErr = c.collectProc(at2)
	if collErr != nil {
		t.Fatalf("collectProc(t2) error: %+v", collErr)
	}
	want2 := map[string]float64{
		wire.MetricCPUUsageRatio:     1 - 3050.0/3900.0,
		wire.MetricMemTotalBytes:     3027488 * 1024,
		wire.MetricMemAvailableBytes: 2050000 * 1024,
		wire.MetricSwapUsedBytes:     (1048572 - 1030000) * 1024,
	}
	assertNodeSamples(t, "second round", samples, want2, at2)
}

// TestCollectProcMissingRoot checks the ADR-003 D5 path: a /proc that cannot
// be read is an observer error, not a failure that stops collection.
func TestCollectProcMissingRoot(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		root string
	}{
		{name: "no procfs on this platform", root: ""},
		{name: "directory does not exist", root: filepath.Join("testdata", "does-not-exist")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := newTestCollector(t, Options{ProcRoot: tc.root})
			// New fills an empty ProcRoot with the platform default, which is
			// "/proc" on Linux, so the "no procfs" case is set directly.
			c.opts.ProcRoot = tc.root
			samples, collErr := c.collectProc(time.Now())
			if len(samples) != 0 {
				t.Errorf("collectProc() returned %d samples, want none", len(samples))
			}
			if collErr == nil {
				t.Fatal("collectProc() returned no error, want one")
			}
			if collErr.Kind != wire.MetricsErrorProc {
				t.Errorf("kind = %q, want %q", collErr.Kind, wire.MetricsErrorProc)
			}
			assertValidDetail(t, collErr)
		})
	}
}

// TestCollectProcBrokenMeminfo checks that a /proc/meminfo this code cannot
// read still leaves the CPU ratio in place and keeps the baseline moving.
func TestCollectProcBrokenMeminfo(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	statData := readFixture(t, "proc-t1/stat")
	writeFile(t, filepath.Join(dir, procStatFile), statData)
	writeFile(t, filepath.Join(dir, procMeminfoFile), []byte("MemFree: 10 kB\n"))

	c := newTestCollector(t, Options{ProcRoot: dir})
	at := time.Date(2026, 11, 17, 4, 35, 0, 0, time.UTC)
	if samples, collErr := c.collectProc(at); collErr == nil {
		t.Fatalf("collectProc() = %d samples, nil error; want a proc error", len(samples))
	} else if collErr.Kind != wire.MetricsErrorProc {
		t.Fatalf("kind = %q, want %q", collErr.Kind, wire.MetricsErrorProc)
	}

	// The baseline advanced on the first round even though meminfo failed, so
	// the second round still produces a CPU ratio.
	writeFile(t, filepath.Join(dir, procStatFile), readFixture(t, "proc-t2/stat"))
	samples, collErr := c.collectProc(at.Add(6 * time.Second))
	if collErr == nil {
		t.Fatal("collectProc() returned no error, want the meminfo one again")
	}
	if len(samples) != 1 || samples[0].Name != wire.MetricCPUUsageRatio {
		t.Fatalf("collectProc() = %+v, want only a %s sample", samples, wire.MetricCPUUsageRatio)
	}
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// assertNodeSamples checks that samples are exactly the wanted node metrics,
// all carrying at as observed_at.
func assertNodeSamples(t *testing.T, what string, samples []wire.MetricSample, want map[string]float64, at time.Time) {
	t.Helper()
	if len(samples) != len(want) {
		t.Fatalf("%s: got %d samples, want %d: %+v", what, len(samples), len(want), samples)
	}
	for _, s := range samples {
		wantValue, ok := want[s.Name]
		if !ok {
			t.Errorf("%s: unexpected sample %s", what, s.Name)
			continue
		}
		if s.Target.Kind != wire.MetricTargetNode {
			t.Errorf("%s: %s target kind = %q, want %q", what, s.Name, s.Target.Kind, wire.MetricTargetNode)
		}
		if math.Abs(s.Value-wantValue) > 1e-9 {
			t.Errorf("%s: %s = %v, want %v", what, s.Name, s.Value, wantValue)
		}
		if !s.ObservedAt.Equal(at) {
			t.Errorf("%s: %s observed_at = %s, want %s", what, s.Name, s.ObservedAt, at)
		}
	}
}
