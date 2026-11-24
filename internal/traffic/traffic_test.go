package traffic

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/awg/awgtest"
	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/tc"
	"amnezia-ui/internal/tc/tctest"
)

// peerFixture — peer в фейковом интерфейсе (счётчики/рукопожатие).
type peerFixture struct {
	pub   string
	ip    string
	rx    uint64
	tx    uint64
	hsSec int // давность handshake, с; <0 — handshake не было
}

type harness struct {
	t        *testing.T
	st       store.Store
	fake     *awgtest.FakeRunner
	tcf      *tctest.Fake
	svc      *Service
	peers    []peerFixture
	confPath string

	mu  sync.Mutex
	now time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "panel", store.DBFileName))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	dataRoot := filepath.Join(t.TempDir(), "awg")
	if err := awgtest.SeedServerFiles(dataRoot); err != nil {
		t.Fatalf("SeedServerFiles: %v", err)
	}
	fake := awgtest.New()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	rt := &awg.Runtime{
		Runner:   fake,
		Iface:    awg.DefaultInterface,
		ConfPath: filepath.Join(dataRoot, "awg0.conf"),
		DataRoot: dataRoot,
	}
	cl, err := clients.New(clients.Options{
		Store: st, Runtime: rt, Endpoint: "vpn.example.test", Logger: log,
	})
	if err != nil {
		t.Fatalf("clients.New: %v", err)
	}

	h := &harness{t: t, st: st, fake: fake, tcf: tctest.New(),
		confPath: rt.ConfPath,
		now:      time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)}
	mgr := tc.New(tc.Options{Runner: h.tcf, Iface: awg.DefaultInterface})
	svc, err := New(Options{
		Store: st, Runtime: rt, TC: mgr, Clients: cl, Logger: log,
		Now: h.time,
	})
	if err != nil {
		t.Fatalf("traffic.New: %v", err)
	}
	h.svc = svc
	return h
}

func (h *harness) time() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

func (h *harness) advance(d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now = h.now.Add(d)
}

// addClient — запись клиента в store + peer в «интерфейсе».
func (h *harness) addClient(id, ip, pub string, enabled bool) store.Client {
	h.t.Helper()
	c := store.Client{
		ID: id, Name: id, VPNIP: ip, PublicKey: pub,
		PrivateKey: awgtest.Key(40), Enabled: enabled,
		CreatedAt: h.time(), UpdatedAt: h.time(),
	}
	if err := h.st.CreateClient(c, h.time()); err != nil {
		h.t.Fatalf("CreateClient: %v", err)
	}
	h.peers = append(h.peers, peerFixture{pub: pub, ip: ip})
	h.syncAwg()
	return c
}

// setCounters — обновить счётчики peer (модель `awg show … transfer`).
func (h *harness) setCounters(pub string, rx, tx uint64) {
	h.t.Helper()
	for i := range h.peers {
		if h.peers[i].pub == pub {
			h.peers[i].rx, h.peers[i].tx = rx, tx
		}
	}
	h.syncAwg()
}

// syncAwg — пересобрать вывод `awg show all`/`transfer` из фикстур.
func (h *harness) syncAwg() {
	var show, transfer strings.Builder
	show.WriteString("interface: awg0\n\n")
	for _, p := range h.peers {
		show.WriteString("peer: " + p.pub + "\n  allowed ips: " + p.ip + "/32\n")
		if p.hsSec >= 0 {
			show.WriteString("  latest handshake: " + strconv.Itoa(p.hsSec) + " seconds ago\n")
		}
		show.WriteString("\n")
		transfer.WriteString(p.pub + "\t" +
			strconv.FormatUint(p.rx, 10) + "\t" + strconv.FormatUint(p.tx, 10) + "\n")
	}
	h.fake.ShowAll = show.String()
	h.fake.Transfer = transfer.String()
}

