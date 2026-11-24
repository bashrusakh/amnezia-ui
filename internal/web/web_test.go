package web

import (
	"io/fs"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"amnezia-ui/internal/i18n"
)

func newSite(t *testing.T) *Site {
	t.Helper()
	s, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func mustContain(t *testing.T, name string, html string, subs []string) {
	t.Helper()
	for _, sub := range subs {
		if !strings.Contains(html, sub) {
			t.Errorf("%s: missing %q", name, sub)
		}
	}
	if strings.Contains(html, "{{") {
		t.Errorf("%s: unexpanded template action left in output", name)
	}
}

// sampleDashboard — репрезентативные данные: интерфейс поднят, факты заполнены.
func sampleDashboard(lang string) DashboardData {
	b := NewBase(PageDashboard, lang, ThemeDark)
	b.Username = "admin"
	b.Flashes = []Flash{{Level: "success", Message: "ok"}}
	return DashboardData{
		Base: b,
		Server: ServerState{
			InterfaceUp: true,
			Version:     "1.0.20261101",
			Uptime:      26*time.Hour + 3*time.Minute,
			Endpoint:    "vpn.example.org",
			Port:        "55424",
			Interface:   "awg0",
		},
		Traffic: TrafficStats{RXBytes: 1536, TXBytes: 0, RxBps: 1_240_000, TxBps: 760, CountersOK: true},
		Clients: ClientCounts{Total: 5, Active: 2},
		Events: []EventItem{
			{Ts: time.Date(2026, 11, 23, 21, 5, 0, 0, time.UTC), Severity: "info", Message: "клиент создан"},
			{Ts: time.Date(2026, 11, 23, 21, 6, 0, 0, time.UTC), Severity: "warning", Message: "порог quota"},
		},
	}
}

// sampleClients — репрезентативные данные /clients: активный клиент с полными
// runtime-данными, лимитами скорости и квотой у порога (предупреждение +
// автоотключение), отключённый клиент без лимитов/квоты и без runtime-данных
// (недоступные значения → «—»).
func sampleClients(lang string) ClientsData {
	b := NewBase(PageClients, lang, ThemeSystem)
	b.Username = "admin"
	return ClientsData{
		Base:      b,
		RuntimeOK: true,
		Clients: []ClientRow{
			{
				ID: "0123456789abcdef", Name: "alice", Notes: "дом",
				VPNIP: "10.8.1.5", Enabled: true,
				CreatedAt:   time.Date(2026, 11, 23, 21, 5, 0, 0, time.UTC),
				PeerPresent: true, Online: true, HandshakeOK: true,
				LastHandshake: 60 * time.Second,
				Endpoint:      "203.0.113.7:55424",
				RXBytes:       1536, TXBytes: 0, CountersOK: true,
				DownMbps: 20, UpMbps: 5,
				Quota: QuotaInfo{
					Configured: true, LimitBytes: 5_000_000_000,
					UsedBytes: 4_200_000_000, RemainingBytes: 800_000_000,
					Percent: 84, Period: "monthly",
					Warned: true, AutoDisabled: true,
				},
			},
			{
				ID: "fedcba9876543210", Name: "bob", Enabled: false,
				CreatedAt: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC),
			},
		},
	}
}

// sampleServer — репрезентативные данные /server: действующие значения Basic,
// заполненная часть Advanced, read-only просмотр [Interface] с масками
// (hidden) и флагом требуемого перезапуска (ТЗ §5, контракт §12).
func sampleServer(lang string) ServerData {
	b := NewBase(PageServer, lang, ThemeDark)
	b.Username = "admin"
	return ServerData{
		Base: b,
		Basic: ServerBasicForm{
			ListenPort: "55424", Address: "10.8.1.1/24", MTU: "1420",
			DNS: "8.8.8.8, 8.8.4.4", Endpoint: "vpn.example.org:55424",
		},
		Advanced: ServerAdvancedForm{
			Jc: "4", Jmin: "1280", Jmax: "1280",
			S1: "12", S2: "12", S3: "12", S4: "12",
			RandomTrailers: "off", DisableCookies: "off",
			RekeyAfterTime: "0", KeepaliveTimeout: "120",
		},
		RestartRequired: true, RuntimeOK: true, ConfigOK: true, HPKSet: true,
		AWGVersion: "1.0.20261101",
		Config: "[Interface]\nAddress = 10.8.1.1/24\nPrivateKey = (hidden)\n" +
			"HeaderProtectionKey = (hidden)\nJc = 4",
	}
}

// sampleMonitoring — репрезентативные данные /monitoring: живой интерфейс,
// заполненная статистика (CountersOK=true), клиенты с разным состоянием и
// короткая история для спарклайна.
func sampleMonitoring(lang string) MonitoringData {
	b := NewBase(PageMonitoring, lang, ThemeSystem)
	b.Username = "admin"
	return MonitoringData{
		Base:      b,
		RuntimeOK: true,
		Interface: MonitorInterface{Present: true, Name: "awg0", ListenPort: "55424", Peers: 3},
		Server: TrafficStats{
			RXBytes: 1536, TXBytes: 1_048_576,
			RxBps: 1_240_000, TxBps: 760, CountersOK: true,
		},
		Clients: []MonitorRow{
			{
				ID: "0123456789abcdef", Name: "alice", VPNIP: "10.8.1.5",
				Enabled: true, PeerPresent: true, Online: true,
				HandshakeOK: true, LastHandshake: 60 * time.Second,
				UploadBytes: 1536, DownloadBytes: 1_048_576,
				UploadBps: 1_240_000, DownloadBps: 760, CountersOK: true,
			},
			{
				ID: "fedcba9876543210", Name: "bob", VPNIP: "10.8.1.6",
				Enabled: false,
			},
		},
		History: []MetricPoint{
			{Ts: time.Date(2026, 11, 24, 21, 4, 56, 0, time.UTC), RxBps: 0, TxBps: 0},
			{Ts: time.Date(2026, 11, 24, 21, 5, 1, 0, time.UTC), RxBps: 1_240_000, TxBps: 760},
			{Ts: time.Date(2026, 11, 24, 21, 5, 6, 0, time.UTC), RxBps: 800_000, TxBps: 0},
		},
		HistoryInterval: 5 * time.Second,
		OnlineThreshold: 180 * time.Second,
		GeneratedAt:     time.Date(2026, 11, 24, 21, 5, 6, 0, time.UTC),
	}
}

