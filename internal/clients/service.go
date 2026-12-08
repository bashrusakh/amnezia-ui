// Package clients — сервисный слой жизненного цикла VPN-клиентов (ТЗ §4):
// создание, метаданные, включение/отключение, удаление, массовые операции,
// реконсиляция рассинхронизации (§3.4) и экспорт (§4.3).
//
// Протокол применения изменения (инвариант A7, см. store.Store):
//
//  1. атомарная запись awg0.conf (tmp+rename, 0600);
//  2. awg syncconf awg0 <(awg-quick strip awg0.conf);
//  3. commit store — одна транзакция.
//
// Сбой на шаге 1 — файла не существует, состояние не менялось. Сбой на шаге 2
// — файл откатывается к исходным байтам (runtime не применял команду). Сбой на
// шаге 3 — файл откатывается И повторяется syncconf, чтобы вернуть runtime к
// исходному состоянию. Непреодолимый остаток (например, откат тоже не удался)
// обнаруживает реконсиляция и фиксирует событиями — панель НЕ считает своё
// хранилище истиной о runtime (ТЗ §3.4).
package clients

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/store"
)

// Ограничения ввода (валидация домена; HTTP-слой переводит ошибки).
const (
	nameMaxRunes  = 64
	notesMaxRunes = 1000
	idHexLen      = 16 // crypto/rand: 8 байт → 16 hex-символов
	// maxIPScan — граница перебора адресов подсети (защита от /8-подсети).
	maxIPScan = 1 << 16
	// DefaultOnlineThreshold — окно «online» по свежести handshake (§4.2);
	// переопределяется настройкой store OnlineThresholdSetting (секунды).
	DefaultOnlineThreshold = 180 * time.Second

	// Настройки store (bucket settings).
	OnlineThresholdSetting = "clients.online_threshold_seconds"
	reconcileDriftSetting  = "clients.reconcile_drift"
)

// Ошибки домена (HTTP-слой мапит их в переводы, значения не содержат секретов).
var (
	ErrInvalidName     = errors.New("clients: invalid name")
	ErrInvalidNotes    = errors.New("clients: invalid notes")
	ErrInvalidID       = errors.New("clients: invalid id")
	ErrInvalidAction   = errors.New("clients: invalid bulk action")
	ErrEndpointUnset   = errors.New("clients: server endpoint (SERVER_ENDPOINT) is not configured")
	ErrNoConfig        = errors.New("clients: awg0.conf not found (run scripts/init-container.sh)")
	ErrNoSubnet        = errors.New("clients: server [Interface] has no IPv4 Address")
	ErrSubnetExhausted = errors.New("clients: no free address in server subnet")

	// ErrMutationFailed — известный операционный сбой мутации: шаг A7
	// (запись/syncconf/commit store) или commit метаданных не прошёл; причина —
	// в цепочке (%w). HTTP-слой → 200 с _form (§11.2), классы через errors.Is.
	ErrMutationFailed = errors.New("clients: mutation apply failed")

	// ErrInterfaceUnavailable — распознанный класс причины сбоя применения:
	// интерфейс awg0 недоступен (сигнатура wg(8), см. classifyApplyCause).
	// Класс добавляет failApply к цепочке; HTTP-слой называет его причиной в
	// _form и в событии config_apply_failed вместо голого «применение не
	// удалось» (решение пользователя: причина в сообщении, детали — в логе).
	ErrInterfaceUnavailable = errors.New("clients: awg interface unavailable")
)

// CauseInterfaceUnavailable — нейтральный маркер класса причины в Detail
// события config_apply_failed (формат: операция или операция|маркер).
const CauseInterfaceUnavailable = "interface_unavailable"

// Массовые действия (контракт, раздел Clients).
const (
	ActionEnable  = "enable"
	ActionDisable = "disable"
	ActionDelete  = "delete"
)

// ConfFileName — официальное имя «AmneziaWG native format»
// (docs.amnezia.org, share-connection): имя скачиваемого .conf.
const ConfFileName = "amnezia_for_awg.conf"

// Options — зависимости сервиса.
type Options struct {
	Store    store.Store
	Runtime  *awg.Runtime
	Endpoint string // SERVER_ENDPOINT: host[:port] публичный адрес VPN-сервера
	Logger   *slog.Logger
	Now      func() time.Time
	// ConfLock — общий мьютекс записи awg0.conf с доменом настроек сервера
	// (internal/clients ← internal/server, пакет 4.1): обе стороны делают
	// read-modify-write одного файла, без общей блокировки параллельное
	// создание клиента и применение настроек потеряли бы чужие правки
	// (ТЗ §3.4). nil → собственный мьютекс (поведение не меняется).
	ConfLock sync.Locker
}

// Service — единственный владелец порядка применения изменений awg0.conf.
// Безопасен для параллельных вызовов: транзакции store сериализуются bbolt,
// файл конфига защищается мьютексом (confMu).
type Service struct {
	st  store.Store
	rt  *awg.Runtime
	log *slog.Logger
	now func() time.Time

	confPath string
	// endpointDefault — SERVER_ENDPOINT env: начальное значение настройки
	// endpoint. Действующее значение хранит панель (store, ключ
	// store.KeyServerEndpoint); env используется, пока настройка не задана.
	endpointDefault string

	confMu sync.Locker
}

