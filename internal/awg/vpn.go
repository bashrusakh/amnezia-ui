package awg

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// Экспорт vpn:// (ТЗ §4.3) — формат официального Amnezia Client
// (амnezia-client @ dev, CMake 5.1.1.11; аудит Этапа 1 — версия 5.1.1.10):
//
//	vpn:// + base64url(BE32(len) ‖ zlib(JSON, level 8)) без padding
//
// Так кодирует сам клиент: exportController.cpp:45,370-373 —
// QJsonDocument(serverJson).toJson() → qCompress(…, 8) →
// toBase64(Base64UrlEncoding | OmitTrailingEquals) с префиксом "vpn://";
// qCompress (Qt) = 4-байтовый big-endian длина несжатых данных + zlib-поток
// (compress2 уровня 8), qUncompress — обратная операция с проверкой длины.
const (
	vpnURLPrefix = "vpn://"
	// vpnCompressionLevel — уровень 8, как в generateConnectionConfig/generateFullAccessConfig.
	vpnCompressionLevel = 8
	// maxVPNPayload — защита от decompression bomb при обратной операции
	// (реальные payload'ы — единицы килобайт).
	maxVPNPayload = 16 << 20
)

// Контейнер и протокол официального клиента для AWG 3.x (containerUtils.cpp:28-29,
// protocols::awg::awgV3): голый .conf импортируется как Legacy amnezia-awg.
const (
	ContainerAWG2       = "amnezia-awg2"
	configFormatVersion = 1 // serverConfigUtils::currentConfigFormatVersion
)

