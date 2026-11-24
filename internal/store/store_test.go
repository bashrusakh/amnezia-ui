package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.etcd.io/bbolt"
)

var testNow = time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)

func newTestStore(t *testing.T) *BoltStore {
	t.Helper()
	path := filepath.Join(t.TempDir(), "panel", DBFileName)
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func assertPerms(t *testing.T, dbPath string) {
	t.Helper()
	dir := filepath.Dir(dbPath)
	di, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if got := di.Mode().Perm(); got != 0700 {
		t.Errorf("dir %s mode = %04o, want 0700", dir, got)
	}
	fi, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("stat db: %v", err)
	}
	if got := fi.Mode().Perm(); got != 0600 {
		t.Errorf("db %s mode = %04o, want 0600", dbPath, got)
	}
}

func assertBuckets(t *testing.T, s *BoltStore) {
	t.Helper()
	err := s.db.View(func(tx *bbolt.Tx) error {
		for _, name := range allBuckets {
			if tx.Bucket([]byte(name)) == nil {
				t.Errorf("bucket %q missing", name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("view: %v", err)
	}
}

func ipAlloc(t *testing.T, s *BoltStore, ip string) string {
	t.Helper()
	var v string
	err := s.db.View(func(tx *bbolt.Tx) error {
		v = string(tx.Bucket([]byte(BucketIPAlloc)).Get([]byte(ip)))
		return nil
	})
	if err != nil {
		t.Fatalf("view: %v", err)
	}
	return v
}

func countEvents(t *testing.T, s *BoltStore, typ string) int {
	t.Helper()
	evs, err := s.ListEvents(0)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	n := 0
	for _, ev := range evs {
		if ev.Type == typ {
			n++
		}
	}
	return n
}

func testToken() string {
	sum := sha256.Sum256([]byte("bootstrap-token"))
	return hex.EncodeToString(sum[:])
}

// --- права каталога/файла (0700/0600), схема при первом старте ---

func TestOpenSchemaAndPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel", DBFileName)
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	assertPerms(t, path)
	assertBuckets(t, s)

	m, err := s.Meta()
	if err != nil {
		t.Fatalf("Meta: %v", err)
	}
	if m.SchemaVersion != 1 {
		t.Errorf("SchemaVersion = %d, want 1", m.SchemaVersion)
	}
	if m.CreatedAt.IsZero() {
		t.Error("CreatedAt is zero")
	}
	if m.PanelVersion != PanelVersion {
		t.Errorf("PanelVersion = %q, want %q", m.PanelVersion, PanelVersion)
	}
}

func TestOpenNormalizesExistingPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "panel")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	// Некорректные права уже существующего каталога → 0700.
	path := filepath.Join(dir, DBFileName)
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	s.Close()
	assertPerms(t, path)

	// Файл с чужими правами после первого старта → 0600 на повторном.
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()
	assertPerms(t, path)
}

// --- откат транзакции миграции и идемпотентность каркаса (A6) ---

func TestMigrationRollbackAndDowngrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raw.db")
	db, err := bbolt.Open(path, 0600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	errBoom := errors.New("boom")
	list := append(migrations(), migration{
		version: 2,
		name:    "failing",
		fn: func(tx *bbolt.Tx, _ time.Time) error {
			// Пишем в уже созданный v1 bucket, затем падаем: и запись, и bump
			// должны откатиться одной транзакцией.
			if err := tx.Bucket([]byte(BucketSettings)).Put([]byte("probe"), []byte("x")); err != nil {
				return err
			}
			return errBoom
		},
	})

	if err := runMigrations(db, list, testNow); !errors.Is(err, errBoom) {
		t.Fatalf("runMigrations err = %v, want boom", err)
	}

	err = db.View(func(tx *bbolt.Tx) error {
		v, err := schemaVersion(tx)
		if err != nil {
			return err
		}
		if v != 1 {
			t.Errorf("schemaVersion = %d, want 1 (bump must roll back)", v)
		}
		if got := tx.Bucket([]byte(BucketSettings)).Get([]byte("probe")); got != nil {
			t.Errorf("failed migration left write %q", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Повторный запуск с тем же списком: v1 пропускается (идемпотентно),
	// снова падает только v2 — каркас не пересоздаёт и не ломает схему.
	if err := runMigrations(db, list, testNow); !errors.Is(err, errBoom) {
		t.Fatalf("rerun err = %v, want boom", err)
	}
	// Список только до текущей версии — полный no-op.
	if err := runMigrations(db, migrations(), testNow); err != nil {
		t.Fatalf("noop runMigrations: %v", err)
	}

	// Даунгрейд: схема в базе новее, чем знает сборка.
	if err := db.Update(func(tx *bbolt.Tx) error {
		return tx.Bucket([]byte(BucketMeta)).Put([]byte(metaSchemaVersion), []byte("99"))
	}); err != nil {
		t.Fatal(err)
	}
	if err := runMigrations(db, migrations(), testNow); !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("downgrade err = %v, want ErrSchemaTooNew", err)
	}
}

// --- идемпотентный повторный старт ---

func TestReopenIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel", DBFileName)

	s1, err := Open(path)
	if err != nil {
		t.Fatalf("Open #1: %v", err)
	}
	m1, err := s1.Meta()
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.PutSetting("theme", "dark"); err != nil {
		t.Fatal(err)
	}
	if err := s1.CompleteBootstrap("admin", "$argon2id$v=19$fake", testNow); err == nil {
		t.Fatal("CompleteBootstrap without token must fail")
	}
	if err := s1.PutBootstrapToken(testToken(), testNow); err != nil {
		t.Fatal(err)
	}
	if err := s1.CompleteBootstrap("admin", "$argon2id$v=19$fake", testNow); err != nil {
		t.Fatal(err)
	}
	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}

	s2, err := Open(path)
	if err != nil {
		t.Fatalf("Open #2: %v", err)
	}
	defer s2.Close()
	assertBuckets(t, s2)
	assertPerms(t, path)

	m2, err := s2.Meta()
	if err != nil {
		t.Fatal(err)
	}
	if m2.SchemaVersion != 1 {
		t.Errorf("SchemaVersion after reopen = %d, want 1 (migrations re-applied?)", m2.SchemaVersion)
	}
	if !m2.CreatedAt.Equal(m1.CreatedAt) {
		t.Errorf("CreatedAt changed on reopen: %s → %s", m1.CreatedAt, m2.CreatedAt)
	}
	if v, ok, err := s2.GetSetting("theme"); err != nil || !ok || v != "dark" {
		t.Errorf("GetSetting after reopen = %q,%v,%v", v, ok, err)
	}
	a, ok, err := s2.GetAdmin()
	if err != nil || !ok || a.Username != "admin" {
		t.Errorf("GetAdmin after reopen = %+v,%v,%v", a, ok, err)
	}
	tok, ok, err := s2.GetBootstrapToken()
	if err != nil || !ok || tok.UsedAt == nil {
		t.Errorf("bootstrap token after reopen = %+v,%v,%v", tok, ok, err)
	}
	// Повторное завершение bootstrap после рестарта — отклоняется.
	if err := s2.CompleteBootstrap("other", "$argon2id$v=19$fake", testNow); !errors.Is(err, ErrBootstrapUsed) {
		t.Errorf("second CompleteBootstrap after reopen = %v, want ErrBootstrapUsed", err)
	}
}

// --- A1: атомарность завершения bootstrap ---

func TestCompleteBootstrapAtomic(t *testing.T) {
	s := newTestStore(t)

	// Токена ещё нет — ровно эта ошибка, никаких записей.
	if err := s.CompleteBootstrap("admin", "hash", testNow); !errors.Is(err, ErrBootstrapMissing) {
		t.Fatalf("err = %v, want ErrBootstrapMissing", err)
	}
	if _, ok, _ := s.GetAdmin(); ok {
		t.Fatal("admin must not exist")
	}

	// Выпуск токена: невалидная форма отклоняется, валидная — записывается.
	if err := s.PutBootstrapToken("not-hex", testNow); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("bad token err = %v", err)
	}
	if err := s.PutBootstrapToken(testToken(), testNow); err != nil {
		t.Fatal(err)
	}

	// Два параллельных завершения: побеждает ровно одно.
	const n = 2
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- s.CompleteBootstrap("admin", "$argon2id$v=19$fake", testNow.Add(time.Duration(i)*time.Second))
		}(i)
	}
	wg.Wait()
	close(errs)

	var wins, losses int
	for err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, ErrBootstrapUsed):
			losses++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if wins != 1 || losses != n-1 {
		t.Fatalf("wins = %d, losses = %d; want exactly 1 win", wins, losses)
	}

	// Инварианты после гонки: ровно один админ, токен использован, одно событие.
	a, ok, err := s.GetAdmin()
	if err != nil {
		t.Fatal(err)
	}
	if !ok || a.Username != "admin" {
		t.Errorf("admin = %+v ok=%v, want single admin", a, ok)
	}
	tok, ok, err := s.GetBootstrapToken()
	if err != nil || !ok || tok.UsedAt == nil {
		t.Errorf("token = %+v ok=%v err=%v, want used", tok, ok, err)
	}
	if got := countEvents(t, s, EventBootstrapCompleted); got != 1 {
		t.Errorf("bootstrap events = %d, want 1", got)
	}
	// Повторный выпуск после использования запрещён.
	if err := s.PutBootstrapToken(testToken(), testNow); !errors.Is(err, ErrBootstrapUsed) {
		t.Errorf("reissue after use = %v, want ErrBootstrapUsed", err)
	}
}

