package metrics

import (
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// File names read under ProcRoot. ADR-003 D1 takes node CPU and memory from
// /proc rather than from the kubelet Summary, so these two files are the
// Agent's own measurement.
const (
	procStatFile    = "stat"
	procMeminfoFile = "meminfo"
)

// maxProcFileBytes bounds a /proc read. The two files are a few kilobytes on
// this cluster (3 CPUs, baseline §6.2); the bound only stops a wrong ProcRoot
// pointing at something large.
const maxProcFileBytes = 1 << 20

// procCPU is the aggregate `cpu` line of /proc/stat, in kernel ticks. The
// tick unit cancels out because only the ratio of two differences is used, so
// the Agent does not need to know USER_HZ.
//
// Total sums user, nice, system, idle, iowait, irq, softirq and steal. The
// guest and guest_nice columns are left out: the kernel already counts them
// inside user and nice, so adding them would count the same ticks twice.
// Idle is idle plus iowait, the usual definition of "not doing work".
type procCPU struct {
	Total uint64
	Idle  uint64
	// CPUs is the number of per-CPU lines (`cpu0`, `cpu1`, ...). It is not
	// sent as a metric; it is read so a snapshot can be checked against the
	// node's CPU count (baseline §6.2 recorded 3).
	CPUs int
}

// procMem is the subset of /proc/meminfo ADR-003 D1 asks for: total and
// available memory, plus swap use, which the baseline tracks on master-1.
type procMem struct {
	TotalBytes     uint64
	AvailableBytes uint64
	SwapUsedBytes  uint64
}

// parseProcStat reads the aggregate CPU line of /proc/stat. It is a pure
// function of the file contents so it can be tested from a fixture on any
// platform; only the read itself is Linux-only (ADR-010 Consequences).
func parseProcStat(data []byte) (procCPU, error) {
	var out procCPU
	found := false
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || !strings.HasPrefix(fields[0], "cpu") {
			continue
		}
		if fields[0] != "cpu" {
			// A per-CPU line: `cpu0`, `cpu1`, ... Anything else starting with
			// "cpu" is not one.
			if _, err := strconv.Atoi(strings.TrimPrefix(fields[0], "cpu")); err == nil {
				out.CPUs++
			}
			continue
		}
		if found {
			return procCPU{}, fmt.Errorf("stat: more than one aggregate cpu line")
		}
		// user nice system idle [iowait irq softirq steal ...]. The first four
		// are present on every kernel this runs on; the rest are optional so
		// an older or trimmed file still parses.
		cols := fields[1:]
		if len(cols) < 4 {
			return procCPU{}, fmt.Errorf("stat: cpu line has %d columns, want at least 4", len(cols))
		}
		if len(cols) > 8 {
			cols = cols[:8]
		}
		for i, col := range cols {
			v, err := strconv.ParseUint(col, 10, 64)
			if err != nil {
				return procCPU{}, fmt.Errorf("stat: cpu column %d: not a number", i+1)
			}
			out.Total += v
			// Columns 4 and 5 (1-based) are idle and iowait.
			if i == 3 || i == 4 {
				out.Idle += v
			}
		}
		found = true
	}
	if !found {
		return procCPU{}, fmt.Errorf("stat: no aggregate cpu line")
	}
	return out, nil
}

// parseMeminfo reads the four values procMem needs from /proc/meminfo. Like
// parseProcStat it is pure, so the fixture tests do not need a Linux host.
//
// Every line this function keeps is reported in kB by the kernel, so a line
// without the kB unit is an error rather than a byte count: reading it as
// bytes would under-report memory by a factor of 1024.
func parseMeminfo(data []byte) (procMem, error) {
	var (
		out                  procMem
		swapTotal, swapFree  uint64
		haveTotal, haveAvail bool
	)
	for line := range strings.SplitSeq(string(data), "\n") {
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		var target *uint64
		switch key {
		case "MemTotal":
			target, haveTotal = &out.TotalBytes, true
		case "MemAvailable":
			target, haveAvail = &out.AvailableBytes, true
		case "SwapTotal":
			target = &swapTotal
		case "SwapFree":
			target = &swapFree
		default:
			continue
		}
		v, err := parseKB(rest)
		if err != nil {
			return procMem{}, fmt.Errorf("meminfo: %s: %v", key, err)
		}
		*target = v
	}
	if !haveTotal || !haveAvail {
		return procMem{}, fmt.Errorf("meminfo: MemTotal or MemAvailable is missing")
	}
	// swapTotal and swapFree are already in bytes: parseKB converted them.
	// A node with swap off reports both as 0. SwapFree above SwapTotal would
	// be a kernel the Agent does not understand, so it is reported as 0 used
	// rather than as a negative value wire.Validate would reject.
	if swapTotal > swapFree {
		out.SwapUsedBytes = swapTotal - swapFree
	}
	return out, nil
}

