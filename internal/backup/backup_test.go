package backup_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amnezia-ui/internal/backup"
	"amnezia-ui/internal/store"
)

// ---------- helpers ----------

func newStore(t *testing.T) store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// seedStore наполняет store всеми компонентами §11 и возвращает hex
// SHA-256 действующего bootstrap-токена (его в архиве быть не должно).
func seedStore(t *testing.T, s store.Store) string {
	t.Helper()
	now := time.Now().UTC()
	sum := sha256.Sum256([]byte("bootstrap-secret"))
	token := hex.EncodeToString(sum[:])
	if err := s.PutBootstrapToken(token, now); err != nil {
		t.Fatalf("PutBootstrapToken: %v", err)
	}
	if err := s.CompleteBootstrap("admin", "$argon2id$v=19$m=65536,t=1,p=1$aGFzaA$aGFzaA", now); err != nil {
		t.Fatalf("CompleteBootstrap: %v", err)
	}
	clients := []store.Client{
		{ID: "c1", Name: "Alice", VPNIP: "10.8.0.2", PublicKey: "PUB_C1", PrivateKey: "PRIV_C1", Enabled: true},
		{ID: "c2", Name: "Bob", VPNIP: "10.8.0.3", PublicKey: "PUB_C2", PrivateKey: "PRIV_C2"},
	}
	for _, c := range clients {
		if err := s.CreateClient(c, now); err != nil {
			t.Fatalf("CreateClient %s: %v", c.ID, err)
		}
	}
	if err := s.PutQuota(store.Quota{
		ClientID: "c1", LimitBytes: 1 << 40, Period: store.QuotaPeriodMonthly,
		PeriodStart: now, UsedRX: 111, UsedTX: 222,
	}); err != nil {
		t.Fatalf("PutQuota: %v", err)
	}
	if err := s.PutLimits(store.Limits{ClientID: "c1", DownMbps: 100, UpMbps: 50, Enabled: true, ClassID: 7}); err != nil {
		t.Fatalf("PutLimits: %v", err)
	}
	if _, err := s.ApplyTick([]store.CounterUpdate{{
		ClientID: "c1", RXBytes: 1111, TXBytes: 2222, RXDelta: 111, TXDelta: 222,
	}}, now); err != nil {
		t.Fatalf("ApplyTick: %v", err)
	}
	if err := s.PutSetting(store.KeyServerEndpoint, "203.0.113.10"); err != nil {
		t.Fatalf("PutSetting: %v", err)
	}
	if err := s.AppendEvent(store.Event{Type: store.EventClientUpdated, Severity: store.SeverityInfo, ClientID: "c1"}, now); err != nil {
		t.Fatalf("AppendEvent: %v", err)
	}
	// Метрика: в архив попадать не должна (§11).
	if err := s.AppendMetric(store.Metric{Ts: now, RxBps: 987654321, TxBps: 123456789}); err != nil {
		t.Fatalf("AppendMetric: %v", err)
	}
	return token
}

var awgFiles = map[string]string{
	"awg0.conf":                        "[Interface]\nPrivateKey = SERVER_PRIVATE\nAddress = 10.8.0.1/24\n",
	"wireguard_server_private_key.key": "SERVER_PRIVATE\n",
	"wireguard_server_public_key.key":  "SERVER_PUBLIC\n",
	"wireguard_psk.key":                "PSK_SECRET\n",
}

func newAwgDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range awgFiles {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return dir
}

func readArchive(t *testing.T, raw []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("zip open: %v", err)
	}
	entries := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open entry %s: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read entry %s: %v", f.Name, err)
		}
		entries[f.Name] = data
	}
	return entries
}

// ---------- tests ----------

