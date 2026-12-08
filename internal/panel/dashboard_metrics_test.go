package panel

import (
	"testing"
	"time"

	"amnezia-ui/internal/store"
	"amnezia-ui/internal/sysinfo"
	"amnezia-ui/internal/web"
)

func TestSystemHistory(t *testing.T) {
	base := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	history := make([]sysinfo.Sample, sysinfo.HistorySize)
	for i := range history {
		cpuPercent := 1
		if i >= len(history)-3 {
			cpuPercent = 2
		}
		history[i] = sysinfo.Sample{
			At: base.Add(time.Duration(i) * 2 * time.Second),
			Snapshot: sysinfo.Snapshot{
				CPU: sysinfo.CPU{Available: true, Percent: cpuPercent, Cores: 4},
				RAM: sysinfo.RAM{Available: true, UsedBytes: 512, TotalBytes: 1024, Percent: 50},
			},
		}
	}
	got := systemStatsFrom(sysinfo.Snapshot{}, history, 2*time.Second)
	if got.History.Interval != 2*time.Second || got.History.Window != 5*time.Minute ||
		got.History.Points != sysinfo.HistorySize || !got.History.LastAt.Equal(history[len(history)-1].At) {
		t.Errorf("History meta = %+v", got.History)
	}
	if got.CPU.HistoryPoints != sysinfo.HistorySize || got.CPU.AveragePercent != 1 ||
		got.CPU.PeakPercent != 2 || got.RAM.HistoryPoints != sysinfo.HistorySize ||
		got.RAM.AverageBytes != 512 || got.RAM.PeakBytes != 512 {
		t.Errorf("history stats = CPU %+v RAM %+v", got.CPU, got.RAM)
	}
	if len(got.CPU.Buckets) != dashboardChartBuckets || len(got.RAM.Buckets) != dashboardChartBuckets {
		t.Fatalf("buckets = %d/%d, want %d", len(got.CPU.Buckets), len(got.RAM.Buckets), dashboardChartBuckets)
	}
	// CPU scales to the observed 2% peak plus one point of headroom (1%→33,
	// 2%→67); RAM scales to 100% of capacity (50%→50).
	if got.CPU.Buckets[0].Height != 33 || got.CPU.Buckets[dashboardChartBuckets-1].Height != 67 ||
		got.RAM.Buckets[0].Height != 50 {
		t.Errorf("heights = CPU %d/%d RAM %d, want 33/67/50",
			got.CPU.Buckets[0].Height, got.CPU.Buckets[dashboardChartBuckets-1].Height,
			got.RAM.Buckets[0].Height)
	}
	for i := range got.CPU.Buckets {
		if !got.CPU.Buckets[i].Available || !got.RAM.Buckets[i].Available {
			t.Fatalf("bucket %d unavailable with a full history", i)
		}
	}

	// Six-sample short series: right alignment, unavailable buckets, and
	// measured zero vs missing data.
	short := make([]sysinfo.Sample, 6)
	for i := range short {
		short[i] = sysinfo.Sample{At: base.Add(time.Duration(i) * 2 * time.Second)}
		if i >= 2 {
			short[i].CPU = sysinfo.CPU{Available: true, Percent: 0, Cores: 4}
		}
		if i >= 3 {
			short[i].RAM = sysinfo.RAM{Available: true, UsedBytes: 0, TotalBytes: 1024, Percent: 0}
		}
	}
	got = systemStatsFrom(sysinfo.Snapshot{}, short, 2*time.Second)
	if got.CPU.Buckets[0].Available || !got.CPU.Buckets[48].Available ||
		!got.CPU.Buckets[49].Available || got.CPU.Buckets[48].Height != 0 ||
		got.CPU.Buckets[49].Height != 0 {
		t.Errorf("short CPU buckets = %+v / %+v / %+v",
			got.CPU.Buckets[0], got.CPU.Buckets[48], got.CPU.Buckets[49])
	}
	if got.RAM.Buckets[48].Available || !got.RAM.Buckets[49].Available ||
		got.RAM.Buckets[49].Height != 0 {
		t.Errorf("short RAM buckets = %+v / %+v", got.RAM.Buckets[48], got.RAM.Buckets[49])
	}
	if got.CPU.HistoryPoints != 4 || got.CPU.AveragePercent != 0 || got.CPU.PeakPercent != 0 ||
		got.RAM.HistoryPoints != 3 || got.RAM.AverageBytes != 0 || got.RAM.PeakBytes != 0 {
		t.Errorf("short stats = CPU %+v RAM %+v", got.CPU, got.RAM)
	}
}

