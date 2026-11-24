package backup

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"amnezia-ui/internal/store"
)

// Восстановление архива (ТЗ §11): главный сценарий — перенос на новый
// экземпляр панели. Фаза 1 — полная валидация БЕЗ мутаций (манифест и версии,
// точный состав, безопасность путей, обязательные компоненты, декодирование и
// согласованность снапшота); фаза 2 — применение в порядке «файлы → store».
//
// Остаточное окно фазы 2 (документировано): rename атомарен пофайлово, но при
// сбое набор файлов может стать частично новым, а при сбое Replace после
// успешных файлов — файлы новые, store старый (его tx откатывается целиком).
// Ядро AWG не перезагружается: применение конфигурации — отдельный шаг после
// успешного Restore (пакет 6.1c); повторный Restore идемпотентен и закрывает
// окно. Порядок «файлы → store» выбран затем, чтобы store-коммит был
// последним маркером успеха: обратный порядок позволял сбою файлового шага
// оставить «успешно заменённый» store при старых файлах на диске.
//
// Ошибки не содержат данных файлов (§13) — только операцию и имя файла.

const (
	filePerm os.FileMode = 0600
	dirPerm  os.FileMode = 0700

	// manifestLimit — потолок чтения manifest.json: текстовый манифест, щедрый
	// запас на любой состав; защита от нечитаемо-огромного «манифеста».
	manifestLimit = 1 << 20

	// PerEntrySizeCap — бюджет распаковки НА ОДНУ запись компонента (S6-1):
	// манифест контролирует загрузчик, поэтому лимит чтения — константа, а не
	// c.Size. Законный максимум — снапшот с полной историей (events_max_items
	// до 200000 → десятки МБ), conf/ключи — КБ, типичный снапшот — единицы МБ;
	// 64 MiB покрывает законный максимум с запасом и отсекает «GiB в одну
	// запись».
	PerEntrySizeCap = 64 << 20
	// TotalSizeCap — ГЛОБАЛЬНЫЙ бюджет распаковки: сумма c.Size проверяется ДО
	// чтения компонентов, память data-карты ограничена даже при лживом
	// манифесте (64 MiB загрузки → десятки ГиБ чтения были бы OOM). 128 MiB =
	// 2× per-entry и на порядки кратно сумме типичного состава (единицы МБ).
	TotalSizeCap = 128 << 20
)

// Target — минимум, что restore требует от хранилища назначения.
// Реализуется *store.BoltStore.
type Target interface {
	// Meta — схема назначения (актуальная для сборки после Open): сверяется
	// со schema_version манифеста и снапшота.
	Meta() (store.Meta, error)
	// Replace — полная атомарная замена состояния снапшотом.
	Replace(snap store.Snapshot) error
}

var _ Target = (*store.BoltStore)(nil)

// Restore применяет архив: файлы каталога состояния и содержимое store.
// Инвариант: любая ошибка валидации — никаких изменений; ошибки применения —
// честный отказ (см. остаточное окно выше).
func Restore(archive []byte, dst Target, awgDir string) error {
	if dst == nil {
		return errors.New("backup: nil restore target")
	}
	if awgDir == "" {
		return errors.New("backup: empty state directory")
	}
	p, err := parse(archive, dst)
	if err != nil {
		return err
	}
	return apply(dst, p, awgDir)
}

// Validate — фаза 1 Restore БЕЗ каких-либо мутаций (пакет 6.1c): HTTP-слой
// обязан прочитать и полностью проверить архив ДО удаления extras каталога
// состояния (иначе отказ валидации уже изменил бы диск — инвариант «битый
// архив → состояние байт-в-байт»). Возвращает манифест прочитанного архива:
// по его компонентам вызывающая сторона вычисляет точный набор файлов
// каталога состояния. Повторный вызов Restore над теми же байтами и назначением
// идемпотентен: parse выполняется заново и детерминированно.
func Validate(archive []byte, dst Target) (Manifest, error) {
	p, err := parse(archive, dst)
	if err != nil {
		return Manifest{}, err
	}
	return p.man, nil
}

