package web

import (
	"strings"
	"time"

	"amnezia-ui/internal/i18n"
)

// Имена страниц (= ключи навигации и аргументы NewBase/Render).
const (
	PageSetup      = "setup"
	PageLogin      = "login"
	PageDashboard  = "dashboard"
	PageClients    = "clients"
	PageServer     = "server"
	PageMonitoring = "monitoring"
	PageSettings   = "settings"
	PageError      = "error"
)

// Значения cookie темы и её валидация (дефолт — system, ТЗ §9.3).
const (
	ThemeLight  = "light"
	ThemeDark   = "dark"
	ThemeSystem = "system"
)

// NormalizeTheme приводит cookie-значение темы к допустимому; неизвестное → system.
func NormalizeTheme(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case ThemeLight:
		return ThemeLight
	case ThemeDark:
		return ThemeDark
	default:
		return ThemeSystem
	}
}

// Base — общая часть данных всех страниц (контракт пакета 2.3).
// Заполняется через NewBase; Username и Flashes заполняет вызывающая сторона.
type Base struct {
	Page     string // активный пункт навигации: одна из констант Page*
	Title    string // перевод заголовка страницы (для <title>), из NewBase
	Lang     string // "ru" | "en" — <html lang>
	Theme    string // "light" | "dark" | "system" — data-theme (из cookie)
	Username string // логин администратора; пусто на setup/login
	Minimal  bool   // auth-страницы: без боковой навигации (из NewBase)
	Flashes  []Flash
}

// NewBase собирает Base для страницы: язык нормализуется, тема валидируется,
// заголовок переводится из таблицы pageTitles.
func NewBase(page, lang, theme string) Base {
	lang = i18n.Normalize(lang)
	return Base{
		Page:    page,
		Title:   i18n.T(lang, pageTitles[page]),
		Lang:    lang,
		Theme:   NormalizeTheme(theme),
		Minimal: page == PageSetup || page == PageLogin || page == PageError,
	}
}

// Flash — flash-сообщение после POST-перехода; Message уже переведён вызывающей
// стороной (i18n.T). Level: success | error | warning | info.
type Flash struct {
	Level   string
	Message string
}

// SetupData — страница /setup (первичная настройка администратора).
// Ошибки полей: token, username, password, confirm, "_form".
type SetupData struct {
	Base
	RestoreWarnings bool
	ApplyFailed     bool
	Token           string // сохранённое значение токена (пароли не сохраняются)
	Username        string
	Errors          map[string]string
}

// LoginData — страница /login.
// Ошибки полей: username, password, "_form".
type LoginData struct {
	Base
	Username      string
	ShowSetupHint bool // bootstrap ещё не завершён → подсказка о /setup
	// Restored — статичная подсказка после успешного восстановления из бэкапа:
	// 303 → /login?restored=1 (маркер без секретов; flash невозможен — все
	// сессии, включая текущую, погашены; контракт §15).
	Restored bool
	// ApplyFailed — частичный отказ: данные восстановлены, но конфигурация
	// awg0 не применилась (303 → /login?restored=1&apply_failed=1; событие
	// backup_apply_failed; контракт §15).
	ApplyFailed     bool
	RestoreWarnings bool
	Errors          map[string]string
}

// ServerState — каркас фактов сервера/AWG для Dashboard (ТЗ §9.1);
// источник истины — заполняет пакет 2.3 (awg probe + store).
type ServerState struct {
	InterfaceUp    bool          // фактически поднят awg0
	InterfaceKnown bool          // probe подтвердил наличие или отсутствие; false — unknown
	Version        string        // версия AWG; пусто → «—»
	Uptime         time.Duration // uptime интерфейса/контейнера; 0 → «—»
	Endpoint       string        // действующий публичный endpoint "host[:port]"; пусто → «—»
	Port           string        // UDP-порт; пусто → «—»
	Interface      string        // имя интерфейса, напр. "awg0"; пусто → «—»
}

// TrafficStats — суммарная статистика сервера; скорость в битах/с.
// Направления подписаны с точки зрения интерфейса: RX = приём (= Upload
// клиентов), tx = Download (измеренная семантика 24.11.2026).
//
// CountersOK=false — счётчики не опрашивались: нули НЕ утверждают факту
// (отсутствие опроса ≠ отсутствие трафика, §3.4), шаблон рендерит «—».
type TrafficStats struct {
	RXBytes       uint64
	TXBytes       uint64
	RxBps         uint64
	TxBps         uint64
	CountersOK    bool
	TotalsKnown   bool
	RateAvailable bool
	RateAt        time.Time
	// At — время последнего успешного опроса счётчиков (traffic.Rates().At);
	// ноль — опроса ещё не было, ненулевое при CountersOK=false — устаревший снимок.
	At time.Time
}

