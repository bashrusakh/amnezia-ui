// Package panel — HTTP-слой пакета 2.3: маршрутизация (http.ServeMux),
// middleware-цепочка, сессии (SCS), rate limiting (httprate),
// net/http.CrossOriginProtection, bootstrap/login/logout/смена пароля и сборка
// данных страниц (ТЗ §7, контракт presentation-слоя — docs/templates-contract.md).
//
// Порядок цепочки (вложенность снаружи внутрь):
//
//	logging → recovery → CrossOriginProtection → rate limit → bootstrap gate
//	  → sessions → mux → locale/theme → handlers
//
// Мутации — только POST (контракт 2.2, ТЗ §7.3): GET/HEAD/OPTIONS ничего не
// меняют, что закреплено автоматическим тестом.
package panel

import (
	"context"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/config"
	"amnezia-ui/internal/i18n"
	"amnezia-ui/internal/server"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/traffic"
	"amnezia-ui/internal/web"

	"github.com/alexedwards/scs/v2"
)

// Options — входные зависимости приложения.
type Options struct {
	Store     store.Store
	Site      *web.Site
	Cfg       config.Config
	Logger    *slog.Logger
	TokenPath string    // файл bootstrap-токена
	StartedAt time.Time // начало процесса (uptime Dashboard)
	// Clients — сервисный слой управления клиентами (Этап 3, контракт
	// «Clients»); обязателен: маршруты мутаций/экспорта не могут существовать
	// без доменного владельца протокола A7.
	Clients *clients.Service
	// Server — домен настроек сервера (Этап 4, контракт «Server»); обязателен:
	// страница /server не может существовать без владельца применения (A7).
	Server *server.Service
	// Traffic — домен учёта и ограничений (Этап 5, контракт §13/§14):
	// квота/лимиты/тик/мониторинг; обязателен — маршруты ограничений и
	// мониторинга не могут существовать без владельца (§6, §10).
	Traffic *traffic.Service
	// System — фоновый сэмплер системных метрик Dashboard (CPU/RAM/диск).
	// Необязателен: nil → метрики недоступны, UI рендерит «—».
	System SystemSampler
	// AwgDir — каталог состояния awg (awg0.conf, *.key): источник бэкапа и
	// цель восстановления (ТЗ §11, контракт §15). Обязателен — маршруты
	// backup/restore не могут существовать без каталога состояния.
	AwgDir string
	// Runtime — применяет восстановленную конфигурацию штатным протоколом
	// контролируемого перезапуска (awg-quick down/up, internal/awg).
	// Обязателен — восстановление без применения конфига неполно (ТЗ §11).
	Runtime *awg.Runtime
	// ConfLock — общий мьютекс записи awg0.conf с доменами clients/server
	// (тот же, что в cmd/panel/main.go): файловая фаза restore и перезапуск
	// выполняются под ним, чтобы параллельная мутация не перекрыла замену
	// (ТЗ §3.4). Пусто → собственный мьютекс.
	ConfLock sync.Locker
}

// App — собранный HTTP-слой; создаётся один раз на процесс.
type App struct {
	st        store.Store
	site      *web.Site
	cfg       config.Config
	log       *slog.Logger
	tokenPath string
	startedAt time.Time
	clients   *clients.Service
	server    *server.Service

	// sessions — менеджер SCS; храним атомарно, чтобы restore мог инвалидировать
	// ВСЕ сессии (включая текущую) подменой на свежий экземпляр с пустым
	// in-memory store: старые cookie становятся неизвестны → аноним (ТЗ §7.2,
	// контракт §15). Чтения — Load(), подмена — Store().
	sessions   atomic.Pointer[scs.SessionManager]
	cross      *http.CrossOriginProtection
	awgVersion string

	// traffic — домен учёта/ограничений (Этап 5).
	traffic *traffic.Service
	// system — опциональный источник снимка CPU/RAM/диска для Dashboard.
	system SystemSampler

	// awgDir — каталог состояния awg (awg0.conf, *.key) для backup/restore.
	awgDir string
	// runtime применяет восстановленную конфигурацию (контролируемый down/up).
	runtime *awg.Runtime
	// confLock — общий мьютекс записи awg0.conf (см. Options.ConfLock).
	confLock sync.Locker

	// bootstrapped — admin существует (кэш состояния store; выставляется при
	// старте, после успешного POST /setup и после restore — резинка от
	// восстановленного store, S6-3; см. handleRestorePost).
	bootstrapped atomic.Bool
}

