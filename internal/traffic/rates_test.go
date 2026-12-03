package traffic

import (
	"context"
	"errors"
	"testing"
	"time"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/store"
)

func ratePeer(key string, rx, tx uint64) awg.PeerStatus {
	return awg.PeerStatus{PublicKey: key, RXBytes: rx, TXBytes: tx, CountersOK: true}
}

func captureRate(t *testing.T, h *harness, now time.Time, updates []store.CounterUpdate, peers ...awg.PeerStatus) {
	t.Helper()
	h.svc.capture(awg.RuntimeStatus{
		Peers: peers, CountersKnown: true, RateCountersKnown: true,
	}, updates, now)
}

func checkRateState(t *testing.T, h *harness, aggregate bool, clients map[string]bool) {
	t.Helper()
	if got := h.svc.Rates().RateAvailable; got != aggregate {
		t.Errorf("aggregate availability=%v, want %v", got, aggregate)
	}
	s := h.svc.rateSnapshot()
	for id, want := range clients {
		if got := s.clientOK[id]; got != want {
			t.Errorf("client %s availability=%v, want %v", id, got, want)
		}
	}
}

func TestRateAvailabilityTracksRuntimeWindows(t *testing.T) {
	h := newHarness(t)
	idA, idB := "aaaaaaaaaaaaaaa1", "bbbbbbbbbbbbbbb2"
	h.addClient(idA, "10.8.1.5", "PUB1", true)
	h.addClient(idB, "10.8.1.6", "PUB2", true)
	now := h.time()
	captureRate(t, h, now, nil, ratePeer("PUB1", 10, 20), ratePeer("PUB2", 30, 40))
	checkRateState(t, h, false, map[string]bool{idA: false})
	now = now.Add(5 * time.Second)
	captureRate(t, h, now, nil, ratePeer("PUB1", 10, 20), ratePeer("PUB2", 30, 40))
	checkRateState(t, h, true, map[string]bool{idA: true})
	if h.svc.Rates().RxBps != 0 {
		t.Fatalf("unchanged counters must be an available measured zero: rates=%+v", h.svc.Rates())
	}
	if got := h.svc.rateSnapshot().runtimePerClient[idA].UpBps; got != 0 {
		t.Fatalf("stable client runtime rate = %d, want measured zero", got)
	}

	now = now.Add(5 * time.Second)
	captureRate(t, h, now, nil, ratePeer("PUB1", 625_010, 20), ratePeer("PUB2", 30, 40))
	if r := h.svc.Rates(); !r.RateAvailable || r.RxBps != 1_000_000 {
		t.Fatalf("positive aggregate rate = %+v, want 1000000 bps", r)
	}
	if !h.svc.rateSnapshot().clientOK[idA] || h.svc.rateSnapshot().perClient[idA].UpBps != 0 {
		t.Fatal("runtime availability must not replace the accounting-derived client rate")
	}

	// A newly seen peer with accumulated counters makes the aggregate's
	// legacy number unrateable, but does not hide a surviving client's rate.
	now = now.Add(5 * time.Second)
	captureRate(t, h, now, nil, ratePeer("PUB1", 635_635, 20), ratePeer("PUB2", 30, 40), ratePeer("NEW", 9000, 0))
	checkRateState(t, h, false, map[string]bool{idA: true})
	if got := h.svc.Rates().RxBps; got != bitsPerSecond(19_625, 5*time.Second) {
		t.Fatalf("unrateable legacy numeric projection = %d, want old sum-delta projection", got)
	}

	// Resetting a previously accumulated endpoint to zero cannot be rated.
	now = now.Add(5 * time.Second)
	captureRate(t, h, now, nil, ratePeer("PUB1", 636_260, 20), ratePeer("PUB2", 30, 40), ratePeer("NEW", 0, 0))
	checkRateState(t, h, false, nil)
	now = now.Add(5 * time.Second)
	captureRate(t, h, now, nil, ratePeer("PUB1", 636_885, 20), ratePeer("PUB2", 30, 40), ratePeer("NEW", 0, 0))
	checkRateState(t, h, true, nil)
	now = now.Add(5 * time.Second)
	captureRate(t, h, now, nil, ratePeer("PUB1", 637_510, 20), ratePeer("PUB2", 30, 40))
	checkRateState(t, h, false, map[string]bool{idA: true})
	now = now.Add(5 * time.Second)
	captureRate(t, h, now, nil, ratePeer("PUB1", 638_135, 20), ratePeer("PUB2", 30, 40), ratePeer("NEW", 0, 0))
	checkRateState(t, h, true, nil)

	// Partial counters don't erase a still-provable individual rate. A skipped
	// client has no rate on rejoin until a fresh client-specific interval exists.
	now = now.Add(5 * time.Second)
	captureRate(t, h, now, nil, ratePeer("PUB1", 638_760, 20),
		awg.PeerStatus{PublicKey: "PUB2"}, ratePeer("NEW", 0, 0))
	checkRateState(t, h, false, map[string]bool{idA: true, idB: false})
	now = now.Add(5 * time.Second)
	captureRate(t, h, now, nil, ratePeer("PUB1", 639_385, 20), ratePeer("PUB2", 55, 60), ratePeer("NEW", 0, 0))
	checkRateState(t, h, false, map[string]bool{idA: true, idB: false})
	now = now.Add(5 * time.Second)
	captureRate(t, h, now, nil, ratePeer("PUB1", 640_010, 20), ratePeer("PUB2", 55, 60), ratePeer("NEW", 0, 0))
	checkRateState(t, h, true, map[string]bool{idB: true})
	if h.svc.rateSnapshot().perClient[idB].UpBps != 0 {
		t.Fatal("rejoined client's following zero interval must be measured")
	}

	// A counter reset invalidates that endpoint's interval, then a later
	// monotonic interval recovers; nonpositive dt also requires a rebaseline.
	now = now.Add(5 * time.Second)
	captureRate(t, h, now, []store.CounterUpdate{{ClientID: idA, RXDelta: 999}},
		ratePeer("PUB1", 100, 0), ratePeer("PUB2", 55, 60), ratePeer("NEW", 0, 0))
	checkRateState(t, h, false, map[string]bool{idA: false})
	if got := h.svc.rateSnapshot().perClient[idA].UpBps; got != bitsPerSecond(999, 5*time.Second) {
		t.Fatalf("unrateable legacy client projection=%d, want compatibility value", got)
	}
	captureRate(t, h, now, nil, ratePeer("PUB1", 200, 0), ratePeer("PUB2", 55, 60), ratePeer("NEW", 0, 0))
	checkRateState(t, h, false, nil)
	now = now.Add(5 * time.Second)
	captureRate(t, h, now, nil, ratePeer("PUB1", 825, 0), ratePeer("PUB2", 55, 60), ratePeer("NEW", 0, 0))
	checkRateState(t, h, true, nil)

	h.svc.markStale()
	now = now.Add(5 * time.Second)
	captureRate(t, h, now, nil, ratePeer("PUB1", 1450, 0), ratePeer("PUB2", 55, 60), ratePeer("NEW", 0, 0))
	checkRateState(t, h, true, map[string]bool{idA: true})
	if r := h.svc.Rates(); r.RxBps != 1_000 {
		t.Fatalf("recovered window over transient failed poll = %+v, want 1000 bps", r)
	}
	now = now.Add(5 * time.Second)
	captureRate(t, h, now, nil, ratePeer("PUB1", 2075, 0), ratePeer("PUB2", 55, 60), ratePeer("NEW", 0, 0))
	checkRateState(t, h, true, nil)
}