// NetworkStats — данные карточки сети Dashboard: текущее состояние и флаги
// достоверности те же, что у полосы статуса (встроенный TrafficStats), плюс
// серверная история скорости за последние 5 минут. Карточка обязана показывать
// текущее значение только при RateAvailable=true; история остаётся историей.
type NetworkStats struct {
	TrafficStats
	History NetworkHistory
}

// NetworkHistory — две серии (RX/TX) последних сохранённых точек истории
// скорости. Высоты столбцов нормированы к общему пику обоих направлений;
// Average/Peak — бит/с по доступным точкам истории.
type NetworkHistory struct {
	HistoryMeta
	AverageRxBps uint64
	PeakRxBps    uint64
	AverageTxBps uint64
	PeakTxBps    uint64
	RxBuckets    []ChartBucket // 50, старые → новые
	TxBuckets    []ChartBucket
}

// ClientCounts — счётчики клиентов Dashboard.
type ClientCounts struct {
	Total  int
	Active int // включённые клиенты (store.Enabled), это не «online»
	// Online — свежий handshake по clients.List; при RuntimeOK=false всегда 0.
	Online int
	// RuntimeOK — опрос awg был доступен; false → Online неизвестен, не «0 online».
	RuntimeOK bool
}

// EventItem — строка журнала событий; Message уже переведён вызывающей стороной.
type EventItem struct {
	// ID — стабильная DOM-идентичность события (не позиции в списке): строка
	// журнала и её action-ссылка получают id/ID-action, чтобы HTMX-опрос
	// возвращал фокус тому же событию, а не соседнему после вставки/удаления.
	ID          string
	Ts          time.Time
	Severity    string // info | warning | error
	Message     string
	ActionHref  string
	ActionLabel string
}

// ChartBucket — один столбец серверной мини-диаграммы (без JS). Height —
// presentation-only высота 0–100; Available=false — в этом слое истории нет
// измеренной точки (отсутствие данных, не измеренный ноль).
type ChartBucket struct {
	Available bool
	Height    int
}

// HistoryMeta — метаданные окна истории сети для честной подписи UI.
// Points — число включённых сохранённых измерений скорости; LastAt — самая
// новая точка.
type HistoryMeta struct {
	Points int
	LastAt time.Time
}

// SystemStats — системные метрики хоста/VM для Dashboard.
// Каждая метрика несёт Available: false — текущее значение неизвестно (UI
// рендерит «—»), а нули не выдаются за факту. История — 50 бакетов для карточек
// CPU и RAM: CPU нормируется к наблюдаемому пику с небольшим запасом, RAM — к
// 0–100 % ёмкости. LastAt карточки — самая новая точка истории, где метрика
// была доступна (ноль — доступных точек нет). Disk — только текущая строка
// заголовка секции, без графика; Average*/Peak* считаются только по доступным
// точкам истории.
type SystemStats struct {
	CPU  CPUStats
	RAM  RAMStats
	Disk DiskStats
}

// CPUStats — загрузка CPU за окно фонового сэмплера (реальная дельта, не
// мгновенный снимок). Percent ограничен 0–100.
type CPUStats struct {
	Available bool
	Percent   int
	Cores     int // число CPU в /proc/stat; 0 → «—»

	AveragePercent int // среднее по доступным точкам истории, %
	PeakPercent    int // пик по доступным точкам истории, %
	HistoryPoints  int // доступных точек, вошедших в Average/Peak
	// LastAt — время самой новой доступной точки истории (ноль — таких нет).
	LastAt  time.Time
	Buckets []ChartBucket
}

// RAMStats — память хоста: UsedBytes = TotalBytes − MemAvailable
// (fallback при старом ядре — MemFree + Buffers + Cached).
// Percent ограничен 0–100.
type RAMStats struct {
	Available  bool
	UsedBytes  uint64
	TotalBytes uint64
	Percent    int

	AverageBytes  uint64 // среднее по доступным точкам истории
	PeakBytes     uint64 // пик по доступным точкам истории
	HistoryPoints int
	// LastAt — время самой новой доступной точки истории (ноль — таких нет).
	LastAt  time.Time
	Buckets []ChartBucket
}

// DiskStats — занятость файловой системы, содержащей каталог состояния AWG
// (host volume, не overlay контейнера). Percent ограничен 0–100. Disk — строка
// в заголовке секции (текущее значение + meter), без истории/графика.
type DiskStats struct {
	Available  bool
	UsedBytes  uint64
	TotalBytes uint64
	Percent    int
}

