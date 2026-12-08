package traffic

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/tc"
)

// TestSetLimitsValidation — валидационный класс (§11.2): коды полей
// существуют в каталогах, запись store не трогается.
func TestSetLimitsValidation(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)

	cases := []LimitsInput{
		{DownMbps: "abc", UpMbps: "3"},
		{DownMbps: "10001"},
		{DownMbps: "-1"},
		{UpMbps: "50000"},
	}
	for _, in := range cases {
		err := h.svc.SetLimits(ctx, "aaaaaaaaaaaaaaa1", in)
		var verrs FieldErrors
		if !errors.As(err, &verrs) {
			t.Fatalf("SetLimits(%+v) err = %v, want FieldErrors", in, err)
		}
		for _, fe := range verrs {
			found := false
			for _, code := range AllValidationCodes {
				if fe.Code == code {
					found = true
				}
			}
			if !found {
				t.Errorf("field %s uses unregistered code %q", fe.Field, fe.Code)
			}
		}
	}
	if _, ok, _ := h.st.GetLimits("aaaaaaaaaaaaaaa1"); ok {
		t.Fatal("invalid input must not create a limits record")
	}
	// Пустой ввод — валидное «без лимита» и no-op без записи.
	if err := h.svc.SetLimits(ctx, "aaaaaaaaaaaaaaa1", LimitsInput{}); err != nil {
		t.Fatalf("empty input: %v", err)
	}
	if _, ok, _ := h.st.GetLimits("aaaaaaaaaaaaaaa1"); ok {
		t.Fatal("0/0 must not create a record (no-op)")
	}
}

// TestSetLimitsAppliesTCWithoutRecreatingClient — §6.1: лимит применяется к
// ядру без пересоздания клиента (.conf байт-в-bайт, pubkey не меняется),
// смена ставки меняет ТОЛЬКО классы одного клиента, дублей нет.
func TestSetLimitsAppliesTCWithoutRecreatingClient(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	h.addClient("bbbbbbbbbbbbbbbb", "10.8.1.6", "PUB2", true)

	confBefore, err := os.ReadFile(h.confPath)
	if err != nil {
		t.Fatalf("read conf: %v", err)
	}

	h.tcf.SeedLink(awg.DefaultInterface)
	if err := h.svc.SetLimits(ctx, "aaaaaaaaaaaaaaa1", LimitsInput{DownMbps: "5", UpMbps: "3"}); err != nil {
		t.Fatalf("SetLimits: %v", err)
	}
	lim := mustHaveLimits(t, h, "aaaaaaaaaaaaaaa1")
	if lim.ClassID < tc.MinMinor || lim.ClassID > tc.MaxMinor {
		t.Fatalf("class id = %d, want in [%d,%d]", lim.ClassID, tc.MinMinor, tc.MaxMinor)
	}
	dl := h.tcf.ClassRates(awg.DefaultInterface)
	if dl[lim.ClassID] != "5mbit" {
		t.Fatalf("awg0 class rate = %v, want 1:%x=5mbit", dl, lim.ClassID)
	}
	if ul := h.tcf.ClassRates(awg.DefaultInterface + "ifb0"); ul[lim.ClassID] != "3mbit" {
		t.Fatalf("ifb class rate = %v, want 1:%x=3mbit", ul, lim.ClassID)
	}
	if n := len(h.tcf.FilterMinors(awg.DefaultInterface, "ffff:")); n != 1 {
		t.Fatalf("redirect filters = %d, want 1", n)
	}
	if n := len(h.events(store.EventLimitsChanged)); n != 1 {
		t.Fatalf("limits_changed events = %d, want 1", n)
	}
	if d := h.events(store.EventLimitsChanged)[0].Detail; d != "5/3" {
		t.Errorf("limits_changed detail = %q, want \"5/3\"", d)
	}

	// Второй клиент с лимитами — свидетель «чужие классы не трогаются».
	if err := h.svc.SetLimits(ctx, "bbbbbbbbbbbbbbbb", LimitsInput{DownMbps: "7", UpMbps: "3"}); err != nil {
		t.Fatalf("SetLimits c2: %v", err)
	}
	lim2 := mustHaveLimits(t, h, "bbbbbbbbbbbbbbbb")

	// Смена ставки c1: только классы c1, чужой клиент и qdisc не трогаются.
	h.tcf.ResetCalls()
	if err := h.svc.SetLimits(ctx, "aaaaaaaaaaaaaaa1", LimitsInput{DownMbps: "10", UpMbps: "0"}); err != nil {
		t.Fatalf("SetLimits change: %v", err)
	}
	dl = h.tcf.ClassRates(awg.DefaultInterface)
	if dl[lim.ClassID] != "10mbit" {
		t.Fatalf("rate after change = %v, want 10mbit", dl)
	}
	if dl[lim2.ClassID] != "7mbit" {
		t.Fatalf("foreign class after change = %v, want c2 untouched at 7mbit", dl)
	}
	if n := len(dl); n != 2 {
		t.Fatalf("classes on awg0 = %d, want exactly 2 (оба клиента)", n)
	}
	// upload-лимит c1 снят → его redirect ушёл, чужой остался.
	if n := len(h.tcf.FilterMinors(awg.DefaultInterface, "ffff:")); n != 1 {
		t.Fatalf("redirect filters = %d, want 1 (c1 снят, c2 остался)", n)
	}
	for _, cmd := range h.tcf.CommandLog() {
		// Точечная смена ставки: только класс/фильтр; qdisc и link (в том числе
		// их опрос) не трогаются — полный Restore остаётся ремонтом.
		for _, forbidden := range []string{
			"tc qdisc add", "tc qdisc del",
			"ip link add", "ip link set", "ip link del",
		} {
			if strings.HasPrefix(cmd, forbidden) {
				t.Errorf("limit change must not touch qdisc/link, got %q", cmd)
			}
		}
	}
	// Клиент не пересоздан: конфиг и pubkey не изменились.
	after, err := os.ReadFile(h.confPath)
	if err != nil {
		t.Fatalf("read conf: %v", err)
	}
	if string(after) != string(confBefore) {
		t.Error("awg0.conf changed by a limits edit — client must not be recreated")
	}
	if c := h.client("aaaaaaaaaaaaaaa1"); c.PublicKey != "PUB1" {
		t.Errorf("public key = %q, want unchanged", c.PublicKey)
	}

	// Повтор того же значения — no-op (без события).
	if err := h.svc.SetLimits(ctx, "aaaaaaaaaaaaaaa1", LimitsInput{DownMbps: "10"}); err != nil {
		t.Fatalf("SetLimits repeat: %v", err)
	}
	if n := len(h.events(store.EventLimitsChanged)); n != 3 {
		t.Errorf("limits_changed events after repeat = %d, want 3 (повтор не пишет)", n)
	}
}

