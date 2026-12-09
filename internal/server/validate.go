// Package server — домен настроек сервера (ТЗ §5, §5.1, пакет 4.1):
// модель параметров, валидация ДО применения и контролируемое применение к
// awg0.conf/интерфейсу.
//
// Классификация параметров (доказана на живом контейнере 24.11.2026, см.
// tests/e2e-stage4.sh):
//
//	(а) применяются живьём через `awg syncconf` — device-level параметры
//	     [Interface]: ListenPort, Jc/Jmin/Jmax, S1–S4, H1–H4, I1–I5,
//	     HeaderProtectionKey, ContentPaddingAddition, timing-параметры,
//	     RandomTrailers, DisableCookies (проверено: `awg show awg0`
//	     отражает новое значение сразу после syncconf);
//	(б) требуют пересоздания интерфейса (`awg-quick down/up`) —
//	     awg-quick-специальные ключи Address и MTU: `awg-quick strip`
//	     выбрасывает их до setconf, поэтому syncconf их не применяет
//	     (проверено: syncconf завершается с rc=0, `ip -o addr`/`ip -o link`
//	     остаются прежними; после down/up значения применены);
//	(в) клиенто-влияющие — DNS и endpoint: в серверном [Interface] их НЕТ,
//	     они влияют только на будущие экспорты клиентских конфигов.
//
// Валидация — до любого изменения файла/интерфейса (§5.1 «проверять
// допустимость и совместимость с используемой версией AWG»); сообщения
// человекочитаемые, переводятся HTTP-слоем из ОБОИХ каталогов i18n, значения
// секретов в ошибки не попадают (§13).
package server

import (
	"errors"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"amnezia-ui/internal/config"
)

// Поля формы основных параметров (ключи карты Errors контракта §5/§12).
const (
	FieldListenPort       = "listen_port"
	FieldAddress          = "address"
	FieldMTU              = "mtu"
	FieldDNS              = "dns"
	FieldEndpoint         = "endpoint"
	FieldRestartAck       = "restart_ack"
	FieldCompatibilityAck = "compatibility_ack"
)

// Ошибки домена (классы контракта §11.2/§12).
var (
	// ErrNoConfig — awg0.conf отсутствует (первичная инициализация не выполнена).
	ErrNoConfig = errors.New("server: awg0.conf not found (run scripts/init-container.sh)")
	// ErrMutationFailed — известный операционный сбой применения (запись
	// конфига / syncconf / перезапуск / commit store) → 200 с _form (§11.2).
	ErrMutationFailed = errors.New("server: settings apply failed")
	// ErrHPKConfirm — регенерация HeaderProtectionKey не подтверждена формой:
	// ключ обязан совпадать на сторонах, поэтому действие только явное.
	ErrHPKConfirm = errors.New("server: HeaderProtectionKey regeneration is not confirmed")
)

// FieldError — ошибка одного поля: Field — имя поля формы (ключ Errors),
// Code — ключ каталога i18n (переводит HTTP-слой; есть в ОБОИХ каталогах).
// Значения полей в ошибку НЕ попадают (§13).
type FieldError struct {
	Field string
	Code  string
}

// ValidationErrors — валидационные ошибки формы (контракт §11.2, класс 1).
type ValidationErrors []FieldError

func (v ValidationErrors) Error() string {
	parts := make([]string, 0, len(v))
	for _, fe := range v {
		parts = append(parts, fe.Field+"="+fe.Code)
	}
	return "server: validation failed: " + strings.Join(parts, ", ")
}

// Get — код ошибки поля; ok=false — поле валидно.
func (v ValidationErrors) Get(field string) (string, bool) {
	for _, fe := range v {
		if fe.Field == field {
			return fe.Code, true
		}
	}
	return "", false
}

func fieldErrs(field, code string) ValidationErrors {
	return ValidationErrors{{Field: field, Code: code}}
}