// New собирает сервис. Ошибка — конфигурация невалидна, старт не поднимать.
func New(o Options) (*Service, error) {
	if o.Store == nil || o.Runtime == nil {
		return nil, errors.New("clients: store and runtime are required")
	}
	if _, _, err := splitEndpoint(o.Endpoint); err != nil {
		return nil, fmt.Errorf("clients: endpoint: %w", err)
	}
	s := &Service{
		st:              o.Store,
		rt:              o.Runtime,
		log:             o.Logger,
		now:             o.Now,
		confPath:        o.Runtime.ConfPath,
		endpointDefault: o.Endpoint,
		confMu:          o.ConfLock,
	}
	if s.log == nil {
		s.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.confMu == nil {
		s.confMu = &sync.Mutex{}
	}
	return s, nil
}

// splitEndpoint — "host[:port]"; пусто → экспорт недоступен.
func splitEndpoint(endpoint string) (host, port string, err error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return "", "", nil
	}
	if h, p, e := net.SplitHostPort(endpoint); e == nil {
		if h == "" || p == "" {
			return "", "", fmt.Errorf("empty host or port in %q", endpoint)
		}
		return h, p, nil
	}
	// Без порта: имя хоста или одиночный IP (в т.ч. IPv6).
	if strings.Contains(endpoint, ":") {
		if _, e := netip.ParseAddr(endpoint); e != nil {
			return "", "", fmt.Errorf("invalid endpoint %q", endpoint)
		}
	} else if endpoint == "" {
		return "", "", fmt.Errorf("empty endpoint")
	}
	return endpoint, "", nil
}

// ---------- жизненный цикл ----------

// CreateInput — поля формы создания.
type CreateInput struct {
	Name  string
	Notes string
}

// Create — A2+: генерация ключей официальным механизмом (awg genkey/pubkey/
// genpsk), атомарная аллокация VPN IP (аллокатор обходит адреса, занятые вне
// store — секции конфига и живые peer интерфейса), добавление [Peer] в
// awg0.conf + syncconf, commit store (событие client_created — одной tx).
func (s *Service) Create(ctx context.Context, in CreateInput) (store.Client, error) {
	name, err := validName(in.Name)
	if err != nil {
		return store.Client{}, err
	}
	notes, err := validNotes(in.Notes)
	if err != nil {
		return store.Client{}, err
	}

	s.confMu.Lock()
	defer s.confMu.Unlock()

	conf, params, err := s.loadConf()
	if err != nil {
		return store.Client{}, err
	}
	prefix, err := subnetPrefix(params)
	if err != nil {
		return store.Client{}, err
	}

	keys, err := s.rt.GenerateClientKeys(ctx)
	if err != nil {
		return store.Client{}, fmt.Errorf("clients: generate keys: %w", err)
	}
	// PSK — единый серверский, из файла официальной инициализации
	// (configure_container.sh: `WIREGUARD_PSK=$(awg genpsk)`). Генерация
	// собственного PSK на клиента расходилась бы с экспортом (.conf читает тот
	// же файл) и с официальным способом добавления peer.
	psk, err := s.rt.ServerPSK()
	if err != nil {
		return store.Client{}, fmt.Errorf("clients: server psk: %w", err)
	}

	used, err := s.usedIPs(ctx, conf)
	if err != nil {
		return store.Client{}, err
	}
	// Аллокатор исключает адрес САМОГО [Interface] (host-часть Address,
	// напр. 10.8.1.1 при 10.8.1.1/24): он принадлежит серверу и никогда не
	// выдаётся клиенту (latent-находка ревью Этапа 3, закрыта в пакете 4.1).
	// При Address с нулевой host-частью (10.8.1.0/24) адрес и так исключён
	// как network-адрес подсети.
	used[prefix.Addr().String()] = true

	id, err := newID()
	if err != nil {
		return store.Client{}, fmt.Errorf("clients: id: %w", err)
	}

	// Атомарность аллокации: свободный адрес выбирается из candidates, а
	// конфликт ловится атомарной транзакцией store (ErrIPInUse) — при гонке
	// параллельных созданий проигравший откатывает конфиг и берёт следующий
	// адрес, коллизий не остаётся.
	for {
		// Свежее чтение на каждой итерации: откат предыдущей попытки мог
		// вернуть файл к исходным байтам.
		conf, _, err := s.loadConf()
		if err != nil {
			return store.Client{}, err
		}
		// Секции, появившиеся в файле за время попытки (внешняя правка),
		// тоже заняты: набор занятых только растёт, откат своей попытки уже
		// применён applyPeer.
		markConfIPs(used, conf)
		ip, ok := nextIP(prefix, used)
		if !ok {
			return store.Client{}, ErrSubnetExhausted
		}
		client := store.Client{
			ID: id, Name: name, Notes: notes, VPNIP: ip,
			PublicKey: keys.PublicKey, PrivateKey: keys.PrivateKey,
			Enabled: true,
		}
		commit := func() error {
			return s.st.CreateClient(client, s.now())
		}
		err = s.applyPeer(ctx, "create", awg.NewPeerSection(keys.PublicKey, psk, ip+"/32"), true, commit, conf)
		if err == nil {
			s.log.Info("client created",
				"component", "clients", "operation", "create", "result", "ok",
				"id", id, "name", name, "vpn_ip", ip)
			return client, nil
		}
		if errors.Is(err, store.ErrIPInUse) {
			// Гонка за адрес: откат уже выполнен applyPeer — пробуем следующий.
			used[ip] = true
			continue
		}
		return store.Client{}, err
	}
}

