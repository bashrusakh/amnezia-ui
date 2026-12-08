package clients

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/awg/awgtest"
	"amnezia-ui/internal/store"
)

type harness struct {
	t        *testing.T
	st       *store.BoltStore
	svc      *Service
	fake     *awgtest.FakeRunner
	dataRoot string
	confPath string
}

func newHarness(t *testing.T, endpoint string) *harness {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "panel", store.DBFileName))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	dataRoot := filepath.Join(dir, "awg")
	if err := awgtest.SeedServerFiles(dataRoot); err != nil {
		t.Fatalf("SeedServerFiles: %v", err)
	}
	fake := awgtest.New()
	rt := &awg.Runtime{
		Runner:   fake,
		Iface:    awg.DefaultInterface,
		ConfPath: filepath.Join(dataRoot, "awg0.conf"),
		DataRoot: dataRoot,
	}
	svc, err := New(Options{Store: st, Runtime: rt, Endpoint: endpoint})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return &harness{
		t: t, st: st, svc: svc, fake: fake,
		dataRoot: dataRoot,
		confPath: rt.ConfPath,
	}
}

func (h *harness) confText() string {
	h.t.Helper()
	data, err := os.ReadFile(h.confPath)
	if err != nil {
		h.t.Fatalf("read conf: %v", err)
	}
	return string(data)
}

func (h *harness) conf() *awg.Conf {
	h.t.Helper()
	c, err := awg.LoadConf(h.confPath)
	if err != nil {
		h.t.Fatalf("LoadConf: %v", err)
	}
	return c
}

func (h *harness) eventCount(typ string) int {
	h.t.Helper()
	evs, err := h.st.ListEvents(0)
	if err != nil {
		h.t.Fatalf("ListEvents: %v", err)
	}
	n := 0
	for _, ev := range evs {
		if ev.Type == typ {
			n++
		}
	}
	return n
}

// TestCreateParallelNoIPCollisions — параллельные создания: атомарная
// аллокация через ip_alloc, ни одной коллизии адреса/ключа, каждый peer
// добавлен ровно один раз.
func TestCreateParallelNoIPCollisions(t *testing.T) {
	h := newHarness(t, "")
	ctx := context.Background()

	const n = 8
	var wg sync.WaitGroup
	clients := make([]store.Client, n)
	errs := make([]error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			clients[i], errs[i] = h.svc.Create(ctx, CreateInput{Name: fmt.Sprintf("client-%d", i)})
		}(i)
	}
	close(start)
	wg.Wait()

	ips := map[string]bool{}
	pubs := map[string]bool{}
	ids := map[string]bool{}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("create #%d: %v", i, err)
		}
		c := clients[i]
		if ips[c.VPNIP] {
			t.Errorf("IP collision: %s", c.VPNIP)
		}
		if pubs[c.PublicKey] {
			t.Errorf("public key collision")
		}
		if ids[c.ID] {
			t.Errorf("id collision: %s", c.ID)
		}
		ips[c.VPNIP], pubs[c.PublicKey], ids[c.ID] = true, true, true
	}
	if len(ips) != n {
		t.Errorf("unique IPs = %d, want %d", len(ips), n)
	}
	// Официальное правило аллокации: первый адрес — subnet+1.
	if !ips["10.8.1.1"] {
		t.Error("allocation must start at 10.8.1.1 (upstream prepareWireguardConfig)")
	}

	// Конфиг: ровно n [Peer]-секций, каждая со своим AllowedIPs.
	peers := h.conf().Peers()
	if len(peers) != n {
		t.Fatalf("peers in conf = %d, want %d", len(peers), n)
	}
	for _, p := range peers {
		ip := strings.TrimSuffix(p.AllowedIPs, "/32")
		if !ips[ip] {
			t.Errorf("peer %s is not an allocated client IP", p.AllowedIPs)
		}
		if !pubs[p.PublicKey] {
			t.Errorf("peer %s unknown", p.AllowedIPs)
		}
	}
	if got := h.eventCount(store.EventClientCreated); got != n {
		t.Errorf("client_created events = %d, want %d", got, n)
	}
	if got := len(h.fake.SyncConfCalls()); got != n {
		t.Errorf("syncconf calls = %d, want %d (одна на создание)", got, n)
	}
	if got := h.eventCount(store.EventConfigApplyFailed); got != 0 {
		t.Errorf("config_apply_failed events = %d, want 0", got)
	}
}