// renderServerPage — рендер /server для проверки состояний.
func renderServerPage(t *testing.T, lang string, data ServerData) string {
	t.Helper()
	var sb strings.Builder
	if err := newSite(t).Render(&sb, PageServer, lang, data); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// extractForm — разметка формы с указанным action (до её </form>).
func extractForm(t *testing.T, html, action string) string {
	t.Helper()
	start := strings.Index(html, `action="`+action+`"`)
	if start < 0 {
		t.Fatalf("form %s not rendered", action)
	}
	end := strings.Index(html[start:], "</form>")
	if end < 0 {
		t.Fatalf("form %s is not closed", action)
	}
	return html[start : start+end]
}

// TestPagesRender — каждая страница рендерится на обоих языках с данными
// страницы и проверяется на ключевые маркеры разметки и перевода.
func TestPagesRender(t *testing.T) {
	s := newSite(t)

	cases := []struct {
		page string
		data func(lang string) any
		want []string
	}{
		{PageSetup, func(lang string) any {
			b := NewBase(PageSetup, lang, ThemeSystem)
			return SetupData{Base: b, Token: "t0k", Username: "admin",
				Errors: map[string]string{"confirm": "Пароли не совпадают."}}
		}, []string{
			`lang="ru"`, `data-theme="system"`, `class="is-minimal"`,
			`action="/setup"`, `name="token"`, `name="username"`,
			`name="password"`, `name="confirm"`,
			`id="err-confirm"`, `aria-invalid="true"`, "bootstrap-токен",
		}},
		{PageLogin, func(lang string) any {
			b := NewBase(PageLogin, lang, ThemeLight)
			return LoginData{Base: b, Username: "admin", ShowSetupHint: true,
				Errors: map[string]string{"_form": "Неверный логин или пароль."}}
		}, []string{
			`lang="ru"`, `data-theme="light"`, `action="/login"`,
			`href="/setup"`, "Неверный логин или пароль.", `name="username"`,
			`autocomplete="current-password"`,
		}},
		{PageDashboard, func(lang string) any { return sampleDashboard(lang) }, []string{
			`id="dash-status"`, `hx-get="/dashboard/status"`, `hx-trigger="every 10s"`,
			"/static/vendor/htmx.min.js", "vpn.example.org", "55424",
			"1d 02h 03m", "1.5 KiB", "0 B", "1.2 Mbps", "760 bps",
			// Единая рамка направлений (5.2.1): Upload (RX) ↑ / Download (TX) ↓.
			"Общий Upload (RX)", "Общий Download (TX)", "1.2 Mbps ↑ · 760 bps ↓",
			"5 всего · 2 активных", "AWG активен", "23.11 21:05",
			`aria-current="page"`, "admin", "ok", // навигация, юзер, flash
		}},
		{PageClients, func(lang string) any { return sampleClients(lang) }, []string{
			`<table class="table`, "Имя", "VPN IP", "Статус", "Создан", "Handshake",
			"Endpoint", "RX", "TX", "Ограничение скорости", "Лимит трафика", "Действия",
			`action="/clients"`, `action="/clients/bulk"`, `href="/clients/zip"`,
			`src="/clients/0123456789abcdef/qr"`,
			`href="/clients/0123456789abcdef/conf"`,
			`data-vpn="/clients/0123456789abcdef/vpn"`,
			"alice", "10.8.1.5", "23.11.2026 21:05", "1m", "203.0.113.7:55424",
			"1.5 KiB", "Включён", "Отключён", "Online",
			// Колонки Этапа 5: лимиты скорости и квота реальными данными (§6).
			"↓ 20 Mbps · ↑ 5 Mbps", "4.2 GB / 5.0 GB · 84 %", "Ежемесячно",
			`action="/clients/0123456789abcdef/limits"`,
			`action="/clients/0123456789abcdef/quota"`,
			`action="/clients/0123456789abcdef/quota/restore"`,
			`data-confirm="Удалить клиента «alice»`,
			`id="qr-dialog"`, `id="vpn-dialog"`, `method="post"`,
		}},
		{PageServer, func(lang string) any { return sampleServer(lang) }, []string{
			`action="/server/basic"`, `action="/server/advanced"`, `action="/server/hpk"`,
			`name="listen_port"`, `name="address"`, `name="mtu"`, `name="dns"`,
			`name="endpoint"`, `name="restart_ack" value="1"`,
			`name="confirm" value="regenerate"`,
			"Основные параметры", "Advanced AWG 3.x",
			i18n.T(i18n.LangRU, "server.config_view"),
			"vpn.example.org:55424", "1.0.20261101", "PrivateKey = (hidden)",
		}},
		{PageMonitoring, func(lang string) any { return sampleMonitoring(lang) }, []string{
			`id="mon-updated"`, "24.11 21:05:06", "awg0", "55424 · Peers: 3",
			"1 / 2", "1m", "1.5 KiB", "1.0 MiB", "1.2 Mbps ↑ · 760 bps ↓",
			"Точек: 3 · интервал 5 с", `id="mon-chart"`, `data-interval="5"`,
			"График отрисуется при включённом JavaScript.",
			`aria-label="График скорости сервера (Upload/Download)"`,
			"Upload", "Download", "Скорость",
			`src="/static/js/monitoring.js"`, `data-mon-row`,
			"10.8.1.5", "Клиенты",
		}},
		{PageSettings, func(lang string) any {
			b := NewBase(PageSettings, lang, ThemeDark)
			b.Username = "admin"
			return SettingsData{Base: b, PanelVersion: "0.2.0", AWGVersion: "1.0.20261101",
				Errors: map[string]string{"new_password": "Пароль слишком простой."},
				Monitoring: SettingsMonitoringForm{
					OnlineThresholdSeconds: "180", MetricsRetentionHours: "24",
					MetricsMaxPoints: "50000", EventsRetentionHours: "720",
					EventsMaxItems: "5000",
				}}
		}, []string{
			`action="/settings/password"`, `name="current_password"`,
			`name="new_password"`, `name="confirm_password"`,
			`action="/settings/theme"`, `value="dark"`, `aria-pressed="true"`,
			`action="/settings/lang"`, `name="lang"`, `value="en"`,
			"0.2.0", "1.0.20261101", "Пароль слишком простой.",
			`id="err-new-password"`,
			// Форма настроек мониторинга (контракт §14): только POST.
			`<form class="form" method="post" action="/settings/monitoring">`,
			// Форма настроек мониторинга (контракт §14).
			`action="/settings/monitoring"`, `name="online_threshold_seconds"`,
			`name="metrics_retention_hours"`, `name="metrics_max_points"`,
			`name="events_retention_hours"`, `name="events_max_items"`,
			`value="180"`, `value="50000"`, `value="5000"`,
			"Диапазон 5–86400, по умолчанию 180.",
		}},
		{PageError, func(lang string) any {
			return ErrorData{Base: NewBase(PageError, lang, ThemeLight), Status: 404}
		}, []string{
			`class="is-minimal"`, `error-code`, ">404<", "Страница не найдена",
			`href="/dashboard"`, "Панель AmneziaWG",
		}},
		{PageError, func(lang string) any {
			return ErrorData{Base: NewBase(PageError, lang, ThemeSystem), Status: 500}
		}, []string{
			">500<", "Внутренняя ошибка", `data-theme="system"`,
		}},
	}

	for _, tc := range cases {
		for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
			var sb strings.Builder
			if err := s.Render(&sb, tc.page, lang, tc.data(lang)); err != nil {
				t.Fatalf("%s/%s: %v", tc.page, lang, err)
			}
			html := sb.String()
			if lang == i18n.LangRU {
				mustContain(t, tc.page+"/ru", html, tc.want)
			}
			wantLang := `lang="` + lang + `"`
			mustContain(t, tc.page+"/"+lang, html, []string{
				wantLang, "<!doctype html>", "</html>",
				"/static/css/panel.css", "/static/js/panel.js",
			})
			// <title> — перевод заголовка страницы текущего языка.
			if !strings.Contains(html, "<title>"+i18n.T(lang, pageTitles[tc.page])) {
				t.Errorf("%s/%s: title not translated", tc.page, lang)
			}
		}
	}
}

