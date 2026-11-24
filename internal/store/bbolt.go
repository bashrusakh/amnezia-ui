package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.etcd.io/bbolt"
)

const (
	dirPerm  os.FileMode = 0700
	filePerm os.FileMode = 0600

	// openTimeout — fail-fast при залоченной базе (второй писатель — ошибка
	// конфигурации, а не повод висеть в молчании).
	openTimeout = 2 * time.Second
)

// Ретеншены и порог предупреждения quota — значения по умолчанию; при
// переопределении из настроек панели (settings) читаются вызывающим.
var (
	EventRetention   = 30 * 24 * time.Hour
	MaxEvents        = 5000
	MetricsRetention = 24 * time.Hour
	MaxMetrics       = 50000
	// QuotaWarnPercent — доля limit_bytes, с которой включается warned.
	QuotaWarnPercent uint64 = 80
)

// PanelVersion записывается в meta.panel_version; переопределяется сборкой:
// -ldflags "-X amnezia-ui/internal/store.PanelVersion=...".
var PanelVersion = "0.2.0"

// allBuckets — полный набор bucket'ов схемы (создаются при миграции 1).
var allBuckets = []string{
	BucketMeta, BucketAdmin, BucketBootstrap,
	BucketClients, BucketIPAlloc, BucketQuota, BucketLimits, BucketCounters,
	BucketEvents, BucketMetrics, BucketSettings,
}

// BoltStore — bbolt-реализация Store.
type BoltStore struct {
	db   *bbolt.DB
	path string
}

var _ Store = (*BoltStore)(nil)

// Open открывает (при необходимости создавая) базу по path, нормализует права
// (каталог 0700, файл 0600), применяет миграции вперёд и синхронизирует
// meta.panel_version. Несовместимая даунгрейд-схема — ErrSchemaTooNew.
func Open(path string) (*BoltStore, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return nil, fmt.Errorf("store: mkdir %s: %w", dir, err)
	}
	// Явный chmod: MkdirAll не меняет прав у уже существующего каталога.
	if err := os.Chmod(dir, dirPerm); err != nil {
		return nil, fmt.Errorf("store: chmod %s: %w", dir, err)
	}

	db, err := bbolt.Open(path, filePerm, &bbolt.Options{Timeout: openTimeout})
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	s := &BoltStore{db: db, path: path}
	if err := s.finishOpen(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *BoltStore) finishOpen() error {
	// Права файла: bbolt выдаёт mode только при создании; существующий файл с
	// чужими правами нормализуем.
	if err := os.Chmod(s.path, filePerm); err != nil {
		return fmt.Errorf("store: chmod %s: %w", s.path, err)
	}
	if err := runMigrations(s.db, migrations(), time.Now()); err != nil {
		return err
	}
	return syncPanelVersion(s.db, PanelVersion)
}

func (s *BoltStore) Close() error { return s.db.Close() }

// view — read-транзакция с типизацией сбоя чтения (environment-класс Этапа 6,
// err.store_read). Ошибка колбэка сохраняется в цепочке (двойной %w), поэтому
// существующие сентинелы домена продолжают находиться через errors.Is.
func (s *BoltStore) view(fn func(*bbolt.Tx) error) error {
	if err := s.db.View(fn); err != nil {
		return fmt.Errorf("%w: %w", ErrRead, err)
	}
	return nil
}

func syncPanelVersion(db *bbolt.DB, version string) error {
	var stored string
	if err := db.View(func(tx *bbolt.Tx) error {
		if b := tx.Bucket([]byte(BucketMeta)); b != nil {
			stored = string(b.Get([]byte(metaPanelVersion)))
		}
		return nil
	}); err != nil {
		return fmt.Errorf("store: read meta: %w", err)
	}
	if stored == version {
		return nil
	}
	return db.Update(func(tx *bbolt.Tx) error {
		return tx.Bucket([]byte(BucketMeta)).Put([]byte(metaPanelVersion), []byte(version))
	})
}

func (s *BoltStore) Meta() (Meta, error) {
	var m Meta
	err := s.view(func(tx *bbolt.Tx) error {
		var err error
		m, err = readMeta(tx)
		return err
	})
	return m, err
}

