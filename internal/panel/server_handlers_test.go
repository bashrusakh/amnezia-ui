package panel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/awg/awgtest"
	"amnezia-ui/internal/i18n"
	"amnezia-ui/internal/server"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/web"
)

// advancedForm — значения формы Advanced из действующего состояния (поля формы
// обязаны совпадать с контрактом §12.2).
func advancedForm(a server.Advanced) url.Values {
	return url.Values{
		"Jc": {a.Jc}, "Jmin": {a.Jmin}, "Jmax": {a.Jmax},
		"S1": {a.S1}, "S2": {a.S2}, "S3": {a.S3}, "S4": {a.S4},
		"H1": {a.H1}, "H2": {a.H2}, "H3": {a.H3}, "H4": {a.H4},
		"I1": {a.I1}, "I2": {a.I2}, "I3": {a.I3}, "I4": {a.I4}, "I5": {a.I5},
		"ContentPaddingAddition": {a.ContentPaddingAddition},
		"RekeyAfterTime":         {a.RekeyAfterTime},
		"RekeyTimeout":           {a.RekeyTimeout},
		"RejectAfterTime":        {a.RejectAfterTime},
		"KeepaliveTimeout":       {a.KeepaliveTimeout},
		"MaxHandshakeAttempts":   {a.MaxHandshakeAttempts},
		"RandomTrailers":         {a.RandomTrailers},
		"DisableCookies":         {a.DisableCookies},
	}
}

func basicForm(b server.Basic) url.Values {
	return url.Values{
		"listen_port": {b.ListenPort},
		"address":     {b.Address},
		"mtu":         {b.MTU},
		"dns":         {b.DNS},
		"endpoint":    {b.Endpoint},
	}
}

func (e *env) view(t *testing.T) server.View {
	t.Helper()
	v, err := e.srv.View(context.Background())
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	return v
}

// TestServerPageGETReadOnly — GET /server отдаёт 200 и ничего не меняет
// (ни конфиг, ни интерфейс); аноним получает 303 → /login (requireAuth).
func TestServerPageGETReadOnly(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	confBefore := e.confText(t)

	if rec := e.do("GET", "/server", nil); rec.Code != http.StatusSeeOther ||
		!strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("anon GET /server = %d loc %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := e.do("GET", "/server", nil, sess); rec.Code != http.StatusOK {
		t.Fatalf("GET /server = %d", rec.Code)
	}
	if e.confText(t) != confBefore {
		t.Error("GET /server mutated awg0.conf")
	}
	for _, c := range e.fakeAWG.Calls {
		joined := c.Name + " " + strings.Join(c.Args, " ")
		if strings.Contains(joined, "syncconf") || c.Name == "awg-quick" {
			t.Errorf("GET /server touched the interface: %q", joined)
		}
	}
	if len(e.events(t, store.EventServerSettingsApplied)) != 0 {
		t.Error("GET /server wrote an apply event")
	}
}

// TestServerDataMapsDomainToPage — модель данных страницы (контракт §12.1):
// действующие значения, маски секретов в просмотре, версия AWG.
func TestServerDataMapsDomainToPage(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	e.completeSetup(testUser, testPass)

	view, err := e.srv.View(context.Background())
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	data := buildServerData(web.NewBase(web.PageServer, i18n.LangRU, web.ThemeSystem),
		i18n.LangRU, "awg test", view, nil, nil, nil, nil)
	if !data.ConfigOK || !data.ExportEndpointSet || data.Basic.ListenPort != "55424" ||
		data.Basic.Address != "10.8.1.0/24" || data.Basic.Endpoint != "vpn.example.test" {
		t.Errorf("basic = %+v", data.Basic)
	}
	if data.Advanced.Jc != "3" || data.Advanced.S1 != "12" ||
		data.Advanced.RandomTrailers != "on" {
		t.Errorf("advanced = %+v", data.Advanced)
	}
	if !data.HPKSet {
		t.Error("HPKSet = false for a config with HeaderProtectionKey")
	}
	if strings.Contains(data.Config, awgKey(t, 11)) || strings.Contains(data.Config, awgKey(t, 12)) {
		t.Error("secrets leaked into Config")
	}
	if !strings.Contains(data.Config, "PrivateKey = (hidden)") {
		t.Errorf("Config lacks mask:\n%s", data.Config)
	}
	if data.RestartRequired {
		t.Error("no drift expected on a freshly initialized container")
	}
	if !data.InterfaceKnown || !data.InterfacePresent {
		t.Errorf("interface mapping = known:%v present:%v, want a present interface",
			data.InterfaceKnown, data.InterfacePresent)
	}
	if data.Interface.Name != "awg0" || data.Interface.Port != "55424" {
		t.Errorf("interface facts = %+v, want name awg0 and port 55424", data.Interface)
	}
}