// DashboardData — страница /dashboard и фрагмент dashboard-status.
type DashboardData struct {
	Base
	Server  ServerState
	Traffic TrafficStats
	Network NetworkStats // карточка сети: те же текущие факты + история
	Clients ClientCounts
	Events  []EventItem // новые первыми, максимум ~10
	System  SystemStats
}

// ClientRow — строка списка клиентов (/clients, Этап 3).
//
// Статусы — read-only из `awg show` (§3.4): из store не выводится ничего, кроме
// принадлежности записи. RXBytes/TXBytes — точные счётчики
// `awg show <iface> transfer`: RX = received (получено интерфейсом awg0),
// TX = sent — подпись интерфейсная, без перекраивания; Upload/Download ниже —
// та же пара с подписью с точки зрения клиента (измерено 24.11.2026:
// rx = Upload клиента, tx = Download клиента).
type ClientRow struct {
	ID        string
	Name      string
	Notes     string
	VPNIP     string
	Enabled   bool
	CreatedAt time.Time

	PeerPresent   bool          // peer найден в `awg show` (при RuntimeOK)
	Online        bool          // свежесть handshake ≤ порога (§4.2)
	LastHandshake time.Duration // 0 → «—» (рукопожатий не было)
	HandshakeOK   bool          // строка handshake была и распарсилась
	Endpoint      string
	AllowedIPs    string
	RXBytes       uint64
	TXBytes       uint64
	CountersOK    bool

	// DownMbps/UpMbps — заданные лимиты скорости (0 = без лимита, §6.1);
	// Quota — состояние квоты (§6.2; Configured=false — квота не задана).
	DownMbps int
	UpMbps   int
	Quota    QuotaInfo
	// UploadBytes/DownloadBytes — те же счётчики с клиентской подписью
	// (Upload = rx сервера, Download = tx сервера) — для честных колонок
	// «Upload/Download» без инверсии.
	UploadBytes   uint64
	DownloadBytes uint64
}

// QuotaInfo — состояние квоты клиента (§6.2) для колонки и бейджа.
//
// UsedBytes — учётная база квоты (used = rx + tx); RemainingBytes обнуляется при
// исчерпании (без переполнения); Percent может превышать 100 (шаблон
// ограничивает полосу). Warned — порог QuotaWarnPercent (80 %) достигнут, warn
// пишется не чаще раза за период (0 предупреждений при прыжке через лимит за
// один тик — остаётся только quota_exceeded); AutoDisabled — автоотключён по квоте;
// Restored — доступ восстановлен вручную (повторное отключение подавлено до
// конца периода, счётчики не сбрасывались).
type QuotaInfo struct {
	Configured     bool
	LimitBytes     uint64
	UsedBytes      uint64
	RemainingBytes uint64
	Percent        int
	Period         string // daily | monthly | none
	Warned         bool
	AutoDisabled   bool
	Restored       bool
}

// MetaForm — состояние формы метаданных строки (/clients) после неудачного
// POST: ID — клиент, чья форма является источником ошибки; Name/Notes —
// введённые значения (echo, чтобы ввод не терялся, ТЗ §9.3); Errors — ключи
// полей ЭТОЙ формы (контракт §5/§11). Пустой ID — состояние не задано.
type MetaForm struct {
	ID     string
	Name   string
	Notes  string
	Errors map[string]string
}

// ClientsData — страница /clients (данные; HTML-шаблон и подписи колонок —
// зона пакета 3.2, контракт, раздел Clients).
//
// RuntimeOK=false — опрос awg недоступен: статусы пустые, Online=false
// (отсутствие опроса ≠ отсутствию подключений, §3.4).
// Errors — ключи полей формы СОЗДАНИЯ: name, notes, "_form" (контракт §5);
// ошибки формы метаданных — отдельно, в Meta (каждая форма получает свои).
// Name/Notes — echo введённых значений формы создания после неудачного POST
// (ввод не теряется, ТЗ §9.3); при ошибке строки-действия пустые.
type ClientsData struct {
	Base
	Clients   []ClientRow
	RuntimeOK bool
	Name      string
	Notes     string
	Errors    map[string]string
	Meta      MetaForm
	// Limits/Quota — формы лимитов и квоты строки после неудачного POST
	// (echo введённых значений, своя карта Errors на каждую форму, §5).
	Limits LimitsForm
	Quota  QuotaForm
	// Search/Filter/Sort — контекст списка (поиск/фильтр/сортировка),
	// возвращённый мутацией (create/delete/bulk) или POST-ошибкой: контролы
	// рендерятся с этими значениями, JS применяет их к ростеру.
	Search string
	Filter string
	Sort   string
}