// readMeta — разбор bucket meta В УЖЕ открытой транзакции. Meta() и
// Snapshot читают метаданные одним кодом, но в своей tx: снапшот не открывает
// вторую транзакцию — весь снимок берётся одной (Store.Snapshot).
func readMeta(tx *bbolt.Tx) (Meta, error) {
	var m Meta
	b := tx.Bucket([]byte(BucketMeta))
	if b == nil {
		return m, errors.New("store: meta bucket missing")
	}
	if raw := b.Get([]byte(metaSchemaVersion)); raw != nil {
		v, err := strconv.ParseUint(string(raw), 10, 64)
		if err != nil {
			return m, fmt.Errorf("store: meta schema_version %q: %w", raw, err)
		}
		m.SchemaVersion = v
	}
	if raw := b.Get([]byte(metaCreatedAt)); raw != nil {
		t, err := time.Parse(time.RFC3339Nano, string(raw))
		if err != nil {
			return m, fmt.Errorf("store: meta created_at %q: %w", raw, err)
		}
		m.CreatedAt = t
	}
	if raw := b.Get([]byte(metaPanelVersion)); raw != nil {
		m.PanelVersion = string(raw)
	}
	return m, nil
}

// ---------- bootstrap / admin (A1) ----------

func getCurrentBootstrap(tx *bbolt.Tx) (BootstrapToken, bool, error) {
	var tok BootstrapToken
	ok, err := getJSON(tx.Bucket([]byte(BucketBootstrap)), []byte(KeyBootstrapCurrent), &tok)
	return tok, ok, err
}

func (s *BoltStore) PutBootstrapToken(tokenSHA256 string, now time.Time) error {
	raw, err := hex.DecodeString(tokenSHA256)
	if err != nil || len(raw) != sha256.Size {
		return fmt.Errorf("%w: token must be hex-encoded SHA-256", ErrInvalidArgument)
	}
	return s.db.Update(func(tx *bbolt.Tx) error {
		tok, found, err := getCurrentBootstrap(tx)
		if err != nil {
			return err
		}
		if found && tok.UsedAt != nil {
			return ErrBootstrapUsed
		}
		next := BootstrapToken{
			TokenSHA256: strings.ToLower(tokenSHA256),
			CreatedAt:   now,
		}
		return putJSON(tx.Bucket([]byte(BucketBootstrap)), []byte(KeyBootstrapCurrent), next)
	})
}

func (s *BoltStore) GetBootstrapToken() (BootstrapToken, bool, error) {
	var tok BootstrapToken
	var ok bool
	err := s.view(func(tx *bbolt.Tx) error {
		var err error
		tok, ok, err = getCurrentBootstrap(tx)
		return err
	})
	return tok, ok, err
}

func (s *BoltStore) CompleteBootstrap(username, passwordHash string, now time.Time) error {
	if username == "" || passwordHash == "" {
		return fmt.Errorf("%w: username and password hash required", ErrInvalidArgument)
	}
	// A1: всё ниже — одна транзакция; параллельные вызовы сериализуются
	// single-writer-блокировкой bbolt, поэтому ровно один победит.
	return s.db.Update(func(tx *bbolt.Tx) error {
		tok, found, err := getCurrentBootstrap(tx)
		if err != nil {
			return err
		}
		if !found {
			return ErrBootstrapMissing
		}
		if tok.UsedAt != nil {
			return ErrBootstrapUsed
		}
		ab := tx.Bucket([]byte(BucketAdmin))
		if ab.Get([]byte(KeyAdminPrimary)) != nil {
			return ErrAdminExists
		}
		admin := Admin{
			Username:          username,
			PasswordHash:      passwordHash,
			CreatedAt:         now,
			PasswordUpdatedAt: now,
		}
		if err := putJSON(ab, []byte(KeyAdminPrimary), admin); err != nil {
			return err
		}
		used := now
		tok.UsedAt = &used
		if err := putJSON(tx.Bucket([]byte(BucketBootstrap)), []byte(KeyBootstrapCurrent), tok); err != nil {
			return err
		}
		return putEvent(tx, Event{
			Type:     EventBootstrapCompleted,
			Severity: SeverityInfo,
			Detail:   fmt.Sprintf("%q", username),
		}, now)
	})
}

func (s *BoltStore) GetAdmin() (Admin, bool, error) {
	var a Admin
	var ok bool
	err := s.view(func(tx *bbolt.Tx) error {
		var err error
		ok, err = getJSON(tx.Bucket([]byte(BucketAdmin)), []byte(KeyAdminPrimary), &a)
		return err
	})
	return a, ok, err
}

