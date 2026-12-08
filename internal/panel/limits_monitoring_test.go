package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/awg/awgtest"
	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/i18n"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/traffic"
)

type firstStatusBarrier struct {
	base          awg.Runner
	mu            sync.Mutex
	armed         bool
	held          bool
	transferCalls int
	lateTransfer  string
	started       chan struct{}
	release       chan struct{}
}

func (r *firstStatusBarrier) arm() {
	r.mu.Lock()
	r.armed = true
	r.mu.Unlock()
}

func (r *firstStatusBarrier) Output(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
	if name == "awg" && len(args) == 2 && args[0] == "show" && args[1] == "all" {
		r.mu.Lock()
		block := r.armed && !r.held
		if block {
			r.held = true
		}
		r.mu.Unlock()
		if block {
			close(r.started)
			select {
			case <-r.release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	if name == "awg" && len(args) == 3 && args[0] == "show" && args[2] == "transfer" {
		r.mu.Lock()
		if r.armed {
			r.transferCalls++
		}
		call, late := r.transferCalls, r.lateTransfer
		r.mu.Unlock()
		if call == 2 && late != "" {
			return []byte(late), nil
		}
	}
	return r.base.Output(ctx, stdin, name, args...)
}

func TestMonitoringHandlerProbeOverlapKeepsTickAccountingAndLegacyJSON(t *testing.T) {
	barrier := &firstStatusBarrier{started: make(chan struct{}), release: make(chan struct{})}
	e := newEnvWithRunner(t, nil, func(base awg.Runner) awg.Runner {
		barrier.base = base
		return barrier
	}, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	idA, _ := e.createClient(t, sess, url.Values{"name": {"unaffected-zero"}})
	idB, _ := e.createClient(t, sess, url.Values{"name": {"overlapped-peer"}})
	clientA, found, err := e.st.GetClient(idA)
	if err != nil || !found {
		t.Fatalf("client A lookup found=%v err=%v", found, err)
	}
	clientB, found, err := e.st.GetClient(idB)
	if err != nil || !found {
		t.Fatalf("client B lookup found=%v err=%v", found, err)
	}
	if err := e.st.PutQuota(store.Quota{
		ClientID: idB, LimitBytes: 10_000_000, Period: store.QuotaPeriodNone,
		PeriodStart: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	e.fakeAWG.ShowAll = "interface: awg0\n\npeer: " + clientA.PublicKey +
		"\n  allowed ips: " + clientA.VPNIP + "/32\n\npeer: " + clientB.PublicKey +
		"\n  allowed ips: " + clientB.VPNIP + "/32\n"
	e.fakeAWG.Transfer = clientA.PublicKey + "\t0\t0\n" + clientB.PublicKey + "\t0\t0\n"
	if err := e.traffic.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.fakeAWG.Transfer = clientA.PublicKey + "\t0\t0\n" + clientB.PublicKey + "\t625000\t0\n"
	if err := e.traffic.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.traffic.Rates().RXBytes; got != 625_000 {
		t.Fatalf("tick precondition: runtime total RX=%d, want 625000; public key=%s", got, clientB.PublicKey)
	}

	readJSON := func() monitoringResponse {
		t.Helper()
		rec := e.do("GET", "/monitoring/data", nil, sess)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET monitoring data = %d: %s", rec.Code, rec.Body.String())
		}
		var got monitoringResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode monitoring data: %v", err)
		}
		return got
	}
	barrier.arm()
	blockedRequest := make(chan monitoringResponse, 1)
	go func() { blockedRequest <- readJSON() }()
	<-barrier.started

	e.fakeAWG.Transfer = clientA.PublicKey + "\t0\t0\n" + clientB.PublicKey + "\t1250000\t0\n"
	tickDone := make(chan error, 1)
	go func() { tickDone <- e.traffic.Tick(context.Background()) }()
	select {
	case err := <-tickDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		close(barrier.release)
		<-blockedRequest
		t.Fatal("scheduled accounting tick waited for an authenticated Monitoring probe")
	}

	quota, found, err := e.st.GetQuota(idB)
	if err != nil || !found || quota.UsedRX != 1_250_000 {
		t.Fatalf("tick quota while request remained blocked = %+v found=%v err=%v", quota, found, err)
	}
	barrier.mu.Lock()
	barrier.lateTransfer = clientA.PublicKey + "\t0\t0\n" + clientB.PublicKey + "\t625000\t0\n"
	barrier.mu.Unlock()
	during := readJSON()
	close(barrier.release)
	after := <-blockedRequest
	if during.Totals != after.Totals || len(during.Clients) != 2 || len(after.Clients) != 2 {
		t.Fatalf("legacy numeric JSON changed across request completion: during=%+v after=%+v", during, after)
	}
	clientRows := func(data monitoringResponse) map[string]clientResponse {
		rows := make(map[string]clientResponse, len(data.Clients))
		for _, row := range data.Clients {
			rows[row.ID] = row
		}
		return rows
	}
	duringClients, afterClients := clientRows(during), clientRows(after)
	if during.Totals.RXBytes != 1_250_000 || duringClients[idB].UploadBytes != 625_000 ||
		afterClients[idB].UploadBytes != 1_250_000 || duringClients[idA].UploadBytes != 0 ||
		afterClients[idA].UploadBytes != 0 {
		t.Fatalf("Monitoring JSON must retain tick numeric projection: totals=%+v clients=%+v",
			during.Totals, duringClients)
	}
	if duringClients[idA].UploadBps != afterClients[idA].UploadBps ||
		duringClients[idB].UploadBps != afterClients[idB].UploadBps {
		t.Fatalf("request completion changed tick-based client rates: during=%+v after=%+v",
			duringClients, afterClients)
	}
	final, err := e.traffic.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	finalByID := make(map[string]traffic.ClientMon, len(final.Clients))
	for _, row := range final.Clients {
		finalByID[row.ID] = row
	}
	if len(final.Clients) != 2 || !finalByID[idA].RateAvailable || finalByID[idA].UploadBps != 0 {
		t.Fatalf("unaffected peer's supported measured-zero rate was suppressed: %+v", final.Clients)
	}
	if finalByID[idB].RateAvailable || final.Totals.RateAvailable || final.Totals.TotalsKnown {
		t.Fatalf("out-of-order peer observation must stale totals without invalidating independent zero: %+v", final)
	}
	fragment := e.do("GET", "/monitoring/fragment", nil, sess)
	if fragment.Code != http.StatusOK ||
		!strings.Contains(fragment.Body.String(), `id="mon-rx" data-none="—" data-no-data="Нет данных">Нет данных</span>`) {
		t.Fatalf("authenticated fragment must show stale total: status=%d body=%s", fragment.Code, fragment.Body.String())
	}
	metrics, err := e.st.ListMetrics(time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(during.History) != len(metrics) {
		t.Fatalf("JSON history count=%d, stored history=%d", len(during.History), len(metrics))
	}
	for i, metric := range metrics {
		ts, err := time.Parse(time.RFC3339Nano, during.History[i].Ts)
		if err != nil || !ts.Equal(metric.Ts.Truncate(time.Second)) || during.History[i].RxBps != metric.RxBps ||
			during.History[i].TxBps != metric.TxBps {
			t.Fatalf("JSON history[%d]=%+v, stored metric=%+v parseErr=%v",
				i, during.History[i], metric, err)
		}
	}

	for _, rx := range []uint64{1_250_000, 1_875_000} {
		e.fakeAWG.Transfer = fmt.Sprintf("%s\t0\t0\n%s\t%d\t0\n", clientA.PublicKey, clientB.PublicKey, rx)
		if err := e.traffic.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := e.traffic.Snapshot(context.Background())
	supportedB := false
	if err == nil {
		for _, row := range snap.Clients {
			supportedB = supportedB || row.ID == idB && row.RateAvailable
		}
	}
	if err != nil || len(snap.Clients) != 2 || !supportedB {
		t.Fatalf("precondition: B rate must be supported before late partial response: %+v err=%v", snap.Clients, err)
	}
	barrier.mu.Lock()
	barrier.armed, barrier.held, barrier.transferCalls = true, false, 0
	barrier.started, barrier.release = make(chan struct{}), make(chan struct{})
	barrier.lateTransfer = fmt.Sprintf("%s\t0\t0\n%s\t1875000\t0\n", clientA.PublicKey, clientB.PublicKey)
	barrier.mu.Unlock()
	lateRequest := make(chan string, 1)
	go func() {
		rec := e.do("GET", "/monitoring/fragment", nil, sess)
		lateRequest <- fmt.Sprintf("%d\n%s", rec.Code, rec.Body.String())
	}()
	<-barrier.started
	e.fakeAWG.Transfer = fmt.Sprintf("%s\t0\t0\n%s\t2500000\t0\n", clientA.PublicKey, clientB.PublicKey)
	if err := e.traffic.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	barrier.mu.Lock()
	barrier.lateTransfer = e.fakeAWG.Transfer
	barrier.mu.Unlock()
	fullFragment := e.do("GET", "/monitoring/fragment", nil, sess)
	e.fakeAWG.Transfer = clientA.PublicKey + "\t0\t0\n"
	close(barrier.release)
	partial := <-lateRequest
	partial = strings.TrimPrefix(partial, "200\n")
	speedCell := func(body, id string) string {
		row := strings.Index(body, `data-id="`+id+`"`)
		if row < 0 {
			return ""
		}
		body = body[row:]
		speed := strings.Index(body, `data-mon="speed"`)
		if speed < 0 {
			return ""
		}
		end := strings.Index(body[speed:], "</td>")
		if end < 0 {
			return ""
		}
		return body[speed : speed+end]
	}
	partialASpeed, partialBSpeed := speedCell(partial, idA), speedCell(partial, idB)
	fullBSpeed := speedCell(fullFragment.Body.String(), idB)
	if !strings.Contains(fullBSpeed, "↑") || strings.Contains(fullBSpeed, "—") ||
		!strings.Contains(partialASpeed, "↑</span> 0 Mbps") ||
		!strings.Contains(partialBSpeed, "—") {
		t.Fatalf("late missing B row must stale B but preserve A zero: full B=%q A=%q B=%q",
			fullBSpeed, partialASpeed, partialBSpeed)
	}
}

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

func TestMonitoringHTMLUsesValidatedRuntimePeerRates(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	pubA, pubB := awgtest.Key(81), awgtest.Key(82)
	for _, c := range []store.Client{
		{ID: "aaaaaaaaaaaaaaa1", Name: "A", VPNIP: "10.8.1.5", PublicKey: pubA, Enabled: true},
		{ID: "bbbbbbbbbbbbbbb2", Name: "B", VPNIP: "10.8.1.6", PublicKey: pubB, Enabled: true},
	} {
		if err := e.st.CreateClient(c, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.st.PutQuota(store.Quota{
		ClientID: "bbbbbbbbbbbbbbb2", LimitBytes: 10_000_000,
		Period: store.QuotaPeriodNone, PeriodStart: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	e.fakeAWG.ShowAll = "interface: awg0\n\npeer: " + pubA +
		"\n  allowed ips: 10.8.1.5/32\n\npeer: " + pubB + "\n  allowed ips: 10.8.1.6/32\n"
	e.fakeAWG.Transfer = pubA + "\t0\t0\n" + pubB + "\t0\t0\n"
	getFragment := func() string {
		t.Helper()
		rec := e.do("GET", "/monitoring/fragment", nil, sess)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET monitoring fragment = %d: %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	row := func(body, id string) string {
		t.Helper()
		start := strings.Index(body, `data-id="`+id+`"`)
		if start < 0 {
			t.Fatalf("fragment missing client row %s", id)
		}
		end := strings.Index(body[start:], "</tr>")
		if end < 0 {
			t.Fatalf("fragment has unterminated client row %s", id)
		}
		return body[start : start+end]
	}
	if err := e.traffic.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}

	e.fakeAWG.Transfer = pubA + "\t0\t0\n" +
		pubB + "\t1000000\t0\n" + pubB + "\t2000000\t0\n"
	if err := e.traffic.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	body := getFragment()
	expectedJSON, err := e.traffic.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	jsonRec := e.do("GET", "/monitoring/data", nil, sess)
	if jsonRec.Code != http.StatusOK {
		t.Fatalf("GET monitoring data = %d: %s", jsonRec.Code, jsonRec.Body.String())
	}
	var legacy monitoringResponse
	if err := json.Unmarshal(jsonRec.Body.Bytes(), &legacy); err != nil {
		t.Fatalf("decode monitoring data: %v", err)
	}
	if legacy.Totals.RxBps != expectedJSON.Totals.RxBps ||
		legacy.Totals.TxBps != expectedJSON.Totals.TxBps ||
		legacy.Totals.RXBytes != expectedJSON.Totals.RXBytes ||
		legacy.Totals.TXBytes != expectedJSON.Totals.TXBytes {
		t.Fatalf("legacy aggregate JSON projection changed: got=%+v want snapshot totals=%+v",
			legacy.Totals, expectedJSON.Totals)
	}
	jsonClients := make(map[string]clientResponse, len(legacy.Clients))
	for _, got := range legacy.Clients {
		jsonClients[got.ID] = got
	}
	for _, row := range expectedJSON.Clients {
		got, ok := jsonClients[row.ID]
		if !ok || got.UploadBps != row.UploadBps || got.DownloadBps != row.DownloadBps ||
			got.UploadBytes != row.UploadBytes || got.DownloadBytes != row.DownloadBytes {
			t.Fatalf("legacy client JSON projection changed for %s: got=%+v present=%v want=%+v", row.ID, got, ok, row)
		}
	}
	if !strings.Contains(row(body, "aaaaaaaaaaaaaaa1"), "0 Mbps") {
		t.Fatal("valid independent zero-rate peer must render its measured zero")
	}
	if strings.Contains(row(body, "bbbbbbbbbbbbbbb2"), "Mbps") {
		t.Fatal("duplicate peer's last counter must not render as a measured rate")
	}

	e.fakeAWG.Transfer = pubA + "\t0\t0\n" + pubB + "\t2000000\t0\n"
	if err := e.traffic.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	body = getFragment()
	if strings.Contains(row(body, "bbbbbbbbbbbbbbb2"), "Mbps") {
		t.Fatal("first clean peer observation after duplicate must only establish baseline")
	}
	if err := e.traffic.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	body = getFragment()
	if !strings.Contains(row(body, "bbbbbbbbbbbbbbb2"), "0 Mbps") {
		t.Fatal("recovered genuine zero must render as measured zero")
	}
	e.fakeAWG.ShowAll = "interface: awg0\n\npeer: " + pubA + "\n  allowed ips: 10.8.1.5/32\n"
	body = getFragment()
	if !strings.Contains(row(body, "bbbbbbbbbbbbbbb2"), "0 Mbps") {
		t.Fatal("independent transfer evidence for B must render despite incomplete show-all membership")
	}
	e.fakeAWG.ShowAll = "interface: awg0\n\npeer: " + pubA +
		"\n  allowed ips: 10.8.1.5/32\n\npeer: " + pubB + "\n  allowed ips: 10.8.1.6/32\n"

	// A fresh HTTP/Snapshot observation is independent of the tick cadence.
	// Contradiction for B invalidates the aggregate and B only; A's measured
	// zero remains useful. No invalid observation was captured by a tick.
	e.fakeAWG.Transfer = pubA + "\t0\t0\n" +
		pubB + "\t1000000\t0\n" + pubB + "\t2000000\t0\n"
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snap, err := e.traffic.Snapshot(context.Background())
			if err != nil {
				errs <- err
				return
			}
			if snap.Totals.RateAvailable || len(snap.Clients) != 2 ||
				!snap.Clients[0].RateAvailable || snap.Clients[1].RateAvailable {
				errs <- fmt.Errorf("fresh snapshot must invalidate aggregate and B only: %+v", snap)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	body = getFragment()
	if !strings.Contains(row(body, "aaaaaaaaaaaaaaa1"), "0 Mbps") {
		t.Fatal("fresh contradiction for B must not invalidate independent A rate")
	}
	if strings.Contains(row(body, "bbbbbbbbbbbbbbb2"), "Mbps") {
		t.Fatal("fresh duplicate observation for B must hide its cached rate")
	}
	e.fakeAWG.Transfer = pubA + "\t0\t0\n" + pubB + "\t2000000\t0\n"
	snap, err := e.traffic.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Clients[0].RateAvailable || snap.Clients[1].RateAvailable || snap.Totals.RateAvailable {
		t.Fatalf("later clean request without a tick must not re-certify cached pre-contradiction rates: %+v", snap)
	}
	quotaBefore, _, err := e.st.GetQuota("bbbbbbbbbbbbbbb2")
	if err != nil {
		t.Fatal(err)
	}
	historyBefore, err := e.st.ListMetrics(time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := e.traffic.Snapshot(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	quotaAfter, _, err := e.st.GetQuota("bbbbbbbbbbbbbbb2")
	if err != nil || quotaAfter != quotaBefore {
		t.Fatalf("request-only reconciliation changed quota: before=%+v after=%+v err=%v", quotaBefore, quotaAfter, err)
	}
	historyAfter, err := e.st.ListMetrics(time.Time{})
	if err != nil || len(historyAfter) != len(historyBefore) {
		t.Fatalf("request-only reconciliation changed rate history: before=%d after=%d err=%v", len(historyBefore), len(historyAfter), err)
	}
	at := strings.Index(body, `id="mon-rx-bps"`)
	if at < 0 {
		t.Fatal("monitoring fragment is missing aggregate rate")
	}
	aggregate := body[at:]
	if end := strings.Index(aggregate, "</span>"); end >= 0 {
		aggregate = aggregate[:end]
	}
	if strings.Contains(aggregate, "0 Mbps") {
		t.Fatal("fresh contradiction must mark aggregate rate unavailable")
	}

	// A monotonicity contradiction is independently sufficient even when the
	// transfer set has no duplicate. It likewise must not affect A.
	e.fakeAWG.Transfer = pubA + "\t0\t0\n" + pubB + "\t1000000\t0\n"
	body = getFragment()
	if !strings.Contains(row(body, "aaaaaaaaaaaaaaa1"), "0 Mbps") {
		t.Fatal("fresh reset for B must not invalidate independent A rate")
	}
	if strings.Contains(row(body, "bbbbbbbbbbbbbbb2"), "Mbps") {
		t.Fatal("fresh reset observation for B must hide its cached rate")
	}
	if err := e.traffic.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	snap, err = e.traffic.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Totals.RateAvailable || !snap.Clients[0].RateAvailable || snap.Clients[1].RateAvailable {
		t.Fatalf("tick must reject only the reset peer and establish its new baseline: %+v", snap)
	}
	if err := e.traffic.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	snap, err = e.traffic.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Totals.RateAvailable || !snap.Clients[0].RateAvailable || !snap.Clients[1].RateAvailable {
		t.Fatalf("valid post-reset window must recover genuine measured zeros: %+v", snap)
	}

	beforeMembershipChange := snap.Totals
	e.fakeAWG.ShowAll = "interface: awg0\n\npeer: " + pubA + "\n  allowed ips: 10.8.1.5/32\n"
	e.fakeAWG.Transfer = pubA + "\t0\t0\n"
	fragment := getFragment()
	if !strings.Contains(fragment, `id="mon-rx" data-none="—" data-no-data="Нет данных">Нет данных</span>`) {
		t.Fatal("confirmed A+B to A membership change must mark cached total stale in HTML")
	}
	jsonRec = e.do("GET", "/monitoring/data", nil, sess)
	if jsonRec.Code != http.StatusOK || json.Unmarshal(jsonRec.Body.Bytes(), &legacy) != nil ||
		legacy.Totals.RXBytes != beforeMembershipChange.RXBytes ||
		legacy.Totals.RxBps != beforeMembershipChange.RxBps {
		t.Fatalf("membership observation changed legacy JSON numeric totals: status=%d body=%s",
			jsonRec.Code, jsonRec.Body.String())
	}

	e.fakeAWG.ShowAll = "interface: awg0\n\npeer: " + pubA +
		"\n  allowed ips: 10.8.1.5/32\n\npeer: " + pubB + "\n  allowed ips: 10.8.1.6/32\n"
	e.fakeAWG.Transfer = pubA + "\t0\t0\n"
	body = getFragment()
	if !strings.Contains(row(body, "aaaaaaaaaaaaaaa1"), "0 Mbps") ||
		strings.Contains(row(body, "bbbbbbbbbbbbbbb2"), "Mbps") {
		t.Fatal("HTTP fragment must retain A's valid zero and hide B when B's transfer row is missing")
	}
	e.fakeAWG.Transfer = pubA + "\t0\t0\n" + pubB + "\t2000000\t0\n"
	if _, err := e.traffic.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(row(getFragment(), "bbbbbbbbbbbbbbb2"), "Mbps") {
		t.Fatal("clean request alone must not re-certify B after its counters were unavailable")
	}
}

func TestConfirmedAbsentMonitoringFragmentShowsDashAndKeepsLegacyJSON(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	client := store.Client{
		ID: "aaaaaaaaaaaaaaa1", Name: "A", VPNIP: "10.8.1.5",
		PublicKey: awgtest.Key(83), Enabled: true,
	}
	if err := e.st.CreateClient(client, time.Now()); err != nil {
		t.Fatal(err)
	}
	e.fakeAWG.ShowAll = "interface: awg0\n\npeer: " + client.PublicKey + "\n"
	e.fakeAWG.Transfer = client.PublicKey + "\t0\t0\n"
	if err := e.traffic.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.fakeAWG.Transfer = client.PublicKey + "\t625000\t0\n"
	if err := e.traffic.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	beforeAbsent, err := e.traffic.Snapshot(context.Background())
	if err != nil || len(beforeAbsent.Clients) != 1 {
		t.Fatalf("precondition snapshot: clients=%+v err=%v", beforeAbsent.Clients, err)
	}
	*e.probe = awg.Status{Known: true, Present: false}

	fragment := e.do("GET", "/monitoring/fragment", nil, sess)
	speedAt := strings.Index(fragment.Body.String(), `data-mon="speed" data-label="Скорость">`)
	speedCell := ""
	if speedAt >= 0 {
		speedCell = fragment.Body.String()[speedAt:]
		if end := strings.Index(speedCell, "</td>"); end >= 0 {
			speedCell = speedCell[:end]
		}
	}
	if fragment.Code != http.StatusOK ||
		!strings.Contains(fragment.Body.String(), i18n.T(i18n.LangRU, "monitoring.iface_absent")) ||
		!strings.Contains(fragment.Body.String(), `id="mon-rx-bps" data-none="—" data-no-data="—">—</span>`) ||
		speedAt < 0 || !strings.Contains(speedCell, "—") {
		t.Fatalf("authenticated fragment should show absent status and speed dash: %d %s",
			fragment.Code, fragment.Body.String())
	}
	jsonRec := e.do("GET", "/monitoring/data", nil, sess)
	var legacy monitoringResponse
	if jsonRec.Code != http.StatusOK || json.Unmarshal(jsonRec.Body.Bytes(), &legacy) != nil ||
		len(legacy.Clients) != 1 ||
		legacy.Totals.RxBps != beforeAbsent.Totals.RxBps ||
		legacy.Clients[0].UploadBps != beforeAbsent.Clients[0].UploadBps {
		t.Fatalf("legacy JSON numeric projection changed: status=%d body=%s data=%+v",
			jsonRec.Code, jsonRec.Body.String(), legacy)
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