// LimitsForm — форма лимитов скорости строки /clients (§6.1, контракт §13).
// ID — клиент-источник (пусто — состояние не задано); DownMbps/UpMbps —
// введённые строки (echo); Errors — ключи полей ЭТОЙ формы.
type LimitsForm struct {
	ID       string
	DownMbps string
	UpMbps   string
	Errors   map[string]string
}

// QuotaForm — форма квоты строки /clients (§6.2, контракт §13).
type QuotaForm struct {
	ID      string
	LimitGB string
	Period  string
	Errors  map[string]string
}

// SettingsData — страница /settings.
// Ошибки полей: current_password, new_password, confirm_password, "_form".
//
// Monitoring — форма настроек мониторинга (§10: порог «online» и политика
// очистки истории/журнала); у неё СВОЯ карта Errors (контракт §5), поле
// Errors выше принадлежит форме смены пароля.
//
// Backup — блок backup/restore (контракт §15): ссылка скачивания и форма
// восстановления со СВОЕЙ картой ошибок (уровень формы, ключ "_form").
type SettingsData struct {
	Base
	PanelVersion string // версия панели; пусто → «—»
	AWGVersion   string // версия AWG; пусто → «—»
	Errors       map[string]string
	Monitoring   SettingsMonitoringForm
	Backup       BackupInfo
}

// BackupInfo — блок «Резервная копия» на /settings (контракт §15).
// DownloadPath — маршрут скачивания (GET /settings/backup, только чтение).
type BackupInfo struct {
	DownloadPath string
	Restore      RestoreForm
}

// RestoreForm — форма POST /settings/restore (контракт §15).
//
// Семантика Confirm: чекбокс с value="restore" (прецедент err.hpk_confirm);
// отправка БЕЗ подтверждения — валидационная ошибка формы ("_form"), никаких
// мутаций. Errors — карта ошибок ИМЕННО этой формы (§5): "_form" — сообщение
// над формой; значения уже переведены вызывающей стороной.
type RestoreForm struct {
	Errors map[string]string
}

// SettingsMonitoringForm — POST /settings/monitoring (контракт §14).
// Значения — строки формы (echo); действующие значения при GET — из settings
// с дефолтами store (clients.online_threshold_seconds=180,
// metrics.retention_hours=24, metrics.max_points=50000,
// events.retention_hours=720, events.max_items=5000).
type SettingsMonitoringForm struct {
	OnlineThresholdSeconds string
	MetricsRetentionHours  string
	MetricsMaxPoints       string
	EventsRetentionHours   string
	EventsMaxItems         string
	Errors                 map[string]string
}

// ServerBasicForm — форма основных параметров /server (ТЗ §5, контракт §12).
// Значения — действующие (echo ввода после неудачного POST сохраняется):
// Errors — ключи полей ЭТОЙ формы (контракт §5).
type ServerBasicForm struct {
	ListenPort string
	Address    string
	MTU        string
	DNS        string
	Endpoint   string
	Errors     map[string]string
}

// ServerAdvancedForm — форма Advanced AWG 3.x /server (ТЗ §5.1).
// HeaderProtectionKey в форме НЕТ: ключ регенерируется только явным
// действием (ServerHPKForm), ввод значения запрещён (§13).
// Errors — ключи полей ЭТОЙ формы; "_form" — сообщение над формой.
type ServerAdvancedForm struct {
	Jc, Jmin, Jmax         string
	S1, S2, S3, S4         string
	H1, H2, H3, H4         string
	I1, I2, I3, I4, I5     string
	ContentPaddingAddition string
	RekeyAfterTime         string
	RekeyTimeout           string
	RejectAfterTime        string
	KeepaliveTimeout       string
	MaxHandshakeAttempts   string
	RandomTrailers         string
	DisableCookies         string
	Errors                 map[string]string
}

// ServerInitForm — форма первичной инициализации /server (WP1, контракт
// для WP2): предзаполнение ListenPort из baked-дефолтов при отсутствии
// awg0.conf; Errors — ключи полей ЭТОЙ формы (listen_port, "_form").
type ServerInitForm struct {
	ListenPort string
	Errors     map[string]string
}

// ServerHPKForm — форма регенерации HeaderProtectionKey: подтверждение
// (Confirm = "regenerate") обязательно (контракт §12).
type ServerHPKForm struct {
	Confirm string
	Errors  map[string]string
}

