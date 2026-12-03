package panel

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/i18n"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/traffic"
)

// TestTrafficValidationCodesCataloged — связка «код ошибки поля ↔ ключ
// каталога» в ОБОИХ языках (паттерн §12.4 internal/server).
func TestTrafficValidationCodesCataloged(t *testing.T) {
	for _, code := range traffic.AllValidationCodes {
		for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
			if !i18n.Has(lang, code) {
				t.Errorf("validation code %q missing in catalog %q", code, lang)
			}
		}
	}
}

// TestClientLimitsAndQuotaRoutes — контракт §13.4: POST-только, requireAuth,
// три класса ошибок §11.2, echo-формы изолированы по строке (модель), 404 для
// неизвестного id; успех меняет store и пишет limits_changed.
func TestClientLimitsAndQuotaRoutes(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	id, _ := e.createClient(t, sess, url.Values{"name": {"alice"}})

	// requireAuth: аноним получает редирект на логин, ничего не меняется.
	rec := e.do("POST", "/clients/"+id+"/limits", url.Values{"down_mbps": {"5"}})
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Fatalf("anon limits POST = %d loc %q, want 303 /login", rec.Code, rec.Header().Get("Location"))
	}
	if _, ok, _ := e.st.GetLimits(id); ok {
		t.Fatal("anonymous request must not write limits")
	}

	// Успех: 303 → /clients, store обновлён, flash.saved, событие limits_changed.
	rec = e.do("POST", "/clients/"+id+"/limits",
		url.Values{"down_mbps": {"5"}, "up_mbps": {"3"}}, sess)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/clients" {
		t.Fatalf("limits POST = %d loc %q, want 303 /clients", rec.Code, rec.Header().Get("Location"))
	}
	lim, ok, err := e.st.GetLimits(id)
	if err != nil || !ok || lim.DownMbps != 5 || lim.UpMbps != 3 || !lim.Enabled || lim.ClassID == 0 {
		t.Fatalf("limits = %+v ok=%v err=%v", lim, ok, err)
	}
	if !strings.Contains(e.do("GET", "/clients", nil, sess).Body.String(), "Настройки сохранены") {
		t.Error("flash.saved missing after limits POST")
	}
	if !hasEvent(e, store.EventLimitsChanged) {
		t.Error("limits_changed event missing")
	}

	// Валидация: 200 (страница), store не изменился (класс (а) §11.2).
	rec = e.do("POST", "/clients/"+id+"/limits", url.Values{"down_mbps": {"abc"}}, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("invalid limits POST = %d, want 200", rec.Code)
	}
	if lim2, _, _ := e.st.GetLimits(id); lim2.DownMbps != 5 {
		t.Errorf("invalid input mutated store: %+v", lim2)
	}

	// Неизвестный id → 404.
	if rec = e.do("POST", "/clients/ffffffffffffffff/limits",
		url.Values{"down_mbps": {"1"}}, sess); rec.Code != http.StatusNotFound {
		t.Errorf("unknown id = %d, want 404", rec.Code)
	}

	// Квота: 1 GB = 10^9, период daily.
	rec = e.do("POST", "/clients/"+id+"/quota",
		url.Values{"quota_gb": {"1"}, "period": {"daily"}}, sess)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("quota POST = %d, want 303", rec.Code)
	}
	q, ok, err := e.st.GetQuota(id)
	if err != nil || !ok || q.LimitBytes != 1_000_000_000 || q.Period != store.QuotaPeriodDaily {
		t.Fatalf("quota = %+v ok=%v err=%v", q, ok, err)
	}

	// Неверный период: 200, квота не изменилась.
	rec = e.do("POST", "/clients/"+id+"/quota",
		url.Values{"quota_gb": {"5"}, "period": {"weekly"}}, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("invalid period = %d, want 200", rec.Code)
	}
	if q2, _, _ := e.st.GetQuota(id); q2.LimitBytes != 1_000_000_000 {
		t.Errorf("invalid period mutated quota: %+v", q2)
	}

	// Ручное восстановление: клиент уже выключен квотой → возврат доступа.
	if err := e.svc.SetEnabled(context.Background(), id, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if err := e.st.PutQuota(store.Quota{ClientID: id, LimitBytes: 1_000_000_000,
		Period: store.QuotaPeriodDaily, PeriodStart: time.Now(),
		UsedRX: 1_500_000_000, AutoDisabled: true}); err != nil {
		t.Fatalf("seed quota: %v", err)
	}
	rec = e.do("POST", "/clients/"+id+"/quota/restore", nil, sess)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("restore POST = %d, want 303", rec.Code)
	}
	c, _, _ := e.st.GetClient(id)
	q3, _, _ := e.st.GetQuota(id)
	if !c.Enabled || q3.AutoDisabled || q3.UsedRX != 1_500_000_000 {
		t.Fatalf("after restore: enabled=%v quota=%+v (счётчики обязаны остаться)", c.Enabled, q3)
	}
	if !hasEvent(e, store.EventClientRestored) {
		t.Error("client_restored event missing")
	}
}

