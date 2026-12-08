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
	Store          store.Store
	Runtime        *awg.Runtime
	TC             *tc.Manager
	Clients        *clients.Service
	Logger         *slog.Logger
	ProbeInterface func(context.Context, string, *slog.Logger) awg.Status
	Now            func() time.Time
	Interval       time.Duration // 0 → DefaultInterval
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
	tickGeneration   uint64
	legacyAt         time.Time
	legacyRX         uint64
	legacyTX         uint64
	rateAt           time.Time
	ok               bool
	rated            bool
	available        bool
	windowOK         bool
	peersOK          bool
	totalsKnown      bool
	totalRX          uint64
	totalTX          uint64
	rxBps            uint64
	txBps            uint64
	perClient        map[string]clientRate
	runtimePerClient map[string]clientRate
	clientOK         map[string]bool
	peerWindowOK     map[string]bool
	peers            map[string]rateCounter
	observedPeers    map[string]rateCounter
}

// Состояния цепочки для событий (защита журнала от повторов, §3.4).
const (
	tcUnknown = iota
	tcOK
	tcFail
)

// Service — владелец учёта и ограничений.
type Service struct {
	st             store.Store
	rt             *awg.Runtime
	tc             *tc.Manager
	cl             *clients.Service
	log            *slog.Logger
	now            func() time.Time
	iface          string
	probeInterface func(context.Context, string, *slog.Logger) awg.Status
	interfaceEpoch uint64

	interval time.Duration

	tcMu          sync.Mutex // сериализация применений tc (тик ↔ HTTP)
	tcState       int
	toolingWarned bool // уже жаловались на недоступность tc/ip

	classMu sync.Mutex // аллокация ClassID (single-process, bbolt)

	mu     sync.Mutex
	sample sample
	// Serializes accounting ticks with each other, but never with request probes.
	tickGate chan struct{}
	// Probe coordination is transient and bounded: request completions are
	// ordered by start sequence, while a tick generation identifies overlap.
	requestSequence          uint64
	appliedRequest           uint64
	tickGeneration           uint64
	requestProbes            int
	tickProbe                bool
	overlapPending           bool
	overlapPeers             map[string]rateCounter
	overlapConflicts         map[string]bool
	overlapAggregateConflict bool
	overlapMembership        map[string]bool
	overlapMembershipKnown   bool
	overlapClientKeys        map[string]bool

	// History projection follows successful scheduled ticks only. Read-only
	// Runtime.Status observations affect UI applicability, not legacy history.
	historyMu        sync.Mutex
	historyCond      *sync.Cond
	historyIssued    uint64
	historyCompleted uint64
	historyAt        time.Time
	historyRX        uint64
	historyTX        uint64
}