// Границы валидации (§5.1). Источники (первочинники, 24.11.2026):
//   - amneziawg-tools src/config.c — разбор КОНФИГА: ListenPort/Jc/Jmin/Jmax/
//     S1–S4 → uint16; H1–H4 → u32_range_from_string ("a" | "a-b", a ≤ b);
//     ContentPaddingAddition и timing-параметры → u16_range_from_string;
//     HeaderProtectionKey → base64-ключ 32 байт; RandomTrailers/DisableCookies
//     → строго on/off; неизвестный ключ [Interface] → «Line unrecognized»;
//     строки, начинающиеся с '#', отбрасываются (почему серверные I1–I5
//     закомментированы);
//   - amneziawg-go device/uapi.go — разбор УСТРОЙСТВА: jc/jmin/jmax uint32,
//     s1–s4 uint16, h1–h4 диапазон с запретом пересечения («headers must not
//     overlap»), при заданном HeaderProtectionKey S1–S4 ≥ 12
//     (HeaderCipherNonceSize), booleans → on/off;
//   - README amneziawg-go — I1–I5 = последовательность тегов CPS
//     `<b 0x..>`, `<r N>`, `<rd N>`, `<rc N>`, `<t>`; HPK генерируется
//     `awg genkey`; Jmin ≤ Jmax; H1–H4 = "x-y" либо одно значение;
//   - документация AMG-модуля/GL.iNet — совместимые пределы Jc ≤ 128,
//     Jmin/Jmax ≤ 1280.
const (
	portMin, portMax = 1, 65535

	jcMin, jcMax = 0, 128
	junkMinMax   = 1280

	paddingMin, paddingMax = 0, 65535 // S1–S4: uint16 (config.c / uapi.go)
	rangeMin, rangeMax     = 0, 65535 // ContentPaddingAddition + timing: uint16

	headerMax = uint64(1<<32 - 1) // H1–H4: uint32-диапазон

	// hpkMinPadding — HPK требует S1–S4 ≥ 12 (README amneziawg-go; uapi.go
	// mergeWithDevice: padding < HeaderCipherNonceSize → отказ устройства).
	hpkMinPadding = 12

	// cpsPacketMax — суммарный размер пакета I1–I5 ≤ 65535 байт
	// (kernel-module CONFIGURATION.md: «I1–I5 | tags, ≤ 65535 bytes»).
	cpsPacketMax = 65535

	// Границы MTU — инженерные (не параметры AWG): минимум пересборки IPv4
	// (576) и верхняя граница jumbo-кадров (9000); пусто = дефолт awg-quick.
	mtuMin, mtuMax = 576, 9000

	dnsMaxServers = 2
)

// Ключи каталога i18n для валидационных ошибок (проверяются тестом в ОБОИХ
// каталогах — TestServerValidationKeysInBothCatalogs).
const (
	CodePort       = "err.server.port"
	CodeAddress    = "err.server.address"
	CodeSubnetLock = "err.server.subnet_locked"
	// CodeAddressInUse — адрес сервера занят клиентом (инвариант Этапа 3).
	CodeAddressInUse = "err.server.address_in_use"
	CodeMTU          = "err.server.mtu"
	CodeDNS          = "err.server.dns"
	CodeEndpoint     = "err.server.endpoint"
	CodeRequired     = "err.server.required"
	CodeRestartAck   = "err.server.restart_ack"
	CodeCompatibilityAck = "err.server.compatibility_ack"
	CodeJC           = "err.server.jc"
	CodeJunkSize     = "err.server.junk_size"
	CodePadding      = "err.server.padding"
	CodeSMin         = "err.server.s_min"
	CodeHeader       = "err.server.header"
	CodeRange        = "err.server.range"
	CodeToggle       = "err.server.toggle"
	CodeCPS          = "err.server.cps"
	CodeHPKConfirm   = "err.hpk_confirm"
)

// AllValidationCodes — реестр ключей (тест паритета каталогов).
var AllValidationCodes = []string{
	CodePort, CodeAddress, CodeSubnetLock, CodeAddressInUse, CodeMTU, CodeDNS,
	CodeEndpoint, CodeRequired, CodeRestartAck, CodeCompatibilityAck, CodeJC, CodeJunkSize, CodePadding,
	CodeSMin, CodeHeader, CodeRange, CodeToggle, CodeCPS, CodeHPKConfirm,
}

// ValidateBasic — валидация основных параметров на объединённом состоянии
// (значения формы `in` + действующие значения `cur` из конфига/store).
// Политика подсети — см. policySubnet.
func ValidateBasic(in, cur Basic) ValidationErrors {
	var errs ValidationErrors

	if !validPort(in.ListenPort) {
		errs = append(errs, fieldErrs(FieldListenPort, CodePort)...)
	}
	addr, ok := parseIPv4Prefix(in.Address)
	if !ok {
		errs = append(errs, fieldErrs(FieldAddress, CodeAddress)...)
	} else if code := policySubnet(addr, cur.Address); code != "" {
		errs = append(errs, fieldErrs(FieldAddress, code)...)
	}
	if mtu := strings.TrimSpace(in.MTU); mtu != "" {
		if n, e := strconv.Atoi(mtu); e != nil || n < mtuMin || n > mtuMax {
			errs = append(errs, fieldErrs(FieldMTU, CodeMTU)...)
		}
	}
	if !validDNSServers(in.DNS) {
		errs = append(errs, fieldErrs(FieldDNS, CodeDNS)...)
	}
	if v := strings.TrimSpace(in.Endpoint); v != "" {
		if _, e := config.ParseEndpoint(v); e != nil {
			errs = append(errs, fieldErrs(FieldEndpoint, CodeEndpoint)...)
		}
	}
	return errs
}

