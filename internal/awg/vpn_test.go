package awg

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"amnezia-ui/internal/awg/awgtest"
)

// goldenLink / goldenJSON — «настоящий» payload, сжатый С- zlib (python3
// zlib.compress(raw, 8) — тот же zlib, что использует Qt qCompress) и
// закодированный как его import/export: 4-байтовый BE-префикс + zlib-поток +
// base64url без padding. Декодер обязан принимать поток чужого (C-)
// реализатора — это и есть доказательство совместимости с официальным клиентом.
const goldenJSON = `{"format_version":1,"hostName":"vpn.example.test","description":"alice","dns1":"8.8.8.8","dns2":"8.8.4.4","defaultContainer":"amnezia-awg2","containers":[{"container":"amnezia-awg2","awg":{"port":"55424","protocol_version":"3.1","subnet_address":"10.8.1.0","Jc":"3","I1":"<r 2><b 0x8580>","last_config":"{\"config\":\"[Interface]\\nPrivateKey = SEED\\n\",\"port\":55424}"}}]}`

const goldenLink = "vpn://AAABd3jaZY_NasMwEIRfxcxZFbabgBFpLm0OaaEUeoxC2CrrVGBLRlJ-WuN3L3Zacih72f12hp3tUfvQUtqdOETrHVQh8OljeqWWoXDqnOQLtV3DMnFMENhzNMF2aVKDGmt4pC4WUKjkVFdQ_oKZnE2-mo5NevQukXUcRnPr-NvSHZ0PJQTM3ypCbfrb-F9J5wNUj86HBIX5fFaOF7rgkze-uT2De1lAIB4_HKcd7feBY4RCkctKFjKHwLMZZRBYj_kXISuXi48sv1TzKl9CoKGYdsa72h6g0Gtcew2lsVm7xKEmw1ut3VuwJ0r8wl_ZQ_a-Wj1p7TSEnmJqqCnmgGHYDj8yZHZG"

// TestQCompressSemantics — точная семантика qCompress(qt): BE32(длина) +
// zlib-поток уровня 8 (заголовок 0x78 0xDA — тот же байт, что у C zlib на
// уровне 8), обратная операция сверяет длину как qUncompress.
func TestQCompressSemantics(t *testing.T) {
	raw := []byte(goldenJSON)

	enc, err := qCompress(raw, 8)
	if err != nil {
		t.Fatal(err)
	}
	if got := int(enc[0])<<24 | int(enc[1])<<16 | int(enc[2])<<8 | int(enc[3]); got != len(raw) {
		t.Errorf("BE32 prefix = %d, want %d", got, len(raw))
	}
	if enc[4] != 0x78 || enc[5] != 0xDA {
		t.Errorf("zlib header = %02x%02x, want 78da (level 8)", enc[4], enc[5])
	}
	if hdr := uint16(enc[4])<<8 | uint16(enc[5]); hdr%31 != 0 {
		t.Errorf("zlib FCHECK invalid: %04x", hdr)
	}

	back, err := qUncompress(enc)
	if err != nil {
		t.Fatalf("qUncompress: %v", err)
	}
	if string(back) != string(raw) {
		t.Error("roundtrip mismatch")
	}

	// Неверная длина в префиксе — отказ, как у qUncompress (не «тихо чужое»).
	broken := append([]byte(nil), enc...)
	broken[3]++
	if _, err := qUncompress(broken); err == nil {
		t.Error("declared-size mismatch must fail")
	}
	if _, err := qUncompress(enc[:3]); err == nil {
		t.Error("truncated prefix must fail")
	}
}

