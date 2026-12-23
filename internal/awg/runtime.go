package awg

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Права файлов состояния AWG (отклонение от upstream 0644 — §7.5, см.
// docs/integration-decisions.md §2 №9).
const filePerm os.FileMode = 0600

// Имена файлов ключей сервера в каталоге состояния (configure_container.sh:4-10).
const (
	ServerPrivateKeyFile = "wireguard_server_private_key.key"
	ServerPublicKeyFile  = "wireguard_server_public_key.key"
	ServerPSKFile        = "wireguard_psk.key"
)

// keyLen — длина base64-представления 32-байтового X25519-ключа/PSK (44 символа).
const keyLen = 44

// Runner — шов исполнения внешних команд (awg / bash). В тестах подменяется
// фейком (internal/awg/awgtest), в e2e — живой awg.
//
// Инвариант безопасности (ТЗ §13): stdout команды genkey/pubkey/genpsk и
// `awg show` содержит секреты, поэтому он НИКОГДА не попадает ни в ошибки, ни в
// логи — возвращается вызывающему как значение, ошибка же несёт только имя
// команды/операции и (усечённую) строку stderr.
type Runner interface {
	// Output выполняет name args… с необязательным stdin и возвращает stdout.
	Output(ctx context.Context, stdin, name string, args ...string) ([]byte, error)
}

// ExecRunner — боевая реализация на os/exec.
type ExecRunner struct{}

func (ExecRunner) Output(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		// stderr утилит awg не содержит ключей (ключи идут в stdout), поэтому
		// первая строка безопасна и нужна для диагностики (ТЗ §13).
		return nil, &CommandError{
			Command: name + " " + strings.Join(args, " "),
			Stderr:  firstLine(stderr.String()),
			Err:     err,
		}
	}
	return out, nil
}

// CommandError is a failed runner command with the command identity and stderr
// kept separately from the formatted message: callers classify known
// environment states (e.g. a confirmed absent interface) without parsing text.
// Secrets never enter Stderr: awg keys go to stdout.
type CommandError struct {
	Command string // command name and arguments, space-joined
	Stderr  string // first stderr line, trimmed and truncated
	Err     error  // underlying failure (exit status, context error)
}

func (e *CommandError) Error() string {
	if e.Stderr == "" {
		return fmt.Sprintf("%s: %v", e.Command, e.Err)
	}
	return fmt.Sprintf("%s: %s: %v", e.Command, e.Stderr, e.Err)
}

// Unwrap exposes the underlying exit/context error.
func (e *CommandError) Unwrap() error { return e.Err }

// firstLine — первая строка stderr, усечённая (без переводов строк).
func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	if len(line) > 200 {
		line = line[:200] + "…"
	}
	return line
}

// Runtime — официальные механизмы работы с awg: генерация ключей, применение
// конфигурации, read-only опрос состояния.
//
// Протокол применения (инвариант A7): транзакция store НЕ удерживается через
// exec — сначала атомарная запись conf (Conf.Save), затем SyncConf, затем
// commit store; сбой лечится компенсацией (перезапись исходных байт) и, при её
// неудаче, реконсиляцией (см. internal/clients).
type Runtime struct {
	Runner   Runner
	Iface    string // awg0
	ConfPath string // /opt/amnezia/awg/awg0.conf
	DataRoot string // каталог состояния (awg0.conf, *.key)
}

// NewRuntime собирает Runtime с боевым exec-исполнителем.
func NewRuntime(dataRoot string) *Runtime {
	return &Runtime{
		Runner:   ExecRunner{},
		Iface:    DefaultInterface,
		ConfPath: filepath.Join(dataRoot, DefaultInterface+".conf"),
		DataRoot: dataRoot,
	}
}

func (r *Runtime) runner() Runner {
	if r.Runner != nil {
		return r.Runner
	}
	return ExecRunner{}
}

// KeyPair — сгенерированная пара ключей клиента.
type KeyPair struct {
	PrivateKey string
	PublicKey  string
}