// New собирает сервис. Ошибка — конфигурация невалидна, старт не поднимать.
func New(o Options) (*Service, error) {
	if o.Store == nil || o.Runtime == nil || o.TC == nil || o.Clients == nil {
		return nil, errors.New("traffic: store, runtime, tc and clients are required")
	}
	s := &Service{
		st:             o.Store,
		rt:             o.Runtime,
		tc:             o.TC,
		cl:             o.Clients,
		log:            o.Logger,
		now:            o.Now,
		iface:          o.TC.Iface(),
		probeInterface: o.ProbeInterface,
		tickGate:       make(chan struct{}, 1),
		// Non-nil for the Service lifetime (probe/invalidation write before the first capture); peers/observedPeers keep nil = «нет baseline».
		sample: sample{
			runtimePerClient: map[string]clientRate{},
			clientOK:         map[string]bool{},
			peerWindowOK:     map[string]bool{},
		},
	}
	if s.probeInterface == nil {
		s.probeInterface = awg.Probe
	}
	if s.log == nil {
		s.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if s.now == nil {
		s.now = time.Now
	}
	s.historyCond = sync.NewCond(&s.historyMu)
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
//  3. ordered legacy history projection (bucket metrics, §10);
//  4. фактическое отключение исчерпанных peer (после commit);
//  5. сверка/восстановление tc-цепочки (§6.4).
//
// Недоступный опрос не роняет тик: выводы о счётчиках не делаются (§3.4),
// tc-сверка при этом выполняется — awg0 может быть поднят вне панели.
func (s *Service) Tick(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, tickBudget)
	defer cancel()

	gateErr := s.acquireTick(ctx)
	owned := gateErr == nil
	now := s.now()
	s.mu.Lock()
	interfaceEpoch := s.interfaceEpoch
	s.mu.Unlock()
	var st awg.RuntimeStatus
	var probeErr error
	if gateErr != nil {
		probeErr = gateErr
	} else {
		st, probeErr = s.rt.Status(ctx)
	}
	var updates []store.CounterUpdate
	countersOK := probeErr == nil && st.CountersKnown
	if probeErr != nil {
		s.log.Warn("awg status probe failed",
			"component", "traffic", "operation", "tick", "result", "warn",
			"error", probeErr.Error())
	}

	if countersOK {
		updates = s.buildUpdates(st)
		if tickSeam != nil {
			tickSeam()
		}
		// Apply rate evidence before releasing ownership. Keep the counter
		// transaction ordered with its observation; external actions, tc and
		// history work remain outside this boundary.
		s.captureAtInterfaceEpoch(st, updates, now, interfaceEpoch)
	} else {
		if owned {
			s.markStale()
		}
	}
	var tickErr error
	var tickResult store.TickResult
	var historyTicket uint64
	if countersOK {
		var err error
		tickResult, err = s.st.ApplyTick(updates, now)
		if err != nil {
			tickErr = fmt.Errorf("traffic: apply tick: %w", err)
			s.log.Error("tick batch failed",
				"component", "traffic", "operation", "tick", "result", "error",
				"error", err.Error())
		}
		// Reserve history order while tickGate still owns the accounting
		// sequence. Persistence itself remains after quota enforcement.
		// Tick ownership serializes ticket issuance; do not take historyMu here,
		// since a preceding append may hold it across slow store persistence.
		s.historyIssued++
		historyTicket = s.historyIssued
	}
	if owned {
		s.endTick()
	}
	if countersOK {
		// Фактическое отключение — ПОСЛЕ commit (A7); отказ фиксирует сам
		// clients-сервис (config_apply_failed), желаемое состояние уже в store.
		for _, id := range tickResult.AutoDisabled {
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
	// 4. сверка/восстановление tc (§6.4) — после автоотключения, чтобы класс
	// снявшегося клиента ушёл тем же тиком.
	reconcileErr := s.ReconcileTC(ctx)

	// History writes are deliberately after tc reconciliation: slow shared
	// store persistence must not consume the tick's command deadline.
	if countersOK {
		if err := s.appendHistoryMetric(st, now, historyTicket); err != nil {
			s.log.Warn("metric not stored",
				"component", "traffic", "operation", "metric", "result", "warn",
				"error", err.Error())
		}
	}

	if tickErr != nil {
		return tickErr
	}
	return reconcileErr
}

func (s *Service) acquireTick(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case s.tickGate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-s.tickGate
			return err
		}
		clientByKey := s.rateClientMap()
		s.mu.Lock()
		s.tickGeneration++
		s.tickProbe = true
		s.overlapClientKeys = registeredRateKeys(clientByKey)
		if s.requestProbes > 0 {
			s.overlapPending = true
			s.overlapPeers = make(map[string]rateCounter)
			s.overlapConflicts = make(map[string]bool)
			s.overlapAggregateConflict = false
			s.overlapMembership = nil
			s.overlapMembershipKnown = false
		}
		s.mu.Unlock()
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) endTick() {
	s.mu.Lock()
	s.tickProbe = false
	s.overlapPeers = nil
	s.overlapConflicts = nil
	s.overlapAggregateConflict = false
	s.overlapMembership = nil
	s.overlapMembershipKnown = false
	s.overlapClientKeys = nil
	if s.requestProbes == 0 {
		s.overlapPending = false
	}
	s.mu.Unlock()
	<-s.tickGate
}

type requestProbe struct {
	sequence    uint64
	tick        uint64
	sampleTick  uint64
	overlapped  bool
	tickOverlap bool
}

func (s *Service) beginRequestProbe() requestProbe {
	clientByKey := s.rateClientMap()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requestSequence++
	tickOverlap := s.tickProbe
	overlapped := tickOverlap || s.requestProbes > 0
	s.requestProbes++
	if overlapped {
		s.overlapPending = true
		if s.overlapPeers == nil {
			s.overlapPeers = make(map[string]rateCounter)
			s.overlapConflicts = make(map[string]bool)
			s.overlapAggregateConflict = false
			s.overlapMembership = nil
			s.overlapMembershipKnown = false
			s.overlapClientKeys = registeredRateKeys(clientByKey)
		}
	}
	return requestProbe{
		sequence: s.requestSequence, tick: s.tickGeneration,
		sampleTick: s.sample.tickGeneration, overlapped: overlapped, tickOverlap: tickOverlap,
	}
}

func (s *Service) invalidateRateWindowLocked() {
	s.sample.available = false
	s.sample.windowOK = false
	s.sample.totalsKnown = false
	for key, peer := range s.sample.peers {
		s.sample.peerWindowOK[key] = false
		if peer.client != "" {
			s.sample.clientOK[peer.client] = false
		}
	}
}

// InterfaceStatus records confirmed interface absence at the common rate
// owner. Unknown probes do not alter applicability; presence alone cannot
// restore a window invalidated by absence.
func (s *Service) InterfaceStatus(ctx context.Context) awg.Status {
	status := s.probeInterface(ctx, s.iface, s.log)
	if status.Known && !status.Present {
		s.mu.Lock()
		s.interfaceEpoch++
		s.invalidateRateWindowLocked()
		s.mu.Unlock()
	}
	return status
}

func (s *Service) endRequestProbe(probe requestProbe, list clients.ListResult, err error) {
	var clientByKey map[string]string
	if err == nil && list.RuntimeOK {
		clientByKey = s.rateClientMap()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	overlapped := probe.overlapped || probe.tick != s.tickGeneration || s.requestProbes > 1
	tickOverlap := probe.tickOverlap || probe.tick != s.tickGeneration
	if err == nil && list.RuntimeOK {
		if !list.Status.RateCountersKnown && probe.sampleTick == s.sample.tickGeneration {
			s.sample.totalsKnown = false
		}
		if overlapped && s.overlapPeers != nil {
			if !list.Status.RateCountersKnown {
				// An incomplete observation proves only that the aggregate
				// membership is unknown; it does not invalidate counters for
				// peers that were independently observed as valid.
				s.overlapAggregateConflict = true
			} else {
				// A runtime-only peer with a retained baseline is part of the
				// known aggregate set; unrelated registrations outside the
				// frozen scope remain untrusted.
				membership := make(map[string]bool, len(list.Status.Peers))
				for _, peer := range list.Status.Peers {
					_, registered := clientByKey[peer.PublicKey]
					_, baseline := s.sample.observedPeers[peer.PublicKey]
					if s.sample.observedPeers == nil {
						_, baseline = s.sample.peers[peer.PublicKey]
					}
					if !s.overlapClientKeys[peer.PublicKey] && registered && !baseline {
						s.overlapAggregateConflict = true
					}
					membership[peer.PublicKey] = true
				}
				if !s.overlapMembershipKnown {
					s.overlapMembership = membership
					s.overlapMembershipKnown = true
				} else {
					for key := range s.overlapMembership {
						if !membership[key] {
							s.overlapConflicts[key] = true
							s.overlapAggregateConflict = true
						}
					}
					for key := range membership {
						if !s.overlapMembership[key] {
							s.overlapConflicts[key] = true
							s.overlapAggregateConflict = true
						}
					}
				}
			}
			// Retain evidence for baseline peers and registered newcomers:
			// the former may have a current rate window, while the latter may
			// be present in the in-flight tick before its first baseline exists.
			// The registered-key scope is frozen when the overlap starts, so
			// churn during a long overlap cannot grow these maps.
			tracked := s.sample.observedPeers
			if tracked == nil {
				tracked = s.sample.peers
			}
			for _, peer := range ratePeers(list.Status) {
				id, registered := clientByKey[peer.PublicKey]
				_, hasBaseline := tracked[peer.PublicKey]
				if !hasBaseline && !s.overlapClientKeys[peer.PublicKey] {
					continue
				}
				if !registered {
					id = ""
				}
				if !peer.RateCountersOK {
					s.overlapConflicts[peer.PublicKey] = true
					continue
				}
				observed := rateCounter{
					rx: peer.RXBytes, tx: peer.TXBytes, client: id,
				}
				if first, exists := s.overlapPeers[peer.PublicKey]; exists {
					if first.rx != observed.rx || first.tx != observed.tx {
						s.overlapConflicts[peer.PublicKey] = true
					}
				} else {
					s.overlapPeers[peer.PublicKey] = rateCounter{
						rx: observed.rx, tx: observed.tx, client: id,
					}
				}
			}
		}
		if probe.sequence < s.appliedRequest {
			// A delayed older result must not roll evidence forward or backward,
			// but a differing observation can still falsify the current rate.
			s.reconcileLateRateObservationLocked(list.Status, clientByKey)
		} else {
			s.reconcileRateObservationLocked(list.Status, tickOverlap, clientByKey)
			s.appliedRequest = probe.sequence
		}
		if overlapped && !tickOverlap {
			if s.overlapAggregateConflict {
				s.sample.available = false
				s.sample.windowOK = false
				s.sample.totalsKnown = false
			}
			for key := range s.overlapConflicts {
				s.sample.available = false
				s.sample.windowOK = false
				s.sample.totalsKnown = false
				s.sample.peerWindowOK[key] = false
				if peer, ok := s.sample.observedPeers[key]; ok && peer.client != "" {
					s.sample.clientOK[peer.client] = false
					delete(s.sample.runtimePerClient, peer.client)
				}
			}
		}
		// If a request began before the latest tick and completed after it,
		// its counter read has no known order relative to that tick. Compare
		// it with the tick-owned observation; mismatches invalidate only the
		// aggregate and affected peers, while matching values corroborate it.
		if probe.sampleTick != s.sample.tickGeneration &&
			list.Status.RateCountersKnown {
			tickPeers := s.sample.peers
			requestPeers := make(map[string]rateCounter)
			for _, peer := range ratePeers(list.Status) {
				if peer.RateCountersOK {
					requestPeers[peer.PublicKey] = rateCounter{
						rx: peer.RXBytes, tx: peer.TXBytes, client: clientByKey[peer.PublicKey],
					}
				}
			}
			mismatch := len(tickPeers) != len(requestPeers)
			for key, tick := range tickPeers {
				request, exists := requestPeers[key]
				if exists && request.rx == tick.rx && request.tx == tick.tx {
					continue
				}
				mismatch = true
				s.sample.peerWindowOK[key] = false
				if tick.client != "" {
					s.sample.clientOK[tick.client] = false
					delete(s.sample.runtimePerClient, tick.client)
				}
			}
			for key := range requestPeers {
				if _, exists := tickPeers[key]; !exists {
					mismatch = true
				}
			}
			if mismatch {
				s.sample.available = false
				s.sample.windowOK = false
				s.sample.totalsKnown = false
			}
		}
	}
	s.requestProbes--
	if s.requestProbes == 0 && !s.tickProbe {
		s.overlapPending = false
		s.overlapPeers = nil
		s.overlapConflicts = nil
		s.overlapAggregateConflict = false
		s.overlapMembership = nil
		s.overlapMembershipKnown = false
		s.overlapClientKeys = nil
	}
}

func registeredRateKeys(clientByKey map[string]string) map[string]bool {
	keys := make(map[string]bool, len(clientByKey))
	for key := range clientByKey {
		keys[key] = true
	}
	return keys
}

func (s *Service) reconcileLateRateObservationLocked(st awg.RuntimeStatus, clientByKey map[string]string) {
	prev := &s.sample
	// A failed accounting tick marks the displayed sample stale, but it does
	// not erase the last trustworthy counter baseline. Request observations
	// remain useful evidence of a reset across that stale interval.
	if prev.at.IsZero() {
		return
	}
	observed := prev.observedPeers
	if observed == nil {
		observed = prev.peers
	}
	changed := false
	seen := make(map[string]bool, len(st.Peers))
	for _, p := range ratePeers(st) {
		seen[p.PublicKey] = true
		old, exists := observed[p.PublicKey]
		if !p.RateCountersOK {
			if exists && old.client != "" {
				prev.clientOK[old.client] = false
				delete(prev.runtimePerClient, old.client)
				prev.peerWindowOK[p.PublicKey] = false
			}
			changed = true
			continue
		}
		if !exists {
			if p.RXBytes != 0 || p.TXBytes != 0 {
				changed = true
			}
			continue
		}
		if p.RXBytes != old.rx || p.TXBytes != old.tx {
			changed = true
			prev.peerWindowOK[p.PublicKey] = false
			id := old.client
			if id == "" {
				id = clientByKey[p.PublicKey]
			}
			if id != "" {
				prev.clientOK[id] = false
				delete(prev.runtimePerClient, id)
			}
		}
	}
	// A partial transfer result can omit a peer that show-all still reports.
	// Invalidate only that peer's applicability; valid transfer rows remain
	// independent evidence even though aggregate membership is incomplete.
	for _, p := range st.Peers {
		if seen[p.PublicKey] {
			continue
		}
		old, exists := observed[p.PublicKey]
		if !exists {
			continue
		}
		changed = true
		prev.peerWindowOK[p.PublicKey] = false
		if old.client != "" {
			prev.clientOK[old.client] = false
			delete(prev.runtimePerClient, old.client)
		}
	}
	for key, old := range observed {
		if st.RateCountersKnown && !seen[key] {
			changed = true
			prev.peerWindowOK[key] = false
			if old.client != "" {
				prev.clientOK[old.client] = false
				delete(prev.runtimePerClient, old.client)
			}
		}
	}
	if changed || !st.RateCountersKnown {
		prev.available = false
		prev.windowOK = false
		prev.totalsKnown = false
	}
}

// ClientStatus keeps request-only observations out of quota/history and never
// waits behind a scheduled accounting probe.
func (s *Service) ClientStatus(ctx context.Context) (clients.ListResult, error) {
	probe := s.beginRequestProbe()
	list, err := s.cl.List(ctx)
	s.endRequestProbe(probe, list, err)
	return list, err
}

// appendHistoryMetric retains the tick-only numeric projection; request status
// reads neither replace its baseline nor append history points.
func (s *Service) appendHistoryMetric(st awg.RuntimeStatus, now time.Time, ticket uint64) error {
	s.historyMu.Lock()
	for ticket != s.historyCompleted+1 {
		s.historyCond.Wait()
	}
	defer func() {
		s.historyCompleted = ticket
		s.historyCond.Broadcast()
		s.historyMu.Unlock()
	}()
	rx, tx := sumTransferSplit(st)
	var metric store.Metric
	ok := !s.historyAt.IsZero() && now.After(s.historyAt)
	if ok {
		dt := now.Sub(s.historyAt)
		metric = store.Metric{Ts: now,
			RxBps: bitsPerSecond(delta(s.historyRX, rx), dt),
			TxBps: bitsPerSecond(delta(s.historyTX, tx), dt)}
	}
	s.historyAt = now
	s.historyRX, s.historyTX = rx, tx
	if !ok {
		return nil
	}
	return s.st.AppendMetric(metric)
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
	epoch := s.interfaceEpoch
	s.mu.Unlock()
	s.captureAtInterfaceEpoch(st, updates, now, epoch)
}

func (s *Service) captureAtInterfaceEpoch(st awg.RuntimeStatus, updates []store.CounterUpdate, now time.Time, epoch uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.sample
	// Legacy numeric rates retain their tick-based projection independently of
	// the stricter runtime observation window's applicability.
	totalRX, totalTX := sumTransferSplit(st)
	legacyDT := now.Sub(prev.legacyAt)
	if !prev.legacyAt.IsZero() && legacyDT > 0 {
		prev.rxBps = bitsPerSecond(delta(prev.legacyRX, totalRX), legacyDT)
		prev.txBps = bitsPerSecond(delta(prev.legacyTX, totalTX), legacyDT)
		prev.perClient = make(map[string]clientRate, len(updates))
		for _, u := range updates {
			prev.perClient[u.ClientID] = clientRate{
				UpBps:   bitsPerSecond(u.RXDelta, legacyDT),
				DownBps: bitsPerSecond(u.TXDelta, legacyDT),
			}
		}
		prev.rated = true
	}
	prev.legacyAt, prev.legacyRX, prev.legacyTX = now, totalRX, totalTX
	prev.totalRX, prev.totalTX = totalRX, totalTX
	s.sample = prev
	clients, clientsErr := s.st.ListClients()
	clientByKey := make(map[string]string, len(clients))
	if clientsErr == nil {
		for _, c := range clients {
			clientByKey[c.PublicKey] = c.ID
		}
	}
	ratePeerRows := ratePeers(st)
	peerCounters := make(map[string]rateCounter, len(ratePeerRows))
	for _, p := range ratePeerRows {
		if p.RateCountersOK {
			peerCounters[p.PublicKey] = rateCounter{
				rx: p.RXBytes, tx: p.TXBytes, client: clientByKey[p.PublicKey],
			}
		}
	}
	totalsKnown := st.CountersKnown && st.RateCountersKnown &&
		len(peerCounters) == len(ratePeerRows)
	peersOK := st.CountersKnown && st.RateCountersKnown &&
		len(peerCounters) == len(ratePeerRows)
	if prev.at.IsZero() {
		// Первый успешный опрос: baseline, скорость не выводится (нет окна).
		first := sample{at: now, tickGeneration: s.tickGeneration, legacyAt: now, legacyRX: totalRX, legacyTX: totalTX,
			ok: true, totalRX: totalRX, totalTX: totalTX,
			windowOK: true, peersOK: peersOK, totalsKnown: totalsKnown, peers: cloneRateCounters(peerCounters),
			perClient: map[string]clientRate{}, runtimePerClient: map[string]clientRate{},
			clientOK: map[string]bool{}, peerWindowOK: peerWindow(peerCounters),
			observedPeers: cloneRateCounters(peerCounters)}
		if epoch != s.interfaceEpoch {
			first.windowOK, first.totalsKnown = false, false
			for key, peer := range first.peers {
				first.peerWindowOK[key] = false
				if peer.client != "" {
					first.clientOK[peer.client] = false
				}
			}
		}
		s.invalidateOverlappedPeers(&first, peerCounters)
		s.sample = first
		return
	}

	next := sample{
		at: now, tickGeneration: s.tickGeneration,
		legacyAt: prev.legacyAt, legacyRX: prev.legacyRX, legacyTX: prev.legacyTX,
		ok: true, windowOK: true, peersOK: peersOK, totalsKnown: totalsKnown, peers: cloneRateCounters(peerCounters),
		perClient: map[string]clientRate{}, runtimePerClient: map[string]clientRate{},
		clientOK: map[string]bool{}, peerWindowOK: map[string]bool{},
		observedPeers: cloneRateCounters(peerCounters),
	}
	dt := now.Sub(prev.at)
	if dt > 0 {
		next.rated = true
		next.rxBps, next.txBps = prev.rxBps, prev.txBps
		next.perClient = cloneClientRates(prev.perClient)
		for key, cur := range peerCounters {
			old, existed := prev.peers[key]
			if !existed || !prev.peerWindowOK[key] || cur.rx < old.rx || cur.tx < old.tx ||
				cur.client == "" || cur.client != old.client || clientsErr != nil {
				continue
			}
			observed, hadObservation := prev.observedPeers[key]
			if hadObservation && (cur.rx < observed.rx || cur.tx < observed.tx) {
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
		baseline := prev.observedPeers
		if baseline == nil {
			baseline = prev.peers
		}
		for key, old := range baseline {
			cur, ok := peerCounters[key]
			if !ok || cur.rx < old.rx || cur.tx < old.tx {
				complete = false
			}
		}
		for key, cur := range peerCounters {
			if _, existed := baseline[key]; !existed && (cur.rx != 0 || cur.tx != 0) {
				complete = false
			}
		}
		if complete {
			next.available = true
			next.rateAt = now
		}
	}
	next.peerWindowOK = peerWindow(peerCounters)
	s.invalidateOverlappedPeers(&next, peerCounters)
	if next.rateAt.IsZero() {
		next.rateAt = prev.rateAt
	}
	next.totalRX, next.totalTX = totalRX, totalTX
	if epoch != s.interfaceEpoch {
		next.windowOK = false
		next.totalsKnown = false
		next.available = false
		for key, peer := range next.peers {
			next.peerWindowOK[key] = false
			if peer.client != "" {
				next.clientOK[peer.client] = false
			}
		}
	}
	s.sample = next
}

func (s *Service) invalidateOverlappedPeers(next *sample, peerCounters map[string]rateCounter) {
	if s.overlapAggregateConflict {
		next.available = false
		next.windowOK = false
		next.totalsKnown = false
	}
	if s.overlapMembershipKnown {
		for key := range s.overlapMembership {
			if _, exists := peerCounters[key]; !exists {
				s.overlapConflicts[key] = true
			}
		}
		for key := range peerCounters {
			if !s.overlapMembership[key] {
				s.overlapConflicts[key] = true
			}
		}
	}
	for key := range s.overlapConflicts {
		if !s.overlapConflicts[key] {
			continue
		}
		next.available = false
		next.windowOK = false
		next.totalsKnown = false
		next.peerWindowOK[key] = false
		if peer, exists := peerCounters[key]; exists && peer.client != "" {
			next.clientOK[peer.client] = false
			delete(next.runtimePerClient, peer.client)
		}
	}
	for key, request := range s.overlapPeers {
		tick, exists := peerCounters[key]
		if !s.overlapConflicts[key] && exists && tick.rx == request.rx && tick.tx == request.tx {
			continue
		}
		next.available = false
		next.windowOK = false
		next.totalsKnown = false
		next.peerWindowOK[key] = false
		if request.client != "" {
			next.clientOK[request.client] = false
			delete(next.runtimePerClient, request.client)
		}
	}
}

func peerWindow(peers map[string]rateCounter) map[string]bool {
	ok := make(map[string]bool, len(peers))
	for key := range peers {
		ok[key] = true
	}
	return ok
}

func cloneRateCounters(src map[string]rateCounter) map[string]rateCounter {
	dst := make(map[string]rateCounter, len(src))
	for key, value := range src {
		dst[key] = value
	}
	return dst
}

// ratePeers is the independent positive-counter evidence set. Runtime.Status
// provides it explicitly; legacy in-package constructors retain Peers behavior.
func ratePeers(st awg.RuntimeStatus) []awg.PeerStatus {
	if st.RatePeers != nil {
		return st.RatePeers
	}
	return st.Peers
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
	// TotalsKnown means a complete transfer set was observed in this snapshot.
	TotalsKnown bool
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
	snapshot := s.sample
	snapshot.perClient = cloneClientRates(s.sample.perClient)
	snapshot.runtimePerClient = cloneClientRates(s.sample.runtimePerClient)
	snapshot.clientOK = cloneBools(s.sample.clientOK)
	snapshot.peerWindowOK = cloneBools(s.sample.peerWindowOK)
	snapshot.peers = cloneRateCounters(s.sample.peers)
	snapshot.observedPeers = cloneRateCounters(s.sample.observedPeers)
	if s.overlapPending {
		snapshot.available = false
	}
	return snapshot
}

func cloneClientRates(src map[string]clientRate) map[string]clientRate {
	dst := make(map[string]clientRate, len(src))
	for key, value := range src {
		dst[key] = value
	}
	return dst
}

func cloneBools(src map[string]bool) map[string]bool {
	dst := make(map[string]bool, len(src))
	for key, value := range src {
		dst[key] = value
	}
	return dst
}

// Rates — см. Rates.
func (s *Service) Rates() Rates {
	snap := s.rateSnapshot()
	return Rates{OK: snap.ok, TotalsKnown: snap.ok && snap.totalsKnown,
		RateAvailable: snap.ok && snap.available, At: snap.at, RateAt: snap.rateAt,
		RXBytes: snap.totalRX, TXBytes: snap.totalTX,
		RxBps: snap.rxBps, TxBps: snap.txBps}
}

// RecentHistory возвращает не более limit последних сохранённых точек истории
// скорости в хронологическом порядке (старые → новые). Читается только
// ограниченное окно, которое могут занимать limit точек (плюс один интервал
// запаса на джиттер тика), а не весь retention. Метод только читает store:
// порядок тика, квота/tc и Monitoring-снимок не меняются.
func (s *Service) RecentHistory(limit int) ([]store.Metric, error) {
	if limit <= 0 {
		return nil, nil
	}
	since := s.now().Add(-time.Duration(limit+1) * s.interval)
	metrics, err := s.st.ListMetrics(since)
	if err != nil {
		return nil, err
	}
	if len(metrics) > limit {
		metrics = metrics[len(metrics)-limit:]
	}
	return metrics, nil
}

func (s *Service) reconcileRateObservation(st awg.RuntimeStatus) {
	clientByKey := s.rateClientMap()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reconcileRateObservationLocked(st, false, clientByKey)
}

func (s *Service) rateClientMap() map[string]string {
	clients, err := s.st.ListClients()
	clientByKey := make(map[string]string, len(clients))
	if err == nil {
		for _, c := range clients {
			clientByKey[c.PublicKey] = c.ID
		}
	}
	return clientByKey
}

func (s *Service) reconcileRateObservationLocked(st awg.RuntimeStatus, overlapped bool, clientByKey map[string]string) {
	prev := &s.sample
	// Staleness suppresses presentation, not the retained counter baseline:
	// a request can still prove a reset while the next scheduled tick is absent.
	if prev.at.IsZero() {
		return
	}
	ratePeerRows := ratePeers(st)
	current := make(map[string]rateCounter, len(ratePeerRows))
	conflicted := make(map[string]bool)
	for _, p := range ratePeerRows {
		old, existed := prev.observedPeers[p.PublicKey]
		if !existed {
			old, existed = prev.peers[p.PublicKey]
		}
		if !p.RateCountersOK {
			if existed && old.client != "" {
				conflicted[old.client] = true
			}
			continue
		}
		id := old.client
		if id == "" {
			id = clientByKey[p.PublicKey]
		}
		current[p.PublicKey] = rateCounter{rx: p.RXBytes, tx: p.TXBytes, client: id}
		if existed && (p.RXBytes < old.rx || p.TXBytes < old.tx) && id != "" {
			conflicted[id] = true
		}
	}
	// show-all membership can identify a baseline peer whose transfer row is
	// missing even when the transfer set as a whole is incomplete.
	for _, p := range st.Peers {
		if p.RateCountersOK {
			continue
		}
		old, exists := prev.observedPeers[p.PublicKey]
		if !exists {
			old, exists = prev.peers[p.PublicKey]
		}
		if exists && old.client != "" {
			conflicted[old.client] = true
		}
	}
	observed := prev.observedPeers
	if observed == nil {
		observed = prev.peers
	}
	if overlapped {
		// During a tick/request overlap, unequal counters have no trustworthy
		// ordering. Defer that decision until both observations are available:
		// equal observations corroborate the tick even when they are newer than
		// the preceding tick, while a mismatch is rejected by overlap evidence.
		changed := false
		monotonic := st.RateCountersKnown && len(current) == len(observed)
		if st.RateCountersKnown {
			for key, old := range observed {
				now, exists := current[key]
				if !exists || now.rx != old.rx || now.tx != old.tx {
					changed = true
					if !exists || now.rx < old.rx || now.tx < old.tx {
						monotonic = false
					}
					if (!exists || now.rx < old.rx || now.tx < old.tx) && old.client != "" {
						conflicted[old.client] = true
					}
				}
			}
		}
		for key, now := range current {
			old, exists := observed[key]
			if !exists {
				monotonic = false
			}
			if !exists || now.rx != old.rx || now.tx != old.tx {
				changed = true
				if exists && (now.rx < old.rx || now.tx < old.tx) && now.client != "" {
					conflicted[now.client] = true
				}
			}
		}
		for _, peer := range ratePeerRows {
			if !peer.RateCountersOK {
				if old, exists := observed[peer.PublicKey]; exists && old.client != "" {
					conflicted[old.client] = true
				}
				monotonic = false
			}
		}
		if !st.RateCountersKnown {
			monotonic = false
		}
		if !monotonic && (changed || !st.RateCountersKnown) {
			prev.available = false
			prev.windowOK = false
			prev.totalsKnown = false
			for key, old := range observed {
				if conflicted[old.client] {
					prev.peerWindowOK[key] = false
				}
			}
			for id := range conflicted {
				prev.clientOK[id] = false
				delete(prev.runtimePerClient, id)
			}
		}
		// A partial membership observation cannot corroborate an aggregate,
		// but overlapPeers is compared with the scheduled tick before deciding.
		if st.RateCountersKnown {
			// This is evidence for later contradiction checks, not the tick
			// baseline used for quota/history or future rate deltas.
			prev.observedPeers = current
		}
		return
	}
	aggregateConflict := !st.RateCountersKnown || len(current) != len(ratePeers(st))
	for key, old := range observed {
		now, exists := current[key]
		if !exists {
			if st.RateCountersKnown {
				aggregateConflict = true
				if old.client != "" {
					conflicted[old.client] = true
				}
			}
		} else if now.rx < old.rx || now.tx < old.tx {
			aggregateConflict = true
		}
	}
	for key, now := range current {
		if _, exists := observed[key]; !exists && (now.rx != 0 || now.tx != 0) {
			aggregateConflict = true
		}
	}
	if !aggregateConflict && len(conflicted) == 0 {
		if st.RateCountersKnown {
			prev.observedPeers = current
		} else {
			for key, now := range current {
				if _, exists := observed[key]; exists {
					observed[key] = now
				}
			}
			prev.observedPeers = observed
		}
		return
	}

	prev.totalsKnown = false
	prev.available = false
	prev.windowOK = false
	for id := range conflicted {
		prev.clientOK[id] = false
		delete(prev.runtimePerClient, id)
	}
	for key, old := range observed {
		if conflicted[old.client] {
			prev.peerWindowOK[key] = false
		}
	}
	// Keep independently supported client rates; aggregate validity requires
	// a fresh complete interval after any membership/reset contradiction.
	if !aggregateConflict {
		return
	}
	for key, old := range observed {
		if now, ok := current[key]; ok {
			observed[key] = now
		} else if aggregateConflict && st.RateCountersKnown {
			delete(observed, key)
			if old.client != "" {
				prev.clientOK[old.client] = false
				delete(prev.runtimePerClient, old.client)
			}
		}
	}
	for key, now := range current {
		if _, ok := observed[key]; !ok && st.RateCountersKnown {
			observed[key] = now
		}
	}
	prev.observedPeers = observed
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
	list, err := s.ClientStatus(ctx)
	if err != nil {
		return Snapshot{}, err
	}

	var iface IfaceInfo
	if p := s.InterfaceStatus(ctx); p.Known {
		iface.Known = true
		if p.Present {
			iface = IfaceInfo{Known: true, Present: true, Name: s.iface, ListenPort: p.ListenPort, Peers: p.Peers}
		}
	}

	rates := s.rateSnapshot()
	if !list.RuntimeOK {
		// Keep the legacy numeric projection intact, but do not present its
		// applicability when the runtime probe contradicts the cached tick.
		rates.available = false
		rates.clientOK = map[string]bool{}
	}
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

	totals := Rates{OK: rates.ok, TotalsKnown: rates.ok && rates.totalsKnown,
		RateAvailable: rates.ok && rates.available, At: rates.at, RateAt: rates.rateAt,
		RXBytes: rates.totalRX, TXBytes: rates.totalTX,
		RxBps: rates.rxBps, TxBps: rates.txBps}
	return Snapshot{
		GeneratedAt:     s.now(),
		RuntimeOK:       list.RuntimeOK,
		Interface:       iface,
		Totals:          totals,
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