// UpdateMetadata — переименование/заметки: чистая запись store (peer и ключи не
// меняются), событие client_updated — одной транзакцией.
func (s *Service) UpdateMetadata(ctx context.Context, id, name, notes string) error {
	if err := validID(id); err != nil {
		return err
	}
	n, err := validName(name)
	if err != nil {
		return err
	}
	nt, err := validNotes(notes)
	if err != nil {
		return err
	}
	now := s.now()
	err = s.st.UpdateClient(id, func(c *store.Client) error {
		c.Name, c.Notes = n, nt
		return nil
	}, now, store.Event{
		Type:     store.EventClientUpdated,
		Severity: store.SeverityInfo,
		Detail:   fmt.Sprintf("%q", n),
	})
	if err != nil {
		// Commit store — известный операционный класс (§11.2); not-found
		// различим для 404 через errors.Is.
		return fmt.Errorf("%w: %w", ErrMutationFailed, err)
	}
	s.log.Info("client metadata updated",
		"component", "clients", "operation", "metadata", "result", "ok",
		"id", id, "name", n)
	return nil
}

// SetEnabled — включение/отключение клиента (ТЗ §4.1): отключение удаляет
// [Peer]-секцию из awg0.conf и применяет syncconf (peer перестаёт работать),
// запись и ключи остаются; включение возвращает СЕКЦИЮ С ТЕМИ ЖЕ КЛЮЧАМИ
// (перегенерация запрещена — .conf клиента должен остаться идентичным).
//
// Идемпотентность: если конфиг и запись уже в нужном состоянии — только
// лог/событие не пишутся (без лишнего syncconf). Если запись уже в нужном
// состоянии, а конфиг разошёлся — выполняется только ремонт конфига.
func (s *Service) SetEnabled(ctx context.Context, id string, enabled bool) error {
	if err := validID(id); err != nil {
		return err
	}
	s.confMu.Lock()
	defer s.confMu.Unlock()

	client, found, err := s.st.GetClient(id)
	if err != nil {
		return err
	}
	if !found {
		return store.ErrClientNotFound
	}
	conf, _, err := s.loadConf()
	if err != nil {
		return err
	}
	psk, err := s.rt.ServerPSK()
	if err != nil {
		return err
	}
	peer := awg.NewPeerSection(client.PublicKey, psk, client.VPNIP+"/32")

	op := map[bool]string{true: "enable", false: "disable"}[enabled]
	commit := func() error {
		if client.Enabled == enabled {
			return nil // запись уже в целевом состоянии (ремонт конфига)
		}
		typ, sev := store.EventClientEnabled, store.SeverityInfo
		if !enabled {
			typ = store.EventClientDisabled
		}
		return s.st.UpdateClient(id, func(c *store.Client) error {
			c.Enabled = enabled
			return nil
		}, s.now(), store.Event{
			Type: typ, Severity: sev,
			Detail: fmt.Sprintf("%q (%s)", client.Name, client.VPNIP),
		})
	}
	if err := s.applyPeer(ctx, op, peer, enabled, commit, conf); err != nil {
		return err
	}
	if enabled {
		// Включение клиента в состоянии автоотключения = ручное
		// восстановление (§6.2, единый путь назад, F1): снимает
		// auto_disabled, выставляет restored при всё ещё исчерпанном
		// объёме; счётчики не трогаются. Семантику см. restoreQuotaOnEnable.
		if err := s.restoreQuotaOnEnable(id); err != nil {
			return err
		}
	}
	s.log.Info("client state changed",
		"component", "clients", "operation", op, "result", "ok",
		"id", id, "enabled", enabled)
	return nil
}

// restoreQuotaOnEnable — семантика ручного восстановления при обычном
// включении (§6.2, F1; единый путь с traffic.RestoreAccess, который
// делегирует сюда): auto_disabled снимается ВСЕГДА, restored выставляется,
// только если объём ВСЁ ЕЩЁ исчерпан (гистерезис: повторное автоотключение
// подавлено до конца периода); при used < limit — обычное включение без
// restored. Счётчики НЕ трогаются. Мутация квоты — одной транзакцией store
// (атомарно относительно ApplyTick, F4); событие client_restored — только
// когда флаги реально изменились (best-effort, §3.4).
func (s *Service) restoreQuotaOnEnable(id string) error {
	var (
		changed     bool
		used, limit uint64
	)
	err := s.st.UpdateQuota(id, func(q *store.Quota, existed bool) (bool, error) {
		if !existed || !q.AutoDisabled {
			return false, nil // квоты нет либо автоотключения не было
		}
		q.AutoDisabled = false
		q.Restored = q.LimitBytes > 0 && q.Used() >= q.LimitBytes
		changed, used, limit = true, q.Used(), q.LimitBytes
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrMutationFailed, err)
	}
	if !changed {
		return nil
	}
	if err := s.st.AppendEvent(store.Event{
		Type:     store.EventClientRestored,
		Severity: store.SeverityWarning,
		ClientID: id,
		Detail:   fmt.Sprintf("%d/%d", used, limit),
	}, s.now()); err != nil {
		// Журнал не маскирует уже восстановленный доступ (§3.4).
		s.log.Warn("client_restored event not stored",
			"component", "clients", "operation", "quota_restore", "result", "warn",
			"id", id, "error", err.Error())
	}
	s.log.Info("quota auto-disable lifted",
		"component", "clients", "operation", "quota_restore", "result", "ok",
		"id", id, "used_bytes", used, "limit_bytes", limit)
	return nil
}