// TokenPathFor — путь bootstrap-токена: по умолчанию /opt/amnezia/awg (каталог
// данных по умолчанию), для кастомного DATA_DIR — sibling-файл рядом с каталогом.
func TokenPathFor(dataDir string) string {
	if dataDir == config.DefaultDataDir {
		return DefaultTokenPath
	}
	return filepath.Join(filepath.Dir(dataDir), filepath.Base(DefaultTokenPath))
}

// New собирает приложение. Ошибка — сигнал старта не поднимать (контракт 2.3).
func New(opts Options) (*App, error) {
	if opts.Store == nil || opts.Site == nil || opts.Logger == nil {
		return nil, errInvalidOptions("store, site and logger are required")
	}
	if opts.TokenPath == "" {
		return nil, errInvalidOptions("token path is required")
	}
	if opts.Clients == nil {
		return nil, errInvalidOptions("clients service is required")
	}
	if opts.Server == nil {
		return nil, errInvalidOptions("server service is required")
	}
	if opts.Traffic == nil {
		return nil, errInvalidOptions("traffic service is required")
	}
	if opts.AwgDir == "" {
		return nil, errInvalidOptions("awg state directory is required")
	}
	if opts.Runtime == nil {
		return nil, errInvalidOptions("awg runtime is required")
	}
	started := opts.StartedAt
	if started.IsZero() {
		started = time.Now()
	}
	confLock := opts.ConfLock
	if confLock == nil {
		confLock = &sync.Mutex{}
	}

	a := &App{
		st:        opts.Store,
		site:      opts.Site,
		cfg:       opts.Cfg,
		log:       opts.Logger,
		tokenPath: opts.TokenPath,
		startedAt: started,
		clients:   opts.Clients,
		server:    opts.Server,
		traffic:   opts.Traffic,
		system:    opts.System,
		awgDir:    opts.AwgDir,
		runtime:   opts.Runtime,
		confLock:  confLock,
	}

	adminFound, err := a.hasAdmin()
	if err != nil {
		return nil, errInvalidOptions("read admin: " + err.Error())
	}
	a.bootstrapped.Store(adminFound)

	// Версия AWG не меняется за lifetime процесса — опрашиваем один раз.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	a.awgVersion = awg.Version(ctx)
	cancel()

	a.sessions.Store(newSessionManager(a.cfg))

	cross := http.NewCrossOriginProtection()
	for _, origin := range a.cfg.TrustedOrigins {
		for _, variant := range trustedOriginVariants(origin) {
			if err := cross.AddTrustedOrigin(variant); err != nil {
				return nil, errInvalidOptions("trusted origin " + variant + ": " + err.Error())
			}
		}
	}
	a.cross = cross
	return a, nil
}

// trustedOriginVariants — конфиг допускает entry без схемы (host[:port]);
// Origin-заголовок всегда со схемой, поэтому для таких entries регистрируем
// оба варианта (http и https).
func trustedOriginVariants(origin string) []string {
	if strings.Contains(origin, "://") {
		return []string{origin}
	}
	return []string{"http://" + origin, "https://" + origin}
}

// Handler собирает middleware-цепочку вокруг маршрутизатора.
func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	a.routes(mux)

	var h http.Handler = a.serveRoutes(mux)
	h = a.loadSession(h)
	h = a.bootstrapGate(h)
	h = a.rateLimit(h)
	h = a.cross.Handler(h)
	h = a.recoverPanics(h)
	h = a.accessLog(h)
	return h
}

