// Package backup — формирование архива резервной копии панели (ТЗ §11).
//
// Состав архива (format_version 1):
//
//	manifest.json        — манифест: версия формата, schema_version, компоненты
//	store/snapshot.json  — горячий снапшот store (одна read-транзакция)
//	awg0.conf            — конфигурация интерфейса AWG
//	<имя>.key            — файлы ключей каталога состояния
//
// Секретность (§11, §13): архив содержит приватные ключи и хеши — это
// чувствительные данные. Пакет НЕ логирует ни состав, ни содержимое архива,
// а ошибки несут только имя операции/файла, но не данные файлов.
// Bootstrap-токен в архив не входит (принятое решение); метрики не
// включаются: история восстановлению не требуется по §11.
//
// Дисциплина транзакций (A7): Build берёт снапшот первым шагом, его
// read-транзакция закрывается внутри Snapshot, — файловые операции и запись
// архива выполняются уже без открытой tx.
package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"amnezia-ui/internal/store"
)

// FormatVersion — версия формата архива; читатель (restore) сверяет её при
// разборе и отказывается от неизвестных версий.
const FormatVersion = 1

const (
	// ConfFile — конфигурация интерфейса в каталоге состояния (§8).
	ConfFile = "awg0.conf"
	// KeyGlob — шаблон файлов ключей каталога состояния (§8).
	KeyGlob = "*.key"

	manifestPath = "manifest.json"
	snapshotPath = "store/snapshot.json"
)

// Source — минимум, что backup требует от хранилища: горячий снапшот одной
// read-транзакцией. Реализуется *store.BoltStore (и любым store.Store).
//
// Узкий интерфейс вместо всего store.Store: пакету нужен только экспорт
// снапшота, а тестам — простой фейк.
type Source interface {
	Snapshot() (store.Snapshot, error)
}

// Manifest — манифест архива (manifest.json), контракт формата v1.
type Manifest struct {
	FormatVersion int         `json:"format_version"`
	SchemaVersion uint64      `json:"schema_version"` // из bucket meta снапшота
	CreatedAt     time.Time   `json:"created_at"`     // момент сборки архива (UTC)
	Components    []Component `json:"components"`     // без manifest.json
}

// Component — элемент архива, перечисленный в манифесте.
type Component struct {
	Name string `json:"name"` // логическое имя: "store", "awg0.conf", имя *.key
	Path string `json:"path"` // относительный путь внутри архива
	Size int64  `json:"size"` // размер в байтах
}

// fileEntry — прочитанный файл каталога состояния.
type fileEntry struct {
	path string // путь внутри архива
	data []byte
}

// Build собирает архив резервной копии и возвращает его байты.
//
// Выбор []byte вместо io.ReadCloser: архив компактен (конфиг, ключи, JSON),
// целиком формируется в памяти, — байты не требуют Close на путях ошибок
// (нечего закрывать и нечему протекать), а вызывающий оборачивает их в
// bytes.Reader при отдаче.
//
// Отказ всегда целиком — (nil, err) при первой же ошибке: частично
// собранный архив не возвращается. Содержимое файлов в ошибки не попадает
// (§13): несётся только имя операции и файла.
func Build(ctx context.Context, src Source, awgDir string) ([]byte, error) {
	if src == nil {
		return nil, errors.New("backup: nil snapshot source")
	}
	if awgDir == "" {
		return nil, errors.New("backup: empty state directory")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("backup: canceled: %w", err)
	}

	// Шаг 1: снапшот. Его read-транзакция закрывается здесь же, до любых
	// файловых операций (A7).
	snap, err := src.Snapshot()
	if err != nil {
		return nil, fmt.Errorf("backup: snapshot: %w", err)
	}

	// Шаг 2: файлы каталога состояния — уже без открытой транзакции.
	conf, err := os.ReadFile(filepath.Join(awgDir, ConfFile))
	if err != nil {
		return nil, fmt.Errorf("backup: read %s: %w", ConfFile, err)
	}
	keyPaths, err := filepath.Glob(filepath.Join(awgDir, KeyGlob))
	if err != nil {
		return nil, fmt.Errorf("backup: list key files: %w", err)
	}
	if len(keyPaths) == 0 {
		// Без ключей архив не пригоден для восстановления (§11) — отказ,
		// а не тихо неполная копия. fs.ErrNotExist в цепочке даёт HTTP-слою
		// классификацию «окружение не инициализировано» → 409 (пакет 6.1c).
		return nil, fmt.Errorf("backup: no %s files in state directory: %w",
			KeyGlob, fs.ErrNotExist)
	}
	sort.Strings(keyPaths)
	keys := make([]fileEntry, 0, len(keyPaths))
	for _, p := range keyPaths {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("backup: canceled: %w", err)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			// Только base-имя: путь секретом не является, содержимое — да.
			return nil, fmt.Errorf("backup: read %s: %w", filepath.Base(p), err)
		}
		keys = append(keys, fileEntry{path: filepath.Base(p), data: data})
	}

	// Шаг 3: снапшот в JSON и манифест.
	snapJSON, err := json.Marshal(snap)
	if err != nil {
		return nil, fmt.Errorf("backup: encode snapshot: %w", err)
	}
	created := time.Now().UTC()
	payload := make([]fileEntry, 0, len(keys)+2)
	payload = append(payload,
		fileEntry{path: snapshotPath, data: snapJSON},
		fileEntry{path: ConfFile, data: conf},
	)
	payload = append(payload, keys...)

	manifest := Manifest{
		FormatVersion: FormatVersion,
		SchemaVersion: snap.Meta.SchemaVersion,
		CreatedAt:     created,
		Components:    make([]Component, 0, len(payload)),
	}
	for _, e := range payload {
		manifest.Components = append(manifest.Components, Component{
			Name: componentName(e.path),
			Path: e.path,
			Size: int64(len(e.data)),
		})
	}
	manJSON, err := json.Marshal(manifest)
	if err != nil {
		return nil, fmt.Errorf("backup: encode manifest: %w", err)
	}

	// Шаг 4: ZIP. Манифест первым — читатель видит формат до payload.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if err := writeEntry(zw, manifestPath, manJSON, created); err != nil {
		return nil, err
	}
	for _, e := range payload {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("backup: canceled: %w", err)
		}
		if err := writeEntry(zw, e.path, e.data, created); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("backup: finalize archive: %w", err)
	}
	return buf.Bytes(), nil
}

// writeEntry — один файл в архив. Ошибка несёт путь, но не содержимое.
func writeEntry(zw *zip.Writer, path string, data []byte, created time.Time) error {
	w, err := zw.CreateHeader(&zip.FileHeader{
		Name:     path,
		Method:   zip.Deflate,
		Modified: created,
	})
	if err != nil {
		return fmt.Errorf("backup: archive entry %s: %w", path, err)
	}
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("backup: write %s: %w", path, err)
	}
	return nil
}

// componentName — логическое имя компонента: путь снапшота сокращается до
// "store", файлы состояния берутся как есть (базовое имя, без каталога).
func componentName(path string) string {
	if path == snapshotPath {
		return "store"
	}
	return filepath.Base(path)
}