// TestDashboardFactsAbsent — негативное состояние: интерфейс не поднят,
// факты пусты → «—»; нули счётчиков при CountersOK=false не выдаются за факту
// (отсутствие опроса ≠ отсутствие трафика, §3.4).
func TestDashboardFactsAbsent(t *testing.T) {
	s := newSite(t)
	data := DashboardData{Base: NewBase(PageDashboard, i18n.LangEN, ThemeLight)}
	var sb strings.Builder
	if err := s.Render(&sb, PageDashboard, i18n.LangEN, data); err != nil {
		t.Fatal(err)
	}
	html := sb.String()
	mustContain(t, "dashboard/empty", html, []string{
		"AWG down", "No events yet.", "0 total · 0 active",
	})
	// Счётчики/скорость без успешного опроса — «—», не «0 B»/«0 bps».
	if strings.Contains(html, "0 bps") || strings.Contains(html, ">0 B<") {
		t.Error("unpolled traffic counters must render as «—», not zero values")
	}
	if strings.Count(html, "—") < 8 {
		t.Errorf("expected ≥8 placeholder dashes for empty facts, got %d", strings.Count(html, "—"))
	}
	if strings.Contains(html, ">0.00 Gbps<") {
		t.Error("unexpected formatted zero speed")
	}
}

// TestDashboardDirectionFrame — решение владельца (микро-пакет 5.2.1): единая
// клиентская рамка «Upload (RX) / Download (TX)» на всех страницах, ↑ = Upload
// (rx), ↓ = Download (tx); интерфейсная рамка «↓ rx · ↑ tx» не возвращается.
func TestDashboardDirectionFrame(t *testing.T) {
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		for key, frame := range map[string]string{
			"dash.rx":                   "Upload (RX)",
			"dash.tx":                   "Download (TX)",
			"monitoring.total_upload":   "Upload (RX)",
			"monitoring.total_download": "Download (TX)",
		} {
			if got := i18n.T(lang, key); !strings.Contains(got, frame) {
				t.Errorf("%s/%s = %q, want the unified frame %q", lang, key, got, frame)
			}
		}
	}

	s := newSite(t)
	var sb strings.Builder
	if err := s.RenderFragment(&sb, "dashboard-status", i18n.LangRU, sampleDashboard("ru")); err != nil {
		t.Fatal(err)
	}
	html := sb.String()
	if !strings.Contains(html, "1.2 Mbps ↑ · 760 bps ↓") {
		t.Error("dashboard speed must be signed Upload ↑ / Download ↓ (client frame)")
	}
	if strings.Contains(html, "1.2 Mbps ↓") || strings.Contains(html, "Приём") {
		t.Error("interface frame (Receive ↓ / Send ↑) must not reappear on the dashboard")
	}
}

// TestClientsPageStates — состояния страницы Clients (ТЗ §4.2/§4.3):
// наполненный список со всеми действиями, пустой список без опроса AWG и
// ошибки формы по контракту §5.
func TestClientsPageStates(t *testing.T) {
	s := newSite(t)

	t.Run("filled", func(t *testing.T) {
		var sb strings.Builder
		if err := s.Render(&sb, PageClients, i18n.LangRU, sampleClients("ru")); err != nil {
			t.Fatal(err)
		}
		html := sb.String()
		mustContain(t, "clients/filled", html, []string{
			// Создание и массовые действия (§4.2).
			`action="/clients"`, `action="/clients/bulk"`,
			`name="action" value="enable"`, `name="action" value="disable"`,
			`name="action" value="delete"`,
			`form="clients-bulk" name="id"`,
			// Четыре экспортных действия (§4.3): QR <img>, .conf, vpn://, ZIP.
			`src="/clients/0123456789abcdef/qr"`,
			`href="/clients/0123456789abcdef/conf"`,
			`data-vpn="/clients/0123456789abcdef/vpn"`,
			`href="/clients/zip"`,
			// Управление строкой: метаданные, включение/отключение, удаление.
			`action="/clients/0123456789abcdef/metadata"`,
			`action="/clients/fedcba9876543210/enable"`,
			`action="/clients/0123456789abcdef/disable"`,
			`action="/clients/fedcba9876543210/delete"`,
			`id="qr-dialog"`, `id="vpn-dialog"`, `data-confirm="`,
			// Поиск/фильтр/сортировка (§4.2).
			`id="clients-search"`, `id="clients-filter"`, `data-sort="name"`,
			// Недоступные значения — честные «—».
			"—", `10.8.1.5`, "203.0.113.7:55424",
		})
		if strings.Contains(html, "Этапе 3") {
			t.Error("clients page still renders the Stage-3 stub")
		}
		// Колонки Этапа 5 заполнены моделью: лимиты/квота вместо заглушек «—».
		if strings.Contains(html, "Этапе 5") {
			t.Error("clients page still renders the Stage-5 stub")
		}
		if n := strings.Count(html, `<td class="num mono" title=`); n != 0 {
			t.Errorf("limit placeholder cells = %d, want 0 (columns are filled)", n)
		}
		mustContain(t, "clients/limits-quota", html, []string{
			"↓ 20 Mbps · ↑ 5 Mbps",                             // alice: заданные лимиты (§6.1)
			"Без лимита",                                       // bob: 0/0 = без лимита направления
			"4.2 GB / 5.0 GB · 84 %",                           // alice: used/limit/процент (§6.2)
			"Ежемесячно",                                       // период квоты
			i18n.T(i18n.LangRU, "clients.quota_warned"),        // ≥80 % → warning
			i18n.T(i18n.LangRU, "clients.quota_auto_disabled"), // автоотключение
			`action="/clients/0123456789abcdef/quota/restore"`, // восстановление
			`action="/clients/0123456789abcdef/limits"`,
			`action="/clients/0123456789abcdef/quota"`,
		})
		// Кнопка восстановления — только у автоотключённого клиента.
		if strings.Contains(html, `action="/clients/fedcba9876543210/quota/restore"`) {
			t.Error("restore button must not render for a client without auto-disable")
		}
		// Отключённый клиент без runtime-данных: счётчики — «—»,
		// VPN IP/handshake/endpoint без данных — тоже «—».
		if n := strings.Count(html, `<td class="num mono">—</td>`); n < 2 {
			t.Errorf("placeholder dashes for unavailable counters = %d, want ≥2", n)
		}
		if n := strings.Count(html, `<td class="mono">—</td>`); n < 3 {
			t.Errorf("placeholder dashes for unavailable IP/handshake/endpoint = %d, want ≥3", n)
		}
		if got := strings.Count(html, `data-confirm=`); got < 3 {
			t.Errorf("confirm guards = %d, want ≥3 (bulk + 2 deletes)", got)
		}
		// Деструктивные действия используют общий класс .btn-destructive
		// (правило в panel.css); мёртвый .btn-danger стиля не имеет (ТЗ §9.3).
		if got := strings.Count(html, "btn-destructive"); got < 2 {
			t.Errorf("destructive class = %d, want ≥2 (bulk + row delete)", got)
		}
		if strings.Contains(html, "btn-danger") {
			t.Error("unstyled .btn-danger still referenced")
		}
	})

	t.Run("empty", func(t *testing.T) {
		data := ClientsData{Base: NewBase(PageClients, i18n.LangEN, ThemeLight)}
		var sb strings.Builder
		if err := s.Render(&sb, PageClients, i18n.LangEN, data); err != nil {
			t.Fatal(err)
		}
		html := sb.String()
		mustContain(t, "clients/empty", html, []string{
			"No clients yet.",
			"AWG polling is unavailable",
			`id="clients-no-match" hidden`,
			`action="/clients"`, `href="/clients/zip"`,
			`<td class="empty" colspan="12">`,
		})
		if strings.Contains(html, "Stage 3") {
			t.Error("clients page still renders the Stage-3 stub")
		}
	})

	t.Run("errors", func(t *testing.T) {
		b := NewBase(PageClients, i18n.LangRU, ThemeSystem)
		b.Username = "admin"
		b.Flashes = []Flash{{Level: "error", Message: "Не удалось выполнить действие."}}
		data := ClientsData{
			Base: b, RuntimeOK: true,
			Errors: map[string]string{
				"name":  "Заполните поле.",
				"_form": "Проверьте заполнение формы.",
			},
		}
		var sb strings.Builder
		if err := s.Render(&sb, PageClients, i18n.LangRU, data); err != nil {
			t.Fatal(err)
		}
		html := sb.String()
		mustContain(t, "clients/errors", html, []string{
			`aria-invalid="true"`, `aria-describedby="err-client-name"`,
			`id="err-client-name"`, `class="field-error"`,
			"Заполните поле.", "Проверьте заполнение формы.",
			`role="alert"`, `flash-error`, "Не удалось выполнить действие.",
		})
	})
}

