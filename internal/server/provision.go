package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/store"
)

// DefaultDefaultsPath — baked-путь значений подстановки в образе
// (Dockerfile: deploy/awg-defaults.env → /opt/amnezia/awg-defaults.env).
// Значения читаются из этого файла в рантайме: константами не дублируются
// и в бинарь не embed-ятся.
const DefaultDefaultsPath = "/opt/amnezia/awg-defaults.env"

// Ошибки первичной инициализации (WP1: кнопка «Инициализировать»).
var (
	// ErrInitInconsistent — конфига нет, а серверные файлы ключей уже есть:
	// состояние противоречиво, перезапись запрещена (оператор должен
	// разобраться или восстановить из бэкапа).
	ErrInitInconsistent = errors.New("server: server key files exist without awg0.conf (inconsistent state)")
	// ErrInitFailed — известная операционная неудача инициализации
	// (генерация/запись/подъём интерфейса): UI — err.init_failed, если
	// причина не несёт более специфичного класса (err.keygen и т.п.).
	ErrInitFailed = errors.New("server: initialization failed")
)

// InitResult — исход успешного Initialize для выбора flash в HTTP-слое.
type InitResult int

const (
	// InitCreated — конфиг и ключи созданы, интерфейс поднят.
	InitCreated InitResult = iota + 1
	// InitAlreadyInitialized — валидный конфиг и интерфейс уже поднят: no-op.
	InitAlreadyInitialized
	// InitInterfaceUp — валидный конфиг существовал, интерфейс был опущен
	// и поднят вызовом (генерации ключей не было).
	InitInterfaceUp
)

func (r InitResult) String() string {
	switch r {
	case InitCreated:
		return "created"
	case InitAlreadyInitialized:
		return "already_initialized"
	case InitInterfaceUp:
		return "interface_up"
	default:
		return "unknown"
	}
}

// serverKeyFiles — файлы серверных ключей каталога состояния
// (configure_container.sh:4-10): приватный, публичный и PSK.
// HeaderProtectionKey живёт только в awg0.conf (файла нет).
var serverKeyFiles = []string{
	awg.ServerPrivateKeyFile,
	awg.ServerPublicKeyFile,
	awg.ServerPSKFile,
}

