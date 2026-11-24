package awg

import (
	_ "embed"
	"fmt"
	"regexp"
	"strings"
)

// template.conf — байт-в-байт копия upstream/awg/template.conf (sha256
// 115b3b4e…). Копия нужна только из-за ограничения go:embed: паттерн не может
// содержать "..", поэтому вшить файл из корневого каталога upstream нельзя; сам
// upstream/awg/template.conf не изменяется, а тест TestEmbeddedTemplateMatchesUpstream
// (export_test.go) падает при любом расхождении копии с оригиналом.
//
//go:embed template.conf
var clientTemplate string

// Значения по умолчанию официального клиента (см. scriptsRegistry.cpp:154 —
// genBaseVars подставляет 8.8.8.8/8.8.4.4, когда DNS не задан; серверный
// [Interface] DNS не содержит). Переопределение — вместе с настройками
// сервера (Этап 4).
const (
	DefaultPrimaryDNS   = "8.8.8.8"
	DefaultSecondaryDNS = "8.8.4.4"
)

// PersistentKeepalive (template.conf:36): официальный клиент выбирает значение
// по правилу hasAwg3Params серверного [Interface] → "25-35", иначе "25"
// (protocolConstants.h:258/320, genAwgVars, wireguardConfigurator.cpp:275-277).
const (
	awg3Keepalive    = "25-35" // protocols::awg::defaultPersistentKeepAlive
	wireguardKeepCfg = "25"    // protocols::wireguard::defaultPersistentKeepAlive
)

// ProtocolVersionAWG3 — protocols::awg::awgV3.
const ProtocolVersionAWG3 = "3.1"

// ClientConfInput — всё, что нужно для рендера клиентского .conf.
type ClientConfInput struct {
	ClientIP         string // VPN IP клиента без префикса (10.8.1.5)
	ClientPrivateKey string
	ServerPublicKey  string
	ServerPSK        string
	EndpointHost     string // публичный адрес сервера (SERVER_IP_ADDRESS)
	EndpointPort     string // UDP-порт (AWG_SERVER_PORT / override SERVER_ENDPOINT)
	DNS1, DNS2       string // пусто → дефолты официального клиента
	// ServerParams — параметры секции [Interface] серверного awg0.conf
	// (Conf.InterfaceParams), включая закомментированные "# I1".
	ServerParams map[string]string
}

var (
	// placeholderRe — литеральная подстановка "$KEY" с той же семантикой, что
	// scripts/replace-vars.sh (эквивалент replaceVars официального клиента):
	// неизвестные ключи остаются нетронутыми. Один проход вместо каскада
	// замен у баша: официальные значения-подстановки не содержат "$", поэтому
	// каскад и один проход эквивалентны, а однопроходность исключает
	// рекурсивную подстановку внутри значений.
	placeholderRe = regexp.MustCompile(`\$[A-Za-z_][A-Za-z0-9_]*`)
	// emptyValueLineRe — «пустые» параметры выбрасываются, как в createConfig
	// официального клиента (wireguardConfigurator.cpp:237-241: шаблон
	// перечисляет все параметры, но каждая строка с пустым значением
	// опциональна). \s здесь расширен до [ \t] и не пересекает переводы строк.
	emptyValueLineRe = regexp.MustCompile("(?m)^[ \t]*[^ \t\r\n]+[ \t]*=[ \t]*\r?\n")
)

// RenderClientConf подставляет значения в upstream-шаблон и возвращает текст
// клиентского .conf. Ошибка не содержит значений (секреты не утекают, ТЗ §13).
func RenderClientConf(in ClientConfInput) (string, error) {
	if in.ClientIP == "" || in.ClientPrivateKey == "" ||
		in.ServerPublicKey == "" || in.ServerPSK == "" {
		return "", fmt.Errorf("awg: client conf: required value missing")
	}
	if in.EndpointHost == "" || in.EndpointPort == "" {
		return "", fmt.Errorf("awg: client conf: endpoint is not configured")
	}

	values := templateValues(in)
	out := placeholderRe.ReplaceAllStringFunc(clientTemplate, func(m string) string {
		if v, ok := values[m[1:]]; ok {
			return v
		}
		return m // как replace-vars: ключи вне values-файла не трогаются
	})
	out = emptyValueLineRe.ReplaceAllString(out, "")

	// Ни одного не подставленного placeholder не должно остаться: иначе в
	// шаблоне появился новый $KEY без маппинга (дрейфт upstream) либо значение
	// содержит "$". Перечисляются только имена placeholder — без значений.
	if leftover := placeholderRe.FindAllString(out, -1); len(leftover) > 0 {
		seen := map[string]bool{}
		var names []string
		for _, p := range leftover {
			if !seen[p] {
				seen[p] = true
				names = append(names, p)
			}
		}
		return "", fmt.Errorf("awg: client conf: unmapped template placeholders: %s",
			strings.Join(names, " "))
	}
	return out, nil
}