// TestClientsRowShowsDriftBadge — строка с рассинхронизацией (запись включена,
// но опрос показал, что peer в интерфейсе отсутствует) показывает видимый
// признак дрейфа в статусе (ТЗ §3.4 — честность строки, а не только событие
// дашборда); без доступного опроса, для отключённого клиента и при
// присутствующем peer бейдж не показывается (отсутствие опроса ≠ дрейф).
func TestClientsRowShowsDriftBadge(t *testing.T) {
	s := newSite(t)
	badge := i18n.T(i18n.LangRU, "clients.status.peer_missing")
	if badge == "clients.status.peer_missing" {
		t.Fatal("badge key is not translated")
	}

	render := func(lang string, rt, enabled, present bool) string {
		t.Helper()
		data := ClientsData{
			Base:      NewBase(PageClients, lang, ThemeSystem),
			RuntimeOK: rt,
			Clients: []ClientRow{{
				ID: "0123456789abcdef", Name: "drift", VPNIP: "10.8.1.7",
				Enabled: enabled, PeerPresent: present,
			}},
		}
		var sb strings.Builder
		if err := s.Render(&sb, PageClients, lang, data); err != nil {
			t.Fatalf("Render: %v", err)
		}
		return sb.String()
	}

	if html := render(i18n.LangRU, true, true, false); !strings.Contains(html, badge) {
		t.Errorf("enabled row with a missing peer lacks the drift badge")
	}
	if html := render(i18n.LangEN, true, true, false); !strings.Contains(html,
		i18n.T(i18n.LangEN, "clients.status.peer_missing")) {
		t.Errorf("drift badge not rendered in English")
	}
	for name, html := range map[string]string{
		"probe unavailable": render(i18n.LangRU, false, true, false),
		"disabled client":   render(i18n.LangRU, true, false, false),
		"peer present":      render(i18n.LangRU, true, true, true),
	} {
		if strings.Contains(html, badge) {
			t.Errorf("%s must not show the drift badge", name)
		}
	}
}

var formTagRe = regexp.MustCompile(`<form[^>]*>`)

// TestClientsLimitsQuotaForms — формы лимитов и квоты строки (§6, контракт §13):
// echo действующих значений при GET, ввод не теряется при ошибке (echo + своя
// карта Errors на форму, классы ошибок §11.2), сообщения привязаны к строке-
// источнику, <details> строки открыт при ошибке.
func TestClientsLimitsQuotaForms(t *testing.T) {
	s := newSite(t)

	t.Run("prefill", func(t *testing.T) {
		var sb strings.Builder
		if err := s.Render(&sb, PageClients, i18n.LangRU, sampleClients("ru")); err != nil {
			t.Fatal(err)
		}
		html := sb.String()
		mustContain(t, "clients/forms-prefill", html, []string{
			`name="down_mbps" value="20"`, `name="up_mbps" value="5"`,
			`name="quota_gb" value="5"`,
			`<option value="monthly" selected>`,
			// Без квоты/лимитов: явные «0»/период строки, не фейковые значения.
			`name="down_mbps" value="0"`, `name="quota_gb" value="0"`,
		})
		if strings.Contains(html, `<details class="row-menu" open`) {
			t.Error("row menu must be closed when no form has errors")
		}
	})

	t.Run("errors-echo", func(t *testing.T) {
		data := sampleClients("ru")
		data.Limits = LimitsForm{
			ID: "0123456789abcdef", DownMbps: "abc", UpMbps: "",
			Errors: map[string]string{
				"down_mbps": i18n.T(i18n.LangRU, "err.form"),
				"_form":     i18n.T(i18n.LangRU, "err.apply_failed"),
			},
		}
		data.Quota = QuotaForm{
			ID: "fedcba9876543210", LimitGB: "1.5", Period: "weekly",
			Errors: map[string]string{"period": i18n.T(i18n.LangRU, "err.form")},
		}
		var sb strings.Builder
		if err := s.Render(&sb, PageClients, i18n.LangRU, data); err != nil {
			t.Fatal(err)
		}
		html := sb.String()

		// Ошибочные формы-источники открыты (иначе сообщение не видно).
		if n := strings.Count(html, `<details class="row-menu" open`); n != 2 {
			t.Errorf("open row menus = %d, want 2 (both rows have form errors)", n)
		}

		limForm := extractForm(t, html, "/clients/0123456789abcdef/limits")
		mustContain(t, "clients/limits-errors", limForm, []string{
			`name="down_mbps" value="abc"`, // echo введённого значения
			`aria-invalid="true"`,
			`aria-describedby="err-lim-0123456789abcdef-down"`,
			`id="err-lim-0123456789abcdef-down"`,
			i18n.T(i18n.LangRU, "err.form"),
			i18n.T(i18n.LangRU, "err.apply_failed"), // _form операционного класса
			i18n.T(i18n.LangRU, "clients.limits_hint"),
		})
		// Ошибка пустого up_mbps не теряется: значение строки показано (echo).
		if !strings.Contains(limForm, `name="up_mbps" value="5"`) {
			t.Error("empty echo must fall back to the row value (input not lost)")
		}

		quotaForm := extractForm(t, html, "/clients/fedcba9876543210/quota")
		mustContain(t, "clients/quota-errors", quotaForm, []string{
			`name="quota_gb" value="1.5"`, // echo введённого значения
			`aria-describedby="err-quota-fedcba9876543210-period"`,
			`id="err-quota-fedcba9876543210-period"`,
			i18n.T(i18n.LangRU, "err.form"),
			// Подсказка экранируется контекстом html/template: «+» → &#43;.
			strings.ReplaceAll(i18n.T(i18n.LangRU, "clients.quota_hint"), "+", "&#43;"),
		})
		// Изоляция форм (§5): ошибки одной строки не попадают в другую.
		if strings.Contains(html, "err-lim-fedcba9876543210") {
			t.Error("limits errors leaked into the other row")
		}
		if strings.Contains(html, "err-quota-0123456789abcdef") {
			t.Error("quota errors leaked into the other row")
		}
	})
}

