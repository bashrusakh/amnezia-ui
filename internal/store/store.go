// Package store — постоянное хранилище панели на bbolt (ТЗ §8): без отдельного
// DB-контейера, локальный файл в Docker volume.
//
// Файл: /opt/amnezia/awg/panel/panel.db — подкаталог существующего volume
// amnezia-ui-state:/opt/amnezia/awg; каталог 0700, файл 0600.
//
// Секреты: серверный приватный ключ, PSK и HeaderProtectionKey в store НЕ
// хранятся — они живут в /opt/amnezia/awg/*.key и awg0.conf, дублировать их
// нельзя (ТЗ §8, §7.5). Приватные ключи клиентов здесь допустимы: в
// runtime-состоянии интерфейса их нет. Bootstrap token хранится только как
// SHA-256, пароли — только как PHC-подобный хеш (argon2id).
//
// Карта атомарности (план Этапа 2, п.3):
//
//	A1 CompleteBootstrap — admin + инвалидация токена + событие: одна tx;
//	A2 CreateClient      — clients + ip_alloc + событие: одна tx;
//	A3+A4 ApplyTick      — батч счётчиков + порог quota: одна tx;
//	A5 AppendEvent       — append + prune retention: одна tx;
//	A6 migrate           — каждая миграция в своей tx вместе с bump версии;
//	A7                   — инвариант применения к awg0, см. Store.
package store

import (
	"errors"
	"time"
)

// Имена bucket'ов. Создаются все, включая будущие — пустыми (migrateInitial).
const (
	BucketMeta      = "meta"      // schema_version, created_at, panel_version
	BucketAdmin     = "admin"     // key "primary"
	BucketBootstrap = "bootstrap" // key "current" — только SHA-256 токена
	BucketClients   = "clients"   // key client_id
	BucketIPAlloc   = "ip_alloc"  // key vpn_ip → client_id
	BucketQuota     = "quota"     // key client_id
	BucketLimits    = "limits"    // key client_id
	BucketCounters  = "counters"  // key client_id
	BucketEvents    = "events"    // key ts_be64|seq
	BucketMetrics   = "metrics"   // key ts_be64
	BucketSettings  = "settings"  // key=value, расширяемый
)

// Значения-ключи внутри bucket'ов meta/admin/bootstrap.
const (
	KeyAdminPrimary     = "primary"
	KeyBootstrapCurrent = "current"

	metaSchemaVersion = "schema_version"
	metaCreatedAt     = "created_at"
	metaPanelVersion  = "panel_version"
)

// DBFileName — каноническое имя файла базы внутри каталога данных панели
// (см. config.DefaultDataDir).
const DBFileName = "panel.db"