// TestServerInterfaceFactsMapping — адрес карточки состояния: у присутствующего
// интерфейса только живой факт (конфиг его не подменяет), у отсутствующего или
// неизвестного — действующий адрес конфига, если конфиг есть.
func TestServerInterfaceFactsMapping(t *testing.T) {
	cases := []struct {
		name string
		view server.View
		want string
	}{
		{"present-live", server.View{InterfacePresent: true, InterfaceAddr: "10.8.1.1/24", ConfigOK: true,
			Basic: server.Basic{Address: "10.8.1.0/24"}}, "10.8.1.1/24"},
		{"present-unreadable", server.View{InterfacePresent: true, ConfigOK: true,
			Basic: server.Basic{Address: "10.8.1.0/24"}}, ""},
		{"absent-config", server.View{InterfaceKnown: true, ConfigOK: true,
			Basic: server.Basic{Address: "10.8.1.0/24"}}, "10.8.1.0/24"},
		{"unknown-config", server.View{ConfigOK: true,
			Basic: server.Basic{Address: "10.8.1.0/24"}}, "10.8.1.0/24"},
		{"absent-no-config", server.View{InterfaceKnown: true}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := serverInterfaceAddr(tc.view); got != tc.want {
				t.Errorf("serverInterfaceAddr = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestServerRestartKnownFlowsThroughPanelAndFailedPost(t *testing.T) {
	for _, tc := range []struct {
		name, addr, link string
		known, required  bool
	}{
		{"matching", "3: awg0 inet 10.8.1.0/24 scope global awg0\n", "3: awg0: <UP> mtu 1420 qdisc fq_codel\n", true, false},
		{"probe-failed", "3: awg0 inet 10.8.1.0/24 scope global awg0\n", "", false, false},
		{"partial-with-drift", "", "3: awg0: <UP> mtu 1300 qdisc fq_codel\n", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
			sess := e.completeSetup(testUser, testPass)
			initial := e.view(t)
			if _, err := e.srv.ApplyBasic(context.Background(), server.BasicInput{
				Basic: server.Basic{ListenPort: initial.Basic.ListenPort, Address: initial.Basic.Address,
					MTU: "1420", DNS: initial.Basic.DNS, Endpoint: initial.Basic.Endpoint},
				RestartAck: true,
			}); err != nil {
				t.Fatal(err)
			}
			e.fakeAWG.IPAddr, e.fakeAWG.IPLink = tc.addr, tc.link
			if tc.name == "probe-failed" {
				e.fakeAWG.Fail["ip -o link show dev awg0"] = errors.New("unavailable")
			}
			v := e.view(t)
			data := buildServerData(web.NewBase(web.PageServer, i18n.LangRU, web.ThemeSystem),
				i18n.LangRU, "", v, nil, nil, nil, nil)
			if data.RestartKnown != tc.known || data.RestartRequired != tc.required {
				t.Fatalf("mapped restart state known=%v required=%v", data.RestartKnown, data.RestartRequired)
			}
			for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
				rec := e.do("GET", "/server", nil, sess, &http.Cookie{Name: CookieLang, Value: lang})
				body := rec.Body.String()
				key := "server.ready.restart_unknown"
				if tc.required {
					key = "server.ready.restart_required"
				} else if tc.known {
					key = "server.ready.restart_not_required"
				}
				if !strings.Contains(body, i18n.T(lang, key)) {
					t.Errorf("%s page does not show %s", lang, key)
				}
			}
			form := basicForm(v.Basic)
			form.Set("mtu", "1300")
			form.Set("listen_port", "0") // rejected; pending Address/MTU still requires acknowledgement
			rec := e.do("POST", "/server/basic", form, sess)
			body := rec.Body.String()
			if rec.Code != http.StatusOK || !strings.Contains(body, i18n.T(i18n.LangRU, "server.restart.text")) {
				t.Errorf("failed POST lost restart warning: status=%d", rec.Code)
			}
			if !strings.Contains(body, `name="mtu" value="1300"`) {
				t.Error("failed POST did not echo pending MTU")
			}
		})
	}
}

// TestServerInterfaceAbsenceMapsToPage — подтверждённое отсутствие awg0 идёт
// через View → ServerData → страницу как absent («Не обнаружен»), а не как
// «Нет опроса»; чип рестарта при этом остаётся unknown (сравнивать нечего).
func TestServerInterfaceAbsenceMapsToPage(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	e.fakeAWG.Fail[awgtest.KeyOf("ip", "-o", "addr", "show", "dev", awg.DefaultInterface)] =
		&awg.CommandError{Command: "ip -o addr show dev awg0", Stderr: `Device "awg0" does not exist.`, Err: errors.New("exit status 1")}

	v := e.view(t)
	if !v.InterfaceKnown || v.InterfacePresent || v.RestartKnown {
		t.Fatalf("view = known:%v present:%v restartKnown:%v",
			v.InterfaceKnown, v.InterfacePresent, v.RestartKnown)
	}
	data := buildServerData(web.NewBase(web.PageServer, i18n.LangRU, web.ThemeSystem),
		i18n.LangRU, "", v, nil, nil, nil, nil)
	if !data.InterfaceKnown || data.InterfacePresent {
		t.Fatalf("mapped interface = known:%v present:%v", data.InterfaceKnown, data.InterfacePresent)
	}

	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		rec := e.do("GET", "/server", nil, sess, &http.Cookie{Name: CookieLang, Value: lang})
		body := rec.Body.String()
		if !strings.Contains(body, i18n.T(lang, "monitoring.iface_absent")) {
			t.Errorf("%s page does not show the absent interface", lang)
		}
		if strings.Contains(body, i18n.T(lang, "monitoring.no_poll")) {
			t.Errorf("%s page claims no polling for a confirmed absence", lang)
		}
	}
}

// events — события журнала заданного типа (новые первыми).
func (e *env) events(t *testing.T, typ string) []store.Event {
	t.Helper()
	all, err := e.st.ListEvents(50)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	var out []store.Event
	for _, ev := range all {
		if ev.Type == typ {
			out = append(out, ev)
		}
	}
	return out
}

// awgKey — ключ из тестовой посевной конфигурации (awgtest.SampleConf).
func awgKey(t *testing.T, seed byte) string {
	t.Helper()
	return awgtest.Key(seed)
}

// TestPostServerBasicValidationClass — валидационные ошибки → 200 (не 303 и
// не 500), конфиг и интерфейс не тронуты; сообщения переводятся (§11.2, §13).
func TestPostServerBasicValidationClass(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	confBefore := e.confText(t)

	form := basicForm(e.view(t).Basic)
	form.Set("listen_port", "0")
	form.Set("address", "10.9.9.1/24") // смена подсети — политика §12.3

	if rec := e.do("POST", "/server/basic", form, sess); rec.Code != http.StatusOK {
		t.Fatalf("POST /server/basic = %d, want 200 (validation class)", rec.Code)
	}
	if e.confText(t) != confBefore {
		t.Error("config mutated despite validation errors")
	}
	if len(e.fakeAWG.SyncConfCalls()) != 0 {
		t.Error("syncconf called despite validation errors")
	}
	if evs := e.events(t, store.EventServerApplyFailed); len(evs) != 0 {
		t.Errorf("validation errors must not write apply-failed events: %+v", evs)
	}
}

// Export readiness uses the effective saved endpoint, while a failed POST
// continues to echo pending form values independently (including without JS).
func TestServerExportReadinessUsesEffectiveState(t *testing.T) {
	for _, tc := range []struct {
		name      string
		saved     string
		pending   string
		wantReady bool
		wantEcho  string
	}{
		{"saved-empty-pending-set", "", "pending.example", false, "pending.example"},
		{"saved-set-pending-empty", "saved.example", "", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
				t.Run(lang, func(t *testing.T) {
					e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "env.example"})
					sess := e.completeSetup(testUser, testPass)
					if err := e.st.PutSetting(store.KeyServerEndpoint, tc.saved); err != nil {
						t.Fatal(err)
					}
					form := basicForm(e.view(t).Basic)
					form.Set("endpoint", tc.pending)
					form.Set("listen_port", "0") // validation failure: no value is committed
					rec := e.do("POST", "/server/basic", form, sess,
						&http.Cookie{Name: CookieLang, Value: lang})
					if rec.Code != http.StatusOK {
						t.Fatalf("POST /server/basic = %d, want 200", rec.Code)
					}
					body := rec.Body.String()
					statusKey := "server.ready.export_endpoint_missing"
					if tc.wantReady {
						statusKey = "server.ready.export_endpoint_set"
					}
					if !strings.Contains(body, `>`+i18n.T(lang, statusKey)+`<`) {
						t.Errorf("status lacks %q", i18n.T(lang, statusKey))
					}
					if strings.Contains(body, `href="#endpoint-field"`) == tc.wantReady {
						t.Errorf("endpoint repair link presence disagrees with saved state")
					}
					if !strings.Contains(body, `name="endpoint" value="`+tc.wantEcho+`"`) {
						t.Errorf("pending endpoint not echoed: %s", body)
					}
					if strings.Contains(body, "hx-post") || strings.Contains(body, "hx-get") {
						t.Error("server form must remain ordinary no-JS POST")
					}
					if v, ok, err := e.st.GetSetting(store.KeyServerEndpoint); err != nil || !ok || v != tc.saved {
						t.Errorf("endpoint store changed: %q, %v, %v", v, ok, err)
					}
				})
			}
		})
	}
}