// Delete — удаление клиента: [Peer] из awg0.conf + syncconf, затем запись,
// ip_alloc, quota/limits/counters и событие client_deleted ОДНОЙ транзакцией
// (store.DeleteClient). Если commit не удался — конфиг и runtime откатываются
// к исходному состоянию (peer возвращается).
func (s *Service) Delete(ctx context.Context, id string) error {
	if err := validID(id); err != nil {
		return err
	}
	s.confMu.Lock()
	defer s.confMu.Unlock()

	client, found, err := s.st.GetClient(id)
	if err != nil {
		return err
	}
	if !found {
		return store.ErrClientNotFound
	}
	conf, _, err := s.loadConf()
	if err != nil {
		return err
	}
	commit := func() error { return s.st.DeleteClient(id, s.now()) }
	if err := s.applyPeer(ctx, "delete", awg.PeerSection{PublicKey: client.PublicKey}, false, commit, conf); err != nil {
		return err
	}
	s.log.Info("client deleted",
		"component", "clients", "operation", "delete", "result", "ok",
		"id", id, "name", client.Name)
	return nil
}

// BulkResult — результат массовой операции с детализацией частичных сбоев.
type BulkResult struct {
	Action    string
	Requested int
	Succeeded []string
	Failed    []string
	// FailedErrs — причины сбоев, параллельно Failed (FailedErrs[i] — ошибка
	// Failed[i]): слой представления называет только распознанный класс причины
	// (например ErrInterfaceUnavailable), сырые детали остаются в логе (ТЗ §13).
	FailedErrs []error
}

// Bulk — массовые включение/отключение/удаление (§4.2): цикл по единичным
// операциям; ошибка одного клиента НЕ прерывает цикл и попадает в Failed
// (частичные сбои — явный результат, а не обрыв).
func (s *Service) Bulk(ctx context.Context, action string, ids []string) (BulkResult, error) {
	switch action {
	case ActionEnable, ActionDisable, ActionDelete:
	default:
		return BulkResult{}, fmt.Errorf("%w: %q", ErrInvalidAction, action)
	}
	ids = normalizeIDs(ids)
	res := BulkResult{Action: action, Requested: len(ids)}
	if len(ids) == 0 {
		return res, nil
	}
	for _, id := range ids {
		var err error
		switch action {
		case ActionEnable:
			err = s.SetEnabled(ctx, id, true)
		case ActionDisable:
			err = s.SetEnabled(ctx, id, false)
		case ActionDelete:
			err = s.Delete(ctx, id)
		}
		if err != nil {
			res.Failed = append(res.Failed, id)
			res.FailedErrs = append(res.FailedErrs, err)
			s.log.Warn("bulk item failed",
				"component", "clients", "operation", "bulk", "result", "error",
				"action", action, "id", id, "error", err.Error())
			continue
		}
		res.Succeeded = append(res.Succeeded, id)
	}
	s.log.Info("bulk operation finished",
		"component", "clients", "operation", "bulk", "result", "ok",
		"action", action, "requested", res.Requested,
		"succeeded", len(res.Succeeded), "failed", len(res.Failed))
	return res, nil
}

// ---------- список и read-only статусы ----------

// Row — строка списка клиентов: запись store + read-only статус runtime.
type Row struct {
	Client store.Client
	Status awg.PeerStatus
	// PeerPresent — peer найден в `awg show` (только при RuntimeOK).
	PeerPresent bool
	// Online — свежесть последнего handshake ниже порога (§4.2). НЕ выводится
	// из store: при недоступном опросе всегда false.
	Online     bool
	CountersOK bool
}

// ListResult — список + признак доступности опроса runtime.
type ListResult struct {
	Rows      []Row
	RuntimeOK bool
	Status    awg.RuntimeStatus
	Threshold time.Duration
}

// List — клиенты из store + статусы из `awg show all`/`transfer`. Недоступность
// AWG не роняет список: RuntimeOK=false, статусы пустые (панель не выдаёт
// отсутствие опроса за отсутствие подключений).
func (s *Service) List(ctx context.Context) (ListResult, error) {
	clients, err := s.st.ListClients()
	if err != nil {
		return ListResult{}, err
	}
	sort.Slice(clients, func(i, j int) bool { return clients[i].ID < clients[j].ID })

	res := ListResult{Threshold: s.onlineThreshold()}
	byKey := map[string]awg.PeerStatus{}
	if st, err := s.rt.Status(ctx); err == nil {
		res.RuntimeOK = true
		res.Status = st
		for _, p := range st.Peers {
			byKey[p.PublicKey] = p
		}
	} else {
		s.log.Warn("awg status probe failed",
			"component", "clients", "operation", "status", "result", "error",
			"error", err.Error())
	}

	for _, c := range clients {
		row := Row{Client: c}
		if st, ok := byKey[c.PublicKey]; ok {
			row.Status = st
			row.PeerPresent = true
			row.CountersOK = st.CountersOK
			row.Online = st.HandshakeOK && st.HandshakeAgo <= res.Threshold
		}
		res.Rows = append(res.Rows, row)
	}
	return res, nil
}