// parseKB reads a `<number> kB` value and returns it in bytes.
func parseKB(s string) (uint64, error) {
	fields := strings.Fields(s)
	if len(fields) != 2 || fields[1] != "kB" {
		return 0, fmt.Errorf("want `<number> kB`")
	}
	v, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("not a number")
	}
	if v > math.MaxUint64/1024 {
		return 0, fmt.Errorf("out of range")
	}
	return v * 1024, nil
}

// procSamples builds the node samples from one /proc snapshot.
//
// prev is the previous CPU reading and is nil on the first round: there is no
// difference to divide yet, so no CPU ratio is produced (ADR-003 D3). mem is
// nil when /proc/meminfo could not be read, which leaves the CPU ratio in
// place rather than dropping the whole snapshot.
//
// at is the read time, which is what ADR-003 D3 makes observed_at for a /proc
// value: unlike the kubelet Summary these numbers carry no measurement time
// of their own.
func procSamples(prev *procCPU, cur procCPU, mem *procMem, at time.Time) []wire.MetricSample {
	node := wire.MetricTarget{Kind: wire.MetricTargetNode}
	out := make([]wire.MetricSample, 0, 4)
	if ratio, ok := cpuRatio(prev, cur); ok {
		out = appendSample(out, node, wire.MetricCPUUsageRatio, ratio, at)
	}
	if mem != nil {
		out = appendSample(out, node, wire.MetricMemTotalBytes, float64(mem.TotalBytes), at)
		out = appendSample(out, node, wire.MetricMemAvailableBytes, float64(mem.AvailableBytes), at)
		out = appendSample(out, node, wire.MetricSwapUsedBytes, float64(mem.SwapUsedBytes), at)
	}
	return out
}

// cpuRatio is the share of the interval the node spent doing work: one minus
// the idle share of the tick difference.
//
// A counter that went backwards means the file was re-read across something
// this code cannot account for, so the interval is dropped and the caller's
// new reading becomes the baseline, the same rule ADR-003 D3 gives for a
// restarted container.
func cpuRatio(prev *procCPU, cur procCPU) (float64, bool) {
	if prev == nil {
		return 0, false
	}
	if cur.Total < prev.Total || cur.Idle < prev.Idle {
		return 0, false
	}
	total := cur.Total - prev.Total
	if total == 0 {
		// Two reads inside one tick. Nothing was measured, so nothing is sent.
		return 0, false
	}
	idle := cur.Idle - prev.Idle
	if idle > total {
		return 0, false
	}
	return min(max(1-float64(idle)/float64(total), 0), 1), true
}

// collectProc reads and parses one /proc snapshot and advances the CPU
// baseline. It is called only from the Run goroutine.
func (c *Collector) collectProc(at time.Time) ([]wire.MetricSample, *wire.MetricsError) {
	if c.opts.ProcRoot == "" {
		// Off Linux there is no procfs to read and no fixture was configured.
		// ADR-003 D5 keeps this an observer error rather than a failure.
		return nil, procError("procfs is not available on this platform")
	}
	statData, err := readProcFile(c.opts.ProcRoot, procStatFile)
	if err != nil {
		return nil, procError(fmt.Sprintf("read %s: %v", procStatFile, err))
	}
	cur, err := parseProcStat(statData)
	if err != nil {
		return nil, procError(err.Error())
	}
	// The baseline moves on even if meminfo fails below, so a broken
	// /proc/meminfo does not also stop the CPU ratio for every later round.
	prev := c.procPrev
	snapshot := cur
	c.procPrev = &snapshot

	memData, err := readProcFile(c.opts.ProcRoot, procMeminfoFile)
	if err != nil {
		return procSamples(prev, cur, nil, at), procError(fmt.Sprintf("read %s: %v", procMeminfoFile, err))
	}
	mem, err := parseMeminfo(memData)
	if err != nil {
		return procSamples(prev, cur, nil, at), procError(err.Error())
	}
	return procSamples(prev, cur, &mem, at), nil
}

// readProcFile reads one file under root, bounded by maxProcFileBytes. A /proc
// file reports size 0, so the bound is applied to the read rather than taken
// from the file's stat.
func readProcFile(root, name string) ([]byte, error) {
	f, err := os.Open(filepath.Join(root, name))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxProcFileBytes))
	if err != nil {
		return nil, err
	}
	return data, nil
}

func procError(detail string) *wire.MetricsError {
	return &wire.MetricsError{Kind: wire.MetricsErrorProc, Detail: sanitizeDetail(detail)}
}