func TestServerExportReadinessLocaleAndConfigUnavailable(t *testing.T) {
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		t.Run(lang, func(t *testing.T) {
			e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "env.example"})
			sess := e.completeSetup(testUser, testPass)
			body := e.do("GET", "/server", nil, sess,
				&http.Cookie{Name: CookieLang, Value: lang}).Body.String()
			if !strings.Contains(body, `>`+i18n.T(lang, "server.ready.export_endpoint_set")+`<`) {
				t.Errorf("%s GET should report configured export prerequisites", lang)
			}
		})
	}

	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		t.Run("config-missing-"+lang, func(t *testing.T) {
			e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "env.example"})
			sess := e.completeSetup(testUser, testPass)
			if err := os.Remove(filepath.Join(e.dataRoot, "awg0.conf")); err != nil {
				t.Fatal(err)
			}
			body := e.do("GET", "/server", nil, sess,
				&http.Cookie{Name: CookieLang, Value: lang}).Body.String()
			if !strings.Contains(body, `>`+i18n.T(lang, "server.ready.export_config_missing")+`<`) {
				t.Error("missing config must be stated despite endpoint fallback")
			}
			if strings.Contains(body, `href="#endpoint-field"`) {
				t.Error("endpoint repair link is misleading when config is unavailable")
			}
		})
	}
}

// TestPostServerBasicAppliesWithFlash — успешное применение: 303, конфиг
// обновлён, событие server_settings_applied, flash показывается после перехода.
func TestPostServerBasicAppliesWithFlash(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)

	form := basicForm(e.view(t).Basic)
	form.Set("listen_port", "60001")
	form.Set("dns", "9.9.9.9")

	if rec := e.do("POST", "/server/basic", form, sess); rec.Code != http.StatusSeeOther ||
		rec.Header().Get("Location") != "/server" {
		t.Fatalf("POST /server/basic = %d loc %q", rec.Code, rec.Header().Get("Location"))
	}
	if !strings.Contains(e.confText(t), "ListenPort = 60001") {
		t.Error("ListenPort not applied to the config")
	}
	if len(e.fakeAWG.SyncConfCalls()) != 1 {
		t.Errorf("syncconf = %d, want 1 (ListenPort — класс (а))", len(e.fakeAWG.SyncConfCalls()))
	}
	if v, ok, _ := e.st.GetSetting(store.KeyServerDNS); !ok || v != "9.9.9.9" {
		t.Errorf("dns setting = %q ok=%v", v, ok)
	}
	evs := e.events(t, store.EventServerSettingsApplied)
	if len(evs) != 1 || !strings.Contains(evs[0].Detail, "ListenPort") ||
		!strings.Contains(evs[0].Detail, "dns") {
		t.Errorf("events = %+v", evs)
	}
	if body := e.do("GET", "/server", nil, sess).Body.String(); !bodyContains(body, i18n.T(i18n.LangRU, "flash.server_applied")) {
		t.Errorf("flash.server_applied missing after apply")
	}
}

// TestPostServerBasicRestartFlow — параметры класса (б): без подтверждения →
// 200 (валидация), без изменений; с `restart_ack=1` → контролируемый
// перезапуск (awg-quick down/up, без firewall) + flash.server_restarted.
func TestPostServerBasicRestartFlow(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	confBefore := e.confText(t)

	form := basicForm(e.view(t).Basic)
	form.Set("mtu", "1400")

	if rec := e.do("POST", "/server/basic", form, sess); rec.Code != http.StatusOK {
		t.Fatalf("without ack = %d, want 200", rec.Code)
	}
	if e.confText(t) != confBefore {
		t.Error("config mutated without restart_ack")
	}

	form.Set("restart_ack", "1")
	if rec := e.do("POST", "/server/basic", form, sess); rec.Code != http.StatusSeeOther {
		t.Fatalf("with ack = %d, want 303", rec.Code)
	}
	if !strings.Contains(e.confText(t), "MTU = 1400") {
		t.Error("MTU not written to the config")
	}
	var down, up int
	for _, c := range e.fakeAWG.Calls {
		joined := c.Name + " " + strings.Join(c.Args, " ")
		if strings.Contains(joined, "iptables") || strings.Contains(joined, "start.sh") {
			t.Errorf("restart must not touch firewall: %q", joined)
		}
		if c.Name == "awg-quick" && c.Args[0] == "down" {
			down++
		}
		if c.Name == "awg-quick" && c.Args[0] == "up" {
			up++
		}
	}
	if down != 1 || up != 1 {
		t.Errorf("restart calls = down:%d up:%d, want 1/1", down, up)
	}
	if evs := e.events(t, store.EventInterfaceRestarted); len(evs) != 1 || evs[0].Detail != "MTU" {
		t.Errorf("restart events = %+v", evs)
	}
	body := e.do("GET", "/server", nil, sess).Body.String()
	if !bodyContains(body, i18n.T(i18n.LangRU, "flash.server_restarted")) {
		t.Error("flash.server_restarted missing after restart")
	}
}

// TestPostServerAdvancedLiveApply — Advanced применяется syncconf (класс (а)),
// перезапуска нет; неизвестные поля формы (protocol_version, «CPS») игнорируются
// и в конфиг не попадают.
func TestPostServerAdvancedLiveApply(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)

	view := e.view(t)
	form := advancedForm(view.Advanced)
	form.Set("Jc", "9")
	form.Set("RandomTrailers", "off")
	// Не параметры AWG-конфига (контракт §12.2): игнорируются.
	form.Set("protocol_version", "3.1")
	form.Set("CPS", "<r 4>")

	if rec := e.do("POST", "/server/advanced", form, sess); rec.Code != http.StatusSeeOther {
		body := rec.Body.String()
		t.Fatalf("POST /server/advanced = %d\n%s", rec.Code, body)
	}
	conf := e.confText(t)
	if !strings.Contains(conf, "Jc = 9") || !strings.Contains(conf, "RandomTrailers = off") {
		t.Errorf("advanced values not applied:\n%s", conf)
	}
	if strings.Contains(conf, "protocol_version") || strings.Contains(conf, "\nCPS") {
		t.Errorf("non-parameter field leaked into the config:\n%s", conf)
	}
	if len(e.fakeAWG.SyncConfCalls()) != 1 {
		t.Errorf("syncconf = %d, want 1", len(e.fakeAWG.SyncConfCalls()))
	}
	for _, c := range e.fakeAWG.Calls {
		if c.Name == "awg-quick" {
			t.Errorf("advanced apply must not restart the interface: %+v", c)
		}
	}
}