// --- A2: атомарность создания клиента и конфликты ---

func validClient(id, ip, pub string) Client {
	return Client{ID: id, Name: id, VPNIP: ip, PublicKey: pub, Enabled: true}
}

func TestCreateClientAtomicAndConflicts(t *testing.T) {
	s := newTestStore(t)

	if err := s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow); err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	if got := ipAlloc(t, s, "10.8.1.2"); got != "c1" {
		t.Errorf("ip_alloc = %q, want c1", got)
	}
	if got := countEvents(t, s, EventClientCreated); got != 1 {
		t.Errorf("client_created events = %d, want 1", got)
	}

	// Конфликт vpn_ip: никаких частичных записей (клиент/событие не появляются).
	err := s.CreateClient(validClient("c2", "10.8.1.2", "PUB2"), testNow)
	if !errors.Is(err, ErrIPInUse) {
		t.Fatalf("dup ip err = %v, want ErrIPInUse", err)
	}
	// Конфликт id.
	if err := s.CreateClient(validClient("c1", "10.8.1.3", "PUB3"), testNow); !errors.Is(err, ErrClientExists) {
		t.Fatalf("dup id err = %v, want ErrClientExists", err)
	}
	// Конфликт public_key.
	if err := s.CreateClient(validClient("c3", "10.8.1.4", "PUB1"), testNow); !errors.Is(err, ErrPublicKeyInUse) {
		t.Fatalf("dup pub err = %v, want ErrPublicKeyInUse", err)
	}
	// Неполные данные.
	if err := s.CreateClient(Client{ID: "c4"}, testNow); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("invalid err = %v, want ErrInvalidArgument", err)
	}

	clients, err := s.ListClients()
	if err != nil {
		t.Fatal(err)
	}
	if len(clients) != 1 || clients[0].ID != "c1" {
		t.Errorf("clients = %+v, want only c1", clients)
	}
	if got := ipAlloc(t, s, "10.8.1.3"); got != "" {
		t.Errorf("ip_alloc leaked %q from failed create", got)
	}
	if got := countEvents(t, s, EventClientCreated); got != 1 {
		t.Errorf("client_created events = %d, want 1 (rollback)", got)
	}
}

