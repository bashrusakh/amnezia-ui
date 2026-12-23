package awg

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Управляемый перезапуск интерфейса и read-only проба его сетевых параметров
// (ТЗ §5: «Изменение параметров, требующих перезапуска интерфейса, должно
// сопровождаться предупреждением и контролируемым применением»).
//
// Идемпотентность firewall (доказано на живом контейнере 24.11.2026):
// официальный start.sh добавляет 8 правил iptables командой `-A` без проверки
// наличия, поэтому ПОВТОРНЫЙ запуск firewall-части в одном netns удваивает
// правила. Перезапуск интерфейса выполняет только `awg-quick down` +
// `awg-quick up` и НЕ трогает ни start.sh, ни iptables: 8 официальных правил
// остаются идентичными (6 filter + 2 nat). Состав правил не меняется —
// upstream/awg/start.sh остаётся байт-в-байт.

// GenerateHPK — официальная генерация HeaderProtectionKey: `awg genkey`
// (README amneziawg-go: «TIP: Use awg genkey to generate header protection
// key»; первичная инициализация делает то же — scripts/init-container.sh).
// Ключ не логируется и не возвращается в ошибки (ТЗ §13).
func (r *Runtime) GenerateHPK(ctx context.Context) (string, error) {
	return r.keyCommand(ctx, []string{"genkey"}, "")
}

// InterfaceDown — `awg-quick down <conf>`: ошибка не фатальна (интерфейс может
// быть уже опущен — например, при повторной попытке после сбоя).
func (r *Runtime) InterfaceDown(ctx context.Context) error {
	if _, err := r.runner().Output(ctx, "", "awg-quick", "down", r.ConfPath); err != nil {
		return fmt.Errorf("awg-quick down: %w", err)
	}
	return nil
}

// InterfaceUp — `awg-quick up <conf>`: поднимает интерфейс из конфига
// (Address/MTU — awg-quick-специальные ключи, до setconf они не доходят).
func (r *Runtime) InterfaceUp(ctx context.Context) error {
	if _, err := r.runner().Output(ctx, "", "awg-quick", "up", r.ConfPath); err != nil {
		return fmt.Errorf("awg-quick up: %w", err)
	}
	return nil
}

// RestartInterface — контролируемый перезапуск: только down/up, без
// firewall-части start.sh (см. комментарий файла). Возвращает ошибку только
// по шагу up: неудачный down лечится тем же up (интерфейс уже отсутствует).
func (r *Runtime) RestartInterface(ctx context.Context) error {
	_ = r.InterfaceDown(ctx)
	return r.InterfaceUp(ctx)
}

// LinkState — read-only сетевые параметры интерфейса через `ip` (источник
// истины — сам интерфейс, ТЗ §3.4): IPv4-адрес из `ip -o addr` и MTU из
// `ip -o link`. OK=false — опрос недоступен (отсутствие опроса ≠ отсутствие
// состояния: вызывающий не делает выводов из неполных данных).
type LinkState struct {
	Addr string // "10.8.1.1/24"; пусто — IPv4-адреса нет
	MTU  string // "1400"; пусто — строка mtu не найдена
	OK   bool
}

// LinkState опрашивает интерфейс r.Iface. Подтверждённое отсутствие
// интерфейса (канонический stderr iproute2) возвращается как
// ErrInterfaceAbsent: это известное состояние, а не недоступный опрос;
// прочие сбои команд остаются обычными ошибками.
func (r *Runtime) LinkState(ctx context.Context) (LinkState, error) {
	var st LinkState

	addrOut, err := r.runner().Output(ctx, "", "ip", "-o", "addr", "show", "dev", r.Iface)
	if err != nil {
		return LinkState{}, fmt.Errorf("ip addr %s: %w", r.Iface, classifyLinkProbeError(r.Iface, err))
	}
	st.Addr = parseIPAddr(string(addrOut))

	linkOut, err := r.runner().Output(ctx, "", "ip", "-o", "link", "show", "dev", r.Iface)
	if err != nil {
		return LinkState{}, fmt.Errorf("ip link %s: %w", r.Iface, classifyLinkProbeError(r.Iface, err))
	}
	st.MTU = parseLinkMTU(string(linkOut))
	st.OK = true
	return st, nil
}

// classifyLinkProbeError maps the canonical iproute2 missing-device messages to
// ErrInterfaceAbsent; everything else (permission, exec, timeout) stays an
// ordinary probe failure and is not claimed as absence.
func classifyLinkProbeError(iface string, err error) error {
	var cerr *CommandError
	if errors.As(err, &cerr) && confirmsInterfaceAbsent(cerr.Stderr, iface) {
		return fmt.Errorf("%w: %w", ErrInterfaceAbsent, err)
	}
	return err
}

// parseIPAddr — первый IPv4-адрес строки `ip -o addr`:
// "3: awg0    inet 10.8.1.1/24 scope global awg0\  valid_lft …".
func parseIPAddr(out string) string {
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		for i, f := range fields {
			if f == "inet" && i+1 < len(fields) {
				return fields[i+1]
			}
		}
	}
	return ""
}

// parseLinkMTU — токен после "mtu" в строке `ip -o link`:
// "3: awg0: <POINTOPOINT,…> mtu 1420 qdisc fq_codel …".
func parseLinkMTU(out string) string {
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		for i, f := range fields {
			if f == "mtu" && i+1 < len(fields) {
				return fields[i+1]
			}
		}
	}
	return ""
}