// Типы событий и уровни серьёзности (bucket events).
const (
	EventBootstrapCompleted = "bootstrap_completed"
	EventClientCreated      = "client_created"
	EventClientDeleted      = "client_deleted"
	EventQuotaWarned        = "quota_warned"
	// EventQuotaExceeded — исчерпание quota с автоотключением клиента (§6.2,
	// A4). Этап 5 переименовал тип (был quota_auto_disabled): событие называет
	// факт (лимит исчерпан), отключение — следствие в Detail.
	EventQuotaExceeded = "quota_exceeded"
	// EventQuotaReset — сброс периодической квоты по своей временной логике
	// (§6.2/§6.4, Detail — имя периода: daily|monthly).
	EventQuotaReset = "quota_reset"
	// EventClientRestored — ручное восстановление доступа после исчерпания
	// quota (§6.2, Detail — использовано/лимит байт).
	EventClientRestored = "client_restored"
	// EventLimitsChanged — изменение лимитов скорости клиента (§6.1,
	// Detail — down/up Мбит/с).
	EventLimitsChanged = "limits_changed"
	// События применения/восстановления tc-цепочки (§6.4, Этап 5): Detail —
	// языко-нейтральные параметры (имя операции либо число клиентов).
	EventTCApplyFailed   = "tc_apply_failed"
	EventTCRestored      = "tc_restored"
	EventTCRestoreFailed = "tc_restore_failed"

	// Этап 3 (пакет 3.1): изменения клиента и рассинхронизация конфиг/хранилище
	// (ТЗ §4, §10, §3.4). Для каждого типа ОБЯЗАТЕЛЬНО ключ event.<Type> в
	// обоих каталогах i18n — проверяет тест связки (AllEventTypes ниже).
	// Этап 4 (пакет 4.1): настройки сервера, регенерация HeaderProtectionKey,
	// контролируемый перезапуск интерфейса и сбой их применения (ТЗ §5, §10).
	EventServerSettingsApplied = "server_settings_applied" // применены настройки (Detail — изменённые параметры)
	EventHPKRegenerated        = "hpk_regenerated"         // новый HeaderProtectionKey (Detail — клиентов к перевыдаче)
	// EventHPKRegeneratedCountUnknown — ключ перевыпущен, но подсчёт клиентов
	// недоступен: Detail = «—», числового факта журнал не утверждает (§3.4).
	EventHPKRegeneratedCountUnknown = "hpk_regenerated_count_unknown"
	EventInterfaceRestarted         = "interface_restarted" // контролируемый перезапуск awg0 (Detail — параметры перезапуска)
	EventServerApplyFailed          = "server_apply_failed" // сбой применения настроек (Detail — операция)
	// EventServerInitialized — первичная инициализация сервера кнопкой в UI
	// завершена поднятием интерфейса (Detail — ListenPort конфига).
	EventServerInitialized = "server_initialized"

	// Этап 6 (пакет 6.1c): восстановление из резервной копии (ТЗ §11).
	// EventBackupRestored — Restore завершён успешно (Detail — языко-нейтральный
	// параметр: число клиентов восстановленного состояния).
	EventBackupRestored = "backup_restored"
	// EventBackupApplyFailed — данные восстановлены, но применение конфигурации
	// awg0 (down/up) не удалось: частичность ограничена применением, повторный
	// запуск идемпотентен (Detail — шаг операции).
	EventBackupApplyFailed = "backup_apply_failed"

	EventClientUpdated     = "client_updated"
	EventClientEnabled     = "client_enabled"
	EventClientDisabled    = "client_disabled"
	EventPeerOrphan        = "peer_orphan"         // [Peer] в конфиге без записи панели
	EventPeerMissing       = "peer_missing"        // enabled-запись без [Peer] в конфиге
	EventPeerRuntimeDrift  = "peer_runtime_drift"  // peer в интерфейсе, но не в конфиге
	EventPeerNotApplied    = "peer_not_applied"    // [Peer] в конфиге, но нет в интерфейсе
	EventConfigApplyFailed = "config_apply_failed" // сбой применения конфигурации (ТЗ §10)

	SeverityInfo    = "info"
	SeverityWarning = "warning"
	SeverityError   = "error"
)

// AllEventTypes — полный перечень типов событий: по нему тест связки проверяет
// наличие ключа event.<Type> в каталогах ru/en (контракт §7, ТЗ §9.3).
var AllEventTypes = []string{
	EventBootstrapCompleted,
	EventClientCreated,
	EventClientDeleted,
	EventQuotaWarned,
	EventQuotaExceeded,
	EventQuotaReset,
	EventClientRestored,
	EventLimitsChanged,
	EventTCApplyFailed,
	EventTCRestored,
	EventTCRestoreFailed,
	EventClientUpdated,
	EventClientEnabled,
	EventClientDisabled,
	EventPeerOrphan,
	EventPeerMissing,
	EventPeerRuntimeDrift,
	EventPeerNotApplied,
	EventConfigApplyFailed,
	EventServerSettingsApplied,
	EventHPKRegenerated,
	EventHPKRegeneratedCountUnknown,
	EventInterfaceRestarted,
	EventServerApplyFailed,
	EventServerInitialized,
	EventBackupRestored,
	EventBackupApplyFailed,
}

