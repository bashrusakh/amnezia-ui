package panel

import (
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"net/http"
	"strconv"
	"time"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/i18n"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/web"
)

// Маршруты backup/restore (контракт §15).
const (
	pathBackup  = "/settings/backup"  // GET — скачивание ZIP (только чтение)
	pathRestore = "/settings/restore" // POST — восстановление (деструктивное)
)

// handleRoot — контракт §3: 303 → /dashboard (авторизация уже проверена).
func (a *App) handleRoot(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}

// handleDashboard — реальные факты: проба awg (present/listen_port/peers),
// версия AWG, uptime процесса, счётчики клиентов и события из store.
func (a *App) handleDashboard(w http.ResponseWriter, r *http.Request) {
	data, err := a.dashboardData(r)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	if err := a.site.RenderPage(w, http.StatusOK, web.PageDashboard, a.lang(r), data); err != nil {
		a.internalError(w, r, err)
	}
}

// handleDashboardStatus — HTMX-фрагмент (GET только читает, ТЗ §7.3).
func (a *App) handleDashboardStatus(w http.ResponseWriter, r *http.Request) {
	data, err := a.dashboardData(r)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	if err := a.site.RenderFragment(w, "dashboard-status", a.lang(r), data); err != nil {
		a.internalError(w, r, err)
	}
}

// dashboardData собирает данные фрагмента и страницы. Скорость/RX/TX берутся
// из снимка последнего тика учёта (Этап 5: CountersOK=false до первого
// успешного опроса — §3.4); события переводятся по ev.Type через каталог
// i18n (eventMessage; ТЗ §9.3/критерий 15, контракт §7).
func (a *App) dashboardData(r *http.Request) (web.DashboardData, error) {
	ctx, cancel := context.WithTimeout(r.Context(), probeBudget)
	defer cancel()

	st := a.traffic.InterfaceStatus(ctx)

	clients, err := a.traffic.ClientStatus(ctx)
	if err != nil {
		return web.DashboardData{}, err
	}
	counts := web.ClientCounts{Total: len(clients.Rows), RuntimeOK: clients.RuntimeOK}
	for _, row := range clients.Rows {
		if row.Client.Enabled {
			counts.Active++
		}
		if row.Online {
			counts.Online++
		}
	}

	events, err := a.st.ListEvents(10)
	if err != nil {
		return web.DashboardData{}, err
	}
	items := make([]web.EventItem, 0, len(events))
	lang := a.lang(r)
	knownClients := make(map[string]bool, len(clients.Rows))
	for _, row := range clients.Rows {
		knownClients[row.Client.ID] = true
	}
	// Одинаковые по всем полям события (один UnixNano + тип + клиент + Detail)
	// теоретически возможны: bbolt различает их sequence-суффиксом ключа, но
	// Event его не несёт. Суффикс -N сохраняет уникальность HTML id; такие
	// записи неразличимы и по смыслу, поэтому стабильность фокуса между ними
	// не гарантируется сильнее, чем их собственная идентичность.
	idCount := make(map[string]int, len(events))
	for _, ev := range events {
		base := eventAnchorID(ev)
		id := base
		if n := idCount[base]; n > 0 {
			id = base + "-" + strconv.Itoa(n)
		}
		idCount[base]++
		item := web.EventItem{
			ID:       id,
			Ts:       ev.Ts,
			Severity: ev.Severity,
			Message:  eventMessage(lang, ev),
		}
		if ev.Severity == store.SeverityWarning || ev.Severity == store.SeverityError {
			if ev.ClientID != "" && knownClients[ev.ClientID] {
				item.ActionHref = "/clients#manage-" + ev.ClientID
				item.ActionLabel = tText(lang, "clients.manage")
			} else {
				switch ev.Type {
				case store.EventServerApplyFailed, store.EventConfigApplyFailed, store.EventPeerRuntimeDrift, store.EventPeerNotApplied:
					item.ActionHref = "/server"
					item.ActionLabel = tText(lang, "nav.server")
				case store.EventBackupApplyFailed:
					item.ActionHref = "/settings#settings-restore-form"
					item.ActionLabel = tText(lang, "nav.settings")
				case store.EventHPKRegenerated, store.EventHPKRegeneratedCountUnknown:
					item.ActionHref = "/server#hpk-section"
					item.ActionLabel = tText(lang, "nav.server")
				}
			}
		}
		items = append(items, item)
	}

	// Действующий endpoint: настройка store, иначе SERVER_ENDPOINT процесса
	// (server.View без awg0.conf endpoint не резолвит).
	endpoint, ok, err := a.st.GetSetting(store.KeyServerEndpoint)
	if err != nil {
		return web.DashboardData{}, err
	}
	if !ok {
		endpoint = a.cfg.ServerEndpoint
	}

	server := web.ServerState{
		InterfaceUp:    st.Present,
		InterfaceKnown: st.Known,
		Version:        a.awgVersion,
		Uptime:         time.Since(a.startedAt),
		Endpoint:       endpoint,
		Port:           st.ListenPort,
	}
	if st.Present {
		server.Interface = awg.DefaultInterface
	}

	// Трафик/скорость — снимок последнего тика учёта (Этап 5, §9.1): без
	// успешного опроса CountersOK=false и нули не выдаются за факту (§3.4).
	rates := a.traffic.Rates()
	if !clients.RuntimeOK {
		rates.RateAvailable = false
	}
	trafficView := a.trafficStats(rates)
	interval := a.traffic.Interval()
	slots := trafficHistorySlots(interval)
	// История сети — необязательное обогащение: её сбой не делает весь
	// Dashboard недоступным. Текущие факты и флаги остаются честными, история
	// отсутствует (recent=nil), а не подменяется выдуманными значениями.
	recent, err := a.traffic.RecentHistory(slots)
	if err != nil {
		a.log.Warn("dashboard network history unavailable",
			"component", "panel", "operation", "dashboard", "result", "degraded",
			"error", err.Error())
		recent = nil
	}

	return web.DashboardData{
		Base:    a.baseFor(r, web.PageDashboard),
		Server:  server,
		Traffic: trafficView,
		Network: networkStatsFrom(trafficView, recent, slots),
		Clients: counts,
		Events:  items,
		System:  a.systemStats(),
	}, nil
}

