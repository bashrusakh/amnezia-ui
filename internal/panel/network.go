package panel

import (
	"time"

	"amnezia-ui/internal/store"
	"amnezia-ui/internal/traffic"
	"amnezia-ui/internal/web"
)

// trafficHistorySlots — сколько последних точек тика покрывают 5 минут.
// Значение ограничено сверху, чтобы чтение оставалось bounded даже при
// патологически малом интервале; при штатных 5 с это 60 точек.
func trafficHistorySlots(interval time.Duration) int {
	if interval <= 0 {
		interval = traffic.DefaultInterval
	}
	slots := int(dashboardHistoryWindow / interval)
	if slots < 1 {
		return 1
	}
	if slots > dashboardTrafficMaxSlots {
		return dashboardTrafficMaxSlots
	}
	return slots
}

// networkStatsFrom — маппинг текущих фактов трафика (те же значения, что у
// полосы статуса) и последних сохранённых точек истории в карточку сети.
// RX/TX остаются раздельными; высоты нормируются к общему пику обоих
// направлений, чтобы серии были сравнимы. Текущий флаг RateAvailable не
// подменяется историей: устаревшая серия остаётся историей.
func networkStatsFrom(current web.TrafficStats, metrics []store.Metric, slots int, interval time.Duration) web.NetworkStats {
	if slots < 1 {
		slots = 1
	}
	n := len(metrics)
	if n > slots {
		metrics = metrics[n-slots:]
		n = slots
	}

	out := web.NetworkStats{TrafficStats: current}
	out.History.HistoryMeta = historyMeta(interval, slots, n, lastMetricAt(metrics))

	var (
		rxAcc, txAcc   [dashboardChartBuckets]bucketAccumulator
		rxSum, txSum   uint64
		rxPeak, txPeak uint64
	)
	for i, m := range metrics {
		bucket := sampleBucket(i, n, slots)
		rxAcc[bucket].add(m.RxBps)
		txAcc[bucket].add(m.TxBps)
		rxSum += m.RxBps
		txSum += m.TxBps
		if m.RxBps > rxPeak {
			rxPeak = m.RxBps
		}
		if m.TxBps > txPeak {
			txPeak = m.TxBps
		}
	}

	peak := rxPeak
	if txPeak > peak {
		peak = txPeak
	}
	out.History.RxBuckets = normalizedBuckets(rxAcc, peak)
	out.History.TxBuckets = normalizedBuckets(txAcc, peak)
	if n > 0 {
		out.History.AverageRxBps = averageUint64(rxSum, n)
		out.History.AverageTxBps = averageUint64(txSum, n)
		out.History.PeakRxBps = rxPeak
		out.History.PeakTxBps = txPeak
	}
	return out
}

func lastMetricAt(metrics []store.Metric) time.Time {
	if len(metrics) == 0 {
		return time.Time{}
	}
	return metrics[len(metrics)-1].Ts
}
