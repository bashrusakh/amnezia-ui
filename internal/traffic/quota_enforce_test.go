package traffic

import (
	"context"
	"errors"
	"testing"
	"time"

	"amnezia-ui/internal/store"
)

// TestEnableOverAutoDisabledIsManualRestore — F1, контрпример A: обычное
// включение клиента в состоянии автоотключения = ручное восстановление
// (§6.2, единый путь): auto_disabled снимается, restored выставляется при
// всё ещё исчерпанном объёме, счётчики не трогаются, событие одно;
// гистерезис restored блокирует повторное отключение до ротации периода,
// а в НОВОМ периоде автоотключение снова работает — «одноразовый щелчок»
// auto_disabled больше не залипает.
func TestEnableOverAutoDisabledIsManualRestore(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	mustQuota(t, h.st, store.Quota{ClientID: "aaaaaaaaaaaaaaa1", LimitBytes: 1000,
		Period: store.QuotaPeriodDaily, PeriodStart: h.time()})

	// Исчерпание: baseline тика, затем реальный перенос → автоотключение.
	h.setCounters("PUB1", 0, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("baseline tick: %v", err)
	}
	h.setCounters("PUB1", 1100, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("exhaust tick: %v", err)
	}
	if q := h.quota("aaaaaaaaaaaaaaa1"); !q.AutoDisabled ||
		h.client("aaaaaaaaaaaaaaa1").Enabled {
		t.Fatalf("precondition: quota=%+v enabled=%v, want auto_disabled and disabled",
			q, h.client("aaaaaaaaaaaaaaa1").Enabled)
	}

	// Админ жмёт ОБЫЧНОЕ включение (не кнопку Restore) — семантика
	// восстановления, а не «щелчка»: флаги меняются как в RestoreAccess.
	if err := h.svc.cl.SetEnabled(ctx, "aaaaaaaaaaaaaaa1", true); err != nil {
		t.Fatalf("SetEnabled(true): %v", err)
	}
	q := h.quota("aaaaaaaaaaaaaaa1")
	if q.AutoDisabled {
		t.Fatalf("quota = %+v, auto_disabled must be cleared by ordinary enable", q)
	}
	if !q.Restored {
		t.Fatalf("quota = %+v, restored must be set (объём всё ещё исчерпан)", q)
	}
	if q.Used() != 1100 {
		t.Fatalf("counters touched: %+v, want used=1100", q)
	}
	if !h.client("aaaaaaaaaaaaaaa1").Enabled {
		t.Fatal("client must be enabled")
	}
	if n := len(h.events(store.EventClientRestored)); n != 1 {
		t.Fatalf("client_restored events = %d, want 1", n)
	}

	// Гистерезис: used ≥ limit, но restored подавляет автоотключение.
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("hysteresis tick: %v", err)
	}
	if !h.client("aaaaaaaaaaaaaaa1").Enabled {
		t.Fatal("restored must suppress auto-disable until period reset")
	}
	if n := len(h.events(store.EventQuotaExceeded)); n != 1 {
		t.Fatalf("quota_exceeded events = %d, want 1", n)
	}

	// Новый период: restored гаснет ротацией, used снова ≥ limit →
	// автоотключение работает (переход флага снова доступен).
	h.advance(24 * time.Hour)
	h.setCounters("PUB1", 2200, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("rotation tick: %v", err)
	}
	q = h.quota("aaaaaaaaaaaaaaa1")
	if h.client("aaaaaaaaaaaaaaa1").Enabled || !q.AutoDisabled {
		t.Fatalf("after rotation+re-exhaustion: enabled=%v quota=%+v, want auto-disabled",
			h.client("aaaaaaaaaaaaaaa1").Enabled, q)
	}
}