// onlineThreshold — порог «online»: настройка store (секунды), иначе дефолт.
func (s *Service) onlineThreshold() time.Duration {
	raw, ok, err := s.st.GetSetting(OnlineThresholdSetting)
	if err != nil || !ok {
		return DefaultOnlineThreshold
	}
	secs, err := strconv.Atoi(raw)
	if err != nil || secs < 0 {
		return DefaultOnlineThreshold
	}
	return time.Duration(secs) * time.Second
}

// ---------- реконсиляция (§3.4) ----------

// Drift — результат сверки store ↔ [Peer] awg0.conf ↔ `awg show all`.
type Drift struct {
	// Orphans — [Peer]-секции конфига без записи панели (по allowed ips).
	Orphans []string `json:"orphans,omitempty"`
	// Missing — enabled-записи без [Peer]-секции в конфиге (client id).
	Missing []string `json:"missing,omitempty"`
	// RuntimeOnly — peer есть в интерфейсе, но отсутствует в конфиге
	// (интерфейс не синхронизирован; по allowed ips).
	RuntimeOnly []string `json:"runtime_only,omitempty"`
	// NotApplied — [Peer]-секция в конфиге есть, а в интерфейсе peer нет
	// (residual неудавшегося syncconf; по allowed ips). Определяется только
	// когда опрос интерфейса успешен.
	NotApplied []string `json:"not_applied,omitempty"`
}

func (d Drift) empty() bool {
	return len(d.Orphans) == 0 && len(d.Missing) == 0 &&
		len(d.RuntimeOnly) == 0 && len(d.NotApplied) == 0
}

// Reconcile — сверка трёх источников. Дрейф фиксируется СОБЫТИЯМИ; «online» из
// store не выводится; панель НЕ переписывает ни конфиг, ни runtime сама по
// себе (ремонт — явные операции включения/удаления, дрейф — сигнал событием).
//
// Идемпотентность: события пишутся только для ЭЛЕМЕНТОВ, появившихся против
// прошлой сверки (снимок хранится в settings) — повторный запуск без изменений
// не засоряет журнал.
//
// Синхронизация: сверка берёт тот же confMu, что и applyPeer, и держит его на
// всё время чтения конфига, store и опроса интерфейса — согласованный снимок.
// Иначе параллельная мутация попадает в промежуток A7 (файл сохранён,
// syncconf/commit ещё не выполнены) и сверка запишет ложный drift и портит
// снимок-дедуп (ТЗ §3.4).
func (s *Service) Reconcile(ctx context.Context) (Drift, error) {
	var drift Drift

	s.confMu.Lock()
	defer s.confMu.Unlock()

	conf, err := awg.LoadConf(s.confPath)
	if err != nil {
		if errors.Is(err, awg.ErrConfMissing) {
			return drift, nil // первичная инициализация ещё не выполнена
		}
		return Drift{}, err
	}
	clients, err := s.st.ListClients()
	if err != nil {
		return Drift{}, err
	}

	byKey := map[string]store.Client{}
	for _, c := range clients {
		byKey[c.PublicKey] = c
	}

	// 1. конфиг ↔ store: peer без записи → orphan; enabled без peer → missing.
	for _, p := range conf.Peers() {
		if _, ok := byKey[p.PublicKey]; !ok {
			drift.Orphans = append(drift.Orphans, orphanID(p))
		}
	}
	for _, c := range clients {
		if c.Enabled && !conf.HasPeer(c.PublicKey) {
			drift.Missing = append(drift.Missing, c.ID)
		}
	}

	// 2. runtime ↔ конфиг: peer в интерфейсе, которого нет в конфиге, и
	// наоборот — секция конфига, не дошедшая до интерфейса (residual сбоя
	// syncconf). Обе стороны определяются только при успешном опросе:
	// недоступный awg — это не дрейф.
	if st, err := s.rt.Status(ctx); err == nil {
		runtimeSet := make(map[string]bool, len(st.Peers))
		for _, p := range st.Peers {
			runtimeSet[p.PublicKey] = true
			if !conf.HasPeer(p.PublicKey) {
				drift.RuntimeOnly = append(drift.RuntimeOnly, runtimeID(p))
			}
		}
		for _, p := range conf.Peers() {
			if !runtimeSet[p.PublicKey] {
				drift.NotApplied = append(drift.NotApplied, orphanID(p))
			}
		}
	} else {
		s.log.Warn("reconcile: awg status probe failed",
			"component", "clients", "operation", "reconcile", "result", "error",
			"error", err.Error())
	}

	sort.Strings(drift.Orphans)
	sort.Strings(drift.Missing)
	sort.Strings(drift.RuntimeOnly)
	sort.Strings(drift.NotApplied)

	if err := s.emitDriftEvents(clients, drift); err != nil {
		return drift, err
	}
	s.log.Info("reconciliation finished",
		"component", "clients", "operation", "reconcile", "result", "ok",
		"orphans", len(drift.Orphans), "missing", len(drift.Missing),
		"runtime_only", len(drift.RuntimeOnly))
	return drift, nil
}