// seedChain — «awg0 поднят» + лимиты применены (цепочка построена).
func (h *harness) seedChain(clientID, ip string, down, up int) store.Limits {
	h.t.Helper()
	h.tcf.SeedLink(awg.DefaultInterface)
	if err := h.svc.SetLimits(context.Background(), clientID,
		LimitsInput{DownMbps: strconv.Itoa(down), UpMbps: strconv.Itoa(up)}); err != nil {
		h.t.Fatalf("SetLimits: %v", err)
	}
	lim, _, err := h.st.GetLimits(clientID)
	if err != nil || !lim.Enabled {
		h.t.Fatalf("limits after SetLimits: %+v err=%v", lim, err)
	}
	return lim
}

// simulateIfaceRecreate — awg-quick down/up: awg0 пересоздан без qdisc/filters,
// IFB переживает (измеренный факт §16.7).
func (h *harness) simulateIfaceRecreate() {
	h.t.Helper()
	if _, err := h.tcf.Output(context.Background(), "", "ip",
		"link", "del", "dev", awg.DefaultInterface); err != nil {
		h.t.Fatalf("ip link del: %v", err)
	}
	h.tcf.SeedLink(awg.DefaultInterface)
}

func (h *harness) events(typ string) []store.Event {
	h.t.Helper()
	all, err := h.st.ListEvents(0)
	if err != nil {
		h.t.Fatalf("ListEvents: %v", err)
	}
	var out []store.Event
	for _, ev := range all {
		if ev.Type == typ {
			out = append(out, ev)
		}
	}
	return out
}

func (h *harness) quota(id string) store.Quota {
	h.t.Helper()
	q, ok, err := h.st.GetQuota(id)
	if err != nil || !ok {
		h.t.Fatalf("GetQuota(%s): ok=%v err=%v", id, ok, err)
	}
	return q
}

func (h *harness) client(id string) store.Client {
	h.t.Helper()
	c, ok, err := h.st.GetClient(id)
	if err != nil || !ok {
		h.t.Fatalf("GetClient(%s): ok=%v err=%v", id, ok, err)
	}
	return c
}

func mustQuota(t *testing.T, st store.Store, q store.Quota) {
	t.Helper()
	if err := st.PutQuota(q); err != nil {
		t.Fatalf("PutQuota: %v", err)
	}
}

// TestDeltaRule — правило дельты с детекцией сброса счётчиков (§6.3, измеренный
// факт: счётчики обнуляются при awg-quick down/up и docker restart).
func TestDeltaRule(t *testing.T) {
	cases := []struct {
		name       string
		saved, cur uint64
		want       uint64
	}{
		{"рост", 1000, 1500, 500},
		{"без изменений", 1000, 1000, 0},
		{"сброс: новое меньше сохранённого", 1500, 100, 100},
		{"полный сброс в 0", 1500, 0, 0},
	}
	for _, c := range cases {
		if got := delta(c.saved, c.cur); got != c.want {
			t.Errorf("%s: delta(%d,%d) = %d, want %d", c.name, c.saved, c.cur, got, c.want)
		}
	}
}

// TestTickAccumulatesWithResetDetection — накопительная модель: baseline →
// дельты → сброс (new < saved) начинает новый цикл, накопленное сохраняется.
func TestTickAccumulatesWithResetDetection(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	mustQuota(t, h.st, store.Quota{ClientID: "aaaaaaaaaaaaaaa1", LimitBytes: 1 << 40,
		Period: store.QuotaPeriodNone, PeriodStart: h.time()})
	h.setCounters("PUB1", 1000, 500)
	// Первый тик — baseline без начисления (панель наблюдает с этого момента).
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("Tick #1: %v", err)
	}
	if q := h.quota("aaaaaaaaaaaaaaa1"); q.Used() != 0 {
		t.Fatalf("used after baseline = %d, want 0", q.Used())
	}
	if c, _, _ := h.st.GetCounters("aaaaaaaaaaaaaaa1"); c.RXBytes != 1000 || c.TXBytes != 500 {
		t.Fatalf("baseline counters = %+v, want 1000/500", c)
	}

	// Рост счётчиков → дельты.
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 1500, 700)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("Tick #2: %v", err)
	}
	if q := h.quota("aaaaaaaaaaaaaaa1"); q.Used() != 700 {
		t.Fatalf("used after growth = %d, want 700 (500 rx + 200 tx)", q.Used())
	}

	// Сброс счётчиков (рестарт интерфейса) → новая цикла с 0, накопление цело.
	h.advance(5 * time.Second)
	h.setCounters("PUB1", 100, 50)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("Tick #3 (reset): %v", err)
	}
	q := h.quota("aaaaaaaaaaaaaaa1")
	if q.UsedRX != 600 || q.UsedTX != 250 {
		t.Fatalf("used after reset tick = rx %d tx %d, want 600/250 (сброс не обнуляет квоту)",
			q.UsedRX, q.UsedTX)
	}
	if c, _, _ := h.st.GetCounters("aaaaaaaaaaaaaaa1"); c.RXBytes != 100 || c.TXBytes != 50 {
		t.Fatalf("baseline after reset = %+v, want 100/50", c)
	}
}

