// Package sysagent collects real Linux host telemetry from /proc and /sys,
// falling back to safe defaults when a source is unavailable (e.g. containers).
package sysagent

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/opsbay/opsbay/internal/domain"
)

// Agent samples host metrics and caches the previous CPU counters so that
// utilisation can be computed as a delta between two samples.
type Agent struct {
	mu        sync.Mutex
	prevTotal uint64
	prevIdle  uint64
	hasPrev   bool
	prevNetRx uint64
	prevNetTx uint64
	hasNet    bool
}

// New returns a ready-to-use Agent.
func New() *Agent { return &Agent{} }

// HostInfo returns static host identity plus live uptime and load average.
func (a *Agent) HostInfo() domain.HostInfo {
	hostname, _ := os.Hostname()
	info := domain.HostInfo{
		Hostname: hostname,
		OS:       runtime.GOOS,
		Kernel:   readKernelVersion(),
	}
	if up, ok := readUptimeSeconds(); ok {
		info.UptimeSeconds = up
	}
	if la, ok := readLoadAvg(); ok {
		info.LoadAvg = la
	}
	return info
}

// Sample captures a full telemetry sample.
func (a *Agent) Sample() domain.Metrics {
	now := time.Now().UTC()
	m := domain.Metrics{Timestamp: now}

	a.mu.Lock()
	defer a.mu.Unlock()

	if cpu, ok := a.cpuPercentLocked(); ok {
		m.CPUPercent = cpu
	}
	if used, total, ok := readMemInfo(); ok {
		m.MemUsedBytes, m.MemTotalBytes = used, total
	}
	if used, total, ok := readDiskUsage("/"); ok {
		m.DiskUsedBytes, m.DiskTotalBytes = used, total
	}
	if rx, tx, ok := readNetBytes(); ok {
		// Report cumulative counters, matching the API contract.
		m.NetRxBytes, m.NetTxBytes = rx, tx
		a.prevNetRx, a.prevNetTx, a.hasNet = rx, tx, true
	}
	return m
}

// cpuPercentLocked computes CPU utilisation since the previous sample using
// /proc/stat aggregate counters. Caller must hold a.mu.
func (a *Agent) cpuPercentLocked() (float64, bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return 0, false
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return 0, false
	}
	fields := strings.Fields(sc.Text())
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, false
	}
	var total uint64
	var idle uint64
	for i, raw := range fields[1:] {
		v, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			continue
		}
		total += v
		if i == 3 || i == 4 { // idle + iowait
			idle += v
		}
	}
	if !a.hasPrev {
		a.prevTotal, a.prevIdle, a.hasPrev = total, idle, true
		return 0, true
	}
	dTotal := total - a.prevTotal
	dIdle := idle - a.prevIdle
	a.prevTotal, a.prevIdle = total, idle
	if dTotal == 0 {
		return 0, true
	}
	pct := (1.0 - float64(dIdle)/float64(dTotal)) * 100.0
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return round2(pct), true
}

func readKernelVersion() string {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return runtime.GOOS
	}
	return strings.TrimSpace(string(b))
}

func readUptimeSeconds() (uint64, bool) {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0, false
	}
	f, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || f < 0 {
		return 0, false
	}
	return uint64(f), true
}

func readLoadAvg() ([3]float64, bool) {
	var out [3]float64
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return out, false
	}
	fields := strings.Fields(string(b))
	if len(fields) < 3 {
		return out, false
	}
	for i := 0; i < 3; i++ {
		v, err := strconv.ParseFloat(fields[i], 64)
		if err != nil {
			return out, false
		}
		out[i] = round2(v)
	}
	return out, true
}

// readMemInfo parses /proc/meminfo into used/total bytes.
func readMemInfo() (used, total uint64, ok bool) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()

	var memTotal, memAvailable, memFree, buffers, cached uint64
	haveTotal := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		key, rest, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		kb, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}
		val := kb * 1024
		switch key {
		case "MemTotal":
			memTotal, haveTotal = val, true
		case "MemAvailable":
			memAvailable = val
		case "MemFree":
			memFree = val
		case "Buffers":
			buffers = val
		case "Cached":
			cached = val
		}
	}
	if !haveTotal || memTotal == 0 {
		return 0, 0, false
	}
	if memAvailable > 0 {
		if memAvailable > memTotal {
			memAvailable = memTotal
		}
		return memTotal - memAvailable, memTotal, true
	}
	usedCalc := memFree + buffers + cached
	if usedCalc > memTotal {
		usedCalc = memTotal
	}
	return memTotal - usedCalc, memTotal, true
}

// readDiskUsage returns used/total bytes for the given mount point.
func readDiskUsage(path string) (used, total uint64, ok bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, false
	}
	bsize := uint64(st.Bsize)
	total = st.Blocks * bsize
	free := st.Bfree * bsize
	if free > total {
		free = total
	}
	return total - free, total, true
}

// readNetBytes sums rx/tx byte counters across non-loopback interfaces.
func readNetBytes() (rx, tx uint64, ok bool) {
	f, err := os.Open("/proc/net/dev")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	first := true
	for sc.Scan() {
		if first { // header lines
			first = false
			continue
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "Inter-") || strings.HasPrefix(line, "face") {
			continue
		}
		name, rest, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "lo" {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 9 {
			continue
		}
		r, err1 := strconv.ParseUint(fields[0], 10, 64)
		t, err2 := strconv.ParseUint(fields[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		rx += r
		tx += t
		ok = true
	}
	return rx, tx, ok
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}