// GenerateClientKeys — официальная генерация: `awg genkey` → `awg pubkey`
// (приватный ключ по stdin). Значения не логируются. PSK панель НЕ генерирует:
// он единый серверский и создаётся официальным configure_container.sh через
// `awg genpsk` при инициализации (см. ServerPSK).
func (r *Runtime) GenerateClientKeys(ctx context.Context) (KeyPair, error) {
	priv, err := r.keyCommand(ctx, []string{"genkey"}, "")
	if err != nil {
		return KeyPair{}, err
	}
	pub, err := r.keyCommand(ctx, []string{"pubkey"}, priv+"\n")
	if err != nil {
		return KeyPair{}, err
	}
	return KeyPair{PrivateKey: priv, PublicKey: pub}, nil
}

// GeneratePSK — официальная генерация PSK: `awg genpsk`.
//
// Метод оставлен для инициализирующих инструментов; сервис клиентов его НЕ
// использует (единый серверский PSK — ServerPSK).
func (r *Runtime) GeneratePSK(ctx context.Context) (string, error) {
	return r.keyCommand(ctx, []string{"genpsk"}, "")
}

// keyCommand выполняет awg-команду генерации и валидирует результат как
// 32-байтовый ключ в base64 (ловит мусор/шум в stdout, не логирует его).
// Сбой команды/валидации — environment-класс ErrKeygen (пакет 6.1d): UI
// отвечает переводимым err.keygen, а не голым 500; причина остаётся в цепочке
// для лога.
func (r *Runtime) keyCommand(ctx context.Context, args []string, stdin string) (string, error) {
	out, err := r.runner().Output(ctx, stdin, "awg", args...)
	if err != nil {
		return "", fmt.Errorf("awg %s: %w: %w", args[0], ErrKeygen, err)
	}
	key := strings.TrimSpace(string(out))
	if err := validateKey(key); err != nil {
		return "", fmt.Errorf("awg %s: %w: %w", args[0], ErrKeygen, err)
	}
	return key, nil
}

func validateKey(key string) error {
	if len(key) != keyLen {
		return fmt.Errorf("key: unexpected length %d", len(key))
	}
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(raw) != 32 {
		return fmt.Errorf("key: not a base64 X25519 key")
	}
	return nil
}

// SyncConf применяет конфигурацию официальным механизмом (upstream:
// wireguardConfigurator.cpp:199-200):
//
//	bash -c 'awg syncconf awg0 <(awg-quick strip /opt/amnezia/awg/awg0.conf)'
func (r *Runtime) SyncConf(ctx context.Context) error {
	script := fmt.Sprintf("awg syncconf %s <(awg-quick strip %s)", r.Iface, r.ConfPath)
	if _, err := r.runner().Output(ctx, "", "bash", "-c", script); err != nil {
		return fmt.Errorf("syncconf: %w", err)
	}
	return nil
}

// ServerPublicKey / ServerPSK — чтение файлов ключей сервера
// (configure_container.sh). Значения секретны только для PSK/приватного ключа:
// публичный ключ не секрет, но в логи не пишутся ни один из них (ТЗ §13).
func (r *Runtime) ServerPublicKey() (string, error) {
	return r.readKeyFile(ServerPublicKeyFile)
}

func (r *Runtime) ServerPSK() (string, error) {
	return r.readKeyFile(ServerPSKFile)
}

// readKeyFile — чтение серверного файла ключа. Отказ (файл отсутствует,
// нечитаем или содержит не ключ) — environment-класс ErrServerKeysMissing
// (пакет 6.1d): операция явно отказывает переводимым err.server_keys_missing;
// путь файла остаётся только в цепочке для лога (ТЗ §13).
func (r *Runtime) readKeyFile(name string) (string, error) {
	path := filepath.Join(r.DataRoot, name)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("awg: read key file %s: %w: %w", path, ErrServerKeysMissing, err)
	}
	key := strings.TrimSpace(string(data))
	if err := validateKey(key); err != nil {
		return "", fmt.Errorf("awg: key file %s: %w: %w", path, ErrServerKeysMissing, err)
	}
	return key, nil
}