type applyTickFailureStore struct {
	store.Store
	err error
}

func (s applyTickFailureStore) ApplyTick([]store.CounterUpdate, time.Time) (store.TickResult, error) {
	return store.TickResult{}, s.err
}

func TestApplyTickFailureDoesNotOwnRateWindow(t *testing.T) {
	h := newHarness(t)
	id := "aaaaaaaaaaaaaaa1"
	h.addClient(id, "10.8.1.5", "PUB1", true)
	mustQuota(t, h.st, store.Quota{
		ClientID: id, LimitBytes: 10_000_000, Period: store.QuotaPeriodNone,
		PeriodStart: h.time(),
	})
	h.setCounters("PUB1", 0, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 625_000, 0)
	failure := errors.New("injected ApplyTick failure")
	h.svc.st = applyTickFailureStore{Store: h.st, err: failure}
	if err := h.svc.Tick(context.Background()); !errors.Is(err, failure) {
		t.Fatalf("Tick error = %v, want ApplyTick failure", err)
	}
	if r := h.svc.Rates(); !r.RateAvailable || r.RxBps != 1_000_000 {
		t.Fatalf("runtime rate should remain independently measurable: %+v", r)
	}
	if !h.svc.rateSnapshot().clientOK[id] ||
		h.svc.rateSnapshot().perClient[id].UpBps != 1_000_000 {
		t.Fatal("client rate must use runtime window despite failed quota persistence")
	}
	q, found, err := h.st.GetQuota(id)
	if err != nil || !found || q.Used() != 0 {
		t.Fatalf("failed persistence changed quota accounting: quota=%+v found=%v err=%v", q, found, err)
	}
	h.svc.st = h.st
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 1_250_000, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r := h.svc.Rates(); !r.RateAvailable || r.RxBps != 1_000_000 {
		t.Fatalf("legacy rate projection after persisted-window divergence = %+v, want 1000000 bps", r)
	}
	if got := h.svc.rateSnapshot().perClient[id].UpBps; got != 2_000_000 {
		t.Fatalf("legacy client rate after persisted-window divergence = %d, want 2000000 bps", got)
	}
	if got := h.svc.rateSnapshot().runtimePerClient[id].UpBps; got != 1_000_000 {
		t.Fatalf("runtime client rate after persisted-window divergence = %d, want 1000000 bps", got)
	}
	snap, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Clients) != 1 || snap.Clients[0].UploadBps != 2_000_000 ||
		snap.Clients[0].RuntimeUploadBps != 1_000_000 ||
		!snap.Clients[0].RateAvailable {
		t.Fatalf("monitoring consumer projections = %+v, want 2 Mbps legacy and 1 Mbps runtime", snap.Clients)
	}
	q, found, err = h.st.GetQuota(id)
	if err != nil || !found || q.Used() != 1_250_000 {
		t.Fatalf("quota accounting changed with rate window: quota=%+v found=%v err=%v", q, found, err)
	}
	history, err := h.st.ListMetrics(h.time().Add(-time.Hour))
	if err != nil || len(history) != 2 || history[0].RxBps != 1_000_000 ||
		history[1].RxBps != 1_000_000 {
		t.Fatalf("persisted rate history = %+v, err=%v; want runtime window 1000000 bps", history, err)
	}
}

