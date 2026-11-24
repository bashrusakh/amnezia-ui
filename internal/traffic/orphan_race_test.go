package traffic

import (
	"context"
	"errors"
	"testing"
	"time"

	"amnezia-ui/internal/store"
)

// Дискриминаторы S6-2: гонки «удаление клиента между чтением и коммитом» не
// оставляют сирот quota/limits/counters — иначе строгая валидация снапшота
// отвергает СОБСТВЕННЫЕ бэкапы навсегда (Validate/Restore, «для неизвестного
// клиента»). Гонки детерминированы швами tickSeam/limitsSeam/quotaSeam.

// TestTickSkipsClientDeletedMidBatch — путь (1): DeleteClient между
// buildUpdates и ApplyTick: счётчики удалённого клиента НЕ записываются,
// тик для живого клиента корректен (дельта, warn ровно один), снапшот
// проходит строгую валидацию.
func TestTickSkipsClientDeletedMidBatch(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true) // живой
	h.addClient("bbbbbbbbbbbbbbbb", "10.8.1.6", "PUB2", true) // удаляется в шве
	mustQuota(t, h.st, store.Quota{ClientID: "aaaaaaaaaaaaaaa1", LimitBytes: 1000,
		Period: store.QuotaPeriodNone, PeriodStart: h.time()})

	// Baseline: счётчики обоих зафиксированы до гонки.
	h.setCounters("PUB1", 0, 0)
	h.setCounters("PUB2", 0, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("baseline tick: %v", err)
	}

	// Гонка: клиент B удалён между построением батча и коммитом. Peer B в
	// интерфейсе остаётся — update для B уже построен к моменту шва.
	tickSeam = func() {
		defer func() { tickSeam = nil }()
		if err := h.st.DeleteClient("bbbbbbbbbbbbbbbb", h.time()); err != nil {
			t.Errorf("seam delete: %v", err)
		}
	}
	t.Cleanup(func() { tickSeam = nil })

	h.advance(5 * time.Second)
	h.setCounters("PUB1", 900, 0) // дельта 900: ≥80% warn, <1000 без exceed
	h.setCounters("PUB2", 700, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("race tick: %v", err)
	}

	// Сирота counters не записана, квота удалённого не воскресла.
	if _, ok, err := h.st.GetCounters("bbbbbbbbbbbbbbbb"); err != nil || ok {
		t.Errorf("counters of deleted client: ok=%v err=%v, want absent", ok, err)
	}
	if _, ok, _ := h.st.GetQuota("bbbbbbbbbbbbbbbb"); ok {
		t.Error("quota of deleted client resurrected")
	}

	// Живой клиент обработан штатно: счётчики, дельта, ровно ОДНО warn.
	if c, ok, _ := h.st.GetCounters("aaaaaaaaaaaaaaa1"); !ok || c.RXBytes != 900 {
		t.Errorf("live counters = %+v ok=%v, want rx 900", c, ok)
	}
	if q := h.quota("aaaaaaaaaaaaaaa1"); q.Used() != 900 {
		t.Errorf("live used = %d, want 900", q.Used())
	}
	if n := len(h.events(store.EventQuotaWarned)); n != 1 {
		t.Errorf("quota_warned events = %d, want 1", n)
	}
	if n := len(h.events(store.EventQuotaExceeded)); n != 0 {
		t.Errorf("quota_exceeded events = %d, want 0", n)
	}

	// Следствие для бэкапов: снапшот без сирот проходит строгую валидацию.
	snap, err := h.st.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if err := store.ValidateSnapshot(snap); err != nil {
		t.Errorf("ValidateSnapshot: %v", err)
	}
}

// TestSetLimitsRejectsClientDeletedMidFlight — путь (2): DeleteClient между
// GetClient и PutLimits: типизированный отказ ErrClientNotFound, сироты
// limits нет.
func TestSetLimitsRejectsClientDeletedMidFlight(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)

	limitsSeam = func() {
		defer func() { limitsSeam = nil }()
		if err := h.st.DeleteClient("aaaaaaaaaaaaaaa1", h.time()); err != nil {
			t.Errorf("seam delete: %v", err)
		}
	}
	t.Cleanup(func() { limitsSeam = nil })

	err := h.svc.SetLimits(ctx, "aaaaaaaaaaaaaaa1", LimitsInput{DownMbps: "5", UpMbps: "3"})
	if !errors.Is(err, store.ErrClientNotFound) {
		t.Fatalf("SetLimits = %v, want ErrClientNotFound", err)
	}
	if _, ok, _ := h.st.GetLimits("aaaaaaaaaaaaaaa1"); ok {
		t.Error("limits orphan written for deleted client")
	}
	snap, err := h.st.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if err := store.ValidateSnapshot(snap); err != nil {
		t.Errorf("ValidateSnapshot: %v", err)
	}
}

// TestSetQuotaRejectsClientDeletedMidFlight — путь (3): DeleteClient между
// GetClient и UpdateQuota (шов quotaSeam): типизированный отказ
// ErrClientNotFound, сироты quota нет.
func TestSetQuotaRejectsClientDeletedMidFlight(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)

	quotaSeam = func() {
		defer func() { quotaSeam = nil }()
		if err := h.st.DeleteClient("aaaaaaaaaaaaaaa1", h.time()); err != nil {
			t.Errorf("seam delete: %v", err)
		}
	}
	t.Cleanup(func() { quotaSeam = nil })

	err := h.svc.SetQuota(ctx, "aaaaaaaaaaaaaaa1",
		QuotaInput{LimitGB: "1", Period: store.QuotaPeriodDaily})
	if !errors.Is(err, store.ErrClientNotFound) {
		t.Fatalf("SetQuota = %v, want ErrClientNotFound", err)
	}
	if _, ok, _ := h.st.GetQuota("aaaaaaaaaaaaaaa1"); ok {
		t.Error("quota orphan written for deleted client")
	}
	snap, err := h.st.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if err := store.ValidateSnapshot(snap); err != nil {
		t.Errorf("ValidateSnapshot: %v", err)
	}
}