// templateValues — карта значений $KEY для шаблона (см. genAwgVars +
// genBaseVars официального клиента @ 4f0fa344).
func templateValues(in ClientConfInput) map[string]string {
	p := in.ServerParams
	dns1, dns2 := in.DNS1, in.DNS2
	if dns1 == "" {
		dns1 = DefaultPrimaryDNS
	}
	if dns2 == "" {
		dns2 = DefaultSecondaryDNS
	}

	get := func(key string) string { return p[key] }
	commented := func(key string) string {
		// I1–I5 в серверном конфиге закомментированы (configure_container.sh:37-41)
		// и читаются по "# I1" (awgInstaller.cpp:100-104).
		if v := p["# "+key]; v != "" {
			return v
		}
		return p[key]
	}

	return map[string]string{
		"WIREGUARD_CLIENT_IP":           in.ClientIP,
		"PRIMARY_DNS":                   dns1,
		"SECONDARY_DNS":                 dns2,
		"WIREGUARD_CLIENT_PRIVATE_KEY":  in.ClientPrivateKey,
		"JUNK_PACKET_COUNT":             get("Jc"),
		"JUNK_PACKET_MIN_SIZE":          get("Jmin"),
		"JUNK_PACKET_MAX_SIZE":          get("Jmax"),
		"INIT_PACKET_JUNK_SIZE":         get("S1"),
		"RESPONSE_PACKET_JUNK_SIZE":     get("S2"),
		"COOKIE_REPLY_PACKET_JUNK_SIZE": get("S3"),
		"TRANSPORT_PACKET_JUNK_SIZE":    get("S4"),
		"INIT_PACKET_MAGIC_HEADER":      get("H1"),
		"RESPONSE_PACKET_MAGIC_HEADER":  get("H2"),
		"UNDERLOAD_PACKET_MAGIC_HEADER": get("H3"),
		"TRANSPORT_PACKET_MAGIC_HEADER": get("H4"),
		"SPECIAL_JUNK_1":                commented("I1"),
		"SPECIAL_JUNK_2":                commented("I2"),
		"SPECIAL_JUNK_3":                commented("I3"),
		"SPECIAL_JUNK_4":                commented("I4"),
		"SPECIAL_JUNK_5":                commented("I5"),
		"HEADER_PROTECTION_KEY":         get("HeaderProtectionKey"),
		"CONTENT_PADDING_ADDITION":      get("ContentPaddingAddition"),
		"REKEY_AFTER_TIME":              get("RekeyAfterTime"),
		"REKEY_TIMEOUT":                 get("RekeyTimeout"),
		"REJECT_AFTER_TIME":             get("RejectAfterTime"),
		"KEEPALIVE_TIMEOUT":             get("KeepaliveTimeout"),
		"MAX_HANDSHAKE_ATTEMPTS":        get("MaxHandshakeAttempts"),
		"RANDOM_TRAILERS":               toggleValue(get("RandomTrailers")),
		"DISABLE_COOKIES":               toggleValue(get("DisableCookies")),
		"WIREGUARD_SERVER_PUBLIC_KEY":   in.ServerPublicKey,
		"WIREGUARD_PSK":                 in.ServerPSK,
		"SERVER_IP_ADDRESS":             in.EndpointHost,
		"AWG_SERVER_PORT":               in.EndpointPort,
		"PERSISTENT_KEEPALIVE":          persistentKeepalive(p),
	}
}

// toggleValue — семантика AwgProtocolConfig::isToggleEnabled + genAwgVars:
// пустое или "off" → строка пуста (строка шаблона будет удалена), иначе —
// исходное значение ("on").
func toggleValue(v string) string {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" || strings.EqualFold(trimmed, "off") {
		return ""
	}
	return trimmed
}

// hasAWG3Params — копия AwgProtocolConfig::hasAwg3Params/hasAwg3Markers
// (awgProtocolConfig.cpp:22-47): любой AWG 3.x-маркер в серверном [Interface].
func hasAWG3Params(p map[string]string) bool {
	for _, key := range []string{
		"HeaderProtectionKey", "ContentPaddingAddition", "RekeyAfterTime",
		"RekeyTimeout", "RejectAfterTime", "KeepaliveTimeout",
		"MaxHandshakeAttempts",
	} {
		if strings.TrimSpace(p[key]) != "" {
			return true
		}
	}
	return toggleValue(p["RandomTrailers"]) != "" || toggleValue(p["DisableCookies"]) != ""
}

func persistentKeepalive(p map[string]string) string {
	if hasAWG3Params(p) {
		return awg3Keepalive
	}
	return wireguardKeepCfg
}

// ProtocolVersion — версия протокола сервера по тем же маркерам, что и у
// официального клиента (awgVersionOf, awgProtocolConfig.cpp:49-74):
// 3.1 → 2 → 1.5 → "" (нет маркеров).
func ProtocolVersion(p map[string]string) string {
	if hasAWG3Params(p) {
		return ProtocolVersionAWG3
	}
	for _, key := range []string{"S3", "S4"} {
		if strings.TrimSpace(p[key]) != "" {
			return "2"
		}
	}
	for _, key := range []string{"H1", "H2", "H3", "H4"} {
		if strings.Contains(p[key], "-") { // заголовки-диапазоны — AWG 2
			return "2"
		}
	}
	for _, key := range []string{"I1", "I2", "I3", "I4", "I5"} {
		if commentedValue(p, key) != "" {
			return "1.5"
		}
	}
	return ""
}

func commentedValue(p map[string]string, key string) string {
	if v := p["# "+key]; v != "" {
		return v
	}
	return p[key]
}
