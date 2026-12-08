// Package sysinfo собирает системные метрики хоста/VM для Dashboard:
// загрузку CPU по дельте /proc/stat между сэмплами, память по /proc/meminfo
// и занятость файловой системы каталога состояния AWG через statfs.
//
// Linux, без привилегий: только чтение /proc и statfs. Нулевые значения при
// Available=false не являются фактом — потребитель обязан показать «—».
package sysinfo

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// DefaultInterval — окно дельты CPU и период фонового обновления снимка.
const DefaultInterval = 2 * time.Second

// HistorySize — ёмкость истории снимков: 5 минут при DefaultInterval
// (150 × 2 с). Недоступные точки остаются в истории с Available=false:
// отсутствие данных — факт, а не измеренный ноль.
const HistorySize = 150

// CPU — загрузка процессора за окно между двумя чтениями /proc/stat.
type CPU struct {
	Available bool // удалось посчитать дельту; false — данных ещё/уже нет
	Percent   int  // 0–100; при Available=false не значим
	Cores     int  // число CPU (строки cpuN в /proc/stat); 0 → «—»
}

// RAM — память хоста: used = total − available (MemAvailable, иначе оценка).
type RAM struct {
	Available  bool
	UsedBytes  uint64
	TotalBytes uint64
	Percent    int // 0–100; при Available=false не значим
}

// Disk — занятость файловой системы, содержащей каталог состояния AWG.
type Disk struct {
	Available  bool
	UsedBytes  uint64
	TotalBytes uint64
	Percent    int // 0–100; при Available=false не значим
}

// Snapshot — последний снимок; копия выдаётся без блокировки читателя на I/O.
type Snapshot struct {
	CPU  CPU
	RAM  RAM
	Disk Disk
}

// Sample — точка истории: снимок и время его обновления.
type Sample struct {
	At time.Time
	Snapshot
}

// Options — параметры сэмплера.
type Options struct {
	// DiskPath — каталог, по файловой системе которого считается занятость
	// (в панели — каталог состояния AWG / host volume, не overlay контейнера).
	DiskPath string
	// ProcRoot — корень procfs; пусто → "/proc" (подмена для тестов).
	ProcRoot string
	// Interval — период обновления; <=0 → DefaultInterval.
	Interval time.Duration
}

// Sampler — фоновый сборщик снимка. Run блокируется до отмены ctx; Snapshot
// безопасен для параллельных запросов.
type Sampler struct {
	procRoot string
	diskPath string
	interval time.Duration

	mu   sync.RWMutex
	snap Snapshot
	// history — последние HistorySize снимков, старые → новые. Пишет только
	// refresh под mu; History отдаёт копию.
	history []Sample

	// prevCPU/havePrev принадлежат только горутине Run (refresh).
	prevCPU  cpuTimes
	havePrev bool
}

// New проверяет параметры; I/O не выполняется.
func New(opts Options) (*Sampler, error) {
	if strings.TrimSpace(opts.DiskPath) == "" {
		return nil, errors.New("sysinfo: disk path is required")
	}
	procRoot := opts.ProcRoot
	if procRoot == "" {
		procRoot = "/proc"
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Sampler{
		procRoot: procRoot,
		diskPath: opts.DiskPath,
		interval: interval,
	}, nil
}

// Snapshot возвращает последний снимок (значение, без ссылок на внутреннее
// состояние). До первого refresh все Available=false.
func (s *Sampler) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap
}

// Interval — фактический период обновления снимка (для подписи окна истории).
func (s *Sampler) Interval() time.Duration { return s.interval }

// History возвращает копию последних снимков от старых к новым (не более
// HistorySize). Копия безопасна для конкурентных читателей: изменения
// возвращённого среза и его элементов не затрагивают состояние сэмплера.
func (s *Sampler) History() []Sample {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Sample, len(s.history))
	copy(out, s.history)
	return out
}