// emitDriftEvents пишет события только для новых относительно прошлой сверки
// элементов и сохраняет снимок (settings.reconcile_drift).
func (s *Service) emitDriftEvents(clients []store.Client, drift Drift) error {
	raw, _, err := s.st.GetSetting(reconcileDriftSetting)
	if err != nil {
		return err
	}
	var prev Drift
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &prev); err != nil {
			s.log.Warn("reconcile: previous drift snapshot unreadable, treating as empty",
				"component", "clients", "operation", "reconcile", "result", "warn")
			prev = Drift{}
		}
	}
	prevSets := prev.sets()

	// Элементы разных категорий сравниваются со «своим» набором прошлой сверки.
	newOrphans := diff(drift.Orphans, prevSets.orphans)
	newRuntime := diff(drift.RuntimeOnly, prevSets.runtime)
	newNotApplied := diff(drift.NotApplied, prevSets.notApplied)

	byID := map[string]store.Client{}
	for _, c := range clients {
		byID[c.ID] = c
	}
	newMissing := diff(drift.Missing, prevSets.missing)

	now := s.now()
	for _, ident := range newOrphans {
		if err := s.st.AppendEvent(store.Event{
			Type: store.EventPeerOrphan, Severity: store.SeverityWarning,
			Detail: ident,
		}, now); err != nil {
			return err
		}
	}
	for _, id := range newMissing {
		c := byID[id]
		detail := fmt.Sprintf("%q (%s)", c.Name, c.VPNIP)
		if err := s.st.AppendEvent(store.Event{
			Type: store.EventPeerMissing, Severity: store.SeverityWarning,
			ClientID: id, Detail: detail,
		}, now); err != nil {
			return err
		}
	}
	for _, ident := range newRuntime {
		if err := s.st.AppendEvent(store.Event{
			Type: store.EventPeerRuntimeDrift, Severity: store.SeverityWarning,
			Detail: ident,
		}, now); err != nil {
			return err
		}
	}
	for _, ident := range newNotApplied {
		if err := s.st.AppendEvent(store.Event{
			Type: store.EventPeerNotApplied, Severity: store.SeverityWarning,
			Detail: ident,
		}, now); err != nil {
			return err
		}
	}

	if !sameStrings(drift.Orphans, prev.Orphans) ||
		!sameStrings(drift.Missing, prev.Missing) ||
		!sameStrings(drift.RuntimeOnly, prev.RuntimeOnly) ||
		!sameStrings(drift.NotApplied, prev.NotApplied) {
		snap, err := json.Marshal(drift)
		if err != nil {
			return err
		}
		return s.st.PutSetting(reconcileDriftSetting, string(snap))
	}
	return nil
}

type driftSets struct {
	orphans, missing, runtime, notApplied map[string]bool
}

func (d Drift) sets() driftSets {
	return driftSets{
		orphans:    toSet(d.Orphans),
		missing:    toSet(d.Missing),
		runtime:    toSet(d.RuntimeOnly),
		notApplied: toSet(d.NotApplied),
	}
}

func toSet(list []string) map[string]bool {
	m := make(map[string]bool, len(list))
	for _, v := range list {
		m[v] = true
	}
	return m
}