func mustHaveLimits(t *testing.T, h *harness, id string) store.Limits {
	t.Helper()
	l, ok, err := h.st.GetLimits(id)
	if err != nil || !ok {
		t.Fatalf("GetLimits(%s): ok=%v err=%v", id, ok, err)
	}
	return l
}

// TestClassIDStableAcrossEdits — minor класса назначается один раз и хранится
// (класс/фильтр адресуются им между операциями и рестартами).
func TestClassIDStableAcrossEdits(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	h.addClient("bbbbbbbbbbbbbbbb", "10.8.1.6", "PUB2", true)
	h.tcf.SeedLink(awg.DefaultInterface)

	if err := h.svc.SetLimits(ctx, "aaaaaaaaaaaaaaa1", LimitsInput{DownMbps: "5"}); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.SetLimits(ctx, "bbbbbbbbbbbbbbbb", LimitsInput{DownMbps: "7"}); err != nil {
		t.Fatal(err)
	}
	first := mustHaveLimits(t, h, "aaaaaaaaaaaaaaa1").ClassID
	second := mustHaveLimits(t, h, "bbbbbbbbbbbbbbbb").ClassID
	if first == second || first == 0 || second == 0 {
		t.Fatalf("class ids = %d/%d, want distinct non-zero", first, second)
	}
	if err := h.svc.SetLimits(ctx, "aaaaaaaaaaaaaaa1", LimitsInput{DownMbps: "9"}); err != nil {
		t.Fatal(err)
	}
	if got := mustHaveLimits(t, h, "aaaaaaaaaaaaaaa1").ClassID; got != first {
		t.Errorf("class id changed across edits: %d → %d", first, got)
	}
}