// eventAnchorID — стабильная HTML-идентичность события журнала, выведенная
// только из его собственных полей (время, тип, важность, клиент, Detail), но не
// из позиции в списке. FNV-1a даёт короткий детерминированный id из [0-9a-f],
// пригодный для id без экранирования; вставка/удаление/перестановка соседних
// событий не меняет id оставшихся. Клиентскую часть шаблон использует как
// id действия: <ID>-action.
func eventAnchorID(ev store.Event) string {
	key := strconv.FormatInt(ev.Ts.UnixNano(), 10) + "\x00" + ev.Type + "\x00" +
		ev.Severity + "\x00" + ev.ClientID + "\x00" + ev.Detail
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	return "event-" + strconv.FormatUint(h.Sum64(), 16)
}

// handleSettings — версии панели/AWG + формы (ошибки приходят из POST);
// форма настроек мониторинга предзаполняется действующими значениями (§10).
func (a *App) handleSettings(w http.ResponseWriter, r *http.Request) {
	a.renderSettings(w, r, nil, web.RestoreForm{}, a.monitoringFormValues())
}

// renderSettings — страница /settings: errs — карта ошибок формы смены пароля
// (существующая форма §5), restore — форма восстановления из бэкапа (своя
// карта Errors, контракт §15), mon — состояние формы настроек мониторинга
// (своя карта ошибок, контракт §14). BackupInfo.DownloadPath заполняется
// всегда — ссылка скачивания видна и без ошибок.
func (a *App) renderSettings(w http.ResponseWriter, r *http.Request, errs map[string]string, restore web.RestoreForm, mon web.SettingsMonitoringForm) {
	meta, err := a.st.Meta()
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	data := web.SettingsData{
		Base:         a.baseFor(r, web.PageSettings),
		PanelVersion: meta.PanelVersion,
		AWGVersion:   a.awgVersion,
		Errors:       errs,
		Monitoring:   mon,
		Backup: web.BackupInfo{
			DownloadPath: pathBackup,
			Restore:      restore,
		},
	}
	if err := a.site.RenderPage(w, http.StatusOK, web.PageSettings, a.lang(r), data); err != nil {
		a.internalError(w, r, err)
	}
}