func diff(cur []string, prev map[string]bool) []string {
	var out []string
	for _, v := range cur {
		if !prev[v] {
			out = append(out, v)
		}
	}
	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// orphanID — нейтральный идентификатор orphan-peer: allowed ips (публичный
// ключ длинный; IP достаточно для действий администратора).
func orphanID(p awg.PeerSection) string {
	if p.AllowedIPs != "" {
		return p.AllowedIPs
	}
	if len(p.PublicKey) >= 8 {
		return p.PublicKey[:8]
	}
	return p.PublicKey
}

func runtimeID(p awg.PeerStatus) string {
	if p.AllowedIPs != "" {
		return p.AllowedIPs
	}
	if len(p.PublicKey) >= 8 {
		return p.PublicKey[:8]
	}
	return p.PublicKey
}

// ---------- A7: применение изменения конфига ----------

// applyPeer — единая точка протокола A7 для create/enable/disable/delete.
//   - present=true: секция должна быть в конфиге (add); present=false — удалена.
//   - commit — транзакция store шага 3 (может быть no-op: ремонт конфига).
//
// Вызывать при уже взятом confMu.
func (s *Service) applyPeer(
	ctx context.Context,
	op string,
	peer awg.PeerSection,
	present bool,
	commit func() error,
	conf *awg.Conf,
) error {
	has := false
	if peer.PublicKey != "" {
		has = conf.HasPeer(peer.PublicKey)
	}
	if has == present {
		// Конфиг уже в целевом состоянии — только шаг 3 (без лишнего syncconf).
		if err := commit(); err != nil {
			return s.failApply(op, err)
		}
		return nil
	}

	original, err := s.confBytes()
	if err != nil {
		return s.failApply(op, err)
	}

	mutate := func(c *awg.Conf) error {
		if present {
			return c.AddPeer(peer)
		}
		return c.RemovePeer(peer.PublicKey)
	}
	if err := mutate(conf); err != nil {
		return s.failApply(op, err)
	}
	// Шаг 1: атомарная запись.
	if err := conf.Save(s.confPath); err != nil {
		return s.failApply(op, err)
	}
	// Шаг 2: официальный syncconf.
	synced := false
	if err := s.rt.SyncConf(ctx); err != nil {
		// Команда не прошла: runtime не менялся, откатываем только файл.
		if rerr := s.restoreConf(original); rerr != nil {
			s.log.Error("config rollback failed",
				"component", "clients", "operation", op, "result", "error",
				"error", rerr.Error())
		}
		return s.failApply(op, err)
	}
	synced = true
	// Шаг 3: commit store; при сбое откатываем файл И возвращаем runtime.
	if err := commit(); err != nil {
		if rerr := s.restoreConf(original); rerr != nil {
			s.log.Error("config rollback failed",
				"component", "clients", "operation", op, "result", "error",
				"error", rerr.Error())
		} else if synced {
			if serr := s.rt.SyncConf(ctx); serr != nil {
				s.log.Error("runtime rollback syncconf failed",
					"component", "clients", "operation", op, "result", "error",
					"error", serr.Error())
			}
		}
		return s.failApply(op, err)
	}
	return nil
}

// restoreConf перезаписывает файл исходными байтами (атомарно, 0600).
func (s *Service) restoreConf(original []byte) error {
	c, err := awg.ParseConf(original)
	if err != nil {
		return err
	}
	return c.Save(s.confPath)
}

// failApply — единое событие сбоя применения + лог (без секретов).
// ErrIPInUse — ожидаемая гонка аллокации адреса, а не сбой применения:
// событие для неё не пишется. Распознанный класс причины
// (ErrInterfaceUnavailable) попадает в Detail события нейтральным маркером:
// UI называет класс, сырой stderr остаётся только в логе (ТЗ §13).
func (s *Service) failApply(op string, cause error) error {
	if cause == nil {
		return nil
	}
	cause = classifyApplyCause(cause)
	if !errors.Is(cause, store.ErrIPInUse) {
		detail := op
		if errors.Is(cause, ErrInterfaceUnavailable) {
			detail += "|" + CauseInterfaceUnavailable
		}
		// Событие — best effort: журнал не должен маскировать исходную ошибку.
		if err := s.st.AppendEvent(store.Event{
			Type: store.EventConfigApplyFailed, Severity: store.SeverityError,
			Detail: detail,
		}, s.now()); err != nil {
			s.log.Warn("config_apply_failed event not stored",
				"component", "clients", "operation", op, "result", "warn",
				"error", err.Error())
		}
	}
	s.log.Error("awg config apply failed",
		"component", "clients", "operation", op, "result", "error",
		"error", cause.Error())
	return fmt.Errorf("%w: %w", ErrMutationFailed, cause)
}

// ifaceUnavailableSignature — сигнатура wg(8) «интерфейс недоступен»: `wg
// syncconf` не может получить текущую конфигурацию интерфейса (устройства
// awg0 нет либо нет поддержки в ядре). Класс причины распознаётся
// КОНСЕРВАТИВНО только по этой сигнатуре: неизвестные/непознаваемые ошибки
// класс не получают (ложная причина в UI не утверждается).
const ifaceUnavailableSignature = "Unable to retrieve current interface configuration"

// classifyApplyCause маркирует причину классом ErrInterfaceUnavailable, когда
// она несёт распознанную сигнатуру интерфейса; иначе возвращает причину без
// изменений. Сама сигнатура (сырой stderr) в UI не уходит — только класс.
func classifyApplyCause(cause error) error {
	if strings.Contains(cause.Error(), ifaceUnavailableSignature) {
		return fmt.Errorf("%w: %w", ErrInterfaceUnavailable, cause)
	}
	return cause
}

// SplitApplyDetail разбирает Detail события config_apply_failed: имя операции
// и маркер класса причины ("" — класс не распознан, detail = просто операция).
func SplitApplyDetail(detail string) (op, cause string) {
	op, cause, _ = strings.Cut(detail, "|")
	return op, cause
}

func (s *Service) loadConf() (*awg.Conf, map[string]string, error) {
	conf, err := awg.LoadConf(s.confPath)
	if err != nil {
		if errors.Is(err, awg.ErrConfMissing) {
			return nil, nil, ErrNoConfig
		}
		return nil, nil, err
	}
	return conf, conf.InterfaceParams(), nil
}

func (s *Service) confBytes() ([]byte, error) {
	conf, _, err := s.loadConf()
	if err != nil {
		return nil, err
	}
	return conf.Bytes(), nil
}

// UsedIPs — адреса, занятые клиентами: записи панели, [Peer]-секции конфига
// (в т.ч. добавленные вручную официальным механизмом и осиротевшие) и — при
// успешном опросе — AllowedIPs живых peer интерфейса. Единственный владелец
// этой политики: ею пользуются аллокатор (Create) и валидация смены адреса
// сервера (internal/server). Только store недостаточно: коллизия с чужим
// AllowedIPs молча уводит маршрут у работающего устройства (wireguard-go:
// более поздний peer перезаписывает trie), ТЗ §3.4/§4.1. Недоступный опрос
// runtime не роняет вызов: набор остаётся store ∪ conf — та же граница
// «при успешном опросе», что у аллокатора. op — операция для лога; log не nil.
func UsedIPs(
	ctx context.Context,
	st store.Store,
	rt *awg.Runtime,
	log *slog.Logger,
	conf *awg.Conf,
	op string,
) (map[string]bool, error) {
	cs, err := st.ListClients()
	if err != nil {
		return nil, err
	}
	used := make(map[string]bool, len(cs))
	for _, c := range cs {
		used[c.VPNIP] = true
	}
	markConfIPs(used, conf)
	if stat, err := rt.Status(ctx); err == nil {
		for _, p := range stat.Peers {
			markAllowedIPs(used, p.AllowedIPs)
		}
	} else {
		log.Warn(op+": awg status probe failed, runtime peers not excluded",
			"component", "clients", "operation", op, "result", "warn",
			"error", err.Error())
	}
	return used, nil
}

// usedIPs — UsedIPs в контексте аллокатора (см. Create).
func (s *Service) usedIPs(ctx context.Context, conf *awg.Conf) (map[string]bool, error) {
	return UsedIPs(ctx, s.st, s.rt, s.log, conf, "create")
}

// markConfIPs — AllowedIPs всех [Peer]-секций конфига в набор занятых.
func markConfIPs(used map[string]bool, conf *awg.Conf) {
	for _, p := range conf.Peers() {
		markAllowedIPs(used, p.AllowedIPs)
	}
}

// markAllowedIPs — адреса из "10.8.1.5/32, 10.8.1.6/32" в набор занятых;
// непарсящиеся записи пропускаются (аллокатор сравнивает точные адреса).
func markAllowedIPs(used map[string]bool, raw string) {
	for _, part := range strings.Split(raw, ",") {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(part))
		if err != nil {
			continue
		}
		used[prefix.Addr().String()] = true
	}
}