// TestTickRetriesAutoDisableAfterFailure — F1, контрпример B: сбой
// фактического отключения (syncconf) оставляет auto_disabled=true при ещё
// включённой записи; следующий тик ОБЯЗАН повторить отключение — условие
// блокировки это СОСТОЯНИЕ, а не переход. Событие quota_exceeded не
// дублируется (флаг/событие — только переходом).
func TestTickRetriesAutoDisableAfterFailure(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	mustQuota(t, h.st, store.Quota{ClientID: "aaaaaaaaaaaaaaa1", LimitBytes: 1000,
		Period: store.QuotaPeriodNone, PeriodStart: h.time()})

	// Секция [Peer] должна быть в конфиге: без неё отключение обойдётся
	// без syncconf и сбой смоделировать нельзя.
	if err := h.svc.cl.SetEnabled(ctx, "aaaaaaaaaaaaaaa1", true); err != nil {
		t.Fatalf("seed conf peer: %v", err)
	}
	h.setCounters("PUB1", 0, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("baseline tick: %v", err)
	}

	syncKey := "bash -c awg syncconf awg0 <(awg-quick strip " + h.confPath + ")"
	h.fake.Fail[syncKey] = errors.New("syncconf down")
	h.setCounters("PUB1", 1100, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("exhaust tick: %v", err)
	}

	// Состояние B воспроизведено: флаг стоит, запись всё ещё включена.
	q := h.quota("aaaaaaaaaaaaaaa1")
	if !q.AutoDisabled || !h.client("aaaaaaaaaaaaaaa1").Enabled {
		t.Fatalf("precondition B: quota=%+v enabled=%v, want flag set AND enabled",
			q, h.client("aaaaaaaaaaaaaaa1").Enabled)
	}
	if n := len(h.events(store.EventQuotaExceeded)); n != 1 {
		t.Fatalf("quota_exceeded events = %d, want 1", n)
	}

	// Сбой устранён: состояние «исчерпано && !restored && включён» → retry.
	delete(h.fake.Fail, syncKey)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("retry tick: %v", err)
	}
	if h.client("aaaaaaaaaaaaaaa1").Enabled {
		t.Fatal("client must be disabled by the retry tick (состояние, не переход)")
	}
	if n := len(h.events(store.EventQuotaExceeded)); n != 1 {
		t.Errorf("quota_exceeded after retry = %d, want still 1 (событие — только переход)", n)
	}
}

// TestSetQuotaAtomicAgainstApplyTick — F4: мутация квоты транзакционна
// относительно ApplyTick. Тик, выполняемый в шве ПЕРЕД коммитом, не теряет
// свою дельту: чтение квоты живёт внутри той же tx, что и запись (старый
// RMW вне транзакции затирал дельту тика сохранённым старым used).
func TestSetQuotaAtomicAgainstApplyTick(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	mustQuota(t, h.st, store.Quota{ClientID: "aaaaaaaaaaaaaaa1", LimitBytes: 1000,
		Period: store.QuotaPeriodNone, PeriodStart: h.time()})
	h.setCounters("PUB1", 0, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("baseline tick: %v", err)
	}

	// Шов: полный тик (дельта 700) выполняется между решением и коммитом
	// SetQuota — при RMW вне транзакции его результат был бы потерян.
	quotaSeam = func() {
		defer func() { quotaSeam = nil }()
		h.setCounters("PUB1", 700, 0)
		if err := h.svc.Tick(ctx); err != nil {
			t.Errorf("seam tick: %v", err)
		}
	}
	t.Cleanup(func() { quotaSeam = nil })

	if err := h.svc.SetQuota(ctx, "aaaaaaaaaaaaaaa1",
		QuotaInput{LimitGB: "2", Period: store.QuotaPeriodNone}); err != nil {
		t.Fatalf("SetQuota: %v", err)
	}
	q := h.quota("aaaaaaaaaaaaaaa1")
	if q.Used() != 700 {
		t.Fatalf("used = %d, want 700 (дельта тика потеряна между чтением и записью)", q.Used())
	}
	if q.LimitBytes != 2_000_000_000 {
		t.Fatalf("limit = %d, want 2e9", q.LimitBytes)
	}
}
