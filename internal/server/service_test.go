package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/awg/awgtest"
	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/store"
)

type harness struct {
	t        *testing.T
	st       store.Store
	svc      *Service
	fake     *awgtest.FakeRunner
	rt       *awg.Runtime
	lock     sync.Locker
	confPath string
	logs     *bytes.Buffer
}

// failSettingsStore — store, у которого падает запись настроек сервера
// (смоделировать сбой шага 3 протокола A7, не ломая чтение).
type failSettingsStore struct {
	store.Store
	fail bool
}

func (f *failSettingsStore) PutSetting(key, value string) error {
	if f.fail && strings.HasPrefix(key, "server.") {
		return errors.New("simulated settings write failure")
	}
	return f.Store.PutSetting(key, value)
}

// PutSettings — батч того же шага 3: отказ моделируется на всём батче
// server.*-ключей (запись частями инвариант A7 больше не выполняется).
func (f *failSettingsStore) PutSettings(writes map[string]string) error {
	if f.fail {
		for k := range writes {
			if strings.HasPrefix(k, "server.") {
				return errors.New("simulated settings write failure")
			}
		}
	}
	return f.Store.PutSettings(writes)
}

// endpointFailingStore — при включённом failing падает ТОЛЬКО запись
// server.endpoint (второй ключ батча dns+endpoint): воспроизводит частичный
// сбой commit store, чтобы доказать all-or-nothing батча настроек (инвариант
// A7). Вложенному store батч раскладывается по одному ключу — атомарность
// гарантирует транзакция BoltStore, обёртка же моделирует только ОТКАЗ
// конкретного ключа.
type endpointFailingStore struct {
	store.Store
	failing bool
}

func (f *endpointFailingStore) PutSetting(key, value string) error {
	if f.failing && key == store.KeyServerEndpoint {
		return errors.New("simulated endpoint write failure")
	}
	return f.Store.PutSetting(key, value)
}

func (f *endpointFailingStore) PutSettings(writes map[string]string) error {
	if f.failing {
		if _, ok := writes[store.KeyServerEndpoint]; ok {
			return errors.New("simulated endpoint write failure")
		}
	}
	return f.Store.PutSettings(writes)
}

func newHarness(t *testing.T, wrap func(store.Store) store.Store) *harness {
	t.Helper()
	dir := t.TempDir()
	bolt, err := store.Open(filepath.Join(dir, "panel", store.DBFileName))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { bolt.Close() })
	var st store.Store = bolt
	if wrap != nil {
		st = wrap(bolt)
	}

	dataRoot := filepath.Join(dir, "awg")
	if err := awgtest.SeedServerFiles(dataRoot); err != nil {
		t.Fatalf("SeedServerFiles: %v", err)
	}
	confPath := filepath.Join(dataRoot, "awg0.conf")
	// Клиентская секция в конфиге: правки настроек обязаны её не трогать.
	appendPeer(t, confPath, awgtest.Key(31), "10.8.1.5/32")

	fake := awgtest.New()
	rt := &awg.Runtime{
		Runner:   fake,
		Iface:    awg.DefaultInterface,
		ConfPath: confPath,
		DataRoot: dataRoot,
	}
	logs := &bytes.Buffer{}
	lock := &sync.Mutex{} // общий confMu с доменом клиентов (как в cmd/panel)
	svc, err := New(Options{
		Store:           st,
		Runtime:         rt,
		Logger:          slog.New(slog.NewTextHandler(logs, nil)),
		EndpointDefault: "vpn.example.test",
		ConfLock:        lock,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return &harness{
		t: t, st: st, svc: svc, fake: fake, rt: rt, lock: lock,
		confPath: confPath, logs: logs,
	}
}

func appendPeer(t *testing.T, path, pub, allowed string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read conf: %v", err)
	}
	section := awg.NewPeerSection(pub, awgtest.Key(32), allowed).Raw()
	if err := os.WriteFile(path, append(data, []byte(section)...), 0o600); err != nil {
		t.Fatalf("append peer: %v", err)
	}
}

func (h *harness) conf() string {
	h.t.Helper()
	data, err := os.ReadFile(h.confPath)
	if err != nil {
		h.t.Fatalf("read conf: %v", err)
	}
	return string(data)
}

func (h *harness) params() map[string]string {
	h.t.Helper()
	c, err := awg.ParseConf([]byte(h.conf()))
	if err != nil {
		h.t.Fatalf("parse conf: %v", err)
	}
	return c.InterfaceParams()
}

// editConf — правка строк awg0.conf между шагами теста: моделирует ручную /
// чужую правку конфига (restore из бэкапа), которую панель не создавала.
// dropPrefix — удалить строки с этим префиксом; from/to — заменить строку.
func (h *harness) editConf(dropPrefix, from, to string) {
	h.t.Helper()
	data, err := os.ReadFile(h.confPath)
	if err != nil {
		h.t.Fatalf("read conf: %v", err)
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		if dropPrefix != "" && strings.HasPrefix(line, dropPrefix) {
			continue
		}
		if from != "" && line == from {
			line = to
		}
		out = append(out, line)
	}
	if err := os.WriteFile(h.confPath, []byte(strings.Join(out, "\n")), 0o600); err != nil {
		h.t.Fatalf("write conf: %v", err)
	}
}

func (h *harness) events(t *testing.T, typ string) []store.Event {
	t.Helper()
	all, err := h.st.ListEvents(50)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	var out []store.Event
	for _, ev := range all {
		if ev.Type == typ {
			out = append(out, ev)
		}
	}
	return out
}

// syncConfCalls / restartCalls — проверка шва применения (классы (а)/(б)).
func (h *harness) syncConfCalls() int {
	n := 0
	for _, c := range h.fake.Calls {
		if c.Name == "bash" && len(c.Args) == 2 && strings.Contains(c.Args[1], "syncconf") {
			n++
		}
	}
	return n
}

func (h *harness) restartCalls() (down, up int) {
	for _, c := range h.fake.Calls {
		if c.Name != "awg-quick" {
			continue
		}
		if c.Args[0] == "down" {
			down++
		}
		if c.Args[0] == "up" {
			up++
		}
	}
	return down, up
}

func (h *harness) assertNoFirewallCalls() {
	h.t.Helper()
	for _, c := range h.fake.Calls {
		joined := c.Name + " " + strings.Join(c.Args, " ")
		if strings.Contains(joined, "iptables") || strings.Contains(joined, "start.sh") {
			h.t.Errorf("firewall must not be re-executed: %q", joined)
		}
	}
}

// basicInput — валидный набор значений формы из текущего состояния.
func (h *harness) basicInput(t *testing.T) BasicInput {
	t.Helper()
	b, err := h.svc.basicOf(h.params())
	if err != nil {
		t.Fatalf("basicOf: %v", err)
	}
	return BasicInput{Basic: b}
}

func TestApplyAdvancedRequiresCompatibilityAck(t *testing.T) {
	h := newHarness(t, nil)
	before := h.conf()
	in := AdvancedInput{Advanced: advancedFrom(h.params())}
	in.H1 = "123456789"

	_, err := h.svc.ApplyAdvanced(context.Background(), in)
	var verrs ValidationErrors
	if !errors.As(err, &verrs) {
		t.Fatalf("expected validation error, got %v", err)
	}
	if code, ok := verrs.Get(FieldCompatibilityAck); !ok || code != CodeCompatibilityAck {
		t.Fatalf("missing compatibility acknowledgement error: %v", verrs)
	}
	if h.conf() != before || h.syncConfCalls() != 0 {
		t.Fatal("unconfirmed change touched configuration or runtime")
	}
	in.CompatibilityAck = true
	if _, err := h.svc.ApplyAdvanced(context.Background(), in); err != nil {
		t.Fatalf("confirmed change: %v", err)
	}
	if h.params()["H1"] != in.H1 || h.syncConfCalls() != 1 {
		t.Fatal("confirmed change did not apply")
	}
}