// Initialize — первичная инициализация сервера по кнопке в UI: создаёт
// awg0.conf и серверные ключи из baked-дефолтов (зеркало официального
// configure_container.sh:13-42 + sed-отбрасывания пустых строк), затем
// поднимает интерфейс. Host-путь scripts/init-container.sh не используется
// и не изменяется: чистая Docker-установка должна доходить сюда из панели.
//
// Матрица состояний (под confMu, снимок согласован):
//
//   - конфига нет, ключей нет → валидация порта/адреса/Advanced ДО
//     генерации; все секреты генерируются в памяти; ключи пишутся атомарно
//     (0600), конфиг — последним; затем InterfaceUp и after-restart hook
//     (best-effort). Сбой keygen — ни одного файла; сбой записи ключей
//     посередине — откат переименованных в этой попытке; сбой InterfaceUp
//     после записи — конфиг остаётся, повтор только поднимает интерфейс.
//   - конфиг валиден, интерфейс поднят → no-op без генерации.
//   - конфиг валиден, интерфейс опущен → только InterfaceUp (+hook).
//   - конфига нет, ключи есть → ErrInitInconsistent без перезаписи.
//   - конфиг malformed → отказ без перезаписи (цепочка awg.ErrConfFormat).
//
// ValidateBasic целиком не применяется: политика подсети (subnet-lock)
// неприменима к первичному конфигу. Значения секретов в ошибки/логи не
// попадают (§13).
func (s *Service) Initialize(ctx context.Context, listenPort string) (InitResult, error) {
	s.confMu.Lock()
	defer s.confMu.Unlock()

	port := strings.TrimSpace(listenPort)

	conf, err := s.loadConfOnly()
	if err == nil {
		if s.interfaceUpConfirmed(ctx) {
			return InitAlreadyInitialized, nil
		}
		if uerr := s.rt.InterfaceUp(ctx); uerr != nil {
			return 0, s.initFail("init_interface_up", uerr)
		}
		s.runAfterRestartHook(ctx)
		detail := strings.TrimSpace(conf.InterfaceParams()["ListenPort"])
		s.emit(store.Event{
			Type:     store.EventServerInitialized,
			Severity: store.SeverityInfo,
			Detail:   detail,
		})
		s.log.Info("server initialized (interface up)",
			"component", "server", "operation", "init", "result", "ok",
			"listen_port", detail)
		return InitInterfaceUp, nil
	}
	if !errors.Is(err, ErrNoConfig) {
		// Malformed или нечитаемый конфиг: перезапись запрещена.
		op := "init_conf_read"
		if errors.Is(err, awg.ErrConfFormat) {
			op = "init_conf_format"
		}
		return 0, s.initFail(op, err)
	}

	// Конфига нет: ключи обязаны отсутствовать.
	dataDir := s.dataDir()
	for _, name := range serverKeyFiles {
		if keyFilePresent(filepath.Join(dataDir, name)) {
			s.log.Warn("initialization refused: server key files exist without config",
				"component", "server", "operation", "init", "result", "warn",
				"file", name)
			return 0, ErrInitInconsistent
		}
	}

	defaults, derr := s.loadDefaults()
	if derr != nil {
		return 0, s.initFail("init_defaults", derr)
	}

	// Валидация ДО генерации: порт пользователя, разбираемость адреса из
	// дефолтов и Advanced объединённого состояния (target=target, HPK задан).
	if !validPort(port) {
		return 0, fieldErrs(FieldListenPort, CodePort)
	}
	address := defaults["AWG_SUBNET_IP"] + "/" + defaults["WIREGUARD_SUBNET_CIDR"]
	if _, ok := parseIPv4Prefix(address); !ok {
		return 0, fieldErrs(FieldAddress, CodeAddress)
	}
	target := advancedFromDefaults(defaults)
	if verrs := ValidateAdvanced(target, target, true); len(verrs) > 0 {
		return 0, verrs
	}

	// Все секреты — в памяти: при сбое генерации файлов не возникает.
	pair, gerr := s.rt.GenerateClientKeys(ctx)
	if gerr != nil {
		return 0, s.initFail("init_keygen", gerr)
	}
	psk, gerr := s.rt.GeneratePSK(ctx)
	if gerr != nil {
		return 0, s.initFail("init_keygen", gerr)
	}
	hpk, gerr := s.rt.GenerateHPK(ctx)
	if gerr != nil {
		return 0, s.initFail("init_keygen", gerr)
	}

	rendered := renderInitConf(defaults, address, port, pair.PrivateKey, hpk)
	parsed, perr := awg.ParseConf([]byte(rendered))
	if perr != nil {
		return 0, s.initFail("init_conf_render", perr)
	}

	confDir := filepath.Dir(s.confPath)
	if err := os.MkdirAll(confDir, 0o700); err != nil {
		return 0, s.initFail("init_write", err)
	}
	if dataDir != confDir {
		if err := os.MkdirAll(dataDir, 0o700); err != nil {
			return 0, s.initFail("init_write", err)
		}
	}

	// Ключи — первыми (порядок configure_container.sh), конфиг — последним:
	// конфиг без ключей не должен появляться раньше самих ключей.
	keyValues := []struct{ name, value string }{
		{awg.ServerPrivateKeyFile, pair.PrivateKey + "\n"},
		{awg.ServerPublicKeyFile, pair.PublicKey + "\n"},
		{awg.ServerPSKFile, psk + "\n"},
	}
	var written []string
	rollbackKeys := func() {
		for _, p := range written {
			_ = os.Remove(p)
		}
	}
	for _, kv := range keyValues {
		path := filepath.Join(dataDir, kv.name)
		if err := awg.SaveStateFile(path, []byte(kv.value)); err != nil {
			rollbackKeys()
			return 0, s.initFail("init_key_write", err)
		}
		written = append(written, path)
	}
	if err := parsed.Save(s.confPath); err != nil {
		rollbackKeys()
		return 0, s.initFail("init_conf_write", err)
	}

	// Подъём интерфейса: при сбое конфиг и ключи остаются — повторный вызов
	// видит валидный конфиг и выполняет только InterfaceUp.
	if err := s.rt.InterfaceUp(ctx); err != nil {
		return 0, s.initFail("init_interface_up", err)
	}
	s.runAfterRestartHook(ctx)
	s.emit(store.Event{
		Type:     store.EventServerInitialized,
		Severity: store.SeverityInfo,
		Detail:   port,
	})
	s.log.Info("server initialized",
		"component", "server", "operation", "init", "result", "ok",
		"listen_port", port)
	return InitCreated, nil
}

