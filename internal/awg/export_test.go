package awg

import (
	"os"
	"strings"
	"testing"

	"amnezia-ui/internal/awg/awgtest"
)

// TestEmbeddedTemplateMatchesUpstream — вшитая копия template.conf обязана быть
// байт-в-байт идентична upstream/awg/template.conf (go:embed не умеет "..",
// поэтому копия — вынуждена; дрейфт upstream ловится здесь).
func TestEmbeddedTemplateMatchesUpstream(t *testing.T) {
	upstream, err := os.ReadFile("../../upstream/awg/template.conf")
	if err != nil {
		t.Fatalf("read upstream template: %v", err)
	}
	if string(upstream) != clientTemplate {
		t.Fatalf("embedded template.conf diverged from upstream/awg/template.conf:\nupstream sha-len=%d embedded=%d",
			len(upstream), len(clientTemplate))
	}
}

func sampleParams() map[string]string {
	return map[string]string{
		"PrivateKey":             awgtest.Key(11),
		"Address":                "10.8.1.0/24",
		"ListenPort":             "55424",
		"Jc":                     "3",
		"Jmin":                   "10",
		"Jmax":                   "30",
		"S1":                     "12",
		"S2":                     "12",
		"S3":                     "12",
		"S4":                     "12",
		"H1":                     "1",
		"H2":                     "2",
		"H3":                     "3",
		"H4":                     "4",
		"# I1":                   "<r 2><b 0x858000010001000000000669636c6f756403636f6d0000010001c00c000100010000105a00044d583737>",
		"HeaderProtectionKey":    awgtest.Key(12),
		"ContentPaddingAddition": "10-100",
		"RekeyAfterTime":         "100-120",
		"RekeyTimeout":           "3-7",
		"RejectAfterTime":        "150-180",
		"KeepaliveTimeout":       "5-15",
		"MaxHandshakeAttempts":   "15-20",
		"RandomTrailers":         "on",
		"DisableCookies":         "on",
	}
}

func sampleClientInput() ClientConfInput {
	return ClientConfInput{
		ClientIP:         "10.8.1.5",
		ClientPrivateKey: awgtest.Key(61),
		ServerPublicKey:  awgtest.Key(3),
		ServerPSK:        awgtest.Key(4),
		EndpointHost:     "vpn.example.test",
		EndpointPort:     "55424",
		ServerParams:     sampleParams(),
	}
}

// TestRenderClientConfSemantics — подстановка повторяет replace-vars.sh и
// createConfig официального клиента: все $KEY заменены, пустые параметры
// выброшены, AWG 3.x-параметры и HPK взяты из серверного [Interface].
func TestRenderClientConfSemantics(t *testing.T) {
	in := sampleClientInput()
	out, err := RenderClientConf(in)
	if err != nil {
		t.Fatalf("RenderClientConf: %v", err)
	}

	mustContain := []string{
		"Address = 10.8.1.5/32",                                   // клиентский IP c /32
		"PrivateKey = " + in.ClientPrivateKey,                     // приватный ключ клиента
		"DNS = " + DefaultPrimaryDNS + ", " + DefaultSecondaryDNS, // дефолты official client
		"PublicKey = " + in.ServerPublicKey,                       // серверный публичный ключ
		"PresharedKey = " + in.ServerPSK,
		"AllowedIPs = 0.0.0.0/0, ::/0",
		"Endpoint = vpn.example.test:55424",
		"PersistentKeepalive = 25-35", // AWG3-правило hasAwg3Params
		"HeaderProtectionKey = " + sampleParams()["HeaderProtectionKey"],
		"Jc = 3",
		"S4 = 12",
		"H4 = 4",
		"RandomTrailers = on",
		"DisableCookies = on",
		// I1 присутствует и РАСКОММЕНТИРОВАН в клиентском конфиге (в серверном
		// он закомментирован) — как в официальном клиентском выводе.
		"I1 = <r 2><b 0x858000010001000000000669636c6f756403636f6d0000010001c00c000100010000105a00044d583737>",
	}
	for _, want := range mustContain {
		if !strings.Contains(out, want) {
			t.Errorf("rendered conf lacks %q\n--- conf ---\n%s", want, out)
		}
	}
	// I2–I5: значение пустое → строки выброшены (createConfig:237-241).
	for _, absent := range []string{"\nI2 =", "\nI3 =", "\nI4 =", "\nI5 ="} {
		if strings.Contains(out, absent) {
			t.Errorf("empty-value line survived: %q", absent)
		}
	}
	if strings.Contains(out, "$") {
		t.Errorf("unsubstituted placeholder remains:\n%s", out)
	}
	if !strings.HasSuffix(out, "\n") {
		t.Error("conf must end with newline")
	}
}

// TestRenderKeepaliveAndToggleRules — точные правила upstream:
// keepalive "25-35" только при AWG3-маркерах, иначе "25"; RandomTrailers/
// DisableCookies при "off" дают пустое значение → строка исчезает
// (genAwgVars + isToggleEnabled).
func TestRenderKeepaliveAndToggleRules(t *testing.T) {
	// Без AWG3-маркеров (нет HPK/timing) — wireguard-правило.
	p := map[string]string{
		"Address": "10.8.1.0/24", "ListenPort": "55424",
		"Jc": "3", "H1": "1", "RandomTrailers": "off", "DisableCookies": "off",
	}
	if got := persistentKeepalive(p); got != "25" {
		t.Errorf("keepalive = %q, want 25", got)
	}
	if got := ProtocolVersion(p); got != "" {
		t.Errorf("protocol version = %q, want empty without markers", got)
	}
	in := sampleClientInput()
	in.ServerParams = p
	out, err := RenderClientConf(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "PersistentKeepalive = 25\n") {
		t.Errorf("keepalive line wrong:\n%s", out)
	}
	for _, absent := range []string{"RandomTrailers", "DisableCookies"} {
		if strings.Contains(out, absent) {
			t.Errorf("toggle-off param %q must be dropped", absent)
		}
	}

	// Маркеры есть → 3.1.
	if got := ProtocolVersion(sampleParams()); got != ProtocolVersionAWG3 {
		t.Errorf("protocol version = %q, want %q", got, ProtocolVersionAWG3)
	}
}

// TestRenderValidationNeverLeaksSecrets — ошибки рендера называют только поля.
func TestRenderValidationNeverLeaksSecrets(t *testing.T) {
	secret := awgtest.Key(99)
	in := sampleClientInput()
	in.EndpointHost = "" // ошибка до подстановки
	in.ClientPrivateKey = secret
	_, err := RenderClientConf(in)
	if err == nil {
		t.Fatal("expected error without endpoint")
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("error leaks private key: %v", err)
	}

	in = sampleClientInput()
	in.ClientPrivateKey = ""
	if _, err := RenderClientConf(in); err == nil {
		t.Fatal("expected error without client key")
	}
}