// TestSetQuotaLifecycle — лимит/период/очистка: GB=10^9, новая запись с нуля,
// смена периода начинает новый период (used сохраняется), очистка не трогает
// доступ клиента и не обнуляет накопленное.
func TestSetQuotaLifecycle(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)

	// Создание: 1.5 GB = 1_500_000_000 байт, период daily, PeriodStart = now.
	if err := h.svc.SetQuota(ctx, "aaaaaaaaaaaaaaa1", QuotaInput{LimitGB: "1.5", Period: store.QuotaPeriodDaily}); err != nil {
		t.Fatalf("SetQuota: %v", err)
	}
	q := h.quota("aaaaaaaaaaaaaaa1")
	if q.LimitBytes != 1_500_000_000 || q.Period != store.QuotaPeriodDaily {
		t.Fatalf("quota = %+v", q)
	}
	if !q.PeriodStart.Equal(h.time()) {
		t.Fatalf("period_start = %v, want %v", q.PeriodStart, h.time())
	}

	// Накопление + смена только лимита: used и период сохраняются.
	mustQuotaWithUsed(t, h, 500, store.QuotaPeriodDaily, false)
	if err := h.svc.SetQuota(ctx, "aaaaaaaaaaaaaaa1", QuotaInput{LimitGB: "2", Period: store.QuotaPeriodDaily}); err != nil {
		t.Fatalf("SetQuota limit change: %v", err)
	}
	q = h.quota("aaaaaaaaaaaaaaa1")
	if q.LimitBytes != 2_000_000_000 || q.UsedRX != 500 {
		t.Fatalf("after limit change = %+v, want limit=2e9 used=500", q)
	}

	// Смена периода: новый PeriodStart, used сохраняется, warned гасится.
	h.advance(time.Hour)
	if err := h.svc.SetQuota(ctx, "aaaaaaaaaaaaaaa1", QuotaInput{LimitGB: "2", Period: store.QuotaPeriodMonthly}); err != nil {
		t.Fatalf("SetQuota period change: %v", err)
	}
	q = h.quota("aaaaaaaaaaaaaaa1")
	if q.Period != store.QuotaPeriodMonthly || q.UsedRX != 500 || q.Warned {
		t.Fatalf("after period change = %+v", q)
	}
	if !q.PeriodStart.Equal(h.time()) {
		t.Errorf("period_start = %v, want now (%v)", q.PeriodStart, h.time())
	}

	// Очистка: лимит снят, флаги гаснут, used остаётся как статистика,
	// клиент НЕ включается сам (доступ — только вручную/явным включением).
	if err := h.svc.SetQuota(ctx, "aaaaaaaaaaaaaaa1", QuotaInput{LimitGB: ""}); err != nil {
		t.Fatalf("SetQuota clear: %v", err)
	}
	q = h.quota("aaaaaaaaaaaaaaa1")
	if q.LimitBytes != 0 || q.Period != store.QuotaPeriodNone || q.UsedRX != 500 {
		t.Fatalf("after clear = %+v, want limit=0 none used kept", q)
	}
	if !h.client("aaaaaaaaaaaaaaa1").Enabled {
		t.Fatal("clearing quota must not touch client access")
	}

	// Повторная очистка без записи не создаёт record (запись уже есть — no-op).
	if err := h.svc.SetQuota(ctx, "aaaaaaaaaaaaaaa1", QuotaInput{LimitGB: "0"}); err != nil {
		t.Fatalf("SetQuota repeat clear: %v", err)
	}
}

func mustQuotaWithUsed(t *testing.T, h *harness, used uint64, period string, warned bool) {
	t.Helper()
	q := h.quota("aaaaaaaaaaaaaaa1")
	q.UsedRX = used
	q.Warned = warned
	if err := h.st.PutQuota(q); err != nil {
		t.Fatalf("PutQuota: %v", err)
	}
}

