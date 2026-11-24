package store

import (
	"fmt"
	"strconv"
	"time"

	"go.etcd.io/bbolt"
)

// migration — одна версия схемы; версии строго возрастают (1..N).
type migration struct {
	version uint64
	name    string
	fn      func(tx *bbolt.Tx, now time.Time) error
}

// migrations — список вперёд-миграций (A6). Новая миграция добавляется в
// конец со следующим номером; изменение уже выпущенных запрещено, даунгрейд
// схемы не поддерживается (ErrSchemaTooNew).
func migrations() []migration {
	return []migration{
		{version: 1, name: "initial schema", fn: migrateInitial},
	}
}

// migrateInitial создаёт все bucket'ы схемы — включая будущие, пустыми — и
// метаданные базы. Идемпотентна (CreateBucketIfNotExists, только при
// отсутствии).
func migrateInitial(tx *bbolt.Tx, now time.Time) error {
	for _, name := range allBuckets {
		if _, err := tx.CreateBucketIfNotExists([]byte(name)); err != nil {
			return fmt.Errorf("store: create bucket %s: %w", name, err)
		}
	}
	meta := tx.Bucket([]byte(BucketMeta))
	if meta.Get([]byte(metaCreatedAt)) == nil {
		if err := meta.Put([]byte(metaCreatedAt), []byte(now.Format(time.RFC3339Nano))); err != nil {
			return err
		}
	}
	if meta.Get([]byte(metaPanelVersion)) == nil {
		if err := meta.Put([]byte(metaPanelVersion), []byte(PanelVersion)); err != nil {
			return err
		}
	}
	return nil
}

// runMigrations — A6: каждая неприменённая миграция выполняется в СВОЕЙ
// транзакции вместе с обновлением meta.schema_version. Неудача откатывает и
// тело миграции, и bump; следующий старт продолжает с той же миграции.
// Идемпотентность повторного старта: при актуальной версии транзакции не
// открываются вовсе. Версии списка должны строго возрастать.
func runMigrations(db *bbolt.DB, list []migration, now time.Time) error {
	for i := 1; i < len(list); i++ {
		if list[i].version <= list[i-1].version {
			return fmt.Errorf("store: migration list not strictly increasing at %d", list[i].version)
		}
	}
	var current uint64
	if err := db.View(func(tx *bbolt.Tx) error {
		var err error
		current, err = schemaVersion(tx)
		return err
	}); err != nil {
		return err
	}
	if len(list) == 0 {
		return nil
	}
	if target := list[len(list)-1].version; current > target {
		return fmt.Errorf("%w: db schema v%d > build v%d", ErrSchemaTooNew, current, target)
	}
	for _, m := range list {
		if m.version <= current {
			continue
		}
		if err := db.Update(func(tx *bbolt.Tx) error {
			if err := m.fn(tx, now); err != nil {
				return err
			}
			meta := tx.Bucket([]byte(BucketMeta))
			if meta == nil {
				return fmt.Errorf("store: meta bucket missing after migration %d", m.version)
			}
			return meta.Put([]byte(metaSchemaVersion), []byte(strconv.FormatUint(m.version, 10)))
		}); err != nil {
			return fmt.Errorf("store: migration %d (%s): %w", m.version, m.name, err)
		}
		current = m.version
	}
	return nil
}

func schemaVersion(tx *bbolt.Tx) (uint64, error) {
	b := tx.Bucket([]byte(BucketMeta))
	if b == nil {
		return 0, nil // свежая база до первой миграции
	}
	raw := b.Get([]byte(metaSchemaVersion))
	if raw == nil {
		return 0, nil
	}
	v, err := strconv.ParseUint(string(raw), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("store: meta schema_version %q: %w", raw, err)
	}
	return v, nil
}