// TestMonitoringPageStates — состояния страницы Monitoring (ТЗ §9.1/§10):
// наполненный снимок с историей и пустой снимок без опроса: недоступные
// данные — честные «—», а не нули (нет данных ≠ 0, §3.4).
func TestMonitoringPageStates(t *testing.T) {
	s := newSite(t)

	t.Run("empty-no-poll", func(t *testing.T) {
		data := MonitoringData{Base: NewBase(PageMonitoring, i18n.LangEN, ThemeLight)}
		var sb strings.Builder
		if err := s.Render(&sb, PageMonitoring, i18n.LangEN, data); err != nil {
			t.Fatal(err)
		}
		html := sb.String()
		mustContain(t, "monitoring/empty", html, []string{
			"AWG polling is unavailable",
			"Data will appear here.", // история ещё не накоплена
			"No clients yet.",        // пустая таблица, colspan=7
			`<td class="empty" colspan="7">`,
			`id="mon-updated"`, `id="mon-chart"`,
		})
		for _, zero := range []string{"0 bps", ">0 B<", "0 / 0"} {
			if strings.Contains(html, zero) {
				t.Errorf("unpolled %q must not render as a zero value", zero)
			}
		}
		if n := strings.Count(html, "—"); n < 8 {
			t.Errorf("placeholder dashes = %d, want ≥8 (iface/online/handshake/totals/speed/updated)", n)
		}
		// Страница read-only (ТЗ §7.3): мутаций и HTMX-атрибутов нет —
		// автообновление идёт через fetch JSON (контракт §14.2).
		if strings.Contains(html, `method="get"`) ||
			strings.Contains(html, "hx-get") || strings.Contains(html, "hx-post") {
			t.Error("monitoring page must stay read-only: no GET forms, no HTMX attributes")
		}
	})

	t.Run("counters-off", func(t *testing.T) {
		data := sampleMonitoring(i18n.LangRU)
		data.Server.CountersOK = false
		data.Clients[0].CountersOK = false
		var sb strings.Builder
		if err := s.Render(&sb, PageMonitoring, i18n.LangRU, data); err != nil {
			t.Fatal(err)
		}
		html := sb.String()
		// Опрос успешен (RuntimeOK=true), но счётчики недоступны: статусы
		// остаются, суммы/скорость — «—».
		mustContain(t, "monitoring/counters-off", html, []string{
			"awg0", "1 / 2", "Online",
		})
		for _, gone := range []string{"1.5 KiB", "1.0 MiB", "1.2 Mbps ↑"} {
			if strings.Contains(html, gone) {
				t.Errorf("%q must not render when CountersOK=false", gone)
			}
		}
		if strings.Count(html, `data-none="—"`+`>—<`) < 4 {
			t.Error("totals/speed cells must fall back to «—» when CountersOK=false")
		}
	})
}

// TestSettingsMonitoringForm — форма настроек мониторинга (контракт §14):
// действующие значения и диапазоны при GET, ошибки полей с echo ввода.
func TestSettingsMonitoringForm(t *testing.T) {
	s := newSite(t)

	t.Run("errors-echo", func(t *testing.T) {
		b := NewBase(PageSettings, i18n.LangRU, ThemeSystem)
		b.Username = "admin"
		data := SettingsData{
			Base: b,
			Monitoring: SettingsMonitoringForm{
				OnlineThresholdSeconds: "",      // пусто → err.required
				MetricsRetentionHours:  "99999", // вне диапазона → err.form
				MetricsMaxPoints:       "50000", // валидное — echo сохраняется
				EventsRetentionHours:   "720",
				EventsMaxItems:         "5000",
				Errors: map[string]string{
					"online_threshold_seconds": i18n.T(i18n.LangRU, "err.required"),
					"metrics_retention_hours":  i18n.T(i18n.LangRU, "err.form"),
				},
			},
		}
		var sb strings.Builder
		if err := s.Render(&sb, PageSettings, i18n.LangRU, data); err != nil {
			t.Fatal(err)
		}
		form := extractForm(t, sb.String(), "/settings/monitoring")
		mustContain(t, "settings/mon-errors", form, []string{
			`name="online_threshold_seconds" value="" autocomplete="off" required` +
				` aria-invalid="true" aria-describedby="err-mon-online"`,
			`id="err-mon-online"`,
			i18n.T(i18n.LangRU, "err.required"),
			`name="metrics_retention_hours" value="99999"`,
			`id="err-mon-metrics-ret"`,
			i18n.T(i18n.LangRU, "err.form"),
			`name="metrics_max_points" value="50000"`, // валидный echo без ошибки
			i18n.T(i18n.LangRU, "settings.mon_online_hint"),
		})
		if strings.Contains(form, "err-mon-events-ret") {
			t.Error("errors must not render for valid fields")
		}
	})
}

// TestSettingsBackupRestore — контракт §15: секция «Backup и restore» на
// /settings. Скачивание — GET-ссылка; восстановление — multipart-форма только
// POST с чекбоксом confirm (=restore) и деструктивным предупреждением, видимым
// без JS; валидационный отказ "_form" (класс §11.2) рендерится с role="alert",
// echo Confirm при отказе не теряется.
func TestSettingsBackupRestore(t *testing.T) {
	s := newSite(t)
	base := func() SettingsData {
		b := NewBase(PageSettings, i18n.LangRU, ThemeSystem)
		b.Username = "admin"
		return SettingsData{Base: b, Backup: BackupInfo{DownloadPath: "/settings/backup"}}
	}
	render := func(data SettingsData) string {
		var sb strings.Builder
		if err := s.Render(&sb, PageSettings, i18n.LangRU, data); err != nil {
			t.Fatal(err)
		}
		return sb.String()
	}

	t.Run("default", func(t *testing.T) {
		html := render(base())
		mustContain(t, "settings/backup-default", html, []string{
			// Скачивание — ссылка, не форма.
			`href="/settings/backup"`,
			// Форма восстановления обязана работать без JS.
			`<form class="form" method="post" action="/settings/restore" ` +
				`enctype="multipart/form-data">`,
			`type="file" name="file"`,
			`name="confirm" value="restore"`,
			`class="btn btn-destructive" type="submit"`,
			i18n.T(i18n.LangRU, "settings.backup_warning"),
			i18n.T(i18n.LangRU, "settings.backup_download_hint"),
		})
		// Существующие секции страницы сохранены.
		mustContain(t, "settings/backup-preserved", html, []string{
			`action="/settings/password"`, `action="/settings/monitoring"`,
		})
		if strings.Contains(html, `method="get"`) {
			t.Error("GET forms are forbidden on settings")
		}
		if strings.Contains(html, `action="/settings/backup"`) {
			t.Error("backup download must be a GET link, not a form action")
		}
	})

	t.Run("form-error", func(t *testing.T) {
		d := base()
		d.Backup.Restore.Confirm = true // echo чекбокса при отказе
		d.Backup.Restore.Errors = map[string]string{
			"_form": i18n.T(i18n.LangRU, "err.restore_invalid"),
		}
		form := extractForm(t, render(d), "/settings/restore")
		mustContain(t, "settings/backup-form-error", form, []string{
			`role="alert"`,
			i18n.T(i18n.LangRU, "err.restore_invalid"),
			`name="confirm" value="restore" checked`, // ввод не теряется
		})
	})
}

