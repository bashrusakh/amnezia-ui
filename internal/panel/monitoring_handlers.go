package panel

import (
	"bytes"
	"context"
	"net/http"
	"strconv"
	"time"

	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/i18n"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/traffic"
	"amnezia-ui/internal/web"
)

// HTTP-слой мониторинга и настроек очистки (ТЗ §10, контракт §14).
// GET только читает (ТЗ §7.3), всё за requireAuth.

// handleMonitoring — GET /monitoring: страница §10 (HTML-шаблон — зона 5.2).
func (a *App) handleMonitoring(w http.ResponseWriter, r *http.Request) {
	data, err := a.monitoringData(r, true)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	if err := a.site.RenderPage(w, http.StatusOK, web.PageMonitoring, a.lang(r), data); err != nil {
		a.internalError(w, r, err)
	}
}

// handleMonitoringFragment — GET /monitoring/fragment: компактный HTML для
// обновления текущих фактов Monitoring; JSON polling endpoint остается отдельным.
func (a *App) handleMonitoringFragment(w http.ResponseWriter, r *http.Request) {
	data, err := a.monitoringData(r, false)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	var body bytes.Buffer
	if err := a.site.RenderFragment(&body, "monitoring-status", a.lang(r), data); err != nil {
		a.internalError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body.Bytes())
}

// monitoringData — данные страницы из снимка домена (свежий опрос + скорости
// последнего тика + история).
func (a *App) monitoringData(r *http.Request, includeBase bool) (web.MonitoringData, error) {
	ctx, cancel := context.WithTimeout(r.Context(), probeBudget)
	defer cancel()
	snap, err := a.traffic.Snapshot(ctx)
	if err != nil {
		return web.MonitoringData{}, err
	}

	rows := make([]web.MonitorRow, 0, len(snap.Clients))
	for _, c := range snap.Clients {
		rows = append(rows, web.MonitorRow{
			ID: c.ID, Name: c.Name, VPNIP: c.VPNIP,
			Enabled: c.Enabled, PeerPresent: c.PeerPresent, Online: c.Online,
			HandshakeOK: c.HandshakeOK, LastHandshake: c.LastHandshake,
			UploadBytes: c.UploadBytes, DownloadBytes: c.DownloadBytes,
			UploadBps: c.UploadBps, DownloadBps: c.DownloadBps,
			RuntimeUploadBps: c.RuntimeUploadBps, RuntimeDownloadBps: c.RuntimeDownloadBps,
			CountersOK: c.CountersOK, RateAvailable: c.RateAvailable,
		})
	}
	history := make([]web.MetricPoint, 0, len(snap.History))
	for _, m := range snap.History {
		history = append(history, web.MetricPoint{Ts: m.Ts, RxBps: m.RxBps, TxBps: m.TxBps})
	}

	data := web.MonitoringData{
		RuntimeOK:       snap.RuntimeOK,
		Interface:       web.MonitorInterface{Known: snap.Interface.Known, Present: snap.Interface.Present, Name: snap.Interface.Name, ListenPort: snap.Interface.ListenPort, Peers: snap.Interface.Peers},
		Server:          a.trafficStats(snap.Totals),
		Clients:         rows,
		History:         history,
		HistoryInterval: snap.HistoryInterval,
		OnlineThreshold: snap.OnlineThreshold,
		GeneratedAt:     snap.GeneratedAt,
	}
	if includeBase {
		data.Base = a.baseFor(r, web.PageMonitoring)
	}
	return data, nil
}

// trafficStats — сводка счётчиков/скоростей сервера в модель страницы
// (CountersOK = свежесть опроса: без неё нули не утверждают факту, §3.4).
func (a *App) trafficStats(r traffic.Rates) web.TrafficStats {
	return web.TrafficStats{
		RXBytes: r.RXBytes, TXBytes: r.TXBytes,
		RxBps: r.RxBps, TxBps: r.TxBps,
		CountersOK:    r.OK,
		TotalsKnown:   r.TotalsKnown,
		RateAvailable: r.RateAvailable,
		RateAt:        r.RateAt,
		At:            r.At,
	}
}

// ---------- JSON для polling (GET /monitoring/data) ----------

