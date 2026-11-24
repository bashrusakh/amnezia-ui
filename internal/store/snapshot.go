package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"amnezia-ui/internal/tc"
	"go.etcd.io/bbolt"
)

// Snapshot — горячая копия данных панели для резервной копии (ТЗ §11).
//
// Чтение выполняется ОДНОЙ read-транзакцией (Store.Snapshot): состояние всех
// bucket'ов согласовано, частичных данных между ними не бывает. Транзакция
// закрывается до возврата — вызывающий (backup) работает с готовым значением
// и не держит tx через файловые операции (инвариант A7).
//
// Состав фиксирует решение по §11. Сознательно НЕ включается:
//
//   - bootstrap — активный bootstrap-токен в backup не попадает (принятое
//     решение; сам токен в store и так хранится только хешем SHA-256);
//   - metrics — история скорости восстановлению не требуется по §11:
//     §11 перечисляет конфигурацию, клиентов, настройки, метаданные, лимиты,
//     quota, счётчики, журнал и администратора — не историю мониторинга.
//
// JSON-представление — контракт архива backup format_version 1: quota,
// limits и counters лежат в объектах с ключом client_id, потому что поле
// ClientID помечено json:"-" и само по себе в JSON не попадает.
type Snapshot struct {
	Meta     Meta                `json:"meta"`
	Admin    *Admin              `json:"admin,omitempty"`
	Clients  []Client            `json:"clients"`
	IPAlloc  map[string]string   `json:"ip_alloc"` // vpn_ip → client_id
	Quota    map[string]Quota    `json:"quota"`    // client_id → запись
	Limits   map[string]Limits   `json:"limits"`   // client_id → запись
	Counters map[string]Counters `json:"counters"` // client_id → запись
	Events   []Event             `json:"events"`
	Settings map[string]string   `json:"settings"`
}

