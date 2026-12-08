// Package awg — опрос фактического состояния интерфейса AmneziaWG штатными
// утилитами (ТЗ §3.4, §6.3: источник истины — сам AWG, а не конфигурация).
// В ответ и логи попадают только состояние/порт/количество peer/версия:
// приватные ключи, PSK и содержимое конфигов не читаются и не логируются.
package awg

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"time"
)

// DefaultInterface — имя интерфейса, которое поднимает официальный start.sh.
const DefaultInterface = "awg0"

// probeTimeout — предел одной серии опросов (ip/awg) на запрос.
const probeTimeout = 3 * time.Second

// Status — краткое состояние интерфейса для /status и Dashboard.
type Status struct {
	Present    bool   `json:"present"`
	Known      bool   `json:"-"`
	ListenPort string `json:"listen_port,omitempty"`
	Peers      int    `json:"peers"`
}

// Probe опрашивает интерфейс iface через `ip`/`awg`. Отсутствие интерфейса —
// валидное состояние (первичный запуск), ошибка не возвращается: деградация
// отражается значениями Status, логируются только сбои самих проб.
func Probe(ctx context.Context, iface string, log *slog.Logger) Status {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	var st Status
	cmd := exec.CommandContext(ctx, "ip", "-o", "link", "show", iface)
	if out, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() == nil && confirmsInterfaceAbsent(string(out), iface) {
			st.Known = true
		} else {
			warnProbe(log, "interface", err)
		}
		return st
	}
	st.Present = true
	st.Known = true

	if out, err := exec.CommandContext(ctx, "awg", "show", iface, "listen-port").Output(); err != nil {
		warnProbe(log, "listen-port", err)
	} else if port := strings.TrimSpace(string(out)); port != "" {
		st.ListenPort = port
	}

	if out, err := exec.CommandContext(ctx, "awg", "show", iface, "peers").Output(); err != nil {
		warnProbe(log, "peers", err)
	} else {
		for _, line := range strings.Split(string(out), "\n") {
			if strings.TrimSpace(line) != "" {
				st.Peers++
			}
		}
	}
	return st
}

func confirmsInterfaceAbsent(output, iface string) bool {
	output = strings.TrimSpace(output)
	return output == fmt.Sprintf("Device %q does not exist.", iface) ||
		output == fmt.Sprintf("ip: can't find device '%s'", iface)
}

// Version возвращает первую строку `awg --version` (для Settings/Dashboard);
// при недоступности утилиты — пустая строка (шаблон отрисует «—»).
func Version(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "awg", "--version").Output()
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(line)
}

func warnProbe(log *slog.Logger, probe string, err error) {
	if log == nil {
		return
	}
	log.Warn("awg probe failed",
		"component", "awg", "operation", "probe", "result", "error",
		"probe", probe, "error", err.Error())
}
