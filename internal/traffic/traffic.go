// Package traffic — домен учёта трафика и ограничений (ТЗ §6, §10, Этап 5):
//
//   - накопительная квота: дельты счётчиков `awg show <iface> transfer` с
//     детекцией сброса, периоды Daily/Monthly/No reset, порог 80 %,
//     автоотключение и ручное восстановление доступа (§6.2/§6.3);
//   - лимиты скорости через tc-цепочку (internal/tc), независимые по
//     направлениям (§6.1);
//   - тик учёта: опрос → ApplyTick (A3/A4) → автоотключение → сверка tc →
//     семпл истории скорости (§10);
//   - данные мониторинга (снимок + короткая история из bucket metrics).
//
// Учётная база квоты (решение владельца): used = rx + tx — суммарный объём
// переданных данных; учитываемые байты — внутренний IP-пакет + 32–44 байта на
// пакет (bulk-TCP ≈ +6.14 % к байтам приложения). Счётчики in-memory и
// обнуляются при awg-quick down/up и docker restart, поэтому накопление идёт от
// сохранённой базы: дельта = new − saved, а при new < saved (сброс) — delta = new
// (новой считается только та часть, что передана после сброса; §6.3 «с
// сохранением предыдущих значений»).
package traffic

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/tc"
)

// Каденс и границы ввода.
const (
	// DefaultInterval — период тика учёта/метрик/сверки tc. Выбор 5 с —
	// минимум рекомендованного ориентира 5–15 с: превышение квоты между
	// опросами ≤ rate×interval (при 5 Mbit ≈ 3.1 МБ, 0.3 % квоты в 1 ГБ);
	// две exec-серии на тик ≈ 20 мс (≈0.4 % CPU); тот же тик семплирует
	// историю (5 с × 24 ч = 17 280 точек ≤ предела 50 000).
	DefaultInterval = 5 * time.Second
	// tickBudget — предел одной серии опросов/команд на тик.
	tickBudget = 4 * time.Second

	// MaxRateMbps — верхняя граница лимита скорости (§6.1), Мбит/с.
	// Значение хранится в store (ValidateSnapshot — владелец проверки записи
	// limits при Replace/restore); здесь — алиас публичного API домена.
	MaxRateMbps = store.MaxRateMbps
	// MaxQuotaGB — верхняя граница квоты, ГБ.
	MaxQuotaGB = 1_000_000
	// GBBytes — «GB» квоты = 10^9 байт (десятичная единица, §6.2).
	GBBytes = 1_000_000_000

	// HistoryPoints — сколько точек истории отдаёт снимок мониторинга
	// (1 час при тике 5 с; полный объём хранения регулирует retention).
	HistoryPoints = 720

	// onlineThresholdSetting — ключ порога «online» (§4.2, закрытие N2):
	// читает internal/clients, пишет POST /settings/monitoring.
	onlineThresholdSetting = clients.OnlineThresholdSetting
)

// Ошибки домена.
var (
	// ErrInvalidRate/ErrInvalidQuota/ErrInvalidPeriod — валидационный класс
	// (коды полей → ключи каталога, §11.2: 200 с Errors формы).
	ErrInvalidRate   = errors.New("traffic: invalid rate")
	ErrInvalidQuota  = errors.New("traffic: invalid quota")
	ErrInvalidPeriod = errors.New("traffic: invalid period")
	// ErrMutationFailed — известный операционный сбой (commit store либо
	// применение tc после ремонта) → HTTP-слой отдаёт _form = err.apply_failed.
	ErrMutationFailed = errors.New("traffic: mutation apply failed")
	// ErrClassIDsExhausted — диапазон minor HTB исчерпан (предел 0xFFF).
	ErrClassIDsExhausted = errors.New("traffic: tc class ids exhausted")
)

// AllValidationCodes — реестр кодов ошибок полей; связка «код ↔ ключ в ОБОИХ
// каталогах» проверяется тестом (паттерн internal/server).
var AllValidationCodes = []string{"err.required", "err.form"}