// TestBuildAllComponents — архив содержит все компоненты §11 и манифест.
func TestBuildAllComponents(t *testing.T) {
	s := newStore(t)
	seedStore(t, s)
	dir := newAwgDir(t)

	raw, err := backup.Build(context.Background(), s, dir)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	entries := readArchive(t, raw)

	want := []string{
		"manifest.json",
		"store/snapshot.json",
		"awg0.conf",
		"wireguard_server_private_key.key",
		"wireguard_server_public_key.key",
		"wireguard_psk.key",
	}
	if len(entries) != len(want) {
		t.Errorf("entries = %d, want %d (%v)", len(entries), len(want), entries)
	}
	for _, name := range want {
		if _, ok := entries[name]; !ok {
			t.Errorf("missing entry %q", name)
		}
	}

	// Все пути относительные и без выхода наружу.
	for name := range entries {
		if filepath.IsAbs(name) {
			t.Errorf("absolute path in archive: %q", name)
		}
		if name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "/../") {
			t.Errorf("path escape in archive: %q", name)
		}
	}

	// Манифест.
	var man backup.Manifest
	if err := json.Unmarshal(entries["manifest.json"], &man); err != nil {
		t.Fatalf("manifest decode: %v", err)
	}
	meta, err := s.Meta()
	if err != nil {
		t.Fatalf("Meta: %v", err)
	}
	if backup.FormatVersion != 1 {
		t.Fatalf("package FormatVersion = %d, want 1", backup.FormatVersion)
	}
	if man.FormatVersion != backup.FormatVersion {
		t.Errorf("format_version = %d, want %d", man.FormatVersion, backup.FormatVersion)
	}
	if man.SchemaVersion != meta.SchemaVersion {
		t.Errorf("schema_version = %d, want %d", man.SchemaVersion, meta.SchemaVersion)
	}
	if man.CreatedAt.IsZero() {
		t.Error("created_at is zero")
	}
	if len(man.Components) != len(want)-1 {
		t.Errorf("components = %d, want %d", len(man.Components), len(want)-1)
	}
	for _, c := range man.Components {
		data, ok := entries[c.Path]
		if !ok {
			t.Errorf("component %q has no archive entry", c.Path)
			continue
		}
		if c.Size != int64(len(data)) {
			t.Errorf("component %q size = %d, want %d", c.Path, c.Size, len(data))
		}
	}
	if man.Components[0].Name != "store" || man.Components[0].Path != "store/snapshot.json" {
		t.Errorf("first component = %q/%q, want store/store/snapshot.json", man.Components[0].Name, man.Components[0].Path)
	}

	// Снапшот: все bucket'ы §11.
	var snap store.Snapshot
	if err := json.Unmarshal(entries["store/snapshot.json"], &snap); err != nil {
		t.Fatalf("snapshot decode: %v", err)
	}
	if snap.Meta.SchemaVersion != meta.SchemaVersion {
		t.Errorf("snapshot schema = %d, want %d", snap.Meta.SchemaVersion, meta.SchemaVersion)
	}
	if snap.Admin == nil || snap.Admin.Username != "admin" || snap.Admin.PasswordHash == "" {
		t.Errorf("admin missing or incomplete: %+v", snap.Admin)
	}
	if len(snap.Clients) != 2 {
		t.Fatalf("clients = %d, want 2", len(snap.Clients))
	}
	c1 := snap.Clients[0]
	if c1.ID != "c1" || c1.PrivateKey != "PRIV_C1" || !c1.Enabled {
		t.Errorf("client c1 = %+v", c1)
	}
	if snap.IPAlloc["10.8.0.2"] != "c1" || snap.IPAlloc["10.8.0.3"] != "c2" || len(snap.IPAlloc) != 2 {
		t.Errorf("ip_alloc = %+v", snap.IPAlloc)
	}
	// ClientID у quota/limits/counters — json:"-": в JSON его нет, идентичность
	// держит ключ объекта; in-memory снимок восстанавливает поле из ключа.
	if q := snap.Quota["c1"]; q.LimitBytes != 1<<40 || q.Period != store.QuotaPeriodMonthly ||
		q.UsedRX != 222 || q.UsedTX != 444 { // seed 111/222 + дельты тика
		t.Errorf("quota c1 = %+v", q)
	}
	if l := snap.Limits["c1"]; l.DownMbps != 100 || l.UpMbps != 50 || !l.Enabled || l.ClassID != 7 {
		t.Errorf("limits c1 = %+v", l)
	}
	if cnt := snap.Counters["c1"]; cnt.RXBytes != 1111 || cnt.TXBytes != 2222 {
		t.Errorf("counters c1 = %+v", cnt)
	}
	mem, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if mem.Quota["c1"].ClientID != "c1" || mem.Limits["c1"].ClientID != "c1" || mem.Counters["c1"].ClientID != "c1" {
		t.Errorf("in-memory ClientID not restored from bucket key: quota=%q limits=%q counters=%q",
			mem.Quota["c1"].ClientID, mem.Limits["c1"].ClientID, mem.Counters["c1"].ClientID)
	}
	if snap.Settings[store.KeyServerEndpoint] != "203.0.113.10" {
		t.Errorf("settings = %+v", snap.Settings)
	}
	// bootstrap_completed + 2×client_created + client_updated.
	if len(snap.Events) < 4 {
		t.Errorf("events = %d, want >= 4", len(snap.Events))
	}

	// Метрики в архиве нет: ни поля, ни значений.
	if bytes.Contains(entries["store/snapshot.json"], []byte(`"metrics":`)) {
		t.Error("metrics bucket present in snapshot")
	}
	if bytes.Contains(raw, []byte("987654321")) {
		t.Error("metric value leaked into archive")
	}

	// Файлы состояния — байс-в-байт.
	for name, content := range awgFiles {
		if got := string(entries[name]); got != content {
			t.Errorf("%s content mismatch: %q", name, got)
		}
	}
}