// handleTheme — POST /settings/theme: валидация значения, cookie (не HttpOnly,
// Secure по схеме), 303 → /settings (контракт §3).
func (a *App) handleTheme(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	_ = r.ParseForm()
	value := r.PostForm.Get("theme")
	switch value {
	case web.ThemeLight, web.ThemeDark, web.ThemeSystem:
		a.setPrefCookie(w, r, CookieTheme, value, false)
	default:
		a.setFlash(r, "error", tText(lang, "flash.error"))
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

// handleLang — POST /settings/lang: cookie языка + 303 → /settings.
func (a *App) handleLang(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	_ = r.ParseForm()
	value := r.PostForm.Get("lang")
	switch value {
	case "ru", "en":
		a.setPrefCookie(w, r, CookieLang, value, true)
	default:
		a.setFlash(r, "error", tText(lang, "flash.error"))
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

// statusJSON — статусный endpoint Этапа 1 (поведение сохраняется: JSON без
// авторизации; только состояние/порт/количество peer, без ключей).
func (a *App) statusJSON(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), probeBudget)
	defer cancel()

	st := awg.Probe(ctx, awg.DefaultInterface, a.log)
	w.Header().Set("Content-Type", "application/json")
	if err := writeJSON(w, st); err != nil {
		a.log.Error("status response write failed",
			"component", "panel", "operation", "status", "result", "error",
			"error", err.Error())
		return
	}
	a.log.Debug("status request served",
		"component", "panel", "operation", "status", "result", "ok",
		"present", st.Present, "peers", st.Peers)
}

// adminRecord — admin из store с обработкой "нет записи" (за gate такого не
// бывает: bootstrapped означает наличие admin).
func (a *App) adminRecord(r *http.Request) (store.Admin, error) {
	admin, found, err := a.st.GetAdmin()
	if err != nil {
		return store.Admin{}, err
	}
	if !found {
		return store.Admin{}, errAdminMissing
	}
	return admin, nil
}

// probeBudget — предел одной серии проб AWG на запрос (ip/awg/awg --version).
const probeBudget = 3 * time.Second

// tText — перевод строки каталога (ускоряющий вызов i18n.T).
func tText(lang, key string, args ...any) string { return i18n.T(lang, key, args...) }

// eventMessage — перевод события по стабильному Type через каталог (контракт
// §7: Message переводит вызывающая сторона через i18n.T). Detail содержит
// только нейтральные параметры события и подставляется в шаблон ключа
// event.<type>. Особый случай: config_apply_failed может нести нейтральный
// маркер класса причины (clients.SplitApplyDetail) — класс называется ключом
// event.<type>_<cause>, в слот %s идёт имя операции; записи без маркера
// рендерятся как раньше.
func eventMessage(lang string, ev store.Event) string {
	if ev.Type == store.EventConfigApplyFailed {
		if op, cause := clients.SplitApplyDetail(ev.Detail); cause != "" {
			if key := "event." + ev.Type + "_" + cause; i18n.Has(lang, key) {
				return tText(lang, key, op)
			}
			return tText(lang, "event."+ev.Type, op)
		}
	}
	return tText(lang, "event."+ev.Type, ev.Detail)
}

func writeJSON(w http.ResponseWriter, v any) error { return json.NewEncoder(w).Encode(v) }

var errAdminMissing = errors.New("panel: admin record missing")