// TestApplyAdvancedAppliesLiveViaSyncConf — класс (а): device-level параметры
// применяются syncconf, перезапуска нет, [Peer]-секция не тронута, событие
// server_settings_applied фиксирует изменённые параметры.
func TestApplyAdvancedAppliesLiveViaSyncConf(t *testing.T) {
	h := newHarness(t, nil)

	in := AdvancedInput{Advanced: advancedFrom(h.params())}
	in.Jc = "7"
	in.RandomTrailers = "off"
	in.I1 = "<t>"

	res, err := h.svc.ApplyAdvanced(context.Background(), in)
	if err != nil {
		t.Fatalf("ApplyAdvanced: %v", err)
	}
	if !res.Applied() || res.Restarted {
		t.Fatalf("result = %+v", res)
	}
	if h.syncConfCalls() != 1 {
		t.Errorf("syncconf calls = %d, want 1", h.syncConfCalls())
	}
	if down, up := h.restartCalls(); down != 0 || up != 0 {
		t.Errorf("restart calls = down:%d up:%d, want none", down, up)
	}
	h.assertNoFirewallCalls()

	p := h.params()
	if p["Jc"] != "7" || p["RandomTrailers"] != "off" || p["# I1"] != "<t>" {
		t.Errorf("params = %v", p)
	}
	// [Peer]-секция байт-в-байт.
	if !strings.HasSuffix(h.conf(), awg.NewPeerSection(awgtest.Key(31), awgtest.Key(32), "10.8.1.5/32").Raw()) {
		t.Error("[Peer] section changed by settings apply")
	}

	evs := h.events(t, store.EventServerSettingsApplied)
	if len(evs) != 1 || !strings.Contains(evs[0].Detail, "Jc") ||
		!strings.Contains(evs[0].Detail, "RandomTrailers") {
		t.Errorf("events = %+v", evs)
	}
}

// TestValidationRunsBeforeMutation — невалидное значение НЕ трогает ни файл,
// ни интерфейс, ни store (валидация до применения, §5.1).
func TestValidationRunsBeforeMutation(t *testing.T) {
	h := newHarness(t, nil)
	before := h.conf()

	in := h.basicInput(t)
	in.ListenPort = "99999"
	in.MTU = "1400" // валидное, но применяться не будет
	_, err := h.svc.ApplyBasic(context.Background(), in)
	var verrs ValidationErrors
	if !errors.As(err, &verrs) {
		t.Fatalf("err = %v, want ValidationErrors", err)
	}
	if _, ok := verrs.Get(FieldListenPort); !ok {
		t.Errorf("listen_port not rejected: %v", verrs)
	}
	if h.conf() != before {
		t.Error("config mutated despite validation failure")
	}
	if len(h.fake.Calls) != 0 {
		t.Errorf("runtime touched despite validation failure: %+v", h.fake.Calls)
	}
	if len(h.events(t, store.EventServerApplyFailed)) != 0 {
		t.Error("validation failure must not write an apply-failed event")
	}
}

// TestSubnetChangeRejectedByService — политика подсети на уровне домена:
// смена сети отклоняется типизированной ошибкой, конфиг не меняется.
func TestSubnetChangeRejectedByService(t *testing.T) {
	h := newHarness(t, nil)
	before := h.conf()

	in := h.basicInput(t)
	in.Address = "10.9.1.1/24"
	in.RestartAck = true
	_, err := h.svc.ApplyBasic(context.Background(), in)
	var verrs ValidationErrors
	if !errors.As(err, &verrs) {
		t.Fatalf("err = %v, want ValidationErrors", err)
	}
	code, ok := verrs.Get(FieldAddress)
	if !ok || code != CodeSubnetLock {
		t.Errorf("address code = %q (%v), want %q", code, verrs, CodeSubnetLock)
	}
	if h.conf() != before {
		t.Error("config mutated despite subnet rejection")
	}
	if len(h.fake.Calls) != 0 {
		t.Errorf("runtime touched: %+v", h.fake.Calls)
	}
}

// TestRestartClassRequiresAcknowledgement — параметры класса (б) применяются
// только с подтверждением оператора (предупреждение + контролируемое
// применение, ТЗ §5).
func TestRestartClassRequiresAcknowledgement(t *testing.T) {
	h := newHarness(t, nil)
	before := h.conf()

	in := h.basicInput(t)
	in.MTU = "1400"
	_, err := h.svc.ApplyBasic(context.Background(), in)
	var verrs ValidationErrors
	if !errors.As(err, &verrs) {
		t.Fatalf("err = %v, want ValidationErrors", err)
	}
	if code, ok := verrs.Get(FieldRestartAck); !ok || code != CodeRestartAck {
		t.Errorf("restart_ack not rejected: %v", verrs)
	}
	if h.conf() != before {
		t.Error("config mutated without acknowledgement")
	}
	if len(h.fake.Calls) != 0 {
		t.Errorf("runtime touched without acknowledgement: %+v", h.fake.Calls)
	}
}

// TestRestartClassAppliesViaDownUp — класс (б): Address/MTU применяются только
// перезапуском интерфейса (down/up), firewall не перезапускается, событие
// interface_restarted пишется с параметрами перезапуска.
func TestRestartClassAppliesViaDownUp(t *testing.T) {
	h := newHarness(t, nil)

	in := h.basicInput(t)
	in.Address = "10.8.1.1/24"
	in.MTU = "1400"
	in.DNS = "1.1.1.1"
	in.RestartAck = true

	res, err := h.svc.ApplyBasic(context.Background(), in)
	if err != nil {
		t.Fatalf("ApplyBasic: %v", err)
	}
	if !res.Restarted {
		t.Fatalf("result = %+v, want Restarted", res)
	}
	down, up := h.restartCalls()
	if down != 1 || up != 1 {
		t.Errorf("restart calls = down:%d up:%d, want 1/1", down, up)
	}
	h.assertNoFirewallCalls()

	p := h.params()
	if p["Address"] != "10.8.1.1/24" || p["MTU"] != "1400" {
		t.Errorf("params = %v", p)
	}
	if v, ok, err := h.st.GetSetting(store.KeyServerDNS); err != nil || !ok || v != "1.1.1.1" {
		t.Errorf("dns setting = %q ok=%v err=%v", v, ok, err)
	}
	evs := h.events(t, store.EventInterfaceRestarted)
	if len(evs) != 1 || evs[0].Detail != "Address,MTU" {
		t.Errorf("restart events = %+v", evs)
	}
	if applied := h.events(t, store.EventServerSettingsApplied); len(applied) != 1 ||
		!strings.Contains(applied[0].Detail, "dns") {
		t.Errorf("settings events = %+v", applied)
	}
}

// TestListenPortAppliesViaSyncConfOnly — ListenPort в классе (а): живое
// применение без перезапуска (проверено на живом контейнере: `awg show
// awg0 listen-port` меняется сразу после syncconf).
func TestListenPortAppliesViaSyncConfOnly(t *testing.T) {
	h := newHarness(t, nil)

	in := h.basicInput(t)
	in.ListenPort = "60000"
	if _, err := h.svc.ApplyBasic(context.Background(), in); err != nil {
		t.Fatalf("ApplyBasic: %v", err)
	}
	if h.syncConfCalls() != 1 {
		t.Errorf("syncconf = %d, want 1", h.syncConfCalls())
	}
	if down, up := h.restartCalls(); down != 0 || up != 0 {
		t.Errorf("unexpected restart: down:%d up:%d", down, up)
	}
	if h.params()["ListenPort"] != "60000" {
		t.Errorf("ListenPort = %q", h.params()["ListenPort"])
	}
}