// routes — таблица маршрутов контракта §3. Страницы идут через page (locale +
// requireAuth), публичные — как есть.
func (a *App) routes(mux *http.ServeMux) {
	mux.Handle("GET /static/", http.StripPrefix("/static/", a.site.Static()))
	mux.HandleFunc("GET /status", a.statusJSON)

	mux.Handle("GET /{$}", a.page(a.handleRoot, false))
	mux.Handle("GET /setup", a.page(a.handleSetupGet, false))
	mux.Handle("POST /setup", a.page(a.handleSetupPost, false))
	mux.Handle("GET /login", a.page(a.handleLoginGet, false))
	mux.Handle("POST /login", a.page(a.handleLoginPost, false))

	mux.Handle("POST /logout", a.page(a.handleLogout, true))
	mux.Handle("GET /dashboard", a.page(a.handleDashboard, true))
	mux.Handle("GET /dashboard/status", a.page(a.handleDashboardStatus, true))

	// Клиенты (Этап 3, контракт §Clients): мутации — только POST, экспорт —
	// GET (только чтение), всё — за requireAuth (через page).
	mux.Handle("GET /clients", a.page(a.handleClients, true))
	mux.Handle("POST /clients", a.page(a.handleClientCreate, true))
	mux.Handle("POST /clients/bulk", a.page(a.handleClientsBulk, true))
	mux.Handle("POST /clients/reconcile", a.page(a.handleClientsReconcile, true))
	mux.Handle("POST /clients/{id}/metadata", a.page(a.handleClientMetadata, true))
	mux.Handle("POST /clients/{id}/enable", a.page(a.handleClientSetEnabled(true), true))
	mux.Handle("POST /clients/{id}/disable", a.page(a.handleClientSetEnabled(false), true))
	mux.Handle("POST /clients/{id}/delete", a.page(a.handleClientDelete, true))
	mux.Handle("GET /clients/{id}/conf", a.page(a.handleClientConf, true))
	mux.Handle("GET /clients/{id}/vpn", a.page(a.handleClientVPN, true))
	mux.Handle("GET /clients/{id}/qr", a.page(a.handleClientQR, true))
	mux.Handle("GET /clients/zip", a.page(a.handleClientsZip, true))

	// Server (Этап 4, контракт §Server): просмотр — GET, мутации — только POST,
	// всё за requireAuth. GET ничего не меняет (ТЗ §7.3).
	mux.Handle("GET /server", a.page(a.handleServer, true))
	mux.Handle("POST /server/init", a.page(a.handleServerInit, true))
	mux.Handle("POST /server/basic", a.page(a.handleServerBasic, true))
	mux.Handle("POST /server/advanced", a.page(a.handleServerAdvanced, true))
	mux.Handle("POST /server/hpk", a.page(a.handleServerHPK, true))
	// Жизненный цикл интерфейса из карточки состояния: только POST, под общим
	// confMu домена (тот же, что у перезапуска).
	mux.Handle("POST /server/interface/stop", a.page(a.handleServerInterfaceStop, true))
	mux.Handle("POST /server/interface/start", a.page(a.handleServerInterfaceStart, true))

	// Ограничения и мониторинг (Этап 5, контракт §13/§14): мутации — только
	// POST, данные Monitoring — GET (только чтение, polling-совместимо).
	mux.Handle("POST /clients/{id}/limits", a.page(a.handleClientLimits, true))
	mux.Handle("POST /clients/{id}/quota", a.page(a.handleClientQuota, true))
	mux.Handle("POST /clients/{id}/quota/restore", a.page(a.handleClientQuotaRestore, true))
	mux.Handle("GET /monitoring", a.page(a.handleMonitoring, true))
	mux.Handle("GET /monitoring/fragment", a.page(a.handleMonitoringFragment, true))

	mux.Handle("GET /settings", a.page(a.handleSettings, true))
	// Backup/restore (ТЗ §11, пакет 6.1c, контракт §15): скачивание — только
	// чтение (GET), восстановление — деструктивный POST с confirm.
	mux.Handle("GET /settings/backup", a.page(a.handleBackupDownload, true))
	mux.Handle("POST /settings/restore", a.page(a.handleRestorePost, true))
	mux.Handle("POST /settings/password", a.page(a.handlePasswordChange, true))
	mux.Handle("POST /settings/theme", a.page(a.handleTheme, true))
	mux.Handle("POST /settings/lang", a.page(a.handleLang, true))
	mux.Handle("POST /settings/monitoring", a.page(a.handleSettingsMonitoring, true))
}

// page оборачивает обработчик: locale/theme (mux → locale/theme → handlers) и,
// для защищённых маршрутов, requireAuth.
func (a *App) page(h http.HandlerFunc, protected bool) http.Handler {
	var out http.Handler = h
	if protected {
		out = a.requireAuth(out)
	}
	return a.localeTheme(out)
}

// lang/theme — значения из контекста (locale/theme) с фолбэком на нормализацию
// cookie напрямую (для обработчиков вне контекста, например 429).
func (a *App) lang(r *http.Request) string {
	if v, ok := r.Context().Value(ctxLang).(string); ok {
		return v
	}
	if c, err := r.Cookie(CookieLang); err == nil {
		return i18n.Normalize(c.Value)
	}
	return i18n.DefaultLang
}

func (a *App) theme(r *http.Request) string {
	if v, ok := r.Context().Value(ctxTheme).(string); ok {
		return v
	}
	if c, err := r.Cookie(CookieTheme); err == nil {
		return web.NormalizeTheme(c.Value)
	}
	return web.ThemeSystem
}

type ctxKey int

const (
	ctxLang ctxKey = iota
	ctxTheme
)

// hasAdmin — состояние bootstrap (admin создан?).
func (a *App) hasAdmin() (bool, error) {
	_, found, err := a.st.GetAdmin()
	return found, err
}

type optionsError string

func (e optionsError) Error() string { return "panel: " + string(e) }

func errInvalidOptions(msg string) error { return optionsError(msg) }
