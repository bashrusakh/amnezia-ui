// Package tctest — тестовый исполнитель tc.Runner: модель устройств/ qdisc /
// классов / фильтров с измеренной семантикой дублей (24.11.2026):
//
//   - `class add`/`qdisc add` на дубле → отказ;
//   - `filter add` с ЯВНЫМ handle на дубле → отказ, без handle — молчаливая
//     копия (наш код handle всегда задаёт);
//   - `class del` при привязанном фильтре → отказ «HTB class in use»
//     (фильтр обязан уходить первым);
//   - отсутствующее устройство → отказ всех команд dev=<X>;
//   - `filter show`/`class show` при живом устройстве без qdisc → пустой
//     успешный ответ; на отсутствующем устройстве → отказ;
//   - del отсутствующего объекта → отказ (в коде игнорируется).
//
// Фейк записывает все вызовы (Calls/CommandLog) и умеет падать по команде
// (Fail). В боевом бинаре не участвует.
package tctest

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Call — записанный вызов Runner.Output.
type Call struct {
	Stdin string
	Name  string
	Args  []string
}

// KeyOf — ключ команды для Fail (name + args через пробел).
func KeyOf(name string, args ...string) string {
	return name + " " + strings.Join(args, " ")
}

// Cmd — строковое представление вызова (для CommandLog/ассертов).
func (c Call) Cmd() string { return KeyOf(c.Name, c.Args...) }

type filter struct {
	flowid   uint32 // 0 — action-фильтр (mirred) без класса
	dir      string // dst | src
	ip       string
	redirect bool
}

type device struct {
	present    bool
	up         bool
	txqueuelen int
	htb        bool
	ingress    bool
	classes    map[uint32]string            // minor → rate ("5mbit")
	filters    map[string]map[uint32]filter // parent ("1:" | "ffff:") → minor → фильтр
}

// Fake — модель tc/ip для тестов (безопасна для параллельных горутин).
type Fake struct {
	mu      sync.Mutex
	Calls   []Call
	Fail    map[string]error
	devices map[string]*device
}

// New — пустая модель: устройств нет, все команды успешны.
func New() *Fake {
	return &Fake{Fail: map[string]error{}, devices: map[string]*device{}}
}

// SeedLink — устройство уже существует (например, awg0 поднят awg-quick).
func (f *Fake) SeedLink(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.dev(name)
	d.present = true // присутствие без qdisc — как сразу после ip link up
}

// SeedHTB — устройство существует с корневым HTB (для тестов сверки).
func (f *Fake) SeedHTB(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.dev(name)
	d.present = true
	d.htb = true
}

func (f *Fake) dev(name string) *device {
	d, ok := f.devices[name]
	if !ok {
		d = &device{
			txqueuelen: 1000,
			classes:    map[uint32]string{},
			filters:    map[string]map[uint32]filter{"1:": {}, "ffff:": {}},
		}
		f.devices[name] = d
	}
	return d
}

func (f *Fake) absent(name string) error {
	return fmt.Errorf(`%s: Cannot find device "%s": exit status 1`, name, name)
}

// Output — реализация tc.Runner.
func (f *Fake) Output(_ context.Context, stdin, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	call := Call{Stdin: stdin, Name: name, Args: append([]string(nil), args...)}
	f.Calls = append(f.Calls, call)
	if err := f.Fail[call.Cmd()]; err != nil {
		return nil, err
	}
	if name == "ip" {
		return f.ip(call)
	}
	if name == "tc" {
		return f.tc(call)
	}
	return nil, nil
}

