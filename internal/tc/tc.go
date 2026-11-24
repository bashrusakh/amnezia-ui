// Package tc — построение, точечное изменение и снятие цепочки ограничения
// скорости per-client (ТЗ §6.1, §6.4). Выполняет только `tc`/`ip` из
// официального образа (новых зависимостей нет); шов исполнения — awg.Runner
// (в тестах подменяется фейком, в бою — os/exec).
//
// Схема (измерена на живом стенде 24.11.2026, ~2 Gbit → 4.75 Mbit при классе
// 5 Mbit, утечек нет):
//
//	Download: HTB root на awg0 + u32 `match ip dst <ip>/32` → класс 1:<minor>
//	Upload:   ingress awg0 → per-client u32 `match ip src <ip>/32` →
//	          mirred redirect на IFB → HTB root на IFB + u32 src → класс
//
// Семантика направлений (измерена, зеркальная сверка до байта): rx интерфейса =
// получено от peer = Upload клиента (src IP на IFB), tx = отправлено peer =
// Download клиента (dst IP на awg0 egress). Ограничение скорости НЕЗАВИСИМО от
// квоты (§6).
//
// Идемпотентность (измерена):
//   - `tc filter add` без handle молча дублирует — поэтому каждый фильтр
//     добавляется с ЯВНЫМ handle `800::<minor>`: дубль отклоняется ядром
//     («Filter already exists»), а не превращается в скрытую копию;
//   - `class add`/`qdisc add` падают на дублях, `qdisc replace` для HTB не
//     работает → только del+add;
//   - класс нельзя удалить, пока на него смотрит фильтр («HTB class in use») →
//     фильтр удаляется ПЕРЕД классом;
//   - отсутствующий объект → del отдаёт отказ, который в наших последовательностях
//     ИГНОРИРУЕТСЯ (норма: «снять то, чего нет»), а последующий add — единственный
//     носитель обязательства.
//
// Неклассифицированный трафик уходит в direct-очередь корневого HTB
// (htb_classify → HTB_DIRECT при default 0) и НЕ шейпится — это и есть
// семантика «без лимита»; отдельного catch-all класса нет.
//
// IFB: txqueuelen выставляется modest (200 пакетов, диапазон 100–300) СРАЗУ
// после `ip link add` — дефолтные 32 дропают/переиспрашивают (измерение).
// Шаг применения самодостаточен: IFB переживает awg-quick down/up, но НЕ
// рестарт контейнера (netns).
//
// quantum задан явно (9000 ≥ допустимого MTU 9000): гасит предупреждение
// sch_htb «quantum … is big» (авто-квант rate/r2q растёт со ставкой) и
// гарантирует квант ≥ размера пакета; точность ставки определяет token bucket,
// поэтому квант на неё не влияет.
package tc

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"amnezia-ui/internal/awg"
)

// Runner — шов исполнения внешних команд: алиас awg.Runner (тот же формат
// вызова и тот же фейк в тестах, что у домена awg).
type Runner = awg.Runner

const (
	// Handle — major корневого HTB на awg0 и на IFB.
	Handle = "1:"
	// MinMinor/MaxMinor — диапазон minor HTB-классов; верх ограничен
	// 12-битным nodeid u32-фильтра (handle «800::<minor>»).
	MinMinor uint32 = 0x001
	MaxMinor uint32 = 0xFFF
	// quantum — явный квант классов (см. комментарий пакета).
	quantum = 9000
	// txqueuelen — modest-очередь IFB (см. комментарий пакета).
	txqueuelen = 200
)

// Ошибки-сентинелы: вызывающий различает «интерфейса нет» (штатно: цепочка
// применится при его возвращении) и «инструменты недоступны» (сбой среды).
var (
	ErrNoInterface = errors.New("tc: interface absent")
	ErrUnavailable = errors.New("tc: tooling unavailable")
)