// interfaceUpConfirmed — интерфейс фактически поднят: LinkState опрошен
// успешно и IPv4-адрес присутствует. Ошибка пробы подтверждением не является
// (отсутствие опроса ≠ поднят): вызывающий пробует InterfaceUp.
func (s *Service) interfaceUpConfirmed(ctx context.Context) bool {
	link, err := s.rt.LinkState(ctx)
	if err != nil {
		s.log.Warn("link state probe failed during initialization check",
			"component", "server", "operation", "init", "result", "warn",
			"error", err.Error())
		return false
	}
	return link.Addr != ""
}

// runAfterRestartHook — hook после подъёма интерфейса, best-effort:
// его отказ не откатывает созданный конфиг, но виден событием и логом.
func (s *Service) runAfterRestartHook(ctx context.Context) {
	if s.afterRestartHook == nil {
		return
	}
	if err := s.afterRestartHook(ctx); err != nil {
		s.emit(store.Event{
			Type:     store.EventServerApplyFailed,
			Severity: store.SeverityError,
			Detail:   "after_restart_hook",
		})
		s.log.Error("after-restart hook failed",
			"component", "server", "operation", "init", "result", "error",
			"error", err.Error())
	}
}

// initFail — событие сбоя инициализации + лог (без секретов) и цепочка
// ErrInitFailed/ErrMutationFailed/причина для маппинга в HTTP-слое.
func (s *Service) initFail(op string, cause error) error {
	s.emit(store.Event{
		Type:     store.EventServerApplyFailed,
		Severity: store.SeverityError,
		Detail:   op,
	})
	s.log.Error("server initialization failed",
		"component", "server", "operation", op, "result", "error",
		"error", cause.Error())
	return fmt.Errorf("%w: %w: %w", ErrInitFailed, ErrMutationFailed, cause)
}

// dataDir — каталог состояния с файлами ключей сервера.
func (s *Service) dataDir() string {
	if s.rt != nil && s.rt.DataRoot != "" {
		return s.rt.DataRoot
	}
	return filepath.Dir(s.confPath)
}

// keyFilePresent — файл ключа существует как не-каталог. Каталог с именем
// key-файла ключом не является: запись на него упадёт в SaveStateFile.
func keyFilePresent(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// loadDefaults читает baked-дефолты и разбирает их в карту KEY→значение.
func (s *Service) loadDefaults() (map[string]string, error) {
	data, err := os.ReadFile(s.defaultsPath)
	if err != nil {
		return nil, fmt.Errorf("server: read init defaults: %w", err)
	}
	return parseDefaults(data), nil
}

// defaultListenPort — предзаполнение порта формы инициализации из дефолтов.
func (s *Service) defaultListenPort() (string, error) {
	m, err := s.loadDefaults()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(m["AWG_SERVER_PORT"]), nil
}

// parseDefaults — формат scripts/replace-vars.sh: строки KEY='значение',
// пустые строки и комментарии (#…) пропускаются, значение — после первого
// '=', с одной снятой ведущей и одной замыкающей одинарной кавычкой.
// Литеральная подстановка отсутствующих ключей не касается (карта просто
// не содержит ключа; рендер берёт "" только для присутствующих в шаблоне
// полей, как sed в configure_container.sh).
func parseDefaults(data []byte) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value = strings.TrimPrefix(value, "'")
		value = strings.TrimSuffix(value, "'")
		out[key] = value
	}
	return out
}