// TestDecodeGoldenFromRealZlib — декодер принимает payload, сжатый настоящим
// C zlib (как Qt в официальном клиенте), байт-в-байт возвращает исходный JSON.
func TestDecodeGoldenFromRealZlib(t *testing.T) {
	got, err := DecodeVPNURL(goldenLink)
	if err != nil {
		t.Fatalf("DecodeVPNURL: %v", err)
	}
	if string(got) != goldenJSON {
		t.Errorf("decoded payload mismatch:\n got: %s\nwant: %s", got, goldenJSON)
	}
	if !strings.HasPrefix(goldenLink, "vpn://") {
		t.Error("golden link lost prefix")
	}
}

// TestEncodeVPNURLShape — кодировщик: base64url БЕЗ padding, префикс vpn://,
// полный саморантрайп encode→decode.
func TestEncodeVPNURLShape(t *testing.T) {
	raw := []byte(goldenJSON)
	link, err := EncodeVPNURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(link, "vpn://") {
		t.Fatalf("link = %q", link)
	}
	body := strings.TrimPrefix(link, "vpn://")
	if strings.Contains(body, "=") {
		t.Errorf("base64 padding present: %q", body)
	}
	if _, err := base64.RawURLEncoding.DecodeString(body); err != nil {
		t.Errorf("body is not base64url-no-pad: %v", err)
	}
	back, err := DecodeVPNURL(link)
	if err != nil {
		t.Fatalf("DecodeVPNURL: %v", err)
	}
	if string(back) != string(raw) {
		t.Error("encode→decode roundtrip mismatch")
	}

	if _, err := EncodeVPNURL(nil); err != nil {
		t.Errorf("empty payload: %v", err)
	}
	if _, err := DecodeVPNURL("http://nope"); err == nil {
		t.Error("foreign scheme must be rejected")
	}
	if _, err := DecodeVPNURL("vpn://%%%not-base64"); err == nil {
		t.Error("broken base64 must be rejected")
	}
}