// TestCreateIPConflictRollsBackAndRetries — гонка за адрес: конкурентная
// запись занимает выбранный IP между syncconf и commit store ⇒ откат конфига
// (файл и runtime возвращаются к исходу) и повтор с адресом дальше; без
// частичных состояний и без ложного config_apply_failed.
func TestCreateIPConflictRollsBackAndRetries(t *testing.T) {
	h := newHarness(t, "")
	ctx := context.Background()

	// «Конкурент» занимает первый адрес ровно в промежутке A7 (см. хук ниже).
	var hooked bool
	h.fake.Hook = func(c awgtest.Call) {
		if hooked || c.Name != "bash" || len(c.Args) != 2 {
			return
		}
		hooked = true
		rival := store.Client{
			ID: "deadbeefdeadbeef", Name: "rival", VPNIP: "10.8.1.1",
			PublicKey: "RIVALPUBKEY", Enabled: true,
		}
		if err := h.st.CreateClient(rival, time.Now()); err != nil {
			t.Errorf("rival CreateClient: %v", err)
		}
	}
	client, err := h.svc.Create(ctx, CreateInput{Name: "late"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if client.VPNIP != "10.8.1.2" {
		t.Errorf("allocated IP = %s, want 10.8.1.2 (retry past conflict)", client.VPNIP)
	}

	// В конфиге только наш peer: откат конкурентной попытки не оставил мусор.
	peers := h.conf().Peers()
	if len(peers) != 1 || peers[0].AllowedIPs != "10.8.1.2/32" {
		t.Fatalf("peers = %+v, want only 10.8.1.2/32", peers)
	}
	// syncconf: попытка-1 (применение) + откат + попытка-2 = 3.
	if got := len(h.fake.SyncConfCalls()); got != 3 {
		t.Errorf("syncconf calls = %d, want 3 (apply, rollback, apply)", got)
	}
	if got := h.eventCount(store.EventConfigApplyFailed); got != 0 {
		t.Errorf("config_apply_failed = %d, want 0 (ErrIPInUse — не сбой применения)", got)
	}
}

// TestCreateCompensatesWhenStoreCommitFailsAfterSync — commit store упал ПОСЛЕ
// успешного syncconf: файл откатывается И runtime возвращается вторым syncconf,
// событие config_apply_failed фиксирует сбой (остаток ловит реконсиляция).
func TestCreateCompensatesWhenStoreCommitFailsAfterSync(t *testing.T) {
	h := newHarness(t, "")
	ctx := context.Background()

	// Следующий `awg genkey` вернёт Key(2) ⇒ публичный конфликт в commit.
	pub := awgtest.DerivePub(h.fake.NextGenKey())
	rival := store.Client{
		ID: "feedfacefeedface", Name: "existing", VPNIP: "10.8.1.50",
		PublicKey: pub, Enabled: true,
	}
	if err := h.st.CreateClient(rival, time.Now()); err != nil {
		t.Fatalf("seed rival: %v", err)
	}
	// Засеянная запись сама пишет client_created — фиксируем фон ДО попытки.
	createdBefore := h.eventCount(store.EventClientCreated)
	// Чужая секция в конфиге, чтобы «исходные байты» включали чужого peer.
	orig := h.conf()
	if err := orig.AddPeer(awg.NewPeerSection("OTHERPUB", awgtest.Key(4), "10.8.1.50/32")); err != nil {
		t.Fatal(err)
	}
	if err := orig.Save(h.confPath); err != nil {
		t.Fatal(err)
	}
	before := h.confText()

	if _, err := h.svc.Create(ctx, CreateInput{Name: "doomed"}); err == nil {
		t.Fatal("expected commit failure")
	} else if !errors.Is(err, store.ErrPublicKeyInUse) {
		t.Errorf("err = %v, want ErrPublicKeyInUse", err)
	}

	if h.confText() != before {
		t.Error("conf was not rolled back after post-sync failure")
	}
	// apply + rollback-syncconf.
	if got := len(h.fake.SyncConfCalls()); got != 2 {
		t.Errorf("syncconf calls = %d, want 2 (apply + rollback)", got)
	}
	if got := h.eventCount(store.EventConfigApplyFailed); got != 1 {
		t.Errorf("config_apply_failed events = %d, want 1", got)
	}
	if got := h.eventCount(store.EventClientCreated); got != createdBefore {
		t.Errorf("client_created events = %d, want %d (попытка откатилась целиком)", got, createdBefore)
	}
}

// TestDisableEnableKeepsKeysAndConfIdentity — ядро ТЗ §4.1: отключение
// удаляет [Peer] из конфига, включение возвращает ТУ ЖЕ секцию (тот же
// pubkey), запись/ключи не меняются, .conf клиента байт-в-байт идентичен до и
// после, PSK — серверский (совпадает с экспортом).
func TestDisableEnableKeepsKeysAndConfIdentity(t *testing.T) {
	h := newHarness(t, "vpn.example.test")
	ctx := context.Background()

	created, err := h.svc.Create(ctx, CreateInput{Name: "alice", Notes: "home"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	origConf := h.confText()
	confBefore, err := h.svc.ClientConf(ctx, created.ID)
	if err != nil {
		t.Fatalf("ClientConf: %v", err)
	}
	if !strings.Contains(confBefore.Content, "PresharedKey = "+awgtest.Key(4)) {
		t.Error("exported conf must embed the server PSK (согласован с [Peer])")
	}
	pubBefore := h.conf().Peers()[0].PublicKey

	// Disable: peer исчез из конфига, запись осталась с теми же ключами.
	if err := h.svc.SetEnabled(ctx, created.ID, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if h.conf().HasPeer(pubBefore) {
		t.Error("peer still in conf after disable")
	}
	stored, found, err := h.st.GetClient(created.ID)
	if err != nil || !found {
		t.Fatalf("GetClient: found=%v err=%v", found, err)
	}
	if stored.Enabled {
		t.Error("enabled flag must be false")
	}
	if stored.PrivateKey != created.PrivateKey || stored.PublicKey != created.PublicKey {
		t.Error("keys changed by disable")
	}
	if got := h.eventCount(store.EventClientDisabled); got != 1 {
		t.Errorf("client_disabled events = %d, want 1", got)
	}
	// Экспорт продолжает работать для отключённого клиента и не меняется.
	confDisabled, err := h.svc.ClientConf(ctx, created.ID)
	if err != nil {
		t.Fatalf("ClientConf after disable: %v", err)
	}
	if confDisabled.Content != confBefore.Content || confDisabled.FileName != confBefore.FileName {
		t.Error(".conf changed while disabled")
	}

	// Enable: секция возвращается с тем же pubkey, файл байт-в-байт как до disable.
	if err := h.svc.SetEnabled(ctx, created.ID, true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if h.confText() != origConf {
		t.Errorf("conf bytes differ after disable/enable:\n--- before ---\n%s\n--- after ---\n%s",
			origConf, h.confText())
	}
	stored, _, _ = h.st.GetClient(created.ID)
	if !stored.Enabled || stored.PrivateKey != created.PrivateKey {
		t.Errorf("record after enable = %+v", stored)
	}
	if got := h.eventCount(store.EventClientEnabled); got != 1 {
		t.Errorf("client_enabled events = %d, want 1", got)
	}
	// Идемпотентность: повторные вызовы ничего не меняют и не пишут событий.
	syncsBefore := len(h.fake.SyncConfCalls())
	if err := h.svc.SetEnabled(ctx, created.ID, true); err != nil {
		t.Fatalf("second enable: %v", err)
	}
	if h.eventCount(store.EventClientEnabled) != 1 || h.eventCount(store.EventClientDisabled) != 1 {
		t.Error("idempotent enable must not add events")
	}
	if len(h.fake.SyncConfCalls()) != syncsBefore {
		t.Error("idempotent enable must not re-run syncconf")
	}
	// Реальная смена — ровно один syncconf и одно событие; повтор отката — ничего.
	if err := h.svc.SetEnabled(ctx, created.ID, false); err != nil {
		t.Fatalf("second disable: %v", err)
	}
	if err := h.svc.SetEnabled(ctx, created.ID, false); err != nil {
		t.Fatalf("third disable: %v", err)
	}
	if got := len(h.fake.SyncConfCalls()); got != syncsBefore+1 {
		t.Errorf("syncconf calls = %d, want %d (ровно одна реальная смена)", got, syncsBefore+1)
	}
	if h.eventCount(store.EventClientEnabled) != 1 || h.eventCount(store.EventClientDisabled) != 2 {
		t.Error("events must reflect exactly one real state change")
	}
}

// TestDeleteCleansConfAndReleasesIP — удаление: [Peer] убран, конфиг чист
// (байты как до создания), связанные записи и событие — одной транзакцией,
// адрес снова доступен.
func TestDeleteCleansConfAndReleasesIP(t *testing.T) {
	h := newHarness(t, "")
	ctx := context.Background()
	orig := h.confText()

	created, err := h.svc.Create(ctx, CreateInput{Name: "bob"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := h.svc.Delete(ctx, created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if h.confText() != orig {
		t.Errorf("conf not clean after delete:\n%s", h.confText())
	}
	if _, found, _ := h.st.GetClient(created.ID); found {
		t.Error("record still exists")
	}
	if got := h.eventCount(store.EventClientDeleted); got != 1 {
		t.Errorf("client_deleted events = %d, want 1", got)
	}
	// ip_alloc освобождён: следующий клиент получает тот же первый адрес.
	next, err := h.svc.Create(ctx, CreateInput{Name: "carol"})
	if err != nil {
		t.Fatalf("Create #2: %v", err)
	}
	if next.VPNIP != "10.8.1.1" {
		t.Errorf("released IP not reused: %s", next.VPNIP)
	}

	// Сбой syncconf при удалении: ничего не изменилось + событие сбоя.
	h.fake.Fail["bash -c awg syncconf awg0 <(awg-quick strip "+h.confPath+")"] = errors.New("down")
	before := h.confText()
	if err := h.svc.Delete(ctx, next.ID); err == nil {
		t.Fatal("expected syncconf failure")
	}
	if h.confText() != before {
		t.Error("conf changed despite failed syncconf")
	}
	if _, found, _ := h.st.GetClient(next.ID); !found {
		t.Error("record deleted despite failed syncconf")
	}
	if got := h.eventCount(store.EventConfigApplyFailed); got != 1 {
		t.Errorf("config_apply_failed events = %d, want 1", got)
	}
}

// TestCreateRollsBackWhenSyncconfFails — сбой на шаге 2 протокола A7: файл
// возвращён к исходным байтам, store не тронут.
func TestCreateRollsBackWhenSyncconfFails(t *testing.T) {
	h := newHarness(t, "")
	before := h.confText()
	h.fake.Fail["bash -c awg syncconf awg0 <(awg-quick strip "+h.confPath+")"] = errors.New("denied")

	if _, err := h.svc.Create(context.Background(), CreateInput{Name: "x"}); err == nil {
		t.Fatal("expected failure")
	}
	if h.confText() != before {
		t.Errorf("conf not rolled back:\n%s", h.confText())
	}
	clients, err := h.st.ListClients()
	if err != nil {
		t.Fatal(err)
	}
	if len(clients) != 0 {
		t.Errorf("store has %d clients, want 0", len(clients))
	}
	if got := h.eventCount(store.EventConfigApplyFailed); got != 1 {
		t.Errorf("config_apply_failed events = %d, want 1", got)
	}

	// Реконсиляция после сбоя не видит дрейфа (файл откатился).
	delete(h.fake.Fail, "bash -c awg syncconf awg0 <(awg-quick strip "+h.confPath+")")
	drift, err := h.svc.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if !drift.empty() {
		t.Errorf("drift after rollback = %+v, want empty", drift)
	}
}

// TestFailApplyDetailMarker — failApply маркирует РАСПОЗНАННУЮ причину в
// Detail события нейтральным маркером (op|interface_unavailable), причину без
// сигнатуры — нет; SplitApplyDetail разбирает обе формы обратно (op, cause).
func TestFailApplyDetailMarker(t *testing.T) {
	h := newHarness(t, "")
	h.svc.failApply("create", errors.New("Unable to retrieve current interface configuration"))
	h.svc.failApply("disable", errors.New("denied"))
	evs, err := h.st.ListEvents(0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, ev := range evs {
		if ev.Type == store.EventConfigApplyFailed {
			op, cause := SplitApplyDetail(ev.Detail)
			got[op] = cause
		}
	}
	if len(got) != 2 || got["create"] != CauseInterfaceUnavailable || got["disable"] != "" {
		t.Errorf("event details = %v, want create|%s + disable (без маркера)", got, CauseInterfaceUnavailable)
	}
}

// TestBulkHandlesPartialFailures — массовые операции: ошибка одного клиента не
// прерывает цикл, результат детализирует succeeded/failed.
func TestBulkHandlesPartialFailures(t *testing.T) {
	h := newHarness(t, "")
	ctx := context.Background()
	a, err := h.svc.Create(ctx, CreateInput{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.svc.SetEnabled(ctx, a.ID, false); err != nil {
		t.Fatal(err)
	}

	unknown := "0123456789abcdef" // валидный формат, записи нет
	res, err := h.svc.Bulk(ctx, ActionEnable, []string{a.ID, unknown, "bad-id", a.ID})
	if err != nil {
		t.Fatalf("Bulk: %v", err)
	}
	if res.Requested != 3 { // a.ID продублирован → дедупликация
		t.Errorf("requested = %d, want 3", res.Requested)
	}
	if len(res.Succeeded) != 1 || res.Succeeded[0] != a.ID {
		t.Errorf("succeeded = %v", res.Succeeded)
	}
	if len(res.Failed) != 2 {
		t.Errorf("failed = %v, want 2 items", res.Failed)
	}
	stored, _, _ := h.st.GetClient(a.ID)
	if !stored.Enabled {
		t.Error("bulk enable must have applied to the valid client")
	}
	if got := h.eventCount(store.EventConfigApplyFailed); got != 0 {
		t.Errorf("config_apply_failed = %d, want 0 (invalid id/not found не пишут событий применения)", got)
	}

	if _, err := h.svc.Bulk(ctx, "destroy", []string{a.ID}); !errors.Is(err, ErrInvalidAction) {
		t.Errorf("invalid action err = %v", err)
	}
}

// TestReconcileDetectsDriftOnce — трёхсторонний join: orphan (конфиг без
// записи), missing (enabled без секции), not_applied (секция без peer в
// интерфейсе), runtime_only (peer в интерфейсе без секции) → по одному
// событию каждого типа; повторный запуск без изменений событий не добавляет.
func TestReconcileDetectsDriftOnce(t *testing.T) {
	h := newHarness(t, "")
	ctx := context.Background()

	// 1. Настоящий клиент: секция в конфиге, но интерфейс её «не видит».
	real, err := h.svc.Create(ctx, CreateInput{Name: "real"})
	if err != nil {
		t.Fatal(err)
	}
	// 2. Orphan: rogue-секция без записи панели (и она применена в интерфейсе).
	roguePub := awgtest.Key(71)
	rogueIP := "10.8.1.99"
	conf := h.conf()
	if err := conf.AddPeer(awg.NewPeerSection(roguePub, awgtest.Key(4), rogueIP+"/32")); err != nil {
		t.Fatal(err)
	}
	if err := conf.Save(h.confPath); err != nil {
		t.Fatal(err)
	}
	// 3. Missing: enabled-запись без секции.
	if err := h.st.CreateClient(store.Client{
		ID: "aaaaaaaaaaaaaaaa", Name: "lost", VPNIP: "10.8.1.60",
		PublicKey: awgtest.Key(72), Enabled: true,
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	// 4. Runtime-only: peer в интерфейсе, которого нет в конфиге.
	runtimeOnlyIP := "10.8.1.77"
	h.fake.ShowAll = "interface: awg0\n\n" +
		"peer: " + roguePub + "\n  allowed ips: " + rogueIP + "/32\n\n" +
		"peer: " + awgtest.Key(73) + "\n  allowed ips: " + runtimeOnlyIP + "/32\n"

	drift, err := h.svc.Reconcile(ctx)
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if len(drift.Orphans) != 1 || drift.Orphans[0] != rogueIP+"/32" {
		t.Errorf("orphans = %v", drift.Orphans)
	}
	if len(drift.Missing) != 1 || drift.Missing[0] != "aaaaaaaaaaaaaaaa" {
		t.Errorf("missing = %v", drift.Missing)
	}
	if len(drift.NotApplied) != 1 || drift.NotApplied[0] != real.VPNIP+"/32" {
		t.Errorf("not_applied = %v, want [%s/32]", drift.NotApplied, real.VPNIP)
	}
	if len(drift.RuntimeOnly) != 1 || drift.RuntimeOnly[0] != runtimeOnlyIP+"/32" {
		t.Errorf("runtime_only = %v", drift.RuntimeOnly)
	}

	for _, typ := range []string{
		store.EventPeerOrphan, store.EventPeerMissing,
		store.EventPeerNotApplied, store.EventPeerRuntimeDrift,
	} {
		if got := h.eventCount(typ); got != 1 {
			t.Errorf("%s events = %d, want 1", typ, got)
		}
	}

	// Повторная сверка без изменений: событий не прибавляется (дедуп по снимку).
	if _, err := h.svc.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile #2: %v", err)
	}
	for _, typ := range []string{
		store.EventPeerOrphan, store.EventPeerMissing,
		store.EventPeerNotApplied, store.EventPeerRuntimeDrift,
	} {
		if got := h.eventCount(typ); got != 1 {
			t.Errorf("%s events after rerun = %d, want 1 (дедупликация)", typ, got)
		}
	}
}

// allowedIPsIndex — ip → публичные ключи секций, его делящих: коллизия /32
// (два peer с одним AllowedIPs) обязана отсутствовать в любом состоянии.
func (h *harness) allowedIPsIndex() map[string][]string {
	h.t.Helper()
	idx := map[string][]string{}
	for _, p := range h.conf().Peers() {
		idx[p.AllowedIPs] = append(idx[p.AllowedIPs], p.PublicKey)
	}
	return idx
}

func (h *harness) assertNoAllowedIPsCollision() {
	h.t.Helper()
	for ip, pubs := range h.allowedIPsIndex() {
		if len(pubs) > 1 {
			h.t.Errorf("AllowedIPs %s shared by %d peers: %v (trie перезаписывает маршрут чужого устройства)",
				ip, len(pubs), pubs)
		}
	}
}

// TestCreateSkipsAddressTakenByManualPeerSection — регрессия M1: orphan-секция
// [Peer] с НИЗКИМ адресом (добавлена вручную официальным механизмом, записи в
// store нет) обязана быть обойдена аллокатором: следующее создание получает
// следующий свободный адрес, второго peer с тем же /32 в конфиге не появляется,
// а само легитимное создание не отклоняется (ТЗ §3.4/§4.1).
func TestCreateSkipsAddressTakenByManualPeerSection(t *testing.T) {
	h := newHarness(t, "")
	ctx := context.Background()

	manualPub := awgtest.Key(71)
	conf := h.conf()
	if err := conf.AddPeer(awg.NewPeerSection(manualPub, awgtest.Key(4), "10.8.1.1/32")); err != nil {
		t.Fatalf("AddPeer: %v", err)
	}
	if err := conf.Save(h.confPath); err != nil {
		t.Fatalf("Save: %v", err)
	}
	manual := h.confText()

	created, err := h.svc.Create(ctx, CreateInput{Name: "late"})
	if err != nil {
		t.Fatalf("legitimate create must not be rejected: %v", err)
	}
	if created.VPNIP != "10.8.1.2" {
		t.Errorf("allocated IP = %s, want 10.8.1.2 (ручная секция 10.8.1.1 обойдена)", created.VPNIP)
	}
	// Ручная секция не переписана: её байты остались префиксом файла.
	if got := h.confText(); !strings.HasPrefix(got, manual) {
		t.Errorf("manual peer section was rewritten:\n%s", got)
	}
	h.assertNoAllowedIPsCollision()
	// Чужой адрес в store не записан.
	clients, err := h.st.ListClients()
	if err != nil {
		t.Fatalf("ListClients: %v", err)
	}
	if len(clients) != 1 || clients[0].VPNIP != "10.8.1.2" {
		t.Errorf("store clients = %+v, want only 10.8.1.2", clients)
	}
}

// TestCreateSkipsAddressTakenByRuntimePeer — вторая сторона M1: peer,
// существующий ТОЛЬКО в интерфейсе (drift runtime-only), занимает адрес и при
// успешном опросе обходится аллокатором; отказ опроса, в свою очередь, не
// превращается в отказ легитимного создания.
func TestCreateSkipsAddressTakenByRuntimePeer(t *testing.T) {
	h := newHarness(t, "")
	ctx := context.Background()

	h.fake.ShowAll = "interface: awg0\n\npeer: " + awgtest.Key(73) + "\n  allowed ips: 10.8.1.1/32\n"

	created, err := h.svc.Create(ctx, CreateInput{Name: "late"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.VPNIP != "10.8.1.2" {
		t.Errorf("allocated IP = %s, want 10.8.1.2 (runtime-peer 10.8.1.1 обойдён)", created.VPNIP)
	}

	// Опрос недоступен: runtime необязателен, создание проходит, конфиг
	// остаётся без дублей /32 (учёт ведётся по конфигу и store).
	h.fake.Fail["awg show all"] = errors.New("awg down")
	second, err := h.svc.Create(ctx, CreateInput{Name: "probe-down"})
	if err != nil {
		t.Fatalf("create with failed probe must not be rejected: %v", err)
	}
	h.assertNoAllowedIPsCollision()
	if second.VPNIP == created.VPNIP {
		t.Errorf("both clients got %s", second.VPNIP)
	}
}

// syncConfGate — исполнитель, останавливающийся на ПЕРВОМ syncconf (шаг 2
// протокола A7), не удерживая мьютекс фейка: тест держит переходное состояние
// «файл сохранён, syncconf не выполнен, commit store не выполнен», чтобы
// параллельная реконсиляция читала conf/store/runtime именно в этом окне.
type syncConfGate struct {
	inner   awg.Runner
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (g *syncConfGate) Output(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
	if name == "bash" && len(args) == 2 && args[0] == "-c" && strings.Contains(args[1], "syncconf") {
		first := false
		g.once.Do(func() { close(g.entered); first = true })
		if first {
			select {
			case <-g.release:
			case <-time.After(gateBackstop):
			}
		}
	}
	return g.inner.Output(ctx, stdin, name, args...)
}

const (
	// reconcileWindowGuard — окно ожидания сверки в переходном состоянии A7:
	// на корректном коде сверка ждёт confMu и в окно не заходит (guard
	// ограничивает ожидание; вердикт от тайминга не зависит — чистое состояние
	// она увидит после завершения мутации в любом случае), на дефектном —
	// сверка отрабатывает в окне за порядки меньше этой границы.
	reconcileWindowGuard = time.Second
	// gateBackstop — страховка, чтобы мутация не зависла, если сверка не
	// завершится (тест всегда закрывает release).
	gateBackstop = 30 * time.Second
)

// TestReconcileDuringMutationSeesConsistentSnapshot — регрессия L1: сверка,
// запущенная параллельно мутации в переходном окне A7 (файл сохранён,
// syncconf/commit не выполнены), обязана ждать confMu и увидеть
// согласованное состояние: ложных peer_orphan/peer_not_applied нет, снимок-дедуп
// не порчен. Настоящий дрейф по-прежнему фиксируется (см.
// TestReconcileDetectsDriftOnce).
func TestReconcileDuringMutationSeesConsistentSnapshot(t *testing.T) {
	h := newHarness(t, "")
	ctx := context.Background()

	// Первый генерируемый ключ детерминирован фейком: его peer и появится в конфиге.
	pub := awgtest.DerivePub(h.fake.NextGenKey())
	gate := &syncConfGate{
		inner: h.fake, entered: make(chan struct{}), release: make(chan struct{}),
	}
	rt := &awg.Runtime{
		Runner:   gate,
		Iface:    awg.DefaultInterface,
		ConfPath: h.confPath,
		DataRoot: h.dataRoot,
	}
	svc, err := New(Options{Store: h.st, Runtime: rt})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// До применения интерфейс peer ещё не содержит.
	h.fake.ShowAll = "interface: awg0\n"

	type recResult struct {
		drift Drift
		err   error
	}
	recDone := make(chan recResult, 1)
	created := make(chan store.Client, 1)
	createErr := make(chan error, 1)
	go func() {
		c, err := svc.Create(ctx, CreateInput{Name: "raced"})
		if err != nil {
			createErr <- err
			return
		}
		created <- c
	}()

	// Окно A7 открыто: файл уже сохранён, syncconf в полёте, записи ещё нет.
	<-gate.entered
	go func() {
		d, err := svc.Reconcile(ctx)
		recDone <- recResult{d, err}
	}()
	var res recResult
	reconciledInWindow := false
	select {
	case res = <-recDone:
		reconciledInWindow = true // дефект: сверка отработала в переходном состоянии
	case <-time.After(reconcileWindowGuard):
	}

	// Интерфейс «догоняет» конфиг до завершения мутации.
	h.fake.ShowAll = "interface: awg0\n\npeer: " + pub + "\n  allowed ips: 10.8.1.1/32\n"
	close(gate.release)

	if !reconciledInWindow {
		select {
		case res = <-recDone:
		case <-time.After(gateBackstop):
			t.Fatal("Reconcile did not finish")
		}
	}
	select {
	case err := <-createErr:
		t.Fatalf("Create: %v", err)
	case c := <-created:
		if c.VPNIP != "10.8.1.1" {
			t.Errorf("allocated IP = %s, want 10.8.1.1", c.VPNIP)
		}
	}

	if res.err != nil {
		t.Fatalf("Reconcile: %v", res.err)
	}
	if !res.drift.empty() {
		t.Errorf("drift observed during an in-flight mutation = %+v, want empty", res.drift)
	}
	for _, typ := range []string{
		store.EventPeerOrphan, store.EventPeerMissing,
		store.EventPeerNotApplied, store.EventPeerRuntimeDrift,
	} {
		if n := h.eventCount(typ); n != 0 {
			t.Errorf("%s events = %d, want 0 (ложное событие из переходного состояния A7)", typ, n)
		}
	}
	// Снимок-дедуп не порчен: повторная сверка согласованного состояния
	// событий не добавляет.
	if _, err := svc.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile #2: %v", err)
	}
	for _, typ := range []string{
		store.EventPeerOrphan, store.EventPeerMissing,
		store.EventPeerNotApplied, store.EventPeerRuntimeDrift,
	} {
		if n := h.eventCount(typ); n != 0 {
			t.Errorf("%s events after rerun = %d, want 0", typ, n)
		}
	}
}

// TestMarkAllowedIPsShapes — форма записи AllowedIPs: одиночный адрес,
// список через запятую с пробелами, мусор пропускается. Занятыми становятся
// ВСЕ адреса секции — иначе аллокатор вернёт второй адрес чужого peer.
func TestMarkAllowedIPsShapes(t *testing.T) {
	cases := []struct {
		raw  string
		want []string
	}{
		{"10.8.1.5/32", []string{"10.8.1.5"}},
		{"10.8.1.5/32, 10.8.1.6/32", []string{"10.8.1.5", "10.8.1.6"}},
		{"", nil},
		{"not-an-address", nil},
		// Пробелы, запятые и мусор между адресами: валидные записи не теряются.
		{" 10.8.1.9/32 , garbage, 10.8.1.10/32", []string{"10.8.1.9", "10.8.1.10"}},
	}
	for _, tc := range cases {
		used := map[string]bool{}
		markAllowedIPs(used, tc.raw)
		if len(used) != len(tc.want) {
			t.Errorf("markAllowedIPs(%q) = %v, want %v", tc.raw, used, tc.want)
			continue
		}
		for _, ip := range tc.want {
			if !used[ip] {
				t.Errorf("markAllowedIPs(%q) missed %s", tc.raw, ip)
			}
		}
	}
}

// TestListJoinsRuntimeStatuses — список: статусы только из awg show, online по
// свежести handshake, недоступный опрос — RuntimeOK=false, а не «offline».
func TestListJoinsRuntimeStatuses(t *testing.T) {
	h := newHarness(t, "")
	ctx := context.Background()
	created, err := h.svc.Create(ctx, CreateInput{Name: "dana"})
	if err != nil {
		t.Fatal(err)
	}

	// Peer в интерфейсе со свежим handshake.
	h.fake.ShowAll = "interface: awg0\n\npeer: " + created.PublicKey + "\n" +
		"  endpoint: 203.0.113.9:40000\n  allowed ips: " + created.VPNIP + "/32\n" +
		"  latest handshake: 30 seconds ago\n"
	h.fake.Transfer = created.PublicKey + "\t111\t222\n"

	res, err := h.svc.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if !res.RuntimeOK || len(res.Rows) != 1 {
		t.Fatalf("result = %+v", res)
	}
	row := res.Rows[0]
	if !row.PeerPresent || !row.Online || !row.CountersOK {
		t.Errorf("row = %+v", row)
	}
	if row.Status.RXBytes != 111 || row.Status.TXBytes != 222 {
		t.Errorf("counters = rx %d tx %d — направления как в transfer", row.Status.RXBytes, row.Status.TXBytes)
	}
	if row.Status.Endpoint != "203.0.113.9:40000" {
		t.Errorf("endpoint = %q", row.Status.Endpoint)
	}
	if row.Status.HandshakeAgo != 30*time.Second {
		t.Errorf("handshake = %v", row.Status.HandshakeAgo)
	}

	// Давний handshake → не online (порог 180s по умолчанию).
	h.fake.ShowAll = "interface: awg0\n\npeer: " + created.PublicKey + "\n" +
		"  allowed ips: " + created.VPNIP + "/32\n  latest handshake: 10 minutes ago\n"
	res, err = h.svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rows[0].PeerPresent && res.Rows[0].Online {
		t.Error("10-minute-old handshake must not be online")
	}
	if res.Threshold != DefaultOnlineThreshold {
		t.Errorf("threshold = %v, want %v", res.Threshold, DefaultOnlineThreshold)
	}

	// Недоступный опрос: RuntimeOK=false, статусы пустые, ошибки нет.
	h.fake.Fail["awg show all"] = errors.New("no awg")
	res, err = h.svc.List(ctx)
	if err != nil {
		t.Fatalf("List with broken probe must not fail: %v", err)
	}
	if res.RuntimeOK || res.Rows[0].PeerPresent || res.Rows[0].Online {
		t.Errorf("rows must not claim runtime facts: %+v", res.Rows[0])
	}
}

// TestExportsRequireEndpointAndAreDeterministic — без SERVER_ENDPOINT экспорт
// недоступен (ErrEndpointUnset); с ним — .conf/vpn:///ZIP работают, ZIP
// детерминирован (байты повторяются), имена уникальны.
func TestExportsRequireEndpointAndAreDeterministic(t *testing.T) {
	ctx := context.Background()

	noEP := newHarness(t, "")
	c, err := noEP.svc.Create(ctx, CreateInput{Name: "zoe"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := noEP.svc.ClientConf(ctx, c.ID); !errors.Is(err, ErrEndpointUnset) {
		t.Errorf("ClientConf err = %v, want ErrEndpointUnset", err)
	}
	if _, err := noEP.svc.VPNURL(ctx, c.ID); !errors.Is(err, ErrEndpointUnset) {
		t.Errorf("VPNURL err = %v, want ErrEndpointUnset", err)
	}
	if _, err := noEP.svc.ZIP(ctx); !errors.Is(err, ErrEndpointUnset) {
		t.Errorf("ZIP err = %v, want ErrEndpointUnset", err)
	}

	h := newHarness(t, "vpn.example.test:51820") // DNAT: внешний порт переопределяет ListenPort
	names := []string{"alice", "Олег-телефон"}
	ids := make([]string, 0, 2)
	for _, n := range names {
		cl, err := h.svc.Create(ctx, CreateInput{Name: n})
		if err != nil {
			t.Fatalf("Create(%s): %v", n, err)
		}
		ids = append(ids, cl.ID)
	}

	conf, err := h.svc.ClientConf(ctx, ids[0])
	if err != nil {
		t.Fatalf("ClientConf: %v", err)
	}
	if conf.FileName != ConfFileName {
		t.Errorf("file name = %q, want %q", conf.FileName, ConfFileName)
	}
	if !strings.Contains(conf.Content, "Endpoint = vpn.example.test:51820") {
		t.Errorf("endpoint override not applied:\n%s", conf.Content)
	}

	link, err := h.svc.VPNURL(ctx, ids[0])
	if err != nil {
		t.Fatalf("VPNURL: %v", err)
	}
	payload, err := awg.DecodeVPNURL(link)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !bytes.Contains(payload, []byte(`"hostName":"vpn.example.test"`)) ||
		!bytes.Contains(payload, []byte(`"defaultContainer":"amnezia-awg2"`)) {
		t.Errorf("payload lacks metadata: %s", payload)
	}

	zip1, err := h.svc.ZIP(ctx)
	if err != nil {
		t.Fatalf("ZIP: %v", err)
	}
	zip2, err := h.svc.ZIP(ctx)
	if err != nil {
		t.Fatalf("ZIP #2: %v", err)
	}
	if !bytes.Equal(zip1, zip2) {
		t.Error("ZIP must be deterministic")
	}
	zr, err := zip.NewReader(bytes.NewReader(zip1), int64(len(zip1)))
	if err != nil {
		t.Fatalf("zip open: %v", err)
	}
	got := map[string]bool{}
	for _, f := range zr.File {
		got[f.Name] = true
	}
	if len(got) != 2 {
		t.Fatalf("zip entries = %v", got)
	}
	for name := range got {
		if !strings.HasSuffix(name, "-"+ConfFileName) {
			t.Errorf("entry %q lacks official suffix", name)
		}
	}
	if !got["alice-"+ids[0][:8]+"-"+ConfFileName] {
		t.Errorf("entries = %v, want deterministic slug-id naming", got)
	}
}

// TestValidationAndUnknownIDs — доменные правила ввода и защита id.
func TestValidationAndUnknownIDs(t *testing.T) {
	h := newHarness(t, "")
	ctx := context.Background()

	for _, bad := range []string{"", "   ", strings.Repeat("я", nameMaxRunes+1), "line\nbreak"} {
		if _, err := h.svc.Create(ctx, CreateInput{Name: bad}); !errors.Is(err, ErrInvalidName) {
			t.Errorf("name %q err = %v, want ErrInvalidName", bad, err)
		}
	}
	if _, err := h.svc.Create(ctx, CreateInput{Name: "ok", Notes: strings.Repeat("н", notesMaxRunes+1)}); !errors.Is(err, ErrInvalidNotes) {
		t.Errorf("long notes err = %v", err)
	}
	// Многострочные заметки разрешены.
	if _, err := h.svc.Create(ctx, CreateInput{Name: "ok", Notes: "line1\nline2"}); err != nil {
		t.Errorf("multiline notes rejected: %v", err)
	}

	for _, bad := range []string{"", "abc", "ZZZZZZZZZZZZZZZZ", "../../../etc/passwd"} {
		if err := validID(bad); !errors.Is(err, ErrInvalidID) {
			t.Errorf("validID(%q) = %v", bad, err)
		}
	}
	if _, err := h.svc.ClientConf(ctx, "nope"); !errors.Is(err, ErrInvalidID) {
		t.Errorf("ClientConf bad id err = %v", err)
	}
	cl, err := h.svc.Create(ctx, CreateInput{Name: "victim"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.ClientConf(ctx, "ffffffffffffffff"); !errors.Is(err, store.ErrClientNotFound) {
		t.Errorf("ClientConf unknown id err = %v", err)
	}
	if err := h.svc.Delete(ctx, "ffffffffffffffff"); !errors.Is(err, store.ErrClientNotFound) {
		t.Errorf("Delete unknown id err = %v", err)
	}
	_ = cl
}