// Ключи bucket settings, относящиеся к настройкам сервера (Этап 4).
//
// Отсутствие ключа = «настройка не задавана панелью» → начальное значение из
// окружения (SERVER_ENDPOINT) либо дефолт официального клиента (DNS). Пустое
// значение = настройка явно очищена (например, экспорт недоступен).
const (
	// KeyServerEndpoint — публичный адрес VPN-сервера "host[:port]".
	KeyServerEndpoint = "server.endpoint"
	// KeyServerDNS — DNS клиентских конфигов: "ip1, ip2" (до двух адресов);
	// в awg0.conf его НЕТ — хранится панелью и уходит только в экспорт (§11.3).
	KeyServerDNS = "server.dns"
)

// Ключи settings мониторинга (Этап 5, §10 «история … с настройкой политики
// очистки»): часы хранения и предел количества точек/записей. Отсутствие
// ключа = дефолт (store.EventRetention / MaxEvents / MetricsRetention /
// MaxMetrics); prune читает их в СВОЕЙ же транзакции — политика применяется
// атомарно с append (A5).
const (
	// KeyMetricsRetentionHours — срок хранения точек истории скорости.
	KeyMetricsRetentionHours = "metrics.retention_hours"
	// KeyMetricsMaxPoints — предельное число точек истории.
	KeyMetricsMaxPoints = "metrics.max_points"
	// KeyEventsRetentionHours — срок хранения журнала событий.
	KeyEventsRetentionHours = "events.retention_hours"
	// KeyEventsMaxItems — предельное число записей журнала.
	KeyEventsMaxItems = "events.max_items"
)

// Периоды quota (bucket quota, поле period).
const (
	QuotaPeriodDaily   = "daily"
	QuotaPeriodMonthly = "monthly"
	QuotaPeriodNone    = "none"
)

// MaxRateMbps — верхняя граница лимита скорости клиента, Мбит/с (§6.1).
// Единый источник значения: ValidateSnapshot проверяет запись limits на
// границу, домен traffic валидирует форму ввода тем же числом (алиас
// traffic.MaxRateMbps) — зеркальное размещение вызвано запретом цикла
// импортов (traffic → store).
const MaxRateMbps = 10000

// Ошибки-сентинелы.
var (
	ErrBootstrapMissing = errors.New("store: bootstrap token not found")
	ErrBootstrapUsed    = errors.New("store: bootstrap token already used")
	ErrAdminExists      = errors.New("store: admin already exists")
	ErrAdminMissing     = errors.New("store: admin not found")
	ErrClientExists     = errors.New("store: client already exists")
	ErrClientNotFound   = errors.New("store: client not found")
	ErrIPInUse          = errors.New("store: vpn ip already allocated")
	ErrPublicKeyInUse   = errors.New("store: public key already in use")
	ErrImmutableField   = errors.New("store: immutable client field")
	ErrSchemaTooNew     = errors.New("store: schema newer than build; downgrade unsupported")
	ErrInvalidArgument  = errors.New("store: invalid argument")
	// ErrRead — сбой чтения store (environment-класс Этапа 6, принятое решение
	// Этапа 4): известный операционный отказ окружения вместо голого 500.
	// Детали причины — в лог, сообщение UI — переводимое (err.store_read).
	ErrRead = errors.New("store: read failed")
)