// subnetPrefix — подсеть из [Interface].Address сервера ("10.8.1.0/24").
// Только IPv4: официальный контейнер работает с IPv4-подсетью (§3.1);
// IPv6-only конфиг — явная ошибка, а не тихое неверное выделение адреса.
func subnetPrefix(params map[string]string) (netip.Prefix, error) {
	raw := strings.TrimSpace(params["Address"])
	if raw == "" {
		return netip.Prefix{}, ErrNoSubnet
	}
	addr, cidr, ok := strings.Cut(raw, "/")
	if !ok || cidr == "" {
		return netip.Prefix{}, fmt.Errorf("%w: %q has no prefix", ErrNoSubnet, raw)
	}
	prefix, err := netip.ParsePrefix(addr + "/" + cidr)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("%w: %q", ErrNoSubnet, raw)
	}
	if !prefix.Addr().Is4() {
		return netip.Prefix{}, fmt.Errorf("%w: %q is not IPv4", ErrNoSubnet, raw)
	}
	return prefix, nil
}

// nextIP — первый свободный адрес подсети: исключая network-адрес,
// broadcast-адрес и уже занятые. Возвращает false при исчерпании.
func nextIP(prefix netip.Prefix, used map[string]bool) (string, bool) {
	bits := prefix.Bits()
	if bits > 30 {
		return "", false // /31–/32: адресов для клиента нет
	}
	baseAddr := prefix.Masked().Addr().As4()
	base := binary.BigEndian.Uint32(baseAddr[:])
	count := uint64(1) << uint(32-bits)
	limit := count
	if limit > maxIPScan {
		limit = maxIPScan
	}
	for i := uint64(1); i+1 < limit; i++ { // count-1: broadcast не используем
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], base+uint32(i))
		addr := netip.AddrFrom4(b)
		if used[addr.String()] {
			continue
		}
		return addr.String(), true
	}
	return "", false
}

// ---------- валидация ----------

func validName(v string) (string, error) {
	name := strings.TrimSpace(v)
	if name == "" || utf8.RuneCountInString(name) > nameMaxRunes {
		return "", ErrInvalidName
	}
	if hasForbiddenRune(name, false) {
		return "", ErrInvalidName
	}
	return name, nil
}

func validNotes(v string) (string, error) {
	notes := strings.TrimSpace(v)
	if notes == "" {
		return "", nil
	}
	if utf8.RuneCountInString(notes) > notesMaxRunes || hasForbiddenRune(notes, true) {
		return "", ErrInvalidNotes
	}
	return notes, nil
}

// hasForbiddenRune — управляющие символы запрещены; с allowNL=true допускаются
// переводы строки и табуляции (многострочные заметки).
func hasForbiddenRune(v string, allowNL bool) bool {
	for _, r := range v {
		if r == utf8.RuneError {
			return true // битый UTF-8
		}
		if r < 0x20 || r == 0x7f {
			if allowNL && (r == '\n' || r == '\t') {
				continue
			}
			return true
		}
		if r == unicode.ReplacementChar {
			return true
		}
	}
	return false
}

// validID — 16 hex-символов (см. newID): защита путей/ключей от произвольного ввода.
func validID(id string) error {
	if len(id) != idHexLen {
		return ErrInvalidID
	}
	if _, err := hex.DecodeString(id); err != nil {
		return ErrInvalidID
	}
	return nil
}

func newID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// normalizeIDs — дедупликация + сортировка (детерминизм массовых операций).
func normalizeIDs(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
