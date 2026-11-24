package tc

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"amnezia-ui/internal/tc/tctest"
)

const (
	testIface = "awg0"
	testIFB   = "awg0ifb0"
)

// sampleClient — клиент с обоими направлениями лимита.
var sampleClient = Client{VPNIP: "10.8.1.5", Minor: 0x20, DownMbps: 5, UpMbps: 3}

func newMgr(f *tctest.Fake) *Manager {
	return New(Options{Runner: f, Iface: testIface})
}

// TestRestoreEmitsExactMeasuredChain — точная последовательность команд
// восстановления (измеренная схема §6.1: HTB dst на awg0, ingress → IFB,
// src-класс на IFB; IFB создаётся с очередью СРАЗУ после add; del+add вместо
// replace; фильтры — с явными handle).
func TestRestoreEmitsExactMeasuredChain(t *testing.T) {
	f := tctest.New()
	f.SeedLink(testIface)
	m := newMgr(f)

	if err := m.Restore(context.Background(), []Client{sampleClient}); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	want := []string{
		"ip link show dev awg0",
		"ip link show dev awg0ifb0",
		"ip link add awg0ifb0 type ifb",
		"ip link set awg0ifb0 txqueuelen 200",
		"ip link set awg0ifb0 up",
		"tc qdisc del dev awg0 root",
		"tc qdisc add dev awg0 root handle 1: htb",
		"tc class add dev awg0 parent 1: classid 1:20 htb rate 5mbit ceil 5mbit quantum 9000",
		"tc filter add dev awg0 parent 1: protocol ip prio 1 handle 800::20 u32 match ip dst 10.8.1.5/32 flowid 1:20",
		"tc qdisc del dev awg0 ingress",
		"tc qdisc add dev awg0 ingress",
		"tc qdisc del dev awg0ifb0 root",
		"tc qdisc add dev awg0ifb0 root handle 1: htb",
		"tc filter add dev awg0 parent ffff: protocol ip prio 1 handle 800::20 u32 match ip src 10.8.1.5/32 action mirred egress redirect dev awg0ifb0",
		"tc class add dev awg0ifb0 parent 1: classid 1:20 htb rate 3mbit ceil 3mbit quantum 9000",
		"tc filter add dev awg0ifb0 parent 1: protocol ip prio 1 handle 800::20 u32 match ip src 10.8.1.5/32 flowid 1:20",
	}
	got := f.CommandLog()
	if len(got) != len(want) {
		t.Fatalf("commands = %d, want %d\n got: %v\nwant: %v", len(got), len(want), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("cmd[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestRestoreIdempotent — повторное применение оставляет ровно ОДИН набор
// qdisc/классов/фильтров на обоих устройствах (§6.4, измерение 24.11.2026).
func TestRestoreIdempotent(t *testing.T) {
	ctx := context.Background()
	f := tctest.New()
	f.SeedLink(testIface)
	m := newMgr(f)

	clients := []Client{
		sampleClient,
		{VPNIP: "10.8.1.6", Minor: 0x21, DownMbps: 10, UpMbps: 0},
	}
	for i := 1; i <= 3; i++ {
		if err := m.Restore(ctx, clients); err != nil {
			t.Fatalf("Restore #%d: %v", i, err)
		}
		assertChain(t, f, "after restore x3", map[uint32]string{0x20: "5mbit", 0x21: "10mbit"}, map[uint32]string{0x20: "3mbit"})
		if n := len(f.FilterMinors(testIface, "1:")); n != 2 {
			t.Fatalf("awg0 classify filters = %d, want 2 (no duplicates)", n)
		}
		if n := len(f.FilterMinors(testIface, "ffff:")); n != 1 {
			t.Fatalf("redirect filters = %d, want 1 (no duplicates)", n)
		}
		if n := len(f.FilterMinors(testIFB, "1:")); n != 1 {
			t.Fatalf("ifb classify filters = %d, want 1 (no duplicates)", n)
		}
	}
}

func assertChain(t *testing.T, f *tctest.Fake, label string, wantDL, wantUL map[uint32]string) {
	t.Helper()
	dl := f.ClassRates(testIface)
	ul := f.ClassRates(testIFB)
	if len(dl) != len(wantDL) || len(ul) != len(wantUL) {
		t.Fatalf("%s: classes awg0=%v ifb=%v, want %v / %v", label, dl, ul, wantDL, wantUL)
	}
	for minor, rate := range wantDL {
		if dl[minor] != rate {
			t.Errorf("%s: awg0 class 1:%x = %q, want %q", label, minor, dl[minor], rate)
		}
	}
	for minor, rate := range wantUL {
		if ul[minor] != rate {
			t.Errorf("%s: ifb class 1:%x = %q, want %q", label, minor, ul[minor], rate)
		}
	}
	if !f.Qdisc(testIface, "htb") || !f.Qdisc(testIface, "ingress") || !f.Qdisc(testIFB, "htb") {
		t.Errorf("%s: qdisc state incomplete: htb=%v ingress=%v ifb=%v",
			label, f.Qdisc(testIface, "htb"), f.Qdisc(testIface, "ingress"), f.Qdisc(testIFB, "htb"))
	}
}

// TestRestoreTeardown — пустой набор снимает цепочку полностью: qdisc, ingress
// и устройство IFB (идемпотентно, повтор — норма).
func TestRestoreTeardown(t *testing.T) {
	ctx := context.Background()
	f := tctest.New()
	f.SeedLink(testIface)
	m := newMgr(f)

	if err := m.Restore(ctx, []Client{sampleClient}); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if err := m.Restore(ctx, nil); err != nil {
		t.Fatalf("teardown: %v", err)
	}
	if f.Qdisc(testIface, "htb") || f.Qdisc(testIface, "ingress") {
		t.Error("awg0 qdiscs must be gone after teardown")
	}
	if present, _, _ := f.Link(testIFB); present {
		t.Error("ifb device must be gone after teardown")
	}
	if err := m.Restore(ctx, nil); err != nil {
		t.Fatalf("second teardown (idempotent): %v", err)
	}
}

// TestRestoreWithoutInterface — awg0 отсутствует → ErrNoInterface (штатно до
// инициализации), ErrUnavailable — при недоступности утилит.
func TestRestoreWithoutInterface(t *testing.T) {
	ctx := context.Background()

	f := tctest.New() // устройства нет
	if err := newMgr(f).Restore(ctx, []Client{sampleClient}); !errors.Is(err, ErrNoInterface) {
		t.Errorf("Restore without iface err = %v, want ErrNoInterface", err)
	}

	f2 := tctest.New()
	f2.Fail["ip link show dev awg0"] = exec.ErrNotFound
	if err := newMgr(f2).Restore(ctx, []Client{sampleClient}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Restore without tooling err = %v, want ErrUnavailable", err)
	}
	// Пустой набор при отсутствующем интерфейсе — не ошибка (снимать нечего).
	f3 := tctest.New()
	if err := newMgr(f3).Restore(ctx, nil); err != nil {
		t.Errorf("teardown without iface: %v", err)
	}
}

// TestApplyClientChangesRateWithoutRecreatingChain — смена лимита БЕЗ
// пересоздания клиента (§6.1): только класс/фильтр одного клиента, qdisc и IFB
// не трогаются, чужие классы не меняются.
func TestApplyClientChangesRateWithoutRecreatingChain(t *testing.T) {
	ctx := context.Background()
	f := tctest.New()
	f.SeedLink(testIface)
	m := newMgr(f)

	other := Client{VPNIP: "10.8.1.6", Minor: 0x21, DownMbps: 10, UpMbps: 7}
	if err := m.Restore(ctx, []Client{sampleClient, other}); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	f.ResetCalls()

	changed := sampleClient
	changed.DownMbps = 2
	changed.UpMbps = 0 // upload-лимит снят
	if err := m.ApplyClient(ctx, changed); err != nil {
		t.Fatalf("ApplyClient: %v", err)
	}

	assertChain(t, f, "after rate change", map[uint32]string{0x20: "2mbit", 0x21: "10mbit"},
		map[uint32]string{0x21: "7mbit"})
	if n := len(f.FilterMinors(testIface, "ffff:")); n != 1 {
		t.Errorf("redirect filters = %d, want 1 (клиент 0x20 снят, 0x21 остался)", n)
	}
	for _, cmd := range f.CommandLog() {
		if strings.HasPrefix(cmd, "tc qdisc ") || strings.HasPrefix(cmd, "ip link ") {
			t.Errorf("rate change must not touch qdisc/link, got %q", cmd)
		}
	}
	// Направление матча сохраняется: dst на awg0, src на IFB.
	dir, ip, flowid, _, ok := f.FilterOf(testIface, "1:", 0x21)
	if !ok || dir != "dst" || ip != "10.8.1.6/32" || flowid != 0x21 {
		t.Errorf("awg0 filter = (%s,%s,1:%x), want (dst,10.8.1.6/32,1:21)", dir, ip, flowid)
	}
}

// TestRemoveClientFilterBeforeClass — снятие идемпотентно и упорядочено:
// фильтр удаляется ДО класса (класс с привязанным фильтром ядро не снимает).
func TestRemoveClientFilterBeforeClass(t *testing.T) {
	ctx := context.Background()
	f := tctest.New()
	f.SeedLink(testIface)
	m := newMgr(f)
	if err := m.Restore(ctx, []Client{sampleClient}); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	f.ResetCalls()

	m.RemoveClient(ctx, sampleClient.Minor)
	m.RemoveClient(ctx, sampleClient.Minor) // повтор — норма

	if got := f.ClassRates(testIface); len(got) != 0 {
		t.Errorf("awg0 classes after removal = %v, want empty", got)
	}
	if got := f.ClassRates(testIFB); len(got) != 0 {
		t.Errorf("ifb classes after removal = %v, want empty", got)
	}
	if n := len(f.FilterMinors(testIface, "1:")); n != 0 {
		t.Errorf("awg0 filters after removal = %d, want 0", n)
	}
	if n := len(f.FilterMinors(testIface, "ffff:")); n != 0 {
		t.Errorf("redirect filters after removal = %d, want 0", n)
	}
	log := f.CommandLog()
	if len(log) < 2 || !strings.HasPrefix(log[0], "tc filter del dev awg0 ") ||
		!strings.HasPrefix(log[1], "tc class del dev awg0 ") {
		t.Errorf("removal order = %v, filter del must precede class del", log)
	}
}

// TestProbeAndMatches — сверка фактического состояния с ожидаемым: совпадает
// после Restore и честно ловит каждое расхождение (дрейф тика, §6.4).
func TestProbeAndMatches(t *testing.T) {
	ctx := context.Background()
	f := tctest.New()
	f.SeedLink(testIface)
	m := newMgr(f)
	clients := []Client{sampleClient}

	st, err := m.Probe(ctx)
	if err != nil {
		t.Fatalf("probe before restore: %v", err)
	}
	if st.Probed && st.HTBRoot {
		t.Fatal("chain must be absent before restore")
	}

	if err := m.Restore(ctx, clients); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	st, err = m.Probe(ctx)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if !st.HTBRoot || !st.Ingress || !st.IFBPresent {
		t.Fatalf("probe state = %+v, want htb+ingress+ifb", st)
	}
	if ok, reason := st.Matches(clients); !ok {
		t.Fatalf("Matches after restore = false (%s), want true", reason)
	}
	if !st.Skeleton(true, true) {
		t.Error("Skeleton(dl,ul) must be true after restore")
	}

	// Точечный дрейф: фильтр удалён вручную → сверка ловит именно его.
	if _, err := f.Output(ctx, "", "tc", "filter", "del", "dev", testIface,
		"parent", "1:", "protocol", "ip", "prio", "1", "handle", "800::20", "u32"); err != nil {
		t.Fatalf("simulated drift: %v", err)
	}
	st, _ = m.Probe(ctx)
	if ok, reason := st.Matches(clients); ok || reason != "download_classes" {
		t.Errorf("drifted Matches = (%v, %q), want (false, download_classes)", ok, reason)
	}

	// Опрос недоступен (awg0 пропал) → без выводов, не «цепочки нет».
	f2 := tctest.New()
	m2 := newMgr(f2)
	if _, err := m2.Probe(ctx); !errors.Is(err, ErrNoInterface) {
		t.Errorf("probe without iface err = %v, want ErrNoInterface", err)
	}
	f2.Fail["tc qdisc show dev awg0"] = exec.ErrNotFound
	if _, err := m2.Probe(ctx); !errors.Is(err, ErrUnavailable) {
		t.Errorf("probe without tooling err = %v, want ErrUnavailable", err)
	}
}

// TestDirectionSemantics — измеренная семантика направлений: Upload клиента =
// src-поток на IFB (ingress awg0 → mirred), Download = dst-поток на awg0.
func TestDirectionSemantics(t *testing.T) {
	ctx := context.Background()
	f := tctest.New()
	f.SeedLink(testIface)
	m := newMgr(f)
	if err := m.Restore(ctx, []Client{sampleClient}); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	dir, ip, _, redirect, ok := f.FilterOf(testIface, "ffff:", sampleClient.Minor)
	if !ok || !redirect || dir != "src" || ip != sampleClient.VPNIP+"/32" {
		t.Errorf("ingress redirect = (dir=%q ip=%q redirect=%v ok=%v), want src redirect",
			dir, ip, redirect, ok)
	}
	dir, _, flowid, _, ok := f.FilterOf(testIFB, "1:", sampleClient.Minor)
	if !ok || dir != "src" || flowid != sampleClient.Minor {
		t.Errorf("ifb filter = (dir=%q flowid=1:%x), want src → 1:%x", dir, flowid, sampleClient.Minor)
	}
	if !f.Qdisc(testIFB, "htb") {
		t.Error("ifb must run HTB for upload shaping")
	}
	present, up, qlen := f.Link(testIFB)
	if !present || !up || qlen != 200 {
		t.Errorf("ifb link = present=%v up=%v txqueuelen=%d, want true/true/200", present, up, qlen)
	}
}

// TestParseRealTCOutput — парсеры на ФАКТИЧЕСКОМ выводе tc с живого стенда
// (24.11.2026, логи p5-shaping.log): защита от расхождения формата.
func TestParseRealTCOutput(t *testing.T) {
	qdiscs := `qdisc htb 1: root refcnt 2 r2q 10 default 0 direct_packets_stat 0 direct_qlen 500
qdisc ingress ffff: parent ffff:fff1 ----------------
`
	htb, ingress := parseQdiscs(qdiscs)
	if !htb || !ingress {
		t.Errorf("parseQdiscs = (%v,%v), want (true,true)", htb, ingress)
	}
	htb, ingress = parseQdiscs("qdisc fq_codel 0: root refcnt 2 limit 10240p flows 1024\n")
	if htb || ingress {
		t.Errorf("fq_codel parsed as chain: (%v,%v)", htb, ingress)
	}

	classes := `class htb 1:10 root prio 0 rate 100Gbit ceil 100Gbit burst 0b cburst 0b
class htb 1:20 root prio 0 rate 5Mbit ceil 5Mbit burst 1600b cburst 1600b
`
	got := parseClassMinors(classes)
	if len(got) != 2 || !got[0x10] || !got[0x20] {
		t.Errorf("parseClassMinors = %v, want {10,20}", got)
	}

	filters := `filter parent 1: protocol ip pref 1 u32 chain 0 
filter parent 1: protocol ip pref 1 u32 chain 0 fh 800: ht divisor 1 
filter parent 1: protocol ip pref 1 u32 chain 0 fh 800::800 order 2048 key ht 800 bkt 0 flowid 1:20 not_in_hw (rule hit 0 success 0)
  match 0a4d0502/ffffffff at 16 (success 0 ) 
`
	got = parseFilterMinors(filters)
	if len(got) != 1 || !got[0x800] {
		t.Errorf("parseFilterMinors = %v, want {800} (заголовок ht не считается фильтром)", got)
	}
}

// TestClassIDAndHandleFormat — minor адресуется в HEX и в классе, и в
// u32-handle (12-бит nodeid); диапазон ограничен сверху.
func TestClassIDAndHandleFormat(t *testing.T) {
	if got := classid(0x20); got != "1:20" {
		t.Errorf("classid(0x20) = %q, want 1:20", got)
	}
	if got := handle(0xFFF); got != "800::fff" {
		t.Errorf("handle(0xFFF) = %q, want 800::fff", got)
	}
	if got := mbps(5); got != "5mbit" {
		t.Errorf("mbps(5) = %q, want 5mbit", got)
	}
	if minor, ok := parseClassID("1:ff"); !ok || minor != 0xFF {
		t.Errorf("parseClassID(1:ff) = (%x,%v)", minor, ok)
	}
	if _, ok := parseClassID("2:10"); ok {
		t.Error("чужой major должен отклоняться")
	}
	if _, ok := parseNodeID("800:"); ok {
		t.Error("заголовок ht не должен разбираться как фильтр")
	}
	if _, ok := parseNodeID("800::1000"); ok {
		t.Error("nodeid шире 12 бит должен отклоняться")
	}
}

// TestSplitIndependentLimits — направления независимы (§6, критерий 15.8):
// клиент только с down не попадает в upload-набор и наоборот.
func TestSplitIndependentLimits(t *testing.T) {
	dl, ul := split([]Client{
		{VPNIP: "a", Minor: 1, DownMbps: 5},
		{VPNIP: "b", Minor: 2, UpMbps: 5},
		{VPNIP: "c", Minor: 3, DownMbps: 1, UpMbps: 1},
		{VPNIP: "d", Minor: 4}, // без лимитов
	})
	if len(dl) != 2 || len(ul) != 2 {
		t.Fatalf("split = %d/%d, want 2/2", len(dl), len(ul))
	}
	if dl[0].VPNIP != "a" || dl[1].VPNIP != "c" || ul[0].VPNIP != "b" || ul[1].VPNIP != "c" {
		t.Errorf("split membership = dl:%v ul:%v", dl, ul)
	}
}
