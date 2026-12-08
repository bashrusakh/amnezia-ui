package panel

import (
	"time"

	"amnezia-ui/internal/web"
)

// Параметры серверных мини-диаграмм Dashboard: 50 столбцов на окно 5 минут.
// Сетка фиксирована, поэтому пропуски истории видны как пустые столбцы, а не
// растягивают серию на всю ширину.
const (
	dashboardChartBuckets  = 50
	dashboardHistoryWindow = 5 * time.Minute
	// dashboardTrafficMaxSlots ограничивает чтение истории при патологически
	// малом интервале тика; при интервале ≥ 1 с окно остаётся полными 5 мин.
	dashboardTrafficMaxSlots = 300
)

// bucketAccumulator — накопление значений одного столбца диаграммы.
type bucketAccumulator struct {
	sum   uint64
	count int
}

func (a *bucketAccumulator) add(v uint64) {
	a.sum += v
	a.count++
}

// average — округлённое среднее; отсутствие точек даёт 0.
func (a *bucketAccumulator) average() uint64 {
	if a.count == 0 {
		return 0
	}
	return (a.sum + uint64(a.count)/2) / uint64(a.count)
}

// sampleBucket раскладывает i-ю из n точек (старые → новые) по фиксированной
// сетке slots позиций и возвращает номер столбца. Серия прижимается вправо:
// недостающая история остаётся пустыми столбцами слева. Последняя точка всегда
// попадает в последний столбец, чтобы «сейчас» было у правого края.
func sampleBucket(i, n, slots int) int {
	pos := slots - n + i
	if pos < 0 {
		pos = 0
	}
	if pos >= slots {
		pos = slots - 1
	}
	bucket := pos * dashboardChartBuckets / slots
	if pos == slots-1 {
		bucket = dashboardChartBuckets - 1
	}
	if bucket < 0 {
		return 0
	}
	if bucket >= dashboardChartBuckets {
		return dashboardChartBuckets - 1
	}
	return bucket
}

// normalizedBuckets превращает накопленные значения в столбцы 0–100 относительно
// scale (пик или ёмкость). Измеренный ноль остаётся доступным столбцом высоты 0.
func normalizedBuckets(acc [dashboardChartBuckets]bucketAccumulator, scale uint64) []web.ChartBucket {
	out := make([]web.ChartBucket, dashboardChartBuckets)
	for i := range acc {
		if acc[i].count == 0 {
			continue
		}
		height := 0
		if scale > 0 {
			height = int((acc[i].average()*100 + scale/2) / scale)
			if height > 100 {
				height = 100
			}
		}
		out[i] = web.ChartBucket{Available: true, Height: height}
	}
	return out
}

// historyMeta собирает подпись окна: интервал, номинальный охват сетки и
// фактическое число точек.
func historyMeta(interval time.Duration, slots, points int, lastAt time.Time) web.HistoryMeta {
	meta := web.HistoryMeta{Interval: interval, Points: points, LastAt: lastAt}
	if interval > 0 && slots > 0 {
		meta.Window = interval * time.Duration(slots)
	}
	return meta
}

// averageUint64 — округлённое среднее; n=0 даёт 0.
func averageUint64(sum uint64, n int) uint64 {
	if n <= 0 {
		return 0
	}
	return (sum + uint64(n)/2) / uint64(n)
}

func clampPercent(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