// ServerData — страница /server (данные; HTML-шаблон — зона пакета 4.2,
// контракт §12).
//
// RestartRequired — применение/сохранение потребует (или потребовало, но не
// удалось) контролируемого перезапуска интерфейса: конфиг разошёлся с живым
// интерфейсом по Address/MTU либо в форме правятся эти параметры.
// RuntimeOK=false — опрос `ip` недоступен: RestartRequired при этом false
// (отсутствие опроса ≠ расхождение, §3.4).
// Config — секция [Interface] для просмотра с масками "(hidden)" у
// PrivateKey и HeaderProtectionKey (§13).
type ServerData struct {
	Base
	Basic           ServerBasicForm
	Advanced        ServerAdvancedForm
	HPK             ServerHPKForm
	Init            ServerInitForm
	Interface       ServerInterfaceForm
	RestartRequired bool
	RestartKnown    bool
	RuntimeOK       bool
	// InterfaceKnown/InterfacePresent: подтверждённое отсутствие интерфейса
	// отличается от недоступного опроса («нет опроса»).
	InterfaceKnown    bool
	InterfacePresent  bool
	ConfigOK          bool
	ExportEndpointSet bool
	AWGVersion        string
	Config            string
	HPKSet            bool
}

// ServerInterfaceForm — карточка «Состояние сервера»: факты интерфейса и
// ошибки действия stop/start (своя карта, контракт §5: "_form" — сообщение
// над действием). Name всегда известно; Address/Port пусты, когда факт не
// известен (нет конфига или успешного опроса) — шаблон их тогда не рендерит.
type ServerInterfaceForm struct {
	Name    string
	Address string
	Port    string
	Errors  map[string]string
}

// ErrorData — страница ошибки (404/500): в шаблон уходит только код; текст —
// ключи i18n по статусу, детали 500 не выводятся (ТЗ §13).
type ErrorData struct {
	Base
	Status            int // 404 | 500
	RestoreIncomplete bool
}

// ---------- Monitoring (Этап 5, §10; контракт §14) ----------

// MonitoringData — страница /monitoring; GET только читает (ТЗ §7.3),
// данные пригодны для polling (тот же набор фактов каждый раз, время — в
// GeneratedAt). HTML-шаблон и подписи — зона пакета 5.2.
type MonitoringData struct {
	Base
	// RuntimeOK=false — runtime-зависимые статусы неизвестны; Enabled остаётся
	// известным фактом из store (§3.4).
	RuntimeOK bool
	Interface MonitorInterface
	Server    TrafficStats
	Clients   []MonitorRow
	History   []MetricPoint
	// HistoryInterval — каденс семплирования истории (ось времени).
	HistoryInterval time.Duration
	// OnlineThreshold — действующий порог «online» (§4.2, настройка
	// clients.online_threshold_seconds).
	OnlineThreshold time.Duration
	// GeneratedAt — время сборки снимка (для polling-бейджа).
	GeneratedAt time.Time
}

// MonitorInterface — состояние AWG-интерфейса (§10): Known отделяет ошибку
// пробы от подтверждённого отсутствия (Known=true, Present=false).
type MonitorInterface struct {
	Known      bool
	Present    bool
	Name       string
	ListenPort string
	Peers      int
}

// MonitorRow — строка клиентов Monitoring. Upload/Download подписаны с точки
// зрения КЛИЕНТА (измеренная семантика 24.11.2026: rx сервера = Upload,
// tx = Download) — без инверсии; *Bps — скорость с прошлого тика учёта.
type MonitorRow struct {
	ID                 string
	Name               string
	VPNIP              string
	Enabled            bool
	PeerPresent        bool
	Online             bool
	HandshakeOK        bool
	LastHandshake      time.Duration
	UploadBytes        uint64
	DownloadBytes      uint64
	UploadBps          uint64
	DownloadBps        uint64
	CountersOK         bool
	RateAvailable      bool
	RuntimeUploadBps   uint64
	RuntimeDownloadBps uint64
}

// MetricPoint — точка короткой истории скорости сервера (bucket metrics).
// RxBps = приём (= Upload клиентов), TxBps = передача (= Download).
type MetricPoint struct {
	Ts    time.Time
	RxBps uint64
	TxBps uint64
}

// pageTitles — i18n-ключ заголовка каждой страницы.
var pageTitles = map[string]string{
	PageSetup:      "setup.title",
	PageLogin:      "login.title",
	PageDashboard:  "dashboard.title",
	PageClients:    "clients.title",
	PageServer:     "server.title",
	PageMonitoring: "monitoring.title",
	PageSettings:   "settings.title",
	PageError:      "error.page_title",
}