// TestLoginRestoreMarkers — контракт §15.4/§15.5: статичные подсказки на
// /login по маркерам восстановления; без маркеров вид login не меняется.
func TestLoginRestoreMarkers(t *testing.T) {
	s := newSite(t)
	render := func(restored, applyFailed bool) string {
		var sb strings.Builder
		data := LoginData{
			Base:        NewBase(PageLogin, i18n.LangRU, ThemeLight),
			Username:    "admin",
			Restored:    restored,
			ApplyFailed: applyFailed,
		}
		if err := s.Render(&sb, PageLogin, i18n.LangRU, data); err != nil {
			t.Fatal(err)
		}
		return sb.String()
	}
	restoredMsg := i18n.T(i18n.LangRU, "login.restored_hint")
	failedMsg := i18n.T(i18n.LangRU, "login.apply_failed_hint")

	t.Run("restored", func(t *testing.T) {
		html := render(true, false)
		mustContain(t, "login/restored", html, []string{restoredMsg})
		if strings.Contains(html, failedMsg) {
			t.Error("apply_failed hint must not render without its marker")
		}
	})

	t.Run("apply-failed", func(t *testing.T) {
		// Маркеры приходят вместе: /login?restored=1&apply_failed=1 (§15.5).
		html := render(true, true)
		mustContain(t, "login/apply-failed", html, []string{failedMsg})
		if strings.Contains(html, restoredMsg) {
			t.Error("restored hint must not duplicate the apply_failed one")
		}
	})

	t.Run("no-markers", func(t *testing.T) {
		html := render(false, false)
		if strings.Contains(html, restoredMsg) || strings.Contains(html, failedMsg) {
			t.Error("hints must render only with query markers")
		}
		mustContain(t, "login/no-markers", html, []string{
			`action="/login"`, `name="username"`,
		})
	})
}

// TestClientsMutationFormsArePost — контракт §11/ТЗ §7.3: все мутации Clients
// идут только POST-формами; GET остаётся за экспортом (href/src), HTMX для
// мутаций не используется.
func TestClientsMutationFormsArePost(t *testing.T) {
	s := newSite(t)
	var sb strings.Builder
	if err := s.Render(&sb, PageClients, i18n.LangRU, sampleClients("ru")); err != nil {
		t.Fatal(err)
	}
	html := sb.String()

	tags := formTagRe.FindAllString(html, -1)
	if len(tags) < 8 {
		t.Fatalf("forms rendered = %d, want ≥8 (create, bulk, 3 per row × 2)", len(tags))
	}
	for _, tag := range tags {
		if strings.Contains(tag, `method="dialog"`) {
			// Закрытие <dialog> — локальное, без обращения к серверу.
			if strings.Contains(tag, "action=") {
				t.Errorf("dialog form must not call the server: %s", tag)
			}
			continue
		}
		if !strings.Contains(tag, `method="post"`) {
			t.Errorf("mutation form must be POST: %s", tag)
		}
	}
	if strings.Contains(html, `method="get"`) {
		t.Error("GET forms are forbidden")
	}
	if strings.Contains(html, "hx-get") || strings.Contains(html, "hx-post") {
		t.Error("clients page drives state changes with HTMX attributes, want plain POST forms")
	}
	if strings.Contains(html, `action="/clients/zip"`) {
		t.Error("ZIP export must be a GET link, not a form action")
	}
	for _, sub := range []string{`href="/clients/zip"`, `href="/clients/0123456789abcdef/conf"`} {
		if !strings.Contains(html, sub) {
			t.Errorf("export GET link missing: %s", sub)
		}
	}
}

// TestServerPageModes — режимы Basic/Advanced (ТЗ §5.1): Basic — режим по
// умолчанию, Advanced-секция закрыта и её поля не смешиваются с формой Basic;
// ошибки Advanced открывают секцию и привязываются к полям (контракт §12).
func TestServerPageModes(t *testing.T) {
	t.Run("basic-default", func(t *testing.T) {
		html := renderServerPage(t, i18n.LangRU, sampleServer(i18n.LangRU))

		if strings.Contains(html, `id="server-advanced" open`) {
			t.Error("Advanced section must be closed in the default (Basic) mode")
		}
		if !strings.Contains(html, `<summary class="adv-summary">`) {
			t.Error("Advanced section disclosure is missing")
		}
		basicForm := extractForm(t, html, "/server/basic")
		for _, f := range []string{
			`name="Jc"`, `name="S1"`, `name="H1"`, `name="I1"`,
			`name="RekeyAfterTime"`, `name="RandomTrailers"`,
		} {
			if strings.Contains(basicForm, f) {
				t.Errorf("advanced field %s leaked into the basic form", f)
			}
		}
		for _, f := range []string{
			`name="listen_port"`, `name="address"`, `name="mtu"`,
			`name="dns"`, `name="endpoint"`, `name="restart_ack"`,
		} {
			if !strings.Contains(basicForm, f) {
				t.Errorf("basic field %s missing", f)
			}
		}
		// Advanced отражает действующие значения; незаданные параметры
		// приходят пустыми — без фейковых дефолтов в Basic.
		mustContain(t, "server/basic-default", html, []string{
			`name="Jc" value="4"`, `name="H1" value=""`, `name="I1" value=""`,
			`<option value="off" selected>off</option>`,
			`<details class="config-details">`,
			`<details class="card adv-details" id="server-advanced">`,
			"1.0.20261101", "PrivateKey = (hidden)", "HeaderProtectionKey = (hidden)",
			i18n.T(i18n.LangRU, "server.config_view"),
			// Текст подсказки CPS экранируется в HTML (символы < >),
			// поэтому сверяется фрагмент без угловых скобок.
			"подряд, без посторонних символов",
			i18n.T(i18n.LangRU, "server.hpk.s_min_hint"),
		})
	})

	t.Run("advanced-errors-open", func(t *testing.T) {
		data := sampleServer(i18n.LangRU)
		data.Advanced.Errors = map[string]string{
			"Jc":    i18n.T(i18n.LangRU, "err.server.jc"),
			"_form": i18n.T(i18n.LangRU, "err.apply_failed"),
		}
		html := renderServerPage(t, i18n.LangRU, data)
		if !strings.Contains(html, `id="server-advanced" open`) {
			t.Error("Advanced errors must open the Advanced section")
		}
		advForm := extractForm(t, html, "/server/advanced")
		mustContain(t, "server/advanced-errors", advForm, []string{
			`name="Jc" value="4" autocomplete="off" aria-invalid="true"` +
				` aria-describedby="err-adv-jc"`,
			`id="err-adv-jc"`, i18n.T(i18n.LangRU, "err.server.jc"),
			i18n.T(i18n.LangRU, "err.apply_failed"), `role="alert"`,
		})
	})

	t.Run("toggles-unset", func(t *testing.T) {
		data := sampleServer(i18n.LangRU)
		data.Advanced.RandomTrailers = ""
		data.Advanced.DisableCookies = ""
		advForm := extractForm(t, renderServerPage(t, i18n.LangRU, data), "/server/advanced")
		if !strings.Contains(advForm, i18n.T(i18n.LangRU, "server.select.unset")) {
			t.Error("unset toggle placeholder missing")
		}
		if strings.Contains(advForm, `<option value="on" selected>`) ||
			strings.Contains(advForm, `<option value="off" selected>`) {
			t.Error("unset toggle must not pretend a default on/off value")
		}
	})
}