// monitoringResponse — контракт §14.3: тот же набор фактов, что и страница;
// направления клиентов названы честно (upload = rx сервера), суммы сервера —
// rx/tx интерфейса.
type monitoringResponse struct {
	GeneratedAt        string           `json:"generated_at"`
	RuntimeOK          bool             `json:"runtime_ok"`
	Interface          ifaceResponse    `json:"interface"`
	Totals             totalsResponse   `json:"totals"`
	Clients            []clientResponse `json:"clients"`
	History            []metricResponse `json:"history"`
	HistoryIntervalSec int              `json:"history_interval_seconds"`
	OnlineThresholdSec int              `json:"online_threshold_seconds"`
}

type ifaceResponse struct {
	Present    bool   `json:"present"`
	Name       string `json:"name"`
	ListenPort string `json:"listen_port"`
	Peers      int    `json:"peers"`
}

type totalsResponse struct {
	CountersOK bool   `json:"counters_ok"`
	RXBytes    uint64 `json:"rx_bytes"`
	TXBytes    uint64 `json:"tx_bytes"`
	RxBps      uint64 `json:"rx_bps"`
	TxBps      uint64 `json:"tx_bps"`
}

type clientResponse struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	VPNIP            string `json:"vpn_ip"`
	Enabled          bool   `json:"enabled"`
	PeerPresent      bool   `json:"peer_present"`
	Online           bool   `json:"online"`
	HandshakeOK      bool   `json:"handshake_ok"`
	LastHandshakeSec int64  `json:"last_handshake_seconds"`
	UploadBytes      uint64 `json:"upload_bytes"`
	DownloadBytes    uint64 `json:"download_bytes"`
	UploadBps        uint64 `json:"upload_bps"`
	DownloadBps      uint64 `json:"download_bps"`
	CountersOK       bool   `json:"counters_ok"`
}

type metricResponse struct {
	Ts    string `json:"ts"`
	RxBps uint64 `json:"rx_bps"`
	TxBps uint64 `json:"tx_bps"`
}

// handleMonitoringData — GET /monitoring/data: read-only JSON для polling
// страницы Monitoring (без шаблона — не зависит от наличия HTMX-фрагмента).
func (a *App) handleMonitoringData(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), probeBudget)
	defer cancel()
	snap, err := a.traffic.Snapshot(ctx)
	if err != nil {
		a.internalError(w, r, err)
		return
	}

	out := monitoringResponse{
		GeneratedAt:        snap.GeneratedAt.Format(time.RFC3339),
		RuntimeOK:          snap.RuntimeOK,
		Interface:          ifaceResponse{Present: snap.Interface.Present, Name: snap.Interface.Name, ListenPort: snap.Interface.ListenPort, Peers: snap.Interface.Peers},
		Totals:             totalsResponse{CountersOK: snap.Totals.OK, RXBytes: snap.Totals.RXBytes, TXBytes: snap.Totals.TXBytes, RxBps: snap.Totals.RxBps, TxBps: snap.Totals.TxBps},
		HistoryIntervalSec: int(snap.HistoryInterval / time.Second),
		OnlineThresholdSec: int(snap.OnlineThreshold / time.Second),
	}
	for _, c := range snap.Clients {
		out.Clients = append(out.Clients, clientResponse{
			ID: c.ID, Name: c.Name, VPNIP: c.VPNIP,
			Enabled: c.Enabled, PeerPresent: c.PeerPresent, Online: c.Online,
			HandshakeOK:      c.HandshakeOK,
			LastHandshakeSec: int64(c.LastHandshake / time.Second),
			UploadBytes:      c.UploadBytes,
			DownloadBytes:    c.DownloadBytes,
			UploadBps:        c.UploadBps,
			DownloadBps:      c.DownloadBps,
			CountersOK:       c.CountersOK,
		})
	}
	for _, m := range snap.History {
		out.History = append(out.History, metricResponse{Ts: m.Ts.Format(time.RFC3339), RxBps: m.RxBps, TxBps: m.TxBps})
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := writeJSON(w, out); err != nil {
		a.log.Error("monitoring data write failed",
			"component", "panel", "operation", "monitoring_data", "result", "error",
			"error", err.Error())
	}
}

// ---------- настройки порога и политики очистки (§10) ----------

// settingRule — диапазон настройки мониторинга: дефолты берутся из того же
// источника, что и store-применение (нет второго владения значениями).
type settingRule struct {
	key   string
	field string
	min   int
	max   int
	def   int
}