func (s *BoltStore) UpdateAdminPassword(username, passwordHash string, now time.Time) error {
	if username == "" || passwordHash == "" {
		return fmt.Errorf("%w: username and password hash required", ErrInvalidArgument)
	}
	return s.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(BucketAdmin))
		var a Admin
		ok, err := getJSON(b, []byte(KeyAdminPrimary), &a)
		if err != nil {
			return err
		}
		if !ok {
			return ErrAdminMissing
		}
		a.Username = username
		a.PasswordHash = passwordHash
		a.PasswordUpdatedAt = now
		return putJSON(b, []byte(KeyAdminPrimary), a)
	})
}

// ---------- clients (A2) ----------

func validQuotaPeriod(p string) bool {
	switch p {
	case QuotaPeriodDaily, QuotaPeriodMonthly, QuotaPeriodNone:
		return true
	}
	return false
}

func (s *BoltStore) CreateClient(c Client, now time.Time) error {
	if c.ID == "" || c.VPNIP == "" || c.PublicKey == "" {
		return fmt.Errorf("%w: id, vpn_ip and public_key required", ErrInvalidArgument)
	}
	// A2: проверки → clients + ip_alloc + событие в одной транзакции; при
	// конфликте никакие записи не остаются.
	return s.db.Update(func(tx *bbolt.Tx) error {
		cb := tx.Bucket([]byte(BucketClients))
		ib := tx.Bucket([]byte(BucketIPAlloc))
		if cb.Get([]byte(c.ID)) != nil {
			return ErrClientExists
		}
		if ib.Get([]byte(c.VPNIP)) != nil {
			return ErrIPInUse
		}
		dup, err := publicKeyExists(cb, c.PublicKey)
		if err != nil {
			return err
		}
		if dup {
			return ErrPublicKeyInUse
		}
		c.CreatedAt = now
		c.UpdatedAt = now
		if err := putJSON(cb, []byte(c.ID), c); err != nil {
			return err
		}
		if err := ib.Put([]byte(c.VPNIP), []byte(c.ID)); err != nil {
			return err
		}
		return putEvent(tx, Event{
			Type:     EventClientCreated,
			Severity: SeverityInfo,
			ClientID: c.ID,
			Detail:   fmt.Sprintf("%q (%s)", c.Name, c.VPNIP),
		}, now)
	})
}

func publicKeyExists(b *bbolt.Bucket, pub string) (bool, error) {
	found := false
	err := b.ForEach(func(_, v []byte) error {
		if found {
			return nil
		}
		var c Client
		if err := json.Unmarshal(v, &c); err != nil {
			return fmt.Errorf("store: decode client: %w", err)
		}
		if c.PublicKey == pub {
			found = true
		}
		return nil
	})
	return found, err
}

func (s *BoltStore) GetClient(id string) (Client, bool, error) {
	var c Client
	var ok bool
	err := s.view(func(tx *bbolt.Tx) error {
		var err error
		ok, err = getJSON(tx.Bucket([]byte(BucketClients)), []byte(id), &c)
		return err
	})
	return c, ok, err
}

func (s *BoltStore) ListClients() ([]Client, error) {
	var out []Client
	err := s.view(func(tx *bbolt.Tx) error {
		return tx.Bucket([]byte(BucketClients)).ForEach(func(k, v []byte) error {
			var c Client
			if err := json.Unmarshal(v, &c); err != nil {
				return fmt.Errorf("store: decode client %q: %w", k, err)
			}
			out = append(out, c)
			return nil
		})
	})
	return out, err
}