// Run собирает первый снимок и обновляет его каждые Interval до отмены ctx.
// Первое чтение CPU — baseline: Percent появится со второго снимка (реальное
// окно Interval), RAM/Disk доступны сразу.
func (s *Sampler) Run(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	default:
	}
	s.refresh()

	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.refresh()
		}
	}
}

// refresh обновляет снимок. Ошибка одной метрики не скрывает остальные:
// соответствующая Available=false, значения сбрасываются в ноль.
func (s *Sampler) refresh() {
	var snap Snapshot

	current, err := readCPUStats(filepath.Join(s.procRoot, "stat"))
	if err == nil {
		snap.CPU.Cores = current.cores
		if s.havePrev {
			if pct, ok := cpuPercent(s.prevCPU, current); ok {
				snap.CPU.Available = true
				snap.CPU.Percent = pct
			}
		}
		s.prevCPU = current
		s.havePrev = true
	} else {
		// Сброс baseline: после сбоя окно начнётся заново, без фальшивой дельты.
		s.havePrev = false
	}

	if mem, err := readMemInfo(filepath.Join(s.procRoot, "meminfo")); err == nil {
		snap.RAM = RAM{
			Available:  true,
			UsedBytes:  mem.used,
			TotalBytes: mem.total,
			Percent:    percent(mem.used, mem.total),
		}
	}

	if used, total, err := diskUsage(s.diskPath); err == nil {
		snap.Disk = Disk{
			Available:  true,
			UsedBytes:  used,
			TotalBytes: total,
			Percent:    percent(used, total),
		}
	}

	s.mu.Lock()
	s.snap = snap
	s.appendHistoryLocked(time.Now(), snap)
	s.mu.Unlock()
}

// appendHistoryLocked добавляет снимок в ограниченную историю (mu удерживается).
// При переполнении старейшая точка вытесняется; порядок старые → новые.
func (s *Sampler) appendHistoryLocked(at time.Time, snap Snapshot) {
	sample := Sample{At: at, Snapshot: snap}
	if len(s.history) < HistorySize {
		s.history = append(s.history, sample)
		return
	}
	copy(s.history, s.history[1:])
	s.history[HistorySize-1] = sample
}

// cpuTimes — агрегированные тики первого поля cpu в /proc/stat.
type cpuTimes struct {
	busy  uint64 // total − (idle + iowait)
	total uint64
	cores int
}

// parseProcStat читает агрегированную строку "cpu" и считает строки cpuN.
// Суммируются первые 8 полей (user…steal): guest/guest_nice уже входят в
// user/nice и не должны учитываться дважды.
func parseProcStat(r io.Reader) (cpuTimes, error) {
	var out cpuTimes
	scanner := bufio.NewScanner(r)
	seenAggregate := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}

		if !seenAggregate {
			seenAggregate = true
			if fields[0] != "cpu" || len(fields) < 5 {
				return cpuTimes{}, fmt.Errorf("sysinfo: /proc/stat: unexpected first line %q", fields[0])
			}
			nums := fields[1:]
			if len(nums) > 8 {
				nums = nums[:8]
			}
			ticks := make([]uint64, len(nums))
			var total uint64
			for i, raw := range nums {
				v, err := strconv.ParseUint(raw, 10, 64)
				if err != nil {
					return cpuTimes{}, fmt.Errorf("sysinfo: /proc/stat: %w", err)
				}
				ticks[i] = v
				total += v
			}
			if total == 0 {
				return cpuTimes{}, errors.New("sysinfo: /proc/stat: no cpu ticks")
			}
			idle := ticks[3]
			if len(ticks) >= 5 {
				idle += ticks[4]
			}
			out.busy = total - idle
			out.total = total
			continue
		}

		if len(fields[0]) > 3 && strings.HasPrefix(fields[0], "cpu") {
			out.cores++
		}
	}
	if err := scanner.Err(); err != nil {
		return cpuTimes{}, err
	}
	if !seenAggregate {
		return cpuTimes{}, errors.New("sysinfo: /proc/stat: empty")
	}
	return out, nil
}