// qCompress эмулирует Qt qCompress(data, level) байт-в-байт по семантике:
// 4-байтовый big-endian префикс с длиной несжатых данных + zlib-дефлятор
// (zlib.NewWriterLevel(level) пишет стандартный zlib-поток того же уровня).
func qCompress(data []byte, level int) ([]byte, error) {
	var z bytes.Buffer
	w, err := zlib.NewWriterLevel(&z, level)
	if err != nil {
		return nil, fmt.Errorf("awg: qcompress level %d: %w", level, err)
	}
	if _, err := w.Write(data); err != nil {
		return nil, fmt.Errorf("awg: qcompress write: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("awg: qcompress close: %w", err)
	}
	out := make([]byte, 4, 4+z.Len())
	binary.BigEndian.PutUint32(out, uint32(len(data)))
	return append(out, z.Bytes()...), nil
}

// qUncompress эмулирует Qt qUncompress: читает 4-байтовый BE-размер,
// инфлирует остаток и СТРОГО сверяет итоговую длину с префиксом (Qt при
// расхождении возвращает пустой QByteArray → здесь ошибка).
func qUncompress(data []byte) ([]byte, error) {
	if len(data) < 4 {
		return nil, fmt.Errorf("awg: quncompress: truncated prefix")
	}
	want := binary.BigEndian.Uint32(data[:4])
	if want > maxVPNPayload {
		return nil, fmt.Errorf("awg: quncompress: declared size %d exceeds limit", want)
	}
	r, err := zlib.NewReader(bytes.NewReader(data[4:]))
	if err != nil {
		return nil, fmt.Errorf("awg: quncompress: %w", err)
	}
	defer r.Close()
	out, err := io.ReadAll(io.LimitReader(r, int64(want)+1))
	if err != nil {
		return nil, fmt.Errorf("awg: quncompress: %w", err)
	}
	if uint32(len(out)) != want {
		return nil, fmt.Errorf("awg: quncompress: size mismatch: declared %d, got %d", want, len(out))
	}
	return out, nil
}

// EncodeVPNURL — payload → "vpn://"+base64url без padding (RawURLEncoding =
// Base64UrlEncoding|OmitTrailingEquals у Qt).
func EncodeVPNURL(payload []byte) (string, error) {
	compressed, err := qCompress(payload, vpnCompressionLevel)
	if err != nil {
		return "", err
	}
	return vpnURLPrefix + base64.RawURLEncoding.EncodeToString(compressed), nil
}

// DecodeVPNURL — обратная операция с лояльностью официального импорта
// (importController.cpp:204-211): сначала пробуется qUncompress, при неудаче —
// данные как есть (несжатый JSON после base64).
func DecodeVPNURL(link string) ([]byte, error) {
	if !strings.HasPrefix(link, vpnURLPrefix) {
		return nil, fmt.Errorf("awg: vpn url: missing %q prefix", vpnURLPrefix)
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(link, vpnURLPrefix))
	if err != nil {
		return nil, fmt.Errorf("awg: vpn url: base64: %w", err)
	}
	out, uerr := qUncompress(raw)
	if uerr == nil {
		return out, nil
	}
	if json.Valid(raw) {
		return raw, nil
	}
	return nil, uerr
}

// VPNExport — данные для vpn://-ссылки одного клиента (§4.3).
//
// ВНИМАНИЕ: Payload/URL содержат приватный ключ клиента и PSK — их нельзя
// писать в логи и в тексты ошибок (ТЗ §13).
type VPNExport struct {
	Description      string            // имя клиента (description)
	HostName         string            // endpoint host (hostName)
	DNS1, DNS2       string            // пусто → дефолты официального клиента
	Port             string            // endpoint port, строка — как AwgServerConfig::port
	ServerParams     map[string]string // [Interface] серверного awg0.conf
	Subnet           string            // Address сервера, напр. "10.8.1.0/24"
	ClientConf       string            // отрендерённый клиентский .conf
	ClientIP         string
	ClientPrivateKey string
	ClientPublicKey  string
	ServerPublicKey  string
	PresharedKey     string
	AllowedIPs       []string // nil → {"0.0.0.0/0", "::/0"}
}

// vpnPayload — SelfHostedAdminServerConfig::toJson (selfHostedAdminServerConfig.cpp:77-111).
type vpnPayload struct {
	FormatVersion    int            `json:"format_version"`
	Description      string         `json:"description,omitempty"`
	HostName         string         `json:"hostName,omitempty"`
	Containers       []vpnContainer `json:"containers"`
	DefaultContainer string         `json:"defaultContainer"`
	DNS1             string         `json:"dns1,omitempty"`
	DNS2             string         `json:"dns2,omitempty"`
	// userName/password/port официальный экспорт очищает (exportController.cpp:98-101)
	// → не сериализуются.
}

// vpnContainer — ContainerConfig::toJson: {"container": …, "<proto>": …}.
type vpnContainer struct {
	Container string `json:"container"`
	AWG       vpnAWG `json:"awg"`
}

// vpnAWG — AwgProtocolConfig::toJson = AwgServerConfig::toJson + last_config
// (awgProtocolConfig.cpp:400-414). I1–I5 пишутся всегда, даже пустыми
// (awgProtocolConfig.cpp:107-111 — без omitempty), остальные — только
// непустые. Ключи — дословно из configKeys.h (last_config/subnet_address —
// snake_case, в отличие от C++-полей lastConfig/subnetAddress).
type vpnAWG struct {
	Port                       string `json:"port,omitempty"`
	ProtocolVersion            string `json:"protocol_version,omitempty"`
	SubnetAddress              string `json:"subnet_address,omitempty"`
	SubnetCIDR                 string `json:"subnet_cidr,omitempty"`
	JunkPacketCount            string `json:"Jc,omitempty"`
	JunkPacketMinSize          string `json:"Jmin,omitempty"`
	JunkPacketMaxSize          string `json:"Jmax,omitempty"`
	InitPacketJunkSize         string `json:"S1,omitempty"`
	ResponsePacketJunkSize     string `json:"S2,omitempty"`
	CookieReplyPacketJunkSize  string `json:"S3,omitempty"`
	TransportPacketJunkSize    string `json:"S4,omitempty"`
	InitPacketMagicHeader      string `json:"H1,omitempty"`
	ResponsePacketMagicHeader  string `json:"H2,omitempty"`
	UnderloadPacketMagicHeader string `json:"H3,omitempty"`
	TransportPacketMagicHeader string `json:"H4,omitempty"`
	// I1–I5: без omitempty — как в AwgServerConfig::toJson.
	SpecialJunk1           string `json:"I1"`
	SpecialJunk2           string `json:"I2"`
	SpecialJunk3           string `json:"I3"`
	SpecialJunk4           string `json:"I4"`
	SpecialJunk5           string `json:"I5"`
	HeaderProtectionKey    string `json:"HeaderProtectionKey,omitempty"`
	ContentPaddingAddition string `json:"ContentPaddingAddition,omitempty"`
	RekeyAfterTime         string `json:"RekeyAfterTime,omitempty"`
	RekeyTimeout           string `json:"RekeyTimeout,omitempty"`
	RejectAfterTime        string `json:"RejectAfterTime,omitempty"`
	KeepaliveTimeout       string `json:"KeepaliveTimeout,omitempty"`
	MaxHandshakeAttempts   string `json:"MaxHandshakeAttempts,omitempty"`
	RandomTrailers         string `json:"RandomTrailers,omitempty"`
	DisableCookies         string `json:"DisableCookies,omitempty"`
	// LastConfig — compact-JSON клиентской конфигурации (AwgClientConfig::toJson),
	// как его пишет AwgProtocolConfig::toJson.
	LastConfig string `json:"last_config"`
}

// vpnClientConfig — AwgClientConfig::toJson (awgProtocolConfig.cpp:218-331):
// config = текст .conf, далее поля подключения и AWG-параметры клиентской
// стороны (awgProtocolKeys — их читает localsocketcontroller.cpp:251-258 при
// подключении, поэтому без них обойтись нельзя).
//
// mtu НЕ сериализуется: connectionController.cpp:275-281 подставляет
// платформенный дефолт (1376 desktop / 1280 mobile), когда поле пусто, — так
// экспорт одинаково корректен на всех платформах.
type vpnClientConfig struct {
	Config              string   `json:"config,omitempty"`
	HostName            string   `json:"hostName,omitempty"`
	Port                int      `json:"port,omitempty"`
	ClientIP            string   `json:"client_ip,omitempty"`
	ClientPrivateKey    string   `json:"client_priv_key,omitempty"`
	ClientPublicKey     string   `json:"client_pub_key,omitempty"`
	ServerPublicKey     string   `json:"server_pub_key,omitempty"`
	PresharedKey        string   `json:"psk_key,omitempty"`
	ClientID            string   `json:"clientId,omitempty"`
	AllowedIPs          []string `json:"allowed_ips,omitempty"`
	PersistentKeepalive string   `json:"persistent_keep_alive,omitempty"`

	JunkPacketCount            string `json:"Jc,omitempty"`
	JunkPacketMinSize          string `json:"Jmin,omitempty"`
	JunkPacketMaxSize          string `json:"Jmax,omitempty"`
	InitPacketJunkSize         string `json:"S1,omitempty"`
	ResponsePacketJunkSize     string `json:"S2,omitempty"`
	CookieReplyPacketJunkSize  string `json:"S3,omitempty"`
	TransportPacketJunkSize    string `json:"S4,omitempty"`
	InitPacketMagicHeader      string `json:"H1,omitempty"`
	ResponsePacketMagicHeader  string `json:"H2,omitempty"`
	UnderloadPacketMagicHeader string `json:"H3,omitempty"`
	TransportPacketMagicHeader string `json:"H4,omitempty"`
	SpecialJunk1               string `json:"I1,omitempty"`
	SpecialJunk2               string `json:"I2,omitempty"`
	SpecialJunk3               string `json:"I3,omitempty"`
	SpecialJunk4               string `json:"I4,omitempty"`
	SpecialJunk5               string `json:"I5,omitempty"`
	HeaderProtectionKey        string `json:"HeaderProtectionKey,omitempty"`
	ContentPaddingAddition     string `json:"ContentPaddingAddition,omitempty"`
	RekeyAfterTime             string `json:"RekeyAfterTime,omitempty"`
	RekeyTimeout               string `json:"RekeyTimeout,omitempty"`
	RejectAfterTime            string `json:"RejectAfterTime,omitempty"`
	KeepaliveTimeout           string `json:"KeepaliveTimeout,omitempty"`
	MaxHandshakeAttempts       string `json:"MaxHandshakeAttempts,omitempty"`
	RandomTrailers             string `json:"RandomTrailers,omitempty"`
	DisableCookies             string `json:"DisableCookies,omitempty"`
}

// Payload собирает JSON vpn://-ссылки. Ошибка не содержит значений (секреты).
func (e VPNExport) Payload() ([]byte, error) {
	if e.HostName == "" || e.ClientConf == "" || e.ClientIP == "" ||
		e.ClientPrivateKey == "" || e.ClientPublicKey == "" ||
		e.ServerPublicKey == "" || e.PresharedKey == "" || e.Port == "" {
		return nil, fmt.Errorf("awg: vpn payload: required value missing")
	}
	dns1, dns2 := e.DNS1, e.DNS2
	if dns1 == "" {
		dns1 = DefaultPrimaryDNS
	}
	if dns2 == "" {
		dns2 = DefaultSecondaryDNS
	}
	allowedIPs := e.AllowedIPs
	if len(allowedIPs) == 0 {
		allowedIPs = []string{"0.0.0.0/0", "::/0"}
	}

	subnetAddr, subnetCIDR, _ := strings.Cut(e.Subnet, "/")
	serverParams := e.ServerParams

	clientPort, err := atoiPort(e.Port)
	if err != nil {
		return nil, fmt.Errorf("awg: vpn payload: port: %w", err)
	}

	clientConfig := e.clientConfig(allowedIPs, clientPort)
	server := vpnAWG{
		Port:                       e.Port,
		ProtocolVersion:            ProtocolVersion(serverParams),
		SubnetAddress:              subnetAddr,
		SubnetCIDR:                 subnetCIDR,
		JunkPacketCount:            serverParams["Jc"],
		JunkPacketMinSize:          serverParams["Jmin"],
		JunkPacketMaxSize:          serverParams["Jmax"],
		InitPacketJunkSize:         serverParams["S1"],
		ResponsePacketJunkSize:     serverParams["S2"],
		CookieReplyPacketJunkSize:  serverParams["S3"],
		TransportPacketJunkSize:    serverParams["S4"],
		InitPacketMagicHeader:      serverParams["H1"],
		ResponsePacketMagicHeader:  serverParams["H2"],
		UnderloadPacketMagicHeader: serverParams["H3"],
		TransportPacketMagicHeader: serverParams["H4"],
		SpecialJunk1:               commentedValue(serverParams, "I1"),
		SpecialJunk2:               commentedValue(serverParams, "I2"),
		SpecialJunk3:               commentedValue(serverParams, "I3"),
		SpecialJunk4:               commentedValue(serverParams, "I4"),
		SpecialJunk5:               commentedValue(serverParams, "I5"),
		HeaderProtectionKey:        serverParams["HeaderProtectionKey"],
		ContentPaddingAddition:     serverParams["ContentPaddingAddition"],
		RekeyAfterTime:             serverParams["RekeyAfterTime"],
		RekeyTimeout:               serverParams["RekeyTimeout"],
		RejectAfterTime:            serverParams["RejectAfterTime"],
		KeepaliveTimeout:           serverParams["KeepaliveTimeout"],
		MaxHandshakeAttempts:       serverParams["MaxHandshakeAttempts"],
		RandomTrailers:             toggleValue(serverParams["RandomTrailers"]),
		DisableCookies:             toggleValue(serverParams["DisableCookies"]),
	}
	server.LastConfig = string(marshalCompact(clientConfig))

	payload := vpnPayload{
		FormatVersion:    configFormatVersion,
		Description:      e.Description,
		HostName:         e.HostName,
		Containers:       []vpnContainer{{Container: ContainerAWG2, AWG: server}},
		DefaultContainer: ContainerAWG2,
		DNS1:             dns1,
		DNS2:             dns2,
	}
	return marshalCompact(payload), nil
}

// clientConfig — AwgClientConfig для last_config: поля подключения + те же
// AWG-параметры, что подставлены в .conf (источник один — ServerParams).
func (e VPNExport) clientConfig(allowedIPs []string, port int) vpnClientConfig {
	p := e.ServerParams
	return vpnClientConfig{
		Config:              e.ClientConf,
		HostName:            e.HostName,
		Port:                port,
		ClientIP:            e.ClientIP,
		ClientPrivateKey:    e.ClientPrivateKey,
		ClientPublicKey:     e.ClientPublicKey,
		ServerPublicKey:     e.ServerPublicKey,
		PresharedKey:        e.PresharedKey,
		ClientID:            e.ClientPublicKey,
		AllowedIPs:          allowedIPs,
		PersistentKeepalive: persistentKeepalive(p),

		JunkPacketCount:            p["Jc"],
		JunkPacketMinSize:          p["Jmin"],
		JunkPacketMaxSize:          p["Jmax"],
		InitPacketJunkSize:         p["S1"],
		ResponsePacketJunkSize:     p["S2"],
		CookieReplyPacketJunkSize:  p["S3"],
		TransportPacketJunkSize:    p["S4"],
		InitPacketMagicHeader:      p["H1"],
		ResponsePacketMagicHeader:  p["H2"],
		UnderloadPacketMagicHeader: p["H3"],
		TransportPacketMagicHeader: p["H4"],
		SpecialJunk1:               commentedValue(p, "I1"),
		SpecialJunk2:               commentedValue(p, "I2"),
		SpecialJunk3:               commentedValue(p, "I3"),
		SpecialJunk4:               commentedValue(p, "I4"),
		SpecialJunk5:               commentedValue(p, "I5"),
		HeaderProtectionKey:        p["HeaderProtectionKey"],
		ContentPaddingAddition:     p["ContentPaddingAddition"],
		RekeyAfterTime:             p["RekeyAfterTime"],
		RekeyTimeout:               p["RekeyTimeout"],
		RejectAfterTime:            p["RejectAfterTime"],
		KeepaliveTimeout:           p["KeepaliveTimeout"],
		MaxHandshakeAttempts:       p["MaxHandshakeAttempts"],
		RandomTrailers:             toggleValue(p["RandomTrailers"]),
		DisableCookies:             toggleValue(p["DisableCookies"]),
	}
}

// URL — payload → vpn://-ссылка.
func (e VPNExport) URL() (string, error) {
	payload, err := e.Payload()
	if err != nil {
		return "", err
	}
	return EncodeVPNURL(payload)
}

// marshalCompact — компактный JSON без HTML-экранирования: upstream-клиент
// (QJsonDocument) не экранирует "<" (в I1 есть "<r 2>…"), а семантика JSON
// от экранирования не зависит; trailing newline от Encoder убирается.
func marshalCompact(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		// Типы фиксированы структурами — marshal не может ошибиться; паника
		// здесь означала бы баг компиляции, а не данные пользователя.
		panic(fmt.Sprintf("awg: marshal vpn payload: %v", err))
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func atoiPort(s string) (int, error) {
	n := 0
	if s == "" {
		return 0, fmt.Errorf("empty")
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("not a number")
		}
		n = n*10 + int(r-'0')
		if n > 65535 {
			return 0, fmt.Errorf("out of range")
		}
	}
	if n < 1 {
		return 0, fmt.Errorf("out of range")
	}
	return n, nil
}