// TestClientAffectingSettingsOnlyTouchStore — класс (в): DNS и endpoint не
// попадают в серверный конфиг и не требуют обращения к интерфейсу.
func TestClientAffectingSettingsOnlyTouchStore(t *testing.T) {
	h := newHarness(t, nil)
	before := h.conf()

	in := h.basicInput(t)
	in.DNS = "9.9.9.9, 1.1.1.1"
	in.Endpoint = "vpn2.example.test:55424"

	res, err := h.svc.ApplyBasic(context.Background(), in)
	if err != nil {
		t.Fatalf("ApplyBasic: %v", err)
	}
	if res.Restarted || h.syncConfCalls() != 0 {
		t.Errorf("client-affecting settings must not touch the interface: %+v", res)
	}
	if len(h.fake.Calls) != 0 {
		t.Errorf("runtime calls: %+v", h.fake.Calls)
	}
	if h.conf() != before {
		t.Error("config changed by dns/endpoint settings")
	}
	if v, _, _ := h.st.GetSetting(store.KeyServerEndpoint); v != "vpn2.example.test:55424" {
		t.Errorf("endpoint setting = %q", v)
	}
	evs := h.events(t, store.EventServerSettingsApplied)
	if len(evs) != 1 || evs[0].Detail != "dns,endpoint" {
		t.Errorf("events = %+v", evs)
	}
}

// TestApplyRollsBackOnSyncConfFailure — сбой шага 2 протокола A7: файл
// откатывается к исходным байтам, ошибка типизирована, событие
// server_apply_failed пишется (деталь — имя операции).
func TestApplyRollsBackOnSyncConfFailure(t *testing.T) {
	h := newHarness(t, nil)
	before := h.conf()
	h.fake.Fail["bash -c awg syncconf awg0 <(awg-quick strip "+h.confPath+")"] =
		errors.New("simulated syncconf failure")

	in := AdvancedInput{Advanced: advancedFrom(h.params())}
	in.Jc = "9"
	_, err := h.svc.ApplyAdvanced(context.Background(), in)
	if !errors.Is(err, ErrMutationFailed) {
		t.Fatalf("err = %v, want ErrMutationFailed", err)
	}
	if h.conf() != before {
		t.Error("config not rolled back after syncconf failure")
	}
	evs := h.events(t, store.EventServerApplyFailed)
	if len(evs) != 1 || evs[0].Detail != "advanced" {
		t.Errorf("events = %+v", evs)
	}
	if strings.Contains(h.logs.String(), awgtest.Key(11)) ||
		strings.Contains(h.logs.String(), awgtest.Key(12)) {
		t.Error("secret leaked into the log")
	}
}

// TestApplyRollsBackOnRestartFailure — сбой перезапуска: конфиг возвращается к
// исходным байтам, компенсация пытается поднять интерфейс по исходному
// конфигу, событие server_apply_failed пишется.
func TestApplyRollsBackOnRestartFailure(t *testing.T) {
	h := newHarness(t, nil)
	before := h.conf()
	h.fake.Fail[awgtest.KeyOf("awg-quick", "up", h.confPath)] = errors.New("simulated up failure")

	in := h.basicInput(t)
	in.MTU = "1400"
	in.RestartAck = true
	_, err := h.svc.ApplyBasic(context.Background(), in)
	if !errors.Is(err, ErrMutationFailed) {
		t.Fatalf("err = %v, want ErrMutationFailed", err)
	}
	if h.conf() != before {
		t.Error("config not rolled back after restart failure")
	}
	if down, up := h.restartCalls(); down != 1 || up != 2 {
		// up: попытка применения + компенсационный подъём по исходному конфигу.
		t.Errorf("restart calls = down:%d up:%d, want 1/2", down, up)
	}
	h.assertNoFirewallCalls()
	if evs := h.events(t, store.EventServerApplyFailed); len(evs) != 1 {
		t.Errorf("events = %+v", evs)
	}
}

// TestApplyRollsBackOnStoreFailure — сбой шага 3 (commit store): файл
// откатывается к исходным байтам И применение повторяется на исходных байтах,
// чтобы runtime не остался с новым состоянием.
func TestApplyRollsBackOnStoreFailure(t *testing.T) {
	var st *failSettingsStore
	h := newHarness(t, func(inner store.Store) store.Store {
		st = &failSettingsStore{Store: inner, fail: true}
		return st
	})
	before := h.conf()

	in := h.basicInput(t)
	in.ListenPort = "60001" // правка конфига (класс (а))
	in.DNS = "9.9.9.9"      // + настройка store (шаг 3 упадёт)
	_, err := h.svc.ApplyBasic(context.Background(), in)
	if !errors.Is(err, ErrMutationFailed) {
		t.Fatalf("err = %v, want ErrMutationFailed", err)
	}
	st.fail = false
	if h.conf() != before {
		t.Error("config not rolled back after store failure")
	}
	// syncconf: первичное применение + повторное применение исходных байтов.
	if h.syncConfCalls() != 2 {
		t.Errorf("syncconf = %d, want 2 (apply + rollback reapply)", h.syncConfCalls())
	}
	if evs := h.events(t, store.EventServerApplyFailed); len(evs) != 1 {
		t.Errorf("events = %+v", evs)
	}
}

// TestApplyStoreBatchIsAllOrNothing — дискриминатор M1: отказ ТОЛЬКО второго
// ключа батча (endpoint) при успешном первом (dns) не оставляет в store НИ
// ОДНОЙ записи батча — оба ключа байт-в-байт исходны, файл и интерфейс не
// тронуты (класс (в)), событие server_apply_failed и ошибка ErrMutationFailed
// корректны. Частичная запись противоречит §11.2 («ничего не применено») и
// инварианту A7 («commit store — одна транзакция»).
func TestApplyStoreBatchIsAllOrNothing(t *testing.T) {
	var st *endpointFailingStore
	h := newHarness(t, func(inner store.Store) store.Store {
		st = &endpointFailingStore{Store: inner}
		return st
	})
	// Обе настройки заданы: сравниваем байт-в-байт до/после сбоя.
	if err := h.st.PutSetting(store.KeyServerDNS, "1.1.1.1"); err != nil {
		t.Fatalf("seed dns: %v", err)
	}
	if err := h.st.PutSetting(store.KeyServerEndpoint, "old.example.test"); err != nil {
		t.Fatalf("seed endpoint: %v", err)
	}
	before := h.conf()
	st.failing = true // отказ только второй ключ батча

	in := h.basicInput(t)
	in.DNS = "9.9.9.9"
	in.Endpoint = "new.example.test:55424"
	_, err := h.svc.ApplyBasic(context.Background(), in)
	if !errors.Is(err, ErrMutationFailed) {
		t.Fatalf("err = %v, want ErrMutationFailed", err)
	}

	if v, ok, err := h.st.GetSetting(store.KeyServerDNS); err != nil || !ok || v != "1.1.1.1" {
		t.Errorf("dns setting = %q ok=%v err=%v, want byte-identical original", v, ok, err)
	}
	if v, ok, err := h.st.GetSetting(store.KeyServerEndpoint); err != nil || !ok || v != "old.example.test" {
		t.Errorf("endpoint setting = %q ok=%v err=%v, want byte-identical original", v, ok, err)
	}
	if h.conf() != before {
		t.Error("config changed despite store batch failure")
	}
	if len(h.fake.Calls) != 0 {
		t.Errorf("runtime touched despite store batch failure: %+v", h.fake.Calls)
	}
	evs := h.events(t, store.EventServerApplyFailed)
	if len(evs) != 1 || evs[0].Detail != "settings" {
		t.Errorf("apply-failed events = %+v", evs)
	}
	if applied := h.events(t, store.EventServerSettingsApplied); len(applied) != 0 {
		t.Errorf("settings-applied events written on failure: %+v", applied)
	}
}