func (f *Fake) ip(c Call) ([]byte, error) {
	if len(c.Args) < 3 || c.Args[0] != "link" {
		return nil, nil
	}
	verb := c.Args[1]
	// Имя устройства: show/del — «ip link <verb> dev <X>», add/set —
	// «ip link <verb> <X> …» (иначе txqueuelen 200 читался бы как имя).
	nameAt := func() string {
		if verb == "show" || verb == "del" {
			if i := indexOf(c.Args, "dev"); i >= 0 && i+1 < len(c.Args) {
				return c.Args[i+1]
			}
			return ""
		}
		return c.Args[2]
	}
	devByName := func(name string) (*device, error) {
		d, ok := f.devices[name]
		if !ok || !d.present {
			return nil, f.absent(name)
		}
		return d, nil
	}

	switch verb {
	case "show":
		if _, err := devByName(nameAt()); err != nil {
			return nil, err
		}
		return nil, nil
	case "add":
		name := nameAt()
		if d, ok := f.devices[name]; ok && d.present {
			return nil, fmt.Errorf("ip link add %s: File exists", name)
		}
		nd := f.dev(name)
		nd.present = true
		nd.txqueuelen = 32 // дефолт IFB из измерения (прямая очередь 32)
		return nil, nil
	case "set":
		d, err := devByName(nameAt())
		if err != nil {
			return nil, err
		}
		rest := c.Args[3:] // после имени устройства
		if len(rest) == 0 {
			return nil, nil
		}
		switch rest[0] {
		case "up":
			d.up = true
		case "txqueuelen":
			if len(rest) > 1 {
				if n, err := strconv.Atoi(rest[1]); err == nil {
					d.txqueuelen = n
				}
			}
		}
		return nil, nil
	case "del":
		name := nameAt()
		d, ok := f.devices[name]
		if !ok || !d.present {
			return nil, f.absent(name)
		}
		delete(f.devices, name)
		return nil, nil
	}
	return nil, nil
}

func (f *Fake) tc(c Call) ([]byte, error) {
	if len(c.Args) < 3 {
		return nil, nil
	}
	kind := c.Args[0]
	// команда (show|add|del) — последний осмысленный токен перед dev-разбором
	devIdx := indexOf(c.Args, "dev")
	if devIdx < 0 || devIdx+1 >= len(c.Args) {
		return nil, nil
	}
	devName := c.Args[devIdx+1]
	d, ok := f.devices[devName]
	if !ok || !d.present {
		return nil, f.absent(devName)
	}
	verb := c.Args[1]

	switch kind {
	case "qdisc":
		return f.tcQdisc(c, verb, d)
	case "class":
		return f.tcClass(c, verb, d)
	case "filter":
		return f.tcFilter(c, verb, d)
	}
	return nil, nil
}

func (f *Fake) tcQdisc(c Call, verb string, d *device) ([]byte, error) {
	// Целевой qdisc в командах add/del — явный токен root|ingress; у show его нет.
	what := ""
	if indexOf(c.Args, "root") >= 0 {
		what = "root"
	} else if indexOf(c.Args, "ingress") >= 0 {
		what = "ingress"
	}
	switch verb {
	case "show":
		var b strings.Builder
		if d.htb {
			b.WriteString("qdisc htb 1: root refcnt 2 r2q 10 default 0 direct_packets_stat 0 direct_qlen 1000\n")
		}
		if d.ingress {
			b.WriteString("qdisc ingress ffff: parent ffff:fff1 ----------------\n")
		}
		return []byte(b.String()), nil
	case "add":
		switch what {
		case "root":
			if d.htb {
				return nil, fmt.Errorf("tc qdisc add root: File exists")
			}
			d.htb = true
		case "ingress":
			if d.ingress {
				return nil, fmt.Errorf("tc qdisc add ingress: File exists")
			}
			d.ingress = true
		}
		return nil, nil
	case "del":
		switch what {
		case "root":
			if !d.htb {
				return nil, fmt.Errorf("tc qdisc del root: No such file or directory")
			}
			d.htb = false
			d.classes = map[uint32]string{}
			d.filters["1:"] = map[uint32]filter{}
		case "ingress":
			if !d.ingress {
				return nil, fmt.Errorf("tc qdisc del ingress: No such file or directory")
			}
			d.ingress = false
			d.filters["ffff:"] = map[uint32]filter{}
		}
		return nil, nil
	}
	return nil, nil
}

