package server

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/awg/awgtest"
	"amnezia-ui/internal/store"
)

// provisionDefaults — зеркало deploy/awg-defaults.env (single source в
// проде — baked-файл; тест пишет тот же набор в temp-файл).
const provisionDefaults = `AWG_SUBNET_IP='10.8.1.0'
WIREGUARD_SUBNET_CIDR='24'
AWG_SERVER_PORT='55424'
JUNK_PACKET_COUNT='3'
JUNK_PACKET_MIN_SIZE='10'
JUNK_PACKET_MAX_SIZE='30'
INIT_PACKET_JUNK_SIZE='12'
RESPONSE_PACKET_JUNK_SIZE='12'
COOKIE_REPLY_PACKET_JUNK_SIZE='12'
TRANSPORT_PACKET_JUNK_SIZE='12'
INIT_PACKET_MAGIC_HEADER='1'
RESPONSE_PACKET_MAGIC_HEADER='2'
UNDERLOAD_PACKET_MAGIC_HEADER='3'
TRANSPORT_PACKET_MAGIC_HEADER='4'
SPECIAL_JUNK_1='<r 2><b 0x858000010001000000000669636c6f756403636f6d0000010001c00c000100010000105a00044d583737>'
SPECIAL_JUNK_2=''
SPECIAL_JUNK_3=''
SPECIAL_JUNK_4=''
SPECIAL_JUNK_5=''
CONTENT_PADDING_ADDITION='10-100'
REKEY_AFTER_TIME='100-120'
REKEY_TIMEOUT='3-7'
REJECT_AFTER_TIME='150-180'
KEEPALIVE_TIMEOUT='5-15'
MAX_HANDSHAKE_ATTEMPTS='15-20'
RANDOM_TRAILERS='on'
DISABLE_COOKIES='on'
`

type provisionHarness struct {
	t            *testing.T
	st           store.Store
	svc          *Service
	fake         *awgtest.FakeRunner
	rt           *awg.Runtime
	dataRoot     string
	confPath     string
	defaultsPath string
	logs         *bytes.Buffer
	hookCalls    atomic.Int32
}