// TestMonitoringRoutes — контракт §14.2: страница и JSON только читают,
// requireAuth, JSON-форма фиксирована (polling).
func TestMonitoringRoutes(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)

	for _, path := range []string{"/monitoring", "/monitoring/fragment", "/monitoring/data"} {
		rec := e.do("GET", path, nil)
		if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
			t.Errorf("anon GET %s = %d loc %q, want 303 /login", path, rec.Code, rec.Header().Get("Location"))
		}
	}

	rec := e.do("GET", "/monitoring", nil, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /monitoring = %d, want 200", rec.Code)
	}
	body := e.do("GET", "/monitoring/data", nil, sess)
	if body.Code != http.StatusOK {
		t.Fatalf("GET /monitoring/data = %d, want 200", body.Code)
	}
	if ct := body.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content-type = %q, want json", ct)
	}
	fragment := e.do("GET", "/monitoring/fragment", nil, sess)
	if fragment.Code != http.StatusOK {
		t.Fatalf("GET /monitoring/fragment = %d, want 200", fragment.Code)
	}
	if ct := fragment.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("fragment content-type = %q, want html", ct)
	}
	if fragment.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("fragment Cache-Control = %q, want no-store", fragment.Header().Get("Cache-Control"))
	}
	if !strings.Contains(fragment.Body.String(), `id="mon-poll-state"`) {
		t.Error("monitoring fragment is missing its poll-state marker")
	}
	rawJSON, err := io.ReadAll(body.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var payload monitoringResponse
	if err := json.Unmarshal(rawJSON, &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.HistoryIntervalSec <= 0 {
		t.Errorf("history_interval_seconds = %d, want > 0", payload.HistoryIntervalSec)
	}
	if payload.OnlineThresholdSec != 180 {
		t.Errorf("online_threshold_seconds = %d, want default 180", payload.OnlineThresholdSec)
	}
	if payload.GeneratedAt == "" {
		t.Error("generated_at missing")
	}
	var shape map[string]json.RawMessage
	if err := json.Unmarshal(rawJSON, &shape); err != nil {
		t.Fatalf("decode shape: %v", err)
	}
	var iface map[string]json.RawMessage
	if err := json.Unmarshal(shape["interface"], &iface); err != nil {
		t.Fatalf("decode interface: %v", err)
	}
	if _, ok := iface["peers"]; !ok {
		t.Error("interface.peers missing from monitoring JSON")
	}
	if _, ok := iface["known"]; ok {
		t.Error("probe-known state must stay out of the legacy Monitoring JSON")
	}
	var totals map[string]json.RawMessage
	if err := json.Unmarshal(shape["totals"], &totals); err != nil {
		t.Fatalf("decode totals: %v", err)
	}
	if _, ok := totals["rate_available"]; ok {
		t.Error("internal rate availability must not change the Monitoring JSON shape")
	}
	for _, field := range []string{"rx_bps", "tx_bps", "counters_ok"} {
		if _, ok := totals[field]; !ok {
			t.Errorf("legacy totals field %q missing", field)
		}
	}
}

// TestSettingsMonitoringRoute — контракт §14.3: батч настроек одной записью,
// диапазоны, requireAuth; невалидное значение не пишется.
func TestSettingsMonitoringRoute(t *testing.T) {
	e := newEnv(t)
	sess := e.completeSetup(testUser, testPass)

	valid := url.Values{
		"online_threshold_seconds": {"300"},
		"metrics_retention_hours":  {"48"},
		"metrics_max_points":       {"1000"},
		"events_retention_hours":   {"24"},
		"events_max_items":         {"500"},
	}
	if rec := e.do("POST", "/settings/monitoring", valid, sess); rec.Code != http.StatusSeeOther {
		t.Fatalf("valid settings POST = %d, want 303", rec.Code)
	}
	want := map[string]string{
		clients.OnlineThresholdSetting: "300",
		store.KeyMetricsRetentionHours: "48",
		store.KeyMetricsMaxPoints:      "1000",
		store.KeyEventsRetentionHours:  "24",
		store.KeyEventsMaxItems:        "500",
	}
	for key, value := range want {
		if got, ok, err := e.st.GetSetting(key); err != nil || !ok || got != value {
			t.Errorf("setting %s = %q ok=%v err=%v, want %q", key, got, ok, err, value)
		}
	}

	// Вне диапазона / пусто → 200, запись не происходит.
	bad := url.Values{
		"online_threshold_seconds": {"300"},
		"metrics_retention_hours":  {"0"},
		"metrics_max_points":       {"1000"},
		"events_retention_hours":   {"24"},
		"events_max_items":         {"500"},
	}
	if rec := e.do("POST", "/settings/monitoring", bad, sess); rec.Code != http.StatusOK {
		t.Fatalf("out-of-range settings POST = %d, want 200", rec.Code)
	}
	if got, _, _ := e.st.GetSetting(store.KeyMetricsRetentionHours); got != "48" {
		t.Errorf("invalid value overwrote setting: %q", got)
	}
	empty := url.Values{
		"online_threshold_seconds": {""},
		"metrics_retention_hours":  {"48"},
		"metrics_max_points":       {"1000"},
		"events_retention_hours":   {"24"},
		"events_max_items":         {"500"},
	}
	if rec := e.do("POST", "/settings/monitoring", empty, sess); rec.Code != http.StatusOK {
		t.Fatalf("empty field POST = %d, want 200", rec.Code)
	}

	// requireAuth.
	if rec := e.do("POST", "/settings/monitoring", valid); rec.Code != http.StatusSeeOther ||
		!strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("anon settings POST = %d loc %q", rec.Code, rec.Header().Get("Location"))
	}
}

func hasEvent(e *env, typ string) bool {
	events, err := e.st.ListEvents(0)
	if err != nil {
		return false
	}
	for _, ev := range events {
		if ev.Type == typ {
			return true
		}
	}
	return false
}