// FieldError/FieldErrors — ошибка поля формы: Field = имя поля (ключи карты
// Errors контракта §5), Code = ключ каталога i18n.
type FieldError struct {
	Field string
	Code  string
}

// FieldErrors — валидационный класс ошибок мутаций (§11.2).
type FieldErrors []FieldError

func (e FieldErrors) Error() string {
	parts := make([]string, 0, len(e))
	for _, fe := range e {
		parts = append(parts, fe.Field+":"+fe.Code)
	}
	return "traffic: validation failed (" + strings.Join(parts, ", ") + ")"
}

func fieldErrs(pairs ...string) FieldErrors {
	out := FieldErrors{}
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, FieldError{Field: pairs[i], Code: pairs[i+1]})
	}
	return out
}

// Options — зависимости сервиса.
type Options struct {
	Store    store.Store
	Runtime  *awg.Runtime
	TC       *tc.Manager
	Clients  *clients.Service
	Logger   *slog.Logger
	Now      func() time.Time
	Interval time.Duration // 0 → DefaultInterval
}

// clientRate — скорость клиента с прошлого тика (байты/с).
type clientRate struct {
	UpBps   uint64 // rx сервера = Upload клиента
	DownBps uint64 // tx сервера = Download клиента
}

type rateCounter struct {
	rx, tx uint64
	client string
}

// sample — последний снимок скоростей (in-memory, между тиками).
// at — время последнего УСПЕШНОГО опроса; windowOK — наблюдался ли весь интервал
// без разрыва; peersOK — counters были доступны для каждого peer в этом снимке.
type sample struct {
	at               time.Time
	rateAt           time.Time
	ok               bool
	rated            bool
	available        bool
	windowOK         bool
	peersOK          bool
	totalRX          uint64
	totalTX          uint64
	rxBps            uint64
	txBps            uint64
	perClient        map[string]clientRate
	runtimePerClient map[string]clientRate
	clientOK         map[string]bool
	peers            map[string]rateCounter
}

// Состояния цепочки для событий (защита журнала от повторов, §3.4).
const (
	tcUnknown = iota
	tcOK
	tcFail
)

// Service — владелец учёта и ограничений.
type Service struct {
	st    store.Store
	rt    *awg.Runtime
	tc    *tc.Manager
	cl    *clients.Service
	log   *slog.Logger
	now   func() time.Time
	iface string

	interval time.Duration

	tcMu          sync.Mutex // сериализация применений tc (тик ↔ HTTP)
	tcState       int
	toolingWarned bool // уже жаловались на недоступность tc/ip

	classMu sync.Mutex // аллокация ClassID (single-process, bbolt)

	mu     sync.Mutex
	sample sample
}