// TestServerRestartStates — предупреждение о перезапуске (ТЗ §5): баннер
// флага RestartRequired, предупреждение и обязательный чекбокс restart_ack в
// форме Basic, ошибка err.server.restart_ack рендерится у чекбокса.
func TestServerRestartStates(t *testing.T) {
	banner := i18n.T(i18n.LangRU, "server.restart.banner")

	data := sampleServer(i18n.LangRU)
	if html := renderServerPage(t, i18n.LangRU, data); !strings.Contains(html, banner) {
		t.Error("restart_required banner missing")
	}
	data.RestartRequired = false
	if html := renderServerPage(t, i18n.LangRU, data); strings.Contains(html, banner) {
		t.Error("restart banner must follow the data flag")
	}

	// Чекбокс подтверждения обязателен в форме Basic всегда (иначе после
	// ошибки restart_ack пользователь не сможет подтвердить повторно).
	basicForm := extractForm(t, renderServerPage(t, i18n.LangRU, data), "/server/basic")
	mustContain(t, "server/restart-ack", basicForm, []string{
		`type="checkbox" name="restart_ack" value="1"`,
		i18n.T(i18n.LangRU, "server.restart.text"),
		i18n.T(i18n.LangRU, "server.restart.ack_label"),
	})

	data.Basic.Errors = map[string]string{
		"restart_ack": i18n.T(i18n.LangRU, "err.server.restart_ack"),
	}
	basicForm = extractForm(t, renderServerPage(t, i18n.LangRU, data), "/server/basic")
	mustContain(t, "server/restart-ack-error", basicForm, []string{
		`name="restart_ack" value="1" aria-invalid="true"` +
			` aria-describedby="err-basic-restart_ack"`,
		`id="err-basic-restart_ack"`,
		i18n.T(i18n.LangRU, "err.server.restart_ack"),
	})
}

// TestServerErrorsAndHPK — классы ошибок §11.2/§12 в представлении: валидация
// полей с echo основной формы, HPK-диалог с подтверждением confirm=regenerate
// и выраженным предупреждением, просмотр конфига только с масками (hidden).
func TestServerErrorsAndHPK(t *testing.T) {
	t.Run("basic-errors", func(t *testing.T) {
		data := sampleServer(i18n.LangRU)
		data.Basic.ListenPort = "99999" // echo введённого значения
		data.Basic.Errors = map[string]string{
			"listen_port": i18n.T(i18n.LangRU, "err.server.port"),
			"_form":       i18n.T(i18n.LangRU, "err.no_config"),
		}
		basicForm := extractForm(t, renderServerPage(t, i18n.LangRU, data), "/server/basic")
		mustContain(t, "server/basic-errors", basicForm, []string{
			`name="listen_port" value="99999" autocomplete="off" required` +
				` aria-invalid="true" aria-describedby="err-basic-listen_port"`,
			`id="err-basic-listen_port"`,
			i18n.T(i18n.LangRU, "err.server.port"),
			i18n.T(i18n.LangRU, "err.no_config"),
			`role="alert"`,
		})
	})

	t.Run("hpk-dialog", func(t *testing.T) {
		data := sampleServer(i18n.LangRU)
		data.HPK.Errors = map[string]string{
			"_form": i18n.T(i18n.LangRU, "err.hpk_confirm"),
		}
		html := renderServerPage(t, i18n.LangRU, data)
		warning := i18n.T(i18n.LangRU, "server.hpk.warning")
		mustContain(t, "server/hpk", html, []string{
			`id="hpk-dialog"`, `id="hpk-form"`, `action="/server/hpk"`,
			`name="confirm" value="regenerate"`, `form="hpk-form"`,
			`class="btn btn-destructive"`,
			`id="server-advanced" open`, // ошибки HPK открывают секцию
			i18n.T(i18n.LangRU, "server.hpk.status_set"),
			i18n.T(i18n.LangRU, "server.hpk.dialog_title"),
			i18n.T(i18n.LangRU, "server.hpk.confirm"),
			i18n.T(i18n.LangRU, "err.hpk_confirm"),
		})
		// Предупреждение видно и до отправки (у кнопки), и в диалоге.
		if n := strings.Count(html, warning); n < 2 {
			t.Errorf("HPK warning rendered %d times, want ≥2 (button + dialog)", n)
		}
		if strings.Contains(html, "<details class=\"card adv-details\" id=\"server-advanced\">") {
			t.Error("HPK errors must open the section that holds the HPK form")
		}
	})

	t.Run("config-masks", func(t *testing.T) {
		data := sampleServer(i18n.LangRU)
		data.ConfigOK = false
		data.Config = ""
		html := renderServerPage(t, i18n.LangRU, data)
		if strings.Contains(html, "(hidden)") {
			t.Error("no config view, but a hidden-mask line is rendered")
		}
		mustContain(t, "server/config-empty", html, []string{
			i18n.T(i18n.LangRU, "server.config.empty"),
		})
	})
}

// TestServerMutationFormsArePost — контракт §12/ТЗ §7.3: три мутации /server
// идут только POST-формами; HTMX и GET-формы на странице не используются.
func TestServerMutationFormsArePost(t *testing.T) {
	html := renderServerPage(t, i18n.LangRU, sampleServer(i18n.LangRU))

	actions := map[string]int{}
	tags := formTagRe.FindAllString(html, -1)
	// 4 формы страницы + logout в layout (base.html).
	if len(tags) != 5 {
		t.Fatalf("forms rendered = %d, want 5 (basic, advanced, hpk, dialog close, logout)", len(tags))
	}
	for _, tag := range tags {
		if strings.Contains(tag, `method="dialog"`) {
			if strings.Contains(tag, "action=") {
				t.Errorf("dialog form must not call the server: %s", tag)
			}
			continue
		}
		if !strings.Contains(tag, `method="post"`) {
			t.Errorf("mutation form must be POST: %s", tag)
		}
		if m := actionRe.FindStringSubmatch(tag); m != nil && strings.HasPrefix(m[1], "/server/") {
			actions[m[1]]++
		}
	}
	for _, want := range []string{"/server/basic", "/server/advanced", "/server/hpk"} {
		if actions[want] != 1 {
			t.Errorf("form action %s rendered %d times, want 1", want, actions[want])
		}
	}
	if len(actions) != 3 {
		t.Errorf("unexpected form actions: %v", actions)
	}
	if strings.Contains(html, `method="get"`) {
		t.Error("GET forms are forbidden")
	}
	if strings.Contains(html, "hx-get") || strings.Contains(html, "hx-post") {
		t.Error("server page must use plain POST forms, not HTMX mutations")
	}
}