// PeerStatus — read-only статус peer из `awg show` (источник истины — сам AWG,
// ТЗ §3.4/§4.2). Из store НЕ выводится ничего, кроме принадлежности к клиенту
// (сопоставление по PublicKey выполняет вызывающий).
type PeerStatus struct {
	PublicKey    string
	Endpoint     string
	AllowedIPs   string
	HandshakeAgo time.Duration // 0 — рукопожатия не было
	HandshakeOK  bool          // строка handshake присутствовала и распарсилась
	// RXBytes/TXBytes — точные счётчики `awg show <iface> transfer`
	// (ТЗ §6.3): RXBytes = received (получено интерфейсом), TXBytes = sent
	// (отправлено интерфейсом). Направления подписаны нейтрально, с точки
	// зрения интерфейса awg0: для CLIENTа эти значения означают обратное
	// (download клиента = RX сервера). Семантика Upload/Download для quota
	// остаётся открытой (ТЗ §16.4) — панель НЕ инвертирует значения молча
	// (upstream-парсер usersController.cpp:169-177 перекраивает направления
	// в клиентскую перспективу; здесь этого нет).
	RXBytes    uint64
	TXBytes    uint64
	CountersOK bool // счётчики получены (команда transfer успешна)
	// RateCountersOK means this peer had one unambiguous, well-formed transfer row.
	RateCountersOK bool
}

// RuntimeStatus — результат опроса одного интерфейса.
type RuntimeStatus struct {
	Peers []PeerStatus
	// RatePeers preserves valid transfer rows independently of show-all
	// membership. It is evidence for rates only, never accounting updates.
	RatePeers         []PeerStatus
	CountersKnown     bool // команда `awg show <iface> transfer` успешна
	RateCountersKnown bool // transfer содержит ровно полное множество peers из show all
}

// Status выполняет `awg show all` (структура/endpoint/handshake) и
// `awg show <iface> transfer` (точные счётчики), объединяя по PublicKey.
// Отсутствие интерфейса/awg — ошибка вызывающего (не паника и не пустая
// «правда»: панель не выдаёт отсутствие опроса за отсутствие peer).
func (r *Runtime) Status(ctx context.Context) (RuntimeStatus, error) {
	show, err := r.runner().Output(ctx, "", "awg", "show", "all")
	if err != nil {
		return RuntimeStatus{}, fmt.Errorf("awg show all: %w", err)
	}
	peers, peersIntact, err := parseShowAll(string(show), r.Iface)
	if err != nil {
		return RuntimeStatus{}, err
	}

	st := RuntimeStatus{Peers: peers}
	out, err := r.runner().Output(ctx, "", "awg", "show", r.Iface, "transfer")
	if err != nil {
		// Счётчики — отдельная опция: их недоступность не отменяет
		// endpoint/handshake, но помечается явно.
		return st, nil
	}
	counters, invalid, intact := parseTransfer(string(out))
	complete := peersIntact && intact && len(counters) == len(st.Peers)
	st.RatePeers = make([]PeerStatus, 0, len(counters))
	for key, count := range counters {
		st.RatePeers = append(st.RatePeers, PeerStatus{
			PublicKey: key, RXBytes: count.rx, TXBytes: count.tx,
			CountersOK: true, RateCountersOK: !invalid[key],
		})
		if invalid[key] {
			complete = false
		}
	}
	for key := range invalid {
		if _, hasCounters := counters[key]; !hasCounters {
			st.RatePeers = append(st.RatePeers, PeerStatus{PublicKey: key})
		}
	}
	peerCounts := make(map[string]int, len(st.Peers))
	for _, peer := range st.Peers {
		peerCounts[peer.PublicKey]++
	}
	for i := range st.RatePeers {
		if peerCounts[st.RatePeers[i].PublicKey] > 1 {
			st.RatePeers[i].RateCountersOK = false
		}
	}
	for i := range st.Peers {
		if c, ok := counters[st.Peers[i].PublicKey]; ok {
			st.Peers[i].RXBytes = c.rx
			st.Peers[i].TXBytes = c.tx
			st.Peers[i].CountersOK = true
		} else {
			complete = false
		}
		st.Peers[i].RateCountersOK = st.Peers[i].CountersOK &&
			!invalid[st.Peers[i].PublicKey] && peerCounts[st.Peers[i].PublicKey] == 1
		if !st.Peers[i].RateCountersOK {
			complete = false
		}
	}
	st.RateCountersKnown = complete
	st.CountersKnown = true
	return st, nil
}