// TestBuildExcludesBootstrapToken — bootstrap.token в архив не входит
// (принятое решение): ни хеша токена, ни следов bucket bootstrap.
func TestBuildExcludesBootstrapToken(t *testing.T) {
	s := newStore(t)
	token := seedStore(t, s)

	raw, err := backup.Build(context.Background(), s, newAwgDir(t))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if bytes.Contains(raw, []byte(token)) {
		t.Error("bootstrap token hash present in archive")
	}
	if bytes.Contains(raw, []byte("token_sha256")) {
		t.Error("bootstrap record present in archive")
	}
}

// TestSnapshotConsistentUnderConcurrentMutation — снапшот согласован:
// параллельные A2/удаления не дают частичных данных (клиент без ip_alloc,
// осиротевших quota/limits/counters).
func TestSnapshotConsistentUnderConcurrentMutation(t *testing.T) {
	s := newStore(t)
	seedStore(t, s)

	errCh := make(chan error, 1)
	go func() {
		now := time.Now().UTC()
		for i := 0; i < 40; i++ {
			id := fmt.Sprintf("g%d", i)
			c := store.Client{
				ID: id, Name: id, VPNIP: fmt.Sprintf("10.9.0.%d", i+2),
				PublicKey: "PUB_" + id, PrivateKey: "PRIV_" + id,
			}
			if err := s.CreateClient(c, now); err != nil {
				errCh <- fmt.Errorf("create %s: %w", id, err)
				return
			}
			if err := s.PutQuota(store.Quota{ClientID: id, LimitBytes: 1 << 40, Period: store.QuotaPeriodNone, PeriodStart: now}); err != nil {
				errCh <- fmt.Errorf("quota %s: %w", id, err)
				return
			}
			if err := s.PutLimits(store.Limits{ClientID: id, DownMbps: 10, UpMbps: 5, Enabled: true}); err != nil {
				errCh <- fmt.Errorf("limits %s: %w", id, err)
				return
			}
			if _, err := s.ApplyTick([]store.CounterUpdate{{ClientID: id, RXBytes: 1, TXBytes: 2}}, now); err != nil {
				errCh <- fmt.Errorf("tick %s: %w", id, err)
				return
			}
			if err := s.DeleteClient(id, now); err != nil {
				errCh <- fmt.Errorf("delete %s: %w", id, err)
				return
			}
		}
		errCh <- nil
	}()

	for i := 0; i < 25; i++ {
		snap, err := s.Snapshot()
		if err != nil {
			t.Fatalf("Snapshot: %v", err)
		}
		checkConsistency(t, snap)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("writer: %v", err)
	}
}

func checkConsistency(t *testing.T, snap store.Snapshot) {
	t.Helper()
	byID := make(map[string]string, len(snap.Clients))
	for _, c := range snap.Clients {
		if _, dup := byID[c.ID]; dup {
			t.Errorf("duplicate client %q", c.ID)
		}
		byID[c.ID] = c.VPNIP
	}
	if len(snap.IPAlloc) != len(snap.Clients) {
		t.Errorf("ip_alloc=%d clients=%d — partial snapshot", len(snap.IPAlloc), len(snap.Clients))
	}
	for ip, id := range snap.IPAlloc {
		if byID[id] != ip {
			t.Errorf("ip_alloc %q → %q: no such client/ip pair", ip, id)
		}
	}
	for _, c := range snap.Clients {
		if snap.IPAlloc[c.VPNIP] != c.ID {
			t.Errorf("client %q: vpn ip %q not in ip_alloc", c.ID, c.VPNIP)
		}
	}
	for id := range snap.Quota {
		if _, ok := byID[id]; !ok {
			t.Errorf("orphan quota %q", id)
		}
	}
	for id := range snap.Limits {
		if _, ok := byID[id]; !ok {
			t.Errorf("orphan limits %q", id)
		}
	}
	for id := range snap.Counters {
		if _, ok := byID[id]; !ok {
			t.Errorf("orphan counters %q", id)
		}
	}
}

