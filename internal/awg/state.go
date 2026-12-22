package awg

import (
	"fmt"
	"os"
	"path/filepath"
)

// SaveStateFile атомарно записывает содержимое state-файла AWG (awg0.conf,
// файлы серверных ключей): tmp-файл (0600) в том же каталоге → fsync →
// rename. Читатель никогда не видит наполовину записанный файл. Общий шов
// Conf.Save и записи ключей при первичной инициализации.
func SaveStateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return fmt.Errorf("awg: temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		tmp.Close()
		os.Remove(tmpName)
	}
	if err := tmp.Chmod(filePerm); err != nil {
		cleanup()
		return fmt.Errorf("awg: chmod %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("awg: write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("awg: sync %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("awg: close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("awg: rename %s: %w", path, err)
	}
	// fsync каталога — чтобы rename пережил сбой питания; невозможность
	// открыть каталог не критична (fsync файла уже выполнен), поэтому best-effort.
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