// New собирает сервис. Ошибка — конфигурация невалидна, старт не поднимать.
func New(o Options) (*Service, error) {
	if o.Store == nil || o.Runtime == nil || o.TC == nil || o.Clients == nil {
		return nil, errors.New("traffic: store, runtime, tc and clients are required")
	}
	s := &Service{
		st:    o.Store,
		rt:    o.Runtime,
		tc:    o.TC,
		cl:    o.Clients,
		log:   o.Logger,
		now:   o.Now,
		iface: o.TC.Iface(),
	}
	if s.log == nil {
		s.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if s.now == nil {
		s.now = time.Now
	}
	s.interval = o.Interval
	if s.interval <= 0 {
		s.interval = DefaultInterval
	}
	return s, nil
}

// Interval — фактический каденс тика (для данных мониторинга/контракта).
func (s *Service) Interval() time.Duration { return s.interval }

// ---------- тик учёта ----------

// tickSeam — тестовый шов (S6-2): вызывается между построением батча
// (buildUpdates) и ApplyTick — детерминированно моделирует гонку DeleteClient
// против тика; в проде nil (как quotaSeam). Пакет не использует t.Parallel.
var tickSeam func()

// Tick — один цикл учёта. Порядок (A7: транзакция store завершается до
// внешних действий):
//
//  1. опрос `awg show all` + `transfer`;
//  2. дельты против сохранённых счётчиков (детекция сброса) → ApplyTick
//     (батч счётчиков + ротация периода + пороги — одна транзакция, A3/A4);
//  3. фактическое отключение исчерпанных peer (после commit);
//  4. сверка/восстановление tc-цепочки (§6.4);
//  5. семпл истории скорости (bucket metrics, §10).
//
// Недоступный опрос не роняет тик: выводы о счётчиках не делаются (§3.4),
// tc-сверка при этом выполняется — awg0 может быть поднят вне панели.
func (s *Service) Tick(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, tickBudget)
	defer cancel()

	now := s.now()
	st, probeErr := s.rt.Status(ctx)
	countersOK := probeErr == nil && st.CountersKnown
	if probeErr != nil {
		s.log.Warn("awg status probe failed",
			"component", "traffic", "operation", "tick", "result", "warn",
			"error", probeErr.Error())
	}

	var updates []store.CounterUpdate
	var tickErr error
	if countersOK {
		updates = s.buildUpdates(st)
		if tickSeam != nil {
			tickSeam()
		}
		res, err := s.st.ApplyTick(updates, now)
		if err != nil {
			tickErr = fmt.Errorf("traffic: apply tick: %w", err)
			s.log.Error("tick batch failed",
				"component", "traffic", "operation", "tick", "result", "error",
				"error", err.Error())
		}
		// Фактическое отключение — ПОСЛЕ commit (A7); отказ фиксирует сам
		// clients-сервис (config_apply_failed), желаемое состояние уже в store.
		for _, id := range res.AutoDisabled {
			// Свежая проверка условий блокировки (состояние, не переход, F1):
			// «used ≥ limit && !restored && enabled» оценивается ПЕРЕД
			// действием — тик не отключает клиента, восстановленного вручную
			// после коммита батча, и не повторяет syncconf уже отключённому
			// (retry требуется только фактически включённому).
			q, has, qerr := s.st.GetQuota(id)
			c, found, cerr := s.st.GetClient(id)
			if qerr != nil || cerr != nil {
				s.log.Error("tick quota state read failed",
					"component", "traffic", "operation", "tick", "result", "error",
					"id", id, "error", fmt.Sprintf("quota=%v client=%v", qerr, cerr))
				continue // состояние неизвестно — без выводов (§3.4)
			}
			if !has || !found || q.Restored || !c.Enabled {
				continue
			}
			s.disableForQuota(ctx, id)
		}
	}

	if countersOK {
		s.capture(st, updates, now)
	} else {
		// Неудачный poll не меняет последний успешный baseline. Следующий
		// успешный снимок может измерить полное elapsed-окно по endpoints.
		s.markStale()
	}

	// 4. сверка/восстановление tc (§6.4) — после автоотключения, чтобы класс
	// снявшегося клиента ушёл тем же тиком.
	reconcileErr := s.ReconcileTC(ctx)

	// 5. семпл истории скорости (только когда окно дельты реально есть).
	if countersOK {
		if snap := s.rateSnapshot(); snap.ok && snap.rated {
			if err := s.st.AppendMetric(store.Metric{Ts: now, RxBps: snap.rxBps, TxBps: snap.txBps}); err != nil {
				s.log.Warn("metric not stored",
					"component", "traffic", "operation", "metric", "result", "warn",
					"error", err.Error())
			}
		}
	}

	if tickErr != nil {
		return tickErr
	}
	return reconcileErr
}

// Run — фоновый цикл до отмены ctx.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.Tick(ctx); err != nil {
				s.log.Error("traffic tick failed",
					"component", "traffic", "operation", "loop", "result", "error",
					"error", err.Error())
			}
		}
	}
}