// Client — один клиент в цепочне: адрес для u32-матча, minor класса/фильтра и
// ставки (0 = направление не ограничено, класс не создаётся).
type Client struct {
	VPNIP    string
	Minor    uint32
	DownMbps int
	UpMbps   int
}

// Options — зависимости менеджера.
type Options struct {
	Runner Runner
	Iface  string // awg0; пусто → awg.DefaultInterface
	IFB    string // пусто → Iface + "ifb0"
}

// Manager — владелец tc-цепочки.
type Manager struct {
	runner Runner
	iface  string
	ifb    string
}

// New собирает менеджер. Некорректная конфигурация — паника на старте не
// нужна: пустые значения деградируют к дефолтам интерфейса.
func New(o Options) *Manager {
	m := &Manager{runner: o.Runner, iface: o.Iface, ifb: o.IFB}
	if m.runner == nil {
		m.runner = awg.ExecRunner{}
	}
	if m.iface == "" {
		m.iface = awg.DefaultInterface
	}
	if m.ifb == "" {
		m.ifb = m.iface + "ifb0"
	}
	return m
}

// Iface/IFB — имена устройств цепочки (для логов и диагностики).
func (m *Manager) Iface() string { return m.iface }
func (m *Manager) IFB() string   { return m.ifb }

// ---------- исполнение команд ----------

// run выполняет команду и возвращает stdout; отказ оборачивается именем
// операции (детали для лога, ТЗ §13) и сентинелом при недоступности утилит.
func (m *Manager) run(ctx context.Context, op, name string, args ...string) ([]byte, error) {
	out, err := m.runner.Output(ctx, "", name, args...)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("%s: %w", op, ErrUnavailable)
		}
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return out, nil
}

// ignore выполняет команду, отказ которой нормален (del отсутствующего
// объекта): единственный носитель обязательства — последующий add.
func (m *Manager) ignore(ctx context.Context, name string, args ...string) {
	_, _ = m.runner.Output(ctx, "", name, args...)
}

// ---------- форматы команд ----------

// classid — «1:20» (major:minor в шестнадцатеричном виде, как у tc).
func classid(minor uint32) string { return Handle + strconv.FormatUint(uint64(minor), 16) }

// handle — «800::20»: nodeid u32-фильтра = minor его класса.
func handle(minor uint32) string { return "800::" + strconv.FormatUint(uint64(minor), 16) }

// mbps — ставка tc: «5mbit».
func mbps(rate int) string { return strconv.Itoa(rate) + "mbit" }

// ---------- строительные операции ----------

// addClass — класс HTB на dev с явным quantum.
func (m *Manager) addClass(ctx context.Context, dev string, minor uint32, rate int) error {
	_, err := m.run(ctx, "class_add", "tc", "class", "add",
		"dev", dev, "parent", Handle, "classid", classid(minor), "htb",
		"rate", mbps(rate), "ceil", mbps(rate),
		"quantum", strconv.Itoa(quantum))
	return err
}

// delClass — снятие класса; отказ (отсутствует/привязан фильтр) нормален для
// идемпотентных цепочек — фильтр удаляется до класса.
func (m *Manager) delClass(ctx context.Context, dev string, minor uint32) {
	m.ignore(ctx, "tc", "class", "del", "dev", dev, "classid", classid(minor))
}

// addClassifyFilter — u32-фильтр с ЯВНЫМ handle: dst-матч на awg0 (Download),
// src-матч на IFB (Upload).
func (m *Manager) addClassifyFilter(ctx context.Context, dev, dir string, c Client) error {
	_, err := m.run(ctx, "filter_add", "tc", "filter", "add",
		"dev", dev, "parent", Handle, "protocol", "ip", "prio", "1",
		"handle", handle(c.Minor), "u32",
		"match", "ip", dir, c.VPNIP+"/32", "flowid", classid(c.Minor))
	return err
}