// TestRegenerateHPKRequiresConfirmation — регенерация только по явному
// подтверждению: без него конфиг и runtime не меняются.
func TestRegenerateHPKRequiresConfirmation(t *testing.T) {
	h := newHarness(t, nil)
	before := h.conf()

	if _, err := h.svc.RegenerateHPK(context.Background(), false); !errors.Is(err, ErrHPKConfirm) {
		t.Fatalf("err = %v, want ErrHPKConfirm", err)
	}
	if h.conf() != before {
		t.Error("config changed without confirmation")
	}
	if len(h.fake.Calls) != 0 {
		t.Errorf("runtime touched without confirmation: %+v", h.fake.Calls)
	}
}

// TestRegenerateHPKChangesKeyAndRequiresReissue — регенерация меняет ключ в
// [Interface], применяет его syncconf'ом (класс (а)) и пишет событие
// hpk_regenerated с числом клиентов, которым нужна перевыдача конфигов;
// новый ключ не попадает в лог (§13).
func TestRegenerateHPKChangesKeyAndRequiresReissue(t *testing.T) {
	h := newHarness(t, nil)
	oldKey := h.params()["HeaderProtectionKey"]
	if oldKey == "" {
		t.Fatal("sample config has no HeaderProtectionKey")
	}

	// Два клиента → деталь события = "2" (перевыдача обязательна).
	for i, ip := range []string{"10.8.1.6", "10.8.1.7"} {
		c := store.Client{
			ID: fmt.Sprintf("%016x", i+1), Name: "c", VPNIP: ip,
			PublicKey: awgtest.Key(byte(40 + i)), Enabled: true,
		}
		if err := h.st.CreateClient(c, time.Now()); err != nil {
			t.Fatalf("seed client: %v", err)
		}
	}

	count, err := h.svc.RegenerateHPK(context.Background(), true)
	if err != nil {
		t.Fatalf("RegenerateHPK: %v", err)
	}
	if count != 2 {
		t.Errorf("clients to reissue = %d, want 2", count)
	}
	newKey := h.params()["HeaderProtectionKey"]
	if newKey == "" || newKey == oldKey {
		t.Errorf("HeaderProtectionKey did not change (old=%q new=%q)", oldKey, newKey)
	}
	if h.syncConfCalls() != 1 {
		t.Errorf("syncconf = %d, want 1 (HPK — device-level, класс (а))", h.syncConfCalls())
	}
	if down, up := h.restartCalls(); down != 0 || up != 0 {
		t.Errorf("HPK regeneration must not restart the interface: down:%d up:%d", down, up)
	}
	evs := h.events(t, store.EventHPKRegenerated)
	if len(evs) != 1 || evs[0].Detail != "2" || evs[0].Severity != store.SeverityWarning {
		t.Errorf("events = %+v", evs)
	}
	if strings.Contains(h.logs.String(), newKey) || strings.Contains(h.logs.String(), oldKey) {
		t.Error("HeaderProtectionKey leaked into the log")
	}
}

// TestRegenerateHPKValidatesPaddingBeforeMutation — пред-валидация §5.1 для
// регенерации HPK: конфиг БЕЗ HPK (ручная правка/чужой конфиг/restore) с S1=5
// валиден сам по себе (hpkPresent=false), но регенерация создала бы «HPK +
// S1 < 12» → отказ валидационного класса по полю S1 (err.server.s_min) ДО
// генерации и записи: файл, runtime и журнал не меняются, genkey не вызывался.
func TestRegenerateHPKValidatesPaddingBeforeMutation(t *testing.T) {
	h := newHarness(t, nil)
	h.editConf("HeaderProtectionKey = ", "", "")
	h.editConf("", "S1 = 12", "S1 = 5")
	if p := h.params(); p["S1"] != "5" || p["HeaderProtectionKey"] != "" {
		t.Fatalf("precondition: S1=%q HPK=%q", p["S1"], p["HeaderProtectionKey"])
	}
	before := h.conf()

	_, err := h.svc.RegenerateHPK(context.Background(), true)
	var verrs ValidationErrors
	if !errors.As(err, &verrs) {
		t.Fatalf("err = %v, want ValidationErrors", err)
	}
	if code, ok := verrs.Get("S1"); !ok || code != CodeSMin {
		t.Errorf("S1 code = %q (%v), want %q", code, verrs, CodeSMin)
	}
	if _, ok := verrs.Get("S2"); ok {
		t.Errorf("S2 = 12 must not be rejected: %v", verrs)
	}
	if h.conf() != before {
		t.Error("config mutated despite validation failure")
	}
	if len(h.fake.Calls) != 0 {
		t.Errorf("runtime touched despite validation failure (genkey/syncconf): %+v", h.fake.Calls)
	}
	if evs := h.events(t, store.EventHPKRegenerated); len(evs) != 0 {
		t.Errorf("hpk events written on validation failure: %+v", evs)
	}
	if evs := h.events(t, store.EventServerApplyFailed); len(evs) != 0 {
		t.Errorf("validation failure must not write an apply-failed event: %+v", evs)
	}
}

// TestRegenerateHPKWithUnsetPaddingPassesPreValidation — ветка «S1–S4 не
// заданы вовсе»: общие правила §12.4 допускают незаданный Advanced-параметр
// (пустое значение валидно, когда параметра в конфиге нет), и регенерация
// следует ТОМ ЖЕ правилу — новую обязательность вторым владельцем не вводим.
// Пред-проверка пропускает такое состояние; решение о совместимости принимает
// устройство на шаге применения (тест ниже — при отказе состояние откатывается,
// §12.1).
func TestRegenerateHPKWithUnsetPaddingPassesPreValidation(t *testing.T) {
	h := newHarness(t, nil)
	oldKey := h.params()["HeaderProtectionKey"]
	for _, name := range []string{"S1", "S2", "S3", "S4"} {
		h.editConf(name+" = ", "", "")
	}
	if p := h.params(); p["S1"] != "" || p["HeaderProtectionKey"] != oldKey {
		t.Fatalf("precondition: S1=%q HPK set=%v", p["S1"], p["HeaderProtectionKey"] != "")
	}

	count, err := h.svc.RegenerateHPK(context.Background(), true)
	if err != nil {
		t.Fatalf("RegenerateHPK: %v", err)
	}
	if count != 0 {
		t.Errorf("clients to reissue = %d, want 0", count)
	}
	if p := h.params(); p["HeaderProtectionKey"] == "" || p["HeaderProtectionKey"] == oldKey {
		t.Errorf("HeaderProtectionKey did not change: %q", p["HeaderProtectionKey"])
	}
	if h.syncConfCalls() != 1 {
		t.Errorf("syncconf = %d, want 1", h.syncConfCalls())
	}
	if evs := h.events(t, store.EventHPKRegenerated); len(evs) != 1 {
		t.Errorf("hpk events = %+v", evs)
	}
}