func TestNetworkStats(t *testing.T) {
	base := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	current := web.TrafficStats{
		RXBytes: 1_000, TXBytes: 2_000, RxBps: 1_000, TxBps: 2_000,
		CountersOK: true, TotalsKnown: true, RateAvailable: true,
		At: base.Add(5 * time.Minute), RateAt: base.Add(5 * time.Minute),
	}
	full := make([]store.Metric, 60)
	for i := range full {
		full[i] = store.Metric{Ts: base.Add(time.Duration(i) * 5 * time.Second), RxBps: 1_000, TxBps: 2_000}
	}
	got := networkStatsFrom(current, full, 60, 5*time.Second)
	if got.TrafficStats != current {
		t.Errorf("current facts changed: got %+v, want %+v", got.TrafficStats, current)
	}
	if got.History.Interval != 5*time.Second || got.History.Window != 5*time.Minute ||
		got.History.Points != 60 || !got.History.LastAt.Equal(full[len(full)-1].Ts) ||
		got.History.AverageRxBps != 1_000 || got.History.PeakRxBps != 1_000 ||
		got.History.AverageTxBps != 2_000 || got.History.PeakTxBps != 2_000 {
		t.Errorf("network history = %+v", got.History)
	}
	if len(got.History.RxBuckets) != dashboardChartBuckets || len(got.History.TxBuckets) != dashboardChartBuckets {
		t.Fatalf("buckets = %d/%d, want %d", len(got.History.RxBuckets), len(got.History.TxBuckets), dashboardChartBuckets)
	}
	// Both directions share the 2000 bps peak: RX height 50, TX height 100.
	for i := range got.History.RxBuckets {
		if !got.History.RxBuckets[i].Available || !got.History.TxBuckets[i].Available ||
			got.History.RxBuckets[i].Height != 50 || got.History.TxBuckets[i].Height != 100 {
			t.Fatalf("bucket %d = rx %+v tx %+v, want 50/100", i, got.History.RxBuckets[i], got.History.TxBuckets[i])
		}
	}

	// Stale current flags are preserved while history remains history.
	stale := current
	stale.RateAvailable, stale.CountersOK = false, false
	got = networkStatsFrom(stale, full[:2], 60, 5*time.Second)
	if got.TrafficStats != stale || got.RateAvailable || got.CountersOK ||
		got.History.Points != 2 || got.History.PeakRxBps != 1_000 || got.History.PeakTxBps != 2_000 {
		t.Errorf("stale network = %+v", got)
	}

	// Empty store: 50 unavailable buckets. A stored 0/0 rate is a real measured
	// zero in the last bucket.
	got = networkStatsFrom(web.TrafficStats{}, nil, 60, 5*time.Second)
	if got.History.Points != 0 || !got.History.LastAt.IsZero() ||
		len(got.History.RxBuckets) != dashboardChartBuckets {
		t.Errorf("empty history = %+v", got.History)
	}
	for i, bucket := range got.History.RxBuckets {
		if bucket.Available {
			t.Fatalf("empty bucket %d available", i)
		}
	}
	got = networkStatsFrom(web.TrafficStats{}, []store.Metric{{Ts: base, RxBps: 0, TxBps: 0}}, 60, 5*time.Second)
	if got.History.Points != 1 || got.History.AverageRxBps != 0 || got.History.PeakRxBps != 0 ||
		!got.History.RxBuckets[dashboardChartBuckets-1].Available ||
		got.History.RxBuckets[dashboardChartBuckets-1].Height != 0 {
		t.Errorf("measured zero = %+v", got.History)
	}

	// Short series is right aligned; only the newest limit points are kept.
	short := make([]store.Metric, 5)
	for i := range short {
		short[i] = store.Metric{Ts: base.Add(time.Duration(i) * 5 * time.Second), RxBps: 500, TxBps: 500}
	}
	got = networkStatsFrom(web.TrafficStats{}, short, 60, 5*time.Second)
	if got.History.Points != 5 || got.History.RxBuckets[0].Available ||
		!got.History.RxBuckets[dashboardChartBuckets-1].Available ||
		got.History.RxBuckets[dashboardChartBuckets-1].Height != 100 {
		t.Errorf("short network = %+v", got.History)
	}
	limited := []store.Metric{
		{Ts: base, RxBps: 999_999, TxBps: 999_999},
		{Ts: base.Add(5 * time.Second), RxBps: 100, TxBps: 100},
		{Ts: base.Add(10 * time.Second), RxBps: 200, TxBps: 200},
	}
	got = networkStatsFrom(web.TrafficStats{}, limited, 2, 5*time.Second)
	if got.History.Points != 2 || got.History.PeakRxBps != 200 || got.History.PeakTxBps != 200 ||
		!got.History.LastAt.Equal(limited[2].Ts) {
		t.Errorf("limited network = %+v", got.History)
	}

	for _, tc := range []struct {
		interval time.Duration
		want     int
	}{
		{interval: 5 * time.Second, want: 60},
		{interval: 10 * time.Second, want: 30},
		{interval: 0, want: 60},
		{interval: 500 * time.Millisecond, want: dashboardTrafficMaxSlots},
	} {
		if slots := trafficHistorySlots(tc.interval); slots != tc.want {
			t.Errorf("trafficHistorySlots(%v) = %d, want %d", tc.interval, slots, tc.want)
		}
	}
}