// Store — интерфейс постоянного хранилища панели.
//
// Дисциплина транзакций, инвариант A7: ни одна транзакция store НЕ должна
// пересекаться с внешним исполнением команд (exec.Command: awg, awg-quick, tc).
// Протокол изменения конфигурации awg0:
//
//  1. атомарная запись awg0.conf (tmp + rename, 0600);
//  2. awg syncconf awg0 <(awg-quick strip awg0.conf);
//  3. commit store — одна транзакция.
//
// Сбой между шагами разрешается реконсиляцией состояния при рестарте/старте,
// а не удержанием открытой транзакции. Store не выполняет внешних команд сам.
type Store interface {
	// Meta возвращает метаданные базы (версия схемы, дата создания, версия панели).
	Meta() (Meta, error)
	Close() error

	// A1: admin (key primary) + used_at токена + событие — одна транзакция.
	// Ровно одно из двух параллельных завершений побеждает: второе получает
	// ErrBootstrapUsed. CreatedAt/PasswordUpdatedAt берутся из now.
	CompleteBootstrap(username, passwordHash string, now time.Time) error
	// PutBootstrapToken выпускает/заменяет действующий токен (только hex
	// SHA-256 — сам токен в store не попадает). Отказ после использования:
	// повторный выпуск не должен незаметно вернуть bootstrap-вход.
	PutBootstrapToken(tokenSHA256 string, now time.Time) error
	GetBootstrapToken() (BootstrapToken, bool, error)

	GetAdmin() (Admin, bool, error)
	// UpdateAdminPassword меняет логин/хеш существующего администратора.
	UpdateAdminPassword(username, passwordHash string, now time.Time) error

	// A2: clients + ip_alloc + событие — одна транзакция; конфликты ключей
	// (id, vpn_ip, public_key) отклоняются до записи.
	CreateClient(c Client, now time.Time) error
	GetClient(id string) (Client, bool, error)
	// ListClients — по возрастанию client_id (сортировка UI — на стороне UI).
	ListClients() ([]Client, error)
	// UpdateClient применяет mut к записи; id, vpn_ip и public_key неизменяемы
	// (десинхрон с ip_alloc/AWG запрещён), UpdatedAt выставляется store.
	// events (необязательно) записываются ОДНОЙ транзакцией с обновлением —
	// состояние и журнал не расходятся при сбое (A5).
	UpdateClient(id string, mut func(*Client) error, now time.Time, events ...Event) error
	// DeleteClient удаляет запись, ip_alloc, quota, limits, counters и пишет
	// событие — одна транзакция; отсутствие записи — ErrClientNotFound.
	DeleteClient(id string, now time.Time) error

	GetQuota(clientID string) (Quota, bool, error)
	PutQuota(q Quota) error
	// UpdateQuota — read-modify-write квоты ОДНОЙ транзакцией: mut получает
	// текущую запись (existed=false → нулевую) и решает, писать ли результат
	// в той же tx. Единственный путь мутации квоты вне ApplyTick (F4):
	// параллельный тик не может потерять дельту/флаги между чтением и записью.
	// Клиент не существует в той же tx → ErrClientNotFound (S6-2: сироты
	// quota не появляются).
	UpdateQuota(clientID string, mut func(q *Quota, existed bool) (write bool, err error)) error
	GetLimits(clientID string) (Limits, bool, error)
	// PutLimits — запись только для существующего клиента, проверка в той же
	// tx; отсутствие — ErrClientNotFound (S6-2: сироты limits невозможны).
	PutLimits(l Limits) error
	// ListLimits — все записи лимитов по возрастанию client_id: единственный
	// источник ожидаемого состояния tc-цепочки (восстановление/сверка, Этап 5).
	ListLimits() ([]Limits, error)
	GetCounters(clientID string) (Counters, bool, error)

	// A3+A4: батч счётчиков и оценка quota в одной транзакции: абсолютные
	// снапшоты пишутся в counters, дельты накапливаются в quota.used_*,
	// used ≥ limit ⇒ auto_disabled (+ событие), used ≥ 80% ⇒ warned.
	// RXDelta/TXDelta считает вызывающий: счётчики AWG могут уменьшиться при
	// рестарте интерфейса (ТЗ §16.4), хранится и то, и другое раздельно.
	// Фактическое отключение peer — после commit, по протоколу A7.
	// Этап 5: в той же транзакции выполняется ротация периодической квоты
	// (daily/monthly — собственная временная логика, §6.4): сброс used,
	// снятие warned/restored, событие quota_reset; auto_disabled при сбросе
	// СОХРАНЯЕТСЯ — доступ восстанавливается только вручную (§6.2). Ротация
	// оценивается по ВСЕМ записям quota, а не только по updates: сброс по
	// окончании периода безусловный по времени и не зависит от наличия
	// peer/счётчиков; дельты начисляются только опрошенным.
	// Updates для клиентов, удалённых к моменту коммита, в tx ПРОПУСКАЮТСЯ
	// (дельты только для живых — сироты counters не появляются, S6-2).
	ApplyTick(updates []CounterUpdate, now time.Time) (TickResult, error)

	// A5: событие + prune по возрасту и объёму — одна транзакция;
	// ev.Ts перезаписывается now (единые часы store).
	AppendEvent(ev Event, now time.Time) error
	ListEvents(limit int) ([]Event, error) // новые первыми; limit ≤ 0 — все

	AppendMetric(m Metric) error // + prune retention, одна транзакция
	ListMetrics(since time.Time) ([]Metric, error)

	GetSetting(key string) (string, bool, error)
	PutSetting(key, value string) error
	// PutSettings — батч настроек ОДНОЙ транзакцией (инвариант A7): отказ
	// любого ключа откатывает батч целиком; пустой батч — no-op.
	PutSettings(writes map[string]string) error

	// Snapshot — горячая копия данных панели для резервной копии (ТЗ §11):
	// ОДНА read-транзакция; bootstrap (активный токен — не в backup, решение
	// Этапа 1) и metrics (история скорости, §10) не включаются. Сбой чтения —
	// ErrRead в цепочке.
	Snapshot() (Snapshot, error)
	// Replace — атомарная замена состояния восстановленным снапшотом (§11):
	// каждая tx-замена всех bucket'ов — ОДНА транзакция, затем миграции вперёд
	// (A6, отдельные tx). Внешних команд нет (A7); вызывающая сторона применяет
	// конфигурацию awg0 только ПОСЛЕ успешного возврата.
	Replace(snap Snapshot) error
}