func TestClientUpdateDeleteLifecycle(t *testing.T) {
	s := newTestStore(t)
	if err := s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow); err != nil {
		t.Fatal(err)
	}
	if err := s.PutQuota(Quota{ClientID: "c1", LimitBytes: 1, Period: QuotaPeriodDaily}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutLimits(Limits{ClientID: "c1", DownMbps: 10, UpMbps: 5, Enabled: true}); err != nil {
		t.Fatal(err)
	}

	// Обычное обновление метаданных.
	updTime := testNow.Add(time.Minute)
	err := s.UpdateClient("c1", func(c *Client) error {
		c.Name = "laptop"
		c.Notes = "home"
		return nil
	}, updTime)
	if err != nil {
		t.Fatalf("UpdateClient: %v", err)
	}
	c, ok, err := s.GetClient("c1")
	if err != nil || !ok {
		t.Fatalf("GetClient: %v ok=%v", err, ok)
	}
	if c.Name != "laptop" || c.Notes != "home" {
		t.Errorf("client = %+v", c)
	}
	if !c.UpdatedAt.Equal(updTime) {
		t.Errorf("UpdatedAt = %s, want %s", c.UpdatedAt, updTime)
	}

	// Несмотря на mut, vpn_ip неизменяем (ip_alloc десинхронизировался бы).
	err = s.UpdateClient("c1", func(c *Client) error { c.VPNIP = "10.8.1.99"; return nil }, updTime)
	if !errors.Is(err, ErrImmutableField) {
		t.Fatalf("vpn_ip change err = %v, want ErrImmutableField", err)
	}
	c, _, _ = s.GetClient("c1")
	if c.VPNIP != "10.8.1.2" {
		t.Errorf("vpn_ip = %s, want unchanged", c.VPNIP)
	}
	if err := s.UpdateClient("nope", func(c *Client) error { return nil }, updTime); !errors.Is(err, ErrClientNotFound) {
		t.Errorf("missing update err = %v", err)
	}

	// Удаление уносит связанные записи и событие — одной транзакцией.
	if err := s.DeleteClient("c1", updTime); err != nil {
		t.Fatalf("DeleteClient: %v", err)
	}
	if _, ok, _ := s.GetClient("c1"); ok {
		t.Error("client still exists")
	}
	if got := ipAlloc(t, s, "10.8.1.2"); got != "" {
		t.Errorf("ip_alloc not released: %q", got)
	}
	for _, get := range []func() (bool, error){
		func() (bool, error) { _, ok, err := s.GetQuota("c1"); return ok, err },
		func() (bool, error) { _, ok, err := s.GetLimits("c1"); return ok, err },
		func() (bool, error) { _, ok, err := s.GetCounters("c1"); return ok, err },
	} {
		if ok, err := get(); err != nil || ok {
			t.Errorf("related row remains: ok=%v err=%v", ok, err)
		}
	}
	if got := countEvents(t, s, EventClientDeleted); got != 1 {
		t.Errorf("client_deleted events = %d, want 1", got)
	}
	if err := s.DeleteClient("c1", updTime); !errors.Is(err, ErrClientNotFound) {
		t.Errorf("second delete err = %v, want ErrClientNotFound", err)
	}
}

// --- A3+A4: тик счётчиков и порог quota в одной транзакции ---

func TestApplyTickQuotaThresholdAndRollback(t *testing.T) {
	s := newTestStore(t)
	if err := s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow); err != nil {
		t.Fatal(err)
	}
	if err := s.PutQuota(Quota{ClientID: "c1", LimitBytes: 1000, Period: QuotaPeriodDaily}); err != nil {
		t.Fatal(err)
	}
	tick := testNow.Add(time.Second)

	// Ниже порога: только счётчики и накопление.
	res, err := s.ApplyTick([]CounterUpdate{{ClientID: "c1", RXBytes: 500, RXDelta: 500}}, tick)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warned) != 0 || len(res.AutoDisabled) != 0 {
		t.Fatalf("unexpected thresholds: %+v", res)
	}
	cnt, ok, _ := s.GetCounters("c1")
	if !ok || cnt.RXBytes != 500 || !cnt.UpdatedAt.Equal(tick) {
		t.Errorf("counters = %+v ok=%v", cnt, ok)
	}
	q, ok, _ := s.GetQuota("c1")
	if !ok || q.UsedRX != 500 || q.Warned || q.AutoDisabled {
		t.Errorf("quota = %+v", q)
	}

	// 900 ≥ 80% от 1000 — warned ровно один раз.
	res, err = s.ApplyTick([]CounterUpdate{{ClientID: "c1", RXBytes: 900, RXDelta: 400}}, tick)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warned) != 1 || res.Warned[0] != "c1" {
		t.Fatalf("warned = %+v, want [c1]", res.Warned)
	}
	if got := countEvents(t, s, EventQuotaWarned); got != 1 {
		t.Errorf("quota_warned events = %d", got)
	}

	// 1000 ≥ limit — auto_disabled.
	res, err = s.ApplyTick([]CounterUpdate{{ClientID: "c1", RXBytes: 1000, RXDelta: 100}}, tick)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.AutoDisabled) != 1 || res.AutoDisabled[0] != "c1" {
		t.Fatalf("autoDisabled = %+v, want [c1]", res.AutoDisabled)
	}
	q, _, _ = s.GetQuota("c1")
	if !q.AutoDisabled || !q.Warned {
		t.Errorf("quota flags = %+v", q)
	}
	if got := countEvents(t, s, EventQuotaExceeded); got != 1 {
		t.Errorf("quota_exceeded events = %d", got)
	}

	// Повторные тики не дублируют события/флаги; сам res.AutoDisabled —
	// СОСТОЯНИЕ блокировки (F1): сигнал отключения приходит каждый тик,
	// пока used ≥ limit и restored не подавил блокировку (retry).
	res, err = s.ApplyTick([]CounterUpdate{{ClientID: "c1", RXBytes: 1050, RXDelta: 50}}, tick)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warned) != 0 {
		t.Errorf("duplicate warn: %+v", res)
	}
	if len(res.AutoDisabled) != 1 || res.AutoDisabled[0] != "c1" {
		t.Errorf("autoDisabled = %+v, want [c1] каждый тик (состояние, F1)", res)
	}
	if got := countEvents(t, s, EventQuotaExceeded); got != 1 {
		t.Errorf("quota_exceeded events after repeat = %d, want 1", got)
	}

	// Откат батча: невалидная вторая запись — первая уже записанная в tx
	// должна дискардиться (дискриминатор атомарности A3), а частичный
	// результат — не утечь вызывающему.
	before, _, _ := s.GetCounters("c1")
	res, err = s.ApplyTick([]CounterUpdate{
		{ClientID: "c1", RXBytes: 999999, RXDelta: 1},
		{ClientID: ""},
	}, tick)
	if !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("bad batch err = %v", err)
	}
	if len(res.Warned) != 0 || len(res.AutoDisabled) != 0 {
		t.Errorf("partial TickResult leaked from failed tx: %+v", res)
	}
	after, _, _ := s.GetCounters("c1")
	if after.RXBytes != before.RXBytes {
		t.Errorf("counters changed across failed tx: %d → %d", before.RXBytes, after.RXBytes)
	}
}

