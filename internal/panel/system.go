package panel

import (
	"amnezia-ui/internal/sysinfo"
	"amnezia-ui/internal/web"
)

// SystemSampler — источник последнего снимка системных метрик. Реализуется
// *sysinfo.Sampler; Options.System необязателен: nil → метрики недоступны
// (Available=false, UI рендерит «—»).
type SystemSampler interface {
	Snapshot() sysinfo.Snapshot
}

// systemStats возвращает снимок для Dashboard; nil-сэмплер — нулевой
// SystemStats, а не выдуманные нули с Available=true.
func (a *App) systemStats() web.SystemStats {
	if a.system == nil {
		return web.SystemStats{}
	}
	return systemStatsFrom(a.system.Snapshot())
}

// systemStatsFrom — маппинг доменного снимка в модель представления.
// Percent уже ограничен сэмплером 0–100.
func systemStatsFrom(snap sysinfo.Snapshot) web.SystemStats {
	return web.SystemStats{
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
}
