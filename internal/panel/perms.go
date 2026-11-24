package panel

import (
	"log/slog"
	"os"
	"path/filepath"

	"amnezia-ui/internal/store"
)

// Права файлов данных (ТЗ §7.5): файлы 0600, каталоги 0700.
//
// Это документированное отклонение от официального upstream: awg0.conf там
// создаётся с 0644 (предупреждение awg-quick "world accessible" у официального
// клиента — те же права). См. docs/integration-decisions.md, §2, №9:
// scripts/init-container.sh ставит 0600 сразу после создания, а Go-приложение
// проверяет/исправляет права при каждом старте.
const (
	dirPerm  os.FileMode = 0700
	filePerm os.FileMode = 0600

	// AwgDataRoot — каталог состояния AWG (volume), где лежат awg0.conf/*.key.
	AwgDataRoot = "/opt/amnezia/awg"
)

// FixPermissions проверяет и исправляет права при старте. Отсутствующие файлы
// пропускаются (создание — не задача проверки). Невозможность исправить
// фиксируется в логе как result=error и не блокирует старт.
func FixPermissions(awgRoot, dataDir, tokenPath string, log *slog.Logger) {
	fixDir(awgRoot, log)
	fixDir(dataDir, log)

	fixFile(filepath.Join(awgRoot, "awg0.conf"), log)
	if keys, err := filepath.Glob(filepath.Join(awgRoot, "*.key")); err == nil {
		for _, k := range keys {
			fixFile(k, log)
		}
	}
	fixFile(filepath.Join(dataDir, store.DBFileName), log)
	fixFile(tokenPath, log)
}

func fixDir(path string, log *slog.Logger) {
	fi, err := os.Stat(path)
	if err != nil || !fi.IsDir() {
		return
	}
	if fi.Mode().Perm() == dirPerm {
		return
	}
	if err := os.Chmod(path, dirPerm); err != nil {
		logPermError(log, "dir", path, err)
		return
	}
	logPermFixed(log, "dir", path, dirPerm)
}

func fixFile(path string, log *slog.Logger) {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return
	}
	if fi.Mode().Perm() == filePerm {
		return
	}
	if err := os.Chmod(path, filePerm); err != nil {
		logPermError(log, "file", path, err)
		return
	}
	logPermFixed(log, "file", path, filePerm)
}

func logPermFixed(log *slog.Logger, kind, path string, mode os.FileMode) {
	if log == nil {
		return
	}
	log.Warn("permissions fixed",
		"component", "panel", "operation", "perms", "result", "fixed",
		"kind", kind, "path", path, "mode", mode.String())
}

func logPermError(log *slog.Logger, kind, path string, err error) {
	if log == nil {
		return
	}
	log.Error("permissions check failed",
		"component", "panel", "operation", "perms", "result", "error",
		"kind", kind, "path", path, "error", err.Error())
}
