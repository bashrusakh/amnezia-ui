package panel

import (
	"testing"

	"amnezia-ui/internal/sysinfo"
	"amnezia-ui/internal/web"
)

type fixedSystem struct {
	snap sysinfo.Snapshot
}

func (f fixedSystem) Snapshot() sysinfo.Snapshot { return f.snap }

func TestSystemStatsFromSnapshot(t *testing.T) {
	got := systemStatsFrom(sysinfo.Snapshot{
		CPU:  sysinfo.CPU{Available: true, Percent: 42, Cores: 8},
		RAM:  sysinfo.RAM{Available: true, UsedBytes: 4 << 30, TotalBytes: 16 << 30, Percent: 25},
		Disk: sysinfo.Disk{Available: true, UsedBytes: 75_000_000_000, TotalBytes: 100_000_000_000, Percent: 75},
	})
	want := web.SystemStats{
		CPU:  web.CPUStats{Available: true, Percent: 42, Cores: 8},
		RAM:  web.RAMStats{Available: true, UsedBytes: 4 << 30, TotalBytes: 16 << 30, Percent: 25},
		Disk: web.DiskStats{Available: true, UsedBytes: 75_000_000_000, TotalBytes: 100_000_000_000, Percent: 75},
	}
	if got != want {
		t.Errorf("systemStatsFrom = %+v, want %+v", got, want)
	}
}

// TestDashboardSystemSampler — nil-сэмплер (существующие тесты и запуск без
// метрик) даёт недоступные метрики; заданный сэмплер маппится в DashboardData.
func TestDashboardSystemSampler(t *testing.T) {
	e := newEnv(t)

	data := dashboardFacts(t, e)
	if data.System.CPU.Available || data.System.RAM.Available || data.System.Disk.Available {
		t.Fatalf("nil sampler must leave metrics unavailable: %+v", data.System)
	}

	e.app.system = fixedSystem{snap: sysinfo.Snapshot{
		CPU:  sysinfo.CPU{Available: true, Percent: 17, Cores: 4},
		RAM:  sysinfo.RAM{Available: true, UsedBytes: 2 << 30, TotalBytes: 8 << 30, Percent: 25},
		Disk: sysinfo.Disk{Available: true, UsedBytes: 30, TotalBytes: 120, Percent: 25},
	}}
	data = dashboardFacts(t, e)
	if !data.System.CPU.Available || data.System.CPU.Percent != 17 || data.System.CPU.Cores != 4 {
		t.Errorf("CPU = %+v, want available 17%% on 4 cores", data.System.CPU)
	}
	if !data.System.RAM.Available || data.System.RAM.TotalBytes != 8<<30 {
		t.Errorf("RAM = %+v, want available 8 GiB total", data.System.RAM)
	}
	if !data.System.Disk.Available || data.System.Disk.UsedBytes != 30 {
		t.Errorf("Disk = %+v, want available 30 used", data.System.Disk)
	}
}