// actionRe — значение action= у формы (проверка набора мутаций).
var actionRe = regexp.MustCompile(`action="([^"]+)"`)

func TestRenderFragment(t *testing.T) {
	s := newSite(t)
	var sb strings.Builder
	if err := s.RenderFragment(&sb, "dashboard-status", i18n.LangRU, sampleDashboard("ru")); err != nil {
		t.Fatal(err)
	}
	html := sb.String()
	mustContain(t, "fragment", html, []string{"grid-stats", "Последние события", "1.5 KiB"})
	if strings.Contains(html, "<!doctype") || strings.Contains(html, "<html") {
		t.Error("fragment must not contain the page layout")
	}
	if err := s.RenderFragment(&sb, "no-such", "ru", nil); err == nil {
		t.Error("unknown fragment must fail")
	}
	if err := s.Render(&sb, "no-such-page", "ru", nil); err == nil {
		t.Error("unknown page must fail")
	}
}

func TestRenderPageHeaders(t *testing.T) {
	s := newSite(t)
	rec := httptest.NewRecorder()
	data := sampleServer(i18n.LangRU)
	if err := s.RenderPage(rec, 200, PageServer, i18n.LangRU, data); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 {
		t.Errorf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("content-type = %q", ct)
	}
	// Ошибка рендера → пустой ответ, заголовки не отправлены.
	rec = httptest.NewRecorder()
	if err := s.RenderPage(rec, 200, "no-such", i18n.LangRU, data); err == nil {
		t.Fatal("expected error")
	}
	if rec.Body.Len() != 0 || rec.Result().Header.Get("Content-Type") != "" {
		t.Error("failed render must not write a partial response")
	}
}

var tKeyRe = regexp.MustCompile(`\{\{\s*t\s+"([^"]+)"`)
var tAnyRe = regexp.MustCompile(`\{\{\s*t\s+`)

// TestTemplateKeysExist — каждый {{t "key"}} существует в обоих каталогах,
// и все вызовы t — только со строковым литералом ключа (динамические ключи
// выпадают из проверки паритета, поэтому запрещены в шаблонах).
func TestTemplateKeysExist(t *testing.T) {
	checked := 0
	err := fs.WalkDir(assets, "templates", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := fs.ReadFile(assets, path)
		if err != nil {
			return err
		}
		src := string(raw)
		if n, m := len(tAnyRe.FindAllString(src, -1)), len(tKeyRe.FindAllString(src, -1)); n != m {
			t.Errorf("%s: %d t-calls but %d with literal keys (dynamic {{t}} forbidden)", path, n, m)
		}
		for _, key := range tKeyRe.FindAllStringSubmatch(src, -1) {
			checked++
			for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
				if !i18n.Has(lang, key[1]) {
					t.Errorf("%s: key %q missing in %q catalog", path, key[1], lang)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 50 {
		t.Errorf("too few t-keys checked: %d", checked)
	}
}

// TestPaletteHexes — точные hex обеих палитр ТЗ §9.2 присутствуют в CSS.
func TestPaletteHexes(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := strings.ToLower(string(raw))
	dark := []string{
		"#0a0a0f", "#12121a", "#1e1e2a", "#2a2a3a",
		"#c8c8d0", "#a0a0b0", "#6366f1", "#7c7ff7", "#8b5cf6",
	}
	light := []string{
		"#f5f7fb", "#ffffff", "#eef3f8", "#111827",
		"#64748b", "#d9e2ec", "#2563eb",
	}
	for _, hex := range append(append([]string{}, dark...), light...) {
		if !strings.Contains(css, hex) {
			t.Errorf("palette hex %s missing from panel.css", hex)
		}
	}
	// Тема system обязана работать через prefers-color-scheme без JS.
	if !strings.Contains(css, "prefers-color-scheme") {
		t.Error("system theme must use prefers-color-scheme")
	}
}

// TestStaticAssets — все обязательные ассеты встроены и правдоподобны:
// HTMX vendored, шрифты woff2, лицензии, иконки, JS.
func TestStaticAssets(t *testing.T) {
	must := []string{
		"static/vendor/htmx.min.js",
		"static/js/panel.js",
		"static/js/clients.js",
		"static/js/server.js",
		"static/js/monitoring.js",
		"static/css/panel.css",
		"static/fonts/InterVariable.woff2",
		"static/fonts/JetBrainsMonoVariable.woff2",
		"static/fonts/LICENSE-Inter.txt",
		"static/fonts/LICENSE-JetBrainsMono.txt",
		"static/svg/favicon.svg",
		"static/svg/dashboard.svg", "static/svg/clients.svg", "static/svg/server.svg",
		"static/svg/monitoring.svg", "static/svg/settings.svg", "static/svg/logout.svg",
		"static/svg/sun.svg", "static/svg/moon.svg", "static/svg/display.svg",
	}
	for _, name := range must {
		info, err := fs.Stat(assets, name)
		if err != nil {
			t.Errorf("missing asset %s: %v", name, err)
			continue
		}
		if info.Size() == 0 {
			t.Errorf("empty asset %s", name)
		}
	}
	for _, font := range []string{"static/fonts/InterVariable.woff2", "static/fonts/JetBrainsMonoVariable.woff2"} {
		raw, err := fs.ReadFile(assets, font)
		if err != nil {
			t.Fatal(err)
		}
		if string(raw[:4]) != "wOF2" {
			t.Errorf("%s: not a woff2 file (magic %q)", font, raw[:4])
		}
	}
	htmx, err := fs.ReadFile(assets, "static/vendor/htmx.min.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(htmx)
	// Маркеры именно HTMX 4.0.2: точка версии в бандле + точка входа + события htmx:*.
	if !strings.Contains(src, `"4.0.2"`) || !strings.Contains(src, "var htmx=") ||
		!strings.Contains(src, "htmx:before") || len(htmx) < 10_000 {
		t.Error("vendored htmx.min.js is not HTMX 4.0.2")
	}
}

// TestStaticHandler — монтируемый хендлер отдаёт файлы и закрывает листинг каталогов.
// Пути — как после http.StripPrefix("/static/", …), см. контракт.
func TestStaticHandler(t *testing.T) {
	s := newSite(t)

	rec := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/css/panel.css", nil)
	s.Static().ServeHTTP(rec, r)
	if rec.Code != 200 {
		t.Errorf("css status = %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	r = httptest.NewRequest("GET", "/", nil)
	s.Static().ServeHTTP(rec, r)
	if rec.Code != 404 {
		t.Errorf("directory listing must be 404, got %d", rec.Code)
	}
}

func TestNormalizeTheme(t *testing.T) {
	cases := map[string]string{
		"light": "light", "DARK": "dark", " system ": "system",
		"": "system", "blue": "system",
	}
	for in, want := range cases {
		if got := NormalizeTheme(in); got != want {
			t.Errorf("NormalizeTheme(%q) = %q, want %q", in, got, want)
		}
	}
}