// delFilter — снятие фильтра по handle (с обязательным типом `u32`: tc
// отказывает без него); отказ нормален.
func (m *Manager) delFilter(ctx context.Context, dev string, minor uint32) {
	m.ignore(ctx, "tc", "filter", "del",
		"dev", dev, "parent", Handle, "protocol", "ip", "prio", "1",
		"handle", handle(minor), "u32")
}

// addRedirect — ingress-фильтр awg0: перенаправление загрузки клиента на IFB.
// `iif/oif` пакетов сохраняются сквозь mirred (измерение): никаких вариантов
// правил «-i ifb0» не требуется.
func (m *Manager) addRedirect(ctx context.Context, c Client) error {
	_, err := m.run(ctx, "redirect_add", "tc", "filter", "add",
		"dev", m.iface, "parent", "ffff:", "protocol", "ip", "prio", "1",
		"handle", handle(c.Minor), "u32",
		"match", "ip", "src", c.VPNIP+"/32",
		"action", "mirred", "egress", "redirect", "dev", m.ifb)
	return err
}

// delRedirect — снятие ingress-перенаправления; отказ нормален.
func (m *Manager) delRedirect(ctx context.Context, minor uint32) {
	m.ignore(ctx, "tc", "filter", "del",
		"dev", m.iface, "parent", "ffff:", "protocol", "ip", "prio", "1",
		"handle", handle(minor), "u32")
}

// ensureIFB — самодостаточный шаг: создать устройство при отсутствии и ВСЕГДА
// выставить up + modest-очередь СРАЗУ после создания (дефолтные 32 дропают).
// Очередь ставится до qdisc: HTB берёт direct_qlen из tx_queue_len.
func (m *Manager) ensureIFB(ctx context.Context) error {
	if _, err := m.run(ctx, "ifb_probe", "ip", "link", "show", "dev", m.ifb); err != nil {
		if errors.Is(err, ErrUnavailable) {
			return err
		}
		if _, err := m.run(ctx, "ifb_add", "ip", "link", "add", m.ifb, "type", "ifb"); err != nil {
			return err
		}
	}
	if _, err := m.run(ctx, "ifb_queue", "ip", "link", "set", m.ifb,
		"txqueuelen", strconv.Itoa(txqueuelen)); err != nil {
		return err
	}
	if _, err := m.run(ctx, "ifb_up", "ip", "link", "set", m.ifb, "up"); err != nil {
		return err
	}
	return nil
}

// split — клиенты с заданным направлением лимита (направления независимы, §6.1).
func split(clients []Client) (dl, ul []Client) {
	for _, c := range clients {
		if c.DownMbps > 0 {
			dl = append(dl, c)
		}
		if c.UpMbps > 0 {
			ul = append(ul, c)
		}
	}
	return dl, ul
}

// ---------- полное (вос)создание цепочки ----------