// parseShowAll разбирает вывод `awg show all` и оставляет только интерфейс iface.
//
// Формат (wg(8)): "interface: awg0" → блоки "peer: <pub>" с полями
// "endpoint:", "allowed ips:", "latest handshake: … ago", "transfer: …".
// Вывод НЕ логируется целиком: он содержит private key интерфейса.
func parseShowAll(out, iface string) ([]PeerStatus, bool, error) {
	var (
		peers      []PeerStatus
		cur        *PeerStatus
		curIface   string
		haveIface  bool
		targetSeen bool
		intact     bool
	)
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		trimmed := strings.TrimSpace(line)
		switch {
		case !isIndented(line) && strings.HasPrefix(trimmed, "interface:"):
			name := strings.TrimSpace(strings.TrimPrefix(trimmed, "interface:"))
			curIface, haveIface = name, true
			if name == iface && !targetSeen {
				targetSeen = true
				intact = true
			}
			cur = nil
		case !isIndented(line) && strings.HasPrefix(trimmed, "peer:"):
			pub := strings.TrimSpace(strings.TrimPrefix(trimmed, "peer:"))
			if haveIface && curIface == iface && pub != "" {
				peers = append(peers, PeerStatus{PublicKey: pub})
				cur = &peers[len(peers)-1]
			} else {
				if haveIface && curIface == iface {
					intact = false
				}
				cur = nil
			}
		case cur == nil:
			continue
		case strings.HasPrefix(trimmed, "endpoint:"):
			cur.Endpoint = strings.TrimSpace(strings.TrimPrefix(trimmed, "endpoint:"))
		case strings.HasPrefix(trimmed, "allowed ips:"):
			cur.AllowedIPs = strings.TrimSpace(strings.TrimPrefix(trimmed, "allowed ips:"))
		case strings.HasPrefix(trimmed, "latest handshake:"):
			raw := strings.TrimSpace(strings.TrimPrefix(trimmed, "latest handshake:"))
			ago, ok := parseHandshake(raw)
			cur.HandshakeAgo, cur.HandshakeOK = ago, ok
		}
	}
	if !haveIface && strings.TrimSpace(out) != "" {
		return nil, false, fmt.Errorf("awg show all: unexpected output layout")
	}
	return peers, intact, nil
}

func isIndented(line string) bool {
	return len(line) > 0 && (line[0] == ' ' || line[0] == '\t')
}

// parseHandshake парсит «34 seconds ago» / «2 minutes, 3 seconds ago» /
// «1 day, 2 hours, 3 minutes, 4 seconds ago». «none»/отсутствие — ok=false.
func parseHandshake(raw string) (time.Duration, bool) {
	raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), " ago"))
	if raw == "" || raw == "none" || raw == "(none)" {
		return 0, false
	}
	var total time.Duration
	seen := false
	for _, part := range strings.Split(raw, ",") {
		fields := strings.Fields(strings.TrimSpace(part))
		if len(fields) != 2 {
			return 0, false
		}
		n, err := strconv.Atoi(fields[0])
		if err != nil || n < 0 {
			return 0, false
		}
		unit := strings.TrimSuffix(fields[1], "s") // seconds → second
		var d time.Duration
		switch unit {
		case "second":
			d = time.Second
		case "minute":
			d = time.Minute
		case "hour":
			d = time.Hour
		case "day":
			d = 24 * time.Hour
		default:
			return 0, false
		}
		total += d * time.Duration(n)
		seen = true
	}
	if !seen {
		return 0, false
	}
	return total, true
}

type transferCount struct{ rx, tx uint64 }

// parseTransfer — `awg show <iface> transfer`: "<pub>\t<received>\t<sent>".
func parseTransfer(out string) (map[string]transferCount, map[string]bool, bool) {
	counters := make(map[string]transferCount)
	invalid := make(map[string]bool)
	intact := true
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(fields) != 3 || fields[0] == "" {
			intact = false
			if len(fields) > 0 && fields[0] != "" {
				invalid[fields[0]] = true
			}
			continue
		}
		rx, err1 := strconv.ParseUint(fields[1], 10, 64)
		tx, err2 := strconv.ParseUint(fields[2], 10, 64)
		if err1 != nil || err2 != nil {
			intact = false
			invalid[fields[0]] = true
			continue
		}
		if _, exists := counters[fields[0]]; exists {
			intact = false
			invalid[fields[0]] = true
		}
		counters[fields[0]] = transferCount{rx: rx, tx: tx}
	}
	return counters, invalid, intact
}