func (s *BoltStore) UpdateClient(id string, mut func(*Client) error, now time.Time, events ...Event) error {
	if mut == nil {
		return fmt.Errorf("%w: mut required", ErrInvalidArgument)
	}
	return s.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(BucketClients))
		var c Client
		ok, err := getJSON(b, []byte(id), &c)
		if err != nil {
			return err
		}
		if !ok {
			return ErrClientNotFound
		}
		before := c
		if err := mut(&c); err != nil {
			return err
		}
		// Связка с ip_alloc и peer в AWG опирается на эти поля — менять их
		// через этот метод нельзя (десинхронизация вне tx).
		if c.ID != before.ID {
			return fmt.Errorf("%w: id", ErrImmutableField)
		}
		if c.VPNIP != before.VPNIP {
			return fmt.Errorf("%w: vpn_ip", ErrImmutableField)
		}
		if c.PublicKey != before.PublicKey {
			return fmt.Errorf("%w: public_key", ErrImmutableField)
		}
		c.UpdatedAt = now
		if err := putJSON(b, []byte(id), c); err != nil {
			return err
		}
		// A5: события обновления — та же транзакция, что и запись клиента.
		for _, ev := range events {
			ev.ClientID = id
			if err := putEvent(tx, ev, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *BoltStore) DeleteClient(id string, now time.Time) error {
	return s.db.Update(func(tx *bbolt.Tx) error {
		cb := tx.Bucket([]byte(BucketClients))
		var c Client
		ok, err := getJSON(cb, []byte(id), &c)
		if err != nil {
			return err
		}
		if !ok {
			return ErrClientNotFound
		}
		if err := cb.Delete([]byte(id)); err != nil {
			return err
		}
		ib := tx.Bucket([]byte(BucketIPAlloc))
		if bytes.Equal(ib.Get([]byte(c.VPNIP)), []byte(id)) {
			if err := ib.Delete([]byte(c.VPNIP)); err != nil {
				return err
			}
		}
		for _, name := range []string{BucketQuota, BucketLimits, BucketCounters} {
			if err := tx.Bucket([]byte(name)).Delete([]byte(id)); err != nil {
				return err
			}
		}
		return putEvent(tx, Event{
			Type:     EventClientDeleted,
			Severity: SeverityInfo,
			ClientID: id,
			Detail:   fmt.Sprintf("%q (%s)", c.Name, c.VPNIP),
		}, now)
	})
}

// ---------- quota / limits / counters (A3+A4) ----------

func (s *BoltStore) GetQuota(clientID string) (Quota, bool, error) {
	var q Quota
	var ok bool
	err := s.view(func(tx *bbolt.Tx) error {
		var err error
		ok, err = getJSON(tx.Bucket([]byte(BucketQuota)), []byte(clientID), &q)
		if ok {
			q.ClientID = clientID
		}
		return err
	})
	return q, ok, err
}

func (s *BoltStore) PutQuota(q Quota) error {
	if q.ClientID == "" {
		return fmt.Errorf("%w: client id required", ErrInvalidArgument)
	}
	if !validQuotaPeriod(q.Period) {
		return fmt.Errorf("%w: quota period %q", ErrInvalidArgument, q.Period)
	}
	return s.db.Update(func(tx *bbolt.Tx) error {
		return putJSON(tx.Bucket([]byte(BucketQuota)), []byte(q.ClientID), q)
	})
}

// UpdateQuota — read-modify-write квоты ОДНОЙ транзакции (F4): чтение, mut и
// запись выполняются внутри одной Update, поэтому параллельный ApplyTick не
// может вклиниться между чтением и записью и потерять дельту/флаги. mut
// возвращает write=false — no-op без изменения записи; валидация — как в
// PutQuota, но только при фактической записи.
func (s *BoltStore) UpdateQuota(clientID string, mut func(q *Quota, existed bool) (bool, error)) error {
	if clientID == "" {
		return fmt.Errorf("%w: client id required", ErrInvalidArgument)
	}
	return s.db.Update(func(tx *bbolt.Tx) error {
		// S6-2: клиент существует? — до записи, в ТОЙ ЖЕ tx: параллельное
		// удаление клиента между GetClient вызывающего и коммитом не
		// оставляет сироту quota (проверка выполняется и при write=false —
		// read-modify-write по удалённому клиенту тоже отказ).
		if tx.Bucket([]byte(BucketClients)).Get([]byte(clientID)) == nil {
			return ErrClientNotFound
		}
		b := tx.Bucket([]byte(BucketQuota))
		var q Quota
		existed, err := getJSON(b, []byte(clientID), &q)
		if err != nil {
			return err
		}
		q.ClientID = clientID
		write, err := mut(&q, existed)
		if err != nil || !write {
			return err
		}
		if !validQuotaPeriod(q.Period) {
			return fmt.Errorf("%w: quota period %q", ErrInvalidArgument, q.Period)
		}
		return putJSON(b, []byte(clientID), q)
	})
}

func (s *BoltStore) GetLimits(clientID string) (Limits, bool, error) {
	var l Limits
	var ok bool
	err := s.view(func(tx *bbolt.Tx) error {
		var err error
		ok, err = getJSON(tx.Bucket([]byte(BucketLimits)), []byte(clientID), &l)
		if ok {
			l.ClientID = clientID
		}
		return err
	})
	return l, ok, err
}

func (s *BoltStore) PutLimits(l Limits) error {
	if l.ClientID == "" {
		return fmt.Errorf("%w: client id required", ErrInvalidArgument)
	}
	if l.DownMbps < 0 || l.UpMbps < 0 {
		return fmt.Errorf("%w: negative rate", ErrInvalidArgument)
	}
	return s.db.Update(func(tx *bbolt.Tx) error {
		// S6-2: проверка клиента В этой же tx — параллельное DeleteClient между
		// чтением и записью не оставляет сироту limits (валидация снапшота
		// отвергает её навсегда).
		if tx.Bucket([]byte(BucketClients)).Get([]byte(l.ClientID)) == nil {
			return ErrClientNotFound
		}
		return putJSON(tx.Bucket([]byte(BucketLimits)), []byte(l.ClientID), l)
	})
}

func (s *BoltStore) GetCounters(clientID string) (Counters, bool, error) {
	var c Counters
	var ok bool
	err := s.view(func(tx *bbolt.Tx) error {
		var err error
		ok, err = getJSON(tx.Bucket([]byte(BucketCounters)), []byte(clientID), &c)
		if ok {
			c.ClientID = clientID
		}
		return err
	})
	return c, ok, err
}

func (s *BoltStore) ListLimits() ([]Limits, error) {
	var out []Limits
	err := s.view(func(tx *bbolt.Tx) error {
		return tx.Bucket([]byte(BucketLimits)).ForEach(func(k, v []byte) error {
			var l Limits
			if err := json.Unmarshal(v, &l); err != nil {
				return fmt.Errorf("store: decode limits %q: %w", k, err)
			}
			l.ClientID = string(k)
			out = append(out, l)
			return nil
		})
	})
	return out, err
}

// ApplyTick — A3 (батч счётчиков) и A4 (порог quota) в одной транзакции.
// Ротация периода (§6.2/§6.4) при этом оценивается по ВСЕМ записям quota, а не
// только по попавшим в updates: сброс по окончании периода безусловный по
// времени — отсутствие peer/счётчиков его не отменяет (дельты начисляются
// только по факту опроса).
func (s *BoltStore) ApplyTick(updates []CounterUpdate, now time.Time) (TickResult, error) {
	var res TickResult
	err := s.db.Update(func(tx *bbolt.Tx) error {
		res = TickResult{}
		cb := tx.Bucket([]byte(BucketCounters))
		qb := tx.Bucket([]byte(BucketQuota))
		cbb := tx.Bucket([]byte(BucketClients))
		// Ротация — до начисления дельт: сброс относится к прошедшему
		// периоду, дельта тика — к новому.
		if err := rollQuotaPeriods(tx, qb, now, &res); err != nil {
			return err
		}
		for _, u := range updates {
			if u.ClientID == "" {
				return fmt.Errorf("%w: empty client id in tick batch", ErrInvalidArgument)
			}
			// S6-2: дельты только для живых. Клиент мог быть удалён между
			// построением батча (buildUpdates) и коммитом: его счётчики уже
			// удалены DeleteClient, запись воскресила бы сироту counters,
			// которую строгая валидация снапшота отвергает навсегда. Пропуск —
			// осознанное следствие (батч остаётся атомарным, ветки warn/exceed/
			// ротация для живых не меняются).
			if cbb.Get([]byte(u.ClientID)) == nil {
				continue
			}
			if err := putJSON(cb, []byte(u.ClientID), Counters{
				ClientID:  u.ClientID,
				RXBytes:   u.RXBytes,
				TXBytes:   u.TXBytes,
				UpdatedAt: now,
			}); err != nil {
				return err
			}
			raw := qb.Get([]byte(u.ClientID))
			if raw == nil {
				continue // quota не настроен — только счётчики
			}
			var q Quota
			if err := json.Unmarshal(raw, &q); err != nil {
				return fmt.Errorf("store: decode quota %q: %w", u.ClientID, err)
			}

			q.UsedRX += u.RXDelta
			q.UsedTX += u.TXDelta
			total := q.Used()

			switch {
			case q.LimitBytes > 0 && !q.Restored && total >= q.LimitBytes:
				// Состояние, а не переход (решение владельца, F1): пока
				// used ≥ limit и ручное восстановление не подавило блокировку,
				// клиент числится блокируемым КАЖДЫЙ тик — вызывающий
				// повторяет фактическое отключение, пока оно не пройдёт
				// (retry после сбоя SetEnabled). Флаг и событие — только
				// переходом: не более одного quota_exceeded за период
				// (0 при прыжке через лимит).
				if !q.AutoDisabled {
					q.AutoDisabled = true
					// Порог предупреждения уже превышен: гасим флаг, чтобы warn
					// не сработал позже для уже отключённого клиента.
					q.Warned = true
					if err := putEvent(tx, Event{
						Type:     EventQuotaExceeded,
						Severity: SeverityError,
						ClientID: u.ClientID,
						Detail:   fmt.Sprintf("%d/%d", total, q.LimitBytes),
					}, now); err != nil {
						return err
					}
				}
				res.AutoDisabled = append(res.AutoDisabled, u.ClientID)
			case q.LimitBytes > 0 && !q.Warned &&
				total >= q.LimitBytes/100*QuotaWarnPercent:
				// Ровно ОДНО предупреждение на период: флаг Warned сбрасывает
				// только ротация периода (§6.2), ручное восстановление — нет.
				q.Warned = true
				res.Warned = append(res.Warned, u.ClientID)
				if err := putEvent(tx, Event{
					Type:     EventQuotaWarned,
					Severity: SeverityWarning,
					ClientID: u.ClientID,
					Detail:   fmt.Sprintf("%d/%d", total, q.LimitBytes),
				}, now); err != nil {
					return err
				}
			}
			if err := putJSON(qb, []byte(u.ClientID), q); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		// tx откатился — частично заполненный результат недостоверен.
		return TickResult{}, err
	}
	return res, nil
}

// rollQuotaPeriods — ротация периодических квот ВСЕХ клиентов внутри
// транзакции ApplyTick: rollQuotaPeriod остаётся единственным владельцем
// временной логики (§6.4), а оценка по всем записям выполняет безусловность
// сброса по окончании периода (§6.2) для клиентов без peer/счётчиков.
// Обход только читает: bbolt запрещает менять bucket во время ForEach, поэтому
// результат пишется после обхода. Событие quota_reset — только при changed
// (пустой период сбрасывается молча, §3.4), как в основном проходе.
func rollQuotaPeriods(tx *bbolt.Tx, qb *bbolt.Bucket, now time.Time, res *TickResult) error {
	type pending struct {
		key   []byte
		q     Quota
		event bool
	}
	var done []pending
	err := qb.ForEach(func(k, v []byte) error {
		var q Quota
		if err := json.Unmarshal(v, &q); err != nil {
			return fmt.Errorf("store: decode quota %q: %w", k, err)
		}
		rolled, changed := rollQuotaPeriod(&q, now)
		if !rolled {
			return nil
		}
		done = append(done, pending{key: append([]byte(nil), k...), q: q, event: changed})
		return nil
	})
	if err != nil {
		return err
	}
	for _, d := range done {
		if d.event {
			res.Reset = append(res.Reset, string(d.key))
			if err := putEvent(tx, Event{
				Type:     EventQuotaReset,
				Severity: SeverityInfo,
				ClientID: string(d.key),
				Detail:   d.q.Period,
			}, now); err != nil {
				return err
			}
		}
		if err := putJSON(qb, d.key, d.q); err != nil {
			return err
		}
	}
	return nil
}

// rollQuotaPeriod — сброс периодической квоты (daily/monthly) по собственной
// временной логике (§6.2/§6.4): границы — календарные сутки/месяц в локали
// now (контейнерный TZ). Сбрасываются used/warned/restored и PeriodStart;
// AutoDisabled СОХРАНЯЕТСЯ — доступ после периода восстанавливается вручную.
// none — без сброса. Возвращает (период перешёл границу, состояние изменилось):
// событие quota_reset пишется только при changed (used≠0 или флаги), чтобы
// пустой период не засорял журнал (§3.4).
func rollQuotaPeriod(q *Quota, now time.Time) (rolled, changed bool) {
	var cur, start time.Time
	switch q.Period {
	case QuotaPeriodDaily:
		cur, start = startOfDay(now), startOfDay(q.PeriodStart)
	case QuotaPeriodMonthly:
		cur, start = startOfMonth(now), startOfMonth(q.PeriodStart)
	default:
		return false, false
	}
	if !cur.After(start) {
		return false, false
	}
	changed = q.UsedRX > 0 || q.UsedTX > 0 || q.Warned || q.Restored
	q.UsedRX, q.UsedTX = 0, 0
	q.Warned, q.Restored = false, false
	q.PeriodStart = now
	return true, changed
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func startOfMonth(t time.Time) time.Time {
	y, m, _ := t.Date()
	return time.Date(y, m, 1, 0, 0, 0, 0, t.Location())
}

// ---------- events / metrics (A5) ----------

func (s *BoltStore) AppendEvent(ev Event, now time.Time) error {
	return s.db.Update(func(tx *bbolt.Tx) error {
		return putEvent(tx, ev, now)
	})
}

// putEvent — append + prune (A5): одна транзакция у вызывающего. Политика
// очистки (срок/объём, §10) читается из settings в ТОЙ ЖЕ транзакции, поэтому
// применяется атомарно с append; невалидное значение настройки → дефолт.
func putEvent(tx *bbolt.Tx, ev Event, now time.Time) error {
	b := tx.Bucket([]byte(BucketEvents))
	if b == nil {
		return errors.New("store: events bucket missing")
	}
	if ev.Type == "" {
		return fmt.Errorf("%w: event type required", ErrInvalidArgument)
	}
	switch ev.Severity {
	case SeverityInfo, SeverityWarning, SeverityError:
	default:
		return fmt.Errorf("%w: severity %q", ErrInvalidArgument, ev.Severity)
	}
	ev.Ts = now
	if err := putJSON(b, nextEventKey(b, now), ev); err != nil {
		return err
	}
	retention, max := eventPolicy(tx)
	return pruneByAgeAndCount(b, now.Add(-retention).UnixNano(), max)
}

// eventPolicy — срок и предельный объём журнала: настройки settings либо
// дефолты package-варов (см. комментарий к EventRetention/MaxEvents).
func eventPolicy(tx *bbolt.Tx) (time.Duration, int) {
	hours := intSetting(tx, KeyEventsRetentionHours,
		int(EventRetention/time.Hour), 1, 8760)
	max := intSetting(tx, KeyEventsMaxItems, MaxEvents, 100, 200000)
	return time.Duration(hours) * time.Hour, max
}

// metricsPolicy — то же для истории мониторинга (bucket metrics).
func metricsPolicy(tx *bbolt.Tx) (time.Duration, int) {
	hours := intSetting(tx, KeyMetricsRetentionHours,
		int(MetricsRetention/time.Hour), 1, 2160)
	max := intSetting(tx, KeyMetricsMaxPoints, MaxMetrics, 60, 500000)
	return time.Duration(hours) * time.Hour, max
}

// intSetting — целая настройка из settings в текущей транзакции; отсутствие,
// битый формат или выход за [min,max] → fallback (политика очистки не ломается
// из-за одной невалидной строки).
func intSetting(tx *bbolt.Tx, key string, fallback, min, max int) int {
	b := tx.Bucket([]byte(BucketSettings))
	if b == nil {
		return fallback
	}
	raw := b.Get([]byte(key))
	if raw == nil {
		return fallback
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || n < min || n > max {
		return fallback
	}
	return n
}

// nextEventKey — ts_be64 + be32 seq: уникален при одном и том же UnixNano и
// сохраняет хронологический порядок bucket'а.
func nextEventKey(b *bbolt.Bucket, ts time.Time) []byte {
	k := make([]byte, 12)
	binary.BigEndian.PutUint64(k, uint64(ts.UnixNano()))
	var seq uint32
	c := b.Cursor()
	for kk, _ := c.Seek(k[:8]); kk != nil; kk, _ = c.Next() {
		if len(kk) < 8 || !bytes.Equal(kk[:8], k[:8]) {
			break
		}
		if len(kk) == 12 {
			seq = binary.BigEndian.Uint32(kk[8:]) + 1
		}
	}
	binary.BigEndian.PutUint32(k[8:], seq)
	return k
}

// pruneByAgeAndCount удаляет записи старше cutoff и вытесняет старейшие при
// превышении max. Ключ первых 8 байт — be64 времени, поэтому общий для
// events и metrics. Удаление — вторым проходом по заранее собранному списку
// ключей (корректность важнее одного прохода).
func pruneByAgeAndCount(b *bbolt.Bucket, cutoffNano int64, max int) error {
	var doomed [][]byte
	count := 0
	c := b.Cursor()
	for k, _ := c.First(); k != nil; k, _ = c.Next() {
		if len(k) < 8 {
			return fmt.Errorf("store: corrupt bucket key (len %d)", len(k))
		}
		count++
		if int64(binary.BigEndian.Uint64(k[:8])) < cutoffNano {
			doomed = append(doomed, append([]byte(nil), k...))
		}
	}
	for _, k := range doomed {
		if err := b.Delete(k); err != nil {
			return err
		}
		count--
	}
	for count > max {
		k, _ := b.Cursor().First()
		if k == nil {
			break
		}
		if err := b.Delete(k); err != nil {
			return err
		}
		count--
	}
	return nil
}

func (s *BoltStore) ListEvents(limit int) ([]Event, error) {
	var out []Event
	err := s.view(func(tx *bbolt.Tx) error {
		c := tx.Bucket([]byte(BucketEvents)).Cursor()
		for k, v := c.Last(); k != nil; k, v = c.Prev() {
			var ev Event
			if err := json.Unmarshal(v, &ev); err != nil {
				return fmt.Errorf("store: decode event: %w", err)
			}
			out = append(out, ev)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
		return nil
	})
	return out, err
}

func (s *BoltStore) AppendMetric(m Metric) error {
	if m.Ts.IsZero() {
		return fmt.Errorf("%w: metric ts required", ErrInvalidArgument)
	}
	return s.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(BucketMetrics))
		if err := putJSON(b, metricKey(m.Ts), m); err != nil {
			return err
		}
		retention, max := metricsPolicy(tx)
		return pruneByAgeAndCount(b, m.Ts.Add(-retention).UnixNano(), max)
	})
}

func metricKey(ts time.Time) []byte {
	k := make([]byte, 8)
	binary.BigEndian.PutUint64(k, uint64(ts.UnixNano()))
	return k
}

func (s *BoltStore) ListMetrics(since time.Time) ([]Metric, error) {
	var out []Metric
	err := s.view(func(tx *bbolt.Tx) error {
		c := tx.Bucket([]byte(BucketMetrics)).Cursor()
		for k, v := c.Seek(metricKey(since)); k != nil; k, v = c.Next() {
			var m Metric
			if err := json.Unmarshal(v, &m); err != nil {
				return fmt.Errorf("store: decode metric: %w", err)
			}
			out = append(out, m)
		}
		return nil
	})
	return out, err
}

// ---------- settings / низкоуровневые помощники ----------

func (s *BoltStore) GetSetting(key string) (string, bool, error) {
	if key == "" {
		return "", false, fmt.Errorf("%w: setting key required", ErrInvalidArgument)
	}
	var v string
	var ok bool
	err := s.view(func(tx *bbolt.Tx) error {
		raw := tx.Bucket([]byte(BucketSettings)).Get([]byte(key))
		if raw == nil {
			return nil
		}
		v, ok = string(raw), true
		return nil
	})
	return v, ok, err
}

func (s *BoltStore) PutSetting(key, value string) error {
	if key == "" {
		return fmt.Errorf("%w: setting key required", ErrInvalidArgument)
	}
	return s.db.Update(func(tx *bbolt.Tx) error {
		return tx.Bucket([]byte(BucketSettings)).Put([]byte(key), []byte(value))
	})
}

// PutSettings — батч в одной транзакции (A7): ошибка любого Put отменяет tx
// целиком, уже записанные ключи откатывает bbolt. Порядок ключей лексикографический.
func (s *BoltStore) PutSettings(writes map[string]string) error {
	if len(writes) == 0 {
		return nil
	}
	keys := make([]string, 0, len(writes))
	for k := range writes {
		if k == "" {
			return fmt.Errorf("%w: setting key required", ErrInvalidArgument)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return s.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(BucketSettings))
		for _, k := range keys {
			if err := b.Put([]byte(k), []byte(writes[k])); err != nil {
				return err
			}
		}
		return nil
	})
}

func putJSON(b *bbolt.Bucket, key []byte, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("store: encode %q: %w", key, err)
	}
	return b.Put(key, raw)
}

func getJSON(b *bbolt.Bucket, key []byte, v any) (bool, error) {
	if b == nil {
		return false, errors.New("store: bucket missing")
	}
	raw := b.Get(key)
	if raw == nil {
		return false, nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return false, fmt.Errorf("store: decode %q: %w", key, err)
	}
	return true, nil
}
