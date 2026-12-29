package sysagent

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/opsbay/opsbay/internal/domain"
)

// clockTicks is the kernel's USER_HZ, assumed to be 100 on Linux (the value
// used by virtually every mainstream distribution).
const clockTicks = 100.0

// ProcessSort enumerates supported process ordering modes.
const (
	SortCPU  = "cpu"
	SortMem  = "mem"
	SortPID  = "pid"
	SortName = "name"
)

// ProcessQuery describes how a process listing should be filtered and sorted.
type ProcessQuery struct {
	Limit int
	Sort  string
	Q     string // case-insensitive substring match on name or cmdline
	State string // single-letter state filter (R, S, D, Z, T)
}

// cpuSample tracks the previous CPU tick counters of a process so that
// instantaneous utilisation can be derived between two listings.
type cpuSample struct {
	ticks uint64
	at    time.Time
}

// ProcessCollector reads /proc to build process listings.
type ProcessCollector struct {
	mu       sync.Mutex
	prev     map[int]cpuSample
	uidNames map[uint32]string
	bootTime time.Time
	hasBoot  bool
}

// NewProcessCollector returns a ready-to-use collector.
func NewProcessCollector() *ProcessCollector {
	return &ProcessCollector{
		prev:     make(map[int]cpuSample),
		uidNames: make(map[uint32]string),
	}
}

// List scans /proc, applies filtering/sorting and returns at most q.Limit
// entries together with the total number of processes scanned.
func (c *ProcessCollector) List(q ProcessQuery) ([]domain.Process, int) {
	if q.Limit <= 0 {
		q.Limit = 100
	}
	if q.Limit > 500 {
		q.Limit = 500
	}
	q.Sort = strings.ToLower(strings.TrimSpace(q.Sort))
	switch q.Sort {
	case SortCPU, SortMem, SortPID, SortName:
	default:
		q.Sort = SortCPU
	}
	stateFilter := strings.ToUpper(strings.TrimSpace(q.State))
	if len(stateFilter) > 1 {
		stateFilter = stateFilter[:1]
	}
	needle := strings.ToLower(strings.TrimSpace(q.Q))

	c.mu.Lock()
	defer c.mu.Unlock()

	entries, err := os.ReadDir("/proc")
	if err != nil {
		return []domain.Process{}, 0
	}
	memTotal, _, _ := readMemInfo()
	now := time.Now()
	boot := c.bootTimeLocked()

	next := make(map[int]cpuSample, len(entries))
	out := make([]domain.Process, 0, len(entries))

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		p, ticks, ok := c.readProc(pid, memTotal, boot, now, next)
		if !ok {
			continue
		}
		if stateFilter != "" && !strings.EqualFold(p.State, stateFilter) {
			continue
		}
		if needle != "" {
			if !strings.Contains(strings.ToLower(p.Name), needle) &&
				!strings.Contains(strings.ToLower(p.Cmdline), needle) {
				continue
			}
		}
		out = append(out, p)
		_ = ticks
	}
	c.prev = next

	total := len(out)

	switch q.Sort {
	case SortPID:
		sort.SliceStable(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	case SortName:
		sort.SliceStable(out, func(i, j int) bool {
			a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
			if a == b {
				return out[i].PID < out[j].PID
			}
			return a < b
		})
	case SortMem:
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].RSSBytes == out[j].RSSBytes {
				return out[i].PID < out[j].PID
			}
			return out[i].RSSBytes > out[j].RSSBytes
		})
	default: // SortCPU
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].CPUPercent == out[j].CPUPercent {
				return out[i].RSSBytes > out[j].RSSBytes
			}
			return out[i].CPUPercent > out[j].CPUPercent
		})
	}

	if len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, total
}