// buildUpdates — дельты против сохранённых счётчиков с детекцией сброса
// (измеренный факт: счётчики обнуляются при awg-quick down/up и docker
// restart): new < saved → сброс, delta = new; иначе delta = new − saved.
// Первый опрос клиента (записи ещё нет) — baseline без начисления: квота
// считается от момента наблюдения панелью.
func (s *Service) buildUpdates(st awg.RuntimeStatus) []store.CounterUpdate {
	list, err := s.st.ListClients()
	if err != nil {
		s.log.Error("client list failed",
			"component", "traffic", "operation", "tick", "result", "error",
			"error", err.Error())
		return nil
	}
	byKey := make(map[string]awg.PeerStatus, len(st.Peers))
	for _, p := range st.Peers {
		byKey[p.PublicKey] = p
	}

	updates := make([]store.CounterUpdate, 0, len(list))
	for _, c := range list {
		p, ok := byKey[c.PublicKey]
		if !ok || !p.CountersOK {
			// Peer вне интерфейса: счётчики не двигаются; база сохраняется —
			// после включения сброс-детекция поймает обнуление. Ротация
			// периода квоты от этого пропуска НЕ зависит: ApplyTick оценивает
			// её по всем записям quota (§6.2, сброс по времени безусловный).
			continue
		}
		u := store.CounterUpdate{ClientID: c.ID, RXBytes: p.RXBytes, TXBytes: p.TXBytes}
		prev, found, err := s.st.GetCounters(c.ID)
		if err != nil {
			s.log.Error("counters read failed",
				"component", "traffic", "operation", "tick", "result", "error",
				"id", c.ID, "error", err.Error())
			continue
		}
		if found {
			u.RXDelta = delta(prev.RXBytes, p.RXBytes)
			u.TXDelta = delta(prev.TXBytes, p.TXBytes)
		}
		updates = append(updates, u)
	}
	return updates
}

// delta — прирост счётчика с детекцией сброса.
func delta(saved, cur uint64) uint64 {
	if cur < saved {
		return cur // счётчик обнулился: новая цикла считается с 0
	}
	return cur - saved
}

// disableForQuota — фактическое отключение исчерпанного клиента (peer уходит
// из интерфейса, §4.1); tc-класс снимет сверка того же тика.
func (s *Service) disableForQuota(ctx context.Context, id string) {
	if err := s.cl.SetEnabled(ctx, id, false); err != nil {
		s.log.Error("quota auto-disable failed",
			"component", "traffic", "operation", "quota_disable", "result", "error",
			"id", id, "error", err.Error())
		return
	}
	s.log.Warn("client auto-disabled by quota",
		"component", "traffic", "operation", "quota_disable", "result", "ok",
		"id", id)
}

// capture — дельты runtime counters / времени; RateAvailable отдельно
// подтверждает, что endpoints и временное окно позволяют считать результат.
// rxBps = приём сервера = Upload клиентов.
func (s *Service) capture(st awg.RuntimeStatus, updates []store.CounterUpdate, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.sample
	clients, clientsErr := s.st.ListClients()
	clientByKey := make(map[string]string, len(clients))
	if clientsErr == nil {
		for _, c := range clients {
			clientByKey[c.PublicKey] = c.ID
		}
	}
	peerCounters := make(map[string]rateCounter, len(st.Peers))
	for _, p := range st.Peers {
		if p.CountersOK {
			peerCounters[p.PublicKey] = rateCounter{
				rx: p.RXBytes, tx: p.TXBytes, client: clientByKey[p.PublicKey],
			}
		}
	}
	peersOK := len(peerCounters) == len(st.Peers) &&
		(st.RateCountersKnown || !st.CountersKnown)
	if prev.at.IsZero() {
		// Первый успешный опрос: baseline, скорость не выводится (нет окна).
		rx, tx := sumTransferSplit(st)
		s.sample = sample{at: now, ok: true, totalRX: rx, totalTX: tx,
			windowOK: true, peersOK: peersOK, peers: peerCounters,
			perClient: map[string]clientRate{}, runtimePerClient: map[string]clientRate{}, clientOK: map[string]bool{}}
		return
	}

	totalRX, totalTX := sumTransferSplit(st)
	next := sample{
		at: now, ok: true, windowOK: true, peersOK: peersOK, peers: peerCounters,
		perClient: map[string]clientRate{}, runtimePerClient: map[string]clientRate{}, clientOK: map[string]bool{},
	}
	dt := now.Sub(prev.at)
	if dt > 0 {
		next.rated = true
		// Keep the historic numeric projection for compatibility. Availability
		// below is stricter and is never inferred from this number.
		next.rxBps = bitsPerSecond(delta(prev.totalRX, totalRX), dt)
		next.txBps = bitsPerSecond(delta(prev.totalTX, totalTX), dt)
		for _, u := range updates {
			next.perClient[u.ClientID] = clientRate{
				UpBps:   bitsPerSecond(u.RXDelta, dt),
				DownBps: bitsPerSecond(u.TXDelta, dt),
			}
		}
		for key, cur := range peerCounters {
			old, existed := prev.peers[key]
			if !existed || !prev.windowOK || cur.rx < old.rx || cur.tx < old.tx ||
				cur.client == "" || cur.client != old.client || clientsErr != nil {
				continue
			}
			id := cur.client
			next.clientOK[id] = true
			next.runtimePerClient[id] = clientRate{
				UpBps:   bitsPerSecond(cur.rx-old.rx, dt),
				DownBps: bitsPerSecond(cur.tx-old.tx, dt),
			}
		}

		// The aggregate is complete when every prior endpoint is still present
		// with monotonic counters, and any newly appeared endpoint has zero
		// accumulated counters. A removed endpoint or accumulated new counter
		// leaves an unobservable part of the interval.
		complete := prev.windowOK && prev.peersOK && peersOK
		for key, old := range prev.peers {
			cur, ok := peerCounters[key]
			if !ok || cur.rx < old.rx || cur.tx < old.tx {
				complete = false
			}
		}
		for key, cur := range peerCounters {
			if _, existed := prev.peers[key]; !existed && (cur.rx != 0 || cur.tx != 0) {
				complete = false
			}
		}
		if complete {
			next.available = true
			next.rateAt = now
		}
	}
	if next.rateAt.IsZero() {
		next.rateAt = prev.rateAt
	}
	next.totalRX, next.totalTX = totalRX, totalTX
	s.sample = next
}