// TestPostServerAdvancedRejectsBadToggle — валидационный класс Advanced:
// booleans строго on/off → 200, конфиг не тронут.
func TestPostServerAdvancedRejectsBadToggle(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	confBefore := e.confText(t)

	form := advancedForm(e.view(t).Advanced)
	form.Set("RandomTrailers", "1")

	if rec := e.do("POST", "/server/advanced", form, sess); rec.Code != http.StatusOK {
		t.Fatalf("POST /server/advanced = %d, want 200", rec.Code)
	}
	if e.confText(t) != confBefore {
		t.Error("config mutated despite validation error")
	}
	if len(e.fakeAWG.SyncConfCalls()) != 0 {
		t.Error("syncconf called despite validation error")
	}
}

// TestPostServerAdvancedUnsetTogglesDoNotBlock — незаданные тоглы (опция «—»,
// value="") не блокируют сохранение Advanced-формы (§5.1/§12.4): POST с
// пустыми тоглами и изменённым другим параметром → 303, параметр применён,
// тоглы остаются отсутствовать в конфиге; после перехода форма показывает «—».
func TestPostServerAdvancedUnsetTogglesDoNotBlock(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)

	// Конфиг без строк тоглов — состояние «— не задано —» в форме Advanced.
	confPath := filepath.Join(e.dataRoot, "awg0.conf")
	raw, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatalf("read awg0.conf: %v", err)
	}
	var kept []string
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "RandomTrailers") || strings.HasPrefix(line, "DisableCookies") {
			continue
		}
		kept = append(kept, line)
	}
	if err := os.WriteFile(confPath, []byte(strings.Join(kept, "\n")), 0o600); err != nil {
		t.Fatalf("rewrite awg0.conf: %v", err)
	}

	view := e.view(t)
	if view.Advanced.RandomTrailers != "" || view.Advanced.DisableCookies != "" {
		t.Fatalf("fixture: toggles must be unset, got %q/%q",
			view.Advanced.RandomTrailers, view.Advanced.DisableCookies)
	}

	form := advancedForm(view.Advanced) // пустые тоглы, как рендерит «—»
	form.Set("Jc", "9")

	rec := e.do("POST", "/server/advanced", form, sess)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /server/advanced with unset toggles = %d, want 303; body: %s",
			rec.Code, rec.Body.String())
	}
	conf := e.confText(t)
	if !strings.Contains(conf, "Jc = 9") {
		t.Errorf("changed parameter not applied:\n%s", conf)
	}
	if strings.Contains(conf, "RandomTrailers") || strings.Contains(conf, "DisableCookies") {
		t.Errorf("unset toggles must stay absent in the config:\n%s", conf)
	}
	if len(e.fakeAWG.SyncConfCalls()) != 1 {
		t.Errorf("syncconf = %d, want 1", len(e.fakeAWG.SyncConfCalls()))
	}
	body := e.do("GET", "/server", nil, sess).Body.String()
	if !bodyContains(body, i18n.T(i18n.LangRU, "server.select.unset")) {
		t.Error("toggles must still render as unset after the apply")
	}
}