// cpuPercent — загрузка за окно prev→cur; false при сбросе/отсутствии дельты.
func cpuPercent(prev, cur cpuTimes) (int, bool) {
	if cur.total <= prev.total || cur.busy < prev.busy {
		return 0, false
	}
	total := cur.total - prev.total
	busy := cur.busy - prev.busy
	if busy > total {
		busy = total
	}
	return percent(busy, total), true
}

// readCPUStats читает /proc/stat; при отсутствии cpuN берёт runtime.NumCPU.
func readCPUStats(path string) (cpuTimes, error) {
	f, err := os.Open(path)
	if err != nil {
		return cpuTimes{}, err
	}
	defer f.Close()

	st, err := parseProcStat(f)
	if err != nil {
		return cpuTimes{}, err
	}
	if st.cores == 0 {
		st.cores = runtime.NumCPU()
	}
	return st, nil
}

type memValues struct {
	used  uint64
	total uint64
}

// parseMeminfo читает /proc/meminfo. used = MemTotal − MemAvailable;
// без MemAvailable — оценка MemFree + Buffers + Cached (как у старых ядер).
func parseMeminfo(r io.Reader) (memValues, error) {
	values := make(map[string]uint64, 5)
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		switch key {
		case "MemTotal", "MemAvailable", "MemFree", "Buffers", "Cached":
		default:
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			return memValues{}, fmt.Errorf("sysinfo: /proc/meminfo: %s has no value", key)
		}
		v, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return memValues{}, fmt.Errorf("sysinfo: /proc/meminfo: %s: %w", key, err)
		}
		values[key] = v
	}
	if err := scanner.Err(); err != nil {
		return memValues{}, err
	}

	totalKB, ok := values["MemTotal"]
	if !ok || totalKB == 0 {
		return memValues{}, errors.New("sysinfo: /proc/meminfo: MemTotal missing")
	}
	availKB, ok := values["MemAvailable"]
	if !ok {
		freeKB, ok := values["MemFree"]
		if !ok {
			return memValues{}, errors.New("sysinfo: /proc/meminfo: neither MemAvailable nor MemFree")
		}
		availKB = freeKB + values["Buffers"] + values["Cached"]
	}

	// meminfo измеряется в KiB.
	total := totalKB * 1024
	available := availKB * 1024
	if available > total {
		available = total
	}
	return memValues{used: total - available, total: total}, nil
}

// readMemInfo читает /proc/meminfo.
func readMemInfo(path string) (memValues, error) {
	f, err := os.Open(path)
	if err != nil {
		return memValues{}, err
	}
	defer f.Close()
	return parseMeminfo(f)
}

// diskUsage — занятость ФС, содержащей path. total = Blocks×Bsize;
// used = (Blocks−Bfree)×Bsize (зарезервированные блоки не считаются свободными).
func diskUsage(path string) (used, total uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, fmt.Errorf("sysinfo: statfs %s: %w", path, err)
	}
	if st.Bsize <= 0 {
		return 0, 0, fmt.Errorf("sysinfo: statfs %s: invalid block size %d", path, st.Bsize)
	}
	blockSize := uint64(st.Bsize)
	total = uint64(st.Blocks) * blockSize
	if total == 0 {
		return 0, 0, fmt.Errorf("sysinfo: statfs %s: zero filesystem size", path)
	}
	free := uint64(st.Bfree) * blockSize
	if free > total {
		free = total
	}
	return total - free, total, nil
}

// percent — округлённый процент used/total, всегда 0–100. Целочисленная
// арифметика через bits исключает переполнение used×100 на больших ФС.
func percent(used, total uint64) int {
	if total == 0 {
		return 0
	}
	if used >= total {
		return 100
	}
	hi, lo := bits.Mul64(used, 100)
	lo, carry := bits.Add64(lo, total/2, 0)
	hi += carry
	if hi >= total {
		return 100
	}
	q, _ := bits.Div64(hi, lo, total)
	if q > 100 {
		return 100
	}
	return int(q)
}