// sumTransferSplit — суммы счётчиков всех peer интерфейса (общая статистика
// сервера, §10): rx = приём (= Upload клиентов), tx = передача (= Download).
func sumTransferSplit(st awg.RuntimeStatus) (rx, tx uint64) {
	for _, p := range st.Peers {
		rx += p.RXBytes
		tx += p.TXBytes
	}
	return rx, tx
}

func bitsPerSecond(bytes uint64, d time.Duration) uint64 {
	if d <= 0 || bytes == 0 {
		return 0
	}
	// округление вверх до целых бит/с
	return uint64(float64(bytes)*8/d.Seconds() + 0.5)
}

// markStale — неудачный опрос: пометить снимок «нет данных», не меняя окно
// дельты (см. capture).
func (s *Service) markStale() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sample.ok = false
}

// Rates — сводка последнего тика для Dashboard (§9.1): суммарные счётчики и
// текущая скорость; ok=false — счётчики не опрашивались (нули ≠ факту, §3.4).
type Rates struct {
	OK bool
	// RateAvailable distinguishes measured zero from the legacy numeric projection.
	RateAvailable bool
	At            time.Time
	RateAt        time.Time
	RXBytes       uint64
	TXBytes       uint64
	RxBps         uint64
	TxBps         uint64
}

func (s *Service) rateSnapshot() sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sample
}

// Rates — см. Rates.
func (s *Service) Rates() Rates {
	snap := s.rateSnapshot()
	return Rates{OK: snap.ok, RateAvailable: snap.ok && snap.available, At: snap.at, RateAt: snap.rateAt,
		RXBytes: snap.totalRX, TXBytes: snap.totalTX,
		RxBps: snap.rxBps, TxBps: snap.txBps}
}

// ---------- данные мониторинга (§10) ----------

// IfaceInfo — результат пробы интерфейса: Known=false означает ошибку/unknown;
// Known=true и Present=false подтверждают отсутствие.
type IfaceInfo struct {
	Known      bool
	Present    bool
	Name       string
	ListenPort string
	Peers      int
}