// parsed — результат фазы 1: манифест, прочитанные компоненты и декодированный
// согласованный снапшот.
type parsed struct {
	man  Manifest
	data map[string][]byte
	snap store.Snapshot
}

// parse — фаза 1: полная валидация БЕЗ мутаций (см. комментарий пакета):
// манифест и версии, точный состав, безопасность путей, обязательные компоненты,
// чтение/декодирование всех компонентов и согласованность снапшота.
func parse(archive []byte, dst Target) (*parsed, error) {
	p := &parsed{}
	if err := parseInto(archive, dst, p); err != nil {
		return nil, err
	}
	return p, nil
}

// parseInto — тело фазы 1: пишет результат в out при успехе, иначе — ошибку
// без мутаций (out остаётся незаполненным и никем не используется).
func parseInto(archive []byte, dst Target, out *parsed) error {
	if dst == nil {
		return errors.New("backup: nil restore target")
	}

	// ---------- фаза 1: валидация, никаких мутаций ----------
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return fmt.Errorf("backup: open archive: %w", err)
	}
	seen := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		if _, dup := seen[f.Name]; dup {
			return fmt.Errorf("backup: duplicate entry %q", f.Name)
		}
		seen[f.Name] = f
	}
	mf, ok := seen[manifestPath]
	if !ok {
		return fmt.Errorf("backup: %s missing from archive", manifestPath)
	}
	delete(seen, manifestPath)

	manData, err := readBounded(mf, manifestLimit)
	if err != nil {
		return err
	}
	var man Manifest
	if err := json.Unmarshal(manData, &man); err != nil {
		return fmt.Errorf("backup: decode manifest: %w", err)
	}
	// Только известная версия формата: 0 (нет поля) и любые будущие — отказ.
	if man.FormatVersion != FormatVersion {
		return fmt.Errorf("backup: unsupported format_version %d, want %d",
			man.FormatVersion, FormatVersion)
	}

	// schema_version — только равный текущей схеме назначения. Payload v1 —
	// «сырые» JSON bucket'ов текущей схемы; совместимость иначе требовала бы
	// реплея миграций над снапшотом (его нет), а чужая более новая схема этой
	// сборке непонятна вовсе. Равенство — единственное доказуемо совместимое
	// состояние; расширение — отдельным решением при появлении миграций данных.
	dstMeta, err := dst.Meta()
	if err != nil {
		return fmt.Errorf("backup: destination meta: %w", err)
	}
	if man.SchemaVersion != dstMeta.SchemaVersion {
		return fmt.Errorf("backup: schema_version %d, destination has %d",
			man.SchemaVersion, dstMeta.SchemaVersion)
	}

	comps := make(map[string]Component, len(man.Components))
	hasSnapshot, hasConf := false, false
	keyCount := 0
	// Бюджет распаковки ДО чтения payload (S6-1): манифест контролирует
	// загрузчик, поэтому каждый заявленный размер и их сумма сверяются с
	// константами здесь, в цикле классификации — раньше любого readBounded
	// компонента; ложь манифеста → отказ валидации без мутаций и без чтения.
	declaredTotal := int64(0)
	for _, c := range man.Components {
		if err := safeComponentPath(c.Path); err != nil {
			return err
		}
		if c.Path == manifestPath {
			return fmt.Errorf("backup: %s cannot be a component", manifestPath)
		}
		if _, dup := comps[c.Path]; dup {
			return fmt.Errorf("backup: duplicate component %q", c.Path)
		}
		if c.Size < 0 || c.Size > PerEntrySizeCap {
			return fmt.Errorf("backup: component %s declared size %d exceeds per-entry budget %d",
				c.Path, c.Size, PerEntrySizeCap)
		}
		declaredTotal += c.Size
		if declaredTotal > TotalSizeCap {
			return fmt.Errorf("backup: declared payload size %d exceeds archive budget %d",
				declaredTotal, TotalSizeCap)
		}
		switch {
		case c.Path == snapshotPath:
			hasSnapshot = true
		case c.Path == ConfFile:
			hasConf = true
		case strings.HasSuffix(c.Path, strings.TrimPrefix(KeyGlob, "*")):
			keyCount++
		default:
			// Формат v1 знает ровно три класса компонентов; чужой — отказ,
			// чтобы в каталог состояния не писались произвольные файлы.
			return fmt.Errorf("backup: unknown component %q", c.Path)
		}
		comps[c.Path] = c
	}

	// Точный состав: каждому компоненту манифеста соответствует ровно одна
	// запись ZIP и наоборот; размеры сверяются по заголовку и по факту чтения.
	for path, c := range comps {
		f, ok := seen[path]
		if !ok {
			return fmt.Errorf("backup: component %q missing from archive", path)
		}
		if int64(f.UncompressedSize64) != c.Size {
			return fmt.Errorf("backup: entry %s size %d, manifest says %d",
				path, f.UncompressedSize64, c.Size)
		}
	}
	for path := range seen {
		if _, ok := comps[path]; !ok {
			return fmt.Errorf("backup: entry %q not listed in manifest", path)
		}
	}
	if !hasSnapshot {
		return fmt.Errorf("backup: archive missing %s", snapshotPath)
	}
	if !hasConf {
		return fmt.Errorf("backup: archive missing %s", ConfFile)
	}
	if keyCount == 0 {
		return fmt.Errorf("backup: archive has no %s files", KeyGlob)
	}

	data := make(map[string][]byte, len(comps))
	for path, c := range comps {
		raw, err := readBounded(seen[path], c.Size)
		if err != nil {
			return err
		}
		if int64(len(raw)) != c.Size {
			return fmt.Errorf("backup: entry %s is %d bytes, manifest says %d",
				path, len(raw), c.Size)
		}
		data[path] = raw
	}

	// SEC-1: восстанавливаемый awg0.conf проверяется на hook-ключи прямо здесь,
	// в ГРАНИЦЕ ДОВЕРИЯ (валидация архива), а не в общем парсере живого
	// конфига: awg-quick исполняет PreUp/PostUp/PreDown/PostDown от root, но
	// живой конфиг доверен и official-совместим, а архив — внешние байты.
	if err := rejectHookKeys(data[ConfFile]); err != nil {
		return err
	}

	var snap store.Snapshot
	if err := json.Unmarshal(data[snapshotPath], &snap); err != nil {
		return fmt.Errorf("backup: decode snapshot: %w", err)
	}
	if snap.Meta.SchemaVersion != man.SchemaVersion {
		return fmt.Errorf("backup: snapshot schema_version %d, manifest says %d",
			snap.Meta.SchemaVersion, man.SchemaVersion)
	}
	// Общая с назначением валидация снапшота (не-nil, ip_alloc ↔ clients) —
	// тоже до фазы применения.
	if err := store.ValidateSnapshot(snap); err != nil {
		return fmt.Errorf("backup: invalid snapshot: %w", err)
	}
	out.man, out.data, out.snap = man, data, snap
	return nil
}