// TestRegenerateHPKRollsBackWhenDeviceRejectsUnsetPadding — отказ устройства
// для незаданного padding (совместимость не доказана) остаётся операционным
// класса A7: файл откатывается к исходным байтам, новый ключ не применяется,
// событие server_apply_failed с деталью hpk_apply; «тихой» частичной записи не
// остаётся.
func TestRegenerateHPKRollsBackWhenDeviceRejectsUnsetPadding(t *testing.T) {
	h := newHarness(t, nil)
	for _, name := range []string{"S1", "S2", "S3", "S4"} {
		h.editConf(name+" = ", "", "")
	}
	before := h.conf()
	h.fake.Fail["bash -c awg syncconf awg0 <(awg-quick strip "+h.confPath+")"] =
		errors.New("device rejected config")

	_, err := h.svc.RegenerateHPK(context.Background(), true)
	if !errors.Is(err, ErrMutationFailed) {
		t.Fatalf("err = %v, want ErrMutationFailed", err)
	}
	if h.conf() != before {
		t.Error("config not rolled back after device rejection")
	}
	evs := h.events(t, store.EventServerApplyFailed)
	if len(evs) != 1 || evs[0].Detail != "hpk_apply" {
		t.Errorf("events = %+v", evs)
	}
	if applied := h.events(t, store.EventHPKRegenerated); len(applied) != 0 {
		t.Errorf("hpk event written despite rollback: %+v", applied)
	}
}

// noClientListStore — сбой чтения списка клиентов: подсчёт «к перевыдаче»
// недоступен, остальные операции store живы.
type noClientListStore struct{ store.Store }

func (f *noClientListStore) ListClients() ([]store.Client, error) {
	return nil, errors.New("simulated clients read failure")
}

// TestRegenerateHPKWithoutClientCountEmitsNoFakeFact — дефект 3: при сбое
// подсчёта клиентов событие регенерации СОХРАНЯЕТСЯ (warning), но не утверждает
// ложный факт «0 клиентов к перевыдаче»: отдельный тип события с маркером
// «нет данных» в Detail, в лог — warn о недоступности подсчёта без числа (§3.4,
// §13); фраза события собирается шаблоном нового типа (ключ в ОБОИХ каталогах).
func TestRegenerateHPKWithoutClientCountEmitsNoFakeFact(t *testing.T) {
	h := newHarness(t, func(inner store.Store) store.Store {
		return &noClientListStore{Store: inner}
	})
	oldKey := h.params()["HeaderProtectionKey"]

	count, err := h.svc.RegenerateHPK(context.Background(), true)
	if err != nil {
		t.Fatalf("RegenerateHPK: %v", err)
	}
	if count != 0 {
		t.Errorf("clients to reissue = %d, want 0 (count unavailable)", count)
	}
	if p := h.params(); p["HeaderProtectionKey"] == "" || p["HeaderProtectionKey"] == oldKey {
		t.Errorf("HeaderProtectionKey did not change: %q", p["HeaderProtectionKey"])
	}
	if h.syncConfCalls() != 1 {
		t.Errorf("syncconf = %d, want 1", h.syncConfCalls())
	}

	evs := h.events(t, store.EventHPKRegeneratedCountUnknown)
	if len(evs) != 1 || evs[0].Severity != store.SeverityWarning || evs[0].Detail != noDataMarker {
		t.Errorf("count-unknown events = %+v", evs)
	}
	if legacy := h.events(t, store.EventHPKRegenerated); len(legacy) != 0 {
		t.Errorf("event claims a count it does not have: %+v", legacy)
	}
	logs := h.logs.String()
	if !strings.Contains(logs, "client count unavailable") {
		t.Errorf("log lacks the warn about the unavailable count:\n%s", logs)
	}
	if strings.Contains(logs, "clients_to_reissue=0") {
		t.Errorf("log claims clients_to_reissue=0:\n%s", logs)
	}
	if strings.Contains(logs, oldKey) || strings.Contains(logs, h.params()["HeaderProtectionKey"]) {
		t.Error("HeaderProtectionKey leaked into the log")
	}
}

// TestViewMasksSecretsAndDetectsRestartDrift — read-only просмотр: секреты
// маскируются, флаг RestartRequired отражает факт расхождения конфига и живого
// интерфейса (а не намерения оператора).
func TestViewMasksSecretsAndDetectsRestartDrift(t *testing.T) {
	h := newHarness(t, nil)
	h.fake.IPAddr = "3: awg0    inet 10.8.1.0/24 scope global awg0\\  valid_lft forever\n"
	h.fake.IPLink = "3: awg0: <POINTOPOINT,UP> mtu 1420 qdisc fq_codel\n"

	v, err := h.svc.View(context.Background())
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	if !v.ConfigOK || !v.RuntimeOK || !v.HPKSet {
		t.Fatalf("view = %+v", v)
	}
	if v.RestartRequired {
		t.Error("no drift expected for matching link state")
	}
	// Stock-конфиг без MTU: живой MTU есть → отсутствие drift подтверждаемо.
	if !v.RestartKnown {
		t.Errorf("stock config without MTU must be known when the live MTU is available: %+v", v)
	}
	if strings.Contains(v.Config, awgtest.Key(11)) || strings.Contains(v.Config, awgtest.Key(12)) {
		t.Error("secrets leaked into the config view")
	}
	if !strings.Contains(v.Config, "PrivateKey = (hidden)") ||
		!strings.Contains(v.Config, "Address = 10.8.1.0/24") {
		t.Errorf("config view:\n%s", v.Config)
	}

	// Живой интерфейс отстаёт от конфига по MTU → перезапуск требуется.
	if _, err := h.svc.ApplyBasic(context.Background(), BasicInput{
		Basic: Basic{
			ListenPort: v.Basic.ListenPort,
			Address:    v.Basic.Address,
			MTU:        "1400",
			DNS:        v.Basic.DNS,
			Endpoint:   v.Basic.Endpoint,
		},
		// MTU — класс (б): подтверждение перезапуска обязательно.
		RestartAck: true,
	}); err != nil {
		t.Fatalf("ApplyBasic: %v", err)
	}
	// Fake не меняет вывод `ip` сам — после применения ссылаемся на него вручную,
	// как это делает живой интерфейс после awg-quick up.
	h.fake.IPLink = "3: awg0: <POINTOPOINT,UP> mtu 1400 qdisc fq_codel\n"
	v2, err := h.svc.View(context.Background())
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	if v2.RestartRequired {
		t.Error("no drift expected after applying the matching MTU")
	}
	// Расхождение: конфиг говорит 1400, интерфейс показывает 1420.
	h.fake.IPLink = "3: awg0: <POINTOPOINT,UP> mtu 1420 qdisc fq_codel\n"
	v3, err := h.svc.View(context.Background())
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	if !v3.RestartRequired {
		t.Error("drift between conf MTU and live interface must set RestartRequired")
	}

	// Недоступный опрос → без выводов о runtime (§3.4).
	h.fake.Fail["ip -o link show dev awg0"] = errors.New("no ip")
	v4, err := h.svc.View(context.Background())
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	if v4.RuntimeOK || v4.RestartRequired || v4.RestartKnown {
		t.Errorf("unavailable probe must not claim drift: %+v", v4)
	}
	if v4.InterfaceKnown || v4.InterfacePresent {
		t.Errorf("unavailable probe must not claim presence or absence: %+v", v4)
	}
	// Успешный probe без live MTU не подтверждает отсутствие drift: MTU живого
	// интерфейса обязателен (конфигурационный MTU, напротив, необязателен).
	h.fake.Fail = nil
	h.fake.IPLink = "3: awg0: <POINTOPOINT,UP> qdisc fq_codel\n"
	v5, err := h.svc.View(context.Background())
	if err != nil {
		t.Fatalf("View with partial link state: %v", err)
	}
	if !v5.RuntimeOK || v5.RestartKnown {
		t.Errorf("partial link state must remain unknown: %+v", v5)
	}
}