// Restore полностью (пере)создаёт цепочку по ожидаемому набору клиентов либо
// полностью снимает её (пустой набор). Идемпотентно: каждый запуск заканчивается
// ровно одним набором qdisc/классов/фильтров (del+add — измеренная механика).
//
// Ошибка ErrNoInterface — awg0 отсутствует (строить не на чем); остальные —
// сбой команд. Вызывается на старте/из hook'а AfterRestart и как ремонт после
// точечного сбоя.
func (m *Manager) Restore(ctx context.Context, clients []Client) error {
	dl, ul := split(clients)
	if len(dl) == 0 && len(ul) == 0 {
		return m.teardown(ctx)
	}
	if _, err := m.run(ctx, "iface_probe", "ip", "link", "show", "dev", m.iface); err != nil {
		if errors.Is(err, ErrUnavailable) {
			return err
		}
		return fmt.Errorf("%w: %s", ErrNoInterface, m.iface)
	}

	if len(ul) > 0 {
		if err := m.ensureIFB(ctx); err != nil {
			return err
		}
	}

	// Download: HTB-корень awg0 (del+add — replace для HTB не работает).
	m.ignore(ctx, "tc", "qdisc", "del", "dev", m.iface, "root")
	if len(dl) > 0 {
		if _, err := m.run(ctx, "qdisc_add", "tc", "qdisc", "add",
			"dev", m.iface, "root", "handle", Handle, "htb"); err != nil {
			return err
		}
		for _, c := range dl {
			if err := m.addClass(ctx, m.iface, c.Minor, c.DownMbps); err != nil {
				return err
			}
			if err := m.addClassifyFilter(ctx, m.iface, "dst", c); err != nil {
				return err
			}
		}
	}

	// Upload: ingress awg0 + per-client redirect → IFB → классы на IFB.
	m.ignore(ctx, "tc", "qdisc", "del", "dev", m.iface, "ingress")
	if len(ul) > 0 {
		if _, err := m.run(ctx, "ingress_add", "tc", "qdisc", "add",
			"dev", m.iface, "ingress"); err != nil {
			return err
		}
		m.ignore(ctx, "tc", "qdisc", "del", "dev", m.ifb, "root")
		if _, err := m.run(ctx, "ifb_qdisc_add", "tc", "qdisc", "add",
			"dev", m.ifb, "root", "handle", Handle, "htb"); err != nil {
			return err
		}
		for _, c := range ul {
			if err := m.addRedirect(ctx, c); err != nil {
				return err
			}
			if err := m.addClass(ctx, m.ifb, c.Minor, c.UpMbps); err != nil {
				return err
			}
			if err := m.addClassifyFilter(ctx, m.ifb, "src", c); err != nil {
				return err
			}
		}
	} else {
		// Нет upload-лимитов — лишние qdisc и IFB снимаются (IFB инертен без
		// redirect, но полное снятие убирает и его).
		m.ignore(ctx, "ip", "link", "del", "dev", m.ifb)
	}
	return nil
}

// teardown — полное снятие при пустом наборе: qdisc awg0, ingress, устройство IFB.
func (m *Manager) teardown(ctx context.Context) error {
	m.ignore(ctx, "tc", "qdisc", "del", "dev", m.iface, "root")
	m.ignore(ctx, "tc", "qdisc", "del", "dev", m.iface, "ingress")
	m.ignore(ctx, "ip", "link", "del", "dev", m.ifb)
	return nil
}

// ---------- точечное применение ----------

// ApplyClient приводит состояние ОДНОГО клиента к его лимитам: снятие текущих
// классов/фильтров (идемпотентно, фильтр → класс) и надевание нужных. Чужие
// классы не трогаются; каркас (HTB/ingress/IFB) должен существовать — иначе
// add отказывает и вызывающий делает полный Restore (ремонт).
//
// Механизм изменения ставки — del+add класса (предложенный ТЗ вариант): ставка
// обновляется без пересоздания клиента (pubkey/.conf не трогаются), воздействие
// ограничено одним клиентом (~одна серия exec), дубли невозможны (del первым).
func (m *Manager) ApplyClient(ctx context.Context, c Client) error {
	m.RemoveClient(ctx, c.Minor)

	if c.DownMbps > 0 {
		if err := m.addClass(ctx, m.iface, c.Minor, c.DownMbps); err != nil {
			return err
		}
		if err := m.addClassifyFilter(ctx, m.iface, "dst", c); err != nil {
			return err
		}
	}
	if c.UpMbps > 0 {
		if err := m.addRedirect(ctx, c); err != nil {
			return err
		}
		if err := m.addClass(ctx, m.ifb, c.Minor, c.UpMbps); err != nil {
			return err
		}
		if err := m.addClassifyFilter(ctx, m.ifb, "src", c); err != nil {
			return err
		}
	}
	return nil
}

