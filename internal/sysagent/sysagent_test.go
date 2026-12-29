package sysagent

import (
	"testing"
)

func TestHostInfoHasIdentity(t *testing.T) {
	info := New().HostInfo()
	if info.Hostname == "" {
		t.Error("expected non-empty hostname")
	}
	if info.OS == "" {
		t.Error("expected non-empty OS")
	}
	if info.Kernel == "" {
		t.Error("expected non-empty kernel")
	}
}

func TestSampleReturnsBoundedMetrics(t *testing.T) {
	a := New()
	// First sample primes the CPU delta counters.
	first := a.Sample()
	if first.Timestamp.IsZero() {
		t.Fatal("expected timestamp to be set")
	}
	if first.CPUPercent < 0 || first.CPUPercent > 100 {
		t.Fatalf("cpu_percent out of range: %v", first.CPUPercent)
	}

	second := a.Sample()
	if second.CPUPercent < 0 || second.CPUPercent > 100 {
		t.Fatalf("cpu_percent out of range: %v", second.CPUPercent)
	}
	if second.MemTotalBytes > 0 && second.MemUsedBytes > second.MemTotalBytes {
		t.Fatalf("mem used %d exceeds total %d", second.MemUsedBytes, second.MemTotalBytes)
	}
	if second.DiskTotalBytes > 0 && second.DiskUsedBytes > second.DiskTotalBytes {
		t.Fatalf("disk used %d exceeds total %d", second.DiskUsedBytes, second.DiskTotalBytes)
	}
}

func TestReadMemInfo(t *testing.T) {
	used, total, ok := readMemInfo()
	if !ok {
		t.Skip("/proc/meminfo unavailable in this environment")
	}
	if total == 0 {
		t.Fatal("expected non-zero total memory")
	}
	if used > total {
		t.Fatalf("used %d > total %d", used, total)
	}
}

func TestReadDiskUsageRoot(t *testing.T) {
	used, total, ok := readDiskUsage("/")
	if !ok {
		t.Skip("statfs unavailable")
	}
	if total == 0 {
		t.Fatal("expected non-zero disk total")
	}
	if used > total {
		t.Fatalf("used %d > total %d", used, total)
	}
}

func TestRound2(t *testing.T) {
	cases := map[float64]float64{1.25: 1.25, 0: 0, 12.345: 12.35, 99.999: 100.0, 0.126: 0.13}
	for in, want := range cases {
		if got := round2(in); got != want {
			t.Errorf("round2(%v) = %v, want %v", in, got, want)
		}
	}
}