// Snapshot — см. интерфейс Store: одна read-транзакция, сбой чтения в
// цепочке ErrRead (view). При ошибке возвращается пустой снимок, чтобы
// частичные данные не ушли вызывающему.
func (s *BoltStore) Snapshot() (Snapshot, error) {
	snap := Snapshot{
		Clients:  []Client{},
		IPAlloc:  map[string]string{},
		Quota:    map[string]Quota{},
		Limits:   map[string]Limits{},
		Counters: map[string]Counters{},
		Events:   []Event{},
		Settings: map[string]string{},
	}
	err := s.view(func(tx *bbolt.Tx) error {
		m, err := readMeta(tx)
		if err != nil {
			return err
		}
		snap.Meta = m

		// admin (key "primary") — запись может отсутствовать до bootstrap.
		if b := tx.Bucket([]byte(BucketAdmin)); b != nil {
			var a Admin
			found, err := getJSON(b, []byte(KeyAdminPrimary), &a)
			if err != nil {
				return err
			}
			if found {
				snap.Admin = &a
			}
		}

		if err := forEachJSON(tx, BucketClients, func(k string, raw []byte) error {
			var c Client
			if err := json.Unmarshal(raw, &c); err != nil {
				return snapshotDecodeErr(BucketClients, k, err)
			}
			snap.Clients = append(snap.Clients, c)
			return nil
		}); err != nil {
			return err
		}

		// ip_alloc: vpn_ip → client_id (сырые значения, без JSON).
		if err := forEachJSON(tx, BucketIPAlloc, func(k string, v []byte) error {
			snap.IPAlloc[k] = string(v)
			return nil
		}); err != nil {
			return err
		}

		if err := forEachJSON(tx, BucketQuota, func(k string, raw []byte) error {
			var q Quota
			if err := json.Unmarshal(raw, &q); err != nil {
				return snapshotDecodeErr(BucketQuota, k, err)
			}
			q.ClientID = k // json:"-" — id восстанавливается из ключа bucket'а
			snap.Quota[k] = q
			return nil
		}); err != nil {
			return err
		}

		if err := forEachJSON(tx, BucketLimits, func(k string, raw []byte) error {
			var l Limits
			if err := json.Unmarshal(raw, &l); err != nil {
				return snapshotDecodeErr(BucketLimits, k, err)
			}
			l.ClientID = k
			snap.Limits[k] = l
			return nil
		}); err != nil {
			return err
		}

		if err := forEachJSON(tx, BucketCounters, func(k string, raw []byte) error {
			var c Counters
			if err := json.Unmarshal(raw, &c); err != nil {
				return snapshotDecodeErr(BucketCounters, k, err)
			}
			c.ClientID = k
			snap.Counters[k] = c
			return nil
		}); err != nil {
			return err
		}

		if err := forEachJSON(tx, BucketEvents, func(k string, raw []byte) error {
			var ev Event
			if err := json.Unmarshal(raw, &ev); err != nil {
				return snapshotDecodeErr(BucketEvents, k, err)
			}
			snap.Events = append(snap.Events, ev)
			return nil
		}); err != nil {
			return err
		}

		// settings: key → value (сырые строки).
		return forEachJSON(tx, BucketSettings, func(k string, v []byte) error {
			snap.Settings[k] = string(v)
			return nil
		})
	})
	if err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

// ValidateSnapshot — проверка снапшота ДО каких-либо мутаций. Вызывается и из
// backup (Restore) до фазы применения, и из Replace перед tx: отказ валидации
// гарантированно не оставляет изменений.
//
// Требования: не-nil коллекции (null в JSON — признак битого/чужого снапшота;
// пустые []/{} валидны), согласованность ip_alloc ↔ clients не хуже источника:
// CreateClient/DeleteClient пишут clients и ip_alloc одной транзакцией, поэтому
// у источника у каждого клиента есть ровно его ip_alloc-запись (vpn_ip → id) и
// каждая запись указывает на существующего клиента с тем же vpn_ip, — плюс
// доменные инварианты записей quota/limits/counters (сироты, classid, границы
// скорости, period), которые штатные писатели обеспечивают сами (см. ниже).
// Admin может отсутствовать (до bootstrap) — это валидное состояние.
func ValidateSnapshot(snap Snapshot) error {
	if snap.Clients == nil {
		return errors.New("store: replace: nil clients")
	}
	if snap.Events == nil {
		return errors.New("store: replace: nil events")
	}
	if snap.IPAlloc == nil {
		return errors.New("store: replace: nil ip_alloc")
	}
	if snap.Quota == nil {
		return errors.New("store: replace: nil quota")
	}
	if snap.Limits == nil {
		return errors.New("store: replace: nil limits")
	}
	if snap.Counters == nil {
		return errors.New("store: replace: nil counters")
	}
	if snap.Settings == nil {
		return errors.New("store: replace: nil settings")
	}

	vpnOf := make(map[string]string, len(snap.Clients))
	for _, c := range snap.Clients {
		if c.ID == "" {
			return errors.New("store: replace: client with empty id")
		}
		if _, dup := vpnOf[c.ID]; dup {
			return fmt.Errorf("store: replace: duplicate client id %q", c.ID)
		}
		vpnOf[c.ID] = c.VPNIP
	}
	for ip, id := range snap.IPAlloc {
		vpn, ok := vpnOf[id]
		if !ok {
			return fmt.Errorf("store: replace: ip_alloc %q → unknown client %q", ip, id)
		}
		if vpn != ip {
			return fmt.Errorf("store: replace: ip_alloc %q → client %q has vpn_ip %q", ip, id, vpn)
		}
	}
	for id, vpn := range vpnOf {
		if got, ok := snap.IPAlloc[vpn]; !ok || got != id {
			return fmt.Errorf("store: replace: client %q vpn_ip %q missing in ip_alloc", id, vpn)
		}
	}

	// Доменные инварианты штатных путей записи — единственный владелец этих
	// проверок здесь (S6-2): DeleteClient удаляет quota/limits/counters вместе
	// с клиентом, а записи создаются только для существующего клиента, поэтому
	// сироты в законном снапшоте невозможны. used/счётчики — uint64:
	// отрицательное значение не декодируется из JSON payload архива, проверка
	// тип-гарантирована.
	for id := range snap.Quota {
		if _, ok := vpnOf[id]; !ok {
			return fmt.Errorf("store: replace: quota for unknown client %q", id)
		}
	}
	for id := range snap.Limits {
		if _, ok := vpnOf[id]; !ok {
			return fmt.Errorf("store: replace: limits for unknown client %q", id)
		}
	}
	for id := range snap.Counters {
		if _, ok := vpnOf[id]; !ok {
			return fmt.Errorf("store: replace: counters for unknown client %q", id)
		}
	}

	seenClass := make(map[uint32]string, len(snap.Limits))
	for id, l := range snap.Limits {
		if l.DownMbps < 0 || l.DownMbps > MaxRateMbps {
			return fmt.Errorf("store: replace: limits %q down_mbps %d out of 0..%d", id, l.DownMbps, MaxRateMbps)
		}
		if l.UpMbps < 0 || l.UpMbps > MaxRateMbps {
			return fmt.Errorf("store: replace: limits %q up_mbps %d out of 0..%d", id, l.UpMbps, MaxRateMbps)
		}
		if l.ClassID == 0 {
			continue // не назначен — штатное состояние (выдаётся при первом включении лимита)
		}
		// Диапазон — ровно тот, что перебирает assignClassID (tc.MinMinor..
		// tc.MaxMinor): чужой номер вне генератора нестабилен для HTB в ядре.
		if l.ClassID < tc.MinMinor || l.ClassID > tc.MaxMinor {
			return fmt.Errorf("store: replace: limits %q class_id %d out of generator range %d..%d",
				id, l.ClassID, tc.MinMinor, tc.MaxMinor)
		}
		if other, dup := seenClass[l.ClassID]; dup {
			// Дубль minor = коллизия HTB-класса в ядре; генератор выдаёт
			// каждый номер ровно одному клиенту (assignClassID).
			return fmt.Errorf("store: replace: limits %q and %q share class_id %d", other, id, l.ClassID)
		}
		seenClass[l.ClassID] = id
	}

	for id, q := range snap.Quota {
		switch q.Period {
		case QuotaPeriodDaily, QuotaPeriodMonthly, QuotaPeriodNone:
		default:
			return fmt.Errorf("store: replace: quota %q has invalid period %q", id, q.Period)
		}
	}
	return nil
}

// Replace — полная замена состояния снапшотом ОДНОЙ транзакцией (всё или
// ничего): каждый bucket схемы пересоздаётся пустым и заполняется из
// снапшота. Bootstrap и metrics в снапшот не входят (решение §11), поэтому при
// замене очищаются: состояние равно ровно снапшоту, иначе результат был бы «ни
// снапшотом, ни исходной базой»; пустой снапшет означает чистую установку
// пустого состояния (мета пересоздаётся миграцией вперёд).
//
// Отказы до tx: валидация снапшота и слишком новая схема (миграции вперёд
// даунгрейд не выполняют — иначе база стала бы недоступной следующему Open).
//
// События: ключ (ts_be64|seq) воспроизводится nextEventKey в порядке снапшота —
// хронология и уникальность сохраняются; исходные значения seq при пропусках
// (prune) не восстанавливаются — кодировка ключа контрактом не является.
//
// После commit — миграции вперёд отдельными tx (A6, контракт Store): при
// снапшоте актуальной версии no-op; их сбой — честный отказ при уже
// заменённом состоянии, миграции продолжатся со следующего открытия.
func (s *BoltStore) Replace(snap Snapshot) error {
	if err := ValidateSnapshot(snap); err != nil {
		return err
	}
	list := migrations()
	if target := list[len(list)-1].version; snap.Meta.SchemaVersion > target {
		return fmt.Errorf("%w: snapshot schema v%d > build v%d",
			ErrSchemaTooNew, snap.Meta.SchemaVersion, target)
	}

	err := s.db.Update(func(tx *bbolt.Tx) error {
		for _, name := range allBuckets {
			if tx.Bucket([]byte(name)) != nil {
				if err := tx.DeleteBucket([]byte(name)); err != nil {
					return fmt.Errorf("store: replace: drop bucket %s: %w", name, err)
				}
			}
			if _, err := tx.CreateBucket([]byte(name)); err != nil {
				return fmt.Errorf("store: replace: create bucket %s: %w", name, err)
			}
		}

		meta := tx.Bucket([]byte(BucketMeta))
		if snap.Meta.SchemaVersion > 0 {
			if err := meta.Put([]byte(metaSchemaVersion),
				[]byte(strconv.FormatUint(snap.Meta.SchemaVersion, 10))); err != nil {
				return fmt.Errorf("store: replace: meta schema_version: %w", err)
			}
		}
		if !snap.Meta.CreatedAt.IsZero() {
			if err := meta.Put([]byte(metaCreatedAt),
				[]byte(snap.Meta.CreatedAt.Format(time.RFC3339Nano))); err != nil {
				return fmt.Errorf("store: replace: meta created_at: %w", err)
			}
		}
		if snap.Meta.PanelVersion != "" {
			if err := meta.Put([]byte(metaPanelVersion), []byte(snap.Meta.PanelVersion)); err != nil {
				return fmt.Errorf("store: replace: meta panel_version: %w", err)
			}
		}

		if snap.Admin != nil {
			if err := putJSON(tx.Bucket([]byte(BucketAdmin)), []byte(KeyAdminPrimary), *snap.Admin); err != nil {
				return fmt.Errorf("store: replace: admin: %w", err)
			}
		}

		clients := tx.Bucket([]byte(BucketClients))
		for _, c := range snap.Clients {
			if err := putJSON(clients, []byte(c.ID), c); err != nil {
				return fmt.Errorf("store: replace: client %q: %w", c.ID, err)
			}
		}

		ipAlloc := tx.Bucket([]byte(BucketIPAlloc))
		for ip, id := range snap.IPAlloc {
			if err := ipAlloc.Put([]byte(ip), []byte(id)); err != nil {
				return fmt.Errorf("store: replace: ip_alloc %q: %w", ip, err)
			}
		}

		quota := tx.Bucket([]byte(BucketQuota))
		for id, q := range snap.Quota {
			if err := putJSON(quota, []byte(id), q); err != nil {
				return fmt.Errorf("store: replace: quota %q: %w", id, err)
			}
		}

		limits := tx.Bucket([]byte(BucketLimits))
		for id, l := range snap.Limits {
			if err := putJSON(limits, []byte(id), l); err != nil {
				return fmt.Errorf("store: replace: limits %q: %w", id, err)
			}
		}

		counters := tx.Bucket([]byte(BucketCounters))
		for id, c := range snap.Counters {
			if err := putJSON(counters, []byte(id), c); err != nil {
				return fmt.Errorf("store: replace: counters %q: %w", id, err)
			}
		}

		events := tx.Bucket([]byte(BucketEvents))
		for _, ev := range snap.Events {
			if err := putJSON(events, nextEventKey(events, ev.Ts), ev); err != nil {
				return fmt.Errorf("store: replace: event: %w", err)
			}
		}

		settings := tx.Bucket([]byte(BucketSettings))
		for k, v := range snap.Settings {
			if err := settings.Put([]byte(k), []byte(v)); err != nil {
				return fmt.Errorf("store: replace: setting %q: %w", k, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: replace: %w", err)
	}

	if err := runMigrations(s.db, list, time.Now()); err != nil {
		return fmt.Errorf("store: replace: migrations after replace: %w", err)
	}
	return nil
}

// forEachJSON — обход bucket'а внутри транзакции снапшота: k — ключ строкой,
// v — сырое значение. Отсутствующий bucket — пустой обход, а не паника.
func forEachJSON(tx *bbolt.Tx, name string, fn func(k string, v []byte) error) error {
	b := tx.Bucket([]byte(name))
	if b == nil {
		return nil
	}
	return b.ForEach(func(k, v []byte) error { return fn(string(k), v) })
}

// snapshotDecodeErr — ошибка декодирования в снапшоте: несёт bucket и ключ
// записи, но не её содержимое (ТЗ §13 — данные не попадают в ошибки).
func snapshotDecodeErr(bucket, key string, err error) error {
	return fmt.Errorf("store: snapshot decode %s %q: %w", bucket, key, err)
}
