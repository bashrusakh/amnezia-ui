package sysinfo

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseProcStat(t *testing.T) {
	const fixture = `cpu  100 20 30 800 50 10 5 5 7 9
cpu0 50 10 15 400 25 5 2 3 0 0
cpu1 50 10 15 400 25 5 3 2 0 0
intr 12345 0 0
ctxt 999
btime 1700000000
processes 4242
`
	got, err := parseProcStat(strings.NewReader(fixture))
	if err != nil {
		t.Fatalf("parseProcStat: %v", err)
	}
	// user+nice+system+idle+iowait+irq+softirq+steal (guest/guest_nice excluded).
	if got.total != 1020 {
		t.Errorf("total = %d, want 1020", got.total)
	}
	if want := uint64(1020 - 800 - 50); got.busy != want {
		t.Errorf("busy = %d, want %d (idle+iowait excluded)", got.busy, want)
	}
	if got.cores != 2 {
		t.Errorf("cores = %d, want 2", got.cores)
	}
}

func TestParseProcStatRejectsMalformed(t *testing.T) {
	for name, fixture := range map[string]string{
		"empty":         "",
		"not aggregate": "intr 1 2 3\n",
		"truncated":     "cpu 1 2 3\n",
		"bad tick":      "cpu 1 2 3 4 nope\n",
		"zero ticks":    "cpu 0 0 0 0\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseProcStat(strings.NewReader(fixture)); err == nil {
				t.Fatalf("parseProcStat(%q) succeeded, want error", fixture)
			}
		})
	}
}

func TestCPUPercent(t *testing.T) {
	t.Run("delta over real window", func(t *testing.T) {
		prev := cpuTimes{busy: 170, total: 1020}
		cur := cpuTimes{busy: 370, total: 2020}
		got, ok := cpuPercent(prev, cur)
		if !ok {
			t.Fatal("cpuPercent reported no window")
		}
		if got != 20 {
			t.Errorf("percent = %d, want 20", got)
		}
	})

	t.Run("idle window is a real zero", func(t *testing.T) {
		got, ok := cpuPercent(cpuTimes{busy: 10, total: 100}, cpuTimes{busy: 10, total: 200})
		if !ok || got != 0 {
			t.Errorf("cpuPercent = (%d, %v), want (0, true)", got, ok)
		}
	})

	t.Run("clamped to 100", func(t *testing.T) {
		got, ok := cpuPercent(cpuTimes{}, cpuTimes{busy: 250, total: 200})
		if !ok || got != 100 {
			t.Errorf("cpuPercent = (%d, %v), want (100, true)", got, ok)
		}
	})

	t.Run("counter reset or no ticks", func(t *testing.T) {
		for name, cur := range map[string]cpuTimes{
			"same total": {busy: 10, total: 100},
			"lower":      {busy: 5, total: 90},
			"busy reset": {busy: 1, total: 200},
		} {
			t.Run(name, func(t *testing.T) {
				if _, ok := cpuPercent(cpuTimes{busy: 10, total: 100}, cur); ok {
					t.Errorf("cpuPercent accepted impossible delta %+v", cur)
				}
			})
		}
	})
}

func TestParseMeminfo(t *testing.T) {
	t.Run("MemAvailable", func(t *testing.T) {
		const fixture = `MemTotal:       16384000 kB
MemFree:         1000000 kB
MemAvailable:    8192000 kB
Buffers:          200000 kB
Cached:          3000000 kB
SwapTotal:       4096000 kB
`
		got, err := parseMeminfo(strings.NewReader(fixture))
		if err != nil {
			t.Fatalf("parseMeminfo: %v", err)
		}
		if got.total != 16384000*1024 {
			t.Errorf("total = %d, want %d", got.total, uint64(16384000*1024))
		}
		if want := uint64((16384000 - 8192000) * 1024); got.used != want {
			t.Errorf("used = %d, want %d", got.used, want)
		}
		if pct := percent(got.used, got.total); pct != 50 {
			t.Errorf("percent = %d, want 50", pct)
		}
	})

	t.Run("fallback without MemAvailable", func(t *testing.T) {
		const fixture = `MemTotal:       1000000 kB
MemFree:         200000 kB
Buffers:         100000 kB
Cached:          300000 kB
`
		got, err := parseMeminfo(strings.NewReader(fixture))
		if err != nil {
			t.Fatalf("parseMeminfo: %v", err)
		}
		if want := uint64((1000000 - 600000) * 1024); got.used != want {
			t.Errorf("used = %d, want %d (free+buffers+cached available)", got.used, want)
		}
	})

	t.Run("available above total is clamped", func(t *testing.T) {
		got, err := parseMeminfo(strings.NewReader("MemTotal: 1000 kB\nMemAvailable: 2000 kB\n"))
		if err != nil {
			t.Fatalf("parseMeminfo: %v", err)
		}
		if got.used != 0 {
			t.Errorf("used = %d, want 0", got.used)
		}
	})

	for name, fixture := range map[string]string{
		"no total":     "MemAvailable: 100 kB\n",
		"no available": "MemTotal: 1000 kB\nBuffers: 1 kB\n",
		"bad value":    "MemTotal: nope kB\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseMeminfo(strings.NewReader(fixture)); err == nil {
				t.Fatalf("parseMeminfo(%q) succeeded, want error", fixture)
			}
		})
	}
}