func (f *Fake) tcClass(c Call, verb string, d *device) ([]byte, error) {
	classIdx := indexOf(c.Args, "classid")
	switch verb {
	case "show":
		var b strings.Builder
		for _, minor := range sortedKeys(d.classes) {
			fmt.Fprintf(&b, "class htb 1:%x root prio 0 rate %s ceil %s burst 1600b cburst 1600b\n",
				minor, d.classes[minor], d.classes[minor])
		}
		return []byte(b.String()), nil
	case "add":
		if classIdx < 0 || classIdx+1 >= len(c.Args) {
			return nil, fmt.Errorf("tc class add: missing classid")
		}
		if !d.htb {
			return nil, fmt.Errorf("tc class add: Invalid argument")
		}
		minor, ok := parseMinor(c.Args[classIdx+1])
		if !ok {
			return nil, fmt.Errorf("tc class add: bad classid")
		}
		if _, exists := d.classes[minor]; exists {
			return nil, fmt.Errorf("tc class add: File exists")
		}
		rate := "0"
		if i := indexOf(c.Args, "rate"); i >= 0 && i+1 < len(c.Args) {
			rate = c.Args[i+1]
		}
		d.classes[minor] = rate
		return nil, nil
	case "del":
		if classIdx < 0 || classIdx+1 >= len(c.Args) {
			return nil, fmt.Errorf("tc class del: missing classid")
		}
		minor, ok := parseMinor(c.Args[classIdx+1])
		if !ok {
			return nil, fmt.Errorf("tc class del: bad classid")
		}
		if _, exists := d.classes[minor]; !exists {
			return nil, fmt.Errorf("tc class del: No such file or directory")
		}
		// Класс «in use», пока на него смотрит фильтр корневого qdisc.
		for _, fl := range d.filters["1:"] {
			if fl.flowid == minor {
				return nil, fmt.Errorf("tc class del: HTB class in use")
			}
		}
		delete(d.classes, minor)
		return nil, nil
	}
	return nil, nil
}

func (f *Fake) tcFilter(c Call, verb string, d *device) ([]byte, error) {
	parentIdx := indexOf(c.Args, "parent")
	handleIdx := indexOf(c.Args, "handle")
	parent := "1:"
	if parentIdx >= 0 && parentIdx+1 < len(c.Args) {
		parent = c.Args[parentIdx+1]
	}
	switch verb {
	case "show":
		var b strings.Builder
		if parent == "ffff:" {
			b.WriteString("filter protocol ip pref 1 u32 chain 0 \n")
		} else {
			b.WriteString("filter protocol ip pref 1 u32 chain 0 \n")
			b.WriteString("filter protocol ip pref 1 u32 chain 0 fh 800: ht divisor 1 \n")
		}
		for _, minor := range sortedFilterKeys(d.filters[parent]) {
			fl := d.filters[parent][minor]
			fmt.Fprintf(&b, "filter protocol ip pref 1 u32 chain 0 fh 800::%x order 2 key ht 800 bkt 0 flowid 1:%x not_in_hw \n",
				minor, fl.flowid)
		}
		return []byte(b.String()), nil
	case "add":
		if parent == "1:" && !d.htb {
			return nil, fmt.Errorf("tc filter add: Cannot find device")
		}
		if parent == "ffff:" && !d.ingress {
			return nil, fmt.Errorf("tc filter add: ingress qdisc missing")
		}
		if handleIdx < 0 || handleIdx+1 >= len(c.Args) {
			// без handle kernel молча дублирует — моделируем добавлением
			// с авто-нодой (в коде панели handle всегда задан).
			return nil, nil
		}
		minor, ok := parseHandle(c.Args[handleIdx+1])
		if !ok {
			return nil, fmt.Errorf("tc filter add: bad handle")
		}
		if _, exists := d.filters[parent][minor]; exists {
			return nil, fmt.Errorf("tc filter add: Filter already exists")
		}
		fl := filter{}
		if i := indexOf(c.Args, "flowid"); i >= 0 && i+1 < len(c.Args) {
			if v, ok := parseMinor(c.Args[i+1]); ok {
				fl.flowid = v
			}
		}
		if i := indexOf(c.Args, "match"); i >= 0 && i+3 < len(c.Args) && c.Args[i+1] == "ip" {
			fl.dir, fl.ip = c.Args[i+2], c.Args[i+3]
		}
		fl.redirect = indexOf(c.Args, "action") >= 0
		d.filters[parent][minor] = fl
		return nil, nil
	case "del":
		if handleIdx < 0 || handleIdx+1 >= len(c.Args) {
			// без handle и типа tc удаляет всю prio-цепочку
			d.filters[parent] = map[uint32]filter{}
			return nil, nil
		}
		minor, ok := parseHandle(c.Args[handleIdx+1])
		if !ok {
			return nil, fmt.Errorf("tc filter del: bad handle")
		}
		if _, exists := d.filters[parent][minor]; !exists {
			return nil, fmt.Errorf("tc filter del: Specified filter handle not found")
		}
		delete(d.filters[parent], minor)
		return nil, nil
	}
	return nil, nil
}