// TestTickWarnedOncePerPeriod — предупреждение при ≥80 %: не более одного за
// период (0 при прыжке через лимит одним тиком).
func TestTickWarnedOncePerPeriod(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	mustQuota(t, h.st, store.Quota{ClientID: "aaaaaaaaaaaaaaa1", LimitBytes: 1000,
		Period: store.QuotaPeriodNone, PeriodStart: h.time()})
	h.setCounters("PUB1", 0, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	h.setCounters("PUB1", 800, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(h.events(store.EventQuotaWarned)); n != 1 {
		t.Fatalf("quota_warned events = %d, want 1", n)
	}
	h.setCounters("PUB1", 900, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(h.events(store.EventQuotaWarned)); n != 1 {
		t.Fatalf("quota_warned events after growth = %d, want still 1", n)
	}
}

// TestTickRotatesQuotaWithoutPeer — ротация периода НЕ привязана к наличию
// peer (§6.2: сброс по окончании периода безусловный). Автоотключённый клиент
// без peer не попадает в батч счётчиков, но его период обязан сброситься по
// времени: used прошлого периода → 0, событие quota_reset, auto_disabled
// СОХРАНЯЕТСЯ — доступ не возвращается автоматически. Дельты опрошенного
// клиента тем же тиком начисляются как обычно.
func TestTickRotatesQuotaWithoutPeer(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	day := h.time() // 2026-11-24 12:00 UTC

	// Активный клиент с peer — счётчики реально опрашиваются.
	h.addClient("bbbbbbbbbbbbbbbb", "10.8.1.6", "PUB2", true)
	mustQuota(t, h.st, store.Quota{ClientID: "bbbbbbbbbbbbbbbb", LimitBytes: 1 << 40,
		Period: store.QuotaPeriodNone, PeriodStart: day})

	// Автоотключённый клиент: запись в store есть, peer в интерфейсе НЕТ.
	if err := h.st.CreateClient(store.Client{ID: "aaaaaaaaaaaaaaa1", Name: "a",
		VPNIP: "10.8.1.5", PublicKey: "PUB1", Enabled: false}, day); err != nil {
		t.Fatal(err)
	}
	mustQuota(t, h.st, store.Quota{ClientID: "aaaaaaaaaaaaaaa1", LimitBytes: 1000,
		Period: store.QuotaPeriodDaily, PeriodStart: day,
		UsedRX: 1080, Warned: true, AutoDisabled: true})
	h.setCounters("PUB2", 400, 0)

	// Период не истёк: без сброса, used прошлого периода цел.
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if q := h.quota("aaaaaaaaaaaaaaa1"); q.Used() != 1080 || !q.AutoDisabled {
		t.Fatalf("before expiry = %+v, want used=1080 auto_disabled", q)
	}

	// Истёкший период (сутки позже): ротация и без peer, и без дельт.
	h.advance(24 * time.Hour)
	h.setCounters("PUB2", 500, 100)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("Tick after expiry: %v", err)
	}
	q := h.quota("aaaaaaaaaaaaaaa1")
	if q.Used() != 0 || q.Warned || q.Restored {
		t.Errorf("after expiry = %+v, want used=0, warned/restored cleared", q)
	}
	if !q.AutoDisabled {
		t.Error("auto_disabled must survive the reset — доступ только вручную (§6.2)")
	}
	if want := day.Add(24 * time.Hour); !q.PeriodStart.Equal(want) {
		t.Errorf("period_start = %v, want %v (период не должен переживать сутки)", q.PeriodStart, want)
	}
	resets := h.events(store.EventQuotaReset)
	if len(resets) != 1 || resets[0].ClientID != "aaaaaaaaaaaaaaa1" || resets[0].Detail != "daily" {
		t.Errorf("quota_reset events = %+v, want one for the peerless client", resets)
	}
	if h.client("aaaaaaaaaaaaaaa1").Enabled {
		t.Error("client must stay disabled — доступ восстанавливается только вручную (§6.2)")
	}
	if n := len(h.events(store.EventClientRestored)); n != 0 {
		t.Errorf("client_restored events = %d, want 0 (ротация не включает доступ)", n)
	}

	// Дельты опрошенного клиента тем же тиком: (500−400) + (100−0) = 200.
	if q := h.quota("bbbbbbbbbbbbbbbb"); q.Used() != 200 {
		t.Errorf("probed client used = %d, want 200 (дельты только по факту опроса)", q.Used())
	}

	// Идемпотентность: тик того же дня не повторяет сброс.
	h.advance(time.Hour)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("Tick repeat: %v", err)
	}
	if n := len(h.events(store.EventQuotaReset)); n != 1 {
		t.Errorf("quota_reset events after repeat = %d, want 1", n)
	}
	if q := h.quota("aaaaaaaaaaaaaaa1"); q.Used() != 0 || !q.AutoDisabled {
		t.Errorf("after repeat = %+v, want used=0 auto_disabled", q)
	}
}

// TestTickAutoDisableAndSameTickTCRemoval — автоотключение при исчерпании:
// одна транзакция A4 (флаг + событие), фактическое отключение после commit,
// и класс tc снимается ТЕМ ЖЕ тиком (сверка идёт после отключения).
func TestTickAutoDisableAndSameTickTCRemoval(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.addClient("aaaaaaaaaaaaaaa1", "10.8.1.5", "PUB1", true)
	h.seedChain("aaaaaaaaaaaaaaa1", "10.8.1.5", 5, 3)
	if len(h.tcf.ClassRates(awg.DefaultInterface)) != 1 {
		t.Fatalf("chain must contain the client class, got %v", h.tcf.ClassRates(awg.DefaultInterface))
	}
	mustQuota(t, h.st, store.Quota{ClientID: "aaaaaaaaaaaaaaa1", LimitBytes: 1000,
		Period: store.QuotaPeriodNone, PeriodStart: h.time()})
	// Первый тик — baseline (панель наблюдает счётчики с этого момента),
	// затем реальный перенос: used = 1100 ≥ 1000 → автоотключение.
	h.setCounters("PUB1", 0, 0)
	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("baseline tick: %v", err)
	}
	h.setCounters("PUB1", 1100, 0)

	if err := h.svc.Tick(ctx); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	q := h.quota("aaaaaaaaaaaaaaa1")
	if !q.AutoDisabled {
		t.Fatalf("quota = %+v, want auto_disabled", q)
	}
	if h.client("aaaaaaaaaaaaaaa1").Enabled {
		t.Fatal("client must be disabled by quota")
	}
	if n := len(h.events(store.EventQuotaExceeded)); n != 1 {
		t.Fatalf("quota_exceeded events = %d, want 1", n)
	}
	if got := h.tcf.ClassRates(awg.DefaultInterface); len(got) != 0 {
		t.Fatalf("tc classes after auto-disable = %v, want removed same tick", got)
	}
	if n := len(h.tcf.FilterMinors(awg.DefaultInterface, "1:")); n != 0 {
		t.Fatalf("tc filters after auto-disable = %d, want 0", n)
	}
}