// TestSetQuotaValidation — границы ввода квоты (§11.2: коды из реестра).
func TestSetQuotaValidation(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)

	cases := []struct {
		in    QuotaInput
		field string
		code  string
	}{
		{QuotaInput{LimitGB: "abc", Period: "daily"}, "quota_gb", "err.form"},
		{QuotaInput{LimitGB: "1000001", Period: "daily"}, "quota_gb", "err.form"},
		{QuotaInput{LimitGB: "1", Period: "weekly"}, "period", "err.form"},
		{QuotaInput{LimitGB: "1", Period: ""}, "period", "err.required"},
	}
	for _, c := range cases {
		err := h.svc.SetQuota(ctx, "aaaaaaaaaaaaaaa1", c.in)
		var verrs FieldErrors
		if !errors.As(err, &verrs) {
			t.Fatalf("SetQuota(%+v) = %v, want FieldErrors", c.in, err)
		}
		got := verrs[0]
		if got.Field != c.field || got.Code != c.code {
			t.Errorf("SetQuota(%+v) → %s/%s, want %s/%s", c.in, got.Field, got.Code, c.field, c.code)
		}
	}
	if _, ok, _ := h.st.GetQuota("aaaaaaaaaaaaaaa1"); ok {
		t.Fatal("invalid input must not create a quota record")
	}
	// Неизвестный клиент — 404-класс (ErrClientNotFound).
	if err := h.svc.SetQuota(ctx, "ffffffffffffffff", QuotaInput{LimitGB: "1", Period: "daily"}); !errors.Is(err, store.ErrClientNotFound) {
		t.Errorf("unknown client err = %v, want ErrClientNotFound", err)
	}
}

// TestRestoreAccess — ручное восстановление (§6.2): peer возвращается, флаги
// меняются, СЧЁТЧИКИ НЕ ТРОГАЮТСЯ, событие одно; повтор — no-op.
func TestRestoreAccess(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", false) // отключён квотой
	mustQuota(t, h.st, store.Quota{ClientID: "aaaaaaaaaaaaaaa1", LimitBytes: 1000,
		Period: store.QuotaPeriodNone, PeriodStart: h.time(),
		UsedRX: 1500, UsedTX: 500, AutoDisabled: true, Warned: true})

	if err := h.svc.RestoreAccess(ctx, "aaaaaaaaaaaaaaa1"); err != nil {
		t.Fatalf("RestoreAccess: %v", err)
	}
	q := h.quota("aaaaaaaaaaaaaaa1")
	if q.AutoDisabled {
		t.Fatal("auto_disabled must be cleared")
	}
	if !q.Restored {
		t.Fatal("restored must be set while the quota is still exceeded")
	}
	if q.UsedRX != 1500 || q.UsedTX != 500 {
		t.Fatalf("counters touched: %+v, want 1500/500", q)
	}
	if !h.client("aaaaaaaaaaaaaaa1").Enabled {
		t.Fatal("client must be enabled again")
	}
	evs := h.events(store.EventClientRestored)
	if len(evs) != 1 || evs[0].Detail != "2000/1000" {
		t.Fatalf("client_restored events = %+v, want one with 2000/1000", evs)
	}

	// Идемпотентно: повтор без изменений — no-op, событий не прибавляется.
	if err := h.svc.RestoreAccess(ctx, "aaaaaaaaaaaaaaa1"); err != nil {
		t.Fatalf("RestoreAccess repeat: %v", err)
	}
	if n := len(h.events(store.EventClientRestored)); n != 1 {
		t.Errorf("client_restored events after repeat = %d, want 1", n)
	}
}

// TestRestoreAccessNotExceeded — после поднятия лимита (used < limit)
// восстановление НЕ ставит override: обычное дальнейшее принуждение квоты.
func TestRestoreAccessNotExceeded(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", false)
	mustQuota(t, h.st, store.Quota{ClientID: "aaaaaaaaaaaaaaa1", LimitBytes: 10_000,
		Period: store.QuotaPeriodNone, PeriodStart: h.time(),
		UsedRX: 5000, AutoDisabled: true})
	if err := h.svc.RestoreAccess(ctx, "aaaaaaaaaaaaaaa1"); err != nil {
		t.Fatal(err)
	}
	q := h.quota("aaaaaaaaaaaaaaa1")
	if q.Restored || q.AutoDisabled {
		t.Fatalf("quota = %+v, want restored=false (лимит не исчерпан)", q)
	}
	if !h.client("aaaaaaaaaaaaaaa1").Enabled {
		t.Fatal("client must be enabled")
	}
}