// TestPostServerAdvancedRejectsClearingSetToggle — заданный тогл нельзя потерять
// молча пустым значением (§12.4): crafted POST → 200 с err.server.required по
// полю (понятная ошибка, а не тихое удаление), конфиг байт-в-байт не тронут.
func TestPostServerAdvancedRejectsClearingSetToggle(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	confBefore := e.confText(t) // SampleConf: оба тогла заданы (on)

	form := advancedForm(e.view(t).Advanced)
	form.Set("DisableCookies", "")

	rec := e.do("POST", "/server/advanced", form, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /server/advanced clearing a set toggle = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !bodyContains(body, `id="err-adv-disablecookies"`) {
		t.Error("field error for the cleared toggle is missing")
	}
	if !bodyContains(body, i18n.T(i18n.LangRU, "err.server.required")) {
		t.Errorf("clearing a set toggle must explain it cannot be cleared; body: %s", body)
	}
	if e.confText(t) != confBefore {
		t.Error("set toggle cleared silently by an empty value")
	}
	if len(e.fakeAWG.SyncConfCalls()) != 0 {
		t.Error("syncconf called despite validation error")
	}
}

// TestPostServerAdvancedValidationEcho — контракт §12.1: после неудачного POST
// /server/advanced введённые значения возвращаются в форму Advanced (текстовое
// поле, очищенное обязательное поле, тогл), ошибка остаётся по полю (§11.2),
// секреты в ответ не попадают (§13); Basic и действующий конфиг не затронуты.
func TestPostServerAdvancedValidationEcho(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	confBefore := e.confText(t)

	form := advancedForm(e.view(t).Advanced)
	form.Set("Jc", "999")          // вне диапазона 0–128 (§12.4)
	form.Set("Jmax", "")           // обязательное поле очищено (§12.4)
	form.Set("DisableCookies", "") // тогл: представимое форме значение

	rec := e.do("POST", "/server/advanced", form, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /server/advanced = %d, want 200 (validation class)", rec.Code)
	}
	body := rec.Body.String()

	// echo: поля показывают введённое значение, а не действующее.
	for _, want := range []string{
		`name="Jc" value="999"`,
		`name="Jmax" value=""`,
		`<option value="" selected>`, // тогл вернул выбор пользователя
	} {
		if !strings.Contains(body, want) {
			t.Errorf("entered value %q not echoed into the Advanced form", want)
		}
	}
	// Ошибка по полю на месте: класс §11.2 и a11y-маркеры не изменились.
	if want := `value="999" autocomplete="off" aria-invalid="true"` +
		` aria-describedby="err-adv-jc"`; !strings.Contains(body, want) {
		t.Errorf("field error a11y markers missing for Jc")
	}
	if !bodyContains(body, `id="err-adv-jc"`) ||
		!bodyContains(body, i18n.T(i18n.LangRU, "err.server.jc")) {
		t.Error("translated field error for Jc is missing")
	}
	if !bodyContains(body, `id="err-adv-jmax"`) {
		t.Error("field error for the cleared Jmax is missing")
	}
	// Секреты: ни ключей, ни поля ввода HPK; в просмотре — только маска (§13).
	for _, seed := range []byte{11, 12} {
		if strings.Contains(body, awgKey(t, seed)) {
			t.Errorf("secret Key(%d) leaked into the response", seed)
		}
	}
	if strings.Contains(body, `name="HeaderProtectionKey"`) {
		t.Error("HPK input field rendered in the response")
	}
	if !strings.Contains(body, "HeaderProtectionKey = (hidden)") {
		t.Error("HPK is not masked in the config view")
	}
	// Basic-форма в том же ответе показывает действующие значения.
	if !strings.Contains(body, `name="listen_port" value="55424"`) {
		t.Error("Basic form lost its values on an Advanced error")
	}
	if e.confText(t) != confBefore || len(e.fakeAWG.SyncConfCalls()) != 0 {
		t.Error("config/interface touched despite validation errors")
	}
	// echo живёт только в ответе: GET отдаёт действующие значения (§12.1).
	getBody := e.do("GET", "/server", nil, sess).Body.String()
	if strings.Contains(getBody, `value="999"`) ||
		!strings.Contains(getBody, `name="Jc" value="3"`) {
		t.Error("echo leaked into the stored config view")
	}
}

// TestPostServerAdvancedOperationalErrorKeepsEcho — классы ошибок §11.2/§12.2
// сохранены: сбой syncconf → 200 с _form = err.apply_failed на Advanced-форме,
// введённые значения echo'ятся, сырые детали сбоя не попадают (§13), конфиг
// откатывается протоколом A7.
func TestPostServerAdvancedOperationalErrorKeepsEcho(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	confBefore := e.confText(t)
	e.fakeAWG.Fail[e.syncConfFailKey()] = errors.New("awg0 is down")

	form := advancedForm(e.view(t).Advanced)
	form.Set("Jc", "9")

	rec := e.do("POST", "/server/advanced", form, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /server/advanced with failed syncconf = %d, want 200; body: %s",
			rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !bodyContains(body, i18n.T(i18n.LangRU, "err.apply_failed")) {
		t.Error("translated _form message is missing")
	}
	if strings.Contains(body, "awg0 is down") {
		t.Error("raw runner error leaked into the response")
	}
	if !strings.Contains(body, `name="Jc" value="9"`) {
		t.Error("entered value lost on an operational error")
	}
	if e.confText(t) != confBefore {
		t.Error("conf not rolled back after failed syncconf (A7)")
	}
}

// TestPostServerHPK — регенерация только с явным подтверждением; после неё
// ключ меняется, пишется событие hpk_regenerated и предупреждающий flash
// (клиенты обязаны перевыпустить конфиги, §12.5).
func TestPostServerHPK(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	confBefore := e.confText(t)
	oldHPK := e.view(t).Advanced.HeaderProtectionKey
	if oldHPK == "" {
		t.Fatal("sample config has no HeaderProtectionKey")
	}

	// Без подтверждения → 200, конфиг не тронут, genkey не вызывался.
	if rec := e.do("POST", "/server/hpk", url.Values{}, sess); rec.Code != http.StatusOK {
		t.Fatalf("POST /server/hpk without confirm = %d, want 200", rec.Code)
	}
	if e.confText(t) != confBefore {
		t.Error("HPK changed without confirmation")
	}
	for _, c := range e.fakeAWG.Calls {
		if c.Name == "awg" && len(c.Args) > 0 && c.Args[0] == "genkey" {
			t.Errorf("genkey called without confirmation: %+v", c)
		}
	}

	// Аноним → логин.
	if rec := e.do("POST", "/server/hpk", url.Values{"confirm": {"regenerate"}}); rec.Code != http.StatusSeeOther ||
		!strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("anon POST /server/hpk = %d loc %q", rec.Code, rec.Header().Get("Location"))
	}

	if rec := e.do("POST", "/server/hpk", url.Values{"confirm": {"regenerate"}}, sess); rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /server/hpk = %d", rec.Code)
	}
	newHPK := e.view(t).Advanced.HeaderProtectionKey
	if newHPK == "" || newHPK == oldHPK {
		t.Errorf("HPK did not change: old=%q new=%q", oldHPK, newHPK)
	}
	evs := e.events(t, store.EventHPKRegenerated)
	if len(evs) != 1 || evs[0].Severity != store.SeverityWarning {
		t.Errorf("hpk events = %+v", evs)
	}
	body := e.do("GET", "/server", nil, sess).Body.String()
	if !bodyContains(body, i18n.T(i18n.LangRU, "flash.hpk_regenerated")) {
		t.Error("flash.hpk_regenerated missing")
	}
	if strings.Contains(e.logs.String(), newHPK) || strings.Contains(e.logs.String(), oldHPK) {
		t.Error("HeaderProtectionKey leaked into logs")
	}
}

// TestPostServerHPKRejectsInvalidPaddingVisibly — пред-валидация регенерации
// (§5.1) доходит до оператора: конфиг с S1=5 (< 12) → POST /server/hpk отвечает
// 200 с err.server.s_min в диалоге HPK, а не с общим err.apply_failed; конфиг
// не тронут (отсутствие изменений на доменном уровне закреплено отдельным
// тестом internal/server).
func TestPostServerHPKRejectsInvalidPaddingVisibly(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	confPath := filepath.Join(e.dataRoot, "awg0.conf")
	raw, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatalf("read conf: %v", err)
	}
	confBefore := strings.Replace(string(raw), "S1 = 12", "S1 = 5", 1)
	if err := os.WriteFile(confPath, []byte(confBefore), 0o600); err != nil {
		t.Fatalf("write conf: %v", err)
	}

	rec := e.do("POST", "/server/hpk", url.Values{"confirm": {"regenerate"}}, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /server/hpk = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !bodyContains(body, i18n.T(i18n.LangRU, "err.server.s_min")) {
		t.Errorf("s_min message missing; body:\n%s", body)
	}
	if bodyContains(body, i18n.T(i18n.LangRU, "err.apply_failed")) {
		t.Error("generic err.apply_failed instead of the field validation error")
	}
	if e.confText(t) != confBefore {
		t.Error("config changed despite validation failure")
	}
}

// failingSettingsStore — store, у которого падает чтение настроек сервера:
// класс «неожиданных» ошибок GET → 500 (§11.2/§12.2).
type failingSettingsStore struct{ store.Store }

func (f failingSettingsStore) GetSetting(key string) (string, bool, error) {
	if strings.HasPrefix(key, "server.") {
		return "", false, errors.New("simulated settings read failure")
	}
	return f.Store.GetSetting(key)
}

