package traffic

import (
	"context"
	"errors"
	"testing"
	"time"

	"amnezia-ui/internal/store"
)

// metricsStubStore records the seek bound and can inject a read error.
type metricsStubStore struct {
	store.Store
	since time.Time
	err   error
}

func (s *metricsStubStore) ListMetrics(since time.Time) ([]store.Metric, error) {
	s.since = since
	if s.err != nil {
		return nil, s.err
	}
	return s.Store.ListMetrics(since)
}

func TestRecentHistoryLimitOrderWindowAndError(t *testing.T) {
	h := newHarness(t)
	now := h.time()

	if got, err := h.svc.RecentHistory(5); err != nil || len(got) != 0 {
		t.Fatalf("empty store: %d points, err %v", len(got), err)
	}
	for i := 1; i <= 5; i++ {
		if err := h.st.AppendMetric(store.Metric{
			Ts: now.Add(time.Duration(i-5) * 5 * time.Second), RxBps: uint64(i), TxBps: uint64(10 * i),
		}); err != nil {
			t.Fatalf("AppendMetric: %v", err)
		}
	}

	got, err := h.svc.RecentHistory(3)
	if err != nil || len(got) != 3 {
		t.Fatalf("limit 3: %d points, err %v", len(got), err)
	}
	for i, wantRx := range []uint64{3, 4, 5} {
		if got[i].RxBps != wantRx || got[i].TxBps != wantRx*10 {
			t.Errorf("point %d = %+v, want rx %d", i, got[i], wantRx)
		}
		if i > 0 && !got[i].Ts.After(got[i-1].Ts) {
			t.Errorf("points not oldest→newest: %v then %v", got[i-1].Ts, got[i].Ts)
		}
	}
	if all, err := h.svc.RecentHistory(10); err != nil || len(all) != 5 {
		t.Fatalf("limit 10: %d points, err %v; want 5", len(all), err)
	}
	for _, limit := range []int{0, -1} {
		if none, err := h.svc.RecentHistory(limit); err != nil || len(none) != 0 {
			t.Errorf("limit %d: %d points, err %v; want empty", limit, len(none), err)
		}
	}

	// Bounded read window: the seek starts at limit+1 tick intervals, not at
	// the retention horizon.
	stub := &metricsStubStore{Store: h.st}
	h.svc.st = stub
	const bounded = 4
	before := h.time()
	if _, err := h.svc.RecentHistory(bounded); err != nil {
		t.Fatalf("bounded read: %v", err)
	}
	want := before.Add(-time.Duration(bounded+1) * DefaultInterval)
	if !stub.since.Equal(want) {
		t.Errorf("ListMetrics since = %v, want %v", stub.since, want)
	}
	if !stub.since.After(before.Add(-time.Hour)) {
		t.Errorf("read window %v reaches into retention", before.Sub(stub.since))
	}

	boom := errors.New("injected metrics read failure")
	stub.err = boom
	if _, err := h.svc.RecentHistory(5); !errors.Is(err, boom) {
		t.Fatalf("RecentHistory error = %v, want %v", err, boom)
	}
}

// TestRecentHistoryDoesNotDisturbTickHistory — read-only запрос не меняет
// порядок/содержимое тиковой истории и последующий тик пишет как обычно.
func TestRecentHistoryDoesNotDisturbTickHistory(t *testing.T) {
	h := newHarness(t)
	id, pub := "aaaaaaaaaaaaaaa1", "PUB1"
	h.addClient(id, "10.8.1.5", pub, true)
	start := h.time()
	h.setCounters(pub, 0, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatalf("baseline tick: %v", err)
	}

	h.advance(5 * time.Second)
	h.setCounters(pub, 625_000, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatalf("second tick: %v", err)
	}
	if recent, err := h.svc.RecentHistory(10); err != nil || len(recent) != 1 {
		t.Fatalf("RecentHistory after second tick = %d points, err %v", len(recent), err)
	}

	h.advance(5 * time.Second)
	h.setCounters(pub, 1_250_000, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatalf("third tick: %v", err)
	}
	history, err := h.st.ListMetrics(start)
	if err != nil {
		t.Fatalf("ListMetrics: %v", err)
	}
	if len(history) != 2 || !history[0].Ts.Equal(start.Add(5*time.Second)) ||
		!history[1].Ts.Equal(start.Add(10*time.Second)) {
		t.Fatalf("tick history order changed: %+v", history)
	}
	for i, m := range history {
		if m.RxBps != 1_000_000 {
			t.Errorf("history point %d rates = %+v, want 1Mbps", i, m)
		}
	}
	if recent, err := h.svc.RecentHistory(10); err != nil || len(recent) != 2 ||
		!recent[1].Ts.Equal(history[1].Ts) {
		t.Fatalf("RecentHistory after third tick = %+v, err %v", recent, err)
	}
}