// TestBuildEmptyStore — «новый экземпляр» до bootstrap: необязательные
// записи отсутствуют (admin = nil), но архив собирается и все обязательные
// файлы на месте.
func TestBuildEmptyStore(t *testing.T) {
	s := newStore(t)

	raw, err := backup.Build(context.Background(), s, newAwgDir(t))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	entries := readArchive(t, raw)
	var snap store.Snapshot
	if err := json.Unmarshal(entries["store/snapshot.json"], &snap); err != nil {
		t.Fatalf("snapshot decode: %v", err)
	}
	if snap.Admin != nil {
		t.Errorf("admin should be absent before bootstrap: %+v", snap.Admin)
	}
	if len(snap.Clients) != 0 || len(snap.Events) != 0 {
		t.Errorf("empty store: clients=%d events=%d", len(snap.Clients), len(snap.Events))
	}
	if snap.Clients == nil || snap.Quota == nil || snap.IPAlloc == nil || snap.Settings == nil {
		t.Error("collections must be non-nil (JSON []/{}, not null)")
	}
	for _, name := range []string{"manifest.json", "awg0.conf", "wireguard_psk.key"} {
		if _, ok := entries[name]; !ok {
			t.Errorf("missing entry %q", name)
		}
	}
}

// TestBuildReadErrors — сбой чтения файлов состояния: отказ (nil, err)
// без паники и без частичного архива.
func TestBuildReadErrors(t *testing.T) {
	s := newStore(t)
	seedStore(t, s)
	ctx := context.Background()

	mk := func(t *testing.T, setup func(t *testing.T, dir string)) string {
		t.Helper()
		dir := t.TempDir()
		setup(t, dir)
		return dir
	}
	writeConf := func(t *testing.T, dir string) {
		if err := os.WriteFile(filepath.Join(dir, "awg0.conf"), []byte(awgFiles["awg0.conf"]), 0o600); err != nil {
			t.Fatalf("write conf: %v", err)
		}
	}
	writeKey := func(t *testing.T, dir string) {
		if err := os.WriteFile(filepath.Join(dir, "wireguard_psk.key"), []byte("PSK_SECRET\n"), 0o600); err != nil {
			t.Fatalf("write key: %v", err)
		}
	}

	cases := []struct {
		name string
		dir  func(t *testing.T) string
	}{
		{"missing directory", func(t *testing.T) string {
			return filepath.Join(t.TempDir(), "no-such-dir")
		}},
		{"conf is directory", func(t *testing.T) string {
			return mk(t, func(t *testing.T, dir string) {
				if err := os.Mkdir(filepath.Join(dir, "awg0.conf"), 0o700); err != nil {
					t.Fatalf("mkdir conf: %v", err)
				}
				writeKey(t, dir)
			})
		}},
		{"no key files", func(t *testing.T) string {
			return mk(t, func(t *testing.T, dir string) { writeConf(t, dir) })
		}},
		{"key is directory", func(t *testing.T) string {
			return mk(t, func(t *testing.T, dir string) {
				writeConf(t, dir)
				if err := os.Mkdir(filepath.Join(dir, "wireguard_psk.key"), 0o700); err != nil {
					t.Fatalf("mkdir key: %v", err)
				}
			})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := backup.Build(ctx, s, tc.dir(t))
			if err == nil {
				t.Fatal("expected error")
			}
			if raw != nil {
				t.Errorf("partial archive returned: %d bytes", len(raw))
			}
		})
	}
}

// failingSource — источник, у которого падает снапшот.
type failingSource struct{}

func (failingSource) Snapshot() (store.Snapshot, error) {
	return store.Snapshot{}, errors.New("snapshot read failed")
}

// TestBuildArgumentAndSourceErrors — некорректные аргументы и сбой
// снапшота: отказ без паники и без частичного архива.
func TestBuildArgumentAndSourceErrors(t *testing.T) {
	s := newStore(t)
	seedStore(t, s)
	dir := newAwgDir(t)
	ctx := context.Background()

	if raw, err := backup.Build(ctx, nil, dir); err == nil || raw != nil {
		t.Errorf("nil source: err=%v raw=%v", err, raw)
	}
	if raw, err := backup.Build(ctx, s, ""); err == nil || raw != nil {
		t.Errorf("empty awgDir: err=%v raw=%v", err, raw)
	}
	if raw, err := backup.Build(ctx, failingSource{}, dir); err == nil || raw != nil {
		t.Errorf("failing source: err=%v raw=%v", err, raw)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if raw, err := backup.Build(canceled, s, dir); err == nil || raw != nil {
		t.Errorf("canceled ctx: err=%v raw=%v", err, raw)
	}

	// Успешный путь после всех отказов — источник не «отравлен».
	if _, err := backup.Build(ctx, s, dir); err != nil {
		t.Errorf("Build after error cases: %v", err)
	}
}