// policySubnet — политика смены VPN subnet (решение пакета 4.1).
//
// Отклоняется изменение СЕТИ или длины префикса: 8 официальных firewall-правил
// start.sh содержат литерал подсети, подставленный при СБОРКЕ образа
// (`$AWG_SUBNET_IP/$WIREGUARD_SUBNET_CIDR` → 10.8.1.0/24, docs/
// integration-decisions.md §2/§5), а upstream/awg/start.sh менять нельзя
// (байт-в-байт) и повторно выполнять в одном netns нельзя (iptables -A не
// идемпотентен). Смена сети дала бы интерфейс, на котором FORWARD/MASQUERADE-
// правила не совпадают с новой подсетью: трафик клиентов молча не NAT'ился бы.
//
// Разрешена только смена адреса сервера ВНУТРИ той же подсети
// (10.8.1.0/24 → 10.8.1.1/24): правила по сети не меняются, а host-часть
// исключается аллокатором клиентов из выдачи.
//
// Возвращает "" либо код i18n CodeSubnetLock.
func policySubnet(target netip.Prefix, current string) string {
	cur, ok := parseIPv4Prefix(current)
	if !ok {
		// Действующая подсеть неизвестна/не разбирается: сверить не с чем,
		// а ставить подсеть вслепую нельзя — firewall-правила привязаны.
		return CodeSubnetLock
	}
	if target.Bits() != cur.Bits() || target.Masked() != cur.Masked() {
		return CodeSubnetLock
	}
	return ""
}

// policyAddressFree — коллизия адреса сервера с AllowedIPs клиента молча
// ломает клиентскую маршрутизацию (инвариант Этапа 3, обратное направление
// M1). used — множество из clients.UsedIPs; "" либо CodeAddressInUse.
func policyAddressFree(target netip.Prefix, used map[string]bool) string {
	if used[target.Addr().String()] {
		return CodeAddressInUse
	}
	return ""
}