// Meta — содержимое bucket meta. JSON-теги нужны снапшоту backup (§11);
// раньше Meta в JSON не маршализовалась, поведение не меняется.
type Meta struct {
	SchemaVersion uint64    `json:"schema_version"`
	CreatedAt     time.Time `json:"created_at"`
	PanelVersion  string    `json:"panel_version"`
}

// Admin — учётная запись администратора (bucket admin, key "primary").
// PasswordHash — PHC-подобная строка argon2id; алгоритм хеширования — пакет 2.3.
type Admin struct {
	Username          string    `json:"username"`
	PasswordHash      string    `json:"password_hash"`
	CreatedAt         time.Time `json:"created_at"`
	PasswordUpdatedAt time.Time `json:"password_updated_at"`
}

// BootstrapToken — запись bucket bootstrap (key "current"); хранится только
// SHA-256, сам токен живёт вне store (логи/CLI, ТЗ §7.1).
type BootstrapToken struct {
	TokenSHA256 string     `json:"token_sha256"`
	CreatedAt   time.Time  `json:"created_at"`
	UsedAt      *time.Time `json:"used_at,omitempty"`
}

// Client — метаданные клиента (bucket clients, key = ID).
type Client struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Notes      string    `json:"notes"`
	VPNIP      string    `json:"vpn_ip"`
	PublicKey  string    `json:"public_key"`
	PrivateKey string    `json:"private_key"`
	Enabled    bool      `json:"enabled"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Quota — настройки и накопление объёма (bucket quota, key = ClientID).
//
// Учётная база (решение владельца, ТЗ §6.3): used = UsedRX + UsedTX —
// суммарный объём переданных данных (rx сервера = Upload клиента, tx =
// Download клиента — семантика измерена 24.11.2026). Учитываемые байты —
// внутренний IP-пакет плюс 32–44 байта на пакет (bulk-TCP ≈ +6.14 % к байтам
// приложения): квота считает их, внешние 28 байт/пакет не входят.
//
// Политика сброса периодов (§6.2/§6.4): PeriodStart + Period сверяются с now
// ВНУТРИ транзакции ApplyTick — сброс счётчиков автоматический, а доступ
// (AutoDisabled) восстанавливается только вручную (Restored — явное
// вмешательство администратора, гасит повторное автоотключение до конца
// периода).
type Quota struct {
	ClientID     string    `json:"-"`
	LimitBytes   uint64    `json:"limit_bytes"`
	Period       string    `json:"period"` // daily | monthly | none
	PeriodStart  time.Time `json:"period_start"`
	UsedRX       uint64    `json:"used_rx"`
	UsedTX       uint64    `json:"used_tx"`
	Warned       bool      `json:"warned"`
	AutoDisabled bool      `json:"auto_disabled"`
	// Restored — доступ восстановлен вручную при исчерпании: до конца периода
	// автоотключение не срабатывает повторно; счётчики при этом НЕ трогаются.
	Restored bool `json:"restored"`
}

// Used — использованный объём периода (учётная база квоты, §6.3).
func (q Quota) Used() uint64 { return q.UsedRX + q.UsedTX }

// Limits — ограничения скорости (bucket limits, key = ClientID), Mbps.
// 0/пусто = без ограничения соответствующего направления (§6.1); направления
// независимы (§6, критерий 15.8). Применение — tc-цепочка (Этап 5).
//
// ClassID — minor HTB-класса (1..0xFFE), назначается один раз при первом
// лимите и хранится: класс/фильтр в ядре адресуются им, поэтому номер должен
// быть стабилен между операциями и рестартами (0 — ещё не назначен).
type Limits struct {
	ClientID string `json:"-"`
	DownMbps int    `json:"down_mbps"`
	UpMbps   int    `json:"up_mbps"`
	Enabled  bool   `json:"enabled"` // задан хотя бы один лимит
	ClassID  uint32 `json:"class_id,omitempty"`
}

// Counters — последний снапшот счётчиков peer (bucket counters, key = ClientID).
type Counters struct {
	ClientID  string    `json:"-"`
	RXBytes   uint64    `json:"rx_bytes"`
	TXBytes   uint64    `json:"tx_bytes"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Event — запись журнала событий (bucket events).