// TestViewStockConfigMTUKnownAndUndetectedDrift — MTU-семантика (контракт
// §12.1): конфиг без MTU (awgtest.SampleConf) + живой MTU → отсутствие drift
// подтверждаемо. Задокументированный компромисс: ручное изменение живого MTU
// при отсутствии MTU в конфиге не детектируется (дефолт awg-quick не
// выводится), но и ложного «неизвестно» больше нет.
func TestViewStockConfigMTUKnownAndUndetectedDrift(t *testing.T) {
	h := newHarness(t, nil) // SampleConf: строки MTU нет
	h.fake.IPAddr = "3: awg0    inet 10.8.1.0/24 scope global awg0\\  valid_lft forever\n"
	h.fake.IPLink = "3: awg0: <POINTOPOINT,UP> mtu 1420 qdisc fq_codel\n"

	v, err := h.svc.View(context.Background())
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	if !v.RuntimeOK || !v.InterfaceKnown || !v.InterfacePresent || !v.RestartKnown || v.RestartRequired {
		t.Fatalf("stock config with live MTU = %+v, want known without drift", v)
	}

	h.fake.IPLink = "3: awg0: <POINTOPOINT,UP> mtu 1300 qdisc fq_codel\n"
	v2, err := h.svc.View(context.Background())
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	if !v2.RestartKnown || v2.RestartRequired {
		t.Errorf("live MTU change without a configured MTU = %+v, want known and not claimed as drift", v2)
	}
}

// TestViewInterfaceAbsenceIsKnownNotUnknown — подтверждённое отсутствие awg0
// (ErrInterfaceAbsent) отличается от сбоя опроса: чип интерфейса показывает
// «не обнаружен», а не «нет опроса»; чип рестарта остаётся unknown, потому что
// сравнивать нечего (контракт §12.1, presentation §5).
func TestViewInterfaceAbsenceIsKnownNotUnknown(t *testing.T) {
	h := newHarness(t, nil)
	key := awgtest.KeyOf("ip", "-o", "addr", "show", "dev", awg.DefaultInterface)
	h.fake.Fail[key] = &awg.CommandError{
		Command: key,
		Stderr:  `Device "awg0" does not exist.`,
		Err:     errors.New("exit status 1"),
	}

	v, err := h.svc.View(context.Background())
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	if !v.ConfigOK {
		t.Fatalf("config must stay readable: %+v", v)
	}
	if !v.InterfaceKnown || v.InterfacePresent || v.RuntimeOK {
		t.Errorf("confirmed absence = %+v, want known and not present", v)
	}
	if v.RestartKnown || v.RestartRequired {
		t.Errorf("absence must leave the restart state unknown, not claimed: %+v", v)
	}

	// Обычный сбой опроса (не канонический stderr) остаётся неизвестным.
	h.fake.Fail[key] = errors.New("permission denied")
	v2, err := h.svc.View(context.Background())
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	if v2.InterfaceKnown || v2.InterfacePresent {
		t.Errorf("probe failure = %+v, want unknown interface state", v2)
	}
}

// seedClient — запись клиента в store: её адрес занимает аллокатор (ip_alloc)
// и, через usedIPs, валидацию смены адреса сервера.
func (h *harness) seedClient(seed byte, ip string) {
	h.t.Helper()
	c := store.Client{
		ID: fmt.Sprintf("%016x", seed), Name: "c", VPNIP: ip,
		PublicKey: awgtest.Key(50 + seed), Enabled: true,
	}
	if err := h.st.CreateClient(c, time.Now()); err != nil {
		h.t.Fatalf("seed client: %v", err)
	}
}

// TestAddressChangeRejectedWhenIPisOccupied — инвариант «никакой создаваемый/
// изменяемый адрес не совпадает с занятым другим участником» в обратном
// направлении (контрпример приёмки: клиент держит 10.8.1.5/32, админ ставит
// адрес сервера 10.8.1.5/24): смена отклоняется ошибкой поля address ДО записи
// конфига и любых команд применения (syncconf/restart не вызывались).
func TestAddressChangeRejectedWhenIPisOccupied(t *testing.T) {
	cases := []struct {
		name   string
		target string
		setup  func(*harness)
	}{
		{"conf peer section", "10.8.1.5/24", nil}, // harness: [Peer] 10.8.1.5/32
		{"store client", "10.8.1.7/24", func(h *harness) {
			h.seedClient(7, "10.8.1.7")
		}},
		{"runtime-only peer", "10.8.1.9/24", func(h *harness) {
			h.fake.ShowAll = "interface: awg0\n\npeer: " + awgtest.Key(73) +
				"\n  allowed ips: 10.8.1.9/32\n"
		}},
		{"store client when probe fails", "10.8.1.7/24", func(h *harness) {
			h.seedClient(7, "10.8.1.7")
			h.fake.Fail["awg show all"] = errors.New("simulated awg failure")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil)
			if tc.setup != nil {
				tc.setup(h)
			}
			before := h.conf()

			in := h.basicInput(t)
			in.Address = tc.target
			in.RestartAck = true
			_, err := h.svc.ApplyBasic(context.Background(), in)
			var verrs ValidationErrors
			if !errors.As(err, &verrs) {
				t.Fatalf("err = %v, want ValidationErrors", err)
			}
			if code, ok := verrs.Get(FieldAddress); !ok || code != CodeAddressInUse {
				t.Errorf("address code = %q (%v), want %q", code, verrs, CodeAddressInUse)
			}
			if h.conf() != before {
				t.Error("config mutated despite occupancy rejection")
			}
			if h.syncConfCalls() != 0 {
				t.Errorf("syncconf calls = %d, want 0", h.syncConfCalls())
			}
			if down, up := h.restartCalls(); down != 0 || up != 0 {
				t.Errorf("restart calls = down:%d up:%d, want none", down, up)
			}
			if len(h.events(t, store.EventServerApplyFailed)) != 0 {
				t.Error("validation failure must not write an apply-failed event")
			}
		})
	}
}

// TestAddressChangeToFreeAddressApplies — занятость НЕ блокирует легитимную
// смену: .5 занят секцией [Peer], .7 — записью store, свободный адрес
// применяется перезапуском; [Peer]-секция байт-в-байт.
func TestAddressChangeToFreeAddressApplies(t *testing.T) {
	h := newHarness(t, nil)
	h.seedClient(7, "10.8.1.7")
	peerSuffix := awg.NewPeerSection(awgtest.Key(31), awgtest.Key(32), "10.8.1.5/32").Raw()

	in := h.basicInput(t)
	in.Address = "10.8.1.1/24"
	in.RestartAck = true
	res, err := h.svc.ApplyBasic(context.Background(), in)
	if err != nil {
		t.Fatalf("ApplyBasic: %v", err)
	}
	if !res.Restarted {
		t.Fatalf("result = %+v, want Restarted", res)
	}
	if p := h.params()["Address"]; p != "10.8.1.1/24" {
		t.Errorf("Address = %q, want 10.8.1.1/24", p)
	}
	if !strings.HasSuffix(h.conf(), peerSuffix) {
		t.Error("[Peer] section changed by settings apply")
	}
}

