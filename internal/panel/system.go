package panel

import (
	"time"

	"amnezia-ui/internal/sysinfo"
	"amnezia-ui/internal/web"
)

// SystemSampler — источник текущего снимка и истории системных метрик.
// Реализуется *sysinfo.Sampler; Options.System необязателен: nil → метрики
// недоступны (Available=false, UI рендерит «—»).
type SystemSampler interface {
	Snapshot() sysinfo.Snapshot
	History() []sysinfo.Sample
	Interval() time.Duration
}

// systemStats возвращает снимок и историю для Dashboard; nil-сэмплер — пустые
// карточки с 50 missing-бакетами, а не отсутствие контрактной сетки.
func (a *App) systemStats() web.SystemStats {
	if a.system == nil {
		return web.SystemStats{
			CPU: web.CPUStats{Buckets: make([]web.ChartBucket, dashboardChartBuckets)},
			RAM: web.RAMStats{Buckets: make([]web.ChartBucket, dashboardChartBuckets)},
		}
	}
	return systemStatsFrom(a.system.Snapshot(), a.system.History(), a.system.Interval())
}

// systemStatsFrom — маппинг доменного снимка и истории в модель представления.
// Текущие значения уже ограничены сэмплером 0–100; история агрегирует только
// доступные точки, а недоступные оставляет пустыми столбцами.
func systemStatsFrom(snap sysinfo.Snapshot, history []sysinfo.Sample, interval time.Duration) web.SystemStats {
	out := web.SystemStats{
		CPU: web.CPUStats{
			Available: snap.CPU.Available,
			Percent:   snap.CPU.Percent,
			Cores:     snap.CPU.Cores,
		},
		RAM: web.RAMStats{
			Available:  snap.RAM.Available,
			UsedBytes:  snap.RAM.UsedBytes,
			TotalBytes: snap.RAM.TotalBytes,
			Percent:    snap.RAM.Percent,
		},
		Disk: web.DiskStats{
			Available:  snap.Disk.Available,
			UsedBytes:  snap.Disk.UsedBytes,
			TotalBytes: snap.Disk.TotalBytes,
			Percent:    snap.Disk.Percent,
		},
	}

	if len(history) > sysinfo.HistorySize {
		history = history[len(history)-sysinfo.HistorySize:]
	}
	out.History = historyMeta(interval, sysinfo.HistorySize, len(history), lastSampleAt(history))

	var (
		cpuAcc, ramAcc       [dashboardChartBuckets]bucketAccumulator
		cpuSum               uint64
		ramBytesSum          uint64
		ramPeakBytes         uint64
		cpuPeak              int
		cpuPoints, ramPoints int
	)
	n := len(history)
	for i, sample := range history {
		bucket := sampleBucket(i, n, sysinfo.HistorySize)

		if sample.CPU.Available {
			p := clampPercent(sample.CPU.Percent)
			cpuAcc[bucket].add(uint64(p))
			cpuSum += uint64(p)
			cpuPoints++
			if p > cpuPeak {
				cpuPeak = p
			}
		}
		if sample.RAM.Available {
			p := clampPercent(sample.RAM.Percent)
			ramAcc[bucket].add(uint64(p))
			ramBytesSum += sample.RAM.UsedBytes
			ramPoints++
			if sample.RAM.UsedBytes > ramPeakBytes {
				ramPeakBytes = sample.RAM.UsedBytes
			}
		}
	}

	out.CPU.HistoryPoints = cpuPoints
	out.CPU.AveragePercent = int(averageUint64(cpuSum, cpuPoints))
	out.CPU.PeakPercent = cpuPeak
	out.CPU.Buckets = normalizedBuckets(cpuAcc, uint64(cpuPeak+1))

	out.RAM.HistoryPoints = ramPoints
	out.RAM.AverageBytes = averageUint64(ramBytesSum, ramPoints)
	out.RAM.PeakBytes = ramPeakBytes
	out.RAM.Buckets = normalizedBuckets(ramAcc, 100)

	return out
}

func lastSampleAt(history []sysinfo.Sample) time.Time {
	if len(history) == 0 {
		return time.Time{}
	}
	return history[len(history)-1].At
}