// ValidateAdvanced — валидация Advanced-параметров объединённого состояния
// (`in` — значения формы, `cur` — действующие значения конфига).
// hpkPresent — в конфиге задан HeaderProtectionKey: тогда S1–S4 ≥ 12
// обязательны (§5.1, README amneziawg-go).
func ValidateAdvanced(in, cur Advanced, hpkPresent bool) ValidationErrors {
	var errs ValidationErrors
	curVals := advancedValues(cur)

	// Пустое значение допустимо только когда параметра в конфиге и так нет
	// (никогда не применялся) либо это I1–I5: сервер-side они закомментированы
	// и в интерфейс не попадают, а клиентский шаблон пустую строку выбрасывает.
	// Иначе syncconf оставил бы старое значение устройства и конфиг разошёлся
	// бы с runtime (§3.4).
	for _, key := range advancedOrder {
		if key == "HeaderProtectionKey" { // не редактируется формой
			continue
		}
		v := advancedField(in, key)
		if strings.TrimSpace(v) != "" {
			continue
		}
		optional := key[0] == 'I' && len(key) == 2
		if optional || strings.TrimSpace(curVals[key]) == "" {
			continue
		}
		errs = append(errs, FieldError{Field: key, Code: CodeRequired})
	}

	if v := strings.TrimSpace(in.Jc); v != "" {
		if n, ok := parseUint(v); !ok || n < jcMin || n > jcMax {
			errs = append(errs, FieldError{Field: "Jc", Code: CodeJC})
		}
	}
	jmin, jminOK := parseUint(strings.TrimSpace(in.Jmin))
	jmax, jmaxOK := parseUint(strings.TrimSpace(in.Jmax))
	if strings.TrimSpace(in.Jmin) != "" && (!jminOK || jmin > junkMinMax) {
		errs = append(errs, FieldError{Field: "Jmin", Code: CodeJunkSize})
	}
	if strings.TrimSpace(in.Jmax) != "" && (!jmaxOK || jmax > junkMinMax) {
		errs = append(errs, FieldError{Field: "Jmax", Code: CodeJunkSize})
	}
	if jminOK && jmaxOK && jmin > jmax {
		errs = append(errs, FieldError{Field: "Jmin", Code: CodeJunkSize})
	}

	for _, name := range []string{"S1", "S2", "S3", "S4"} {
		v := strings.TrimSpace(advancedField(in, name))
		if v == "" {
			continue
		}
		n, ok := parseUint(v)
		switch {
		case !ok || n < paddingMin || n > paddingMax:
			errs = append(errs, FieldError{Field: name, Code: CodePadding})
		case hpkPresent && n < hpkMinPadding:
			errs = append(errs, FieldError{Field: name, Code: CodeSMin})
		}
	}

	// H1–H4: "a" | "a-b" (a ≤ b, uint32) + запрет пересечений диапазонов
	// (uapi.go mergeWithDevice: «headers must not overlap»).
	headers := map[string][2]uint64{}
	var order []string
	for _, name := range []string{"H1", "H2", "H3", "H4"} {
		v := strings.TrimSpace(advancedField(in, name))
		if v == "" {
			continue
		}
		lo, hi, ok := parseU32Range(v)
		if !ok {
			errs = append(errs, FieldError{Field: name, Code: CodeHeader})
			continue
		}
		headers[name] = [2]uint64{lo, hi}
		order = append(order, name)
	}
	for i := 0; i < len(order); i++ {
		for j := i + 1; j < len(order); j++ {
			a, b := headers[order[i]], headers[order[j]]
			if a[0] <= b[1] && b[0] <= a[1] {
				errs = append(errs,
					FieldError{Field: order[i], Code: CodeHeader},
					FieldError{Field: order[j], Code: CodeHeader})
			}
		}
	}

	for _, name := range rangeFields {
		v := strings.TrimSpace(advancedField(in, name))
		if v == "" {
			continue
		}
		if _, _, ok := parseU16Range(v); !ok {
			errs = append(errs, FieldError{Field: name, Code: CodeRange})
		}
	}

	// Пустое значение тогла («—», параметр не задан) валидирует общее правило
	// §12.4 выше: допустимо, только когда параметра в конфиге нет.
	for _, name := range []string{"RandomTrailers", "DisableCookies"} {
		if v := strings.TrimSpace(advancedField(in, name)); v != "" && v != "on" && v != "off" {
			errs = append(errs, FieldError{Field: name, Code: CodeToggle})
		}
	}

	for _, name := range []string{"I1", "I2", "I3", "I4", "I5"} {
		if v := strings.TrimSpace(advancedField(in, name)); v != "" && !validCPS(v) {
			errs = append(errs, FieldError{Field: name, Code: CodeCPS})
		}
	}
	return errs
}

// rangeFields — параметры вида uint16-диапазона ("a" | "a-b").
var rangeFields = []string{
	"ContentPaddingAddition",
	"RekeyAfterTime", "RekeyTimeout", "RejectAfterTime",
	"KeepaliveTimeout", "MaxHandshakeAttempts",
}

// advancedOrder — порядок/набор полей Advanced (совпадает с
// configure_container.sh); HeaderProtectionKey входит только в чтение.
var advancedOrder = []string{
	"Jc", "Jmin", "Jmax",
	"S1", "S2", "S3", "S4",
	"H1", "H2", "H3", "H4",
	"I1", "I2", "I3", "I4", "I5",
	"HeaderProtectionKey",
	"ContentPaddingAddition",
	"RekeyAfterTime", "RekeyTimeout", "RejectAfterTime",
	"KeepaliveTimeout", "MaxHandshakeAttempts",
	"RandomTrailers", "DisableCookies",
}

// advancedValues — map параметр → значение структуры Advanced.
func advancedValues(a Advanced) map[string]string {
	return map[string]string{
		"Jc": a.Jc, "Jmin": a.Jmin, "Jmax": a.Jmax,
		"S1": a.S1, "S2": a.S2, "S3": a.S3, "S4": a.S4,
		"H1": a.H1, "H2": a.H2, "H3": a.H3, "H4": a.H4,
		"I1": a.I1, "I2": a.I2, "I3": a.I3, "I4": a.I4, "I5": a.I5,
		"HeaderProtectionKey":    a.HeaderProtectionKey,
		"ContentPaddingAddition": a.ContentPaddingAddition,
		"RekeyAfterTime":         a.RekeyAfterTime,
		"RekeyTimeout":           a.RekeyTimeout,
		"RejectAfterTime":        a.RejectAfterTime,
		"KeepaliveTimeout":       a.KeepaliveTimeout,
		"MaxHandshakeAttempts":   a.MaxHandshakeAttempts,
		"RandomTrailers":         a.RandomTrailers,
		"DisableCookies":         a.DisableCookies,
	}
}