// readProc parses a single /proc/<pid> entry. Caller must hold c.mu.
func (c *ProcessCollector) readProc(pid int, memTotal uint64, boot, now time.Time, next map[int]cpuSample) (domain.Process, uint64, bool) {
	base := filepath.Join("/proc", strconv.Itoa(pid))
	raw, err := os.ReadFile(filepath.Join(base, "stat"))
	if err != nil {
		return domain.Process{}, 0, false
	}
	line := string(raw)
	open := strings.IndexByte(line, '(')
	closeIdx := strings.LastIndexByte(line, ')')
	if open < 0 || closeIdx < 0 || closeIdx < open {
		return domain.Process{}, 0, false
	}
	name := line[open+1 : closeIdx]
	rest := strings.Fields(line[closeIdx+1:])
	if len(rest) < 22 {
		return domain.Process{}, 0, false
	}

	state := rest[0]
	ppid, _ := strconv.Atoi(rest[1])
	utime, _ := strconv.ParseUint(rest[11], 10, 64)
	stime, _ := strconv.ParseUint(rest[12], 10, 64)
	threads, _ := strconv.Atoi(rest[17])
	startTicks, _ := strconv.ParseUint(rest[19], 10, 64)
	vsize, _ := strconv.ParseUint(rest[20], 10, 64)
	rssPages, _ := strconv.ParseInt(rest[21], 10, 64)
	if rssPages < 0 {
		rssPages = 0
	}

	ticks := utime + stime
	rssBytes := uint64(rssPages) * uint64(os.Getpagesize())

	p := domain.Process{
		PID:      pid,
		PPID:     ppid,
		Name:     name,
		State:    state,
		Threads:  threads,
		RSSBytes: rssBytes,
		VSZBytes: vsize,
	}

	// Owner (best effort).
	if st, err := os.Stat(base); err == nil {
		if sys, ok := st.Sys().(*statT); ok {
			p.User = c.userNameLocked(uidOf(sys))
		}
	}

	// Command line (best effort, NUL separated).
	if cmd, err := os.ReadFile(filepath.Join(base, "cmdline")); err == nil && len(cmd) > 0 {
		parts := strings.Split(strings.TrimRight(string(cmd), "\x00"), "\x00")
		p.Cmdline = strings.TrimSpace(strings.Join(parts, " "))
	}
	if p.Cmdline == "" {
		p.Cmdline = "[" + name + "]"
	}

	// Start time.
	if !boot.IsZero() {
		p.StartedAt = boot.Add(time.Duration(float64(startTicks)/clockTicks) * time.Second)
	}

	// CPU utilisation: prefer the delta since the previous listing, otherwise
	// fall back to the lifetime average (same approach as `top` on first run).
	if prev, ok := c.prev[pid]; ok && now.After(prev.at) {
		elapsed := now.Sub(prev.at).Seconds()
		if elapsed > 0 && ticks >= prev.ticks {
			p.CPUPercent = round2(float64(ticks-prev.ticks) / clockTicks / elapsed * 100.0)
		}
	} else if up := uptimeSecondsAt(now, boot); up > 0 {
		p.CPUPercent = round2(float64(ticks) / clockTicks / up * 100.0)
	}
	if p.CPUPercent > 100*100 {
		p.CPUPercent = 100 * 100
	}
	next[pid] = cpuSample{ticks: ticks, at: now}

	if memTotal > 0 {
		p.MemPercent = round2(float64(rssBytes) / float64(memTotal) * 100.0)
	}
	return p, ticks, true
}

func (c *ProcessCollector) bootTimeLocked() time.Time {
	if c.hasBoot {
		return c.bootTime
	}
	c.hasBoot = true
	f, err := os.Open("/proc/stat")
	if err != nil {
		return time.Time{}
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == "btime" {
			if secs, err := strconv.ParseInt(fields[1], 10, 64); err == nil && secs > 0 {
				c.bootTime = time.Unix(secs, 0)
			}
			break
		}
	}
	return c.bootTime
}

func uptimeSecondsAt(now, boot time.Time) float64 {
	if boot.IsZero() {
		if up, ok := readUptimeSeconds(); ok {
			return float64(up)
		}
		return 0
	}
	return now.Sub(boot).Seconds()
}

// userNameLocked resolves a UID to a login name, caching /etc/passwd lookups.
func (c *ProcessCollector) userNameLocked(uid uint32) string {
	if n, ok := c.uidNames[uid]; ok {
		return n
	}
	name := strconv.FormatUint(uint64(uid), 10)
	f, err := os.Open("/etc/passwd")
	if err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			parts := strings.Split(sc.Text(), ":")
			if len(parts) < 3 {
				continue
			}
			if u, err := strconv.ParseUint(parts[2], 10, 32); err == nil && uint32(u) == uid {
				name = parts[0]
				break
			}
		}
	}
	c.uidNames[uid] = name
	return name
}