// TestAddressChangeRuntimeOnlyIPWithoutProbe — граница usedIPs сохранена
// согласованно с аллокатором (§11.1): runtime-only peer учитывается ТОЛЬКО при
// успешном опросе; при сбойном опросе видны store/conf, а неизвестный
// runtime-адес смену не блокирует — валидация и аллокатор живут по одному
// правилу, а не по двум.
func TestAddressChangeRuntimeOnlyIPWithoutProbe(t *testing.T) {
	h := newHarness(t, nil)
	h.fake.ShowAll = "interface: awg0\n\npeer: " + awgtest.Key(73) +
		"\n  allowed ips: 10.8.1.9/32\n"
	h.fake.Fail["awg show all"] = errors.New("simulated awg failure")

	in := h.basicInput(t)
	in.Address = "10.8.1.9/24"
	in.RestartAck = true
	res, err := h.svc.ApplyBasic(context.Background(), in)
	if err != nil {
		t.Fatalf("ApplyBasic: %v", err)
	}
	if !res.Restarted {
		t.Fatalf("result = %+v, want Restarted", res)
	}
	if p := h.params()["Address"]; p != "10.8.1.9/24" {
		t.Errorf("Address = %q, want 10.8.1.9/24", p)
	}
}

// TestAddressChangeRejectedForAllocatorIssuedIP — перекрёстный представитель:
// адрес выдан НАСТОЯЩИМ аллокатором (clients.Service.Create пишет [Peer] в
// conf и ip_alloc в store на общем confMu), затем смена адреса сервера на этот
// адрес отклоняется — проверка видит состояние, созданное другим доменом.
func TestAddressChangeRejectedForAllocatorIssuedIP(t *testing.T) {
	h := newHarness(t, nil)
	csvc, err := clients.New(clients.Options{
		Store:    h.st,
		Runtime:  h.rt,
		Endpoint: "vpn.example.test",
		ConfLock: h.lock,
	})
	if err != nil {
		t.Fatalf("clients.New: %v", err)
	}
	// Заняты .0 (адрес интерфейса) и .5 (секция [Peer] харнесса) → аллокатор
	// выдаёт первый свободный адрес.
	issued, err := csvc.Create(context.Background(), clients.CreateInput{Name: "issued"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if issued.VPNIP != "10.8.1.1" {
		t.Fatalf("issued VPNIP = %q, want 10.8.1.1", issued.VPNIP)
	}
	before := h.conf()
	syncBefore := h.syncConfCalls()
	downBefore, upBefore := h.restartCalls()

	in := h.basicInput(t)
	in.Address = issued.VPNIP + "/24"
	in.RestartAck = true
	_, err = h.svc.ApplyBasic(context.Background(), in)
	var verrs ValidationErrors
	if !errors.As(err, &verrs) {
		t.Fatalf("err = %v, want ValidationErrors", err)
	}
	if code, ok := verrs.Get(FieldAddress); !ok || code != CodeAddressInUse {
		t.Errorf("address code = %q (%v), want %q", code, verrs, CodeAddressInUse)
	}
	if h.conf() != before {
		t.Error("config mutated despite occupancy rejection")
	}
	if h.syncConfCalls() != syncBefore {
		t.Errorf("syncconf calls = %d, want %d", h.syncConfCalls(), syncBefore)
	}
	if down, up := h.restartCalls(); down != downBefore || up != upBefore {
		t.Errorf("restart calls = %d/%d, want %d/%d", down, up, downBefore, upBefore)
	}
}

// TestRestartNeededFlagsPendingEdit — флаг предупреждения для формы: правка
// Address/MTU означает будущий перезапуск, остальные поля — нет.
func TestRestartNeededFlagsPendingEdit(t *testing.T) {
	cur := Basic{ListenPort: "55424", Address: "10.8.1.0/24"}
	cases := []struct {
		target Basic
		want   bool
	}{
		{cur, false},
		{Basic{ListenPort: "60000", Address: "10.8.1.0/24"}, false},
		{Basic{ListenPort: "55424", Address: "10.8.1.1/24"}, true},
		{Basic{ListenPort: "55424", Address: "10.8.1.0/24", MTU: "1400"}, true},
		{Basic{ListenPort: "55424", Address: "10.8.1.0/24", DNS: "1.1.1.1"}, false},
	}
	for _, tc := range cases {
		if got := RestartNeeded(cur, tc.target); got != tc.want {
			t.Errorf("RestartNeeded(%+v) = %v, want %v", tc.target, got, tc.want)
		}
	}
}

// ---------- Этап 5: согласованный снимок View и hook AfterRestart ----------

// gateLocker — Lock сигнализирует о входе и ДЕРЖИТ мьютекс до release:
// детерминированно моделирует «параллельная мутация в промежутке A7».
type gateLocker struct {
	mu      sync.Mutex
	entered chan struct{}
	release chan struct{}
	once    sync.Once
	locks   int
	unlocks int
}

func newGate() *gateLocker {
	return &gateLocker{entered: make(chan struct{}), release: make(chan struct{})}
}

func (g *gateLocker) Lock() {
	g.mu.Lock()
	g.locks++
	g.mu.Unlock()
	g.once.Do(func() { close(g.entered); <-g.release })
}

func (g *gateLocker) Unlock() {
	g.mu.Lock()
	g.unlocks++
	g.mu.Unlock()
}

// TestViewAcquiresConfLock — закрытое замечание Low-2: View читает конфиг и
// store под ОБЩИМ confMu (согласованный снимок): параллельное применение не
// может попасть в промежуток чтения (ТЗ §3.4).
func TestViewAcquiresConfLock(t *testing.T) {
	h := newHarness(t, nil)
	gate := newGate()
	svc, err := New(Options{
		Store:           h.st,
		Runtime:         h.rt,
		Logger:          slog.New(slog.NewTextHandler(h.logs, nil)),
		EndpointDefault: "vpn.example.test",
		ConfLock:        gate,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()

	type viewResult struct {
		v   View
		err error
	}
	done := make(chan viewResult, 1)
	go func() {
		v, err := svc.View(ctx)
		done <- viewResult{v, err}
	}()
	select {
	case <-gate.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("View must acquire confMu (Low-2: согласованный снимок)")
	}

	// Параллельное применение обязано ждать снимок, а не обгонять его.
	applied := make(chan error, 1)
	go func() {
		_, err := svc.ApplyBasic(ctx, BasicInput{Basic: Basic{
			ListenPort: "55500", Address: "10.8.1.0/24",
			DNS: "8.8.8.8, 8.8.4.4", Endpoint: "vpn.example.test",
		}})
		applied <- err
	}()
	select {
	case err := <-applied:
		t.Fatalf("ApplyBasic must block while View holds confMu (err=%v)", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(gate.release)

	r := <-done
	if r.err != nil {
		t.Fatalf("View: %v", r.err)
	}
	if err := <-applied; err != nil {
		t.Fatalf("ApplyBasic: %v", err)
	}
	if strings.Contains(r.v.Config, "ListenPort = 55500") {
		t.Error("View saw an apply that must be serialized behind confMu")
	}
	v2, err := svc.View(ctx)
	if err != nil {
		t.Fatalf("View #2: %v", err)
	}
	if !strings.Contains(v2.Config, "ListenPort = 55500") {
		t.Errorf("apply not visible after unlock: config = %q", v2.Config)
	}
	gate.mu.Lock()
	locks, unlocks := gate.locks, gate.unlocks
	gate.mu.Unlock()
	if locks < 2 || locks != unlocks {
		t.Errorf("confMu acquisitions = %d/%d, want balanced ≥2", locks, unlocks)
	}
}

// TestAfterRestartHookFailureKeepsSettings — семантика hook'а (§12.3): отказ
// восстановления tc НЕ откатывает применённые настройки, но обязан быть виден
// (событие server_apply_failed с detail=after_restart_hook).
func TestAfterRestartHookFailureKeepsSettings(t *testing.T) {
	h := newHarness(t, nil)
	hookCalls := 0
	svc, err := New(Options{
		Store:           h.st,
		Runtime:         h.rt,
		Logger:          slog.New(slog.NewTextHandler(h.logs, nil)),
		EndpointDefault: "vpn.example.test",
		ConfLock:        h.lock,
		AfterRestart: func(context.Context) error {
			hookCalls++
			return errors.New("tc restore failed")
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()

	// MTU (класс (б) → перезапуск) + DNS (класс (в) → store) в одном применении.
	res, err := svc.ApplyBasic(ctx, BasicInput{
		Basic: Basic{
			ListenPort: "55424", Address: "10.8.1.0/24", MTU: "1400",
			DNS: "1.1.1.1", Endpoint: "vpn.example.test",
		},
		RestartAck: true,
	})
	if err != nil {
		t.Fatalf("ApplyBasic must succeed despite hook failure: %v", err)
	}
	if !res.Restarted {
		t.Fatal("MTU change must restart the interface")
	}
	if hookCalls != 1 {
		t.Fatalf("hook calls = %d, want 1", hookCalls)
	}
	data, err := os.ReadFile(h.confPath)
	if err != nil {
		t.Fatalf("read conf: %v", err)
	}
	if !strings.Contains(string(data), "MTU = 1400") {
		t.Error("conf rolled back after hook failure — settings must be kept")
	}
	if v, ok, err := h.st.GetSetting(store.KeyServerDNS); err != nil || !ok || v != "1.1.1.1" {
		t.Errorf("server.dns = %q ok=%v err=%v, want 1.1.1.1 (не откатывается)", v, ok, err)
	}
	// Событие видимости отказа hook'а.
	events, err := h.st.ListEvents(0)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	var hookDetail, restarted bool
	for _, ev := range events {
		if ev.Type == store.EventServerApplyFailed && ev.Detail == "after_restart_hook" {
			hookDetail = true
		}
		if ev.Type == store.EventInterfaceRestarted {
			restarted = true
		}
	}
	if !hookDetail {
		t.Error("server_apply_failed/after_restart_hook event missing")
	}
	if !restarted {
		t.Error("interface_restarted event missing")
	}
	// Перезапуск реально выполнялся (down/up), firewall-часть не трогалась.
	var down, up bool
	for _, c := range h.fake.Calls {
		if c.Name == "awg-quick" && len(c.Args) == 2 && c.Args[0] == "down" {
			down = true
		}
		if c.Name == "awg-quick" && len(c.Args) == 2 && c.Args[0] == "up" {
			up = true
		}
	}
	if !down || !up {
		t.Errorf("awg-quick down/up calls: down=%v up=%v, want both", down, up)
	}
}

// TestSetInterfaceLifecycle pins the lifecycle owner of the interface card:
// the official awg-quick down/up path, a no-op when the target state is
// already confirmed, a refusal on an unknown probe, and the operational error
// class (with its event) when the command fails.
func TestSetInterfaceLifecycle(t *testing.T) {
	ctx := context.Background()
	absent := func(h *harness) {
		h.fake.Fail[awgtest.KeyOf("ip", "-o", "addr", "show", "dev", awg.DefaultInterface)] =
			&awg.CommandError{
				Command: "ip -o addr show dev awg0",
				Stderr:  `Device "awg0" does not exist.`,
				Err:     errors.New("exit status 1"),
			}
	}
	quickCalls := func(h *harness, verb string) int {
		n := 0
		for _, c := range h.fake.Calls {
			if c.Name == "awg-quick" && len(c.Args) == 2 && c.Args[0] == verb {
				n++
			}
		}
		return n
	}

	t.Run("stop a present interface", func(t *testing.T) {
		h := newHarness(t, nil)
		if err := h.svc.SetInterface(ctx, InterfaceStop); err != nil {
			t.Fatalf("SetInterface(stop): %v", err)
		}
		if down, up := quickCalls(h, "down"), quickCalls(h, "up"); down != 1 || up != 0 {
			t.Errorf("awg-quick calls down=%d up=%d, want 1/0", down, up)
		}
		for _, c := range h.fake.Calls {
			joined := c.Name + " " + strings.Join(c.Args, " ")
			if strings.Contains(joined, "iptables") || strings.Contains(joined, "start.sh") {
				t.Errorf("interface stop touched the firewall path: %q", joined)
			}
		}
	})

	t.Run("stop an absent interface is a no-op", func(t *testing.T) {
		h := newHarness(t, nil)
		absent(h)
		if err := h.svc.SetInterface(ctx, InterfaceStop); err != nil {
			t.Fatalf("SetInterface(stop): %v", err)
		}
		if n := quickCalls(h, "down") + quickCalls(h, "up"); n != 0 {
			t.Errorf("awg-quick calls = %d, want none for an already stopped interface", n)
		}
	})

	t.Run("start an absent interface", func(t *testing.T) {
		h := newHarness(t, nil)
		absent(h)
		if err := h.svc.SetInterface(ctx, InterfaceStart); err != nil {
			t.Fatalf("SetInterface(start): %v", err)
		}
		if up, down := quickCalls(h, "up"), quickCalls(h, "down"); up != 1 || down != 0 {
			t.Errorf("awg-quick calls up=%d down=%d, want 1/0", up, down)
		}
	})

	t.Run("start a present interface is a no-op", func(t *testing.T) {
		h := newHarness(t, nil)
		if err := h.svc.SetInterface(ctx, InterfaceStart); err != nil {
			t.Fatalf("SetInterface(start): %v", err)
		}
		if n := quickCalls(h, "up") + quickCalls(h, "down"); n != 0 {
			t.Errorf("awg-quick calls = %d, want none for an already running interface", n)
		}
	})

	t.Run("unknown probe refuses without acting", func(t *testing.T) {
		h := newHarness(t, nil)
		h.fake.Fail[awgtest.KeyOf("ip", "-o", "addr", "show", "dev", awg.DefaultInterface)] =
			errors.New("probe unavailable")
		err := h.svc.SetInterface(ctx, InterfaceStop)
		if !errors.Is(err, ErrInterfaceStateUnknown) {
			t.Fatalf("err = %v, want ErrInterfaceStateUnknown", err)
		}
		if n := quickCalls(h, "down") + quickCalls(h, "up"); n != 0 {
			t.Errorf("awg-quick calls = %d, want none on an unknown probe", n)
		}
	})

	t.Run("failed start is an operational error with its event", func(t *testing.T) {
		h := newHarness(t, nil)
		absent(h)
		h.fake.Fail[awgtest.KeyOf("awg-quick", "up", h.confPath)] = errors.New("simulated up failure")
		err := h.svc.SetInterface(ctx, InterfaceStart)
		if !errors.Is(err, ErrMutationFailed) {
			t.Fatalf("err = %v, want ErrMutationFailed", err)
		}
		events, lerr := h.st.ListEvents(0)
		if lerr != nil {
			t.Fatalf("ListEvents: %v", lerr)
		}
		var seen bool
		for _, ev := range events {
			if ev.Type == store.EventServerApplyFailed && ev.Detail == "interface_start" {
				seen = true
			}
		}
		if !seen {
			t.Error("server_apply_failed/interface_start event missing")
		}
	})
}