// RemoveClient снимает классы/фильтры клиента с обоих направлений. Идемпотентно
// (отсутствие объектов — норма): применяется при выключении/удалении клиента и
// перед сменой ставки.
func (m *Manager) RemoveClient(ctx context.Context, minor uint32) {
	m.delFilter(ctx, m.iface, minor) // фильтр ДО класса (класс «in use»)
	m.delClass(ctx, m.iface, minor)
	m.delRedirect(ctx, minor)
	m.delFilter(ctx, m.ifb, minor)
	m.delClass(ctx, m.ifb, minor)
}

// ---------- опрос состояния ----------

// State — фактическое состояние цепочки (множества minor).
type State struct {
	// Probed — опрос прошёл (tc доступен, awg0 существует): без него выводов
	// о цепочке не делается (отсутствие опроса ≠ отсутствие состояния, §3.4).
	Probed     bool
	HTBRoot    bool            // корневой HTB на awg0
	Ingress    bool            // ingress qdisc на awg0
	IFBPresent bool            // устройство IFB существует
	Redirects  map[uint32]bool // ingress-фильтры mirred
	DLClasses  map[uint32]bool // классы awg0 (Download)
	DLFilters  map[uint32]bool // классифицирующие фильтры awg0
	ULClasses  map[uint32]bool // классы IFB (Upload)
	ULFilters  map[uint32]bool // классифицирующие фильтры IFB
}

// Probe опрашивает цепочку. Ошибка — опрос недоступен (ErrNoInterface при
// отсутствии awg0, ErrUnavailable при недоступности утилит); вызывающий в этом
// случае НЕ делает выводов о состоянии.
func (m *Manager) Probe(ctx context.Context) (State, error) {
	st := State{
		Redirects: map[uint32]bool{}, DLClasses: map[uint32]bool{},
		DLFilters: map[uint32]bool{}, ULClasses: map[uint32]bool{},
		ULFilters: map[uint32]bool{},
	}
	out, err := m.run(ctx, "qdisc_probe", "tc", "qdisc", "show", "dev", m.iface)
	if err != nil {
		if errors.Is(err, ErrUnavailable) {
			return State{}, err
		}
		return State{}, fmt.Errorf("%w: %s", ErrNoInterface, m.iface)
	}
	st.Probed = true
	st.HTBRoot, st.Ingress = parseQdiscs(string(out))

	if st.Ingress {
		out, err := m.run(ctx, "redirect_probe", "tc", "filter", "show",
			"dev", m.iface, "parent", "ffff:")
		if err != nil {
			return State{}, fmt.Errorf("redirect_probe: %w", err)
		}
		st.Redirects = parseFilterMinors(string(out))
	}
	if st.HTBRoot {
		out, err := m.run(ctx, "class_probe", "tc", "class", "show", "dev", m.iface)
		if err != nil {
			return State{}, fmt.Errorf("class_probe: %w", err)
		}
		st.DLClasses = parseClassMinors(string(out))

		out, err = m.run(ctx, "filter_probe", "tc", "filter", "show",
			"dev", m.iface, "parent", Handle)
		if err != nil {
			return State{}, fmt.Errorf("filter_probe: %w", err)
		}
		st.DLFilters = parseFilterMinors(string(out))
	}

	// IFB опрашивается отдельно: устройства может не быть (это drift, когда
	// есть upload-лимиты, и норма, когда их нет).
	if out, err := m.run(ctx, "ifb_class_probe", "tc", "class", "show", "dev", m.ifb); err == nil {
		st.IFBPresent = true
		st.ULClasses = parseClassMinors(string(out))
		if out, err := m.run(ctx, "ifb_filter_probe", "tc", "filter", "show",
			"dev", m.ifb, "parent", Handle); err == nil {
			st.ULFilters = parseFilterMinors(string(out))
		}
	}
	return st, nil
}