func monitoringRules() []settingRule {
	return []settingRule{
		{key: clients.OnlineThresholdSetting, field: "online_threshold_seconds",
			min: 5, max: 86400, def: int(clients.DefaultOnlineThreshold / time.Second)},
		{key: store.KeyMetricsRetentionHours, field: "metrics_retention_hours",
			min: 1, max: 2160, def: int(store.MetricsRetention / time.Hour)},
		{key: store.KeyMetricsMaxPoints, field: "metrics_max_points",
			min: 60, max: 500000, def: store.MaxMetrics},
		{key: store.KeyEventsRetentionHours, field: "events_retention_hours",
			min: 1, max: 8760, def: int(store.EventRetention / time.Hour)},
		{key: store.KeyEventsMaxItems, field: "events_max_items",
			min: 100, max: 200000, def: store.MaxEvents},
	}
}

// monitoringFormValues — действующие значения формы (настройка → дефолт).
func (a *App) monitoringFormValues() web.SettingsMonitoringForm {
	f := web.SettingsMonitoringForm{}
	for _, rule := range monitoringRules() {
		v := strconv.Itoa(rule.def)
		if raw, ok, err := a.st.GetSetting(rule.key); err == nil && ok {
			if n, perr := strconv.Atoi(raw); perr == nil && n >= rule.min && n <= rule.max {
				v = raw
			}
		}
		setMonitoringField(&f, rule.field, v)
	}
	return f
}

// setMonitoringField — запись значения в поле формы по имени (избегаем
// отражения: форма фиксированная, пять полей).
func setMonitoringField(f *web.SettingsMonitoringForm, field, value string) {
	switch field {
	case "online_threshold_seconds":
		f.OnlineThresholdSeconds = value
	case "metrics_retention_hours":
		f.MetricsRetentionHours = value
	case "metrics_max_points":
		f.MetricsMaxPoints = value
	case "events_retention_hours":
		f.EventsRetentionHours = value
	case "events_max_items":
		f.EventsMaxItems = value
	}
}

// monitoringFieldOf — чтение значения формы по имени поля.
func monitoringFieldOf(f web.SettingsMonitoringForm, field string) string {
	switch field {
	case "online_threshold_seconds":
		return f.OnlineThresholdSeconds
	case "metrics_retention_hours":
		return f.MetricsRetentionHours
	case "metrics_max_points":
		return f.MetricsMaxPoints
	case "events_retention_hours":
		return f.EventsRetentionHours
	default:
		return f.EventsMaxItems
	}
}

// validateMonitoringForm — целые в диапазонах; пусто → err.required, выход за
// диапазон/не число → err.form (ключи уже есть в каталогах).
func validateMonitoringForm(lang string, in web.SettingsMonitoringForm) (map[string]string, map[string]string) {
	errs := map[string]string{}
	values := map[string]string{}
	t := func(key string) string { return i18n.T(lang, key) }
	for _, rule := range monitoringRules() {
		raw := monitoringFieldOf(in, rule.field)
		if raw == "" {
			errs[rule.field] = t("err.required")
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < rule.min || n > rule.max {
			errs[rule.field] = t("err.form")
			continue
		}
		values[rule.key] = strconv.Itoa(n)
	}
	return errs, values
}

// handleSettingsMonitoring — POST /settings/monitoring: батч настроек одной
// транзакцией (A7); успех — 303 + flash.saved, ошибки — 200 с формой (echo).
func (a *App) handleSettingsMonitoring(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	_ = r.ParseForm()
	in := web.SettingsMonitoringForm{
		OnlineThresholdSeconds: r.PostForm.Get("online_threshold_seconds"),
		MetricsRetentionHours:  r.PostForm.Get("metrics_retention_hours"),
		MetricsMaxPoints:       r.PostForm.Get("metrics_max_points"),
		EventsRetentionHours:   r.PostForm.Get("events_retention_hours"),
		EventsMaxItems:         r.PostForm.Get("events_max_items"),
	}
	errs, values := validateMonitoringForm(lang, in)
	if len(errs) > 0 {
		in.Errors = errs
		a.renderSettings(w, r, nil, web.RestoreForm{}, in)
		return
	}
	if err := a.st.PutSettings(values); err != nil {
		a.internalError(w, r, err)
		return
	}
	a.setFlash(r, "success", tText(lang, "flash.saved"))
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}