// TestServerUnexpectedErrorIs500 — сбой чтения store не выдаётся за успех:
// GET /server → 500 (детали в лог, §13).
func TestServerUnexpectedErrorIs500(t *testing.T) {
	e := newEnvWithStore(t, func(inner store.Store) store.Store {
		return failingSettingsStore{Store: inner}
	}, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)

	if rec := e.do("GET", "/server", nil, sess); rec.Code != http.StatusInternalServerError {
		t.Errorf("GET /server with failing store = %d, want 500", rec.Code)
	}
	if !strings.Contains(e.logs.String(), "settings read failure") {
		t.Error("500 must be logged (§13)")
	}
}

// errReadSettingsStore — store, чьи чтения настроек падают с типизированным
// store.ErrRead (environment-класс пакета 6.1d).
type errReadSettingsStore struct{ store.Store }

func (f errReadSettingsStore) GetSetting(key string) (string, bool, error) {
	if strings.HasPrefix(key, "server.") {
		return "", false, fmt.Errorf("%w: simulated settings read failure", store.ErrRead)
	}
	return f.Store.GetSetting(key)
}

// TestServerStoreReadFailureIsOperational — сбой чтения store, типизированный
// как store.ErrRead (пакет 6.1d): GET /server отвечает НЕ 500, а 503 с
// переводимым err.store_read; причина уходит в лог, в ответ — только
// сообщение (§13). Нетипизированный сбой чтения остаётся 500 —
// см. TestServerUnexpectedErrorIs500 выше.
func TestServerStoreReadFailureIsOperational(t *testing.T) {
	e := newEnvWithStore(t, func(inner store.Store) store.Store {
		return errReadSettingsStore{Store: inner}
	}, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)

	rec := e.do("GET", "/server", nil, sess)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("GET /server with ErrRead store = %d, want 503; body: %s",
			rec.Code, rec.Body.String())
	}
	if want := i18n.T(i18n.LangRU, "err.store_read"); !strings.Contains(rec.Body.String(), want) {
		t.Errorf("body lacks translated message %q", want)
	}
	if strings.Contains(rec.Body.String(), "simulated settings read failure") {
		t.Error("failure details leaked into the response (§13)")
	}
	if !strings.Contains(e.logs.String(), "settings read failure") {
		t.Error("cause must be logged (§13)")
	}
}

// TestTranslateValidationUsesBothCatalogs — коды валидации переводятся на
// оба языка и привязываются к полю формы (контракт §5/§12.4).
func TestTranslateValidationUsesBothCatalogs(t *testing.T) {
	verrs := server.ValidationErrors{
		{Field: server.FieldListenPort, Code: server.CodePort},
		{Field: server.FieldAddress, Code: server.CodeSubnetLock},
	}
	for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
		basic, adv, hpk := translateValidation(lang, verrs, formBasic)
		if basic == nil || adv != nil || hpk != nil {
			t.Fatalf("%s: wrong target form: %v %v %v", lang, basic, adv, hpk)
		}
		if basic[server.FieldListenPort] == server.CodePort ||
			basic[server.FieldAddress] == server.CodeSubnetLock {
			t.Errorf("%s: message was not translated: %v", lang, basic)
		}
		if basic[server.FieldListenPort] == "" || basic[server.FieldAddress] == "" {
			t.Errorf("%s: missing message: %v", lang, basic)
		}
	}
	// Advanced и HPK получают свою карту.
	if _, adv, _ := translateValidation(i18n.LangEN, verrs, formAdvanced); adv == nil {
		t.Error("advanced form did not receive its errors")
	}
	if _, _, hpk := translateValidation(i18n.LangEN, verrs, formHPK); hpk == nil {
		t.Error("hpk form did not receive its errors")
	}
}

// TestServerMissingConfigClass — окружение без awg0.conf (первичная
// инициализация не выполнена): страница рендерится (200), мутация относится к
// классу известных операционных ошибок (200 с _form = err.no_config), а не к
// неожиданным (500) — контракт §12.2.
func TestServerMissingConfigClass(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	if err := os.Remove(filepath.Join(e.dataRoot, "awg0.conf")); err != nil {
		t.Fatalf("remove conf: %v", err)
	}

	getRec := e.do("GET", "/server", nil, sess)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /server without conf = %d, want 200", getRec.Code)
	}
	// При !ConfigOK единственная поверхность — секция инициализации:
	// GET-time инъекции err.no_config в Basic больше нет.
	if bodyContains(getRec.Body.String(), i18n.T(i18n.LangRU, "err.no_config")) {
		t.Error("GET /server without conf still injects err.no_config into Basic")
	}
	if !strings.Contains(getRec.Body.String(), `action="/server/init"`) {
		t.Error("GET /server without conf lacks the init section")
	}
	form := url.Values{
		"listen_port": {"55424"}, "address": {"10.8.1.0/24"},
		"mtu": {""}, "dns": {""}, "endpoint": {"vpn.example.test"},
	}
	postRec := e.do("POST", "/server/basic", form, sess)
	if postRec.Code != http.StatusOK {
		t.Errorf("POST /server/basic without conf = %d, want 200 (ErrNoConfig class)", postRec.Code)
	}
	// Сохранённый явный маппинг: POST basic при ErrNoConfig → _form err.no_config.
	if !bodyContains(postRec.Body.String(), i18n.T(i18n.LangRU, "err.no_config")) {
		t.Error("POST /server/basic without conf lacks _form err.no_config")
	}
	if len(e.fakeAWG.SyncConfCalls()) != 0 {
		t.Error("syncconf called without a config")
	}
}

// serverDefaultsEnv — зеркало deploy/awg-defaults.env для тестовой среды
// (baked-файл пишется в temp и передаётся в server.Options через env).
func serverDefaultsEnv() string {
	return `AWG_SUBNET_IP='10.8.1.0'
WIREGUARD_SUBNET_CIDR='24'
AWG_SERVER_PORT='55424'
JUNK_PACKET_COUNT='3'
JUNK_PACKET_MIN_SIZE='10'
JUNK_PACKET_MAX_SIZE='30'
INIT_PACKET_JUNK_SIZE='12'
RESPONSE_PACKET_JUNK_SIZE='12'
COOKIE_REPLY_PACKET_JUNK_SIZE='12'
TRANSPORT_PACKET_JUNK_SIZE='12'
INIT_PACKET_MAGIC_HEADER='1'
RESPONSE_PACKET_MAGIC_HEADER='2'
UNDERLOAD_PACKET_MAGIC_HEADER='3'
TRANSPORT_PACKET_MAGIC_HEADER='4'
SPECIAL_JUNK_1='<r 2><b 0x858000010001000000000669636c6f756403636f6d0000010001c00c000100010000105a00044d583737>'
SPECIAL_JUNK_2=''
SPECIAL_JUNK_3=''
SPECIAL_JUNK_4=''
SPECIAL_JUNK_5=''
CONTENT_PADDING_ADDITION='10-100'
REKEY_AFTER_TIME='100-120'
REKEY_TIMEOUT='3-7'
REJECT_AFTER_TIME='150-180'
KEEPALIVE_TIMEOUT='5-15'
MAX_HANDSHAKE_ATTEMPTS='15-20'
RANDOM_TRAILERS='on'
DISABLE_COOKIES='on'
`
}