func newProvisionHarness(t *testing.T, defaults string) *provisionHarness {
	t.Helper()
	if defaults == "" {
		defaults = provisionDefaults
	}
	dir := t.TempDir()
	bolt, err := store.Open(filepath.Join(dir, "panel", store.DBFileName))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { bolt.Close() })

	dataRoot := filepath.Join(dir, "awg")
	if err := os.MkdirAll(dataRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	defaultsPath := filepath.Join(dir, "awg-defaults.env")
	if err := os.WriteFile(defaultsPath, []byte(defaults), 0o600); err != nil {
		t.Fatalf("write defaults: %v", err)
	}
	fake := awgtest.New()
	rt := &awg.Runtime{
		Runner:   fake,
		Iface:    awg.DefaultInterface,
		ConfPath: filepath.Join(dataRoot, "awg0.conf"),
		DataRoot: dataRoot,
	}
	logs := &bytes.Buffer{}
	h := &provisionHarness{
		t: t, st: bolt, fake: fake, rt: rt, dataRoot: dataRoot,
		confPath: rt.ConfPath, defaultsPath: defaultsPath, logs: logs,
	}
	svc, err := New(Options{
		Store:        bolt,
		Runtime:      rt,
		Logger:       slog.New(slog.NewTextHandler(logs, nil)),
		ConfLock:     &sync.Mutex{},
		DefaultsPath: defaultsPath,
		AfterRestart: func(context.Context) error {
			h.hookCalls.Add(1)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h.svc = svc
	return h
}

func (h *provisionHarness) countCalls(name, arg0 string) int {
	n := 0
	for _, c := range h.fake.Calls {
		if c.Name == name && len(c.Args) > 0 && c.Args[0] == arg0 {
			n++
		}
	}
	return n
}

func (h *provisionHarness) dataDirEntries() []string {
	h.t.Helper()
	entries, err := os.ReadDir(h.dataRoot)
	if err != nil {
		h.t.Fatalf("ReadDir: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func (h *provisionHarness) readFile(path string) string {
	h.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		h.t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func (h *provisionHarness) assertMode0600(path string) {
	h.t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		h.t.Fatalf("stat %s: %v", path, err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		h.t.Errorf("%s mode = %o, want 600", path, perm)
	}
}

func (h *provisionHarness) events(typ string) []store.Event {
	h.t.Helper()
	all, err := h.st.ListEvents(50)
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

func (h *provisionHarness) seedValidConfig() {
	h.t.Helper()
	if err := awgtest.SeedServerFiles(h.dataRoot); err != nil {
		h.t.Fatalf("SeedServerFiles: %v", err)
	}
}

// TestInitializeCreatesConfigAndKeys — чистая установка: конфиг семантически
// равен SampleConf configure_container.sh (кроме сгенерированных секретов),
// ключи 0600 и согласованы с конфигом, интерфейс поднят, hook вызван.
func TestInitializeCreatesConfigAndKeys(t *testing.T) {
	h := newProvisionHarness(t, "")

	res, err := h.svc.Initialize(context.Background(), "55424")
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if res != InitCreated {
		t.Fatalf("result = %v, want created", res)
	}

	confText := h.readFile(h.confPath)
	conf, err := awg.ParseConf([]byte(confText))
	if err != nil {
		t.Fatalf("ParseConf generated: %v\n%s", err, confText)
	}
	got := conf.InterfaceParams()
	sample, err := awg.ParseConf([]byte(awgtest.SampleConf()))
	if err != nil {
		t.Fatalf("ParseConf sample: %v", err)
	}
	want := sample.InterfaceParams()
	if len(got) != len(want) {
		t.Fatalf("generated params %v != sample params %v", got, want)
	}
	for k, wv := range want {
		if k == "PrivateKey" || k == "HeaderProtectionKey" {
			continue // сгенерированы фейком иначе, чем у SampleConf
		}
		if got[k] != wv {
			t.Errorf("param %s = %q, want %q (SampleConf)", k, got[k], wv)
		}
	}
	// SPECIAL_JUNK: только I1 закомментирован с значением; I2–I5 выпали sed'ом.
	if !strings.Contains(confText, "# I1 = ") || strings.Contains(confText, "# I2") {
		t.Errorf("I-lines wrong:\n%s", confText)
	}

	priv := got["PrivateKey"]
	if priv == "" || got["HeaderProtectionKey"] == "" || priv == got["HeaderProtectionKey"] {
		t.Fatalf("generated secrets missing/equal: priv set=%v hpk set=%v", priv != "", got["HeaderProtectionKey"] != "")
	}
	privFile := h.readFile(filepath.Join(h.dataRoot, awg.ServerPrivateKeyFile))
	pubFile := h.readFile(filepath.Join(h.dataRoot, awg.ServerPublicKeyFile))
	pskFile := h.readFile(filepath.Join(h.dataRoot, awg.ServerPSKFile))
	if strings.TrimSpace(privFile) != priv {
		t.Error("private key file != config PrivateKey")
	}
	if strings.TrimSpace(pubFile) != awgtest.DerivePub(priv) {
		t.Error("public key file != DerivePub(private)")
	}
	if strings.TrimSpace(pskFile) != awgtest.Key(2) {
		t.Error("psk file != fake genpsk output")
	}
	for _, p := range []string{h.confPath,
		filepath.Join(h.dataRoot, awg.ServerPrivateKeyFile),
		filepath.Join(h.dataRoot, awg.ServerPublicKeyFile),
		filepath.Join(h.dataRoot, awg.ServerPSKFile)} {
		h.assertMode0600(p)
	}

	if n := h.countCalls("awg", "genkey"); n != 2 {
		t.Errorf("genkey calls = %d, want 2 (client + HPK)", n)
	}
	if n := h.countCalls("awg", "pubkey"); n != 1 {
		t.Errorf("pubkey calls = %d, want 1", n)
	}
	if n := h.countCalls("awg", "genpsk"); n != 1 {
		t.Errorf("genpsk calls = %d, want 1", n)
	}
	if n := h.countCalls("awg-quick", "up"); n != 1 {
		t.Errorf("awg-quick up = %d, want 1", n)
	}
	if n := h.countCalls("awg-quick", "down"); n != 0 {
		t.Errorf("awg-quick down = %d, want 0", n)
	}
	if h.hookCalls.Load() != 1 {
		t.Errorf("after-restart hook calls = %d, want 1", h.hookCalls.Load())
	}
	evs := h.events(store.EventServerInitialized)
	if len(evs) != 1 || evs[0].Detail != "55424" {
		t.Errorf("initialized events = %+v", evs)
	}
	for _, secret := range []string{priv, got["HeaderProtectionKey"], strings.TrimSpace(pskFile)} {
		if strings.Contains(h.logs.String(), secret) {
			t.Error("generated secret leaked into the log")
		}
	}
}

// TestInitializeValidationBeforeGeneration — невалидный ввод отклоняется ДО
// генерации: genkey не вызван, файлов не создано.
func TestInitializeValidationBeforeGeneration(t *testing.T) {
	cases := []struct {
		name      string
		defaults  string
		port      string
		wantField string
		wantCode  string
	}{
		{"port zero", "", "0", FieldListenPort, CodePort},
		{"port too large", "", "99999", FieldListenPort, CodePort},
		{"port garbage", "", "abc", FieldListenPort, CodePort},
		{"port empty", "", "", FieldListenPort, CodePort},
		{"bad subnet ip", strings.Replace(provisionDefaults, "AWG_SUBNET_IP='10.8.1.0'", "AWG_SUBNET_IP='bogus'", 1), "55424", FieldAddress, CodeAddress},
		{"bad prefix", strings.Replace(provisionDefaults, "WIREGUARD_SUBNET_CIDR='24'", "WIREGUARD_SUBNET_CIDR='99'", 1), "55424", FieldAddress, CodeAddress},
		{"bad advanced jc", strings.Replace(provisionDefaults, "JUNK_PACKET_COUNT='3'", "JUNK_PACKET_COUNT='999'", 1), "55424", "Jc", CodeJC},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newProvisionHarness(t, tc.defaults)
			_, err := h.svc.Initialize(context.Background(), tc.port)
			var verrs ValidationErrors
			if !errors.As(err, &verrs) {
				t.Fatalf("err = %v, want ValidationErrors", err)
			}
			if code, ok := verrs.Get(tc.wantField); !ok || code != tc.wantCode {
				t.Fatalf("%s code = %q (%v), want %q", tc.wantField, code, verrs, tc.wantCode)
			}
			if n := h.countCalls("awg", "genkey"); n != 0 {
				t.Errorf("genkey called despite validation failure: %d", n)
			}
			if n := h.countCalls("awg", "genpsk"); n != 0 {
				t.Errorf("genpsk called despite validation failure: %d", n)
			}
			if entries := h.dataDirEntries(); len(entries) != 0 {
				t.Errorf("files created despite validation failure: %v", entries)
			}
		})
	}
}

// TestInitializeKeygenFailureLeavesNoFiles — сбой любой генерации: ни одного
// файла (секреты только в памяти до записи).
func TestInitializeKeygenFailureLeavesNoFiles(t *testing.T) {
	for _, cmd := range []string{"genkey", "pubkey", "genpsk"} {
		t.Run(cmd, func(t *testing.T) {
			h := newProvisionHarness(t, "")
			h.fake.Fail[awgtest.KeyOf("awg", cmd)] = errors.New("simulated keygen failure")
			_, err := h.svc.Initialize(context.Background(), "55424")
			if !errors.Is(err, awg.ErrKeygen) {
				t.Fatalf("err = %v, want ErrKeygen in chain", err)
			}
			if entries := h.dataDirEntries(); len(entries) != 0 {
				t.Errorf("files left after keygen failure: %v", entries)
			}
			if h.hookCalls.Load() != 0 {
				t.Error("hook called despite keygen failure")
			}
		})
	}
}

// TestInitializeValidConfigAlreadyUp — валидный конфиг + поднятый интерфейс:
// no-op без генерации и без InterfaceUp.
func TestInitializeValidConfigAlreadyUp(t *testing.T) {
	h := newProvisionHarness(t, "")
	h.seedValidConfig()
	before := h.readFile(h.confPath)
	h.fake.IPAddr = "3: awg0    inet 10.8.1.0/24 scope global awg0\\  valid_lft forever\n"
	h.fake.IPLink = "3: awg0: <POINTOPOINT,UP> mtu 1420 qdisc fq_codel\n"

	res, err := h.svc.Initialize(context.Background(), "0") // порт не применим в no-op ветке
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if res != InitAlreadyInitialized {
		t.Fatalf("result = %v, want already_initialized", res)
	}
	if n := h.countCalls("awg", "genkey"); n != 0 {
		t.Errorf("genkey called on no-op: %d", n)
	}
	if n := h.countCalls("awg-quick", "up"); n != 0 {
		t.Errorf("awg-quick up called on no-op: %d", n)
	}
	if h.readFile(h.confPath) != before {
		t.Error("config changed on no-op")
	}
	if h.hookCalls.Load() != 0 {
		t.Error("hook called on no-op")
	}
	if evs := h.events(store.EventServerInitialized); len(evs) != 0 {
		t.Errorf("initialized event on no-op: %+v", evs)
	}
}

// TestInitializeValidConfigDown — валидный конфиг + опущенный интерфейс:
// только InterfaceUp (+hook), без генерации и без перезаписи конфига.
func TestInitializeValidConfigDown(t *testing.T) {
	h := newProvisionHarness(t, "")
	h.seedValidConfig()
	before := h.readFile(h.confPath)
	// Fake по умолчанию: ip-вывод пуст → адрес не подтверждён (опущен).

	res, err := h.svc.Initialize(context.Background(), "60000")
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if res != InitInterfaceUp {
		t.Fatalf("result = %v, want interface_up", res)
	}
	if n := h.countCalls("awg-quick", "up"); n != 1 {
		t.Errorf("awg-quick up = %d, want 1", n)
	}
	if n := h.countCalls("awg", "genkey"); n != 0 {
		t.Errorf("genkey called: %d, want 0", n)
	}
	if h.readFile(h.confPath) != before {
		t.Error("config rewritten on interface-up path")
	}
	if h.hookCalls.Load() != 1 {
		t.Errorf("hook calls = %d, want 1", h.hookCalls.Load())
	}
	evs := h.events(store.EventServerInitialized)
	if len(evs) != 1 || evs[0].Detail != "55424" { // ListenPort конфига, не аргумент
		t.Errorf("initialized events = %+v", evs)
	}
}

// TestInitializeInconsistentKeys — конфига нет, а ключ есть: отказ без
// перезаписи и без генерации.
func TestInitializeInconsistentKeys(t *testing.T) {
	h := newProvisionHarness(t, "")
	pubPath := filepath.Join(h.dataRoot, awg.ServerPublicKeyFile)
	seeded := awgtest.Key(3) + "\n"
	if err := os.WriteFile(pubPath, []byte(seeded), 0o600); err != nil {
		t.Fatalf("seed key: %v", err)
	}

	_, err := h.svc.Initialize(context.Background(), "55424")
	if !errors.Is(err, ErrInitInconsistent) {
		t.Fatalf("err = %v, want ErrInitInconsistent", err)
	}
	if h.readFile(pubPath) != seeded {
		t.Error("existing key file overwritten")
	}
	if _, statErr := os.Stat(h.confPath); !os.IsNotExist(statErr) {
		t.Errorf("config created despite inconsistency")
	}
	if n := h.countCalls("awg", "genkey"); n != 0 {
		t.Errorf("genkey called despite inconsistency: %d", n)
	}
}

// TestInitializeMalformedConfigRefused — битый awg0.conf не перезаписывается.
func TestInitializeMalformedConfigRefused(t *testing.T) {
	h := newProvisionHarness(t, "")
	garbage := "this is not an awg config\n"
	if err := os.WriteFile(h.confPath, []byte(garbage), 0o600); err != nil {
		t.Fatalf("seed malformed conf: %v", err)
	}

	_, err := h.svc.Initialize(context.Background(), "55424")
	if !errors.Is(err, awg.ErrConfFormat) {
		t.Fatalf("err = %v, want ErrConfFormat in chain", err)
	}
	if h.readFile(h.confPath) != garbage {
		t.Error("malformed config overwritten")
	}
	if entries := h.dataDirEntries(); len(entries) != 1 || entries[0] != "awg0.conf" {
		t.Errorf("unexpected files after malformed refusal: %v", entries)
	}
	if n := h.countCalls("awg", "genkey"); n != 0 {
		t.Errorf("genkey called despite malformed config: %d", n)
	}
}

// TestInitializeKeyWriteFailureRollsBack — каталог с именем третьего
// (PSK) key-файла: два первых переименованы, rename третьего падает →
// переименованные в этой попытке откатываются, конфига нет.
func TestInitializeKeyWriteFailureRollsBack(t *testing.T) {
	h := newProvisionHarness(t, "")
	pskPath := filepath.Join(h.dataRoot, awg.ServerPSKFile)
	if err := os.Mkdir(pskPath, 0o700); err != nil {
		t.Fatalf("mkdir psk blocker: %v", err)
	}

	_, err := h.svc.Initialize(context.Background(), "55424")
	if err == nil {
		t.Fatal("expected write failure")
	}
	if errors.Is(err, ErrInitInconsistent) {
		t.Fatalf("directory must not be treated as an existing key: %v", err)
	}
	for _, name := range []string{awg.ServerPrivateKeyFile, awg.ServerPublicKeyFile} {
		if _, statErr := os.Stat(filepath.Join(h.dataRoot, name)); !os.IsNotExist(statErr) {
			t.Errorf("%s left behind after rollback (stat err=%v)", name, statErr)
		}
	}
	if _, statErr := os.Stat(h.confPath); !os.IsNotExist(statErr) {
		t.Error("config created despite key write failure")
	}
}

// TestInitializeInterfaceUpFailureRetry — сбой подъёма после записи:
// конфиг остаётся; повтор только поднимает интерфейс, ключи не генерируются.
func TestInitializeInterfaceUpFailureRetry(t *testing.T) {
	h := newProvisionHarness(t, "")
	upKey := awgtest.KeyOf("awg-quick", "up", h.confPath)
	h.fake.Fail[upKey] = errors.New("simulated up failure")

	_, err := h.svc.Initialize(context.Background(), "55424")
	if !errors.Is(err, ErrInitFailed) {
		t.Fatalf("err = %v, want ErrInitFailed in chain", err)
	}
	if _, statErr := os.Stat(h.confPath); statErr != nil {
		t.Fatalf("config must remain after up failure: %v", statErr)
	}
	genBefore := h.countCalls("awg", "genkey")
	pskBefore := h.countCalls("awg", "genpsk")
	if genBefore != 2 || pskBefore != 1 {
		t.Fatalf("generation counts = genkey %d genpsk %d, want 2/1", genBefore, pskBefore)
	}

	delete(h.fake.Fail, upKey)
	res, err := h.svc.Initialize(context.Background(), "55424")
	if err != nil {
		t.Fatalf("retry Initialize: %v", err)
	}
	if res != InitInterfaceUp {
		t.Fatalf("retry result = %v, want interface_up", res)
	}
	if n := h.countCalls("awg", "genkey"); n != genBefore {
		t.Errorf("keys regenerated on retry: genkey %d != %d", n, genBefore)
	}
	if n := h.countCalls("awg", "genpsk"); n != pskBefore {
		t.Errorf("psk regenerated on retry: %d != %d", n, pskBefore)
	}
	if n := h.countCalls("awg-quick", "up"); n != 2 {
		t.Errorf("awg-quick up calls = %d, want 2 (failed + retry)", n)
	}
}

// TestInitializeParallel — параллельные вызовы сериализуются confMu:
// генерация ровно одна, ошибок нет.
func TestInitializeParallel(t *testing.T) {
	h := newProvisionHarness(t, "")
	const n = 8
	results := make(chan InitResult, n)
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := h.svc.Initialize(context.Background(), "55424")
			results <- res
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("parallel Initialize: %v", err)
		}
	}
	created, up := 0, 0
	for res := range results {
		switch res {
		case InitCreated:
			created++
		case InitInterfaceUp:
			up++
		default:
			t.Errorf("unexpected parallel result %v", res)
		}
	}
	if created != 1 || up != n-1 {
		t.Errorf("results created=%d up=%d, want 1/%d", created, up, n-1)
	}
	if gc := h.countCalls("awg", "genkey"); gc != 2 {
		t.Errorf("genkey calls = %d, want exactly 2", gc)
	}
	if pc := h.countCalls("awg", "genpsk"); pc != 1 {
		t.Errorf("genpsk calls = %d, want exactly 1", pc)
	}
}

// TestViewPrefillsInitPort — при отсутствии конфига View отдаёт предзаполнение
// порта отдельным полем; Basic остаётся пустым.
func TestViewPrefillsInitPort(t *testing.T) {
	for _, tc := range []struct{ name, defaults, wantPort string }{
		{"deploy default", "", "55424"},
		{"custom default not hardcoded", strings.Replace(provisionDefaults, "AWG_SERVER_PORT='55424'", "AWG_SERVER_PORT='60000'", 1), "60000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newProvisionHarness(t, tc.defaults)
			v, err := h.svc.View(context.Background())
			if err != nil {
				t.Fatalf("View: %v", err)
			}
			if v.ConfigOK || v.InitListenPort != tc.wantPort {
				t.Fatalf("view ConfigOK=%v InitListenPort=%q, want false/%q", v.ConfigOK, v.InitListenPort, tc.wantPort)
			}
			if v.Basic.ListenPort != "" || v.Basic.Address != "" || v.Basic.MTU != "" {
				t.Errorf("Basic must stay empty without config: %+v", v.Basic)
			}
		})
	}
}

// TestParseDefaultsSemantics — replace-vars формат: комментарии/пустые
// пропускаются, значение после первого '=', одна кавычка снята с каждой стороны.
func TestParseDefaultsSemantics(t *testing.T) {
	m := parseDefaults([]byte("# comment\n\nKEY='a=b'\nEMPTY=''\nPLAIN=value\nNO_EQUALS_LINE\nQUOTED='x'\n"))
	want := map[string]string{"KEY": "a=b", "EMPTY": "", "PLAIN": "value", "QUOTED": "x"}
	if len(m) != len(want) {
		t.Fatalf("parseDefaults = %v, want %v", m, want)
	}
	for k, wv := range want {
		if m[k] != wv {
			t.Errorf("parseDefaults[%q] = %q, want %q", k, m[k], wv)
		}
	}
}