// TestVPNPayloadShape — состав payload как у официального exportController:
// format_version/containers/defaultContainer/awg с protocol_version 3.1,
// last_config — compact-JSON клиентской конфигурации (КЛЮЧИ: last_config и
// subnet_address — snake_case по configKeys.h, не camelCase-имена полей C++).
func TestVPNPayloadShape(t *testing.T) {
	in := sampleClientInput()
	conf, err := RenderClientConf(in)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := VPNExport{
		Description:      "alice",
		HostName:         in.EndpointHost,
		Port:             in.EndpointPort,
		ServerParams:     in.ServerParams,
		Subnet:           sampleParams()["Address"],
		ClientConf:       conf,
		ClientIP:         in.ClientIP,
		ClientPrivateKey: in.ClientPrivateKey,
		ClientPublicKey:  awgtest.Key(62),
		ServerPublicKey:  in.ServerPublicKey,
		PresharedKey:     in.ServerPSK,
	}.Payload()
	if err != nil {
		t.Fatalf("Payload: %v", err)
	}

	var top map[string]any
	if err := json.Unmarshal(payload, &top); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	if top["format_version"] != float64(1) {
		t.Errorf("format_version = %v, want 1", top["format_version"])
	}
	if top["hostName"] != in.EndpointHost || top["description"] != "alice" {
		t.Errorf("top fields = %v", top)
	}
	if top["defaultContainer"] != ContainerAWG2 {
		t.Errorf("defaultContainer = %v, want %q", top["defaultContainer"], ContainerAWG2)
	}
	if top["dns1"] != DefaultPrimaryDNS || top["dns2"] != DefaultSecondaryDNS {
		t.Errorf("dns = %v / %v", top["dns1"], top["dns2"])
	}
	containers, ok := top["containers"].([]any)
	if !ok || len(containers) != 1 {
		t.Fatalf("containers = %#v", top["containers"])
	}
	entry := containers[0].(map[string]any)
	if entry["container"] != ContainerAWG2 {
		t.Errorf("container = %v", entry["container"])
	}
	awgObj, ok := entry["awg"].(map[string]any)
	if !ok {
		t.Fatalf("awg object missing: %#v", entry)
	}
	// Имена ключей — дословно из configKeys.h (см. замечание выше).
	for _, key := range []string{"last_config", "subnet_address", "protocol_version", "port"} {
		if _, ok := awgObj[key]; !ok {
			t.Errorf("server-level key %q missing (keys: %v)", key, mapKeys(awgObj))
		}
	}
	for _, key := range []string{"lastConfig", "subnetAddress"} {
		if _, ok := awgObj[key]; ok {
			t.Errorf("camelCase key %q must not appear — upstream parses %q/…",
				key, strings.Replace(key, "lastConfig", "last_config", 1))
		}
	}
	if awgObj["protocol_version"] != ProtocolVersionAWG3 {
		t.Errorf("protocol_version = %v, want 3.1", awgObj["protocol_version"])
	}
	if awgObj["port"] != "55424" {
		t.Errorf("server port = %#v, want string \"55424\"", awgObj["port"])
	}
	if awgObj["subnet_address"] != "10.8.1.0" || awgObj["subnet_cidr"] != "24" {
		t.Errorf("subnet = %v / %v", awgObj["subnet_address"], awgObj["subnet_cidr"])
	}
	if awgObj["HeaderProtectionKey"] == "" || awgObj["Jc"] != "3" {
		t.Errorf("awg3 params missing: Jc=%v HPK=%v", awgObj["Jc"], awgObj["HeaderProtectionKey"])
	}
	// I1–I5 пишутся всегда (в т.ч. пустыми) — как AwgServerConfig::toJson.
	for _, key := range []string{"I1", "I2", "I3", "I4", "I5"} {
		if _, ok := awgObj[key]; !ok {
			t.Errorf("key %q must be always present", key)
		}
	}
	if awgObj["I1"] == "" || awgObj["I2"] != "" {
		t.Errorf("I1/I2 = %v / %v", awgObj["I1"], awgObj["I2"])
	}

	// last_config — строка с compact-JSON клиентской конфигурации.
	lastConfig, ok := awgObj["last_config"].(string)
	if !ok {
		t.Fatalf("last_config type = %T, want string", awgObj["last_config"])
	}
	var clientCfg map[string]any
	if err := json.Unmarshal([]byte(lastConfig), &clientCfg); err != nil {
		t.Fatalf("last_config is not JSON: %v", err)
	}
	if clientCfg["config"] != conf {
		t.Errorf("last_config.config must carry the full client .conf")
	}
	if clientCfg["client_priv_key"] != in.ClientPrivateKey ||
		clientCfg["server_pub_key"] != in.ServerPublicKey ||
		clientCfg["psk_key"] != in.ServerPSK {
		t.Errorf("client keys missing in last_config: %v", mapKeys(clientCfg))
	}
	if clientCfg["port"] != float64(55424) {
		t.Errorf("client port = %#v, want int 55424", clientCfg["port"])
	}
	if clientCfg["persistent_keep_alive"] != "25-35" {
		t.Errorf("persistent_keep_alive = %v", clientCfg["persistent_keep_alive"])
	}
	allowed, _ := clientCfg["allowed_ips"].([]any)
	if len(allowed) != 2 || allowed[0] != "0.0.0.0/0" || allowed[1] != "::/0" {
		t.Errorf("allowed_ips = %v", clientCfg["allowed_ips"])
	}
	if clientCfg["clientId"] != clientCfg["client_pub_key"] {
		t.Errorf("clientId = %v, want client public key", clientCfg["clientId"])
	}
	// Клиентские AWG-параметры: их читает localsocketcontroller при подключении.
	if clientCfg["Jc"] != "3" || clientCfg["HeaderProtectionKey"] == "" {
		t.Errorf("client awg params missing: Jc=%v HPK=%v",
			clientCfg["Jc"], clientCfg["HeaderProtectionKey"])
	}
	if _, ok := clientCfg["mtu"]; ok {
		t.Error("mtu must be omitted: client fills platform default (connectionController.cpp:275-281)")
	}
}

func mapKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