// TestReconcileTCAfterInterfaceRecreation — §6.4/§15.11: цепочка
// пересоздаётся после awg-quick down/up (ручного, вне панели), событие
// tc_restored; исчезновение awg0 — без выводов и событий (§3.4).
func TestReconcileTCAfterInterfaceRecreation(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	h.seedChain("aaaaaaaaaaaaaaa1", "10.8.1.5", 5, 3)
	h.tcf.ResetCalls()

	h.simulateIfaceRecreate()
	if len(h.tcf.ClassRates(awg.DefaultInterface)) != 0 {
		t.Fatal("recreated interface must start without classes")
	}
	if err := h.svc.ReconcileTC(ctx); err != nil {
		t.Fatalf("ReconcileTC: %v", err)
	}
	if dl := h.tcf.ClassRates(awg.DefaultInterface); len(dl) != 1 {
		t.Fatalf("classes after reconcile = %v, want restored", dl)
	}
	if n := len(h.tcf.FilterMinors(awg.DefaultInterface, "ffff:")); n != 1 {
		t.Errorf("redirect filters after reconcile = %d, want 1", n)
	}
	if n := len(h.events(store.EventTCRestored)); n != 1 {
		t.Errorf("tc_restored events = %d, want 1", n)
	}

	// awg0 исчез полностью: без выводов, без попыток и событий.
	h.tcf.ResetCalls()
	if _, err := h.tcf.Output(ctx, "", "ip", "link", "del", "dev", awg.DefaultInterface); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.ReconcileTC(ctx); err != nil {
		t.Fatalf("ReconcileTC without iface: %v", err)
	}
	for _, cmd := range h.tcf.CommandLog() {
		if len(cmd) >= 9 && cmd[:9] == "tc qdisc " && cmd != "tc qdisc show dev awg0" {
			t.Errorf("no chain commands expected without awg0, got %q", cmd)
		}
	}
	if n := len(h.events(store.EventTCRestored)); n != 1 {
		t.Errorf("tc_restored events = %d, want still 1", n)
	}
}

// TestRestoreAfterRestart — hook AfterRestart: успех → цепочка на месте +
// tc_restored; отказ hook'а возвращается вызывающему (server пишет своё
// событие, настройки не откатывает) + одно tc_restore_failed на серию.
func TestRestoreAfterRestart(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	_ = h.seedChain("aaaaaaaaaaaaaaa1", "10.8.1.5", 5, 3)
	h.simulateIfaceRecreate()

	if err := h.svc.RestoreAfterRestart(ctx); err != nil {
		t.Fatalf("RestoreAfterRestart: %v", err)
	}
	if dl := h.tcf.ClassRates(awg.DefaultInterface); len(dl) != 1 {
		t.Fatalf("classes after hook = %v, want restored", dl)
	}
	if n := len(h.events(store.EventTCRestored)); n != 1 {
		t.Errorf("tc_restored events = %d, want 1", n)
	}

	// Отказ применения: ошибка возвращается, событие одно на серию.
	failKey := "tc qdisc add dev awg0 root handle 1: htb"
	h.tcf.Fail[failKey] = errors.New("simulated tc failure")
	h.simulateIfaceRecreate()
	if err := h.svc.RestoreAfterRestart(ctx); err == nil {
		t.Fatal("hook must report the failure")
	}
	if n := len(h.events(store.EventTCRestoreFailed)); n != 1 {
		t.Errorf("tc_restore_failed events = %d, want 1", n)
	}
	if err := h.svc.RestoreAfterRestart(ctx); err == nil {
		t.Fatal("second attempt must fail too (кеш не чинит сбой)")
	}
	if n := len(h.events(store.EventTCRestoreFailed)); n != 1 {
		t.Errorf("tc_restore_failed events after retry = %d, want 1 (одно на серию)", n)
	}
}