// Скачок usage сразу за limit: disable в том же тике, warn-событие не
// должно прийти позже уже для отключённого клиента.
func TestApplyTickJumpPastLimit(t *testing.T) {
	s := newTestStore(t)
	if err := s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow); err != nil {
		t.Fatal(err)
	}
	if err := s.PutQuota(Quota{ClientID: "c1", LimitBytes: 1000, Period: QuotaPeriodMonthly}); err != nil {
		t.Fatal(err)
	}
	res, err := s.ApplyTick([]CounterUpdate{{ClientID: "c1", RXBytes: 1500, RXDelta: 1500}}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.AutoDisabled) != 1 || len(res.Warned) != 0 {
		t.Fatalf("jump result = %+v, want only autoDisabled", res)
	}
	q, _, _ := s.GetQuota("c1")
	if !q.AutoDisabled || !q.Warned {
		t.Errorf("flags = %+v, both must be set", q)
	}
	// Следующий тик не приносит запоздавшего warn; res.AutoDisabled
	// повторяется как состояние блокировки (F1), событие не дублируется.
	res, err = s.ApplyTick([]CounterUpdate{{ClientID: "c1", RXBytes: 1600, RXDelta: 100}}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warned) != 0 {
		t.Errorf("late warn: %+v", res)
	}
	if len(res.AutoDisabled) != 1 || res.AutoDisabled[0] != "c1" {
		t.Errorf("autoDisabled = %+v, want [c1] каждый тик (состояние, F1)", res)
	}
	if got := countEvents(t, s, EventQuotaWarned); got != 0 {
		t.Errorf("quota_warned events = %d, want 0", got)
	}
	if got := countEvents(t, s, EventQuotaExceeded); got != 1 {
		t.Errorf("quota_exceeded events = %d, want 1", got)
	}
}

func TestApplyTickWithoutQuotaRecord(t *testing.T) {
	s := newTestStore(t)
	if err := s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow); err != nil {
		t.Fatal(err)
	}
	res, err := s.ApplyTick([]CounterUpdate{{ClientID: "c1", TXBytes: 42, TXDelta: 42}}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warned) != 0 || len(res.AutoDisabled) != 0 {
		t.Fatalf("thresholds without quota: %+v", res)
	}
	cnt, ok, _ := s.GetCounters("c1")
	if !ok || cnt.TXBytes != 42 {
		t.Errorf("counters = %+v ok=%v", cnt, ok)
	}
	if _, ok, _ := s.GetQuota("c1"); ok {
		t.Error("quota row must not be created by tick")
	}
}

// --- S6-2: писатели не оставляют сирот для удалённого клиента ---

