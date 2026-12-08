package panel

import (
	"slices"
	"strings"
	"testing"
	"time"

	"amnezia-ui/internal/sysinfo"
	"amnezia-ui/internal/web"
)

type fixedSystem struct {
	snap    sysinfo.Snapshot
	history []sysinfo.Sample
}

func (f fixedSystem) Snapshot() sysinfo.Snapshot { return f.snap }
func (f fixedSystem) History() []sysinfo.Sample  { return f.history }

func TestSystemStatsMappingAndDashboardWiring(t *testing.T) {
	snap := sysinfo.Snapshot{
		CPU:  sysinfo.CPU{Available: true, Percent: 42, Cores: 8},
		RAM:  sysinfo.RAM{Available: true, UsedBytes: 4 << 30, TotalBytes: 16 << 30, Percent: 25},
		Disk: sysinfo.Disk{Available: true, UsedBytes: 75_000_000_000, TotalBytes: 100_000_000_000, Percent: 75},
	}
	got := systemStatsFrom(snap, nil)
	if !got.CPU.Available || got.CPU.Percent != 42 || got.CPU.Cores != 8 ||
		!got.RAM.Available || got.RAM.UsedBytes != 4<<30 || got.RAM.TotalBytes != 16<<30 ||
		got.RAM.Percent != 25 || !got.Disk.Available || got.Disk.UsedBytes != 75_000_000_000 ||
		got.Disk.TotalBytes != 100_000_000_000 || got.Disk.Percent != 75 {
		t.Errorf("current mapping = CPU %+v RAM %+v Disk %+v", got.CPU, got.RAM, got.Disk)
	}
	if !got.CPU.LastAt.IsZero() || !got.RAM.LastAt.IsZero() {
		t.Errorf("LastAt without history = CPU %v RAM %v, want zero", got.CPU.LastAt, got.RAM.LastAt)
	}
	for name, buckets := range map[string][]web.ChartBucket{"cpu": got.CPU.Buckets, "ram": got.RAM.Buckets} {
		if len(buckets) != dashboardChartBuckets {
			t.Errorf("%s buckets = %d, want %d", name, len(buckets), dashboardChartBuckets)
		}
		for i, bucket := range buckets {
			if bucket.Available {
				t.Errorf("%s bucket %d is available without history", name, i)
			}
		}
	}

	// Integration path: nil sampler stays unknown; a fixed sampler supplies
	// both the current card values and the history buckets.
	e := newEnv(t)
	data := dashboardFacts(t, e)
	if data.System.CPU.Available || data.System.RAM.Available || data.System.Disk.Available ||
		data.System.CPU.Percent != 0 || data.System.RAM.UsedBytes != 0 ||
		!slices.Equal(data.System.CPU.Buckets, make([]web.ChartBucket, dashboardChartBuckets)) ||
		!slices.Equal(data.System.RAM.Buckets, make([]web.ChartBucket, dashboardChartBuckets)) ||
		!data.System.CPU.LastAt.IsZero() || !data.System.RAM.LastAt.IsZero() {
		t.Fatalf("nil sampler must stay unavailable with 50 missing buckets: %+v", data.System)
	}
	body := e.do("GET", "/dashboard/status", nil, e.completeSetup(testUser, testPass)).Body.String()
	if got, fake := strings.Count(body, `<span class="dash-chart-bar"`), strings.Contains(body, "is-on"); got != 6*dashboardChartBuckets || fake {
		t.Fatalf("fragment chart placeholders = %d (dense+coarse), fake bars = %v", got, fake)
	}
	base := time.Now().Add(-time.Second)
	e.app.system = fixedSystem{snap: snap, history: []sysinfo.Sample{
		{At: base, Snapshot: sysinfo.Snapshot{
			CPU: sysinfo.CPU{Available: true, Percent: 10, Cores: 8},
			RAM: sysinfo.RAM{Available: true, UsedBytes: 1 << 30, TotalBytes: 16 << 30, Percent: 13},
		}},
		{At: base.Add(time.Second), Snapshot: sysinfo.Snapshot{
			CPU: sysinfo.CPU{Available: true, Percent: 20, Cores: 8},
			RAM: sysinfo.RAM{Available: true, UsedBytes: 3 << 30, TotalBytes: 16 << 30, Percent: 38},
		}},
	}}
	data = dashboardFacts(t, e)
	if data.System.CPU.Percent != 42 || data.System.Disk.Percent != 75 ||
		!data.System.CPU.LastAt.Equal(base.Add(time.Second)) ||
		!data.System.RAM.LastAt.Equal(base.Add(time.Second)) ||
		len(data.System.CPU.Buckets) != dashboardChartBuckets ||
		len(data.System.RAM.Buckets) != dashboardChartBuckets {
		t.Errorf("dashboard system = CPU %+v RAM %+v Disk %+v",
			data.System.CPU, data.System.RAM, data.System.Disk)
	}
}