func advancedField(a Advanced, key string) string { return advancedValues(a)[key] }

// ---------- разборы значений ----------

func validPort(v string) bool {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	return err == nil && n >= portMin && n <= portMax
}

// parseIPv4Prefix — "10.8.1.1/24" → netip.Prefix БЕЗ маскирования: host-часть
// сохраняется (нужна для политики подсети и аллокатора клиентов).
func parseIPv4Prefix(v string) (netip.Prefix, bool) {
	v = strings.TrimSpace(v)
	if v == "" || !strings.Contains(v, "/") {
		return netip.Prefix{}, false
	}
	p, err := netip.ParsePrefix(v)
	if err != nil || !p.Addr().Is4() {
		return netip.Prefix{}, false
	}
	if p.Bits() < 1 || p.Bits() > 30 {
		return netip.Prefix{}, false // /31–/32: адресов для клиентов нет
	}
	return p, true
}

// validDNSServers — пусто (дефолты официального клиента) либо 1–2 IP-адреса
// через запятую: значения уходят ТОЛЬКО в клиентские .conf (§11.3).
func validDNSServers(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" {
		return true
	}
	parts := strings.Split(v, ",")
	if len(parts) > dnsMaxServers {
		return false
	}
	for _, p := range parts {
		if _, err := netip.ParseAddr(strings.TrimSpace(p)); err != nil {
			return false
		}
	}
	return true
}

func parseUint(v string) (uint64, bool) {
	if v == "" {
		return 0, false
	}
	n, err := strconv.ParseUint(v, 10, 64)
	return n, err == nil
}

// parseU16Range — "a" | "a-b" (десятичные, a ≤ b, ≤ 65535) — синтаксис
// u16_range_from_string(amneziawg-tools config.c).
func parseU16Range(v string) (uint64, uint64, bool) {
	lo, hi, ok := parseRange(v, rangeMax)
	if ok && lo < rangeMin {
		return 0, 0, false
	}
	return lo, hi, ok
}

// parseU32Range — "a" | "a-b" для H1–H4 (u32_range_from_string).
func parseU32Range(v string) (uint64, uint64, bool) {
	return parseRange(v, headerMax)
}

func parseRange(v string, max uint64) (uint64, uint64, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, 0, false
	}
	loStr, hiStr, hasDash := strings.Cut(v, "-")
	lo, ok := parseUint(loStr)
	if !ok || lo > max {
		return 0, 0, false
	}
	if !hasDash {
		return lo, lo, true
	}
	hi, ok := parseUint(hiStr)
	if !ok || hi > max || hi < lo {
		return 0, 0, false
	}
	return lo, hi, true
}

// cpsTagRe — один CPS-тег: <b 0x…>, <r N>, <rd N>, <rc N>, <t>.
var cpsTagRe = regexp.MustCompile(`<([a-z]+)(?: ([^<>]*))?>`)

// cpsBytesRe — hex-пословость чётной длины (минимум один байт), как в
// `<b 0x858000010001…>` официального SPECIAL_JUNK_1.
var cpsBytesRe = regexp.MustCompile(`^0x(?:[0-9a-fA-F]{2})+$`)

// validCPS — I1–I5: последовательность тегов, покрывающая строку целиком
// (README amneziawg-go «Custom signature packets»), суммарный размер пакета
// ≤ 65535 байт. Пустое значение валидно само по себе (параметр опционален).
func validCPS(v string) bool {
	matches := cpsTagRe.FindAllStringSubmatchIndex(v, -1)
	pos, total := 0, 0
	for _, m := range matches {
		if m[0] != pos {
			return false // между тегами — мусор
		}
		pos = m[1]
		name := v[m[2]:m[3]]
		var arg string
		if m[4] >= 0 {
			arg = v[m[4]:m[5]]
		}
		switch name {
		case "b":
			if !cpsBytesRe.MatchString(arg) {
				return false
			}
			total += (len(arg) - 2) / 2 // "0x" + по 2 hex-символа на байт
		case "r", "rd", "rc":
			n, err := strconv.ParseUint(arg, 10, 32)
			if err != nil {
				return false
			}
			total += int(n)
		case "t":
			if arg != "" {
				return false
			}
			total += 4
		default:
			return false
		}
		if total > cpsPacketMax {
			return false
		}
	}
	return pos == len(v)
}