// Skeleton — каркас цепочки соответствует ожидаемому набору (нужен qdisc/
// ingress/IFB ровно тогда, когда есть клиенты с этим направлением). Полноту по
// клиентам проверяет Matches.
func (st State) Skeleton(dlAny, ulAny bool) bool {
	if !st.Probed {
		return false
	}
	if dlAny != st.HTBRoot {
		return false
	}
	if ulAny != (st.Ingress && st.IFBPresent) {
		return false
	}
	return true
}

// Matches — полное соответствие фактического состояния ожидаемому (сверка на
// тике, §6.4). reason — языко-нейтральная причина первого расхождения (для
// лога), пустая при совпадении.
func (st State) Matches(clients []Client) (bool, string) {
	if !st.Probed {
		return false, "probe_unavailable"
	}
	dl, ul := split(clients)
	if !st.Skeleton(len(dl) > 0, len(ul) > 0) {
		if st.HTBRoot != (len(dl) > 0) {
			return false, "htb_root"
		}
		return false, "chain_skeleton"
	}
	if !sameSet(st.Redirects, minorsOf(ul)) {
		return false, "redirects"
	}
	if !sameSet(st.DLClasses, minorsOf(dl)) || !sameSet(st.DLFilters, minorsOf(dl)) {
		return false, "download_classes"
	}
	if !sameSet(st.ULClasses, minorsOf(ul)) || !sameSet(st.ULFilters, minorsOf(ul)) {
		return false, "upload_classes"
	}
	return true, ""
}

func minorsOf(clients []Client) map[uint32]bool {
	m := make(map[uint32]bool, len(clients))
	for _, c := range clients {
		m[c.Minor] = true
	}
	return m
}

func sameSet(a, b map[uint32]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// ---------- парсинг вывода tc ----------

// parseQdiscs — строки `tc qdisc show dev X`:
//
//	qdisc htb 1: root refcnt 2 r2q 10 default 0 …
//	qdisc ingress ffff: parent ffff:fff1 ----------------
func parseQdiscs(out string) (htb, ingress bool) {
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[0] != "qdisc" {
			continue
		}
		switch {
		case f[1] == "htb" && f[2] == Handle:
			htb = true
		case f[1] == "ingress":
			ingress = true
		}
	}
	return htb, ingress
}

// parseClassMinors — строки `tc class show dev X`: «class htb 1:20 root …».
func parseClassMinors(out string) map[uint32]bool {
	m := map[uint32]bool{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[0] != "class" || f[1] != "htb" {
			continue
		}
		if minor, ok := parseClassID(f[2]); ok {
			m[minor] = true
		}
	}
	return m
}

// parseFilterMinors — строки `tc filter show`: «… fh 800::20 order …».
// Токен вида «fh 800:» (заголовок hash-таблицы) не является фильтром.
func parseFilterMinors(out string) map[uint32]bool {
	m := map[uint32]bool{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		for i := 0; i+1 < len(f); i++ {
			if f[i] != "fh" || !strings.Contains(f[i+1], "::") {
				continue
			}
			if minor, ok := parseNodeID(f[i+1]); ok {
				m[minor] = true
			}
		}
	}
	return m
}

// parseClassID — «1:20» → 0x20; чужой major или битый формат → false.
func parseClassID(id string) (uint32, bool) {
	major, minor, ok := strings.Cut(id, ":")
	if !ok || major != Handle[:len(Handle)-1] {
		return 0, false
	}
	v, err := strconv.ParseUint(minor, 16, 32)
	if err != nil || v == 0 {
		return 0, false
	}
	return uint32(v), true
}

// parseNodeID — «800::20» → 0x20 (nodeid 12 бит).
func parseNodeID(h string) (uint32, bool) {
	_, node, ok := strings.Cut(h, "::")
	if !ok || node == "" {
		return 0, false
	}
	v, err := strconv.ParseUint(node, 16, 32)
	if err != nil || v == 0 || v > 0xFFF {
		return 0, false
	}
	return uint32(v), true
}
