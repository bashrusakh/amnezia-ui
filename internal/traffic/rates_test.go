package traffic

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/awg/awgtest"
	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/store"
)

func ratePeer(key string, rx, tx uint64) awg.PeerStatus {
	return awg.PeerStatus{PublicKey: key, RXBytes: rx, TXBytes: tx, CountersOK: true, RateCountersOK: true}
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

func TestLegacyProjectionAdvancesAcrossBackwardTime(t *testing.T) {
	h := newHarness(t)
	t0 := h.time()
	captureRate(t, h, t0, nil, ratePeer("PUB1", 100, 0))
	captureRate(t, h, t0.Add(-time.Second), nil, ratePeer("PUB1", 200, 0))
	captureRate(t, h, t0.Add(time.Second), nil, ratePeer("PUB1", 300, 0))
	if got, want := h.svc.Rates().RxBps, bitsPerSecond(100, 2*time.Second); got != want {
		t.Fatalf("backward-time legacy projection=%d, want %d", got, want)
	}
	captureRate(t, h, t0.Add(time.Second), nil, ratePeer("PUB1", 400, 0))
	if got := h.svc.Rates().RxBps; got != 0 {
		t.Fatalf("equal-time legacy projection=%d, want 0", got)
	}
}

func TestRequestResetEvidenceSurvivesFailedTick(t *testing.T) {
	h := newHarness(t)
	id := "aaaaaaaaaaaaaaa1"
	h.addClient(id, "10.8.1.5", "PUB1", true)
	if err := h.st.PutQuota(store.Quota{
		ClientID: id, LimitBytes: 10_000_000, Period: store.QuotaPeriodNone,
		PeriodStart: h.time(),
	}); err != nil {
		t.Fatal(err)
	}
	h.setCounters("PUB1", 100, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 200, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !h.svc.Rates().RateAvailable {
		t.Fatal("precondition: monotonic interval should be rateable")
	}

	// A failed real tick retains the last trustworthy baseline; the subsequent
	// real request observes a reset and must prevent the next tick bridging it.
	h.fake.Fail["awg show all"] = errors.New("injected scheduled status failure")
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 300, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	delete(h.fake.Fail, "awg show all")
	h.setCounters("PUB1", 50, 0)
	beforeRequest := h.quota(id).Used()
	if _, err := h.svc.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := h.quota(id).Used(); got != beforeRequest {
		t.Fatalf("read-only reset observation changed quota from %d to %d", beforeRequest, got)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 75, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.svc.Rates().RateAvailable || h.svc.rateSnapshot().clientOK[id] {
		t.Fatal("successful tick must not bridge across the request-observed reset")
	}
	if got := h.svc.Rates().RxBps; got != bitsPerSecond(75, 10*time.Second) {
		t.Fatalf("legacy numeric projection changed across request-only reset: got %d", got)
	}
	history, err := h.st.ListMetrics(h.time().Add(-time.Hour))
	if err != nil || len(history) != 2 || history[1].Ts != h.time() ||
		history[1].RxBps != bitsPerSecond(75, 10*time.Second) {
		t.Fatalf("legacy tick history changed: %+v err=%v", history, err)
	}
	h.advance(5 * time.Second)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !h.svc.Rates().RateAvailable || h.svc.Rates().RxBps != 0 {
		t.Fatalf("fresh zero window should recover after reset: %+v", h.svc.Rates())
	}
}

func TestTickRateEvidenceAppliedBeforeRequestCanObserveNextState(t *testing.T) {
	h := newHarness(t)
	id := "aaaaaaaaaaaaaaa1"
	h.addClient(id, "10.8.1.5", "PUB1", true)
	h.setCounters("PUB1", 100, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}

	entered, release := make(chan struct{}), make(chan struct{})
	tickSeam = func() {
		close(entered)
		<-release
	}
	t.Cleanup(func() { tickSeam = nil })
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 300, 0)
	tickDone := make(chan error, 1)
	go func() { tickDone <- h.svc.Tick(context.Background()) }()
	<-entered // Runtime.Status and rate application are complete; tick still owns ordering.

	h.setCounters("PUB1", 200, 0)
	requestDone := make(chan error, 1)
	go func() {
		_, err := h.svc.Snapshot(context.Background())
		requestDone <- err
	}()
	close(release)
	if err := <-tickDone; err != nil {
		t.Fatal(err)
	}
	if err := <-requestDone; err != nil {
		t.Fatal(err)
	}
	state := h.svc.rateSnapshot()
	if state.available || state.clientOK[id] {
		t.Fatalf("later request failed to invalidate contradictory tick evidence: %+v", state)
	}
}

func TestMatchingRequestAndTickObservationPreserveMonotonicRate(t *testing.T) {
	h := newHarness(t)
	id := "aaaaaaaaaaaaaaa1"
	h.addClient(id, "10.8.1.5", "PUB1", true)
	h.setCounters("PUB1", 0, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 625_000, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := h.svc.Rates(); !got.RateAvailable || got.RxBps != 1_000_000 {
		t.Fatalf("precondition: prior tick rate = %+v", got)
	}

	h.advance(5 * time.Second)
	h.setCounters("PUB1", 1_250_000, 0)
	entered, release := make(chan struct{}), make(chan struct{})
	tickSeam = func() { close(entered); <-release }
	t.Cleanup(func() { tickSeam = nil })
	tickDone := make(chan error, 1)
	go func() { tickDone <- h.svc.Tick(context.Background()) }()
	<-entered // scheduled status read current counters, before capture
	if _, err := h.svc.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-tickDone; err != nil {
		t.Fatal(err)
	}
	if got := h.svc.Rates(); !got.RateAvailable || got.RxBps != 1_000_000 {
		t.Fatalf("matching newer request and tick observations must preserve 1Mbps: %+v", got)
	}
	if state := h.svc.rateSnapshot(); !state.clientOK[id] ||
		state.runtimePerClient[id].UpBps != 1_000_000 {
		t.Fatalf("matching observations lost peer rate: %+v", state)
	}
}

func TestConfirmedAbsentInterfaceInvalidatesWindowUntilNewTicks(t *testing.T) {
	h := newHarness(t)
	id := "aaaaaaaaaaaaaaa1"
	h.addClient(id, "10.8.1.5", "PUB1", true)
	h.setCounters("PUB1", 0, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 625_000, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}

	entered, release := make(chan struct{}), make(chan struct{})
	tickSeam = func() { close(entered); <-release }
	t.Cleanup(func() { tickSeam = nil })
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 1_250_000, 0)
	tickDone := make(chan error, 1)
	go func() { tickDone <- h.svc.Tick(context.Background()) }()
	<-entered
	h.svc.probeInterface = func(context.Context, string, *slog.Logger) awg.Status {
		return awg.Status{Known: true}
	}
	if _, err := h.svc.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-tickDone; err != nil {
		t.Fatal(err)
	}
	if h.svc.Rates().RateAvailable || h.svc.Rates().TotalsKnown {
		t.Fatal("delayed pre-absence tick must not restore rate or total applicability")
	}
	tickSeam = nil
	for _, counter := range []uint64{1_875_000, 2_500_000} {
		h.advance(5 * time.Second)
		h.setCounters("PUB1", counter, 0)
		if err := h.svc.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}

	h.svc.probeInterface = func(context.Context, string, *slog.Logger) awg.Status {
		return awg.Status{}
	}
	if snapshot, err := h.svc.Snapshot(context.Background()); err != nil ||
		!snapshot.Totals.RateAvailable || !snapshot.Clients[0].RateAvailable {
		t.Fatalf("unknown interface probe must preserve a valid rate: snapshot=%+v err=%v", snapshot, err)
	}

	probe := awg.Status{Known: true}
	h.svc.probeInterface = func(context.Context, string, *slog.Logger) awg.Status { return probe }
	snapshot, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Totals.RateAvailable || snapshot.Clients[0].RateAvailable {
		t.Fatalf("confirmed absent interface retained a rate: %+v", snapshot)
	}
	if snapshot.Totals.RxBps != 1_000_000 || snapshot.Clients[0].UploadBps != 1_000_000 {
		t.Fatalf("legacy numeric projection changed: totals=%+v client=%+v",
			snapshot.Totals, snapshot.Clients[0])
	}
	if snapshot.Totals.TotalsKnown {
		t.Fatal("confirmed absence must mark cached totals stale without clearing legacy numbers")
	}
	for _, status := range []awg.Status{{}, {Known: true, Present: true}} {
		probe = status
		snapshot, err = h.svc.Snapshot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if snapshot.Totals.RateAvailable || snapshot.Clients[0].RateAvailable {
			t.Fatalf("unknown/present probe restored an invalidated window: probe=%+v snapshot=%+v",
				status, snapshot)
		}
	}

	h.advance(5 * time.Second)
	h.setCounters("PUB1", 1_875_000, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.svc.Rates().RateAvailable {
		t.Fatal("first tick after absence must establish a new baseline, not a rate")
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 2_500_000, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := h.svc.Rates(); !got.RateAvailable || got.RxBps != 1_000_000 {
		t.Fatalf("rate did not recover after a valid new window: %+v", got)
	}
}

func TestLegacyPerClientProjectionClearsMissingPeerOnSuccessfulTick(t *testing.T) {
	h := newHarness(t)
	id := "aaaaaaaaaaaaaaa1"
	h.addClient(id, "10.8.1.5", "PUB1", true)
	start := h.time()
	h.svc.capture(awg.RuntimeStatus{
		Peers:         []awg.PeerStatus{ratePeer("PUB1", 0, 0)},
		CountersKnown: true, RateCountersKnown: true,
	}, nil, start.Add(time.Second))
	h.svc.capture(awg.RuntimeStatus{
		Peers:         []awg.PeerStatus{ratePeer("PUB1", 100, 0)},
		CountersKnown: true, RateCountersKnown: true,
	}, []store.CounterUpdate{{ClientID: id, RXDelta: 100}}, start.Add(3*time.Second))
	if h.svc.rateSnapshot().perClient[id].UpBps == 0 {
		t.Fatal("precondition: prior successful tick has a nonzero legacy rate")
	}

	// A successful tick with no readable peer update historically produced a
	// fresh numeric projection, not the previous tick's value.
	h.svc.capture(awg.RuntimeStatus{
		Peers:         []awg.PeerStatus{ratePeer("PUB1", 200, 0)},
		CountersKnown: true, RateCountersKnown: true,
	}, nil, start.Add(5*time.Second))
	if got := h.svc.rateSnapshot().perClient[id].UpBps; got != 0 {
		t.Fatalf("missing peer retained stale legacy numeric rate %d, want zero", got)
	}
}

type delayedStatusRunner struct {
	base            awg.Runner
	mu              sync.Mutex
	calls           int
	active          int
	maxActive       int
	currentTransfer string
	started         chan struct{}
	secondStarted   chan struct{}
	release         chan struct{}
}

func (r *delayedStatusRunner) Output(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	delay := false
	statusStart, statusEnd := false, false
	if name == "awg" && len(args) == 2 && args[0] == "show" && args[1] == "all" {
		transfer, err := r.base.Output(ctx, "", "awg", "show", awg.DefaultInterface, "transfer")
		if err != nil {
			return nil, err
		}
		r.mu.Lock()
		r.calls++
		call := r.calls
		r.currentTransfer = string(transfer)
		r.active++
		statusStart = true
		if r.active > r.maxActive {
			r.maxActive = r.active
		}
		delay = call == 1
		secondStarted := r.secondStarted
		r.mu.Unlock()
		if call == 2 && secondStarted != nil {
			close(secondStarted)
		}
	}
	if name == "awg" && len(args) == 3 && args[0] == "show" && args[2] == "transfer" {
		statusEnd = true
	}
	if delay {
		close(r.started)
		select {
		case <-r.release:
		case <-ctx.Done():
			r.mu.Lock()
			r.active--
			r.mu.Unlock()
			return nil, ctx.Err()
		}
	}
	var out []byte
	var err error
	if statusEnd {
		r.mu.Lock()
		out = []byte(r.currentTransfer)
		r.mu.Unlock()
	} else {
		out, err = r.base.Output(ctx, stdin, name, args...)
	}
	if statusStart && err != nil {
		r.mu.Lock()
		r.active--
		r.mu.Unlock()
	}
	if statusEnd {
		r.mu.Lock()
		r.active--
		r.mu.Unlock()
	}
	return out, err
}

type overlapStatusRunner struct {
	base         awg.Runner
	mu           sync.Mutex
	calls        int
	requestErr   error
	ignoreCancel bool
	requestStart chan struct{}
	tickStart    chan struct{}
	requestGate  chan struct{}
	tickGate     chan struct{}
}

type reorderedTransferRunner struct {
	base          awg.Runner
	mu            sync.Mutex
	showCalls     int
	transferCalls int
	firstStarted  chan struct{}
	secondStarted chan struct{}
	releaseFirst  chan struct{}
	olderTransfer string
	newerTransfer string
}

// requestReadOrderRunner makes the first request finish its `show all`, then
// pauses its transfer command until the second request has read counters.
// The first transfer read is held until the second (older) read completes.
type requestReadOrderRunner struct {
	base        awg.Runner
	mu          sync.Mutex
	showCalls   int
	transfer    int
	firstShow   chan struct{}
	secondShow  chan struct{}
	firstRead   chan struct{}
	releaseRead chan struct{}
}

type tickRequestReadOrderRunner struct {
	base        awg.Runner
	mu          sync.Mutex
	showCalls   int
	transfers   int
	tickShow    chan struct{}
	requestShow chan struct{}
	releaseTick chan struct{}
}

// sameValueTickRequestRunner creates overlapping Runtime.Status calls whose
// request observes the old baseline and whose tick observes a newer counter.
type sameValueTickRequestRunner struct {
	base           awg.Runner
	mu             sync.Mutex
	showCalls      int
	transfers      int
	tickShow       chan struct{}
	requestShow    chan struct{}
	tickRead       chan struct{}
	releaseRead    chan struct{}
	requestRead    chan struct{}
	releaseRequest chan struct{}
	showAll        []string
	transfersOut   []string
	holdTransfer   int
}

func (r *sameValueTickRequestRunner) Output(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
	if name == "awg" && len(args) == 2 && args[0] == "show" && args[1] == "all" {
		r.mu.Lock()
		r.showCalls++
		call := r.showCalls
		r.mu.Unlock()
		if call == 1 {
			close(r.tickShow)
		} else if call == 2 {
			close(r.requestShow)
		}
		if call <= len(r.showAll) {
			return []byte(r.showAll[call-1]), nil
		}
	}
	if name == "awg" && len(args) == 3 && args[0] == "show" && args[2] == "transfer" {
		r.mu.Lock()
		r.transfers++
		call := r.transfers
		r.mu.Unlock()
		if call == 1 {
			close(r.tickRead)
			if r.releaseRead != nil {
				select {
				case <-r.releaseRead:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			if call <= len(r.transfersOut) {
				return []byte(r.transfersOut[call-1]), nil
			}
			return []byte("PUB1\t300\t0\nPUB2\t500\t0\n"), nil
		} else if call == 2 {
			holdTransfer := r.holdTransfer
			if holdTransfer == 0 {
				holdTransfer = 2
			}
			if call == holdTransfer && r.requestRead != nil {
				close(r.requestRead)
				select {
				case <-r.releaseRequest:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			if call <= len(r.transfersOut) {
				return []byte(r.transfersOut[call-1]), nil
			}
			return []byte("PUB1\t200\t0\nPUB2\t500\t0\n"), nil
		} else if call == r.holdTransfer && r.requestRead != nil {
			close(r.requestRead)
			select {
			case <-r.releaseRequest:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return []byte(r.transfersOut[call-1]), nil
		} else if call <= len(r.transfersOut) {
			return []byte(r.transfersOut[call-1]), nil
		}
	}
	return r.base.Output(ctx, stdin, name, args...)
}

func TestOverlappingOldRequestCannotValidateNewTickObservation(t *testing.T) {
	h := newHarness(t)
	id := "aaaaaaaaaaaaaaa1"
	independentID := "bbbbbbbbbbbbbbb2"
	h.addClient(id, "10.8.1.5", "PUB1", true)
	h.addClient(independentID, "10.8.1.6", "PUB2", true)
	h.setCounters("PUB1", 100, 0)
	h.setCounters("PUB2", 500, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 200, 0)
	h.setCounters("PUB2", 500, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !h.svc.Rates().RateAvailable {
		t.Fatal("precondition: prior tick interval should be rateable")
	}

	h.advance(5 * time.Second)
	runner := &sameValueTickRequestRunner{
		base: h.fake, tickShow: make(chan struct{}), requestShow: make(chan struct{}),
		tickRead: make(chan struct{}), releaseRead: make(chan struct{}),
	}
	rt := &awg.Runtime{Runner: runner, Iface: awg.DefaultInterface, ConfPath: h.confPath}
	cl, err := clients.New(clients.Options{Store: h.st, Runtime: rt, Endpoint: "vpn.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.rt, h.svc.cl = rt, cl

	tickDone := make(chan error, 1)
	go func() { tickDone <- h.svc.Tick(context.Background()) }()
	<-runner.tickShow
	<-runner.tickRead // tick observed 300, but Runtime.Status has not returned yet
	requestDone := make(chan error, 1)
	go func() {
		_, err := h.svc.Snapshot(context.Background())
		requestDone <- err
	}()
	<-runner.requestShow
	if err := <-requestDone; err != nil {
		t.Fatal(err)
	}
	if got := h.svc.Rates().RateAvailable; got {
		t.Fatal("request overlapping a tick must not retain an applicable aggregate claim")
	}
	close(runner.releaseRead)
	if err := <-tickDone; err != nil {
		t.Fatal(err)
	}
	state := h.svc.rateSnapshot()
	if h.svc.Rates().RateAvailable || state.clientOK[id] {
		t.Fatalf("200 request then 300 tick has unknown order; rates=%+v clientOK=%v",
			h.svc.Rates(), state.clientOK)
	}
	if !state.clientOK[independentID] || state.runtimePerClient[independentID].UpBps != 0 {
		t.Fatal("unchanged independent peer must retain its measured-zero rate")
	}

	h.advance(5 * time.Second)
	h.setCounters("PUB1", 400, 0)
	h.setCounters("PUB2", 500, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.svc.rateSnapshot().clientOK[id] || !h.svc.rateSnapshot().clientOK[independentID] {
		t.Fatal("first clean observation must keep affected peer unavailable and independent peer valid")
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 500, 0)
	h.setCounters("PUB2", 500, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !h.svc.rateSnapshot().clientOK[id] ||
		h.svc.rateSnapshot().runtimePerClient[id].UpBps != bitsPerSecond(100, 5*time.Second) {
		t.Fatal("affected peer should recover after a clean monotonic interval")
	}
}

func TestOverlappingOldRequestCompletedAfterTickStillInvalidatesClaim(t *testing.T) {
	h := newHarness(t)
	id := "aaaaaaaaaaaaaaa1"
	h.addClient(id, "10.8.1.5", "PUB1", true)
	h.setCounters("PUB1", 100, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 200, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !h.svc.Rates().RateAvailable {
		t.Fatal("precondition: prior interval must be rateable")
	}
	h.advance(5 * time.Second)
	runner := &sameValueTickRequestRunner{
		base: h.fake, tickShow: make(chan struct{}), requestShow: make(chan struct{}),
		tickRead: make(chan struct{}), releaseRead: make(chan struct{}), requestRead: make(chan struct{}),
		releaseRequest: make(chan struct{}),
		transfersOut:   []string{"PUB1\t1250000\t0\n", "PUB1\t1875000\t0\n"},
	}
	rt := &awg.Runtime{Runner: runner, Iface: awg.DefaultInterface, ConfPath: h.confPath}
	cl, err := clients.New(clients.Options{Store: h.st, Runtime: rt, Endpoint: "vpn.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.rt, h.svc.cl = rt, cl
	tickDone := make(chan error, 1)
	go func() { tickDone <- h.svc.Tick(context.Background()) }()
	<-runner.tickRead
	requestDone := make(chan error, 1)
	go func() {
		_, err := h.svc.Snapshot(context.Background())
		requestDone <- err
	}()
	<-runner.requestRead // request read 1.875m but has not completed its status call
	close(runner.releaseRead)
	if err := <-tickDone; err != nil {
		t.Fatal(err)
	}
	close(runner.releaseRequest)
	if err := <-requestDone; err != nil {
		t.Fatal(err)
	}
	state := h.svc.rateSnapshot()
	if h.svc.Rates().RateAvailable || h.svc.Rates().TotalsKnown || state.clientOK[id] {
		t.Fatalf("1.875m request completed after 1.25m tick must stale totals and invalidate unknown ordering: %+v",
			h.svc.Rates())
	}
}

func (r *tickRequestReadOrderRunner) Output(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
	if name == "awg" && len(args) == 2 && args[0] == "show" && args[1] == "all" {
		r.mu.Lock()
		r.showCalls++
		call := r.showCalls
		r.mu.Unlock()
		switch call {
		case 1:
			close(r.tickShow)
			select {
			case <-r.releaseTick:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		case 2:
			close(r.requestShow)
		}
	}
	if name == "awg" && len(args) == 3 && args[0] == "show" && args[2] == "transfer" {
		r.mu.Lock()
		r.transfers++
		call := r.transfers
		r.mu.Unlock()
		if call == 1 {
			return []byte("PUB1\t250\t0\n"), nil
		}
		if call == 2 {
			return []byte("PUB1\t300\t0\n"), nil
		}
	}
	return r.base.Output(ctx, stdin, name, args...)
}

func (r *requestReadOrderRunner) Output(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
	if name == "awg" && len(args) == 2 && args[0] == "show" && args[1] == "all" {
		r.mu.Lock()
		r.showCalls++
		call := r.showCalls
		r.mu.Unlock()
		if call == 1 {
			close(r.firstShow)
		}
		if call == 2 {
			close(r.secondShow)
		}
	}
	if name == "awg" && len(args) == 3 && args[0] == "show" && args[2] == "transfer" {
		r.mu.Lock()
		r.transfer++
		call := r.transfer
		r.mu.Unlock()
		switch call {
		case 1:
			select {
			case <-r.secondShow:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return []byte("PUB1\t250\t0\nPUB2\t500\t0\n"), nil
		case 2:
			close(r.firstRead)
			select {
			case <-r.releaseRead:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return []byte("PUB1\t300\t0\nPUB2\t500\t0\n"), nil
		}
	}
	return r.base.Output(ctx, stdin, name, args...)
}

func TestRequestReadsOutOfStartOrderCannotConfirmRate(t *testing.T) {
	h := newHarness(t)
	idA, idB := "aaaaaaaaaaaaaaa1", "bbbbbbbbbbbbbbb2"
	h.addClient(idA, "10.8.1.5", "PUB1", true)
	h.addClient(idB, "10.8.1.6", "PUB2", true)
	h.setCounters("PUB1", 100, 0)
	h.setCounters("PUB2", 500, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 200, 0)
	h.setCounters("PUB2", 500, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !h.svc.Rates().RateAvailable {
		t.Fatal("precondition: tick interval should establish a rate")
	}

	runner := &requestReadOrderRunner{
		base: h.fake, firstShow: make(chan struct{}), secondShow: make(chan struct{}), firstRead: make(chan struct{}),
		releaseRead: make(chan struct{}),
	}
	rt := &awg.Runtime{Runner: runner, Iface: awg.DefaultInterface, ConfPath: h.confPath}
	cl, err := clients.New(clients.Options{Store: h.st, Runtime: rt, Endpoint: "vpn.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.rt, h.svc.cl = rt, cl

	completed := make(chan error, 2)
	go func() { _, err := h.svc.Snapshot(context.Background()); completed <- err }()
	<-runner.firstShow
	go func() { _, err := h.svc.Snapshot(context.Background()); completed <- err }()
	<-runner.firstRead // second request reads 300 first, but has not returned it
	if err := <-completed; err != nil {
		t.Fatal(err)
	}
	close(runner.releaseRead)
	if err := <-completed; err != nil {
		t.Fatal(err)
	}
	if h.svc.Rates().RateAvailable {
		t.Fatal("different overlapping AWG reads with unknown order cannot confirm a rate")
	}
	snapshot := h.svc.rateSnapshot()
	if !snapshot.clientOK[idB] || snapshot.runtimePerClient[idB].UpBps != 0 {
		t.Fatal("unchanged independent peer must retain its measured-zero rate")
	}
}

func TestRequestTransferReadBeforeTickTransferCannotConfirmWindow(t *testing.T) {
	h := newHarness(t)
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	h.setCounters("PUB1", 100, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 200, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !h.svc.Rates().RateAvailable {
		t.Fatal("precondition: tick interval should establish a rate")
	}

	runner := &tickRequestReadOrderRunner{
		base: h.fake, tickShow: make(chan struct{}), requestShow: make(chan struct{}),
		releaseTick: make(chan struct{}),
	}
	rt := &awg.Runtime{Runner: runner, Iface: awg.DefaultInterface, ConfPath: h.confPath}
	cl, err := clients.New(clients.Options{Store: h.st, Runtime: rt, Endpoint: "vpn.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.rt, h.svc.cl = rt, cl
	tickDone := make(chan error, 1)
	go func() { tickDone <- h.svc.Tick(context.Background()) }()
	<-runner.tickShow
	requestDone := make(chan error, 1)
	go func() {
		_, err := h.svc.Snapshot(context.Background())
		requestDone <- err
	}()
	<-runner.requestShow
	if err := <-requestDone; err != nil {
		t.Fatal(err)
	}
	close(runner.releaseTick)
	if err := <-tickDone; err != nil {
		t.Fatal(err)
	}
	if h.svc.Rates().RateAvailable {
		t.Fatal("request transfer read before the overlapping tick read cannot confirm a rate window")
	}
}

func (r *reorderedTransferRunner) Output(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
	if name == "awg" && len(args) == 2 && args[0] == "show" && args[1] == "all" {
		r.mu.Lock()
		r.showCalls++
		call := r.showCalls
		r.mu.Unlock()
		if call == 1 {
			close(r.firstStarted)
			select {
			case <-r.releaseFirst:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		} else if call == 2 {
			close(r.secondStarted)
		}
	}
	if name == "awg" && len(args) == 3 && args[0] == "show" && args[2] == "transfer" {
		r.mu.Lock()
		r.transferCalls++
		call := r.transferCalls
		r.mu.Unlock()
		if call == 1 {
			return []byte(r.newerTransfer), nil
		}
		if call == 2 {
			return []byte(r.olderTransfer), nil
		}
	}
	return r.base.Output(ctx, stdin, name, args...)
}

func (r *overlapStatusRunner) Output(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
	if name == "awg" && len(args) == 2 && args[0] == "show" && args[1] == "all" {
		r.mu.Lock()
		r.calls++
		call := r.calls
		r.mu.Unlock()
		switch call {
		case 1:
			close(r.requestStart)
			if r.ignoreCancel {
				<-r.requestGate
			} else {
				select {
				case <-r.requestGate:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			if r.requestErr != nil {
				return nil, r.requestErr
			}
		case 2:
			close(r.tickStart)
			select {
			case <-r.tickGate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	return r.base.Output(ctx, stdin, name, args...)
}

func TestTickAndRequestProbeFailureCancellationRecovery(t *testing.T) {
	for _, tc := range []struct {
		name         string
		cancel       bool
		ignoreCancel bool
		requestErr   error
	}{
		{name: "runner error", requestErr: errors.New("injected request probe failure")},
		{name: "canceled runner returns late", cancel: true, ignoreCancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			id := "aaaaaaaaaaaaaaa1"
			h.addClient(id, "10.8.1.5", "PUB1", true)
			if err := h.st.PutQuota(store.Quota{
				ClientID: id, LimitBytes: 10_000_000, Period: store.QuotaPeriodNone,
				PeriodStart: h.time(),
			}); err != nil {
				t.Fatal(err)
			}
			h.setCounters("PUB1", 0, 0)
			if err := h.svc.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			h.advance(time.Second)
			h.setCounters("PUB1", 100, 0)
			runner := &overlapStatusRunner{
				base: h.fake, requestErr: tc.requestErr, ignoreCancel: tc.ignoreCancel,
				requestStart: make(chan struct{}), tickStart: make(chan struct{}),
				requestGate: make(chan struct{}), tickGate: make(chan struct{}),
			}
			close(runner.tickGate)
			rt := &awg.Runtime{Runner: runner, Iface: awg.DefaultInterface, ConfPath: h.confPath}
			cl, err := clients.New(clients.Options{Store: h.st, Runtime: rt, Endpoint: "vpn.example.test"})
			if err != nil {
				t.Fatal(err)
			}
			h.svc.rt, h.svc.cl = rt, cl
			ctx, cancel := context.WithCancel(context.Background())
			request := make(chan error, 1)
			go func() {
				_, err := h.svc.Snapshot(ctx)
				request <- err
			}()
			<-runner.requestStart
			if tc.cancel {
				cancel()
			}
			h.setCounters("PUB1", 625_000, 0)
			tick := make(chan error, 1)
			go func() { tick <- h.svc.Tick(context.Background()) }()
			select {
			case err := <-tick:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("request error/cancellation blocked scheduled accounting")
			}
			quota, found, err := h.st.GetQuota(id)
			if err != nil || !found || quota.UsedRX != 625_000 {
				t.Fatalf("tick accounting while request unresolved: quota=%+v found=%v err=%v",
					quota, found, err)
			}
			if tc.cancel {
				select {
				case <-request:
					t.Fatal("canceled runner returned before its blocked command actually ended")
				case <-time.After(25 * time.Millisecond):
				}
			} else {
				close(runner.requestGate)
			}
			if tc.cancel {
				close(runner.requestGate)
			}
			if err := <-request; err != nil {
				t.Fatalf("partial request response after probe failure: %v", err)
			}
			cancel()
			h.svc.mu.Lock()
			pending, active := h.svc.overlapPending, h.svc.requestProbes
			h.svc.mu.Unlock()
			if pending || active != 0 {
				t.Fatalf("probe lifecycle not recovered: overlap=%v active=%d", pending, active)
			}
			h.advance(time.Second)
			h.setCounters("PUB1", 1_250_000, 0)
			if err := h.svc.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := h.svc.Rates(); !got.RateAvailable || got.RXBytes != 1_250_000 {
				t.Fatalf("later scheduled tick did not recover: %+v", got)
			}
		})
	}
}

func TestBlockedRequestDoesNotBlockTickAndPreservesPreProbeTime(t *testing.T) {
	h := newHarness(t)
	id := "aaaaaaaaaaaaaaa1"
	h.mu.Lock()
	h.now = time.Date(2026, 11, 24, 23, 59, 58, 0, time.UTC)
	h.mu.Unlock()
	h.addClient(id, "10.8.1.5", "PUB1", true)
	periodStart := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	if err := h.st.PutQuota(store.Quota{
		ClientID: id, LimitBytes: 10_000_000, Period: store.QuotaPeriodDaily,
		PeriodStart: periodStart, UsedRX: 500,
	}); err != nil {
		t.Fatal(err)
	}
	h.setCounters("PUB1", 0, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(time.Second)
	probeTime := h.time()

	runner := &overlapStatusRunner{
		base: h.fake, requestStart: make(chan struct{}), tickStart: make(chan struct{}),
		requestGate: make(chan struct{}), tickGate: make(chan struct{}),
	}
	rt := &awg.Runtime{Runner: runner, Iface: awg.DefaultInterface, ConfPath: h.confPath}
	cl, err := clients.New(clients.Options{Store: h.st, Runtime: rt, Endpoint: "vpn.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.rt, h.svc.cl = rt, cl
	request := make(chan error, 1)
	go func() {
		_, err := h.svc.Snapshot(context.Background())
		request <- err
	}()
	<-runner.requestStart

	h.setCounters("PUB1", 625_000, 0)
	tick := make(chan error, 1)
	go func() { tick <- h.svc.Tick(context.Background()) }()
	select {
	case <-runner.tickStart:
	case <-time.After(time.Second):
		close(runner.requestGate)
		<-request
		<-tick
		t.Fatal("scheduled tick did not enter Runtime.Status while request probe was blocked")
	}
	h.advance(2 * time.Second) // the probe completes after daily rollover
	close(runner.tickGate)
	select {
	case err := <-tick:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("tick did not finish while only the request probe remained blocked")
	}

	quota, found, err := h.st.GetQuota(id)
	if err != nil || !found {
		t.Fatalf("quota read: found=%v err=%v", found, err)
	}
	if quota.UsedRX != 625_500 || !quota.PeriodStart.Equal(periodStart) {
		t.Fatalf("tick must account using its pre-probe time %v: quota=%+v", probeTime, quota)
	}
	metrics, err := h.st.ListMetrics(probeTime.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(metrics) != 1 || !metrics[0].Ts.Equal(probeTime) {
		t.Fatalf("history must use tick pre-probe time %v, got %+v", probeTime, metrics)
	}
	if metrics[0].RxBps != bitsPerSecond(625_000, time.Second) {
		t.Fatalf("history projection = %+v", metrics[0])
	}

	close(runner.requestGate)
	if err := <-request; err != nil {
		t.Fatal(err)
	}
}

func TestExpiredRequestDoesNotStartRunnerOrRetainProbeState(t *testing.T) {
	h := newHarness(t)
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	h.setCounters("PUB1", 0, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 625_000, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	runner := &delayedStatusRunner{base: h.fake, started: make(chan struct{}), release: make(chan struct{})}
	rt := &awg.Runtime{Runner: runner, Iface: awg.DefaultInterface, ConfPath: h.confPath}
	cl, err := clients.New(clients.Options{Store: h.st, Runtime: rt, Endpoint: "vpn.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.rt, h.svc.cl = rt, cl

	first := make(chan error, 1)
	go func() {
		_, err := h.svc.Snapshot(context.Background())
		first <- err
	}()
	<-runner.started
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	defer cancel()
	startedAt := time.Now()
	snapshot, err := h.svc.Snapshot(ctx)
	elapsed := time.Since(startedAt)
	if err != nil {
		t.Fatalf("timed-out waiter should preserve partial snapshot: %v", err)
	}
	if elapsed > time.Second {
		t.Fatalf("waiter cancellation took %s, want prompt cancellation", elapsed)
	}
	if snapshot.RuntimeOK || snapshot.Totals.RateAvailable {
		t.Fatalf("expired request must not present cached rate as current: %+v", snapshot.Totals)
	}
	if snapshot.Totals.RxBps != 1_000_000 {
		t.Fatalf("legacy numeric projection changed on request timeout: %+v", snapshot.Totals)
	}
	runner.mu.Lock()
	calls := runner.calls
	runner.mu.Unlock()
	if calls != 1 {
		t.Fatalf("cancelled waiter issued %d AWG status probes, want only active probe", calls)
	}
	close(runner.release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Snapshot(context.Background()); err != nil {
		t.Fatalf("fresh request after release: %v", err)
	}
}

func TestCancelledActiveStatusProbeReleasesObservationOwnership(t *testing.T) {
	h := newHarness(t)
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	h.setCounters("PUB1", 0, 0)
	runner := &delayedStatusRunner{
		base: h.fake, started: make(chan struct{}), secondStarted: make(chan struct{}),
		release: make(chan struct{}),
	}
	rt := &awg.Runtime{Runner: runner, Iface: awg.DefaultInterface, ConfPath: h.confPath}
	cl, err := clients.New(clients.Options{Store: h.st, Runtime: rt, Endpoint: "vpn.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.rt, h.svc.cl = rt, cl

	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() {
		_, err := h.svc.Snapshot(ctx)
		first <- err
	}()
	<-runner.started
	cancel()
	if err := <-first; err != nil {
		t.Fatalf("cancelled active probe should preserve partial snapshot: %v", err)
	}
	close(runner.release)
	if _, err := h.svc.Snapshot(context.Background()); err != nil {
		t.Fatalf("fresh request after active cancellation: %v", err)
	}
	runner.mu.Lock()
	maxActive := runner.maxActive
	runner.mu.Unlock()
	if maxActive != 1 {
		t.Fatalf("active status overlap=%d, want 1", maxActive)
	}
}

func TestConcurrentRuntimeStatusRequestsApplyEvidenceInProbeOrder(t *testing.T) {
	h := newHarness(t)
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	h.setCounters("PUB1", 0, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 625_000, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !h.svc.Rates().RateAvailable {
		t.Fatal("precondition: tick must establish a current rate window")
	}
	h.setCounters("PUB1", 750_000, 0)

	runner := &delayedStatusRunner{
		base: h.fake, started: make(chan struct{}), secondStarted: make(chan struct{}),
		release: make(chan struct{}),
	}
	rt := &awg.Runtime{Runner: runner, Iface: awg.DefaultInterface, ConfPath: h.confPath}
	cl, err := clients.New(clients.Options{Store: h.st, Runtime: rt, Endpoint: "vpn.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.rt, h.svc.cl = rt, cl

	first := make(chan error, 1)
	go func() {
		_, err := h.svc.Snapshot(context.Background())
		first <- err
	}()
	<-runner.started
	second := make(chan error, 1)
	go func() {
		_, err := h.svc.Snapshot(context.Background())
		second <- err
	}()
	<-runner.secondStarted
	close(runner.release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	runner.mu.Lock()
	maxActive, calls := runner.maxActive, runner.calls
	runner.mu.Unlock()
	if maxActive != 2 || calls != 2 {
		t.Fatalf("overlapping status runner active=%d calls=%d, want max active 2 and two observations", maxActive, calls)
	}
	if !h.svc.Rates().RateAvailable {
		t.Fatal("overlapping identical observations must preserve valid rate evidence")
	}
}

func TestDelayedResetObservationIsAppliedBeforeLaterRequestProbe(t *testing.T) {
	h := newHarness(t)
	id := "aaaaaaaaaaaaaaa1"
	h.addClient(id, "10.8.1.5", "PUB1", true)
	h.setCounters("PUB1", 100, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 200, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !h.svc.Rates().RateAvailable {
		t.Fatal("precondition: monotonic ticks establish applicable rate")
	}

	runner := &reorderedTransferRunner{
		base: h.fake, firstStarted: make(chan struct{}), secondStarted: make(chan struct{}),
		releaseFirst:  make(chan struct{}),
		olderTransfer: "PUB1\t50\t0\n", newerTransfer: "PUB1\t200\t0\n",
	}
	rt := &awg.Runtime{Runner: runner, Iface: awg.DefaultInterface, ConfPath: h.confPath}
	cl, err := clients.New(clients.Options{Store: h.st, Runtime: rt, Endpoint: "vpn.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.rt, h.svc.cl = rt, cl
	first := make(chan error, 1)
	go func() {
		_, err := h.svc.Snapshot(context.Background())
		first <- err
	}()
	<-runner.firstStarted // old 50 observation is deliberately delayed before completion

	second := make(chan error, 1)
	go func() {
		_, err := h.svc.Snapshot(context.Background())
		second <- err
	}()
	<-runner.secondStarted
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	if h.svc.Rates().RateAvailable {
		t.Fatal("overlapping observations with unresolved completion must not present a rate")
	}
	close(runner.releaseFirst)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if h.svc.Rates().RateAvailable || h.svc.rateSnapshot().clientOK[id] {
		t.Fatal("late 50 result must invalidate 100→50→200 evidence without replacing newer 200 observation")
	}
	if got := h.svc.rateSnapshot().observedPeers["PUB1"].rx; got != 200 {
		t.Fatalf("late result rolled observation evidence backward to %d, want newest 200", got)
	}
}

func TestSerializedTicksPreserveHistoryCadenceAndProjection(t *testing.T) {
	h := newHarness(t)
	id := "aaaaaaaaaaaaaaa1"
	h.addClient(id, "10.8.1.5", "PUB1", true)
	if err := h.st.PutQuota(store.Quota{
		ClientID: id, LimitBytes: 10_000_000, Period: store.QuotaPeriodNone,
		PeriodStart: h.time(),
	}); err != nil {
		t.Fatal(err)
	}
	h.setCounters("PUB1", 0, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}

	runner := &delayedStatusRunner{
		base: h.fake, started: make(chan struct{}), secondStarted: make(chan struct{}),
		release: make(chan struct{}),
	}
	h.svc.rt = &awg.Runtime{Runner: runner, Iface: awg.DefaultInterface, ConfPath: h.confPath}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 625_000, 0)

	first := make(chan error, 1)
	go func() { first <- h.svc.Tick(context.Background()) }()
	<-runner.started
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 1_250_000, 0)
	second := make(chan error, 1)
	go func() { second <- h.svc.Tick(context.Background()) }()
	close(runner.release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	<-runner.secondStarted
	if err := <-second; err != nil {
		t.Fatal(err)
	}

	quota, _, err := h.st.GetQuota(id)
	if err != nil || quota.UsedRX != 1_250_000 {
		t.Fatalf("concurrent tick quota accounting = %+v err=%v, want exactly 1.25MB RX", quota, err)
	}
	counters, found, err := h.st.GetCounters(id)
	if err != nil || !found || counters.RXBytes != 1_250_000 {
		t.Fatalf("concurrent tick counter baseline = %+v found=%v err=%v", counters, found, err)
	}
	history, err := h.st.ListMetrics(h.time().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || !history[0].Ts.Equal(h.time().Add(-5*time.Second)) ||
		!history[1].Ts.Equal(h.time()) || history[0].RxBps != 1_000_000 || history[1].RxBps != 1_000_000 {
		t.Fatalf("history after serialized ticks = %+v, want ordered 1Mbps points at t+5s and t+10s", history)
	}

	h.advance(5 * time.Second)
	h.setCounters("PUB1", 1_875_000, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	history, err = h.st.ListMetrics(h.time().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	quota, _, err = h.st.GetQuota(id)
	if err != nil || quota.UsedRX != 1_875_000 {
		t.Fatalf("follow-up tick quota accounting = %+v err=%v", quota, err)
	}
	if len(history) != 3 || history[2].Ts != h.time() || history[2].RxBps != 1_000_000 {
		t.Fatalf("history cadence/projection after later tick = %+v; want third 1Mbps point", history)
	}
}

func TestRequestWaitingForTickPreservesLegacyHistory(t *testing.T) {
	h := newHarness(t)
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	h.setCounters("PUB1", 0, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}

	runner := &delayedStatusRunner{base: h.fake, started: make(chan struct{}), release: make(chan struct{})}
	rt := &awg.Runtime{Runner: runner, Iface: awg.DefaultInterface, ConfPath: h.confPath}
	cl, err := clients.New(clients.Options{Store: h.st, Runtime: rt, Endpoint: "vpn.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.rt, h.svc.cl = rt, cl
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 625_000, 0)
	tick := make(chan error, 1)
	go func() { tick <- h.svc.Tick(context.Background()) }()
	<-runner.started
	snapshotDone := make(chan error, 1)
	go func() {
		_, err := h.svc.Snapshot(context.Background())
		snapshotDone <- err
	}()
	close(runner.release)
	if err := <-tick; err != nil {
		t.Fatal(err)
	}
	if err := <-snapshotDone; err != nil {
		t.Fatal(err)
	}
	snapshot, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Totals.RxBps != 1_000_000 || len(snapshot.Clients) != 1 ||
		snapshot.Clients[0].UploadBps != 1_000_000 {
		t.Fatalf("legacy Monitoring numeric projection after overlap = totals %+v clients %+v; want 1Mbps",
			snapshot.Totals, snapshot.Clients)
	}

	history, err := h.st.ListMetrics(h.time().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].Ts != h.time() || history[0].RxBps != 1_000_000 {
		t.Fatalf("successful tick history after overlapping request = %+v, want one current 1Mbps point", history)
	}
}

func TestRequestObservationMakesLaterTickResetUnavailable(t *testing.T) {
	h := newHarness(t)
	id := "aaaaaaaaaaaaaaa1"
	independentID := "aaaaaaaaaaaaaaa2"
	h.addClient(id, "10.8.1.5", "PUB1", true)
	h.addClient(independentID, "10.8.1.6", "PUB2", true)
	h.setCounters("PUB1", 100, 0)
	h.setCounters("PUB2", 500, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}

	// This is the real read-only request path: it observes 200 after the tick's
	// 100 baseline and must become the newest evidence for subsequent ordering.
	h.setCounters("PUB1", 200, 0)
	if _, err := h.svc.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.svc.rateSnapshot().observedPeers["PUB1"].rx != 200 {
		t.Fatal("request did not advance ordered peer observation")
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 150, 0)
	h.setCounters("PUB2", 500, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := h.svc.Rates(); got.RateAvailable {
		t.Fatalf("reset contradicted the newer request observation but rate remained available: %+v", got)
	}
	if _, ok := h.svc.rateSnapshot().clientOK[id]; ok {
		t.Fatal("reset peer rate must be unavailable")
	}
	if !h.svc.rateSnapshot().clientOK[independentID] ||
		h.svc.rateSnapshot().runtimePerClient[independentID].UpBps != 0 {
		t.Fatal("independent peer must retain its genuine measured zero")
	}
}

func TestFirstOverlappedRequestCannotBecomeRateBaseline(t *testing.T) {
	h := newHarness(t)
	id := "aaaaaaaaaaaaaaa1"
	h.addClient(id, "10.8.1.5", "PUB1", true)
	h.svc.tickProbe = true
	h.svc.overlapPeers = map[string]rateCounter{"PUB1": {rx: 200, client: id}}
	h.svc.tickProbe = false
	captureRate(t, h, h.time(), nil, ratePeer("PUB1", 100, 0))
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 250, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.svc.Rates().RateAvailable || h.svc.rateSnapshot().clientOK[id] {
		t.Fatal("overlapped first baseline must stay unavailable")
	}
}

func TestIncompleteOverlappedMembershipInvalidatesAggregateNotValidPeers(t *testing.T) {
	h := newHarness(t)
	idA, idB := "aaaaaaaaaaaaaaa1", "bbbbbbbbbbbbbbb2"
	h.addClient(idA, "10.8.1.5", "PUB1", true)
	h.addClient(idB, "10.8.1.6", "PUB2", true)
	captureRate(t, h, h.time(), nil, ratePeer("PUB1", 100, 0), ratePeer("PUB2", 500, 0))
	h.advance(5 * time.Second)
	captureRate(t, h, h.time(), nil, ratePeer("PUB1", 150, 0), ratePeer("PUB2", 500, 0))

	h.svc.mu.Lock()
	h.svc.tickProbe = true
	h.svc.mu.Unlock()
	probe := h.svc.beginRequestProbe()
	h.svc.endRequestProbe(probe, clients.ListResult{
		RuntimeOK: true,
		Status: awg.RuntimeStatus{
			Peers:         []awg.PeerStatus{{PublicKey: "PUB1", RXBytes: 150, CountersOK: true, RateCountersOK: true}},
			CountersKnown: true, RateCountersKnown: false,
		},
	}, nil)
	h.svc.mu.Lock()
	h.svc.tickProbe = false
	h.svc.mu.Unlock()

	h.advance(5 * time.Second)
	captureRate(t, h, h.time(), nil, ratePeer("PUB1", 200, 0), ratePeer("PUB2", 500, 0))
	rates := h.svc.rateSnapshot()
	if rates.available || rates.windowOK {
		t.Fatal("partial overlap membership must not certify aggregate rate")
	}
	if h.svc.Rates().TotalsKnown {
		t.Fatal("partial overlap membership must mark the aggregate total stale")
	}
	if rates.clientOK[idA] || !rates.clientOK[idB] || rates.runtimePerClient[idB].UpBps != 0 {
		t.Fatalf("partial membership discarded independently valid rates: %+v", rates.runtimePerClient)
	}
}

// Regression: two overlapping request probes while `transfer` fails but `show
// all` succeeds must not panic writing nil sample maps before the first capture.
func TestOverlappingProbesWithUnknownCountersBeforeFirstCaptureDoNotPanic(t *testing.T) {
	h := newHarness(t)
	id := "aaaaaaaaaaaaaaa1"
	h.addClient(id, "10.8.1.5", "PUB1", true)
	h.fake.Fail[awgtest.KeyOf("awg", "show", awg.DefaultInterface, "transfer")] =
		errors.New("transfer unavailable")
	inflight := h.svc.beginRequestProbe()
	list, err := h.svc.cl.List(context.Background())
	if err != nil || !list.RuntimeOK || list.Status.RateCountersKnown {
		t.Fatalf("precondition: show all ok while counters unknown: err=%v status=%+v", err, list.Status)
	}
	h.svc.ClientStatus(context.Background()) // second poll overlaps through the real entry
	h.svc.endRequestProbe(inflight, list, err)
	checkRateState(t, h, false, map[string]bool{id: false})
}

func TestFirstTickRequestOverlapPreservesUnknownPeerOrdering(t *testing.T) {
	for _, tc := range []struct {
		name         string
		holdTransfer int
	}{
		{"A/B request completes last", 2},
		{"A/B request completes first", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			id, independentID := "aaaaaaaaaaaaaaa1", "bbbbbbbbbbbbbbb2"
			h.addClient(id, "10.8.1.5", "PUB1", true)
			h.addClient(independentID, "10.8.1.6", "PUB2", true)
			runner := &sameValueTickRequestRunner{
				base: h.fake, tickShow: make(chan struct{}), requestShow: make(chan struct{}),
				tickRead: make(chan struct{}), releaseRead: make(chan struct{}),
				requestRead: make(chan struct{}), releaseRequest: make(chan struct{}),
				holdTransfer: tc.holdTransfer,
				showAll: []string{
					"interface: awg0\n\npeer: PUB1\n\npeer: PUB2\n",
					"interface: awg0\n\npeer: PUB1\n\npeer: PUB2\n",
					"interface: awg0\n\npeer: PUB2\n",
				},
				transfersOut: []string{
					"PUB1\t100\t0\nPUB2\t500\t0\n",
					"PUB1\t100\t0\nPUB2\t500\t0\n",
					"PUB2\t500\t0\n",
				},
			}
			rt := &awg.Runtime{Runner: runner, Iface: awg.DefaultInterface, ConfPath: h.confPath}
			cl, err := clients.New(clients.Options{Store: h.st, Runtime: rt, Endpoint: "vpn.example.test"})
			if err != nil {
				t.Fatal(err)
			}
			h.svc.rt, h.svc.cl = rt, cl
			if !h.svc.sample.at.IsZero() {
				t.Fatal("precondition: no prior rate sample")
			}

			tickDone := make(chan error, 1)
			go func() { tickDone <- h.svc.Tick(context.Background()) }()
			<-runner.tickRead // hold the first tick after both real AWG commands
			request := func(wantPresent bool) error {
				snapshot, err := h.svc.Snapshot(context.Background())
				if err != nil || !snapshot.RuntimeOK || len(snapshot.Clients) != 2 ||
					snapshot.Clients[0].PeerPresent != wantPresent || !snapshot.Clients[1].PeerPresent {
					return errors.New("request did not preserve the expected A/B membership")
				}
				if snapshot.Clients[1].UploadBytes != 500 ||
					(wantPresent && snapshot.Clients[0].UploadBytes != 100) {
					return errors.New("request counters did not match the observed membership")
				}
				return nil
			}
			first := make(chan error, 1)
			go func() { first <- request(true) }()
			if tc.holdTransfer == 2 {
				<-runner.requestRead
			} else if err := <-first; err != nil {
				t.Fatal(err)
			}
			second := make(chan error, 1)
			go func() { second <- request(false) }()
			<-runner.requestRead
			if tc.holdTransfer == 2 {
				if err := <-second; err != nil {
					t.Fatal(err)
				}
				close(runner.releaseRequest)
				if err := <-first; err != nil {
					t.Fatal(err)
				}
			} else {
				close(runner.releaseRequest)
				if err := <-second; err != nil {
					t.Fatal(err)
				}
			}
			close(runner.releaseRead)
			if err := <-tickDone; err != nil {
				t.Fatal(err)
			}
			if got := h.svc.rateSnapshot().peers; got["PUB1"].rx != 100 || got["PUB2"].rx != 500 {
				t.Fatalf("first tick baseline = %+v, want the same A=100/B=500 counters", got)
			}

			h.setCounters("PUB1", 100, 0)
			h.setCounters("PUB2", 500, 0)
			h.advance(5 * time.Second)
			if err := h.svc.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			state := h.svc.rateSnapshot()
			if h.svc.Rates().RateAvailable || state.clientOK[id] {
				t.Fatalf("first later tick must not certify across contradictory membership: rates=%+v state=%+v",
					h.svc.Rates(), state)
			}
			if !state.clientOK[independentID] || state.runtimePerClient[independentID].UpBps != 0 {
				t.Fatalf("independent peer must retain its measured zero: state=%+v rates=%+v", state, h.svc.Rates())
			}
			h.setCounters("PUB1", 150, 0)
			h.setCounters("PUB2", 500, 0)
			h.advance(5 * time.Second)
			if err := h.svc.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			if !h.svc.rateSnapshot().clientOK[id] {
				t.Fatal("peer must recover after clean intervals")
			}
		})
	}
}

func TestCancelledTickWaitingForOwnerDoesNotMarkSampleStale(t *testing.T) {
	h := newHarness(t)
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	captureRate(t, h, h.time(), nil, ratePeer("PUB1", 1, 0))
	h.advance(5 * time.Second)
	captureRate(t, h, h.time(), nil, ratePeer("PUB1", 2, 0))
	if !h.svc.Rates().RateAvailable {
		t.Fatal("precondition: sample should be available")
	}
	h.svc.tickGate <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = h.svc.Tick(ctx)
	if !h.svc.Rates().OK || !h.svc.Rates().RateAvailable {
		t.Fatal("non-owner cancellation changed the owner's sample")
	}
}

func TestLegacyProjectionAdvancesAtEqualTimestamp(t *testing.T) {
	h := newHarness(t)
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	now := h.time()
	captureRate(t, h, now, nil, ratePeer("PUB1", 100, 0))
	captureRate(t, h, now, nil, ratePeer("PUB1", 200, 0))
	captureRate(t, h, now.Add(time.Second), nil, ratePeer("PUB1", 300, 0))
	if got, want := h.svc.Rates().RxBps, 800; got != uint64(want) {
		t.Fatalf("legacy numeric projection=%d, want %d", got, want)
	}
}

func TestRequestEvidenceDoesNotMoveTickBaselineForIndependentPeers(t *testing.T) {
	h := newHarness(t)
	idA, idB := "aaaaaaaaaaaaaaa1", "bbbbbbbbbbbbbbb2"
	h.addClient(idA, "10.8.1.5", "PUB1", true)
	h.addClient(idB, "10.8.1.6", "PUB2", true)
	start := h.time()
	first := awg.RuntimeStatus{
		Peers:         []awg.PeerStatus{ratePeer("PUB1", 100, 0), ratePeer("PUB2", 500, 0)},
		CountersKnown: true, RateCountersKnown: true,
	}
	h.svc.capture(first, nil, start.Add(time.Second))

	request := awg.RuntimeStatus{
		Peers:         []awg.PeerStatus{ratePeer("PUB2", 900, 0)},
		CountersKnown: true, RateCountersKnown: false,
	}
	h.svc.reconcileRateObservation(request)
	baseline := h.svc.rateSnapshot()
	if baseline.peers["PUB2"].rx != 500 || baseline.observedPeers["PUB2"].rx != 900 {
		t.Fatalf("tick/request evidence must remain independent: tick=%+v observed=%+v",
			baseline.peers["PUB2"], baseline.observedPeers["PUB2"])
	}

	next := awg.RuntimeStatus{
		Peers:         []awg.PeerStatus{ratePeer("PUB1", 300, 0), ratePeer("PUB2", 1500, 0)},
		CountersKnown: true, RateCountersKnown: true,
	}
	h.svc.capture(next, nil, start.Add(6*time.Second))
	state := h.svc.rateSnapshot()
	if got, want := state.runtimePerClient[idB].UpBps, bitsPerSecond(1000, 5*time.Second); !state.clientOK[idB] || got != want {
		t.Fatalf("independent peer rate=%d available=%v, want full tick-window %d",
			got, state.clientOK[idB], want)
	}
}

func TestRateSnapshotMapsAreIsolatedFromReconciliation(t *testing.T) {
	h := newHarness(t)
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	start := h.time()
	first := awg.RuntimeStatus{
		Peers:         []awg.PeerStatus{ratePeer("PUB1", 100, 0)},
		CountersKnown: true, RateCountersKnown: true,
	}
	h.svc.capture(first, nil, start.Add(time.Second))
	next := first
	next.Peers = []awg.PeerStatus{ratePeer("PUB1", 200, 0)}
	h.svc.capture(next, nil, start.Add(3*time.Second))

	view := h.svc.rateSnapshot()
	conflict := next
	conflict.Peers = []awg.PeerStatus{ratePeer("PUB1", 50, 0)}
	h.svc.reconcileRateObservation(conflict)
	if view.peers["PUB1"].rx != 200 || view.observedPeers["PUB1"].rx != 200 || !view.clientOK["aaaaaaaaaaaaaaa1"] {
		t.Fatalf("snapshot view changed after reconciliation: tick=%+v observed=%+v clients=%v",
			view.peers["PUB1"], view.observedPeers["PUB1"], view.clientOK)
	}
}

func TestConcurrentRateSnapshotAndReconciliation(t *testing.T) {
	h := newHarness(t)
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	start := h.time()
	first := awg.RuntimeStatus{
		Peers:         []awg.PeerStatus{ratePeer("PUB1", 1, 0)},
		CountersKnown: true, RateCountersKnown: true,
	}
	h.svc.capture(first, nil, start.Add(time.Second))

	begin := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-begin
		for i := 1; i <= 500; i++ {
			h.svc.reconcileRateObservation(awg.RuntimeStatus{
				Peers:         []awg.PeerStatus{ratePeer("PUB1", uint64(i+1), 0)},
				CountersKnown: true, RateCountersKnown: false,
			})
		}
	}()
	go func() {
		defer wg.Done()
		<-begin
		for i := 0; i < 500; i++ {
			view := h.svc.rateSnapshot()
			if len(view.peers) != 1 || len(view.observedPeers) != 1 {
				t.Errorf("inconsistent copied rate snapshot: tick=%v observed=%v",
					view.peers, view.observedPeers)
				return
			}
		}
	}()
	close(begin)
	wg.Wait()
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

func TestAggregateTotalsRequireCompleteTransferSet(t *testing.T) {
	h := newHarness(t)
	incomplete := awg.RuntimeStatus{
		Peers:         []awg.PeerStatus{ratePeer("PUB1", 0, 0), ratePeer("PUB2", 7, 9)},
		CountersKnown: true, RateCountersKnown: false,
	}
	h.svc.capture(incomplete, nil, h.time())
	if r := h.svc.Rates(); !r.OK || r.TotalsKnown || r.RXBytes != 7 || r.TXBytes != 9 {
		t.Fatalf("legacy projection/completeness = %+v, want successful legacy snapshot with unknown totals", r)
	}

	h.advance(5 * time.Second)
	completeZero := awg.RuntimeStatus{
		Peers:         []awg.PeerStatus{ratePeer("PUB1", 0, 0), ratePeer("PUB2", 0, 0)},
		CountersKnown: true, RateCountersKnown: true,
	}
	h.svc.capture(completeZero, nil, h.time())
	if r := h.svc.Rates(); !r.OK || !r.TotalsKnown || r.RXBytes != 0 || r.TXBytes != 0 {
		t.Fatalf("complete all-zero totals = %+v, want known zero", r)
	}

	h.advance(5 * time.Second)
	h.svc.markStale()
	if r := h.svc.Rates(); r.OK || r.TotalsKnown {
		t.Fatalf("stale totals = %+v, want unknown while retaining legacy stale semantics", r)
	}
}

func TestIncompleteRuntimeMembershipPreservesIndependentPeerRate(t *testing.T) {
	h := newHarness(t)
	idA, idB := "aaaaaaaaaaaaaaa1", "bbbbbbbbbbbbbbb2"
	keyA, keyB := "PUB1", "PUB2"
	h.addClient(idA, "10.8.1.5", keyA, true)
	h.addClient(idB, "10.8.1.6", keyB, true)
	mustQuota(t, h.st, store.Quota{ClientID: idB, LimitBytes: 10_000_000,
		Period: store.QuotaPeriodNone, PeriodStart: h.time()})
	h.setCounters(keyA, 100, 0)
	h.setCounters(keyB, 100, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	h.setCounters(keyA, 200, 0)
	h.setCounters(keyB, 100, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !h.svc.rateSnapshot().clientOK[idB] {
		t.Fatal("precondition: B must have a valid measured-zero rate")
	}

	// This is an actual Runtime.Status observation: show-all omits B, while
	// transfer independently reports B's unchanged counter. Unknown membership
	// may invalidate aggregate applicability, but cannot prove B is absent.
	h.fake.ShowAll = "interface: awg0\n\npeer: " + keyA + "\n"
	h.fake.Transfer = keyA + "\t200\t0\n" + keyB + "\t100\t0\n"
	observed, err := h.svc.rt.Status(context.Background())
	if err != nil || len(observed.Peers) != 1 || len(observed.RatePeers) != 2 {
		t.Fatalf("Runtime.Status must retain transfer-only B without extending legacy membership: %+v err=%v",
			observed, err)
	}
	if _, err := h.svc.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	state := h.svc.rateSnapshot()
	if state.clientOK[idB] != true || state.runtimePerClient[idB].UpBps != 0 {
		t.Fatalf("independently observed B measured zero was suppressed: ok=%v rate=%+v",
			state.clientOK[idB], state.runtimePerClient[idB])
	}
	if r := h.svc.Rates(); r.RateAvailable || r.TotalsKnown {
		t.Fatalf("incomplete membership must not certify aggregate or total applicability: %+v", r)
	}
	if got := h.quota(idB).Used(); got != 0 {
		t.Fatalf("request-only observation changed quota accounting: %d", got)
	}
}

func TestMissingPeerTransferRowInvalidatesOnlyThatRuntimeRate(t *testing.T) {
	h := newHarness(t)
	idA, idB := "aaaaaaaaaaaaaaa1", "bbbbbbbbbbbbbbb2"
	h.addClient(idA, "10.8.1.5", "PUB1", true)
	h.addClient(idB, "10.8.1.6", "PUB2", true)
	h.setCounters("PUB1", 0, 0)
	h.setCounters("PUB2", 0, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 625_000, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.fake.Transfer = "PUB1\t625000\t0\n"
	snap, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Totals.RateAvailable || !snap.Clients[0].RateAvailable ||
		snap.Clients[1].RateAvailable || snap.Clients[0].RuntimeUploadBps != 1_000_000 {
		t.Fatalf("partial transfer must stale aggregate and missing B only: %+v", snap)
	}
	if snap.Clients[1].UploadBps != 0 {
		t.Fatalf("partial request must preserve legacy numeric projection: %+v", snap.Clients[1])
	}
	h.fake.Transfer = "PUB1\t625000\t0\nPUB2\t0\t0\n"
	if _, err := h.svc.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.svc.rateSnapshot().clientOK[idB] {
		t.Fatal("later request alone must not re-certify B's stale rate")
	}
	h.advance(5 * time.Second)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := h.svc.rateSnapshot(); !got.clientOK[idB] ||
		got.runtimePerClient[idB].UpBps != 0 {
		t.Fatalf("complete post-partial interval must recover measured zero: %+v", got)
	}
}

func TestTransferOnlyPeerContradictionAcrossTickRequestBarrier(t *testing.T) {
	for _, requestFirst := range []bool{false, true} {
		name := "tick completes first"
		if requestFirst {
			name = "request completes first"
		}
		t.Run(name, func(t *testing.T) {
			testTransferOnlyPeerContradictionAcrossTickRequestBarrier(t, requestFirst)
		})
	}
}

func TestFirstTickRetainsOverlapEvidenceForNewRegisteredPeer(t *testing.T) {
	for _, requestFirst := range []bool{false, true} {
		name := "tick completes first"
		if requestFirst {
			name = "request completes first"
		}
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			idA, idB := "aaaaaaaaaaaaaaa1", "bbbbbbbbbbbbbbb2"
			h.addClient(idA, "10.8.1.5", "PUB1", true)
			h.addClient(idB, "10.8.1.6", "PUB2", true)
			holdTransfer := 2
			if requestFirst {
				holdTransfer = 3
			}
			runner := &sameValueTickRequestRunner{
				base: h.fake, tickShow: make(chan struct{}), requestShow: make(chan struct{}),
				tickRead: make(chan struct{}), releaseRead: make(chan struct{}),
				requestRead: make(chan struct{}), releaseRequest: make(chan struct{}),
				holdTransfer: holdTransfer,
				showAll: []string{
					"interface: awg0\n\npeer: PUB1\n\npeer: PUB2\n",
					"interface: awg0\n\npeer: PUB1\n",
				},
				transfersOut: []string{
					"PUB1\t0\t0\nPUB2\t200\t0\n",
					"PUB1\t0\t0\nPUB2\t50\t0\n",
				},
			}
			rt := &awg.Runtime{Runner: runner, Iface: awg.DefaultInterface, ConfPath: h.confPath}
			cl, err := clients.New(clients.Options{Store: h.st, Runtime: rt, Endpoint: "vpn.example.test"})
			if err != nil {
				t.Fatal(err)
			}
			h.svc.rt, h.svc.cl = rt, cl
			tickDone := make(chan error, 1)
			go func() { tickDone <- h.svc.Tick(context.Background()) }()
			<-runner.tickRead
			requestDone := make(chan error, 1)
			go func() { _, err := h.svc.Snapshot(context.Background()); requestDone <- err }()
			<-runner.requestShow
			if requestFirst {
				if err := <-requestDone; err != nil {
					t.Fatal(err)
				}
				close(runner.releaseRead)
			} else {
				<-runner.requestRead
				close(runner.releaseRead)
				if err := <-tickDone; err != nil {
					t.Fatal(err)
				}
				close(runner.releaseRequest)
				if err := <-requestDone; err != nil {
					t.Fatal(err)
				}
			}
			if requestFirst {
				if err := <-tickDone; err != nil {
					t.Fatal(err)
				}
			}
			runner.holdTransfer = 0
			first := h.svc.rateSnapshot()
			if first.peers["PUB2"].rx != 200 || first.peerWindowOK["PUB2"] {
				t.Fatalf("ambiguous first-tick B evidence not retained: %+v", first)
			}
			h.advance(5 * time.Second)
			h.setCounters("PUB1", 0, 0)
			h.setCounters("PUB2", 250, 0)
			if err := h.svc.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			state := h.svc.rateSnapshot()
			if state.clientOK[idB] {
				t.Fatal("later B=250 must not certify from the ambiguous 200/50 first interval")
			}
			if !state.clientOK[idA] || state.runtimePerClient[idA].UpBps != 0 {
				t.Fatalf("independent A zero rate lost: clients=%v rates=%v", state.clientOK, state.runtimePerClient)
			}
			h.advance(5 * time.Second)
			h.setCounters("PUB1", 0, 0)
			h.setCounters("PUB2", 300, 0)
			if err := h.svc.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			if !h.svc.rateSnapshot().clientOK[idB] {
				t.Fatal("B should recover after a clean rebaseline interval")
			}
		})
	}
}

func TestOverlapEvidenceDoesNotGrowForRegistrationsOutsideFrozenScope(t *testing.T) {
	h := newHarness(t)
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	h.addClient("bbbbbbbbbbbbbbb2", "10.8.1.6", "PUB2", true)
	h.svc.tickProbe = true
	h.svc.overlapPeers = map[string]rateCounter{}
	h.svc.overlapConflicts = map[string]bool{}
	h.svc.overlapClientKeys = map[string]bool{"PUB1": true}
	probe := h.svc.beginRequestProbe()
	h.svc.endRequestProbe(probe, clients.ListResult{
		RuntimeOK: true,
		Status: awg.RuntimeStatus{
			Peers:         []awg.PeerStatus{ratePeer("PUB1", 1, 0), ratePeer("PUB2", 2, 0)},
			RatePeers:     []awg.PeerStatus{ratePeer("PUB1", 1, 0), ratePeer("PUB2", 2, 0)},
			CountersKnown: true, RateCountersKnown: true,
		},
	}, nil)
	if len(h.svc.overlapPeers) != 1 || h.svc.overlapPeers["PUB1"].rx != 1 ||
		len(h.svc.overlapConflicts) != 0 || !h.svc.overlapAggregateConflict {
		t.Fatalf("out-of-scope registration expanded per-peer evidence: peers=%v conflicts=%v aggregate=%v",
			h.svc.overlapPeers, h.svc.overlapConflicts, h.svc.overlapAggregateConflict)
	}
}

func TestStableRuntimeOnlyPeerDoesNotConflictWithOverlap(t *testing.T) {
	h := newHarness(t)
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	h.fake.ShowAll = "interface: awg0\n\npeer: PUB1\n\npeer: RUNTIME\n"
	h.fake.Transfer = "PUB1\t10\t0\nRUNTIME\t20\t0\n"
	status, err := h.svc.rt.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h.svc.capture(status, nil, h.time())
	h.advance(5 * time.Second)
	h.fake.Transfer = "PUB1\t20\t0\nRUNTIME\t40\t0\n"
	status, err = h.svc.rt.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h.svc.capture(status, nil, h.time())
	if !h.svc.Rates().RateAvailable {
		t.Fatal("precondition: complete tick evidence including the runtime-only peer should be rateable")
	}

	if err := h.svc.acquireTick(context.Background()); err != nil {
		t.Fatal(err)
	}
	probe := h.svc.beginRequestProbe()
	observed, err := h.svc.rt.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h.svc.endRequestProbe(probe, clients.ListResult{
		RuntimeOK: true, Status: observed,
	}, nil)
	if h.svc.overlapAggregateConflict || len(h.svc.overlapConflicts) != 0 {
		t.Fatalf("stable runtime-only peer was treated as a contradiction: aggregate=%v conflicts=%v",
			h.svc.overlapAggregateConflict, h.svc.overlapConflicts)
	}
	h.advance(5 * time.Second)
	h.svc.capture(observed, nil, h.time())
	h.svc.endTick()
	if !h.svc.Rates().RateAvailable {
		t.Fatalf("stable runtime-only peer invalidated a matching tick/request aggregate: %+v",
			h.svc.Rates())
	}
	if !h.svc.Rates().TotalsKnown {
		t.Fatal("matching tick/request observations must preserve aggregate total applicability")
	}
}

func testTransferOnlyPeerContradictionAcrossTickRequestBarrier(t *testing.T, requestFirst bool) {
	h := newHarness(t)
	idA, idB := "aaaaaaaaaaaaaaa1", "bbbbbbbbbbbbbbb2"
	h.addClient(idA, "10.8.1.5", "PUB1", true)
	h.addClient(idB, "10.8.1.6", "PUB2", true)
	mustQuota(t, h.st, store.Quota{ClientID: idB, LimitBytes: 10_000_000,
		Period: store.QuotaPeriodNone, PeriodStart: h.time()})
	h.setCounters("PUB1", 100, 0)
	h.setCounters("PUB2", 100, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 200, 0)
	h.setCounters("PUB2", 100, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !h.svc.rateSnapshot().clientOK[idB] {
		t.Fatal("precondition: B rate window should be applicable")
	}

	holdTransfer := 2
	if requestFirst {
		holdTransfer = 3
	}
	runner := &sameValueTickRequestRunner{
		base: h.fake, tickShow: make(chan struct{}), requestShow: make(chan struct{}),
		tickRead: make(chan struct{}), releaseRead: make(chan struct{}),
		requestRead: make(chan struct{}), releaseRequest: make(chan struct{}), holdTransfer: holdTransfer,
		showAll: []string{
			"interface: awg0\n\npeer: PUB1\n\npeer: PUB2\n",
			"interface: awg0\n\npeer: PUB1\n",
		},
		transfersOut: []string{
			"PUB1\t200\t0\nPUB2\t200\t0\n",
			"PUB1\t200\t0\n",
		},
	}
	rt := &awg.Runtime{Runner: runner, Iface: awg.DefaultInterface, ConfPath: h.confPath}
	cl, err := clients.New(clients.Options{Store: h.st, Runtime: rt, Endpoint: "vpn.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.rt, h.svc.cl = rt, cl
	tickDone := make(chan error, 1)
	go func() { tickDone <- h.svc.Tick(context.Background()) }()
	<-runner.tickRead
	requestDone := make(chan error, 1)
	go func() { _, err := h.svc.Snapshot(context.Background()); requestDone <- err }()
	<-runner.requestShow
	if requestFirst {
		// In this ordering the request read is not held; let it complete while
		// the tick's real transfer command remains behind its barrier.
		if err := <-requestDone; err != nil {
			t.Fatal(err)
		}
		close(runner.releaseRead)
	} else {
		<-runner.requestRead
		close(runner.releaseRead)
		if err := <-tickDone; err != nil {
			t.Fatal(err)
		}
		close(runner.releaseRequest)
		if err := <-requestDone; err != nil {
			t.Fatal(err)
		}
	}
	if requestFirst {
		if err := <-tickDone; err != nil {
			t.Fatal(err)
		}
	}
	if h.svc.rateSnapshot().clientOK[idB] {
		t.Fatal("A-only request membership conflicts with overlapping A+B tick; B cannot retain a certified rate")
	}
	if rates := h.svc.Rates(); rates.TotalsKnown || rates.RXBytes != 400 {
		t.Fatalf("contradictory overlap must retain tick numbers but mark total stale: %+v", rates)
	}

	runner.holdTransfer = 0
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 300, 0)
	h.setCounters("PUB2", 250, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.svc.rateSnapshot().clientOK[idB] || h.svc.Rates().RateAvailable {
		t.Fatalf("later B=250 tick must rebaseline after unknown ordering, not certify a rate: %+v",
			h.svc.Rates())
	}
	if !h.svc.Rates().TotalsKnown {
		t.Fatal("a complete subsequent tick must restore current total applicability")
	}
	if got := h.quota(idB).Used(); got != 150 {
		t.Fatalf("request-only evidence changed quota accounting: %d, want tick-only 150", got)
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

func TestTickDuplicatePeerDoesNotPoisonRateBaseline(t *testing.T) {
	h := newHarness(t)
	idA, idB := "aaaaaaaaaaaaaaa1", "bbbbbbbbbbbbbbb2"
	h.addClient(idA, "10.8.1.5", "PUB1", true)
	h.addClient(idB, "10.8.1.6", "PUB2", true)
	mustQuota(t, h.st, store.Quota{ClientID: idB, LimitBytes: 10_000_000,
		Period: store.QuotaPeriodNone, PeriodStart: h.time()})
	h.setCounters("PUB1", 0, 0)
	h.setCounters("PUB2", 0, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}

	h.advance(5 * time.Second)
	h.setCounters("PUB1", 625_000, 0)
	h.fake.Transfer = "PUB1\t625000\t0\nPUB2\t1000000\t0\nPUB2\t1500000\t0\n"
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	snap, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rates := map[string]ClientMon{}
	for _, c := range snap.Clients {
		rates[c.ID] = c
	}
	if !rates[idA].RateAvailable || rates[idA].RuntimeUploadBps != 1_000_000 {
		t.Fatalf("independent peer rate lost: %+v", rates[idA])
	}
	if rates[idB].RateAvailable {
		t.Fatalf("duplicate peer rate must be unavailable: %+v", rates[idB])
	}
	if r := h.svc.Rates(); r.RateAvailable || r.TotalsKnown {
		t.Fatalf("aggregate duplicate observation = %+v, want unknown", r)
	}
	if got := h.quota(idB).Used(); got != 1_500_000 {
		t.Fatalf("legacy quota projection = %d, want last-row value 1500000", got)
	}

	// A clean observation after the invalid endpoint is a baseline, not a
	// rate interval; the next clean interval recovers, including genuine zero.
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 1_250_000, 0)
	h.setCounters("PUB2", 1_500_000, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.svc.rateSnapshot().clientOK[idB] {
		t.Fatal("first clean peer observation after duplicate must rebaseline")
	}
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 1_875_000, 0)
	h.setCounters("PUB2", 1_500_000, 0)
	if err := h.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !h.svc.rateSnapshot().clientOK[idB] ||
		h.svc.rateSnapshot().runtimePerClient[idB].UpBps != 0 {
		t.Fatal("recovered unchanged peer must have an available measured zero")
	}
	if got := h.quota(idB).Used(); got != 1_500_000 {
		t.Fatalf("quota changed during rate recovery: %d", got)
	}
	history, err := h.st.ListMetrics(h.time().Add(-time.Hour))
	if err != nil || len(history) != 3 {
		t.Fatalf("history must preserve the three legacy numeric samples: %d err=%v", len(history), err)
	}
}
