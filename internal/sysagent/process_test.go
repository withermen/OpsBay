package sysagent

import (
	"os"
	"sort"
	"strings"
	"testing"
)

func TestProcessCollectorListsCurrentProcess(t *testing.T) {
	c := NewProcessCollector()
	items, total := c.List(ProcessQuery{Limit: 500, Sort: SortPID})
	if total == 0 || len(items) == 0 {
		t.Skip("no processes visible in this environment")
	}
	if total < len(items) {
		t.Fatalf("total %d < items %d", total, len(items))
	}

	self := os.Getpid()
	found := false
	for _, p := range items {
		if p.PID == self {
			found = true
			if p.Name == "" {
				t.Error("own process has empty name")
			}
			if p.State == "" {
				t.Error("own process has empty state")
			}
			if p.Cmdline == "" {
				t.Error("own process has empty cmdline")
			}
			if p.Threads < 1 {
				t.Errorf("own process reports %d threads", p.Threads)
			}
			if p.RSSBytes == 0 {
				t.Error("own process reports 0 RSS")
			}
			if p.StartedAt.IsZero() {
				t.Error("own process has zero start time")
			}
		}
	}
	if !found {
		t.Fatalf("own pid %d not present in listing", self)
	}
}

func TestProcessCollectorSortAndLimit(t *testing.T) {
	c := NewProcessCollector()
	byPID, _ := c.List(ProcessQuery{Limit: 500, Sort: SortPID})
	if len(byPID) > 1 && !sort.SliceIsSorted(byPID, func(i, j int) bool { return byPID[i].PID < byPID[j].PID }) {
		t.Error("SortPID did not order by ascending pid")
	}

	byMem, _ := c.List(ProcessQuery{Limit: 500, Sort: SortMem})
	for i := 1; i < len(byMem); i++ {
		if byMem[i-1].RSSBytes < byMem[i].RSSBytes {
			t.Errorf("SortMem not descending at %d: %d < %d", i, byMem[i-1].RSSBytes, byMem[i].RSSBytes)
			break
		}
	}

	byName, _ := c.List(ProcessQuery{Limit: 500, Sort: SortName})
	for i := 1; i < len(byName); i++ {
		if strings.ToLower(byName[i-1].Name) > strings.ToLower(byName[i].Name) {
			t.Errorf("SortName not ascending at %d: %q > %q", i, byName[i-1].Name, byName[i].Name)
			break
		}
	}
	limited, total := c.List(ProcessQuery{Limit: 2, Sort: SortPID})
	if len(limited) > 2 {
		t.Errorf("limit not applied: got %d", len(limited))
	}
	if total < len(limited) {
		t.Errorf("total %d < items %d", total, len(limited))
	}

	// Unknown sort falls back to CPU without panicking.
	if _, n := c.List(ProcessQuery{Limit: 5, Sort: "bogus"}); n < 0 {
		t.Error("negative total")
	}
}

func TestProcessCollectorFilters(t *testing.T) {
	c := NewProcessCollector()
	all, _ := c.List(ProcessQuery{Limit: 500, Sort: SortPID})
	if len(all) == 0 {
		t.Skip("no processes visible")
	}

	// Substring filter on our own binary name.
	name := all[0].Name
	filtered, _ := c.List(ProcessQuery{Limit: 500, Sort: SortPID, Q: name})
	if len(filtered) == 0 {
		t.Fatalf("expected at least one match for %q", name)
	}
	for _, p := range filtered {
		if !strings.Contains(strings.ToLower(p.Name), strings.ToLower(name)) &&
			!strings.Contains(strings.ToLower(p.Cmdline), strings.ToLower(name)) {
			t.Errorf("filter leaked non-matching process %q", p.Name)
		}
	}

	// State filter: sleeping processes exist in every environment.
	sleeping, _ := c.List(ProcessQuery{Limit: 500, Sort: SortPID, State: "S"})
	for _, p := range sleeping {
		if p.State != "S" {
			t.Errorf("state filter leaked %q", p.State)
		}
	}

	// Nonsense filter returns nothing but never panics.
	if got, total := c.List(ProcessQuery{Limit: 10, Q: "zzz-definitely-not-a-process-zzz"}); len(got) != 0 || total != 0 {
		t.Errorf("expected no matches, got %d/%d", len(got), total)
	}
}

func TestProcessCollectorCPUDelta(t *testing.T) {
	c := NewProcessCollector()
	first, _ := c.List(ProcessQuery{Limit: 500, Sort: SortCPU})
	if len(first) == 0 {
		t.Skip("no processes visible")
	}
	// A second listing exercises the delta path; values must stay sane.
	second, _ := c.List(ProcessQuery{Limit: 500, Sort: SortCPU})
	for _, p := range second {
		if p.CPUPercent < 0 {
			t.Fatalf("negative cpu percent for %s: %v", p.Name, p.CPUPercent)
		}
		if p.MemPercent < 0 || p.MemPercent > 100 {
			t.Fatalf("mem percent out of range for %s: %v", p.Name, p.MemPercent)
		}
	}
}