type Event struct {
	Ts       time.Time `json:"ts"`
	Type     string    `json:"type"`
	Severity string    `json:"severity"` // info | warning | error
	ClientID string    `json:"client_id,omitempty"`
	// Detail — только нейтральные параметры события (имя/IP, байты); полное
	// человекочитаемое предложение собирает вызывающая сторона через i18n
	// по полю Type (контракт §7, EventItem.Message).
	Detail string `json:"detail,omitempty"`
}

// Metric — точка истории скорости сервера (bucket metrics); поля расширяемы.
type Metric struct {
	Ts    time.Time `json:"ts"`
	RxBps uint64    `json:"rx_bps"`
	TxBps uint64    `json:"tx_bps"`
}

// CounterUpdate — элемент батча ApplyTick: абсолютный снапшот и дельта с
// прошлого тика в байтах.
type CounterUpdate struct {
	ClientID string
	RXBytes  uint64
	TXBytes  uint64
	RXDelta  uint64
	TXDelta  uint64
}

// TickResult — какие клиенты пересекли пороги в этом тике (для событий/действий
// вызывающего по протоколу A7).
type TickResult struct {
	Warned       []string // used ≥ warn-порога, флаг перешёл false → true
	AutoDisabled []string // used ≥ limit && !restored — СОСТОЯНИЕ блокировки
	// каждого тика (не переход): тик повторяет фактическое отключение,
	// пока оно не пройдёт (retry, F1)
	// Reset — периоды, сброшенные в этом тике (daily/monthly, §6.4).
	Reset []string
}