// apply — фаза 2: файлы каталога состояния (tmp+rename 0600), затем store
// одной транзакцией. Вызывать ТОЛЬКО после успешного parse (валидация уже
// завершена — никаких отказов валидации на этом этапе нет).
func apply(dst Target, p *parsed, awgDir string) error {
	// ---------- фаза 2: применение — файлы, затем store ----------
	if err := os.MkdirAll(awgDir, dirPerm); err != nil {
		return fmt.Errorf("backup: mkdir %s: %w", awgDir, err)
	}
	if err := os.Chmod(awgDir, dirPerm); err != nil {
		return fmt.Errorf("backup: chmod %s: %w", awgDir, err)
	}

	paths := make([]string, 0, len(p.data))
	for path := range p.data {
		if path != snapshotPath {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		if err := writeFileAtomic(awgDir, path, p.data[path]); err != nil {
			return err
		}
	}

	if err := dst.Replace(p.snap); err != nil {
		return fmt.Errorf("backup: replace store: %w", err)
	}
	return nil
}

// safeComponentPath — путь компонента: фиксированный путь снапшота (штатный
// единственный подкаталог формата) либо чистое base-имя без разделителей,
// NUL, "." и ".." — любые другие пути (traversal, абсолютные) отказ.
func safeComponentPath(p string) error {
	if p == snapshotPath {
		return nil
	}
	if p == "" || p == "." || p == ".." || strings.ContainsAny(p, "/\\\x00") {
		return fmt.Errorf("backup: unsafe component path %q", p)
	}
	return nil
}

// readBounded — содержимое записи ZIP с потолком limit байтов; при превышении
// — отказ, а не чтение всего.
func readBounded(f *zip.File, limit int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("backup: open entry %s: %w", f.Name, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, fmt.Errorf("backup: read entry %s: %w", f.Name, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("backup: entry %s exceeds %d bytes", f.Name, limit)
	}
	return data, nil
}

// hookKeys — ключи wg-quick, исполняемые awg-quick от root при up/down
// (SEC-1: выполнение кода из вредоносного архива). Штатный конфиг (upstream
// template.conf, панельный рендер, init-container.sh) их не содержит.
var hookKeys = map[string]bool{
	"preup": true, "postup": true, "predown": true, "postdown": true,
}

// ErrHookKeys — отказ SEC-1 отдельным классом: awg0.conf архива содержит
// hook-ключ wg-quick. Даёт HTTP-слою различить его с общим «битый/чужой
// архив» и показать свой ключ i18n err.restore_hooks (контракт §15.3/§15.7);
// пользовательское сообщение не перечисляет содержимое конфига (§13).
var ErrHookKeys = errors.New("backup: forbidden hook key in archive")

// rejectHookKeys — валидация awg0.conf архива: ни одна строка не должна быть
// ключом hook-группы в любой секции. Разбор — канон `Key = Value`: пустые и
// закомментированные (`#`) строки ключами не считаются, строка без `=` ключа
// не образует; сопоставление ключа без учета регистра — fail-closed (иные
// написания штатному конфигу не нужны, а их исполняемость от версии wg-quick
// не проверяется здесь). Отказ несёт класс (ErrHookKeys) и имя ключа только в
// лог вызывающей стороны (§13 — содержимое файла в ответ не попадает).
func rejectHookKeys(conf []byte) error {
	for _, line := range strings.Split(string(conf), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, _, hasSep := strings.Cut(trimmed, "=")
		if !hasSep {
			continue
		}
		key = strings.TrimSpace(key)
		if hookKeys[strings.ToLower(key)] {
			return fmt.Errorf("%w: %s contains forbidden hook key %q", ErrHookKeys, ConfFile, key)
		}
	}
	return nil
}

// writeFileAtomic — файл каталога состояния: tmp с правами 0600 в том же
// каталоге + rename (атомарен на одной ФС). Сбой до rename целевой файл не
// трогает, tmp удаляется; падение процесса может оставить tmp-файл (префикс
// "."), целевой файл при этом не изменён.
func writeFileAtomic(dir, name string, data []byte) error {
	tmp, err := os.CreateTemp(dir, "."+name+".tmp-*")
	if err != nil {
		return fmt.Errorf("backup: create temp for %s: %w", name, err)
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(filePerm); err != nil {
		return fmt.Errorf("backup: chmod temp for %s: %w", name, err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("backup: write %s: %w", name, err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("backup: sync %s: %w", name, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("backup: close %s: %w", name, err)
	}
	if err := os.Rename(tmpName, filepath.Join(dir, name)); err != nil {
		return fmt.Errorf("backup: rename %s: %w", name, err)
	}
	renamed = true
	return nil
}
