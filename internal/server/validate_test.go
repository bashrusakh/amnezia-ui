package server

import (
	"net/netip"
	"strings"
	"testing"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/awg/awgtest"
	"amnezia-ui/internal/i18n"
)

// sampleParams — [Interface] официального конфига первичной инициализации.
func sampleParams(t *testing.T) map[string]string {
	t.Helper()
	c, err := awg.ParseConf([]byte(awgtest.SampleConf()))
	if err != nil {
		t.Fatalf("ParseConf: %v", err)
	}
	return c.InterfaceParams()
}

func sampleBasic(t *testing.T) Basic {
	t.Helper()
	return Basic{
		ListenPort: "55424",
		Address:    "10.8.1.0/24",
		MTU:        "",
		DNS:        "8.8.8.8, 8.8.4.4",
		Endpoint:   "vpn.example.test:55424",
	}
}

// TestValidateBasic — допустимые значения проходят, каждая нарушённая граница
// даёт СВОЙ код поля (человечекочитаемые сообщения собирает HTTP-слой).
func TestValidateBasic(t *testing.T) {
	cur := sampleBasic(t)

	cases := []struct {
		name string
		mut  func(*Basic)
		want string // "" — валидно
	}{
		{"valid defaults", func(b *Basic) {}, ""},
		{"host part change inside subnet", func(b *Basic) { b.Address = "10.8.1.1/24" }, ""},
		{"port zero", func(b *Basic) { b.ListenPort = "0" }, FieldListenPort},
		{"port too big", func(b *Basic) { b.ListenPort = "70000" }, FieldListenPort},
		{"port not a number", func(b *Basic) { b.ListenPort = "55a24" }, FieldListenPort},
		{"port empty", func(b *Basic) { b.ListenPort = "" }, FieldListenPort},
		{"subnet change rejected", func(b *Basic) { b.Address = "10.9.1.1/24" }, FieldAddress},
		{"prefix change rejected", func(b *Basic) { b.Address = "10.8.1.1/16" }, FieldAddress},
		{"address without prefix", func(b *Basic) { b.Address = "10.8.1.1" }, FieldAddress},
		{"address /31 has no client addresses", func(b *Basic) { b.Address = "10.8.1.1/31" }, FieldAddress},
		{"address garbage", func(b *Basic) { b.Address = "not-an-ip/24" }, FieldAddress},
		{"mtu too small", func(b *Basic) { b.MTU = "100" }, FieldMTU},
		{"mtu too big", func(b *Basic) { b.MTU = "9001" }, FieldMTU},
		{"mtu cleared is allowed", func(b *Basic) { b.MTU = "" }, ""},
		{"mtu valid", func(b *Basic) { b.MTU = "1400" }, ""},
		{"dns not an ip", func(b *Basic) { b.DNS = "dns.example,9.9.9.9" }, FieldDNS},
		{"dns too many", func(b *Basic) { b.DNS = "1.1.1.1, 9.9.9.9, 8.8.8.8" }, FieldDNS},
		{"dns two servers", func(b *Basic) { b.DNS = "1.1.1.1, 9.9.9.9" }, ""},
		{"dns empty", func(b *Basic) { b.DNS = "" }, ""},
		{"endpoint with scheme", func(b *Basic) { b.Endpoint = "https://vpn.example.test" }, FieldEndpoint},
		{"endpoint host only", func(b *Basic) { b.Endpoint = "vpn.example.test" }, ""},
		{"endpoint cleared", func(b *Basic) { b.Endpoint = "" }, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := sampleBasic(t)
			tc.mut(&in)
			errs := ValidateBasic(in, cur)
			if tc.want == "" {
				if len(errs) != 0 {
					t.Fatalf("unexpected errors: %v", errs)
				}
				return
			}
			code, ok := errs.Get(tc.want)
			if !ok {
				t.Fatalf("field %q not rejected: %v", tc.want, errs)
			}
			if !strings.HasPrefix(code, "err.server.") {
				t.Errorf("code = %q, want err.server.*", code)
			}
		})
	}
}