// removeServerState удаляет конфиг и серверные ключи из каталога состояния:
// модель чистой Docker-установки образом без конфига.
func removeServerState(t *testing.T, e *env) {
	t.Helper()
	for _, name := range []string{
		"awg0.conf",
		awg.ServerPrivateKeyFile, awg.ServerPublicKeyFile, awg.ServerPSKFile,
	} {
		if err := os.Remove(filepath.Join(e.dataRoot, name)); err != nil && !os.IsNotExist(err) {
			t.Fatalf("remove %s: %v", name, err)
		}
	}
}

// TestPostServerInitRejectsAnonAndCrossOrigin — роут за requireAuth и
// глобальным CrossOriginProtection: аноним → 303 login, cross-origin → 403.
func TestPostServerInitRejectsAnonAndCrossOrigin(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)

	form := url.Values{"listen_port": {"55424"}}
	if rec := e.do("POST", "/server/init", form); rec.Code != http.StatusSeeOther ||
		!strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("anon POST /server/init = %d loc %q, want 303 /login", rec.Code, rec.Header().Get("Location"))
	}

	req := httptest.NewRequest("POST", "/server/init", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(sess)
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-origin POST /server/init = %d, want 403", rec.Code)
	}
}

// TestPostServerInitSuccess — успешная инициализация кнопкой: 303 + flash,
// конфиг создан, интерфейс поднят; повтор на живом конфиге — interface_up flash.
func TestPostServerInitSuccess(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	removeServerState(t, e)

	form := url.Values{"listen_port": {"55424"}}
	if rec := e.do("POST", "/server/init", form, sess); rec.Code != http.StatusSeeOther ||
		rec.Header().Get("Location") != "/server" {
		t.Fatalf("POST /server/init = %d loc %q, want 303 /server", rec.Code, rec.Header().Get("Location"))
	}
	if want := "ListenPort = 55424"; !strings.Contains(e.confText(t), want) {
		t.Errorf("generated conf lacks %q:\n%s", want, e.confText(t))
	}
	up := 0
	for _, c := range e.fakeAWG.Calls {
		if c.Name == "awg-quick" && len(c.Args) > 0 && c.Args[0] == "up" {
			up++
		}
	}
	if up != 1 {
		t.Errorf("awg-quick up calls = %d, want 1", up)
	}
	if evs := e.events(t, store.EventServerInitialized); len(evs) != 1 {
		t.Errorf("server_initialized events = %+v", evs)
	}
	body := e.do("GET", "/server", nil, sess).Body.String()
	if !bodyContains(body, i18n.T(i18n.LangRU, "flash.server_initialized")) {
		t.Error("flash.server_initialized missing after init")
	}

	// Конфиг валиден, фейк интерфейс не показывает поднятым (пустой ip-вывод):
	// повтор только поднимает интерфейс и показывает interface_up flash.
	if rec := e.do("POST", "/server/init", form, sess); rec.Code != http.StatusSeeOther {
		t.Fatalf("repeat POST /server/init = %d, want 303", rec.Code)
	}
	body = e.do("GET", "/server", nil, sess).Body.String()
	if !bodyContains(body, i18n.T(i18n.LangRU, "flash.server_initialized_interface_up")) {
		t.Error("flash.server_initialized_interface_up missing after repeat")
	}
}

// TestPostServerInitKeygenFailure — сбой генерации: 200 с _form err.keygen
// именно в init-форме (GET-time инъекция err.no_config в Basic убрана,
// секция инициализации — единственная поверхность при !ConfigOK),
// файлов не создано.
func TestPostServerInitKeygenFailure(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	removeServerState(t, e)
	e.fakeAWG.Fail[awgtest.KeyOf("awg", "genpsk")] = errors.New("simulated genpsk failure")

	form := url.Values{"listen_port": {"55424"}}
	rec := e.do("POST", "/server/init", form, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /server/init with keygen failure = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !bodyContains(body, i18n.T(i18n.LangRU, "err.keygen")) {
		t.Error("200 page lacks err.keygen in the init form")
	}
	if bodyContains(body, i18n.T(i18n.LangRU, "err.no_config")) {
		t.Error("err.no_config must not be injected into Basic on init failure")
	}
	// err.keygen рендерится именно в init-форме, а не в Basic.
	initAt := strings.Index(body, `action="/server/init"`)
	basicAt := strings.Index(body, `id="server-basic"`)
	if initAt < 0 || basicAt < 0 || initAt > basicAt {
		t.Fatalf("init/basic form order broken: init=%d basic=%d", initAt, basicAt)
	}
	if !bodyContains(body[initAt:basicAt], i18n.T(i18n.LangRU, "err.keygen")) {
		t.Error("err.keygen missing from the init form segment")
	}
	if bodyContains(body[basicAt:], i18n.T(i18n.LangRU, "err.keygen")) {
		t.Error("err.keygen must render in the init form, not Basic")
	}
	if _, err := os.Stat(filepath.Join(e.dataRoot, "awg0.conf")); !os.IsNotExist(err) {
		t.Error("config created despite keygen failure")
	}

	_, err := e.srv.Initialize(context.Background(), "55424")
	if err == nil {
		t.Fatal("Initialize with failing genpsk must error")
	}
	m, ok := serverInitErrorMap(i18n.LangRU, err)
	if !ok || m["_form"] != i18n.T(i18n.LangRU, "err.keygen") {
		t.Errorf("init error map = %v ok=%v, want _form err.keygen", m, ok)
	}
}

// TestServerInitErrorMapClasses — маппинг init-ошибок: валидация по полю,
// inconsistent, keygen, generic init_failed; неожиданные — не-OK (500 путь).
func TestServerInitErrorMapClasses(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		want   map[string]string
		wantOK bool
	}{
		{"validation port", server.ValidationErrors{{Field: server.FieldListenPort, Code: server.CodePort}}, map[string]string{server.FieldListenPort: i18n.T(i18n.LangEN, server.CodePort)}, true},
		{"inconsistent", server.ErrInitInconsistent, map[string]string{"_form": i18n.T(i18n.LangEN, "err.init_inconsistent")}, true},
		{"keygen", awg.ErrKeygen, map[string]string{"_form": i18n.T(i18n.LangEN, "err.keygen")}, true},
		{"init failed", server.ErrInitFailed, map[string]string{"_form": i18n.T(i18n.LangEN, "err.init_failed")}, true},
		{"unexpected", errors.New("boom"), nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := serverInitErrorMap(i18n.LangEN, tc.err)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (map=%v)", ok, tc.wantOK, got)
			}
			if tc.want == nil && got != nil {
				t.Errorf("map = %v, want nil", got)
			}
			for k, wv := range tc.want {
				if got[k] != wv {
					t.Errorf("map[%q] = %q, want %q", k, got[k], wv)
				}
			}
		})
	}
}