type getCountersFailureStore struct {
	store.Store
	err error
}

func (s getCountersFailureStore) GetCounters(string) (store.Counters, bool, error) {
	return store.Counters{}, false, s.err
}

func TestRuntimeRateAvailabilitySurvivesLegacyCounterReadFailure(t *testing.T) {
	h := newHarness(t)
	idZero, idPositive := "aaaaaaaaaaaaaaa1", "bbbbbbbbbbbbbbb2"
	h.addClient(idZero, "10.8.1.5", "PUB1", true)
	h.addClient(idPositive, "10.8.1.6", "PUB2", true)
	if _, err := h.st.ApplyTick([]store.CounterUpdate{
		{ClientID: idZero, RXBytes: 100, TXBytes: 200},
		{ClientID: idPositive, RXBytes: 300, TXBytes: 400},
	}, h.time()); err != nil {
		t.Fatal(err)
	}

	failure := errors.New("injected GetCounters failure")
	h.svc.st = getCountersFailureStore{Store: h.st, err: failure}
	h.setCounters("PUB1", 100, 200)
	h.setCounters("PUB2", 300, 400)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 100, 200)
	h.setCounters("PUB2", 625_300, 400)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}

	snap, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]ClientMon, len(snap.Clients))
	for _, c := range snap.Clients {
		got[c.ID] = c
	}
	zero, positive := got[idZero], got[idPositive]
	if !zero.RateAvailable || zero.RuntimeUploadBps != 0 ||
		!positive.RateAvailable || positive.RuntimeUploadBps != 1_000_000 {
		t.Fatalf("runtime projection after legacy read failures: zero=%+v positive=%+v", zero, positive)
	}
	if zero.UploadBps != 0 || positive.UploadBps != 0 {
		t.Fatalf("legacy accounting projection changed: zero=%+v positive=%+v", zero, positive)
	}
	for id, want := range map[string][2]uint64{
		idZero:     {100, 200},
		idPositive: {300, 400},
	} {
		got, found, err := h.st.GetCounters(id)
		if err != nil || !found || got.RXBytes != want[0] || got.TXBytes != want[1] {
			t.Errorf("stored legacy counters for %s = %+v, found=%v err=%v; want %+v", id, got, found, err, want)
		}
	}
}

func TestTickDoesNotExposeRateForPartialRuntimeTransfer(t *testing.T) {
	h := newHarness(t)
	id := "aaaaaaaaaaaaaaa1"
	h.addClient(id, "10.8.1.5", "PUB1", true)
	h.setCounters("PUB1", 0, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}

	h.advance(5 * time.Second)
	h.fake.Transfer = ""
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r := h.svc.Rates(); !r.OK || r.RateAvailable {
		t.Fatalf("partial transfer rate state = %+v, want fresh counters but unavailable rate", r)
	}

	h.advance(5 * time.Second)
	h.fake.Transfer = "PUB1\t625000\t0\n"
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r := h.svc.Rates(); r.RateAvailable {
		t.Fatalf("recovered transfer must establish a new baseline, got %+v", r)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 1_250_000, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r := h.svc.Rates(); !r.RateAvailable || r.RxBps != 1_000_000 {
		t.Fatalf("complete recovered interval = %+v, want 1000000 bps", r)
	}
}