// TestPolicySubnet — выбранный политике пакета 4.1: смена сети/префикса
// отклоняется (firewall-правила контейнера привязаны к подсети при сборке),
// смена адреса сервера внутри той же подсети разрешена.
func TestPolicySubnet(t *testing.T) {
	cur, _ := parseIPv4Prefix("10.8.1.0/24")

	cases := []struct {
		target string
		want   string
	}{
		{"10.8.1.0/24", ""},
		{"10.8.1.1/24", ""},   // host-часть — можно
		{"10.8.1.254/24", ""}, // host-часть — можно
		{"10.9.1.1/24", CodeSubnetLock},
		{"10.8.1.1/16", CodeSubnetLock},
		{"10.8.0.1/24", CodeSubnetLock},
	}
	for _, tc := range cases {
		target, ok := parseIPv4Prefix(tc.target)
		if !ok {
			t.Fatalf("target %q does not parse", tc.target)
		}
		if got := policySubnet(target, cur.String()); got != tc.want {
			t.Errorf("policySubnet(%s) = %q, want %q", tc.target, got, tc.want)
		}
	}
	// Действующая подсеть неизвестна → сверять не с чем, ставить нельзя.
	if got := policySubnet(parsePrefixT(t, "10.8.1.1/24"), "garbage"); got != CodeSubnetLock {
		t.Errorf("unknown current subnet: %q, want %q", got, CodeSubnetLock)
	}
}

func parsePrefixT(t *testing.T, v string) netip.Prefix {
	t.Helper()
	p, ok := parseIPv4Prefix(v)
	if !ok {
		t.Fatalf("%q does not parse", v)
	}
	return p
}

// TestValidateAdvanced — границы Advanced-параметров по первоисточникам
// (config.c/uapi.go/README): booleans строго on/off, диапазоны a-b,
// H1–H4 без пересечений, S1–S4 ≥ 12 при HPK, формат CPS у I1–I5.
func TestValidateAdvanced(t *testing.T) {
	cur := advancedFrom(sampleParams(t))
	hpkPresent := sampleParams(t)["HeaderProtectionKey"] != ""

	cases := []struct {
		name string
		mut  func(*Advanced)
		want string // "" — валидно; иначе поле с ошибкой
		code string // "" — не проверяем
	}{
		{"official defaults", func(a *Advanced) {}, "", ""},
		{"jc upper bound", func(a *Advanced) { a.Jc = "128" }, "", ""},
		{"jc over bound", func(a *Advanced) { a.Jc = "129" }, "Jc", CodeJC},
		{"jc negative", func(a *Advanced) { a.Jc = "-1" }, "Jc", CodeJC},
		{"jmin over bound", func(a *Advanced) { a.Jmin = "1281" }, "Jmin", CodeJunkSize},
		{"jmin greater than jmax", func(a *Advanced) { a.Jmin = "40"; a.Jmax = "30" }, "Jmin", CodeJunkSize},
		{"junk equal bounds allowed", func(a *Advanced) { a.Jmin = "30"; a.Jmax = "30" }, "", ""},
		{"padding over uint16", func(a *Advanced) { a.S1 = "65536" }, "S1", CodePadding},
		{"padding below 12 with hpk", func(a *Advanced) { a.S1 = "11" }, "S1", CodeSMin},
		{"padding 12 with hpk", func(a *Advanced) { a.S1 = "12" }, "", ""},
		{"toggle must be on/off", func(a *Advanced) { a.RandomTrailers = "1" }, "RandomTrailers", CodeToggle},
		{"toggle off accepted", func(a *Advanced) { a.DisableCookies = "off" }, "", ""},
		{"range reversed", func(a *Advanced) { a.ContentPaddingAddition = "100-10" }, "ContentPaddingAddition", CodeRange},
		{"range over uint16", func(a *Advanced) { a.RekeyAfterTime = "70000" }, "RekeyAfterTime", CodeRange},
		{"range zero disables", func(a *Advanced) { a.ContentPaddingAddition = "0-0" }, "", ""},
		{"header reversed", func(a *Advanced) { a.H1 = "5-1" }, "H1", CodeHeader},
		{"header overlap", func(a *Advanced) { a.H1 = "100-200"; a.H2 = "150-250" }, "H1", CodeHeader},
		{"header disjoint ranges", func(a *Advanced) { a.H1 = "100-200"; a.H2 = "201-300" }, "", ""},
		{"header single values", func(a *Advanced) { a.H1 = "1"; a.H2 = "2"; a.H3 = "3"; a.H4 = "4" }, "", ""},
		{"cps bad tag", func(a *Advanced) { a.I1 = "<x 1>" }, "I1", CodeCPS},
		{"cps garbage between tags", func(a *Advanced) { a.I2 = "<r 2>zz<r 3>" }, "I2", CodeCPS},
		{"cps official default", func(a *Advanced) {}, "", ""},
		{"cps timestamp only", func(a *Advanced) { a.I3 = "<t>" }, "", ""},
		{"cps oversize packet", func(a *Advanced) { a.I1 = "<r 70000>" }, "I1", CodeCPS},
		{"required field cleared", func(a *Advanced) { a.Jc = "" }, "Jc", CodeRequired},
		{"optional I cleared", func(a *Advanced) { a.I1 = "" }, "", ""},
		{"field absent in conf may stay empty", func(a *Advanced) { a.I5 = "" }, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := cur
			tc.mut(&in)
			errs := ValidateAdvanced(in, cur, hpkPresent)
			if tc.want == "" {
				if len(errs) != 0 {
					t.Fatalf("unexpected errors: %v", errs)
				}
				return
			}
			code, ok := errs.Get(tc.want)
			if !ok {
				t.Fatalf("field %q not rejected: %v", tc.want, errs)
			}
			if tc.code != "" && code != tc.code {
				t.Errorf("code = %q, want %q", code, tc.code)
			}
		})
	}
}