// bodyContains — подстрока присутствует (с учётом HTML-экранирования шаблоном).
func bodyContains(body, want string) bool {
	if strings.Contains(body, want) {
		return true
	}
	return strings.Contains(body, strings.ReplaceAll(want, "\"", "&#34;"))
}

// ifaceCardSegment — разметка карточки состояния сервера в ответе (для
// привязки ошибки действия именно к карточке, а не к странице целиком).
func ifaceCardSegment(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, `id="server-interface"`)
	if start < 0 {
		t.Fatalf("server state card not rendered")
	}
	end := strings.Index(body[start:], "</section>")
	if end < 0 {
		t.Fatalf("server state card is not closed")
	}
	return body[start : start+end]
}

// markInterfaceAbsent — канонический stderr iproute2: интерфейса нет
// (подтверждённое отсутствие, а не недоступный опрос).
func markInterfaceAbsent(e *env) {
	e.fakeAWG.Fail[awgtest.KeyOf("ip", "-o", "addr", "show", "dev", awg.DefaultInterface)] =
		&awg.CommandError{
			Command: "ip -o addr show dev awg0",
			Stderr:  `Device "awg0" does not exist.`,
			Err:     errors.New("exit status 1"),
		}
}

// countQuick — число вызовов awg-quick с указанным глаголом.
func countQuick(e *env, verb string) int {
	n := 0
	for _, c := range e.fakeAWG.Calls {
		if c.Name == "awg-quick" && len(c.Args) == 2 && c.Args[0] == verb {
			n++
		}
	}
	return n
}

// TestServerInterfaceStopPost — остановка awg0: POST → 303 /server + flash,
// официальный awg-quick down без firewall-части; аноним уходит на логин.
func TestServerInterfaceStopPost(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)

	if rec := e.do("POST", "/server/interface/stop", nil); rec.Code != http.StatusSeeOther ||
		!strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("anon POST stop = %d loc %q, want 303 /login", rec.Code, rec.Header().Get("Location"))
	}

	rec := e.do("POST", "/server/interface/stop", nil, sess)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/server" {
		t.Fatalf("POST stop = %d loc %q, want 303 /server", rec.Code, rec.Header().Get("Location"))
	}
	if down, up := countQuick(e, "down"), countQuick(e, "up"); down != 1 || up != 0 {
		t.Errorf("awg-quick calls down=%d up=%d, want 1/0", down, up)
	}
	for _, c := range e.fakeAWG.Calls {
		joined := c.Name + " " + strings.Join(c.Args, " ")
		if strings.Contains(joined, "iptables") || strings.Contains(joined, "start.sh") {
			t.Errorf("interface stop touched the firewall path: %q", joined)
		}
	}
	body := e.do("GET", "/server", nil, sess).Body.String()
	if !bodyContains(body, i18n.T(i18n.LangRU, "flash.server_interface_stopped")) {
		t.Error("flash.server_interface_stopped missing after stop")
	}
}

// TestServerInterfaceStartPost — запуск подтверждённо отсутствующего awg0:
// POST → 303 /server + flash, официальный awg-quick up.
func TestServerInterfaceStartPost(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	markInterfaceAbsent(e)

	rec := e.do("POST", "/server/interface/start", nil, sess)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/server" {
		t.Fatalf("POST start = %d loc %q, want 303 /server", rec.Code, rec.Header().Get("Location"))
	}
	if up, down := countQuick(e, "up"), countQuick(e, "down"); up != 1 || down != 0 {
		t.Errorf("awg-quick calls up=%d down=%d, want 1/0", up, down)
	}
	body := e.do("GET", "/server", nil, sess).Body.String()
	if !bodyContains(body, i18n.T(i18n.LangRU, "flash.server_interface_started")) {
		t.Error("flash.server_interface_started missing after start")
	}
}

// TestServerInterfaceStartFailureKeepsErrorOnCard — сбой запуска не
// прячется в редиректе: 200, переводимая ошибка привязана к карточке,
// сырые детали не выдаются (§13).
func TestServerInterfaceStartFailureKeepsErrorOnCard(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	markInterfaceAbsent(e)
	e.fakeAWG.Fail[awgtest.KeyOf("awg-quick", "up", filepath.Join(e.dataRoot, "awg0.conf"))] =
		errors.New("simulated up failure")

	rec := e.do("POST", "/server/interface/start", nil, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST start with failing awg-quick up = %d, want 200", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Errorf("failure must not redirect (Location=%q)", loc)
	}
	card := ifaceCardSegment(t, rec.Body.String())
	if !bodyContains(card, i18n.T(i18n.LangRU, "err.apply_failed")) {
		t.Error("translated apply error is not attached to the card")
	}
	if strings.Contains(card, "simulated up failure") {
		t.Error("raw runner error leaked into the card (§13)")
	}
}

// TestServerInterfaceUnknownStateRefused — при недоступном опросе действие не
// выполняется: 200 с собственным сообщением в карточке, awg-quick не вызван.
func TestServerInterfaceUnknownStateRefused(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	e.fakeAWG.Fail[awgtest.KeyOf("ip", "-o", "addr", "show", "dev", awg.DefaultInterface)] =
		errors.New("probe unavailable")

	rec := e.do("POST", "/server/interface/stop", nil, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST stop on unknown probe = %d, want 200", rec.Code)
	}
	card := ifaceCardSegment(t, rec.Body.String())
	if !bodyContains(card, i18n.T(i18n.LangRU, "err.server.interface_unknown")) {
		t.Error("unknown-state message is not attached to the card")
	}
	if n := countQuick(e, "down") + countQuick(e, "up"); n != 0 {
		t.Errorf("awg-quick calls = %d, want none on an unknown probe", n)
	}
}

// TestServerInterfaceGetRejected — маршруты жизненного цикла только POST:
// GET на них отвечает 405 (семантика mux), интерфейс не трогается.
func TestServerInterfaceGetRejected(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)

	for _, path := range []string{"/server/interface/stop", "/server/interface/start"} {
		rec := e.do("GET", path, nil, sess)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("GET %s = %d, want 405", path, rec.Code)
		}
	}
	if n := countQuick(e, "down") + countQuick(e, "up"); n != 0 {
		t.Errorf("GET touched the interface: %d awg-quick calls", n)
	}
}