// ClientMon — строка мониторинга: свежий опрос + скорость последнего тика.
// Upload/Download подписаны с точки зрения КЛИЕНТА (измеренная семантика:
// rx сервера = Upload, tx = Download) — без инверсии.
type ClientMon struct {
	ID            string
	Name          string
	VPNIP         string
	Enabled       bool
	PeerPresent   bool
	Online        bool
	HandshakeOK   bool
	LastHandshake time.Duration
	UploadBytes   uint64
	DownloadBytes uint64
	UploadBps     uint64
	DownloadBps   uint64
	CountersOK    bool
	// RateAvailable requires this client's own matching runtime-counter window.
	RateAvailable      bool
	RuntimeUploadBps   uint64
	RuntimeDownloadBps uint64
}

// Snapshot — данные Monitoring: состояние интерфейса, общая статистика,
// построчная статистика клиентов и короткая история (§10).
type Snapshot struct {
	GeneratedAt     time.Time
	RuntimeOK       bool // опрос awg доступен
	Interface       IfaceInfo
	Totals          Rates
	Clients         []ClientMon
	History         []store.Metric
	HistoryInterval time.Duration // каденс семплирования истории
	OnlineThreshold time.Duration // порог «online» (§4.2)
}

// Snapshot собирает данные мониторинга: свежий опрос (store + awg show) +
// скорости последнего тика + история из bucket metrics (хранилище ограничивает
// её retention-настройками, страница отдаёт короткое окно).
func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	list, err := s.cl.List(ctx)
	if err != nil {
		return Snapshot{}, err
	}

	var iface IfaceInfo
	if p := awg.Probe(ctx, s.iface, s.log); p.Known {
		iface.Known = true
		if p.Present {
			iface = IfaceInfo{Known: true, Present: true, Name: s.iface, ListenPort: p.ListenPort, Peers: p.Peers}
		}
	}

	rates := s.rateSnapshot()
	per := rates.perClient
	mon := make([]ClientMon, 0, len(list.Rows))
	for _, row := range list.Rows {
		m := ClientMon{
			ID: row.Client.ID, Name: row.Client.Name, VPNIP: row.Client.VPNIP,
			Enabled: row.Client.Enabled, PeerPresent: row.PeerPresent,
			Online: row.Online, HandshakeOK: row.Status.HandshakeOK,
			LastHandshake: row.Status.HandshakeAgo,
			UploadBytes:   row.Status.RXBytes, // rx = Upload клиента
			DownloadBytes: row.Status.TXBytes, // tx = Download клиента
			CountersOK:    row.CountersOK,
		}
		if r, ok := per[row.Client.ID]; ok && rates.ok {
			m.UploadBps, m.DownloadBps = r.UpBps, r.DownBps
		}
		if rates.ok {
			m.RateAvailable = rates.clientOK[row.Client.ID]
		}
		if r, ok := rates.runtimePerClient[row.Client.ID]; ok && rates.ok {
			m.RuntimeUploadBps, m.RuntimeDownloadBps = r.UpBps, r.DownBps
		}
		mon = append(mon, m)
	}

	history, err := s.history()
	if err != nil {
		return Snapshot{}, err
	}

	return Snapshot{
		GeneratedAt:     s.now(),
		RuntimeOK:       list.RuntimeOK,
		Interface:       iface,
		Totals:          s.Rates(),
		Clients:         mon,
		History:         history,
		HistoryInterval: s.interval,
		OnlineThreshold: list.Threshold,
	}, nil
}

// history — последние HistoryPoints точек за предел retention-настройки.
func (s *Service) history() ([]store.Metric, error) {
	retention := s.retention()
	all, err := s.st.ListMetrics(s.now().Add(-retention))
	if err != nil {
		return nil, err
	}
	if len(all) > HistoryPoints {
		all = all[len(all)-HistoryPoints:]
	}
	return all, nil
}

// retention — срок хранения истории из настроек (дефолт 24 ч, как у store).
func (s *Service) retention() time.Duration {
	const defHours = 24
	raw, ok, err := s.st.GetSetting(store.KeyMetricsRetentionHours)
	if err != nil || !ok {
		return time.Duration(defHours) * time.Hour
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 1 || n > 2160 {
		return time.Duration(defHours) * time.Hour
	}
	return time.Duration(n) * time.Hour
}