func TestDiskUsageTempDir(t *testing.T) {
	dir := t.TempDir()
	used, total, err := diskUsage(dir)
	if err != nil {
		t.Fatalf("diskUsage: %v", err)
	}
	if total == 0 {
		t.Fatal("total = 0 on a real filesystem")
	}
	if used > total {
		t.Fatalf("used = %d > total = %d", used, total)
	}
	if pct := percent(used, total); pct < 0 || pct > 100 {
		t.Errorf("percent = %d, want 0..100", pct)
	}
	if _, _, err := diskUsage(filepath.Join(dir, "missing")); err == nil {
		t.Error("diskUsage on missing path succeeded, want error")
	}
}

func TestPercent(t *testing.T) {
	tests := []struct {
		used, total uint64
		want        int
	}{
		{0, 0, 0},
		{0, 100, 0},
		{1, 100, 1},
		{1, 3, 33},
		{2, 3, 67},
		{100, 100, 100},
		{200, 100, 100},
		{^uint64(0) - 1, ^uint64(0), 100},
	}
	for _, tc := range tests {
		if got := percent(tc.used, tc.total); got != tc.want {
			t.Errorf("percent(%d, %d) = %d, want %d", tc.used, tc.total, got, tc.want)
		}
	}
}

func TestSamplerSnapshot(t *testing.T) {
	proc := t.TempDir()
	writeFixture(t, filepath.Join(proc, "stat"), `cpu  100 20 30 800 50 10 5 5 0 0
cpu0 50 10 15 400 25 5 2 3 0 0
cpu1 50 10 15 400 25 5 3 2 0 0
`)
	writeFixture(t, filepath.Join(proc, "meminfo"), "MemTotal: 1000 kB\nMemAvailable: 250 kB\n")

	s, err := New(Options{DiskPath: t.TempDir(), ProcRoot: proc, Interval: time.Hour})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	s.refresh()
	snap := s.Snapshot()
	if snap.CPU.Available {
		t.Error("first CPU sample must be a baseline, not a utilization value")
	}
	if snap.CPU.Cores != 2 {
		t.Errorf("cores = %d, want 2", snap.CPU.Cores)
	}
	if !snap.RAM.Available || snap.RAM.Percent != 75 || snap.RAM.TotalBytes != 1000*1024 {
		t.Errorf("RAM = %+v, want available 75%% of 1000 KiB", snap.RAM)
	}
	if !snap.Disk.Available || snap.Disk.TotalBytes == 0 {
		t.Errorf("Disk = %+v, want available real filesystem", snap.Disk)
	}

	// Второе чтение: busy +200, total +1000 → 20%.
	writeFixture(t, filepath.Join(proc, "stat"), `cpu  300 20 30 1600 50 10 5 5 0 0
cpu0 150 10 15 800 25 5 2 3 0 0
cpu1 150 10 15 800 25 5 3 2 0 0
`)
	s.refresh()
	snap = s.Snapshot()
	if !snap.CPU.Available || snap.CPU.Percent != 20 {
		t.Errorf("CPU = %+v, want available 20%%", snap.CPU)
	}
}

func TestSamplerUnavailableMetrics(t *testing.T) {
	s, err := New(Options{DiskPath: t.TempDir(), ProcRoot: t.TempDir(), Interval: time.Hour})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	s.refresh()
	snap := s.Snapshot()
	if snap.CPU.Available || snap.RAM.Available {
		t.Errorf("missing procfs must stay unavailable: %+v", snap)
	}
	// Диск не зависит от procfs.
	if !snap.Disk.Available {
		t.Errorf("Disk = %+v, want available", snap.Disk)
	}
}