// TestRatesAndMetricSampling — текущая скорость = дельта/время (§10), семпл
// истории пишется только при реально измеренном окне (нет данных ≠ 0).
func TestRatesAndMetricSampling(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	mustQuota(t, h.st, store.Quota{
		ClientID: "aaaaaaaaaaaaaaa1", LimitBytes: 10_000_000,
		Period: store.QuotaPeriodNone, PeriodStart: h.time(),
	})
	h.setCounters("PUB1", 0, 0)

	if err := h.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	r := h.svc.Rates()
	if !r.OK {
		t.Fatal("rates must be OK after a successful probe")
	}
	if r.RateAvailable || r.RxBps != 0 || r.At.IsZero() {
		t.Fatalf("first tick must not claim a rate (window is unknown): %+v", r)
	}
	if m, _ := h.st.ListMetrics(h.time().Add(-24 * time.Hour)); len(m) != 0 {
		t.Fatalf("metrics after first tick = %d, want 0 (нет окна дельты)", len(m))
	}

	// 5 с × 625 000 байт rx = 1 000 000 бит/с.
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 625_000, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	r = h.svc.Rates()
	if !r.RateAvailable || r.RxBps != 1_000_000 {
		t.Fatalf("rx_bps = %d, want 1000000", r.RxBps)
	}
	if r.RXBytes != 625_000 {
		t.Fatalf("rx total = %d, want 625000", r.RXBytes)
	}
	m, err := h.st.ListMetrics(h.time().Add(-24 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 1 || m[0].RxBps != 1_000_000 {
		t.Fatalf("metrics = %+v, want one point at 1000000 bps", m)
	}

	// Снимок мониторинга: клиентская подпись Upload = rx сервера.
	h.advance(5 * time.Second)
	h.svc.probeInterface = func(context.Context, string, *slog.Logger) awg.Status {
		return awg.Status{Known: true}
	}
	snap, err := h.svc.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Clients) != 1 {
		t.Fatalf("snapshot clients = %d, want 1", len(snap.Clients))
	}
	c := snap.Clients[0]
	if c.UploadBytes != 625_000 || c.DownloadBytes != 0 {
		t.Errorf("upload/download = %d/%d, want 625000/0 (rx=Upload, tx=Download)", c.UploadBytes, c.DownloadBytes)
	}
	if !c.Online || !c.PeerPresent || c.RateAvailable || c.RuntimeUploadBps != 1_000_000 {
		t.Errorf("row = %+v, want online+present, legacy 1Mbps and unavailable contradictory runtime rate", c)
	}
	if !snap.RuntimeOK {
		t.Error("runtime must be OK: фейковый awg отвечает")
	}
	if !snap.Interface.Known || snap.Interface.Present || snap.Totals.RateAvailable {
		t.Errorf("interface probe/rate = %+v/%v, want confirmed absent and unavailable applicability",
			snap.Interface, snap.Totals.RateAvailable)
	}

	// A confirmed absent-interface observation invalidates the old window.
	// This successful tick is a fresh baseline, even with a zero-count peer.
	h.peers = append(h.peers, peerFixture{pub: "NEW", ip: "10.8.1.99"})
	h.syncAwg()
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 1_250_000, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if h.svc.Rates().RateAvailable {
		t.Fatal("first tick after confirmed absence must only establish a baseline")
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 1_875_000, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if !h.svc.Rates().RateAvailable {
		t.Fatal("clean tick after rebaseline must restore aggregate applicability")
	}
	if metrics, err := h.st.ListMetrics(h.time().Add(-time.Hour)); err != nil || len(metrics) != 3 {
		t.Fatalf("history after absent-interface recovery = %+v, err=%v; want three points", metrics, err)
	}
	// An accumulated new endpoint cannot be assigned a rate for this interval.
	h.peers = append(h.peers, peerFixture{pub: "NEW2", ip: "10.8.1.100", rx: 100_000})
	h.syncAwg()
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 2_500_000, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if h.svc.Rates().RateAvailable {
		t.Fatal("membership-changed aggregate must not be rated")
	}
	if metrics, err := h.st.ListMetrics(h.time().Add(-time.Hour)); err != nil || len(metrics) != 4 {
		t.Fatalf("history after unavailable-but-successful window = %+v, err=%v; want legacy point retained", metrics, err)
	} else if metrics[3].RxBps != 1_160_000 {
		t.Errorf("legacy history projection = %d, want 1160000 bps", metrics[3].RxBps)
	}
	if q := h.quota("aaaaaaaaaaaaaaa1"); q.Used() != 2_500_000 {
		t.Fatalf("quota accounting = %d, want 2500000", q.Used())
	}
}
