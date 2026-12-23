package web

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"amnezia-ui/internal/i18n"
)

// TestMain pins the server zone for deterministic clock labels: the clock
// helpers render in time.Local, which follows the host TZ otherwise.
func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

func newSite(t *testing.T) *Site {
	t.Helper()
	s, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func requireNode(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("skipping JavaScript behavior check; node is unavailable: %v", err)
	}
	return node
}

func TestClientsRegressionScenarios(t *testing.T) {
	node := requireNode(t)
	root, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}
	script := "../../tests/clients-regression.test.cjs"
	cmd := exec.Command(node, script)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clients regression scenarios failed: %v\n%s", err, out)
	} else {
		t.Logf("clients regression scenarios:\n%s", out)
	}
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

var markupTagRe = regexp.MustCompile(`<[^>]*>`)

// visibleText removes tags/attributes so tests can distinguish visible copy
// from title/sr-only text in the same block.
func visibleText(s string) string { return markupTagRe.ReplaceAllString(s, "") }

var classAttrRe = regexp.MustCompile(`class="([^"]*)"`)

// hasClass reports whether the first tag containing marker lists want in its
// class attribute. A tag without a class attribute has no classes.
func hasClass(t *testing.T, html, marker, want string) bool {
	t.Helper()
	for _, c := range strings.Fields(tagAttr(t, html, marker, "class")) {
		if c == want {
			return true
		}
	}
	return false
}

// monoClasses returns every class attribute in html that includes mono, so a
// test can assert which elements keep the mono face.
func monoClasses(html string) []string {
	var out []string
	for _, m := range classAttrRe.FindAllStringSubmatch(html, -1) {
		for _, c := range strings.Fields(m[1]) {
			if c == "mono" {
				out = append(out, m[1])
				break
			}
		}
	}
	return out
}

// sampleDashboard — репрезентативные данные: интерфейс поднят, факты заполнены.
// Каждая серия — 50 бакетов. 37 доступных точек системы раскладываются по
// номинальным 150 слотам в 13 правых столбцов (37–49), 37 сохранённых точек
// сети — по номинальным 60 слотам в 31 правый столбец (19–49); остальные
// столбцы — пустые (истории не было).
func sampleDashboard(lang string) DashboardData {
	b := NewBase(PageDashboard, lang, ThemeDark)
	b.Username = "admin"
	b.Flashes = []Flash{{Level: "success", Message: "ok"}}
	cpuBuckets := make([]ChartBucket, 50)
	ramBuckets := make([]ChartBucket, 50)
	rxBuckets := make([]ChartBucket, 50)
	txBuckets := make([]ChartBucket, 50)
	for i := range cpuBuckets {
		if i >= 37 {
			cpuBuckets[i] = ChartBucket{Available: true, Height: 8 + (i*13)%85}
			ramBuckets[i] = ChartBucket{Available: true, Height: 25 + (i*7)%70}
		}
		if i >= 19 {
			rxBuckets[i] = ChartBucket{Available: true, Height: 12 + (i*19)%80}
			txBuckets[i] = ChartBucket{Available: true, Height: 18 + (i*11)%78}
		}
	}
	traffic := TrafficStats{
		RXBytes: 1_050_000, TXBytes: 2_400_000, RxBps: 1_240_000, TxBps: 760_000,
		CountersOK: true, TotalsKnown: true, RateAvailable: true,
		At:     time.Date(2026, 11, 23, 21, 5, 0, 0, time.UTC),
		RateAt: time.Date(2026, 11, 23, 21, 5, 0, 0, time.UTC),
	}
	lastAt := time.Date(2026, 11, 23, 21, 5, 0, 0, time.UTC)
	return DashboardData{
		Base: b,
		Server: ServerState{
			InterfaceUp:    true,
			InterfaceKnown: true,
			Version:        "1.0.20261101",
			Uptime:         26*time.Hour + 3*time.Minute,
			Endpoint:       "vpn.example.org",
			Port:           "55424",
			Interface:      "awg0",
		},
		Traffic: traffic,
		Network: NetworkStats{
			TrafficStats: traffic,
			History: NetworkHistory{
				HistoryMeta: HistoryMeta{
					Points: 37,
					LastAt: lastAt,
				},
				AverageRxBps: 980_000, PeakRxBps: 1_240_000,
				AverageTxBps: 610_000, PeakTxBps: 760_000,
				RxBuckets: rxBuckets,
				TxBuckets: txBuckets,
			},
		},
		Clients: ClientCounts{Total: 5, Active: 2, Online: 3, RuntimeOK: true},
		Events: []EventItem{
			{Ts: time.Date(2026, 11, 23, 21, 5, 0, 0, time.UTC), Severity: "info", Message: "клиент создан"},
			{Ts: time.Date(2026, 11, 23, 21, 6, 0, 0, time.UTC), Severity: "warning", Message: "порог quota"},
			{Ts: time.Date(2026, 11, 23, 21, 7, 0, 0, time.UTC), Severity: "error", Message: "ошибка применения"},
		},
		System: SystemStats{
			CPU: CPUStats{
				Available: true, Percent: 12, Cores: 8,
				AveragePercent: 14, PeakPercent: 31, HistoryPoints: 37,
				LastAt:  lastAt,
				Buckets: cpuBuckets,
			},
			RAM: RAMStats{
				Available: true, UsedBytes: 1_300_000_000, TotalBytes: 3_200_000_000, Percent: 41,
				AverageBytes: 1_250_000_000, PeakBytes: 1_600_000_000, HistoryPoints: 37,
				LastAt:  lastAt,
				Buckets: ramBuckets,
			},
			Disk: DiskStats{Available: true, UsedBytes: 18_400_000_000, TotalBytes: 29_800_000_000, Percent: 62},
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
				AllowedIPs:    "10.8.1.5/32",
				RXBytes:       1536, TXBytes: 0, CountersOK: true,
				UploadBytes: 1536, DownloadBytes: 0,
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
		Interface:       ServerInterfaceForm{Name: "awg0", Address: "10.8.1.1/24", Port: "55424"},
		RestartRequired: true, RestartKnown: true, RuntimeOK: true,
		InterfaceKnown: true, InterfacePresent: true, ConfigOK: true,
		ExportEndpointSet: true, HPKSet: true,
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
		Interface: MonitorInterface{Known: true, Present: true, Name: "awg0", ListenPort: "55424", Peers: 3},
		Server: TrafficStats{
			RXBytes: 1536, TXBytes: 1_048_576,
			RxBps: 1_240_000, TxBps: 760, CountersOK: true, TotalsKnown: true, RateAvailable: true,
			At: time.Date(2026, 11, 24, 21, 5, 6, 0, time.UTC),
		},
		Clients: []MonitorRow{
			{
				ID: "0123456789abcdef", Name: "alice", VPNIP: "10.8.1.5",
				Enabled: true, PeerPresent: true, Online: true,
				HandshakeOK: true, LastHandshake: 60 * time.Second,
				UploadBytes: 1536, DownloadBytes: 1_048_576,
				UploadBps: 1_240_000, DownloadBps: 760, CountersOK: true, RateAvailable: true,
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

// extractTagBlock — фрагмент от тега, содержащего marker, до первого
// закрывающего тега closeTag после него. Годится для блоков без вложенных
// элементов того же имени (например, .row-delivery).
func extractTagBlock(t *testing.T, html, marker, closeTag string) string {
	t.Helper()
	at := strings.Index(html, marker)
	if at < 0 {
		t.Fatalf("marker %q not found", marker)
	}
	start := strings.LastIndex(html[:at], "<")
	end := strings.Index(html[at:], closeTag)
	if start < 0 || end < 0 {
		t.Fatalf("block %q is not closed by %q", marker, closeTag)
	}
	return html[start : at+end+len(closeTag)]
}

// tagAttr — значение атрибута attr в первом теге, содержащем marker.
// Пустая строка означает, что атрибута в теге нет.
func tagAttr(t *testing.T, html, marker, attr string) string {
	t.Helper()
	at := strings.Index(html, marker)
	if at < 0 {
		t.Fatalf("tag marker %q not found", marker)
	}
	start := strings.LastIndex(html[:at], "<")
	end := strings.Index(html[at:], ">")
	if start < 0 || end < 0 {
		t.Fatalf("tag with %q is not closed", marker)
	}
	tag := html[start : at+end+1]
	key := attr + `="`
	from := strings.Index(tag, key)
	if from < 0 {
		return ""
	}
	from += len(key)
	to := strings.Index(tag[from:], `"`)
	if to < 0 {
		t.Fatalf("attribute %q is not quoted in tag %q", attr, tag)
	}
	return tag[from : from+to]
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
			`id="err-confirm"`, `aria-invalid="true"`,
			`<code class="code-line">`,
			`docker exec amnezia-ui /opt/amnezia/bin/awg-panel bootstrap-token`,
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
			"1d 02h 03m", "1.24 Mbps", "0.76 Mbps",
			i18n.T(i18n.LangRU, "monitoring.online"), "3 / 5", "awg0 обнаружен",
			"21:05", "23.11 21:05",
			`title="Всего 5 · включено 2"`,
			`class="dash-status-strip"`, `href="/clients?status=online"`,
			`aria-label="Показать клиентов онлайн: 3 из 5"`,
			`<noscript><span class="dash-strip-value">3 / 5</span></noscript>`, "События", "Предупреждение", "Ошибка",
			`aria-current="page"`, "admin", "ok", // навигация, юзер, flash
		}},
		{PageClients, func(lang string) any { return sampleClients(lang) }, []string{
			// P3: ростер строк вместо 12-колоночной таблицы + форма создания
			// как диалог в тулбаре и экспорт ZIP ссылкой.
			`id="create"`, `id="clients-roster"`, `class="roster"`, `id="clients-bulk-actions"`, `class="manage-block manage-delete manage-zone"`,
			`data-client-row`, `action="/clients"`, `action="/clients/bulk"`, `href="/clients/zip"`,
			// Visible compact composition: headers + row values. Manage-only
			// fields have dedicated form tests and are not used as proof here.
			i18n.T(i18n.LangRU, "monitoring.col_client"),
			i18n.T(i18n.LangRU, "clients.col.status"),
			i18n.T(i18n.LangRU, "clients.col.last_handshake"),
			i18n.T(i18n.LangRU, "clients.col.traffic_kb"),
			i18n.T(i18n.LangRU, "clients.col.limits_quota"),
			i18n.T(i18n.LangRU, "clients.col.actions"),
			`data-qr="/clients/0123456789abcdef/qr"`,
			`href="/clients/0123456789abcdef/conf"`,
			`data-vpn="/clients/0123456789abcdef/vpn"`,
			"alice", "10.8.1.5", "1m", "&lt;0.01",
			"онлайн", "Отключён",
			// Видимые лимиты скорости и квота: единица один раз на пару.
			"↓ 20 / ↑ 5 Mbps", "4.2 / 5 GB", "84%",
			`id="qr-dialog"`, `id="vpn-dialog"`, `method="post"`,
		}},
		{PageServer, func(lang string) any { return sampleServer(lang) }, []string{
			`action="/server/basic"`, `action="/server/advanced"`, `action="/server/hpk"`,
			`name="listen_port"`, `name="address"`, `name="mtu"`, `name="dns"`,
			`name="endpoint"`, `name="restart_ack" value="1"`, `name="compatibility_ack" value="1"`,
			// B4: шлюз HPK — видимый обязательный чекбокс, не hidden input.
			`type="checkbox" name="confirm" value="regenerate" required`,
			i18n.T(i18n.LangRU, "server.basic"), i18n.T(i18n.LangRU, "server.advanced"),
			i18n.T(i18n.LangRU, "server.diag.title"),
			// P4: полоса готовности и группы основной формы.
			i18n.T(i18n.LangRU, "server.ready.title"),
			i18n.T(i18n.LangRU, "server.ready.config_found"),
			i18n.T(i18n.LangRU, "server.ready.iface_ok"),
			i18n.T(i18n.LangRU, "server.ready.export_endpoint_set"),
			i18n.T(i18n.LangRU, "server.ready.restart_required"),
			i18n.T(i18n.LangRU, "server.group.publish"),
			i18n.T(i18n.LangRU, "awg.interface"),
			"vpn.example.org:55424", "1.0.20261101", "PrivateKey = (hidden)",
		}},
		{PageMonitoring, func(lang string) any { return sampleMonitoring(lang) }, []string{
			`id="mon-updated"`, "21:05:06", "awg0", "55424",
			"1 / 2", "1m", "&lt;0.01 MB", "1.05 MB", "1.24 Mbps", "&lt;0.01 Mbps",
			"Точек: 3 · интервал 5 с", `id="mon-chart"`, `data-interval="5"`,
			"График доступен с JavaScript.",
			"График скорости сервера, 24.11 21:04–24.11 21:05, отправка/получение, Mbps",
			"Отправка", "Получение", "Скорость", "Пик", "Последнее",
			i18n.T(i18n.LangRU, "monitoring.online"),
			`src="/static/js/monitoring.js"`, `data-mon-row`,
			"10.8.1.5", "Клиенты", "Клиент", "Последнее рукопожатие", "Трафик",
			`class="mon-strip"`, "онлайн", "Отключён",
			`<noscript><a class="btn btn-secondary btn-sm" id="mon-refresh" href="/monitoring">` + i18n.T(i18n.LangRU, "monitoring.refresh") + `</a></noscript>`,
			`href="/clients#manage-0123456789abcdef"`, `id="mon-client-0123456789abcdef"`, `class="chart-details"`,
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
			`id="err-new-password"`, `id="settings-password" open`, `id="settings-restore-form"`,
			// PR3-B: the password summary now pairs the login with the
			// "Change password…" affordance; the disclosure still opens on
			// errors (settings.password_open is no longer the visible label).
			`<summary class="settings-password-summary">`,
			`<span class="settings-password-open">` + i18n.T(i18n.LangRU, "settings.password_change") + `</span>`,
			`<summary>Выбрать резервную копию</summary>`,
			// Форма настроек мониторинга (контракт §14): только POST.
			`<form class="form" method="post" action="/settings/monitoring" data-submit-pending="` + i18n.T(i18n.LangRU, "action.pending") + `">`,
			// Форма настроек мониторинга (контракт §14).
			`action="/settings/monitoring"`, `name="online_threshold_seconds"`,
			`name="metrics_retention_hours"`, `name="metrics_max_points"`,
			`name="events_retention_hours"`, `name="events_max_items"`,
			`value="180"`, `value="50000"`, `value="5000"`,
			"Диапазон 5–86400, по умолчанию 180.",
			// P4: секции по намерению, тема/язык и danger zone восстановления.
			i18n.T(i18n.LangRU, "settings.section.account"),
			i18n.T(i18n.LangRU, "settings.section.appearance"),
			i18n.T(i18n.LangRU, "settings.mon.legend_data"),
			i18n.T(i18n.LangRU, "settings.restore_consequence"),
			`class="settings-page"`,
			`class="settings-row"`,
			`class="danger-zone settings-section settings-span settings-restore"`,
			`data-theme-set="system"`,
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

// TestShellStructure — каркас: sidebar/nav-ориентиры, порядок пунктов,
// закреплённые Settings, нижний аккаунт, skip link и минимальная auth-оболочка.
func TestShellStructure(t *testing.T) {
	s := newSite(t)
	render := func(page, lang string, data any) string {
		t.Helper()
		var sb strings.Builder
		if err := s.Render(&sb, page, lang, data); err != nil {
			t.Fatalf("%s/%s: %v", page, lang, err)
		}
		return sb.String()
	}

	html := render(PageDashboard, i18n.LangRU, sampleDashboard(i18n.LangRU))
	mustContain(t, "shell", html, []string{
		`class="app-sidebar"`, `class="app-nav" aria-label="Основная навигация"`,
		`class="nav-primary"`, `class="nav-settings"`, `class="app-main"`,
		`class="page-container"`, `class="app-foot"`,
		`class="skip-link" href="#main"`, `id="main" tabindex="-1"`,
		`action="/logout"`, "admin",
		`href="/dashboard" aria-current="page"`,
	})
	if got := strings.Count(html, `aria-current="page"`); got != 1 {
		t.Errorf("aria-current count = %d, want exactly the active section", got)
	}

	start := strings.Index(html, `class="nav-primary"`)
	if start < 0 {
		t.Fatal("nav-primary missing")
	}
	nav := html[start:]
	order := []string{
		`href="/dashboard"`, `href="/clients"`, `href="/server"`,
		`href="/monitoring"`, `href="/settings"`,
	}
	last := -1
	for _, token := range order {
		idx := strings.Index(nav, token)
		if idx < 0 {
			t.Fatalf("nav item missing: %s", token)
		}
		if idx <= last {
			t.Errorf("nav item out of order: %s", token)
		}
		last = idx
	}
	if strings.Index(nav, `class="nav-settings"`) < strings.Index(nav, `href="/monitoring"`) {
		t.Error("Settings must follow the primary nav group")
	}
	if strings.Index(html, `class="app-foot"`) < strings.Index(html, `class="nav-settings"`) {
		t.Error("account foot must follow the pinned Settings item")
	}

	settings := SettingsData{Base: NewBase(PageSettings, i18n.LangRU, ThemeLight)}
	settings.Username = "admin"
	settingsHTML := render(PageSettings, i18n.LangRU, settings)
	if !strings.Contains(settingsHTML, `href="/settings" aria-current="page"`) {
		t.Error("Settings link must carry aria-current on the Settings page")
	}
	if strings.Contains(settingsHTML, `href="/dashboard" aria-current="page"`) {
		t.Error("Dashboard link must not be current on the Settings page")
	}

	login := LoginData{Base: NewBase(PageLogin, i18n.LangRU, ThemeSystem)}
	loginHTML := render(PageLogin, i18n.LangRU, login)
	mustContain(t, "minimal-shell", loginHTML, []string{
		`class="is-minimal"`, `class="page-container"`, `class="auth-card panel"`,
		`action="/login"`,
	})
	if strings.Contains(loginHTML, `class="app-sidebar"`) {
		t.Error("auth pages must not render the application sidebar")
	}
}

// TestSharedStateVocabulary — словарь состояний существует в обоих языках и
// каждый вариант имеет визуальную точку .status; подпись несёт смысл.
func TestSharedStateVocabulary(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	states := []string{
		"ok", "degraded", "unknown", "absent", "stale",
		"partial", "unconfigured", "offline", "disabled", "no_data",
	}
	for _, state := range states {
		key := "state." + state
		for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
			if !i18n.Has(lang, key) {
				t.Errorf("missing %s in %s catalog", key, lang)
			}
			if strings.TrimSpace(i18n.T(lang, key)) == "" {
				t.Errorf("%s/%s is empty", lang, key)
			}
		}
		if !strings.Contains(css, ".status-"+strings.ReplaceAll(state, "_", "-")+"::before") {
			t.Errorf("missing .status-%s dot variant in panel.css", state)
		}
	}
}

// TestSetupTokenHintUsesCLICommand — подсказка содержит правильную команду и
// объясняет, как использовать нестандартное имя контейнера.
func TestSetupTokenHintUsesCLICommand(t *testing.T) {
	const command = "docker exec amnezia-ui /opt/amnezia/bin/awg-panel bootstrap-token"
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		hint := i18n.T(lang, "setup.token_hint")
		if !strings.Contains(hint, command) {
			t.Errorf("%s: token hint does not contain the CLI command: %q", lang, hint)
		}
		if !strings.Contains(hint, "CONTAINER_NAME") || !strings.Contains(hint, "amnezia-ui") {
			t.Errorf("%s: token hint does not explain custom container names: %q", lang, hint)
		}
		if strings.Contains(hint, "docker logs") {
			t.Errorf("%s: token hint still points at docker logs", lang)
		}
	}
}

// renderDashboardPage — рендер /dashboard для проверки состояний.
func renderDashboardPage(t *testing.T, data DashboardData) string {
	t.Helper()
	var sb strings.Builder
	if err := newSite(t).Render(&sb, PageDashboard, data.Lang, data); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestDashboardFactsAbsent — негативное состояние: интерфейс не поднят,
// факты пусты; нули счётчиков при CountersOK=false не выдаются за факту
// (отсутствие опроса ≠ отсутствие трафика, §3.4), а отсутствие интерфейса не
// объявляется доказанной аварией AWG.
func TestDashboardFactsAbsent(t *testing.T) {
	data := DashboardData{Base: NewBase(PageDashboard, i18n.LangEN, ThemeLight)}
	data.Server.InterfaceKnown = true
	html := renderDashboardPage(t, data)
	mustContain(t, "dashboard/empty", html, []string{
		"awg0 not detected",
		"Total 0 · enabled 0", "No polling",
		"Traffic unavailable", "Counters have not been polled yet",
		"No events yet.", "Not configured", `href="/server"`,
	})
	for _, forbidden := range []string{"AWG down", "AWG is down", "not working"} {
		if strings.Contains(html, forbidden) {
			t.Errorf("absent interface must not claim a proven failure: %q", forbidden)
		}
	}
	if strings.Contains(html, "0 bps") || strings.Contains(html, "0 Mbps") {
		t.Error("unpolled traffic counters must not render as zero values")
	}
	if strings.Count(html, "—") < 4 {
		t.Errorf("expected placeholder dashes for empty facts, got %d", strings.Count(html, "—"))
	}
}

func TestDashboardInterfaceUnknownIsNotReportedAbsent(t *testing.T) {
	for _, tc := range []struct{ lang, want string }{
		{i18n.LangRU, "Состояние awg0 неизвестно"},
		{i18n.LangEN, "awg0 status unknown"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			data := sampleDashboard(tc.lang)
			data.Server.InterfaceUp = false
			data.Server.InterfaceKnown = false
			var b strings.Builder
			if err := newSite(t).RenderFragment(&b, "dashboard-status", tc.lang, data); err != nil {
				t.Fatal(err)
			}
			html := b.String()
			if !strings.Contains(html, tc.want) {
				t.Fatalf("fragment does not report unknown: %q", html)
			}
			if strings.Contains(html, "not detected") || strings.Contains(html, "не обнаружен") {
				t.Fatalf("unknown probe was presented as confirmed absence: %q", html)
			}
			page := renderDashboardPage(t, data)
			if !strings.Contains(page, tc.want) || strings.Contains(page, "not detected") || strings.Contains(page, "не обнаружен") {
				t.Fatalf("initial page did not preserve unknown status: %q", page)
			}
		})
	}
}

// TestDashboardStatusStripCompact — strip carries only interface/online/rates/
// time; port and endpoint live in system details; totals stay in a title.
func TestDashboardStatusStripCompact(t *testing.T) {
	html := renderDashboardPage(t, sampleDashboard(i18n.LangRU))
	at := strings.Index(html, `<div class="dash-status-strip"`)
	if at < 0 {
		t.Fatal("dashboard status strip not found")
	}
	end := strings.Index(html[at:], "</div>")
	if end < 0 {
		t.Fatal("dashboard status strip is not closed")
	}
	strip := html[at : at+end+len("</div>")]
	visible := visibleText(strip)

	mustContain(t, "dashboard/strip/visible", visible, []string{
		"awg0 обнаружен", i18n.T(i18n.LangRU, "monitoring.online"), "3 / 5", "21:05", "1.24 Mbps", "0.76 Mbps",
	})
	for _, gone := range []string{
		"Всего", "включено", "ПОРТ", "ENDPOINT", "55424", "vpn.example.org", "Данные на",
	} {
		if strings.Contains(visible, gone) {
			t.Errorf("dashboard strip must not visibly contain %q", gone)
		}
	}
	mustContain(t, "dashboard/strip/hidden", strip, []string{
		`title="Всего 5 · включено 2"`,
		`<time datetime="2026-11-23T21:05:00Z" data-clock="hm"`,
		`data-clock-at="2026-11-23T21:05:00Z" data-clock-title="hms"`,
		`title="21:05:00 (UTC)">21:05 (UTC)</time>`,
	})
	// PR4-A: скорости и время полосы - числа в sans с tabular-nums; mono
	// остаётся идентификаторам (интерфейс, порт, endpoint) в деталях системы.
	if got := monoClasses(strip); len(got) != 0 {
		t.Errorf("dashboard strip numbers must not use mono: %v", got)
	}
	mustContain(t, "dashboard/system/details", html, []string{
		`<dt>Endpoint</dt>`,
		`vpn.example.org`,
		`<a class="system-edit" href="/server#endpoint-field">` + i18n.T(i18n.LangRU, "dash.edit") + `</a>`,
		`<dt>Порт</dt>`,
		`55424`,
	})
}

// TestDashboardEndpointLinks — system details edit the public endpoint in
// place when set; an empty endpoint keeps the existing configure link.
func TestDashboardEndpointLinks(t *testing.T) {
	with := sampleDashboard(i18n.LangRU)
	html := renderDashboardPage(t, with)
	mustContain(t, "dashboard/endpoint-set", html, []string{
		`vpn.example.org`,
		`href="/server#endpoint-field"`,
		i18n.T(i18n.LangRU, "dash.edit"),
	})
	if strings.Contains(html, `href="/server">`+i18n.T(i18n.LangRU, "dash.configure")+`</a>`) {
		t.Error("set endpoint must not keep the empty-state configure link")
	}

	empty := sampleDashboard(i18n.LangRU)
	empty.Server.Endpoint = ""
	html = renderDashboardPage(t, empty)
	mustContain(t, "dashboard/endpoint-empty", html, []string{
		i18n.T(i18n.LangRU, "dash.endpoint_unset"),
		`<a href="/server">` + i18n.T(i18n.LangRU, "dash.configure") + `</a>`,
	})
	if strings.Contains(html, `href="/server#endpoint-field"`) {
		t.Error("empty endpoint must not render the edit link")
	}
	if strings.Contains(html, i18n.T(i18n.LangRU, "dash.edit")) {
		t.Error("empty endpoint must not render the edit label")
	}

	en := sampleDashboard(i18n.LangEN)
	enHTML := renderDashboardPage(t, en)
	mustContain(t, "dashboard/endpoint-en", enHTML, []string{
		`<a class="system-edit" href="/server#endpoint-field">Edit</a>`,
	})
}

// TestDashboardTrafficTruthfulness — свежий/устаревший/неопрошенный трафик и
// недоступный опрос клиентов различаются словами, а не нулями.
func TestDashboardTrafficTruthfulness(t *testing.T) {
	s := newSite(t)
	render := func(data DashboardData) string {
		t.Helper()
		var sb strings.Builder
		if err := s.Render(&sb, PageDashboard, data.Lang, data); err != nil {
			t.Fatalf("Render: %v", err)
		}
		return sb.String()
	}

	t.Run("fresh", func(t *testing.T) {
		html := render(sampleDashboard(i18n.LangEN))
		mustContain(t, "dashboard/fresh", html, []string{
			`title="21:05:00 (UTC)"`, ">21:05 (UTC)</time>", "1.24 Mbps", "0.76 Mbps",
		})
		if strings.Contains(html, "Data at 21:05:00") {
			t.Error("dashboard strip must show time only, not a data-at lede")
		}
		if strings.Contains(html, "Data is stale") || strings.Contains(html, "Traffic unavailable") {
			t.Error("fresh counters must not be marked stale or unavailable")
		}
	})

	t.Run("stale-last-known", func(t *testing.T) {
		data := sampleDashboard(i18n.LangEN)
		data.Traffic.CountersOK = false
		data.Traffic.RateAvailable = false
		data.Traffic.RateAt = time.Date(2026, 11, 23, 21, 5, 0, 0, time.UTC)
		html := render(data)
		mustContain(t, "dashboard/stale", html, []string{
			"Data is stale", "Last successful sample: 21:05:00 (UTC)",
		})
		if strings.Contains(html, "Data at 21:05:00") {
			t.Error("stale counters must not be presented as fresh")
		}
		stripAt := strings.Index(html, `class="dash-status-strip"`)
		if stripAt < 0 {
			t.Fatal("dashboard strip not found")
		}
		stripEnd := strings.Index(html[stripAt:], "</div>")
		if stripEnd < 0 || strings.Contains(html[stripAt:stripAt+stripEnd], "<time") {
			t.Error("stale dashboard strip must not render the fresh-time item")
		}
	})

	// смешанное состояние: ровно один успешный опрос (At ненулевой), затем
	// сбои (CountersOK=false), окно скорости так и не сложилось (RateAt=0) —
	// это stale, а не «счётчики ещё не опрошены» (§5).
	t.Run("stale-after-single-sample", func(t *testing.T) {
		data := sampleDashboard(i18n.LangEN)
		data.Traffic.CountersOK = false
		data.Traffic.RateAvailable = false
		data.Traffic.RateAt = time.Time{}
		html := render(data)
		mustContain(t, "dashboard/stale-single-sample", html, []string{
			"Data is stale", "Last successful sample: 21:05:00 (UTC)",
		})
		if strings.Contains(html, "Counters have not been polled yet") ||
			strings.Contains(html, "Traffic unavailable") {
			t.Error("a succeeded poll then failures must be stale, not unpolled")
		}
	})

	t.Run("never-polled", func(t *testing.T) {
		data := sampleDashboard(i18n.LangEN)
		data.Traffic.CountersOK = false
		data.Traffic.RateAvailable = false
		data.Traffic.At = time.Time{}
		data.Traffic.RateAt = time.Time{}
		html := render(data)
		mustContain(t, "dashboard/never-polled", html, []string{
			"Traffic unavailable", "Counters have not been polled yet",
		})
		for _, zero := range []string{"0 bps", "0 Mbps", "Data is stale"} {
			if strings.Contains(html, zero) {
				t.Errorf("never-polled counters must not render %q", zero)
			}
		}
		stripAt := strings.Index(html, `class="dash-status-strip"`)
		if stripAt < 0 {
			t.Fatal("dashboard strip not found")
		}
		stripEnd := strings.Index(html[stripAt:], "</div>")
		if stripEnd < 0 || strings.Contains(html[stripAt:stripAt+stripEnd], "<time") {
			t.Error("never-polled dashboard strip must not render the fresh-time item")
		}
	})

	t.Run("fresh-counters-without-rate-window", func(t *testing.T) {
		data := sampleDashboard(i18n.LangEN)
		data.Traffic.CountersOK = true
		data.Traffic.RateAvailable = false
		html := render(data)
		mustContain(t, "dashboard/rate-baseline", html, []string{"Traffic unavailable"})
		if strings.Contains(html, "0 Mbps") || strings.Contains(html, "0 bps") ||
			strings.Contains(html, "Data is stale") ||
			strings.Contains(html, "Counters have not been polled yet") {
			t.Error("fresh counters without a rate window must be unavailable, not zero or stale")
		}
	})

	t.Run("clients-no-poll", func(t *testing.T) {
		data := sampleDashboard(i18n.LangEN)
		data.Clients.RuntimeOK = false
		data.Clients.Online = 0
		html := render(data)
		mustContain(t, "dashboard/clients-no-poll", html, []string{
			"Total 5 · enabled 2", "No polling",
		})
		if strings.Contains(html, "Online 0") || strings.Contains(html, "0 / 5") {
			t.Error("unavailable client polling must not be presented as zero online")
		}
	})
}

// TestDashboardDirectionFrame — the status strip keeps the client frame
// Upload (RX) ↑ / Download (TX) ↓; the removed Traffic-now card must not
// reappear, and no duplicate rates/totals remain.
func TestDashboardDirectionFrame(t *testing.T) {
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		for key, frame := range map[string]string{
			"monitoring.total_upload":   i18n.T(lang, "traffic.upload"),
			"monitoring.total_download": i18n.T(lang, "traffic.download"),
		} {
			if got := i18n.T(lang, key); !strings.Contains(strings.ToLower(got), strings.ToLower(frame)) {
				t.Errorf("%s/%s = %q, want the unified frame %q", lang, key, got, frame)
			}
		}
	}

	var sb strings.Builder
	if err := newSite(t).RenderFragment(&sb, "dashboard-status", i18n.LangRU, sampleDashboard("ru")); err != nil {
		t.Fatal(err)
	}
	html := sb.String()
	mustContain(t, "dashboard/strip-rates", html, []string{
		`class="dash-status-strip"`,
		`title="Отправка (RX) / Получение (TX)"`,
		`<span class="sr-only">` + i18n.T(i18n.LangRU, "traffic.upload") + `: </span><span aria-hidden="true">↑</span> 1.24 Mbps · <span class="sr-only">` + i18n.T(i18n.LangRU, "traffic.download") + `: </span><span aria-hidden="true">↓</span> 0.76 Mbps`,
	})
	for _, gone := range []string{`class="dash-traffic"`, `class="dash-rates"`, "Общая отправка (RX)", "Общее получение (TX)", `class="dash-grid"`, "dash.traffic_now", "Трафик сейчас"} {
		if strings.Contains(html, gone) {
			t.Errorf("dashboard must not retain removed traffic card content %q", gone)
		}
	}
	if strings.Contains(html, "1.24 Mbps ↓") || strings.Contains(html, "0.76 Mbps ↑") {
		t.Error("interface frame (Receive ↓ / Send ↑) must not reappear on the dashboard")
	}
}

// TestDashboardStatusFragmentContract — #42: the polled fragment must keep
// the exact structural contract panel.js validates before swapping
// (single .dash-stack root containing .dash-status-strip,
// #dash-metrics-title and #dash-events-title). A template rename/removal
// would make every poll look invalid and freeze the dashboard stale.
func TestDashboardStatusFragmentContract(t *testing.T) {
	var sb strings.Builder
	if err := newSite(t).RenderFragment(&sb, "dashboard-status", i18n.LangRU, sampleDashboard(i18n.LangRU)); err != nil {
		t.Fatal(err)
	}
	html := strings.TrimSpace(sb.String())
	if !strings.HasPrefix(html, `<div class="dash-stack">`) {
		t.Errorf("fragment must start with the single .dash-stack root, got %.60q", html)
	}
	if !strings.HasSuffix(html, "</div>") {
		t.Errorf("fragment must end with the .dash-stack root close, got tail %.60q", html[len(html)-60:])
	}
	if got := strings.Count(html, `class="dash-stack"`); got != 1 {
		t.Errorf(".dash-stack roots = %d, want exactly 1", got)
	}
	order := []string{`class="dash-stack"`, `class="dash-status-strip"`, `id="dash-metrics-title"`, `id="dash-events-title"`}
	last := -1
	for _, marker := range order {
		at := strings.Index(html, marker)
		if at < 0 || at <= last && marker != order[0] {
			t.Fatalf("fragment contract marker %q missing or out of order (at=%d after=%d)", marker, at, last)
		}
		if at > last {
			last = at
		}
	}
}

// dashboardMetrics extracts the metrics block between the status strip and the
// events card from a rendered dashboard fragment/page.
func dashboardMetrics(t *testing.T, html string) string {
	t.Helper()
	start := strings.Index(html, `<div class="dash-metrics"`)
	if start < 0 {
		t.Fatal("dashboard metrics block not found")
	}
	end := strings.Index(html[start:], `<section class="card dash-events"`)
	if end < 0 {
		t.Fatal("dashboard metrics block is not followed by events")
	}
	return html[start : start+end]
}

// dashboardMetricCard extracts one card by its aria-labelledby target.
func dashboardMetricCard(t *testing.T, block, id string) string {
	t.Helper()
	at := strings.Index(block, `aria-labelledby="`+id+`"`)
	if at < 0 {
		t.Fatalf("metric card %s not found", id)
	}
	start := strings.LastIndex(block[:at], "<article")
	end := strings.Index(block[at:], "</article>")
	if start < 0 || end < 0 {
		t.Fatalf("metric card %s is not a closed article", id)
	}
	return block[start : at+end+len("</article>")]
}

// TestDashboardMetricsStructure — variant A (user decision 2026-12-09):
// status strip → one metrics group with the visible dash.resources label and a
// disk line → three cards CPU/RAM/Network → events → system details. Charts are
// server-rendered dense 50-bucket + coarse 25-bucket bars with no JS and no new
// tab stops.
func TestDashboardMetricsStructure(t *testing.T) {
	html := renderDashboardPage(t, sampleDashboard(i18n.LangRU))
	block := dashboardMetrics(t, html)
	mustContain(t, "dashboard/metrics", block, []string{
		`role="group" aria-labelledby="dash-metrics-title"`,
		`<h2 class="dash-metrics-title" id="dash-metrics-title">Ресурсы сервера</h2>`,
		`<span class="dash-disk-label" id="dash-disk-label">Диск</span>`,
		`<span class="dash-disk-value">62%</span>`,
		`<progress class="dash-disk-meter" max="100" value="62" aria-labelledby="dash-disk-label">`,
		`<span class="dash-disk-total">18.4 / 29.8 GB</span>`,
		`<article class="dash-metric-card dash-metric-card--cpu" aria-labelledby="dash-metric-cpu">`,
		`<h3 class="dash-metric-label" id="dash-metric-cpu">ЦП</h3>`,
		`<span class="dash-metric-cap">Ядер: 8</span>`,
		`<div class="dash-metric-value">12%</div>`,
		`<span>сред. 14% · пик 31%</span>`,
		`<article class="dash-metric-card dash-metric-card--ram" aria-labelledby="dash-metric-ram">`,
		`<h3 class="dash-metric-label" id="dash-metric-ram">ОЗУ</h3>`,
		`<span class="dash-metric-cap">1.3 / 3.2 GB</span>`,
		`<div class="dash-metric-value">41%</div>`,
		`<span>сред. 1.25 GB · пик 1.6 GB</span>`,
		`<article class="dash-metric-card dash-metric-card--network" aria-labelledby="dash-metric-network">`,
		`<h3 class="dash-metric-label" id="dash-metric-network">Сеть</h3>`,
		`<span class="dash-metric-cap" title="Отправка (RX): 1.05 MB · Получение (TX): 2.4 MB">awg0</span>`,
		`<div class="dash-metric-value dash-metric-value-net"><span class="dash-net-rate"><span class="sr-only">Отправка (RX): </span><span aria-hidden="true">↑</span> 1.24 Mbps</span><span class="dash-net-sep" aria-hidden="true">·</span><span class="dash-net-rate"><span class="sr-only">Получение (TX): </span><span aria-hidden="true">↓</span> 0.76 Mbps</span></div>`,
		`<span><span class="sr-only">Отправка (RX): </span><span aria-hidden="true">↑</span> сред. 0.98 Mbps · пик 1.24 Mbps</span>`,
		`<span><span class="sr-only">Получение (TX): </span><span aria-hidden="true">↓</span> сред. 0.61 Mbps · пик 0.76 Mbps</span>`,
		`title="Доступных точек: 37 · последняя точка: 21:05:00 (UTC)"`,
		`title="Сохранённых точек: 37 · последняя точка: 21:05:00 (UTC)"`,
	})

	// Structure/order: strip stays first, then metrics, events, system details.
	strip := strings.Index(html, `class="dash-status-strip"`)
	metrics := strings.Index(html, `class="dash-metrics"`)
	events := strings.Index(html, `class="card dash-events"`)
	system := strings.Index(html, `class="disclosure system-details"`)
	if strip < 0 || metrics < 0 || events < 0 || system < 0 ||
		!(strip < metrics && metrics < events && events < system) {
		t.Errorf("dashboard order must be strip → metrics → events → system, got %d/%d/%d/%d",
			strip, metrics, events, system)
	}
	cpu := strings.Index(block, `id="dash-metric-cpu"`)
	ram := strings.Index(block, `id="dash-metric-ram"`)
	network := strings.Index(block, `id="dash-metric-network"`)
	if cpu < 0 || ram < 0 || network < 0 || !(cpu < ram && ram < network) {
		t.Errorf("metric order must be CPU → RAM → Network, got %d/%d/%d", cpu, ram, network)
	}
	if got := strings.Count(block, `<article class="dash-metric-card`); got != 3 {
		t.Errorf("metrics must contain exactly three cards, got %d", got)
	}
	if got := strings.Count(block, `dash-chart--dense`); got != 3 {
		t.Errorf("CPU, RAM and Network must each contain one dense chart, got %d", got)
	}
	if got := strings.Count(block, `dash-chart--coarse`); got != 3 {
		t.Errorf("CPU, RAM and Network must each contain one coarse chart, got %d", got)
	}
	if got := strings.Count(block, `class="dash-chart dash-chart-net`); got != 2 {
		t.Errorf("network must contain dense and coarse two-row charts, got %d", got)
	}
	bars := strings.Count(block, `class="dash-chart-bar"`) + strings.Count(block, `class="dash-chart-bar `)
	if bars != 300 {
		t.Errorf("charts must render 50+25 CPU, 50+25 RAM and 2×(50+25) network bars, got %d", bars)
	}
	if got := strings.Count(block, `title="Доступных точек: 37 · последняя точка: 21:05:00 (UTC)"`); got != 2 {
		t.Errorf("CPU/RAM available-sample titles = %d, want 2", got)
	}
	if got := strings.Count(block, `title="Сохранённых точек: 37 · последняя точка: 21:05:00 (UTC)"`); got != 1 {
		t.Errorf("network stored-sample titles = %d, want 1", got)
	}
	if got := strings.Count(block, "<progress"); got != 1 {
		t.Errorf("only the disk line carries a progress meter, got %d", got)
	}
	for _, forbidden := range []string{"dash-resources", "dash-resource", "aria-live", "tabindex", "<a ", "<button", "<input", "<select", "<textarea", "box-shadow"} {
		if strings.Contains(block, forbidden) {
			t.Errorf("metrics block must not contain %q", forbidden)
		}
	}
	if strings.Contains(html, "dash-resources") {
		t.Error("old .dash-resources band must be removed")
	}

	// The block lives in the 10s polled fragment, not only in the page shell.
	var fragment strings.Builder
	if err := newSite(t).RenderFragment(&fragment, "dashboard-status", i18n.LangRU, sampleDashboard(i18n.LangRU)); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "dashboard/metrics/fragment", dashboardMetrics(t, fragment.String()), []string{
		`class="dash-metrics"`, `id="dash-metric-network"`, `value="62"`, `awg0`,
	})

	en := dashboardMetrics(t, renderDashboardPage(t, sampleDashboard(i18n.LangEN)))
	mustContain(t, "dashboard/metrics-en", en, []string{
		`aria-labelledby="dash-metrics-title"`,
		`id="dash-metrics-title">Server resources</h2>`,
		`id="dash-metric-cpu">CPU</h3>`,
		`id="dash-metric-ram">RAM</h3>`,
		`id="dash-metric-network">Network</h3>`,
		`<span class="dash-metric-cap">Cores: 8</span>`,
		`<span>avg 14% · pk 31%</span>`,
		`<span class="sr-only">Upload (RX): </span>`,
		`<span class="sr-only">Download (TX): </span>`,
	})
}

// TestDashboardMetricsStates — current values only when Available/RateAvailable;
// measured zero stays distinct from missing buckets; averages never fake a zero.
func TestDashboardMetricsStates(t *testing.T) {
	renderBlock := func(t *testing.T, data DashboardData) string {
		t.Helper()
		return dashboardMetrics(t, renderDashboardPage(t, data))
	}
	renderCard := func(t *testing.T, data DashboardData, id string) string {
		t.Helper()
		return dashboardMetricCard(t, renderBlock(t, data), id)
	}
	check := func(t *testing.T, name, html string, want, gone []string) {
		t.Helper()
		mustContain(t, name, html, want)
		for _, g := range gone {
			if strings.Contains(html, g) {
				t.Errorf("%s must not contain %q", name, g)
			}
		}
	}

	type metricCase struct {
		name     string
		lang     string
		card     string
		mutate   func(*DashboardData)
		want     []string
		gone     []string
		zeroBars int
	}
	for _, tc := range []metricCase{
		{
			name: "cpu-zero", lang: i18n.LangRU, card: "dash-metric-cpu",
			mutate: func(d *DashboardData) {
				d.System.CPU.Percent, d.System.CPU.AveragePercent, d.System.CPU.PeakPercent = 0, 0, 0
				for i := range d.System.CPU.Buckets {
					d.System.CPU.Buckets[i] = ChartBucket{Available: true}
				}
			},
			want:     []string{`<div class="dash-metric-value">0%</div>`, `<span>сред. 0% · пик 0%</span>`},
			gone:     []string{"Метрика недоступна"},
			zeroBars: 75,
		},
		{
			name: "cpu-unavailable", lang: i18n.LangRU, card: "dash-metric-cpu",
			mutate: func(d *DashboardData) {
				d.System.CPU.Available, d.System.CPU.Percent, d.System.CPU.HistoryPoints = false, 0, 0
				for i := range d.System.CPU.Buckets {
					d.System.CPU.Buckets[i] = ChartBucket{}
				}
			},
			want: []string{
				`<div class="dash-metric-value dash-metric-na" title="Метрика недоступна">—<span class="sr-only"> Метрика недоступна</span></div>`,
				`<span class="dash-metric-cap">Ядер: 8</span>`,
				`История ещё не накоплена`,
			},
			gone: []string{">0%<", "сред.", "is-on"},
		},
		{
			name: "ram-zero", lang: i18n.LangRU, card: "dash-metric-ram",
			mutate: func(d *DashboardData) {
				d.System.RAM.UsedBytes, d.System.RAM.Percent = 0, 0
				d.System.RAM.AverageBytes, d.System.RAM.PeakBytes = 0, 0
				for i := range d.System.RAM.Buckets {
					d.System.RAM.Buckets[i] = ChartBucket{Available: true}
				}
			},
			want: []string{
				`<div class="dash-metric-value">0%</div>`,
				`<span class="dash-metric-cap">0 / 3.2 GB</span>`,
				`<span>сред. 0 MB · пик 0 MB</span>`,
			},
			gone:     []string{"Метрика недоступна"},
			zeroBars: 75,
		},
		{
			name: "ram-unavailable", lang: i18n.LangRU, card: "dash-metric-ram",
			mutate: func(d *DashboardData) {
				d.System.RAM.Available, d.System.RAM.Percent, d.System.RAM.HistoryPoints = false, 0, 0
				for i := range d.System.RAM.Buckets {
					d.System.RAM.Buckets[i] = ChartBucket{}
				}
			},
			want: []string{
				`<div class="dash-metric-value dash-metric-na" title="Метрика недоступна">—<span class="sr-only"> Метрика недоступна</span></div>`,
				`История ещё не накоплена`,
			},
			gone: []string{"1.3 / 3.2 GB", ">41%<", "сред.", "is-on"},
		},
		{
			name: "disk-unavailable", lang: i18n.LangRU,
			mutate: func(d *DashboardData) { d.System.Disk.Available, d.System.Disk.Percent = false, 0 },
			want:   []string{`<span class="dash-disk-na" title="Метрика недоступна">—<span class="sr-only"> Метрика недоступна</span></span>`},
			gone:   []string{"dash-disk-meter", "dash-disk-total", `<span class="dash-disk-value">62%</span>`, "18.4 / 29.8 GB"},
		},
		{
			name: "disk-zero", lang: i18n.LangRU,
			mutate: func(d *DashboardData) { d.System.Disk.UsedBytes, d.System.Disk.Percent = 0, 0 },
			want: []string{
				`<span class="dash-disk-value">0%</span>`,
				`<progress class="dash-disk-meter" max="100" value="0" aria-labelledby="dash-disk-label">`,
				`<span class="dash-disk-total">0 / 29.8 GB</span>`,
			},
			gone: []string{"Метрика недоступна"},
		},
		{
			name: "network-stale", lang: i18n.LangRU, card: "dash-metric-network",
			mutate: func(d *DashboardData) {
				d.Network.CountersOK, d.Network.TotalsKnown, d.Network.RateAvailable = false, false, false
			},
			want: []string{
				`class="status status-stale" title="Последний успешный опрос: 21:05:00 (UTC)"`,
				`data-clock-title-at="2026-11-23T21:05:00Z"`,
				`data-clock-title-template="Последний успешный опрос: %s">Данные устарели</span>`,
				`сред. 0.98 Mbps · пик 1.24 Mbps`,
			},
			gone: []string{"dash-metric-value-net"},
		},
		{
			name: "network-unpolled", lang: i18n.LangEN, card: "dash-metric-network",
			mutate: func(d *DashboardData) {
				d.Network.CountersOK, d.Network.TotalsKnown, d.Network.RateAvailable = false, false, false
				d.Network.At = time.Time{}
			},
			want: []string{`class="dash-metric-na" title="Counters have not been polled yet">Traffic unavailable</span>`},
			gone: []string{"dash-metric-value-net", "0 Mbps", "Data is stale"},
		},
		{
			name: "network-baseline", lang: i18n.LangEN, card: "dash-metric-network",
			mutate: func(d *DashboardData) { d.Network.RateAvailable = false },
			want:   []string{`<span class="dash-metric-na">Traffic unavailable</span>`},
			gone:   []string{"Data is stale", "0 Mbps", "dash-metric-value-net"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := sampleDashboard(tc.lang)
			tc.mutate(&data)
			html := renderBlock(t, data)
			if tc.card != "" {
				html = dashboardMetricCard(t, html, tc.card)
			}
			check(t, tc.name, html, tc.want, tc.gone)
			if tc.zeroBars > 0 {
				if got := strings.Count(html, "is-on is-zero"); got != tc.zeroBars {
					t.Errorf("%s: measured-zero buckets = %d, want %d", tc.name, got, tc.zeroBars)
				}
			}
		})
	}

	t.Run("missing-vs-zero-buckets", func(t *testing.T) {
		data := sampleDashboard(i18n.LangRU)
		for i := range data.System.CPU.Buckets {
			data.System.CPU.Buckets[i] = ChartBucket{}
		}
		data.System.CPU.Buckets[1] = ChartBucket{Available: true}
		data.System.CPU.Buckets[49] = ChartBucket{Available: true, Height: 100}
		card := renderCard(t, data, "dash-metric-cpu")
		mustContain(t, "dashboard/metrics/buckets", card, []string{
			`<span class="dash-chart-bar"></span>`,
			`<span class="dash-chart-bar is-on is-zero"></span>`,
			`<span class="dash-chart-bar is-on" style="height:100%"></span>`,
		})
		if got := strings.Count(card, `<span class="dash-chart-bar"></span>`); got != 71 {
			t.Errorf("missing buckets must render 71 invisible placeholders (48 dense + 23 coarse), got %d", got)
		}
		if got := strings.Count(card, "is-on is-zero"); got != 2 {
			t.Errorf("measured zero must render one minimal bar in each chart (2), got %d", got)
		}
		if got := strings.Count(card, `<span class="dash-chart-bar is-on" style="height:100%"></span>`); got != 2 {
			t.Errorf("full-height bucket must render in dense and coarse charts (2), got %d", got)
		}
	})

	t.Run("network-measured-zero", func(t *testing.T) {
		data := sampleDashboard(i18n.LangEN)
		data.Network.RxBps, data.Network.TxBps = 0, 0
		data.Network.History.AverageRxBps, data.Network.History.PeakRxBps = 0, 0
		data.Network.History.AverageTxBps, data.Network.History.PeakTxBps = 0, 0
		for i := range data.Network.History.RxBuckets {
			data.Network.History.RxBuckets[i] = ChartBucket{Available: true}
			data.Network.History.TxBuckets[i] = ChartBucket{Available: true}
		}
		card := renderCard(t, data, "dash-metric-network")
		mustContain(t, "dashboard/metrics/net-zero", card, []string{
			`<span aria-hidden="true">↑</span> 0 Mbps</span><span class="dash-net-sep" aria-hidden="true">·</span><span class="dash-net-rate"><span class="sr-only">Download (TX): </span><span aria-hidden="true">↓</span> 0 Mbps</span>`,
			`avg 0 Mbps · pk 0 Mbps`,
		})
		if got := strings.Count(card, "is-on is-zero"); got != 150 {
			t.Errorf("measured-zero network buckets must keep 150 minimal bars (dense+coarse), got %d", got)
		}
	})

	t.Run("no-history", func(t *testing.T) {
		data := sampleDashboard(i18n.LangRU)
		data.System.CPU.HistoryPoints, data.System.RAM.HistoryPoints, data.Network.History.Points = 0, 0, 0
		for i := range data.System.CPU.Buckets {
			data.System.CPU.Buckets[i] = ChartBucket{}
			data.System.RAM.Buckets[i] = ChartBucket{}
			data.Network.History.RxBuckets[i] = ChartBucket{}
			data.Network.History.TxBuckets[i] = ChartBucket{}
		}
		block := renderBlock(t, data)
		if got := strings.Count(block, "История ещё не накоплена"); got != 3 {
			t.Errorf("each card must mark missing history, got %d notes", got)
		}
		for _, gone := range []string{"сред.", "is-on"} {
			if strings.Contains(block, gone) {
				t.Errorf("empty history must not render %q", gone)
			}
		}
	})
}

// TestCoarseBuckets — presentation-only downsample keeps missing/available
// semantics: two available bars take the rounded average height, one available
// bar survives alone, two missing bars stay missing, and an odd tail remains.
func TestCoarseBuckets(t *testing.T) {
	got := coarseBuckets([]ChartBucket{
		{},
		{Available: true, Height: 10},
		{},
		{},
		{Available: true},
		{Available: true},
		{Available: true, Height: 10},
		{Available: true, Height: 21},
		{Available: true, Height: 100},
		{},
		{Available: true, Height: 7},
	})
	want := []ChartBucket{
		{Available: true, Height: 10},
		{},
		{Available: true},
		{Available: true, Height: 16},
		{Available: true, Height: 100},
		{Available: true, Height: 7},
	}
	if len(got) != len(want) {
		t.Fatalf("coarse buckets = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("coarse bucket %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if got := coarseBuckets(make([]ChartBucket, 50)); len(got) != 25 {
		t.Errorf("50 dense buckets must downsample to 25 coarse, got %d", len(got))
	}
}

// TestDashboardMetricsLongValuesRemainInRenderedText — long RAM/disk values
// stay fully in the rendered text (wrap, no ellipsis, no clipping).
func TestDashboardMetricsLongValuesRemainInRenderedText(t *testing.T) {
	data := sampleDashboard(i18n.LangRU)
	data.System.RAM.UsedBytes = 1_234_560_000_000
	data.System.RAM.TotalBytes = 2_199_020_000_000
	data.System.Disk.UsedBytes = 1_850_000_000_000
	data.System.Disk.TotalBytes = 2_000_000_000_000
	block := dashboardMetrics(t, renderDashboardPage(t, data))
	mustContain(t, "dashboard/metrics-long-values", block, []string{
		`<span class="dash-metric-cap">1234.56 / 2199.02 GB</span>`,
		`<span class="dash-disk-total">1850 / 2000 GB</span>`,
	})
}

// TestDashboardHistoryTitlesHonest — the avg/pk title names the card's own
// sample count and its own last available point, never a total snapshot count
// or a nominal window; the network card says its samples are stored history.
func TestDashboardHistoryTitlesHonest(t *testing.T) {
	for _, tc := range []struct {
		lang              string
		cpu, ram, network string
	}{
		{
			i18n.LangRU,
			`title="Доступных точек: 12 · последняя точка: 21:03:07 (UTC)"`,
			`title="Доступных точек: 34 · последняя точка: 21:04:09 (UTC)"`,
			`title="Сохранённых точек: 56 · последняя точка: 21:06:11 (UTC)"`,
		},
		{
			i18n.LangEN,
			`title="Available samples: 12 · last point: 21:03:07 (UTC)"`,
			`title="Available samples: 34 · last point: 21:04:09 (UTC)"`,
			`title="Stored samples: 56 · last point: 21:06:11 (UTC)"`,
		},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			data := sampleDashboard(tc.lang)
			data.System.CPU.HistoryPoints = 12
			data.System.CPU.LastAt = time.Date(2026, 11, 23, 21, 3, 7, 0, time.UTC)
			data.System.RAM.HistoryPoints = 34
			data.System.RAM.LastAt = time.Date(2026, 11, 23, 21, 4, 9, 0, time.UTC)
			data.Network.History.Points = 56
			data.Network.History.LastAt = time.Date(2026, 11, 23, 21, 6, 11, 0, time.UTC)
			block := dashboardMetrics(t, renderDashboardPage(t, data))

			cpu := dashboardMetricCard(t, block, "dash-metric-cpu")
			ram := dashboardMetricCard(t, block, "dash-metric-ram")
			network := dashboardMetricCard(t, block, "dash-metric-network")
			for name, card := range map[string]struct{ html, title string }{
				"cpu":     {cpu, tc.cpu},
				"ram":     {ram, tc.ram},
				"network": {network, tc.network},
			} {
				if !strings.Contains(card.html, card.title) {
					t.Errorf("%s: %s card lacks title %q", tc.lang, name, card.title)
				}
			}
			if strings.Contains(network, i18n.T(tc.lang, "dash.resources.samples", 56)) {
				t.Errorf("%s: network card must use the stored-samples key", tc.lang)
			}
			if strings.Contains(cpu, i18n.T(tc.lang, "dash.resources.stored_samples", 12)) ||
				strings.Contains(ram, i18n.T(tc.lang, "dash.resources.stored_samples", 34)) {
				t.Errorf("%s: CPU/RAM cards must use the available-samples key", tc.lang)
			}
			for _, gone := range []string{"150", "5m0s", "Сетка", "Grid", "5 min", "5 мин"} {
				if strings.Contains(block, gone) {
					t.Errorf("%s: history title must not claim %q", tc.lang, gone)
				}
			}
		})
	}
}

// TestClientsPageStates — состояния страницы Clients (ТЗ §4.2/§4.3):
// наполненный список со всеми действиями, пустой список без опроса AWG и
// ошибки формы по контракту §5.
func TestClientsPageStates(t *testing.T) {
	s := newSite(t)

	t.Run("filled", func(t *testing.T) {
		data := sampleClients(i18n.LangRU)
		var sb strings.Builder
		if err := s.Render(&sb, PageClients, i18n.LangRU, data); err != nil {
			t.Fatal(err)
		}
		html := sb.String()
		mustContain(t, "clients/filled", html, []string{
			// Создание и массовые действия (§4.2).
			`action="/clients"`, `action="/clients/bulk"`,
			`name="action" value="enable"`, `name="action" value="disable"`,
			`name="action" value="delete"`,
			`form="clients-bulk" name="id"`, `id="clients-all"`,
			// Четыре экспортных действия (§4.3): QR, .conf, vpn://, ZIP —
			// все как настоящие ссылки (работают без JS; JS перехватывает).
			`data-qr="/clients/0123456789abcdef/qr"`,
			`href="/clients/0123456789abcdef/qr"`,
			`href="/clients/0123456789abcdef/conf"`,
			`data-vpn="/clients/0123456789abcdef/vpn"`,
			`href="/clients/0123456789abcdef/vpn"`,
			`href="/clients/zip"`,
			// Управление строкой: метаданные, включение/отключение, удаление.
			`action="/clients/0123456789abcdef/metadata"`,
			`action="/clients/fedcba9876543210/enable"`,
			`action="/clients/0123456789abcdef/disable"`,
			`action="/clients/fedcba9876543210/delete"`,
			`id="qr-dialog"`, `id="vpn-dialog"`, `data-confirm="`,
			// Поиск/фильтр/сортировка (§4.2): сортировка — select, не заголовки.
			`id="clients-search"`, `id="clients-filter"`, `id="clients-sort"`,
			`<option value="created-desc" selected>`, `<option value="created-asc">`,
			`<option value="name-asc">`, `<option value="ip-asc">`,
			`<option value="handshake-asc">`, `<option value="rx-desc">`,
			`<option value="tx-desc">`, `<option value="traffic-desc">`,
			`data-peer="1"`, `data-peer="0"`,
			// Недоступные значения — честные «—».
			"—", `10.8.1.5`,
		})
		// Компактная видимая композиция: заголовки и значения строки, а не
		// строки только из закрытого manage/details.
		mustContain(t, "clients/visible-composition", html, []string{
			i18n.T(i18n.LangRU, "monitoring.col_client"),
			i18n.T(i18n.LangRU, "clients.col.status"),
			i18n.T(i18n.LangRU, "clients.col.last_handshake"),
			i18n.T(i18n.LangRU, "clients.col.traffic_kb"),
			i18n.T(i18n.LangRU, "clients.col.limits_quota"),
			i18n.T(i18n.LangRU, "clients.col.actions"),
			"alice", "10.8.1.5", "онлайн", "1m",
			"&lt;0.01", "0",
			"↓ 20 / ↑ 5 Mbps", "4.2 / 5 GB", "84%",
			"Отключён", "—",
		})
		// Ровно одна ZIP-ссылка — в шапке страницы; в тулбаре дубля нет.
		if n := strings.Count(html, `href="/clients/zip"`); n != 1 {
			t.Errorf("ZIP export links = %d, want 1 (page head only)", n)
		}
		// P3: ростер, а не 12-колоночная таблица с горизонтальным скроллом.
		mustContain(t, "clients/roster", html, []string{
			`<ul class="roster" id="clients-roster" role="rowgroup" data-runtime="1">`,
			`id="create"`,
			`id="clients-count" data-count-tpl=`,
			`id="clients-selected" aria-live="polite"`,
			`id="live-status" role="status" aria-live="polite"`,
			`data-count-tpl="`,
			`<noscript>`, i18n.T(i18n.LangRU, "clients.no_js"),
		})
		if strings.Contains(html, `id="export-status" role="status"`) ||
			strings.Contains(html, `id="qr-loading" role="status"`) {
			t.Error("visual export notes must not be live regions; #live-status announces")
		}
		for _, table := range []string{"<table", "colspan=", `<td class="`, "data-sort=", "row-menu"} {
			if strings.Contains(html, table) {
				t.Errorf("clients/filled: table-era markup still present: %q", table)
			}
		}
		// Создание не открыто над списком, когда есть клиенты и нет ошибок.
		if strings.Contains(html, `id="create" open`) {
			t.Error("create dialog must stay closed when the list is non-empty and error-free")
		}
		// Обычное состояние: закрытый dialog (без open) и якорь #create,
		// который показывает его без JS; showModal() открывает с JS.
		mustContain(t, "clients/create-closed-dialog", html, []string{
			`<dialog class="modal create-dialog" id="create" aria-labelledby="create-dialog-title">`,
			`<a class="btn btn-primary" href="#create">`,
			`<form method="dialog" id="create-cancel"></form>`,
		})
		// Статус — короткий текст рядом с точкой (не только цвет/title):
		// сохранённое состояние и runtime-факт остаются текстом одного бейджа.
		mustContain(t, "clients/composed-status", html, []string{
			`class="status status-ok">` + i18n.T(i18n.LangRU, "clients.status.enabled") + " · " + i18n.T(i18n.LangRU, "clients.status.online_short"),
			`class="status status-disabled">` + i18n.T(i18n.LangRU, "clients.status.disabled"),
		})
		// Квота: бейджи + видимый прогресс с процентом.
		mustContain(t, "clients/quota-progress", html, []string{
			`class="quota-bar quota-bar-err"`, `value="84"`,
			i18n.T(i18n.LangRU, "clients.quota_warned"),
			i18n.T(i18n.LangRU, "clients.quota_auto_disabled"),
		})
		if strings.Contains(html, "quota-flag") {
			t.Error("quota flags must be removed; tone lives on the progress bar")
		}
		// data-атрибуты строки для поиска/фильтра/сортировки (JS читает их).
		mustContain(t, "clients/row-data", html, []string{
			`data-search="alice 10.8.1.5 дом"`,
			`data-name="alice"`, `data-ip="10.8.1.5"`,
			`data-enabled="1"`, `data-online="1"`,
			`data-handshake="60"`, `data-rx="1536"`, `data-tx="0"`,
			`data-created="`,
		})
		// Секции управления: доступ → ограничения → сведения.
		meta := strings.Index(html, `action="/clients/0123456789abcdef/metadata"`)
		lim := strings.Index(html, `action="/clients/0123456789abcdef/limits"`)
		quota := strings.Index(html, `action="/clients/0123456789abcdef/quota"`)
		if meta < 0 || lim < meta || quota < lim {
			t.Errorf("manage forms out of order: meta=%d lim=%d quota=%d", meta, lim, quota)
		}
		mustContain(t, "clients/manage-sections", html, []string{
			i18n.T(i18n.LangRU, "clients.manage"),
			i18n.T(i18n.LangRU, "clients.manage_access"),
			i18n.T(i18n.LangRU, "clients.manage_speed"),
			i18n.T(i18n.LangRU, "clients.manage_facts"),
			i18n.T(i18n.LangRU, "clients.col.created"),
			"23.11.2026 21:05",
			"IP клиента",
			`<span title="203.0.113.7:55424">203.0.113.7</span>`,
			i18n.T(i18n.LangRU, "clients.allowed_ips"),
		})
		// Per-row delete is separated from routine export actions and keeps a
		// no-JS path: one POST form per client, a disclosure with an explicit
		// confirm button inside <noscript>, and the native dialog for JS.
		mustContain(t, "clients/row-delete", html, []string{
			`<details class="delete-disclosure">`,
			`<form class="row-delete-form" method="post" action="/clients/0123456789abcdef/delete" id="delete-form-0123456789abcdef"`,
			`<button class="btn btn-sm btn-destructive row-delete-confirm" type="submit" form="delete-form-0123456789abcdef">`,
			`<dialog class="modal delete-dialog" id="delete-0123456789abcdef"`,
			`<button class="btn btn-destructive" type="submit" form="delete-form-0123456789abcdef">`,
			`aria-label="` + i18n.T(i18n.LangRU, "clients.delete_options", "alice") + `"`,
			`title="` + i18n.T(i18n.LangRU, "clients.delete_options", "alice") + `"`,
		})
		// The disclosure summary is renamed for its options; the no-JS submit
		// and the dialog confirm keep the plain delete name.
		if n := strings.Count(html, ">Удалить alice</button>"); n < 2 {
			t.Errorf("delete confirm names = %d, want the no-JS and dialog buttons", n)
		}
		// Delete lives in management, outside
		// массовой формы (нельзя вкладывать формы, а bulk не должен её содержать).
		rowDeleteForm := `<form class="row-delete-form" method="post" action="/clients/0123456789abcdef/delete"`
		delivery := extractTagBlock(t, html, `class="row-delivery"`, "</div>")
		if strings.Contains(delivery, rowDeleteForm) {
			t.Error("row delete must not sit beside export actions")
		}
		manageAt := strings.Index(html, `id="manage-0123456789abcdef"`)
		deleteActionAt := strings.Index(html, rowDeleteForm)
		if manageAt < 0 || deleteActionAt < manageAt || !strings.Contains(html[manageAt:deleteActionAt], `class="manage-block manage-delete manage-zone"`) {
			t.Error("management must contain a separate delete action")
		}
		bulkAt := strings.Index(html, `id="clients-bulk"`)
		bulkEnd := -1
		if bulkAt >= 0 {
			if rel := strings.Index(html[bulkAt:], "</form>"); rel >= 0 {
				bulkEnd = bulkAt + rel
			}
		}
		deleteAt := strings.Index(html, rowDeleteForm)
		if bulkEnd < 0 || deleteAt < 0 || deleteAt < bulkEnd {
			t.Errorf("row delete form must be outside the bulk form (bulkEnd=%d deleteAt=%d)", bulkEnd, deleteAt)
		}
		if strings.Contains(html, `class="manage-block danger-zone manage-danger"`) {
			t.Error("manage danger zone must be removed")
		}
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
			"↓ 20 / ↑ 5 Mbps",   // alice: unit once per pair (§6.1)
			"Без лимита",        // bob: 0/0 = без лимита направления
			"4.2 / 5 GB", "84%", // quota value and independent percent (§6.2)
			"Ежемесячно",                                       // период квоты
			"Рукопожатий не было",                              // handshake: честное отсутствие
			"10.8.1.5/32",                                      // AllowedIPs отдельно от endpoint
			`action="/clients/0123456789abcdef/quota/restore"`, // восстановление
			`action="/clients/0123456789abcdef/limits"`,
			`action="/clients/0123456789abcdef/quota"`,
		})
		// Кнопка восстановления — только у автоотключённого клиента.
		if strings.Contains(html, `action="/clients/fedcba9876543210/quota/restore"`) {
			t.Error("restore button must not render for a client without auto-disable")
		}
		// Отключённый клиент без runtime-данных: IP/handshake/endpoint/квота — «—».
		if n := strings.Count(html, "—"); n < 4 {
			t.Errorf("placeholder dashes for unavailable values = %d, want ≥4", n)
		}
		if got := strings.Count(html, `data-confirm=`); got != 1 {
			t.Errorf("data-confirm guards = %d, want 1 (bulk only: row delete is confirmed by the native dialog)", got)
		}
		if got := strings.Count(html, `<form class="row-delete-form"`); got != len(data.Clients) {
			t.Errorf("row delete forms = %d, want %d (one per client)", got, len(data.Clients))
		}
		if got := strings.Count(html, `<dialog class="modal delete-dialog"`); got != len(data.Clients) {
			t.Errorf("delete dialogs = %d, want %d (one per client)", got, len(data.Clients))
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
			// Пустое состояние — .empty-state с действием создания;
			// форма создания отрендерена сервером в потоке (section без
			// dialog/open), поэтому видима без JS и не остаётся поверх ростера.
			`<div class="empty-state" id="clients-empty"`,
			`<section class="panel" id="create" aria-labelledby="create-dialog-title">`,
			`href="#create" data-open-create`,
			// Заметка о границе без JS.
			`<noscript>`, i18n.T(i18n.LangEN, "clients.no_js"),
		})
		// Одна форма создания; в потоке нет ни dialog, ни open, ни
		// нативной формы закрытия (отмена здесь — обычный якорь).
		for _, absent := range []string{`id="create" open`, `<dialog class="modal create-dialog"`, `id="create-cancel"`} {
			if strings.Contains(html, absent) {
				t.Errorf("clients/empty: unexpected %q; the in-flow panel replaces the dialog", absent)
			}
		}
		if n := strings.Count(html, `id="create"`); n != 1 {
			t.Errorf(`id="create" occurrences = %d, want 1`, n)
		}
		if n := strings.Count(html, `id="create-form"`); n != 1 {
			t.Errorf("create form ids = %d, want 1 (the form is not duplicated)", n)
		}
		if n := strings.Count(html, `href="/clients/zip"`); n != 1 {
			t.Errorf("ZIP export links = %d, want 1 (toolbar only)", n)
		}
		for _, table := range []string{"<table", "colspan="} {
			if strings.Contains(html, table) {
				t.Errorf("clients/empty: table-era markup still present: %q", table)
			}
		}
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
			Name: "typed", Notes: "typed notes",
			Search: "ali", Filter: "enabled", Sort: "name-asc",
			// Список не пуст: форма в потоке доказывает, что её рендерят
			// именно ошибки создания, а не пустой список.
			Clients: []ClientRow{{ID: "0123456789abcdef", Name: "alice", Enabled: true}},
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
			// Ошибка создания рендерит ту же форму в потоке (section, без
			// dialog/open): сообщение видно, эхо введённых значений и
			// текущих q/f/s сохранено.
			`<section class="panel" id="create" aria-labelledby="create-dialog-title">`,
			`name="name" value="typed"`,
			`>typed notes</textarea>`,
			`<input type="hidden" name="q" value="ali"><input type="hidden" name="f" value="enabled"><input type="hidden" name="s" value="name-asc">`,
		})
		for _, absent := range []string{`id="create" open`, `<dialog class="modal create-dialog"`, `id="create-cancel"`} {
			if strings.Contains(html, absent) {
				t.Errorf("clients/errors: unexpected %q; the in-flow panel replaces the dialog", absent)
			}
		}
		if n := strings.Count(html, `id="create"`); n != 1 {
			t.Errorf(`id="create" occurrences = %d, want 1`, n)
		}
		if n := strings.Count(html, `id="create-form"`); n != 1 {
			t.Errorf("create form ids = %d, want 1 (the form is not duplicated)", n)
		}
	})

	t.Run("runtime-off", func(t *testing.T) {
		data := sampleClients("ru")
		data.RuntimeOK = false
		data.Clients[0].Online = true // runtime недоступен: online не выводится
		data.Clients[0].CountersOK = false
		var sb strings.Builder
		if err := s.Render(&sb, PageClients, i18n.LangRU, data); err != nil {
			t.Fatal(err)
		}
		html := sb.String()
		mustContain(t, "clients/runtime-off", html, []string{
			`<div class="callout">`, i18n.T(i18n.LangRU, "clients.runtime_off"),
			// Без опроса runtime-факт честно неизвестен, сохранённый — виден.
			`class="status status-unknown">` + i18n.T(i18n.LangRU, "clients.status.enabled") + " · " + i18n.T(i18n.LangRU, "monitoring.no_poll"),
			// Отключённый клиент известен и без опроса.
			`class="status status-disabled">` + i18n.T(i18n.LangRU, "clients.status.disabled"),
			i18n.T(i18n.LangRU, "monitoring.no_poll"),
		})
		for _, fabricated := range []string{
			"Включён · онлайн", "Включён · не в сети", "1m", "&lt;0.01 MB",
		} {
			if strings.Contains(html, fabricated) {
				t.Errorf("runtime-off must not fabricate %q", fabricated)
			}
		}
		if strings.Contains(html, `class="traffic-disclosure"`) {
			t.Error("unavailable counters must not expose a traffic disclosure")
		}
	})
}

// TestClientsQuotaReasonVisibleAndNoscriptControlsHidden — #37: the quota
// reason for a warned/auto-disabled client is VISIBLE copy in a
// .quota-reason span (not sr-only text a sighted user never sees), and the
// no-JS fallback hides the script-only search/filter/sort controls with the
// exact style string clients.js depends on being absent without JS.
func TestClientsQuotaReasonVisibleAndNoscriptControlsHidden(t *testing.T) {
	s := newSite(t)
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		var sb strings.Builder
		if err := s.Render(&sb, PageClients, lang, sampleClients(lang)); err != nil {
			t.Fatal(err)
		}
		html := sb.String()
		reason := `<span class="quota-reason">` +
			i18n.T(lang, "clients.quota_warned") + ". " +
			i18n.T(lang, "clients.quota_auto_disabled") + `</span>`
		mustContain(t, "clients/quota-reason-visible/"+lang, html, []string{
			reason,
			`<noscript><style>#clients-search,#clients-filter,#clients-sort{display:none}</style>`,
		})
		if strings.Contains(html, `<span class="sr-only">`+i18n.T(lang, "clients.quota_warned")) {
			t.Errorf("%s: quota reason must be visible, not sr-only copy", lang)
		}
		if got := strings.Count(html, `class="quota-reason"`); got != 1 {
			t.Errorf("%s: quota-reason spans = %d, want exactly the warned/auto-disabled client", lang, got)
		}
	}
}

// TestClientsRowShowsDriftBadge — строка с рассинхронизацией (запись включена,
// но опрос показал, что peer в интерфейсе отсутствует) показывает видимый
// составной статус дрейфа текстом (ТЗ §3.4 — честность строки, а не только
// событие дашборда); без доступного опроса, для отключённого клиента и при
// присутствующем peer дрейф не показывается (отсутствие опроса ≠ дрейф).
func TestClientsRowShowsDriftBadge(t *testing.T) {
	s := newSite(t)
	badge := i18n.T(i18n.LangRU, "clients.status.peer_missing_short")
	if strings.Contains(badge, "clients.status.") {
		t.Fatal("composed drift status keys are not translated")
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
		t.Errorf("enabled row with a missing peer lacks the composed drift status")
	}
	enBadge := i18n.T(i18n.LangEN, "clients.status.peer_missing_short")
	if html := render(i18n.LangEN, true, true, false); !strings.Contains(html, enBadge) {
		t.Errorf("drift status not rendered in English")
	}
	if badge != "нет peer" || enBadge != "no peer" {
		t.Errorf("short peer-missing labels = %q/%q, want %q/%q", badge, enBadge, "нет peer", "no peer")
	}
	for name, html := range map[string]string{
		"probe unavailable": render(i18n.LangRU, false, true, false),
		"disabled client":   render(i18n.LangRU, true, false, false),
		"peer present":      render(i18n.LangRU, true, true, true),
	} {
		if strings.Contains(html, badge) {
			t.Errorf("%s must not show the drift status", name)
		}
	}
}

// TestClientsPeerMissingShortLabels — exact RU/EN labels for the compact
// degraded badge used in the 76px status track. The fixture is an enabled row
// under a live runtime whose peer is absent.
func TestClientsPeerMissingShortLabels(t *testing.T) {
	s := newSite(t)
	for _, tc := range []struct{ lang, want string }{
		{i18n.LangRU, "нет peer"},
		{i18n.LangEN, "no peer"},
	} {
		data := ClientsData{
			Base:      NewBase(PageClients, tc.lang, ThemeSystem),
			RuntimeOK: true,
			Clients: []ClientRow{{
				ID: "0123456789abcdef", Name: "drift", VPNIP: "10.8.1.7",
				Enabled: true, PeerPresent: false,
			}},
		}
		var sb strings.Builder
		if err := s.Render(&sb, PageClients, tc.lang, data); err != nil {
			t.Fatalf("%s render: %v", tc.lang, err)
		}
		want := `class="status status-degraded">` +
			i18n.T(tc.lang, "clients.status.enabled") + " · " + tc.want + `</span>`
		if html := sb.String(); !strings.Contains(html, want) {
			t.Errorf("%s peer-missing short label: missing %q", tc.lang, want)
		}
	}
}

// TestClientsIndependentStatusFacts — saved enabled and observed runtime state
// remain distinct text facts inside the one composed badge (saved · runtime);
// unknown runtime and disabled/offline are never inferred.
func TestClientsIndependentStatusFacts(t *testing.T) {
	s := newSite(t)
	render := func(rt, enabled, online, present bool) string {
		t.Helper()
		data := ClientsData{
			Base:      NewBase(PageClients, i18n.LangRU, ThemeSystem),
			RuntimeOK: rt,
			Clients: []ClientRow{{
				ID: "0123456789abcdef", Name: "state", VPNIP: "10.8.1.9",
				Enabled: enabled, Online: online, PeerPresent: present,
			}},
		}
		var sb strings.Builder
		if err := s.Render(&sb, PageClients, i18n.LangRU, data); err != nil {
			t.Fatalf("Render: %v", err)
		}
		return sb.String()
	}

	enabled := i18n.T(i18n.LangRU, "clients.status.enabled")
	disabled := i18n.T(i18n.LangRU, "clients.status.disabled")
	cases := []struct {
		name             string
		rt, en, on, pres bool
		want, absent     []string
	}{
		{"disabled", true, false, false, false,
			[]string{`class="status status-disabled">` + disabled},
			[]string{"не в сети", "нет peer", "онлайн"}},
		// §11.1: a disabled record shows online only when the runtime confirms a
		// fresh handshake; the saved state stays the badge's base. Offline and
		// peer-missing are never rendered for it.
		{"disabled-online", true, false, true, true,
			[]string{`class="status status-disabled">` + disabled + " · " + i18n.T(i18n.LangRU, "clients.status.online_short") + `</span>`},
			[]string{"не в сети", "нет peer"}},
		{"disabled-offline", true, false, false, true,
			[]string{`class="status status-disabled">` + disabled},
			[]string{"не в сети", "нет peer", "онлайн"}},
		{"disabled-unknown", false, false, false, false,
			[]string{`class="status status-disabled">` + disabled},
			[]string{"не в сети", "нет peer", "онлайн"}},
		// Without a poll there is no confirmed handshake: a stale online flag
		// is not evidence and the disabled badge must not render it.
		{"disabled-unknown-online", false, false, true, true,
			[]string{`class="status status-disabled">` + disabled},
			[]string{"не в сети", "нет peer", "онлайн"}},
		{"enabled-unknown", false, true, false, false,
			[]string{`class="status status-unknown">` + enabled + " · " + i18n.T(i18n.LangRU, "monitoring.no_poll")},
			[]string{"не в сети"}},
		{"degraded", true, true, false, false,
			[]string{`class="status status-degraded">` + enabled + " · " + i18n.T(i18n.LangRU, "clients.status.peer_missing_short")},
			[]string{"не в сети"}},
		{"online", true, true, true, true,
			[]string{`class="status status-ok">` + enabled + " · " + i18n.T(i18n.LangRU, "clients.status.online_short")},
			[]string{"не в сети", "нет peer"}},
		{"offline", true, true, false, true,
			[]string{`class="status status-offline">` + enabled + " · " + i18n.T(i18n.LangRU, "clients.status.offline_short")},
			[]string{"нет peer"}},
	}
	for _, tc := range cases {
		html := render(tc.rt, tc.en, tc.on, tc.pres)
		row := extractIDBlock(t, html, "clients-roster", "</ul>")
		// One badge per row: the dot is .status::before, so a second .status
		// would add a second, ambiguous dot.
		if got := strings.Count(row, `class="status `); got != 1 {
			t.Errorf("%s: status badges = %d, want 1 (one dot per row)", tc.name, got)
		}
		for _, want := range tc.want {
			if !strings.Contains(row, want) {
				t.Errorf("%s: missing status %q", tc.name, want)
			}
		}
		for _, absent := range tc.absent {
			if strings.Contains(row, absent) {
				t.Errorf("%s: fabricated status %q", tc.name, absent)
			}
		}
	}

	// A disabled row keeps the observed runtime flags as independent data
	// attributes while its badge composes the saved state with the confirmed fact.
	disabledOnline := extractIDBlock(t, render(true, false, true, true), "clients-roster", "</ul>")
	for _, want := range []string{`data-enabled="0"`, `data-online="1"`, `data-peer="1"`} {
		if !strings.Contains(disabledOnline, want) {
			t.Errorf("disabled-online row lacks independent fact %q", want)
		}
	}

	// Английская вёрстка несёт составной статус теми же ключами.
	enData := ClientsData{
		Base:      NewBase(PageClients, i18n.LangEN, ThemeSystem),
		RuntimeOK: true,
		Clients: []ClientRow{{
			ID: "0123456789abcdef", Name: "state",
			Enabled: true, Online: true, PeerPresent: true,
		}},
	}
	var sb strings.Builder
	if err := s.Render(&sb, PageClients, i18n.LangEN, enData); err != nil {
		t.Fatal(err)
	}
	wantEN := i18n.T(i18n.LangEN, "clients.status.enabled") + " · " + i18n.T(i18n.LangEN, "clients.status.online_short")
	if html := sb.String(); !strings.Contains(html, `class="status status-ok">`+wantEN) {
		t.Errorf("EN page lacks composed status %q", wantEN)
	}
}

// TestClientsRosterAccessibility — компактный ростер остаётся grid-визуалом,
// но для AT это таблица: table/rowgroup/row/columnheader/cell, видимые
// заголовки не скрыты, а каждая ячейка несёт короткий sr-only контекст.
func TestClientsRosterAccessibility(t *testing.T) {
	data := sampleClients(i18n.LangRU)
	var sb strings.Builder
	if err := newSite(t).Render(&sb, PageClients, i18n.LangRU, data); err != nil {
		t.Fatal(err)
	}
	html := sb.String()

	mustContain(t, "clients/aria-table", html, []string{
		`<div class="clients-grid" id="clients-table" role="table" aria-label="` + i18n.T(i18n.LangRU, "clients.list_title") + `">`,
		`<div class="roster-head" role="row">`,
		`<span class="col-check" role="columnheader"><span class="sr-only">` + i18n.T(i18n.LangRU, "clients.col.select") + `</span></span>`,
		`<span class="col-client" role="columnheader">` + i18n.T(i18n.LangRU, "monitoring.col_client") + `</span>`,
		`<ul class="roster" id="clients-roster" role="rowgroup" data-runtime="1">`,
		`<li class="client-row" role="row"`,
		`<label class="row-check" role="cell">`,
		`<label class="bulk-check" id="clients-select-visible" hidden>`,
		`id="clients-all" form="clients-bulk" aria-label="` + i18n.T(i18n.LangRU, "clients.select_visible") + `"`,
		`<span class="bulk-label">` + i18n.T(i18n.LangRU, "clients.select_visible") + `</span>`,
		`id="clients-selected" aria-live="polite" data-count-tpl="` + i18n.T(i18n.LangRU, "clients.selected") + `" hidden>`,
		`<span class="sr-only">` + i18n.T(i18n.LangRU, "field.notes") + `: дом</span>`,
		`title="дом"`,
		`<span title="` + i18n.T(i18n.LangRU, "clients.no_handshake") + `">—</span><span class="sr-only"> ` + i18n.T(i18n.LangRU, "clients.no_handshake") + `</span>`,
	})
	if strings.Contains(html, `class="row-notes"`) {
		t.Error("compact roster must not add a visible per-row notes line")
	}

	headerAt := strings.Index(html, `<div class="roster-head" role="row">`)
	if headerAt < 0 {
		t.Fatal("roster header not found")
	}
	headerEnd := strings.Index(html[headerAt:], "</div>")
	if headerEnd < 0 {
		t.Fatal("roster header is not closed")
	}
	header := html[headerAt : headerAt+headerEnd]
	if strings.Contains(header, `aria-hidden="true"`) {
		t.Error("roster header must not be aria-hidden: it is the visible label source")
	}

	if got := strings.Count(html, `role="columnheader"`); got != 7 {
		t.Errorf("columnheaders = %d, want 7", got)
	}
	if got := strings.Count(html, `role="cell"`); got != len(data.Clients)*7 {
		t.Errorf("cells = %d, want %d (7 per client row)", got, len(data.Clients)*7)
	}
	if got := strings.Count(html, `role="row"`); got != len(data.Clients)+1 {
		t.Errorf("rows = %d, want %d (header + clients)", got, len(data.Clients)+1)
	}

	for _, label := range []string{
		i18n.T(i18n.LangRU, "monitoring.col_client") + ": ",
		i18n.T(i18n.LangRU, "clients.col.status") + ": ",
		i18n.T(i18n.LangRU, "clients.col.last_handshake") + ": ",
		i18n.T(i18n.LangRU, "clients.col.traffic_kb") + ": ",
		i18n.T(i18n.LangRU, "clients.col.limits_quota") + ": ",
		i18n.T(i18n.LangRU, "clients.col.rate_limit") + ": ",
		i18n.T(i18n.LangRU, "clients.col.quota") + ": ",
	} {
		want := len(data.Clients)
		if got := strings.Count(html, `<span class="sr-only">`+label+`</span>`); got != want {
			t.Errorf("sr-only label %q appears %d times, want %d", label, got, want)
		}
	}
	countersReady := 0
	for _, c := range data.Clients {
		if c.CountersOK {
			countersReady++
		}
	}
	for _, label := range []string{
		i18n.T(i18n.LangRU, "traffic.upload") + `:</span> <bdi>`,
		i18n.T(i18n.LangRU, "traffic.download") + `:</span> <bdi>`,
	} {
		if got := strings.Count(html, `<span class="traffic-full-value"><span>`+label); got != countersReady {
			t.Errorf("traffic visible label %q appears %d times, want %d", label, got, countersReady)
		}
	}

	// The full-width management panel stays a non-cell child of role="row";
	// aria-owns attaches it to the actions cell in the accessibility tree. The
	// client name is the link to that panel, and every control repeats the
	// client name in its accessible name.
	mustContain(t, "clients/actions-and-manage-name", html, []string{
		`role="cell" aria-label="` + i18n.T(i18n.LangRU, "clients.col.actions") + ` alice" aria-owns="manage-0123456789abcdef"`,
		`<a class="row-name-link" href="#manage-0123456789abcdef">`,
		`<h2 class="manage-panel-title" id="manage-0123456789abcdef-title">alice</h2>`,
		`<summary class="row-action" aria-label="` + i18n.T(i18n.LangRU, "clients.col.actions") + ` alice" title="` + i18n.T(i18n.LangRU, "clients.col.actions") + ` alice">`,
		`<summary class="row-action" aria-label="` + i18n.T(i18n.LangRU, "clients.col.actions") + ` bob" title="` + i18n.T(i18n.LangRU, "clients.col.actions") + ` bob">`,
		i18n.T(i18n.LangRU, "clients.manage") + `…<span class="sr-only"> alice</span>`,
	})
}

// TestClientsCompactUnits — the traffic header names no fixed unit: every
// traffic value carries its own adaptive MB/GB unit and drops mono. Limits and
// quota keep their unit once per pair. An unset quota omits the visible dash
// line but stays in sr-only text.
func TestClientsCompactUnits(t *testing.T) {
	html := mustRenderClients(t, sampleClients(i18n.LangRU))

	headerAt := strings.Index(html, `<div class="roster-head"`)
	if headerAt < 0 {
		t.Fatal("roster header not found")
	}
	headerEnd := strings.Index(html[headerAt:], "</div>")
	if headerEnd < 0 {
		t.Fatal("roster header is not closed")
	}
	header := html[headerAt : headerAt+headerEnd]
	mustContain(t, "clients/header/units", header, []string{
		i18n.T(i18n.LangRU, "clients.col.last_handshake"),
		i18n.T(i18n.LangRU, "clients.col.traffic_kb"),
	})
	if strings.Contains(header, "МБ") {
		t.Error("traffic header must not pin a fixed unit")
	}
	en := mustRenderClients(t, sampleClients(i18n.LangEN))
	enHeader := en[strings.Index(en, `<div class="roster-head"`):]
	enHeader = enHeader[:strings.Index(enHeader, "</div>")]
	if !strings.Contains(enHeader, "Traffic") || strings.Contains(enHeader, "MB") || strings.Contains(enHeader, "KB") {
		t.Error("English traffic header must be exactly Traffic")
	}

	alice := clientRowBlock(t, html, "alice")
	trafficAt := strings.Index(alice, `class="row-traffic"`)
	limitsAt := strings.Index(alice, `class="row-limits"`)
	if trafficAt < 0 || limitsAt < trafficAt {
		t.Fatal("traffic/limits cells not found in order")
	}
	traffic := alice[trafficAt:limitsAt]
	mustContain(t, "clients/traffic/values", traffic, []string{"&lt;0.01 MB", "0 MB"})
	if strings.Contains(traffic, `class="mono"`) {
		t.Error("traffic values must not use mono: each value carries its own unit")
	}

	limits := alice[limitsAt:]
	if end := strings.Index(limits, "</div>"); end >= 0 {
		limits = limits[:end]
	}
	mustContain(t, "clients/limits/units", limits, []string{
		"↓ 20 / ↑ 5 Mbps",
		"4.2 / 5 GB", "84%",
	})
	if n := strings.Count(limits, "Mbps"); n != 1 {
		t.Errorf("rate unit Mbps count = %d, want 1", n)
	}
	if n := strings.Count(limits, "GB"); n != 1 {
		t.Errorf("quota unit GB count = %d, want 1", n)
	}
	// The percent sits next to its used/limit pair (pair · percent), before
	// the meter, so the number is not stranded at the far edge of the cell.
	numsAt := strings.Index(limits, `class="quota-nums"`)
	sepAt := strings.Index(limits, `class="quota-sep"`)
	pctAt := strings.Index(limits, `class="quota-percent"`)
	barAt := strings.Index(limits, `class="quota-bar`)
	if numsAt < 0 || sepAt < numsAt || pctAt < sepAt || barAt < pctAt {
		t.Errorf("quota order must be pair · percent, then meter: nums=%d sep=%d pct=%d bar=%d",
			numsAt, sepAt, pctAt, barAt)
	}

	bob := clientRowBlock(t, html, "bob")
	bobLimitsAt := strings.Index(bob, `class="row-limits"`)
	if bobLimitsAt < 0 {
		t.Fatal("second limits cell not found")
	}
	bobLimits := bob[bobLimitsAt:]
	if end := strings.Index(bobLimits, "</div>"); end >= 0 {
		bobLimits = bobLimits[:end]
	}
	mustContain(t, "clients/limits/unset", bobLimits, []string{
		i18n.T(i18n.LangRU, "clients.limits_none"),
		i18n.T(i18n.LangRU, "clients.quota_unset"),
	})
	if strings.Contains(bobLimits, `class="row-quota"`) || strings.Contains(visibleText(bobLimits), "—") {
		t.Error("unset quota must omit the visible dash line")
	}
}

// TestClientsTrafficDisclosure — full values are visually available in a
// native keyboard/touch disclosure; the compact line remains the summary.
func TestClientsTrafficDisclosure(t *testing.T) {
	data := sampleClients(i18n.LangRU)
	data.Clients = data.Clients[:1]
	c := &data.Clients[0]
	c.CountersOK = true
	c.UploadBytes = 1_000_000_000_000
	c.DownloadBytes = 1_000_000_000_000

	html := mustRenderClients(t, data)
	trafficAt := strings.Index(html, `class="row-traffic"`)
	if trafficAt < 0 {
		t.Fatal("traffic cell not found")
	}
	trafficEnd := strings.Index(html[trafficAt:], `<div class="row-limits"`)
	if trafficEnd < 0 {
		t.Fatal("traffic cell is not closed")
	}
	traffic := html[trafficAt : trafficAt+trafficEnd]
	mustContain(t, "clients/traffic/one-tb", traffic, []string{
		`<details class="traffic-disclosure">`,
		`<summary aria-label="Трафик — Отправка (RX): 1000 GB; Получение (TX): 1000 GB">`,
		`class="traffic-pair" aria-hidden="true"`,
		`class="traffic-up">↑ 1000 GB</span>`,
		`class="traffic-sep">·</span>`,
		`class="traffic-down">↓ 1000 GB</span>`,
		`<span class="traffic-full-value"><span>Отправка (RX):</span> <bdi>1000 GB</bdi></span>`,
		`<span class="traffic-full-value"><span>Получение (TX):</span> <bdi>1000 GB</bdi></span>`,
		`data-label="` + i18n.T(i18n.LangRU, "clients.col.traffic_kb") + `"`,
	})
}

func TestClientsTrafficDisclosureLocalizedAndCompactValues(t *testing.T) {
	s := newSite(t)
	for _, tc := range []struct {
		lang, upload, download string
	}{
		{i18n.LangRU, "Отправка (RX)", "Получение (TX)"},
		{i18n.LangEN, "Upload (RX)", "Download (TX)"},
	} {
		data := sampleClients(tc.lang)
		data.Clients = data.Clients[:1]
		data.Clients[0].CountersOK = true
		data.Clients[0].UploadBytes = 1_240_000
		data.Clients[0].DownloadBytes = 950_000_000
		var sb strings.Builder
		if err := s.Render(&sb, PageClients, tc.lang, data); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			`<bdi>1.24 MB</bdi>`,
			`<bdi>950 MB</bdi>`,
			`class="traffic-pair" aria-hidden="true"`,
			`class="traffic-up">↑ 1.24 MB</span>`,
			`class="traffic-sep">·</span>`,
			`class="traffic-down">↓ 950 MB</span>`,
			`<span>` + tc.upload + `:</span>`,
			`<span>` + tc.download + `:</span>`,
		} {
			if !strings.Contains(sb.String(), want) {
				t.Errorf("%s missing %q", tc.lang, want)
			}
		}
	}
}

// TestMonitoringTotalsExposed — суммы трафика в полосе «сейчас» видны AT:
// визуальный aria-hidden снят, рядом с числом стоит короткое «Всего».
func TestMonitoringTotalsExposed(t *testing.T) {
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		html := renderMonitoringPage(t, sampleMonitoring(lang))
		if strings.Contains(html, `class="mon-strip-total" aria-hidden`) {
			t.Errorf("%s: monitoring totals must not be aria-hidden", lang)
		}
		mustContain(t, "monitoring/totals/"+lang, html, []string{
			`<span class="mon-strip-total"><span class="sr-only">` +
				i18n.T(lang, "monitoring.totals") + ` ` + i18n.T(lang, "traffic.upload") + `: </span>`,
			`<span class="mon-strip-total"><span class="sr-only">` +
				i18n.T(lang, "monitoring.totals") + ` ` + i18n.T(lang, "traffic.download") + `: </span>`,
		})
	}
}

var formTagRe = regexp.MustCompile(`<form[^>]*>`)

// TestClientsManageCompactStructure — bulk delete remains the same POST form
// with its confirm, and each row manage body uses compact header/field/action
// groups (2 side-by-side field pairs, one access header, full-width danger).
func TestClientsManageCompactStructure(t *testing.T) {
	html := mustRenderClients(t, sampleClients(i18n.LangRU))
	mustContain(t, "clients/bulk-form", html, []string{
		`id="clients-bulk" class="bulk-bar" method="post" action="/clients/bulk"`,
		`name="action" value="delete"`,
		`data-confirm="` + i18n.T(i18n.LangRU, "clients.bulk_confirm") + `"`,
	})
	manage := extractIDBlock(t, html, "manage-0123456789abcdef", "</aside>")
	mustContain(t, "clients/manage-compact", manage, []string{
		`class="manage-block-head"`,
		`class="manage-block manage-facts-block"`,
		`action="/clients/0123456789abcdef/metadata"`,
		`action="/clients/0123456789abcdef/limits"`,
		`action="/clients/0123456789abcdef/quota"`,
	})
	if n := strings.Count(manage, `class="form-grid manage-fields"`); n != 2 {
		t.Errorf("manage field pairs = %d, want 2 (rate + quota)", n)
	}
	mustContain(t, "clients/manage-ip-ru", manage, []string{"IP клиента"})
	en := mustRenderClients(t, sampleClients(i18n.LangEN))
	mustContain(t, "clients/manage-ip-en", en, []string{"Client IP"})
	deleteAt := strings.Index(manage, `class="manage-block manage-delete manage-zone"`)
	if deleteAt < 0 {
		t.Fatal("management delete action missing")
	}
	if strings.Contains(manage[:deleteAt], `class="field-hint"`) {
		t.Error("access/limits/facts must not retain the removed visible hints")
	}
	mustContain(t, "clients/delete-native-warning", manage[deleteAt:], []string{
		`<p class="field-hint">` + i18n.T(i18n.LangRU, "clients.delete_confirm", "alice"),
		`<noscript><button class="btn btn-sm btn-destructive row-delete-confirm" type="submit" form="delete-form-0123456789abcdef">`,
	})
	headAt := strings.Index(manage, `class="manage-block-head"`)
	if headAt < 0 {
		t.Fatal("access manage-block-head missing")
	}
	head := manage[headAt:]
	headEnd := strings.Index(head, "</div>")
	if headEnd < 0 || !strings.Contains(head[:headEnd],
		`action="/clients/0123456789abcdef/disable"`) {
		t.Error("access enable/disable form must stay in the compact block header")
	}
}

// TestClientsManageSaveAccessibility — each manage form has a distinct name and
// each save button has a distinct accessible name that still contains the
// visible Save/Сохранить text (WCAG 2.5.3); no bare save name remains.
func TestClientsManageSaveAccessibility(t *testing.T) {
	cases := []struct {
		action  string
		formKey string
		saveKey string
	}{
		{"metadata", "clients.manage_access", "clients.save_access"},
		{"limits", "clients.col.rate_limit", "clients.save_limits"},
		{"quota", "clients.col.quota", "clients.save_quota"},
	}
	buttonRe := regexp.MustCompile(`(?s)<button[^>]*type="submit"[^>]*>.*?</button>`)
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		html := mustRenderClients(t, sampleClients(lang))
		visibleSave := i18n.T(lang, "action.save")
		saveNames := map[string]bool{}
		formNames := map[string]bool{}
		for _, tc := range cases {
			action := "/clients/0123456789abcdef/" + tc.action
			form := extractForm(t, html, action)
			formName := i18n.T(lang, tc.formKey)
			saveName := i18n.T(lang, tc.saveKey)
			// extractForm starts at the action attribute, so recover the
			// opening <form …> tag explicitly for the aria-label check.
			at := strings.Index(html, `action="`+action+`"`)
			if at < 0 {
				t.Fatalf("%s/%s: form action not found", lang, tc.action)
			}
			open := strings.LastIndex(html[:at], "<form")
			if open < 0 {
				t.Fatalf("%s/%s: form opening tag not found", lang, tc.action)
			}
			closeAt := strings.Index(html[open:], ">")
			if closeAt < 0 {
				t.Fatalf("%s/%s: form opening tag is not closed", lang, tc.action)
			}
			formTag := html[open : open+closeAt+1]
			if !strings.Contains(formTag, `aria-label="`+formName+`"`) {
				t.Errorf("%s/%s: form lacks aria-label %q: %s", lang, tc.action, formName, formTag)
			}
			buttons := buttonRe.FindAllString(form, -1)
			if len(buttons) != 1 {
				t.Fatalf("%s/%s: submit buttons = %d, want 1", lang, tc.action, len(buttons))
			}
			btn := buttons[0]
			if !strings.Contains(btn, `aria-label="`+saveName+`"`) {
				t.Errorf("%s/%s: save button lacks aria-label %q: %s", lang, tc.action, saveName, btn)
			}
			if !strings.Contains(btn, ">"+saveName+"</button>") {
				t.Errorf("%s/%s: visible Save text changed: %s", lang, tc.action, btn)
			}
			if !strings.Contains(saveName, visibleSave) {
				t.Errorf("%s/%s: accessible name %q lacks visible %q", lang, tc.action, saveName, visibleSave)
			}
			if saveName == visibleSave {
				t.Errorf("%s/%s: save button still has the bare name %q", lang, tc.action, visibleSave)
			}
			if saveNames[saveName] {
				t.Errorf("%s: duplicate save accessible name %q", lang, saveName)
			}
			if formNames[formName] {
				t.Errorf("%s: duplicate form name %q", lang, formName)
			}
			saveNames[saveName] = true
			formNames[formName] = true
		}
		if len(saveNames) != 3 || len(formNames) != 3 {
			t.Errorf("%s: distinct save/form names = %d/%d, want 3/3", lang, len(saveNames), len(formNames))
		}
	}
}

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
		if strings.Contains(html, `class="manage-panel is-open"`) {
			t.Error("manage panel must be closed when no form has errors")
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
		if n := strings.Count(html, `<aside class="manage-panel is-open"`); n != 2 {
			t.Errorf("open manage panels = %d, want 2 (both rows have form errors)", n)
		}

		limForm := extractForm(t, html, "/clients/0123456789abcdef/limits")
		mustContain(t, "clients/limits-errors", limForm, []string{
			`name="down_mbps" value="abc"`, // echo введённого значения
			`aria-invalid="true"`,
			`aria-describedby="err-lim-0123456789abcdef-down"`,
			`id="err-lim-0123456789abcdef-down"`,
			i18n.T(i18n.LangRU, "err.form"),
			i18n.T(i18n.LangRU, "err.apply_failed"), // _form операционного класса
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

// TestClientsRedesignContract pins the PR2 Clients invariants that are
// structural rather than cosmetic: one column order for the ARIA table, the
// management panel wiring, one delete form per client with its no-JS submit,
// and the native dialog instead of window.confirm for a row delete.
func TestClientsRedesignContract(t *testing.T) {
	data := sampleClients(i18n.LangRU)
	html := mustRenderClients(t, data)

	// The seven columns keep the same order in the header and in every row:
	// selection → Client → Actions → Status → Handshake → Traffic → Quota.
	header := extractTagBlock(t, html, `class="roster-head"`, "</div>")
	prev := -1
	for _, marker := range []string{
		`class="col-check"`, `class="col-client"`, `class="col-actions"`,
		`class="col-status"`, `class="col-handshake"`, `class="col-traffic"`,
		`class="col-limits"`,
	} {
		at := strings.Index(header, marker)
		if at < 0 || at < prev {
			t.Fatalf("roster header column %q is missing or out of order", marker)
		}
		prev = at
	}
	row := clientRowBlock(t, html, "alice")
	panelAt := strings.Index(row, `class="manage-panel`)
	if panelAt < 0 {
		t.Fatal("management panel not found in the client row")
	}
	summary := row[:panelAt]
	prev = -1
	for _, marker := range []string{
		`class="row-check"`, `class="row-identity"`, `class="row-delivery"`,
		`class="row-status"`, `class="row-handshake"`, `class="row-traffic"`,
		`class="row-limits"`,
	} {
		at := strings.Index(summary, marker)
		if at < 0 || at < prev {
			t.Fatalf("row cell %q is missing or out of order", marker)
		}
		prev = at
	}

	// The actions cell owns the panel; #manage-ID opens it without JS, and a
	// management form re-rendered with errors keeps it open via .is-open.
	if !strings.Contains(html, `aria-owns="manage-0123456789abcdef"`) {
		t.Error("actions cell must own the management panel")
	}
	if n := strings.Count(html, `id="manage-0123456789abcdef"`); n != 1 {
		t.Errorf("management panel ids = %d, want 1", n)
	}
	if n := strings.Count(html, `href="#manage-0123456789abcdef"`); n < 2 {
		t.Errorf("management hash links = %d, want at least 2 (name and menu)", n)
	}
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	for _, want := range []string{
		".manage-panel:target,",
		".manage-panel.is-open { display: flex; flex-direction: column; }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks panel target rule %q", want)
		}
	}
	for _, tc := range []struct {
		name string
		set  func(*ClientsData)
	}{
		{"meta", func(d *ClientsData) {
			d.Meta = MetaForm{ID: "0123456789abcdef", Errors: map[string]string{"name": "x"}}
		}},
		{"limits", func(d *ClientsData) {
			d.Limits = LimitsForm{ID: "0123456789abcdef", Errors: map[string]string{"down_mbps": "x"}}
		}},
		{"quota", func(d *ClientsData) {
			d.Quota = QuotaForm{ID: "0123456789abcdef", Errors: map[string]string{"quota_gb": "x"}}
		}},
	} {
		d := sampleClients(i18n.LangRU)
		tc.set(&d)
		out := mustRenderClients(t, d)
		if !strings.Contains(out, `class="manage-panel is-open" id="manage-0123456789abcdef"`) {
			t.Errorf("%s errors must render the management panel open", tc.name)
		}
	}

	// One delete form per client, submitted by the no-JS button and by the
	// dialog; the row itself never falls back to window.confirm.
	if n := strings.Count(html, `<form class="row-delete-form"`); n != len(data.Clients) {
		t.Errorf("row delete forms = %d, want %d (one per client)", n, len(data.Clients))
	}
	for _, c := range data.Clients {
		formID := "delete-form-" + c.ID
		if n := strings.Count(html, `id="`+formID+`"`); n != 1 {
			t.Errorf("client %s: delete form ids = %d, want 1", c.ID, n)
		}
		if n := strings.Count(html, `form="`+formID+`"`); n != 2 {
			t.Errorf("client %s: submit buttons bound to %s = %d, want 2 (no-JS + dialog)", c.ID, formID, n)
		}
		if !strings.Contains(html, `<noscript><button class="btn btn-sm btn-destructive row-delete-confirm" type="submit" form="`+formID+`">`) {
			t.Errorf("client %s: no-JS delete button is missing", c.ID)
		}
		if form := extractForm(t, html, "/clients/"+c.ID+"/delete"); strings.Contains(form, "data-confirm") {
			t.Errorf("client %s: row delete must not use window.confirm", c.ID)
		}
	}
	if n := strings.Count(html, `data-confirm=`); n != 1 {
		t.Errorf("data-confirm guards = %d, want 1 (bulk only)", n)
	}
	if !strings.Contains(html, `<dialog class="modal delete-dialog"`) {
		t.Error("row delete must be confirmed by a native dialog")
	}
	rawJS, err := fs.ReadFile(assets, "static/js/clients.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawJS), `closest('button[commandfor]')`) {
		t.Error("clients.js must wire the dialog invoker commands")
	}
}

// extractIDBlock — фрагмент от тега с id до указанного закрывающего тега.
func extractIDBlock(t *testing.T, html, id, closeTag string) string {
	t.Helper()
	at := strings.Index(html, `id="`+id+`"`)
	if at < 0 {
		t.Fatalf("id %q not found", id)
	}
	start := strings.LastIndex(html[:at], "<")
	end := strings.Index(html[at:], closeTag)
	if start < 0 || end < 0 {
		t.Fatalf("block %q is not closed by %q", id, closeTag)
	}
	return html[start : at+end+len(closeTag)]
}

// renderMonitoringPage — рендер /monitoring для проверки состояний.
func renderMonitoringPage(t *testing.T, data MonitoringData) string {
	t.Helper()
	var sb strings.Builder
	if err := newSite(t).Render(&sb, PageMonitoring, data.Lang, data); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func renderMonitoringFragment(t *testing.T, data MonitoringData) string {
	t.Helper()
	var sb strings.Builder
	if err := newSite(t).RenderFragment(&sb, "monitoring-status", data.Lang, data); err != nil {
		t.Fatalf("RenderFragment: %v", err)
	}
	return sb.String()
}

func TestMonitoringFragmentUsesRuntimeClientRateNotLegacyProjection(t *testing.T) {
	data := sampleMonitoring(i18n.LangEN)
	data.Clients[0].UploadBps = 2_000_000
	data.Clients[0].RuntimeUploadBps = 1_000_000
	data.Clients[0].RateAvailable = true
	html := renderMonitoringFragment(t, data)
	mustContain(t, "runtime client rate", html, []string{"1 Mbps"})
	if strings.Contains(html, "2 Mbps") {
		t.Fatal("monitoring UI displayed legacy accounting projection instead of runtime rate")
	}
}

func TestMonitoringAggregateTotalsRequireCompleteObservation(t *testing.T) {
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		data := sampleMonitoring(lang)
		data.Server.TotalsKnown = false
		for _, render := range []struct {
			name string
			html string
		}{
			{"page", renderMonitoringPage(t, data)},
			{"fragment", renderMonitoringFragment(t, data)},
		} {
			t.Run(lang+"/"+render.name, func(t *testing.T) {
				rx := extractIDBlock(t, render.html, "mon-rx", "</span>")
				tx := extractIDBlock(t, render.html, "mon-tx", "</span>")
				for _, got := range []string{rx, tx} {
					if !strings.Contains(got, i18n.T(lang, "state.no_data")) {
						t.Errorf("incomplete aggregate total = %q, want localized unknown state", got)
					}
					if strings.Contains(got, "0 MB") || strings.Contains(got, "1.5 KB") {
						t.Errorf("incomplete aggregate total asserted a number: %q", got)
					}
				}
			})
		}
	}
}

func TestMonitoringProbeKnowledgeAndFragmentStates(t *testing.T) {
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		t.Run(lang, func(t *testing.T) {
			data := sampleMonitoring(lang)
			data.Interface = MonitorInterface{}
			data.RuntimeOK = true // another runtime path succeeding cannot prove this probe.
			for _, render := range []struct {
				name string
				html string
			}{
				{"page", renderMonitoringPage(t, data)},
				{"fragment", renderMonitoringFragment(t, data)},
			} {
				now := extractIDBlock(t, render.html, "mon-now", "</section>")
				if !strings.Contains(now, `class="status status-unknown"`) ||
					!strings.Contains(now, i18n.T(lang, "monitoring.no_poll")) ||
					strings.Contains(now, `class="status status-absent"`) {
					t.Errorf("%s must show an unknown probe result, not confirmed absence", render.name)
				}
			}

			data.Interface.Known = true
			data.Interface.Present = false
			absent := extractIDBlock(t, renderMonitoringFragment(t, data), "mon-now", "</section>")
			if !strings.Contains(absent, `class="status status-absent"`) ||
				!strings.Contains(absent, i18n.T(lang, "monitoring.iface_absent")) {
				t.Error("known absence must be shown as absent")
			}
		})
	}
}

func TestMonitoringFragmentCarriesHistory(t *testing.T) {
	data := sampleMonitoring(i18n.LangEN)
	fragment := renderMonitoringFragment(t, data)
	mustContain(t, "monitoring/fragment-history", fragment, []string{
		`id="mon-poll-state"`, `data-history-interval="5"`,
		`data-generated-at="2026-11-24T21:05:06Z"`,
		`data-mon-history-point data-ts="2026-11-24T21:04:56Z" data-rx-bps="0" data-tx-bps="0"`,
		`data-mon-history-point data-ts="2026-11-24T21:05:01Z" data-rx-bps="1240000" data-tx-bps="760"`,
	})
	if got := strings.Count(fragment, `data-mon-history-point`); got != len(data.History) {
		t.Errorf("history points = %d, want %d", got, len(data.History))
	}
}

func TestMonitoringPeerMissingPollingLabel(t *testing.T) {
	for _, tc := range []struct{ lang, want string }{
		{i18n.LangRU, "нет peer"},
		{i18n.LangEN, "no peer"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			data := sampleMonitoring(tc.lang)
			data.Clients = data.Clients[:1]
			data.Clients[0].PeerPresent = false
			page := renderMonitoringPage(t, data)
			rows := extractIDBlock(t, page, "mon-rows", "</tbody>")
			want := `class="status status-degraded">` + i18n.T(tc.lang, "clients.status.enabled") + " · " + tc.want + `</span>`
			if !strings.Contains(rows, want) {
				t.Fatalf("initial row missing %q", want)
			}
			fragment := renderMonitoringFragment(t, data)
			fragmentRows := extractIDBlock(t, fragment, "mon-rows", "</tbody>")
			if !strings.Contains(fragmentRows, want) {
				t.Fatalf("polling fragment missing translated peer status %q", want)
			}
		})
	}
}

func TestMonitoringServerIndependentStatusFacts(t *testing.T) {
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		t.Run(lang, func(t *testing.T) {
			data := sampleMonitoring(lang)
			data.Clients = []MonitorRow{
				{ID: "disabled-online", Name: "off", Enabled: false, PeerPresent: true, Online: true},
				{ID: "enabled-missing", Name: "missing", Enabled: true, PeerPresent: false},
				{ID: "enabled-offline", Name: "quiet", Enabled: true, PeerPresent: true},
				{ID: "enabled-online", Name: "live", Enabled: true, PeerPresent: true, Online: true},
			}
			html := renderMonitoringPage(t, data)
			rows := extractIDBlock(t, html, "mon-rows", "</tbody>")
			check := func(id, class string, want, absent []string) {
				t.Helper()
				start := strings.Index(rows, `data-id="`+id+`"`)
				if start < 0 {
					t.Fatalf("row %q missing", id)
				}
				end := strings.Index(rows[start:], "</tr>")
				if end < 0 {
					t.Fatalf("row %q missing", id)
				}
				row := rows[start : start+end]
				// One badge per row: the dot is .status::before, so a second
				// .status would add a second, ambiguous dot.
				if got := strings.Count(row, `class="status `); got != 1 {
					t.Errorf("%s row %s: status badges = %d, want 1 (one dot per row)", lang, id, got)
				}
				if badge := `class="status ` + class + `"`; !strings.Contains(row, badge) {
					t.Errorf("%s row %s missing badge %q", lang, id, badge)
				}
				for _, text := range want {
					if !strings.Contains(row, text) {
						t.Errorf("%s row %s missing %q", lang, id, text)
					}
				}
				for _, text := range absent {
					if strings.Contains(row, text) {
						t.Errorf("%s row %s fabricated %q", lang, id, text)
					}
				}
			}
			check("disabled-online", "status-disabled", []string{
				i18n.T(lang, "clients.status.disabled"),
				i18n.T(lang, "clients.status.online_short"),
			}, []string{
				i18n.T(lang, "clients.status.offline_short"),
				i18n.T(lang, "clients.status.peer_missing_short"),
			})
			check("enabled-missing", "status-degraded", []string{
				i18n.T(lang, "clients.status.enabled"),
				i18n.T(lang, "clients.status.peer_missing_short"),
			}, []string{i18n.T(lang, "clients.status.offline_short")})
			check("enabled-offline", "status-offline", []string{
				i18n.T(lang, "clients.status.enabled"),
				i18n.T(lang, "clients.status.offline_short"),
			}, []string{i18n.T(lang, "clients.status.peer_missing_short")})
			check("enabled-online", "status-ok", []string{
				i18n.T(lang, "clients.status.enabled"),
				i18n.T(lang, "clients.status.online_short"),
			}, []string{
				i18n.T(lang, "clients.status.offline_short"),
				i18n.T(lang, "clients.status.peer_missing_short"),
			})

			data.RuntimeOK = false
			data.Clients = data.Clients[:2]
			data.Clients[0].Online = true // cached fact is not trusted without RuntimeOK.
			html = renderMonitoringPage(t, data)
			rows = extractIDBlock(t, html, "mon-rows", "</tbody>")
			if !strings.Contains(rows, `class="status status-disabled">`+i18n.T(lang, "clients.status.disabled")) ||
				!strings.Contains(rows, `class="status status-unknown">`+i18n.T(lang, "clients.status.enabled")+" · "+i18n.T(lang, "monitoring.no_poll")) {
				t.Errorf("%s server render lost stored enabled/runtime-unknown facts", lang)
			}
			for _, fabricated := range []string{"status-ok", "status-offline"} {
				if strings.Contains(rows, `class="status `+fabricated+`"`) {
					t.Errorf("%s server render inferred runtime state %q while polling was unavailable:\n%s", lang, fabricated, rows)
				}
			}
		})
	}
}

func TestMonitoringPollingLifecycle(t *testing.T) {
	node := requireNode(t)
	src, err := fs.ReadFile(assets, "static/js/monitoring.js")
	if err != nil {
		t.Fatal(err)
	}
	script := `
const {src, abort} = JSON.parse(require('fs').readFileSync(0, 'utf8'));
const timers = new Map(); let timerID = 0, tick, intervalMs = 0, ignoreAbort = false;
global.setTimeout = fn => { const id = ++timerID; timers.set(id, fn); return id; };
global.clearTimeout = id => timers.delete(id);
function fireTimer(id) { const fn = timers.get(id); if (!fn) throw Error('timer not pending'); timers.delete(id); fn(); }
class AC {
  constructor() { const listeners = []; this.signal = {addEventListener: (_, fn) => listeners.push(fn)}; this.listeners = listeners; }
  abort() { this.listeners.forEach(fn => fn()); }
}
let updatedWrites = 0;
const updated = {_text: '', get textContent() { return this._text; },
  set textContent(v) { updatedWrites++; this._text = v; }, getAttribute() { return '—'; }};
const chart = {clientWidth: 320, children: [], attrs: {},
  getAttribute(k) { return k === 'data-interval' ? '10' : 'empty'; },
  querySelector(k) { return k === 'svg' ? this.children[0] || null : null; },
  removeChild(n) { this.children.splice(this.children.indexOf(n), 1); },
  appendChild(n) { this.children.push(n); }, setAttribute(k, v) { this.attrs[k] = v; }};
const warning = {hidden: true, textContent: '', getAttribute() { return 'runtime off'; },
  replaceWith(replacement) { nodes['mon-runtime-warning'] = replacement; }};
const online = {textContent: '', getAttribute(k) { return k === 'data-no-poll' ? 'no poll' : null; }};
const nodes = {'mon-chart': chart, 'mon-updated': updated,
  'mon-runtime-warning': warning, 'mon-online': online};
function liveNode(id, data, existingRegion) {
  const region = id === 'mon-clients-panel' ? (existingRegion || {
    classList: {contains(k) { return k === 'mon-table-wrap'; }},
    scrollLeft: 0, scrollTop: 0, focus() { document.activeElement = this; }
  }) : null;
  return {
    id, hidden: id === 'mon-runtime-warning' ? !!data.runtime_ok : false,
    textContent: data.marker || '', classList: {contains() { return false; }},
    getAttribute(k) {
      if (id === 'mon-poll-state' && k === 'data-generated-at') return data.generated_at || null;
      if (id === 'mon-poll-state' && k === 'data-history-interval') return '10';
      if (id === 'mon-runtime-warning' && k === 'data-runtime-off') return 'runtime off';
      return null;
    },
    region,
    querySelectorAll(selector) {
      if (id === 'mon-poll-state' && selector === '[data-mon-history-point]')
        return (data.history || []).map(p => ({getAttribute(k) {
          return k === 'data-ts' ? p.ts : k === 'data-rx-bps' ? String(p.rx_bps)
            : k === 'data-tx-bps' ? String(p.tx_bps) : null;
        }}));
      return region ? [region] : [];
    },
    contains(target) { return region === target; },
    querySelector(selector) { return region && selector === '.mon-table-wrap' ? region : null; },
    replaceWith(replacement) { nodes[id] = replacement; },
    focus() {}
  };
}
class DP {
  parseFromString(source) {
    const data = JSON.parse(source);
    const map = {
      'mon-poll-state': liveNode('mon-poll-state', data),
      'mon-runtime-warning': liveNode('mon-runtime-warning', data),
      'mon-now': liveNode('mon-now', data),
      'mon-clients-panel': liveNode('mon-clients-panel', data)
    };
    return {getElementById(id) { return map[id] || null; }};
  }
}
nodes['mon-now'] = liveNode('mon-now', {});
const initialRegion = {classList: {contains(k) { return k === 'mon-table-wrap'; }},
  scrollLeft: 17, scrollTop: 23, focus() { document.activeElement = this; }};
nodes['mon-clients-panel'] = liveNode('mon-clients-panel', {}, initialRegion);
const document = {getElementById(id) { return nodes[id] || null; }, createElementNS(name) {
  return {localName: name, attrs: {}, children: [], setAttribute(k, v) { this.attrs[k] = v; },
    appendChild(n) { this.children.push(n); }};
}};
document.activeElement = initialRegion;
document.querySelector = selector => selector === '#mon-clients-panel .mon-table-wrap'
  ? nodes['mon-clients-panel'].region : null;
global.DOMParser = DP;
const requests = [];
class XHR {
  open(method, path) { check(method === 'GET' && path === '/monitoring/fragment', 'XHR route changed'); }
  setRequestHeader() {}
  send() {
    const xhr = this;
    const d = {settled: false, resolve(data) {
      if (this.settled) throw Error('already settled');
     this.settled = true; xhr.status = 200; xhr.responseText = JSON.stringify(data); xhr.onload();
    }, reject() {
      if (this.settled) return;
      this.settled = true; xhr.onerror();
    }};
    d.reject = () => { if (!d.settled) { d.settled = true; xhr.onabort(); } };
    xhr.d = d; requests.push(d);
  }
  abort() { this.d.reject(); }
}
function fetch(path, options) {
  check(path === '/monitoring/fragment', 'poller did not request the HTML fragment');
  check(options.cache === 'no-store' && options.credentials === 'same-origin',
    'fetch cache/credential contract changed');
  const d = {options, settled: false, resolve(data) {
    if (this.settled) throw Error('already settled');
    this.settled = true; this.resolveValue({ok: true, text: () => Promise.resolve(JSON.stringify(data))});
  }, reject() {
    if (this.settled) return;
    this.settled = true; this.rejectValue(Error('network failure'));
  }, httpError() {
    if (this.settled) throw Error('already settled');
    this.settled = true; this.resolveValue({ok: false, status: 503, text: () => Promise.resolve('unavailable')});
  }};
  d.promise = new Promise((resolve, reject) => { d.resolveValue = resolve; d.rejectValue = reject; });
  if (options.signal && !ignoreAbort) options.signal.addEventListener('abort', () => d.reject());
  requests.push(d); return d.promise;
}
const windowState = {scrollX: 7, scrollY: 11, addEventListener(event, fn) { if (event === 'resize') this.resize = fn; },
  scrollTo(x, y) { this.lastScroll = [x, y]; }};
new Function('document','window','fetch','setInterval','AbortController','setTimeout','clearTimeout','XMLHttpRequest',src)(
  document, windowState, fetch, (fn, ms) => { tick = fn; intervalMs = ms; },
  abort ? AC : undefined, global.setTimeout, global.clearTimeout, XHR);
const flush = async () => { for (let i=0;i<8;i++) await Promise.resolve(); };
const data = (second, runtime=true, marker='') => ({generated_at: '2099-01-01T00:00:' + String(second).padStart(2, '0') + 'Z',
  runtime_ok: runtime, clients: [{online: marker === 'newer'}], marker,
  history_interval_seconds: 10, history: [
    {ts: '2099-01-01T00:00:00Z', rx_bps: 0, tx_bps: 0},
    {ts: '2099-01-01T00:00:05Z', rx_bps: 1000000, tx_bps: 0}
  ]});
function check(ok, message) { if (!ok) throw Error(message); }
(async () => {
  check(intervalMs === 10000, 'default polling cadence changed');
  if (!abort) {
    // The XHR fallback physically aborts each hung request at its deadline.
    tick(); check(requests.length === 2, 'second permanently pending request missing');
    const id = [...timers.keys()][0]; fireTimer(id);
    fireTimer([...timers.keys()][0]);
    await flush();
    tick(); check(requests.length === 3, 'polling did not recover after XHR abort');
    requests[2].resolve(data(2)); await flush();
    tick(); check(requests.length === 4, 'manual/timer polling did not resume after successful recovery');
    requests[3].resolve(data(3)); await flush();
    check(updated.textContent !== '', 'no-AbortController successful response was not applied');
    return;
  }
  // Initial success, then concurrent later polls. The pool remains strictly capped.
  requests[0].resolve({runtime_ok:false, clients:[]}); await flush();
  check(updated.textContent === '' && warning.hidden, 'missing generated_at was accepted as a fragment');
  tick(); requests[1].resolve(data(0)); await flush();
  check(updated.textContent !== '', 'initial timestamped success was not applied: ' + JSON.stringify({clock:updated.textContent, warning:nodes['mon-runtime-warning'].hidden, now:nodes['mon-now'].textContent, pending:requests[1].settled}));
  check(document.activeElement.classList.contains('mon-table-wrap'), 'table focus was lost during fragment replacement');
  check(document.activeElement.scrollLeft === 17 && document.activeElement.scrollTop === 23,
    'table scroll position was lost during fragment replacement');
  check(JSON.stringify(windowState.lastScroll) === '[7,11]', 'page scroll position was not restored');
  check(chart.children.length === 1 &&
    chart.children[0].children.some(n => n.attrs.class === 'spark-rx'),
    'fragment history did not render the existing chart');
  windowState.resize();
  fireTimer([...timers.keys()].slice(-1)[0]);
  check(chart.children.length === 1, 'resize lost or duplicated the chart');
  tick(); tick(); check(requests.length === 4, 'second concurrent poll did not use the free slot');
  tick(); check(requests.length === 4, 'polling exceeded the concurrency cap');

  // Newer success followed by the older request's failure must keep the
  // accepted snapshot and its clock.
  let writes = updatedWrites;
  requests[3].resolve(data(2, false, 'newest')); await flush();
  check(!nodes['mon-runtime-warning'].hidden && updatedWrites === writes + 1, 'newer runtime state was not displayed');
  check(nodes['mon-now'].textContent === 'newest', 'newer fragment state was not applied');
  requests[2].reject(); await flush();
  check(updatedWrites === writes + 1 && !nodes['mon-runtime-warning'].hidden && nodes['mon-now'].textContent === 'newest',
    'older failure changed the accepted newer snapshot or displayed data');

  // A later-started request can read newer facts but finish earlier; its
  // completion timestamp can tie the delayed earlier request's timestamp.
  tick(); tick(); check(requests.length === 6, 'second concurrent pair missing');
  requests[5].resolve(data(4, true, 'newer')); await flush();
  writes = updatedWrites;
  requests[4].resolve(data(4, false, 'older-same-time')); await flush();
  check(nodes['mon-runtime-warning'].hidden && updatedWrites === writes && nodes['mon-now'].textContent === 'newer',
    'older success replaced newer runtime/data state');

  // A newer failure does not invalidate a still-pending older request; its
  // timestamp may still be newer than the last displayed snapshot.
  tick(); tick(); check(requests.length === 8, 'failure/old-success pair missing');
  writes = updatedWrites;
  requests[7].reject(); await flush();
  check(updatedWrites === writes, 'newer failure changed the accepted snapshot clock');
  requests[6].resolve(data(5, true, 'older-but-newer-data')); await flush();
  check(updatedWrites === writes + 1 && nodes['mon-runtime-warning'].hidden, 'pending older success was incorrectly invalidated by newer failure');

  // A timestampless response can initialize an empty page but must not overwrite
  // an already accepted timestamped state.
  tick(); writes = updatedWrites;
  requests[8].resolve({runtime_ok:false, clients:[]}); await flush();
  check(nodes['mon-runtime-warning'].hidden && updatedWrites === writes, 'malformed fragment must not replace data or the snapshot clock');

  // A late resolution/rejection after timeout is ignored; the slot is retained
  // until the underlying request settles, so physical fetches remain bounded.
  ignoreAbort = true; tick(); check(requests.length === 10, 'timed request not started');
  writes = updatedWrites;
  const timeoutID = [...timers.keys()][0]; fireTimer(timeoutID); await flush();
  check(updatedWrites === writes, 'timeout changed the accepted snapshot clock');
  for (let i=0;i<5;i++) tick();
  check(requests.length === 11, 'timed-out unresolved fetch slot was released prematurely');
  requests[9].resolve(data(8, false, 'late')); await flush();
  check(nodes['mon-runtime-warning'].hidden && updatedWrites === writes &&
    nodes['mon-now'].textContent === 'older-but-newer-data',
    'late post-timeout response changed displayed state');
  requests[10].resolve(data(9)); await flush();
  tick(); check(requests.length === 12, 'polling did not recover after request settled');
  requests[11].resolve(data(10)); await flush();
  ignoreAbort = true; tick(); check(requests.length === 13, 'delayed-failure request missing');
  fireTimer([...timers.keys()][0]);
  tick(); check(requests.length === 14, 'new request did not start alongside timed-out request');
  requests[13].resolve(data(12, false)); await flush();
  writes = updatedWrites;
  requests[12].reject(); await flush();
  check(!nodes['mon-runtime-warning'].hidden && updatedWrites === writes, 'late post-timeout rejection changed the newer success');
  ignoreAbort = false;
  tick(); check(requests.length === 15, 'latest failure probe request missing');
  writes = updatedWrites;
  requests[14].httpError(); await flush();
  check(updatedWrites === writes && !nodes['mon-runtime-warning'].hidden, 'latest HTTP failure changed the snapshot clock or runtime state');

  // Repeated hangs: the cap is physical while abort is honored; aborted
  // requests reject, release slots and allow subsequent polling.
  tick(); tick(); tick(); check(requests.length === 17, 'repeated pending polls exceeded the cap');
  [...timers.keys()].forEach(fireTimer); await flush();
  check(requests.filter(r => !r.settled).length <= 2, 'more than two physical requests stayed active');
  tick(); check(requests.length === 18, 'polling did not recover after aborted hangs');
})().catch(err => { console.error(err); process.exitCode = 1; });
`
	for _, abort := range []bool{true, false} {
		t.Run(fmt.Sprintf("AbortController=%t", abort), func(t *testing.T) {
			input, err := json.Marshal(map[string]any{"src": string(src), "abort": abort})
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(node, "-e", script)
			cmd.Stdin = strings.NewReader(string(input))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("monitoring lifecycle: %v\n%s", err, out)
			}
		})
	}
}

// TestMonitoringPageStates — состояния страницы Monitoring (ТЗ §9.1/§10):
// наполненный снимок с историей, пустой снимок без опроса, недоступные
// счётчики и недоступный runtime. Недоступные данные не выдаются за нули
// (нет данных ≠ 0, §3.4).
func TestMonitoringPageStates(t *testing.T) {
	t.Run("empty-no-poll", func(t *testing.T) {
		data := MonitoringData{Base: NewBase(PageMonitoring, i18n.LangEN, ThemeLight)}
		html := renderMonitoringPage(t, data)
		mustContain(t, "monitoring/empty", html, []string{
			"AWG polling is unavailable",
			"No polling",
			"No data",
			"History will appear after the first measurements",
			"No clients yet.",
			`<td class="empty" colspan="5">`,
			`id="mon-updated"`, `id="mon-chart"`, `id="mon-refresh"`,
			"Updated",
		})
		for _, gone := range []string{`id="mon-freshness"`, `id="mon-age"`, `class="freshness`} {
			if strings.Contains(html, gone) {
				t.Errorf("empty monitoring page must not render the removed freshness pill (%s)", gone)
			}
		}
		for _, zero := range []string{"0 bps", ">0 MB<", "0 / 0", "Enabled ·"} {
			if strings.Contains(html, zero) {
				t.Errorf("unpolled %q must not render as a fabricated value", zero)
			}
		}
		if n := strings.Count(html, "—"); n < 2 {
			t.Errorf("placeholder dashes = %d, want ≥2 for the empty chart summary", n)
		}
		// Страница read-only (ТЗ §7.3): мутаций и HTMX-атрибутов нет —
		// автообновление идёт через fetch HTML-фрагмента (контракт §14.2).
		if strings.Contains(html, `method="get"`) ||
			strings.Contains(html, "hx-get") || strings.Contains(html, "hx-post") {
			t.Error("monitoring page must stay read-only: no GET forms, no HTMX attributes")
		}
	})

	t.Run("counters-off", func(t *testing.T) {
		data := sampleMonitoring(i18n.LangRU)
		data.Server.CountersOK = false
		data.Server.TotalsKnown = false
		data.Server.RateAvailable = false
		data.Server.At = time.Time{}
		data.Clients[0].CountersOK = false
		data.Clients[0].RateAvailable = false
		html := renderMonitoringPage(t, data)
		now := extractIDBlock(t, html, "mon-now", "</section>")
		// Опрос успешен (RuntimeOK=true), но счётчики недоступны: суммы/
		// трафик остаются локализованным no-data, скорости используют «—».
		mustContain(t, "monitoring/counters-off", html, []string{
			"awg0", "1 / 2", "онлайн", "Отключён",
			"Нет данных", "Счётчики ещё не опрошены",
		})
		for _, gone := range []string{"&lt;0.01 MB", "1.05 MB", "1.24 Mbps", "&lt;0.01 Mbps", "0 bps", ">0 MB<"} {
			if strings.Contains(now, gone) {
				t.Errorf("%q must not render in the now panel when CountersOK=false", gone)
			}
		}
		if !strings.Contains(now, `id="mon-rx-bps" data-none="—" data-no-data="—">—</span>`) ||
			!strings.Contains(now, `id="mon-tx-bps" data-none="—" data-no-data="—">—</span>`) {
			t.Error("unavailable server rates must render the selected dash placeholder")
		}
		if n := strings.Count(html, "Нет данных"); n < 3 {
			t.Errorf("no-data cells = %d, want ≥3 for totals and client traffic", n)
		}
	})

	t.Run("counters-stale", func(t *testing.T) {
		data := sampleMonitoring(i18n.LangRU)
		data.Server.CountersOK = false
		data.Server.TotalsKnown = false
		data.Server.RateAvailable = false
		data.Server.At = time.Date(2026, 11, 24, 21, 5, 6, 0, time.UTC)
		data.Clients[0].CountersOK = false
		data.Clients[0].RateAvailable = false
		html := renderMonitoringPage(t, data)
		mustContain(t, "monitoring/counters-stale", html, []string{
			"Данные устарели", "Последний успешный опрос:", "21:05:06 (UTC)</time>",
			"Нет данных", "awg0", "1 / 2",
		})
		if strings.Contains(html, "Данные на 21:05:06") {
			t.Error("stale counters must not be presented as fresh")
		}
	})

	t.Run("runtime-off", func(t *testing.T) {
		data := sampleMonitoring(i18n.LangRU)
		data.RuntimeOK = false
		data.Server.CountersOK = false
		data.Server.RateAvailable = false
		data.Server.At = time.Time{}
		data.Clients[0].Online = true // runtime недоступен: online не выводится
		data.Clients[0].CountersOK = false
		data.Clients[0].RateAvailable = false
		html := renderMonitoringPage(t, data)
		now := extractIDBlock(t, html, "mon-now", "</section>")
		rows := extractIDBlock(t, html, "mon-rows", "</tbody>")
		mustContain(t, "monitoring/runtime-off", html, []string{
			"Опрос AWG недоступен", "Нет опроса", "Нет данных", `status-disabled">Отключён`,
		})
		for _, fabricated := range []string{"онлайн", "не в сети"} {
			if strings.Contains(rows, fabricated) {
				t.Errorf("runtime-off must not fabricate visible status %q", fabricated)
			}
		}
		for _, fabricated := range []string{"1 / 2", "0 / 0", "0 bps", ">0 MB<"} {
			if strings.Contains(now, fabricated) {
				t.Errorf("runtime-off must not fabricate %q in the now panel", fabricated)
			}
		}
	})

	t.Run("runtime-warning-initial-both-languages", func(t *testing.T) {
		for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
			t.Run(lang, func(t *testing.T) {
				data := sampleMonitoring(lang)
				data.RuntimeOK = false
				html := renderMonitoringPage(t, data)
				warning := i18n.T(lang, "monitoring.runtime_off")
				rows := extractIDBlock(t, html, "mon-rows", "</tbody>")
				if !strings.Contains(rows, `class="status status-disabled">`+
					i18n.T(lang, "clients.status.disabled")) ||
					!strings.Contains(rows, `class="status status-unknown">`+
						i18n.T(lang, "clients.status.enabled")+" · "+i18n.T(lang, "monitoring.no_poll")) {
					t.Errorf("initial runtime-off rows lost known/unknown distinction: %s", lang)
				}
				if !strings.Contains(html, `id="mon-runtime-warning"`) ||
					!strings.Contains(html, `data-runtime-off="`+warning+`"`) ||
					!strings.Contains(html, `id="mon-runtime-warning" data-runtime-off="`+warning+`">`+warning+`</p>`) {
					t.Errorf("initial no-JS runtime warning missing or not localized: %s", lang)
				}
				data.RuntimeOK = true
				html = renderMonitoringPage(t, data)
				if !strings.Contains(html, `id="mon-runtime-warning"`) ||
					!strings.Contains(html, `id="mon-runtime-warning" data-runtime-off="`+warning+`" hidden></p>`) {
					t.Errorf("initial successful runtime warning must be hidden: %s", lang)
				}
			})
		}
	})

	t.Run("refresh-link-is-no-js-only", func(t *testing.T) {
		for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
			html := renderMonitoringPage(t, sampleMonitoring(lang))
			mustContain(t, "monitoring/refresh-noscript/"+lang, html, []string{
				`<noscript><a class="btn btn-secondary btn-sm" id="mon-refresh" href="/monitoring">` +
					i18n.T(lang, "monitoring.refresh") + `</a></noscript>`,
			})
			for _, gone := range []string{`id="mon-refresh-status"`, `id="live-status"`} {
				if strings.Contains(html, gone) {
					t.Errorf("%s: JS-only refresh state must be gone (%s)", lang, gone)
				}
			}
		}
	})
}

func TestMonitoringRateAvailabilityIsIndependentOfCounters(t *testing.T) {
	data := sampleMonitoring(i18n.LangEN)
	data.Server.RateAvailable = false
	data.Clients[0].RateAvailable = false
	html := renderMonitoringPage(t, data)
	now := extractIDBlock(t, html, "mon-now", "</section>")
	rows := extractIDBlock(t, html, "mon-rows", "</tbody>")
	if !strings.Contains(now, "1.05 MB") ||
		strings.Contains(now, "1.24 Mbps") || strings.Contains(now, "&lt;0.01 Mbps") ||
		strings.Contains(rows, "1.24 Mbps") || strings.Contains(rows, "&lt;0.01 Mbps") {
		t.Error("counters must remain visible while unmeasured rates stay hidden")
	}
}

func TestMonitoringClientRateRequiresFreshPresentPeer(t *testing.T) {
	for _, tc := range []struct {
		name        string
		countersOK  bool
		peerPresent bool
	}{
		{name: "counters unavailable", countersOK: false, peerPresent: true},
		{name: "peer vanished", countersOK: true, peerPresent: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := sampleMonitoring(i18n.LangEN)
			data.Clients[0].RateAvailable = true
			data.Clients[0].CountersOK = tc.countersOK
			data.Clients[0].PeerPresent = tc.peerPresent
			rows := extractIDBlock(t, renderMonitoringPage(t, data), "mon-rows", "</tbody>")
			if strings.Contains(rows, "1.24 Mbps") || strings.Contains(rows, "&lt;0.01 Mbps") {
				t.Fatal("rate from an earlier window must not accompany unavailable current counters")
			}
		})
	}
	t.Run("measured-zero", func(t *testing.T) {
		data := sampleMonitoring(i18n.LangEN)
		data.Server.RxBps = 0
		data.Server.TxBps = 0
		data.Clients[0].UploadBps = 0
		data.Clients[0].DownloadBps = 0
		page := renderMonitoringPage(t, data)
		now := extractIDBlock(t, page, "mon-now", "</section>")
		rows := extractIDBlock(t, page, "mon-rows", "</tbody>")
		if !strings.Contains(now, "0 Mbps") || !strings.Contains(rows, "0 Mbps") {
			t.Fatal("available measured zero must remain visible for aggregate and client rates")
		}
	})
}

// TestMonitoringPeersNotPresented — runtime peers stay in the internal
// Monitoring snapshot but are not a user-facing denominator or subline text.
// The subline keeps the port only; the server template and polling JS expose no
// peer count.
func TestMonitoringPeersNotPresented(t *testing.T) {
	html := renderMonitoringPage(t, sampleMonitoring(i18n.LangRU))
	for _, gone := range []string{"Peers", "Пиров", "data-peers", "mon-iface-peers"} {
		if strings.Contains(html, gone) {
			t.Errorf("monitoring page must not present peer count via %q", gone)
		}
	}
	mustContain(t, "monitoring/peerless-subline", html, []string{
		`id="mon-iface-sub" data-none="—">55424</span>`,
		i18n.T(i18n.LangRU, "monitoring.online"), "1 / 2",
	})
	raw, err := fs.ReadFile(assets, "static/js/monitoring.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	for _, forbidden := range []string{"data-peers", "ifacePeers", "peersTpl"} {
		if strings.Contains(src, forbidden) {
			t.Errorf("monitoring.js still wires peer display %q", forbidden)
		}
	}
	if !strings.Contains(src, "fetch('/monitoring/fragment'") {
		t.Error("monitoring.js must poll the HTML fragment")
	}
}

// TestMonitoringJSNoInnerHTML — polling пишет данные только через textContent
// и DOM-узлы; innerHTML с серверными данными запрещён.
func TestMonitoringJSNoInnerHTML(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/js/monitoring.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	for _, forbidden := range []string{"innerHTML", "insertAdjacentHTML", "outerHTML"} {
		if strings.Contains(src, forbidden) {
			t.Errorf("monitoring.js must not use %s with server data", forbidden)
		}
	}
	for _, want := range []string{"textContent", "/monitoring/fragment", "DOMParser"} {
		if !strings.Contains(src, want) {
			t.Errorf("monitoring.js lacks %q", want)
		}
	}
}

// TestMonitoringJSConsumesServerFragment — rendered status labels and values
// remain owned by the localized server fragment.
func TestMonitoringJSLabelQuoteStrip(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/js/monitoring.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "readFragment(source)") ||
		!strings.Contains(string(raw), "replaceLive(fragment)") {
		t.Error("poller must apply the localized server-rendered fragment")
	}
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
			// Ошибочное поле: hint-id остаётся первым в aria-describedby,
			// err-id дописывается к нему, aria-invalid относится к тому же input.
			`name="online_threshold_seconds" value="" autocomplete="off" required` +
				` aria-describedby="hint-mon-online err-mon-online" aria-invalid="true"`,
			`id="hint-mon-online"`, `id="err-mon-online"`,
			i18n.T(i18n.LangRU, "err.required"),
			// Второе ошибочное поле следует тому же порядку и сохраняет echo.
			`name="metrics_retention_hours" value="99999" autocomplete="off" required` +
				` aria-describedby="hint-mon-metrics-ret err-mon-metrics-ret" aria-invalid="true"`,
			`id="err-mon-metrics-ret"`,
			i18n.T(i18n.LangRU, "err.form"),
			// Валидные поля: echo сохранён, hint остаётся связанным, invalid нет.
			`name="metrics_max_points" value="50000" autocomplete="off" required` +
				` aria-describedby="hint-mon-metrics-points"`,
			`name="events_retention_hours" value="720" autocomplete="off" required` +
				` aria-describedby="hint-mon-events-ret"`,
			`name="events_max_items" value="5000" autocomplete="off" required` +
				` aria-describedby="hint-mon-events-max"`,
			i18n.T(i18n.LangRU, "settings.mon_online_hint"),
		})
		// Ошибка и hint связаны именно с ошибочными полями; валидные поля не
		// получают aria-invalid и err-id.
		for field, want := range map[string]string{
			"online_threshold_seconds": "true",
			"metrics_retention_hours":  "true",
			"metrics_max_points":       "",
			"events_retention_hours":   "",
			"events_max_items":         "",
		} {
			if got := tagAttr(t, form, `name="`+field+`"`, "aria-invalid"); got != want {
				t.Errorf("%s aria-invalid = %q, want %q", field, got, want)
			}
		}
		for _, id := range []string{
			"err-mon-metrics-points", "err-mon-events-ret", "err-mon-events-max",
		} {
			if strings.Contains(form, `id="`+id+`"`) {
				t.Errorf("error id %q must not render for a valid field", id)
			}
		}
		hint := i18n.T(i18n.LangRU, "settings.mon_online_hint")
		if !strings.Contains(hint, "≤") || strings.Contains(hint, "<") {
			t.Errorf("online threshold hint must use the <= boundary: %q", hint)
		}
	})

	t.Run("retention-note-before-save", func(t *testing.T) {
		b := NewBase(PageSettings, i18n.LangRU, ThemeSystem)
		b.Username = "admin"
		var sb strings.Builder
		if err := s.Render(&sb, PageSettings, i18n.LangRU, SettingsData{Base: b}); err != nil {
			t.Fatal(err)
		}
		form := extractForm(t, sb.String(), "/settings/monitoring")
		note := strings.Index(form, i18n.T(i18n.LangRU, "settings.mon.retention_note"))
		save := strings.Index(form, `class="form-actions settings-apply"`)
		if note < 0 || save < 0 || note > save {
			t.Errorf("retention note must precede the Save action: note=%d save=%d", note, save)
		}
	})
}

// TestOnlineThresholdHintBoundary — Settings copy must state the same inclusive
// boundary as clients.List (HandshakeAgo <= threshold), not a strict "<".
func TestOnlineThresholdHintBoundary(t *testing.T) {
	ru := i18n.T(i18n.LangRU, "settings.mon_online_hint")
	en := i18n.T(i18n.LangEN, "settings.mon_online_hint")
	if ru != "Клиент считается онлайн, когда возраст последнего рукопожатия в пределах порога (≤)." {
		t.Errorf("RU online hint = %q, want inclusive boundary copy", ru)
	}
	if en != "A client counts as online when the last handshake age is within the threshold (≤)." {
		t.Errorf("EN online hint = %q, want inclusive boundary copy", en)
	}
	for lang, hint := range map[string]string{"ru": ru, "en": en} {
		if !strings.Contains(hint, "≤") {
			t.Errorf("%s online hint lacks inclusive ≤: %q", lang, hint)
		}
		if strings.Contains(hint, "<") {
			t.Errorf("%s online hint uses strict <: %q", lang, hint)
		}
	}
	if !strings.Contains(ru, "в пределах") || !strings.Contains(en, "within") {
		t.Errorf("online hint must state the inclusive range: ru=%q en=%q", ru, en)
	}
	src, err := os.ReadFile("../clients/service.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "HandshakeAgo <= res.Threshold") {
		t.Fatal("clients.List online boundary changed; review the Settings hint copy")
	}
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
				`enctype="multipart/form-data" data-submit-pending="` + i18n.T(i18n.LangRU, "action.pending") + `">`,
			`type="file" name="file"`,
			`type="checkbox" name="confirm" value="restore" required`,
			`class="btn btn-destructive" type="submit"`,
			// P4: явное последствие в danger zone + детали без дублирования.
			i18n.T(i18n.LangRU, "settings.restore_consequence"),
			i18n.T(i18n.LangRU, "settings.restore_detail"),
			i18n.T(i18n.LangRU, "settings.backup_download_hint"),
		})
		// Восстановление — отдельная опасная зона под нейтральной секцией.
		dz := strings.Index(html, `class="danger-zone`)
		restoreAt := strings.Index(html, `action="/settings/restore"`)
		backupAt := strings.Index(html, `href="/settings/backup"`)
		if dz < 0 || restoreAt < dz || backupAt > dz {
			t.Error("restore form must live inside a danger zone below the backup link")
		}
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
		d.Backup.Restore.Errors = map[string]string{
			"_form": i18n.T(i18n.LangRU, "err.restore_invalid"),
		}
		form := extractForm(t, render(d), "/settings/restore")
		if strings.Contains(form, `name="confirm" value="restore" checked`) {
			t.Fatal("restore requires a fresh acknowledgement")
		}
		mustContain(t, "settings/backup-form-error", form, []string{
			`role="alert"`,
			i18n.T(i18n.LangRU, "err.restore_invalid"),
			`name="confirm" value="restore" required>`, // require fresh acknowledgement
		})
	})
}

// TestSettingsSectionsGrouping — P4: секции по намерению вместо пяти
// одинаковых карточек; тема/язык сохранены; форма мониторинга — два fieldset
// с человекочитаемыми подписями, единицами и подсказками при технических именах
// полей; восстановление отделено danger-зоной с явным последствием.
func TestSettingsSectionsGrouping(t *testing.T) {
	s := newSite(t)
	b := NewBase(PageSettings, i18n.LangRU, ThemeLight)
	b.Username = "admin"
	data := SettingsData{
		Base:   b,
		Backup: BackupInfo{DownloadPath: "/settings/backup"},
		Monitoring: SettingsMonitoringForm{
			OnlineThresholdSeconds: "180", MetricsRetentionHours: "24",
			MetricsMaxPoints: "50000", EventsRetentionHours: "720",
			EventsMaxItems: "5000",
		},
	}
	var sb strings.Builder
	if err := s.Render(&sb, PageSettings, i18n.LangRU, data); err != nil {
		t.Fatal(err)
	}
	html := sb.String()

	mustContain(t, "settings/sections", html, []string{
		// Секции по намерению.
		i18n.T(i18n.LangRU, "settings.section.account"),
		i18n.T(i18n.LangRU, "settings.current_user") + `: <span class="mono">admin</span>`,
		i18n.T(i18n.LangRU, "settings.section.appearance"),
		i18n.T(i18n.LangRU, "settings.mon_title"),
		i18n.T(i18n.LangRU, "settings.section.backup"),
		i18n.T(i18n.LangRU, "settings.section.restore"),
		i18n.T(i18n.LangRU, "settings.versions"),
		// Тема и язык: те же контролы, что подхватывает panel.js.
		`name="theme" value="light" data-theme-set="light" aria-pressed="true"`,
		`name="theme" value="dark" data-theme-set="dark" aria-pressed="false"`,
		`name="theme" value="system" data-theme-set="system"`,
		`action="/settings/lang"`, `name="lang"`,
		// Мониторинг: одна форма, один fieldset данных; online-поле без
		// дублирующего legend.
		`<form class="form" method="post" action="/settings/monitoring" data-submit-pending="` + i18n.T(i18n.LangRU, "action.pending") + `">`,
		`<legend class="group-legend">` + i18n.T(i18n.LangRU, "settings.mon.legend_data") + `</legend>`,
		// Человеческие подписи и единицы рядом с техническими именами.
		"Порог онлайна",
		i18n.T(i18n.LangRU, "settings.mon.metrics_ret_label"),
		i18n.T(i18n.LangRU, "settings.mon.points_label"),
		i18n.T(i18n.LangRU, "settings.mon.events_ret_label"),
		i18n.T(i18n.LangRU, "settings.mon.events_max_label"),
		`class="input-unit-tag">` + i18n.T(i18n.LangRU, "settings.mon.unit_seconds") + `</span>`,
		`class="input-unit-tag">` + i18n.T(i18n.LangRU, "settings.mon.unit_points") + `</span>`,
		`class="input-unit-tag">` + i18n.T(i18n.LangRU, "settings.mon.unit_items") + `</span>`,
		i18n.T(i18n.LangRU, "settings.mon_online_hint"),
		i18n.T(i18n.LangRU, "settings.mon.hours_human"),
		i18n.T(i18n.LangRU, "settings.mon.points_hint"),
		i18n.T(i18n.LangRU, "settings.mon.items_hint"),
		i18n.T(i18n.LangRU, "settings.mon.retention_note"),
		"Диапазон 1–2160, по умолчанию 24.",
		"Диапазон 60–500000, по умолчанию 50000.",
		"Диапазон 1–8760, по умолчанию 720.",
		"Диапазон 100–200000, по умолчанию 5000.",
		// Danger zone восстановления: явное последствие и детали.
		`class="danger-zone settings-section settings-span settings-restore"`,
		i18n.T(i18n.LangRU, "settings.restore_consequence"),
		i18n.T(i18n.LangRU, "settings.restore_detail"),
	})
	if strings.Contains(html, `class="grid grid-settings"`) {
		t.Error("settings must not fall back to the five-equal-cards grid")
	}
	onlineHint := i18n.T(i18n.LangRU, "settings.mon_online_hint")
	if !strings.Contains(onlineHint, "≤") || strings.Contains(onlineHint, "<") {
		t.Errorf("settings online hint must use the <= boundary: %q", onlineHint)
	}
	if strings.Contains(html, "Статус Online") || strings.Contains(html, "Online status") {
		t.Error("online group legend must not duplicate the single online field label")
	}
	if got := strings.Count(html, `<legend class="group-legend">`); got != 1 {
		t.Errorf("settings monitoring legends = %d, want 1 (data retention only)", got)
	}
	hoursTag := `class="input-unit-tag">` + i18n.T(i18n.LangRU, "settings.mon.unit_hours") + `</span>`
	if n := strings.Count(html, hoursTag); n != 2 {
		t.Errorf("hours unit rendered %d times, want 2 (both retention fields)", n)
	}

	// Пустые версии: «Нет данных» с причиной, а не просто «—».
	var eb strings.Builder
	if err := s.Render(&eb, PageSettings, i18n.LangRU,
		SettingsData{Base: NewBase(PageSettings, i18n.LangRU, ThemeSystem)}); err != nil {
		t.Fatal(err)
	}
	empty := eb.String()
	mustContain(t, "settings/versions-empty", empty, []string{
		i18n.T(i18n.LangRU, "state.no_data"),
		i18n.T(i18n.LangRU, "settings.versions_panel_none"),
		i18n.T(i18n.LangRU, "settings.versions_awg_none"),
	})
	if n := strings.Count(empty, i18n.T(i18n.LangRU, "state.no_data")); n != 2 {
		t.Errorf("no-data rendered %d times, want 2 (panel + AWG)", n)
	}
}

// TestSettingsCompactLayout — компактная админ-консоль: плоские секции на
// волосяных границах вместо card soup, пара account/appearance в две колонки
// на desktop, поля в settings-fields, версии — inline-строка.
func TestSettingsCompactLayout(t *testing.T) {
	s := newSite(t)
	b := NewBase(PageSettings, i18n.LangRU, ThemeLight)
	b.Username = "admin"
	data := SettingsData{
		Base:         b,
		PanelVersion: "0.2.0", AWGVersion: "1.0.20261101",
		Backup: BackupInfo{DownloadPath: "/settings/backup"},
		Monitoring: SettingsMonitoringForm{
			OnlineThresholdSeconds: "180", MetricsRetentionHours: "24",
			MetricsMaxPoints: "50000", EventsRetentionHours: "720",
			EventsMaxItems: "5000",
		},
	}
	var sb strings.Builder
	if err := s.Render(&sb, PageSettings, i18n.LangRU, data); err != nil {
		t.Fatal(err)
	}
	html := sb.String()

	mustContain(t, "settings/compact", html, []string{
		`class="settings-page"`,
		`class="settings-row"`,
		`class="settings-section settings-account"`,
		`class="settings-section settings-appearance"`,
		`class="settings-section settings-span settings-monitoring"`,
		`class="settings-section settings-span settings-backup"`,
		`class="settings-section settings-span settings-about"`,
		`class="danger-zone settings-section settings-span settings-restore"`,
		`class="settings-two"`,
	})
	if strings.Contains(html, `class="card`) {
		t.Error("settings sections must be flat, not cards")
	}
	if n := strings.Count(html, `class="form-grid settings-fields"`); n != 3 {
		t.Errorf("settings field grids = %d, want 3 (account + two monitoring fieldsets)", n)
	}

	// Save sits under the monitoring fields it commits, not above them.
	mon := extractForm(t, html, "/settings/monitoring")
	applyAt := strings.Index(mon, `class="form-actions settings-apply"`)
	lastField := strings.LastIndex(mon, `name="events_max_items"`)
	if applyAt < 0 || lastField < 0 || applyAt < lastField {
		t.Errorf("monitoring Save must follow the fields (apply=%d, last field=%d)", applyAt, lastField)
	}

	// Appearance first, then account → monitoring → backup →
	// restore → versions.
	order := []string{
		`class="settings-section settings-appearance"`,
		`class="settings-section settings-account"`,
		`class="settings-section settings-span settings-monitoring"`,
		`class="settings-section settings-span settings-backup"`,
		`class="danger-zone settings-section settings-span settings-restore"`,
		`class="settings-section settings-span settings-about"`,
	}
	last := -1
	for _, marker := range order {
		at := strings.Index(html, marker)
		if at < 0 || at <= last {
			t.Fatalf("settings section order broken at %q (at=%d, previous=%d)", marker, at, last)
		}
		last = at
	}
}

// TestThemeSegmentPostFallback (contract §12): theme is a segmented control
// whose buttons submit name=theme through the native POST form, so the choice
// still works without JS; JS only applies it immediately. Exactly one segment
// is pressed and it matches the active theme.
func TestThemeSegmentPostFallback(t *testing.T) {
	b := NewBase(PageSettings, i18n.LangRU, ThemeDark)
	b.Username = "admin"
	var sb strings.Builder
	if err := newSite(t).Render(&sb, PageSettings, i18n.LangRU, SettingsData{Base: b}); err != nil {
		t.Fatal(err)
	}
	html := sb.String()
	mustContain(t, "settings/theme-form", html, []string{
		`<form method="post" action="/settings/theme" data-submit-pending="` + i18n.T(i18n.LangRU, "action.pending") + `">`,
	})
	form := extractForm(t, html, "/settings/theme")
	if strings.Contains(form, "href=") || strings.Contains(form, "<a ") {
		t.Error("theme must stay a POST form, not a JS-only link")
	}
	if n := strings.Count(form, `class="seg-btn"`); n != 3 {
		t.Errorf("theme segments = %d, want 3 (light/dark/system)", n)
	}
	for _, theme := range []string{"light", "dark", "system"} {
		marker := `name="theme" value="` + theme + `"`
		if got := tagAttr(t, form, marker, "type"); got != "submit" {
			t.Errorf("theme %q button type = %q, want submit (no-JS fallback)", theme, got)
		}
		if got := tagAttr(t, form, marker, "data-theme-set"); got != theme {
			t.Errorf("theme %q data-theme-set = %q, want %q", theme, got, theme)
		}
		want := "false"
		if theme == "dark" {
			want = "true"
		}
		if got := tagAttr(t, form, marker, "aria-pressed"); got != want {
			t.Errorf("theme %q aria-pressed = %q, want %q", theme, got, want)
		}
	}
	if n := strings.Count(form, `aria-pressed="true"`); n != 1 {
		t.Errorf("pressed theme segments = %d, want exactly 1", n)
	}
}

// TestPasswordDisclosureState (contract §12): the password form is a native
// disclosure. Its summary carries the login and the "Change password…"
// affordance but no form controls; errors open it and keep the field error
// attached, while the three required POST fields stay intact.
func TestPasswordDisclosureState(t *testing.T) {
	s := newSite(t)
	render := func(errors map[string]string) string {
		t.Helper()
		b := NewBase(PageSettings, i18n.LangRU, ThemeLight)
		b.Username = "admin"
		var sb strings.Builder
		if err := s.Render(&sb, PageSettings, i18n.LangRU, SettingsData{Base: b, Errors: errors}); err != nil {
			t.Fatal(err)
		}
		return sb.String()
	}

	closed := extractIDBlock(t, render(nil), "settings-password", "</details>")
	if strings.Contains(closed, `id="settings-password" open`) {
		t.Error("password disclosure must stay closed without errors")
	}
	summary := extractTagBlock(t, closed, `class="settings-password-summary"`, "</summary>")
	mustContain(t, "settings/password-summary", summary, []string{
		i18n.T(i18n.LangRU, "settings.current_user") + `: <span class="mono">admin</span>`,
		i18n.T(i18n.LangRU, "settings.password_change"),
	})
	for _, control := range []string{"<input", "<button", "<form"} {
		if strings.Contains(summary, control) {
			t.Errorf("password summary must not contain %s; it is the disclosure control, not the form", control)
		}
	}
	mustContain(t, "settings/password-form-open", closed, []string{
		`<form class="form" method="post" action="/settings/password" data-submit-pending="` + i18n.T(i18n.LangRU, "action.pending") + `">`,
	})
	form := extractForm(t, closed, "/settings/password")
	for _, field := range []string{"current_password", "new_password", "confirm_password"} {
		mustContain(t, "settings/password-field/"+field, form, []string{
			`type="password" name="` + field + `"`,
		})
	}
	if n := strings.Count(form, " required"); n != 3 {
		t.Errorf("password required fields = %d, want 3", n)
	}

	opened := extractIDBlock(t, render(map[string]string{
		"new_password": "Пароль слишком простой.",
		"_form":        i18n.T(i18n.LangRU, "err.apply_failed"),
	}), "settings-password", "</details>")
	if !strings.Contains(opened, `id="settings-password" open`) {
		t.Error("password errors must open the disclosure")
	}
	mustContain(t, "settings/password-errors", opened, []string{
		`id="err-new-password"`, "Пароль слишком простой.",
		`aria-describedby="err-new-password"`, `role="alert"`,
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

// TestMutationFormsOptIntoSubmitPending pins the single opt-in contract for
// the double-submit guard: every server POST form carries the pending marker
// with the localized label, so a second submit (double click/Enter) is
// prevented while the first request is in flight. Presentation-only local
// forms (method="dialog") are exempt.
func TestMutationFormsOptIntoSubmitPending(t *testing.T) {
	s := newSite(t)
	actionRe := regexp.MustCompile(`action="([^"]*)"`)
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		pending := `data-submit-pending="` + i18n.T(lang, "action.pending") + `"`
		pages := []struct {
			name string
			page string
			data any
		}{
			{"clients", PageClients, sampleClients(lang)},
			{"server", PageServer, sampleServer(lang)},
			{"settings", PageSettings, SettingsData{Base: NewBase(PageSettings, lang, ThemeSystem)}},
			{"login", PageLogin, LoginData{Base: NewBase(PageLogin, lang, ThemeSystem)}},
			{"setup", PageSetup, SetupData{Base: NewBase(PageSetup, lang, ThemeSystem)}},
		}
		for _, p := range pages {
			var sb strings.Builder
			if err := s.Render(&sb, p.page, lang, p.data); err != nil {
				t.Fatalf("%s/%s: Render: %v", lang, p.name, err)
			}
			html := sb.String()
			forms := 0
			for _, tag := range formTagRe.FindAllString(html, -1) {
				if strings.Contains(tag, `method="dialog"`) {
					continue
				}
				if !strings.Contains(tag, `method="post"`) {
					t.Errorf("%s/%s: form is not POST: %s", lang, p.name, tag)
					continue
				}
				forms++
				m := actionRe.FindStringSubmatch(tag)
				if m == nil {
					t.Errorf("%s/%s: POST form without action: %s", lang, p.name, tag)
					continue
				}
				if !strings.Contains(tag, pending) {
					t.Errorf("%s/%s: POST form %s does not opt into data-submit-pending", lang, p.name, m[1])
				}
			}
			if forms == 0 {
				t.Errorf("%s/%s: no POST forms rendered", lang, p.name)
			}
		}
	}
}

// handshakeCell — текст первой ячейки data-mon="handshake" (Monitoring).
func handshakeCell(t *testing.T, html string) string {
	t.Helper()
	m := regexp.MustCompile(`data-mon="handshake"[^>]*>(.*?)</td>`).FindStringSubmatch(html)
	if m == nil {
		t.Fatal("handshake cell not rendered")
	}
	return strings.TrimSpace(visibleText(m[1]))
}

// TestSubMinuteHandshakeDisplay — свежее рукопожатие (< 60 с) показывается
// секундами ("25 s"), а не «0m»; граница 60 с и старше остаётся в
// существующем uptime-формате. Клиенты и Monitoring — оба серверных рендера.
func TestSubMinuteHandshakeDisplay(t *testing.T) {
	s := newSite(t)
	renderClients := func(data ClientsData) string {
		t.Helper()
		var sb strings.Builder
		if err := s.Render(&sb, PageClients, i18n.LangRU, data); err != nil {
			t.Fatalf("Render: %v", err)
		}
		return sb.String()
	}

	t.Run("clients-sub-minute", func(t *testing.T) {
		data := sampleClients(i18n.LangRU)
		data.Clients[0].LastHandshake = 25 * time.Second
		html := renderClients(data)
		if !strings.Contains(html, `>25 s</span>`) {
			t.Error("handshake 25s must render as \"25 s\"")
		}
		if strings.Contains(html, `>0m</span>`) {
			t.Error("sub-minute handshake must not render as 0m")
		}
	})

	t.Run("clients-boundary", func(t *testing.T) {
		data := sampleClients(i18n.LangRU)
		data.Clients[0].LastHandshake = 60 * time.Second
		html := renderClients(data)
		if !strings.Contains(html, `>1m</span>`) {
			t.Error("handshake at 60s must keep the existing uptime format (1m)")
		}
		if strings.Contains(html, `>60 s<`) {
			t.Error("60s handshake must not switch to the seconds format")
		}
	})

	t.Run("monitoring-sub-minute", func(t *testing.T) {
		data := sampleMonitoring(i18n.LangRU)
		data.Clients[0].LastHandshake = 25 * time.Second
		if got := handshakeCell(t, renderMonitoringPage(t, data)); got != "25 s" {
			t.Errorf("monitoring handshake cell = %q, want \"25 s\"", got)
		}
	})

	t.Run("monitoring-boundary", func(t *testing.T) {
		data := sampleMonitoring(i18n.LangRU)
		data.Clients[0].LastHandshake = 90 * time.Second
		if got := handshakeCell(t, renderMonitoringPage(t, data)); got != "2m" {
			t.Errorf("monitoring handshake cell = %q, want \"2m\"", got)
		}
	})
}

// TestHumanDurationFormat — handshake и uptime используют один форматтер:
// секунды до минуты, затем минуты/часы/дни; валидный нулевой handshake — «0 s»,
// а нулевой uptime остаётся «—» (нет данных).
func TestHumanDurationFormat(t *testing.T) {
	for _, tc := range []struct {
		in   time.Duration
		want string
	}{
		{0, "0 s"},
		{25 * time.Second, "25 s"},
		{59 * time.Second, "59 s"},
		{time.Minute, "1m"},
		{90 * time.Second, "2m"},
		{2*time.Hour + 5*time.Minute, "2h 05m"},
		{26*time.Hour + 3*time.Minute, "1d 02h 03m"},
	} {
		if got := humanDuration(tc.in); got != tc.want {
			t.Errorf("humanDuration(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := humanUptime(0); got != "—" {
		t.Errorf("humanUptime(0) = %q, want «—» (no data)", got)
	}
	if got := humanUptime(45 * time.Second); got != "45 s" {
		t.Errorf("humanUptime(45s) = %q, want \"45 s\"", got)
	}
}

func mustRenderClients(t *testing.T, data ClientsData) string {
	t.Helper()
	var sb strings.Builder
	if err := newSite(t).Render(&sb, PageClients, data.Lang, data); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// clientRowBlock slices one client <li> by its data-name, so per-row
// assertions cannot leak into the neighbouring row or its management panel.
func clientRowBlock(t *testing.T, html, name string) string {
	t.Helper()
	at := strings.Index(html, `data-name="`+name+`"`)
	if at < 0 {
		t.Fatalf("client row %q not found", name)
	}
	start := strings.LastIndex(html[:at], "<li")
	if start < 0 {
		t.Fatalf("client row %q has no opening <li>", name)
	}
	end := strings.Index(html[at:], "</li>")
	if end < 0 {
		t.Fatalf("client row %q is not closed", name)
	}
	return html[start : at+end+len("</li>")]
}

func TestClientsSortHandshakeFreshestFirst(t *testing.T) {
	node := requireNode(t)
	raw, err := fs.ReadFile(assets, "static/js/clients.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	start := strings.Index(src, "  function sortValue(row, key) {")
	end := strings.Index(src, "\n  on(sortSel, 'change'")
	if start < 0 || end < 0 || end <= start {
		t.Fatal("cannot locate clients sorting implementation")
	}
	input, err := json.Marshal(src[start:end])
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "-e", `
const source = JSON.parse(require('fs').readFileSync(0, 'utf8'));
const attrs = {
  zero: {handshake: '0', created: '1', name: 'Zulu', rx: '0', tx: '0'},
  fresh: {handshake: '30', created: '4', name: 'Alpha', rx: '1', tx: '2'},
  old: {handshake: '480', created: '3', name: 'Mike', rx: '3', tx: '4'},
  unknownA: {handshake: '-1', created: '2', name: 'Bravo', rx: '5', tx: '6'},
  unknownB: {handshake: '', created: '5', name: 'Charlie', rx: '7', tx: '8'}
};
delete attrs.unknownB.handshake;
const rows = Object.keys(attrs).map(id => ({
  id, getAttribute(name) { return attrs[id][name.slice(5)] || null; }
}));
let ordered = [];
const roster = {appendChild(row) { ordered.push(row.id); }};
const attr = (row, name) => row.getAttribute(name);
const num = value => { const n = parseFloat(value); return isNaN(n) ? 0 : n; };
const applySort = new Function('attr', 'num', 'rows', 'roster',
  source + '; return applySort;')(attr, num, rows, roster);
function check(key, want) {
  ordered = [];
  applySort(key);
  if (ordered.join(',') !== want) throw Error(key + ': ' + ordered + ' != ' + want);
}
check('handshake-asc', 'zero,fresh,old,unknownA,unknownB');
check('handshake-desc', 'old,fresh,zero,unknownA,unknownB');
check('created-desc', 'unknownB,fresh,old,unknownA,zero');
check('name-asc', 'fresh,unknownA,unknownB,old,zero');
check('traffic-desc', 'unknownB,unknownA,old,fresh,zero');
`)
	cmd.Stdin = strings.NewReader(string(input))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sorting behavior: %v\n%s", err, out)
	}
}

// TestZeroSecondHandshake — HandshakeOK=true и LastHandshake=0 — это реальное
// рукопожатие «0 s», а не отсутствие handshake; сентинел сортировки -1 держит
// строки без handshake после реальных, включая 0 s.
func TestZeroSecondHandshake(t *testing.T) {
	t.Run("clients", func(t *testing.T) {
		data := sampleClients(i18n.LangRU)
		data.Clients = data.Clients[:1]
		data.Clients[0].HandshakeOK = true
		data.Clients[0].LastHandshake = 0
		html := mustRenderClients(t, data)
		mustContain(t, "handshake/0s/clients", html, []string{
			`>0 s</span>`,
			`data-handshake="0"`,
		})
		if strings.Contains(html, i18n.T(i18n.LangRU, "clients.no_handshake")) {
			t.Error("HandshakeOK=true with 0s must not claim there were no handshakes")
		}
	})

	t.Run("monitoring", func(t *testing.T) {
		data := sampleMonitoring(i18n.LangRU)
		data.Clients = data.Clients[:1]
		data.Clients[0].HandshakeOK = true
		data.Clients[0].LastHandshake = 0
		if got := handshakeCell(t, renderMonitoringPage(t, data)); got != "0 s" {
			t.Errorf("monitoring handshake cell = %q, want \"0 s\"", got)
		}
	})

	t.Run("sort-sentinel", func(t *testing.T) {
		data := sampleClients(i18n.LangRU)
		data.Clients[0].HandshakeOK = false
		data.Clients[1].HandshakeOK = true
		data.Clients[1].LastHandshake = 0
		html := mustRenderClients(t, data)
		mustContain(t, "handshake/sentinel", html, []string{
			`data-handshake="-1"`,
			`data-handshake="0"`,
		})
	})

}

// TestMonitoringJSStaleWordingTruthful — generated_at остаётся свежестью
// страницы, а не временем последнего успешного опроса счётчиков: JS не читает
// время счётчиков для часов свежести, а устаревший сэмпл показывается только в
// подписанной заметке «Данные устарели · Последний успешный опрос: … (зона)».
func TestMonitoringJSStaleWordingTruthful(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/js/monitoring.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	for _, forbidden := range []string{"lastCountersAt", "data-counters-at"} {
		if strings.Contains(src, forbidden) {
			t.Errorf("monitoring.js still uses %q", forbidden)
		}
	}
	data := sampleMonitoring(i18n.LangRU)
	data.Server.CountersOK = false
	data.Server.RateAvailable = false
	html := renderMonitoringPage(t, data)
	note := html[strings.Index(html, `id="mon-traffic-note"`):]
	note = note[:strings.Index(note, "</p>")]
	for _, want := range []string{`data-clock="hms"`, `data-clock-at="2026-11-24T21:05:06Z"`, "Последний успешный опрос:", "21:05:06 (UTC)"} {
		if !strings.Contains(note, want) {
			t.Errorf("stale counter note missing %q", want)
		}
	}
	if strings.Contains(note, `id="mon-updated"`) {
		t.Error("the counter sample must not be presented as the freshness clock")
	}
}

// TestHumanSpeedMbpsOnly — no bps/kbps/Gbps display units; at most two
// decimals, zero stays zero, and a nonzero sub-0.01 Mbps rate is "<0.01 Mbps".
func TestHumanSpeedMbpsOnly(t *testing.T) {
	cases := map[uint64]string{
		0:             "0 Mbps",
		1:             "<0.01 Mbps",
		760:           "<0.01 Mbps",
		9_999:         "<0.01 Mbps",
		10_000:        "0.01 Mbps",
		760_000:       "0.76 Mbps",
		1_200_000:     "1.2 Mbps",
		1_240_000:     "1.24 Mbps",
		12_350_000:    "12.35 Mbps",
		1_240_000_000: "1240 Mbps",
	}
	threeDecimals := regexp.MustCompile(`\.\d{3,}`)
	for bps, want := range cases {
		got := humanSpeed(bps)
		if got != want {
			t.Errorf("humanSpeed(%d) = %q, want %q", bps, got, want)
		}
		if !strings.HasSuffix(got, " Mbps") {
			t.Errorf("humanSpeed(%d) = %q, want Mbps suffix", bps, got)
		}
		for _, bad := range []string{" bps", " kbps", " Gbps"} {
			if strings.Contains(got, bad) {
				t.Errorf("humanSpeed(%d) = %q, contains %q", bps, got, bad)
			}
		}
		if threeDecimals.MatchString(got) {
			t.Errorf("humanSpeed(%d) = %q, more than two decimals", bps, got)
		}
		if bps > 0 && got == "0 Mbps" {
			t.Errorf("humanSpeed(%d) collapsed to a false zero", bps)
		}
	}
	seen := map[string]bool{}
	for _, bps := range []uint64{10_000, 20_000, 30_000, 40_000} {
		label := humanSpeed(bps)
		if seen[label] {
			t.Errorf("adjacent chart tick %d collapsed to %q", bps, label)
		}
		seen[label] = true
	}
}

// TestClientIP — display the observed peer IP without its port; raw values
// without a port stay unchanged, including bare and bracketed IPv6.
func TestClientIP(t *testing.T) {
	cases := map[string]string{
		"":                    "",
		"203.0.113.7":         "203.0.113.7",
		"203.0.113.7:55424":   "203.0.113.7",
		"203.0.113.7:":        "203.0.113.7:",
		"[2001:db8::1]:51820": "2001:db8::1",
		"2001:db8::1":         "2001:db8::1",
		"[2001:db8::1]":       "[2001:db8::1]",
		":55424":              ":55424",
	}
	for in, want := range cases {
		if got := clientIP(in); got != want {
			t.Errorf("clientIP(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestClientsQuotaTone — quota tone stays on the progress bar, while its
// numeric value continues to represent actual usage (capped at max).
func TestClientsQuotaTone(t *testing.T) {
	cases := []struct {
		name    string
		warned  bool
		auto    bool
		enabled bool
		percent int
		class   string
		value   string
	}{
		{"normal", false, false, true, 84, `class="quota-bar"`, `value="84"`},
		{"warn", true, false, true, 84, `class="quota-bar quota-bar-warn"`, `value="84"`},
		{"auto", true, true, false, 84, `class="quota-bar quota-bar-err"`, `value="84"`},
		{"rollover-auto-zero", false, true, false, 0, `class="quota-bar quota-bar-err"`, `value="0"`},
		{"exhausted-auto-capped", true, true, false, 223, `class="quota-bar quota-bar-err"`, `value="100"`},
	}
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		t.Run(lang, func(t *testing.T) {
			for _, tc := range cases {
				data := sampleClients(lang)
				data.Clients[0].Enabled = tc.enabled
				data.Clients[0].Quota = QuotaInfo{
					Configured: true, LimitBytes: 5_000_000_000, UsedBytes: 4_200_000_000,
					Percent: tc.percent, Period: "monthly", Warned: tc.warned, AutoDisabled: tc.auto,
				}
				html := mustRenderClients(t, data)
				if strings.Contains(html, "quota-flag") {
					t.Errorf("%s: quota flag markup must be gone", tc.name)
				}
				at := strings.Index(html, `class="row-quota"`)
				if at < 0 {
					t.Fatalf("%s: quota row missing", tc.name)
				}
				end := strings.Index(html[at:], "</div>")
				if end < 0 {
					t.Fatalf("%s: quota row is not closed", tc.name)
				}
				quota := html[at : at+end]
				mustContain(t, "clients/quota-tone/"+tc.name, quota, []string{tc.class, tc.value})
				mustContain(t, "clients/quota-tone/"+tc.name+"/plain-percent", quota, []string{
					fmt.Sprintf(`<span class="quota-percent">%d%%</span>`, tc.percent),
				})
				progressAt := strings.Index(quota, "<progress ")
				if progressAt < 0 {
					t.Fatalf("%s: quota progress element is missing", tc.name)
				}
				progressEnd := strings.Index(quota[progressAt:], ">")
				if progressEnd < 0 {
					t.Fatalf("%s: quota progress element is not closed", tc.name)
				}
				if strings.Contains(quota[progressAt:progressAt+progressEnd], `title=`) {
					t.Errorf("%s: progress bar must not add a tooltip", tc.name)
				}
				if !tc.warned && !tc.auto {
					if strings.Contains(quota, i18n.T(lang, "clients.quota_warned")) ||
						strings.Contains(quota, i18n.T(lang, "clients.quota_auto_disabled")) {
						t.Errorf("%s: normal quota must not render a quota reason", tc.name)
					}
				} else {
					reasons := make([]string, 0, 2)
					if tc.warned {
						reasons = append(reasons, i18n.T(lang, "clients.quota_warned"))
					}
					if tc.auto {
						reasons = append(reasons, i18n.T(lang, "clients.quota_auto_disabled"))
					}
					mustContain(t, "clients/quota-tone/"+tc.name+"/reason", quota, reasons)
				}
				if tc.auto {
					rowAt := strings.Index(html, `data-name="alice"`)
					rowEnd := strings.Index(html[rowAt:], "</li>")
					if rowAt < 0 || rowEnd < 0 {
						t.Fatal("auto-disabled client row not found")
					}
					mustContain(t, "clients/quota-tone/auto/status", html[rowAt:rowAt+rowEnd], []string{
						`class="status status-disabled">` + i18n.T(lang, "clients.status.disabled"),
					})
				}
			}
		})
	}
}

// TestHumanBytesMBGB — traffic totals use decimal MB/GB only, never
// KiB/MiB/B; zero is "0 MB" and nonzero below 0.01 MB is "<0.01 MB".
func TestHumanBytesMBGB(t *testing.T) {
	cases := map[uint64]string{
		0:             "0 MB",
		1:             "<0.01 MB",
		1536:          "<0.01 MB",
		9_999:         "<0.01 MB",
		10_000:        "0.01 MB",
		1_048_576:     "1.05 MB",
		950_000_000:   "950 MB",
		5_000_000_000: "5 GB",
		1_240_000_000: "1.24 GB",
	}
	threeDecimals := regexp.MustCompile(`\.\d{3,}`)
	for n, want := range cases {
		got := humanBytes(n)
		if got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", n, got, want)
		}
		if threeDecimals.MatchString(got) {
			t.Errorf("humanBytes(%d) = %q, more than two decimals", n, got)
		}
		if n > 0 && got == "0 MB" {
			t.Errorf("humanBytes(%d) collapsed to a false zero", n)
		}
		for _, bad := range []string{"KiB", "MiB", " KB", " B", "КБ"} {
			if strings.Contains(got, bad) {
				t.Errorf("humanBytes(%d) = %q, contains forbidden unit %q", n, got, bad)
			}
		}
	}
}

// TestDisplayQuantitiesMaxTwoDecimals — общий аудит форматтеров количеств:
// объёмы (MB/GB), скорости и квота не выводят больше двух знаков. Версии, IP и
// точные form values (quotaGBValue) сюда намеренно не входят.
func TestDisplayQuantitiesMaxTwoDecimals(t *testing.T) {
	values := []string{
		humanBytes(0), humanBytes(1536), humanBytes(1_048_576),
		humanBytes(950_000_000), humanBytes(5_000_000_000),
		humanSpeed(760), humanSpeed(1_200_000), humanSpeed(12_350_000),
		quotaPair(2_236_704, 1_000_000), quotaPair(4_200_000_000, 5_000_000_000),
		decimal2(2.236704), decimal2(5), decimal2(0),
	}
	threeDecimals := regexp.MustCompile(`\.\d{3,}`)
	for _, v := range values {
		if threeDecimals.MatchString(v) {
			t.Errorf("display quantity %q has more than two decimals", v)
		}
	}
}

// TestQuotaPairDisplay — ячейка квоты: одна десятичная единица на пару,
// выбранная по лимиту, не более двух знаков после запятой; form value
// quota_gb остаётся точным (0.001 GB = 1 MB).
func TestQuotaPairDisplay(t *testing.T) {
	cases := []struct {
		name  string
		used  uint64
		limit uint64
		want  string
	}{
		{"tiny-mb", 2_236_704, 1_000_000, "2.24 / 1 MB"},
		{"gb", 4_200_000_000, 5_000_000_000, "4.2 / 5 GB"},
		{"mb-used-gb-limit", 1_000_000, 5_000_000_000, "1 / 5000 MB"},
		{"kb-used-mb-limit", 1_000, 1_000_000, "1 / 1000 KB"},
		{"byte-used-gb-limit", 1, 5_000_000_000, "<0.01 / 5000 MB"},
		{"large-quota-tiny-used", 1, 1_000_000_000_000_000, "<0.01 / 1000000 GB"},
		{"large-quota-normal-used", 400_000_000_000_000, 1_000_000_000_000_000, "400000 / 1000000 GB"},
		{"uint64-max", ^uint64(0), ^uint64(0), "18446744073.71 / 18446744073.71 GB"},
		{"mb-rounding", 1_236_000, 1_000_000, "1.24 / 1 MB"},
		{"kb", 512_000, 800_000, "512 / 800 KB"},
		{"zero-pair", 0, 0, "0"},
		{"zero-used", 0, 5_000_000_000, "0 / 5 GB"},
		{"zero-one-byte", 0, 1, "0 / 1 B"},
		{"one-one-byte", 1, 1, "1 / 1 B"},
		{"99-100-bytes", 99, 100, "99 / 100 B"},
	}
	threeDecimals := regexp.MustCompile(`\.\d{3,}`)
	for _, tc := range cases {
		got := quotaPair(tc.used, tc.limit)
		if got != tc.want {
			t.Errorf("quotaPair(%d, %d) = %q, want %q", tc.used, tc.limit, got, tc.want)
		}
		if threeDecimals.MatchString(got) {
			t.Errorf("quotaPair(%d, %d) = %q, more than two decimals", tc.used, tc.limit, got)
		}
		if tc.used > 0 && (got == "0" || strings.HasPrefix(got, "0 / ")) {
			t.Errorf("quotaPair(%d, %d) = %q, nonzero used rendered as a false zero", tc.used, tc.limit, got)
		}
		if strings.Contains(got, "0 / 0") {
			t.Errorf("quotaPair(%d, %d) = %q, must not render 0 / 0", tc.used, tc.limit, got)
		}
		if tc.want != "0" {
			if n := strings.Count(got, "/"); n != 1 {
				t.Errorf("quotaPair(%d, %d) = %q, want exactly one pair separator", tc.used, tc.limit, got)
			}
			unit := got[strings.LastIndex(got, " ")+1:]
			if n := strings.Count(got, unit); n != 1 {
				t.Errorf("quotaPair(%d, %d) = %q, want unit %q exactly once", tc.used, tc.limit, got, unit)
			}
		}
	}
	if got := quotaGBValue(1_000_000); got != "0.001" {
		t.Errorf("quotaGBValue(1 MB) = %q, want exact form value 0.001", got)
	}

	// Дискриминирующая проверка ячейки: tiny-квота показывает 2.24 / 1 MB,
	// а поле формы сохраняет редактируемые 0.001 GB.
	s := newSite(t)
	data := sampleClients(i18n.LangRU)
	data.Clients[0].Quota = QuotaInfo{
		Configured: true, LimitBytes: 1_000_000, UsedBytes: 2_236_704,
		Percent: 223, Period: "monthly", Warned: true, AutoDisabled: true,
	}
	var sb strings.Builder
	if err := s.Render(&sb, PageClients, i18n.LangRU, data); err != nil {
		t.Fatal(err)
	}
	html := sb.String()
	mustContain(t, "clients/quota-pair", html, []string{
		`<span class="quota-percent">223%</span>`,
		`name="quota_gb" value="0.001"`,
		`<details class="quota-disclosure">`,
		`<summary class="quota-nums">2.24 / 1 MB</summary>`,
		`<span class="quota-full-value"><span>Использовано, байт:</span> <bdi>2236704</bdi></span>`,
		`<span class="quota-full-value"><span>Лимит, байт:</span> <bdi>1000000</bdi></span>`,
	})
	if strings.Contains(html, "0.002236704") {
		t.Error("quota cell must not render the raw GB fraction")
	}
	cellAt := strings.Index(html, `class="quota-nums"`)
	if cellAt < 0 {
		t.Fatal("quota cell not rendered")
	}
	cell := html[cellAt:]
	if cellEnd := strings.Index(cell, "</span>"); cellEnd >= 0 {
		cell = cell[:cellEnd]
	}
	if threeDecimals.MatchString(cell) {
		t.Errorf("quota cell contains a quantity with >2 decimals: %s", cell)
	}
}

func TestClientsQuotaFullValuesLocalizedAndDisclosureAccessible(t *testing.T) {
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		data := sampleClients(lang)
		data.Clients[0].Quota = QuotaInfo{
			Configured: true, LimitBytes: 1_000_000_000_000_000, UsedBytes: 1,
			Percent: 123456789, Period: "monthly",
		}
		html := mustRenderClients(t, data)
		mustContain(t, "clients/quota-full/"+string(lang), html, []string{
			`<summary class="quota-nums">&lt;0.01 / 1000000 GB</summary>`,
			`<span class="quota-percent">123456789%</span>`,
			`<bdi>1</bdi>`,
			`<bdi>1000000000000000</bdi>`,
			i18n.T(lang, "clients.quota_used_bytes"),
			i18n.T(lang, "clients.quota_limit_bytes"),
			`class="quota-bar"`,
		})
		if strings.Contains(html, `class="quota-disclosure" open`) {
			t.Errorf("%s: exact-value disclosure must not be persistently open", lang)
		}
	}
}

// TestMonitoringSpeedFormattingMbps — polling/chart formatter mirrors the Go
// Mbps-only rule: zero, "<0.01" for tiny nonzero, otherwise ≤2 decimals. Tiny
// chart ticks intentionally collapse to "<0.01 Mbps"; units never switch.
// TestClockTimesNameTheirZoneAndKeepISO: without JavaScript every clock time
// is rendered in the server zone with an explicit zone label, and the ISO
// source stays in datetime/data attributes so clock.js can relabel the same
// node in the browser zone. The JS relabeling itself is pinned by
// tests/clock.test.cjs.
func TestClockTimesNameTheirZoneAndKeepISO(t *testing.T) {
	mon := renderMonitoringPage(t, sampleMonitoring(i18n.LangRU))
	mustContain(t, "monitoring/clock", mon, []string{
		`id="mon-updated"`, `data-clock="hms"`,
		`data-clock-at="2026-11-24T21:05:06Z"`,
		`>21:05:06 (UTC)</span>`,
		`data-clock-range`,
		`data-range-from="2026-11-24T21:04:56Z"`,
		`data-range-to="2026-11-24T21:05:06Z"`,
	})

	dash := renderDashboardPage(t, sampleDashboard(i18n.LangRU))
	mustContain(t, "dashboard/clock", dash, []string{
		`<time datetime="2026-11-23T21:05:00Z" data-clock="hm"`,
		`data-clock-title="hms"`,
		`title="21:05:00 (UTC)">21:05 (UTC)</time>`,
		`<time class="event-time" datetime="2026-11-23T21:05:00Z" data-clock="stamp"`,
		`>23.11 21:05 (UTC)</time>`,
	})
}

// TestMonitoringChartRangeMirrorsVisibleRange (PR4-C): the chart's aria range
// is computed from the same data-range-from/to as the visible #mon-range, and
// both carry the clock-owner hooks; without history neither renders range data.
func TestMonitoringChartRangeMirrorsVisibleRange(t *testing.T) {
	mon := renderMonitoringPage(t, sampleMonitoring(i18n.LangRU))
	chart := extractTagBlock(t, mon, `id="mon-chart"`, ">")
	if !strings.Contains(chart, "data-clock-aria-range") {
		t.Error("chart must carry data-clock-aria-range so clock.js owns its aria summary")
	}
	for _, attr := range []string{"data-range-from", "data-range-to"} {
		visible := tagAttr(t, mon, `id="mon-range"`, attr)
		if visible == "" {
			t.Fatalf("#mon-range lacks %s", attr)
		}
		if got := tagAttr(t, mon, `id="mon-chart"`, attr); got != visible {
			t.Errorf("%s: #mon-chart = %q, #mon-range = %q; the aria range must mirror the visible range", attr, got, visible)
		}
	}

	empty := sampleMonitoring(i18n.LangRU)
	empty.History = nil
	emptyHTML := renderMonitoringPage(t, empty)
	for _, attr := range []string{"data-range-from", "data-range-to", "data-clock-aria-range"} {
		if strings.Contains(emptyHTML, attr) {
			t.Errorf("history-less page must not render %s", attr)
		}
	}
}

func TestMonitoringSpeedFormattingMbps(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/js/monitoring.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "var padL = 88") {
		t.Error("chart axis needs the wider left padding for Mbps-only labels")
	}
	nodePath := requireNode(t)
	const nodeScript = `
const fs = require('fs');
const src = fs.readFileSync(0, 'utf8');
const m = src.match(/function fmtSpeed\(bps\) \{[\s\S]*?\n  \}/);
if (!m) { console.error('fmtSpeed not found'); process.exit(2); }
const fmt = new Function(m[0] + '; return fmtSpeed;')();
const vals = [0, 1, 760, 9999, 10000, 760000, 1200000, 1240000, 12350000, 1240000000];
const expected = ['0 Mbps', '<0.01 Mbps', '<0.01 Mbps', '<0.01 Mbps', '0.01 Mbps', '0.76 Mbps', '1.2 Mbps', '1.24 Mbps', '12.35 Mbps', '1240 Mbps'];
for (let i = 0; i < vals.length; i++) {
  const out = fmt(vals[i]);
  if (out !== expected[i]) { console.error('fmtSpeed', vals[i], out, 'want', expected[i]); process.exit(3); }
  if (!out.endsWith(' Mbps') || out.includes(' kbps') || out.includes(' Gbps') || out.includes(' bps')) { console.error('unit', out); process.exit(4); }
  if (vals[i] > 0 && out === '0 Mbps') { console.error('false zero', vals[i]); process.exit(5); }
  if (/\.\d{3,}/.test(out)) { console.error('too many decimals', out); process.exit(7); }
}
const ticks = [10000, 20000, 30000, 40000].map(fmt);
if (new Set(ticks).size !== 4) { console.error('ticks collapsed', ticks); process.exit(6); }
const tinyTicks = [190, 380, 570, 760].map(fmt);
if (!tinyTicks.every(v => v === '<0.01 Mbps')) { console.error('tiny ticks must stay <0.01 Mbps', tinyTicks); process.exit(8); }
console.log('ok');
`
	cmd := exec.Command(nodePath, "-e", nodeScript)
	cmd.Stdin = strings.NewReader(string(raw))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fmtSpeed behavior check failed: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("fmtSpeed behavior check output = %q, want ok", out)
	}
}

// TestMonitoringBytesFormattingMB — polling totals/table volumes mirror the Go
// decimal MB/GB formatter: no KiB/MiB/B, "<0.01 MB" for tiny nonzero, max 2
// decimals, and no false zero.
func TestMonitoringBytesFormattingMB(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/js/monitoring.js")
	if err != nil {
		t.Fatal(err)
	}
	nodePath := requireNode(t)
	const nodeScript = `
const fs = require('fs');
const src = fs.readFileSync(0, 'utf8');
const m = src.match(/function fmtBytes\(n\) \{[\s\S]*?\n  \}/);
if (!m) { console.error('fmtBytes not found'); process.exit(2); }
const fmt = new Function(m[0] + '; return fmtBytes;')();
const vals = [0, 1, 1536, 9999, 10000, 1048576, 950000000, 5000000000, 1240000000];
const expected = ['0 MB', '<0.01 MB', '<0.01 MB', '<0.01 MB', '0.01 MB', '1.05 MB', '950 MB', '5 GB', '1.24 GB'];
for (let i = 0; i < vals.length; i++) {
  const out = fmt(vals[i]);
  if (out !== expected[i]) { console.error('fmtBytes', vals[i], out, 'want', expected[i]); process.exit(3); }
  if (!(out.endsWith(' MB') || out.endsWith(' GB'))) { console.error('unit', out); process.exit(4); }
  if (out.includes('KiB') || out.includes('MiB') || out.includes('KB') || out.includes('КБ') || out.includes(' B')) { console.error('forbidden unit', out); process.exit(5); }
  if (vals[i] > 0 && out === '0 MB') { console.error('false zero', vals[i]); process.exit(6); }
  if (/\.\d{3,}/.test(out)) { console.error('too many decimals', out); process.exit(7); }
}
console.log('ok');
`
	cmd := exec.Command(nodePath, "-e", nodeScript)
	cmd.Stdin = strings.NewReader(string(raw))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fmtBytes behavior check failed: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("fmtBytes behavior check output = %q, want ok", out)
	}
}

// TestDeadPresentationHelpersRemoved — удалён неиспользуемый template-func
// freshestHandshake и локальный helper el() в polling-скрипте.
func TestDeadPresentationHelpersRemoved(t *testing.T) {
	src, err := os.ReadFile("web.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "freshestHandshake") {
		t.Error("web.go still keeps freshestHandshake/freshestHandshakeRows")
	}
	raw, err := fs.ReadFile(assets, "static/js/monitoring.js")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "function el(") {
		t.Error("monitoring.js still keeps unused el()")
	}
}

// TestServerBasicHintsAccessible — Basic-поля имеют программно связанный hint
// (aria-describedby) в разметке; у полей с InfoHint это CSS-скрытый tooltip, а
// UDP-последствие у порта остаётся видимым. Дублирующий title не рендерится.
func TestServerBasicHintsAccessible(t *testing.T) {
	basicForm := extractForm(t, renderServerPage(t, i18n.LangRU, sampleServer(i18n.LangRU)), "/server/basic")
	cases := []struct {
		field       string
		label       string
		hint        string
		id          string
		describedBy string
	}{
		{"endpoint", i18n.T(i18n.LangRU, "awg.endpoint"), i18n.T(i18n.LangRU, "server.hint.endpoint"), "endpoint", "hint-basic-endpoint"},
		{"listen_port", i18n.T(i18n.LangRU, "server.field.listen_port"), i18n.T(i18n.LangRU, "server.hint.listen_port"), "listen_port", "hint-basic-listen_port"},
		{"dns", "DNS", i18n.T(i18n.LangRU, "server.hint.dns"), "dns", "hint-basic-dns"},
		{"address", i18n.T(i18n.LangRU, "server.field.address"), i18n.T(i18n.LangRU, "server.hint.address"), "address", "hint-basic-address"},
		{"mtu", "MTU", i18n.T(i18n.LangRU, "server.hint.mtu"), "mtu", "hint-basic-mtu"},
	}
	for _, tc := range cases {
		hintClass := "field-hint"
		mustContain(t, "server/hint/"+tc.field, basicForm, []string{
			`name="` + tc.field + `"`,
			`aria-label="` + tc.label + `"`,
			`aria-describedby="` + tc.describedBy + `"`,
			`<span class="` + hintClass + `" id="hint-basic-` + tc.id + `">` + tc.hint + `</span>`,
		})
		// The hint is not duplicated by a title on that input.
		if got := tagAttr(t, basicForm, `name="`+tc.field+`"`, "title"); got != "" {
			t.Errorf("basic input %q must not render a title attribute, got %q", tc.field, got)
		}
	}

	// Endpoint описывается ровно одной подсказкой: в списке describedby нет
	// посторонних id (например, удалённой экспортной подсказки).
	if got := tagAttr(t, basicForm, `name="endpoint"`, "aria-describedby"); got != "hint-basic-endpoint" {
		t.Errorf("endpoint aria-describedby = %q, want exactly %q", got, "hint-basic-endpoint")
	}
	// Endpoint has exactly one hint in markup, programmatically associated:
	// it is a CSS tooltip, so only its presence and binding are checked here.
	endpointField := extractIDBlock(t, basicForm, "endpoint-field", "</label>")
	if strings.Contains(basicForm, "hint-basic-endpoint-exports") {
		t.Error("basic form must not keep the removed export hint id")
	}
	if !strings.Contains(endpointField, `class="field-hint"`) {
		t.Error("endpoint must render its export hint in markup")
	}

	// UIC-05: the UDP publication consequence is decision-critical, so it
	// stays a visible hint next to the port input instead of moving behind an
	// InfoHint (the shared tooltip rule hides hints owned by an InfoHint).
	for _, tag := range infoHintTags(t, basicForm) {
		if strings.Contains(tag, "hint-basic-listen_port") {
			t.Error("UDP publication consequence must stay visible, not become an InfoHint")
		}
	}
	if !strings.Contains(basicForm, `class="field-hint" id="hint-basic-listen_port"`) {
		t.Error("listen_port consequence must remain a visible field hint")
	}

	// Ошибка поля: к id подсказки добавляется ровно id ошибки, в этом порядке.
	errData := sampleServer(i18n.LangRU)
	errData.Basic.Endpoint = "not a host"
	errData.Basic.Errors = map[string]string{
		"endpoint": i18n.T(i18n.LangRU, "err.server.endpoint"),
	}
	errForm := extractForm(t, renderServerPage(t, i18n.LangRU, errData), "/server/basic")
	if got := tagAttr(t, errForm, `name="endpoint"`, "aria-describedby"); got != "hint-basic-endpoint err-basic-endpoint" {
		t.Errorf("endpoint error aria-describedby = %q, want exactly %q", got, "hint-basic-endpoint err-basic-endpoint")
	}
	mustContain(t, "server/hint/endpoint-error", errForm, []string{
		`id="err-basic-endpoint"`,
		`aria-invalid="true"`,
	})
}

var (
	infoHintTagRe = regexp.MustCompile(`<button[^>]*class="[^"]*info-hint[^"]*"[^>]*>`)
	spanWithIDRe  = regexp.MustCompile(`(?s)<span([^>]*\bid="([^"]+)"[^>]*)>(.*?)</span>`)
)

// infoHintTags returns every InfoHint trigger in html. InfoHint is the shared
// contextual-help control (UIC-05): a named, non-submitting button whose
// aria-describedby points at its tooltip body.
func infoHintTags(t *testing.T, html string) []string {
	t.Helper()
	tags := infoHintTagRe.FindAllString(html, -1)
	if len(tags) == 0 {
		t.Fatal("no InfoHint triggers rendered")
	}
	return tags
}

// TestInfoHintContract (UIC-05): every InfoHint is a non-submitting button
// with an accessible name, and its aria-describedby resolves to the one hint
// body it shows. Hint bodies carry secondary help only: decision-critical
// consequences (UDP publication, Address/MTU restart, compatibility, HPK
// invalidation) stay in the visible form. The exact id sets pin which hints
// are allowed behind the control, and Settings ranges must stay available
// there (presentation contract §6.5, Settings).
func TestInfoHintContract(t *testing.T) {
	ru := i18n.LangRU
	b := NewBase(PageSettings, ru, ThemeSystem)
	b.Username = "admin"
	settingsData := SettingsData{
		Base: b,
		Monitoring: SettingsMonitoringForm{
			OnlineThresholdSeconds: "180", MetricsRetentionHours: "24",
			MetricsMaxPoints: "50000", EventsRetentionHours: "720",
			EventsMaxItems: "5000",
		},
	}
	var sb strings.Builder
	if err := newSite(t).Render(&sb, PageSettings, ru, settingsData); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		html string
		want map[string]string
	}{
		{"server", renderServerPage(t, ru, sampleServer(ru)), map[string]string{
			"hint-basic-endpoint": i18n.T(ru, "server.hint.endpoint"),
			"hint-basic-dns":      i18n.T(ru, "server.hint.dns"),
			"hint-basic-mtu":      i18n.T(ru, "server.hint.mtu"),
			"hint-adv-junk":       i18n.T(ru, "server.hint.junk"),
			"hint-adv-headers":    i18n.T(ru, "server.hint.headers"),
			"hint-adv-cps":        "только перечисленные теги", // CPS text is HTML-escaped
			"hint-adv-timing":     i18n.T(ru, "server.hint.range"),
			"hint-adv-toggles":    i18n.T(ru, "server.hint.toggle"),
		}},
		{"settings", sb.String(), map[string]string{
			"hint-mon-online":         "Диапазон 5–86400, по умолчанию 180.",
			"hint-mon-metrics-ret":    "Диапазон 1–2160, по умолчанию 24.",
			"hint-mon-metrics-points": "Диапазон 60–500000, по умолчанию 50000.",
			"hint-mon-events-ret":     "Диапазон 1–8760, по умолчанию 720.",
			"hint-mon-events-max":     "Диапазон 100–200000, по умолчанию 5000.",
		}},
	}
	critical := []string{
		i18n.T(ru, "server.hint.listen_port"), // UDP publication consequence
		i18n.T(ru, "server.restart.text"),
		i18n.T(ru, "server.advanced.compatibility_ack"),
		i18n.T(ru, "server.hpk.warning"),
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hints := map[string]string{}
			for _, m := range spanWithIDRe.FindAllStringSubmatch(tc.html, -1) {
				id := m[2]
				if _, dup := hints[id]; dup {
					t.Errorf("duplicate id %q in rendered page", id)
					continue
				}
				hints[id] = m[3]
			}
			referenced := map[string]bool{}
			for _, tag := range infoHintTags(t, tc.html) {
				if !strings.HasPrefix(tag, `<button type="button"`) {
					t.Errorf("InfoHint must be a non-submitting button: %s", tag)
				}
				if tagAttr(t, tag, `class="info-hint"`, "aria-label") == "" {
					t.Errorf("InfoHint lacks an accessible name: %s", tag)
				}
				described := tagAttr(t, tag, `class="info-hint"`, "aria-describedby")
				if described == "" {
					t.Errorf("InfoHint lacks aria-describedby: %s", tag)
					continue
				}
				for _, id := range strings.Fields(described) {
					body, ok := hints[id]
					if !ok {
						t.Errorf("InfoHint describes missing id %q", id)
						continue
					}
					if referenced[id] {
						t.Errorf("hint %q is referenced by more than one InfoHint", id)
					}
					referenced[id] = true
					if strings.TrimSpace(body) == "" {
						t.Errorf("InfoHint %q has an empty tooltip body", id)
					}
					for _, text := range critical {
						if strings.Contains(body, text) {
							t.Errorf("decision-critical text moved into InfoHint %q: %q", id, text)
						}
					}
				}
			}
			for id, want := range tc.want {
				if !referenced[id] {
					t.Errorf("expected InfoHint describing %q is missing", id)
				}
				if !strings.Contains(hints[id], want) {
					t.Errorf("hint %q lacks %q", id, want)
				}
			}
			if len(referenced) != len(tc.want) {
				t.Errorf("InfoHint ids = %d, want exactly %d (a new hint needs a content review)",
					len(referenced), len(tc.want))
			}
		})
	}
}

// TestClientsFilterRuntimeGate — без опроса AWG фильтры online/offline
// недоступны: выбор показал бы неизвестность строк как «не в сети», хотя статус
// честно говорит «Нет опроса» (§3.4). Ростер несёт data-runtime для JS-guard.
func TestClientsFilterRuntimeGate(t *testing.T) {
	s := newSite(t)
	render := func(rt bool) string {
		t.Helper()
		data := sampleClients(i18n.LangRU)
		data.RuntimeOK = rt
		var sb strings.Builder
		if err := s.Render(&sb, PageClients, i18n.LangRU, data); err != nil {
			t.Fatalf("Render: %v", err)
		}
		return sb.String()
	}
	option := func(html, value string) string {
		t.Helper()
		tag := regexp.MustCompile(`<option value="` + value + `"[^>]*>`).FindString(html)
		if tag == "" {
			t.Fatalf("option %q not rendered", value)
		}
		return tag
	}

	t.Run("runtime-off", func(t *testing.T) {
		html := render(false)
		for _, v := range []string{"online", "offline"} {
			tag := option(html, v)
			if !strings.Contains(tag, " disabled") || !strings.Contains(tag, `title="`) {
				t.Errorf("option %q must be disabled with a polling hint: %s", v, tag)
			}
		}
		for _, v := range []string{"all", "enabled", "disabled"} {
			if strings.Contains(option(html, v), " disabled") {
				t.Errorf("option %q must stay usable without polling", v)
			}
		}
		if !strings.Contains(html, `id="clients-roster" role="rowgroup" data-runtime="0"`) {
			t.Error("roster must expose data-runtime=0 when polling is unavailable")
		}
	})

	t.Run("runtime-on", func(t *testing.T) {
		html := render(true)
		for _, v := range []string{"online", "offline"} {
			if strings.Contains(option(html, v), " disabled") {
				t.Errorf("option %q must stay enabled when polling works", v)
			}
		}
		if !strings.Contains(html, `id="clients-roster" role="rowgroup" data-runtime="1"`) {
			t.Error("roster must expose data-runtime=1 when polling works")
		}
	})

	t.Run("js-guard-wired", func(t *testing.T) {
		raw, err := fs.ReadFile(assets, "static/js/clients.js")
		if err != nil {
			t.Fatal(err)
		}
		// applyFilters должен читать data-runtime с ростера (guard подключён).
		if !strings.Contains(string(raw), `'data-runtime'`) {
			t.Error("clients.js must read data-runtime to gate online/offline filters")
		}
	})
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
			// P4: диагностика внизу страницы в отдельном <details>.
			`<details class="disclosure card diag-details" id="server-diagnostics">`,
			`<details class="card adv-details" id="server-advanced">`,
			"1.0.20261101", "PrivateKey = (hidden)", "HeaderProtectionKey = (hidden)",
			i18n.T(i18n.LangRU, "server.diag.title"),
			// Текст подсказки CPS экранируется в HTML (символы < >),
			// поэтому сверяется фрагмент без угловых скобок.
			"только перечисленные теги",
			i18n.T(i18n.LangRU, "server.hpk.s_min_hint"),
		})

		// P4: Basic сгруппирован по намерению, Endpoint — во всю ширину.
		for _, g := range []string{
			`<legend class="group-legend">` + i18n.T(i18n.LangRU, "server.group.publish"),
			`<legend class="group-legend">` + i18n.T(i18n.LangRU, "awg.interface"),
			`class="field field-wide" id="endpoint-field"`,
			`class="form-grid"`,
		} {
			if !strings.Contains(basicForm, g) {
				t.Errorf("basic form lacks grouped marker %q", g)
			}
		}
		// Порядок: группа «Публикация и экспорт» раньше группы интерфейса.
		pubAt := strings.Index(basicForm, i18n.T(i18n.LangRU, "server.group.publish"))
		ifaceAt := strings.Index(basicForm, i18n.T(i18n.LangRU, "awg.interface"))
		if pubAt < 0 || ifaceAt < 0 || pubAt > ifaceAt {
			t.Error("basic form must lead with the publication/export group")
		}

		// Apply sits under the fields (contract §12): after the restart
		// acknowledgement, inside the form, never in the page header.
		applyAt := strings.Index(basicForm, `class="form-actions server-apply"`)
		ackAt := strings.Index(basicForm, `name="restart_ack"`)
		if applyAt < 0 || ackAt < 0 || applyAt < ackAt {
			t.Errorf("Basic Apply must follow the fields (apply=%d, ack=%d)", applyAt, ackAt)
		}
		if strings.Contains(html[:strings.Index(html, `id="server-basic"`)], i18n.T(i18n.LangRU, "server.apply_basic")) {
			t.Error("Basic Apply must not live in the page header")
		}

		// The whole Advanced header is the native summary (one expand
		// control), and the form starts below it instead of inside it.
		adv := extractIDBlock(t, html, "server-advanced", "</details>")
		afterOpen := strings.TrimSpace(adv[strings.Index(adv, ">")+1:])
		firstTag := afterOpen[:strings.Index(afterOpen, ">")+1]
		if firstTag != `<summary class="adv-summary">` {
			t.Errorf("Advanced header must be the native summary, got %q", firstTag)
		}
		summary := afterOpen[:strings.Index(afterOpen, "</summary>")]
		if !strings.Contains(summary, i18n.T(i18n.LangRU, "server.advanced")) {
			t.Error("Advanced summary must carry the section title")
		}
		for _, control := range []string{"<button", "<input", "<a ", "<form"} {
			if strings.Contains(summary, control) {
				t.Errorf("Advanced summary must be one expand control, found %s inside", control)
			}
		}
		if strings.Index(adv, `action="/server/advanced"`) < strings.Index(adv, "</summary>") {
			t.Error("Advanced form must start below the summary, not inside it")
		}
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

// TestServerRestartStates — предупреждение о перезапуске (ТЗ §5): верхний
// баннер удалён как дубликат (состояние несёт полоса готовности), форма Basic
// показывает warning-callout при RestartRequired или ошибке restart_ack и тихую
// подсказку иначе; чекбокс restart_ack остаётся в форме всегда.
func TestServerRestartStates(t *testing.T) {
	banner := i18n.T(i18n.LangRU, "server.restart.banner")
	warn := i18n.T(i18n.LangRU, "server.restart.text")
	quiet := i18n.T(i18n.LangRU, "server.restart.quiet_hint")

	data := sampleServer(i18n.LangRU) // RestartRequired=true
	html := renderServerPage(t, i18n.LangRU, data)
	if strings.Contains(html, `id="restart-banner"`) || strings.Contains(html, banner) {
		t.Error("top restart banner duplicates the readiness fact and the form warning")
	}
	mustContain(t, "server/readiness-restart", html, []string{
		i18n.T(i18n.LangRU, "server.ready.restart_required"),
	})
	if strings.Contains(html, i18n.T(i18n.LangRU, "server.ready.restart_not_required")) {
		t.Error("restart fact must follow the data flag")
	}
	basicForm := extractForm(t, html, "/server/basic")
	mustContain(t, "server/restart-required", basicForm, []string{
		`class="ack-block is-required"`, `id="restart-block"`,
		warn, `type="checkbox" name="restart_ack" value="1"`,
	})
	if strings.Contains(basicForm, quiet) {
		t.Error("quiet hint must yield to the warning callout when restart is required")
	}
	// Required state is server-rendered: the JS dirty-hook attributes must be
	// absent so server.js cannot swap the callout text via a stale hook.
	if strings.Contains(basicForm, "data-dirty-message") || strings.Contains(basicForm, "data-restart-message") {
		t.Error("required restart render must not carry the JS dirty-message hook")
	}

	// Без перезапуска — тихая подсказка вместо предупреждения; чекбокс на месте.
	data.RestartRequired = false
	data.RestartKnown = true
	html = renderServerPage(t, i18n.LangRU, data)
	mustContain(t, "server/readiness-no-restart", html, []string{
		i18n.T(i18n.LangRU, "server.ready.restart_not_required"),
	})
	basicForm = extractForm(t, html, "/server/basic")
	mustContain(t, "server/restart-quiet", basicForm, []string{
		`id="restart-block"`, quiet,
		// server.js swaps this text on dirty Address/MTU via the
		// data-dirty-message attribute — pin the exact hook + text so a
		// rename in template or JS cannot silently break S02. The same
		// paragraph is the aria-live region announcing that swap.
		`aria-live="polite" data-restart-message data-dirty-message="` + warn + `"`,
		`type="checkbox" name="restart_ack" value="1"`,
		i18n.T(i18n.LangRU, "server.restart.ack_label"),
	})
	if strings.Contains(basicForm, `class="callout">`+warn) || strings.Contains(basicForm, `is-required`) {
		t.Error("no restart state, but the form shows a warning")
	}

	data.RestartKnown = false
	html = renderServerPage(t, i18n.LangRU, data)
	mustContain(t, "server/readiness-restart-unknown", html, []string{
		i18n.T(i18n.LangRU, "server.ready.restart_unknown"),
	})
	if strings.Contains(html, i18n.T(i18n.LangRU, "server.ready.restart_not_required")) {
		t.Error("unknown restart state must not claim restart is unnecessary")
	}
	// Unknown state carries the same JS dirty hook as the quiet state,
	// on the same aria-live paragraph.
	mustContain(t, "server/restart-unknown-hook", extractForm(t, html, "/server/basic"), []string{
		`aria-live="polite" data-restart-message data-dirty-message="` + warn + `"`,
		i18n.T(i18n.LangRU, "server.ready.restart_unknown"),
	})

	// Ошибка restart_ack снова включает предупреждение и акцент чекбокса
	// (иначе после отказа пользователь не сможет подтвердить повторно).
	data.Basic.Errors = map[string]string{
		"restart_ack": i18n.T(i18n.LangRU, "err.server.restart_ack"),
	}
	basicForm = extractForm(t, renderServerPage(t, i18n.LangRU, data), "/server/basic")
	mustContain(t, "server/restart-ack-error", basicForm, []string{
		`class="ack-block is-required"`, warn,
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
			`name="listen_port" value="99999" autocomplete="off" required`,
			`aria-label="` + i18n.T(i18n.LangRU, "server.field.listen_port") + `"`,
			`aria-describedby="hint-basic-listen_port err-basic-listen_port"`,
			`aria-invalid="true"`,
			`id="hint-basic-listen_port"`,
			i18n.T(i18n.LangRU, "server.hint.listen_port"),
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
			`type="checkbox" name="confirm" value="regenerate" required`, `form="hpk-form"`,
			`class="btn btn-destructive"`,
			`id="hpk-section" open`, // Error opens the independent HPK disclosure.
			i18n.T(i18n.LangRU, "server.hpk.status_set"),
			i18n.T(i18n.LangRU, "server.hpk.dialog_title"),
			i18n.T(i18n.LangRU, "server.hpk.confirm"),
			i18n.T(i18n.LangRU, "server.hpk.confirm_ack"),
			i18n.T(i18n.LangRU, "err.hpk_confirm"),
		})
		// B4: без JS регенерация не выполняется молча — hidden input удалён.
		if strings.Contains(html, `<input type="hidden" name="confirm"`) {
			t.Error("HPK confirm must be a visible required checkbox, not a hidden input")
		}
		// UIC-09: the committing destructive action comes first, Cancel after.
		dialog := extractIDBlock(t, html, "hpk-dialog", "</dialog>")
		commit := strings.Index(dialog, `form="hpk-form"`)
		cancel := strings.Index(dialog, `<form method="dialog">`)
		if commit < 0 || cancel < 0 || commit > cancel {
			t.Errorf("HPK dialog action order: destructive submit at %d must precede Cancel at %d", commit, cancel)
		}
		// Предупреждение видно и до отправки (у кнопки), и в диалоге.
		if n := strings.Count(html, warning); n < 2 {
			t.Errorf("HPK warning rendered %d times, want ≥2 (button + dialog)", n)
		}
		// Ошибки HPK не раскрывают Advanced: секция HPK видима сама по себе.
		if strings.Contains(html, `id="server-advanced" open`) {
			t.Error("HPK errors must not toggle the Advanced section")
		}
	})

	t.Run("config-masks", func(t *testing.T) {
		data := sampleServer(i18n.LangRU)
		data.ConfigOK = false // Config намеренно остаётся заполненным: шлюз — ConfigOK
		html := renderServerPage(t, i18n.LangRU, data)
		if strings.Contains(html, "(hidden)") {
			t.Error("ConfigOK=false, but a masked config line is rendered")
		}
		if strings.Contains(html, `<pre class="config-pre"`) {
			t.Error("ConfigOK=false, but the config pre is rendered")
		}
		mustContain(t, "server/config-empty", html, []string{
			`id="server-diagnostics"`,
			`class="empty-state"`,
			i18n.T(i18n.LangRU, "server.config.empty"),
			i18n.T(i18n.LangRU, "server.diag.empty_hint"),
		})
	})
}

// TestServerInitSection — WP2: секция первичной инициализации видна при
// отсутствии awg0.conf (предзаполнение порта берётся из Init, Basic при
// этом пуст) и при ошибках Init даже при существующем конфиге (сбой подъёма
// интерфейса после создания конфига не должен терять ошибку из рендера);
// при ConfigOK без ошибок Init секция отсутствует.
func TestServerInitSection(t *testing.T) {
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		t.Run("no-config/"+lang, func(t *testing.T) {
			data := sampleServer(lang)
			data.ConfigOK = false
			data.Basic = ServerBasicForm{} // View при !ConfigOK: Basic пуст
			data.Init.ListenPort = "55424"
			html := renderServerPage(t, lang, data)
			mustContain(t, "server/init-form-tag/"+lang, html, []string{
				`<form class="form" method="post" action="/server/init" data-submit-pending="` +
					i18n.T(lang, "action.pending") + `">`,
			})
			initForm := extractForm(t, html, "/server/init")
			mustContain(t, "server/init-title/"+lang, html, []string{
				`id="server-init-title">` + i18n.T(lang, "server.init.title"),
			})
			mustContain(t, "server/init-no-config/"+lang, initForm, []string{
				i18n.T(lang, "server.init.hint"),
				`id="hint-init-listen_port"`,
				`name="listen_port" value="55424" autocomplete="off" required`,
				`aria-label="` + i18n.T(lang, "server.init.listen_port") + `"`,
				`aria-describedby="hint-init-listen_port"`,
				`class="btn btn-primary" type="submit">` + i18n.T(lang, "server.init.submit"),
			})
			// Секция стоит между шапкой страницы и формой Basic.
			initAt := strings.Index(html, `id="server-init"`)
			basicAt := strings.Index(html, `id="server-basic"`)
			if initAt < 0 || basicAt < 0 || initAt > basicAt {
				t.Errorf("init section must precede Basic (init=%d, basic=%d)", initAt, basicAt)
			}
			// Предзаполнение живёт только в init-форме: Basic остаётся пустым,
			// а diag при !ConfigOK — пустой (сохранённое поведение).
			basicForm := extractForm(t, html, "/server/basic")
			if strings.Contains(basicForm, `value="55424"`) {
				t.Error("Basic must stay empty when the init port is prefilled")
			}
			mustContain(t, "server/init-no-config-diag/"+lang, html, []string{
				`class="empty-state"`,
				i18n.T(lang, "server.config.empty"),
			})
			if strings.Contains(html, `<pre class="config-pre"`) {
				t.Error("ConfigOK=false, but the config pre is rendered")
			}
		})

		t.Run("config-ok/"+lang, func(t *testing.T) {
			html := renderServerPage(t, lang, sampleServer(lang))
			if strings.Contains(html, `id="server-init"`) || strings.Contains(html, `action="/server/init"`) {
				t.Error("init section must be absent when ConfigOK and Init has no errors")
			}
		})
	}

	// Ошибка уровня формы (err.keygen из карты WP1) при существующем
	// конфиге: секция остаётся видимой, а ошибка рендерится именно в
	// init-форме, не в Basic.
	t.Run("form-error-with-config", func(t *testing.T) {
		data := sampleServer(i18n.LangRU) // ConfigOK=true
		data.Init.ListenPort = "55424"
		data.Init.Errors = map[string]string{
			"_form": i18n.T(i18n.LangRU, "err.keygen"),
		}
		html := renderServerPage(t, i18n.LangRU, data)
		initForm := extractForm(t, html, "/server/init")
		mustContain(t, "server/init-form-error", initForm, []string{
			i18n.T(i18n.LangRU, "err.keygen"), `role="alert"`,
			`name="listen_port" value="55424"`,
		})
		basicForm := extractForm(t, html, "/server/basic")
		if strings.Contains(basicForm, i18n.T(i18n.LangRU, "err.keygen")) {
			t.Error("init _form error must render in the init form, not Basic")
		}
	})

	// Ошибка поля listen_port привязывается к полю init-формы.
	t.Run("field-error", func(t *testing.T) {
		data := sampleServer(i18n.LangRU)
		data.ConfigOK = false
		data.Init.ListenPort = "99999"
		data.Init.Errors = map[string]string{
			"listen_port": i18n.T(i18n.LangRU, "err.server.port"),
		}
		initForm := extractForm(t, renderServerPage(t, i18n.LangRU, data), "/server/init")
		if got := tagAttr(t, initForm, `name="listen_port"`, "aria-describedby"); got != "hint-init-listen_port err-init-listen_port" {
			t.Errorf("init listen_port aria-describedby = %q, want hint + error ids", got)
		}
		mustContain(t, "server/init-field-error", initForm, []string{
			`aria-invalid="true"`, `id="err-init-listen_port"`,
			i18n.T(i18n.LangRU, "err.server.port"),
		})
	})
}

// TestServerMutationFormsArePost — контракт §12/ТЗ §7.3: три мутации /server
// идут только POST-формами; HTMX и GET-формы на странице не используются.
func TestServerMutationFormsArePost(t *testing.T) {
	html := renderServerPage(t, i18n.LangRU, sampleServer(i18n.LangRU))

	actions := map[string]int{}
	tags := formTagRe.FindAllString(html, -1)
	// 5 форм страницы (basic, advanced, hpk, interface stop, dialog close) +
	// logout в layout (base.html).
	if len(tags) != 6 {
		t.Fatalf("forms rendered = %d, want 6 (basic, advanced, hpk, interface stop, dialog close, logout)", len(tags))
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
	for _, want := range []string{"/server/basic", "/server/advanced", "/server/hpk", "/server/interface/stop"} {
		if actions[want] != 1 {
			t.Errorf("form action %s rendered %d times, want 1", want, actions[want])
		}
	}
	if len(actions) != 4 {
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

// TestServerReadinessStates — чипы отражают только наблюдаемые факты:
// конфигурация, интерфейс, наличие endpoint для экспорта и необходимость restart.
func TestServerReadinessStates(t *testing.T) {
	noPoll := i18n.T(i18n.LangRU, "monitoring.no_poll")
	cases := []struct {
		name    string
		config  bool
		runtime bool
		endp    string
		restart bool
		want    []string
		forbid  []string
	}{
		{"export-endpoint-set", true, true, "vpn.example.org:55424", false,
			[]string{
				i18n.T(i18n.LangRU, "server.ready.config_found"),
				i18n.T(i18n.LangRU, "server.ready.iface_ok"),
				i18n.T(i18n.LangRU, "server.ready.export_endpoint_set"),
				i18n.T(i18n.LangRU, "server.ready.restart_not_required"),
			},
			[]string{
				i18n.T(i18n.LangRU, "server.ready.export_endpoint_missing"),
				`href="#endpoint-field"`,
			}},
		{"no-endpoint", true, true, "", false,
			[]string{
				i18n.T(i18n.LangRU, "server.ready.export_endpoint_missing"),
				`href="#endpoint-field"`,
				i18n.T(i18n.LangRU, "server.ready.export_fix"),
			},
			[]string{">" + i18n.T(i18n.LangRU, "server.ready.export_endpoint_set") + "<"}},
		{"no-config", false, true, "", false,
			[]string{
				i18n.T(i18n.LangRU, "server.ready.config_missing"),
				i18n.T(i18n.LangRU, "server.ready.export_config_missing"),
			},
			[]string{
				i18n.T(i18n.LangRU, "server.ready.config_found"),
				`href="#endpoint-field"`,
				i18n.T(i18n.LangRU, "server.ready.export_endpoint_missing"),
				"PrivateKey = (hidden)", // шлюз диагностики — ConfigOK
			}},
		{"no-config-endpoint-set", false, true, "vpn.example.org", false,
			[]string{
				i18n.T(i18n.LangRU, "server.ready.config_missing"),
				i18n.T(i18n.LangRU, "server.ready.export_config_missing"),
			},
			[]string{`href="#endpoint-field"`}},
		{"no-poll", true, false, "vpn.example.org", false,
			[]string{
				noPoll,
				i18n.T(i18n.LangRU, "server.ready.config_found"),
			},
			[]string{
				i18n.T(i18n.LangRU, "server.ready.iface_ok"),
				">down<", // отсутствие опроса не объявляется обрывом
			}},
		{"restart-required", true, true, "vpn.example.org", true,
			[]string{i18n.T(i18n.LangRU, "server.ready.restart_required")},
			[]string{i18n.T(i18n.LangRU, "server.ready.restart_not_required")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := sampleServer(i18n.LangRU)
			data.ConfigOK, data.RuntimeOK = tc.config, tc.runtime
			data.InterfaceKnown, data.InterfacePresent = tc.runtime, tc.runtime
			data.Basic.Endpoint, data.RestartRequired = tc.endp, tc.restart
			data.ExportEndpointSet = tc.endp != ""
			html := renderServerPage(t, i18n.LangRU, data)
			mustContain(t, "server/readiness-"+tc.name, html, tc.want)
			for _, bad := range tc.forbid {
				if strings.Contains(html, bad) {
					t.Errorf("server/readiness-%s: unexpected %q", tc.name, bad)
				}
			}
		})
	}
}

// TestServerInterfaceChipStates — чип интерфейса различает состояния §5:
// доступен (ok), подтверждённо отсутствует (absent) и опрос недоступен
// (unknown). Отсутствие не выдаётся за «нет опроса» и наоборот; тексты
// локализованы в обоих языках.
func TestServerInterfaceChipStates(t *testing.T) {
	cases := []struct {
		name    string
		known   bool
		present bool
		class   string
		text    string
	}{
		{"present", true, true, "status-ok", "server.ready.iface_ok"},
		{"absent", true, false, "status-absent", "monitoring.iface_absent"},
		{"unknown", false, false, "status-unknown", "monitoring.no_poll"},
	}
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		for _, tc := range cases {
			t.Run(lang+"/"+tc.name, func(t *testing.T) {
				data := sampleServer(lang)
				data.InterfaceKnown, data.InterfacePresent = tc.known, tc.present
				html := renderServerPage(t, lang, data)

				want := `<span class="status ` + tc.class + `">` + i18n.T(lang, tc.text) + `</span>`
				if !strings.Contains(html, want) {
					t.Errorf("interface chip = %q missing", want)
				}
				for _, other := range cases {
					if other.text == tc.text {
						continue
					}
					bad := `<span class="status ` + other.class + `">` + i18n.T(lang, other.text) + `</span>`
					if strings.Contains(html, bad) {
						t.Errorf("interface chip also renders %q", bad)
					}
				}
			})
		}
	}
}

func TestServerReadinessCompactLocalizedLabels(t *testing.T) {
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		t.Run(lang, func(t *testing.T) {
			data := sampleServer(lang)
			data.Basic.Endpoint = ""
			data.ExportEndpointSet = false
			data.RestartRequired = false
			data.RestartKnown = true
			html := renderServerPage(t, lang, data)
			if got := strings.Count(html, `class="server-chip" role="listitem"`); got != 4 {
				t.Fatalf("readiness facts = %d, want all four", got)
			}
			mustContain(t, "server/readiness-compact-"+lang, html, []string{
				`aria-label="` + i18n.T(lang, "server.ready.title") + `"`,
				i18n.T(lang, "server.ready.config"),
				i18n.T(lang, "server.ready.iface_ok"),
				i18n.T(lang, "server.ready.export"),
				i18n.T(lang, "server.ready.export_endpoint_missing"),
				`<a class="btn btn-ghost btn-sm" href="#endpoint-field" aria-label="` + i18n.T(lang, "server.ready.export_fix_aria") + `">` + i18n.T(lang, "server.ready.export_fix") + `</a>`,
				i18n.T(lang, "server.ready.restart_not_required"),
			})
			// The endpoint action is a header action beside the readiness
			// chips, not part of the export chip's status text.
			header := extractTagBlock(t, html, `class="page-head server-head"`, "</header>")
			if chips := extractTagBlock(t, header, `class="server-chips"`, "</div>"); strings.Contains(chips, `href="#endpoint-field"`) {
				t.Error("endpoint action must not sit inside the readiness chip")
			}
			if !strings.Contains(header, `href="#endpoint-field"`) {
				t.Error("endpoint action must stay in the page header")
			}
			foundPair := `<span class="server-chip-label">` + i18n.T(lang, "server.ready.config") + `</span> <span class="status status-ok">` + i18n.T(lang, "server.ready.config_found") + `</span>`
			if !strings.Contains(strings.Join(strings.Fields(html), " "), foundPair) {
				t.Errorf("configuration label/status are not a visible localized pair: %q", foundPair)
			}
			if strings.Contains(html, `class="sr-only">`+i18n.T(lang, "server.ready.export_fix")) {
				t.Error("endpoint action must remain visible")
			}
			if got := strings.Count(html, `href="#endpoint-field" aria-label="`+i18n.T(lang, "server.ready.export_fix_aria")+`"`); got != 1 {
				t.Errorf("missing-endpoint action accessible name count = %d, want 1", got)
			}
			noConfig := data
			noConfig.ConfigOK = false
			html = renderServerPage(t, lang, noConfig)
			mustContain(t, "server/readiness-configuration-missing-"+lang, html, []string{
				i18n.T(lang, "server.ready.export_config_missing"),
			})
			if strings.Contains(html, `aria-label="`+i18n.T(lang, "server.ready.export_fix_aria")+`"`) {
				t.Error("endpoint action accessible name must not appear when the action is unavailable")
			}
			missingPair := `<span class="server-chip-label">` + i18n.T(lang, "server.ready.config") + `</span> <span class="status status-absent">` + i18n.T(lang, "server.ready.config_missing") + `</span>`
			if !strings.Contains(strings.Join(strings.Fields(html), " "), missingPair) {
				t.Errorf("configuration label/missing status are not a visible localized pair: %q", missingPair)
			}
		})
	}
}

// TestServerHPKSeparateSection — HPK has its own disclosure below Advanced; diagnostics stay at the bottom
// страницы после неё.
func TestServerHPKSeparateSection(t *testing.T) {
	html := renderServerPage(t, i18n.LangRU, sampleServer(i18n.LangRU))

	adv := strings.Index(html, `id="server-advanced"`)
	if adv < 0 {
		t.Fatal("advanced section missing")
	}
	closed := strings.Index(html[adv:], "</details>")
	if closed < 0 {
		t.Fatal("advanced section is not closed")
	}
	closed += adv
	hpkSection := strings.Index(html, `id="hpk-section"`)
	hpkForm := strings.Index(html, `id="hpk-form"`)
	diag := strings.Index(html, `id="server-diagnostics"`)
	if hpkSection < 0 || hpkForm < 0 || diag < 0 {
		t.Fatalf("hpk section/form or diagnostics missing: %d %d %d", hpkSection, hpkForm, diag)
	}
	if hpkSection < closed {
		t.Error("HPK section must live below the closed Advanced details, not inside it")
	}
	if diag < hpkForm {
		t.Error("diagnostics must follow the HPK section at the bottom of the page")
	}
	mustContain(t, "server/hpk-separate", html, []string{
		`<section class="hpk-section" aria-labelledby="hpk-section-title">`,
		`<h2 class="hpk-title" id="hpk-section-title">HeaderProtectionKey</h2>`,
		`<details class="hpk-disclosure disclosure" id="hpk-section"`,
		`id="hpk-form"`, `type="checkbox" name="confirm" value="regenerate" required`,
		i18n.T(i18n.LangRU, "server.hpk.input_forbidden"),
		i18n.T(i18n.LangRU, "server.hpk.regenerate"),
	})

	// The h2 and key-set status live in the head outside the disclosure:
	// both stay readable while the destructive form is collapsed (§12).
	headAt := strings.Index(html, `class="hpk-head"`)
	detailsAt := strings.Index(html, `<details class="hpk-disclosure`)
	if headAt < 0 || detailsAt < 0 || detailsAt < headAt {
		t.Fatalf("HPK head/details order broken: head=%d details=%d", headAt, detailsAt)
	}
	mustContain(t, "server/hpk-head", html[headAt:detailsAt], []string{
		`<h2 class="hpk-title" id="hpk-section-title">HeaderProtectionKey</h2>`,
		i18n.T(i18n.LangRU, "server.hpk.status_set"),
	})
	if strings.Contains(html, `id="hpk-section" open`) {
		t.Error("HPK disclosure must stay closed without errors")
	}

	// The status follows HPKSet even when the disclosure is collapsed.
	unset := sampleServer(i18n.LangRU)
	unset.HPKSet = false
	unsetHTML := renderServerPage(t, i18n.LangRU, unset)
	unsetDetails := strings.Index(unsetHTML, `id="hpk-section"`)
	if unsetDetails < 0 {
		t.Fatal("HPK disclosure missing in unset state")
	}
	mustContain(t, "server/hpk-unset", unsetHTML[:unsetDetails], []string{
		i18n.T(i18n.LangRU, "server.hpk.status_unset"),
	})

	// Errors open the disclosure while the status stays in the head.
	withErr := sampleServer(i18n.LangRU)
	withErr.HPK.Errors = map[string]string{"_form": i18n.T(i18n.LangRU, "err.hpk_confirm")}
	errHTML := renderServerPage(t, i18n.LangRU, withErr)
	if !strings.Contains(errHTML, `id="hpk-section" open`) {
		t.Error("HPK errors must open the disclosure")
	}
	mustContain(t, "server/hpk-error-status", errHTML[:strings.Index(errHTML, `id="hpk-section"`)], []string{
		i18n.T(i18n.LangRU, "server.hpk.status_set"),
	})

	// Diagnostics is the last disclosure: nothing below it but the dialog
	// and the page script.
	if last, diag := strings.LastIndex(html, "<details"), strings.Index(html, `<details class="disclosure card diag-details"`); last != diag {
		t.Errorf("diagnostics must be the last <details> (last=%d, diag=%d)", last, diag)
	}
}

func TestRenderFragment(t *testing.T) {
	s := newSite(t)
	var sb strings.Builder
	if err := s.RenderFragment(&sb, "dashboard-status", i18n.LangRU, sampleDashboard("ru")); err != nil {
		t.Fatal(err)
	}
	html := sb.String()
	mustContain(t, "fragment", html, []string{"dash-stack", `class="dash-status-strip"`, "События"})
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

// TestPaletteHexes — точные hex обеих палитр контракта (docs/ui-presentation-
// contract.md §4) присутствуют в CSS.
func TestPaletteHexes(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := strings.ToLower(string(raw))
	dark := []string{
		"#0b1020", "#111a2c", "#18243a", "#2c3d58",
		"#e6ecf5", "#9fb0c8", "#60a5fa",
	}
	light := []string{
		"#edf2f8", "#ffffff", "#f3f6fb", "#d5dfeb",
		"#111827", "#566479", "#2563eb",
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
		"static/svg/trash.svg",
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

// --- Поправки после визуального обзора (P2) ---

// extractEventList — единственный список событий дашборда: он заменяет
// прежние блоки «Требует внимания» / «Последние события».
func extractEventList(t *testing.T, html string) string {
	t.Helper()
	at := strings.Index(html, `class="events event-list"`)
	if at < 0 {
		t.Fatalf("event list not found")
	}
	start := strings.LastIndex(html[:at], "<ul")
	end := strings.Index(html[at:], "</ul>")
	if start < 0 || end < 0 {
		t.Fatalf("event list is not closed")
	}
	return html[start : at+end+len("</ul>")]
}

// TestDashboardEventsPreserveOrder — события живут в одном компактном списке,
// сохраняя порядок источника и понятные метки severity.
func TestDashboardEventsPreserveOrder(t *testing.T) {
	s := newSite(t)
	render := func(data DashboardData) string {
		t.Helper()
		var sb strings.Builder
		if err := s.RenderFragment(&sb, "dashboard-status", data.Lang, data); err != nil {
			t.Fatalf("RenderFragment: %v", err)
		}
		return sb.String()
	}
	warning := "порог quota"
	fail := "ошибка применения"
	info := "клиент создан"

	t.Run("new-info-before-old-warning-and-error", func(t *testing.T) {
		data := sampleDashboard(i18n.LangRU)
		// Это именно порядок от ListEvents: новое info перед старыми
		// warning/error; шаблон не должен сортировать по severity.
		data.Events = []EventItem{
			{Ts: time.Date(2026, 11, 23, 21, 8, 0, 0, time.UTC), Severity: "info", Message: info},
			{Ts: time.Date(2026, 11, 23, 21, 6, 0, 0, time.UTC), Severity: "warning", Message: warning},
			{Ts: time.Date(2026, 11, 23, 21, 5, 0, 0, time.UTC), Severity: "error", Message: fail},
		}
		html := render(data)
		events := extractEventList(t, html)
		mustContain(t, "events/single-list", events,
			[]string{warning, fail, info, "Предупреждение", "Ошибка", "Инфо"})
		for _, msg := range []string{warning, fail, info} {
			if n := strings.Count(events, msg); n != 1 {
				t.Errorf("%q rendered %d times in the single event list, want 1", msg, n)
			}
		}
		if !(strings.Index(events, info) < strings.Index(events, warning) &&
			strings.Index(events, warning) < strings.Index(events, fail)) {
			t.Error("events must preserve the input newest-first order")
		}
		for _, gone := range []string{`class="attention-block"`, `class="events-block"`} {
			if strings.Contains(html, gone) {
				t.Errorf("duplicate event block still present: %s", gone)
			}
		}
	})

	t.Run("new-warning-and-error-before-old-info", func(t *testing.T) {
		data := sampleDashboard(i18n.LangEN)
		data.Events = []EventItem{
			{Severity: "warning", Message: "new warning"},
			{Severity: "error", Message: "new error"},
			{Severity: "info", Message: "old info"},
		}
		events := extractEventList(t, render(data))
		if !(strings.Index(events, "new warning") < strings.Index(events, "new error") &&
			strings.Index(events, "new error") < strings.Index(events, "old info")) {
			t.Error("warning/error events must not move ahead of newer/older events")
		}
	})

	t.Run("unknown-severity-kept", func(t *testing.T) {
		data := sampleDashboard(i18n.LangEN)
		data.Events = []EventItem{{Severity: "notice", Message: "unexpected event"}}
		events := extractEventList(t, render(data))
		mustContain(t, "events/unknown-severity", events, []string{"notice", "unexpected event"})
	})

	t.Run("empty-localized", func(t *testing.T) {
		for _, lang := range []string{i18n.LangEN, i18n.LangRU} {
			data := sampleDashboard(lang)
			data.Events = nil
			html := render(data)
			mustContain(t, "events/empty/"+lang, html, []string{
				i18n.T(lang, "dash.events_empty"),
			})
			if strings.Contains(html, `class="events event-list"`) {
				t.Errorf("%s: empty journal must not render an empty event list", lang)
			}
		}
	})
}

// TestDashboardEventAnchorsAndFocusTargets — строка журнала и её action-ссылка
// несут одну стабильную идентичность EventItem.ID (<id> и <id>-action), а
// заголовок журнала и корень опроса принимают программный фокус: после
// исчезновения сфокусированного события JS возвращает фокус туда, а не на
// соседнюю строку. Пустой ID не рендерит пустой атрибут.
func TestDashboardEventAnchorsAndFocusTargets(t *testing.T) {
	s := newSite(t)
	render := func(data DashboardData) string {
		t.Helper()
		var sb strings.Builder
		if err := s.RenderFragment(&sb, "dashboard-status", data.Lang, data); err != nil {
			t.Fatalf("RenderFragment: %v", err)
		}
		return sb.String()
	}
	data := sampleDashboard(i18n.LangRU)
	data.Events = []EventItem{
		{ID: "event-1a2b", Ts: time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC), Severity: "warning",
			Message: "warning", ActionHref: "/clients#manage-x", ActionLabel: "manage"},
		{ID: "event-3c4d", Ts: time.Date(2026, 12, 16, 10, 1, 0, 0, time.UTC), Severity: "info", Message: "info"},
	}
	html := render(data)
	for _, want := range []string{
		`<li class="event event-warning" id="event-1a2b">`,
		`<a href="/clients#manage-x" id="event-1a2b-action">`,
		`<li class="event event-info" id="event-3c4d">`,
		`<h2 class="block-title" id="dash-events-title" tabindex="-1">`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("dashboard fragment lacks %q", want)
		}
	}
	if strings.Contains(html, `id=""`) {
		t.Error("dashboard fragment rendered an empty id attribute")
	}

	// Старые/тестовые EventItem без ID остаются валидными: атрибут не выводится.
	data.Events = []EventItem{{Severity: "info", Message: "no identity"}}
	if html := render(data); strings.Contains(html, `id=""`) || strings.Contains(html, `-action"`) {
		t.Error("event without an identity must not render id/-action attributes")
	}

	var page strings.Builder
	if err := s.Render(&page, PageDashboard, i18n.LangRU, sampleDashboard(i18n.LangRU)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page.String(), `id="dash-status" tabindex="-1"`) {
		t.Error("poll target must be programmatically focusable for the focus fallback")
	}
}

// TestDashboardSingleMonitoringLink — ссылка «Мониторинг →» на дашборде одна:
// в шапке страницы; панель трафика дубликат больше не несёт (в каркасе остаётся
// только пункт навигации sidebar).
func TestDashboardSingleMonitoringLink(t *testing.T) {
	s := newSite(t)
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		var sb strings.Builder
		if err := s.Render(&sb, PageDashboard, lang, sampleDashboard(lang)); err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		if n := strings.Count(sb.String(), `href="/monitoring"`); n != 2 {
			t.Errorf("%s: dashboard href=\"/monitoring\" = %d, want 2 (sidebar nav + page header)", lang, n)
		}
	}
	var fb strings.Builder
	if err := s.RenderFragment(&fb, "dashboard-status", i18n.LangRU, sampleDashboard("ru")); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fb.String(), `href="/monitoring"`) {
		t.Error("dashboard-status fragment must not carry a second Мониторинг link")
	}
}

// TestDashboardStatusStripNotFactBand — вместо health-band/fact-strip
// дашборд несёт одну плотную полосу состояния: health dot + interface,
// endpoint/port, клиенты, скорости и свежесть в одной строке.
func TestDashboardStatusStripNotFactBand(t *testing.T) {
	var sb strings.Builder
	if err := newSite(t).RenderFragment(&sb, "dashboard-status", i18n.LangRU, sampleDashboard("ru")); err != nil {
		t.Fatal(err)
	}
	html := sb.String()
	if !strings.Contains(html, `class="dash-status-strip"`) {
		t.Error("dashboard status strip is missing")
	}
	for _, gone := range []string{`class="health-band"`, `class="fact-strip`, `dash-stack"><section class="card`} {
		if strings.Contains(html, gone) {
			t.Errorf("old dashboard band still present: %s", gone)
		}
	}

	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	i := strings.Index(css, ".dash-status-strip {")
	if i < 0 {
		t.Fatal(".dash-status-strip rule missing from panel.css")
	}
	rule := css[i:]
	if j := strings.Index(rule, "}"); j > 0 {
		rule = rule[:j]
	}
	if !strings.Contains(rule, "border: 1px solid var(--border)") {
		t.Errorf(".dash-status-strip must stay a hairline surface, got rule: %s", rule)
	}
}

// TestMonitoringCellDataLabels verifies labels on server-rendered rows.
// Polling replaces the live fragment; there is no client-side row template.
func TestMonitoringCellDataLabels(t *testing.T) {
	keys := map[string]string{
		"client":    "monitoring.col_client",
		"status":    "clients.col.status",
		"handshake": "monitoring.col_last_handshake",
		"traffic":   "monitoring.col_traffic",
		"speed":     "monitoring.col_speed",
	}
	data := sampleMonitoring(i18n.LangRU)
	html := renderMonitoringPage(t, data)
	want := len(data.Clients)
	for name, key := range keys {
		attr := `data-label="` + i18n.T(i18n.LangRU, key) + `"`
		if n := strings.Count(html, attr); n != want {
			t.Errorf("%s: %s appears %d times, want %d (server rows)", name, attr, n, want)
		}
	}
	if strings.Contains(html, `id="mon-row-template"`) {
		t.Error("unused client-side row template must not be rendered")
	}
	mustContain(t, "monitoring/client-link", html, []string{
		`id="mon-client-0123456789abcdef"`, `href="/clients#manage-0123456789abcdef"`,
	})
	if !strings.Contains(html, `<td class="empty" colspan="5">`) {
		t.Error("empty row must stay a colspan cell without a column label")
	}
	// Английская вёрстка несёт переведённые метки.
	enHTML := renderMonitoringPage(t, sampleMonitoring(i18n.LangEN))
	for _, key := range keys {
		attr := `data-label="` + i18n.T(i18n.LangEN, key) + `"`
		if !strings.Contains(enHTML, attr) {
			t.Errorf("EN page lacks %s", attr)
		}
	}
}

// TestPanelCSSResponsiveNavAndCards — после визуального обзора: иконочный
// брейкпоинт навигации поднят до 519px (подписи 520–639px, обрезка ниже),
// таблица мониторинга получила карточные правила в блоке ≤639px, health band
// не тянет карточную поверхность.
func TestPanelCSSResponsiveNavAndCards(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)

	// mediaBlock — тело блока @media с указанным условием до следующего @media.
	mediaBlock := func(from int, cond string) string {
		i := strings.Index(css[from:], cond)
		if i < 0 {
			t.Fatalf("%q not found after offset %d", cond, from)
		}
		start := from + i + len(cond)
		rest := css[start:]
		if j := strings.Index(rest, "@media"); j >= 0 {
			return rest[:j]
		}
		return rest
	}

	// Narrow phone navigation keeps readable labels below icons and never
	// breaks a word mid-way: the labels wrap on word boundaries and the nav
	// itself wraps to a second row when the tabs cannot share one.
	block519 := mediaBlock(0, "@media (max-width: 519px)")
	for _, want := range []string{".nav-label", "white-space: normal", "overflow-wrap: normal", "flex-wrap: wrap", "flex-direction: column", ".nav-item"} {
		if !strings.Contains(block519, want) {
			t.Errorf("519px labeled navigation block lacks %q", want)
		}
	}
	if strings.Contains(block519, "overflow-wrap: anywhere") {
		t.Error("519px navigation labels must not break mid-word")
	}
	// The stacked rule must match the 520–639px budget rule's .app-nav .nav-item
	// specificity; a bare .nav-item lost the 7px 2px stacked padding and grew the
	// item from 52px to 53.8px. Source order then lets the stacked mode win.
	stacked := ".app-nav .nav-item { flex-direction: column; align-items: center; gap: 4px; min-height: 52px; padding: 7px 2px; }"
	if !strings.Contains(block519, stacked) {
		t.Errorf("519px stacked navigation rule = missing or not scoped like the 520–639px rule; want %q", stacked)
	}
	budgetAt := strings.Index(css, ".app-nav .nav-item {")
	stackedAt := strings.Index(css, stacked)
	if budgetAt < 0 || stackedAt < 0 || stackedAt < budgetAt {
		t.Error("519px stacked rule must follow the 520–639px budget rule so equal specificity resolves to the stacked padding")
	}
	// 520–639px: the five labeled tabs must fit the 76px label budget. The
	// shared type scale later sets .nav-item to 14px («Мониторинг» = 85px), so
	// the mode rule is scoped to .app-nav to win on specificity, uses the
	// --type-xs token (12px) and wraps instead of clipping.
	block639 := mediaBlock(0, "@media (max-width: 639px)")
	for _, want := range []string{
		".app-nav .nav-item {",
		"font-size: var(--type-xs);",
		".app-nav .nav-label { white-space: normal; overflow-wrap: anywhere; }",
	} {
		if !strings.Contains(block639, want) {
			t.Errorf("520–639px labeled navigation block lacks %q", want)
		}
	}
	navRule := block639
	if i := strings.Index(navRule, ".app-nav .nav-item {"); i >= 0 {
		navRule = navRule[i:]
		if j := strings.Index(navRule, "}"); j >= 0 {
			navRule = navRule[:j]
		}
	}
	if strings.Contains(navRule, "0.75rem") {
		t.Error("520–639px navigation must use the shared --type-xs token, not a hardcoded size")
	}
	// Старый порог 379px больше не управляет подписями навигации.
	block379 := mediaBlock(0, "@media (max-width: 379px)")
	if strings.Contains(block379, ".nav-label") {
		t.Error("nav labels must not be driven by the 379px breakpoint anymore")
	}
	// На 320–360px пять вкладок не помещаются в одну строку с целыми
	// подписями: навигация переносится на две строки (3 + 2), а не сжимает
	// подписи до нечитаемых.
	for _, want := range []string{
		".app-nav { row-gap: 2px; }",
		".app-nav .nav-item { flex: 1 1 30%; }",
	} {
		if !strings.Contains(block379, want) {
			t.Errorf("379px navigation block lacks %q", want)
		}
	}

	// Карточки мониторинга живут именно в последнем блоке ≤639px.
	cardBlock := mediaBlock(0, "@media (max-width: 639px)")
	cardBlock2 := mediaBlock(strings.Index(css, "@media (max-width: 639px)")+1, "@media (max-width: 639px)")
	for _, want := range []string{
		"#mon-clients thead",
		"display: none",
		"content: attr(data-label)",
		"#mon-clients td[data-label]::before",
		"#mon-clients td.client-cell::before { content: none; }",
		"#mon-clients tr {",
		"#mon-clients td {",
		".mon-table-wrap { overflow-x: hidden; }",
	} {
		if !strings.Contains(cardBlock2, want) {
			t.Errorf("mobile card block lacks %q", want)
		}
	}
	if strings.Contains(cardBlock, "#mon-clients") {
		t.Error("monitoring card rules must live in the last 639px block, not the top-level mobile block")
	}
}

// TestPanelCSSShellColumnAlignment pins contract §3 shell geometry: the
// authenticated content column starts at the main area's left edge under the
// 1240px cap, while the minimal auth/error shell keeps centering its form.
func TestPanelCSSShellColumnAlignment(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)

	// rule slices the declaration block of the first selector after offset.
	rule := func(from int, selector string) string {
		t.Helper()
		i := strings.Index(css[from:], selector+" {")
		if i < 0 {
			t.Fatalf("panel.css lacks the %s rule after offset %d", selector, from)
		}
		block := css[from+i+len(selector)+2:]
		if j := strings.Index(block, "}"); j >= 0 {
			return block[:j]
		}
		t.Fatalf("the %s rule is unterminated", selector)
		return ""
	}

	column := rule(0, ".page-container")
	if !strings.Contains(column, "max-width: var(--content-max);") {
		t.Errorf(".page-container must keep the 1240px cap, got: %s", column)
	}
	if !strings.Contains(column, "margin: 0;") {
		t.Errorf(".page-container must start at the main area's left edge, got: %s", column)
	}
	for _, m := range regexp.MustCompile(`margin(?:-[a-z]+)?:\s*([^;]+);`).FindAllStringSubmatch(column, -1) {
		if strings.Contains(m[1], "auto") {
			t.Errorf(".page-container must not center the authenticated column (margin: %s)", m[1])
		}
	}

	// The minimal shell has no sidebar: .app-main centers the 420px form.
	minimalMain := rule(0, "body.is-minimal .app-main")
	for _, want := range []string{"display: flex;", "justify-content: center;"} {
		if !strings.Contains(minimalMain, want) {
			t.Errorf("minimal shell must keep centering its form, lacks %q", want)
		}
	}
	if minimalColumn := rule(0, "body.is-minimal .page-container"); !strings.Contains(minimalColumn, "max-width: 420px;") {
		t.Errorf("minimal shell must keep the 420px form cap, got: %s", minimalColumn)
	}

	// The client management drawer follows the content column's right edge:
	// viewport - (rail + content-max - padding), clamped to the padding.
	drawer := rule(strings.Index(css, "@media (min-width: 768px) {"), ".manage-panel")
	want := "right: calc(var(--manage-pad) + max(0px, 100% - var(--manage-sidebar) - var(--content-max)));"
	if !strings.Contains(drawer, want) {
		t.Errorf("manage drawer must align with the left-aligned content column, want %q in: %s", want, drawer)
	}
}

// TestClientsQRDialogCacheBust — opening the QR dialog always requests a fresh
// image, so a changed server endpoint is not masked by the previous QR image;
// QR/VPN/export fetch paths opt out of the HTTP cache.
func TestClientsQRDialogCacheBust(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/js/clients.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	mustContain(t, "clients/qr-cache-bust", src, []string{
		`qrImg.src = url + (url.indexOf('?') >= 0 ? '&' : '?') + 't=' + Date.now();`,
	})
	if strings.Contains(src, `if (qrImg) qrImg.src = url;`) {
		t.Error("QR dialog must not reuse the previous image URL")
	}
	// All three paths share the same bounded request helper.
	mustContain(t, "clients/export-request-helper", src, []string{
		"fetch(url, { credentials: 'same-origin', cache: 'no-store', signal: controller.signal })",
		"requestExport(attr(a, 'href'), function (res)",
		"return requestExport(url, function (res)",
		"requestExport(url, function (res)",
	})
	if n := strings.Count(src, "requestExport("); n != 4 {
		t.Errorf("requestExport definition and call sites = %d, want 4 (helper, CONF/ZIP, QR, VPN)", n)
	}
}

func TestClientsVPNRequestLifecycleGuards(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/js/clients.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	for _, want := range []string{
		"var requestID = ++pendingVPN;",
		"if (pendingVPN !== requestID) return;",
		"if (pendingVPN === requestID) setVPNStatus(text || vpnMsg('failed'), true);",
		"if (requestID !== undefined && pendingVPN !== requestID) return;\n        setVPNStatus(vpnMsg('copied'), false);",
		"if (requestID !== undefined && pendingVPN !== requestID) return;\n        manualCopy();",
		"on(vpnDialog, 'close', function () {\n    pendingVPN += 1;",
		"fetch(url, { credentials: 'same-origin', cache: 'no-store', signal: controller.signal })",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("VPN request lifecycle lacks guard %q", want)
		}
	}
}

func TestClientsVPNRequestBehavior(t *testing.T) {
	node := requireNode(t)
	raw, err := fs.ReadFile(assets, "static/js/clients.js")
	if err != nil {
		t.Fatal(err)
	}
	script := `
const {src} = JSON.parse(require('fs').readFileSync(0, 'utf8'));
const nodes = {};
function element(attrs={}) {
  const classes=new Set();
  return {value:'', textContent:'', hidden:false, attrs, listeners:{}, classList:{add(v){classes.add(v);},remove(v){classes.delete(v);},contains(v){return classes.has(v);}},
    getAttribute(k){return this.attrs[k] ?? null;},
    addEventListener(k,fn){this.listeners[k]=fn;},
    showModal(){this.open=true;}, close(){this.open=false;this.listeners.close?.();},
    focus(){}, select(){}, querySelectorAll(){return [];}, querySelector(){return null;}};
}
const dialog = nodes['vpn-dialog'] = element({'data-loading':'Loading','data-copied':'Copied','data-manual':'Manual','data-failed':'Failed'});
const linkField = nodes['vpn-link'] = element();
const status = nodes['vpn-status'] = element();
const copyButton = nodes['vpn-copy'] = element();
const document = {listeners:{}, getElementById(id){return nodes[id] || null;},
  addEventListener(k,fn){(this.listeners[k]??=[]).push(fn);}, execCommand(){fallbackCopies++;fallbackValues.push(linkField.value);return true;}};
let fallbackCopies=0, clipboardCalls=[], requests=[], fallbackValues=[];
const fakeNavigator={clipboard:{writeText(text){
  const d=deferred(); clipboardCalls.push({text,...d}); return d.promise;
}}};
function deferred(){let resolve,reject;const promise=new Promise((a,b)=>{resolve=a;reject=b;});return {promise,resolve,reject};}
function fetch(url,options){
  if(options.cache!=='no-store'||options.credentials!=='same-origin') throw Error('VPN fetch options changed');
  const d=deferred();requests.push({url,options,resolve:d.resolve,reject:d.reject});return d.promise;
}
new Function('document','window','fetch','navigator',src)(document,{},fetch,fakeNavigator);
const flush=async()=>{for(let i=0;i<12;i++)await Promise.resolve();};
function open(url){const a={getAttribute(k){return k==='data-vpn'?url:null;}};let prevented=false;
 const event={target:{closest(selector){return selector==='[data-vpn]'?a:null;}},preventDefault(){prevented=true;}};
 document.listeners.click.forEach(fn=>fn(event));
 if(!prevented)throw Error('dialog open did not intercept VPN link');
}
function response(text, type='text/plain'){return {ok:true,headers:{get:()=>type},text:()=>Promise.resolve(text)};}
function failure(text){return {ok:false,headers:{get:()=> 'text/plain'},text:()=>Promise.resolve(text)};}
function check(ok,msg){if(!ok)throw Error(msg);}
let stage='start';
(async()=>{
 // Same client, changed server endpoint, newer response wins; an older late result
 // must neither replace displayed content nor initiate a clipboard write.
 stage='same-url'; open('/clients/a/vpn'); open('/clients/a/vpn');
 check(requests.length===2&&requests.every(r=>r.options.cache==='no-store'),'same-client requests/no-store');
 check(copyButton.disabled===true,'copy enabled before link loaded');
 requests[1].resolve(response('vpn://new-endpoint')); await flush();
 check(linkField.value==='vpn://new-endpoint'&&clipboardCalls[0].text==='vpn://new-endpoint','new response not displayed/copied');
 check(copyButton.disabled===false,'copy disabled after valid link');
 requests[0].resolve(response('vpn://old-endpoint')); await flush();
 check(linkField.value==='vpn://new-endpoint'&&clipboardCalls.length===1,'late old success replaced/copied');
 clipboardCalls[0].resolve(); await flush();

 // Reverse completion order: latest opening remains authoritative even if it
 // completes first and the earlier request subsequently succeeds/fails.
  stage='reverse-order'; open('/clients/a/vpn'); open('/clients/a/vpn');
 check(requests.length===4,'second request pair missing: '+requests.length);
 requests[3].resolve(response('vpn://latest')); await flush();
 check(clipboardCalls.length===2,'second accepted response was not copied');
 requests[2].resolve(response('vpn://earlier')); await flush();
  check(linkField.value==='vpn://latest'&&clipboardCalls.length===2&&clipboardCalls[1]?.text==='vpn://latest','reverse completion accepted stale response '+JSON.stringify({value:linkField.value,copies:clipboardCalls.map(c=>c.text)}));

 // Closing invalidates pending success/error; opening another client's export
 // also supersedes the first client's pending request.
  stage='close-client'; dialog.close(); open('/clients/a/vpn'); dialog.close();
 requests[4].resolve(response('vpn://closed')); await flush();
 check(linkField.value===''&&clipboardCalls.length===2,'closed response had UI/clipboard effect');
  stage='different-client'; open('/clients/a/vpn'); open('/clients/b/vpn');
 requests[5].resolve(failure('old error')); await flush();
 check(status.textContent==='Loading','old error replaced current loading status');
 requests[6].resolve(response('vpn://client-b')); await flush();
  check(linkField.value==='vpn://client-b'&&clipboardCalls.length===3&&clipboardCalls[2].text==='vpn://client-b','different client response mismatch: '+JSON.stringify({value:linkField.value,copies:clipboardCalls.map(c=>c.text),status:status.textContent}));

 // Clipboard completion/rejection after superseding or close must not update
 // status or invoke manual copy. Already-issued writeText cannot be recalled.
  stage='clipboard'; open('/clients/a/vpn'); requests[7].resolve(response('vpn://pending-copy')); await flush();
  const copiesBefore=clipboardCalls.length;
 open('/clients/b/vpn'); clipboardCalls[copiesBefore-1].reject(Error('late clipboard rejection')); await flush();
 check(fallbackCopies===0&&status.textContent==='Loading'&&linkField.value==='','stale clipboard rejection invoked fallback/changed UI');
 requests[8].resolve(response('vpn://current')); await flush();
  const currentStatus=status.textContent; clipboardCalls[copiesBefore].reject(Error('current clipboard rejection')); await flush();
  check(fallbackCopies===1&&status.textContent==='Copied','current clipboard rejection did not use manual fallback');
  stage='manual-copy';
  open('/clients/a/vpn'); requests[9].resolve(response('vpn://manual-a')); await flush();
  copyButton.listeners.click();
  const manualA=clipboardCalls.length-1;
  check(clipboardCalls[manualA].text==='vpn://manual-a','manual copy payload did not use active link');
  dialog.close(); open('/clients/b/vpn'); requests[10].resolve(response('vpn://manual-b')); await flush();
  const statusBeforeManualResolve=status.textContent;
  clipboardCalls[manualA].resolve(); await flush();
  check(status.textContent===statusBeforeManualResolve,'closed manual-copy success changed reopened client status');
  copyButton.listeners.click();
  const manualB=clipboardCalls.length-1;
  check(clipboardCalls[manualB].text==='vpn://manual-b','same-client manual copy payload did not use active link');
  dialog.close(); open('/clients/b/vpn'); requests[11].resolve(response('vpn://manual-b-reopened')); await flush();
  const statusBeforeManualReject=status.textContent, fallbackBeforeManualReject=fallbackCopies;
  clipboardCalls[manualB].reject(Error('closed manual clipboard rejection')); await flush();
  check(status.textContent===statusBeforeManualReject&&fallbackCopies===fallbackBeforeManualReject,'closed manual-copy rejection changed reopened same-client status or invoked fallback');
  copyButton.listeners.click();
  const currentManual=clipboardCalls.length-1;
  check(clipboardCalls[currentManual].text==='vpn://manual-b-reopened','current manual copy payload mismatch');
  clipboardCalls[currentManual].resolve(); await flush();
  check(status.textContent==='Copied','current manual-copy success did not update status');
  copyButton.listeners.click();
  const currentManualReject=clipboardCalls.length-1;
  clipboardCalls[currentManualReject].reject(Error('current manual clipboard rejection')); await flush();
  check(fallbackCopies===fallbackBeforeManualReject+1&&status.textContent==='Copied'&&fallbackValues[fallbackValues.length-1]==='vpn://manual-b-reopened','current manual-copy rejection did not fallback on active link');

  stage='fetch-rejection';
  open('/clients/a/vpn'); const staleRejected=requests.length-1;
  open('/clients/b/vpn'); requests[staleRejected].reject(Error('stale fetch rejection')); await flush();
  check(status.textContent==='Loading','stale fetch rejection changed current dialog status');
  requests[requests.length-1].reject(Error('current fetch rejection')); await flush();
  check(status.textContent==='Failed'&&status.classList.contains('is-error'),'current fetch rejection did not show failure');
  open('/clients/a/vpn'); requests[requests.length-1].resolve(response('vpn://close-pending-copy')); await flush();
  const closeIndex=clipboardCalls.length-1, statusAtClose=status.textContent;
  dialog.close(); clipboardCalls[closeIndex].resolve(); await flush();
  check(status.textContent===statusAtClose,'closed clipboard success changed status');
  open('/clients/a/vpn'); requests[requests.length-1].resolve(response('vpn://late-reject')); await flush();
  const rejectIndex=clipboardCalls.length-1;
  open('/clients/b/vpn'); clipboardCalls[rejectIndex].reject(Error('superseded clipboard rejection')); await flush();
  requests[requests.length-1].resolve(response('vpn://latest-client')); await flush();
  const finalIndex=clipboardCalls.length-1, finalStatus=status.textContent;
  dialog.close(); clipboardCalls[finalIndex].reject(Error('closed clipboard rejection')); await flush();
 check(fallbackCopies===fallbackBeforeManualReject+1&&status.textContent===finalStatus,'closed clipboard rejection invoked fallback/changed status');
  stage='unexpected-response';
  const beforeInvalid=clipboardCalls.length;
  open('/clients/a/vpn'); requests[requests.length-1].resolve(response('<html>login</html>','text/html')); await flush();
  check(linkField.value===''&&clipboardCalls.length===beforeInvalid&&status.classList.contains('is-error'),'HTML was accepted as VPN link');
  open('/clients/a/vpn'); requests[requests.length-1].resolve(response('not a VPN link')); await flush();
  check(linkField.value===''&&clipboardCalls.length===beforeInvalid&&status.classList.contains('is-error'),'invalid plain-text link was accepted');
 check(clipboardCalls.every(c=>c.text.startsWith('vpn://')),'unexpected clipboard payload');
})().catch(err=>{console.error(stage,err);process.exitCode=1;});
`
	input, err := json.Marshal(map[string]string{"src": string(raw)})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "-e", script)
	cmd.Stdin = strings.NewReader(string(input))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("VPN request behavior: %v\n%s", err, out)
	}
}

func TestClientsQRRequestBehavior(t *testing.T) {
	node := requireNode(t)
	raw, err := fs.ReadFile(assets, "static/js/clients.js")
	if err != nil {
		t.Fatal(err)
	}
	script := `
const {src}=JSON.parse(require('fs').readFileSync(0,'utf8'));
const nodes={};
function element(attrs={}) {
  return {attrs,hidden:false,textContent:'',listeners:{},parentNode:null,
    getAttribute(k){return k==='src'?(this.src??null):(this.attrs[k]??null);},addEventListener(k,fn){this.listeners[k]=fn;},
    cloneNode(){const copy=element({...this.attrs});copy.parentNode=this.parentNode;return copy;},showModal(){this.open=true;},close(){this.open=false;this.listeners.close?.();}};
}
const dialog=nodes['qr-dialog']=element();
let current=nodes['qr-dialog-img']=element({id:'qr-dialog-img',alt:'QR',width:'240','aria-label':'QR image','data-fallback':'Localized fallback'});
const imageParent={replaceChild(next,previous){next.parentNode=this;previous.parentNode=null;current=next;nodes['qr-dialog-img']=next;}};
current.parentNode=imageParent;
const error=nodes['qr-error']=element({'data-fallback':'Localized fallback'}); error.hidden=true;
const document={listeners:{},getElementById(id){return nodes[id]||null;},addEventListener(k,fn){(this.listeners[k]??=[]).push(fn);}};
function deferred(){let resolve,reject;const promise=new Promise((a,b)=>{resolve=a;reject=b});return {promise,resolve,reject};}
const requests=[];
function fetch(url,options){if(options.cache!=='no-store'||options.credentials!=='same-origin')throw Error('QR fetch options changed');const d=deferred();requests.push({url,options,...d});return d.promise;}
new Function('document','window','fetch','navigator',src)(document,{},fetch,{});
const flush=async()=>{for(let i=0;i<12;i++)await Promise.resolve();};
function check(v,m){if(!v)throw Error(m);}
function click(url){const a={getAttribute(k){return k==='data-qr'?url:null;}};let prevented=false;
 const ev={target:{closest(s){return s==='[data-qr]'?a:null;}},preventDefault(){prevented=true;}};
 document.listeners.click.forEach(fn=>fn(ev));return prevented;}
function response(text,ok=false,type='text/plain'){return {ok,headers:{get:()=>type},text:()=>Promise.resolve(text)};}
let stage='start';
(async()=>{
 stage='open-A';check(click('/clients/a/qr'),'QR link did not open dialog');
 check(current.attrs.id==='qr-dialog-img'&&current.attrs.alt==='QR'&&current.attrs.width==='240'&&current.attrs['aria-label']==='QR image','replacement lost image attributes');
 check(current.src.startsWith('/clients/a/qr?t=')&&requests.length===0,'fresh cache-busted image request missing');
 // Exercise actual image error -> pending diagnostic -> close/reopen same client.
 stage='error-fetch-same-client';
 let old=current; old.listeners.error();
 check(requests.length===1&&requests[0].url===old.src,'image error did not fetch its actual source: '+JSON.stringify({n:requests.length,url:requests[0]?.url,src:old.src,keys:Object.keys(old.listeners)}));
 dialog.close();click('/clients/a/qr');old=current;
 requests[0].resolve(response('stale diagnostic'));await flush();
 check(error.hidden&&error.textContent===''&&!current.hidden,'stale same-client result changed new dialog');
 // Different client; both a late resolve and rejection must be inert.
 stage='error-fetch-other-client';
 old=current;old.listeners.error();check(requests.length===2,'second diagnostic missing');
 click('/clients/b/qr');requests[1].reject(Error('stale network error'));await flush();
 check(error.hidden&&!current.hidden,'stale rejection changed new dialog');
 // A queued error event dispatched on the detached old image must not launch
 // a fetch or affect the current image.
 stage='late-old-image-error';
 old.listeners.error();check(requests.length===2&&error.hidden&&!current.hidden,'old image event affected current opening');
 // Active failure displays server text; active success clears/hides error.
 stage='active-error';
 current.listeners.error();check(requests.length===3&&requests[2].options.cache==='no-store','active image error did not no-store fetch');
 requests[2].resolve(response('active diagnostic'));await flush();
 check(error.textContent==='active diagnostic'&&!error.hidden&&current.hidden,'active diagnostic was not displayed');
 stage='active-success';
 click('/clients/a/qr');check(error.hidden&&!current.hidden,'reopen did not clear prior error');
 const before=requests.length;current.listeners.error();requests[before].resolve(response('PNG binary',true,'image/png'));await flush();
 check(error.textContent==='Localized fallback'&&!error.hidden&&current.hidden,'empty active diagnostic did not use localized fallback');
 // URL with an existing query preserves endpoint parameters and uses & cache bust.
 stage='query-cache-bust';
 click('/clients/a/qr?endpoint=current');
 check(current.src.startsWith('/clients/a/qr?endpoint=current&t=')&&current.src!==old.src,'query endpoint/cache bust mismatch');
 // Without a dialog, click remains ordinary navigation (non-JS fallback).
 stage='no-dialog-fallback';
 dialog.showModal=null;
 const navigated=click('/clients/fallback/qr');
 check(!navigated,'missing dialog prevented ordinary QR link navigation');
})().catch(err=>{console.error(stage,err);process.exitCode=1;});
`
	input, err := json.Marshal(map[string]string{"src": string(raw)})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "-e", script)
	cmd.Stdin = strings.NewReader(string(input))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("QR request behavior: %v\n%s", err, out)
	}
}

// TestClientsJSNoInnerHTML — P3: clients.js пишет в DOM только через
// textContent/созданные узлы; innerHTML с серверными данными запрещён.
// Ростер, сортировка, выбранные и data-confirm остаются в рабочем наборе.
func TestClientsJSNoInnerHTML(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/js/clients.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	for _, forbidden := range []string{"innerHTML", "insertAdjacentHTML", "outerHTML"} {
		if strings.Contains(src, forbidden) {
			t.Errorf("clients.js must not use %s with server data", forbidden)
		}
	}
	for _, want := range []string{
		"textContent", "createElement", "clients-roster", "data-client-row",
		"clients-sort", "clients-selected", "indeterminate",
		"data-confirm", "data-export", "data-qr", "data-vpn",
		"clients-reset", "data-open-create",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("clients.js lacks %q", want)
		}
	}
}

// TestPanelCSSClientsRoster — компактный ростер, touch-цели, контрастные
// токены и card-брейкпоинт ≤767px (компактная строка — от 768px).
func TestPanelCSSClientsRoster(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	for _, want := range []string{
		".roster {", ".client-row {", ".row-summary {",
		"--client-cols:", "grid-template-columns: var(--client-cols);",
		".row-traffic {\n  position: relative; grid-column: 6; font-size: var(--type-sm); line-height: 1.25;\n  white-space: nowrap; font-variant-numeric: tabular-nums;\n  color: var(--text-2);\n  min-width: 0;\n}",
		".traffic-disclosure[open] {",
		"position: relative; z-index: auto;\n  width: 100%; max-width: 100%; box-sizing: border-box;",
		".traffic-disclosure[open] > .traffic-full-value { white-space: normal; }",
		".traffic-disclosure > summary:focus-visible {",
		// One composite badge per row (§5): a confirmed online dot is green,
		// while a saved-but-offline record keeps the neutral dot.
		".status-ok::before { background: var(--ok); }",
		".status-offline::before { background: var(--text-2); }",
		// Native traffic/quota disclosures are controls: a 24px target with
		// the text vertically centered (4px block padding).
		"position: relative; padding-right: 6px; padding-block: 4px; min-height: 24px;",
		"position: relative; padding-right: 6px; padding-block: 4px; min-width: 0; min-height: 24px;",
		".row-traffic { grid-area: traffic; justify-self: stretch; max-width: 100%; }",
		".row-delivery {", ".quota-bar {", ".manage-body {", ".manage-panel {",
		".create-dialog:target { display: block; }", ".bulk-danger-body {",
		// WCAG 2.2 compact targets.
		".btn-sm { min-height: var(--control-sm);",
		".row-check {", "min-width: 24px; min-height: 24px;",
		".bulk-check {", "min-height: 24px; cursor: pointer;",
		".ack-row { min-height: 24px; padding-block: 2px;",
		".hpk-risk > summary {", "min-height: 24px; padding-block: 4px;",
		".server-chip a {", "min-height: 24px; padding-inline: 0;",
		".adv-summary { min-height: 24px;",
		".flash-close {",
		".row-action {", "min-width: 24px; min-height: 24px;",
		// Secondary labels share one AA owner token (--text-2); primary labels
		// keep --text. The numeric AA check for --text-2 is at the end.
		".btn-ghost { color: var(--text); }",
		".nav-item { color: var(--text); }",
		".who {\n  color: var(--text-2);",
		".sub, .page-lede {\n  grid-column: 1;\n  color: var(--text-2);",
		".stub-note, .state-note {\n  color: var(--text-2);",
		".hint { color: var(--text-2); font-size: var(--type-sm); margin-top: 8px; }",
		".system-hint { color: var(--text-2); font-size: var(--type-sm); }",
		".kv dt { color: var(--text-2); font-size: var(--type-sm); }",
		".limit-rate {\n  color: var(--text-2); font-size: 1em;",
		".field-hint { font-size: var(--type-sm); color: var(--text-2); line-height: 1.4; }",
		// 768–860px: компактная строка с уплотнённым ростером — блок и его
		// колонки держат одиночную строку (≤48px); карточки только ≤767px.
		"@media (min-width: 768px) and (max-width: 860px) {\n  .clients-panel { --client-cols: 24px minmax(52px, 200px) 108px 76px 81px 180px minmax(122px, 1.2fr); }\n  .roster-head { gap: 0 1px; }\n  .row-summary { gap: 0 1px; }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks required rule %q", want)
		}
	}
	if strings.Contains(css, ".clients-table") || strings.Contains(css, ".sort-btn") {
		t.Error("table-era clients rules must be gone with the 12-column table")
	}
	// The saved state is composed with the runtime fact in one badge; a
	// saved-only class must not paint an online-colored dot again.
	if strings.Contains(css, ".status-enabled") {
		t.Error("saved-state status dot must not override the composite runtime color")
	}

	// The compact ↑/↓ pair is one line of two fixed-minimum values: each value
	// keeps nowrap so it never wraps inside itself, and the pair lays the two
	// values out around one separator. The summary clips instead of reflowing.
	// The chevron is hidden by default so it never shifts the values; it
	// appears only on hover, keyboard focus or when the full values are open.
	summaryAt := strings.Index(css, ".traffic-disclosure > summary {")
	if summaryAt < 0 {
		t.Fatal("traffic summary rule missing")
	}
	summaryRule := css[summaryAt:]
	if end := strings.Index(summaryRule, "}"); end >= 0 {
		summaryRule = summaryRule[:end]
	}
	for _, want := range []string{"white-space: nowrap;", "overflow: hidden;"} {
		if !strings.Contains(summaryRule, want) {
			t.Errorf("traffic summary must stay one line, lacks %q", want)
		}
	}
	for _, forbidden := range []string{"white-space: normal;", "overflow-wrap: anywhere;"} {
		if strings.Contains(summaryRule, forbidden) {
			t.Errorf("traffic summary must not reflow, has %q", forbidden)
		}
	}
	mustContain(t, "panel.css traffic pair", css, []string{
		".traffic-pair { display: inline-flex; align-items: baseline; gap: 4px; white-space: nowrap; }",
		".traffic-up, .traffic-down { display: inline-block; min-width: 84px; white-space: nowrap; }",
	})
	chevronAt := strings.Index(css, ".traffic-disclosure > summary::after {")
	if chevronAt < 0 {
		t.Fatal("traffic chevron rule missing")
	}
	chevron := css[chevronAt:]
	if end := strings.Index(chevron, "}"); end >= 0 {
		chevron = chevron[:end]
	}
	if !strings.Contains(chevron, "opacity: 0;") {
		t.Error("traffic chevron must be hidden by default")
	}
	for _, want := range []string{
		".traffic-disclosure > summary:hover::after,",
		".traffic-disclosure > summary:focus-visible::after,",
		".traffic-disclosure[open] > summary::after { opacity: 1; }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("traffic chevron reveal lacks %q", want)
		}
	}

	// The roster row no longer bleeds 8px outside its container: the hover
	// band and the dividers align with the grid edges. Anchor on the last
	// roster rule (the effective one) so the stale earlier duplicate cannot
	// mask the effective .client-row declaration.
	rosterAt := strings.LastIndex(css, ".roster { list-style: none; margin: 0; padding: 0; }")
	if rosterAt < 0 {
		t.Fatal("roster rule missing")
	}
	rowRule := css[rosterAt:]
	rowAt := strings.Index(rowRule, ".client-row {")
	if rowAt < 0 {
		t.Fatal("roster .client-row rule missing")
	}
	rowRule = rowRule[rowAt:]
	if end := strings.Index(rowRule, "}"); end >= 0 {
		rowRule = rowRule[:end]
	}
	for _, want := range []string{"margin: 0;", "padding: 0;"} {
		if !strings.Contains(rowRule, want) {
			t.Errorf("clients .client-row lacks %q", want)
		}
	}
	if strings.Contains(rowRule, "margin: 0 -8px;") {
		t.Error("clients .client-row must not bleed outside the roster")
	}

	// Карточный clients-блок ≤767px: карточная раскладка строки,
	// скрытая шапка, без горизонтального скролла; компактная строка — от 768px.
	at := strings.LastIndex(css, "@media (max-width: 767px)")
	if at < 0 {
		t.Fatal("clients responsive block @media (max-width: 767px) missing")
	}
	rest := css[at:]
	end := len(rest)
	if j := strings.Index(rest[1:], "@media"); j >= 0 {
		end = j + 1
	}
	block := rest[:end]
	for _, want := range []string{
		".roster-head { display: none; }",
		"grid-template-columns: 24px minmax(0, 1fr) auto;",
		// 320px: the four 44px actions share one full-width line (4×44 + 3×4
		// gaps = 188px inside the 292px card content box).
		".row-delivery {\n    grid-area: actions; flex-wrap: nowrap; position: relative;\n    align-self: center; gap: 0; margin-left: -14px;\n  }",
		".row-delivery .row-action { min-width: 44px; min-height: 44px; }",
		"grid-template-areas:\n      'check identity status'\n      '. actions handshake'\n      '. traffic traffic'\n      '. limits limits';",
		".row-traffic { grid-area: traffic; justify-self: stretch; max-width: 100%; }",
		".row-actions-menu { position: static; }",
		"left: auto; right: 0; top: calc(100% + 4px);",
		"max-width: min(260px, calc(100vw - 32px));",
		".delete-dialog .btn { min-height: 44px; }",
		// The card has no column header: the existing sr-only labels become
		// visible text, so no ::before may duplicate them.
		".row-handshake > .sr-only:first-child,\n  .row-traffic > .sr-only:first-child,\n  .row-limits > .sr-only:first-child {\n    position: static; width: auto; height: auto; margin: 0; padding: 0;\n    overflow: visible; clip: auto; white-space: normal;\n    color: var(--text-2); font-size: var(--type-xs);\n  }",
		// The 16px input keeps its size; the label target is at least 24×24.
		".row-check {\n    grid-area: check; align-self: start; justify-self: start;\n    justify-content: flex-start; min-width: 24px; min-height: 24px;\n    height: 24px; padding: 0;\n  }",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("767px clients block lacks %q", want)
		}
	}
	if strings.Contains(block, "attr(data-label)") {
		t.Error("card labels must reuse the sr-only spans, not duplicate them with generated content")
	}
	// The enlarged card target must not enlarge the checkbox glyph itself.
	if !strings.Contains(css, ".row-check input { width: var(--control-icon); height: var(--control-icon); margin: 0; }") {
		t.Error("row checkbox input must keep its 16px glyph")
	}
	for _, foreign := range []string{"#mon-clients", ".nav-item", ".health-band"} {
		if strings.Contains(block, foreign) {
			t.Errorf("767px clients block must not manage %s", foreign)
		}
	}
	if !strings.Contains(css, ".roster-head {\n  display: grid;") {
		t.Error("desktop roster header must stay display:grid above 767px")
	}

	// Режим карточек запрещён шире 767px: от 768px (включая 768–860) действует
	// компактная строка, card-правила не должны вытекать в блоки ≥768px.
	outside := css[:at] + css[at+len(block):]
	for _, card := range []string{
		".roster-head { display: none; }",
		"--client-cols: 24px minmax(0, 1fr) auto;",
		"grid-area: traffic;", "grid-area: actions;",
	} {
		if strings.Contains(outside, card) {
			t.Errorf("card-mode rule %q must stay inside the ≤767px block", card)
		}
	}
	// The selected sort order must stay readable on a phone: the sort select
	// needs a basis for the longest localized option and wraps when it cannot
	// share the toolbar row.
	for _, want := range []string{
		"#clients-filter { flex: 1 1 130px; min-width: 0; }",
		"#clients-sort { flex: 1 1 280px; min-width: 0; }",
		"#clients-sort { flex: 1 1 280px; }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks the readable-sort rule %q", want)
		}
	}

	// The secondary token now carries roster hints, facts and summary labels;
	// both text tokens must keep their contrast on every surface, in both
	// themes (contract §9).
	assertTextContrastAA(t, css)
}

// themeTokenBlock slices one theme's token block out of panel.css.
func themeTokenBlock(t *testing.T, css, start, end string) string {
	t.Helper()
	i := strings.Index(css, start)
	if i < 0 {
		t.Fatalf("panel.css lacks theme block %q", start)
	}
	block := css[i:]
	if end != "" {
		j := strings.Index(block[len(start):], end)
		if j < 0 {
			t.Fatalf("panel.css lacks theme block end %q", end)
		}
		block = block[:len(start)+j]
	}
	return block
}

// cssHexToken reads one #rrggbb token value from a theme block.
func cssHexToken(t *testing.T, block, name string) string {
	t.Helper()
	re := regexp.MustCompile(`--` + regexp.QuoteMeta(name) + `:\s*(#[0-9a-fA-F]{6})`)
	m := re.FindStringSubmatch(block)
	if m == nil {
		t.Fatalf("theme block lacks --%s with a hex value", name)
	}
	return m[1]
}

// contrastRatio is the WCAG relative-luminance contrast between two hexes.
func contrastRatio(a, b string) float64 {
	lum := func(hex string) float64 {
		hex = strings.TrimPrefix(hex, "#")
		var rgb [3]float64
		for i := range rgb {
			v, err := strconv.ParseUint(hex[i*2:i*2+2], 16, 8)
			if err != nil {
				return -1
			}
			s := float64(v) / 255
			if s <= 0.04045 {
				rgb[i] = s / 12.92
			} else {
				rgb[i] = math.Pow((s+0.055)/1.055, 2.4)
			}
		}
		return 0.2126*rgb[0] + 0.7152*rgb[1] + 0.0722*rgb[2]
	}
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// assertTextContrastAA checks the text tokens against every surface they sit
// on in both themes: secondary text needs AA 4.5:1, primary text keeps AAA
// 7:1 (contract §9).
func assertTextContrastAA(t *testing.T, css string) {
	t.Helper()
	for _, theme := range []struct{ name, start, end string }{
		{"light", ":root,\n[data-theme='light'] {", "[data-theme='dark'] {"},
		{"dark", "[data-theme='dark'] {", "@media (prefers-color-scheme: dark)"},
	} {
		block := themeTokenBlock(t, css, theme.start, theme.end)
		primary := cssHexToken(t, block, "text")
		secondary := cssHexToken(t, block, "text-2")
		for _, surface := range []string{"bg", "surface", "surface-2"} {
			bg := cssHexToken(t, block, surface)
			if got := contrastRatio(secondary, bg); got < 4.5 {
				t.Errorf("%s theme: --text-2 %s on --%s (%s) is %.2f:1, below AA 4.5:1",
					theme.name, secondary, surface, bg, got)
			}
			if got := contrastRatio(primary, bg); got < 7 {
				t.Errorf("%s theme: --text %s on --%s (%s) is %.2f:1, below AAA 7:1",
					theme.name, primary, surface, bg, got)
			}
		}
	}
}

// cssTokenValue reads one arbitrary token value from a block.
func cssTokenValue(t *testing.T, block, name string) string {
	t.Helper()
	re := regexp.MustCompile(`--` + regexp.QuoteMeta(name) + `:\s*([^;]+);`)
	m := re.FindStringSubmatch(block)
	if m == nil {
		t.Fatalf("block lacks --%s", name)
	}
	return strings.TrimSpace(m[1])
}

// TestPanelDesignTokens pins the contract §4 tokens to their owning blocks:
// each theme carries the exact palette (system mirrors dark), and the shared
// block keeps the 24/16/14/13 type scale and 24/32/40 control geometry.
// TestPaletteHexes only proves a hex exists somewhere in the file; this test
// proves every theme block maps each token to the right value.
func TestPanelDesignTokens(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)

	lightPalette := [][2]string{
		{"bg", "#edf2f8"}, {"surface", "#ffffff"}, {"surface-2", "#f3f6fb"},
		{"border", "#d5dfeb"}, {"text", "#111827"}, {"text-2", "#566479"},
		{"accent", "#2563eb"},
	}
	darkPalette := [][2]string{
		{"bg", "#0b1020"}, {"surface", "#111a2c"}, {"surface-2", "#18243a"},
		{"border", "#2c3d58"}, {"text", "#e6ecf5"}, {"text-2", "#9fb0c8"},
		{"accent", "#60a5fa"},
	}
	for _, theme := range []struct {
		name       string
		start, end string
		want       [][2]string
	}{
		{"light", ":root,\n[data-theme='light'] {", "[data-theme='dark'] {", lightPalette},
		{"dark", "[data-theme='dark'] {", "@media (prefers-color-scheme: dark)", darkPalette},
		// The system theme follows prefers-color-scheme without JS and must
		// stay a twin of the dark block.
		{"system", "[data-theme='system'] {", "/* ---------- Общие значения", darkPalette},
	} {
		t.Run(theme.name, func(t *testing.T) {
			block := themeTokenBlock(t, css, theme.start, theme.end)
			for _, token := range theme.want {
				if got := cssHexToken(t, block, token[0]); got != token[1] {
					t.Errorf("%s theme: --%s is %s, want %s", theme.name, token[0], got, token[1])
				}
			}
		})
	}

	// The type scale lives in the root/light block (themes do not override
	// it); control geometry lives in the shared :root block.
	typeBlock := themeTokenBlock(t, css, ":root,\n[data-theme='light'] {", "[data-theme='dark'] {")
	for _, token := range [][2]string{
		{"type-page", "24px"}, {"type-section", "16px"},
		{"type-body", "14px"}, {"type-sm", "13px"},
		{"type-xs", "var(--type-sm)"},
	} {
		if got := cssTokenValue(t, typeBlock, token[0]); got != token[1] {
			t.Errorf("panel.css --%s is %q, want %q", token[0], got, token[1])
		}
	}

	shared := themeTokenBlock(t, css, ":root {", "/* ---------- База ----------")
	for _, token := range [][2]string{
		{"control-sm", "24px"}, {"control-md", "32px"}, {"control-lg", "40px"},
		{"control-icon", "16px"}, {"control-radius", "10px"},
		{"table-row", "44px"},
	} {
		if got := cssTokenValue(t, shared, token[0]); got != token[1] {
			t.Errorf("shared --%s is %q, want %q", token[0], got, token[1])
		}
	}
}

// TestPanelCSSRosterDensityFollowsContainerWidth — AWG-LAYOUT-002: the roomy
// roster tracks need 850px (24+86+112+160+104+186+124+6×9), but the real content
// box is 745px at 861 (72px rail) and 740px at 1024 (240px sidebar), so a
// classic scrollbar can still leave the last track outside the grid. Density
// must follow the measured inline-size container (sidebar and classic
// scrollbar included), not the viewport alone.
func TestPanelCSSRosterDensityFollowsContainerWidth(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)

	roomy := "24px minmax(86px, 200px) 112px 160px 104px 186px minmax(124px, 1fr)"
	tight := "24px minmax(52px, 200px) 108px 76px 81px 180px minmax(122px, 1.2fr)"
	for _, want := range []string{
		// The panel itself is the query container; the roomy tracks stay the
		// default for wide content boxes.
		"container-type: inline-size;",
		"container-name: roster;",
		"--client-cols: " + roomy + ";",
		// Below the roomy minimum the shared header/row tracks reuse the
		// 768–860 budget, so header and body axes stay identical.
		"@container roster (max-width: 849px) {",
		".roster-head, .row-summary {\n      --client-cols: " + tight + ";",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks roster density rule %q", want)
		}
	}

	// Numeric guard: the tight roster's six 1px gaps plus its minimums
	// (643+6=649) must fit the narrowest content box, even with a 15px classic
	// scrollbar (740-15=725); the roomy default keeps the base 9px gaps and the
	// documented 850px overflow (796+54). Only each track's minimum counts: the
	// Client track's 200px cap is a max.
	trackMin := regexp.MustCompile(`(?:minmax\((\d+)px,[^)]*\)|(\d+)px)`)
	minSum := func(cols string) int {
		total := 0
		matches := trackMin.FindAllStringSubmatch(cols, -1)
		if len(matches) != 7 {
			t.Fatalf("roster tracks %q expose %d minimums, want 7", cols, len(matches))
		}
		for _, m := range matches {
			v := m[1]
			if v == "" {
				v = m[2]
			}
			var n int
			fmt.Sscanf(v, "%d", &n)
			total += n
		}
		return total
	}
	if got := minSum(roomy) + 6*9; got != 850 {
		t.Errorf("roomy roster minimum = %d, want 850 (the documented overflow)", got)
	}
	if got := minSum(tight) + 6*1; got > 725 {
		t.Errorf("tight roster minimum = %d, must fit 725px (740 minus a classic scrollbar)", got)
	}
}

// TestPanelCSSDashboardEventAxis — AWG-LAYOUT-004: the severity label is a
// shared column, so every event message starts on one axis; a per-row
// min-width let «Предупреждение» shift only its own message. Narrow rows use a
// fixed two-line structure instead of flex wrapping.
func TestPanelCSSDashboardEventAxis(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	for _, want := range []string{
		".event-list {\n  display: grid;\n  grid-template-columns: max-content max-content minmax(0, 1fr);\n  column-gap: 8px;\n}",
		".event-list .event {\n  display: grid;\n  grid-template-columns: subgrid;\n  grid-column: 1 / -1;\n  align-items: baseline;",
		".event-list .event-time { width: auto; white-space: nowrap; }",
		".event-list .event { grid-template-rows: auto auto; row-gap: 2px; }",
		".event-list .event-time { grid-column: 1; grid-row: 1; }",
		".event-list .event-sev { grid-column: 2; grid-row: 1; }",
		".event-list .event-msg { grid-column: 1 / -1; grid-row: 2; }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks event axis rule %q", want)
		}
	}
	if strings.Contains(css, ".event-list .event-sev { min-width: 68px") {
		t.Error("per-row severity min-width must not return: it breaks the shared message axis")
	}
}

// TestClientsRowNameTitleExposesFullIdentity — AWG-VIS-001: a truncated client
// name is identifiable from the row itself via its native title; the note
// stays a separate context on the identity cell instead of replacing the name.
func TestClientsRowNameTitleExposesFullIdentity(t *testing.T) {
	prefix := "same-prefix-client-name-"
	long1 := prefix + strings.Repeat("a", 64-len(prefix))
	long2 := prefix + strings.Repeat("b", 64-len(prefix))
	note := "длинная заметка " + strings.Repeat("x", 200)

	data := sampleClients(i18n.LangRU)
	data.Clients[0].Name = long1
	data.Clients[0].Notes = note
	data.Clients[1].Name = long2
	data.Clients[1].Notes = ""

	var sb strings.Builder
	if err := newSite(t).Render(&sb, PageClients, i18n.LangRU, data); err != nil {
		t.Fatal(err)
	}
	html := sb.String()
	for _, want := range []string{
		`class="row-name" title="` + long1 + `"`,
		`class="row-name" title="` + long2 + `"`,
		`class="row-name-full" aria-hidden="true">` + long1 + `</span>`,
		`class="row-name-full" aria-hidden="true">` + long2 + `</span>`,
		`class="row-identity" role="cell" title="` + note + `"`,
		`class="row-identity" role="cell" title=""`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("clients page lacks identity title %q", want)
		}
	}
	// The name tooltip must not absorb the note, and the IP cell must not gain
	// a tooltip of its own.
	if strings.Contains(html, `class="row-name" title="`+long1+` `+note) {
		t.Error("row-name title must expose the name only, not the note")
	}
	if strings.Contains(html, `class="row-name-full" aria-hidden="true">`+note) {
		t.Error("row-name-full must expose the name only, not the note")
	}
	if strings.Contains(html, `class="row-ip mono" title=`) {
		t.Error("row-ip must not gain its own tooltip")
	}
}

// TestPanelCSSRowNameRevealOnFocus — AWG-VIS-001: the full name stays available
// without hover. The focus overlay is absolutely positioned (no track, row or
// neighbouring-cell shift), aria-hidden in the template, wraps long names and
// stays inside the viewport on narrow screens.
func TestPanelCSSRowNameRevealOnFocus(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	// The identity cell owns the positioning context (the full-name overlay
	// anchors to it) and the vertical stacking of name and notes; the phone
	// card adds the 2px gap between them. Each declaration stays pinned in
	// its owning rule instead of one combined legacy line.
	ruleOf := func(src, selector string) string {
		t.Helper()
		i := strings.Index(src, selector+" {")
		if i < 0 {
			t.Fatalf("panel.css lacks %s rule", selector)
		}
		rule := src[i:]
		if j := strings.Index(rule, "}"); j >= 0 {
			rule = rule[:j]
		}
		return rule
	}
	identity := ruleOf(css, ".row-identity")
	for _, want := range []string{
		"display: flex;", "flex-direction: column;", "min-width: 0;", "position: relative;",
	} {
		if !strings.Contains(identity, want) {
			t.Errorf("desktop .row-identity lacks %q", want)
		}
	}
	mobileAt := strings.LastIndex(css, "@media (max-width: 767px)")
	if mobileAt < 0 {
		t.Fatal("@media (max-width: 767px) missing")
	}
	mobileIdentity := ruleOf(css[mobileAt:], ".row-identity")
	for _, want := range []string{"grid-area: identity;", "gap: 2px;"} {
		if !strings.Contains(mobileIdentity, want) {
			t.Errorf("mobile .row-identity lacks %q", want)
		}
	}
	for _, want := range []string{
		".row-name-full { display: none; }",
		".row-name-link.is-truncated:is(:focus, :active) .row-name-full {",
		"max-width: min(420px, calc(100vw - 120px));",
		"white-space: normal;",
		"pointer-events: none;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks name reveal rule %q", want)
		}
	}
	rule := css
	if i := strings.Index(rule, ".row-name-link.is-truncated:is(:focus, :active) .row-name-full {"); i >= 0 {
		rule = rule[i:]
		if j := strings.Index(rule, "}"); j >= 0 {
			rule = rule[:j]
		}
	} else {
		t.Fatal("name reveal rule missing")
	}
	for _, want := range []string{"position: absolute;", "z-index: 6;", "overflow-wrap: anywhere;"} {
		if !strings.Contains(rule, want) {
			t.Errorf("name reveal overlay lacks %q (it must overlay, not reflow)", want)
		}
	}
	if strings.Contains(rule, "width: 100%;") {
		t.Error("name reveal overlay must not claim the identity track width")
	}
}

// TestPanelCSSMonitoringOverflowContainment — AWG-LAYOUT-001: .mon-table-wrap
// обязан быть containing block для абсолютных .sr-only узлов внутри таблицы
// (иначе они выходят из scroll-области и расширяют страницу на длинной строке),
// а имя клиента переносится даже без пробелов. Page overflow запрещено
// «чинить» скрытием overflow у body/html, sr-only-подписи и focus-контур
// обёртки сохраняются.
func TestPanelCSSMonitoringOverflowContainment(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	for _, want := range []string{
		".mon-table-wrap { position: relative; }",
		".mon-table .client-name { display: block; font-weight: 550; overflow-wrap: anywhere; }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks overflow containment rule %q", want)
		}
	}
	for _, want := range []string{
		".sr-only {\n  position: absolute;",
		".mon-table-wrap:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lost accessibility rule %q", want)
		}
	}
	for _, bad := range []string{"html, body { overflow", "body { overflow"} {
		if strings.Contains(css, bad) {
			t.Errorf("page overflow must not be hidden on body/html (%q)", bad)
		}
	}

	// Валидный предел имени — 64 руны; длинное имя без пробелов остаётся
	// целиком в тексте ссылки и в accessible name, регион таблицы — focusable.
	longName := strings.Repeat("n", 64)
	data := sampleMonitoring(i18n.LangRU)
	data.Clients[0].Name = longName
	html := renderMonitoringPage(t, data)
	for _, want := range []string{
		`>` + longName + `</a>`,
		`aria-label="` + i18n.T(i18n.LangRU, "clients.manage") + `: ` + longName + `"`,
		`class="table-wrap mon-table-wrap" role="region" tabindex="0"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("monitoring page lacks %q", want)
		}
	}
}

// TestPanelCSSBulkPopoverAndManageLayout — bulk delete is an absolute popover
// (no bulk-bar growth / row shift); row manage uses the compact 1/2/3-column
// rhythm with side-by-side limit/quota fields and 32px form actions.
func TestPanelCSSBulkPopoverAndManageLayout(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	for _, want := range []string{
		".bulk-bar {\n  position: relative;",
		".bulk-danger { position: static; }",
		".bulk-danger-body {\n  position: absolute;",
		"top: calc(100% + 4px);",
		"left: auto;",
		"right: 0;",
		"z-index: 10;",
		"width: min(460px, calc(100vw - 28px));",
		"flex-basis: auto;",
		"margin-top: 0;",
		"box-shadow: 0 8px 22px color-mix(in srgb, var(--text) 16%, transparent);",
		".manage-body {\n  display: grid;\n  grid-template-columns: minmax(0, 1fr);",
		"position: fixed; top: 0; bottom: 0; z-index: 40;",
		"width: min(400px, calc(100% - 16px));",
		"overflow-y: auto;",
		"overscroll-behavior: contain;",
		".manage-fields { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px 10px; }",
		".manage-title {\n  color: var(--text);\n  font-size: var(--type-section); font-weight: 600;",
		"text-transform: none; letter-spacing: normal;",
		".manage-block .input { font-size: var(--type-body); }",
		".manage-block .btn { min-height: 32px;",
		".row-delete {",
		".row-delete .ic { width: var(--control-icon); height: var(--control-icon); }",
		".quota-bar-warn::-webkit-progress-value { background: var(--warn); }",
		".quota-bar-err { border: 1px solid var(--err); box-sizing: border-box; }",
		".quota-bar-err::-moz-progress-bar { background: var(--err); }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks bulk/manage compact rule %q", want)
		}
	}
	if strings.Contains(css, ".quota-flag") || strings.Contains(css, ".manage-danger") {
		t.Error("removed quota flags/manage danger CSS must be gone")
	}
}

// TestBulkDangerGuardWithoutSelection — the bulk delete disclosure is an
// action: with nothing selected it must not look or behave available. The
// state is JS-only, so the no-JS <details> keeps its native disclosure and the
// guard is verified at its three owners: the template structure, the disabled
// style, and the clients.js state/activation code. Behavioral coverage stays
// in the node suite; this test pins the wiring it depends on.
func TestBulkDangerGuardWithoutSelection(t *testing.T) {
	html := mustRenderClients(t, sampleClients(i18n.LangRU))
	mustContain(t, "bulk/danger-structure", html, []string{
		`<details class="bulk-danger">`,
		`<summary class="btn btn-sm btn-destructive">` + i18n.T(i18n.LangRU, "clients.delete") + `</summary>`,
		`<button class="btn btn-sm btn-destructive" type="submit" name="action" value="delete"`,
	})

	rawCSS, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "bulk/danger-style", string(rawCSS), []string{
		".bulk-danger > summary.is-disabled {\n  opacity: 0.55;\n  cursor: not-allowed;\n}",
		".bulk-danger > summary.is-disabled:hover {\n  background: transparent;\n  color: var(--err);\n}",
	})

	rawJS, err := fs.ReadFile(assets, "static/js/clients.js")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "bulk/danger-guard", string(rawJS), []string{
		`bulkDangerSummary.setAttribute('aria-disabled', 'true');`,
		`bulkDangerSummary.removeAttribute('aria-disabled');`,
		`return !!bulkDangerSummary && attr(bulkDangerSummary, 'aria-disabled') === 'true';`,
		`on(bulkDangerSummary, 'click', function (ev) {
    if (!bulkDangerBlocked()) return;
    ev.preventDefault();`,
		`on(bulkDangerSummary, 'keydown', function (ev) {
    if (!bulkDangerBlocked()) return;
    if (ev.key !== 'Enter' && ev.key !== ' ' && ev.key !== 'Spacebar') return;
    ev.preventDefault();`,
	})
}

// TestCompactTypographyAndStrip — structural typography for the compact
// dashboard/clients/monitoring surfaces: the numeric strip/summary values are
// sans with tabular-nums (mono is reserved for identifiers), wider handshake
// column (no HANDSHAKE/TRAFFIC collision), no 0.92em mono shrink.
func TestCompactTypographyAndStrip(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	for _, want := range []string{
		"--client-cols: 24px minmax(86px, 200px) 112px 160px 104px 186px minmax(124px, 1fr);",
		".roster-head {\n  display: grid;\n  grid-template-columns: var(--client-cols);\n  gap: 0 9px;\n  padding: 5px 0;",
		".row-summary {\n  display: grid;\n  grid-template-columns: var(--client-cols);",
		".row-handshake {\n  grid-column: 5; min-width: 0;",
		".row-action svg {",
		".row-traffic {\n  position: relative; grid-column: 6; font-size: var(--type-sm);",
		".row-limits {\n  grid-column: 7; display: flex; flex-direction: column;\n  gap: 1px; min-width: 0; font-size: var(--type-sm);",
		".row-quota {\n  display: grid;\n  grid-template-columns: minmax(0, max-content) auto auto minmax(0, 1fr);\n  align-items: center; gap: 1px 4px; min-width: 0;\n}",
		".quota-sep {\n  grid-column: 2; grid-row: 1;",
		".quota-percent {\n  grid-column: 3; grid-row: 1;",
		".quota-bar {\n  display: block; grid-column: 1 / -1; grid-row: 2;",
		".limit-rate {\n  color: var(--text-2); font-size: 1em;",
		".quota-nums {\n  color: var(--text-2); font-size: var(--type-sm);",
		".dash-strip-label {\n  color: var(--text-2); font-size: var(--type-sm);",
		".dash-strip-value {\n  font-size: var(--type-sm); font-weight: 600;",
		".dash-strip-rates { white-space: nowrap; font-variant-numeric: tabular-nums; }",
		".dash-strip-when {\n  margin-left: auto;\n  font-size: var(--type-sm); font-variant-numeric: tabular-nums;",
		".mon-strip-label {\n  color: var(--text-2); font-size: var(--type-sm);",
		".mon-rate {\n  color: var(--text-2);\n  font-size: var(--type-sm); white-space: nowrap;\n  font-variant-numeric: tabular-nums;",
		".chart-summary { margin-top: 3px; gap: 4px 14px; font-size: var(--type-sm); font-variant-numeric: tabular-nums; }",
		".mon-table .mon-line,\n.mon-table .mon-value {\n  color: var(--text-2);\n  font-variant-numeric: tabular-nums;",
		"@media (min-width: 768px) {\n  .mon-strip:has(.mon-strip-note:not([hidden])) {\n    row-gap: 1px;\n    padding-block: 2px;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks compact typography rule %q", want)
		}
	}
	// PR4-A/B: numbers left mono entirely; the old mono-shrink selectors must
	// not come back on the strips.
	for _, gone := range []string{
		".dash-status-strip .mono",
		".dash-strip-rates .mono",
		".dash-strip-when .mono",
		".mon-strip-rates .mono",
	} {
		if strings.Contains(css, gone) {
			t.Errorf("panel.css still pins %q; strip numbers are sans, not shrunk mono", gone)
		}
	}
}

// TestPanelCSSDashboardMetrics — variant A: 3 cards at wide desktop, 2 columns
// with a full-width Network card at 640–999, one column <640; Dozzle-like
// 28px charts with 3px base bar, 2px gap, 6px cap and a 25-bar container-query
// downsample below 248px; measured zero keeps a visible 1px bar; the disk
// meter is 40×6; every visible metric size is ≥12px; long values wrap without
// ellipsis; cards use project tokens and no shadows.
func TestPanelCSSDashboardMetrics(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	ruleFor := func(selector string) string {
		t.Helper()
		i := strings.Index(css, selector+" {")
		if i < 0 {
			t.Fatalf("panel.css lacks %s rule", selector)
		}
		rule := css[i:]
		if j := strings.Index(rule, "}"); j >= 0 {
			rule = rule[:j]
		}
		return rule
	}

	for _, want := range []string{
		".dash-metrics-grid {\n  display: grid; grid-template-columns: repeat(3, minmax(0, 1fr));\n  gap: 12px; min-width: 0;\n}",
		"@media (max-width: 999px) {\n  .dash-metrics-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }\n  .dash-metric-card--network { grid-column: 1 / -1; }\n}",
		"@media (max-width: 639px) {\n  .dash-metrics-grid { grid-template-columns: minmax(0, 1fr); }\n  .dash-metric-card--network { grid-column: auto; }\n}",
		".dash-disk-meter {\n  display: block; flex: none; width: 40px; height: 6px;",
		".dash-net-rate { white-space: nowrap; }",
		"@media (min-width: 1000px) and (max-width: 1199px) {\n  .dash-metric-value-net { font-size: var(--type-body); }\n}",
		".dash-chart-bar.is-zero { height: 1px; }",
		".dash-metric-card--cpu .dash-metric-icon { color: var(--accent); }",
		".dash-metric-card--ram .dash-metric-icon { color: var(--ok); }",
		".dash-metric-card--network .dash-metric-icon { color: var(--accent); }",
		".dash-metric-card--cpu .dash-chart-bar.is-on { background: var(--accent); }",
		".dash-metric-card--ram .dash-chart-bar.is-on { background: var(--ok); }",
		".dash-metric-card--network .dash-chart-row-rx .dash-chart-bar.is-on { background: var(--accent); }",
		".dash-metric-card--network .dash-chart-row-tx .dash-chart-bar.is-on { background: var(--ok); }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks dashboard metrics rule %q", want)
		}
	}

	card := ruleFor(".dash-metric-card")
	for _, want := range []string{
		"background: var(--surface);",
		"border: 1px solid var(--border); border-radius: var(--radius-md);",
		"min-width: 0;",
		"container-type: inline-size;",
	} {
		if !strings.Contains(card, want) {
			t.Errorf("metric card lacks %q", want)
		}
	}

	head := ruleFor(".dash-metrics-head")
	for _, forbidden := range []string{"border", "background", "radius", "box-shadow"} {
		if strings.Contains(head, forbidden) {
			t.Errorf("metrics header line must not be a card/panel (%q)", forbidden)
		}
	}
	title := ruleFor(".dash-metrics-title")
	if !strings.Contains(title, "color: var(--text);") || strings.Contains(title, "--text-2") {
		t.Error("metrics title must use --text on --bg (contrast)")
	}
	disk := ruleFor(".dash-disk")
	for _, forbidden := range []string{"border", "background", "padding", "radius", "box-shadow"} {
		if strings.Contains(disk, forbidden) {
			t.Errorf("disk line must stay unframed (found %q)", forbidden)
		}
	}
	if !strings.Contains(disk, "color: var(--text);") || strings.Contains(disk, "--text-2") {
		t.Error("disk line text must use --text on --bg")
	}
	for _, selector := range []string{".dash-disk-label", ".dash-disk-total", ".dash-disk-na"} {
		rule := ruleFor(selector)
		if !strings.Contains(rule, "color: var(--text);") || strings.Contains(rule, "--text-2") {
			t.Errorf("%s must use --text on --bg", selector)
		}
	}

	chart := ruleFor(".dash-chart")
	for _, want := range []string{"gap: 2px;", "height: 28px;", "justify-content: space-between;"} {
		if !strings.Contains(chart, want) {
			t.Errorf("mini chart lacks %q", want)
		}
	}
	bar := ruleFor(".dash-chart-bar")
	for _, want := range []string{"flex: 1 1 0;", "min-width: 0;", "max-width: 6px;"} {
		if !strings.Contains(bar, want) {
			t.Errorf("chart bar lacks %q", want)
		}
	}
	if !strings.Contains(ruleFor(".dash-chart-bars"), "justify-content: space-between;") {
		t.Error("network bar rows must distribute extra width between bars")
	}
	for _, want := range []string{
		".dash-chart--coarse { display: none; }",
		"@container (max-width: 248px) {",
		".dash-chart--dense { display: none; }",
		".dash-chart--coarse { display: flex; }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks container-query downsample rule %q", want)
		}
	}
	for _, cap := range []string{".dash-metric-cap", ".dash-disk-total"} {
		rule := ruleFor(cap)
		if !strings.Contains(rule, "white-space: normal; overflow-wrap: anywhere;") {
			t.Errorf("%s must wrap long values fully", cap)
		}
		if strings.Contains(rule, "text-overflow") || strings.Contains(rule, "white-space: nowrap") {
			t.Errorf("%s must not truncate long values", cap)
		}
	}

	regionStart := strings.Index(css, "/* ---------- Dashboard metrics:")
	regionEnd := strings.Index(css, "\n.dash-events {")
	if regionStart < 0 || regionEnd < 0 || regionStart >= regionEnd {
		t.Fatal("dashboard metrics CSS region not found")
	}
	region := css[regionStart:regionEnd]
	for _, tiny := range []string{"font-size: 9px", "font-size: 10px", "font-size: 10.5px", "font-size: 11px"} {
		if strings.Contains(region, tiny) {
			t.Errorf("dashboard metrics must not use visible text below 12px (%q)", tiny)
		}
	}
	for _, gone := range []string{"dash-resources", "dash-resource", "box-shadow", "repeat(4"} {
		if strings.Contains(region, gone) {
			t.Errorf("dashboard metrics CSS must not contain %q", gone)
		}
	}
	if !strings.Contains(ruleFor(".dash-metric-value"), "font-size: var(--type-metric);") {
		t.Error("CPU/RAM values must use the metric scale")
	}
	if !strings.Contains(ruleFor(".dash-metric-value-net"), "font-size: var(--type-section);") {
		t.Error("network value must use the section scale")
	}
	for _, selector := range []string{".dash-metrics-title", ".dash-metric-label", ".dash-metric-avg", ".dash-chart-dir"} {
		if !strings.Contains(ruleFor(selector), "font-size: var(--type-sm);") {
			t.Errorf("%s must use the secondary scale", selector)
		}
	}
}

// TestPanelCSSServerSettings — P4: CSS Server/Settings: полоса готовности
// 2×2 на мобильных, сетки форм 1→2 колонки ≥720px, единицы измерения,
// акцент блока перезапуска и отделённая danger zone; чужие секции серверный
// мобильный блок не управляет.
func TestPanelCSSServerSettings(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)

	for _, want := range []string{
		".server-chip {",
		// The chip label sits next to its status dot/text: a 1px gap read as
		// glued text («Конфиг●Найден»); 5px keeps the pill compact.
		"display: inline-flex; flex-wrap: nowrap; align-items: center; gap: 5px;",
		".hpk-row {",
		".hpk-form {",
		// HPK is one framed surface section: a panel, not a bare top border.
		".hpk-section {\n  background: var(--surface);\n  border-radius: var(--radius-md);\n  padding: 10px 12px;\n}",
		"grid-template-columns: repeat(4, max-content);",
		"font-size: var(--type-sm); line-height: 1;",
		"min-height: 24px; padding-inline: 0;",
		".form-group {",
		".group-legend {",
		// Fieldset groups are not flex, so the legend needs its own small
		// margin instead of the dead gap declaration.
		".server-basic .group-legend { margin: 4px 0; }",
		// PR3-A: the UDP consequence stays a visible warning line; Apply
		// repeats the field column; the Advanced header is the hit area.
		"#hint-basic-listen_port {",
		"border-left: 2px solid var(--warn);",
		".server-apply {",
		".server-apply .btn { grid-column: 2; justify-self: start; }",
		".adv-details > .adv-summary:hover { background: var(--surface-2); }",
		// PR3-B: Save under the fields; file and named action stay together.
		".settings-apply { margin-top: 2px; }",
		".settings-restore-row { display: flex; flex-wrap: wrap; align-items: flex-end; gap: 8px 12px; }",
		// PR3-B: language keeps the select at content width 8px from Apply
		// (the ~110px reference is between centers, not a flex gap), and
		// numeric retention fields stay capped at 360px (UIC-04).
		".settings-lang-form { gap: 8px; }",
		".settings-block .settings-lang-form .field { flex: 0 1 auto; }",
		".settings-monitoring .field-control { max-width: 360px; }",
		// HPK is a named section with a real h2: the shared 16px section level,
		// not a 12px caption below body text.
		".hpk-title { margin: 0; font-size: var(--type-section); font-weight: 600; }",
		".server-basic .form-grid { grid-template-columns: minmax(0, 1fr); }",
		".field-wide { grid-column: 1 / -1; }",
		".ack-block.is-required .ack-row { font-weight: 600; }",
		".ack-block.is-dirty {",
		".settings-page {",
		".settings-row {",
		".settings-section {",
		".settings-section .section-title {",
		"font-size: var(--type-section); font-weight: 600; line-height: 1.3;",
		"text-transform: none; letter-spacing: normal;",
		".settings-section .section-head { align-items: baseline; gap: 3px 12px; margin: 0 0 10px; }",
		".settings-section .form { gap: 9px; }",
		".settings-two {",
		".settings-fields { grid-template-columns: minmax(0, 1fr); gap: 13px 12px; }",
		".settings-page .group-legend { margin: 11px 0 5px; padding: 0; font-size: var(--type-body); }",
		".settings-section .field { gap: 4px; }",
		".settings-account .settings-fields {",
		".input-unit {",
		".input-unit-tag {",
		".settings-restore .restore-consequence {",
		".settings-about .kv {",
		"@media (min-width: 720px)",
		"@media (min-width: 1024px)",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks server/settings rule %q", want)
		}
	}
	// The language row must not regress to the old 110px flex gap; the
	// 360px cap on numeric fields is guarded by its exact rule above.
	for _, regression := range []string{"8px 110px", "gap: 110px"} {
		if strings.Contains(css, regression) {
			t.Errorf("language row reintroduced the 110px gap (%q)", regression)
		}
	}

	// Серверный мобильный блок: чипы и HPK переходят в одну колонку,
	// без чужих секций.
	at := strings.LastIndex(css, "@media (max-width: 767px)")
	if at < 0 {
		t.Fatal("server responsive block @media (max-width: 767px) missing")
	}
	rest := css[at:]
	end := len(rest)
	if j := strings.Index(rest[1:], "@media"); j >= 0 {
		end = j + 1
	}
	block := rest[:end]
	for _, want := range []string{
		".server-chips { grid-column: 1; grid-row: auto; }",
		".hpk-row { grid-template-columns: minmax(0, 1fr); }",
		// Section captions are 16px section headings on a phone, not 13px
		// secondary text.
		".server-basic .group-legend,\n  .adv-group legend {",
		"font-size: var(--type-section);",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("server mobile block lacks %q", want)
		}
	}
	if !strings.Contains(css, ".server-chips { grid-template-columns: repeat(2, minmax(0, 1fr)); }") {
		t.Error("server readiness must use two columns at the mobile breakpoint")
	}
	for _, foreign := range []string{"#mon-clients", ".nav-item"} {
		if strings.Contains(block, foreign) {
			t.Errorf("server mobile block must not manage %s", foreign)
		}
	}

	// ≥720px: Server получает две колонки; Settings — компактную пару
	// account/appearance и две колонки полей на ≥1024px.
	at720 := strings.Index(css, "@media (min-width: 720px)")
	if at720 < 0 {
		t.Fatal("@media (min-width: 720px) missing")
	}
	rest = css[at720:]
	end = len(rest)
	if j := strings.Index(rest[1:], "@media"); j >= 0 {
		end = j + 1
	}
	block = rest[:end]
	if !strings.Contains(block,
		".server-basic .form-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }") {
		t.Error("720px server block must give the basic form two columns")
	}

	// ≥768px: label-left row (220px caption + ≤360px field) and Apply repeats
	// the field column, so the button sits under the fields.
	applyAt := strings.Index(css, ".server-apply {")
	if applyAt < 0 {
		t.Fatal(".server-apply rule missing")
	}
	at768 := strings.LastIndex(css[:applyAt], "@media")
	rest = css[at768:]
	end = len(rest)
	if j := strings.Index(rest[1:], "@media"); j >= 0 {
		end = j + 1
	}
	block = rest[:end]
	if !strings.Contains(block, "@media (min-width: 768px)") {
		t.Fatalf(".server-apply must live in the ≥768px block, got %q", block[:60])
	}
	for _, want := range []string{
		"grid-template-columns: 220px minmax(0, 360px);",
		".server-apply .btn { grid-column: 2; justify-self: start; }",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("768px server block lacks %q", want)
		}
	}

	at1024 := strings.Index(css, "@media (min-width: 1024px)")
	if at1024 < 0 {
		t.Fatal("settings @media (min-width: 1024px) block missing")
	}
	rest = css[at1024:]
	end = len(rest)
	if j := strings.Index(rest[1:], "@media"); j >= 0 {
		end = j + 1
	}
	block = rest[:end]
	for _, want := range []string{
		".settings-row { grid-template-columns: repeat(2, minmax(0, 1fr)); }",
		".settings-row > .settings-section { padding: 0; border-top: 0; }",
		".settings-fields { grid-template-columns: repeat(2, minmax(0, 1fr)); }",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("1024px settings block lacks %q", want)
		}
	}
}

// TestPanelCSSServerInterfaceStopButton: the interface stop control is a
// button inside a disclosure. The shared .disclosure > summary rules turn it
// into a full-width flex row and push the chevron to the far edge, so the
// control is scoped back to a content-width button with the chevron right
// after the label. The shared rules stay untouched for the other disclosures
// (HPK, diagnostics, traffic, quota, settings).
func TestPanelCSSServerInterfaceStopButton(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)

	mustContain(t, "server/iface-stop-button", css, []string{
		".iface-disclosure > summary {\n  display: inline-flex;\n  width: fit-content;\n  justify-content: center;\n  padding: 0 var(--space-2);\n  font-weight: 550;\n}",
		".iface-disclosure > summary::after {\n  margin-left: 0;\n}",
	})
	// The shared disclosure rules keep the full-width row and the far-edge
	// chevron for every other disclosure; only .iface-disclosure is narrowed.
	for _, tc := range []struct {
		selector string
		want     []string
	}{
		{".disclosure > summary {", []string{"display: flex;", "gap: 8px;", "padding: 4px 0;"}},
		{".disclosure > summary::after {", []string{"margin-left: auto;", "transform: rotate(45deg);"}},
	} {
		at := strings.Index(css, tc.selector)
		if at < 0 {
			t.Fatalf("shared disclosure rule %q missing", tc.selector)
		}
		block := css[at:]
		if end := strings.Index(block, "}"); end >= 0 {
			block = block[:end]
		}
		for _, want := range tc.want {
			if !strings.Contains(block, want) {
				t.Errorf("shared disclosure rule %q must keep %q", tc.selector, want)
			}
		}
	}
	// Equal specificity: the scoped rule only wins because it comes later.
	if scoped, shared := strings.Index(css, ".iface-disclosure > summary {"), strings.Index(css, ".disclosure > summary {"); scoped < 0 || shared < 0 || scoped < shared {
		t.Error("the scoped .iface-disclosure summary rule must follow the shared .disclosure rule")
	}
	// The scoped rule styles this control only: a .btn summary inside the
	// .iface-disclosure details.
	card := extractTagBlock(t, renderServerPage(t, i18n.LangRU, sampleServer(i18n.LangRU)), `id="server-interface"`, "</section>")
	mustContain(t, "server/iface-stop-summary", card, []string{
		`<details class="iface-disclosure disclosure" id="iface-stop-disclosure">`,
		`<summary class="iface-action btn btn-sm btn-destructive">`,
	})
}

// TestPanelCSSServerChipNarrowBand: at 768–800px the four readiness pills are
// the widest fixed row in the narrowest tablet content box. Only the
// pill-internal spacing may shrink there; the §4.1 pill format (1px border,
// 999px radius, 2×8 padding, 24px min-height, 13px text) stays with its owner
// rule and must not be re-declared inside the band.
func TestPanelCSSServerChipNarrowBand(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)

	at := strings.Index(css, "@media (min-width: 768px) and (max-width: 800px)")
	if at < 0 {
		t.Fatal("768–800px chip band missing")
	}
	rest := css[at:]
	end := -1
	depth := 0
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				end = i + 1
			}
		}
		if end >= 0 {
			break
		}
	}
	if end < 0 {
		t.Fatal("768–800px chip band is not closed")
	}
	block := rest[:end]
	mustContain(t, "server/chip-narrow-band", block, []string{
		".server-chip { gap: 3px; }",
		".server-chip .status { gap: 4px; }",
	})
	if n := strings.Count(block, "gap:"); n != 2 {
		t.Errorf("768–800px band gap overrides = %d, want 2 (chip + status only): %s", n, block)
	}
	for _, format := range []string{
		"padding", "border", "min-height", "font-size", "background", ".server-chips",
	} {
		if strings.Contains(block, format) {
			t.Errorf("768–800px band must only shrink inner chip gaps, found %q: %s", format, block)
		}
	}

	// The format owner is unchanged: one pill format for chips and badges.
	mustContain(t, "server/chip-format", css, []string{
		".server-chip, .badge {\n  border-width: 1px;\n  border-style: solid;\n  border-radius: 999px;\n  padding: 2px 8px;\n  min-height: 24px;\n  font-size: var(--type-xs);\n}",
	})
}

// sharedTypeScaleSelectors returns the selector text of every rule in the
// shared type-roles block that sets a font size from the --type-* scale. That
// late block used to flatten component hierarchies back to one 12px size, so
// the hierarchy guards assert their owner selectors never reappear there.
func sharedTypeScaleSelectors(t *testing.T, css string) []string {
	t.Helper()
	at := strings.Index(css, "/* Shared type roles")
	if at < 0 {
		t.Fatal("shared type-roles block missing from panel.css")
	}
	css = css[at:]
	for {
		start := strings.Index(css, "/*")
		if start < 0 {
			break
		}
		end := strings.Index(css[start:], "*/")
		if end < 0 {
			break
		}
		css = css[:start] + css[start+end+2:]
	}
	var out []string
	for _, chunk := range strings.Split(css, "}") {
		i := strings.LastIndex(chunk, "font-size: ")
		if i < 0 || !strings.HasPrefix(chunk[i:], "font-size: var(--type-") {
			continue
		}
		open := strings.LastIndex(chunk[:i], "{")
		if open < 0 {
			continue
		}
		prev := strings.LastIndex(chunk[:open], "{")
		out = append(out, strings.TrimSpace(chunk[prev+1:open]))
	}
	if len(out) == 0 {
		t.Fatal("shared type scale has no font-size rules; the hierarchy guards would be vacuous")
	}
	return out
}

// TestPanelCSSSettingsHierarchy (AWG-VIS-003): Settings h2, field label, hint
// and button were all 12px, so weight alone had to carry the whole hierarchy.
// The section title is the only 16px level; labels/values are primary
// information; hints stay secondary; the shared 12/13/14/16 scale is reused
// and the later type-scale block must not flatten Settings again.
func TestPanelCSSSettingsHierarchy(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)

	for _, want := range []string{
		"font-size: var(--type-section); font-weight: 600; line-height: 1.3;",
		".settings-section .section-desc { margin-top: 3px; font-size: var(--type-sm); line-height: 1.4; }",
		".settings-section .field-label { font-size: var(--type-sm); }",
		".settings-section .field-hint { margin-top: 0; font-size: var(--type-xs); line-height: 1.4; }",
		".settings-section .btn { min-height: 32px; padding: 4px 10px; font-size: var(--type-body); }",
		".settings-section .seg-btn { min-height: 32px; padding: 4px 11px; font-size: var(--type-body); }",
		".settings-page .input { font-size: var(--type-body); }",
		".settings-page .group-legend { margin: 11px 0 5px; padding: 0; font-size: var(--type-body); }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks settings hierarchy rule %q", want)
		}
	}
	// Re-adding any of these to the shared type scale collapses the hierarchy
	// back to a single size; the guard must name each level, not just two.
	for _, sel := range sharedTypeScaleSelectors(t, css) {
		for _, flattened := range []string{".settings-section", ".settings-about"} {
			if strings.Contains(sel, flattened) {
				t.Errorf("shared type scale flattens %s to one size (selector %q)", flattened, sel)
			}
		}
	}
}

// TestPanelCSSManageHierarchy (AWG-VIS-003): the client management disclosure
// repeated the flat 12px problem Settings had: the block h3, field label, hint
// and button shared one size. It now mirrors the Settings scale (h3 16,
// label 13, hint/facts 12, button 14 at 32px, 14px inputs) and the shared
// type-scale block must not flatten it again.
func TestPanelCSSManageHierarchy(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)

	for _, want := range []string{
		"font-size: var(--type-section); font-weight: 600; line-height: 1.3;",
		".manage-block .input { font-size: var(--type-body); }",
		".manage-block .field-label { font-size: var(--type-sm); }",
		".manage-block .field-hint { font-size: var(--type-xs); line-height: 1.4; }",
		".manage-block .btn { min-height: 32px; padding: 4px 10px; font-size: var(--type-body); }",
		".manage-facts { gap: 3px 10px; font-size: var(--type-xs); }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks manage hierarchy rule %q", want)
		}
	}
	for _, sel := range sharedTypeScaleSelectors(t, css) {
		for _, flattened := range []string{".manage-title", ".manage-block", ".manage-facts"} {
			if strings.Contains(sel, flattened) {
				t.Errorf("shared type scale flattens %s to one size (selector %q)", flattened, sel)
			}
		}
	}
}

// TestPanelCSSTypographyRoles (AWG-VIS-004): heading roles share normal case
// instead of the uppercase micro-label idiom (which widens and harms Cyrillic
// scanning); mono stays on technical values while mixed prose/value containers
// render their prose in sans.
func TestPanelCSSTypographyRoles(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	if strings.Contains(css, "text-transform: uppercase") {
		t.Error("panel.css must not force uppercase on headings or labels")
	}
	for _, want := range []string{
		".system-edit { font-size: var(--type-sm); white-space: nowrap; font-family: var(--font-sans); }",
		".mon-strip-value { font-size: var(--type-sm); font-weight: 600; line-height: 1.2; font-variant-numeric: tabular-nums; }",
		"font-variant-numeric: tabular-nums;\n  white-space: nowrap; overflow: hidden; text-overflow: ellipsis;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks typography role rule %q", want)
		}
	}

	templates := map[string][]string{
		"templates/clients.html": {
			`class="row-traffic mono"`, `class="limit-rate mono"`,
		},
		"templates/partials/monitoring-live.html": {
			`class="mon-strip-value mono"`, `class="mon-line mono"`, `class="mon-value mono"`,
		},
		"templates/fragments/dashboard-status.html": {
			`class="dash-strip-value mono`,
		},
	}
	for name, gone := range templates {
		raw, err := fs.ReadFile(assets, name)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		for _, g := range gone {
			if strings.Contains(text, g) {
				t.Errorf("%s still puts mono on a mixed prose/value container: %q", name, g)
			}
		}
	}
}

// TestPanelCSSCompactRailAndFieldErgonomics (AWG-VIS-006): the 640–1023 icon
// rail keeps its accessible label but now reveals the same label as a tooltip
// on hover and keyboard focus (no collapse toggle, no duplicated name); field
// outlines reach non-text contrast with existing tokens instead of a new
// palette, and their hover state stays stronger than the resting border.
func TestPanelCSSCompactRailAndFieldErgonomics(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)

	for _, want := range []string{
		"border: 1px solid color-mix(in srgb, var(--text-2) 75%, var(--border));",
		".input:hover { border-color: color-mix(in srgb, var(--text-2) 90%, var(--border)); }",
		".nav-item:hover .nav-label,\n  .nav-item:focus-visible .nav-label {",
		"clip: auto; clip-path: none;",
		"pointer-events: none;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("panel.css lacks rail/field ergonomics rule %q", want)
		}
	}

	// The tooltip override must live in the tablet rail block, where the label
	// is visually hidden, and must key off both hover and focus-visible.
	at := strings.Index(css, "@media (min-width: 640px) and (max-width: 1023px)")
	if at < 0 {
		t.Fatal("tablet rail media block missing")
	}
	rest := css[at:]
	end := len(rest)
	if j := strings.Index(rest[1:], "@media"); j >= 0 {
		end = j + 1
	}
	block := rest[:end]
	for _, want := range []string{
		".nav-item:hover .nav-label,", ".nav-item:focus-visible .nav-label {",
		"left: calc(100% + 10px); top: 50%;",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("tablet rail block lacks %q", want)
		}
	}
	if strings.Contains(block, ".nav-collapse") {
		t.Error("rail must not add a manual collapse control")
	}

	// UIC-02 touch targets: on touch (≤767px or coarse pointer) ordinary form
	// controls take the 40px large control (--control-lg is pinned to 40px by
	// TestPanelDesignTokens); the mandatory export/delete actions keep 44px,
	// and InfoHint grows its hit area to 32px around the 16px icon.
	touchAt := strings.Index(css, "@media (max-width: 767px), (pointer: coarse) {")
	if touchAt < 0 {
		t.Fatal("touch-target media block missing")
	}
	touch := css[touchAt:]
	if end := strings.Index(touch[1:], "@media"); end >= 0 {
		touch = touch[:end+1]
	}
	for _, want := range []string{
		".input, select.input, textarea.input { min-height: var(--control-lg); }",
		".info-hint { width: 32px; height: 32px; margin-left: 0; }",
		".bulk-danger > summary,",
		".delete-dialog .btn { min-height: 44px; }",
	} {
		if !strings.Contains(touch, want) {
			t.Errorf("touch-target block lacks %q", want)
		}
	}
}

// TestPanelCSSFramedTextFormat — binding-правила пользователя 2026-12-08
// (docs §4.1): два класса framed text, в каждом единый формат (карточка «Единый
// формат рамок: область», выбор «1: два класса, единый формат в каждом»):
// «пилюли» (.server-chip/.badge) — 2px 8px / 1px / 999px / 24px /
// --type-xs (решение «Д»: без отступления 0 2px; бюджет полосы готовности держат
// сокращённые подписи чипов в i18n); «сообщения» (.form-error/.flash/.callout/
// .empty-state) — 1px solid + 3px акцентная полоса слева, радиус --radius-sm,
// отступ 7px 10px, акцент по семантике типа (info/нейтральное — --accent у
// .empty-state). «Рамка внутри рамки» недопустима: у текста в рамке ровно одна
// рамка — .server-chips/.ack-block и группа контейнеров
// (.mon-strip, .auth-card, HPK-диалог, QR-диалог, .diag-details, .server-basic,
// .adv-details, .danger-zone/restore) без обрамления.
func TestPanelCSSFramedTextFormat(t *testing.T) {
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	mustContain(t, "framed-text-format", css, []string{
		".server-chip, .badge {\n  border-width: 1px;\n  border-style: solid;\n  border-radius: 999px;\n  padding: 2px 8px;\n  min-height: 24px;\n  font-size: var(--type-xs);\n}",
		".form-error, .flash, .callout, .empty-state {\n  border-width: 1px;\n  border-left-width: 3px;\n  border-style: solid;\n  border-radius: var(--radius-sm);\n  padding: 7px 10px;\n}",
		".empty-state {\n  border: 1px solid var(--border);\n  border-left: 3px solid var(--accent);",
		".server-chips {\n  grid-column: 1; display: grid;\n  grid-template-columns: repeat(4, max-content);\n  justify-content: start;\n  align-items: center; gap: 8px;\n}",
		".ack-block {\n  gap: 4px; padding: 5px 8px;\n  border: 0;",
		".mon-strip, .auth-card, .modal.hpk-dialog, dialog.modal.qr-dialog,\n.diag-details, .server-basic, .adv-details,\n.danger-zone,\n.settings-page .settings-restore {\n  border: 0;\n}",
		".create-dialog:not(:modal) { position: static; margin: 0; }",
		".create-dialog:target { display: block; }",
		".form-error {\n  border: 1px solid color-mix(in srgb, var(--err) 45%, var(--border));\n  border-left: 3px solid var(--err);",
	})
	if strings.Contains(css, ".server-chip { padding: 0 2px; }") {
		t.Fatal("chip padding exception is back: framed text format must stay uniform 2px 8px")
	}
}

// TestAccessibilityFixes — правки блокирующих a11y-находок независимого
// ревью: B1 — фокус/открытые <details> переживают 10-секундный swap
// #dash-status (контракт polling не менялся, паузы опроса нет); B3 —
// таблица мониторинга как скроллируемая region с фокус-контуром;
// B4 — шлюз HPK: видимый обязательный чекбокс и его JS-проводка;
// N1/N2/N8 — disabled-состояние кнопок, role=status у метки свежести,
// noscript-скрытие flash-close.
func TestAccessibilityFixes(t *testing.T) {
	s := newSite(t)

	t.Run("dash-swap-preservation", func(t *testing.T) {
		raw, err := fs.ReadFile(assets, "static/js/panel.js")
		if err != nil {
			t.Fatal(err)
		}
		src := string(raw)
		for _, want := range []string{
			"getElementById('dash-status')", "window.htmx",
			"htmx:before:swap", "htmx:beforeSwap",
			"htmx:after:swap", "htmx:afterSwap",
			"preventScroll", "details[open]", "htmx:after:request",
			"htmx:error", "dashboardResponseInvalid(ctx)", "raw.status",
			"raw.redirected", "rejectDashboardErrorSwap", "ev.preventDefault",
			"data-dash-refresh-error",
		} {
			if !strings.Contains(src, want) {
				t.Errorf("panel.js lacks preservation hook %q", want)
			}
		}
		// Опрос не ставится на паузу: контракт hx-trigger/hx-swap не тронут.
		for _, forbidden := range []string{"clearInterval", "hx-trigger", "hx-swap"} {
			if strings.Contains(src, forbidden) {
				t.Errorf("panel.js must not touch the polling contract: %q found", forbidden)
			}
		}
		var pb strings.Builder
		if err := s.Render(&pb, PageDashboard, i18n.LangRU, sampleDashboard(i18n.LangRU)); err != nil {
			t.Fatal(err)
		}
		mustContain(t, "dash/polling-contract", pb.String(), []string{
			`id="live-status" role="status" aria-live="polite"`,
			`id="dash-status"`, `hx-get="/dashboard/status"`,
			`hx-trigger="every 10s"`, `hx-swap="innerHTML"`,
			`data-dash-refresh-error`, i18n.T(i18n.LangRU, "dash.refresh_error"),
		})
		if strings.Contains(pb.String(), `data-dash-refresh-error role="status"`) {
			t.Error("the visual refresh notice must not be a second live region")
		}
		if strings.Index(pb.String(), `data-dash-refresh-error`) > strings.Index(pb.String(), `id="dash-status"`) {
			t.Error("refresh failure notice must be outside the HTMX innerHTML target")
		}
		for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
			var localized strings.Builder
			if err := s.Render(&localized, PageDashboard, lang, sampleDashboard(lang)); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(localized.String(), i18n.T(lang, "dash.refresh_error")) {
				t.Errorf("%s dashboard lacks localized refresh failure notice", lang)
			}
		}
		var fb strings.Builder
		if err := s.RenderFragment(&fb, "dashboard-status", i18n.LangRU, sampleDashboard(i18n.LangRU)); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(fb.String(), `id="dash-system-summary"`) {
			t.Error("system details summary must carry a stable id for focus restore")
		}
		if strings.Contains(fb.String(), `data-dash-refresh-error`) {
			t.Error("dashboard status fragment must not replace the persistent refresh failure notice")
		}
	})

	t.Run("monitoring-table-region", func(t *testing.T) {
		for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
			html := renderMonitoringPage(t, sampleMonitoring(lang))
			want := `class="table-wrap mon-table-wrap" role="region" tabindex="0" aria-label="` +
				i18n.T(lang, "monitoring.clients") + `"`
			if !strings.Contains(html, want) {
				t.Errorf("%s: monitoring table wrapper lacks %q", lang, want)
			}
		}
		raw, err := fs.ReadFile(assets, "static/css/panel.css")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), ".mon-table-wrap:focus-visible") {
			t.Error("panel.css lacks a visible focus outline for the table region")
		}
	})

	t.Run("hpk-confirm-checkbox", func(t *testing.T) {
		for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
			html := renderServerPage(t, lang, sampleServer(lang))
			mustContain(t, "hpk-checkbox/"+lang, html, []string{
				`type="checkbox" name="confirm" value="regenerate" required`,
				i18n.T(lang, "server.hpk.confirm_ack"),
			})
			if strings.Contains(html, `<input type="hidden"`) {
				t.Errorf("%s: hidden confirm input must be gone", lang)
			}
		}
		// JS-проводка B4: триггер диалога — click regenerate-кнопки (выполняется
		// до интерактивной проверки required), кнопка диалога отмечает шлюз до
		// отправки, submit-слушатель остаётся страховкой от нативной отправки
		// в обход диалога и не блокирует путь открытого диалога.
		raw, err := fs.ReadFile(assets, "static/js/server.js")
		if err != nil {
			t.Fatal(err)
		}
		src := string(raw)
		for _, want := range []string{
			`form.querySelector('input[name="confirm"]')`,
			`form.querySelector('button[type="submit"]')`,
			`hpkStart.addEventListener('click'`,
			"checked = true",
			`typeof dialog.showModal !== 'function' || dialog.open`,
			`form.addEventListener('submit'`,
		} {
			if !strings.Contains(src, want) {
				t.Errorf("server.js lacks HPK dialog wiring %q", want)
			}
		}
	})

	t.Run("static-markers", func(t *testing.T) {
		var sb strings.Builder
		if err := s.Render(&sb, PageDashboard, i18n.LangRU, sampleDashboard(i18n.LangRU)); err != nil {
			t.Fatal(err)
		}
		// N8: без JS кнопка закрытия flash не показывается.
		mustContain(t, "a11y/static", sb.String(), []string{
			`<noscript><style>.flash-close,.dash-online-link{display:none}</style></noscript>`,
		})
		html := renderMonitoringPage(t, sampleMonitoring(i18n.LangRU))
		// N2: the single update clock is not a live region (polling noise), and
		// the separate freshness pill is gone.
		mustContain(t, "a11y/updated", html, []string{`id="mon-updated"`})
		for _, gone := range []string{`id="mon-freshness"`, `id="mon-age"`, `id="mon-updated" role=`} {
			if strings.Contains(html, gone) {
				t.Errorf("monitoring must not render %s", gone)
			}
		}
		raw, err := fs.ReadFile(assets, "static/css/panel.css")
		if err != nil {
			t.Fatal(err)
		}
		css := string(raw)
		for _, want := range []string{
			".btn:disabled, .btn[disabled]", "cursor: not-allowed", // N1
			".seg-btn:focus-visible { outline-offset: -2px; }", // N6
		} {
			if !strings.Contains(css, want) {
				t.Errorf("panel.css lacks %q", want)
			}
		}
	})
}

// TestDashboardEventActionInlineAfterMessage (PR4-A): the event action is a
// compact control inside the message text, immediately after it, not a
// separate grid column pinned to the right edge. Its <id>-action identity is
// covered by TestDashboardEventAnchorsAndFocusTargets.
func TestDashboardEventActionInlineAfterMessage(t *testing.T) {
	data := sampleDashboard(i18n.LangRU)
	label := i18n.T(i18n.LangRU, "clients.manage")
	data.Events = []EventItem{
		{ID: "event-1a2b", Ts: time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC), Severity: "warning",
			Message: "порог quota", ActionHref: "/clients#manage-x", ActionLabel: label},
	}
	html := renderDashboardPage(t, data)
	msgAt := strings.Index(html, `<span class="event-msg">`)
	if msgAt < 0 {
		t.Fatal("event message not rendered")
	}
	msg := html[msgAt:]
	msg = msg[:strings.Index(msg, "</span>")]
	mustContain(t, "event/action/inline", msg, []string{
		`порог quota <a href="/clients#manage-x" id="event-1a2b-action">` + label + `</a>`,
	})

	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	at := strings.Index(css, ".event-msg > a {")
	if at < 0 {
		t.Fatal("panel.css lacks the inline event action rule")
	}
	rule := css[at:]
	rule = rule[:strings.Index(rule, "}")]
	for _, want := range []string{"display: inline-flex;", "margin-left: var(--space-1);", "white-space: nowrap;"} {
		if !strings.Contains(rule, want) {
			t.Errorf("inline event action rule lacks %q: %s", want, rule)
		}
	}
	if strings.Contains(css, ".event-action") {
		t.Error("event action must not become its own styled column")
	}
}

// TestMonitoringHeaderClockAndRefreshOrder (PR4-B, redefined): the header
// carries exactly one update indicator, the generated-at clock next to the h1
// (never pinned to the right edge); the refresh link exists only in the no-JS
// path, and the status strip has no separate freshness pill.
func TestMonitoringHeaderClockAndRefreshOrder(t *testing.T) {
	html := renderMonitoringPage(t, sampleMonitoring(i18n.LangRU))
	header := extractTagBlock(t, html, `<header class="page-head mon-head">`, "</header>")
	h1 := strings.Index(header, "<h1>")
	updated := strings.Index(header, `id="mon-updated"`)
	noscript := strings.Index(header, "<noscript>")
	refresh := strings.Index(header, `id="mon-refresh"`)
	if h1 < 0 || updated < h1 {
		t.Errorf("header order must be h1 then the updated clock; got h1=%d updated=%d", h1, updated)
	}
	if noscript < updated || refresh < noscript {
		t.Errorf("refresh link must follow the clock inside <noscript>; got updated=%d noscript=%d refresh=%d",
			updated, noscript, refresh)
	}
	meta := extractTagBlock(t, header, `<div class="mon-head-meta">`, "</div>")
	mustContain(t, "monitoring/header/meta", meta, []string{
		`id="mon-updated"`,
		`<noscript><a class="btn btn-secondary btn-sm" id="mon-refresh" href="/monitoring">` +
			i18n.T(i18n.LangRU, "monitoring.refresh") + `</a></noscript>`,
	})
	if strings.Contains(header, "page-actions") {
		t.Error("monitoring header must not reuse the right-aligned page-actions row")
	}
	strip := extractTagBlock(t, html, `<section class="mon-strip" id="mon-now"`, "</section>")
	for _, gone := range []string{`id="mon-updated"`, `id="mon-freshness"`, `id="mon-age"`, `class="freshness`} {
		if strings.Contains(strip, gone) {
			t.Errorf("status strip must not carry a separate freshness indicator (%s)", gone)
		}
	}

	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	for _, tc := range []struct{ selector, gone string }{
		{".mon-head {", "justify-content: space-between"},
		{".mon-head-meta {", "margin-left: auto"},
	} {
		at := strings.Index(css, tc.selector)
		if at < 0 {
			t.Fatalf("panel.css lacks %s", tc.selector)
		}
		rule := css[at:]
		rule = rule[:strings.Index(rule, "}")]
		if strings.Contains(rule, tc.gone) {
			t.Errorf("%s must not right-align the header controls with %q: %s", tc.selector, tc.gone, rule)
		}
	}
}

// TestSansNumbersKeepMonoIdentifiers (PR4-A/B): traffic, speed, clock, uptime,
// handshake and quota numbers render in the sans face, while identifiers -
// client IP, interface, port and version - keep mono.
func TestSansNumbersKeepMonoIdentifiers(t *testing.T) {
	dash := renderDashboardPage(t, sampleDashboard(i18n.LangRU))
	strip := extractTagBlock(t, dash, `<div class="dash-status-strip"`, "</div>")
	if got := monoClasses(strip); len(got) != 0 {
		t.Errorf("dashboard strip numbers must not use mono: %v", got)
	}
	for _, marker := range []string{`data-clock="hm"`, `data-clock="stamp"`, "1d 02h 03m", "1.24 Mbps"} {
		if hasClass(t, dash, marker, "mono") {
			t.Errorf("dashboard number %q must not use mono", marker)
		}
	}
	events := extractEventList(t, dash)
	if got := monoClasses(events); len(got) != 0 {
		t.Errorf("event times must not use mono: %v", got)
	}
	facts := extractTagBlock(t, dash, `<dl class="kv system-facts">`, "</dl>")
	for _, marker := range []string{"1.0.20261101", "awg0", "55424", "vpn.example.org"} {
		if !hasClass(t, facts, marker, "mono") {
			t.Errorf("system identifier %q must keep mono", marker)
		}
	}

	mon := renderMonitoringPage(t, sampleMonitoring(i18n.LangRU))
	for _, tc := range []struct{ marker, name string }{
		{`id="mon-updated"`, "updated clock"},
		{`id="mon-rx-bps"`, "upload rate"},
		{`id="mon-tx-bps"`, "download rate"},
		{`id="mon-rx"`, "upload total"},
		{`id="mon-tx"`, "download total"},
		{`id="mon-peak"`, "chart peak"},
		{`id="mon-latest"`, "chart latest"},
	} {
		if hasClass(t, mon, tc.marker, "mono") {
			t.Errorf("monitoring %s must not use mono", tc.name)
		}
	}
	for _, marker := range []string{`id="mon-iface"`, `id="mon-iface-sub"`} {
		if !hasClass(t, mon, marker, "mono") {
			t.Errorf("monitoring interface identifier %q must keep mono", marker)
		}
	}
	rows := extractTagBlock(t, mon, `<tbody id="mon-rows">`, "</tbody>")
	if got := monoClasses(rows); len(got) == 0 {
		t.Error("monitoring client IP must keep mono")
	} else {
		for _, class := range got {
			if !strings.Contains(class, "client-ip") {
				t.Errorf("only the client IP keeps mono in the monitoring table, got %q", class)
			}
		}
	}

	clients := mustRenderClients(t, sampleClients(i18n.LangRU))
	for _, marker := range []string{`class="quota-nums"`, `class="quota-percent"`} {
		if hasClass(t, clients, marker, "mono") {
			t.Errorf("quota number %q must not use mono", marker)
		}
	}

	// Numeric form fields are Inter with tabular figures, never mono: check
	// every rendered numeric control, not only the quota readouts.
	var sb strings.Builder
	if err := newSite(t).Render(&sb, PageSettings, i18n.LangRU, SettingsData{Base: NewBase(PageSettings, i18n.LangRU, ThemeSystem)}); err != nil {
		t.Fatal(err)
	}
	settings := sb.String()
	for name, page := range map[string]string{"clients": clients, "settings": settings} {
		numeric := 0
		for _, m := range classAttrRe.FindAllStringSubmatch(page, -1) {
			if !strings.Contains(m[1], "input-numeric") {
				continue
			}
			numeric++
			if strings.Contains(m[1], "mono") {
				t.Errorf("%s: numeric field class %q must not use mono", name, m[1])
			}
		}
		if numeric == 0 {
			t.Errorf("%s: no .input-numeric control found; the check would be vacuous", name)
		}
	}
	raw, err := fs.ReadFile(assets, "static/css/panel.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	if !strings.Contains(css, ".input-numeric { font-variant-numeric: tabular-nums; }") {
		t.Error("numeric inputs must keep tabular figures without the mono face")
	}
	monoAt := strings.Index(css, ".mono, code, kbd, samp, pre, .ip, .key, .token, .config, .fingerprint {")
	if monoAt < 0 {
		t.Fatal("mono selector rule missing")
	}
	monoRule := css[monoAt:]
	if end := strings.Index(monoRule, "}"); end >= 0 {
		monoRule = monoRule[:end]
	}
	if strings.Contains(monoRule, "input-numeric") {
		t.Error(".input-numeric must not join the mono selector")
	}
}

// TestServerInterfaceCardStates pins the server state card (§6.3): the state
// text follows the probe truthfully (present / confirmed absent / unknown),
// the facts sit beside it, exactly one action follows the state and an unknown
// probe offers none. Both languages.
func TestServerInterfaceCardStates(t *testing.T) {
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		t.Run(lang+"/present", func(t *testing.T) {
			html := renderServerPage(t, lang, sampleServer(lang))
			card := extractTagBlock(t, html, `id="server-interface"`, "</section>")
			mustContain(t, "server/iface-present/"+lang, card, []string{
				i18n.T(lang, "server.iface.title"),
				`<span class="status status-ok">` + i18n.T(lang, "server.iface.running") + `</span>`,
				`<dt>` + i18n.T(lang, "awg.interface") + `</dt>`,
				`<dd class="mono">awg0</dd>`,
				`<dt>` + i18n.T(lang, "awg.address") + `</dt>`,
				`<dd class="mono">10.8.1.1/24</dd>`,
				`<dt>` + i18n.T(lang, "awg.port") + `</dt>`,
				`<dd class="mono">55424</dd>`,
				`action="/server/interface/stop"`,
				`id="iface-stop-dialog"`,
				i18n.T(lang, "server.iface.stop_dialog_title"),
				i18n.T(lang, "server.iface.stop_consequence"),
			})
			if strings.Contains(card, `action="/server/interface/start"`) {
				t.Error("a present interface must not offer start")
			}
			if strings.Contains(card, i18n.T(lang, "server.iface.stopped")) {
				t.Error("a present interface is not reported as stopped")
			}
			if n := strings.Count(card, i18n.T(lang, "server.iface.stop_consequence")); n < 2 {
				t.Errorf("consequence rendered %d times, want the disclosure and the dialog", n)
			}
		})

		t.Run(lang+"/absent", func(t *testing.T) {
			data := sampleServer(lang)
			data.InterfaceKnown, data.InterfacePresent = true, false
			card := extractTagBlock(t, renderServerPage(t, lang, data), `id="server-interface"`, "</section>")
			mustContain(t, "server/iface-absent/"+lang, card, []string{
				`<span class="status status-absent">` + i18n.T(lang, "server.iface.stopped") + `</span>`,
				`action="/server/interface/start"`,
				i18n.T(lang, "server.iface.start"),
			})
			for _, bad := range []string{
				`action="/server/interface/stop"`,
				`id="iface-stop-dialog"`,
				i18n.T(lang, "server.iface.running"),
			} {
				if strings.Contains(card, bad) {
					t.Errorf("confirmed absence must not render %q", bad)
				}
			}
		})

		t.Run(lang+"/unknown", func(t *testing.T) {
			data := sampleServer(lang)
			data.InterfaceKnown, data.InterfacePresent = false, false
			card := extractTagBlock(t, renderServerPage(t, lang, data), `id="server-interface"`, "</section>")
			mustContain(t, "server/iface-unknown/"+lang, card, []string{
				`<span class="status status-unknown">` + i18n.T(lang, "server.iface.unknown") + `</span>`,
				i18n.T(lang, "server.iface.unknown_hint"),
			})
			for _, bad := range []string{
				`action="/server/interface/`,
				i18n.T(lang, "server.iface.running"),
				i18n.T(lang, "server.iface.stopped"),
			} {
				if strings.Contains(card, bad) {
					t.Errorf("unknown probe must not render %q", bad)
				}
			}
		})

		t.Run(lang+"/facts-when-known", func(t *testing.T) {
			data := sampleServer(lang)
			data.Interface.Address, data.Interface.Port = "", ""
			card := extractTagBlock(t, renderServerPage(t, lang, data), `id="server-interface"`, "</section>")
			if strings.Contains(card, i18n.T(lang, "awg.address")) ||
				strings.Contains(card, i18n.T(lang, "awg.port")) {
				t.Error("unknown address/port facts must not be rendered")
			}
			if !strings.Contains(card, `<dd class="mono">awg0</dd>`) {
				t.Error("the interface name is always known")
			}
		})

		t.Run(lang+"/no-js", func(t *testing.T) {
			card := extractTagBlock(t, renderServerPage(t, lang, sampleServer(lang)), `id="server-interface"`, "</section>")
			// Без JS: раскрытие с тем же видимым последствием и именованной
			// отправкой в общую форму; диалог — усиление, не единственный путь.
			mustContain(t, "server/iface-no-js/"+lang, card, []string{
				`<details class="iface-disclosure disclosure" id="iface-stop-disclosure">`,
				i18n.T(lang, "server.iface.stop_consequence"),
				`<form id="iface-stop-form" method="post" action="/server/interface/stop"`,
				`<noscript><button class="btn btn-sm btn-destructive" type="submit" form="iface-stop-form">` +
					i18n.T(lang, "server.iface.stop_confirm") + `</button></noscript>`,
			})
		})
	}
}