// TestWritersRejectDeletedClientRecords — инвариант S6-2: записи
// limits/quota/counters для несуществующего клиента не появляются. Модель
// гонки: клиент удалён ПОСЛЕ того, как его id попал в батч/в решение записи
// (DeleteClient между чтением и коммитом); проверка существования — внутри
// той же транзакции записи.
func TestWritersRejectDeletedClientRecords(t *testing.T) {
	s := newTestStore(t)
	if err := s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateClient(validClient("c2", "10.8.1.3", "PUB2"), testNow); err != nil {
		t.Fatal(err)
	}
	if err := s.PutQuota(Quota{ClientID: "c2", LimitBytes: 1000, Period: QuotaPeriodNone}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteClient("c1", testNow); err != nil {
		t.Fatal(err)
	}

	// (а) ApplyTick: счётчики удалённого клиента пропускаются (дельты только
	// для живых), живой клиент в том же батче обрабатывается штатно.
	res, err := s.ApplyTick([]CounterUpdate{
		{ClientID: "c1", RXBytes: 700, RXDelta: 700},
		{ClientID: "c2", RXBytes: 900, RXDelta: 900},
	}, testNow)
	if err != nil {
		t.Fatalf("ApplyTick: %v", err)
	}
	if _, ok, _ := s.GetCounters("c1"); ok {
		t.Error("counters orphan written for deleted client")
	}
	if len(res.Warned) != 1 || res.Warned[0] != "c2" {
		t.Errorf("Warned = %v, want [c2] (живой клиент штатен)", res.Warned)
	}
	cnt, ok, _ := s.GetCounters("c2")
	if !ok || cnt.RXBytes != 900 {
		t.Errorf("live counters = %+v ok=%v, want rx 900", cnt, ok)
	}
	if q, ok, _ := s.GetQuota("c2"); !ok || q.Used() != 900 {
		t.Errorf("live quota = %+v ok=%v, want used 900", q, ok)
	}

	// (б) PutLimits: типизированный отказ вместо записи-сироты.
	if err := s.PutLimits(Limits{ClientID: "c1", DownMbps: 5, Enabled: true}); !errors.Is(err, ErrClientNotFound) {
		t.Errorf("PutLimits = %v, want ErrClientNotFound", err)
	}
	if _, ok, _ := s.GetLimits("c1"); ok {
		t.Error("limits orphan written for deleted client")
	}

	// (в) UpdateQuota: тот же отказ при фактической записи.
	err = s.UpdateQuota("c1", func(q *Quota, existed bool) (bool, error) {
		q.LimitBytes, q.Period = 1000, QuotaPeriodNone
		return true, nil
	})
	if !errors.Is(err, ErrClientNotFound) {
		t.Errorf("UpdateQuota = %v, want ErrClientNotFound", err)
	}
	if _, ok, _ := s.GetQuota("c1"); ok {
		t.Error("quota orphan written for deleted client")
	}

	// Следствие: снапшот без сирот проходит строгую валидацию — собственные
	// бэкапы остаются восстановимыми.
	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if err := ValidateSnapshot(snap); err != nil {
		t.Errorf("ValidateSnapshot: %v", err)
	}
}

// --- A5: append + prune retention в одной транзакции ---

func TestAppendEventPruneRetention(t *testing.T) {
	s := newTestStore(t)

	// Возраст: событие старше ретеншена удаляется следующим append.
	if err := s.AppendEvent(Event{Type: "old", Severity: SeverityInfo}, testNow.Add(-31*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendEvent(Event{Type: "recent", Severity: SeverityInfo}, testNow); err != nil {
		t.Fatal(err)
	}
	evs, err := s.ListEvents(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Type != "recent" {
		t.Errorf("events = %+v, want only recent (old pruned)", evs)
	}
	if !evs[0].Ts.Equal(testNow) {
		t.Errorf("event Ts = %s, want store clock %s", evs[0].Ts, testNow)
	}

	// Объём: при превышении max вытесняются старейшие.
	saved := MaxEvents
	MaxEvents = 3
	defer func() { MaxEvents = saved }()
	for i := 0; i < 5; i++ {
		if err := s.AppendEvent(Event{Type: "n", Severity: SeverityInfo}, testNow.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	evs, err = s.ListEvents(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 3 {
		t.Fatalf("events after cap = %d, want 3", len(evs))
	}
	// Список новых первыми: n(n5), n(n4), n(n3) — n1/n2 вытеснены.
	if evs[0].Ts.Equal(testNow) || evs[2].Ts.Equal(testNow) {
		t.Errorf("oldest events not evicted: %+v", evs)
	}

	// Валидация словаря событий.
	if err := s.AppendEvent(Event{Type: "", Severity: SeverityInfo}, testNow); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("empty type err = %v", err)
	}
	if err := s.AppendEvent(Event{Type: "x", Severity: "fatal"}, testNow); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("bad severity err = %v", err)
	}
}

// --- A5-расширение (Этап 3): событие обновления в ОДНОЙ транзакции с записью ---

func TestUpdateClientEventsAtomic(t *testing.T) {
	s := newTestStore(t)
	if err := s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow); err != nil {
		t.Fatal(err)
	}

	// Успех: mut + событие фиксируются вместе; ClientID проставляет store.
	upd := testNow.Add(time.Second)
	err := s.UpdateClient("c1", func(c *Client) error { c.Name = "renamed"; return nil }, upd,
		Event{Type: EventClientUpdated, Severity: SeverityInfo, Detail: `"renamed"`})
	if err != nil {
		t.Fatalf("UpdateClient: %v", err)
	}
	c, ok, err := s.GetClient("c1")
	if err != nil || !ok || c.Name != "renamed" {
		t.Fatalf("client = %+v ok=%v err=%v", c, ok, err)
	}
	evs, err := s.ListEvents(0)
	if err != nil {
		t.Fatal(err)
	}
	var found *Event
	for i := range evs {
		if evs[i].Type == EventClientUpdated {
			found = &evs[i]
		}
	}
	if found == nil {
		t.Fatal("client_updated event missing")
	}
	if found.ClientID != "c1" || found.Detail != `"renamed"` {
		t.Errorf("event = %+v", *found)
	}

	// Откат: mut падает ⇒ ни изменений записи, ни события (одна tx).
	boom := errors.New("boom")
	err = s.UpdateClient("c1", func(c *Client) error { c.Name = "lost"; return boom }, upd.Add(time.Second),
		Event{Type: EventClientUpdated, Severity: SeverityInfo, Detail: `"lost"`})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	c, _, _ = s.GetClient("c1")
	if c.Name != "renamed" {
		t.Errorf("name = %q, want unchanged", c.Name)
	}
	if got := countEvents(t, s, EventClientUpdated); got != 1 {
		t.Errorf("client_updated events = %d, want 1 (rolled back with the mutation)", got)
	}
}

// --- метрики и настройки ---

func TestMetricsAndSettings(t *testing.T) {
	s := newTestStore(t)

	if err := s.PutSetting("language", "ru"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := s.GetSetting("language"); err != nil || !ok || v != "ru" {
		t.Errorf("GetSetting = %q,%v,%v", v, ok, err)
	}
	if _, ok, err := s.GetSetting("absent"); err != nil || ok {
		t.Errorf("absent setting ok=%v err=%v", ok, err)
	}
	if err := s.PutSetting("", "x"); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("empty key err = %v", err)
	}

	base := testNow
	for i := 0; i < 3; i++ {
		if err := s.AppendMetric(Metric{Ts: base.Add(time.Duration(i) * time.Minute), RxBps: uint64(100 * i), TxBps: 50}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AppendMetric(Metric{}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("zero ts err = %v", err)
	}
	ms, err := s.ListMetrics(base.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 || ms[0].RxBps != 100 {
		t.Errorf("metrics since = %+v", ms)
	}
}

// TestPutSettingsBatchRollsBackOnMidBatchFailure — батч настроек пишется ОДНОЙ
// транзакцией (инвариант A7): отказ ВТОРОГО ключа внутри tx отменяет его целиком
// и уже записанный первый ключ не остаётся. Отказ моделируется самим движком
// хранилища (ключ длиннее bbolt MaxKeySize), а не обёрткой: порядок ключей
// лексикографический, поэтому "server.endpoint" гарантированно Put'ается до
// отказа "zzz…".
func TestPutSettingsBatchRollsBackOnMidBatchFailure(t *testing.T) {
	s := newTestStore(t)
	if err := s.PutSetting(KeyServerDNS, "1.1.1.1"); err != nil {
		t.Fatal(err)
	}
	writes := map[string]string{
		KeyServerEndpoint:          "new.example.test",
		strings.Repeat("z", 32769): "x", // > bbolt MaxKeySize (32768)
	}
	if err := s.PutSettings(writes); err == nil {
		t.Fatal("over-long key accepted, want bbolt error")
	}
	if _, ok, err := s.GetSetting(KeyServerEndpoint); err != nil || ok {
		t.Errorf("endpoint survived a failed batch: ok=%v err=%v", ok, err)
	}
	if v, ok, err := s.GetSetting(KeyServerDNS); err != nil || !ok || v != "1.1.1.1" {
		t.Errorf("dns = %q ok=%v err=%v, want byte-identical original", v, ok, err)
	}

	// Успех: оба ключа батча записываются одной транзакцией.
	if err := s.PutSettings(map[string]string{
		KeyServerEndpoint: "vpn.example.test",
		KeyServerDNS:      "9.9.9.9",
	}); err != nil {
		t.Fatalf("PutSettings: %v", err)
	}
	for key, want := range map[string]string{
		KeyServerEndpoint: "vpn.example.test",
		KeyServerDNS:      "9.9.9.9",
	} {
		if v, ok, err := s.GetSetting(key); err != nil || !ok || v != want {
			t.Errorf("%s = %q ok=%v err=%v, want %q", key, v, ok, err, want)
		}
	}

	// Невалидный ключ — ErrInvalidArgument (как у PutSetting); пустой батч — no-op.
	if err := s.PutSettings(map[string]string{"": "x"}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("empty key err = %v, want ErrInvalidArgument", err)
	}
	if err := s.PutSettings(nil); err != nil {
		t.Errorf("empty batch err = %v, want nil", err)
	}
}

// ---------- Этап 5: периоды квоты, restored, политика очистки ----------

// TestApplyTickDailyRollover — сброс daily по СОБСТВЕННОЙ временной логике
// (§6.4): граница — календарные сутки, ротация выполняется ДО начисления дельты
// (дельта уходит в новый период), used/warned обнуляются, событие quota_reset.
func TestApplyTickDailyRollover(t *testing.T) {
	s := newTestStore(t)
	if err := s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	if err := s.PutQuota(Quota{
		ClientID: "c1", LimitBytes: 1000, Period: QuotaPeriodDaily,
		PeriodStart: day, UsedRX: 400, Warned: true,
	}); err != nil {
		t.Fatal(err)
	}

	// Тот же день: без сброса, дельта начисляется.
	if _, err := s.ApplyTick([]CounterUpdate{{ClientID: "c1", RXBytes: 700, RXDelta: 300}},
		day.Add(6*time.Hour)); err != nil {
		t.Fatal(err)
	}
	q, _, _ := s.GetQuota("c1")
	if q.Used() != 700 || !q.Warned {
		t.Fatalf("same-day quota = %+v, want used=700 warned=true", q)
	}
	if got := countEvents(t, s, EventQuotaReset); got != 0 {
		t.Errorf("quota_reset events same day = %d, want 0", got)
	}

	// Следующие сутки: сброс (used→0, warned→false, PeriodStart=now) ДО дельты.
	next := day.Add(24 * time.Hour)
	res, err := s.ApplyTick([]CounterUpdate{{ClientID: "c1", RXBytes: 800, RXDelta: 100}}, next)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Reset) != 1 || res.Reset[0] != "c1" {
		t.Errorf("Reset = %+v, want [c1]", res.Reset)
	}
	q, _, _ = s.GetQuota("c1")
	if q.Used() != 100 {
		t.Errorf("used after rollover+delta = %d, want 100 (сброс до начисления)", q.Used())
	}
	if q.Warned {
		t.Error("warned must be cleared for the new period (не более одного предупреждения за период — 0 при прыжке через лимит)")
	}
	if !q.PeriodStart.Equal(next) {
		t.Errorf("period_start = %v, want %v", q.PeriodStart, next)
	}
	if got := countEvents(t, s, EventQuotaReset); got != 1 {
		t.Errorf("quota_reset events = %d, want 1", got)
	}
}

// TestApplyTickRolloverKeepsAutoDisabled — доступ после периода восстанавливается
// ТОЛЬКО вручную (§6.2): сброс не снимает auto_disabled.
func TestApplyTickRolloverKeepsAutoDisabled(t *testing.T) {
	s := newTestStore(t)
	_ = s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow)
	day := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	if err := s.PutQuota(Quota{
		ClientID: "c1", LimitBytes: 1000, Period: QuotaPeriodDaily,
		PeriodStart: day, UsedRX: 1500, AutoDisabled: true, Warned: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyTick([]CounterUpdate{{ClientID: "c1", RXBytes: 1500}}, day.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	q, _, _ := s.GetQuota("c1")
	if q.Used() != 0 || !q.AutoDisabled {
		t.Fatalf("after rollover = %+v, want used=0 and auto_disabled kept", q)
	}
	if got := countEvents(t, s, EventQuotaReset); got != 1 {
		t.Errorf("quota_reset events = %d, want 1 (used>0 до сброса)", got)
	}
}

// TestApplyTickRolloverEmptyPeriodNoEvent — пустой период сбрасывается молча
// (нет факта — нет события, §3.4): period_start двигается, журнал не засоряется.
func TestApplyTickRolloverEmptyPeriodNoEvent(t *testing.T) {
	s := newTestStore(t)
	_ = s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow)
	day := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	_ = s.PutQuota(Quota{ClientID: "c1", LimitBytes: 1000, Period: QuotaPeriodDaily, PeriodStart: day})
	res, err := s.ApplyTick([]CounterUpdate{{ClientID: "c1"}}, day.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Reset) != 0 {
		t.Errorf("Reset = %+v, want empty (used=0)", res.Reset)
	}
	if got := countEvents(t, s, EventQuotaReset); got != 0 {
		t.Errorf("quota_reset events = %d, want 0", got)
	}
	q, _, _ := s.GetQuota("c1")
	if !q.PeriodStart.Equal(day.Add(48 * time.Hour)) {
		t.Errorf("period_start = %v, must advance", q.PeriodStart)
	}
}

// TestApplyTickMonthlyRollover — граница периода = начало КАЛЕНДАРНОГО месяца
// (не «30 суток»): октябрьский период завершается на первой тике ноября.
func TestApplyTickMonthlyRollover(t *testing.T) {
	s := newTestStore(t)
	_ = s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow)
	start := time.Date(2026, 10, 15, 9, 0, 0, 0, time.UTC)
	_ = s.PutQuota(Quota{ClientID: "c1", LimitBytes: 1000, Period: QuotaPeriodMonthly,
		PeriodStart: start, UsedRX: 500})

	// 31 октября — тот же период: без сброса.
	if _, err := s.ApplyTick([]CounterUpdate{{ClientID: "c1", RXBytes: 500, RXDelta: 0}},
		time.Date(2026, 10, 31, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	q, _, _ := s.GetQuota("c1")
	if q.Used() != 500 {
		t.Fatalf("used inside month = %d, want 500", q.Used())
	}
	if got := countEvents(t, s, EventQuotaReset); got != 0 {
		t.Fatalf("quota_reset inside month = %d, want 0", got)
	}

	// Первая тика ноября (в том числе 14.11 — граница прошла 01.11): сброс.
	res, err := s.ApplyTick([]CounterUpdate{{ClientID: "c1", RXBytes: 500, RXDelta: 0}},
		time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Reset) != 1 {
		t.Fatalf("monthly rollover = %+v, want reset", res.Reset)
	}
	q, _, _ = s.GetQuota("c1")
	if q.Used() != 0 {
		t.Errorf("used after month rollover = %d, want 0", q.Used())
	}
	if got := countEvents(t, s, EventQuotaReset); got != 1 {
		t.Errorf("quota_reset events = %d, want 1", got)
	}
}

// TestApplyTickNoneNeverResets — No reset: накопление бессрочно (§6.2).
func TestApplyTickNoneNeverResets(t *testing.T) {
	s := newTestStore(t)
	_ = s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	_ = s.PutQuota(Quota{ClientID: "c1", LimitBytes: 1000, Period: QuotaPeriodNone,
		PeriodStart: start, UsedRX: 900})
	res, err := s.ApplyTick([]CounterUpdate{{ClientID: "c1", RXBytes: 950, RXDelta: 50}},
		time.Date(2027, 6, 6, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Reset) != 0 {
		t.Errorf("Reset = %+v, want empty for period=none", res.Reset)
	}
	q, _, _ := s.GetQuota("c1")
	if q.Used() != 950 {
		t.Errorf("used = %d, want 950", q.Used())
	}
	if got := countEvents(t, s, EventQuotaReset); got != 0 {
		t.Errorf("quota_reset events = %d, want 0", got)
	}
}

// TestApplyTickRestoredSuppressesAutoDisable — ручное восстановление доступа
// гасит автоотключение до конца периода (флаг restored), счётчики не меняются.
func TestApplyTickRestoredSuppressesAutoDisable(t *testing.T) {
	s := newTestStore(t)
	_ = s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow)
	_ = s.PutQuota(Quota{ClientID: "c1", LimitBytes: 1000, Period: QuotaPeriodNone,
		UsedRX: 1200, Restored: true})
	res, err := s.ApplyTick([]CounterUpdate{{ClientID: "c1", RXBytes: 1300, RXDelta: 100}}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.AutoDisabled) != 0 {
		t.Errorf("AutoDisabled = %+v, want empty (restored)", res.AutoDisabled)
	}
	if got := countEvents(t, s, EventQuotaExceeded); got != 0 {
		t.Errorf("quota_exceeded events = %d, want 0", got)
	}
	q, _, _ := s.GetQuota("c1")
	if q.Used() != 1300 {
		t.Errorf("used = %d, want 1300 (ручное восстановление счётчики не трогает)", q.Used())
	}
}

// TestApplyTickEvaluatesWithoutDelta — условие отключения оценивается каждый
// тик, а не только на росте: занижение лимита (или снятие restored) отсекается
// ближайшим тиком даже у неактивного клиента.
func TestApplyTickEvaluatesWithoutDelta(t *testing.T) {
	s := newTestStore(t)
	_ = s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow)
	_ = s.PutQuota(Quota{ClientID: "c1", LimitBytes: 1000, Period: QuotaPeriodNone, UsedRX: 1200})
	res, err := s.ApplyTick([]CounterUpdate{{ClientID: "c1", RXBytes: 1200}}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.AutoDisabled) != 1 {
		t.Fatalf("AutoDisabled = %+v, want [c1] with zero delta", res.AutoDisabled)
	}
	if got := countEvents(t, s, EventQuotaExceeded); got != 1 {
		t.Errorf("quota_exceeded events = %d, want 1", got)
	}
}

// TestApplyTickRotatesQuotasWithoutUpdates — ротация периода НЕ привязана к
// батчу счётчиков (§6.2: сброс по окончании периода безусловный, оценивается
// для ВСЕХ клиентов с квотой): пустой батч (peer нет ни у кого — например, все
// автоотключены) сбрасывает истёкший период, auto_disabled переживает сброс,
// запись периодa none не трогается; повтор того же дня — no-op.
func TestApplyTickRotatesQuotasWithoutUpdates(t *testing.T) {
	s := newTestStore(t)
	_ = s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow)
	_ = s.CreateClient(validClient("c2", "10.8.1.3", "PUB2"), testNow)
	day := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	// Автоотключённый по квоте: used = 108 % ПРОШЛОГО периода.
	_ = s.PutQuota(Quota{ClientID: "c1", LimitBytes: 1000, Period: QuotaPeriodDaily,
		PeriodStart: day, UsedRX: 1080, Warned: true, AutoDisabled: true})
	// none — накопление бессрочно, ротации нет.
	_ = s.PutQuota(Quota{ClientID: "c2", LimitBytes: 1000, Period: QuotaPeriodNone,
		PeriodStart: day, UsedRX: 500})

	next := day.Add(24 * time.Hour)
	res, err := s.ApplyTick(nil, next)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Reset) != 1 || res.Reset[0] != "c1" {
		t.Errorf("Reset = %+v, want [c1] (ротация без дельт)", res.Reset)
	}
	q1, _, _ := s.GetQuota("c1")
	if q1.Used() != 0 || q1.Warned || q1.Restored {
		t.Errorf("c1 after rollover = %+v, want used=0, warned/restored cleared", q1)
	}
	if !q1.AutoDisabled {
		t.Error("auto_disabled must survive the reset — доступ только вручную (§6.2)")
	}
	if !q1.PeriodStart.Equal(next) {
		t.Errorf("c1 period_start = %v, want %v", q1.PeriodStart, next)
	}
	q2, _, _ := s.GetQuota("c2")
	if q2.Used() != 500 || !q2.PeriodStart.Equal(day) {
		t.Errorf("c2 = %+v, want used=500, period untouched (none)", q2)
	}
	if got := countEvents(t, s, EventQuotaReset); got != 1 {
		t.Errorf("quota_reset events = %d, want 1 (used>0 до сброса)", got)
	}

	// Идемпотентность: повторный тик того же дня не сбрасывает заново.
	if res, err = s.ApplyTick(nil, next.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(res.Reset) != 0 {
		t.Errorf("second tick Reset = %+v, want empty", res.Reset)
	}
	if got := countEvents(t, s, EventQuotaReset); got != 1 {
		t.Errorf("quota_reset events after repeat = %d, want still 1", got)
	}
	if q1, _, _ = s.GetQuota("c1"); !q1.PeriodStart.Equal(next) {
		t.Errorf("period_start after repeat = %v, want unchanged %v", q1.PeriodStart, next)
	}
}

// TestRetentionSettings — §10 «политика очистки настраивается»: валидная
// настройка применяется, невалидная игнорируется (дефолт остаётся).
func TestRetentionSettings(t *testing.T) {
	s := newTestStore(t)
	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

	// Невалидное значение (ниже минимума) → дефолт 720 ч: запись 48 ч назад жива.
	if err := s.PutSetting(KeyEventsRetentionHours, "0"); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendEvent(Event{Type: EventClientCreated, Severity: SeverityInfo}, base.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendEvent(Event{Type: EventClientDeleted, Severity: SeverityInfo}, base); err != nil {
		t.Fatal(err)
	}
	if got := countEvents(t, s, EventClientCreated); got != 1 {
		t.Fatalf("invalid retention applied: old event pruned (got %d), want default keep", got)
	}

	// Валидное значение (1 ч) → та же старая запись уходит первым append.
	if err := s.PutSetting(KeyEventsRetentionHours, "1"); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendEvent(Event{Type: EventClientUpdated, Severity: SeverityInfo},
		base.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := countEvents(t, s, EventClientCreated); got != 0 {
		t.Errorf("old event after 1h retention = %d, want pruned", got)
	}
	if got := countEvents(t, s, EventClientUpdated); got != 1 {
		t.Errorf("fresh event = %d, want 1", got)
	}
}

// TestMetricsRetentionSetting — та же политика для истории мониторинга.
func TestMetricsRetentionSetting(t *testing.T) {
	s := newTestStore(t)
	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	if err := s.PutSetting(KeyMetricsRetentionHours, "1"); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendMetric(Metric{Ts: base.Add(-48 * time.Hour), RxBps: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendMetric(Metric{Ts: base, RxBps: 2}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListMetrics(base.Add(-72 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].RxBps != 2 {
		t.Fatalf("metrics = %+v, want only the fresh point (retention 1h)", got)
	}
}

// TestListLimits — ожидаемый источник tc-цепочки: все записи, ClientID из
// ключа, ClassID сохраняется (стабильность minor между рестартами).
func TestListLimits(t *testing.T) {
	s := newTestStore(t)
	_ = s.CreateClient(validClient("c1", "10.8.1.2", "PUB1"), testNow)
	_ = s.PutLimits(Limits{ClientID: "c1", DownMbps: 5, UpMbps: 3, Enabled: true, ClassID: 0x20})
	out, err := s.ListLimits()
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].ClientID != "c1" || out[0].ClassID != 0x20 ||
		out[0].DownMbps != 5 || out[0].UpMbps != 3 {
		t.Fatalf("ListLimits = %+v", out)
	}
}