func TestNewRequiresDiskPath(t *testing.T) {
	if _, err := New(Options{ProcRoot: t.TempDir()}); err == nil {
		t.Fatal("New without DiskPath succeeded, want error")
	}
}

func TestRunStopsOnCancel(t *testing.T) {
	s, err := New(Options{DiskPath: t.TempDir(), ProcRoot: t.TempDir(), Interval: time.Hour})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop after context cancellation")
	}
}

func TestSamplerHistory(t *testing.T) {
	proc := t.TempDir()
	statPath := filepath.Join(proc, "stat")
	memPath := filepath.Join(proc, "meminfo")
	writeFixture(t, statPath, `cpu  200 0 0 800 0 0 0 0
cpu0 100 0 0 400 0 0 0 0
cpu1 100 0 0 400 0 0 0 0
`)
	writeFixture(t, memPath, "MemTotal: 1000 kB\nMemAvailable: 999 kB\n")
	s, err := New(Options{DiskPath: t.TempDir(), ProcRoot: proc, Interval: time.Hour})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Ring cap/order: 155 refreshes with a changing RAM value.
	for i := 1; i <= HistorySize+5; i++ {
		writeFixture(t, memPath, "MemTotal: 1000 kB\nMemAvailable: "+strconv.Itoa(1000-i)+" kB\n")
		s.refresh()
	}
	history := s.History()
	if len(history) != HistorySize {
		t.Fatalf("history len = %d, want %d", len(history), HistorySize)
	}
	if got := history[0].RAM.UsedBytes; got != 6*1024 {
		t.Errorf("oldest used = %d, want %d", got, 6*1024)
	}
	if got := history[len(history)-1].RAM.UsedBytes; got != uint64(HistorySize+5)*1024 {
		t.Errorf("newest used = %d, want %d", got, uint64(HistorySize+5)*1024)
	}
	if history[0].At.After(history[len(history)-1].At) {
		t.Error("history is not oldest→newest by timestamp")
	}

	// History copy isolation: mutating the returned slice must not leak.
	history[0].RAM.UsedBytes = 42
	history[len(history)-1].CPU.Percent = 99
	again := s.History()
	if again[0].RAM.UsedBytes != 6*1024 || again[len(again)-1].CPU.Percent != 0 {
		t.Errorf("history copy leaked mutation: first=%d lastCPU=%d",
			again[0].RAM.UsedBytes, again[len(again)-1].CPU.Percent)
	}
	if got := s.Snapshot().RAM.UsedBytes; got != uint64(HistorySize+5)*1024 {
		t.Errorf("Snapshot used = %d after history mutation", got)
	}

	// Per-metric availability and CPU baseline reset across a failed read.
	writeFixture(t, memPath, "MemTotal: 1000 kB\nMemAvailable: 250 kB\n")
	for _, step := range []struct {
		stat string
		ok   bool
		pct  int
	}{
		{stat: "cpu  250 0 0 850 0 0 0 0\n", ok: true, pct: 50},
		{stat: "", ok: false},
		{stat: "cpu  600 0 0 2400 0 0 0 0\n", ok: false},
		{stat: "cpu  800 0 0 3200 0 0 0 0\n", ok: true, pct: 20},
	} {
		if step.stat == "" {
			if err := os.Remove(statPath); err != nil {
				t.Fatalf("remove stat: %v", err)
			}
		} else {
			writeFixture(t, statPath, step.stat)
		}
		s.refresh()
	}
	recent := s.History()
	recent = recent[len(recent)-4:]
	for i, want := range []struct {
		ok  bool
		pct int
	}{{true, 50}, {false, 0}, {false, 0}, {true, 20}} {
		if got := recent[i].CPU; got.Available != want.ok || got.Percent != want.pct {
			t.Errorf("recent CPU %d = %+v, want available %v %d%%", i, got, want.ok, want.pct)
		}
		if !recent[i].RAM.Available || recent[i].RAM.Percent != 75 || !recent[i].Disk.Available {
			t.Errorf("recent %d lost per-metric availability: RAM=%+v Disk=%+v",
				i, recent[i].RAM, recent[i].Disk)
		}
	}

	// Concurrent Snapshot/History safety; the race detector is the oracle.
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(stop)
		for i := 0; i < 200; i++ {
			s.refresh()
		}
	}()
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_ = s.Snapshot()
					_ = s.History()
				}
			}
		}()
	}
	wg.Wait()
	if got := len(s.History()); got > HistorySize {
		t.Errorf("history len = %d, want <= %d", got, HistorySize)
	}
}

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