// advancedFromDefaults — Advanced-значения из baked-дефолтов (ключи —
// имена переменных configure_container.sh).
func advancedFromDefaults(m map[string]string) Advanced {
	get := func(k string) string { return strings.TrimSpace(m[k]) }
	return Advanced{
		Jc: get("JUNK_PACKET_COUNT"), Jmin: get("JUNK_PACKET_MIN_SIZE"), Jmax: get("JUNK_PACKET_MAX_SIZE"),
		S1: get("INIT_PACKET_JUNK_SIZE"), S2: get("RESPONSE_PACKET_JUNK_SIZE"),
		S3: get("COOKIE_REPLY_PACKET_JUNK_SIZE"), S4: get("TRANSPORT_PACKET_JUNK_SIZE"),
		H1: get("INIT_PACKET_MAGIC_HEADER"), H2: get("RESPONSE_PACKET_MAGIC_HEADER"),
		H3: get("UNDERLOAD_PACKET_MAGIC_HEADER"), H4: get("TRANSPORT_PACKET_MAGIC_HEADER"),
		I1: get("SPECIAL_JUNK_1"), I2: get("SPECIAL_JUNK_2"), I3: get("SPECIAL_JUNK_3"),
		I4: get("SPECIAL_JUNK_4"), I5: get("SPECIAL_JUNK_5"),
		ContentPaddingAddition: get("CONTENT_PADDING_ADDITION"),
		RekeyAfterTime:         get("REKEY_AFTER_TIME"), RekeyTimeout: get("REKEY_TIMEOUT"),
		RejectAfterTime: get("REJECT_AFTER_TIME"), KeepaliveTimeout: get("KEEPALIVE_TIMEOUT"),
		MaxHandshakeAttempts: get("MAX_HANDSHAKE_ATTEMPTS"),
		RandomTrailers:       get("RANDOM_TRAILERS"), DisableCookies: get("DISABLE_COOKIES"),
	}
}

// renderInitConf повторяет configure_container.sh:13-42: порядок полей,
// SPECIAL_JUNK-комментарии I1..I5, затем sed '/^[^=]*= *$/d' — строки с
// пустым значением выпадают (включая закомментированные I-параметры).
func renderInitConf(m map[string]string, address, listenPort, privateKey, hpk string) string {
	get := func(k string) string { return strings.TrimSpace(m[k]) }
	type line struct {
		key       string
		value     string
		commented bool
	}
	lines := []line{
		{key: "PrivateKey", value: privateKey},
		{key: "Address", value: address},
		{key: "ListenPort", value: listenPort},
		{key: "Jc", value: get("JUNK_PACKET_COUNT")},
		{key: "Jmin", value: get("JUNK_PACKET_MIN_SIZE")},
		{key: "Jmax", value: get("JUNK_PACKET_MAX_SIZE")},
		{key: "S1", value: get("INIT_PACKET_JUNK_SIZE")},
		{key: "S2", value: get("RESPONSE_PACKET_JUNK_SIZE")},
		{key: "S3", value: get("COOKIE_REPLY_PACKET_JUNK_SIZE")},
		{key: "S4", value: get("TRANSPORT_PACKET_JUNK_SIZE")},
		{key: "H1", value: get("INIT_PACKET_MAGIC_HEADER")},
		{key: "H2", value: get("RESPONSE_PACKET_MAGIC_HEADER")},
		{key: "H3", value: get("UNDERLOAD_PACKET_MAGIC_HEADER")},
		{key: "H4", value: get("TRANSPORT_PACKET_MAGIC_HEADER")},
		{key: "HeaderProtectionKey", value: hpk},
		{key: "ContentPaddingAddition", value: get("CONTENT_PADDING_ADDITION")},
		{key: "RekeyAfterTime", value: get("REKEY_AFTER_TIME")},
		{key: "RekeyTimeout", value: get("REKEY_TIMEOUT")},
		{key: "RejectAfterTime", value: get("REJECT_AFTER_TIME")},
		{key: "KeepaliveTimeout", value: get("KEEPALIVE_TIMEOUT")},
		{key: "MaxHandshakeAttempts", value: get("MAX_HANDSHAKE_ATTEMPTS")},
		{key: "RandomTrailers", value: get("RANDOM_TRAILERS")},
		{key: "DisableCookies", value: get("DISABLE_COOKIES")},
		{key: "I1", value: get("SPECIAL_JUNK_1"), commented: true},
		{key: "I2", value: get("SPECIAL_JUNK_2"), commented: true},
		{key: "I3", value: get("SPECIAL_JUNK_3"), commented: true},
		{key: "I4", value: get("SPECIAL_JUNK_4"), commented: true},
		{key: "I5", value: get("SPECIAL_JUNK_5"), commented: true},
	}
	var b strings.Builder
	b.WriteString("[Interface]\n")
	for _, l := range lines {
		if strings.TrimSpace(l.value) == "" {
			continue // sed: '/^[^=]*= *$/d'
		}
		if l.commented {
			fmt.Fprintf(&b, "# %s = %s\n", l.key, l.value)
		} else {
			fmt.Fprintf(&b, "%s = %s\n", l.key, l.value)
		}
	}
	return b.String()
}