// TestValidateAdvancedTogglesUnset — опция «—» (пустое значение) селекта
// тогла валидна ТОЛЬКО когда параметра в конфиге нет (§12.4: пустой Advanced-
// параметр запрещён, если сейчас задан); при заданном параметре пустое значение
// отклоняется общим правилом required, а не молча теряется; непустое значение —
// строго on/off (config.c).
func TestValidateAdvancedTogglesUnset(t *testing.T) {
	cur := advancedFrom(sampleParams(t)) // тоглы заданы (SampleConf: on)
	hpkPresent := sampleParams(t)["HeaderProtectionKey"] != ""

	unset := cur
	unset.RandomTrailers = ""
	unset.DisableCookies = ""

	onOff := unset
	onOff.RandomTrailers, onOff.DisableCookies = "on", "off"

	cleared := cur
	cleared.DisableCookies = ""

	garbage := cur
	garbage.RandomTrailers = "1"

	cases := []struct {
		name    string
		cur, in Advanced
		field   string // "" — валидно
		code    string
	}{
		{"empty toggles valid when unset in conf", unset, unset, "", ""},
		{"on/off valid when unset in conf", unset, onOff, "", ""},
		{"empty cannot clear a set toggle", cur, cleared, "DisableCookies", CodeRequired},
		{"non-empty value strictly on/off", cur, garbage, "RandomTrailers", CodeToggle},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs := ValidateAdvanced(tc.in, tc.cur, hpkPresent)
			if tc.field == "" {
				if len(errs) != 0 {
					t.Fatalf("unexpected errors: %v", errs)
				}
				return
			}
			code, ok := errs.Get(tc.field)
			if !ok {
				t.Fatalf("field %q not rejected: %v", tc.field, errs)
			}
			if code != tc.code {
				t.Errorf("code = %q, want %q", code, tc.code)
			}
		})
	}
}

// TestValidateAdvancedWithoutHPKAllowsSmallPadding — правило S1–S4 ≥ 12
// действует ТОЛЬКО при заданном HeaderProtectionKey (README amneziawg-go).
func TestValidateAdvancedWithoutHPKAllowsSmallPadding(t *testing.T) {
	cur := advancedFrom(sampleParams(t))
	in := cur
	in.S1 = "0"
	if errs := ValidateAdvanced(in, cur, false); len(errs) != 0 {
		t.Errorf("without HPK: %v", errs)
	}
	if errs := ValidateAdvanced(in, cur, true); len(errs) == 0 {
		t.Error("with HPK: S1=0 must be rejected")
	}
}

// TestNoProtocolVersionOrCPSParameter — protocol_version не является
// параметром AWG-конфига (только метаданные экспорта vpn://), отдельного
// параметра «CPS» не существует — в наборе полей Advanced их быть не должно.
func TestNoProtocolVersionOrCPSParameter(t *testing.T) {
	for _, key := range advancedOrder {
		switch key {
		case "protocol_version", "CPS", "Cps", "cps":
			t.Errorf("parameter %q must not be an Advanced field", key)
		}
	}
}

// TestValidationCodesPresentInBothCatalogs — каждый код валидации обязан быть
// в ОБОИХ каталогах i18n (§13: человекочитаемые ошибки на обоих языках).
func TestValidationCodesPresentInBothCatalogs(t *testing.T) {
	for _, code := range AllValidationCodes {
		for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
			if !i18n.Has(lang, code) {
				t.Errorf("code %q missing in catalog %q", code, lang)
			}
		}
	}
}