// ---------- состояние для ассертов ----------

// Qdisc — присутствует ли qdisc ("htb" | "ingress") на устройстве.
func (f *Fake) Qdisc(dev, kind string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.devices[dev]
	if !ok || !d.present {
		return false
	}
	if kind == "ingress" {
		return d.ingress
	}
	return d.htb
}

// ClassRates — minor → ставка классов устройства (нет устройства → nil).
func (f *Fake) ClassRates(dev string) map[uint32]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.devices[dev]
	if !ok || !d.present {
		return nil
	}
	out := make(map[uint32]string, len(d.classes))
	for k, v := range d.classes {
		out[k] = v
	}
	return out
}

// FilterMinors — отсортированные minor фильтров цепочки parent ("1:" | "ffff:").
func (f *Fake) FilterMinors(dev, parent string) []uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.devices[dev]
	if !ok || !d.present {
		return nil
	}
	return sortedFilterKeys(d.filters[parent])
}

// FilterOf — параметры фильтра (для проверки матча/направления); ok=false, если
// фильтра нет.
func (f *Fake) FilterOf(dev, parent string, minor uint32) (dir, ip string, flowid uint32, redirect, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, exists := f.devices[dev]
	if !exists || !d.present {
		return "", "", 0, false, false
	}
	fl, found := d.filters[parent][minor]
	if !found {
		return "", "", 0, false, false
	}
	return fl.dir, fl.ip, fl.flowid, fl.redirect, true
}

// Link — присутствие устройства, up и txqueuelen (0,0,false — нет устройства).
func (f *Fake) Link(dev string) (present, up bool, txqueuelen int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.devices[dev]
	if !ok || !d.present {
		return false, false, 0
	}
	return true, d.up, d.txqueuelen
}

// CommandLog — все выполненные команды в виде строк (для точных ассертов).
func (f *Fake) CommandLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.Calls))
	for _, c := range f.Calls {
		out = append(out, c.Cmd())
	}
	return out
}

// CountCommand — сколько раз выполнялась команда с данным префиксом
// (например "tc class add dev awg0").
func (f *Fake) CountCommand(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.Calls {
		if strings.HasPrefix(c.Cmd(), prefix) {
			n++
		}
	}
	return n
}

// ResetCalls — очистить журнал вызовов (граница фазы в тесте).
func (f *Fake) ResetCalls() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = nil
}

// ---------- утилиты ----------

func indexOf(args []string, tok string) int {
	for i, a := range args {
		if a == tok {
			return i
		}
	}
	return -1
}

// parseMinor — «1:20» → 0x20.
func parseMinor(id string) (uint32, bool) {
	major, minor, ok := strings.Cut(id, ":")
	if !ok || major != "1" {
		return 0, false
	}
	v, err := strconv.ParseUint(minor, 16, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

// parseHandle — «800::20» → 0x20.
func parseHandle(h string) (uint32, bool) {
	_, node, ok := strings.Cut(h, "::")
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseUint(node, 16, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

func sortedKeys(m map[uint32]string) []uint32 {
	out := make([]uint32, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func sortedFilterKeys(m map[uint32]filter) []uint32 {
	out := make([]uint32, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
